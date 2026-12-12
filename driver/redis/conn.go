package redis

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/redis/go-redis/v9"
)

// connector lets Open hand back a *sql.DB while the transport stays Redis.
type connector struct{ cfg Settings }

// newConnector wraps resolved settings as a database/sql connector.
func newConnector(cfg Settings) driver.Connector { return &connector{cfg: cfg} }

func (c *connector) Connect(ctx context.Context) (driver.Conn, error) {
	client := newClient(c.cfg)
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return nil, classifyError(err)
	}
	return &conn{cfg: c.cfg, client: client}, nil
}

func (c *connector) Driver() driver.Driver { return unopenable{} }

// unopenable keeps sql.Open(sqlName, dsn) from becoming a second, unvalidated
// entry point: every connection goes through the connector built from a Spec.
type unopenable struct{}

func (unopenable) Open(string) (driver.Conn, error) {
	return nil, errors.New("redis: open through the connector built from a mink.Spec")
}

// conn is one Redis session. It implements only the surfaces mink uses:
// queries, ping, and close.
type conn struct {
	cfg    Settings
	client *redis.Client
}

func (c *conn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("redis: prepared statements are not supported")
}

func (c *conn) Close() error {
	return c.client.Close()
}

func (c *conn) Begin() (driver.Tx, error) {
	return nil, errors.New("redis: transactions are not supported: one command is one call")
}

// Ping proves the endpoint answers and the credentials are accepted.
func (c *conn) Ping(ctx context.Context) error {
	if err := c.client.Ping(ctx).Err(); err != nil {
		return classifyError(err)
	}
	return nil
}

// ExecContext is not used: QueryOnly means every statement goes through
// QueryContext.
func (c *conn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	return nil, errors.New("redis: exec is not supported: every command goes through the query path")
}

// QueryContext runs one Redis command and returns the result as rows.
func (c *conn) QueryContext(ctx context.Context, command string, args []driver.NamedValue) (driver.Rows, error) {
	if len(args) != 0 {
		return nil, errors.New("redis: bound arguments are not supported: write the values into the command text")
	}
	parsed := ParseCommand(command)
	if len(parsed) == 0 {
		return nil, errors.New("redis: empty command")
	}
	cmdArgs := make([]any, len(parsed))
	for i, s := range parsed {
		cmdArgs[i] = s
	}
	result := c.client.Do(ctx, cmdArgs...)
	val, err := result.Result()
	if err != nil {
		// redis.Nil is the "key does not exist" sentinel, not a failure: GET on
		// a missing key is a null result.
		if errors.Is(err, redis.Nil) {
			return buildRows(nil, c.cfg.BinaryKeys)
		}
		return nil, classifyError(err)
	}
	return buildRows(val, c.cfg.BinaryKeys)
}

// ParseCommand splits a command string into arguments, respecting double and
// single quotes.
func ParseCommand(input string) []string {
	var args []string
	var current strings.Builder
	inQuote := byte(0)
	escaped := false

	for i := 0; i < len(input); i++ {
		ch := input[i]
		if escaped {
			current.WriteByte(ch)
			escaped = false
			continue
		}
		if ch == '\\' && inQuote != 0 {
			escaped = true
			continue
		}
		if inQuote != 0 {
			if ch == inQuote {
				inQuote = 0
			} else {
				current.WriteByte(ch)
			}
			continue
		}
		switch ch {
		case '"', '\'':
			inQuote = ch
		case ' ', '\t':
			if current.Len() > 0 {
				args = append(args, current.String())
				current.Reset()
			}
		default:
			current.WriteByte(ch)
		}
	}
	if current.Len() > 0 {
		args = append(args, current.String())
	}
	return args
}

// classifyError maps Redis errors onto mink error codes.
func classifyError(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	// Authentication errors.
	if strings.Contains(msg, "WRONGPASS") || strings.Contains(msg, "NOAUTH") ||
		strings.Contains(msg, "ERR wrong number of arguments for 'auth'") {
		return fmt.Errorf("redis: authentication failed: %w", err)
	}
	return err
}

// BuildRows turns a Redis command result into rows with the default shaping
// (strings stay UTF-8 text). Exported for testing.
func BuildRows(val any) (driver.Rows, error) {
	return buildRows(val, false)
}

// buildRows turns a Redis command result into rows. When binaryKeys is set,
// scalar string values are handed over as raw bytes labelled binary, which the
// core Base64-encodes; otherwise they stay UTF-8 text.
func buildRows(val any, binaryKeys bool) (driver.Rows, error) {
	switch v := val.(type) {
	case nil:
		return &resultRows{
			columns: []string{"value"},
			types:   []string{"null"},
			values:  [][]driver.Value{{nil}},
		}, nil
	case string:
		return &resultRows{
			columns: []string{"value"},
			types:   []string{scalarType(v, binaryKeys)},
			values:  [][]driver.Value{{formatValue(v, binaryKeys)}},
		}, nil
	case int64:
		return &resultRows{
			columns: []string{"value"},
			types:   []string{"integer"},
			values:  [][]driver.Value{{v}},
		}, nil
	case []any:
		return rowsFromArray(v)
	case map[string]any:
		return rowsFromMap(v, binaryKeys)
	case map[any]any:
		// go-redis returns HGETALL-style replies as map[interface{}]interface{}
		// because Redis keys are arbitrary bytes, not necessarily strings.
		return rowsFromMap(normalizeMap(v), binaryKeys)
	default:
		// Fallback: render as string.
		return &resultRows{
			columns: []string{"value"},
			types:   []string{"string"},
			values:  [][]driver.Value{{fmt.Sprint(v)}},
		}, nil
	}
}

// normalizeMap converts a map[any]any (go-redis's shape for hash replies) into
// a map[string]any with string keys.
func normalizeMap(m map[any]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[fmt.Sprint(k)] = v
	}
	return out
}

// rowsFromArray builds rows from a Redis list/set/array result. Each element
// becomes one row in a single "value" column.
//
// The column type follows the elements so a homogeneous list is not mangled by
// JSON encoding: all-string elements become a "string" column and all-integer
// elements an "integer" column, each rendered plainly. A mixed list, or one
// holding nested values (module replies such as JSON.GET and COMMAND INFO), stays
// an "array" column marked json, and the core JSON-encodes each cell once.
func rowsFromArray(items []any) (driver.Rows, error) {
	if len(items) == 0 {
		return &resultRows{
			columns: []string{"value"},
			types:   []string{"null"},
			values:  [][]driver.Value{{nil}},
		}, nil
	}
	switch classifyElements(items) {
	case "string":
		values := make([][]driver.Value, 0, len(items))
		for _, item := range items {
			values = append(values, []driver.Value{item})
		}
		return &resultRows{columns: []string{"value"}, types: []string{"string"}, values: values}, nil
	case "integer":
		values := make([][]driver.Value, 0, len(items))
		for _, item := range items {
			values = append(values, []driver.Value{item})
		}
		return &resultRows{columns: []string{"value"}, types: []string{"integer"}, values: values}, nil
	default:
		// Mixed or nested: keep the array column and let the core JSON-encode
		// each cell. Values are handed over raw (not pre-encoded) so a nested
		// value is encoded exactly once, not double-quoted; database/sql passes
		// a structured value through to the *any scan target, which is how the
		// SurrealDB driver carries its documents.
		values := make([][]driver.Value, 0, len(items))
		for _, item := range items {
			values = append(values, []driver.Value{item})
		}
		return &resultRows{columns: []string{"value"}, types: []string{"array"}, values: values}, nil
	}
}

// classifyElements reports the column type a homogeneous list deserves:
// "string" when every element is a string, "integer" when every element is an
// int64, and "array" for a mixed list or one holding nested values or nil.
func classifyElements(items []any) string {
	allString, allInt := true, true
	for _, item := range items {
		switch item.(type) {
		case string:
			allInt = false
		case int64:
			allString = false
		default:
			return "array"
		}
	}
	if allString {
		return "string"
	}
	if allInt {
		return "integer"
	}
	return "array"
}

// rowsFromMap builds a single row from a Redis hash result. Each key becomes
// a column.
func rowsFromMap(m map[string]any, binaryKeys bool) (driver.Rows, error) {
	if len(m) == 0 {
		return &resultRows{
			columns: []string{"value"},
			types:   []string{"null"},
			values:  [][]driver.Value{{nil}},
		}, nil
	}
	// Sort keys for deterministic output.
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	row := make([]driver.Value, len(keys))
	types := make([]string, len(keys))
	for i, k := range keys {
		row[i] = formatValue(m[k], binaryKeys)
		types[i] = typeLabel(m[k])
		if s, ok := m[k].(string); ok {
			types[i] = scalarType(s, binaryKeys)
		}
	}
	return &resultRows{
		columns: keys,
		types:   types,
		values:  [][]driver.Value{row},
	}, nil
}

// scalarType labels a scalar string column: "binary" when binaryKeys is set
// (the core then Base64-encodes it), "string" otherwise.
func scalarType(s string, binaryKeys bool) string {
	if binaryKeys {
		return "binary"
	}
	return "string"
}

// formatValue converts a Redis value into a driver.Value. Nested structures
// are rendered as compact JSON text. A scalar string becomes raw bytes when
// binaryKeys is set, so the core Base64-encodes it.
func formatValue(v any, binaryKeys bool) driver.Value {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		if binaryKeys {
			return []byte(x)
		}
		return x
	case int64:
		return x
	case []any:
		raw, err := json.Marshal(jsonValue(x))
		if err != nil {
			return fmt.Sprint(v)
		}
		return string(raw)
	case map[string]any:
		raw, err := json.Marshal(jsonValue(x))
		if err != nil {
			return fmt.Sprint(v)
		}
		return string(raw)
	case map[any]any:
		raw, err := json.Marshal(jsonValue(normalizeMap(x)))
		if err != nil {
			return fmt.Sprint(v)
		}
		return string(raw)
	default:
		return fmt.Sprint(v)
	}
}

// jsonValue converts a value into something encoding/json renders faithfully.
func jsonValue(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		return x
	case int64:
		return x
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = jsonValue(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			out[k] = jsonValue(item)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			out[fmt.Sprint(k)] = jsonValue(item)
		}
		return out
	default:
		return v
	}
}

// typeLabel names a column from its value's shape.
func typeLabel(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case int64:
		return "integer"
	case []any:
		return "array"
	case map[string]any, map[any]any:
		return "object"
	default:
		return "string"
	}
}

// resultRows is the driver.Rows implementation. Every row is already computed;
// the core applies the preview limit and counts all of them.
type resultRows struct {
	columns []string
	types   []string
	values  [][]driver.Value
	next    int
}

func (r *resultRows) Columns() []string { return r.columns }

func (r *resultRows) Close() error { return nil }

func (r *resultRows) Next(dest []driver.Value) error {
	if r.next >= len(r.values) {
		return io.EOF
	}
	copy(dest, r.values[r.next])
	r.next++
	return nil
}

// ColumnTypeDatabaseTypeName reports the coarse label, which is what the column
// tuple's second element carries.
func (r *resultRows) ColumnTypeDatabaseTypeName(index int) string {
	if index < 0 || index >= len(r.types) {
		return ""
	}
	return r.types[index]
}

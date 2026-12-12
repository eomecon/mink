package surrealdb

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
)

// maxResponseBytes bounds one /sql response so a runaway query cannot exhaust
// memory before the preview limit is applied.
const maxResponseBytes = 64 << 20

// connector lets Open hand back a *sql.DB while the transport stays HTTP.
type connector struct{ cfg Settings }

// newConnector wraps resolved settings as a database/sql connector.
func newConnector(cfg Settings) driver.Connector { return &connector{cfg: cfg} }

func (c *connector) Connect(context.Context) (driver.Conn, error) {
	return &conn{cfg: c.cfg, client: newHTTPClient(c.cfg)}, nil
}

func (c *connector) Driver() driver.Driver { return unopenable{} }

// unopenable keeps sql.Open(sqlName, dsn) from becoming a second, unvalidated
// entry point: every connection goes through the connector built from a Spec.
type unopenable struct{}

func (unopenable) Open(string) (driver.Conn, error) {
	return nil, errors.New("surrealdb: open through the connector built from a mink.Spec")
}

// newHTTPClient builds the one client a connection uses. The dial address is
// the tunnel listener when a jump host is active, while the URL keeps the real
// host name, so a tunnel never weakens certificate verification.
func newHTTPClient(cfg Settings) *http.Client {
	dialer := &net.Dialer{}
	return &http.Client{Transport: &http.Transport{
		// A proxy environment variable must not redirect a database
		// connection: the only indirection this driver honours is a tunnel.
		Proxy: nil,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "tcp", cfg.DialAddr)
		},
		TLSClientConfig: cfg.TLSConfig,
	}}
}

// conn is one SurrealDB HTTP session. It implements only the surfaces mink
// uses: queries, ping, and close.
type conn struct {
	cfg    Settings
	client *http.Client
}

func (c *conn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("surrealdb: prepared statements are not supported")
}

func (c *conn) Close() error { return nil }

func (c *conn) Begin() (driver.Tx, error) {
	return nil, errors.New("surrealdb: transactions are not supported: one statement is one request")
}

// Ping proves the endpoint answers and the credentials are accepted. A server
// that rejects the credentials answers 401, which surfaces as connect_failed
// before any statement runs.
func (c *conn) Ping(ctx context.Context) error {
	rows, err := c.query(ctx, ProbeStatement)
	if err != nil {
		return err
	}
	return rows.Close()
}

// QueryContext sends one SurrealQL statement to /sql.
func (c *conn) QueryContext(ctx context.Context, statement string, args []driver.NamedValue) (driver.Rows, error) {
	if len(args) != 0 {
		return nil, errors.New("surrealdb: bound arguments are not supported: write the values into the SurrealQL text")
	}
	return c.query(ctx, statement)
}

// query performs the POST that carries one statement and turns the first (and
// only) response entry into rows.
func (c *conn) query(ctx context.Context, statement string) (driver.Rows, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.BaseURL+"/sql", strings.NewReader(statement))
	if err != nil {
		return nil, fmt.Errorf("surrealdb: build request: %w", err)
	}
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Surreal-NS", c.cfg.Namespace)
	req.Header.Set("Surreal-DB", c.cfg.Database)
	// Anonymous access sends no header at all: an empty Basic pair would be
	// read by the server as a credential and rejected.
	if c.cfg.Username != "" || c.cfg.Password != "" {
		pair := c.cfg.Username + ":" + c.cfg.Password
		req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(pair)))
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("surrealdb: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("surrealdb: read response: %w", err)
	}
	if len(body) > maxResponseBytes {
		return nil, fmt.Errorf("surrealdb: response exceeds %d bytes", maxResponseBytes)
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, fmt.Errorf("surrealdb: authentication failed: the server rejected the credentials (HTTP %d %s)",
			resp.StatusCode, http.StatusText(resp.StatusCode))
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("surrealdb: HTTP %d %s: %s", resp.StatusCode, http.StatusText(resp.StatusCode), snippet(body))
	}

	var items []responseItem
	if err := json.Unmarshal(body, &items); err != nil {
		return nil, fmt.Errorf("surrealdb: decode response: %w", err)
	}
	if len(items) == 0 {
		return nil, errors.New("surrealdb: the server returned no statement result")
	}
	if item := items[0]; !strings.EqualFold(strings.TrimSpace(item.Status), "OK") {
		return nil, errors.New(item.message())
	}
	return buildRows(items[0].Result)
}

// responseItem is one entry of the /sql response array.
type responseItem struct {
	Status string          `json:"status"`
	Result json.RawMessage `json:"result"`
}

// message renders a failed statement's result. SurrealDB answers with a string,
// which is used verbatim so the caller sees the server's own wording.
func (item responseItem) message() string {
	var text string
	if err := json.Unmarshal(item.Result, &text); err == nil {
		return text
	}
	return snippet(item.Result)
}

// snippet shortens a body for an error message.
func snippet(raw []byte) string {
	text := strings.TrimSpace(string(raw))
	const limit = 300
	if len(text) > limit {
		return text[:limit] + "…"
	}
	return text
}

// buildRows turns a statement result into rows. SurrealDB answers with an array
// of documents, a single document, or a scalar; all three produce a result set.
func buildRows(raw json.RawMessage) (driver.Rows, error) {
	value, err := decodeResult(raw)
	if err != nil {
		return nil, err
	}
	switch v := value.(type) {
	case []any:
		return rowsFromArray(v), nil
	case nil:
		// RETURN NONE: a scalar result with nothing in it.
		return rowsFromValue(nil), nil
	default:
		return rowsFromValue(v), nil
	}
}

// orderedObject is a decoded JSON object that remembers the server's key order.
// Document keys differ from row to row, and the column union is defined as first
// appearance, so the order cannot be left to map iteration.
type orderedObject struct {
	keys   []string
	values map[string]any
}

// decodeResult decodes a result value with numbers kept as json.Number.
func decodeResult(raw json.RawMessage) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("surrealdb: decode result: %w", err)
	}
	return decodeContainer(dec, tok)
}

// decodeContainer reads the value whose first token has been consumed.
func decodeContainer(dec *json.Decoder, tok json.Token) (any, error) {
	delim, ok := tok.(json.Delim)
	if !ok {
		return tok, nil
	}
	switch delim {
	case '{':
		obj := &orderedObject{values: make(map[string]any)}
		for dec.More() {
			keyTok, err := dec.Token()
			if err != nil {
				return nil, fmt.Errorf("surrealdb: decode result: %w", err)
			}
			key, _ := keyTok.(string)
			var value any
			if err := dec.Decode(&value); err != nil {
				return nil, fmt.Errorf("surrealdb: decode result: %w", err)
			}
			obj.keys = append(obj.keys, key)
			obj.values[key] = value
		}
		if _, err := dec.Token(); err != nil {
			return nil, fmt.Errorf("surrealdb: decode result: %w", err)
		}
		return obj, nil
	case '[':
		return decodeArray(dec)
	default:
		return nil, fmt.Errorf("surrealdb: unexpected JSON delimiter %q in the statement result", delim)
	}
}

// decodeArray reads the rows of a statement result. Only a row keeps its key
// order; values inside a row, and rows that are arrays themselves, are decoded
// plainly so the value layer sees ordinary maps and slices.
func decodeArray(dec *json.Decoder) ([]any, error) {
	out := make([]any, 0)
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("surrealdb: decode result: %w", err)
		}
		if delim, ok := tok.(json.Delim); ok {
			switch delim {
			case '{':
				obj, err := decodeContainer(dec, tok)
				if err != nil {
					return nil, err
				}
				out = append(out, obj)
			case '[':
				arr := make([]any, 0)
				for dec.More() {
					var value any
					if err := dec.Decode(&value); err != nil {
						return nil, fmt.Errorf("surrealdb: decode result: %w", err)
					}
					arr = append(arr, value)
				}
				if _, err := dec.Token(); err != nil {
					return nil, fmt.Errorf("surrealdb: decode result: %w", err)
				}
				out = append(out, arr)
			}
			continue
		}
		out = append(out, tok)
	}
	if _, err := dec.Token(); err != nil {
		return nil, fmt.Errorf("surrealdb: decode result: %w", err)
	}
	return out, nil
}

// rowsFromArray builds the column union of a document array.
//
// A result whose elements are not all documents is a list of values (SurrealQL's
// SELECT VALUE ...), so it becomes one column named value instead of pretending
// the scalars are columns.
func rowsFromArray(items []any) driver.Rows {
	allObjects := true
	for _, item := range items {
		if _, ok := item.(*orderedObject); !ok {
			allObjects = false
			break
		}
	}
	if !allObjects {
		rows := make([][]driver.Value, 0, len(items))
		for _, item := range items {
			rows = append(rows, []driver.Value{item})
		}
		return &resultRows{columns: []string{"value"}, types: []string{labelColumn(rows, 0)}, values: rows}
	}

	columns := make([]string, 0)
	index := make(map[string]int)
	for _, item := range items {
		obj := item.(*orderedObject)
		for _, key := range obj.keys {
			if _, ok := index[key]; ok {
				continue
			}
			index[key] = len(columns)
			columns = append(columns, key)
		}
	}
	rows := make([][]driver.Value, 0, len(items))
	for _, item := range items {
		obj := item.(*orderedObject)
		row := make([]driver.Value, len(columns))
		for i, name := range columns {
			// A document is schema-free: a key missing from this row is JSON
			// null, not a shifted column.
			row[i] = obj.values[name]
		}
		rows = append(rows, row)
	}
	types := make([]string, len(columns))
	for i := range columns {
		types[i] = labelColumn(rows, i)
	}
	return &resultRows{columns: columns, types: types, values: rows}
}

// rowsFromValue builds the single-row result of a scalar or single document.
func rowsFromValue(value any) driver.Rows {
	if obj, ok := value.(*orderedObject); ok {
		columns := obj.keys
		row := make([]driver.Value, len(columns))
		for i, name := range columns {
			row[i] = obj.values[name]
		}
		rows := [][]driver.Value{row}
		types := make([]string, len(columns))
		for i := range columns {
			types[i] = labelColumn(rows, i)
		}
		return &resultRows{columns: columns, types: types, values: rows}
	}
	rows := [][]driver.Value{{value}}
	return &resultRows{columns: []string{"value"}, types: []string{labelColumn(rows, 0)}, values: rows}
}

// labelColumn names a column from its first non-null value. SurrealDB has no
// column types, so the label is the value's JSON shape.
func labelColumn(rows [][]driver.Value, index int) string {
	for _, row := range rows {
		if index >= len(row) || row[index] == nil {
			continue
		}
		return typeLabel(row[index])
	}
	return typeAny
}

// JSON shape labels reported as the declared column type.
const (
	typeAny     = "any"
	typeObject  = "object"
	typeArray   = "array"
	typeNumber  = "number"
	typeString  = "string"
	typeBoolean = "boolean"
)

// typeLabel maps a decoded value onto its coarse JSON shape.
func typeLabel(value any) string {
	switch value.(type) {
	case nil:
		return "null"
	case *orderedObject, map[string]any:
		return typeObject
	case []any:
		return typeArray
	case json.Number:
		return typeNumber
	case string:
		return typeString
	case bool:
		return typeBoolean
	default:
		return typeAny
	}
}

// resultRows is the driver.Rows implementation. Every row is already decoded;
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

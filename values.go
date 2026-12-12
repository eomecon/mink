package mink

import (
	"bytes"
	"database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// EncodingBase64 is the Cols encoding marker for binary columns.
const EncodingBase64 = "base64"

// EncodingJSON is the Cols encoding marker for nested column types
// (array, map and tuple). The value is compact JSON text: a structured shape
// is more useful to a caller than re-implementing a server's text escaping.
const EncodingJSON = "json"

// Layouts for date and time values a driver hands back as time.Time. A plain
// timestamp carries no zone, so its layout has no suffix; a zoned instant keeps
// whatever offset its value carries.
const (
	dateLayout      = "2006-01-02"
	timestampLayout = "2006-01-02T15:04:05.999999999"
)

// NormalizeValue renders a driver value the way the output contract requires:
// numbers become strings (so 2^63-1, uint64's upper half and decimals survive
// untouched), binary data becomes Base64, and everything else stays JSON
// friendly.
//
// It returns the value to store and the column encoding that must be reported
// in Cols[2]. current is the encoding already known for the column.
//
// A []byte value is kept as text unless the column is already marked binary:
// MySQL's text protocol returns DECIMAL, DATETIME and JSON columns as []byte,
// and re-encoding those would destroy the server's exact bytes. When no
// encoding is known yet, invalid UTF-8 or an embedded NUL marks the column
// binary.
//
// NormalizeValue treats every time.Time as an absolute instant and renders it
// in UTC. Callers that know the declared column type use NormalizeColumnValue,
// which can keep a date or a zone-less timestamp in the shape its type implies.
func NormalizeValue(v any, current string) (any, string) {
	return NormalizeColumnValue(v, "", TimeHintUTC, current)
}

// NormalizeColumnValue is NormalizeValue with the column's declared type and
// the driver's TimeHint available. Drivers disagree about which Go types
// represent a column: PostgreSQL's stdlib adapter returns date, timestamp and
// timestamptz columns as time.Time, while a column type a database does not
// enforce (SQLite) says nothing reliable about the value.
//
// The hint decides whether the declared type may shape a time.Time at all.
// TimeHintUTC ignores the name: every time becomes an RFC3339Nano instant in
// UTC, which is what SQLite needs and what MySQL always had.
func NormalizeColumnValue(v any, declaredType string, hint TimeHint, current string) (any, string) {
	return NormalizeColumnValueWithShape(v, declaredType, ValueShape{TimeHint: hint}, current)
}

// NormalizeColumnValueWithShape is NormalizeColumnValue plus the driver's full
// ValueShape: declared date-only types and the nested-type predicate. The core
// uses it for every value; drivers use it in tests to prove a shape without a
// live server.
func NormalizeColumnValueWithShape(v any, declaredType string, shape ValueShape, current string) (any, string) {
	return normalizeColumnValue(v, declaredType, shape, current, 0)
}

func normalizeColumnValue(v any, declaredType string, shape ValueShape, current string, depth int) (any, string) {
	if v == nil {
		return nil, current
	}
	// A structured column type wins over the Go shape: an array of uint8 is a
	// []byte, indistinguishable from a binary blob by type alone. The driver's
	// predicate names those columns so they become JSON instead of Base64.
	if shape.NestedType != nil && shape.NestedType(declaredType) {
		return marshalNested(v)
	}
	switch x := v.(type) {
	case int:
		return strconv.Itoa(x), current
	case int8:
		return strconv.FormatInt(int64(x), 10), current
	case int16:
		return strconv.FormatInt(int64(x), 10), current
	case int32:
		return strconv.FormatInt(int64(x), 10), current
	case int64:
		return strconv.FormatInt(x, 10), current
	case uint:
		return strconv.FormatUint(uint64(x), 10), current
	case uint8:
		return strconv.FormatUint(uint64(x), 10), current
	case uint16:
		return strconv.FormatUint(uint64(x), 10), current
	case uint32:
		return strconv.FormatUint(uint64(x), 10), current
	case uint64:
		// Never through float64: 18446744073709551615 needs all 20 digits.
		return strconv.FormatUint(x, 10), current
	case float32:
		return strconv.FormatFloat(float64(x), 'g', -1, 32), current
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64), current
	case bool:
		return strconv.FormatBool(x), current
	case big.Int:
		return x.String(), current
	case *big.Int:
		if x == nil {
			return nil, current
		}
		return x.String(), current
	case []byte:
		if current == EncodingBase64 || !isText(x) {
			return base64.StdEncoding.EncodeToString(x), EncodingBase64
		}
		return string(x), current
	case string:
		return x, current
	case json.Number:
		// A driver that decodes JSON with UseNumber hands numbers over as
		// their exact source text. That is the only way a 64-bit integer and
		// a decimal arrive without a float64 round trip.
		return x.String(), current
	case time.Time:
		return formatTime(x, declaredType, shape), current
	case driver.Valuer:
		// Some drivers hand back a value type instead of a driver.Value.
		// pgtype.Numeric and shopspring decimal.Decimal are the important
		// cases: Value() is the exact decimal text, including NaN and
		// Infinity, so the number never passes through float64. Depth bounds a
		// Valuer that returns itself.
		if depth < 2 {
			if value, ok := valuerValue(x); ok {
				return normalizeColumnValue(value, declaredType, shape, current, depth+1)
			}
		}
		return fmt.Sprint(x), current
	default:
		return fmt.Sprint(x), current
	}
}

// marshalNested renders a structured value as compact JSON text and marks the
// column with EncodingJSON.
func marshalNested(v any) (any, string) {
	raw, err := json.Marshal(jsonValue(v))
	if err != nil {
		// Keep the envelope printable rather than failing the whole statement
		// over one value the standard encoder cannot represent.
		return fmt.Sprint(v), EncodingJSON
	}
	return string(raw), EncodingJSON
}

// jsonValue converts a driver value into something encoding/json renders
// faithfully. Plain []byte is the one trap: encoding/json writes it as Base64,
// but inside an array or map it is a list of numbers. Map keys become strings
// because JSON objects only have string keys. Non-finite floats become their
// text so the document stays valid JSON.
func jsonValue(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano)
	case []byte:
		return byteArray(x)
	case big.Int:
		return x.String()
	case *big.Int:
		if x == nil {
			return nil
		}
		return x.String()
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return strconv.FormatFloat(x, 'g', -1, 64)
		}
		return x
	case float32:
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return strconv.FormatFloat(float64(x), 'g', -1, 32)
		}
		return x
	case driver.Valuer:
		if value, ok := valuerValue(x); ok {
			return jsonValue(value)
		}
		return fmt.Sprint(x)
	}

	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface:
		if rv.IsNil() {
			return nil
		}
		return jsonValue(rv.Elem().Interface())
	case reflect.Slice:
		// A named byte slice with a String method (net.IP) is text, not a list
		// of octets.
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			if s, ok := v.(fmt.Stringer); ok {
				return s.String()
			}
		}
		return reflectArray(rv)
	case reflect.Array:
		return reflectArray(rv)
	case reflect.Map:
		out := make(map[string]any, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			out[fmt.Sprint(iter.Key().Interface())] = jsonValue(iter.Value().Interface())
		}
		return out
	default:
		return v
	}
}

// reflectArray converts a slice or array into []any recursively.
func reflectArray(rv reflect.Value) []any {
	out := make([]any, rv.Len())
	for i := range out {
		out[i] = jsonValue(rv.Index(i).Interface())
	}
	return out
}

// byteArray renders bytes as JSON numbers, not encoding/json's Base64.
func byteArray(raw []byte) []any {
	out := make([]any, len(raw))
	for i, b := range raw {
		out[i] = b
	}
	return out
}

// formatTime renders a time.Time in the shape the driver's rules allow.
//
// A date-only declared type keeps only the calendar date, in the zone the value
// carries: a date has no instant to convert. TimeHintUTC otherwise ignores the
// declared type and prints the instant in UTC. With TimeHintDeclared, DATE
// keeps only the date and TIMESTAMP keeps the wall clock with no zone suffix;
// every other type, TIMESTAMPTZ included, is an instant and therefore ends in
// "Z".
func formatTime(t time.Time, declaredType string, shape ValueShape) string {
	if isDateType(declaredType, shape.DateTypes) {
		return t.Format(dateLayout)
	}
	if shape.TimeHint == TimeHintDeclared {
		switch strings.ToUpper(strings.TrimSpace(declaredType)) {
		case "DATE":
			return t.Format(dateLayout)
		case "TIMESTAMP":
			return t.Format(timestampLayout)
		}
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// isDateType reports whether declaredType names a calendar-date type, ignoring
// case because drivers and servers disagree about capitalization.
func isDateType(declaredType string, dateTypes []string) bool {
	declaredType = strings.TrimSpace(declaredType)
	if declaredType == "" {
		return false
	}
	for _, name := range dateTypes {
		if strings.EqualFold(strings.TrimSpace(name), declaredType) {
			return true
		}
	}
	return false
}

// valuerValue calls a driver.Valuer, guarding against a nil pointer receiver
// that would panic inside the driver's method.
func valuerValue(v any) (any, bool) {
	rv := reflect.ValueOf(v)
	if !rv.IsValid() || (rv.Kind() == reflect.Pointer && rv.IsNil()) {
		return nil, false
	}
	value, err := v.(driver.Valuer).Value()
	if err != nil {
		return nil, false
	}
	return value, true
}

// ColumnTypeName returns the declared type to report for a column. The driver's
// name wins; when it is empty (expression columns), a sample value supplies a
// label so the envelope never carries an unnamed type.
func ColumnTypeName(declared string, sample any) string {
	if t := strings.TrimSpace(declared); t != "" {
		return t
	}
	switch x := sample.(type) {
	case int64, uint64:
		return "INTEGER"
	case float64:
		return "REAL"
	case bool:
		return "BOOLEAN"
	case string:
		return "TEXT"
	case []byte:
		if isText(x) {
			return "TEXT"
		}
		return "BLOB"
	case time.Time:
		return "TIMESTAMP"
	default:
		return ""
	}
}

// ColumnEncoding returns the encoding marker for a column: EncodingBase64 for
// binary columns, empty otherwise. The declared type decides; a sample value
// decides only when the driver declared no type.
//
// A string value keeps a declared binary type from being marked Base64:
// PostgreSQL's bit columns are declared BIT but arrive as "101", while MySQL's
// BIT arrives as raw bytes. Encoding is a property of the value, not just the
// name.
func ColumnEncoding(declared string, sample any) string {
	return ColumnEncodingWithShape(declared, sample, ValueShape{})
}

// ColumnEncodingWithShape is ColumnEncoding plus the driver's shape rules: a
// nested declared type is marked EncodingJSON even when every row is NULL, so
// the marker never depends on which rows a preview happened to include.
func ColumnEncodingWithShape(declared string, sample any, shape ValueShape) string {
	if shape.NestedType != nil && shape.NestedType(declared) {
		return EncodingJSON
	}
	if isBinaryType(declared) {
		if _, text := sample.(string); text {
			return ""
		}
		return EncodingBase64
	}
	if strings.TrimSpace(declared) == "" {
		if b, ok := sample.([]byte); ok && !isText(b) {
			return EncodingBase64
		}
	}
	return ""
}

// isText reports whether raw bytes are safe to hand out as a JSON string.
func isText(raw []byte) bool {
	return utf8.Valid(raw) && bytes.IndexByte(raw, 0) < 0
}

// isBinaryType reports whether a declared column type is binary, so it should
// be encoded as Base64 even when the preview contains no rows.
func isBinaryType(declaredType string) bool {
	t := strings.ToUpper(strings.TrimSpace(declaredType))
	if t == "" {
		return false
	}
	// BLOB covers TINYBLOB/MEDIUMBLOB/LONGBLOB; BINARY covers VARBINARY.
	// BYTEA is PostgreSQL's binary column type.
	if strings.Contains(t, "BLOB") || strings.Contains(t, "BINARY") || t == "BYTEA" {
		return true
	}
	// BIT columns carry bit fields, which drivers hand back as raw bytes.
	return t == "BIT" || strings.HasPrefix(t, "BIT(")
}

// columnName keeps duplicate column names distinguishable instead of silently
// dropping or renaming without a trace: the second "id" becomes "id#2".
func columnName(raw string, seen map[string]int) string {
	name := strings.TrimSpace(raw)
	if name == "" {
		name = "column"
	}
	seen[name]++
	if seen[name] == 1 {
		return name
	}
	return name + "#" + strconv.Itoa(seen[name])
}

var returningRE = regexp.MustCompile(`(?i)\b(returning|output)\b`)

// IsQuery reports whether a statement is expected to produce a result set.
//
// The core has to choose between Query and Exec before touching the database,
// so it classifies by leading keyword. Data-modifying statements are treated as
// queries only when they carry a RETURNING clause.
func IsQuery(sqlText string) bool {
	kw := firstKeyword(stripLeadingComments(sqlText))
	switch kw {
	case "insert", "update", "delete", "replace", "merge":
		// These are the statements that may carry a RETURNING / OUTPUT clause,
		// which turns them into a result set. Everything else is decided by
		// writeKeywords.
		return returningRE.MatchString(sqlText)
	case "begin":
		// BEGIN TRANSACTION / BEGIN TRAN is a write; BEGIN ... END is a block
		// that may contain SELECT, so treat it as a query.
		second := secondKeyword(sqlText)
		return second != "transaction" && second != "tran"
	}
	return !writeKeywords[kw]
}

// writeKeywords lists the leading keywords of statements that change data or
// schema and therefore answer with an affected-row count instead of a result
// set. The list is deliberately the *small* side: anything not listed is read
// as a query, so SHOW, DESC, DESCRIBE, HELP, EXPLAIN, TABLE, CALL, EXECUTE and
// engine-specific inspection statements keep their rows. A keyword missing here
// costs an "affected" result that carries no rows — the reverse (listing a read
// statement) silently throws the rows away, which is what happened to SHOW.
var writeKeywords = map[string]bool{
	"insert": true, "update": true, "delete": true, "replace": true, "merge": true,
	"create": true, "drop": true, "alter": true, "truncate": true,
	"grant": true, "revoke": true, "set": true, "reset": true,
	"begin": true, "start": true, "commit": true, "rollback": true,
	"savepoint": true, "release": true,
	"analyze": true, "vacuum": true, "reindex": true, "cluster": true,
	"refresh": true, "checkpoint": true, "optimize": true, "repair": true,
	"flush": true, "purge": true, "kill": true, "shutdown": true,
	"attach": true, "detach": true, "use": true,
	"lock": true, "unlock": true, "comment": true,
	"copy": true, "load": true, "import": true, "export": true,
	"declare": true, "prepare": true, "deallocate": true, "discard": true,
	"do": true, "reassign": true, "listen": true, "notify": true, "unlisten": true,
	"install": true, "uninstall": true,
}

// stripLeadingComments removes whitespace and leading SQL comments so the first
// keyword can be read.
func stripLeadingComments(sqlText string) string {
	s := strings.TrimSpace(sqlText)
	for {
		switch {
		case strings.HasPrefix(s, "--"):
			if i := strings.IndexByte(s, '\n'); i >= 0 {
				s = strings.TrimSpace(s[i+1:])
				continue
			}
			return ""
		case strings.HasPrefix(s, "/*"):
			if i := strings.Index(s, "*/"); i >= 0 {
				s = strings.TrimSpace(s[i+2:])
				continue
			}
			return ""
		default:
			return s
		}
	}
}

// firstKeyword returns the leading keyword in lower case.
func firstKeyword(s string) string {
	end := 0
	for end < len(s) {
		c := s[end]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' {
			end++
			continue
		}
		break
	}
	return strings.ToLower(s[:end])
}

// secondKeyword returns the second keyword in lower case, skipping the first
// keyword and any whitespace between them. Returns "" if there is no second
// keyword.
func secondKeyword(sqlText string) string {
	s := stripLeadingComments(sqlText)
	// Skip the first keyword.
	i := 0
	for i < len(s) {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' {
			i++
			continue
		}
		break
	}
	// Skip whitespace between keywords.
	for i < len(s) {
		c := s[i]
		if c == ' ' || c == '	' || c == '\n' || c == '\r' {
			i++
			continue
		}
		break
	}
	if i >= len(s) {
		return ""
	}
	return firstKeyword(s[i:])
}

package mink

import (
	"bytes"
	"database/sql/driver"
	"encoding/base64"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// EncodingBase64 is the Cols encoding marker for binary columns.
const EncodingBase64 = "base64"

// Layouts for the date and time types PostgreSQL hands back as time.Time.
// A plain timestamp carries no zone, so its layout has no suffix; a
// timestamptz keeps whatever offset its value carries.
const (
	dateLayout      = "2006-01-02"
	timestampLayout = "2006-01-02T15:04:05.999999999"
)

// NormalizeValue renders a driver value the way the output contract requires:
// numbers become strings (so 2^63-1 and decimals survive untouched), binary
// data becomes Base64, and everything else stays JSON friendly.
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
	return normalizeColumnValue(v, declaredType, hint, current, 0)
}

func normalizeColumnValue(v any, declaredType string, hint TimeHint, current string, depth int) (any, string) {
	switch x := v.(type) {
	case nil:
		return nil, current
	case int64:
		return strconv.FormatInt(x, 10), current
	case uint64:
		return strconv.FormatUint(x, 10), current
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64), current
	case bool:
		return strconv.FormatBool(x), current
	case []byte:
		if current == EncodingBase64 || !isText(x) {
			return base64.StdEncoding.EncodeToString(x), EncodingBase64
		}
		return string(x), current
	case string:
		return x, current
	case time.Time:
		return formatTime(x, declaredType, hint), current
	case driver.Valuer:
		// Some drivers hand back a value type instead of a driver.Value.
		// pgtype.Numeric is the important case: its Value() is the exact
		// decimal text, including NaN and Infinity, so the number never
		// passes through float64. Depth bounds a Valuer that returns itself.
		if depth < 2 {
			if value, ok := valuerValue(x); ok {
				return normalizeColumnValue(value, declaredType, hint, current, depth+1)
			}
		}
		return fmt.Sprint(x), current
	default:
		return fmt.Sprint(x), current
	}
}

// formatTime renders a time.Time in the shape the driver's hint allows.
//
// TimeHintUTC ignores the declared type and prints the instant in UTC. With
// TimeHintDeclared, DATE keeps only the date and TIMESTAMP keeps the wall
// clock with no zone suffix; every other type, TIMESTAMPTZ included, is an
// instant and therefore ends in "Z".
func formatTime(t time.Time, declaredType string, hint TimeHint) string {
	if hint == TimeHintDeclared {
		switch strings.ToUpper(strings.TrimSpace(declaredType)) {
		case "DATE":
			return t.Format(dateLayout)
		case "TIMESTAMP":
			return t.Format(timestampLayout)
		}
	}
	return t.UTC().Format(time.RFC3339Nano)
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

var returningRE = regexp.MustCompile(`(?i)\breturning\b`)

// IsQuery reports whether a statement is expected to produce a result set.
//
// The core has to choose between Query and Exec before touching the database,
// so it classifies by leading keyword. Data-modifying statements are treated as
// queries only when they carry a RETURNING clause.
func IsQuery(sqlText string) bool {
	kw := firstKeyword(stripLeadingComments(sqlText))
	switch kw {
	case "select", "with", "values", "pragma", "explain", "table":
		return true
	case "insert", "update", "delete", "replace":
		return returningRE.MatchString(sqlText)
	default:
		return false
	}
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

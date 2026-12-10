package mink

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// EncodingBase64 is the Cols encoding marker for binary columns.
const EncodingBase64 = "base64"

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
func NormalizeValue(v any, current string) (any, string) {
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
		return x.UTC().Format(time.RFC3339Nano), current
	default:
		return fmt.Sprint(x), current
	}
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
func ColumnEncoding(declared string, sample any) string {
	if isBinaryType(declared) {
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
	if strings.Contains(t, "BLOB") || strings.Contains(t, "BINARY") {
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

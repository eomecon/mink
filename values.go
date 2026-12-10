package mink

import (
	"encoding/base64"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// EncodingBase64 is the Cols encoding marker for binary columns.
const EncodingBase64 = "base64"

// NormalizeValue renders a driver value the way the output contract requires:
// numbers become strings (so 2^63-1 and decimals survive untouched), binary
// data becomes Base64, and everything else stays JSON friendly.
//
// It returns the value to store and the column encoding that must be reported
// in Cols[2]. current is the encoding already known for the column.
func NormalizeValue(v any, current string) (any, string) {
	switch x := v.(type) {
	case nil:
		return nil, current
	case int64:
		return strconv.FormatInt(x, 10), current
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64), current
	case bool:
		return strconv.FormatBool(x), current
	case []byte:
		return base64.StdEncoding.EncodeToString(x), EncodingBase64
	case string:
		return x, current
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano), current
	default:
		return fmt.Sprint(x), current
	}
}

// isBinaryType reports whether a declared column type should be encoded as
// Base64 even when the preview happens to contain no rows.
func isBinaryType(declaredType string) bool {
	return strings.Contains(strings.ToUpper(declaredType), "BLOB")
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

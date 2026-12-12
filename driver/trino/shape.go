package trino

import (
	"database/sql/driver"
	"strings"
	"time"

	trinoclient "github.com/trinodb/trino-go-client/trino"
)

// Layouts for the values this package renders itself. They match the core's
// own TIME layout, so Trino's time of day reads like PostgreSQL's.
const (
	timeLayout      = "15:04:05.999999999"
	timeOfDayLayout = "15:04:05.999999999-07:00"
)

// Type names the Trino client reports for the values that need shaping. Its
// DatabaseTypeName is the server's raw type in upper case; type parameters
// (varchar(255), decimal(38,9), timestamp(3)) go to ColumnTypeLength and
// ColumnTypePrecisionScale instead.
const (
	typeTime           = "TIME"
	typeTimeWithZone   = "TIME WITH TIME ZONE"
	typeDate           = "DATE"
	typeTimestamp      = "TIMESTAMP"
	typeTimestampZoned = "TIMESTAMP WITH TIME ZONE"
)

// NestedType reports whether a declared column type holds a structured value
// (ARRAY, MAP or ROW), which the core renders as compact JSON text. The client
// reports those by their full type, with ROW field names in their original
// case, so the check is on the prefix only.
func NestedType(declaredType string) bool {
	t := strings.ToUpper(strings.TrimSpace(declaredType))
	return strings.HasPrefix(t, "ARRAY(") || strings.HasPrefix(t, "MAP(") || strings.HasPrefix(t, "ROW(")
}

// shape converts one value the Trino client produced into the Go shape the
// core renders faithfully. declared is the client's DatabaseTypeName.
//
// Two conversions happen here:
//
//   - TIME and TIME WITH TIME ZONE arrive as a time.Time anchored to a year
//     the server never sent, which the core would print as an instant. They
//     leave as a time of day, with the zone offset when the value has one.
//   - ROW arrives as the client's trino.Row, a struct with unexported fields
//     that encoding/json renders as an empty object. It becomes a JSON object
//     keyed by field name, recursively, so a row nested in an array or a map
//     is shaped too.
//
// DATE and TIMESTAMP are left to the core: with TimeHintDeclared it keeps a
// date as a date and a zone-less timestamp as a wall clock.
func shape(v driver.Value, declared string) driver.Value {
	switch x := v.(type) {
	case time.Time:
		switch declared {
		case typeTime:
			return x.Format(timeLayout)
		case typeTimeWithZone:
			// Trino's TIME WITH TIME ZONE is a time of day with an offset,
			// not an instant: keep both, and do not invent a date.
			return x.Format(timeOfDayLayout)
		}
		return x
	case trinoclient.Row:
		return rowValue(x)
	case []any:
		return shapeNested(x)
	case map[string]any:
		return shapeNestedMap(x)
	}
	return v
}

// rowValue renders a ROW as a JSON object. Field order is lost because JSON
// objects have none; the client names anonymous fields field0, field1.
func rowValue(row trinoclient.Row) map[string]any {
	if !row.Valid {
		return nil
	}
	out := make(map[string]any, row.Len())
	for i := 0; i < row.Len(); i++ {
		out[row.Name(i)] = nestedValue(row.Value(i))
	}
	return out
}

// shapeNested copies an array with every nested ROW converted. Any other
// element is left as decoded, which the core's JSON encoder handles.
func shapeNested(values []any) []any {
	out := make([]any, len(values))
	for i, v := range values {
		out[i] = nestedValue(v)
	}
	return out
}

// shapeNestedMap copies a map with every nested ROW converted.
func shapeNestedMap(values map[string]any) map[string]any {
	out := make(map[string]any, len(values))
	for k, v := range values {
		out[k] = nestedValue(v)
	}
	return out
}

// nestedValue converts a value inside a structured column.
func nestedValue(v any) any {
	switch x := v.(type) {
	case trinoclient.Row:
		return rowValue(x)
	case []any:
		return shapeNested(x)
	case map[string]any:
		return shapeNestedMap(x)
	}
	return v
}

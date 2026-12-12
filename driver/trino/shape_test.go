package trino

import (
	"reflect"
	"testing"
	"time"
)

// TestNestedType checks the predicate on the names the client reports: a
// container is named by its full type, everything else by its raw type.
func TestNestedType(t *testing.T) {
	cases := map[string]bool{
		"ARRAY(INTEGER)":                     true,
		"array(integer)":                     true,
		"MAP(VARCHAR,INTEGER)":               true,
		"ROW(a INTEGER, b VARCHAR)":          true,
		"ARRAY(MAP(VARCHAR,ROW(a INTEGER)))": true,
		"BIGINT":                             false,
		"VARBINARY":                          false,
		"VARCHAR":                            false,
		"TIMESTAMP WITH TIME ZONE":           false,
		"":                                   false,
	}
	for declared, want := range cases {
		if got := NestedType(declared); got != want {
			t.Errorf("NestedType(%q) = %v, want %v", declared, got, want)
		}
	}
}

// TestShapeTime keeps a time of day from being reported as an instant: TIME has
// no date, and TIME WITH TIME ZONE is a clock reading with an offset, not an
// instant. DATE and TIMESTAMP are left for the core, which renders them by
// declared type.
func TestShapeTime(t *testing.T) {
	plus2 := time.FixedZone("", 2*3600)
	clock := time.Date(2026, 12, 11, 13, 4, 5, 123456700, plus2)
	date := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	stamp := time.Date(2026, 12, 11, 13, 4, 5, 123000000, time.UTC)

	cases := []struct {
		declared string
		value    time.Time
		want     any
	}{
		{"TIME", clock, "13:04:05.1234567"},
		{"TIME WITH TIME ZONE", clock, "13:04:05.1234567+02:00"},
		{"DATE", date, date},
		{"TIMESTAMP", stamp, stamp},
		{"TIMESTAMP WITH TIME ZONE", stamp, stamp},
	}
	for _, tc := range cases {
		if got := shape(tc.value, tc.declared); got != tc.want {
			t.Errorf("shape(%v, %q) = %#v, want %#v", tc.value, tc.declared, got, tc.want)
		}
	}
}

// TestShapeLeavesScalarsAlone pins that every scalar keeps the shape the client
// decoded into, which is what the core renders faithfully on its own.
func TestShapeLeavesScalarsAlone(t *testing.T) {
	values := []any{int64(-9223372036854775808), float64(1.5), "123.450000000", true, []byte{0, 0xff}}
	for _, v := range values {
		if got := shape(v, "BIGINT"); !reflect.DeepEqual(got, v) {
			t.Errorf("shape(%#v) = %#v, want it unchanged", v, got)
		}
	}
	if got := shape(nil, "VARCHAR"); got != nil {
		t.Errorf("shape(nil) = %#v, want nil", got)
	}
}

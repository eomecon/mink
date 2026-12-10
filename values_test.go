package mink_test

import (
	"database/sql/driver"
	"encoding/base64"
	"fmt"
	"os"
	osexec "os/exec"
	"strings"
	"testing"
	"time"

	"github.com/eomecon/mink"
)

// TestNormalizeValue pins how a driver value reaches the envelope. MySQL's text
// protocol hands back DECIMAL, DATETIME and BLOB alike as []byte, so the column
// encoding, not the Go type alone, decides what happens to the bytes.
func TestNormalizeValue(t *testing.T) {
	binary := []byte{0x00, 0xff, 0x10}
	blobCase := base64.StdEncoding.EncodeToString(binary)

	cases := []struct {
		name    string
		value   any
		current string
		want    any
		enc     string
	}{
		{"nil", nil, "", nil, ""},
		{"int64", int64(9223372036854775807), "", "9223372036854775807", ""},
		{"uint64", uint64(18446744073709551615), "", "18446744073709551615", ""},
		{"float", 1.25, "", "1.25", ""},
		{"bool", true, "", "true", ""},
		{"decimal bytes stay text", []byte("1.25"), "", "1.25", ""},
		{"datetime bytes stay text", []byte("2024-01-02 03:04:05"), "", "2024-01-02 03:04:05", ""},
		{"json bytes stay text", []byte(`{"a":1}`), "", `{"a":1}`, ""},
		{"declared binary", []byte("abc"), mink.EncodingBase64, "YWJj", mink.EncodingBase64},
		{"sniffed binary", binary, "", blobCase, mink.EncodingBase64},
		{"string", "text", "", "text", ""},
		{"time", time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC), "", "2024-01-02T03:04:05Z", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, enc := mink.NormalizeValue(tc.value, tc.current)
			if got != tc.want || enc != tc.enc {
				t.Errorf("NormalizeValue(%#v, %q) = %#v, %q; want %#v, %q", tc.value, tc.current, got, enc, tc.want, tc.enc)
			}
		})
	}
}

// TestNormalizeColumnValue pins the hint-driven rendering. PostgreSQL hands
// date, timestamp and timestamptz columns back as time.Time and opts into
// TimeHintDeclared, so the declared name shapes the value there. With
// TimeHintUTC the name is ignored and every instant keeps its "Z", which is
// what SQLite needs: its column types are not enforced.
func TestNormalizeColumnValue(t *testing.T) {
	plus8 := time.FixedZone("+08", 8*3600)
	cases := []struct {
		name     string
		value    any
		declared string
		hint     mink.TimeHint
		want     string
	}{
		{"date", time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC), "DATE", mink.TimeHintDeclared, "2024-01-02"},
		{"timestamp", time.Date(2024, 1, 2, 3, 4, 5, 123456789, time.UTC), "TIMESTAMP", mink.TimeHintDeclared, "2024-01-02T03:04:05.123456789"},
		{"timestamptz plus8", time.Date(2024, 1, 2, 3, 4, 5, 0, plus8), "TIMESTAMPTZ", mink.TimeHintDeclared, "2024-01-01T19:04:05Z"},
		{"timestamptz utc", time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC), "TIMESTAMPTZ", mink.TimeHintDeclared, "2024-01-02T03:04:05Z"},
		{"timestamptz nanos", time.Date(2024, 1, 2, 3, 4, 5, 123456789, plus8), "TIMESTAMPTZ", mink.TimeHintDeclared, "2024-01-01T19:04:05.123456789Z"},
		{"sqlite timestamp ignores name", time.Date(2026, 12, 11, 5, 0, 0, 0, time.UTC), "TIMESTAMP", mink.TimeHintUTC, "2026-12-11T05:00:00Z"},
		{"sqlite datetime ignores name", time.Date(2026, 12, 11, 5, 0, 0, 0, time.UTC), "DATETIME", mink.TimeHintUTC, "2026-12-11T05:00:00Z"},
		{"sqlite date ignores name", time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC), "DATE", mink.TimeHintUTC, "2026-12-11T00:00:00Z"},
		{"undeclared keeps utc", time.Date(2024, 1, 2, 3, 4, 5, 0, plus8), "", mink.TimeHintDeclared, "2024-01-01T19:04:05Z"},
		{"mysql text untouched", []byte("2024-01-02 03:04:05"), "DATETIME", mink.TimeHintUTC, "2024-01-02 03:04:05"},
		{"mysql timestamp text untouched", []byte("2024-01-02 03:04:05"), "TIMESTAMP", mink.TimeHintUTC, "2024-01-02 03:04:05"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, enc := mink.NormalizeColumnValue(tc.value, tc.declared, tc.hint, "")
			if got != tc.want || enc != "" {
				t.Errorf("NormalizeColumnValue(%#v, %q, %v) = %#v, %q; want %q, empty", tc.value, tc.declared, tc.hint, got, enc, tc.want)
			}
		})
	}
}

// TestInstantRendersSameInEveryLocation keeps one instant byte-identical no
// matter which zone the value carries, so --full output can be hashed.
func TestInstantRendersSameInEveryLocation(t *testing.T) {
	instant := time.Date(2026, 12, 11, 5, 0, 0, 0, time.UTC)
	const want = "2026-12-11T05:00:00Z"
	locs := []*time.Location{
		time.UTC,
		time.FixedZone("+08", 8*3600),
		time.FixedZone("-05", -5*3600),
		time.Local,
	}
	for _, loc := range locs {
		got, _ := mink.NormalizeColumnValue(instant.In(loc), "TIMESTAMPTZ", mink.TimeHintDeclared, "")
		if got != want {
			t.Errorf("location %v: got %#v, want %q", loc, got, want)
		}
	}
}

// TestTimestamptzBytesDoNotDependOnProcessTimezone re-runs the rendering in a
// child test binary with TZ set to UTC and to Asia/Shanghai. time.Local is
// fixed when a process starts, so this is the only way to prove the output
// bytes do not follow the machine's zone.
func TestTimestamptzBytesDoNotDependOnProcessTimezone(t *testing.T) {
	if os.Getenv("MINK_TZ_RENDER_CHILD") == "1" {
		// One instant, expressed in whatever zone this process uses.
		instant := time.Date(2026, 12, 11, 5, 0, 0, 0, time.UTC).In(time.Local)
		got, _ := mink.NormalizeColumnValue(instant, "TIMESTAMPTZ", mink.TimeHintDeclared, "")
		fmt.Printf("MINK_RENDER=%s\n", got)
		return
	}

	const want = "2026-12-11T05:00:00Z"
	var first string
	for _, zone := range []string{"UTC", "Asia/Shanghai"} {
		cmd := osexec.Command(os.Args[0], "-test.run=^TestTimestamptzBytesDoNotDependOnProcessTimezone$")
		cmd.Env = append(os.Environ(), "MINK_TZ_RENDER_CHILD=1", "TZ="+zone)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("TZ=%s child: %v\n%s", zone, err, out)
		}
		rendered := ""
		for _, line := range strings.Split(string(out), "\n") {
			if value, ok := strings.CutPrefix(line, "MINK_RENDER="); ok {
				rendered = value
			}
		}
		if rendered != want {
			t.Errorf("TZ=%s: rendered %q, want %q", zone, rendered, want)
		}
		if first == "" {
			first = rendered
		} else if rendered != first {
			t.Errorf("TZ=%s: rendered %q, first run %q", zone, rendered, first)
		}
	}
}

// fakeValuer stands in for a driver value type such as pgtype.Numeric: the
// generic layer must ask it for its exact text instead of formatting the
// struct.
type fakeValuer struct{ text string }

func (f fakeValuer) Value() (driver.Value, error) { return f.text, nil }

// TestNormalizeValuer covers drivers that hand back a driver.Valuer.
func TestNormalizeValuer(t *testing.T) {
	got, enc := mink.NormalizeColumnValue(fakeValuer{text: "0.12345678901234567890123456789"}, "NUMERIC", mink.TimeHintDeclared, "")
	if got != "0.12345678901234567890123456789" || enc != "" {
		t.Errorf("valuer = %#v, %q", got, enc)
	}

	var nilValuer *fakeValuer
	if got, enc := mink.NormalizeColumnValue(nilValuer, "NUMERIC", mink.TimeHintDeclared, ""); got == nil || enc != "" {
		t.Errorf("nil valuer = %#v, %q; want a rendered form, not a panic", got, enc)
	}
}

// TestColumnTypeName keeps the declared type when the driver supplies one and
// labels the column from the first value when it does not.
func TestColumnTypeName(t *testing.T) {
	cases := []struct {
		declared string
		sample   any
		want     string
	}{
		{"DECIMAL", []byte("1.25"), "DECIMAL"},
		{"UNSIGNED BIGINT", []byte("18446744073709551615"), "UNSIGNED BIGINT"},
		{"DATETIME", []byte("2024-01-02 03:04:05"), "DATETIME"},
		{"", int64(1), "INTEGER"},
		{"", uint64(1), "INTEGER"},
		{"", 1.5, "REAL"},
		{"", true, "BOOLEAN"},
		{"", "text", "TEXT"},
		{"", []byte("text"), "TEXT"},
		{"", []byte{0xff}, "BLOB"},
		{"", time.Now(), "TIMESTAMP"},
		{"", nil, ""},
	}
	for _, tc := range cases {
		if got := mink.ColumnTypeName(tc.declared, tc.sample); got != tc.want {
			t.Errorf("ColumnTypeName(%q, %#v) = %q, want %q", tc.declared, tc.sample, got, tc.want)
		}
	}
}

// TestColumnEncoding keeps binary Base64 for declared binary types and for
// undeclared bytes that are not text.
func TestColumnEncoding(t *testing.T) {
	cases := []struct {
		declared string
		sample   any
		want     string
	}{
		{"BLOB", nil, mink.EncodingBase64},
		{"MEDIUMBLOB", nil, mink.EncodingBase64},
		{"BINARY", nil, mink.EncodingBase64},
		{"VARBINARY", nil, mink.EncodingBase64},
		{"BIT", nil, mink.EncodingBase64},
		{"BIT", "101", ""},
		{"BIT", []byte{0x0a}, mink.EncodingBase64},
		{"BYTEA", nil, mink.EncodingBase64},
		{"BYTEA", []byte{0x00, 0xff}, mink.EncodingBase64},
		{"DECIMAL", []byte("1.25"), ""},
		{"DATETIME", []byte("2024-01-02 03:04:05"), ""},
		{"VARCHAR", []byte("text"), ""},
		{"", []byte("text"), ""},
		{"", []byte{0x00, 0xff}, mink.EncodingBase64},
		{"", int64(1), ""},
		{"", nil, ""},
	}
	for _, tc := range cases {
		if got := mink.ColumnEncoding(tc.declared, tc.sample); got != tc.want {
			t.Errorf("ColumnEncoding(%q, %#v) = %q, want %q", tc.declared, tc.sample, got, tc.want)
		}
	}
}

// TestZeroShapeKeepsExistingEncoding pins that the shape-aware entry points are
// a superset: with no driver rules they return exactly what the original
// NormalizeColumnValue / ColumnEncoding did. MySQL, SQLite and PostgreSQL
// register no nested types and no date types, so their output cannot drift.
func TestZeroShapeKeepsExistingEncoding(t *testing.T) {
	values := []any{int64(9223372036854775807), []byte("1.25"), []byte{0x00, 0xff}, "text", time.Date(2026, 12, 11, 5, 0, 0, 0, time.UTC)}
	declared := []string{"BIGINT", "DECIMAL", "BLOB", "TEXT", "TIMESTAMP"}
	for _, hint := range []mink.TimeHint{mink.TimeHintUTC, mink.TimeHintDeclared} {
		for i, v := range values {
			got, gotEnc := mink.NormalizeColumnValueWithShape(v, declared[i], mink.ValueShape{TimeHint: hint}, "")
			want, wantEnc := mink.NormalizeColumnValue(v, declared[i], hint, "")
			if got != want || gotEnc != wantEnc {
				t.Errorf("hint %v column %d: shaped = %#v/%q, plain = %#v/%q", hint, i, got, gotEnc, want, wantEnc)
			}
		}
	}
	encCases := []struct {
		declared string
		sample   any
	}{
		{"BLOB", nil},
		{"BIT", "101"},
		{"BYTEA", []byte{0x00, 0xff}},
		{"DECIMAL", []byte("1.25")},
		{"", []byte{0xff}},
		{"", int64(1)},
	}
	for _, tc := range encCases {
		if got, want := mink.ColumnEncodingWithShape(tc.declared, tc.sample, mink.ValueShape{}), mink.ColumnEncoding(tc.declared, tc.sample); got != want {
			t.Errorf("ColumnEncodingWithShape(%q, %#v) = %q, want %q", tc.declared, tc.sample, got, want)
		}
	}
}

// TestTLSModes keeps the documented modes and the advertised list in step.
func TestTLSModes(t *testing.T) {
	want := []string{mink.TLSDisable, mink.TLSSkipVerify, mink.TLSPreferred, mink.TLSVerifyFull}
	got := mink.TLSModes()
	if len(got) != len(want) {
		t.Fatalf("TLSModes = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("TLSModes[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	if mink.DefaultTLS != mink.TLSDisable {
		t.Errorf("DefaultTLS = %q", mink.DefaultTLS)
	}
}

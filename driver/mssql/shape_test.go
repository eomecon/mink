package mssql

import (
	"bytes"
	"database/sql/driver"
	"testing"
	"time"

	"github.com/eomecon/mink"

	"github.com/microsoft/go-mssqldb"
)

// TestShape pins the Go values go-mssqldb v1.12.0 hands to database/sql, as
// read from its decoders: every date and time type is a time.Time, decimal,
// money and uniqueidentifier are raw bytes, REAL is a widened float64. Each
// value is shown with the text the core then puts in the envelope.
func TestShape(t *testing.T) {
	utc := time.UTC
	plus8 := time.FixedZone("", 8*3600)
	var guid mssql.UniqueIdentifier
	if err := guid.UnmarshalJSON([]byte(`"01234567-89AB-CDEF-0123-456789ABCDEF"`)); err != nil {
		t.Fatalf("guid: %v", err)
	}
	wire, err := guid.Value()
	if err != nil {
		t.Fatalf("guid bytes: %v", err)
	}

	cases := []struct {
		name     string
		value    driver.Value
		declared string
		want     any
	}{
		{"decimal", []byte("123.4567"), "DECIMAL", "123.4567"},
		{"decimal 38 digits", []byte("12345678901234567890.12345678901"), "DECIMAL", "12345678901234567890.12345678901"},
		{"decimal zero", []byte("42"), "DECIMAL", "42"},
		{"money", []byte("1234.5678"), "MONEY", "1234.5678"},
		{"smallmoney negative", []byte("-0.0001"), "SMALLMONEY", "-0.0001"},
		{"uniqueidentifier", wire, "UNIQUEIDENTIFIER", "01234567-89AB-CDEF-0123-456789ABCDEF"},
		{"binary stays bytes", []byte{0x00, 0xff}, "VARBINARY", []byte{0x00, 0xff}},
		{"binary text bytes stay bytes", []byte("hello"), "VARBINARY", []byte("hello")},
		{"date", time.Date(2026, 12, 11, 0, 0, 0, 0, utc), "DATE", "2026-12-11"},
		{"time", time.Date(1, 1, 1, 13, 4, 5, 0, utc), "TIME", "13:04:05"},
		{"time with fraction", time.Date(1, 1, 1, 13, 4, 5, 123456700, utc), "TIME", "13:04:05.1234567"},
		{"datetime2", time.Date(2026, 12, 11, 13, 4, 5, 123456700, utc), "DATETIME2", "2026-12-11T13:04:05.1234567"},
		{"datetime", time.Date(2026, 12, 11, 13, 4, 5, 3000000, utc), "DATETIME", "2026-12-11T13:04:05.003"},
		{"smalldatetime", time.Date(2026, 12, 11, 13, 4, 0, 0, utc), "SMALLDATETIME", "2026-12-11T13:04:00"},
		{"datetimeoffset is an instant", time.Date(2026, 12, 11, 13, 4, 5, 0, plus8), "DATETIMEOFFSET", time.Date(2026, 12, 11, 13, 4, 5, 0, plus8)},
		{"real", float64(0.10000000149011612), "REAL", "0.1"},
		{"float", 3.5, "FLOAT", 3.5},
		{"bigint", int64(-9223372036854775808), "BIGINT", int64(-9223372036854775808)},
		{"nvarchar", "text", "NVARCHAR", "text"},
		{"sql variant time", time.Date(1, 1, 1, 13, 4, 5, 500000000, utc), "SQL_VARIANT", "13:04:05.5"},
		{"sql variant datetime2", time.Date(2026, 12, 11, 13, 4, 5, 0, utc), "SQL_VARIANT", "2026-12-11T13:04:05"},
		{"sql variant datetimeoffset", time.Date(2026, 12, 11, 13, 4, 5, 0, plus8), "SQL_VARIANT", time.Date(2026, 12, 11, 13, 4, 5, 0, plus8)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := shape(tc.value, tc.declared)
			if !same(got, tc.want) {
				t.Fatalf("shape(%#v, %q) = %#v, want %#v", tc.value, tc.declared, got, tc.want)
			}
			rendered, enc := mink.NormalizeColumnValueWithShape(got, tc.declared, Shape, mink.ColumnEncodingWithShape(tc.declared, got, Shape))
			t.Logf("%s %T -> %q (encoding %q)", tc.declared, tc.value, rendered, enc)
		})
	}
}

// same compares two driver values; byte slices have no equality in Go.
func same(got, want any) bool {
	gotBytes, gotOK := got.([]byte)
	wantBytes, wantOK := want.([]byte)
	if gotOK || wantOK {
		return gotOK && wantOK && bytes.Equal(gotBytes, wantBytes)
	}
	return got == want
}

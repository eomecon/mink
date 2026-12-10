package mink_test

import (
	"encoding/base64"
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

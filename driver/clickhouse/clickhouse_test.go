package clickhouse_test

import (
	"database/sql/driver"
	"fmt"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/eomecon/mink"
	"github.com/eomecon/mink/driver/clickhouse"

	ch "github.com/ClickHouse/clickhouse-go/v2"
)

// base returns a minimal network spec; tests tweak one field at a time.
func base() mink.Spec {
	return mink.Spec{
		Driver:   clickhouse.Type,
		Host:     "ch.internal",
		Port:     9000,
		Username: "app",
		Password: "s3cret",
		Database: "app",
	}
}

// TestConfig pins the connection properties the driver depends on.
func TestConfig(t *testing.T) {
	cfg, err := clickhouse.Config(base())
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	if len(cfg.Addr) != 1 || cfg.Addr[0] != "ch.internal:9000" {
		t.Errorf("addr = %v, want [ch.internal:9000]", cfg.Addr)
	}
	if cfg.Protocol != ch.Native {
		t.Errorf("protocol = %v, want native", cfg.Protocol)
	}
	if cfg.Auth.Username != "app" || cfg.Auth.Password != "s3cret" || cfg.Auth.Database != "app" {
		t.Errorf("auth = %+v", cfg.Auth)
	}
	if cfg.TLS != nil {
		t.Error("TLS is set for the default (disabled) mode")
	}
	if len(cfg.Settings) != 0 {
		t.Errorf("settings = %v, want none", cfg.Settings)
	}
}

// TestConfigHTTP switches to the HTTP interface and its 8123 default, while an
// explicit port survives.
func TestConfigHTTP(t *testing.T) {
	spec := base()
	spec.Props = map[string]string{"protocol": "http"}
	cfg, err := clickhouse.Config(spec)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	if cfg.Protocol != ch.HTTP {
		t.Errorf("protocol = %v, want http", cfg.Protocol)
	}
	if cfg.Addr[0] != "ch.internal:8123" {
		t.Errorf("addr = %v, want [ch.internal:8123]", cfg.Addr)
	}

	spec.Port = 18123
	cfg, err = clickhouse.Config(spec)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	if cfg.Addr[0] != "ch.internal:18123" {
		t.Errorf("explicit addr = %v, want the given port", cfg.Addr)
	}

	spec.Props = map[string]string{"protocol": "carrier-pigeon"}
	if _, err := clickhouse.Config(spec); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Errorf("bad protocol err = %v, want an explicit rejection", err)
	}
}

// TestConfigProps covers the timeout properties and the settings passthrough.
func TestConfigProps(t *testing.T) {
	spec := base()
	spec.Props = map[string]string{
		"dial_timeout":       "3s",
		"read_timeout":       "5s",
		"max_execution_time": "10",
	}
	cfg, err := clickhouse.Config(spec)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	if cfg.DialTimeout != 3*time.Second || cfg.ReadTimeout != 5*time.Second {
		t.Errorf("timeouts = %v/%v", cfg.DialTimeout, cfg.ReadTimeout)
	}
	if got := cfg.Settings["max_execution_time"]; got != "10" {
		t.Errorf("setting = %v, want the passthrough value", got)
	}

	spec.Props = map[string]string{"dial_timeout": "soon"}
	if _, err := clickhouse.Config(spec); err == nil {
		t.Error("bad duration: want an error")
	}
}

// TestConfigRejectsBadSpec covers the coordinates a config cannot be built
// without, including properties that would override the connection contract.
func TestConfigRejectsBadSpec(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*mink.Spec)
		want string
	}{
		{"missing host", func(s *mink.Spec) { s.Host = "" }, "host is required"},
		{"port zero", func(s *mink.Spec) { s.Port = 0 }, "out of range"},
		{"port too high", func(s *mink.Spec) { s.Port = 70000 }, "out of range"},
		{"reserved password", func(s *mink.Spec) { s.Props = map[string]string{"password": "x"} }, "controlled by mink"},
		{"reserved addr", func(s *mink.Spec) { s.Props = map[string]string{"addr": "elsewhere:9000"} }, "controlled by mink"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := base()
			tc.mut(&spec)
			if _, err := clickhouse.Config(spec); err == nil {
				t.Fatal("want an error")
			} else if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %q, want it to contain %q", err, tc.want)
			}
		})
	}
}

// TestTLSConfig pins every accepted mode onto clickhouse-go's TLS setting.
// preferred has no equivalent and must be rejected instead of downgraded.
func TestTLSConfig(t *testing.T) {
	cfg, err := clickhouse.TLSConfig("", "ch.internal")
	if err != nil || cfg != nil {
		t.Errorf("default = %v, %v; want no TLS", cfg, err)
	}
	cfg, err = clickhouse.TLSConfig(mink.TLSDisable, "ch.internal")
	if err != nil || cfg != nil {
		t.Errorf("disable = %v, %v; want no TLS", cfg, err)
	}

	cfg, err = clickhouse.TLSConfig(mink.TLSSkipVerify, "ch.internal")
	if err != nil {
		t.Fatalf("skip-verify: %v", err)
	}
	if cfg == nil || !cfg.InsecureSkipVerify || cfg.ServerName != "ch.internal" {
		t.Errorf("skip-verify = %+v, want encryption without verification", cfg)
	}

	cfg, err = clickhouse.TLSConfig(mink.TLSVerifyFull, "ch.internal")
	if err != nil {
		t.Fatalf("verify-full: %v", err)
	}
	if cfg == nil || cfg.InsecureSkipVerify || cfg.ServerName != "ch.internal" {
		t.Errorf("verify-full = %+v, want full verification", cfg)
	}

	if _, err := clickhouse.TLSConfig(mink.TLSPreferred, "ch.internal"); err == nil {
		t.Error("preferred: want an error, not a silent downgrade")
	} else if !strings.Contains(err.Error(), "no opportunistic mode") {
		t.Errorf("preferred err = %v, want it to explain the missing mode", err)
	}
	for _, mode := range []string{"allow", "require", "on"} {
		if _, err := clickhouse.TLSConfig(mode, "ch.internal"); err == nil {
			t.Errorf("tls %q: want an error", mode)
		}
	}
}

// TestIsNestedType keeps the structured-type detection honest, including the
// Nullable and LowCardinality wrappers.
func TestIsNestedType(t *testing.T) {
	cases := map[string]bool{
		"Array(UInt8)":                           true,
		"Array(Array(String))":                   true,
		"Map(String, UInt8)":                     true,
		"Tuple(UInt8, String)":                   true,
		"Tuple(a UInt8, b String)":               true,
		"Nullable(Array(UInt8))":                 true,
		"Nullable(Map(String, Nullable(Int32)))": true,
		"LowCardinality(Array(String))":          true,
		"Nullable(Tuple(a UInt8))":               true,
		"Nullable(Int32)":                        false,
		"LowCardinality(String)":                 false,
		"UInt64":                                 false,
		"Decimal(38, 9)":                         false,
		"DateTime64(3)":                          false,
		"FixedString(4)":                         false,
		"":                                       false,
	}
	for declared, want := range cases {
		if got := clickhouse.IsNestedType(declared); got != want {
			t.Errorf("IsNestedType(%q) = %v, want %v", declared, got, want)
		}
	}
}

// fakeDecimal mirrors shopspring decimal.Decimal's contract for the core: it is
// a driver.Valuer whose Value() is the exact decimal text.
type fakeDecimal struct{ text string }

func (f fakeDecimal) Value() (driver.Value, error) { return f.text, nil }

// TestValueShapes pins every declared shape the driver promises. Values are the
// Go types clickhouse-go's database/sql adapter hands back, so this runs
// without a server.
func TestValueShapes(t *testing.T) {
	plus8 := time.FixedZone("+08", 8*3600)
	bigInt256 := new(big.Int).Exp(big.NewInt(2), big.NewInt(200), nil)
	bigInt256.Neg(bigInt256)
	uint128Max := new(big.Int).Sub(new(big.Int).Exp(big.NewInt(2), big.NewInt(128), nil), big.NewInt(1))
	uint256Max := new(big.Int).Sub(new(big.Int).Exp(big.NewInt(2), big.NewInt(256), nil), big.NewInt(1))

	i32 := int32(42)
	p32 := &i32

	cases := []struct {
		name     string
		value    any
		declared string
		want     string
		encoding string
	}{
		{"uint64 max", uint64(18446744073709551615), "UInt64", "18446744073709551615", ""},
		{"int64 min", int64(-9223372036854775808), "Int64", "-9223372036854775808", ""},
		{"int8", int8(-128), "Int8", "-128", ""},
		{"uint8", uint8(255), "UInt8", "255", ""},
		{"int16", int16(-32768), "Int16", "-32768", ""},
		{"uint32", uint32(4294967295), "UInt32", "4294967295", ""},
		{"int256 negative", *bigInt256, "Int256", bigInt256.String(), ""},
		{"uint128 max", *uint128Max, "UInt128", "340282366920938463463374607431768211455", ""},
		{"uint256 max", *uint256Max, "UInt256", "115792089237316195423570985008687907853269984665640564039457584007913129639935", ""},
		{"decimal scale 3", fakeDecimal{"123.456"}, "Decimal(38, 3)", "123.456", ""},
		{"decimal scale 9 keeps scale", fakeDecimal{"123.456000000"}, "Decimal(38, 9)", "123.456000000", ""},
		{"decimal nanos", fakeDecimal{"0.000000001"}, "Decimal(38, 9)", "0.000000001", ""},
		{"decimal exact text", "12345678901234567890.123456789", "Decimal(38, 9)", "12345678901234567890.123456789", ""},
		{"float64 shortest", 3.14, "Float64", "3.14", ""},
		{"float32 shortest", float32(0.1), "Float32", "0.1", ""},
		{"date keeps calendar day", time.Date(2026, 12, 11, 15, 4, 5, 0, plus8), "Date", "2026-12-11", ""},
		{"date32 keeps calendar day", time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC), "Date32", "2026-12-11", ""},
		{"datetime utc", time.Date(2026, 12, 11, 13, 4, 5, 0, plus8), "DateTime", "2026-12-11T05:04:05Z", ""},
		{"datetime64 nanos", time.Date(2026, 12, 11, 13, 4, 5, 123000000, plus8), "DateTime64(3)", "2026-12-11T05:04:05.123Z", ""},
		{"nullable int32", i32, "Nullable(Int32)", "42", ""},
		{"enum8", "ready", "Enum8('ready' = 1, 'done' = 2)", "ready", ""},
		{"uuid", "6f2c5a5a-9f4b-4c39-9c1e-2b6b5d3f7a10", "UUID", "6f2c5a5a-9f4b-4c39-9c1e-2b6b5d3f7a10", ""},
		{"ipv4", net.IP{127, 0, 0, 1}, "IPv4", "127.0.0.1", ""},
		{"ipv6", net.ParseIP("2001:db8::1"), "IPv6", "2001:db8::1", ""},
		{"fixed string", "abc", "FixedString(4)", "abc", ""},
		{"array uint8", []byte{1, 2, 3}, "Array(UInt8)", "[1,2,3]", mink.EncodingJSON},
		{"array array uint8", [][]byte{{1, 2}, {3}}, "Array(Array(UInt8))", "[[1,2],[3]]", mink.EncodingJSON},
		{"map", map[string]uint8{"b": 2, "a": 1}, "Map(String, UInt8)", `{"a":1,"b":2}`, mink.EncodingJSON},
		{"tuple unnamed", []any{uint8(1), "x"}, "Tuple(UInt8, String)", `[1,"x"]`, mink.EncodingJSON},
		{"tuple named", map[string]any{"a": uint8(1), "b": "x"}, "Tuple(a UInt8, b String)", `{"a":1,"b":"x"}`, mink.EncodingJSON},
		{"nullable array", []*int32{p32, nil}, "Nullable(Array(Nullable(Int32)))", `[42,null]`, mink.EncodingJSON},
		{"array datetime64", []time.Time{time.Date(2026, 12, 11, 5, 0, 0, 123000000, time.UTC)}, "Array(DateTime64(3))", `["2026-12-11T05:00:00.123Z"]`, mink.EncodingJSON},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, enc := mink.NormalizeColumnValueWithShape(tc.value, tc.declared, clickhouse.Shape, "")
			if got != tc.want || enc != tc.encoding {
				t.Errorf("NormalizeColumnValueWithShape(%#v, %q) = %#v, %q; want %#v, %q", tc.value, tc.declared, got, enc, tc.want, tc.encoding)
			}
			// A nested column is marked json even before a row is read.
			if want := clickhouse.IsNestedType(tc.declared); (mink.ColumnEncodingWithShape(tc.declared, nil, clickhouse.Shape) == mink.EncodingJSON) != want {
				t.Errorf("ColumnEncodingWithShape(%q) does not match IsNestedType", tc.declared)
			}
		})
	}

	// NULL in a nullable column stays JSON null, and a nullable nested column
	// still reports json.
	if got, enc := mink.NormalizeColumnValueWithShape(nil, "Nullable(Int32)", clickhouse.Shape, ""); got != nil || enc != "" {
		t.Errorf("nullable null = %#v, %q; want nil", got, enc)
	}
	if enc := mink.ColumnEncodingWithShape("Nullable(Array(UInt8))", nil, clickhouse.Shape); enc != mink.EncodingJSON {
		t.Errorf("nullable array marker = %q, want json", enc)
	}
}

// TestUInt64NeverPassesThroughFloat pins the classic lossy conversion: the
// value must round-trip digit for digit.
func TestUInt64NeverPassesThroughFloat(t *testing.T) {
	const want = "18446744073709551615"
	got, _ := mink.NormalizeColumnValueWithShape(uint64(18446744073709551615), "UInt64", clickhouse.Shape, "")
	if got != want {
		t.Fatalf("uint64 max = %#v, want %q", got, want)
	}
	if asFloat := fmt.Sprintf("%.0f", float64(18446744073709551615)); asFloat == want {
		t.Fatal("test premise broken: float64 happens to render exactly")
	}
}

// TestSQLiteDateIsUnaffected keeps the generic date-only rule driver-scoped:
// SQLite declares DATE but its values are instants, and it registers no date
// types.
func TestSQLiteDateIsUnaffected(t *testing.T) {
	instant := time.Date(2026, 12, 11, 5, 0, 0, 0, time.UTC)
	got, _ := mink.NormalizeColumnValue(instant, "DATE", mink.TimeHintUTC, "")
	if got != "2026-12-11T05:00:00Z" {
		t.Errorf("sqlite date = %#v, want the full instant", got)
	}
}

// TestTunnelKeepsRealServerName pins the tunnel split for ClickHouse: Addr and
// the TLS ServerName stay the real endpoint, DialContext follows the listener.
func TestTunnelKeepsRealServerName(t *testing.T) {
	spec := base()
	spec.TLS = mink.TLSVerifyFull
	spec.DialAddr = "127.0.0.1:48123"
	spec.TLSName = spec.Host

	cfg, err := clickhouse.Config(spec)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	if len(cfg.Addr) != 1 || cfg.Addr[0] != "ch.internal:9000" {
		t.Errorf("addr = %v, want [ch.internal:9000]", cfg.Addr)
	}
	if cfg.TLS == nil || cfg.TLS.ServerName != "ch.internal" {
		t.Fatalf("TLS = %+v, want ServerName ch.internal", cfg.TLS)
	}
	if cfg.TLS.InsecureSkipVerify {
		t.Error("verify-full must verify the certificate")
	}
	t.Logf("clickhouse TLS ServerName = %q (dial %s)", cfg.TLS.ServerName, spec.ConnectAddr())
	if cfg.DialContext == nil {
		t.Fatal("DialContext is nil; the driver would dial the real host")
	}

	// DialContext must ignore the address it is handed and use the tunnel.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := ln.Accept()
		if err == nil {
			accepted <- conn
		}
	}()
	spec.DialAddr = ln.Addr().String()
	spec.TLSName = spec.Host
	cfg, err = clickhouse.Config(spec)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	conn, err := cfg.DialContext(t.Context(), "ch.internal:9000")
	if err != nil {
		t.Fatalf("DialContext: %v", err)
	}
	conn.Close()
	select {
	case got := <-accepted:
		got.Close()
	case <-time.After(5 * time.Second):
		t.Fatal("DialContext did not reach the tunnel listener")
	}
}

package pg_test

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/eomecon/mink"
	"github.com/eomecon/mink/driver/pg"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// base returns a minimal network spec; tests tweak one field at a time.
func base() mink.Spec {
	return mink.Spec{
		Driver:   pg.Type,
		Host:     "db.internal",
		Port:     5432,
		Username: "app",
		Password: "s3cret",
		Database: "app",
	}
}

// TestConfig pins the connection properties the driver depends on.
func TestConfig(t *testing.T) {
	cfg, err := pg.Config(base())
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	if cfg.Host != "db.internal" || cfg.Port != 5432 {
		t.Errorf("addr = %s:%d", cfg.Host, cfg.Port)
	}
	if cfg.User != "app" || cfg.Password != "s3cret" || cfg.Database != "app" {
		t.Errorf("credentials = %q/%q/%q", cfg.User, cfg.Password, cfg.Database)
	}
	if cfg.TLSConfig != nil {
		t.Error("TLSConfig is set for the default (disabled) mode")
	}
	if len(cfg.Fallbacks) != 0 {
		t.Errorf("fallbacks = %d, want none without sslmode=prefer", len(cfg.Fallbacks))
	}
	// Values must be bound by the extended protocol, never interpolated.
	if cfg.DefaultQueryExecMode != pgx.QueryExecModeCacheStatement {
		t.Errorf("query exec mode = %v, want the extended protocol", cfg.DefaultQueryExecMode)
	}
}

// TestConfigPorts keeps explicit ports intact; the driver has no default.
func TestConfigPorts(t *testing.T) {
	for _, port := range []int{5432, 5433, 26257} {
		spec := base()
		spec.Port = port
		cfg, err := pg.Config(spec)
		if err != nil {
			t.Fatalf("port %d: %v", port, err)
		}
		if cfg.Port != uint16(port) {
			t.Errorf("port %d: cfg.Port = %d", port, cfg.Port)
		}
	}
}

// TestMapTLS pins every accepted mode onto an exact sslmode value. PostgreSQL
// has no skip-verify; require is the mode with the same meaning (encrypted,
// certificate not verified).
func TestMapTLS(t *testing.T) {
	cases := []struct {
		mode string
		want string
	}{
		{"", "disable"},
		{mink.TLSDisable, "disable"},
		{mink.TLSSkipVerify, "require"},
		{"require", "require"},
		{mink.TLSPreferred, "prefer"},
		{mink.TLSVerifyFull, "verify-full"},
	}
	for _, tc := range cases {
		got, err := pg.MapTLS(tc.mode)
		if err != nil {
			t.Fatalf("tls %q: %v", tc.mode, err)
		}
		if got != tc.want {
			t.Errorf("tls %q -> %q, want %q", tc.mode, got, tc.want)
		}
	}

	for _, mode := range []string{"allow", "verify-ca", "on"} {
		if _, err := pg.MapTLS(mode); err == nil {
			t.Errorf("tls %q: want an error, not a silent downgrade", mode)
		} else if !strings.Contains(err.Error(), "not supported") {
			t.Errorf("tls %q: err = %v, want it to name the unsupported mode", mode, err)
		}
	}
}

// TestConfigTLS proves the sslmode mapping reaches pgx's TLS settings.
func TestConfigTLS(t *testing.T) {
	spec := base()
	spec.TLS = mink.TLSSkipVerify
	cfg, err := pg.Config(spec)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	if cfg.TLSConfig == nil || !cfg.TLSConfig.InsecureSkipVerify {
		t.Errorf("skip-verify: TLSConfig = %+v, want encryption without verification", cfg.TLSConfig)
	}
	if cfg.TLSConfig.ServerName != "db.internal" {
		t.Errorf("skip-verify: ServerName = %q, want the host", cfg.TLSConfig.ServerName)
	}
	if cfg.TLSConfig.RootCAs != nil {
		t.Error("skip-verify: a root certificate pool was loaded")
	}

	spec.TLS = mink.TLSVerifyFull
	cfg, err = pg.Config(spec)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	if cfg.TLSConfig == nil || cfg.TLSConfig.InsecureSkipVerify {
		t.Errorf("verify-full: TLSConfig = %+v, want certificate verification", cfg.TLSConfig)
	}
	if cfg.TLSConfig.ServerName != "db.internal" {
		t.Errorf("verify-full: ServerName = %q, want the host", cfg.TLSConfig.ServerName)
	}

	spec.TLS = mink.TLSPreferred
	cfg, err = pg.Config(spec)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	if cfg.TLSConfig == nil || !cfg.TLSConfig.InsecureSkipVerify {
		t.Errorf("preferred: TLSConfig = %+v, want opportunistic TLS", cfg.TLSConfig)
	}
	if len(cfg.Fallbacks) != 1 || cfg.Fallbacks[0].TLSConfig != nil {
		t.Errorf("preferred: fallbacks = %+v, want one plaintext fallback", cfg.Fallbacks)
	}
	if cfg.Fallbacks[0].Host != "db.internal" || cfg.Fallbacks[0].Port != 5432 {
		t.Errorf("preferred: fallback address = %s:%d", cfg.Fallbacks[0].Host, cfg.Fallbacks[0].Port)
	}
}

// TestConfigCredentials keeps a password with URL punctuation intact; the
// password travels in the URL userinfo and must survive escaping.
func TestConfigCredentials(t *testing.T) {
	spec := base()
	spec.Username = "app@corp"
	spec.Password = "p@ss:word/with?chars#frag"
	spec.Database = "app-db"
	cfg, err := pg.Config(spec)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	if cfg.User != spec.Username || cfg.Password != spec.Password || cfg.Database != spec.Database {
		t.Errorf("credentials = %q/%q/%q", cfg.User, cfg.Password, cfg.Database)
	}
}

// TestConfigEmptyUserKeepsValue pins that mink does not replace a missing user
// with the OS identity; the server decides whether anonymous access works.
func TestConfigEmptyUserKeepsValue(t *testing.T) {
	spec := base()
	spec.Username = ""
	spec.Password = ""
	cfg, err := pg.Config(spec)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	if cfg.User != "" {
		t.Errorf("user = %q, want empty", cfg.User)
	}
}

// TestConfigRejectsBadSpec covers coordinates a config cannot be built without.
func TestConfigRejectsBadSpec(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*mink.Spec)
		want string
	}{
		{"missing host", func(s *mink.Spec) { s.Host = "" }, "host is required"},
		{"port zero", func(s *mink.Spec) { s.Port = 0 }, "out of range"},
		{"port too high", func(s *mink.Spec) { s.Port = 70000 }, "out of range"},
		{"reserved sslmode", func(s *mink.Spec) { s.Props = map[string]string{"sslmode": "disable"} }, "controlled by mink"},
		{"reserved sslrootcert", func(s *mink.Spec) { s.Props = map[string]string{"sslrootcert": "/tmp/ca.pem"} }, "controlled by mink"},
		{"reserved password", func(s *mink.Spec) { s.Props = map[string]string{"password": "s3cret"} }, "controlled by mink"},
		{"reserved host", func(s *mink.Spec) { s.Props = map[string]string{"host": "elsewhere"} }, "controlled by mink"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := base()
			tc.mut(&spec)
			if _, err := pg.Config(spec); err == nil {
				t.Fatal("want an error")
			} else if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %q, want it to contain %q", err, tc.want)
			}
		})
	}
}

// TestConfigProps passes extra parameters through to pgx.
func TestConfigProps(t *testing.T) {
	spec := base()
	spec.Props = map[string]string{"application_name": "mink-test", "connect_timeout": "5"}
	cfg, err := pg.Config(spec)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	if got := cfg.RuntimeParams["application_name"]; got != "mink-test" {
		t.Errorf("application_name = %q", got)
	}
	if cfg.ConnectTimeout != 5*time.Second {
		t.Errorf("connect_timeout = %v", cfg.ConnectTimeout)
	}
}

// numeric decodes a PostgreSQL numeric literal the way the server sends it.
func numeric(t *testing.T, text string) pgtype.Numeric {
	t.Helper()
	var n pgtype.Numeric
	if err := pgtype.NewMap().Scan(pgtype.NumericOID, pgtype.TextFormatCode, []byte(text), &n); err != nil {
		t.Fatalf("decode numeric %q: %v", text, err)
	}
	return n
}

// TestNumericFormatting keeps every digit: pgtype.Numeric is rendered through
// its own Value(), which is exact decimal text, never float64.
func TestNumericFormatting(t *testing.T) {
	cases := []string{
		"0.12345678901234567890123456789",
		"12345678901234567890.123456789",
		"1.2500",
		"NaN",
		"Infinity",
		"-Infinity",
	}
	for _, want := range cases {
		got, enc := mink.NormalizeColumnValue(numeric(t, want), "NUMERIC", mink.TimeHintDeclared, "")
		if got != want {
			t.Errorf("numeric %q = %#v", want, got)
		}
		if enc != "" {
			t.Errorf("numeric %q encoding = %q, want empty", want, enc)
		}
	}

	// The same literal must survive the path database/sql actually uses:
	// PostgreSQL sends numeric as text and pgx's stdlib adapter scans it into
	// a string.
	for _, want := range cases {
		var text string
		if err := pgtype.NewMap().Scan(pgtype.NumericOID, pgtype.TextFormatCode, []byte(want), &text); err != nil {
			t.Fatalf("decode numeric text %q: %v", want, err)
		}
		got, _ := mink.NormalizeColumnValue(text, "NUMERIC", mink.TimeHintDeclared, "")
		if got != want {
			t.Errorf("numeric text %q = %#v", want, got)
		}
	}
}

// TestDecodedValues covers the Go shapes pgx hands to database/sql for the
// remaining types, and how the value layer renders them.
func TestDecodedValues(t *testing.T) {
	m := pgtype.NewMap()

	var date pgtype.Date
	if err := m.Scan(pgtype.DateOID, pgtype.TextFormatCode, []byte("2024-01-02"), &date); err != nil {
		t.Fatalf("decode date: %v", err)
	}
	dateValue, err := date.Value()
	if err != nil {
		t.Fatalf("date.Value: %v", err)
	}
	if got, _ := mink.NormalizeColumnValue(dateValue, "DATE", mink.TimeHintDeclared, ""); got != "2024-01-02" {
		t.Errorf("date = %#v", got)
	}

	var ts pgtype.Timestamp
	if err := m.Scan(pgtype.TimestampOID, pgtype.TextFormatCode, []byte("2024-01-02 03:04:05.123456"), &ts); err != nil {
		t.Fatalf("decode timestamp: %v", err)
	}
	tsValue, err := ts.Value()
	if err != nil {
		t.Fatalf("timestamp.Value: %v", err)
	}
	if got, _ := mink.NormalizeColumnValue(tsValue, "TIMESTAMP", mink.TimeHintDeclared, ""); got != "2024-01-02T03:04:05.123456" {
		t.Errorf("timestamp = %#v", got)
	}

	var tstz pgtype.Timestamptz
	if err := m.Scan(pgtype.TimestamptzOID, pgtype.TextFormatCode, []byte("2024-01-02 03:04:05.123456+08"), &tstz); err != nil {
		t.Fatalf("decode timestamptz: %v", err)
	}
	tstzValue, err := tstz.Value()
	if err != nil {
		t.Fatalf("timestamptz.Value: %v", err)
	}
	rendered, _ := mink.NormalizeColumnValue(tstzValue, "TIMESTAMPTZ", mink.TimeHintDeclared, "")
	// The instant is kept and rendered in UTC: the server's original offset is
	// not part of the value, so it must not leak into the output.
	if got, want := rendered, "2024-01-01T19:04:05.123456Z"; got != want {
		t.Errorf("timestamptz = %#v, want %q", got, want)
	}
	parsed, err := time.Parse(time.RFC3339Nano, rendered.(string))
	if err != nil {
		t.Fatalf("timestamptz %q is not RFC3339: %v", rendered, err)
	}
	want := time.Date(2024, 1, 2, 3, 4, 5, 123456000, time.FixedZone("+08", 8*3600))
	if !parsed.Equal(want) {
		t.Errorf("timestamptz = %q, want instant %s", rendered, want)
	}

	var raw []byte
	if err := m.Scan(pgtype.ByteaOID, pgtype.BinaryFormatCode, []byte{0x00, 0xff}, &raw); err != nil {
		t.Fatalf("decode bytea: %v", err)
	}
	enc := mink.ColumnEncoding("BYTEA", nil)
	if enc != mink.EncodingBase64 {
		t.Errorf("bytea encoding = %q, want base64", enc)
	}
	if got, gotEnc := mink.NormalizeColumnValue(raw, "BYTEA", mink.TimeHintDeclared, enc); got != base64.StdEncoding.EncodeToString(raw) || gotEnc != mink.EncodingBase64 {
		t.Errorf("bytea = %#v/%q", got, gotEnc)
	}

	jsonb := []byte(`{"b": 1, "a": [2, 3]}`)
	if got, gotEnc := mink.NormalizeColumnValue(jsonb, "JSONB", mink.TimeHintDeclared, mink.ColumnEncoding("JSONB", nil)); got != string(jsonb) || gotEnc != "" {
		t.Errorf("jsonb = %#v/%q, want the server text unchanged", got, gotEnc)
	}

	var array string
	if err := m.Scan(pgtype.Int4ArrayOID, pgtype.TextFormatCode, []byte("{1,2,3}"), &array); err != nil {
		t.Fatalf("decode int4[]: %v", err)
	}
	if array != "{1,2,3}" {
		t.Errorf("array = %q, want PostgreSQL text", array)
	}
	if got, _ := mink.NormalizeColumnValue(array, "_INT4", mink.TimeHintDeclared, ""); got != "{1,2,3}" {
		t.Errorf("array = %#v", got)
	}
}

// TestTunnelKeepsRealServerName pins the tunnel split: DialFunc follows the
// loopback listener, Host and the TLS ServerName stay the real endpoint.
func TestTunnelKeepsRealServerName(t *testing.T) {
	spec := base()
	spec.TLS = mink.TLSVerifyFull
	spec.DialAddr = "127.0.0.1:45432"
	spec.TLSName = spec.Host

	cfg, err := pg.Config(spec)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	if cfg.Host != "db.internal" || cfg.Port != 5432 {
		t.Errorf("addr = %s:%d, want db.internal:5432", cfg.Host, cfg.Port)
	}
	if cfg.DialFunc == nil {
		t.Fatal("DialFunc is nil; the driver would dial the real host")
	}
	if cfg.TLSConfig == nil {
		t.Fatal("TLSConfig is nil for verify-full")
	}
	if cfg.TLSConfig.ServerName != "db.internal" {
		t.Errorf("ServerName = %q, want db.internal", cfg.TLSConfig.ServerName)
	}
	if cfg.TLSConfig.ServerName == "127.0.0.1" {
		t.Error("ServerName is the tunnel listener; verify-full would check the wrong name")
	}
	t.Logf("postgres TLS ServerName = %q (dial %s)", cfg.TLSConfig.ServerName, spec.ConnectAddr())
}

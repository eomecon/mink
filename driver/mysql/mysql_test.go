package mysql_test

import (
	"strings"
	"testing"
	"time"

	"github.com/eomecon/mink"
	"github.com/eomecon/mink/driver/mysql"

	mysqldriver "github.com/go-sql-driver/mysql"
)

// base returns a minimal network spec; tests tweak one field at a time.
func base() mink.Spec {
	return mink.Spec{
		Driver:   mysql.Type,
		Host:     "db.internal",
		Port:     3306,
		Username: "app",
		Password: "s3cret",
		Database: "app",
	}
}

// TestDSN pins the connection properties the output contract depends on.
func TestDSN(t *testing.T) {
	dsn, err := mysql.DSN(base())
	if err != nil {
		t.Fatalf("DSN: %v", err)
	}
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("ParseDSN(%q): %v", dsn, err)
	}
	if cfg.Addr != "db.internal:3306" {
		t.Errorf("addr = %q", cfg.Addr)
	}
	if cfg.User != "app" || cfg.Passwd != "s3cret" || cfg.DBName != "app" {
		t.Errorf("credentials = %q/%q/%q", cfg.User, cfg.Passwd, cfg.DBName)
	}
	if cfg.ParseTime {
		t.Error("parseTime = true; times must stay server text")
	}
	if cfg.InterpolateParams {
		t.Error("interpolateParams = true; values must not be spliced into SQL")
	}
	if !strings.Contains(dsn, "charset=utf8mb4") {
		t.Errorf("dsn = %q, want charset=utf8mb4", dsn)
	}
	if !strings.Contains(dsn, "tls=false") {
		t.Errorf("dsn = %q, want an explicit tls=false default", dsn)
	}
	if strings.Contains(dsn, "multiStatements") {
		t.Errorf("dsn = %q, want no multiStatements", dsn)
	}
}

// TestDSNPorts keeps explicit ports intact; the driver has no default.
func TestDSNPorts(t *testing.T) {
	for _, port := range []int{3306, 4000, 9030, 2881} {
		spec := base()
		spec.Port = port
		dsn, err := mysql.DSN(spec)
		if err != nil {
			t.Fatalf("port %d: %v", port, err)
		}
		cfg, err := mysqldriver.ParseDSN(dsn)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if want := "db.internal:" + itoa(port); cfg.Addr != want {
			t.Errorf("addr = %q, want %q", cfg.Addr, want)
		}
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	digits := make([]byte, 0, 6)
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

// TestDSNTLS maps every accepted mode onto an exact driver value.
func TestDSNTLS(t *testing.T) {
	cases := []struct {
		mode  string
		value string
	}{
		{"", "false"},
		{mink.TLSDisable, "false"},
		{mink.TLSSkipVerify, "skip-verify"},
		{mink.TLSPreferred, "preferred"},
		{mink.TLSVerifyFull, "true"},
	}
	for _, tc := range cases {
		spec := base()
		spec.TLS = tc.mode
		dsn, err := mysql.DSN(spec)
		if err != nil {
			t.Fatalf("tls %q: %v", tc.mode, err)
		}
		cfg, err := mysqldriver.ParseDSN(dsn)
		if err != nil {
			t.Fatalf("parse %q: %v", dsn, err)
		}
		if cfg.TLSConfig != tc.value {
			t.Errorf("tls %q -> %q, want %q", tc.mode, cfg.TLSConfig, tc.value)
		}
	}

	spec := base()
	spec.TLS = "require"
	if _, err := mysql.DSN(spec); err == nil {
		t.Fatal("unsupported tls mode: want an error, not a silent downgrade")
	} else if !strings.Contains(err.Error(), "not supported") {
		t.Errorf("err = %v, want it to name the unsupported mode", err)
	}
}

// TestDSNRejectsBadSpec covers the coordinates a DSN cannot be built without.
func TestDSNRejectsBadSpec(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*mink.Spec)
		want string
	}{
		{"missing host", func(s *mink.Spec) { s.Host = "" }, "host is required"},
		{"port zero", func(s *mink.Spec) { s.Port = 0 }, "out of range"},
		{"port too high", func(s *mink.Spec) { s.Port = 70000 }, "out of range"},
		{"reserved charset", func(s *mink.Spec) { s.Props = map[string]string{"charset": "latin1"} }, "controlled by mink"},
		{"reserved tls", func(s *mink.Spec) { s.Props = map[string]string{"tls": "true"} }, "controlled by mink"},
		{"reserved parseTime", func(s *mink.Spec) { s.Props = map[string]string{"parseTime": "true"} }, "controlled by mink"},
		{"reserved multiStatements", func(s *mink.Spec) { s.Props = map[string]string{"multiStatements": "true"} }, "controlled by mink"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := base()
			tc.mut(&spec)
			_, err := mysql.DSN(spec)
			if err == nil {
				t.Fatal("want an error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %q, want it to contain %q", err, tc.want)
			}
		})
	}
}

// TestDSNProps passes extra parameters through and keeps credentials safe for
// passwords carrying DSN punctuation.
func TestDSNProps(t *testing.T) {
	spec := base()
	spec.Password = "p@ss:word/with?chars"
	spec.Props = map[string]string{"timeout": "5s", "readTimeout": "3s"}
	dsn, err := mysql.DSN(spec)
	if err != nil {
		t.Fatalf("DSN: %v", err)
	}
	cfg, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("ParseDSN(%q): %v", dsn, err)
	}
	if cfg.Passwd != spec.Password {
		t.Errorf("password = %q, want %q", cfg.Passwd, spec.Password)
	}
	if cfg.Timeout != 5*time.Second || cfg.ReadTimeout != 3*time.Second {
		t.Errorf("timeouts = %v/%v", cfg.Timeout, cfg.ReadTimeout)
	}
}

// TestDSNEmptyUserAllowsServerAuth keeps anonymous/trusted connections possible:
// the driver, not the CLI, should reject what a server refuses.
func TestDSNEmptyUserAllowsServerAuth(t *testing.T) {
	spec := base()
	spec.Username = ""
	spec.Password = ""
	if _, err := mysql.DSN(spec); err != nil {
		t.Errorf("empty user: %v", err)
	}
}

// TestTunnelKeepsRealServerName proves a tunnel changes the dialed address but
// not the certificate name: 127.0.0.1 must never become the TLS ServerName.
func TestTunnelKeepsRealServerName(t *testing.T) {
	spec := base()
	spec.TLS = mink.TLSVerifyFull
	spec.DialAddr = "127.0.0.1:41234"
	spec.TLSName = spec.Host

	tlsConfig := mysql.TLSConfig(spec.TLS, spec.ServerName())
	if tlsConfig == nil {
		t.Fatal("TLSConfig is nil for verify-full")
	}
	if tlsConfig.ServerName != "db.internal" {
		t.Errorf("ServerName = %q, want db.internal", tlsConfig.ServerName)
	}
	if tlsConfig.ServerName == "127.0.0.1" {
		t.Error("ServerName is the tunnel listener; verify-full would check the wrong name")
	}
	if tlsConfig.InsecureSkipVerify {
		t.Error("verify-full must verify the certificate")
	}
	t.Logf("mysql TLS ServerName = %q (dial %s)", tlsConfig.ServerName, spec.ConnectAddr())
	if spec.ConnectAddr() != "127.0.0.1:41234" {
		t.Errorf("ConnectAddr = %q, want the tunnel listener", spec.ConnectAddr())
	}
	if _, err := mysql.Connector(spec); err != nil {
		t.Fatalf("Connector: %v", err)
	}
}

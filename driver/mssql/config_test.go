package mssql_test

import (
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eomecon/mink"
	"github.com/eomecon/mink/driver/mssql"

	"github.com/microsoft/go-mssqldb/msdsn"
)

// base returns a minimal network spec; tests tweak one field at a time.
func base() mink.Spec {
	return mink.Spec{
		Driver:   mssql.Type,
		Host:     "db.internal",
		Port:     1433,
		Username: "app",
		Password: "s3cret",
		Database: "app",
	}
}

// TestConfig pins the connection properties the output contract depends on.
func TestConfig(t *testing.T) {
	cfg, err := mssql.Config(base())
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	if cfg.Host != "db.internal" || cfg.Port != 1433 {
		t.Errorf("addr = %s:%d", cfg.Host, cfg.Port)
	}
	if cfg.User != "app" || cfg.Password != "s3cret" || cfg.Database != "app" {
		t.Errorf("credentials = %q/%q/%q", cfg.User, cfg.Password, cfg.Database)
	}
	// A config built by hand carries no protocol list, and the driver then
	// skips dialing and uses a nil connection.
	if len(cfg.Protocols) != 1 || cfg.Protocols[0] != "tcp" {
		t.Errorf("protocols = %v, want [tcp]", cfg.Protocols)
	}
	if cfg.Encryption != msdsn.EncryptionDisabled || cfg.TLSConfig != nil {
		t.Errorf("default mode = %v with TLS %v, want no encryption", cfg.Encryption, cfg.TLSConfig)
	}
	if !cfg.DisableRetry {
		t.Error("DisableRetry = false: a statement could be replayed by database/sql")
	}
	if cfg.LogFlags != 0 {
		t.Errorf("LogFlags = %d, want 0: the library never prints", cfg.LogFlags)
	}
	if cfg.ColumnEncryption || cfg.Instance != "" || cfg.FailOverPartner != "" {
		t.Errorf("unsupported features are switched on: %+v", cfg)
	}
	if cfg.Encoding.Timezone == nil {
		t.Error("Encoding.Timezone is unset; zone-less values must decode in UTC")
	}
}

// TestMapTLS pins every accepted mode onto an exact encryption setting, TLS
// configuration and trust flag. verify-full must verify; preferred and
// skip-verify encrypt without checking the certificate.
func TestMapTLS(t *testing.T) {
	cases := []struct {
		mode       string
		encryption msdsn.Encryption
		tls        bool
		skipVerify bool
		trust      bool
	}{
		{"", msdsn.EncryptionDisabled, false, false, false},
		{mink.TLSDisable, msdsn.EncryptionDisabled, false, false, false},
		{mink.TLSPreferred, msdsn.EncryptionOff, true, true, true},
		{mink.TLSSkipVerify, msdsn.EncryptionRequired, true, true, true},
		{mink.TLSVerifyFull, msdsn.EncryptionRequired, true, false, false},
	}
	for _, tc := range cases {
		encryption, tlsConfig, trust, err := mssql.MapTLS(tc.mode, "db.internal")
		if err != nil {
			t.Fatalf("tls %q: %v", tc.mode, err)
		}
		if encryption != tc.encryption {
			t.Errorf("tls %q -> encryption %d, want %d", tc.mode, encryption, tc.encryption)
		}
		if trust != tc.trust {
			t.Errorf("tls %q -> TrustServerCertificate %v, want %v", tc.mode, trust, tc.trust)
		}
		if tc.tls != (tlsConfig != nil) {
			t.Fatalf("tls %q -> TLSConfig %v, want present = %v", tc.mode, tlsConfig, tc.tls)
		}
		if tlsConfig == nil {
			continue
		}
		if tlsConfig.InsecureSkipVerify != tc.skipVerify {
			t.Errorf("tls %q -> InsecureSkipVerify %v, want %v", tc.mode, tlsConfig.InsecureSkipVerify, tc.skipVerify)
		}
		if tlsConfig.ServerName != "db.internal" {
			t.Errorf("tls %q -> ServerName %q, want db.internal", tc.mode, tlsConfig.ServerName)
		}
	}

	encryption, tlsConfig, _, err := mssql.MapTLS(mink.TLSVerifyFull, "db.internal")
	if err != nil {
		t.Fatalf("verify-full: %v", err)
	}
	if encryption == msdsn.EncryptionOff || encryption == msdsn.EncryptionDisabled {
		t.Error("verify-full does not encrypt the whole session")
	}
	if tlsConfig == nil || tlsConfig.InsecureSkipVerify || tlsConfig.RootCAs != nil {
		t.Errorf("verify-full = %+v, want chain and host name checked against the system roots", tlsConfig)
	}
	if tlsConfig.MinVersion < 0x0303 { // tls.VersionTLS12
		t.Errorf("verify-full MinVersion = %#x, want TLS 1.2 or newer", tlsConfig.MinVersion)
	}

	for _, mode := range []string{"strict", "mandatory", "true", "on"} {
		if _, _, _, err := mssql.MapTLS(mode, "db.internal"); err == nil {
			t.Errorf("tls %q: want an error, not a silent downgrade", mode)
		} else if want := "not supported"; !strings.Contains(err.Error(), want) {
			t.Errorf("tls %q: err = %v, want it to say %q", mode, err, want)
		}
	}
}

// TestConfigRejectsBadSpec covers the coordinates a config cannot be built
// without, including the credentials that would switch authentication away
// from SQL logins and the properties mink owns.
func TestConfigRejectsBadSpec(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*mink.Spec)
		want string
	}{
		{"missing host", func(s *mink.Spec) { s.Host = "" }, "host is required"},
		{"port zero", func(s *mink.Spec) { s.Port = 0 }, "out of range"},
		{"port too high", func(s *mink.Spec) { s.Port = 70000 }, "out of range"},
		{"empty user", func(s *mink.Spec) { s.Username = " " }, "username is required"},
		{"windows user", func(s *mink.Spec) { s.Username = `CORP\app` }, "Windows authentication"},
		{"reserved encrypt", func(s *mink.Spec) { s.Props = map[string]string{"encrypt": "disable"} }, "controlled by mink"},
		{"reserved trust", func(s *mink.Spec) { s.Props = map[string]string{"TrustServerCertificate": "true"} }, "controlled by mink"},
		{"reserved certificate", func(s *mink.Spec) { s.Props = map[string]string{"certificate": "/tmp/ca.pem"} }, "controlled by mink"},
		{"reserved server certificate", func(s *mink.Spec) { s.Props = map[string]string{"servercertificate": "/tmp/srv.pem"} }, "controlled by mink"},
		{"reserved host in certificate", func(s *mink.Spec) { s.Props = map[string]string{"hostnameincertificate": "elsewhere"} }, "controlled by mink"},
		{"reserved host", func(s *mink.Spec) { s.Props = map[string]string{"host": "elsewhere"} }, "controlled by mink"},
		{"reserved port", func(s *mink.Spec) { s.Props = map[string]string{"port": "1444"} }, "controlled by mink"},
		{"reserved user", func(s *mink.Spec) { s.Props = map[string]string{"user id": "sa"} }, "controlled by mink"},
		{"reserved password", func(s *mink.Spec) { s.Props = map[string]string{"password": "x"} }, "controlled by mink"},
		{"reserved database", func(s *mink.Spec) { s.Props = map[string]string{"database": "master"} }, "controlled by mink"},
		{"reserved instance", func(s *mink.Spec) { s.Props = map[string]string{"instance": "SQLEXPRESS"} }, "controlled by mink"},
		{"reserved column encryption", func(s *mink.Spec) { s.Props = map[string]string{"columnencryption": "enabled"} }, "controlled by mink"},
		{"reserved authentication", func(s *mink.Spec) { s.Props = map[string]string{"authentication": "ActiveDirectoryPassword"} }, "controlled by mink"},
		{"reserved authenticator", func(s *mink.Spec) { s.Props = map[string]string{"authenticator": "winsspi"} }, "controlled by mink"},
		{"reserved retry", func(s *mink.Spec) { s.Props = map[string]string{"disableretry": "false"} }, "controlled by mink"},
		{"reserved log", func(s *mink.Spec) { s.Props = map[string]string{"log": "64"} }, "controlled by mink"},
		{"unsupported property", func(s *mink.Spec) { s.Props = map[string]string{"packet_size": "8192"} }, "not supported"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := base()
			tc.mut(&spec)
			_, err := mssql.Config(spec)
			if err == nil {
				t.Fatal("want an error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %q, want it to contain %q", err, tc.want)
			}
			// A rejected configuration must not echo the secret it carries.
			if strings.Contains(err.Error(), spec.Password) {
				t.Errorf("err = %q, leaks the password", err)
			}
		})
	}
}

// TestConfigProps covers the four properties that reach a typed field, and
// the malformed values they refuse.
func TestConfigProps(t *testing.T) {
	spec := base()
	spec.Props = map[string]string{
		"dial_timeout":       "3s",
		"connection_timeout": "30s",
		"app_name":           "mink-test",
		"workstation_id":     "worker-7",
	}
	cfg, err := mssql.Config(spec)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	if cfg.DialTimeout != 3*time.Second || cfg.ConnTimeout != 30*time.Second {
		t.Errorf("timeouts = %v/%v", cfg.DialTimeout, cfg.ConnTimeout)
	}
	if cfg.AppName != "mink-test" || cfg.Workstation != "worker-7" {
		t.Errorf("identity = %q/%q", cfg.AppName, cfg.Workstation)
	}
	// Properties act on typed fields only; nothing is handed to the driver's
	// parameter map, where it would be ignored or switch authentication.
	if cfg.Parameters != nil {
		t.Errorf("Parameters = %v, want nil", cfg.Parameters)
	}

	for _, tc := range []struct{ key, value, want string }{
		{"dial_timeout", "soon", "must be a duration"},
		{"dial_timeout", "-1s", "must be >= 0"},
		{"connection_timeout", "5", "must be a duration"},
	} {
		spec := base()
		spec.Props = map[string]string{tc.key: tc.value}
		_, err := mssql.Config(spec)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s=%s: err = %v, want it to contain %q", tc.key, tc.value, err, tc.want)
		}
	}
}

// TestConfigMatchesParsedDSN proves Config keeps every default the driver's
// own parser applies to a connection string. NewConnectorConfig bypasses the
// parser, so a default that is not set here would silently differ from what
// a DSN-based program gets.
func TestConfigMatchesParsedDSN(t *testing.T) {
	for _, mode := range []string{mink.TLSDisable, mink.TLSPreferred, mink.TLSSkipVerify, mink.TLSVerifyFull} {
		spec := base()
		spec.TLS = mode
		cfg, err := mssql.Config(spec)
		if err != nil {
			t.Fatalf("tls %q: %v", mode, err)
		}
		encrypt := map[string]string{
			mink.TLSDisable:    "disable",
			mink.TLSPreferred:  "optional",
			mink.TLSSkipVerify: "mandatory",
			mink.TLSVerifyFull: "mandatory",
		}[mode]
		trust := map[string]bool{mink.TLSPreferred: true, mink.TLSSkipVerify: true}[mode]
		dsn := "sqlserver://app:s3cret@db.internal:1433?database=app&encrypt=" + encrypt +
			"&trustservercertificate=" + strconv.FormatBool(trust) + "&disableretry=true"
		parsed, err := msdsn.Parse(dsn)
		if err != nil {
			t.Fatalf("parse %q: %v", dsn, err)
		}

		if cfg.Encryption != parsed.Encryption {
			t.Errorf("tls %q: encryption = %d, parsed = %d", mode, cfg.Encryption, parsed.Encryption)
		}
		if cfg.TrustServerCertificate != parsed.TrustServerCertificate {
			t.Errorf("tls %q: trust = %v, parsed = %v", mode, cfg.TrustServerCertificate, parsed.TrustServerCertificate)
		}
		if (cfg.TLSConfig == nil) != (parsed.TLSConfig == nil) {
			t.Fatalf("tls %q: TLSConfig = %v, parsed = %v", mode, cfg.TLSConfig, parsed.TLSConfig)
		}
		if cfg.TLSConfig != nil {
			if cfg.TLSConfig.InsecureSkipVerify != parsed.TLSConfig.InsecureSkipVerify {
				t.Errorf("tls %q: InsecureSkipVerify = %v, parsed = %v", mode, cfg.TLSConfig.InsecureSkipVerify, parsed.TLSConfig.InsecureSkipVerify)
			}
			if cfg.TLSConfig.ServerName != parsed.TLSConfig.ServerName {
				t.Errorf("tls %q: ServerName = %q, parsed = %q", mode, cfg.TLSConfig.ServerName, parsed.TLSConfig.ServerName)
			}
		}
		if cfg.DialTimeout != parsed.DialTimeout || cfg.KeepAlive != parsed.KeepAlive {
			t.Errorf("tls %q: timeouts = %v/%v, parsed = %v/%v", mode, cfg.DialTimeout, cfg.KeepAlive, parsed.DialTimeout, parsed.KeepAlive)
		}
		if cfg.DisableRetry != parsed.DisableRetry || cfg.MultiSubnetFailover != parsed.MultiSubnetFailover {
			t.Errorf("tls %q: retry = %v multisubnet = %v, parsed = %v/%v", mode, cfg.DisableRetry, cfg.MultiSubnetFailover, parsed.DisableRetry, parsed.MultiSubnetFailover)
		}
		if cfg.ColumnEncryption != parsed.ColumnEncryption || cfg.NoTraceID != parsed.NoTraceID || cfg.EpaEnabled != parsed.EpaEnabled {
			t.Errorf("tls %q: column encryption / trace / EPA differ from the parsed DSN", mode)
		}
		if cfg.Host != parsed.Host || cfg.Port != parsed.Port || cfg.User != parsed.User ||
			cfg.Password != parsed.Password || cfg.Database != parsed.Database {
			t.Errorf("tls %q: coordinates differ from the parsed DSN", mode)
		}
		if len(cfg.ActivityID) != len(parsed.ActivityID) {
			t.Errorf("tls %q: activity id = %v, parsed = %v", mode, cfg.ActivityID, parsed.ActivityID)
		}
	}
}

// TestTunnelKeepsRealEndpoint proves the tunnel split: the socket goes to the
// listener and nothing else does. The dialed host, the port and the TLS
// ServerName stay the real endpoint, and a name that only resolves behind the
// jump host is never looked up on this machine.
func TestTunnelKeepsRealEndpoint(t *testing.T) {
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

	spec := base()
	spec.TLS = mink.TLSVerifyFull
	spec.DialAddr = ln.Addr().String()
	spec.TLSName = spec.Host

	cfg, err := mssql.Config(spec)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	if cfg.Host != "db.internal" || cfg.Port != 1433 {
		t.Errorf("endpoint = %s:%d, want db.internal:1433", cfg.Host, cfg.Port)
	}
	if cfg.TLSConfig == nil || cfg.TLSConfig.ServerName != "db.internal" || cfg.TLSConfig.InsecureSkipVerify {
		t.Fatalf("TLSConfig = %+v, want verification against db.internal", cfg.TLSConfig)
	}
	if spec.ConnectAddr() != ln.Addr().String() {
		t.Errorf("ConnectAddr = %q, want the tunnel listener", spec.ConnectAddr())
	}

	connector, err := mssql.Connector(spec)
	if err != nil {
		t.Fatalf("Connector: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		ci, err := connector.Connect(t.Context())
		if err == nil {
			ci.Close()
		}
		done <- err
	}()

	var server net.Conn
	select {
	case server = <-accepted:
	case <-time.After(10 * time.Second):
		t.Fatal("the connector did not dial the tunnel listener")
	}
	// The listener speaks no TDS; closing it ends the login attempt.
	server.Close()

	select {
	case err = <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("Connect did not return after the listener closed")
	}
	if err == nil {
		t.Fatal("Connect succeeded against a listener that speaks no TDS")
	}
	if strings.Contains(err.Error(), "db.internal") && strings.Contains(err.Error(), "lookup") {
		t.Errorf("err = %v: the server name was resolved on this machine", err)
	}
	if strings.Contains(err.Error(), spec.Password) {
		t.Errorf("err = %q, leaks the password", err)
	}
}

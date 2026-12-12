package trino

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/eomecon/mink"
)

// TestMapTLS pins the four-mode mapping: plain http, two encrypted modes that
// differ only in certificate checking, and preferred refused because the
// client protocol has no opportunistic TLS.
func TestMapTLS(t *testing.T) {
	cases := []struct {
		name       string
		mode       string
		wantScheme string
		wantNil    bool
		wantSkip   bool
		wantErr    string
	}{
		{name: "empty is disable", mode: "", wantScheme: "http", wantNil: true},
		{name: "disable", mode: mink.TLSDisable, wantScheme: "http", wantNil: true},
		{name: "skip-verify", mode: mink.TLSSkipVerify, wantScheme: "https", wantSkip: true},
		{name: "verify-full", mode: mink.TLSVerifyFull, wantScheme: "https"},
		{name: "preferred is refused", mode: mink.TLSPreferred, wantErr: "not supported"},
		{name: "unknown mode", mode: "require", wantErr: "not supported"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			scheme, config, err := MapTLS(tc.mode, "coordinator.internal")
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("MapTLS(%q) error = %v, want one containing %q", tc.mode, err, tc.wantErr)
				}
				if tc.mode == mink.TLSPreferred && !strings.Contains(err.Error(), "disable, skip-verify, verify-full") {
					t.Errorf("preferred error = %v, want the modes this driver can express", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("MapTLS(%q): %v", tc.mode, err)
			}
			if scheme != tc.wantScheme {
				t.Errorf("scheme = %q, want %q", scheme, tc.wantScheme)
			}
			if tc.wantNil {
				if config != nil {
					t.Errorf("tls config = %+v, want nil for plain http", config)
				}
				return
			}
			if config == nil {
				t.Fatal("tls config = nil, want one for https")
			}
			if config.InsecureSkipVerify != tc.wantSkip {
				t.Errorf("InsecureSkipVerify = %v, want %v", config.InsecureSkipVerify, tc.wantSkip)
			}
			if config.ServerName != "coordinator.internal" {
				t.Errorf("ServerName = %q, want the named host", config.ServerName)
			}
		})
	}
}

// spec returns a minimal valid spec for the configuration tests.
func spec() mink.Spec {
	return mink.Spec{
		Driver: Type, Host: "coordinator.internal", Port: 8080,
		Username: "app", Database: "hive/default",
	}
}

// TestConfigPinsConnection checks what Config fixes regardless of the data
// source record: the server URI and its credentials, the catalog and schema
// split, UTC for both time zones, the source name, one request attempt, and an
// HTTP client that cannot pick up an environment proxy.
func TestConfigPinsConnection(t *testing.T) {
	s := spec()
	s.Password = "p@ss word"
	s.TLS = mink.TLSVerifyFull
	cfg, err := Config(s)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}

	serverURL, err := url.Parse(cfg.ServerURI)
	if err != nil {
		t.Fatalf("parse ServerURI %q: %v", cfg.ServerURI, err)
	}
	if serverURL.Scheme != "https" || serverURL.Host != "coordinator.internal:8080" {
		t.Errorf("ServerURI = %q, want https://coordinator.internal:8080", cfg.ServerURI)
	}
	if got := serverURL.User.Username(); got != "app" {
		t.Errorf("user = %q, want app", got)
	}
	if got, _ := serverURL.User.Password(); got != "p@ss word" {
		t.Errorf("password = %q, want the resolved secret", got)
	}
	if cfg.Catalog != "hive" || cfg.Schema != "default" {
		t.Errorf("catalog/schema = %q/%q, want hive/default", cfg.Catalog, cfg.Schema)
	}
	if cfg.Source != "mink" {
		t.Errorf("Source = %q, want mink", cfg.Source)
	}
	if cfg.TimeZone != "UTC" || cfg.NaiveTimeZone != "UTC" {
		t.Errorf("time zones = %q/%q, want UTC/UTC", cfg.TimeZone, cfg.NaiveTimeZone)
	}
	if cfg.RequestRetryMaxAttempts == nil || *cfg.RequestRetryMaxAttempts != 1 {
		t.Errorf("RequestRetryMaxAttempts = %v, want 1 so a statement is never resent", cfg.RequestRetryMaxAttempts)
	}
	if cfg.SSLVerification != "" {
		t.Errorf("SSLVerification = %q, want empty: the client refuses it with a custom HTTPClient", cfg.SSLVerification)
	}
	transport, ok := cfg.HTTPClient.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("HTTPClient.Transport = %T, want *http.Transport", cfg.HTTPClient.Transport)
	}
	if transport.Proxy != nil {
		t.Error("transport reads a proxy from the environment; only http_proxy and socks_proxy may set one")
	}
	if transport.TLSClientConfig == nil || transport.TLSClientConfig.ServerName != "coordinator.internal" {
		t.Errorf("TLSClientConfig = %+v, want the host as the certificate name", transport.TLSClientConfig)
	}
	if cfg.HTTPClient.Timeout != 0 {
		t.Errorf("HTTPClient.Timeout = %v, want none: a client timeout would cut a long query", cfg.HTTPClient.Timeout)
	}
}

// TestConfigCatalogOnly checks that a --database without a slash is a catalog
// with the session's own schema.
func TestConfigCatalogOnly(t *testing.T) {
	s := spec()
	s.Database = "hive"
	cfg, err := Config(s)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	if cfg.Catalog != "hive" || cfg.Schema != "" {
		t.Errorf("catalog/schema = %q/%q, want hive and no schema", cfg.Catalog, cfg.Schema)
	}

	s.Database = ""
	cfg, err = Config(s)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	if cfg.Catalog != "" || cfg.Schema != "" {
		t.Errorf("catalog/schema = %q/%q, want both empty", cfg.Catalog, cfg.Schema)
	}
}

// TestConfigRefuses keeps the invalid combinations at the configuration edge,
// where the message can name the flag or the property.
func TestConfigRefuses(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*mink.Spec)
		want   string
	}{
		{"no host", func(s *mink.Spec) { s.Host = " " }, "host is required"},
		{"port out of range", func(s *mink.Spec) { s.Port = 0 }, "out of range"},
		{"no username", func(s *mink.Spec) { s.Username = "" }, "username is required"},
		{"preferred tls", func(s *mink.Spec) { s.TLS = mink.TLSPreferred }, "not supported"},
		{"password over http", func(s *mink.Spec) { s.Password = "s3cret"; s.TLS = mink.TLSDisable }, "requires TLS"},
		{"reserved property", func(s *mink.Spec) { s.Props = map[string]string{"ssl_verification": "NONE"} }, "controlled by mink"},
		{"access token property", func(s *mink.Spec) { s.Props = map[string]string{"access_token": "jwt"} }, "controlled by mink"},
		{"kerberos property", func(s *mink.Spec) { s.Props = map[string]string{"kerberos_principal": "app@REALM"} }, "controlled by mink"},
		{"unknown property", func(s *mink.Spec) { s.Props = map[string]string{"session_properties": "x=1"} }, "not supported (trino accepts only"},
		{"empty property value", func(s *mink.Spec) { s.Props = map[string]string{"time_zone": ""} }, "must not be empty"},
		{"bad duration", func(s *mink.Spec) { s.Props = map[string]string{"query_timeout": "5 minutes"} }, "duration"},
		{"both proxies", func(s *mink.Spec) {
			s.Props = map[string]string{"http_proxy": "proxy:3128", "socks_proxy": "proxy:1080"}
		}, "mutually exclusive"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := spec()
			s.TLS = mink.TLSSkipVerify
			tc.mutate(&s)
			if _, err := Config(s); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Config error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// TestConfigProperties applies the whitelist to typed fields and checks the
// proxy the client ends up with, which comes from a property and not the
// environment.
func TestConfigProperties(t *testing.T) {
	s := spec()
	s.Props = map[string]string{
		"source":          "reports",
		"time_zone":       "Europe/Paris",
		"naive_time_zone": "America/New_York",
		"query_timeout":   "90s",
		"http_proxy":      "proxy.internal:3128",
	}
	cfg, err := Config(s)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	if cfg.Source != "reports" {
		t.Errorf("Source = %q, want the property", cfg.Source)
	}
	if cfg.TimeZone != "Europe/Paris" || cfg.NaiveTimeZone != "America/New_York" {
		t.Errorf("time zones = %q/%q, want the properties", cfg.TimeZone, cfg.NaiveTimeZone)
	}
	if cfg.QueryTimeout == nil || cfg.QueryTimeout.String() != "1m30s" {
		t.Errorf("QueryTimeout = %v, want 1m30s", cfg.QueryTimeout)
	}
	transport := cfg.HTTPClient.Transport.(*http.Transport)
	request, _ := http.NewRequest(http.MethodGet, cfg.ServerURI, nil)
	proxy, err := transport.Proxy(request)
	if err != nil {
		t.Fatalf("proxy: %v", err)
	}
	if proxy == nil || proxy.Host != "proxy.internal:3128" || proxy.Scheme != "http" {
		t.Errorf("proxy = %v, want http://proxy.internal:3128", proxy)
	}

	// A SOCKS5 proxy is expressed the way the standard transport reads it.
	s = spec()
	s.Props = map[string]string{"socks_proxy": "proxy.internal:1080"}
	cfg, err = Config(s)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	transport = cfg.HTTPClient.Transport.(*http.Transport)
	proxy, err = transport.Proxy(request)
	if err != nil {
		t.Fatalf("proxy: %v", err)
	}
	if proxy == nil || proxy.Scheme != "socks5" || proxy.Host != "proxy.internal:1080" {
		t.Errorf("proxy = %v, want socks5://proxy.internal:1080", proxy)
	}
}

// TestConfigTunnelDialsListener keeps the tunnel contract: the socket follows
// DialAddr while the certificate name and the server URI keep the real host.
func TestConfigTunnelDialsListener(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			accepted <- conn
		}
	}()

	s := spec()
	s.TLS = mink.TLSVerifyFull
	s.DialAddr = listener.Addr().String()
	cfg, err := Config(s)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	transport := cfg.HTTPClient.Transport.(*http.Transport)
	if transport.TLSClientConfig == nil || transport.TLSClientConfig.ServerName != "coordinator.internal" {
		t.Errorf("TLSClientConfig = %+v, want the real host as the certificate name", transport.TLSClientConfig)
	}
	if !strings.Contains(cfg.ServerURI, "coordinator.internal:8080") {
		t.Errorf("ServerURI = %q, want the endpoint as named", cfg.ServerURI)
	}
	conn, err := transport.DialContext(context.Background(), "tcp", "192.0.2.1:1")
	if err != nil {
		t.Fatalf("dial through the tunnel address: %v", err)
	}
	defer conn.Close()
	select {
	case peer := <-accepted:
		peer.Close()
	case <-time.After(2 * time.Second):
		t.Error("the tunnel listener saw no connection")
	}
}

package trino

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/eomecon/mink"

	trinoclient "github.com/trinodb/trino-go-client/trino"
)

// Config builds the Trino client configuration from spec.
//
// Only connection coordinates are read. Port must already carry the type's
// default because defaults belong to the data source layer. The configuration
// pins what the output contract and the no-replay rule depend on:
//
//   - The URL scheme and the TLS configuration come from MapTLS, so a mode the
//     coordinator cannot express is an error instead of a silent downgrade.
//   - The user name must be given, because the client sends it as X-Trino-User
//     and has no fallback identity.
//   - A password is sent as HTTP basic authentication, which the client
//     refuses over http; the same combination is refused here with a message
//     that names the flag.
//   - The HTTP client is built here rather than by the client library, so
//     proxies come from --property and never from the environment, and a
//     tunnel can move the socket without moving the certificate name.
//   - Request retries are pinned to one attempt. The client retries 429, 502,
//     503 and 504 responses for every request, the statement submission among
//     them, and mink never replays a statement.
func Config(spec mink.Spec) (*trinoclient.Config, error) {
	host := strings.TrimSpace(spec.Host)
	if host == "" {
		return nil, errors.New("trino: host is required")
	}
	if spec.Port < 1 || spec.Port > 65535 {
		return nil, fmt.Errorf("trino: port %d is out of range 1-65535", spec.Port)
	}
	user := strings.TrimSpace(spec.Username)
	if user == "" {
		return nil, errors.New("trino: username is required: every Trino request identifies its user")
	}
	props, err := parseProps(spec.Props)
	if err != nil {
		return nil, err
	}
	scheme, tlsConfig, err := MapTLS(spec.TLS, spec.ServerName())
	if err != nil {
		return nil, err
	}
	if spec.Password != "" && scheme != "https" {
		return nil, errors.New("trino: a password requires TLS: the coordinator rejects basic authentication over http, so set --tls skip-verify or --tls verify-full")
	}

	serverURL := url.URL{Scheme: scheme, Host: net.JoinHostPort(host, strconv.Itoa(spec.Port))}
	if spec.Password == "" {
		serverURL.User = url.User(user)
	} else {
		serverURL.User = url.UserPassword(user, spec.Password)
	}
	catalog, schema := splitDatabase(spec.Database)

	attempts := 1
	return &trinoclient.Config{
		ServerURI:     serverURL.String(),
		Source:        props.source,
		Catalog:       catalog,
		Schema:        schema,
		TimeZone:      props.timeZone,
		NaiveTimeZone: props.naiveTimeZone,
		QueryTimeout:  props.queryTimeout,
		HTTPClient:    httpClient(spec, tlsConfig, props.proxy()),
		// The client must not resend a statement; see the comment above.
		RequestRetryMaxAttempts: &attempts,
	}, nil
}

// MapTLS maps a mink TLS mode onto the URL scheme and TLS configuration the
// HTTP client uses. serverName is the name the certificate is checked against.
//
// Trino exposes three verification modes. disable speaks plain http.
// skip-verify encrypts without checking the certificate, which protects
// against a passive listener but not against an impersonating server.
// verify-full checks the chain against the system roots and the host name.
// preferred has no Trino equivalent (there is no "encrypt if the server
// offers it" handshake in the client protocol), so it is refused rather than
// downgraded; the type catalogue narrows --tls to the three accepted modes
// before a data source is stored.
//
// Trino's CA mode, which checks the chain but not the host name, has no mink
// mode and is not exposed.
func MapTLS(mode, serverName string) (string, *tls.Config, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", mink.TLSDisable:
		return "http", nil, nil
	case mink.TLSSkipVerify:
		return "https", tlsConfig(serverName, true), nil
	case mink.TLSVerifyFull:
		return "https", tlsConfig(serverName, false), nil
	case mink.TLSPreferred:
		return "", nil, fmt.Errorf("trino: tls %q is not supported: the client protocol has no opportunistic TLS (use disable, skip-verify, verify-full)", mode)
	default:
		return "", nil, fmt.Errorf("trino: tls %q is not supported (use %s)", mode, strings.Join(mink.TLSModes(), ", "))
	}
}

// tlsConfig builds the transport TLS configuration for serverName. Both modes
// name the host explicitly, because a tunnel moves the socket to a loopback
// listener while the certificate still belongs to the real host.
func tlsConfig(serverName string, insecure bool) *tls.Config {
	return &tls.Config{
		ServerName:         serverName,
		InsecureSkipVerify: insecure,
		MinVersion:         tls.VersionTLS12,
	}
}

// httpClient builds the client every request goes through.
//
// Proxy is left nil so HTTP_PROXY and its relatives never apply: a proxy is
// reached only through the http_proxy or socks_proxy property, the way the
// PostgreSQL driver clears the libpq credential files instead of inheriting
// them. There is no overall client timeout, because it would cut a long query
// and its result pages; a statement is bounded by the query_timeout property
// or by the caller's context instead.
func httpClient(spec mink.Spec, tlsConfig *tls.Config, proxy *url.URL) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.TLSClientConfig = tlsConfig
	if proxy != nil {
		transport.Proxy = http.ProxyURL(proxy)
	}
	if dialAddr := strings.TrimSpace(spec.DialAddr); dialAddr != "" {
		// A tunnel moves the socket to a loopback listener. Only the dial
		// follows it; the certificate name and the X-Trino-* headers keep the
		// endpoint as the user named it.
		dialer := &net.Dialer{Timeout: defaultDialTimeout, KeepAlive: defaultKeepAlive}
		transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "tcp", dialAddr)
		}
	}
	return &http.Client{Transport: transport}
}

// splitDatabase splits --database into the Trino catalog and schema. Trino
// addresses a table as catalog.schema.table, so "hive/default" selects both;
// a single name is a catalog, and an empty one leaves the session defaults.
func splitDatabase(database string) (catalog, schema string) {
	database = strings.TrimSpace(database)
	if database == "" {
		return "", ""
	}
	if i := strings.Index(database, "/"); i >= 0 {
		return strings.TrimSpace(database[:i]), strings.TrimSpace(database[i+1:])
	}
	return database, ""
}

// propSet is the subset of the client's configuration that --property may
// change. Everything else stays a typed field mink owns.
type propSet struct {
	source        string
	timeZone      string
	naiveTimeZone string
	httpProxy     string
	socksProxy    string
	queryTimeout  *time.Duration
}

// proxy returns the proxy the client must reach, if any. The client protocol
// is HTTP, so a SOCKS5 proxy is expressed as a socks5 URL and handled by the
// standard transport.
func (p propSet) proxy() *url.URL {
	switch {
	case p.httpProxy != "":
		return &url.URL{Scheme: "http", Host: p.httpProxy}
	case p.socksProxy != "":
		return &url.URL{Scheme: "socks5", Host: p.socksProxy}
	}
	return nil
}

// supportedProps lists the properties parseProps understands, in help order.
var supportedProps = []string{"source", "time_zone", "naive_time_zone", "http_proxy", "socks_proxy", "query_timeout"}

// parseProps validates --property against the whitelist above.
//
// Both time zones default to UTC so a result never depends on the clock of the
// machine mink runs on: TimeZone is the session zone the coordinator uses, and
// NaiveTimeZone is the zone the client reads zone-less timestamps in.
func parseProps(props map[string]string) (propSet, error) {
	set := propSet{source: defaultSource, timeZone: defaultTimeZone, naiveTimeZone: defaultTimeZone}
	keys := make([]string, 0, len(props))
	for key := range props {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := strings.TrimSpace(props[key])
		name := strings.ToLower(strings.TrimSpace(key))
		if reservedProp(name) {
			return set, fmt.Errorf("trino: property %q is controlled by mink and cannot be overridden", key)
		}
		switch name {
		case "source":
			set.source = value
		case "time_zone":
			set.timeZone = value
		case "naive_time_zone":
			set.naiveTimeZone = value
		case "http_proxy":
			set.httpProxy = value
		case "socks_proxy":
			set.socksProxy = value
		case "query_timeout":
			d, err := time.ParseDuration(value)
			if err != nil {
				return set, fmt.Errorf("trino: property %q must be a duration such as 30s or 5m", key)
			}
			if d <= 0 {
				return set, fmt.Errorf("trino: property %q must be > 0", key)
			}
			set.queryTimeout = &d
		default:
			return set, fmt.Errorf("trino: property %q is not supported (trino accepts only: %s)", key, strings.Join(supportedProps, ", "))
		}
	}
	if set.source == "" || set.timeZone == "" || set.naiveTimeZone == "" {
		return set, errors.New("trino: property values must not be empty")
	}
	if set.httpProxy != "" && set.socksProxy != "" {
		return set, errors.New("trino: properties http_proxy and socks_proxy are mutually exclusive")
	}
	return set, nil
}

// reservedProp reports whether a property reaches the endpoint, a credential,
// a trust decision or a setting mink pins. A property must never weaken --tls
// or replace the identity the credential layer resolved.
func reservedProp(name string) bool {
	switch name {
	case "host", "server", "server_uri", "serveruri", "port", "addr", "url",
		"user", "username", "password", "access_token", "accesstoken",
		"forward_authorization_header", "catalog", "schema", "database",
		"tls", "ssl", "ssl_verification", "sslverification",
		"ssl_cert", "sslcert", "ssl_cert_path", "sslcertpath",
		"ssl_client_cert", "sslclientcert", "ssl_client_cert_path", "sslclientcertpath",
		"ssl_client_key", "sslclientkey", "ssl_client_key_path", "sslclientkeypath",
		"request_retry_max_attempts", "request_retry_timeout",
		"http_client", "external_authentication", "validate_connection":
		return true
	}
	for _, prefix := range []string{"kerberos", "oauth2", "externalauthentication"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

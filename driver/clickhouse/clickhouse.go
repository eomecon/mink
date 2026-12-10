// Package clickhouse registers the ClickHouse driver for mink.
//
// It talks the native ClickHouse protocol on port 9000 by default. Setting the
// data source property protocol=http switches the connection to the HTTP
// interface (8123) instead. Import it for its init side effect:
//
//	import _ "github.com/eomecon/mink/driver/clickhouse"
package clickhouse

import (
	"context"
	"crypto/tls"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/eomecon/mink"

	ch "github.com/ClickHouse/clickhouse-go/v2"
)

// Type is the canonical driver type registered by this package.
const Type = "clickhouse"

// Interface defaults for the two protocols ClickHouse serves. The native port
// is also the data source type's default; the HTTP interface uses 8123 and is
// only consulted when the record does not name a different port.
const (
	nativeDefaultPort = 9000
	httpDefaultPort   = 8123
)

// DateTypes lists the declared column types that hold a calendar date with no
// time of day. Date32 is the wide-range variant of Date.
var DateTypes = []string{"Date", "Date32"}

// Shape is the value-shaping rule set registered for this driver. It is
// exported so tests can render values exactly the way the core will.
//
// TimeHintUTC is right for ClickHouse because its DateTime values are instants
// the core renders in UTC; Date and Date32 are named separately so they keep
// only their calendar date.
var Shape = mink.ValueShape{
	TimeHint:   mink.TimeHintUTC,
	DateTypes:  DateTypes,
	NestedType: IsNestedType,
}

func init() {
	mink.Register(mink.Driver{Type: Type, Open: open, ValueShape: Shape})
}

// open creates the single connection used for one Exec run, so session state
// (settings, selected database) cannot drift between statements.
func open(_ context.Context, spec mink.Spec) (*sql.DB, error) {
	cfg, err := Config(spec)
	if err != nil {
		return nil, err
	}
	db := ch.OpenDB(cfg)
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	return db, nil
}

// Config builds clickhouse-go connection options from spec.
//
// Only connection coordinates are read. Port must already carry the type's
// default because defaults belong to the data source layer; the sole exception
// is the HTTP interface, whose 8123 default travels with the protocol switch.
// The configuration pins the properties the output contract depends on:
//
//   - the protocol comes from the protocol property (native when unset).
//   - TLS comes from TLSConfig, so a mode this driver cannot express is an
//     error instead of a silent downgrade to plaintext.
//   - arguments still travel through the driver's bound-parameter path; mink
//     never splices values into SQL text.
//
// Properties other than protocol, dial_timeout and read_timeout are passed to
// the server as ClickHouse settings.
func Config(spec mink.Spec) (*ch.Options, error) {
	host := strings.TrimSpace(spec.Host)
	if host == "" {
		return nil, errors.New("clickhouse: host is required")
	}
	if spec.Port < 1 || spec.Port > 65535 {
		return nil, fmt.Errorf("clickhouse: port %d is out of range 1-65535", spec.Port)
	}
	protocol, err := protocolFor(spec.Props)
	if err != nil {
		return nil, err
	}
	port := spec.Port
	if protocol == ch.HTTP && port == nativeDefaultPort {
		port = httpDefaultPort
	}
	tlsConfig, err := TLSConfig(spec.TLS, spec.ServerName())
	if err != nil {
		return nil, err
	}

	cfg := &ch.Options{
		Protocol: protocol,
		Addr:     []string{net.JoinHostPort(host, strconv.Itoa(port))},
		Auth: ch.Auth{
			Database: strings.TrimSpace(spec.Database),
			Username: strings.TrimSpace(spec.Username),
			Password: spec.Password,
		},
		TLS:      tlsConfig,
		Settings: ch.Settings{},
	}
	if dialAddr := strings.TrimSpace(spec.DialAddr); dialAddr != "" {
		// A tunnel moves the socket to a loopback listener. Addr keeps the
		// real endpoint (and TLS keeps verifying it); only the dial follows
		// the tunnel.
		cfg.DialContext = func(ctx context.Context, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", dialAddr)
		}
	}

	keys := make([]string, 0, len(spec.Props))
	for key := range spec.Props {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := strings.TrimSpace(spec.Props[key])
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "protocol":
			// Already consumed by protocolFor.
		case "dial_timeout":
			if cfg.DialTimeout, err = time.ParseDuration(value); err != nil {
				return nil, fmt.Errorf("clickhouse: property %q: %w", key, err)
			}
		case "read_timeout":
			if cfg.ReadTimeout, err = time.ParseDuration(value); err != nil {
				return nil, fmt.Errorf("clickhouse: property %q: %w", key, err)
			}
		default:
			if reservedProp(key) {
				return nil, fmt.Errorf("clickhouse: property %q is controlled by mink and cannot be overridden", key)
			}
			cfg.Settings[key] = value
		}
	}
	return cfg, nil
}

// protocolFor reads the protocol property. Only the two protocols the driver
// implements are accepted; anything else is an error rather than a silent
// fallback to native.
func protocolFor(props map[string]string) (ch.Protocol, error) {
	mode := strings.ToLower(strings.TrimSpace(propValue(props, "protocol")))
	switch mode {
	case "", "native":
		return ch.Native, nil
	case "http":
		return ch.HTTP, nil
	default:
		return ch.Native, fmt.Errorf("clickhouse: protocol %q is not supported (use native or http)", mode)
	}
}

// propValue reads a property name case-insensitively, because a property is
// free text in datasources.json.
func propValue(props map[string]string, name string) string {
	for key, value := range props {
		if strings.EqualFold(strings.TrimSpace(key), name) {
			return value
		}
	}
	return ""
}

// TLSConfig maps a mink TLS mode onto clickhouse-go's TLS setting.
//
// ClickHouse TLS is either on or off: there is no opportunistic mode, so
// "preferred" is rejected instead of being treated as "disable".
// skip-verify encrypts without checking the server certificate, and README
// says plainly that this is unsafe against an untrusted network. verify-full
// encrypts and verifies the certificate chain and host name.
func TLSConfig(mode, host string) (*tls.Config, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", mink.TLSDisable:
		return nil, nil
	case mink.TLSSkipVerify:
		return &tls.Config{ServerName: host, InsecureSkipVerify: true}, nil
	case mink.TLSVerifyFull:
		return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}, nil
	case mink.TLSPreferred:
		return nil, fmt.Errorf("clickhouse: tls %q is not supported: ClickHouse TLS is on or off, with no opportunistic mode (use %s)",
			mode, strings.Join(supportedTLSModes(), ", "))
	default:
		return nil, fmt.Errorf("clickhouse: tls %q is not supported (use %s)", mode, strings.Join(supportedTLSModes(), ", "))
	}
}

// supportedTLSModes is the list this driver can express.
func supportedTLSModes() []string {
	return []string{mink.TLSDisable, mink.TLSSkipVerify, mink.TLSVerifyFull}
}

// IsNestedType reports whether a declared type is a structured value: an array,
// map or tuple, possibly wrapped in Nullable or LowCardinality. Those values
// are emitted as compact JSON text so a caller does not have to re-implement
// ClickHouse's text escaping.
func IsNestedType(declaredType string) bool {
	t := strings.TrimSpace(declaredType)
	for {
		inner, ok := unwrapWrapper(t)
		if !ok {
			break
		}
		t = inner
	}
	return strings.HasPrefix(t, "Array(") ||
		strings.HasPrefix(t, "Map(") ||
		strings.HasPrefix(t, "Tuple(")
}

// unwrapWrapper strips one Nullable(...) or LowCardinality(...) layer.
func unwrapWrapper(t string) (string, bool) {
	for _, prefix := range []string{"Nullable(", "LowCardinality("} {
		if strings.HasPrefix(t, prefix) && strings.HasSuffix(t, ")") {
			return strings.TrimSpace(t[len(prefix) : len(t)-1]), true
		}
	}
	return "", false
}

// reservedProp reports whether a property would undermine the connection
// contract or smuggle a credential into a server setting.
func reservedProp(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "host", "port", "username", "user", "password", "database", "dbname", "addr", "tls":
		return true
	default:
		return false
	}
}

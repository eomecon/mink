// Package mssql registers the SQL Server driver for mink.
//
// SQL Server and Azure SQL speak the TDS protocol, so one driver serves both
// and the data source type only contributes a default port. Connections go
// through Microsoft's go-mssqldb connector. Import it for its init side
// effect:
//
//	import _ "github.com/eomecon/mink/driver/mssql"
package mssql

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/eomecon/mink"

	"github.com/microsoft/go-mssqldb"
	"github.com/microsoft/go-mssqldb/msdsn"
)

// Type is the canonical driver type registered by this package. The sqlserver
// alias resolves to it in the data source layer.
const Type = "mssql"

// Values msdsn.Parse derives from a connection string. Config sets the same
// ones explicitly, because NewConnectorConfig takes a Config as is and never
// runs the parser.
const (
	defaultDialTimeout = 15 * time.Second
	defaultKeepAlive   = 30 * time.Second
	defaultAppName     = "mink"
)

// Shape is the value-shaping rule set registered for this driver.
//
// The zero TimeHint (UTC) is right for the only value that still reaches the
// core as a time.Time: DATETIMEOFFSET, an instant. The zone-less date and time
// types never get that far. The connector converts them to text first (see
// shape.go), so the core needs no SQL Server type name to keep a wall clock
// from being reported as a UTC instant.
var Shape = mink.ValueShape{TimeHint: mink.TimeHintUTC}

func init() {
	mink.Register(mink.Driver{Type: Type, Open: open, ValueShape: Shape})
}

// open creates the single connection used for one Exec run, so session state
// (SET options, temp tables, the selected database) cannot drift between
// statements.
func open(_ context.Context, spec mink.Spec) (*sql.DB, error) {
	connector, err := Connector(spec)
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	return db, nil
}

// Connector builds the database/sql connector for spec: go-mssqldb's
// connector with the value shaping of shape.go on top.
func Connector(spec mink.Spec) (driver.Connector, error) {
	cfg, err := Config(spec)
	if err != nil {
		return nil, err
	}
	inner := mssql.NewConnectorConfig(cfg)
	if dialAddr := strings.TrimSpace(spec.DialAddr); dialAddr != "" {
		// A tunnel moves the socket to a loopback listener. Host, Port and the
		// certificate name keep the real endpoint; only the dial follows the
		// tunnel.
		inner.Dialer = tunnelDialer{dialAddr: dialAddr, keepAlive: cfg.KeepAlive}
	}
	return wrapConnector(inner), nil
}

// Config builds go-mssqldb's connection configuration from spec.
//
// Only connection coordinates are read. Port must already carry the type's
// default because defaults belong to the data source layer. The configuration
// pins the properties the output contract and credential handling depend on:
//
//   - Encryption and TLSConfig come from MapTLS, so a mode the driver cannot
//     express is an error instead of a silent downgrade to plaintext.
//   - authentication is SQL authentication only: the user name must be given
//     and must not look like a Windows account. go-mssqldb falls back to the
//     platform's integrated authenticator when the name is empty (Windows
//     then logs in as the local identity) or contains a backslash (NTLM), and
//     neither is a credential mink was handed.
//   - DisableRetry is set, so a failure while a statement is on the wire is
//     reported rather than replayed by database/sql.
//   - LogFlags stays zero and no logger is installed: the library never
//     prints.
func Config(spec mink.Spec) (msdsn.Config, error) {
	host := strings.TrimSpace(spec.Host)
	if host == "" {
		return msdsn.Config{}, errors.New("mssql: host is required")
	}
	if spec.Port < 1 || spec.Port > 65535 {
		return msdsn.Config{}, fmt.Errorf("mssql: port %d is out of range 1-65535", spec.Port)
	}
	user := strings.TrimSpace(spec.Username)
	if user == "" {
		return msdsn.Config{}, errors.New("mssql: username is required: only SQL authentication is supported")
	}
	if strings.Contains(user, `\`) {
		return msdsn.Config{}, errors.New(`mssql: username must not contain '\': DOMAIN\user is Windows authentication, which is not supported`)
	}
	encryption, tlsConfig, trust, err := MapTLS(spec.TLS, host)
	if err != nil {
		return msdsn.Config{}, err
	}

	// The login packet reports the client the way a connection string would.
	// A hostname is not always available; an empty one is acceptable.
	workstation, _ := os.Hostname()
	cfg := msdsn.Config{
		Host:                   host,
		Port:                   uint64(spec.Port),
		Database:               strings.TrimSpace(spec.Database),
		User:                   user,
		Password:               spec.Password,
		Encryption:             encryption,
		TLSConfig:              tlsConfig,
		TrustServerCertificate: trust,
		// An empty protocol list makes the driver skip dialing altogether
		// and then use a nil connection, so TCP is named explicitly.
		Protocols: []string{"tcp"},
		// Zone-less date and time values are decoded in UTC. The location is
		// never an output claim: those values leave this package as text.
		Encoding: msdsn.EncodeParameters{Timezone: time.UTC},

		DisableRetry:        true,
		AppName:             defaultAppName,
		Workstation:         workstation,
		DialTimeout:         defaultDialTimeout,
		KeepAlive:           defaultKeepAlive,
		MultiSubnetFailover: true,
	}
	// The activity id tags the connection in server-side traces. Generating
	// one is best effort, exactly as it is for a connection string.
	activity := make([]byte, 16)
	_, _ = rand.Read(activity)
	cfg.ActivityID = activity

	keys := make([]string, 0, len(spec.Props))
	for key := range spec.Props {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := strings.TrimSpace(spec.Props[key])
		name := strings.ToLower(strings.TrimSpace(key))
		if reservedProp(name) {
			return msdsn.Config{}, fmt.Errorf("mssql: property %q is controlled by mink and cannot be overridden", key)
		}
		switch name {
		case "dial_timeout":
			if cfg.DialTimeout, err = parseDuration(value); err != nil {
				return msdsn.Config{}, fmt.Errorf("mssql: property %q: %w", key, err)
			}
		case "connection_timeout":
			if cfg.ConnTimeout, err = parseDuration(value); err != nil {
				return msdsn.Config{}, fmt.Errorf("mssql: property %q: %w", key, err)
			}
		case "app_name":
			cfg.AppName = value
		case "workstation_id":
			cfg.Workstation = value
		default:
			return msdsn.Config{}, fmt.Errorf("mssql: property %q is not supported (mssql accepts only: %s)", key, strings.Join(supportedProps, ", "))
		}
	}
	return cfg, nil
}

// supportedProps lists the properties Config understands, in help order.
//
// go-mssqldb reads its Parameters map for integrated authentication and
// Kerberos only; every other connection-string keyword is consumed while a
// DSN is parsed, which NewConnectorConfig bypasses. A property therefore takes
// effect only through a typed field, and only these four are exposed.
var supportedProps = []string{"dial_timeout", "connection_timeout", "app_name", "workstation_id"}

// parseDuration reads a Go duration. Zero keeps the driver's default; a
// negative value has a different meaning per field upstream and is refused.
func parseDuration(value string) (time.Duration, error) {
	d, err := time.ParseDuration(value)
	if err != nil {
		return 0, errors.New("must be a duration such as 5s or 1m30s")
	}
	if d < 0 {
		return 0, errors.New("must be >= 0")
	}
	return d, nil
}

// MapTLS maps a mink TLS mode onto go-mssqldb's encryption setting and returns
// the TLS configuration and the TrustServerCertificate flag that go with it.
// serverName is the name the certificate is checked against.
//
// Encryption has three relevant values. EncryptionDisabled asks the server for
// no encryption. EncryptionOff encrypts the login packet when the server
// supports TLS and keeps the session encrypted only when the server insists.
// EncryptionRequired encrypts the whole session and fails when the server
// cannot.
//
// Certificate checking is decided by TLSConfig alone: InsecureSkipVerify
// accepts any certificate, and a configuration without it checks the chain
// and the host name against the system roots. TrustServerCertificate mirrors
// that decision because msdsn.Parse derives the flag from the same choice.
// It is set for every mode, so none of them depends on an upstream default
// (a connection string without "encrypt" trusts any certificate).
//
// preferred does not check the certificate, which is what preferred means for
// the MySQL and PostgreSQL drivers too: it protects against a passive
// listener, not against an impersonating server. verify-full checks the
// certificate, and a failed check fails the connection: no accepted mode can
// turn it into one that trusts any certificate.
func MapTLS(mode, serverName string) (msdsn.Encryption, *tls.Config, bool, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", mink.TLSDisable:
		return msdsn.EncryptionDisabled, nil, false, nil
	case mink.TLSPreferred:
		// The login packet is encrypted with a certificate that is not
		// checked; a server that mandates encryption keeps the session on it.
		return msdsn.EncryptionOff, &tls.Config{ServerName: serverName, InsecureSkipVerify: true}, true, nil
	case mink.TLSSkipVerify:
		return msdsn.EncryptionRequired, &tls.Config{ServerName: serverName, InsecureSkipVerify: true}, true, nil
	case mink.TLSVerifyFull:
		return msdsn.EncryptionRequired, &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12}, false, nil
	default:
		return 0, nil, false, fmt.Errorf("mssql: tls %q is not supported (use %s)", mode, strings.Join(mink.TLSModes(), ", "))
	}
}

// reservedProp reports whether a property names the endpoint, a credential,
// a trust decision or another setting mink owns, so it must not be passed
// through. The spellings cover the ADO, ODBC and URL forms of one keyword.
func reservedProp(key string) bool {
	switch key {
	case "encrypt", "trustservercertificate", "trust server certificate",
		"certificate", "servercertificate", "server certificate",
		"hostnameincertificate", "host name in certificate", "tlsmin", "tls":
		return true
	case "server", "data source", "address", "network address", "addr", "host",
		"port", "failoverpartner", "failover partner", "failoverport",
		"instance", "pipe", "protocol":
		return true
	case "user id", "uid", "user", "username", "password", "pwd",
		"database", "initial catalog", "change password", "changepassword":
		return true
	case "columnencryption", "column encryption setting",
		"authentication", "fedauth", "authenticator", "serverspn", "server spn",
		"failoverpartnerspn", "failover partner spn",
		"disableretry", "log", "notraceid", "epa enabled":
		return true
	default:
		return false
	}
}

// tunnelDialer dials one fixed address and ignores the one it is handed.
type tunnelDialer struct {
	dialAddr  string
	keepAlive time.Duration
}

// DialContext implements mssql.Dialer.
func (d tunnelDialer) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
	dialer := net.Dialer{KeepAlive: d.keepAlive}
	return dialer.DialContext(ctx, "tcp", d.dialAddr)
}

// HostName marks the dialer as a mssql.HostDialer. go-mssqldb then hands the
// server name over unresolved instead of looking it up on this machine, where
// a host that exists only behind the jump host has no DNS record.
func (d tunnelDialer) HostName() string { return d.dialAddr }

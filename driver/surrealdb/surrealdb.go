// Package surrealdb registers the SurrealDB driver for mink.
//
// SurrealDB speaks SurrealQL: one endpoint, POST /sql, a per-statement answer,
// and documents whose keys differ from row to row. The driver talks to that
// HTTP endpoint with the standard library only and implements database/sql's
// Connector, Conn and Rows, so Conn.Exec keeps working unchanged. Import it for
// its init side effect:
//
//	import _ "github.com/eomecon/mink/driver/surrealdb"
package surrealdb

import (
	"context"
	"crypto/tls"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/eomecon/mink"
)

// Type is the canonical driver type registered by this package.
const Type = "surrealdb"

// DefaultNamespace is used when a data source names only a database. It is
// SurrealDB's own default namespace name, not an arbitrary choice.
const DefaultNamespace = "test"

// ProbeStatement is the statement `datasource test` runs: SurrealQL has no
// "select 1", and a bare SELECT needs a FROM clause.
const ProbeStatement = "RETURN 1"

// Shape is the value-shaping rule set registered for this driver. SurrealDB
// has no column types, so the driver labels columns coarsely and lets the core
// render object and array values as compact JSON.
var Shape = mink.ValueShape{
	TimeHint:   mink.TimeHintUTC,
	NestedType: IsNestedType,
}

func init() {
	mink.Register(mink.Driver{
		Type:       Type,
		Open:       open,
		ValueShape: Shape,
		// SurrealQL has INFO, DEFINE, RETURN and LIVE statements that the SQL
		// keyword classifier misreads; every statement is a document query.
		QueryOnly: true,
		Probe:     ProbeStatement,
	})
}

// open creates the single connection used for one Exec run. One connection
// keeps the pool from opening a second HTTP session mid-batch.
func open(_ context.Context, spec mink.Spec) (*sql.DB, error) {
	cfg, err := Config(spec)
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(newConnector(cfg))
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	return db, nil
}

// Settings is the resolved connection state for one data source.
//
// BaseURL keeps the host name the certificate and the Host header are checked
// against; DialAddr is the TCP address actually used, which is the tunnel
// listener when one is active. Separating them is what keeps a jump host from
// downgrading TLS verification.
type Settings struct {
	BaseURL   string
	DialAddr  string
	TLSName   string
	Username  string
	Password  string
	Namespace string
	Database  string
	TLSConfig *tls.Config
}

// Config builds the connection settings from a spec.
//
// Only connection coordinates are read. Port must already carry the type's
// default (8000) because defaults belong to the data source layer.
func Config(spec mink.Spec) (Settings, error) {
	host := strings.TrimSpace(spec.Host)
	if host == "" {
		return Settings{}, errors.New("surrealdb: host is required")
	}
	if spec.Port < 1 || spec.Port > 65535 {
		return Settings{}, fmt.Errorf("surrealdb: port %d is out of range 1-65535", spec.Port)
	}
	if err := CheckProps(spec.Props); err != nil {
		return Settings{}, err
	}
	ns, db, err := Namespace(spec.Database, spec.Props)
	if err != nil {
		return Settings{}, err
	}
	tlsConfig, err := TLSConfig(spec.TLS, spec.ServerName())
	if err != nil {
		return Settings{}, err
	}
	scheme := "http"
	if tlsConfig != nil {
		scheme = "https"
	}
	addr := net.JoinHostPort(host, strconv.Itoa(spec.Port))
	return Settings{
		BaseURL:   scheme + "://" + addr,
		DialAddr:  spec.ConnectAddr(),
		TLSName:   spec.ServerName(),
		Username:  strings.TrimSpace(spec.Username),
		Password:  spec.Password,
		Namespace: ns,
		Database:  db,
		TLSConfig: tlsConfig,
	}, nil
}

// Namespace splits the database field into namespace and database.
//
// SurrealDB names both, so a data source writes them as ns/db (split on the
// first slash). A property named ns overrides the namespace part, and a
// database given alone picks up SurrealDB's default namespace, because a record
// that says only "app" should still connect.
func Namespace(database string, props map[string]string) (string, string, error) {
	db := strings.TrimSpace(database)
	if db == "" {
		return "", "", errors.New("surrealdb: database is required: give it as ns/db")
	}
	var ns string
	if i := strings.Index(db, "/"); i >= 0 {
		ns, db = strings.TrimSpace(db[:i]), strings.TrimSpace(db[i+1:])
	}
	if override := propNS(props); override != "" {
		ns = override
	}
	if ns == "" {
		ns = DefaultNamespace
	}
	if db == "" {
		return "", "", errors.New("surrealdb: database name is missing: give it as ns/db")
	}
	if strings.Contains(db, "/") {
		return "", "", fmt.Errorf("surrealdb: database %q must have at most one slash (ns/db)", database)
	}
	return ns, db, nil
}

// propNS reads the ns property, accepting the namespace spelling too. A
// property is free text in datasources.json, so the name is case-insensitive.
func propNS(props map[string]string) string {
	for key, value := range props {
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "ns", "namespace":
			if v := strings.TrimSpace(value); v != "" {
				return v
			}
		}
	}
	return ""
}

// CheckProps rejects properties this driver cannot use, so a typo fails at
// connect time with a message naming the accepted key instead of being
// silently dropped.
func CheckProps(props map[string]string) error {
	for key := range props {
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "ns", "namespace":
		default:
			return fmt.Errorf("surrealdb: property %q is not supported (use ns)", key)
		}
	}
	return nil
}

// TLSConfig maps a mink TLS mode onto an http.Client TLS config.
//
// SurrealDB is reached over plain HTTP or over TLS: there is no opportunistic
// mode, so preferred is rejected instead of being treated as disable.
// verify-full checks the certificate chain and the host name; skip-verify
// encrypts without checking the certificate, which README states is unsafe
// against an untrusted network.
func TLSConfig(mode, host string) (*tls.Config, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", mink.TLSDisable:
		return nil, nil
	case mink.TLSSkipVerify:
		return &tls.Config{ServerName: host, InsecureSkipVerify: true}, nil
	case mink.TLSVerifyFull:
		return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}, nil
	case mink.TLSPreferred:
		return nil, fmt.Errorf("surrealdb: tls %q is not supported: SurrealDB is HTTP or HTTPS, with no opportunistic mode (use %s)",
			mode, strings.Join(supportedTLSModes(), ", "))
	default:
		return nil, fmt.Errorf("surrealdb: tls %q is not supported (use %s)", mode, strings.Join(supportedTLSModes(), ", "))
	}
}

// supportedTLSModes is the list this driver can express.
func supportedTLSModes() []string {
	return []string{mink.TLSDisable, mink.TLSSkipVerify, mink.TLSVerifyFull}
}

// IsNestedType reports whether a column label holds a structured value. The
// driver labels such columns object or array, and the core renders them as
// compact JSON text marked json in the column tuple.
func IsNestedType(declaredType string) bool {
	switch strings.ToLower(strings.TrimSpace(declaredType)) {
	case "object", "array":
		return true
	default:
		return false
	}
}

// ParseDSN turns an integration-test DSN into a spec:
//
//	surrealdb://user:pass@127.0.0.1:8000/ns/db
func ParseDSN(dsn string) (mink.Spec, error) {
	u, err := url.Parse(strings.TrimSpace(dsn))
	if err != nil {
		return mink.Spec{}, fmt.Errorf("surrealdb: parse dsn: %w", err)
	}
	port := 8000
	if raw := u.Port(); raw != "" {
		p, err := strconv.Atoi(raw)
		if err != nil {
			return mink.Spec{}, fmt.Errorf("surrealdb: dsn port %q is not a number", raw)
		}
		port = p
	}
	spec := mink.Spec{
		Driver:   Type,
		Host:     u.Hostname(),
		Port:     port,
		Database: strings.TrimPrefix(u.Path, "/"),
	}
	if u.User != nil {
		spec.Username = u.User.Username()
		spec.Password, _ = u.User.Password()
	}
	if m := u.Query().Get("tls"); m != "" {
		spec.TLS = m
	}
	return spec, nil
}

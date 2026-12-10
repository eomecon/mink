// Package pg registers the PostgreSQL-protocol driver for mink.
//
// PostgreSQL, CockroachDB and YugabyteDB speak the PostgreSQL wire protocol, so
// one driver serves them; the data source type only contributes a default
// port. Connections go through pgx's database/sql adapter
// (github.com/jackc/pgx/v5/stdlib). Import it for its init side effect:
//
//	import _ "github.com/eomecon/mink/driver/pg"
package pg

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/eomecon/mink"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// Type is the canonical driver type registered by this package. Protocol
// aliases (postgresql, pgsql, cockroachdb, yugabytedb, ...) resolve to it in
// the data source layer.
const Type = "postgres"

func init() {
	// PostgreSQL distinguishes a zone-less timestamp from a zoned instant, so
	// the declared column type is a reliable time-shape hint.
	mink.Register(mink.Driver{Type: Type, Open: open, TimeHint: mink.TimeHintDeclared})
}

// open creates the single connection used for one Exec run, so session state
// (time zone, search_path, transaction) cannot drift between statements.
func open(_ context.Context, spec mink.Spec) (*sql.DB, error) {
	cfg, err := Config(spec)
	if err != nil {
		return nil, err
	}
	db := stdlib.OpenDB(*cfg)
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	return db, nil
}

// Config builds the pgx connection configuration from spec.
//
// Only connection coordinates are read. Port must already carry the type's
// default because defaults belong to the data source layer. The configuration
// pins the properties the output contract and credential handling depend on:
//
//   - sslmode comes from MapTLS, so a mode the driver cannot express is an
//     error instead of a silent downgrade to plaintext.
//   - sslrootcert, sslcert, sslkey and passfile are set explicitly empty, so
//     a libpq environment variable or ~/.pgpass cannot redirect trust or
//     supply a client certificate the caller never configured.
//   - the query exec mode stays pgx's default extended protocol: arguments are
//     bound by the server, never spliced into the SQL text.
func Config(spec mink.Spec) (*pgx.ConnConfig, error) {
	host := strings.TrimSpace(spec.Host)
	if host == "" {
		return nil, errors.New("postgres: host is required")
	}
	if spec.Port < 1 || spec.Port > 65535 {
		return nil, fmt.Errorf("postgres: port %d is out of range 1-65535", spec.Port)
	}
	sslmode, err := MapTLS(spec.TLS)
	if err != nil {
		return nil, err
	}

	query := url.Values{}
	query.Set("sslmode", sslmode)
	// Explicit empty values shadow the libpq defaults and environment. Without
	// them, sslmode=require would silently verify against a root certificate
	// found in the home directory.
	query.Set("sslrootcert", "")
	query.Set("sslcert", "")
	query.Set("sslkey", "")
	query.Set("passfile", "")

	keys := make([]string, 0, len(spec.Props))
	for key := range spec.Props {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if reservedProp(key) {
			return nil, fmt.Errorf("postgres: property %q is controlled by mink and cannot be overridden", key)
		}
		query.Set(key, spec.Props[key])
	}

	target := url.URL{
		Scheme:   "postgres",
		Host:     net.JoinHostPort(host, strconv.Itoa(spec.Port)),
		Path:     "/" + strings.TrimSpace(spec.Database),
		RawQuery: query.Encode(),
	}
	target.User = url.UserPassword(strings.TrimSpace(spec.Username), spec.Password)

	cfg, err := pgx.ParseConfig(target.String())
	if err != nil {
		return nil, fmt.Errorf("postgres: build connection config: %w", err)
	}
	// Pin the coordinates after parsing too. pgx falls back to the OS user name
	// when the user is empty; mink keeps the value it was given so a missing
	// user is rejected by the server, not replaced by an ambient identity.
	cfg.Host = host
	cfg.Port = uint16(spec.Port)
	cfg.User = strings.TrimSpace(spec.Username)
	cfg.Password = spec.Password
	cfg.Database = strings.TrimSpace(spec.Database)
	cfg.DefaultQueryExecMode = pgx.QueryExecModeCacheStatement
	if dialAddr := strings.TrimSpace(spec.DialAddr); dialAddr != "" {
		// The tunnel listener is local, but Host stays the real endpoint so
		// verify-full keeps checking the certificate against it.
		cfg.DialFunc = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", dialAddr)
		}
		if cfg.TLSConfig != nil {
			cfg.TLSConfig.ServerName = spec.ServerName()
		}
	}
	return cfg, nil
}

// MapTLS maps a mink TLS mode onto PostgreSQL's sslmode parameter.
//
// PostgreSQL has no "skip-verify" sslmode. sslmode=require is the equivalent:
// the connection is encrypted and the server certificate is not verified
// (unless a root certificate is configured, which mink deliberately is not).
// There is no value that means "no verification and no encryption", so no
// accepted mode needs to be rejected for that reason; an unknown mode is an
// error rather than a silent fallback.
//
// PostgreSQL's own "require" spelling is accepted as a library-level alias for
// the same setting. It is not part of mink.TLSModes and the CLI never stores
// it, because "skip-verify" is the portable name for that behavior.
func MapTLS(mode string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", mink.TLSDisable:
		return "disable", nil
	case mink.TLSSkipVerify, "require":
		return "require", nil
	case mink.TLSPreferred:
		return "prefer", nil
	case mink.TLSVerifyFull:
		return "verify-full", nil
	default:
		return "", fmt.Errorf("postgres: tls %q is not supported (use %s)", mode, strings.Join(mink.TLSModes(), ", "))
	}
}

// reservedProp reports whether a property would undermine the connection
// contract or smuggle a credential into the stored record.
func reservedProp(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "sslmode", "sslrootcert", "sslcert", "sslkey", "passfile",
		"sslpassword", "sslcertmode", "sslnegotiation",
		"host", "hostaddr", "port", "user", "password", "dbname", "database",
		"service", "servicefile":
		return true
	default:
		return false
	}
}

// Package mysql registers the MySQL-protocol driver for mink.
//
// MySQL, MariaDB, TiDB, GreatSQL, StarRocks, Doris and OceanBase all speak the
// MySQL wire protocol, so one driver serves them; the data source type only
// contributes a default port. Import it for its init side effect:
//
//	import _ "github.com/eomecon/mink/driver/mysql"
package mysql

import (
	"context"
	"crypto/tls"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"

	"github.com/eomecon/mink"

	mysqldriver "github.com/go-sql-driver/mysql"
)

// Type is the canonical driver type registered by this package. Protocol
// aliases (mariadb, tidb, ...) resolve to it in the data source layer.
const Type = "mysql"

// driverName is the database/sql name registered by go-sql-driver/mysql.
const driverName = "mysql"

func init() {
	mink.Register(mink.Driver{Type: Type, Open: open})
}

// open creates the single connection used for one Exec run, so session state
// (charset, time zone, transaction) cannot drift between statements.
func open(ctx context.Context, spec mink.Spec) (*sql.DB, error) {
	if spec.DialAddr != "" {
		// A tunnel changes the dialed address while TLS keeps verifying the
		// real host name, so the connector path is needed: a DSN string would
		// carry neither the custom dialer nor a per-run tls.Config.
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
	dsn, err := DSN(spec)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open(driverName, dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	return db, nil
}

// Connector builds a database/sql connector from spec. It is the tunnel path:
// the dialer follows DialAddr while the TLS config verifies ServerName.
func Connector(spec mink.Spec) (driver.Connector, error) {
	cfg, err := config(spec)
	if err != nil {
		return nil, err
	}
	dialAddr := spec.DialAddr
	if dialAddr != "" {
		cfg.DialFunc = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", dialAddr)
		}
		cfg.TLS = TLSConfig(spec.TLS, spec.ServerName())
		cfg.TLSConfig = ""
		// The preferred mode keeps the historical meaning: encrypt when the
		// server offers TLS, otherwise continue in plaintext.
		cfg.AllowFallbackToPlaintext = strings.EqualFold(strings.TrimSpace(spec.TLS), mink.TLSPreferred)
	}
	return mysqldriver.NewConnector(cfg)
}

// DSN builds a go-sql-driver DSN from spec.
//
// Only connection coordinates are read. Port must already carry the type's
// default because defaults belong to the data source layer. The DSN pins the
// properties the output contract depends on:
//
//   - parseTime=false: DATETIME/TIMESTAMP stay the server's text, never a
//     time.Time reformatted by the driver.
//   - interpolateParams=false: values travel through the prepared-statement
//     path, so nothing is spliced into the SQL text.
//   - charset=utf8mb4.
func DSN(spec mink.Spec) (string, error) {
	cfg, err := config(spec)
	if err != nil {
		return "", err
	}
	return cfg.FormatDSN(), nil
}

// config builds the driver configuration DSN and Connector share.
func config(spec mink.Spec) (*mysqldriver.Config, error) {
	host := strings.TrimSpace(spec.Host)
	if host == "" {
		return nil, errors.New("mysql: host is required")
	}
	if spec.Port < 1 || spec.Port > 65535 {
		return nil, fmt.Errorf("mysql: port %d is out of range 1-65535", spec.Port)
	}
	tlsValue, err := MapTLS(spec.TLS)
	if err != nil {
		return nil, err
	}

	cfg := mysqldriver.NewConfig()
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort(host, strconv.Itoa(spec.Port))
	cfg.User = strings.TrimSpace(spec.Username)
	cfg.Passwd = spec.Password
	cfg.DBName = strings.TrimSpace(spec.Database)
	cfg.ParseTime = false
	cfg.InterpolateParams = false
	cfg.TLSConfig = tlsValue
	if err := cfg.Apply(mysqldriver.Charset("utf8mb4", "")); err != nil {
		return nil, fmt.Errorf("mysql: charset: %w", err)
	}

	keys := make([]string, 0, len(spec.Props))
	for key := range spec.Props {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if reservedProp(key) {
			return nil, fmt.Errorf("mysql: property %q is controlled by mink and cannot be overridden", key)
		}
		if err := cfg.Apply(mysqldriver.AddParam(key, spec.Props[key])); err != nil {
			return nil, fmt.Errorf("mysql: property %q: %w", key, err)
		}
	}
	return cfg, nil
}

// TLSConfig builds the TLS settings for a given certificate name. A tunnel
// dials 127.0.0.1, so the driver's own default (the dialed host) would verify
// the wrong name; this helper keeps the data source host in ServerName.
func TLSConfig(mode, serverName string) *tls.Config {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case mink.TLSSkipVerify:
		return &tls.Config{InsecureSkipVerify: true}
	case mink.TLSPreferred:
		return &tls.Config{InsecureSkipVerify: true}
	case mink.TLSVerifyFull:
		return &tls.Config{ServerName: serverName, MinVersion: tls.VersionTLS12}
	default:
		return nil
	}
}

// MapTLS maps a mink TLS mode onto the driver's tls parameter. Every accepted
// mode has an exact driver value; anything else is an error rather than a
// silent fallback to plaintext.
func MapTLS(mode string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", mink.TLSDisable:
		return "false", nil
	case mink.TLSSkipVerify:
		return "skip-verify", nil
	case mink.TLSPreferred:
		return "preferred", nil
	case mink.TLSVerifyFull:
		// "true" verifies the server certificate against the system roots and
		// the host name, which is what verify-full promises.
		return "true", nil
	default:
		return "", fmt.Errorf("mysql: tls %q is not supported (use %s)", mode, strings.Join(mink.TLSModes(), ", "))
	}
}

// reservedProp reports whether a property would undermine the connection
// contract, so it must not be passed through.
func reservedProp(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "charset", "collation", "parsetime", "interpolateparams", "tls", "multistatements":
		return true
	default:
		return false
	}
}

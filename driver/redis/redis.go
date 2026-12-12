// Package redis registers the Redis driver for mink.
//
// Redis speaks its own command protocol, not SQL. The driver wraps go-redis
// behind database/sql's Connector/Conn/Rows so mink's Conn.Exec keeps working
// unchanged. Every command runs through the query path (QueryOnly: true)
// because Redis commands cannot be classified by SQL keywords. Import it for
// its init side effect:
//
//	import _ "github.com/eomecon/mink/driver/redis"
package redis

import (
	"context"
	"crypto/tls"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/eomecon/mink"
)

// Type is the canonical driver type registered by this package.
const Type = "redis"

// ProbeStatement is the command `datasource test` runs.
const ProbeStatement = "PING"

// Shape is the value-shaping rule set registered for this driver. Redis has no
// column types, so the driver labels columns coarsely and lets the core render
// nested values as compact JSON.
var Shape = mink.ValueShape{
	TimeHint:   mink.TimeHintUTC,
	NestedType: IsNestedType,
}

func init() {
	// go-redis logs dial/pool failures to os.Stderr through a process-global
	// logger. The mink library must never print, so this driver installs a
	// no-op logger; connect_failed is reported through the returned error
	// instead of a stray log line.
	redis.SetLogger(noopLogger{})
	mink.Register(mink.Driver{
		Type:       Type,
		Open:       open,
		ValueShape: Shape,
		// Redis commands are not SQL; every statement is a query.
		QueryOnly: true,
		Probe:     ProbeStatement,
	})
}

// noopLogger silences go-redis's internal logger.
type noopLogger struct{}

func (noopLogger) Printf(context.Context, string, ...interface{}) {}

// open creates the single connection used for one Exec run.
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
type Settings struct {
	Addr     string
	DialAddr string
	TLSName  string
	Password string
	DB       int
	TLS      *tls.Config

	DialTimeout  time.Duration
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
	PoolSize     int
	PoolTimeout  time.Duration

	// BinaryKeys treats string replies as raw bytes and Base64-encodes them
	// instead of handing them out as UTF-8 text. Redis strings are byte
	// strings; go-redis decodes them as Go strings, which mangles non-UTF-8
	// data. Off by default.
	BinaryKeys bool
}

// allowedProps is the set of --property keys this driver accepts.
var allowedProps = map[string]bool{
	"dial_timeout":  true,
	"read_timeout":  true,
	"write_timeout": true,
	"pool_size":     true,
	"pool_timeout":  true,
	"binary_keys":   true,
}

// reservedProps are keys that must not be set through --property because they
// are controlled by mink's own flags.
var reservedProps = map[string]bool{
	"tls":      true,
	"password": true,
	"addr":     true,
	"db":       true,
	"username": true,
	"user":     true,
}

// Config builds the connection settings from a spec.
func Config(spec mink.Spec) (Settings, error) {
	host := strings.TrimSpace(spec.Host)
	if host == "" {
		return Settings{}, errors.New("redis: host is required")
	}
	if spec.Port < 1 || spec.Port > 65535 {
		return Settings{}, fmt.Errorf("redis: port %d is out of range 1-65535", spec.Port)
	}
	if err := checkProps(spec.Props); err != nil {
		return Settings{}, err
	}
	db, err := parseDB(spec.Database)
	if err != nil {
		return Settings{}, err
	}
	tlsCfg, err := TLSConfig(spec.TLS, spec.ServerName())
	if err != nil {
		return Settings{}, err
	}
	addr := net.JoinHostPort(host, strconv.Itoa(spec.Port))
	s := Settings{
		Addr:     addr,
		DialAddr: spec.ConnectAddr(),
		TLSName:  spec.ServerName(),
		Password: spec.Password,
		DB:       db,
		TLS:      tlsCfg,
	}
	if err := applyProps(spec.Props, &s); err != nil {
		return Settings{}, err
	}
	return s, nil
}

// parseDB turns the database field into a Redis DB number (0-15). Empty means
// 0, the Redis default.
func parseDB(database string) (int, error) {
	s := strings.TrimSpace(database)
	if s == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("redis: database %q is not a number (Redis uses 0-15)", database)
	}
	if n < 0 || n > 15 {
		return 0, fmt.Errorf("redis: database %d is out of range 0-15", n)
	}
	return n, nil
}

// checkProps rejects properties this driver cannot use.
func checkProps(props map[string]string) error {
	for key := range props {
		k := strings.ToLower(strings.TrimSpace(key))
		if reservedProps[k] {
			return fmt.Errorf("redis: property %q is controlled by mink", key)
		}
		if !allowedProps[k] {
			return fmt.Errorf("redis: property %q is not supported (redis accepts only: dial_timeout, read_timeout, write_timeout, pool_size, pool_timeout, binary_keys)", key)
		}
	}
	return nil
}

// applyProps maps accepted properties onto the settings.
func applyProps(props map[string]string, s *Settings) error {
	for key, value := range props {
		k := strings.ToLower(strings.TrimSpace(key))
		v := strings.TrimSpace(value)
		switch k {
		case "dial_timeout":
			d, err := time.ParseDuration(v)
			if err != nil {
				return fmt.Errorf("redis: property dial_timeout %q: %w", v, err)
			}
			s.DialTimeout = d
		case "read_timeout":
			d, err := time.ParseDuration(v)
			if err != nil {
				return fmt.Errorf("redis: property read_timeout %q: %w", v, err)
			}
			s.ReadTimeout = d
		case "write_timeout":
			d, err := time.ParseDuration(v)
			if err != nil {
				return fmt.Errorf("redis: property write_timeout %q: %w", v, err)
			}
			s.WriteTimeout = d
		case "pool_size":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return fmt.Errorf("redis: property pool_size %q is not a positive integer", v)
			}
			s.PoolSize = n
		case "pool_timeout":
			d, err := time.ParseDuration(v)
			if err != nil {
				return fmt.Errorf("redis: property pool_timeout %q: %w", v, err)
			}
			s.PoolTimeout = d
		case "binary_keys":
			b, err := strconv.ParseBool(v)
			if err != nil {
				return fmt.Errorf("redis: property binary_keys %q is not a boolean", v)
			}
			s.BinaryKeys = b
		}
	}
	return nil
}

// TLSConfig maps a mink TLS mode onto a Redis TLS config.
//
// Redis is reached over plain TCP or over TLS: there is no opportunistic mode,
// so preferred is rejected instead of being treated as disable. verify-full
// checks the certificate chain and the host name; skip-verify encrypts without
// checking the certificate, which README states is unsafe against an
// untrusted network.
func TLSConfig(mode, host string) (*tls.Config, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", mink.TLSDisable:
		return nil, nil
	case mink.TLSSkipVerify:
		return &tls.Config{ServerName: host, InsecureSkipVerify: true}, nil
	case mink.TLSVerifyFull:
		return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}, nil
	case mink.TLSPreferred:
		return nil, fmt.Errorf("redis: tls %q is not supported: Redis is plain TCP or TLS, with no opportunistic mode (use %s)",
			mode, strings.Join(supportedTLSModes(), ", "))
	default:
		return nil, fmt.Errorf("redis: tls %q is not supported (use %s)", mode, strings.Join(supportedTLSModes(), ", "))
	}
}

// supportedTLSModes is the list this driver can express.
func supportedTLSModes() []string {
	return []string{mink.TLSDisable, mink.TLSSkipVerify, mink.TLSVerifyFull}
}

// IsNestedType reports whether a column label holds a structured value. The
// driver labels such columns array or object, and the core renders them as
// compact JSON text marked json in the column tuple.
func IsNestedType(declaredType string) bool {
	switch strings.ToLower(strings.TrimSpace(declaredType)) {
	case "array", "object":
		return true
	default:
		return false
	}
}

// newClient builds a go-redis client from resolved settings. The dial address
// is the tunnel listener when a jump host is active, while TLS keeps verifying
// the real host name.
func newClient(cfg Settings) *redis.Client {
	opts := &redis.Options{
		Addr:         cfg.DialAddr,
		Password:     cfg.Password,
		DB:           cfg.DB,
		TLSConfig:    cfg.TLS,
		MaxRetries:   0,
		DialTimeout:  5 * time.Second,
		ReadTimeout:  3 * time.Second,
		WriteTimeout: 3 * time.Second,
		// mink opens one connection per call; a pool is unnecessary.
		PoolSize:        1,
		MinIdleConns:    0,
		MaxIdleConns:    0,
		ConnMaxIdleTime: 0,
	}
	if cfg.DialTimeout > 0 {
		opts.DialTimeout = cfg.DialTimeout
	}
	if cfg.ReadTimeout > 0 {
		opts.ReadTimeout = cfg.ReadTimeout
	}
	if cfg.WriteTimeout > 0 {
		opts.WriteTimeout = cfg.WriteTimeout
	}
	if cfg.PoolSize > 0 {
		opts.PoolSize = cfg.PoolSize
	}
	if cfg.PoolTimeout > 0 {
		opts.PoolTimeout = cfg.PoolTimeout
	}
	return redis.NewClient(opts)
}

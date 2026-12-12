// Package trino registers the Trino driver for mink.
//
// Trino speaks its own HTTP client protocol (the X-Trino-* headers), so this
// driver reaches a coordinator through trino-go-client and never a Presto
// server. Import it for its init side effect:
//
//	import _ "github.com/eomecon/mink/driver/trino"
package trino

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"time"

	"github.com/eomecon/mink"

	trinoclient "github.com/trinodb/trino-go-client/trino"
)

// Type is the driver type registered by this package. The Presto client
// protocol differs, so there is no presto alias for it.
const Type = "trino"

// Defaults for the HTTP client this driver builds itself.
const (
	defaultDialTimeout = 15 * time.Second
	defaultKeepAlive   = 30 * time.Second
	defaultSource      = "mink"
	defaultTimeZone    = "UTC"
)

// Shape is the value-shaping rule set registered for this driver.
//
// TimeHintDeclared fits Trino because the client reports the server's own type
// name: DATE stays a calendar date and TIMESTAMP stays a zone-less wall clock,
// while TIMESTAMP WITH TIME ZONE is rendered as the instant it is. TIME has no
// date to anchor to, so rows.go turns it into text before the core sees it.
var Shape = mink.ValueShape{TimeHint: mink.TimeHintDeclared, NestedType: NestedType}

func init() {
	mink.Register(mink.Driver{Type: Type, Open: open, ValueShape: Shape})
}

// open creates the single connection used for one Exec run, so session state
// (USE, SET SESSION, prepared statements) cannot drift between statements.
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

// Connector builds the database/sql connector for spec: the Trino client's
// connector with the value shaping of shape.go on top.
func Connector(spec mink.Spec) (driver.Connector, error) {
	cfg, err := Config(spec)
	if err != nil {
		return nil, err
	}
	inner, err := trinoclient.NewConnector(cfg)
	if err != nil {
		return nil, fmt.Errorf("trino: %w", err)
	}
	return wrapConnector(inner), nil
}

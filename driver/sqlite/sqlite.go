// Package sqlite registers the SQLite driver for mink.
//
// It is a thin adapter over modernc.org/sqlite, a pure-Go build of SQLite, so
// the CLI needs no cgo and no database server. Import it for its init side
// effect:
//
//	import _ "github.com/eomecon/mink/driver/sqlite"
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/eomecon/mink"
	_ "modernc.org/sqlite"
)

// Driver types registered by this package.
const (
	// Type is the canonical type stored in datasources.json.
	Type = "sqlite"
	// AliasType is accepted so muscle memory from other tools still works.
	AliasType = "sqlite3"
)

// sqliteDriverName is the database/sql driver name registered by
// modernc.org/sqlite.
const sqliteDriverName = "sqlite"

func init() {
	// SQLite does not enforce column types, so a declared TIMESTAMP or
	// DATETIME is only a hint: every time.Time is an absolute instant and is
	// rendered in UTC with its "Z" designator.
	mink.Register(mink.Driver{Type: Type, Open: open, TimeHint: mink.TimeHintUTC})
	mink.Register(mink.Driver{Type: AliasType, Open: open, TimeHint: mink.TimeHintUTC})
}

// open creates the single connection used for one Exec run. Capping the pool at
// one connection keeps ":memory:" databases alive between statements, because
// every new connection would otherwise get its own empty database.
func open(ctx context.Context, spec mink.Spec) (*sql.DB, error) {
	target := spec.DSN
	if strings.TrimSpace(target) == "" {
		target = spec.Path
	}
	dsn, err := DSN(target)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open(sqliteDriverName, dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	return db, nil
}

// DSN turns a data source path into a modernc.org/sqlite connection string.
// ":memory:" and strings that already carry a "file:" prefix pass through.
func DSN(path string) (string, error) {
	p := strings.TrimSpace(path)
	if p == "" {
		return "", errors.New("sqlite: empty path")
	}
	if p == ":memory:" || strings.HasPrefix(p, "file:") {
		return p, nil
	}
	if strings.ContainsAny(p, "?#") {
		return "", errors.New("sqlite: path must not contain '?' or '#': " + p)
	}
	// busy_timeout keeps concurrent writers from failing immediately; foreign
	// keys are on because agents write schema, not legacy data.
	return "file:" + p + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)", nil
}

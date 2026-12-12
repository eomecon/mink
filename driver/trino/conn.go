package trino

import (
	"context"
	"database/sql/driver"
	"errors"
)

// wrapConnector puts the value shaping in front of a connector.
func wrapConnector(inner driver.Connector) driver.Connector {
	return &connector{inner: inner}
}

// connector wraps the Trino client's connector so every row value passes shape
// before the core sees it. Connection setup, the HTTP protocol and errors stay
// upstream's.
type connector struct {
	inner driver.Connector
}

// Connect implements driver.Connector.
func (c *connector) Connect(ctx context.Context) (driver.Conn, error) {
	ci, err := c.inner.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &conn{Conn: ci}, nil
}

// Driver implements driver.Connector.
func (c *connector) Driver() driver.Driver { return c.inner.Driver() }

// conn wraps a driver.Conn and hands out shaped statements.
type conn struct{ driver.Conn }

// Prepare implements driver.Conn.
func (c *conn) Prepare(query string) (driver.Stmt, error) {
	si, err := c.Conn.Prepare(query)
	if err != nil {
		return nil, err
	}
	return &stmt{Stmt: si}, nil
}

// PrepareContext implements driver.ConnPrepareContext.
func (c *conn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	var (
		si  driver.Stmt
		err error
	)
	if p, ok := c.Conn.(driver.ConnPrepareContext); ok {
		si, err = p.PrepareContext(ctx, query)
	} else {
		si, err = c.Conn.Prepare(query)
	}
	if err != nil {
		return nil, err
	}
	return &stmt{Stmt: si}, nil
}

// Ping implements driver.Pinger. The method is named Ping, not PingContext,
// because that is what database/sql looks for; the leading PingContext would
// leave the wrapper without a pinger and Open would never check the
// connection.
func (c *conn) Ping(ctx context.Context) error {
	if p, ok := c.Conn.(driver.Pinger); ok {
		return p.Ping(ctx)
	}
	return nil
}

// IsValid implements driver.Validator.
func (c *conn) IsValid() bool {
	if v, ok := c.Conn.(driver.Validator); ok {
		return v.IsValid()
	}
	return true
}

// ResetSession implements driver.SessionResetter.
func (c *conn) ResetSession(ctx context.Context) error {
	if r, ok := c.Conn.(driver.SessionResetter); ok {
		return r.ResetSession(ctx)
	}
	return nil
}

// CheckNamedValue implements driver.NamedValueChecker.
func (c *conn) CheckNamedValue(nv *driver.NamedValue) error {
	if checker, ok := c.Conn.(driver.NamedValueChecker); ok {
		return checker.CheckNamedValue(nv)
	}
	return nil
}

// stmt wraps a driver.Stmt so its result sets are shaped.
type stmt struct{ driver.Stmt }

// Query implements driver.Stmt.
func (s *stmt) Query(args []driver.Value) (driver.Rows, error) {
	rs, err := s.Stmt.Query(args)
	if err != nil {
		return nil, err
	}
	return &rows{Rows: rs}, nil
}

// Exec implements driver.Stmt.
func (s *stmt) Exec(args []driver.Value) (driver.Result, error) {
	return s.Stmt.Exec(args)
}

// QueryContext implements driver.StmtQueryContext.
func (s *stmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	var (
		rs  driver.Rows
		err error
	)
	if q, ok := s.Stmt.(driver.StmtQueryContext); ok {
		rs, err = q.QueryContext(ctx, args)
	} else {
		var vals []driver.Value
		if vals, err = values(args); err != nil {
			return nil, err
		}
		rs, err = s.Stmt.Query(vals)
	}
	if err != nil {
		return nil, err
	}
	return &rows{Rows: rs}, nil
}

// ExecContext implements driver.StmtExecContext.
func (s *stmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	if e, ok := s.Stmt.(driver.StmtExecContext); ok {
		return e.ExecContext(ctx, args)
	}
	vals, err := values(args)
	if err != nil {
		return nil, err
	}
	return s.Stmt.Exec(vals)
}

// values converts named arguments to the positional form the non-context
// statement methods take. Named parameters have no positional meaning, so they
// are refused the way database/sql refuses them on that path.
func values(args []driver.NamedValue) ([]driver.Value, error) {
	out := make([]driver.Value, len(args))
	for i, nv := range args {
		if nv.Name != "" {
			return nil, errors.New("trino: named parameters are not supported")
		}
		out[i] = nv.Value
	}
	return out, nil
}

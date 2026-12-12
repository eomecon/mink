package mssql

import (
	"context"
	"database/sql/driver"
	"errors"
	"io"
)

// The fake below stands in for go-mssqldb's connector and hands over the Go
// shapes its decoders produce (see shape_test.go), so the whole path from a
// wrapped driver to the envelope can run without a server.

type fakeColumn struct{ name, dbType string }

type fakeRows struct {
	columns []fakeColumn
	values  [][]driver.Value
	next    int
}

func (r *fakeRows) Columns() []string {
	out := make([]string, len(r.columns))
	for i, col := range r.columns {
		out[i] = col.name
	}
	return out
}

func (r *fakeRows) Close() error { return nil }

func (r *fakeRows) Next(dest []driver.Value) error {
	if r.next >= len(r.values) {
		return io.EOF
	}
	copy(dest, r.values[r.next])
	r.next++
	return nil
}

// ColumnTypeDatabaseTypeName panics for one column on purpose: go-mssqldb
// does the same for a type id it has no name for.
func (r *fakeRows) ColumnTypeDatabaseTypeName(index int) string {
	if r.columns[index].dbType == "PANIC" {
		panic("not implemented makeGoLangTypeName for type 31")
	}
	return r.columns[index].dbType
}

type fakeResult int64

func (r fakeResult) LastInsertId() (int64, error) { return 0, nil }
func (r fakeResult) RowsAffected() (int64, error) { return int64(r), nil }

type fakeStmt struct{ rows *fakeRows }

func (s *fakeStmt) Close() error  { return nil }
func (s *fakeStmt) NumInput() int { return -1 }
func (s *fakeStmt) Exec([]driver.Value) (driver.Result, error) {
	return fakeResult(3), nil
}
func (s *fakeStmt) Query([]driver.Value) (driver.Rows, error) { return s.rows, nil }
func (s *fakeStmt) ExecContext(context.Context, []driver.NamedValue) (driver.Result, error) {
	return s.Exec(nil)
}
func (s *fakeStmt) QueryContext(context.Context, []driver.NamedValue) (driver.Rows, error) {
	return s.Query(nil)
}

type fakeConn struct{ rows *fakeRows }

func (c *fakeConn) Prepare(string) (driver.Stmt, error) { return &fakeStmt{rows: c.rows}, nil }
func (c *fakeConn) Close() error                        { return nil }
func (c *fakeConn) Begin() (driver.Tx, error) {
	return nil, errors.New("fake: transactions are not supported")
}
func (c *fakeConn) Ping(context.Context) error { return nil }

type fakeConnector struct{ rows *fakeRows }

func (c fakeConnector) Connect(context.Context) (driver.Conn, error) {
	return &fakeConn{rows: c.rows}, nil
}

type fakeDriver struct{}

func (fakeDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("fake: open through the connector")
}

func (c fakeConnector) Driver() driver.Driver { return fakeDriver{} }

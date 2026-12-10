package mink_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/eomecon/mink"
)

// The fake driver below returns the Go shapes pgx's database/sql adapter hands
// back, so the core's type-name, encoding and value handling can be exercised
// without a PostgreSQL server.

type fakeColumn struct {
	name   string
	dbType string
}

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

func (r *fakeRows) ColumnTypeDatabaseTypeName(index int) string {
	return r.columns[index].dbType
}

type fakeConn struct{ rows *fakeRows }

func (c *fakeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("fake: prepared statements are not supported")
}

func (c *fakeConn) Close() error { return nil }

func (c *fakeConn) Begin() (driver.Tx, error) {
	return nil, errors.New("fake: transactions are not supported")
}

func (c *fakeConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	return c.rows, nil
}

type fakeConnector struct{ rows *fakeRows }

func (c fakeConnector) Connect(context.Context) (driver.Conn, error) {
	return &fakeConn{rows: c.rows}, nil
}

func (c fakeConnector) Driver() driver.Driver { return fakeValueDriver{} }

type fakeValueDriver struct{}

func (fakeValueDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("fake: open through the connector")
}

func init() {
	mink.Register(mink.Driver{Type: "fake-values", Open: func(context.Context, mink.Spec) (*sql.DB, error) {
		plus8 := time.FixedZone("+08", 8*3600)
		rows := &fakeRows{
			columns: []fakeColumn{
				{name: "n", dbType: "NUMERIC"},
				{name: "d", dbType: "DATE"},
				{name: "ts", dbType: "TIMESTAMP"},
				{name: "tstz", dbType: "TIMESTAMPTZ"},
				{name: "b", dbType: "BYTEA"},
				{name: "j", dbType: "JSONB"},
				{name: "a", dbType: "_INT4"},
				{name: "bits", dbType: "BIT"},
			},
			values: [][]driver.Value{{
				"0.12345678901234567890123456789",
				time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC),
				time.Date(2024, 1, 2, 3, 4, 5, 123456000, time.UTC),
				time.Date(2024, 1, 2, 3, 4, 5, 0, plus8),
				[]byte{0x00, 0xff},
				[]byte(`{"b":1,"a":2}`),
				"{1,2,3}",
				"101",
			}},
		}
		return sql.OpenDB(fakeConnector{rows: rows}), nil
	}, TimeHint: mink.TimeHintDeclared})
}

// TestPostgresValueShapesGoThroughExec drives the same value shapes pgx
// produces through Conn.Exec and checks the envelope: exact numeric text, the
// three date/time layouts, bytea as Base64, json and arrays untouched, and a
// textual BIT value that does not claim Base64.
func TestPostgresValueShapesGoThroughExec(t *testing.T) {
	conn, err := mink.Open(context.Background(), mink.Spec{Driver: "fake-values", DSN: "fake"})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()

	batch := exec(t, conn, mink.Opts{}, "select * from fake")
	if !batch.Success {
		t.Fatalf("success = false: %+v", batch.Results)
	}
	res := batch.Results[0]
	if len(res.Rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(res.Rows))
	}
	row := res.Rows[0]

	want := []any{
		"0.12345678901234567890123456789",
		"2024-01-02",
		"2024-01-02T03:04:05.123456",
		"2024-01-01T19:04:05Z",
		"AP8=",
		`{"b":1,"a":2}`,
		"{1,2,3}",
		"101",
	}
	for i, w := range want {
		if got := row[i]; got != w {
			t.Errorf("column %d (%s) = %#v, want %#v", i, res.Cols[i][0], got, w)
		}
	}

	wantTypes := []string{"NUMERIC", "DATE", "TIMESTAMP", "TIMESTAMPTZ", "BYTEA", "JSONB", "_INT4", "BIT"}
	for i, w := range wantTypes {
		if got := res.Cols[i][1]; got != w {
			t.Errorf("column %d type = %q, want %q", i, got, w)
		}
	}

	if enc := res.Cols[4][2]; enc != mink.EncodingBase64 {
		t.Errorf("bytea encoding = %q, want %q", enc, mink.EncodingBase64)
	}
	if enc := res.Cols[7][2]; enc != "" {
		t.Errorf("bit encoding = %q, want empty for a textual value", enc)
	}
}

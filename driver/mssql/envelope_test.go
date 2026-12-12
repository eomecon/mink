package mssql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/base64"
	"testing"
	"time"

	"github.com/eomecon/mink"

	"github.com/microsoft/go-mssqldb"
)

// guidType is the driver's own uniqueidentifier value, used to produce the
// sixteen wire bytes its reader hands over.
type guidType = mssql.UniqueIdentifier

func init() {
	plus8 := time.FixedZone("", 8*3600)
	var guid guidType
	_ = guid.UnmarshalJSON([]byte(`"01234567-89AB-CDEF-0123-456789ABCDEF"`))
	wire, _ := guid.Value()
	utc := time.UTC
	rows := &fakeRows{
		columns: []fakeColumn{
			{"d", "DATE"}, {"t", "TIME"}, {"dt2", "DATETIME2"}, {"dto", "DATETIMEOFFSET"},
			{"dec", "DECIMAL"}, {"m", "MONEY"}, {"g", "UNIQUEIDENTIFIER"}, {"r", "REAL"},
			{"f", "FLOAT"}, {"n", "BIGINT"}, {"b", "VARBINARY"}, {"s", "NVARCHAR"},
			{"nil", "NVARCHAR"}, {"untyped", "PANIC"}, {"rv", "BINARY"}, {"nb", "BINARY"},
		},
		values: [][]driver.Value{{
			time.Date(2026, 12, 11, 0, 0, 0, 0, utc),
			time.Date(1, 1, 1, 13, 4, 5, 123456700, utc),
			time.Date(2026, 12, 11, 13, 4, 5, 123456700, utc),
			time.Date(2026, 12, 11, 13, 4, 5, 0, plus8),
			[]byte("123.4567"), []byte("1234.5678"), wire, float64(0.10000000149011612),
			3.5, int64(-9223372036854775808), []byte{0x00, 0xff}, "text",
			nil, int64(7), []byte{1, 0}, nil,
		}},
	}
	mink.Register(mink.Driver{Type: "fake-mssql-values", ValueShape: Shape, Open: func(context.Context, mink.Spec) (*sql.DB, error) {
		return sql.OpenDB(wrapConnector(fakeConnector{rows: rows})), nil
	}})
}

// TestShapedValuesGoThroughExec drives the wrapped driver through Conn.Exec
// and checks the whole envelope: wall clocks without a zone suffix, the
// DATETIMEOFFSET instant in UTC, exact decimals, the GUID text, REAL at its
// own precision, Base64 with its marker, and the server's own type names.
func TestShapedValuesGoThroughExec(t *testing.T) {
	conn, err := mink.Open(context.Background(), mink.Spec{Driver: "fake-mssql-values", DSN: "fake"})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()

	batch, err := conn.Exec(context.Background(), []mink.Stmt{
		{SQL: "select * from fake"},
		{SQL: "create table t(i int)"},
	}, mink.Opts{})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !batch.Success {
		t.Fatalf("success = false: %+v", batch.Results)
	}
	res := batch.Results[0]
	if res.Outcome != mink.OutcomeRows || res.Count != 1 || len(res.Rows) != 1 {
		t.Fatalf("query result = outcome %q count %d rows %d", res.Outcome, res.Count, len(res.Rows))
	}
	affected := batch.Results[1]
	if affected.Outcome != mink.OutcomeAffected || affected.Count != 3 {
		t.Errorf("write result = outcome %q count %d, want affected with the driver's count", affected.Outcome, affected.Count)
	}

	row := res.Rows[0]
	want := []any{
		"2026-12-11", "13:04:05.1234567", "2026-12-11T13:04:05.1234567", "2026-12-11T05:04:05Z",
		"123.4567", "1234.5678", "01234567-89AB-CDEF-0123-456789ABCDEF", "0.1",
		"3.5", "-9223372036854775808", base64.StdEncoding.EncodeToString([]byte{0x00, 0xff}), "text",
		nil, "7", base64.StdEncoding.EncodeToString([]byte{1, 0}), nil,
	}
	for i, w := range want {
		if got := row[i]; got != w {
			t.Errorf("column %d (%s) = %#v, want %#v", i, res.Cols[i][0], got, w)
		}
	}
	wantTypes := []string{
		"DATE", "TIME", "DATETIME2", "DATETIMEOFFSET", "DECIMAL", "MONEY", "UNIQUEIDENTIFIER", "REAL",
		"FLOAT", "BIGINT", "VARBINARY", "NVARCHAR", "NVARCHAR", "INTEGER", "BINARY", "BINARY",
	}
	for i, w := range wantTypes {
		if got := res.Cols[i][1]; got != w {
			t.Errorf("column %d type = %q, want %q", i, got, w)
		}
	}
	for _, i := range []int{0, 1, 2, 4, 5, 6, 7, 12, 13} {
		if got := res.Cols[i][2]; got != "" {
			t.Errorf("column %d (%s) encoding = %q, want empty", i, res.Cols[i][0], got)
		}
	}
	for _, i := range []int{10, 14, 15} {
		if got := res.Cols[i][2]; got != mink.EncodingBase64 {
			t.Errorf("column %d (%s) encoding = %q, want %q", i, res.Cols[i][0], got, mink.EncodingBase64)
		}
	}
}

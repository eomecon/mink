package mink_test

import (
	"context"
	"encoding/base64"
	"math"
	"strconv"
	"testing"

	"github.com/eomecon/mink"
	_ "github.com/eomecon/mink/driver/sqlite"
)

// openMemory returns a connection to a fresh in-memory SQLite database.
func openMemory(t *testing.T) *mink.Conn {
	t.Helper()
	conn, err := mink.Open(context.Background(), mink.Spec{Driver: "sqlite", DSN: ":memory:"})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	return conn
}

func exec(t *testing.T, conn *mink.Conn, opts mink.Opts, stmts ...string) mink.Batch {
	t.Helper()
	list := make([]mink.Stmt, len(stmts))
	for i, s := range stmts {
		list[i] = mink.Stmt{SQL: s}
	}
	batch, err := conn.Exec(context.Background(), list, opts)
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	return batch
}

// TestSingleStatement checks one statement in isolation.
func TestSingleStatement(t *testing.T) {
	conn := openMemory(t)
	batch := exec(t, conn, mink.Opts{}, "select 1 as one")
	if !batch.Success {
		t.Fatalf("success = false: %+v", batch.Results)
	}
	if batch.Version != mink.SchemaVersion {
		t.Errorf("version = %d, want %d", batch.Version, mink.SchemaVersion)
	}
	res := batch.Results[0]
	if res.Outcome != mink.OutcomeRows {
		t.Errorf("outcome = %q, want %q", res.Outcome, mink.OutcomeRows)
	}
	if res.Rows[0][0] != "1" {
		t.Errorf("value = %#v, want \"1\"", res.Rows[0][0])
	}
}

// TestStatementsRunInOrder covers a schema statement followed by data.
func TestStatementsRunInOrder(t *testing.T) {
	conn := openMemory(t)
	batch := exec(t, conn, mink.Opts{},
		"create table t(id integer primary key, name text)",
		"insert into t(name) values ('a'), ('b')",
		"select id, name from t order by id",
	)
	if !batch.Success {
		t.Fatalf("success = false: %+v", batch.Results)
	}
	if len(batch.Results) != 3 {
		t.Fatalf("results = %d, want 3", len(batch.Results))
	}
	if got := batch.Results[1].Outcome; got != mink.OutcomeAffected {
		t.Errorf("insert outcome = %q, want %q", got, mink.OutcomeAffected)
	}
	if got := batch.Results[1].Count; got != 2 {
		t.Errorf("insert count = %d, want 2", got)
	}
	rows := batch.Results[2].Rows
	if len(rows) != 2 || len(rows[0]) != 2 {
		t.Fatalf("rows = %v, want 2x2", rows)
	}
	if rows[0][1] != "a" || rows[1][1] != "b" {
		t.Errorf("rows = %v, want names in insert order", rows)
	}
}

// TestStopsAtFirstErrorAndSkipsRest covers error attribution and Skipped.
func TestStopsAtFirstErrorAndSkipsRest(t *testing.T) {
	conn := openMemory(t)
	batch := exec(t, conn, mink.Opts{},
		"create table t(i integer)",
		"insert into no_such_table values (1)",
		"insert into t values (2)",
	)
	if batch.Success {
		t.Fatal("success = true, want false")
	}
	if len(batch.Results) != 2 {
		t.Fatalf("results = %d, want 2 (the failing statement is included)", len(batch.Results))
	}
	failed := batch.Results[1]
	if failed.Outcome != mink.OutcomeFailed || failed.Error == nil {
		t.Fatalf("failed result = %+v", failed)
	}
	if failed.Error.Code != mink.CodeStatementFailed {
		t.Errorf("code = %q, want %q", failed.Error.Code, mink.CodeStatementFailed)
	}
	if len(batch.Skipped) != 1 || batch.Skipped[0].Stmt != "insert into t values (2)" {
		t.Fatalf("skipped = %+v", batch.Skipped)
	}
	// The skipped insert really did not run.
	check := exec(t, conn, mink.Opts{}, "select count(*) as n from t")
	if check.Results[0].Rows[0][0] != "0" {
		t.Errorf("rows after failure = %v, want 0", check.Results[0].Rows[0][0])
	}
}

// TestNumbersComeBackAsStrings pins the precision contract: ints, 64-bit
// integers and floats are strings, and the values survive the trip.
func TestNumbersComeBackAsStrings(t *testing.T) {
	conn := openMemory(t)
	const maxInt = int64(math.MaxInt64)
	batch := exec(t, conn, mink.Opts{},
		"create table nums(i integer, big integer, f real)",
		"insert into nums values (1, 9223372036854775807, 3.14)",
		"select i, big, f from nums",
	)
	if !batch.Success {
		t.Fatalf("success = false: %+v", batch.Results)
	}
	row := batch.Results[2].Rows[0]
	want := []string{"1", strconv.FormatInt(maxInt, 10), strconv.FormatFloat(3.14, 'g', -1, 64)}
	for i, w := range want {
		got, ok := row[i].(string)
		if !ok {
			t.Fatalf("column %d = %#v, want string", i, row[i])
		}
		if got != w {
			t.Errorf("column %d = %q, want %q", i, got, w)
		}
	}
	if parsedBig, err := strconv.ParseInt(row[1].(string), 10, 64); err != nil || parsedBig != maxInt {
		t.Errorf("big int round trip = %v, %v", parsedBig, err)
	}
	parsedFloat, err := strconv.ParseFloat(row[2].(string), 64)
	if err != nil || parsedFloat != 3.14 || math.Float64bits(parsedFloat) != math.Float64bits(3.14) {
		t.Errorf("float round trip = %v, %v", parsedFloat, err)
	}
}

// TestSQLiteTimeColumnsKeepUTCDesignator is the regression guard for SQLite:
// it does not enforce column types, so a TIMESTAMP or DATETIME declaration
// must not strip the "Z" from an absolute instant.
func TestSQLiteTimeColumnsKeepUTCDesignator(t *testing.T) {
	conn := openMemory(t)
	batch := exec(t, conn, mink.Opts{},
		"create table e(ts timestamp, dt datetime)",
		"insert into e values ('2026-12-11T05:00:00Z', '2026-12-11T05:00:00Z')",
		"select ts, dt from e",
	)
	if !batch.Success {
		t.Fatalf("success = false: %+v", batch.Results)
	}
	res := batch.Results[2]
	if len(res.Rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(res.Rows))
	}
	for i, want := range []string{"2026-12-11T05:00:00Z", "2026-12-11T05:00:00Z"} {
		if got := res.Rows[0][i]; got != want {
			t.Errorf("column %d (%s) = %#v, want %q", i, res.Cols[i][0], got, want)
		}
	}
	for i, want := range []string{"TIMESTAMP", "DATETIME"} {
		if got := res.Cols[i][1]; got != want {
			t.Errorf("column %d type = %q, want %q", i, got, want)
		}
	}
}

// TestDuplicateColumnNames keeps repeated names distinguishable.
func TestDuplicateColumnNames(t *testing.T) {
	conn := openMemory(t)
	batch := exec(t, conn, mink.Opts{}, "select 1 as a, 2 as a, 3 as a")
	cols := batch.Results[0].Cols
	if len(cols) != 3 {
		t.Fatalf("cols = %d, want 3", len(cols))
	}
	for i, want := range []string{"a", "a#2", "a#3"} {
		if cols[i][0] != want {
			t.Errorf("cols[%d][0] = %q, want %q", i, cols[i][0], want)
		}
	}
	if len(batch.Results[0].Rows[0]) != 3 {
		t.Errorf("row = %v, want one value per column", batch.Results[0].Rows[0])
	}
}

// TestBinaryIsBase64 covers Base64 values and the encoding marker.
func TestBinaryIsBase64(t *testing.T) {
	conn := openMemory(t)
	batch := exec(t, conn, mink.Opts{},
		"create table b(blob_col blob)",
		"insert into b values (x'0102ff')",
		"select blob_col from b",
	)
	if !batch.Success {
		t.Fatalf("success = false: %+v", batch.Results)
	}
	res := batch.Results[2]
	if res.Cols[0][2] != mink.EncodingBase64 {
		t.Errorf("encoding = %q, want %q", res.Cols[0][2], mink.EncodingBase64)
	}
	if got, want := res.Rows[0][0], base64.StdEncoding.EncodeToString([]byte{0x01, 0x02, 0xff}); got != want {
		t.Errorf("value = %#v, want %q", got, want)
	}
}

// TestPreviewTruncatesButCountsAll keeps truncation observable.
func TestPreviewTruncatesButCountsAll(t *testing.T) {
	conn := openMemory(t)
	exec(t, conn, mink.Opts{},
		"create table t(i integer)",
		"insert into t values (1), (2), (3), (4), (5)",
	)
	limited := exec(t, conn, mink.Opts{Preview: 2}, "select i from t order by i")
	res := limited.Results[0]
	if len(res.Rows) != 2 || res.Count != 5 {
		t.Errorf("rows = %d, count = %d; want 2 rows of 5", len(res.Rows), res.Count)
	}
	all := exec(t, conn, mink.Opts{Full: true}, "select i from t order by i")
	if len(all.Results[0].Rows) != 5 {
		t.Errorf("full rows = %d, want 5", len(all.Results[0].Rows))
	}
	if got := exec(t, conn, mink.Opts{}, "select i from t").Results[0]; len(got.Rows) != 5 || got.Count != 5 {
		t.Errorf("default preview rows = %d, count = %d; want 5 rows under the default cap", len(got.Rows), got.Count)
	}
}

// TestExecRejectsBadInput covers the error return path.
func TestExecRejectsBadInput(t *testing.T) {
	ctx := context.Background()
	if _, err := mink.Open(ctx, mink.Spec{Driver: "nope", DSN: ":memory:"}); err == nil {
		t.Error("unknown driver: want error")
	}
	conn := openMemory(t)
	if _, err := conn.Exec(ctx, nil, mink.Opts{}); err != mink.ErrNoStatements {
		t.Errorf("no statements: err = %v, want %v", err, mink.ErrNoStatements)
	}
	if err := conn.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if _, err := conn.Exec(ctx, []mink.Stmt{{SQL: "select 1"}}, mink.Opts{}); err != mink.ErrClosed {
		t.Errorf("after close: err = %v, want %v", err, mink.ErrClosed)
	}
}

// TestIsQuery documents the statement classification the core relies on.
func TestIsQuery(t *testing.T) {
	cases := map[string]bool{
		"select 1":               true,
		"  -- comment\nselect 1": true,
		"/* c */ WITH x AS (select 1) select * from x": true,
		"pragma table_info(t)":                         true,
		"explain select 1":                             true,
		// SHOW and friends were handed to Exec before, which threw their rows
		// away and answered "affected" — this is the regression this guards.
		"show databases":                       true,
		"SHOW TABLES":                          true,
		"show grants for current_user()":       true,
		"desc t":                               true,
		"describe t":                           true,
		"help":                                 true,
		"  -- leading note\nshow tables":       true,
		"/* c */ show full processlist":        true,
		"call p()":                             true,
		"execute stmt":                         true,
		"table t":                              true,
		"values (1), (2)":                      true,
		"create table t(i int)":                false,
		"insert into t values (1)":             false,
		"insert into t values (1) returning i": true,
		"delete from t":                        false,
		"update t set i = 1":                   false,
		"merge into t using s on t.i = s.i when matched then update set i = s.i": false,
		"set @x = 1":        false,
		"use app":           false,
		"begin":             true,
		"begin transaction": false,
		"begin tran":        false,
		"begin try select 1 end try begin catch select 2 end catch": true,
		"begin select 1 end":       true,
		"commit":                   false,
		"truncate table t":         false,
		"grant select on t to app": false,
	}
	for sqlText, want := range cases {
		if got := mink.IsQuery(sqlText); got != want {
			t.Errorf("IsQuery(%q) = %v, want %v", sqlText, got, want)
		}
	}
}

package redis_test

import (
	"context"
	"database/sql/driver"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"

	"github.com/eomecon/mink"
	"github.com/eomecon/mink/driver/redis"
)

// TestConfig pins the resolved connection state.
func TestConfig(t *testing.T) {
	cfg, err := redis.Config(mink.Spec{Host: "redis.internal", Port: 6379})
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	if cfg.Addr != "redis.internal:6379" {
		t.Errorf("Addr = %q", cfg.Addr)
	}
	if cfg.DB != 0 {
		t.Errorf("DB = %d, want 0", cfg.DB)
	}
	if cfg.TLS != nil {
		t.Error("TLS is set for the default (disabled) mode")
	}

	cases := []struct {
		name string
		mut  func(*mink.Spec)
		want string
	}{
		{"missing host", func(s *mink.Spec) { s.Host = "" }, "host is required"},
		{"port zero", func(s *mink.Spec) { s.Port = 0 }, "out of range"},
		{"bad database", func(s *mink.Spec) { s.Database = "abc" }, "not a number"},
		{"database out of range", func(s *mink.Spec) { s.Database = "16" }, "out of range 0-15"},
		{"negative database", func(s *mink.Spec) { s.Database = "-1" }, "out of range 0-15"},
		{"unknown property", func(s *mink.Spec) { s.Props = map[string]string{"foo": "bar"} }, "not supported"},
		{"reserved property tls", func(s *mink.Spec) { s.Props = map[string]string{"tls": "yes"} }, "controlled by mink"},
		{"reserved property password", func(s *mink.Spec) { s.Props = map[string]string{"password": "x"} }, "controlled by mink"},
		{"reserved property db", func(s *mink.Spec) { s.Props = map[string]string{"db": "0"} }, "controlled by mink"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := mink.Spec{Host: "redis.internal", Port: 6379}
			tc.mut(&spec)
			if _, err := redis.Config(spec); err == nil {
				t.Fatal("want an error")
			} else if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %q, want it to contain %q", err, tc.want)
			}
		})
	}
}

// TestConfigDatabase pins the DB number parsing.
func TestConfigDatabase(t *testing.T) {
	for _, tc := range []struct {
		db   string
		want int
	}{
		{"", 0},
		{"0", 0},
		{"5", 5},
		{"15", 15},
	} {
		cfg, err := redis.Config(mink.Spec{Host: "redis.internal", Port: 6379, Database: tc.db})
		if err != nil {
			t.Fatalf("Config(db=%q): %v", tc.db, err)
		}
		if cfg.DB != tc.want {
			t.Errorf("Config(db=%q).DB = %d, want %d", tc.db, cfg.DB, tc.want)
		}
	}
}

// TestConfigProperties pins the accepted property keys.
func TestConfigProperties(t *testing.T) {
	cfg, err := redis.Config(mink.Spec{
		Host: "redis.internal",
		Port: 6379,
		Props: map[string]string{
			"dial_timeout":  "10s",
			"read_timeout":  "5s",
			"write_timeout": "5s",
			"pool_size":     "2",
			"pool_timeout":  "3s",
			"binary_keys":   "true",
		},
	})
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	if cfg.DialTimeout.Seconds() != 10 {
		t.Errorf("DialTimeout = %v", cfg.DialTimeout)
	}
	if cfg.ReadTimeout.Seconds() != 5 {
		t.Errorf("ReadTimeout = %v", cfg.ReadTimeout)
	}
	if cfg.PoolSize != 2 {
		t.Errorf("PoolSize = %d", cfg.PoolSize)
	}
	if !cfg.BinaryKeys {
		t.Error("BinaryKeys = false, want true")
	}

	// A non-boolean binary_keys is rejected.
	if _, err := redis.Config(mink.Spec{Host: "h", Port: 6379, Props: map[string]string{"binary_keys": "yes"}}); err == nil {
		t.Error("binary_keys=yes: want an error")
	}
}

// TestBinaryKeysBase64 proves --property binary_keys=true turns a scalar string
// into Base64 with the base64 marker, through the real core.
func TestBinaryKeysBase64(t *testing.T) {
	srv, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	defer srv.Close()
	srv.Set("blob", "hello")

	spec := mink.Spec{
		Driver: redis.Type,
		Host:   srv.Host(),
		Port:   mustAtoi(t, srv.Port()),
		Props:  map[string]string{"binary_keys": "true"},
	}
	conn, err := mink.Open(context.Background(), spec)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()

	batch, err := conn.Exec(context.Background(), []mink.Stmt{{SQL: "GET blob"}}, mink.Opts{})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !batch.Success {
		t.Fatalf("GET failed: %+v", batch.Results[0].Error)
	}
	res := batch.Results[0]
	if res.Cols[0][2] != mink.EncodingBase64 {
		t.Errorf("encoding = %q, want %q", res.Cols[0][2], mink.EncodingBase64)
	}
	// base64("hello") = aGVsbG8=
	if res.Rows[0][0] != "aGVsbG8=" {
		t.Errorf("value = %#v, want base64 aGVsbG8=", res.Rows[0][0])
	}
}

// TestTLSConfig pins every accepted mode; preferred has no equivalent and must
// be rejected instead of downgraded to plaintext.
func TestTLSConfig(t *testing.T) {
	for _, mode := range []string{"", mink.TLSDisable} {
		cfg, err := redis.TLSConfig(mode, "redis.internal")
		if err != nil || cfg != nil {
			t.Errorf("tls %q = %v, %v; want no TLS", mode, cfg, err)
		}
	}
	cfg, err := redis.TLSConfig(mink.TLSSkipVerify, "redis.internal")
	if err != nil {
		t.Fatalf("skip-verify: %v", err)
	}
	if cfg == nil || !cfg.InsecureSkipVerify || cfg.ServerName != "redis.internal" {
		t.Errorf("skip-verify = %+v, want encryption without verification", cfg)
	}
	cfg, err = redis.TLSConfig(mink.TLSVerifyFull, "redis.internal")
	if err != nil {
		t.Fatalf("verify-full: %v", err)
	}
	if cfg == nil || cfg.InsecureSkipVerify || cfg.ServerName != "redis.internal" {
		t.Errorf("verify-full = %+v, want full verification", cfg)
	}
	if _, err := redis.TLSConfig(mink.TLSPreferred, "redis.internal"); err == nil {
		t.Error("preferred: want an error, not a silent downgrade")
	} else if !strings.Contains(err.Error(), "no opportunistic mode") {
		t.Errorf("preferred err = %v, want it to explain the missing mode", err)
	}
}

// TestParseCommand pins the command parser: spaces, quotes, escapes.
func TestParseCommand(t *testing.T) {
	cases := []struct {
		input string
		want  []string
	}{
		{"PING", []string{"PING"}},
		{"GET key", []string{"GET", "key"}},
		{"SET key value", []string{"SET", "key", "value"}},
		{`SET key "value with spaces"`, []string{"SET", "key", "value with spaces"}},
		{`SET key 'single quoted'`, []string{"SET", "key", "single quoted"}},
		{"  GET   key  ", []string{"GET", "key"}},
		{"HSET hash field value", []string{"HSET", "hash", "field", "value"}},
		{`SET key "escaped \"quote\""`, []string{"SET", "key", `escaped "quote"`}},
	}
	for _, tc := range cases {
		got := redis.ParseCommand(tc.input)
		if len(got) != len(tc.want) {
			t.Errorf("parseCommand(%q) = %v, want %v", tc.input, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("parseCommand(%q)[%d] = %q, want %q", tc.input, i, got[i], tc.want[i])
			}
		}
	}
}

// TestValueShape pins the Go value → output shape mapping using the shapes
// go-redis actually returns.
func TestValueShape(t *testing.T) {
	cases := []struct {
		name    string
		value   any
		wantCol [3]string
		wantRow []driver.Value
	}{
		{
			"string",
			"hello",
			[3]string{"value", "string", ""},
			[]driver.Value{"hello"},
		},
		{
			"integer",
			int64(42),
			[3]string{"value", "integer", ""},
			[]driver.Value{int64(42)},
		},
		{
			"nil",
			nil,
			[3]string{"value", "null", ""},
			[]driver.Value{nil},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := redis.BuildRows(tc.value)
			if err != nil {
				t.Fatalf("BuildRows: %v", err)
			}
			cols := rows.Columns()
			// Type-assert to get ColumnTypeDatabaseTypeName.
			typeNamer, ok := rows.(interface{ ColumnTypeDatabaseTypeName(int) string })
			if !ok {
				t.Fatal("rows does not implement ColumnTypeDatabaseTypeName")
			}
			types := make([]string, len(cols))
			for i := range cols {
				types[i] = typeNamer.ColumnTypeDatabaseTypeName(i)
			}
			if len(cols) != 1 || cols[0] != tc.wantCol[0] || types[0] != tc.wantCol[1] {
				t.Errorf("cols = %v, types = %v; want col %v", cols, types, tc.wantCol)
			}
			dest := make([]driver.Value, len(cols))
			if err := rows.Next(dest); err != nil {
				t.Fatalf("Next: %v", err)
			}
			for i, want := range tc.wantRow {
				if dest[i] != want {
					t.Errorf("row[0][%d] = %#v, want %#v", i, dest[i], want)
				}
			}
		})
	}
}

// TestArrayShape pins the list/set output: a homogeneous string list becomes a
// "string" column, one row per element, with plain (unquoted) values.
func TestArrayShape(t *testing.T) {
	rows, err := redis.BuildRows([]any{"a", "b", "c"})
	if err != nil {
		t.Fatalf("BuildRows: %v", err)
	}
	cols := rows.Columns()
	if len(cols) != 1 || cols[0] != "value" {
		t.Fatalf("cols = %v", cols)
	}
	typeNamer := rows.(interface{ ColumnTypeDatabaseTypeName(int) string })
	if got := typeNamer.ColumnTypeDatabaseTypeName(0); got != "string" {
		t.Errorf("type = %q, want string", got)
	}
	var got []any
	dest := make([]driver.Value, 1)
	for rows.Next(dest) == nil {
		got = append(got, dest[0])
	}
	want := []any{"a", "b", "c"}
	if len(got) != len(want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d = %#v, want %#v", i, got[i], want[i])
		}
	}
}

// TestArrayIntegerShape pins an all-integer list: an "integer" column with the
// int64 values passed through.
func TestArrayIntegerShape(t *testing.T) {
	rows, err := redis.BuildRows([]any{int64(1), int64(2), int64(3)})
	if err != nil {
		t.Fatalf("BuildRows: %v", err)
	}
	typeNamer := rows.(interface{ ColumnTypeDatabaseTypeName(int) string })
	if got := typeNamer.ColumnTypeDatabaseTypeName(0); got != "integer" {
		t.Errorf("type = %q, want integer", got)
	}
	dest := make([]driver.Value, 1)
	if err := rows.Next(dest); err != nil {
		t.Fatalf("Next: %v", err)
	}
	if dest[0] != int64(1) {
		t.Errorf("first = %#v, want int64(1)", dest[0])
	}
}

// TestNestedArrayStaysJSON pins the module-reply shape: a list holding nested
// values stays an "array" column, and the core renders each cell as compact
// JSON exactly once (no doubled quotes).
func TestNestedArrayStaysJSON(t *testing.T) {
	rows, err := redis.BuildRows([]any{
		[]any{"x", "y"},
		[]any{int64(1), int64(2)},
	})
	if err != nil {
		t.Fatalf("BuildRows: %v", err)
	}
	typeNamer := rows.(interface{ ColumnTypeDatabaseTypeName(int) string })
	if got := typeNamer.ColumnTypeDatabaseTypeName(0); got != "array" {
		t.Errorf("type = %q, want array", got)
	}
	// Simulate the core: it JSON-encodes each cell because the column is nested.
	dest := make([]driver.Value, 1)
	enc := mink.ColumnEncodingWithShape("array", nil, redis.Shape)
	if enc != mink.EncodingJSON {
		t.Errorf("encoding = %q, want json", enc)
	}
	if err := rows.Next(dest); err != nil {
		t.Fatalf("Next: %v", err)
	}
	cell, _ := mink.NormalizeColumnValueWithShape(dest[0], "array", redis.Shape, enc)
	if cell != `["x","y"]` {
		t.Errorf("nested cell = %#v, want [\"x\",\"y\"] (encoded once)", cell)
	}
	if err := rows.Next(dest); err != nil {
		t.Fatalf("Next: %v", err)
	}
	cell, _ = mink.NormalizeColumnValueWithShape(dest[0], "array", redis.Shape, enc)
	if cell != `[1,2]` {
		t.Errorf("nested int cell = %#v, want [1,2]", cell)
	}
}

// TestMapShape pins the hash output: one row, one column per key.
func TestMapShape(t *testing.T) {
	rows, err := redis.BuildRows(map[string]any{"name": "alice", "age": "30"})
	if err != nil {
		t.Fatalf("BuildRows: %v", err)
	}
	cols := rows.Columns()
	if len(cols) != 2 {
		t.Fatalf("cols = %v, want 2 columns", cols)
	}
	// Keys are sorted.
	if cols[0] != "age" || cols[1] != "name" {
		t.Errorf("cols = %v, want [age, name]", cols)
	}
	dest := make([]driver.Value, 2)
	if err := rows.Next(dest); err != nil {
		t.Fatalf("Next: %v", err)
	}
	if dest[0] != "30" || dest[1] != "alice" {
		t.Errorf("row = %v, want [30, alice]", dest)
	}
}

// TestNestedValuesAreJSON pins nested structures inside a list: the column is an
// "array" and the core renders each structured element as compact JSON text.
func TestNestedValuesAreJSON(t *testing.T) {
	rows, err := redis.BuildRows([]any{
		map[string]any{"key": "val"},
		[]any{1, 2},
	})
	if err != nil {
		t.Fatalf("BuildRows: %v", err)
	}
	typeNamer := rows.(interface{ ColumnTypeDatabaseTypeName(int) string })
	if got := typeNamer.ColumnTypeDatabaseTypeName(0); got != "array" {
		t.Errorf("type = %q, want array", got)
	}
	enc := mink.ColumnEncodingWithShape("array", nil, redis.Shape)
	dest := make([]driver.Value, 1)
	// The driver hands nested values over raw; the core JSON-encodes them once.
	if err := rows.Next(dest); err != nil {
		t.Fatalf("Next: %v", err)
	}
	if got, _ := mink.NormalizeColumnValueWithShape(dest[0], "array", redis.Shape, enc); got != `{"key":"val"}` {
		t.Errorf("nested map = %#v, want {\"key\":\"val\"}", got)
	}
	if err := rows.Next(dest); err != nil {
		t.Fatalf("Next: %v", err)
	}
	if got, _ := mink.NormalizeColumnValueWithShape(dest[0], "array", redis.Shape, enc); got != `[1,2]` {
		t.Errorf("nested array = %#v, want [1,2]", got)
	}
}

// TestEndToEndWithMiniredis proves the full path: command → go-redis → rows.
func TestEndToEndWithMiniredis(t *testing.T) {
	srv, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	defer srv.Close()

	spec := mink.Spec{
		Driver: redis.Type,
		Host:   srv.Host(),
		Port:   mustAtoi(t, srv.Port()),
	}
	conn, err := mink.Open(context.Background(), spec)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()

	// SET and GET a string.
	srv.Set("greeting", "hello")
	batch, err := conn.Exec(context.Background(), []mink.Stmt{{SQL: "GET greeting"}}, mink.Opts{})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !batch.Success {
		t.Fatalf("batch failed: %+v", batch.Results[0].Error)
	}
	res := batch.Results[0]
	if res.Outcome != mink.OutcomeRows {
		t.Errorf("outcome = %q, want rows", res.Outcome)
	}
	if len(res.Cols) != 1 || res.Cols[0][0] != "value" || res.Cols[0][1] != "string" {
		t.Errorf("cols = %v", res.Cols)
	}
	if len(res.Rows) != 1 || res.Rows[0][0] != "hello" {
		t.Errorf("rows = %v", res.Rows)
	}

	// INCR an integer.
	srv.Set("counter", "10")
	batch, err = conn.Exec(context.Background(), []mink.Stmt{{SQL: "INCR counter"}}, mink.Opts{})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !batch.Success {
		t.Fatalf("batch failed: %+v", batch.Results[0].Error)
	}
	res = batch.Results[0]
	if len(res.Rows) != 1 || res.Rows[0][0] != "11" {
		t.Errorf("INCR rows = %v, want [[\"11\"]]", res.Rows)
	}

	// LRANGE a list.
	srv.Push("list", "a", "b", "c")
	batch, err = conn.Exec(context.Background(), []mink.Stmt{{SQL: "LRANGE list 0 -1"}}, mink.Opts{Full: true})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !batch.Success {
		t.Fatalf("batch failed: %+v", batch.Results[0].Error)
	}
	res = batch.Results[0]
	if len(res.Rows) != 3 {
		t.Fatalf("LRANGE rows = %d, want 3", len(res.Rows))
	}
	// A homogeneous string list is a plain "string" column: values carry no
	// JSON quoting (the old "array" label made the core emit "\"a\"").
	if res.Cols[0][1] != "string" {
		t.Errorf("type = %q, want string", res.Cols[0][1])
	}
	if res.Rows[0][0] != "a" || res.Rows[1][0] != "b" || res.Rows[2][0] != "c" {
		t.Errorf("LRANGE values = %v, want unquoted a/b/c", res.Rows)
	}

	// HGETALL a hash - go-redis returns map[any]any, one row with N columns.
	srv.HSet("hash", "name", "alice")
	srv.HSet("hash", "age", "30")
	batch, err = conn.Exec(context.Background(), []mink.Stmt{{SQL: "HGETALL hash"}}, mink.Opts{Full: true})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !batch.Success {
		t.Fatalf("batch failed: %+v", batch.Results[0].Error)
	}
	res = batch.Results[0]
	if len(res.Cols) != 2 {
		t.Fatalf("HGETALL cols = %v, want 2 (one column per hash key)", res.Cols)
	}
	if len(res.Rows) != 1 {
		t.Fatalf("HGETALL rows = %d, want 1", len(res.Rows))
	}
	if res.Cols[0][1] != "string" {
		t.Errorf("HGETALL column type = %q, want string", res.Cols[0][1])
	}

	// GET a missing key returns nil.
	batch, err = conn.Exec(context.Background(), []mink.Stmt{{SQL: "GET missing"}}, mink.Opts{})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !batch.Success {
		t.Fatalf("batch failed: %+v", batch.Results[0].Error)
	}
	res = batch.Results[0]
	if len(res.Rows) != 1 || res.Rows[0][0] != nil {
		t.Errorf("GET missing rows = %v, want [[nil]]", res.Rows)
	}
	if res.Cols[0][1] != "null" {
		t.Errorf("type = %q, want null", res.Cols[0][1])
	}
}

// TestPingProbe proves the PING probe works end to end.
func TestPingProbe(t *testing.T) {
	srv, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	defer srv.Close()

	spec := mink.Spec{
		Driver: redis.Type,
		Host:   srv.Host(),
		Port:   mustAtoi(t, srv.Port()),
	}
	conn, err := mink.Open(context.Background(), spec)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()

	batch, err := conn.Exec(context.Background(), []mink.Stmt{{SQL: "PING"}}, mink.Opts{})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !batch.Success {
		t.Fatalf("PING failed: %+v", batch.Results[0].Error)
	}
	if batch.Results[0].Rows[0][0] != "PONG" {
		t.Errorf("PING = %v, want PONG", batch.Results[0].Rows[0][0])
	}
}

// TestQueryOnlyKeepsWriteLikeCommandsAsRows proves QueryOnly: SET is reported
// as rows, not affected.
func TestQueryOnlyKeepsWriteLikeCommandsAsRows(t *testing.T) {
	srv, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	defer srv.Close()

	spec := mink.Spec{
		Driver: redis.Type,
		Host:   srv.Host(),
		Port:   mustAtoi(t, srv.Port()),
	}
	conn, err := mink.Open(context.Background(), spec)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()

	batch, err := conn.Exec(context.Background(), []mink.Stmt{{SQL: "SET key value"}}, mink.Opts{})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !batch.Success {
		t.Fatalf("SET failed: %+v", batch.Results[0].Error)
	}
	res := batch.Results[0]
	if res.Outcome != mink.OutcomeRows {
		t.Errorf("SET outcome = %q, want rows (QueryOnly driver)", res.Outcome)
	}
}

// TestConnectionFailure proves a connect failure surfaces as an error, not a
// panic.
func TestConnectionFailure(t *testing.T) {
	spec := mink.Spec{
		Driver: redis.Type,
		Host:   "127.0.0.1",
		Port:   1, // nothing listens here
	}
	_, err := mink.Open(context.Background(), spec)
	if err == nil {
		t.Fatal("open: want an error")
	}
}

// TestDialAddrFollowsTheTunnel proves the split a jump host needs: the client
// dials DialAddr while TLS keeps verifying the real host name.
func TestDialAddrFollowsTheTunnel(t *testing.T) {
	srv, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	defer srv.Close()

	spec := mink.Spec{
		Driver:   redis.Type,
		Host:     "redis.internal", // not resolvable in a test
		Port:     6379,
		DialAddr: srv.Host() + ":" + srv.Port(),
	}
	conn, err := mink.Open(context.Background(), spec)
	if err != nil {
		t.Fatalf("open through DialAddr: %v", err)
	}
	defer conn.Close()

	batch, err := conn.Exec(context.Background(), []mink.Stmt{{SQL: "PING"}}, mink.Opts{})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !batch.Success {
		t.Fatalf("PING failed: %+v", batch.Results[0].Error)
	}
}

// TestStatementErrorKeepsServerMessage covers a bad command.
func TestStatementErrorKeepsServerMessage(t *testing.T) {
	srv, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	defer srv.Close()

	spec := mink.Spec{
		Driver: redis.Type,
		Host:   srv.Host(),
		Port:   mustAtoi(t, srv.Port()),
	}
	conn, err := mink.Open(context.Background(), spec)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()

	batch, err := conn.Exec(context.Background(), []mink.Stmt{{SQL: "BADCOMMAND"}}, mink.Opts{})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if batch.Success {
		t.Fatal("success = true, want false")
	}
	if batch.Results[0].Error == nil {
		t.Fatal("error is nil")
	}
	if batch.Results[0].Error.Code != mink.CodeStatementFailed {
		t.Errorf("code = %q, want %q", batch.Results[0].Error.Code, mink.CodeStatementFailed)
	}
	if !strings.Contains(batch.Results[0].Error.Message, "unknown command") {
		t.Errorf("message = %q, want it to mention the unknown command", batch.Results[0].Error.Message)
	}
}

// TestPreviewStillTruncates keeps row limiting in the core.
func TestPreviewStillTruncates(t *testing.T) {
	srv, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	defer srv.Close()

	srv.Push("list", "a", "b", "c", "d", "e")
	spec := mink.Spec{
		Driver: redis.Type,
		Host:   srv.Host(),
		Port:   mustAtoi(t, srv.Port()),
	}
	conn, err := mink.Open(context.Background(), spec)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()

	batch, err := conn.Exec(context.Background(), []mink.Stmt{{SQL: "LRANGE list 0 -1"}}, mink.Opts{Preview: 2})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	res := batch.Results[0]
	if len(res.Rows) != 2 || res.Count != 5 {
		t.Errorf("rows = %d, count = %d; want 2 of 5", len(res.Rows), res.Count)
	}
}

// TestIntegrationRedis is gated: it runs only against a real server.
func TestIntegrationRedis(t *testing.T) {
	dsn := os.Getenv("MINK_TEST_REDIS_DSN")
	if dsn == "" {
		t.Skip("set MINK_TEST_REDIS_DSN to run against a real Redis")
	}
	// DSN format: redis://host:port/db
	parts := strings.SplitN(strings.TrimPrefix(dsn, "redis://"), "/", 2)
	hostPort := parts[0]
	hp := strings.SplitN(hostPort, ":", 2)
	spec := mink.Spec{
		Driver: redis.Type,
		Host:   hp[0],
		Port:   6379,
	}
	if len(hp) > 1 {
		n := 0
		for _, c := range hp[1] {
			n = n*10 + int(c-'0')
		}
		spec.Port = n
	}
	if len(parts) > 1 {
		spec.Database = parts[1]
	}
	conn, err := mink.Open(context.Background(), spec)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()
	batch, err := conn.Exec(context.Background(), []mink.Stmt{{SQL: "PING"}}, mink.Opts{})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !batch.Success {
		t.Fatalf("PING failed: %+v", batch.Results)
	}
	if got := batch.Results[0].Rows[0][0]; got != "PONG" {
		t.Errorf("PING = %#v, want \"PONG\"", got)
	}
}

// mustAtoi converts a string to int, failing the test on error.
func mustAtoi(t *testing.T, s string) int {
	t.Helper()
	n, err := strconv.Atoi(s)
	if err != nil {
		t.Fatalf("atoi %q: %v", s, err)
	}
	return n
}

package surrealdb_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/eomecon/mink"
	"github.com/eomecon/mink/driver/surrealdb"
)

// fake is a minimal /sql endpoint. Statements are answered from a map; anything
// unlisted answers RETURN 1, which is what the connection probe sends.
type fake struct {
	srv *httptest.Server

	mu         sync.Mutex
	statements []string
	headers    []http.Header
	answers    map[string]string
	// status, when non-zero, is answered instead of a statement result. It
	// simulates a credential rejection.
	status int
}

func newFake(t *testing.T) *fake {
	t.Helper()
	f := &fake{answers: make(map[string]string)}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	stmt := string(body)
	f.mu.Lock()
	f.statements = append(f.statements, stmt)
	f.headers = append(f.headers, r.Header.Clone())
	f.mu.Unlock()

	if r.URL.Path != "/sql" {
		http.NotFound(w, r)
		return
	}
	if f.status != 0 {
		w.WriteHeader(f.status)
		return
	}
	f.mu.Lock()
	answer, ok := f.answers[stmt]
	f.mu.Unlock()
	if !ok {
		answer = `{"status":"OK","result":1}`
	}
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprint(w, "["+answer+"]")
}

// spec returns a spec pointing at the fake server.
func (f *fake) spec() mink.Spec {
	u, err := url.Parse(f.srv.URL)
	if err != nil {
		panic(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		panic(err)
	}
	return mink.Spec{
		Driver:   surrealdb.Type,
		Host:     u.Hostname(),
		Port:     port,
		Username: "root",
		Password: "root",
		Database: "test/test",
	}
}

// lastHeader returns the headers of the most recent request.
func (f *fake) lastHeader(t *testing.T) http.Header {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.headers) == 0 {
		t.Fatal("no request reached the fake server")
	}
	return f.headers[len(f.headers)-1]
}

// run opens the fake endpoint, executes one statement and returns its result.
func (f *fake) run(t *testing.T, statement string) mink.Result {
	t.Helper()
	conn, err := mink.Open(context.Background(), f.spec())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()
	batch, err := conn.Exec(context.Background(), []mink.Stmt{{SQL: statement}}, mink.Opts{Full: true})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if len(batch.Results) != 1 {
		t.Fatalf("results = %d, want 1", len(batch.Results))
	}
	return batch.Results[0]
}

// TestConfig pins the resolved connection state.
func TestConfig(t *testing.T) {
	cfg, err := surrealdb.Config(mink.Spec{Host: "surreal.internal", Port: 8000, Database: "test/app", Username: "root", Password: "root"})
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	if cfg.BaseURL != "http://surreal.internal:8000" {
		t.Errorf("BaseURL = %q", cfg.BaseURL)
	}
	if cfg.Namespace != "test" || cfg.Database != "app" {
		t.Errorf("namespace/database = %q/%q", cfg.Namespace, cfg.Database)
	}
	if cfg.TLSConfig != nil {
		t.Error("TLS is set for the default (disabled) mode")
	}

	cases := []struct {
		name string
		mut  func(*mink.Spec)
		want string
	}{
		{"missing host", func(s *mink.Spec) { s.Host = "" }, "host is required"},
		{"port zero", func(s *mink.Spec) { s.Port = 0 }, "out of range"},
		{"missing database", func(s *mink.Spec) { s.Database = "" }, "database is required"},
		{"unknown property", func(s *mink.Spec) { s.Props = map[string]string{"protocol": "http"} }, "not supported"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := mink.Spec{Host: "surreal.internal", Port: 8000, Database: "test/app"}
			tc.mut(&spec)
			if _, err := surrealdb.Config(spec); err == nil {
				t.Fatal("want an error")
			} else if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %q, want it to contain %q", err, tc.want)
			}
		})
	}
}

// TestNamespace pins the ns/db split, the ns property override and the default
// namespace a bare database name falls back to.
func TestNamespace(t *testing.T) {
	cases := []struct {
		database string
		props    map[string]string
		ns, db   string
	}{
		{"test/app", nil, "test", "app"},
		{"prod/mydb", nil, "prod", "mydb"},
		{"app", nil, surrealdb.DefaultNamespace, "app"},
		{"test/app", map[string]string{"ns": "prod"}, "prod", "app"},
		{"test/app", map[string]string{"Namespace": "prod"}, "prod", "app"},
		{"/app", nil, surrealdb.DefaultNamespace, "app"},
	}
	for _, tc := range cases {
		ns, db, err := surrealdb.Namespace(tc.database, tc.props)
		if err != nil {
			t.Fatalf("Namespace(%q): %v", tc.database, err)
		}
		if ns != tc.ns || db != tc.db {
			t.Errorf("Namespace(%q) = %q/%q, want %q/%q", tc.database, ns, db, tc.ns, tc.db)
		}
	}
	for _, bad := range []string{"", "a/b/c", "ns/"} {
		if _, _, err := surrealdb.Namespace(bad, nil); err == nil {
			t.Errorf("Namespace(%q): want an error", bad)
		}
	}
}

// TestTLSConfig pins every accepted mode; preferred has no equivalent and must
// be rejected instead of downgraded to plaintext.
func TestTLSConfig(t *testing.T) {
	for _, mode := range []string{"", mink.TLSDisable} {
		cfg, err := surrealdb.TLSConfig(mode, "surreal.internal")
		if err != nil || cfg != nil {
			t.Errorf("tls %q = %v, %v; want no TLS", mode, cfg, err)
		}
	}
	cfg, err := surrealdb.TLSConfig(mink.TLSSkipVerify, "surreal.internal")
	if err != nil {
		t.Fatalf("skip-verify: %v", err)
	}
	if cfg == nil || !cfg.InsecureSkipVerify || cfg.ServerName != "surreal.internal" {
		t.Errorf("skip-verify = %+v, want encryption without verification", cfg)
	}
	cfg, err = surrealdb.TLSConfig(mink.TLSVerifyFull, "surreal.internal")
	if err != nil {
		t.Fatalf("verify-full: %v", err)
	}
	if cfg == nil || cfg.InsecureSkipVerify || cfg.ServerName != "surreal.internal" {
		t.Errorf("verify-full = %+v, want full verification", cfg)
	}
	if _, err := surrealdb.TLSConfig(mink.TLSPreferred, "surreal.internal"); err == nil {
		t.Error("preferred: want an error, not a silent downgrade")
	} else if !strings.Contains(err.Error(), "no opportunistic mode") {
		t.Errorf("preferred err = %v, want it to explain the missing mode", err)
	}

	spec := mink.Spec{Host: "surreal.internal", Port: 8000, Database: "test/app", TLS: mink.TLSVerifyFull}
	resolved, err := surrealdb.Config(spec)
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	if !strings.HasPrefix(resolved.BaseURL, "https://") {
		t.Errorf("BaseURL = %q, want https for a TLS mode", resolved.BaseURL)
	}
}

// TestUnionColumnsAndNulls covers the schema-free shape: the column list is the
// union of every document's keys in first-appearance order, and a key a row does
// not carry is JSON null.
func TestUnionColumnsAndNulls(t *testing.T) {
	f := newFake(t)
	f.answers["SELECT name, age FROM person"] = `{"status":"OK","result":[{"name":"alice","age":30},{"name":"bob","nick":"b"}]}`
	res := f.run(t, "SELECT name, age FROM person")

	if res.Outcome != mink.OutcomeRows {
		t.Fatalf("outcome = %q, want rows", res.Outcome)
	}
	wantCols := [][3]string{{"name", "string", ""}, {"age", "number", ""}, {"nick", "string", ""}}
	if len(res.Cols) != len(wantCols) {
		t.Fatalf("cols = %v, want %v", res.Cols, wantCols)
	}
	for i, want := range wantCols {
		if res.Cols[i] != want {
			t.Errorf("cols[%d] = %v, want %v", i, res.Cols[i], want)
		}
	}
	want := [][]any{{"alice", "30", nil}, {"bob", nil, "b"}}
	if len(res.Rows) != len(want) {
		t.Fatalf("rows = %v", res.Rows)
	}
	for i := range want {
		for j := range want[i] {
			if res.Rows[i][j] != want[i][j] {
				t.Errorf("row %d col %d = %#v, want %#v", i, j, res.Rows[i][j], want[i][j])
			}
		}
	}
	if res.Count != 2 {
		t.Errorf("count = %d, want 2", res.Count)
	}
}

// TestAllNullColumnIsUnlabelled pins the one column shape that cannot be typed:
// no row carries a value, so the label is any and the encoding stays empty.
func TestAllNullColumnIsUnlabelled(t *testing.T) {
	f := newFake(t)
	f.answers["SELECT * FROM person"] = `{"status":"OK","result":[{"name":"alice","nick":null},{"name":"bob","nick":null}]}`
	res := f.run(t, "SELECT * FROM person")
	if got := res.Cols[1]; got != [3]string{"nick", "any", ""} {
		t.Errorf("cols[1] = %v, want a null column labelled any with no encoding", got)
	}
}

// TestNumbersKeepSourceText is the float64 regression guard: a 64-bit integer and
// a decimal must come back digit for digit.
func TestNumbersKeepSourceText(t *testing.T) {
	f := newFake(t)
	f.answers["SELECT * FROM n"] = `{"status":"OK","result":[{"big":9223372036854775807,"dec":1.25,"neg":-0.000001}]}`
	res := f.run(t, "SELECT * FROM n")
	want := []string{"9223372036854775807", "1.25", "-0.000001"}
	for i, w := range want {
		if got := res.Rows[0][i]; got != w {
			t.Errorf("column %s = %#v, want %q", res.Cols[i][0], got, w)
		}
	}
	if got := res.Rows[0][0]; got == "9.223372036854776e+18" {
		t.Fatal("the big integer went through float64")
	}
	// The raw JSON must not be rewritten either: encoding/json would print a
	// large number in exponent form.
	raw, err := json.Marshal(res.Rows[0][0])
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(raw) != `"9223372036854775807"` {
		t.Errorf("envelope value = %s, want a decimal string", raw)
	}
}

// TestNestedValuesAreCompactJSON covers objects and arrays: compact JSON text
// with the json encoding marker, and null kept as JSON null.
func TestNestedValuesAreCompactJSON(t *testing.T) {
	f := newFake(t)
	f.answers["SELECT * FROM doc"] = `{"status":"OK","result":[{"meta":{"b":1,"a":[1,2]},"tags":["x","y"],"none":null}]}`
	res := f.run(t, "SELECT * FROM doc")

	if got := res.Cols[0]; got != [3]string{"meta", "object", mink.EncodingJSON} {
		t.Errorf("cols[0] = %v", got)
	}
	if got := res.Cols[1]; got != [3]string{"tags", "array", mink.EncodingJSON} {
		t.Errorf("cols[1] = %v", got)
	}
	if got := res.Cols[2]; got != [3]string{"none", "any", ""} {
		t.Errorf("cols[2] = %v, want a null column with no marker", got)
	}
	if got, want := res.Rows[0][0], `{"a":[1,2],"b":1}`; got != want {
		t.Errorf("meta = %#v, want %q", got, want)
	}
	if got, want := res.Rows[0][1], `["x","y"]`; got != want {
		t.Errorf("tags = %#v, want %q", got, want)
	}
	if res.Rows[0][2] != nil {
		t.Errorf("none = %#v, want nil", res.Rows[0][2])
	}
	// Nested numbers keep their source text too, including the big one.
	f.answers["SELECT * FROM big"] = `{"status":"OK","result":[{"o":{"id":9223372036854775807}}]}`
	big := f.run(t, "SELECT * FROM big")
	if got, want := big.Rows[0][0], `{"id":9223372036854775807}`; got != want {
		t.Errorf("nested big integer = %#v, want %q", got, want)
	}
}

// TestStatementErrorKeepsServerMessage covers the ERR answer.
func TestStatementErrorKeepsServerMessage(t *testing.T) {
	f := newFake(t)
	const message = "Parse error: Expected a query, found 'oops'"
	f.answers["oops"] = `{"status":"ERR","result":"` + message + `"}`
	conn, err := mink.Open(context.Background(), f.spec())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()
	batch, err := conn.Exec(context.Background(), []mink.Stmt{{SQL: "oops"}, {SQL: "RETURN 2"}}, mink.Opts{})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if batch.Success {
		t.Fatal("success = true, want false")
	}
	if len(batch.Results) != 1 || batch.Results[0].Error == nil {
		t.Fatalf("results = %+v", batch.Results)
	}
	if got := batch.Results[0].Error.Code; got != mink.CodeStatementFailed {
		t.Errorf("code = %q, want %q", got, mink.CodeStatementFailed)
	}
	if got := batch.Results[0].Error.Message; got != message {
		t.Errorf("message = %q, want the server's own text", got)
	}
	if len(batch.Skipped) != 1 || batch.Skipped[0].Stmt != "RETURN 2" {
		t.Errorf("skipped = %+v", batch.Skipped)
	}
}

// TestAuthFailureStopsAtConnect covers a rejected credential: it fails while
// opening, not per statement, so the CLI reports connect_failed.
func TestAuthFailureStopsAtConnect(t *testing.T) {
	f := newFake(t)
	f.status = http.StatusUnauthorized
	_, err := mink.Open(context.Background(), f.spec())
	if err == nil {
		t.Fatal("open: want an error")
	}
	if !strings.Contains(err.Error(), "authentication failed") {
		t.Errorf("err = %v, want it to name the authentication failure", err)
	}
	if !strings.Contains(err.Error(), "401") {
		t.Errorf("err = %v, want it to carry the status code", err)
	}
}

// TestScalarResultIsASingleValueColumn covers RETURN 1, which has no columns of
// its own.
func TestScalarResultIsASingleValueColumn(t *testing.T) {
	f := newFake(t)
	res := f.run(t, "RETURN 1")
	if res.Outcome != mink.OutcomeRows {
		t.Fatalf("outcome = %q, want rows", res.Outcome)
	}
	if len(res.Cols) != 1 || res.Cols[0] != [3]string{"value", "number", ""} {
		t.Fatalf("cols = %v, want one value column", res.Cols)
	}
	if len(res.Rows) != 1 || res.Rows[0][0] != "1" {
		t.Fatalf("rows = %v, want [[\"1\"]]", res.Rows)
	}
}

// TestQueryOnlyKeepsWriteLikeStatementsAsRows is the QueryOnly evidence: INFO FOR
// DB answers with a document, and a CREATE that the SQL keyword classifier would
// call a write still returns its rows.
func TestQueryOnlyKeepsWriteLikeStatementsAsRows(t *testing.T) {
	if mink.IsQuery("CREATE person SET name = 'x'") {
		t.Fatal("test premise broken: the SQL classifier no longer calls CREATE a write")
	}
	f := newFake(t)
	f.answers["INFO FOR DB"] = `{"status":"OK","result":{"tables":{"person":"DEFINE TABLE person SCHEMAFULL"},"users":{}}}`
	f.answers["CREATE person SET name = 'x'"] = `{"status":"OK","result":[{"id":"person:1","name":"x"}]}`

	info := f.run(t, "INFO FOR DB")
	if info.Outcome != mink.OutcomeRows {
		t.Errorf("INFO FOR DB outcome = %q, want rows", info.Outcome)
	}
	if got := info.Rows[0][0]; !strings.Contains(got.(string), "DEFINE TABLE person") {
		t.Errorf("INFO FOR DB tables = %#v, want the definition text", got)
	}
	if info.Cols[0][2] != mink.EncodingJSON {
		t.Errorf("INFO FOR DB tables encoding = %q, want json", info.Cols[0][2])
	}

	created := f.run(t, "CREATE person SET name = 'x'")
	if created.Outcome != mink.OutcomeRows {
		t.Errorf("CREATE outcome = %q, want rows: a non-SQL driver must not rely on the keyword classifier", created.Outcome)
	}
	if len(created.Rows) != 1 || created.Rows[0][1] != "x" {
		t.Errorf("CREATE rows = %v", created.Rows)
	}
}

// TestRequestShape pins the HTTP contract: one statement per POST to /sql with
// the namespace, database and credential headers.
func TestRequestShape(t *testing.T) {
	f := newFake(t)
	res := f.run(t, "RETURN 1")
	if res.Error != nil {
		t.Fatalf("statement failed: %+v", res.Error)
	}
	header := f.lastHeader(t)
	if got := header.Get("Content-Type"); got != "text/plain" {
		t.Errorf("Content-Type = %q, want text/plain", got)
	}
	if got := header.Get("Accept"); got != "application/json" {
		t.Errorf("Accept = %q, want application/json", got)
	}
	if got := header.Get("Surreal-NS"); got != "test" {
		t.Errorf("Surreal-NS = %q, want test", got)
	}
	if got := header.Get("Surreal-DB"); got != "test" {
		t.Errorf("Surreal-DB = %q, want test", got)
	}
	// root:root in Basic.
	if got := header.Get("Authorization"); got != "Basic cm9vdDpyb290" {
		t.Errorf("Authorization = %q, want the Basic pair for root:root", got)
	}
}

// TestNamespacePropertyOverridesHeader covers --property ns=.
func TestNamespacePropertyOverridesHeader(t *testing.T) {
	f := newFake(t)
	spec := f.spec()
	spec.Database = "test/app"
	spec.Props = map[string]string{"ns": "prod"}
	conn, err := mink.Open(context.Background(), spec)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()
	if _, err := conn.Exec(context.Background(), []mink.Stmt{{SQL: "RETURN 1"}}, mink.Opts{}); err != nil {
		t.Fatalf("exec: %v", err)
	}
	header := f.lastHeader(t)
	if got := header.Get("Surreal-NS"); got != "prod" {
		t.Errorf("Surreal-NS = %q, want the ns property override", got)
	}
	if got := header.Get("Surreal-DB"); got != "app" {
		t.Errorf("Surreal-DB = %q, want app", got)
	}
}

// TestAnonymousSendsNoAuthorizationHeader keeps an unauthenticated server
// reachable: an empty Basic pair would be read as a credential.
func TestAnonymousSendsNoAuthorizationHeader(t *testing.T) {
	f := newFake(t)
	spec := f.spec()
	spec.Username, spec.Password = "", ""
	conn, err := mink.Open(context.Background(), spec)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()
	if _, err := conn.Exec(context.Background(), []mink.Stmt{{SQL: "RETURN 1"}}, mink.Opts{}); err != nil {
		t.Fatalf("exec: %v", err)
	}
	if got := f.lastHeader(t).Get("Authorization"); got != "" {
		t.Errorf("Authorization = %q, want none for anonymous access", got)
	}
}

// TestDialAddrFollowsTheTunnel proves the split a jump host needs: the URL keeps
// the real host name while the socket goes to DialAddr.
func TestDialAddrFollowsTheTunnel(t *testing.T) {
	f := newFake(t)
	spec := f.spec()
	spec.Host = "surreal.internal" // not resolvable in a test
	spec.DialAddr = strings.TrimPrefix(f.srv.URL, "http://")
	conn, err := mink.Open(context.Background(), spec)
	if err != nil {
		t.Fatalf("open through DialAddr: %v", err)
	}
	defer conn.Close()
	if _, err := conn.Exec(context.Background(), []mink.Stmt{{SQL: "RETURN 1"}}, mink.Opts{}); err != nil {
		t.Fatalf("exec: %v", err)
	}
}

// TestPreviewStillTruncates keeps row limiting in the core: the driver hands over
// every row and reports a count.
func TestPreviewStillTruncates(t *testing.T) {
	f := newFake(t)
	f.answers["SELECT * FROM person"] = `{"status":"OK","result":[{"n":1},{"n":2},{"n":3}]}`
	conn, err := mink.Open(context.Background(), f.spec())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()
	batch, err := conn.Exec(context.Background(), []mink.Stmt{{SQL: "SELECT * FROM person"}}, mink.Opts{Preview: 2})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	res := batch.Results[0]
	if len(res.Rows) != 2 || res.Count != 3 {
		t.Errorf("rows = %d, count = %d; want 2 of 3", len(res.Rows), res.Count)
	}
}

// TestIntegrationSurrealDB is gated: it runs only against a real server.
func TestIntegrationSurrealDB(t *testing.T) {
	dsn := os.Getenv("MINK_TEST_SURREALDB_DSN")
	if dsn == "" {
		t.Skip("set MINK_TEST_SURREALDB_DSN to run against a real SurrealDB")
	}
	spec, err := surrealdb.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("ParseDSN: %v", err)
	}
	conn, err := mink.Open(context.Background(), spec)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()
	batch, err := conn.Exec(context.Background(), []mink.Stmt{{SQL: "RETURN 1"}}, mink.Opts{})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !batch.Success {
		t.Fatalf("RETURN 1 failed: %+v", batch.Results)
	}
	if got := batch.Results[0].Rows[0][0]; got != "1" {
		t.Errorf("RETURN 1 = %#v, want \"1\"", got)
	}
}

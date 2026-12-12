package cli_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// surreaFake is a minimal /sql endpoint for the CLI path. It records the
// statements and headers it received so a test can prove the request shape.
type surreaFake struct {
	srv *httptest.Server

	mu         sync.Mutex
	statements []string
	headers    []http.Header
	answers    map[string]string
	status     int
}

func newSurreaFake(t *testing.T) *surreaFake {
	t.Helper()
	f := &surreaFake{answers: make(map[string]string)}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *surreaFake) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.statements = append(f.statements, string(body))
	f.headers = append(f.headers, r.Header.Clone())
	answer, ok := f.answers[string(body)]
	status := f.status
	f.mu.Unlock()

	if status != 0 {
		w.WriteHeader(status)
		return
	}
	if r.URL.Path != "/sql" {
		http.NotFound(w, r)
		return
	}
	if !ok {
		answer = `{"status":"OK","result":1}`
	}
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprint(w, "["+answer+"]")
}

// port is the TCP port the fake listens on.
func (f *surreaFake) port(t *testing.T) int {
	t.Helper()
	u, err := url.Parse(f.srv.URL)
	if err != nil {
		t.Fatalf("parse server URL: %v", err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatalf("parse server port: %v", err)
	}
	return port
}

// lastHeader returns the headers of the most recent request.
func (f *surreaFake) lastHeader(t *testing.T) http.Header {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.headers) == 0 {
		t.Fatal("no request reached the fake server")
	}
	return f.headers[len(f.headers)-1]
}

// addSurrealDB stores a data source pointing at the fake. The password comes
// from an environment variable, so no credential file is needed.
func addSurrealDB(t *testing.T, home string, f *surreaFake, extra ...string) {
	t.Helper()
	t.Setenv("MINK_TEST_SURREAL_PASSWORD", "root")
	t.Setenv("MINK_MASTER_KEY", "")
	args := []string{
		"datasource", "add", "--name", "sdb", "--type", "surrealdb",
		"--host", "127.0.0.1", "--port", strconv.Itoa(f.port(t)),
		"--username", "root", "--password-env", "MINK_TEST_SURREAL_PASSWORD",
		"--database", "test/app",
	}
	if code, stdout, _ := run(t, home, append(args, extra...)...); code != 0 {
		t.Fatalf("add exit = %d\n%s", code, stdout)
	}
}

// TestSurrealDBDatasourceEnvelope covers the catalogue entry: type, default
// port, and the ns/db database field stored as given.
func TestSurrealDBDatasourceEnvelope(t *testing.T) {
	home := t.TempDir()
	code, stdout, _ := run(t, home, "datasource", "add", "--name", "sdb", "--type", "surrealdb",
		"--host", "surreal.internal", "--database", "test/app")
	if code != 0 {
		t.Fatalf("add exit = %d\n%s", code, stdout)
	}
	ds := envelope(t, stdout)["data"].(map[string]any)["datasource"].(map[string]any)
	if ds["port"].(float64) != 8000 || ds["tls"] != "disable" {
		t.Errorf("defaults = %v", ds)
	}
	if ds["database"] != "test/app" {
		t.Errorf("database = %v, want ns/db kept as given", ds["database"])
	}

	// The type only expresses HTTP or HTTPS, so preferred is refused at add time.
	code, stdout, _ = run(t, home, "datasource", "add", "--name", "nope", "--type", "surrealdb",
		"--host", "surreal.internal", "--tls", "preferred")
	if code != 1 {
		t.Fatalf("preferred tls exit = %d, want 1\n%s", code, stdout)
	}
	errObj := envelope(t, stdout)["error"].(map[string]any)
	if errObj["code"] != "invalid_argument" {
		t.Errorf("code = %v, want invalid_argument", errObj["code"])
	}
	if msg, _ := errObj["message"].(string); !strings.Contains(msg, "disable, skip-verify, verify-full") {
		t.Errorf("message = %q, want the modes this driver can express", msg)
	}
}

// TestSurrealDBDatasourceTestSucceeds runs `datasource test` end to end against
// the fake: the probe is RETURN 1 and the headers name the namespace and
// database.
func TestSurrealDBDatasourceTestSucceeds(t *testing.T) {
	home := t.TempDir()
	f := newSurreaFake(t)
	addSurrealDB(t, home, f)

	code, stdout, _ := run(t, home, "datasource", "test", "sdb")
	if code != 0 {
		t.Fatalf("test exit = %d\n%s", code, stdout)
	}
	if got := envelope(t, stdout)["data"].(map[string]any)["connected"]; got != true {
		t.Errorf("connected = %v, want true", got)
	}
	header := f.lastHeader(t)
	if got := header.Get("Surreal-NS"); got != "test" {
		t.Errorf("Surreal-NS = %q", got)
	}
	if got := header.Get("Surreal-DB"); got != "app" {
		t.Errorf("Surreal-DB = %q", got)
	}
	if got := header.Get("Authorization"); got != "Basic cm9vdDpyb290" {
		t.Errorf("Authorization = %q, want the Basic pair", got)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.statements) == 0 || f.statements[0] != "RETURN 1" {
		t.Errorf("probe statements = %v, want RETURN 1 first", f.statements)
	}
}

// TestSurrealDBDatasourceTestAuthFailure pins the connect_failed envelope for a
// rejected credential.
func TestSurrealDBDatasourceTestAuthFailure(t *testing.T) {
	home := t.TempDir()
	f := newSurreaFake(t)
	f.status = http.StatusUnauthorized
	addSurrealDB(t, home, f)

	code, stdout, _ := run(t, home, "datasource", "test", "sdb")
	if code != 1 {
		t.Fatalf("test exit = %d, want 1\n%s", code, stdout)
	}
	errObj := envelope(t, stdout)["error"].(map[string]any)
	if errObj["code"] != "connect_failed" {
		t.Errorf("code = %v, want connect_failed", errObj["code"])
	}
	if msg, _ := errObj["message"].(string); !strings.Contains(msg, "authentication failed") {
		t.Errorf("message = %q, want it to name the authentication failure", msg)
	}
}

// TestSurrealDBStatementOutcomes covers the two statement envelopes a
// document engine produces: documents as rows, and an ERR answer as
// statement_failed with exit code 1.
func TestSurrealDBStatementOutcomes(t *testing.T) {
	home := t.TempDir()
	f := newSurreaFake(t)
	addSurrealDB(t, home, f)
	f.mu.Lock()
	f.answers["SELECT name FROM person"] = `{"status":"OK","result":[{"name":"alice"},{"nick":"b"}]}`
	f.answers["CREATE person SET name = 'x'"] = `{"status":"OK","result":[{"id":"person:1","name":"x"}]}`
	f.answers["oops"] = `{"status":"ERR","result":"Parse error: Expected a query, found 'oops'"}`
	f.mu.Unlock()

	code, stdout, _ := run(t, home, "sql", "execute", "--datasource", "sdb",
		"--command", "SELECT name FROM person", "--command", "CREATE person SET name = 'x'")
	if code != 0 {
		t.Fatalf("execute exit = %d\n%s", code, stdout)
	}
	results := envelope(t, stdout)["results"].([]any)
	for i, want := range []string{"rows", "rows"} {
		if got := results[i].(map[string]any)["outcome"]; got != want {
			t.Errorf("results[%d].outcome = %v, want %v (a non-SQL driver never guesses)", i, got, want)
		}
	}
	first := results[0].(map[string]any)
	cols := first["cols"].([]any)
	if len(cols) != 2 || cols[0].([]any)[0] != "name" || cols[1].([]any)[0] != "nick" {
		t.Errorf("cols = %v, want the union name/nick", cols)
	}
	rows := first["rows"].([]any)
	if len(rows) != 2 || rows[1].([]any)[1] != "b" || rows[1].([]any)[0] != nil {
		t.Errorf("rows = %v, want the union with a null", rows)
	}

	code, stdout, _ = run(t, home, "sql", "execute", "--datasource", "sdb", "--command", "oops")
	if code != 1 {
		t.Fatalf("failed statement exit = %d, want 1\n%s", code, stdout)
	}
	env := envelope(t, stdout)
	if env["success"] != false {
		t.Fatalf("envelope = %v", env)
	}
	failed := env["results"].([]any)[0].(map[string]any)
	if failed["outcome"] != "failed" {
		t.Errorf("outcome = %v, want failed", failed["outcome"])
	}
	if got := failed["error"].(map[string]any)["code"]; got != "statement_failed" {
		t.Errorf("code = %v, want statement_failed", got)
	}
	if msg, _ := failed["error"].(map[string]any)["message"].(string); !strings.Contains(msg, "Parse error") {
		t.Errorf("message = %q, want the server's own text", msg)
	}
}

// TestSurrealDBHelpMentionsNamespace keeps discovery honest: the type, its
// default port and the ns/db database shape are all in the flag help.
func TestSurrealDBHelpMentionsNamespace(t *testing.T) {
	code, stdout, _ := run(t, t.TempDir(), "datasource", "add", "--help")
	if code != 0 {
		t.Fatalf("help exit = %d\n%s", code, stdout)
	}
	for _, want := range []string{"surrealdb (8000)", "ns/db", "default namespace"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("help does not mention %q:\n%s", want, stdout)
		}
	}
}

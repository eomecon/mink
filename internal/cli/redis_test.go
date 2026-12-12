package cli_test

import (
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
)

// addRedis stores a data source pointing at a miniredis server, optionally with
// extra flags.
func addRedis(t *testing.T, home string, srv *miniredis.Miniredis, extra ...string) {
	t.Helper()
	t.Setenv("MINK_MASTER_KEY", "")
	args := []string{
		"datasource", "add", "--name", "rds", "--type", "redis",
		"--host", srv.Host(), "--port", srv.Port(),
	}
	if code, stdout, _ := run(t, home, append(args, extra...)...); code != 0 {
		t.Fatalf("add exit = %d\n%s", code, stdout)
	}
}

// TestRedisDatasourceEnvelope covers the catalogue entry: type, default port,
// and TLS narrowing.
func TestRedisDatasourceEnvelope(t *testing.T) {
	home := t.TempDir()
	code, stdout, _ := run(t, home, "datasource", "add", "--name", "r", "--type", "redis",
		"--host", "redis.internal")
	if code != 0 {
		t.Fatalf("add exit = %d\n%s", code, stdout)
	}
	ds := envelope(t, stdout)["data"].(map[string]any)["datasource"].(map[string]any)
	if ds["port"].(float64) != 6379 || ds["tls"] != "disable" {
		t.Errorf("defaults = %v", ds)
	}

	// preferred has no Redis equivalent, so it is refused at add time.
	code, stdout, _ = run(t, home, "datasource", "add", "--name", "nope", "--type", "redis",
		"--host", "redis.internal", "--tls", "preferred")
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

// TestRedisDatasourceTestSucceeds runs `datasource test` end to end: the probe
// is PING.
func TestRedisDatasourceTestSucceeds(t *testing.T) {
	srv, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	defer srv.Close()
	home := t.TempDir()
	addRedis(t, home, srv)

	code, stdout, _ := run(t, home, "datasource", "test", "rds")
	if code != 0 {
		t.Fatalf("test exit = %d\n%s", code, stdout)
	}
	if got := envelope(t, stdout)["data"].(map[string]any)["connected"]; got != true {
		t.Errorf("connected = %v, want true", got)
	}
}

// TestRedisDatasourceTestFailure pins connect_failed for an unreachable server.
func TestRedisDatasourceTestFailure(t *testing.T) {
	home := t.TempDir()
	// Use a port nothing listens on.
	code, stdout, _ := run(t, home, "datasource", "add", "--name", "rds", "--type", "redis",
		"--host", "127.0.0.1", "--port", "1")
	if code != 0 {
		t.Fatalf("add exit = %d\n%s", code, stdout)
	}
	code, stdout, stderr := run(t, home, "datasource", "test", "rds")
	if code != 1 {
		t.Fatalf("test exit = %d, want 1\n%s", code, stdout)
	}
	errObj := envelope(t, stdout)["error"].(map[string]any)
	if errObj["code"] != "connect_failed" {
		t.Errorf("code = %v, want connect_failed", errObj["code"])
	}
	// The library must not log to stderr.
	if strings.TrimSpace(stderr) != "" {
		t.Errorf("stderr = %q, want empty (the library never prints)", stderr)
	}
}

// TestRedisStatementOutcomes covers the envelope shapes: string, integer,
// array, hash and null.
func TestRedisStatementOutcomes(t *testing.T) {
	srv, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	defer srv.Close()
	srv.Set("greeting", "hello")
	srv.Push("list", "a", "b", "c")
	srv.HSet("hash", "name", "alice")
	srv.HSet("hash", "age", "30")

	home := t.TempDir()
	addRedis(t, home, srv)

	code, stdout, _ := run(t, home, "sql", "execute", "--datasource", "rds",
		"--command", "GET greeting", "--command", "STRLEN greeting",
		"--command", "LRANGE list 0 -1", "--command", "HGETALL hash",
		"--command", "GET missing")
	if code != 0 {
		t.Fatalf("execute exit = %d\n%s", code, stdout)
	}
	results := envelope(t, stdout)["results"].([]any)
	if len(results) != 5 {
		t.Fatalf("results = %d, want 5", len(results))
	}

	// GET greeting: one string column, one row.
	get := results[0].(map[string]any)
	if get["outcome"] != "rows" {
		t.Errorf("GET outcome = %v, want rows", get["outcome"])
	}
	getCols := get["cols"].([]any)
	if len(getCols) != 1 || getCols[0].([]any)[0] != "value" || getCols[0].([]any)[1] != "string" {
		t.Errorf("GET cols = %v", getCols)
	}
	if get["rows"].([]any)[0].([]any)[0] != "hello" {
		t.Errorf("GET rows = %v", get["rows"])
	}

	// STRLEN greeting: integer type, decimal string value.
	counter := results[1].(map[string]any)
	if counter["cols"].([]any)[0].([]any)[1] != "integer" {
		t.Errorf("STRLEN cols = %v", counter["cols"])
	}
	if counter["rows"].([]any)[0].([]any)[0] != "5" {
		t.Errorf("STRLEN rows = %v", counter["rows"])
	}

	// LRANGE: homogeneous string list → "string" column, one row per element,
	// values unquoted (no JSON encoding).
	lrange := results[2].(map[string]any)
	if lrange["cols"].([]any)[0].([]any)[1] != "string" {
		t.Errorf("LRANGE cols = %v, want string", lrange["cols"])
	}
	lrows := lrange["rows"].([]any)
	if len(lrows) != 3 {
		t.Fatalf("LRANGE rows = %v, want 3", lrows)
	}
	for i, want := range []string{"a", "b", "c"} {
		if got := lrows[i].([]any)[0]; got != want {
			t.Errorf("LRANGE row %d = %#v, want %q (unquoted)", i, got, want)
		}
	}

	// HGETALL: one row, one column per hash key.
	hgetall := results[3].(map[string]any)
	if len(hgetall["cols"].([]any)) != 2 {
		t.Errorf("HGETALL cols = %v, want 2", hgetall["cols"])
	}
	if len(hgetall["rows"].([]any)) != 1 {
		t.Errorf("HGETALL rows = %v, want 1", hgetall["rows"])
	}

	// GET missing: null type, one null row.
	missing := results[4].(map[string]any)
	if missing["cols"].([]any)[0].([]any)[1] != "null" {
		t.Errorf("missing cols = %v", missing["cols"])
	}
	if missing["rows"].([]any)[0].([]any)[0] != nil {
		t.Errorf("missing rows = %v, want [[null]]", missing["rows"])
	}
}

// TestRedisStatementFailure keeps a bad command as statement_failed with exit 1.
func TestRedisStatementFailure(t *testing.T) {
	srv, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	defer srv.Close()
	home := t.TempDir()
	addRedis(t, home, srv)

	code, stdout, _ := run(t, home, "sql", "execute", "--datasource", "rds", "--command", "BADCOMMAND")
	if code != 1 {
		t.Fatalf("exit = %d, want 1\n%s", code, stdout)
	}
	env := envelope(t, stdout)
	if env["success"] != false {
		t.Fatalf("envelope = %v", env)
	}
	failed := env["results"].([]any)[0].(map[string]any)
	if failed["error"].(map[string]any)["code"] != "statement_failed" {
		t.Errorf("code = %v, want statement_failed", failed["error"])
	}
}

// TestRedisHelpMentionsType keeps discovery honest.
func TestRedisHelpMentionsType(t *testing.T) {
	code, stdout, _ := run(t, t.TempDir(), "datasource", "add", "--help")
	if code != 0 {
		t.Fatalf("help exit = %d\n%s", code, stdout)
	}
	if !strings.Contains(stdout, "redis (6379)") {
		t.Errorf("help does not mention redis (6379):\n%s", stdout)
	}
}

// TestRedisDatabaseFlag proves --database stores the DB number and reaches the
// server.
func TestRedisDatabaseFlag(t *testing.T) {
	srv, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	defer srv.Close()
	home := t.TempDir()
	addRedis(t, home, srv, "--database", "3")

	code, stdout, _ := run(t, home, "datasource", "show", "rds")
	if code != 0 {
		t.Fatalf("show exit = %d\n%s", code, stdout)
	}
	ds := envelope(t, stdout)["data"].(map[string]any)["datasource"].(map[string]any)
	if ds["database"] != "3" {
		t.Errorf("database = %v, want \"3\"", ds["database"])
	}

	// It must still connect with a DB number.
	if code, stdout, _ := run(t, home, "datasource", "test", "rds"); code != 0 {
		t.Fatalf("test exit = %d\n%s", code, stdout)
	}
}

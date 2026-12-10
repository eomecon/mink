package cli_test

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eomecon/mink/internal/cli"
)

// run executes one CLI run against a private home directory.
func run(t *testing.T, home string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errBuf bytes.Buffer
	app := cli.New(&out, &errBuf, home)
	code = app.Run(args)
	return code, out.String(), errBuf.String()
}

// envelope decodes the single JSON object on stdout and proves there is only
// one value on the stream.
func envelope(t *testing.T, stdout string) map[string]any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(stdout))
	var env map[string]any
	if err := dec.Decode(&env); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
	}
	if dec.More() {
		t.Fatalf("stdout carries more than one JSON value:\n%s", stdout)
	}
	return env
}

// TestDatasourceLifecycle covers add, list, show, test and remove.
func TestDatasourceLifecycle(t *testing.T) {
	home := t.TempDir()
	dbPath := filepath.Join(home, "app.db")

	code, stdout, _ := run(t, home, "datasource", "add", "--name", "local", "--type", "sqlite", "--path", dbPath)
	if code != 0 {
		t.Fatalf("add exit = %d\n%s", code, stdout)
	}
	added := envelope(t, stdout)
	if added["success"] != true {
		t.Fatalf("add envelope = %v", added)
	}

	code, stdout, _ = run(t, home, "datasource", "list")
	if code != 0 {
		t.Fatalf("list exit = %d", code)
	}
	env := envelope(t, stdout)
	data := env["data"].(map[string]any)
	if data["count"].(float64) != 1 {
		t.Errorf("count = %v, want 1", data["count"])
	}
	items := data["datasources"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["name"] != "local" {
		t.Errorf("datasources = %v", items)
	}

	code, stdout, _ = run(t, home, "datasource", "show", "local")
	if code != 0 {
		t.Fatalf("show exit = %d\n%s", code, stdout)
	}
	if got := envelope(t, stdout)["data"].(map[string]any)["datasource"].(map[string]any)["path"]; got != dbPath {
		t.Errorf("path = %v, want %v", got, dbPath)
	}

	code, stdout, _ = run(t, home, "datasource", "test", "local")
	if code != 0 {
		t.Fatalf("test exit = %d\n%s", code, stdout)
	}
	if got := envelope(t, stdout)["data"].(map[string]any)["connected"]; got != true {
		t.Errorf("connected = %v, want true", got)
	}

	code, stdout, _ = run(t, home, "datasource", "remove", "local")
	if code != 0 {
		t.Fatalf("remove exit = %d\n%s", code, stdout)
	}
	code, stdout, _ = run(t, home, "datasource", "list")
	if got := envelope(t, stdout)["data"].(map[string]any)["count"].(float64); code != 0 || got != 0 {
		t.Errorf("count after remove = %v (exit %d)", got, code)
	}
}

// TestSQLExecuteRunsOrderedStatements covers the end-to-end path.
func TestSQLExecuteRunsOrderedStatements(t *testing.T) {
	home := t.TempDir()
	dbPath := filepath.Join(home, "app.db")
	if code, stdout, _ := run(t, home, "datasource", "add", "--name", "local", "--path", dbPath); code != 0 {
		t.Fatalf("add exit = %d\n%s", code, stdout)
	}

	code, stdout, _ := run(t, home, "sql", "execute", "--datasource", "local",
		"--command", "create table t(id integer primary key, name text)",
		"--command", "insert into t(name) values ('alpha'), ('beta')",
	)
	if code != 0 {
		t.Fatalf("create/insert exit = %d\n%s", code, stdout)
	}
	env := envelope(t, stdout)
	if env["success"] != true {
		t.Fatalf("envelope = %v", env)
	}
	results := env["results"].([]any)
	if len(results) != 2 {
		t.Fatalf("results = %d, want 2", len(results))
	}
	if got := results[1].(map[string]any)["count"].(float64); got != 2 {
		t.Errorf("insert count = %v, want 2", got)
	}

	code, stdout, _ = run(t, home, "sql", "execute", "--datasource", "local",
		"--command", "select id, name from t order by id")
	if code != 0 {
		t.Fatalf("select exit = %d\n%s", code, stdout)
	}
	sel := envelope(t, stdout)
	first := sel["results"].([]any)[0].(map[string]any)
	rows := first["rows"].([]any)
	if len(rows) != 2 {
		t.Fatalf("rows = %v, want 2", rows)
	}
	row := rows[0].([]any)
	if row[0] != "1" || row[1] != "alpha" {
		t.Errorf("row = %v, want [\"1\" \"alpha\"]", row)
	}
	cols := first["cols"].([]any)
	if got := cols[0].([]any)[0]; got != "id" {
		t.Errorf("cols[0][0] = %v, want id", got)
	}
}

// TestExitCodeMatchesSuccessEnvelope is the (e) case: the process exit code is
// the envelope's success field, for every failure shape.
func TestExitCodeMatchesSuccessEnvelope(t *testing.T) {
	home := t.TempDir()
	dbPath := filepath.Join(home, "app.db")
	if code, stdout, _ := run(t, home, "datasource", "add", "--name", "local", "--path", dbPath); code != 0 {
		t.Fatalf("add exit = %d\n%s", code, stdout)
	}

	cases := []struct {
		name string
		args []string
		code string
	}{
		{
			name: "missing required flag",
			args: []string{"sql", "execute", "--datasource", "local"},
			code: "usage",
		},
		{
			name: "unknown datasource",
			args: []string{"sql", "execute", "--datasource", "ghost", "--command", "select 1"},
			code: "not_found",
		},
		{
			name: "statement failure",
			args: []string{"sql", "execute", "--datasource", "local",
				"--command", "insert into no_such_table values (1)",
				"--command", "select 1"},
			code: "statement_failed",
		},
		{
			name: "unknown flag",
			args: []string{"sql", "execute", "--datasource", "local", "--nope"},
			code: "usage",
		},
		{
			name: "unknown command",
			args: []string{"sql", "frobnicate"},
			code: "usage",
		},
		{
			name: "success",
			args: []string{"sql", "execute", "--datasource", "local", "--command", "select 1 as one"},
			code: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := run(t, home, tc.args...)
			env := envelope(t, stdout)
			success := env["success"] == true
			if success != (code == 0) {
				t.Errorf("success = %v but exit = %d\n%s", success, code, stdout)
			}
			if success {
				if tc.code != "" {
					t.Fatalf("expected failure %q", tc.code)
				}
				return
			}
			if tc.code == "" {
				t.Fatalf("expected success, got %v", env["error"])
			}
			errObj := env["error"].(map[string]any)
			if errObj["code"] != tc.code {
				t.Errorf("code = %v, want %q", errObj["code"], tc.code)
			}
			if msg, _ := errObj["message"].(string); msg == "" {
				t.Error("error message is empty")
			}
			// Usage mistakes stay one line and never dump a help page.
			if tc.code == "usage" {
				if strings.Contains(stdout, "Usage:") {
					t.Errorf("usage error printed the help page:\n%s", stdout)
				}
				if !strings.Contains(errObj["message"].(string), "usage:") {
					t.Errorf("usage error does not state the correct usage: %v", errObj["message"])
				}
			}
			if stderr != "" {
				t.Errorf("stderr = %q, want empty for a clean JSON contract", stderr)
			}
		})
	}
}

// TestStatementFailureReportsSkipped keeps attribution visible at the CLI edge.
func TestStatementFailureReportsSkipped(t *testing.T) {
	home := t.TempDir()
	dbPath := filepath.Join(home, "app.db")
	if code, stdout, _ := run(t, home, "datasource", "add", "--name", "local", "--path", dbPath); code != 0 {
		t.Fatalf("add exit = %d\n%s", code, stdout)
	}
	code, stdout, _ := run(t, home, "sql", "execute", "--datasource", "local",
		"--command", "create table t(i integer)",
		"--command", "insert into missing values (1)",
		"--command", "insert into t values (2)",
	)
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	env := envelope(t, stdout)
	if len(env["results"].([]any)) != 2 {
		t.Errorf("results = %v, want the failing statement included", env["results"])
	}
	skipped := env["skipped"].([]any)
	if len(skipped) != 1 || skipped[0].(map[string]any)["stmt"] != "insert into t values (2)" {
		t.Errorf("skipped = %v", skipped)
	}
}

// TestVersion covers the version command.
func TestVersion(t *testing.T) {
	code, stdout, _ := run(t, t.TempDir(), "version")
	if code != 0 {
		t.Fatalf("exit = %d\n%s", code, stdout)
	}
	data := envelope(t, stdout)["data"].(map[string]any)
	if data["name"] != "mink" || data["version"] == "" {
		t.Errorf("data = %v", data)
	}
	drivers := data["drivers"].([]any)
	if len(drivers) != 2 || drivers[0] != "sqlite" || drivers[1] != "sqlite3" {
		t.Errorf("drivers = %v", drivers)
	}
}

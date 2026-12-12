package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eomecon/mink/internal/cli"

	// The test binary registers the real drivers. Production registration is
	// the entry point's job (cmd/mink); internal/cli itself imports no driver.
	_ "github.com/eomecon/mink/driver/clickhouse"
	_ "github.com/eomecon/mink/driver/mssql"
	_ "github.com/eomecon/mink/driver/mysql"
	_ "github.com/eomecon/mink/driver/pg"
	_ "github.com/eomecon/mink/driver/redis"
	_ "github.com/eomecon/mink/driver/sqlite"
	_ "github.com/eomecon/mink/driver/surrealdb"
	_ "github.com/eomecon/mink/driver/trino"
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
	want := []string{"clickhouse", "mssql", "mysql", "postgres", "redis", "sqlite", "sqlite3", "surrealdb", "trino"}
	if len(drivers) != len(want) {
		t.Fatalf("drivers = %v, want %v", drivers, want)
	}
	for i, name := range want {
		if drivers[i] != name {
			t.Errorf("drivers[%d] = %v, want %q", i, drivers[i], name)
		}
	}
}

// TestDatasourceAddNetwork covers network flags, defaults and stored shape.
func TestDatasourceAddNetwork(t *testing.T) {
	home := t.TempDir()
	code, stdout, _ := run(t, home, "datasource", "add", "--name", "app", "--type", "tidb",
		"--host", "db.internal", "--username", "app", "--password-env", "APP_DB_PASSWORD",
		"--database", "app", "--tls", "skip-verify", "--property", "timeout=5s")
	if code != 0 {
		t.Fatalf("add exit = %d\n%s", code, stdout)
	}
	ds := envelope(t, stdout)["data"].(map[string]any)["datasource"].(map[string]any)
	if ds["type"] != "tidb" || ds["host"] != "db.internal" || ds["port"].(float64) != 4000 {
		t.Errorf("datasource = %v", ds)
	}
	if ds["tls"] != "skip-verify" || ds["password_env"] != "APP_DB_PASSWORD" || ds["database"] != "app" {
		t.Errorf("datasource = %v", ds)
	}
	if props, ok := ds["props"].(map[string]any); !ok || props["timeout"] != "5s" {
		t.Errorf("props = %v", ds["props"])
	}
	if strings.Contains(stdout, "password\"") {
		t.Errorf("add output leaks a password field:\n%s", stdout)
	}

	// Show must resolve the same record after a reload.
	code, stdout, _ = run(t, home, "datasource", "show", "app")
	if code != 0 {
		t.Fatalf("show exit = %d\n%s", code, stdout)
	}
	shown := envelope(t, stdout)["data"].(map[string]any)["datasource"].(map[string]any)
	if shown["port"].(float64) != 4000 || shown["password_env"] != "APP_DB_PASSWORD" {
		t.Errorf("shown = %v", shown)
	}
}

// TestMissingCredentialEnvelope pins the failure shape for an unresolvable
// password: a normal envelope, code missing_credential, exit 1.
func TestMissingCredentialEnvelope(t *testing.T) {
	home := t.TempDir()
	if code, stdout, _ := run(t, home, "datasource", "add", "--name", "x", "--type", "mysql",
		"--host", "127.0.0.1", "--database", "app"); code != 0 {
		t.Fatalf("add exit = %d\n%s", code, stdout)
	}
	code, stdout, _ := run(t, home, "sql", "execute", "--datasource", "x", "--command", "select 1")
	if code != 1 {
		t.Fatalf("execute exit = %d, want 1\n%s", code, stdout)
	}
	env := envelope(t, stdout)
	if env["success"] != false || env["results"] != nil {
		t.Fatalf("envelope = %v", env)
	}
	errObj := env["error"].(map[string]any)
	if errObj["code"] != "missing_credential" {
		t.Errorf("code = %v, want missing_credential", errObj["code"])
	}
	if msg, _ := errObj["message"].(string); !strings.Contains(msg, "password-env") {
		t.Errorf("message = %q, want it to point at --password-env", msg)
	}

	// A configured variable that is unset names the variable itself.
	const absent = "MINK_TEST_ABSENT_CREDENTIAL"
	if old, ok := os.LookupEnv(absent); ok {
		os.Unsetenv(absent)
		t.Cleanup(func() { os.Setenv(absent, old) })
	}
	if code, stdout, _ := run(t, home, "datasource", "add", "--name", "y", "--type", "mysql",
		"--host", "127.0.0.1", "--password-env", absent); code != 0 {
		t.Fatalf("add exit = %d\n%s", code, stdout)
	}
	code, stdout, _ = run(t, home, "sql", "execute", "--datasource", "y", "--command", "select 1")
	if code != 1 {
		t.Fatalf("execute exit = %d, want 1\n%s", code, stdout)
	}
	msg, _ := envelope(t, stdout)["error"].(map[string]any)["message"].(string)
	if !strings.Contains(msg, absent) {
		t.Errorf("message = %q, want it to name %s", msg, absent)
	}
}

// TestDatasourceAddValidationEnvelopes covers the two flag-value failures as
// JSON envelopes rather than panics or plain text.
func TestDatasourceAddValidationEnvelopes(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "unsupported tls",
			args: []string{"datasource", "add", "--name", "x", "--type", "mysql", "--host", "h", "--tls", "require"},
			want: "tls \"require\" is not supported",
		},
		{
			name: "missing host",
			args: []string{"datasource", "add", "--name", "x", "--type", "mysql", "--database", "app"},
			want: "requires --host",
		},
		{
			name: "password in argv is not a flag",
			args: []string{"datasource", "add", "--name", "x", "--type", "mysql", "--host", "h", "--password", "s3cret"},
			want: "unknown flag: --password",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, _ := run(t, t.TempDir(), tc.args...)
			if code != 1 {
				t.Fatalf("exit = %d, want 1\n%s", code, stdout)
			}
			env := envelope(t, stdout)
			errObj := env["error"].(map[string]any)
			if msg, _ := errObj["message"].(string); !strings.Contains(msg, tc.want) {
				t.Errorf("message = %q, want it to contain %q", msg, tc.want)
			}
			if strings.Contains(stdout, "s3cret") {
				t.Errorf("output echoes the argv secret:\n%s", stdout)
			}
		})
	}
}

// TestPostgresMissingCredential pins the PostgreSQL path: a record may be
// stored without a username or password environment variable, but connecting
// stops at missing_credential before any network access.
func TestPostgresMissingCredential(t *testing.T) {
	home := t.TempDir()
	code, stdout, _ := run(t, home, "datasource", "add", "--name", "pg", "--type", "postgres", "--host", "127.0.0.1")
	if code != 0 {
		t.Fatalf("add exit = %d\n%s", code, stdout)
	}
	ds := envelope(t, stdout)["data"].(map[string]any)["datasource"].(map[string]any)
	if ds["port"].(float64) != 5432 || ds["tls"] != "disable" {
		t.Errorf("defaults = %v", ds)
	}
	code, stdout, _ = run(t, home, "sql", "execute", "--datasource", "pg", "--command", "select 1")
	if code != 1 {
		t.Fatalf("execute exit = %d, want 1\n%s", code, stdout)
	}
	errObj := envelope(t, stdout)["error"].(map[string]any)
	if errObj["code"] != "missing_credential" {
		t.Errorf("code = %v, want missing_credential", errObj["code"])
	}
	if msg, _ := errObj["message"].(string); !strings.Contains(msg, "password-env") {
		t.Errorf("message = %q, want it to point at --password-env", msg)
	}
}

// TestClickHouseDatasourceEnvelope covers the ClickHouse type: port 9000, the
// protocol property, and the one TLS mode its driver cannot express.
func TestClickHouseDatasourceEnvelope(t *testing.T) {
	home := t.TempDir()
	code, stdout, _ := run(t, home, "datasource", "add", "--name", "ch", "--type", "clickhouse",
		"--host", "127.0.0.1", "--property", "protocol=http")
	if code != 0 {
		t.Fatalf("add exit = %d\n%s", code, stdout)
	}
	ds := envelope(t, stdout)["data"].(map[string]any)["datasource"].(map[string]any)
	if ds["port"].(float64) != 9000 || ds["tls"] != "disable" {
		t.Errorf("defaults = %v", ds)
	}
	if props, ok := ds["props"].(map[string]any); !ok || props["protocol"] != "http" {
		t.Errorf("props = %v", ds["props"])
	}

	code, stdout, _ = run(t, home, "sql", "execute", "--datasource", "ch", "--command", "select 1")
	if code != 1 {
		t.Fatalf("execute exit = %d, want 1\n%s", code, stdout)
	}
	if got := envelope(t, stdout)["error"].(map[string]any)["code"]; got != "missing_credential" {
		t.Errorf("code = %v, want missing_credential", got)
	}

	code, stdout, _ = run(t, home, "datasource", "add", "--name", "nope", "--type", "clickhouse",
		"--host", "127.0.0.1", "--tls", "preferred")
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

// TestSQLExecuteHelpExplainsCount keeps the zero-count caveat discoverable.
func TestSQLExecuteHelpExplainsCount(t *testing.T) {
	code, stdout, _ := run(t, t.TempDir(), "sql", "execute", "--help")
	if code != 0 {
		t.Fatalf("help exit = %d\n%s", code, stdout)
	}
	if !strings.Contains(stdout, "count may be 0 even when the statement wrote data") {
		t.Errorf("help does not explain the zero count:\n%s", stdout)
	}
	if !strings.Contains(stdout, `"json"`) {
		t.Errorf("help does not mention the nested JSON encoding:\n%s", stdout)
	}
}

// TestDatasourceAddRejectsTLSModeNotInCatalog keeps a PostgreSQL sslmode name
// out of --tls: require is the driver's mapping, not a mink mode.
func TestDatasourceAddRejectsTLSModeNotInCatalog(t *testing.T) {
	code, stdout, _ := run(t, t.TempDir(), "datasource", "add", "--name", "pg", "--type", "postgres",
		"--host", "127.0.0.1", "--tls", "require")
	if code != 1 {
		t.Fatalf("exit = %d, want 1\n%s", code, stdout)
	}
	errObj := envelope(t, stdout)["error"].(map[string]any)
	if errObj["code"] != "invalid_argument" {
		t.Errorf("code = %v, want invalid_argument", errObj["code"])
	}
	if msg, _ := errObj["message"].(string); !strings.Contains(msg, "disable, skip-verify, preferred, verify-full") {
		t.Errorf("message = %q, want the accepted modes", msg)
	}
}

// TestDatasourceAddHelpListsTypes keeps discovery honest: the type values and
// their default ports must be visible without reading the source.
func TestDatasourceAddHelpListsTypes(t *testing.T) {
	code, stdout, _ := run(t, t.TempDir(), "datasource", "add", "--help")
	if code != 0 {
		t.Fatalf("help exit = %d\n%s", code, stdout)
	}
	for _, want := range []string{
		"clickhouse (9000)",
		"mssql (1433)", "sqlserver (1433)", "Azure SQL",
		"mysql (3306)", "mariadb (3306)", "tidb (4000)", "greatsql (3306)",
		"starrocks (9030)", "doris (9030)", "oceanbase (2881)", "sqlite (file)",
		"postgres (5432)", "postgresql (5432)", "pgsql (5432)",
		"cockroach (5432)", "cockroachdb (5432)", "crdb (5432)",
		"yugabyte (5433)", "yugabytedb (5433)", "yb (5433)",
		"surrealdb (8000)", "ns/db",
		"redis (6379)",
		"timescaledb (5432)", "greenplum (5432)", "gaussdb (8000)", "hologres (80)",
		"pgvector (5432)", "redshift (5439)", "questdb (8812)", "polardb-pg (5432)",
		"databend (3307)", "singlestore (3306)", "vitess (15306)", "polardb (3306)",
		"trino (8080)",
		"--password-env", "--tls", "disable, skip-verify, preferred, verify-full",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("help does not mention %q:\n%s", want, stdout)
		}
	}
}

// TestDatasourceAddAcceptsProtocolAliases covers the alias tier end to end:
// the flag enum, the store and the JSON output all carry the alias unchanged,
// including a hyphenated name, and the default port comes from the catalogue.
func TestDatasourceAddAcceptsProtocolAliases(t *testing.T) {
	cases := []struct {
		typ  string
		port float64
	}{
		{"polardb-pg", 5432},
		{"PolarDB-PG", 5432},
		{"hologres", 80},
		{"gaussdb", 8000},
		{"redshift", 5439},
		{"questdb", 8812},
		{"databend", 3307},
		{"vitess", 15306},
	}
	for _, tc := range cases {
		t.Run(tc.typ, func(t *testing.T) {
			home := t.TempDir()
			code, stdout, _ := run(t, home, "datasource", "add", "--name", "app",
				"--type", tc.typ, "--host", "db.internal", "--tls", "preferred")
			if code != 0 {
				t.Fatalf("add exit = %d\n%s", code, stdout)
			}
			ds := envelope(t, stdout)["data"].(map[string]any)["datasource"].(map[string]any)
			if ds["type"] != strings.ToLower(tc.typ) || ds["port"] != tc.port || ds["tls"] != "preferred" {
				t.Errorf("datasource = %v, want type %q port %v", ds, strings.ToLower(tc.typ), tc.port)
			}
		})
	}
}

// TestOldDatasourceFileStillWorks keeps pre-existing ~/.mink/datasources.json
// files readable through the CLI.
func TestOldDatasourceFileStillWorks(t *testing.T) {
	home := t.TempDir()
	old := `{
  "version": 1,
  "datasources": [
    {
      "id": "ds_37db451686d8",
      "name": "demo",
      "type": "sqlite",
      "path": "/tmp/demo.db"
    }
  ]
}
`
	if err := os.WriteFile(filepath.Join(home, "datasources.json"), []byte(old), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	code, stdout, _ := run(t, home, "datasource", "show", "demo")
	if code != 0 {
		t.Fatalf("show exit = %d\n%s", code, stdout)
	}
	ds := envelope(t, stdout)["data"].(map[string]any)["datasource"].(map[string]any)
	if ds["type"] != "sqlite" || ds["path"] != "/tmp/demo.db" {
		t.Errorf("datasource = %v", ds)
	}
	code, stdout, _ = run(t, home, "datasource", "list")
	if code != 0 {
		t.Fatalf("list exit = %d\n%s", code, stdout)
	}
	data := envelope(t, stdout)["data"].(map[string]any)
	if data["count"].(float64) != 1 {
		t.Errorf("count = %v, want 1", data["count"])
	}
}

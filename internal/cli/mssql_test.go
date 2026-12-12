package cli_test

import (
	"net"
	"strconv"
	"strings"
	"testing"
)

// addMSSQL stores a SQL Server data source. The password comes from an
// environment variable, so no credential file is needed.
func addMSSQL(t *testing.T, home, name, typ string, extra ...string) {
	t.Helper()
	t.Setenv("MINK_TEST_MSSQL_PASSWORD", "s3cret-p@ss")
	t.Setenv("MINK_MASTER_KEY", "")
	args := []string{
		"datasource", "add", "--name", name, "--type", typ,
		"--host", "db.internal", "--username", "app",
		"--password-env", "MINK_TEST_MSSQL_PASSWORD", "--database", "app",
	}
	if code, stdout, _ := run(t, home, append(args, extra...)...); code != 0 {
		t.Fatalf("add exit = %d\n%s", code, stdout)
	}
}

// TestMSSQLDatasourceEnvelope covers the catalogue entries: the default port,
// the sqlserver alias, and the four TLS modes the driver can express.
func TestMSSQLDatasourceEnvelope(t *testing.T) {
	home := t.TempDir()
	addMSSQL(t, home, "ms", "mssql")
	ds := show(t, home, "ms")
	if ds["type"] != "mssql" || ds["port"].(float64) != 1433 || ds["tls"] != "disable" {
		t.Errorf("defaults = %v", ds)
	}

	addMSSQL(t, home, "alias", "sqlserver", "--port", "1434")
	alias := show(t, home, "alias")
	if alias["type"] != "sqlserver" || alias["port"].(float64) != 1434 {
		t.Errorf("alias = %v, want type sqlserver kept as given", alias)
	}

	for _, mode := range []string{"disable", "skip-verify", "preferred", "verify-full"} {
		name := "tls-" + mode
		addMSSQL(t, home, name, "mssql", "--tls", mode)
		if got := show(t, home, name)["tls"]; got != mode {
			t.Errorf("tls %q: stored %v, want it storable", mode, got)
		}
	}
}

// show returns the stored record of one data source.
func show(t *testing.T, home, name string) map[string]any {
	t.Helper()
	code, stdout, _ := run(t, home, "datasource", "show", name)
	if code != 0 {
		t.Fatalf("show exit = %d\n%s", code, stdout)
	}
	return envelope(t, stdout)["data"].(map[string]any)["datasource"].(map[string]any)
}

// TestMSSQLMissingCredentialStopsBeforeTheNetwork pins that a record without
// a password source never reaches the server.
func TestMSSQLMissingCredentialStopsBeforeTheNetwork(t *testing.T) {
	home := t.TempDir()
	if code, stdout, _ := run(t, home, "datasource", "add", "--name", "ms", "--type", "mssql",
		"--host", "db.internal", "--username", "app"); code != 0 {
		t.Fatalf("add exit = %d\n%s", code, stdout)
	}
	code, stdout, _ := run(t, home, "sql", "execute", "--datasource", "ms", "--command", "select 1")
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

// closedPort returns a loopback port nothing listens on.
func closedPort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	ln.Close()
	return port
}

// closingListener returns a loopback port whose listener accepts connections
// and closes them at once: it speaks no TDS.
func closingListener(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	return strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
}

// TestMSSQLConnectFailedKeepsPasswordOut runs the real driver against a
// listener that accepts and closes: the failure is a normal connect_failed
// envelope, stderr stays empty (the driver prints nothing) and the password
// appears nowhere.
func TestMSSQLConnectFailedKeepsPasswordOut(t *testing.T) {
	home := t.TempDir()
	addMSSQL(t, home, "ms", "mssql", "--host", "127.0.0.1", "--port", closingListener(t))

	code, stdout, stderr := run(t, home, "sql", "execute", "--datasource", "ms",
		"--command", "select 1", "--command", "select 2")
	if code != 1 {
		t.Fatalf("execute exit = %d, want 1\n%s", code, stdout)
	}
	env := envelope(t, stdout)
	if errObj := env["error"].(map[string]any); errObj["code"] != "connect_failed" {
		t.Errorf("code = %v, want connect_failed", errObj["code"])
	}
	// A connection failure is reported before any statement runs, so no
	// statement is listed as having run or as skipped.
	if env["results"] != nil || env["skipped"] != nil {
		t.Errorf("envelope carries statements: results = %v skipped = %v", env["results"], env["skipped"])
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want empty", stderr)
	}

	code, stdout, stderr = run(t, home, "datasource", "test", "ms")
	if code != 1 {
		t.Fatalf("test exit = %d, want 1\n%s", code, stdout)
	}
	if errObj := envelope(t, stdout)["error"].(map[string]any); errObj["code"] != "connect_failed" {
		t.Errorf("code = %v, want connect_failed", errObj["code"])
	}
	for _, text := range []string{stdout, stderr} {
		if strings.Contains(text, "s3cret") || strings.Contains(text, "p@ss") {
			t.Errorf("output leaks the password:\n%s", text)
		}
	}
}

// TestMSSQLRefusesOwnedPropertiesAndWeakLogins keeps the contract at the CLI
// edge: a property mink owns, and a login that is not a SQL login, fail at
// connect time with the driver's reason and never reach the server.
func TestMSSQLRefusesOwnedPropertiesAndWeakLogins(t *testing.T) {
	cases := []struct {
		name  string
		extra []string
		want  string
	}{
		{"reserved tls property", []string{"--property", "encrypt=disable"}, "controlled by mink"},
		{"reserved trust property", []string{"--property", "trustservercertificate=true"}, "controlled by mink"},
		{"unsupported property", []string{"--property", "packet_size=8192"}, "not supported"},
	}
	home := t.TempDir()
	t.Setenv("MINK_TEST_MSSQL_PASSWORD", "s3cret-p@ss")
	t.Setenv("MINK_MASTER_KEY", "")
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			name := "ms-" + strconv.Itoa(i)
			addMSSQL(t, home, name, "mssql",
				append([]string{"--host", "127.0.0.1", "--port", closedPort(t), "--tls", "verify-full"}, tc.extra...)...)
			code, stdout, _ := run(t, home, "datasource", "test", name)
			if code != 1 {
				t.Fatalf("test exit = %d, want 1\n%s", code, stdout)
			}
			errObj := envelope(t, stdout)["error"].(map[string]any)
			if errObj["code"] != "connect_failed" {
				t.Errorf("code = %v, want connect_failed", errObj["code"])
			}
			if msg, _ := errObj["message"].(string); !strings.Contains(msg, tc.want) {
				t.Errorf("message = %q, want it to contain %q", msg, tc.want)
			}
		})
	}

	if code, stdout, _ := run(t, home, "datasource", "add", "--name", "win", "--type", "mssql",
		"--host", "127.0.0.1", "--username", `CORP\app`, "--password-env", "MINK_TEST_MSSQL_PASSWORD"); code != 0 {
		t.Fatalf("add exit = %d\n%s", code, stdout)
	}
	code, stdout, _ := run(t, home, "datasource", "test", "win")
	if code != 1 {
		t.Fatalf("test exit = %d, want 1\n%s", code, stdout)
	}
	msg, _ := envelope(t, stdout)["error"].(map[string]any)["message"].(string)
	if !strings.Contains(msg, "Windows authentication") {
		t.Errorf("message = %q, want it to refuse a Windows-style login", msg)
	}
}

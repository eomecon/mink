package cli_test

import (
	"strconv"
	"strings"
	"testing"
)

// addTrino stores a Trino data source. The password comes from an environment
// variable, so no credential file is needed.
func addTrino(t *testing.T, home, name string, extra ...string) {
	t.Helper()
	t.Setenv("MINK_TEST_TRINO_PASSWORD", "s3cret-p@ss")
	t.Setenv("MINK_MASTER_KEY", "")
	args := []string{
		"datasource", "add", "--name", name, "--type", "trino",
		"--host", "coordinator.internal", "--username", "app",
		"--password-env", "MINK_TEST_TRINO_PASSWORD", "--database", "hive/default",
	}
	if code, stdout, _ := run(t, home, append(args, extra...)...); code != 0 {
		t.Fatalf("add exit = %d\n%s", code, stdout)
	}
}

// TestTrinoDatasourceEnvelope covers the catalogue entry: the HTTP port, and
// the three TLS modes the client protocol can express. preferred is refused at
// add time by the narrowed catalogue, with the accepted modes in the message.
func TestTrinoDatasourceEnvelope(t *testing.T) {
	home := t.TempDir()
	addTrino(t, home, "tr")
	ds := show(t, home, "tr")
	if ds["type"] != "trino" || ds["port"].(float64) != 8080 || ds["tls"] != "disable" {
		t.Errorf("defaults = %v", ds)
	}
	if ds["database"] != "hive/default" {
		t.Errorf("database = %v, want catalog/schema kept as given", ds["database"])
	}

	for _, mode := range []string{"disable", "skip-verify", "verify-full"} {
		name := "tls-" + mode
		addTrino(t, home, name, "--tls", mode)
		if got := show(t, home, name)["tls"]; got != mode {
			t.Errorf("tls %q: stored %v, want it storable", mode, got)
		}
	}

	code, stdout, _ := run(t, home, "datasource", "add", "--name", "pref", "--type", "trino",
		"--host", "coordinator.internal", "--tls", "preferred")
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

// TestTrinoConnectFailedKeepsPasswordOut runs the real driver against a port
// nothing listens on: the failure is a normal connect_failed envelope, stderr
// stays empty (the driver prints nothing) and the password appears nowhere.
func TestTrinoConnectFailedKeepsPasswordOut(t *testing.T) {
	home := t.TempDir()
	addTrino(t, home, "tr", "--host", "127.0.0.1", "--port", closedPort(t), "--tls", "skip-verify")

	code, stdout, stderr := run(t, home, "sql", "execute", "--datasource", "tr",
		"--command", "select 1", "--command", "select 2")
	if code != 1 {
		t.Fatalf("execute exit = %d, want 1\n%s", code, stdout)
	}
	env := envelope(t, stdout)
	if errObj := env["error"].(map[string]any); errObj["code"] != "connect_failed" {
		t.Errorf("code = %v, want connect_failed", errObj["code"])
	}
	if env["results"] != nil || env["skipped"] != nil {
		t.Errorf("envelope carries statements: results = %v skipped = %v", env["results"], env["skipped"])
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want empty", stderr)
	}
	for _, text := range []string{stdout, stderr} {
		if strings.Contains(text, "s3cret") || strings.Contains(text, "p@ss") {
			t.Errorf("output leaks the password:\n%s", text)
		}
	}
}

// TestTrinoRefusesOwnedPropertiesAndPlaintextPasswords keeps the contract at
// the CLI edge: a property mink owns, an unknown one, and a password without
// TLS all fail at connect time with the driver's reason.
func TestTrinoRefusesOwnedPropertiesAndPlaintextPasswords(t *testing.T) {
	cases := []struct {
		name  string
		extra []string
		want  string
	}{
		{"reserved tls property", []string{"--property", "ssl_verification=NONE"}, "controlled by mink"},
		{"reserved token property", []string{"--property", "access_token=jwt"}, "controlled by mink"},
		{"unsupported property", []string{"--property", "session_properties=x=1"}, "not supported"},
		{"password over http", nil, "requires TLS"},
	}
	home := t.TempDir()
	t.Setenv("MINK_TEST_TRINO_PASSWORD", "s3cret-p@ss")
	t.Setenv("MINK_MASTER_KEY", "")
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			name := "tr-" + strconv.Itoa(i)
			// Every case must stop before the network: port 1 is never up.
			extra := append([]string{"--host", "127.0.0.1", "--port", "1", "--tls", "disable"}, tc.extra...)
			addTrino(t, home, name, extra...)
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
}

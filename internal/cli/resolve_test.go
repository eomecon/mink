package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eomecon/mink/internal/credential"
	"github.com/eomecon/mink/internal/datasource"
)

// newTestApp builds an App with a private home and an injected environment.
func newTestApp(t *testing.T, home string, env map[string]string) (*App, *bytes.Buffer) {
	t.Helper()
	var out, errBuf bytes.Buffer
	app := New(&out, &errBuf, home)
	app.LookupEnv = func(name string) (string, bool) {
		value, ok := env[name]
		return value, ok
	}
	return app, &out
}

// TestImportEnvSwitchesExecutionPath proves the password survives the switch
// from password_env to a credential: the execution path's resolver still gets
// the same value while the environment lookup has nothing left to give.
func TestImportEnvSwitchesExecutionPath(t *testing.T) {
	home := t.TempDir()
	const canary = "s3cr3t-canary"
	env := map[string]string{"APP_DB_PASSWORD": canary}
	app, out := newTestApp(t, home, env)

	if code := app.Run([]string{"datasource", "add", "--name", "app", "--type", "mysql",
		"--host", "127.0.0.1", "--username", "dbuser", "--password-env", "APP_DB_PASSWORD"}); code != 0 {
		t.Fatalf("datasource add exit = %d\n%s", code, out.String())
	}
	out.Reset()
	if code := app.Run([]string{"credential", "import-env", "app"}); code != 0 {
		t.Fatalf("import-env exit = %d\n%s", code, out.String())
	}

	path, err := app.storePath()
	if err != nil {
		t.Fatalf("store path: %v", err)
	}
	store, err := datasource.Load(path)
	if err != nil {
		t.Fatalf("load datasource: %v", err)
	}
	ds, ok := store.Find("app")
	if !ok {
		t.Fatal("data source not found")
	}
	if ds.Credential != "app" || ds.PasswordEnv != "APP_DB_PASSWORD" {
		t.Errorf("record = %+v, want credential app and password_env kept", ds)
	}

	// The password_env name is documentation now, not the value source: a
	// lookup that has nothing must still resolve the same password.
	calls := 0
	app.LookupEnv = func(string) (string, bool) { calls++; return "", false }
	spec, err := app.openSpec(ds, "")
	if err != nil {
		t.Fatalf("openSpec: %v", err)
	}
	if spec.Password != canary {
		t.Errorf("password = %q, want the imported value", spec.Password)
	}
	if spec.Username != "dbuser" {
		t.Errorf("username = %q, want dbuser", spec.Username)
	}
	if calls != 0 {
		t.Errorf("environment lookup ran %d times, want 0 while a credential is set", calls)
	}

	raw, err := os.ReadFile(filepath.Join(home, credential.FileName))
	if err != nil {
		t.Fatalf("read credentials: %v", err)
	}
	if strings.Contains(string(raw), canary) {
		t.Errorf("credentials file carries the plaintext:\n%s", raw)
	}
}

// TestOpenSpecResolutionWiring covers the priority order where the CLI hands a
// data source to the resolver: explicit flag, stored credential, environment,
// default, and nothing.
func TestOpenSpecResolutionWiring(t *testing.T) {
	home := t.TempDir()
	env := map[string]string{"APP_DB_PASSWORD": "env-password"}
	app, out := newTestApp(t, home, env)

	for _, tc := range []struct {
		name string
		cred string
	}{
		{"flag-cred", "flag-password"},
		{"ds-cred", "ds-password"},
		{"default-cred", "default-password"},
	} {
		app.Stdin = strings.NewReader(tc.cred + "\n")
		if code := app.Run([]string{"credential", "add", "--name", tc.name, "--password-stdin"}); code != 0 {
			t.Fatalf("add %s exit = %d\n%s", tc.name, code, out.String())
		}
		out.Reset()
	}
	if code := app.Run([]string{"credential", "set-default", "default-cred"}); code != 0 {
		t.Fatalf("set-default exit = %d\n%s", code, out.String())
	}

	ds := datasource.Spec{Name: "app", Type: "mysql", Host: "127.0.0.1", PasswordEnv: "APP_DB_PASSWORD", Credential: "ds-cred"}
	spec, err := app.openSpec(ds, "flag-cred")
	if err != nil || spec.Password != "flag-password" {
		t.Fatalf("explicit flag: password = %q, %v", spec.Password, err)
	}
	spec, err = app.openSpec(ds, "")
	if err != nil || spec.Password != "ds-password" {
		t.Fatalf("datasource credential: password = %q, %v", spec.Password, err)
	}
	ds.Credential = ""
	spec, err = app.openSpec(ds, "")
	if err != nil || spec.Password != "env-password" {
		t.Fatalf("password_env: password = %q, %v", spec.Password, err)
	}
	ds.PasswordEnv = ""
	spec, err = app.openSpec(ds, "")
	if err != nil || spec.Password != "default-password" {
		t.Fatalf("default: password = %q, %v", spec.Password, err)
	}

	empty, _ := newTestApp(t, t.TempDir(), map[string]string{})
	_, err = empty.openSpec(ds, "")
	var missing *credential.MissingError
	if !errors.As(err, &missing) {
		t.Fatalf("err = %v, want MissingError", err)
	}
	if !strings.Contains(err.Error(), "no credential specified and no default credential") {
		t.Errorf("message = %q", err)
	}
}

// TestCredentialUsernameFillsEmptyDataSourceUsername keeps identity with the
// credential while letting the data source override it.
func TestCredentialUsernameFillsEmptyDataSourceUsername(t *testing.T) {
	home := t.TempDir()
	app, out := newTestApp(t, home, nil)
	app.Stdin = strings.NewReader("cred-password\n")
	if code := app.Run([]string{"credential", "add", "--name", "prod-app", "--username", "cred-user", "--password-stdin"}); code != 0 {
		t.Fatalf("add exit = %d\n%s", code, out.String())
	}
	ds := datasource.Spec{Name: "app", Type: "mysql", Host: "127.0.0.1", Credential: "prod-app"}
	spec, err := app.openSpec(ds, "")
	if err != nil || spec.Username != "cred-user" {
		t.Errorf("username = %q, %v; want cred-user", spec.Username, err)
	}
	ds.Username = "ds-user"
	spec, err = app.openSpec(ds, "")
	if err != nil || spec.Username != "ds-user" {
		t.Errorf("username = %q, %v; want ds-user", spec.Username, err)
	}
}

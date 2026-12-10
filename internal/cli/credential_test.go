package cli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eomecon/mink/internal/cli"
)

// result is one CLI run captured for assertions.
type result struct {
	code   int
	stdout string
	stderr string
}

// runInput executes one CLI run with a private home, an optional stdin and an
// optional App tweak (for injecting the hidden prompt).
func runInput(t *testing.T, home, stdin string, configure func(*cli.App), args ...string) result {
	t.Helper()
	var out, errBuf bytes.Buffer
	app := cli.New(&out, &errBuf, home)
	if stdin != "" {
		app.Stdin = strings.NewReader(stdin)
	}
	if configure != nil {
		configure(app)
	}
	code := app.Run(args)
	return result{code: code, stdout: out.String(), stderr: errBuf.String()}
}

// credentialField digs one credential out of an envelope.
func credentialField(t *testing.T, stdout string) map[string]any {
	t.Helper()
	env := envelope(t, stdout)
	data, ok := env["data"].(map[string]any)
	if !ok {
		t.Fatalf("envelope has no data: %v", env)
	}
	cred, ok := data["credential"].(map[string]any)
	if !ok {
		t.Fatalf("envelope has no credential: %v", data)
	}
	return cred
}

// TestCredentialAddListShowHidesSecret is the canary test: no stdout of add,
// list or show may contain the password or the ciphertext.
func TestCredentialAddListShowHidesSecret(t *testing.T) {
	home := t.TempDir()
	const canary = "s3cr3t-canary"

	added := runInput(t, home, canary+"\n", nil, "credential", "add", "--name", "prod-app", "--username", "app", "--password-stdin", "--default")
	if added.code != 0 {
		t.Fatalf("add exit = %d\n%s", added.code, added.stdout)
	}
	cred := credentialField(t, added.stdout)
	if cred["name"] != "prod-app" || cred["username"] != "app" || cred["default"] != true {
		t.Errorf("credential = %v", cred)
	}
	if cred["key_id"] != "k1" || cred["has_secret"] != true {
		t.Errorf("credential = %v", cred)
	}

	listed := runInput(t, home, "", nil, "credential", "list", "--json")
	if listed.code != 0 {
		t.Fatalf("list exit = %d\n%s", listed.code, listed.stdout)
	}
	data := envelope(t, listed.stdout)["data"].(map[string]any)
	if data["count"].(float64) != 1 {
		t.Errorf("count = %v, want 1", data["count"])
	}
	items := data["credentials"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["default"] != true {
		t.Errorf("credentials = %v", items)
	}

	shown := runInput(t, home, "", nil, "credential", "show", "prod-app")
	if shown.code != 0 {
		t.Fatalf("show exit = %d\n%s", shown.code, shown.stdout)
	}
	shownCred := credentialField(t, shown.stdout)
	if shownCred["created_at"] == "" || shownCred["updated_at"] == "" {
		t.Errorf("show is missing timestamps: %v", shownCred)
	}

	for name, out := range map[string]string{"add": added.stdout, "list": listed.stdout, "show": shown.stdout} {
		for _, secretish := range []string{canary, "ciphertext", "nonce"} {
			if strings.Contains(out, secretish) {
				t.Errorf("%s output contains %q:\n%s", name, secretish, out)
			}
		}
	}
	if added.stderr != "" || listed.stderr != "" || shown.stderr != "" {
		t.Errorf("stderr is not empty: %q %q %q", added.stderr, listed.stderr, shown.stderr)
	}

	// The files are private and carry ciphertext only.
	for _, name := range []string{"credentials.json", "key"} {
		info, err := os.Stat(filepath.Join(home, name))
		if err != nil {
			t.Fatalf("stat %s: %v", name, err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("%s mode = %v, want 0600", name, got)
		}
	}
	raw, err := os.ReadFile(filepath.Join(home, "credentials.json"))
	if err != nil {
		t.Fatalf("read credentials: %v", err)
	}
	if strings.Contains(string(raw), canary) {
		t.Errorf("credentials file carries the plaintext:\n%s", raw)
	}
	if !strings.Contains(string(raw), "\"nonce\"") || !strings.Contains(string(raw), "\"ciphertext\"") {
		t.Errorf("credentials file is missing the encrypted secret:\n%s", raw)
	}
}

// TestCredentialAddRejectsPasswordFlag keeps the password out of argv: there is
// no --password flag, and the argument is not echoed.
func TestCredentialAddRejectsPasswordFlag(t *testing.T) {
	const canary = "s3cr3t-canary"
	res := runInput(t, t.TempDir(), "", nil, "credential", "add", "--name", "x", "--password", canary)
	if res.code != 1 {
		t.Fatalf("exit = %d, want 1\n%s", res.code, res.stdout)
	}
	errObj := envelope(t, res.stdout)["error"].(map[string]any)
	if errObj["code"] != "usage" {
		t.Errorf("code = %v, want usage", errObj["code"])
	}
	if msg, _ := errObj["message"].(string); !strings.Contains(msg, "unknown flag: --password") {
		t.Errorf("message = %q", msg)
	}
	if strings.Contains(res.stdout, canary) {
		t.Errorf("stdout echoes the argv secret:\n%s", res.stdout)
	}
}

// TestCredentialAddWithoutPipeUsesPrompt covers a non-terminal stdin: the
// command explains --password-stdin instead of blocking on input.
func TestCredentialAddWithoutPipeUsesPrompt(t *testing.T) {
	res := runInput(t, t.TempDir(), "not-a-terminal\n", nil, "credential", "add", "--name", "x")
	if res.code != 1 {
		t.Fatalf("exit = %d, want 1\n%s", res.code, res.stdout)
	}
	msg, _ := envelope(t, res.stdout)["error"].(map[string]any)["message"].(string)
	if !strings.Contains(msg, "--password-stdin") {
		t.Errorf("message = %q, want it to point at --password-stdin", msg)
	}
}

// TestCredentialAddHiddenPrompt injects the hidden prompt so the no-stdin path
// is testable without a real TTY.
func TestCredentialAddHiddenPrompt(t *testing.T) {
	home := t.TempDir()
	const canary = "s3cr3t-prompt"
	prompt := func(*cli.App) func() (string, error) {
		return func() (string, error) { return canary, nil }
	}
	res := runInput(t, home, "", func(app *cli.App) { app.PromptSecret = prompt(app) },
		"credential", "add", "--name", "prod-app", "--username", "app")
	if res.code != 0 {
		t.Fatalf("add exit = %d\n%s", res.code, res.stdout)
	}
	if strings.Contains(res.stdout, canary) {
		t.Errorf("stdout leaks the prompted password:\n%s", res.stdout)
	}
	tested := runInput(t, home, "", nil, "credential", "test", "prod-app")
	if tested.code != 0 {
		t.Fatalf("test exit = %d\n%s", tested.code, tested.stdout)
	}
	if got := envelope(t, tested.stdout)["data"].(map[string]any)["secret_readable"]; got != true {
		t.Errorf("secret_readable = %v, want true", got)
	}
}

// TestCredentialDefaultIsMutuallyExclusive drives the default flag through the
// CLI, where writes go through the store.
func TestCredentialDefaultIsMutuallyExclusive(t *testing.T) {
	home := t.TempDir()
	runInput(t, home, "one-pw\n", nil, "credential", "add", "--name", "one", "--password-stdin", "--default")
	runInput(t, home, "two-pw\n", nil, "credential", "add", "--name", "two", "--password-stdin", "--default")

	list := runInput(t, home, "", nil, "credential", "list")
	items := envelope(t, list.stdout)["data"].(map[string]any)["credentials"].([]any)
	defaults := 0
	for _, item := range items {
		if item.(map[string]any)["default"] == true {
			defaults++
			if item.(map[string]any)["name"] != "two" {
				t.Errorf("default = %v, want two", item.(map[string]any)["name"])
			}
		}
	}
	if defaults != 1 {
		t.Errorf("defaults = %d, want 1", defaults)
	}

	if res := runInput(t, home, "", nil, "credential", "set-default", "one"); res.code != 0 {
		t.Fatalf("set-default exit = %d\n%s", res.code, res.stdout)
	}
	list = runInput(t, home, "", nil, "credential", "list")
	defaults = 0
	for _, item := range envelope(t, list.stdout)["data"].(map[string]any)["credentials"].([]any) {
		if item.(map[string]any)["default"] == true {
			defaults++
			if item.(map[string]any)["name"] != "one" {
				t.Errorf("default = %v, want one", item.(map[string]any)["name"])
			}
		}
	}
	if defaults != 1 {
		t.Errorf("defaults after set-default = %d, want 1", defaults)
	}
}

// TestCredentialRemoveRefusesWhileReferenced pins credential_in_use, the
// referring data source names and --force.
func TestCredentialRemoveRefusesWhileReferenced(t *testing.T) {
	home := t.TempDir()
	if res := runInput(t, home, "s3cr3t-canary\n", nil, "credential", "add", "--name", "prod-app", "--password-stdin"); res.code != 0 {
		t.Fatalf("add credential exit = %d\n%s", res.code, res.stdout)
	}
	if res := runInput(t, home, "", nil, "datasource", "add", "--name", "local", "--type", "sqlite", "--path", filepath.Join(home, "app.db")); res.code != 0 {
		t.Fatalf("add sqlite exit = %d\n%s", res.code, res.stdout)
	}
	if res := runInput(t, home, "", nil, "datasource", "add", "--name", "app", "--type", "mysql",
		"--host", "127.0.0.1", "--username", "app", "--credential", "prod-app", "--database", "app"); res.code != 0 {
		t.Fatalf("add mysql exit = %d\n%s", res.code, res.stdout)
	}

	refused := runInput(t, home, "", nil, "credential", "remove", "prod-app")
	if refused.code != 1 {
		t.Fatalf("remove exit = %d, want 1\n%s", refused.code, refused.stdout)
	}
	errObj := envelope(t, refused.stdout)["error"].(map[string]any)
	if errObj["code"] != "credential_in_use" {
		t.Errorf("code = %v, want credential_in_use", errObj["code"])
	}
	if msg, _ := errObj["message"].(string); !strings.Contains(msg, "app") {
		t.Errorf("message = %q, want it to list the referring data source", msg)
	}
	if res := runInput(t, home, "", nil, "credential", "show", "prod-app"); res.code != 0 {
		t.Error("credential was removed although the removal was refused")
	}

	forced := runInput(t, home, "", nil, "credential", "remove", "prod-app", "--force")
	if forced.code != 0 {
		t.Fatalf("forced remove exit = %d\n%s", forced.code, forced.stdout)
	}
	refs := envelope(t, forced.stdout)["data"].(map[string]any)["referenced_by"].([]any)
	if len(refs) != 1 || refs[0] != "app" {
		t.Errorf("referenced_by = %v, want [app]", refs)
	}

	// The dangling reference is a typed missing_credential, not a silent empty
	// password.
	exec := runInput(t, home, "", nil, "sql", "execute", "--datasource", "app", "--command", "select 1")
	if exec.code != 1 {
		t.Fatalf("execute exit = %d, want 1\n%s", exec.code, exec.stdout)
	}
	errObj = envelope(t, exec.stdout)["error"].(map[string]any)
	if errObj["code"] != "missing_credential" {
		t.Errorf("code = %v, want missing_credential", errObj["code"])
	}
}

// TestCredentialRenameUpdatesDataSourceReferences keeps a rename from stranding
// data sources on a name that is gone.
func TestCredentialRenameUpdatesDataSourceReferences(t *testing.T) {
	home := t.TempDir()
	runInput(t, home, "s3cr3t-canary\n", nil, "credential", "add", "--name", "old", "--password-stdin")
	runInput(t, home, "", nil, "datasource", "add", "--name", "app", "--type", "mysql", "--host", "127.0.0.1", "--credential", "old")

	renamed := runInput(t, home, "", nil, "credential", "rename", "old", "new")
	if renamed.code != 0 {
		t.Fatalf("rename exit = %d\n%s", renamed.code, renamed.stdout)
	}
	refs := envelope(t, renamed.stdout)["data"].(map[string]any)["datasources"].([]any)
	if len(refs) != 1 || refs[0] != "app" {
		t.Errorf("datasources = %v, want [app]", refs)
	}
	shown := runInput(t, home, "", nil, "datasource", "show", "app")
	ds := envelope(t, shown.stdout)["data"].(map[string]any)["datasource"].(map[string]any)
	if ds["credential"] != "new" {
		t.Errorf("credential = %v, want new", ds["credential"])
	}
}

// TestCredentialLockedEnvelope covers a replaced key file: the run must be a
// credential_locked envelope, exit 1, with the store left in place.
func TestCredentialLockedEnvelope(t *testing.T) {
	home := t.TempDir()
	runInput(t, home, "s3cr3t-canary\n", nil, "credential", "add", "--name", "prod-app", "--password-stdin")
	runInput(t, home, "", nil, "datasource", "add", "--name", "app", "--type", "mysql", "--host", "127.0.0.1", "--credential", "prod-app")

	wrong := bytes.Repeat([]byte{0x42}, 32)
	keyPath := filepath.Join(home, "key")
	if err := os.WriteFile(keyPath, wrong, 0o600); err != nil {
		t.Fatalf("write wrong key: %v", err)
	}

	res := runInput(t, home, "", nil, "sql", "execute", "--datasource", "app", "--command", "select 1")
	if res.code != 1 {
		t.Fatalf("exit = %d, want 1\n%s", res.code, res.stdout)
	}
	errObj := envelope(t, res.stdout)["error"].(map[string]any)
	if errObj["code"] != "credential_locked" {
		t.Errorf("code = %v, want credential_locked", errObj["code"])
	}
	msg, _ := errObj["message"].(string)
	if !strings.Contains(msg, "~/.mink/key") || !strings.Contains(msg, "credentials.json") {
		t.Errorf("message = %q, want the backup hint", msg)
	}
	if strings.Contains(msg, "s3cr3t-canary") {
		t.Errorf("message leaks the password: %q", msg)
	}
	if _, err := os.Stat(filepath.Join(home, "credentials.json")); err != nil {
		t.Errorf("credentials file was deleted: %v", err)
	}
}

// TestDefaultCredentialResolvesForDataSource proves the default is used: with a
// default stored the run reaches connect_failed, not missing_credential.
func TestDefaultCredentialResolvesForDataSource(t *testing.T) {
	home := t.TempDir()
	runInput(t, home, "s3cr3t-canary\n", nil, "credential", "add", "--name", "prod-app", "--password-stdin", "--default")
	runInput(t, home, "", nil, "datasource", "add", "--name", "app", "--type", "mysql", "--host", "127.0.0.1", "--port", "1")

	res := runInput(t, home, "", nil, "sql", "execute", "--datasource", "app", "--command", "select 1")
	if res.code != 1 {
		t.Fatalf("exit = %d, want 1\n%s", res.code, res.stdout)
	}
	if got := envelope(t, res.stdout)["error"].(map[string]any)["code"]; got != "connect_failed" {
		t.Errorf("code = %v, want connect_failed (default credential resolved)", got)
	}
}

// TestCredentialRemoveUnreferenced removes a credential with no --force.
func TestCredentialRemoveUnreferenced(t *testing.T) {
	home := t.TempDir()
	runInput(t, home, "s3cr3t-canary\n", nil, "credential", "add", "--name", "loose", "--password-stdin")
	res := runInput(t, home, "", nil, "credential", "remove", "loose")
	if res.code != 0 {
		t.Fatalf("remove exit = %d\n%s", res.code, res.stdout)
	}
	if got := envelope(t, res.stdout)["data"].(map[string]any)["removed"].(map[string]any)["name"]; got != "loose" {
		t.Errorf("removed = %v, want loose", got)
	}
	list := runInput(t, home, "", nil, "credential", "list")
	if got := envelope(t, list.stdout)["data"].(map[string]any)["count"].(float64); got != 0 {
		t.Errorf("count = %v, want 0", got)
	}
}

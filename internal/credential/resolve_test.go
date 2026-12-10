package credential

import (
	"errors"
	"os"
	"strings"
	"testing"
)

// seed builds a store with three credentials and an environment map. The
// default credential exists so a "hit" lower in the order can be detected.
func seed(t *testing.T) (*Store, func(string) (string, bool)) {
	t.Helper()
	store, _ := newStore(t)
	if _, err := store.Add("flag-cred", "flag-user", "flag-password", false); err != nil {
		t.Fatalf("add flag-cred: %v", err)
	}
	if _, err := store.Add("ds-cred", "ds-user", "ds-password", false); err != nil {
		t.Fatalf("add ds-cred: %v", err)
	}
	if _, err := store.Add("default-cred", "default-user", "default-password", true); err != nil {
		t.Fatalf("add default-cred: %v", err)
	}
	env := map[string]string{"APP_DB_PASSWORD": "env-password"}
	lookup := func(name string) (string, bool) {
		value, ok := env[name]
		return value, ok
	}
	return store, lookup
}

// TestResolvePriorityExplicitFlag is priority 1: --credential wins over every
// other source.
func TestResolvePriorityExplicitFlag(t *testing.T) {
	store, lookup := seed(t)
	got, err := store.Resolve(Request{
		CredentialRef:        "flag-cred",
		DataSourceCredential: "ds-cred",
		PasswordEnv:          "APP_DB_PASSWORD",
		DataSource:           "app",
	}, lookup)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got.Password != "flag-password" || got.Source != SourceFlag || got.CredentialName != "flag-cred" {
		t.Errorf("resolved = %+v", got)
	}
}

// TestResolvePriorityDataSourceCredential is priority 2: the data source's own
// credential beats password_env and the default.
func TestResolvePriorityDataSourceCredential(t *testing.T) {
	store, lookup := seed(t)
	got, err := store.Resolve(Request{
		DataSourceCredential: "ds-cred",
		PasswordEnv:          "APP_DB_PASSWORD",
		DataSource:           "app",
	}, lookup)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got.Password != "ds-password" || got.Source != SourceDataSource {
		t.Errorf("resolved = %+v", got)
	}
}

// TestResolvePriorityPasswordEnv is priority 3: the environment variable beats
// the default credential.
func TestResolvePriorityPasswordEnv(t *testing.T) {
	store, lookup := seed(t)
	got, err := store.Resolve(Request{
		PasswordEnv: "APP_DB_PASSWORD",
		DataSource:  "app",
	}, lookup)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got.Password != "env-password" || got.Source != SourcePasswordEnv || got.CredentialName != "" {
		t.Errorf("resolved = %+v", got)
	}
}

// TestResolvePriorityDefault is priority 4: the default credential is the
// fallback when nothing else is configured.
func TestResolvePriorityDefault(t *testing.T) {
	store, lookup := seed(t)
	got, err := store.Resolve(Request{DataSource: "app"}, lookup)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got.Password != "default-password" || got.Source != SourceDefault || got.CredentialName != "default-cred" {
		t.Errorf("resolved = %+v", got)
	}
}

// TestResolvePriorityNothingIsMissing is priority 5: no source at all is a
// typed missing_credential with a next-step command.
func TestResolvePriorityNothingIsMissing(t *testing.T) {
	store, _ := newStore(t)
	_, err := store.Resolve(Request{DataSource: "app"}, func(string) (string, bool) { return "", false })
	var missing *MissingError
	if !errors.As(err, &missing) {
		t.Fatalf("err = %v, want MissingError", err)
	}
	msg := err.Error()
	for _, want := range []string{"no credential specified and no default credential", "credential add", "--credential", "password-env"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q does not mention %q", msg, want)
		}
	}
}

// TestResolveConfiguredEnvStopsTheFallback keeps a dead password_env from
// silently switching identities to the default credential.
func TestResolveConfiguredEnvStopsTheFallback(t *testing.T) {
	store, _ := seed(t)
	lookup := func(string) (string, bool) { return "", false }
	_, err := store.Resolve(Request{PasswordEnv: "APP_DB_PASSWORD", DataSource: "app"}, lookup)
	var missing *MissingError
	if !errors.As(err, &missing) {
		t.Fatalf("err = %v, want MissingError", err)
	}
	if missing.Env != "APP_DB_PASSWORD" || !strings.Contains(err.Error(), "APP_DB_PASSWORD") {
		t.Errorf("error %q does not name the unset variable", err)
	}
}

// TestResolveDanglingDataSourceCredential is a typed missing_credential naming
// both the data source and the credential, with the recreation command.
func TestResolveDanglingDataSourceCredential(t *testing.T) {
	store, lookup := seed(t)
	_, err := store.Resolve(Request{DataSourceCredential: "gone", DataSource: "app"}, lookup)
	var missing *MissingError
	if !errors.As(err, &missing) {
		t.Fatalf("err = %v, want MissingError", err)
	}
	if missing.Ref != "gone" || !strings.Contains(err.Error(), "credential add --name gone") {
		t.Errorf("error = %q", err)
	}
}

// TestResolveUnknownFlagReference is not_found: the user named a credential
// that does not exist.
func TestResolveUnknownFlagReference(t *testing.T) {
	store, lookup := seed(t)
	_, err := store.Resolve(Request{CredentialRef: "ghost", DataSource: "app"}, lookup)
	var notFound *NotFoundError
	if !errors.As(err, &notFound) {
		t.Fatalf("err = %v, want NotFoundError", err)
	}
}

// TestResolveUsernamePrefersDataSource pins the identity rule: a non-empty data
// source username wins, otherwise the credential's username fills in.
func TestResolveUsernamePrefersDataSource(t *testing.T) {
	store, lookup := seed(t)
	got, err := store.Resolve(Request{DataSourceCredential: "ds-cred", Username: "ds-owner"}, lookup)
	if err != nil || got.Username != "ds-owner" {
		t.Errorf("username = %q, %v; want ds-owner", got.Username, err)
	}
	got, err = store.Resolve(Request{DataSourceCredential: "ds-cred"}, lookup)
	if err != nil || got.Username != "ds-user" {
		t.Errorf("username = %q, %v; want ds-user", got.Username, err)
	}
}

// TestResolveLockedCredential reports a key mismatch through Resolve too, never
// an empty password.
func TestResolveLockedCredential(t *testing.T) {
	store, lookup := seed(t)
	t.Setenv(MasterKeyEnv, "")
	if err := os.Remove(store.KeyPath()); err != nil {
		t.Fatalf("remove key: %v", err)
	}
	_, err := store.Resolve(Request{CredentialRef: "flag-cred", DataSource: "app"}, lookup)
	var locked *LockedError
	if !errors.As(err, &locked) {
		t.Fatalf("err = %v, want LockedError", err)
	}
}

package credential

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newStore returns an empty store in a private directory with no ambient
// MINK_MASTER_KEY, so the key file path is the one under test.
func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	t.Setenv(MasterKeyEnv, "")
	dir := filepath.Join(t.TempDir(), ".mink")
	store, err := Load(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	return store, dir
}

// TestAddEncryptsAndWritesPrivateFile pins the storage contract: 0600 file,
// 0700 directory, two-space JSON, no plaintext and a 32-byte key file.
func TestAddEncryptsAndWritesPrivateFile(t *testing.T) {
	store, dir := newStore(t)
	const canary = "s3cr3t-canary"
	entry, err := store.Add("prod-app", "app", canary, true)
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if !strings.HasPrefix(entry.ID, "cr_") || len(entry.ID) != 15 {
		t.Errorf("id = %q, want cr_ plus 12 hex characters", entry.ID)
	}
	if entry.Secret.KeyID != KeyID || entry.Secret.Nonce == "" || entry.Secret.Ciphertext == "" {
		t.Errorf("secret = %+v", entry.Secret)
	}

	raw, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	text := string(raw)
	if strings.Contains(text, canary) {
		t.Fatalf("credentials file carries the plaintext password:\n%s", text)
	}
	if strings.Contains(text, "password\"") {
		t.Errorf("credentials file has a plaintext password field:\n%s", text)
	}
	if !strings.Contains(text, "\n  \"version\": 1") || !strings.HasSuffix(text, "\n") {
		t.Errorf("file is not two-space indented JSON with a trailing newline:\n%s", text)
	}
	var decoded file
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.Version != Version || len(decoded.Credentials) != 1 || decoded.Credentials[0].Secret.Ciphertext == "" {
		t.Errorf("decoded = %+v", decoded)
	}

	info, err := os.Stat(store.Path())
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("credentials mode = %v, want 0600", got)
	}
	keyInfo, err := os.Stat(store.KeyPath())
	if err != nil {
		t.Fatalf("stat key: %v", err)
	}
	if got := keyInfo.Mode().Perm(); got != 0o600 {
		t.Errorf("key mode = %v, want 0600", got)
	}
	keyRaw, err := os.ReadFile(store.KeyPath())
	if err != nil {
		t.Fatalf("read key: %v", err)
	}
	if len(keyRaw) != KeySize {
		t.Errorf("key is %d bytes, want %d", len(keyRaw), KeySize)
	}
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if got := dirInfo.Mode().Perm(); got != 0o700 {
		t.Errorf("directory mode = %v, want 0700", got)
	}

	password, err := store.Decrypt(entry)
	if err != nil || password != canary {
		t.Errorf("decrypt = %q, %v; want %q", password, err, canary)
	}
}

// TestEncryptDecryptRoundTrip keeps usernames and passwords intact, including
// characters a shell would mangle.
func TestEncryptDecryptRoundTrip(t *testing.T) {
	store, _ := newStore(t)
	cases := []string{"plain", "with space and $dollar", "üñïcødé", strings.Repeat("x", 4096)}
	for _, password := range cases {
		entry, err := store.Add(passwordName(password), "user", password, false)
		if err != nil {
			t.Fatalf("add %q: %v", password, err)
		}
		got, err := store.Decrypt(entry)
		if err != nil || got != password {
			t.Errorf("decrypt(%q) = %q, %v", password, got, err)
		}
	}
}

// passwordName turns a password into a unique credential name for the round
// trip table.
func passwordName(password string) string {
	return "c" + strings.ReplaceAll(base64.RawURLEncoding.EncodeToString([]byte(password)), "_", "")
}

// TestDecryptWrongOrMissingKeyIsLocked proves a key mismatch is a typed error,
// never a panic and never an empty password, and that the record survives.
func TestDecryptWrongOrMissingKeyIsLocked(t *testing.T) {
	store, _ := newStore(t)
	entry, err := store.Add("prod-app", "app", "s3cr3t-canary", false)
	if err != nil {
		t.Fatalf("add: %v", err)
	}

	wrong := bytes.Repeat([]byte{0x42}, KeySize)
	if err := os.WriteFile(store.KeyPath(), wrong, 0o600); err != nil {
		t.Fatalf("write wrong key: %v", err)
	}
	_, err = store.Decrypt(entry)
	var locked *LockedError
	if !errors.As(err, &locked) {
		t.Fatalf("err = %v, want LockedError", err)
	}
	if !strings.Contains(err.Error(), "~/.mink/key") || !strings.Contains(err.Error(), "credentials.json") {
		t.Errorf("message %q does not carry the backup hint", err)
	}

	// A wrong environment key takes the same path.
	t.Setenv(MasterKeyEnv, base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x24}, KeySize)))
	if _, err := store.Decrypt(entry); !errors.As(err, &locked) {
		t.Fatalf("env key err = %v, want LockedError", err)
	}
	t.Setenv(MasterKeyEnv, "")

	if err := os.Remove(store.KeyPath()); err != nil {
		t.Fatalf("remove key: %v", err)
	}
	if _, err := store.Decrypt(entry); !errors.As(err, &locked) {
		t.Fatalf("missing key err = %v, want LockedError", err)
	}

	// The store file is untouched and still lists the credential.
	reloaded, err := Load(store.Path())
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if _, ok := reloaded.Find("prod-app"); !ok {
		t.Error("credential disappeared after a locked decrypt")
	}
}

// TestTamperedCiphertextFails flips one ciphertext byte: GCM must reject it.
func TestTamperedCiphertextFails(t *testing.T) {
	store, _ := newStore(t)
	if _, err := store.Add("prod-app", "app", "s3cr3t-canary", false); err != nil {
		t.Fatalf("add: %v", err)
	}
	raw, err := base64.StdEncoding.DecodeString(store.items[0].Secret.Ciphertext)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	raw[0] ^= 0x01
	store.items[0].Secret.Ciphertext = base64.StdEncoding.EncodeToString(raw)

	_, err = store.Decrypt(store.items[0])
	var locked *LockedError
	if !errors.As(err, &locked) {
		t.Fatalf("err = %v, want LockedError for a modified ciphertext", err)
	}
	if strings.Contains(err.Error(), "s3cr3t-canary") {
		t.Errorf("error message leaks the password: %q", err)
	}
}

// TestAADMismatchFails moves one credential's secret into another record: the
// id-bound AAD must reject it instead of decrypting into the wrong identity.
func TestAADMismatchFails(t *testing.T) {
	store, _ := newStore(t)
	if _, err := store.Add("alpha", "app", "alpha-password", false); err != nil {
		t.Fatalf("add alpha: %v", err)
	}
	if _, err := store.Add("beta", "app", "beta-password", false); err != nil {
		t.Fatalf("add beta: %v", err)
	}
	alpha := store.items[0]
	store.items[1].Secret = alpha.Secret

	_, err := store.Decrypt(store.items[1])
	var locked *LockedError
	if !errors.As(err, &locked) {
		t.Fatalf("err = %v, want LockedError after moving a secret to another record", err)
	}
	if got, err := store.Decrypt(alpha); err != nil || got != "alpha-password" {
		t.Errorf("original still decrypts: %q, %v", got, err)
	}
}

// TestDefaultIsMutuallyExclusive keeps at most one default across add and
// set-default.
func TestDefaultIsMutuallyExclusive(t *testing.T) {
	store, _ := newStore(t)
	if _, err := store.Add("one", "", "pw-one", true); err != nil {
		t.Fatalf("add one: %v", err)
	}
	if _, err := store.Add("two", "", "pw-two", true); err != nil {
		t.Fatalf("add two: %v", err)
	}
	defaults := 0
	for _, item := range store.List() {
		if item.Default {
			defaults++
			if item.Name != "two" {
				t.Errorf("default = %q, want two", item.Name)
			}
		}
	}
	if defaults != 1 {
		t.Errorf("defaults = %d, want 1", defaults)
	}

	if _, err := store.SetDefault("one"); err != nil {
		t.Fatalf("set-default: %v", err)
	}
	defaults = 0
	for _, item := range store.List() {
		if item.Default {
			defaults++
			if item.Name != "one" {
				t.Errorf("default = %q, want one", item.Name)
			}
		}
	}
	if defaults != 1 {
		t.Errorf("defaults after set-default = %d, want 1", defaults)
	}
	entry, ok := store.Default()
	if !ok || entry.Name != "one" {
		t.Errorf("Default() = %+v, %v", entry, ok)
	}
}

// TestRenameKeepsSecret covers the rename path: identical ciphertext, new name.
func TestRenameKeepsSecret(t *testing.T) {
	store, _ := newStore(t)
	entry, err := store.Add("old", "app", "s3cr3t-canary", false)
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	renamed, err := store.Rename("old", "new")
	if err != nil {
		t.Fatalf("rename: %v", err)
	}
	if renamed.ID != entry.ID || renamed.Secret != entry.Secret {
		t.Errorf("rename changed identity: %+v vs %+v", renamed, entry)
	}
	if _, ok := store.Find("old"); ok {
		t.Error("old name still resolves")
	}
	reloaded, err := Load(store.Path())
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	got, ok := reloaded.Find("new")
	if !ok {
		t.Fatal("renamed credential not found")
	}
	password, err := reloaded.Decrypt(got)
	if err != nil || password != "s3cr3t-canary" {
		t.Errorf("decrypt after rename = %q, %v", password, err)
	}
	if _, err := reloaded.Rename("new", "new"); err != nil {
		t.Errorf("rename to the same name: %v", err)
	}
}

// TestUsernameOnlyCredentialHasNoSecret keeps identity-only records possible.
func TestUsernameOnlyCredentialHasNoSecret(t *testing.T) {
	store, _ := newStore(t)
	entry, err := store.Add("ci-app", "app", "", false)
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if !entry.Secret.Empty() {
		t.Errorf("secret = %+v, want empty", entry.Secret)
	}
	password, err := store.Decrypt(entry)
	if err != nil || password != "" {
		t.Errorf("decrypt = %q, %v; want empty and no error", password, err)
	}
	if _, err := os.Stat(store.KeyPath()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("key file exists without any secret: %v", err)
	}
}

// TestKeyCreatedOnFirstPassword makes key generation a consequence of writing a
// secret, not of writing metadata.
func TestKeyCreatedOnFirstPassword(t *testing.T) {
	store, _ := newStore(t)
	if _, err := store.Add("identity", "app", "", false); err != nil {
		t.Fatalf("add identity: %v", err)
	}
	if _, err := os.Stat(store.KeyPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("key file created without a password: %v", err)
	}
	if _, err := store.Add("secret", "app", "s3cr3t-canary", false); err != nil {
		t.Fatalf("add secret: %v", err)
	}
	if _, err := os.Stat(store.KeyPath()); err != nil {
		t.Fatalf("key file missing after the first password: %v", err)
	}
}

// TestKeyEndingInNewlineByteIsNotTrimmed guards the raw-byte key: a random key
// may legitimately end in 0x0a, and trimming it would lock the store.
func TestKeyEndingInNewlineByteIsNotTrimmed(t *testing.T) {
	store, _ := newStore(t)
	key := bytes.Repeat([]byte{0x07}, KeySize-1)
	key = append(key, '\n')
	if err := os.MkdirAll(filepath.Dir(store.KeyPath()), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(store.KeyPath(), key, 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}
	entry, err := store.Add("newline-key", "app", "s3cr3t-canary", false)
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	password, err := store.Decrypt(entry)
	if err != nil || password != "s3cr3t-canary" {
		t.Errorf("decrypt = %q, %v", password, err)
	}
}

// TestEnvMasterKeyWins proves MINK_MASTER_KEY takes precedence over the file.
func TestEnvMasterKeyWins(t *testing.T) {
	store, _ := newStore(t)
	envKey := bytes.Repeat([]byte{0x11}, KeySize)
	t.Setenv(MasterKeyEnv, base64.StdEncoding.EncodeToString(envKey))
	entry, err := store.Add("prod-app", "app", "s3cr3t-canary", false)
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if _, err := os.Stat(store.KeyPath()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("key file was written although MINK_MASTER_KEY was set: %v", err)
	}

	// Without the env key nothing can decrypt the record.
	t.Setenv(MasterKeyEnv, "")
	_, err = store.Decrypt(entry)
	var locked *LockedError
	if !errors.As(err, &locked) {
		t.Fatalf("err = %v, want LockedError", err)
	}

	// A malformed env key is a typed error, not a panic.
	t.Setenv(MasterKeyEnv, "not-base64")
	if _, err := store.Decrypt(entry); !errors.As(err, &locked) {
		t.Fatalf("err = %v, want LockedError for a bad env key", err)
	}
}

// TestAddRejectsBadCredentials covers the validation paths.
func TestAddRejectsBadCredentials(t *testing.T) {
	store, _ := newStore(t)
	if _, err := store.Add("  ", "", "pw", false); err == nil {
		t.Error("empty name accepted")
	} else {
		var invalid *InvalidError
		if !errors.As(err, &invalid) {
			t.Errorf("err = %v, want InvalidError", err)
		}
	}
	if _, err := store.Add("empty", "", "", false); err == nil {
		t.Error("credential with neither username nor password accepted")
	}
	if _, err := store.Add("dup", "", "pw", false); err != nil {
		t.Fatalf("add: %v", err)
	}
	_, err := store.Add("dup", "", "pw", false)
	var exists *ExistsError
	if !errors.As(err, &exists) {
		t.Errorf("err = %v, want ExistsError", err)
	}
}

// TestRemoveWritesFile deletes the record and persists the change.
func TestRemoveWritesFile(t *testing.T) {
	store, _ := newStore(t)
	if _, err := store.Add("gone", "", "pw", false); err != nil {
		t.Fatalf("add: %v", err)
	}
	if _, err := store.Remove("gone"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	reloaded, err := Load(store.Path())
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if len(reloaded.List()) != 0 {
		t.Errorf("items = %v, want empty", reloaded.List())
	}
	_, err = reloaded.Remove("gone")
	var missing *NotFoundError
	if !errors.As(err, &missing) {
		t.Errorf("err = %v, want NotFoundError", err)
	}
}

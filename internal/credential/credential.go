// Package credential stores named passwords in ~/.mink/credentials.json.
//
// A credential is an identity (a unique name and an optional username) plus at
// most one AES-256-GCM secret. Secrets are encrypted with a 32-byte master key
// that lives in ~/.mink/key or is supplied as base64 in MINK_MASTER_KEY. The
// AAD includes the credential id and key id, so a ciphertext moved to another
// record fails authentication instead of decrypting into that record.
//
// Nothing here logs or formats a password: error messages name the credential,
// never the secret. An unreadable key is a typed LockedError, never an empty
// password.
package credential

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// FileName is the store file name inside the mink home directory.
const FileName = "credentials.json"

// KeyFileName is the master key file name inside the mink home directory.
const KeyFileName = "key"

// Version is the on-disk credentials schema version.
const Version = 1

// KeySize is the master key length in bytes: 32 bytes for AES-256.
const KeySize = 32

// KeyID labels the current master key. It is stored with every secret and part
// of the AAD so a future build can tell which key encrypted a record before
// asking for a replacement key.
const KeyID = "k1"

// MasterKeyEnv names the environment variable that may carry the master key as
// base64. It takes precedence over the key file and is the CI/headless path.
const MasterKeyEnv = "MINK_MASTER_KEY"

// File permissions, pinned because the directory describes secrets.
const (
	dirMode  os.FileMode = 0o700
	fileMode os.FileMode = 0o600
)

// Secret is the encrypted password of one credential.
//
// The type carries no plaintext field on purpose; there is nowhere for a
// password to accidentally land.
type Secret struct {
	KeyID      string `json:"key_id"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

// Empty reports whether the credential stores no secret at all (the
// username-only case).
func (s Secret) Empty() bool { return s.Nonce == "" && s.Ciphertext == "" }

// Entry is one credential.
//
// Secret is tagged json:"-" so marshaling an Entry by accident can never leak
// ciphertext into an envelope; the file shape below is the only thing that
// writes it.
type Entry struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Username  string    `json:"username,omitempty"`
	Secret    Secret    `json:"-"`
	Default   bool      `json:"default"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// diskEntry is the on-disk shape of one credential, including the secret.
type diskEntry struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Username  string    `json:"username,omitempty"`
	Secret    Secret    `json:"secret"`
	Default   bool      `json:"default"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// file is the on-disk shape of credentials.json.
type file struct {
	Version     int         `json:"version"`
	Credentials []diskEntry `json:"credentials"`
}

// Store is a loaded credentials.json file.
type Store struct {
	path    string
	keyPath string
	items   []Entry
}

// InvalidError reports a credential that cannot be stored as given.
type InvalidError struct{ Msg string }

// Error implements error.
func (e *InvalidError) Error() string { return "credential: " + e.Msg }

// ExistsError reports a duplicate credential name.
type ExistsError struct{ Name string }

// Error implements error.
func (e *ExistsError) Error() string { return fmt.Sprintf("credential %q already exists", e.Name) }

// NotFoundError reports a reference that matches no credential.
type NotFoundError struct{ Ref string }

// Error implements error.
func (e *NotFoundError) Error() string { return fmt.Sprintf("credential %q not found", e.Ref) }

// InUseError reports a credential that data sources still point at.
type InUseError struct {
	Name        string
	DataSources []string
}

// Error implements error, listing every referring data source so the caller
// can decide between re-pointing them and --force.
func (e *InUseError) Error() string {
	return fmt.Sprintf("credential %q is still referenced by data source(s) %s; re-point them or pass --force to remove it anyway",
		e.Name, strings.Join(e.DataSources, ", "))
}

// LockedError reports a secret that cannot be decrypted: the master key is
// missing or wrong, or the ciphertext was modified. It is never treated as an
// empty password and never deletes the stored records.
type LockedError struct{ Reason string }

// Error implements error. The backup hint is part of the message because a
// lost key is unrecoverable and users find out here.
func (e *LockedError) Error() string {
	return "credentials are locked: " + e.Reason +
		"; back up ~/.mink/key together with ~/.mink/credentials.json, without the key the saved passwords cannot be decrypted"
}

// MissingError reports that no password could be resolved for a data source.
//
// Env is set when the data source configures an environment variable that is
// unset; Ref is set when it points at a credential that no longer exists; both
// empty means nothing was configured at all.
type MissingError struct {
	DataSource string
	Env        string
	Ref        string
}

// Error implements error. Each branch names the next step the caller can run.
func (e *MissingError) Error() string {
	if e.Env != "" {
		return fmt.Sprintf("datasource %q: environment variable %s is not set", e.DataSource, e.Env)
	}
	if e.Ref != "" {
		return fmt.Sprintf("datasource %q references credential %q, which does not exist: recreate it with \"mink credential add --name %s\", or update the data source with --credential",
			e.DataSource, e.Ref, e.Ref)
	}
	return fmt.Sprintf("datasource %q: no credential specified and no default credential: create one with \"mink credential add --name <name> --password-stdin --default\", or point the data source at one with --credential <name> (or set --password-env <ENV>)",
		e.DataSource)
}

// StoreError reports a credentials.json read or write failure.
type StoreError struct{ Err error }

// Error implements error.
func (e *StoreError) Error() string { return "credential: " + e.Err.Error() }

// Unwrap exposes the underlying I/O error.
func (e *StoreError) Unwrap() error { return e.Err }

// DefaultDir is ~/.mink.
func DefaultDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("credential: locate home directory: %w", err)
	}
	return filepath.Join(home, ".mink"), nil
}

// DefaultPath is ~/.mink/credentials.json.
func DefaultPath() (string, error) {
	dir, err := DefaultDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, FileName), nil
}

// Load reads a store from path. A missing file is an empty store, not an error.
// The master key lives next to the credentials file.
func Load(path string) (*Store, error) {
	s := &Store{
		path:    path,
		keyPath: filepath.Join(filepath.Dir(path), KeyFileName),
		items:   make([]Entry, 0),
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, &StoreError{Err: fmt.Errorf("read %s: %w", path, err)}
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return s, nil
	}
	var f file
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, &StoreError{Err: fmt.Errorf("parse %s: %w", path, err)}
	}
	for _, item := range f.Credentials {
		s.items = append(s.items, Entry{
			ID:        item.ID,
			Name:      item.Name,
			Username:  item.Username,
			Secret:    item.Secret,
			Default:   item.Default,
			CreatedAt: item.CreatedAt,
			UpdatedAt: item.UpdatedAt,
		})
	}
	return s, nil
}

// Path is the file backing the store.
func (s *Store) Path() string { return s.path }

// KeyPath is the master key file this store reads.
func (s *Store) KeyPath() string { return s.keyPath }

// List returns the stored credentials sorted by name.
func (s *Store) List() []Entry {
	out := make([]Entry, len(s.items))
	copy(out, s.items)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Find resolves a reference by exact id, then by exact name.
func (s *Store) Find(ref string) (Entry, bool) {
	ref = strings.TrimSpace(ref)
	for _, item := range s.items {
		if item.ID == ref {
			return item, true
		}
	}
	for _, item := range s.items {
		if item.Name == ref {
			return item, true
		}
	}
	return Entry{}, false
}

// Default returns the credential flagged as default, if any.
func (s *Store) Default() (Entry, bool) {
	for _, item := range s.items {
		if item.Default {
			return item, true
		}
	}
	return Entry{}, false
}

// Add stores a new credential and writes the file.
//
// An empty password stores an identity-only credential (the CI case where the
// password still comes from password_env); a non-empty password is encrypted
// with the master key, generating ~/.mink/key on first use. makeDefault clears
// the flag on every other record, so the store never carries two defaults.
func (s *Store) Add(name, username, password string, makeDefault bool) (Entry, error) {
	name = strings.TrimSpace(name)
	username = strings.TrimSpace(username)
	if name == "" {
		return Entry{}, &InvalidError{Msg: "name must not be empty"}
	}
	if password == "" && username == "" {
		return Entry{}, &InvalidError{Msg: "at least a username or a password is required"}
	}
	if _, ok := s.Find(name); ok {
		return Entry{}, &ExistsError{Name: name}
	}
	id, err := NewID()
	if err != nil {
		return Entry{}, err
	}
	now := time.Now().UTC()
	entry := Entry{ID: id, Name: name, Username: username, Default: makeDefault, CreatedAt: now, UpdatedAt: now}
	if password != "" {
		secret, err := s.encrypt(id, password)
		if err != nil {
			return Entry{}, err
		}
		entry.Secret = secret
	}
	if makeDefault {
		s.clearDefault()
	}
	s.items = append(s.items, entry)
	if err := s.Save(); err != nil {
		s.items = s.items[:len(s.items)-1]
		return Entry{}, err
	}
	return entry, nil
}

// SetDefault marks one credential as the fallback and clears every other flag.
func (s *Store) SetDefault(ref string) (Entry, error) {
	entry, ok := s.Find(ref)
	if !ok {
		return Entry{}, &NotFoundError{Ref: ref}
	}
	previous := append([]Entry(nil), s.items...)
	s.clearDefault()
	for i := range s.items {
		if s.items[i].ID == entry.ID {
			s.items[i].Default = true
			s.items[i].UpdatedAt = time.Now().UTC()
			entry = s.items[i]
		}
	}
	if err := s.Save(); err != nil {
		s.items = previous
		return Entry{}, err
	}
	return entry, nil
}

// Rename changes a credential's name. The secret is untouched: the AAD binds
// the id and key id, not the name.
func (s *Store) Rename(ref, newName string) (Entry, error) {
	newName = strings.TrimSpace(newName)
	if newName == "" {
		return Entry{}, &InvalidError{Msg: "name must not be empty"}
	}
	entry, ok := s.Find(ref)
	if !ok {
		return Entry{}, &NotFoundError{Ref: ref}
	}
	if other, ok := s.Find(newName); ok && other.ID != entry.ID {
		return Entry{}, &ExistsError{Name: newName}
	}
	previous := append([]Entry(nil), s.items...)
	for i := range s.items {
		if s.items[i].ID == entry.ID {
			s.items[i].Name = newName
			s.items[i].UpdatedAt = time.Now().UTC()
			entry = s.items[i]
		}
	}
	if err := s.Save(); err != nil {
		s.items = previous
		return Entry{}, err
	}
	return entry, nil
}

// Remove deletes a credential and writes the file. Reference checks belong to
// the caller, which owns the data source store.
func (s *Store) Remove(ref string) (Entry, error) {
	entry, ok := s.Find(ref)
	if !ok {
		return Entry{}, &NotFoundError{Ref: ref}
	}
	kept := make([]Entry, 0, len(s.items))
	for _, item := range s.items {
		if item.ID != entry.ID {
			kept = append(kept, item)
		}
	}
	previous := s.items
	s.items = kept
	if err := s.Save(); err != nil {
		s.items = previous
		return Entry{}, err
	}
	return entry, nil
}

// clearDefault unsets the default flag on every record; callers save.
func (s *Store) clearDefault() {
	for i := range s.items {
		s.items[i].Default = false
	}
}

// Decrypt returns the stored password for entry.
//
// A missing or wrong key, a modified ciphertext and a mismatched AAD all fail
// the same way: a LockedError, never an empty password and never a panic.
func (s *Store) Decrypt(entry Entry) (string, error) {
	if entry.Secret.Empty() {
		return "", nil
	}
	if entry.Secret.KeyID != KeyID {
		return "", &LockedError{Reason: fmt.Sprintf("credential %q uses key id %q, this build only knows %q", entry.Name, entry.Secret.KeyID, KeyID)}
	}
	key, err := s.masterKey()
	if err != nil {
		return "", err
	}
	nonce, err := base64.StdEncoding.DecodeString(entry.Secret.Nonce)
	if err != nil {
		return "", &LockedError{Reason: fmt.Sprintf("credential %q has an invalid nonce", entry.Name)}
	}
	ciphertext, err := base64.StdEncoding.DecodeString(entry.Secret.Ciphertext)
	if err != nil {
		return "", &LockedError{Reason: fmt.Sprintf("credential %q has an invalid ciphertext", entry.Name)}
	}
	gcm, err := newGCM(key)
	if err != nil {
		return "", &LockedError{Reason: err.Error()}
	}
	plain, err := gcm.Open(nil, nonce, ciphertext, aad(entry.ID, entry.Secret.KeyID))
	if err != nil {
		return "", &LockedError{Reason: fmt.Sprintf("credential %q failed authentication: the master key is wrong or credentials.json was modified", entry.Name)}
	}
	return string(plain), nil
}

// encrypt seals password for the credential id. It generates the master key on
// first use, so writing a credential is the moment ~/.mink/key is created.
func (s *Store) encrypt(id, password string) (Secret, error) {
	key, err := s.ensureKey()
	if err != nil {
		return Secret{}, err
	}
	gcm, err := newGCM(key)
	if err != nil {
		return Secret{}, &LockedError{Reason: err.Error()}
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return Secret{}, &LockedError{Reason: "generate nonce: " + err.Error()}
	}
	sealed := gcm.Seal(nil, nonce, []byte(password), aad(id, KeyID))
	return Secret{
		KeyID:      KeyID,
		Nonce:      base64.StdEncoding.EncodeToString(nonce),
		Ciphertext: base64.StdEncoding.EncodeToString(sealed),
	}, nil
}

// newGCM builds the one cipher this build uses: AES-256-GCM.
func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("master key is %d bytes, want %d", len(key), KeySize)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// aad binds a ciphertext to one credential and one key id, so swapping records
// (or fields) fails authentication.
func aad(id, keyID string) []byte {
	return []byte(id + "\x00" + keyID)
}

// masterKey resolves the key: MINK_MASTER_KEY first, then ~/.mink/key.
func (s *Store) masterKey() ([]byte, error) {
	if raw, ok := os.LookupEnv(MasterKeyEnv); ok && strings.TrimSpace(raw) != "" {
		key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(raw))
		if err != nil || len(key) != KeySize {
			return nil, &LockedError{Reason: fmt.Sprintf("MINK_MASTER_KEY must be base64 of %d bytes", KeySize)}
		}
		return key, nil
	}
	raw, err := os.ReadFile(s.keyPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, &LockedError{Reason: fmt.Sprintf("master key file %s is missing", s.keyPath)}
	}
	if err != nil {
		return nil, &LockedError{Reason: fmt.Sprintf("read master key file %s: %v", s.keyPath, err)}
	}
	// The key is raw bytes and may itself end in 0x0a, so only a line
	// terminator past the 32nd byte is treated as noise (a hand-written file).
	key := raw
	if len(key) == KeySize+1 && key[KeySize] == '\n' {
		key = key[:KeySize]
	}
	if len(key) == KeySize+2 && key[KeySize] == '\r' && key[KeySize+1] == '\n' {
		key = key[:KeySize]
	}
	if len(key) != KeySize {
		return nil, &LockedError{Reason: fmt.Sprintf("master key file %s holds %d bytes, want %d", s.keyPath, len(key), KeySize)}
	}
	return key, nil
}

// ensureKey returns the master key, generating ~/.mink/key when neither the
// environment nor the file provides one.
func (s *Store) ensureKey() ([]byte, error) {
	if raw, ok := os.LookupEnv(MasterKeyEnv); ok && strings.TrimSpace(raw) != "" {
		return s.masterKey()
	}
	if _, err := os.Stat(s.keyPath); err == nil {
		return s.masterKey()
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, &LockedError{Reason: fmt.Sprintf("stat master key file %s: %v", s.keyPath, err)}
	}
	key := make([]byte, KeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, &LockedError{Reason: "generate master key: " + err.Error()}
	}
	if err := writeAtomic(s.keyPath, key); err != nil {
		return nil, err
	}
	return key, nil
}

// Save writes the store atomically: temp file, chmod 0600, rename.
func (s *Store) Save() error {
	dir := filepath.Dir(s.path)
	payload := file{Version: Version, Credentials: make([]diskEntry, 0, len(s.items))}
	for _, item := range s.items {
		payload.Credentials = append(payload.Credentials, diskEntry{
			ID:        item.ID,
			Name:      item.Name,
			Username:  item.Username,
			Secret:    item.Secret,
			Default:   item.Default,
			CreatedAt: item.CreatedAt,
			UpdatedAt: item.UpdatedAt,
		})
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return &StoreError{Err: fmt.Errorf("encode: %w", err)}
	}
	raw = append(raw, '\n')
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return &StoreError{Err: fmt.Errorf("create %s: %w", dir, err)}
	}
	tmp, err := os.CreateTemp(dir, FileName+".*")
	if err != nil {
		return &StoreError{Err: fmt.Errorf("create temp file: %w", err)}
	}
	tmpName := tmp.Name()
	cleanup := func() { os.Remove(tmpName) }
	if err := tmp.Chmod(fileMode); err != nil {
		tmp.Close()
		cleanup()
		return &StoreError{Err: fmt.Errorf("chmod temp file: %w", err)}
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		cleanup()
		return &StoreError{Err: fmt.Errorf("write temp file: %w", err)}
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return &StoreError{Err: fmt.Errorf("close temp file: %w", err)}
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		cleanup()
		return &StoreError{Err: fmt.Errorf("replace %s: %w", s.path, err)}
	}
	// Rename keeps the temp file's mode, but an existing file may have been
	// looser; pin it again so a pre-existing 0644 file becomes 0600.
	if err := os.Chmod(s.path, fileMode); err != nil {
		return &StoreError{Err: fmt.Errorf("chmod %s: %w", s.path, err)}
	}
	return nil
}

// writeAtomic writes raw to path with mode 0600 via a temp file and rename.
func writeAtomic(path string, raw []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return &StoreError{Err: fmt.Errorf("create %s: %w", dir, err)}
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*")
	if err != nil {
		return &StoreError{Err: fmt.Errorf("create temp key file: %w", err)}
	}
	tmpName := tmp.Name()
	cleanup := func() { os.Remove(tmpName) }
	if err := tmp.Chmod(fileMode); err != nil {
		tmp.Close()
		cleanup()
		return &StoreError{Err: fmt.Errorf("chmod temp key file: %w", err)}
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		cleanup()
		return &StoreError{Err: fmt.Errorf("write %s: %w", path, err)}
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return &StoreError{Err: fmt.Errorf("close %s: %w", path, err)}
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return &StoreError{Err: fmt.Errorf("replace %s: %w", path, err)}
	}
	if err := os.Chmod(path, fileMode); err != nil {
		return &StoreError{Err: fmt.Errorf("chmod %s: %w", path, err)}
	}
	return nil
}

// NewID returns a short random id, "cr_" plus 12 hex characters.
func NewID() (string, error) {
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		return "", &StoreError{Err: fmt.Errorf("generate id: %w", err)}
	}
	return "cr_" + hex.EncodeToString(buf), nil
}

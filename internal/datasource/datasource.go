// Package datasource stores data source definitions in ~/.mink/datasources.json.
//
// A record keeps connection coordinates, never a password: PasswordEnv names
// the environment variable the CLI reads at connect time, and Credential names
// a record in the separate credential store. The file is private (0600), but a
// stored password would still be a secret copied into a backup, so the model
// has no field for one.
package datasource

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/eomecon/mink"
)

// FileName is the store file name inside the mink home directory.
const FileName = "datasources.json"

// File permissions, pinned because the file describes local paths and hosts.
const (
	dirMode  os.FileMode = 0o700
	fileMode os.FileMode = 0o600
)

// Version is the on-disk schema version. Version 2 added the connection fields,
// version 3 added the credential reference, version 4 added the SSH tunnel
// block. Older records still load unchanged: version 1 has id/name/type/path
// only, version 2 resolves its password through password_env exactly as before,
// and version 3 keeps its credential reference.
const Version = 4

// Kind separates file-backed data sources from ones reached over a network.
type Kind string

const (
	// KindFile is a data source backed by a local file.
	KindFile Kind = "file"
	// KindNetwork is a data source reached over the network.
	KindNetwork Kind = "network"
)

// Type is one data source type mink accepts.
//
// Driver names the registered mink driver, so protocol aliases share one
// driver. DefaultPort exists only for network types: default ports are data
// source metadata, not driver knowledge. TLSModes restricts the generic TLS
// modes when a driver cannot express one of them; an empty list means every
// mink.TLSModes entry is accepted. AllowAnonymous marks a type whose server may
// accept unauthenticated connections (Redis): with no credential configured,
// resolution yields an empty password instead of missing_credential.
type Type struct {
	Name           string
	Driver         string
	Kind           Kind
	DefaultPort    int
	TLSModes       []string
	AllowAnonymous bool
}

// types is the accepted type catalogue, sorted by name.
var types = []Type{
	{Name: "clickhouse", Driver: "clickhouse", Kind: KindNetwork, DefaultPort: 9000,
		TLSModes: []string{mink.TLSDisable, mink.TLSSkipVerify, mink.TLSVerifyFull}},
	{Name: "cockroach", Driver: "postgres", Kind: KindNetwork, DefaultPort: 5432},
	{Name: "cockroachdb", Driver: "postgres", Kind: KindNetwork, DefaultPort: 5432},
	{Name: "crdb", Driver: "postgres", Kind: KindNetwork, DefaultPort: 5432},
	{Name: "databend", Driver: "mysql", Kind: KindNetwork, DefaultPort: 3307},
	{Name: "doris", Driver: "mysql", Kind: KindNetwork, DefaultPort: 9030},
	{Name: "gaussdb", Driver: "postgres", Kind: KindNetwork, DefaultPort: 8000},
	{Name: "greatsql", Driver: "mysql", Kind: KindNetwork, DefaultPort: 3306},
	{Name: "greenplum", Driver: "postgres", Kind: KindNetwork, DefaultPort: 5432},
	{Name: "hologres", Driver: "postgres", Kind: KindNetwork, DefaultPort: 80},
	{Name: "mariadb", Driver: "mysql", Kind: KindNetwork, DefaultPort: 3306},
	{Name: "mssql", Driver: "mssql", Kind: KindNetwork, DefaultPort: 1433},
	{Name: "mysql", Driver: "mysql", Kind: KindNetwork, DefaultPort: 3306},
	{Name: "oceanbase", Driver: "mysql", Kind: KindNetwork, DefaultPort: 2881},
	{Name: "pgsql", Driver: "postgres", Kind: KindNetwork, DefaultPort: 5432},
	{Name: "pgvector", Driver: "postgres", Kind: KindNetwork, DefaultPort: 5432},
	{Name: "polardb", Driver: "mysql", Kind: KindNetwork, DefaultPort: 3306},
	{Name: "polardb-pg", Driver: "postgres", Kind: KindNetwork, DefaultPort: 5432},
	{Name: "postgres", Driver: "postgres", Kind: KindNetwork, DefaultPort: 5432},
	{Name: "postgresql", Driver: "postgres", Kind: KindNetwork, DefaultPort: 5432},
	{Name: "questdb", Driver: "postgres", Kind: KindNetwork, DefaultPort: 8812},
	{Name: "redis", Driver: "redis", Kind: KindNetwork, DefaultPort: 6379,
		TLSModes:       []string{mink.TLSDisable, mink.TLSSkipVerify, mink.TLSVerifyFull},
		AllowAnonymous: true},
	{Name: "redshift", Driver: "postgres", Kind: KindNetwork, DefaultPort: 5439},
	{Name: "singlestore", Driver: "mysql", Kind: KindNetwork, DefaultPort: 3306},
	{Name: "sqlite", Driver: "sqlite", Kind: KindFile},
	{Name: "sqlite3", Driver: "sqlite3", Kind: KindFile},
	{Name: "sqlserver", Driver: "mssql", Kind: KindNetwork, DefaultPort: 1433},
	{Name: "starrocks", Driver: "mysql", Kind: KindNetwork, DefaultPort: 9030},
	{Name: "surrealdb", Driver: "surrealdb", Kind: KindNetwork, DefaultPort: 8000,
		TLSModes: []string{mink.TLSDisable, mink.TLSSkipVerify, mink.TLSVerifyFull}},
	{Name: "tidb", Driver: "mysql", Kind: KindNetwork, DefaultPort: 4000},
	{Name: "timescaledb", Driver: "postgres", Kind: KindNetwork, DefaultPort: 5432},
	{Name: "trino", Driver: "trino", Kind: KindNetwork, DefaultPort: 8080,
		TLSModes: []string{mink.TLSDisable, mink.TLSSkipVerify, mink.TLSVerifyFull}},
	{Name: "vitess", Driver: "mysql", Kind: KindNetwork, DefaultPort: 15306},
	{Name: "yb", Driver: "postgres", Kind: KindNetwork, DefaultPort: 5433},
	{Name: "yugabyte", Driver: "postgres", Kind: KindNetwork, DefaultPort: 5433},
	{Name: "yugabytedb", Driver: "postgres", Kind: KindNetwork, DefaultPort: 5433},
}

// Types returns the accepted data source types.
func Types() []Type {
	out := make([]Type, len(types))
	copy(out, types)
	return out
}

// TypeNames returns the accepted type names, sorted.
func TypeNames() []string {
	out := make([]string, 0, len(types))
	for _, t := range types {
		out = append(out, t.Name)
	}
	return out
}

// LookupType resolves a type name case-insensitively.
func LookupType(name string) (Type, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, t := range types {
		if t.Name == name {
			return t, true
		}
	}
	return Type{}, false
}

// TypeHelp renders the type list with each default, for flag help.
func TypeHelp() string {
	parts := make([]string, 0, len(types))
	for _, t := range types {
		if t.Kind == KindNetwork {
			parts = append(parts, fmt.Sprintf("%s (%d)", t.Name, t.DefaultPort))
			continue
		}
		parts = append(parts, t.Name+" (file)")
	}
	return strings.Join(parts, ", ")
}

// InvalidError reports a record that cannot be stored as given.
type InvalidError struct{ Msg string }

// Error implements error.
func (e *InvalidError) Error() string { return "datasource: " + e.Msg }

// CredentialError reports a password that cannot be resolved: either no
// environment variable is configured, or the configured one is unset.
type CredentialError struct {
	Name string // data source name
	Env  string // environment variable that should hold the password
}

// Error implements error, naming the environment variable when there is one.
func (e *CredentialError) Error() string {
	if e.Env == "" {
		return fmt.Sprintf("datasource %q has no password environment variable: add --password-env <ENV>", e.Name)
	}
	return fmt.Sprintf("datasource %q: environment variable %s is not set", e.Name, e.Env)
}

// ExistsError reports a duplicate data source name.
type ExistsError struct{ Name string }

// Error implements error.
func (e *ExistsError) Error() string { return fmt.Sprintf("datasource: %q already exists", e.Name) }

// NotFoundError reports a reference that matches no data source.
type NotFoundError struct{ Ref string }

// Error implements error.
func (e *NotFoundError) Error() string { return fmt.Sprintf("datasource: %q not found", e.Ref) }

// SSH is the stored jump-host configuration. It keeps the *name* of the
// environment variable holding a passphrase or password, never the value.
//
// A zero port and empty strings mean "not specified": defaults come from the
// ssh config alias and, failing that, from the resolver. Nothing in this
// record should carry a default that could shadow the alias.
type SSH struct {
	Alias         string `json:"alias,omitempty"`
	Host          string `json:"host,omitempty"`
	Port          int    `json:"port,omitempty"`
	User          string `json:"user,omitempty"`
	IdentityFile  string `json:"identity_file,omitempty"`
	PassphraseEnv string `json:"passphrase_env,omitempty"`
	Auth          string `json:"auth,omitempty"`
	HostKeyCheck  string `json:"host_key_check,omitempty"`
	ProxyJump     string `json:"proxy_jump,omitempty"`
}

// Empty reports whether no tunnel option is set.
func (s *SSH) Empty() bool {
	if s == nil {
		return true
	}
	return strings.TrimSpace(s.Alias) == "" &&
		strings.TrimSpace(s.Host) == "" &&
		s.Port == 0 &&
		strings.TrimSpace(s.User) == "" &&
		strings.TrimSpace(s.IdentityFile) == "" &&
		strings.TrimSpace(s.PassphraseEnv) == "" &&
		strings.TrimSpace(s.Auth) == "" &&
		strings.TrimSpace(s.HostKeyCheck) == "" &&
		strings.TrimSpace(s.ProxyJump) == ""
}

// Spec is one stored data source.
//
// PasswordEnv holds the *name* of an environment variable, and Credential holds
// the name or id of a stored credential; the password itself is never part of a
// record, of the file or of argv. SSH describes a jump host and also stores only
// an environment variable name for its secret.
type Spec struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Type        string            `json:"type"`
	Path        string            `json:"path,omitempty"`
	Host        string            `json:"host,omitempty"`
	Port        int               `json:"port,omitempty"`
	Username    string            `json:"username,omitempty"`
	PasswordEnv string            `json:"password_env,omitempty"`
	Credential  string            `json:"credential,omitempty"`
	Database    string            `json:"database,omitempty"`
	TLS         string            `json:"tls,omitempty"`
	Props       map[string]string `json:"props,omitempty"`
	SSH         *SSH              `json:"ssh,omitempty"`
}

// file is the on-disk shape of datasources.json.
type file struct {
	Version     int    `json:"version"`
	DataSources []Spec `json:"datasources"`
}

// Store is a loaded datasources.json file.
type Store struct {
	path  string
	items []Spec
}

// DefaultDir is ~/.mink.
func DefaultDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("datasource: locate home directory: %w", err)
	}
	return filepath.Join(home, ".mink"), nil
}

// DefaultPath is ~/.mink/datasources.json.
func DefaultPath() (string, error) {
	dir, err := DefaultDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, FileName), nil
}

// Load reads a store from path. A missing file is an empty store, not an error.
func Load(path string) (*Store, error) {
	s := &Store{path: path, items: make([]Spec, 0)}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("datasource: read %s: %w", path, err)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return s, nil
	}
	var f file
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("datasource: parse %s: %w", path, err)
	}
	// Older files are read as-is: every later version only added optional
	// fields. A newer file is refused rather than silently dropping fields
	// this binary would not understand.
	if f.Version > Version {
		return nil, &InvalidError{Msg: fmt.Sprintf("%s has version %d, newer than the supported %d", path, f.Version, Version)}
	}
	for _, item := range f.DataSources {
		s.items = append(s.items, item)
	}
	return s, nil
}

// Path is the file backing the store.
func (s *Store) Path() string { return s.path }

// List returns the stored data sources sorted by name.
func (s *Store) List() []Spec {
	out := make([]Spec, len(s.items))
	copy(out, s.items)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Find resolves a reference by exact id, then by exact name.
func (s *Store) Find(ref string) (Spec, bool) {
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
	return Spec{}, false
}

// Add validates and stores a data source, then writes the file.
func (s *Store) Add(ds Spec) (Spec, error) {
	ds.Name = strings.TrimSpace(ds.Name)
	ds.Type = strings.ToLower(strings.TrimSpace(ds.Type))
	ds.Path = strings.TrimSpace(ds.Path)
	if ds.Name == "" {
		return Spec{}, &InvalidError{Msg: "name must not be empty"}
	}
	if ds.Type == "" {
		return Spec{}, &InvalidError{Msg: "type must not be empty"}
	}
	typ, ok := LookupType(ds.Type)
	if !ok {
		return Spec{}, &InvalidError{Msg: fmt.Sprintf("unknown data source type %q (known: %s)", ds.Type, strings.Join(TypeNames(), ", "))}
	}
	if err := normalize(&ds, typ); err != nil {
		return Spec{}, err
	}
	for _, item := range s.items {
		if item.Name == ds.Name {
			return Spec{}, &ExistsError{Name: ds.Name}
		}
	}
	if strings.TrimSpace(ds.ID) == "" {
		id, err := NewID()
		if err != nil {
			return Spec{}, err
		}
		ds.ID = id
	}
	s.items = append(s.items, ds)
	if err := s.Save(); err != nil {
		s.items = s.items[:len(s.items)-1]
		return Spec{}, err
	}
	return ds, nil
}

// Update replaces a stored record identified by Spec.ID and writes the file.
//
// It is the path behind `credential import-env`: the password source changes
// while the record keeps its id and name.
func (s *Store) Update(ds Spec) (Spec, error) {
	current, ok := s.Find(ds.ID)
	if !ok {
		return Spec{}, &NotFoundError{Ref: ds.ID}
	}
	ds.Name = strings.TrimSpace(ds.Name)
	ds.Type = strings.ToLower(strings.TrimSpace(ds.Type))
	ds.Path = strings.TrimSpace(ds.Path)
	if ds.Name == "" {
		return Spec{}, &InvalidError{Msg: "name must not be empty"}
	}
	if ds.Type == "" {
		return Spec{}, &InvalidError{Msg: "type must not be empty"}
	}
	typ, ok := LookupType(ds.Type)
	if !ok {
		return Spec{}, &InvalidError{Msg: fmt.Sprintf("unknown data source type %q (known: %s)", ds.Type, strings.Join(TypeNames(), ", "))}
	}
	if err := normalize(&ds, typ); err != nil {
		return Spec{}, err
	}
	for _, item := range s.items {
		if item.Name == ds.Name && item.ID != current.ID {
			return Spec{}, &ExistsError{Name: ds.Name}
		}
	}
	previous := s.items
	replaced := make([]Spec, len(s.items))
	for i, item := range s.items {
		if item.ID == current.ID {
			replaced[i] = ds
			continue
		}
		replaced[i] = item
	}
	s.items = replaced
	if err := s.Save(); err != nil {
		s.items = previous
		return Spec{}, err
	}
	return ds, nil
}

// normalize trims a record and fills the defaults its type implies. It is the
// only place that knows how a type class is shaped.
func normalize(ds *Spec, typ Type) error {
	ds.Host = strings.TrimSpace(ds.Host)
	ds.Username = strings.TrimSpace(ds.Username)
	ds.PasswordEnv = strings.TrimSpace(ds.PasswordEnv)
	ds.Credential = strings.TrimSpace(ds.Credential)
	ds.Database = strings.TrimSpace(ds.Database)
	ds.TLS = strings.ToLower(strings.TrimSpace(ds.TLS))

	switch typ.Kind {
	case KindFile:
		if ds.Path == "" {
			return &InvalidError{Msg: fmt.Sprintf("data source type %q requires a path", typ.Name)}
		}
		if ds.Host != "" || ds.Port != 0 || ds.Username != "" || ds.PasswordEnv != "" || ds.Credential != "" || ds.Database != "" || ds.TLS != "" || len(ds.Props) != 0 || !ds.SSH.Empty() {
			return &InvalidError{Msg: fmt.Sprintf("data source type %q is file based; host, port, username, password_env, credential, database, tls, properties and ssh do not apply", typ.Name)}
		}
	case KindNetwork:
		if ds.Path != "" {
			return &InvalidError{Msg: fmt.Sprintf("data source type %q is reached over the network; path does not apply", typ.Name)}
		}
		if ds.Host == "" {
			return &InvalidError{Msg: fmt.Sprintf("data source type %q requires --host", typ.Name)}
		}
		if ds.Port == 0 {
			ds.Port = typ.DefaultPort
		}
		if ds.Port < 1 || ds.Port > 65535 {
			return &InvalidError{Msg: fmt.Sprintf("port %d is out of range 1-65535", ds.Port)}
		}
		if ds.TLS == "" {
			ds.TLS = mink.DefaultTLS
		}
		if !validTLSFor(ds.TLS, typ) {
			allowed := typ.TLSModes
			if len(allowed) == 0 {
				allowed = mink.TLSModes()
			}
			return &InvalidError{Msg: fmt.Sprintf("tls %q is not supported by type %q (use %s)", ds.TLS, typ.Name, strings.Join(allowed, ", "))}
		}
		if ds.PasswordEnv != "" && !validEnvName(ds.PasswordEnv) {
			return &InvalidError{Msg: fmt.Sprintf("password_env %q is not a valid environment variable name", ds.PasswordEnv)}
		}
		if err := normalizeSSH(ds); err != nil {
			return err
		}
	default:
		return &InvalidError{Msg: fmt.Sprintf("data source type %q has no kind", typ.Name)}
	}

	if len(ds.Props) == 0 {
		ds.Props = nil
	} else {
		props := make(map[string]string, len(ds.Props))
		for key, value := range ds.Props {
			name := strings.TrimSpace(key)
			if name == "" {
				return &InvalidError{Msg: "property name must not be empty"}
			}
			if strings.ContainsAny(name, " \t") {
				return &InvalidError{Msg: fmt.Sprintf("property name %q must not contain whitespace", name)}
			}
			props[name] = strings.TrimSpace(value)
		}
		ds.Props = props
	}
	return nil
}

// normalizeSSH trims and validates the tunnel block. Validation stops a typo at
// `datasource add` time instead of leaving it to the first connect.
func normalizeSSH(ds *Spec) error {
	if ds.SSH.Empty() {
		ds.SSH = nil
		return nil
	}
	ssh := ds.SSH
	ssh.Alias = strings.TrimSpace(ssh.Alias)
	ssh.Host = strings.TrimSpace(ssh.Host)
	ssh.User = strings.TrimSpace(ssh.User)
	ssh.IdentityFile = strings.TrimSpace(ssh.IdentityFile)
	ssh.PassphraseEnv = strings.TrimSpace(ssh.PassphraseEnv)
	ssh.ProxyJump = strings.TrimSpace(ssh.ProxyJump)
	ssh.Auth = strings.ToLower(strings.TrimSpace(ssh.Auth))
	if ssh.Auth == "" {
		ssh.Auth = "key"
	}
	switch ssh.Auth {
	case "key", "agent", "password":
	default:
		return &InvalidError{Msg: fmt.Sprintf("ssh auth %q is not supported (use key, agent, password)", ssh.Auth)}
	}
	ssh.HostKeyCheck = strings.ToLower(strings.TrimSpace(ssh.HostKeyCheck))
	if ssh.HostKeyCheck == "" {
		ssh.HostKeyCheck = "known_hosts"
	}
	switch ssh.HostKeyCheck {
	case "known_hosts", "none":
	default:
		return &InvalidError{Msg: fmt.Sprintf("ssh host_key_check %q is not supported (use known_hosts, none)", ssh.HostKeyCheck)}
	}
	if ssh.Alias == "" && ssh.Host == "" {
		return &InvalidError{Msg: "ssh needs --ssh <alias> or --ssh-host"}
	}
	// Storage keeps only what the caller specified: port 0 and empty strings
	// mean "not set" and are resolved when connecting (ssh config first, then
	// the built-in default). Never write a default here: a stored 22 would
	// shadow the alias's Port. auth and host_key_check have no ssh config
	// counterpart today, so their defaults are harmless, but any future field
	// that can come from ssh config (IdentityAgent and the like) must keep the
	// same rule.
	if ssh.Port != 0 && (ssh.Port < 1 || ssh.Port > 65535) {
		return &InvalidError{Msg: fmt.Sprintf("ssh port %d is out of range 1-65535", ssh.Port)}
	}
	if ssh.PassphraseEnv != "" && !validEnvName(ssh.PassphraseEnv) {
		return &InvalidError{Msg: fmt.Sprintf("ssh passphrase_env %q is not a valid environment variable name", ssh.PassphraseEnv)}
	}
	if ssh.Auth == "password" && ssh.PassphraseEnv == "" {
		return &InvalidError{Msg: "ssh auth password needs --ssh-passphrase-env: the password is never accepted on the command line"}
	}
	ds.SSH = ssh
	return nil
}

// validTLSFor reports whether mode is accepted both by mink and by the type's
// driver. A type narrows the generic list when its driver cannot express a
// mode; accepting it in the store would only delay the failure to connect time.
func validTLSFor(mode string, typ Type) bool {
	allowed := typ.TLSModes
	if len(allowed) == 0 {
		allowed = mink.TLSModes()
	}
	for _, m := range allowed {
		if m == mode {
			return true
		}
	}
	return false
}

// validEnvName reports whether name looks like a POSIX environment variable
// name. The value is never inspected here.
func validEnvName(name string) bool {
	for i, r := range name {
		switch {
		case r == '_', r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return name != ""
}

// Password resolves the password for a data source. lookup is the caller's
// environment, injected so the store never reads process state itself.
//
// A missing variable is an error, not an empty password: an unset credential
// must fail loudly instead of turning into a confusing server-side rejection.
func Password(ds Spec, lookup func(string) (string, bool)) (string, error) {
	env := strings.TrimSpace(ds.PasswordEnv)
	if env == "" {
		return "", &CredentialError{Name: ds.Name}
	}
	value, ok := lookup(env)
	if !ok {
		return "", &CredentialError{Name: ds.Name, Env: env}
	}
	return value, nil
}

// Remove deletes a data source by id or name and writes the file.
func (s *Store) Remove(ref string) (Spec, error) {
	ds, ok := s.Find(ref)
	if !ok {
		return Spec{}, &NotFoundError{Ref: ref}
	}
	kept := make([]Spec, 0, len(s.items))
	for _, item := range s.items {
		if item.ID != ds.ID {
			kept = append(kept, item)
		}
	}
	previous := s.items
	s.items = kept
	if err := s.Save(); err != nil {
		s.items = previous
		return Spec{}, err
	}
	return ds, nil
}

// Save writes the store atomically: temp file, chmod 0600, rename.
func (s *Store) Save() error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("datasource: create %s: %w", dir, err)
	}
	payload := file{Version: Version, DataSources: s.items}
	if payload.DataSources == nil {
		payload.DataSources = make([]Spec, 0)
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return fmt.Errorf("datasource: encode: %w", err)
	}
	raw = append(raw, '\n')

	tmp, err := os.CreateTemp(dir, FileName+".*")
	if err != nil {
		return fmt.Errorf("datasource: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() { os.Remove(tmpName) }
	if err := tmp.Chmod(fileMode); err != nil {
		tmp.Close()
		cleanup()
		return fmt.Errorf("datasource: chmod temp file: %w", err)
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		cleanup()
		return fmt.Errorf("datasource: write temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("datasource: close temp file: %w", err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		cleanup()
		return fmt.Errorf("datasource: replace %s: %w", s.path, err)
	}
	// Rename keeps the temp file's mode, but an existing file may have been
	// looser; pin it again so a pre-existing 0644 file becomes 0600.
	if err := os.Chmod(s.path, fileMode); err != nil {
		return fmt.Errorf("datasource: chmod %s: %w", s.path, err)
	}
	return nil
}

// NewID returns a short random id, "ds_" plus 12 hex characters.
func NewID() (string, error) {
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("datasource: generate id: %w", err)
	}
	return "ds_" + hex.EncodeToString(buf), nil
}

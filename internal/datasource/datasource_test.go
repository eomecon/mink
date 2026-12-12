package datasource_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/eomecon/mink"
	"github.com/eomecon/mink/internal/datasource"
)

func newStore(t *testing.T) (*datasource.Store, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, datasource.FileName)
	store, err := datasource.Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	return store, path
}

// TestAddWritesPrivateIndentedFile pins storage format and permissions.
func TestAddWritesPrivateIndentedFile(t *testing.T) {
	store, path := newStore(t)
	ds, err := store.Add(datasource.Spec{Name: "local", Type: "sqlite", Path: "/tmp/app.db"})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if !strings.HasPrefix(ds.ID, "ds_") || len(ds.ID) != 15 {
		t.Errorf("id = %q, want ds_ plus 12 hex characters", ds.ID)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("mode = %v, want 0600", got)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	text := string(raw)
	if !strings.Contains(text, "\n  \"version\": "+strconv.Itoa(datasource.Version)) || !strings.HasSuffix(text, "\n") {
		t.Errorf("file is not two-space indented JSON with a trailing newline:\n%s", text)
	}
	var decoded struct {
		Version     int               `json:"version"`
		DataSources []datasource.Spec `json:"datasources"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.Version != datasource.Version || len(decoded.DataSources) != 1 {
		t.Errorf("decoded = %+v", decoded)
	}
}

// TestAddRejectsDuplicateName covers the conflict path.
func TestAddRejectsDuplicateName(t *testing.T) {
	store, _ := newStore(t)
	if _, err := store.Add(datasource.Spec{Name: "local", Type: "sqlite", Path: "/tmp/a.db"}); err != nil {
		t.Fatalf("add: %v", err)
	}
	_, err := store.Add(datasource.Spec{Name: "local", Type: "sqlite", Path: "/tmp/b.db"})
	var exists *datasource.ExistsError
	if !errors.As(err, &exists) {
		t.Fatalf("err = %v, want ExistsError", err)
	}
}

// TestFindByIDOrNameAndRemove covers lookup and deletion across reloads.
func TestFindByIDOrNameAndRemove(t *testing.T) {
	store, path := newStore(t)
	added, err := store.Add(datasource.Spec{Name: "local", Type: "sqlite", Path: "/tmp/a.db"})
	if err != nil {
		t.Fatalf("add: %v", err)
	}

	reloaded, err := datasource.Load(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if _, ok := reloaded.Find("local"); !ok {
		t.Error("find by name failed after reload")
	}
	if _, ok := reloaded.Find(added.ID); !ok {
		t.Error("find by id failed after reload")
	}

	if _, err := reloaded.Remove("local"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	final, err := datasource.Load(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if len(final.List()) != 0 {
		t.Errorf("items = %v, want empty", final.List())
	}
	_, err = final.Remove("local")
	var missing *datasource.NotFoundError
	if !errors.As(err, &missing) {
		t.Errorf("err = %v, want NotFoundError", err)
	}
}

// TestMissingFileIsEmptyStore rejects treating absence as an error.
func TestMissingFileIsEmptyStore(t *testing.T) {
	store, err := datasource.Load(filepath.Join(t.TempDir(), "nested", datasource.FileName))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(store.List()) != 0 {
		t.Errorf("items = %v, want empty", store.List())
	}
}

// TestTypeCatalog keeps the alias-to-driver table and default ports honest.
func TestTypeCatalog(t *testing.T) {
	cases := []struct {
		typ    string
		driver string
		port   int
		kind   datasource.Kind
	}{
		{"clickhouse", "clickhouse", 9000, datasource.KindNetwork},
		{"mysql", "mysql", 3306, datasource.KindNetwork},
		{"mariadb", "mysql", 3306, datasource.KindNetwork},
		{"mssql", "mssql", 1433, datasource.KindNetwork},
		{"sqlserver", "mssql", 1433, datasource.KindNetwork},
		{"trino", "trino", 8080, datasource.KindNetwork},
		{"greatsql", "mysql", 3306, datasource.KindNetwork},
		{"tidb", "mysql", 4000, datasource.KindNetwork},
		{"starrocks", "mysql", 9030, datasource.KindNetwork},
		{"surrealdb", "surrealdb", 8000, datasource.KindNetwork},
		{"doris", "mysql", 9030, datasource.KindNetwork},
		{"oceanbase", "mysql", 2881, datasource.KindNetwork},
		{"postgres", "postgres", 5432, datasource.KindNetwork},
		{"postgresql", "postgres", 5432, datasource.KindNetwork},
		{"pgsql", "postgres", 5432, datasource.KindNetwork},
		{"cockroach", "postgres", 5432, datasource.KindNetwork},
		{"cockroachdb", "postgres", 5432, datasource.KindNetwork},
		{"crdb", "postgres", 5432, datasource.KindNetwork},
		{"yugabyte", "postgres", 5433, datasource.KindNetwork},
		{"yugabytedb", "postgres", 5433, datasource.KindNetwork},
		{"yb", "postgres", 5433, datasource.KindNetwork},
		{"timescaledb", "postgres", 5432, datasource.KindNetwork},
		{"greenplum", "postgres", 5432, datasource.KindNetwork},
		{"gaussdb", "postgres", 8000, datasource.KindNetwork},
		{"hologres", "postgres", 80, datasource.KindNetwork},
		{"pgvector", "postgres", 5432, datasource.KindNetwork},
		{"redshift", "postgres", 5439, datasource.KindNetwork},
		{"questdb", "postgres", 8812, datasource.KindNetwork},
		{"redis", "redis", 6379, datasource.KindNetwork},
		{"polardb-pg", "postgres", 5432, datasource.KindNetwork},
		{"databend", "mysql", 3307, datasource.KindNetwork},
		{"singlestore", "mysql", 3306, datasource.KindNetwork},
		{"vitess", "mysql", 15306, datasource.KindNetwork},
		{"polardb", "mysql", 3306, datasource.KindNetwork},
		{"sqlite", "sqlite", 0, datasource.KindFile},
		{"sqlite3", "sqlite3", 0, datasource.KindFile},
	}
	for _, tc := range cases {
		typ, ok := datasource.LookupType(tc.typ)
		if !ok {
			t.Errorf("%s: not found", tc.typ)
			continue
		}
		if typ.Driver != tc.driver || typ.DefaultPort != tc.port || typ.Kind != tc.kind {
			t.Errorf("%s = %+v, want driver %q port %d kind %q", tc.typ, typ, tc.driver, tc.port, tc.kind)
		}
	}
	if _, ok := datasource.LookupType("MYSQL"); !ok {
		t.Error("lookup is not case-insensitive")
	}
	names := datasource.TypeNames()
	if len(names) != len(cases) {
		t.Errorf("TypeNames = %v, want %d entries", names, len(cases))
	}
	help := datasource.TypeHelp()
	for _, want := range []string{"clickhouse (9000)", "mysql (3306)", "tidb (4000)", "starrocks (9030)", "oceanbase (2881)", "postgres (5432)", "cockroachdb (5432)", "yugabytedb (5433)", "sqlite (file)", "surrealdb (8000)", "mssql (1433)", "sqlserver (1433)", "trino (8080)", "redis (6379)"} {
		if !strings.Contains(help, want) {
			t.Errorf("TypeHelp = %q, missing %q", help, want)
		}
	}
	for _, want := range []string{"gaussdb (8000)", "hologres (80)", "polardb-pg (5432)", "questdb (8812)", "redshift (5439)", "databend (3307)", "vitess (15306)"} {
		if !strings.Contains(help, want) {
			t.Errorf("TypeHelp = %q, missing %q", help, want)
		}
	}
}

// TestTypeCatalogIsSortedByName keeps the catalogue in the order the help text
// and the "known types" error message show it in.
func TestTypeCatalogIsSortedByName(t *testing.T) {
	if names := datasource.TypeNames(); !sort.StringsAreSorted(names) {
		t.Errorf("TypeNames is not sorted: %v", names)
	}
	for _, typ := range datasource.Types() {
		switch typ.Kind {
		case datasource.KindFile:
			if typ.DefaultPort != 0 {
				t.Errorf("%s: file type has default port %d", typ.Name, typ.DefaultPort)
			}
		case datasource.KindNetwork:
			if typ.DefaultPort < 1 || typ.DefaultPort > 65535 {
				t.Errorf("%s: default port %d is out of range", typ.Name, typ.DefaultPort)
			}
		}
	}
}

// TestProtocolAliasesShareDriver pins the first alias tier: each name resolves
// to the driver of the wire protocol it speaks, and none of them narrows the
// TLS modes, because the driver's TLS capability did not change.
func TestProtocolAliasesShareDriver(t *testing.T) {
	cases := []struct {
		name   string
		driver string
	}{
		{"timescaledb", "postgres"},
		{"greenplum", "postgres"},
		{"gaussdb", "postgres"},
		{"hologres", "postgres"},
		{"pgvector", "postgres"},
		{"redshift", "postgres"},
		{"questdb", "postgres"},
		{"polardb-pg", "postgres"},
		{"databend", "mysql"},
		{"singlestore", "mysql"},
		{"vitess", "mysql"},
		{"polardb", "mysql"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			typ, ok := datasource.LookupType(tc.name)
			if !ok {
				t.Fatalf("%s is not in the catalogue", tc.name)
			}
			if typ.Driver != tc.driver {
				t.Errorf("driver = %q, want %q", typ.Driver, tc.driver)
			}
			if typ.Kind != datasource.KindNetwork {
				t.Errorf("kind = %q, want network", typ.Kind)
			}
			if typ.TLSModes != nil {
				t.Errorf("TLSModes = %v, want nil (the full mink.TLSModes set)", typ.TLSModes)
			}
			// Every generic mode must be storable: narrowing belongs to a
			// driver that cannot express a mode, not to a protocol alias.
			for _, mode := range mink.TLSModes() {
				store, _ := newStore(t)
				ds, err := store.Add(datasource.Spec{
					Name: "app",
					Type: tc.name,
					Host: "db.internal",
					TLS:  mode,
				})
				if err != nil {
					t.Fatalf("add with tls %q: %v", mode, err)
				}
				if ds.Port != typ.DefaultPort {
					t.Errorf("port = %d, want the type default %d", ds.Port, typ.DefaultPort)
				}
			}
		})
	}
}

// TestNetworkAddFillsDefaults pins that default ports are applied when a record
// is stored, and that password material is never part of it.
func TestNetworkAddFillsDefaults(t *testing.T) {
	store, path := newStore(t)
	ds, err := store.Add(datasource.Spec{
		Name:        "app",
		Type:        "tidb",
		Host:        "db.internal",
		Username:    "app",
		PasswordEnv: "APP_DB_PASSWORD",
		Database:    "app",
	})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if ds.Port != 4000 || ds.TLS != "disable" {
		t.Errorf("defaults = port %d tls %q, want 4000/disable", ds.Port, ds.TLS)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if strings.Contains(string(raw), "secret") {
		t.Errorf("file carries a password:\n%s", raw)
	}

	reloaded, err := datasource.Load(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	got, ok := reloaded.Find("app")
	if !ok || got.Port != 4000 || got.PasswordEnv != "APP_DB_PASSWORD" {
		t.Errorf("reloaded = %+v, ok = %v", got, ok)
	}
}

// TestAddRejectsBadRecords covers the validation paths, all typed so the CLI
// can report invalid_argument instead of a store failure.
func TestAddRejectsBadRecords(t *testing.T) {
	cases := []struct {
		name string
		spec datasource.Spec
		want string
	}{
		{
			name: "network without host",
			spec: datasource.Spec{Name: "x", Type: "mysql", Database: "app"},
			want: "requires --host",
		},
		{
			name: "network with unsupported tls",
			spec: datasource.Spec{Name: "x", Type: "mysql", Host: "h", TLS: "require"},
			want: "tls \"require\" is not supported",
		},
		{
			name: "clickhouse without opportunistic tls",
			spec: datasource.Spec{Name: "x", Type: "clickhouse", Host: "h", TLS: "preferred"},
			want: "not supported by type \"clickhouse\"",
		},
		{
			name: "network with path",
			spec: datasource.Spec{Name: "x", Type: "mysql", Host: "h", Path: "/tmp/a.db"},
			want: "network",
		},
		{
			name: "file with host",
			spec: datasource.Spec{Name: "x", Type: "sqlite", Path: "/tmp/a.db", Host: "h"},
			want: "file based",
		},
		{
			name: "file with tls",
			spec: datasource.Spec{Name: "x", Type: "sqlite", Path: "/tmp/a.db", TLS: "verify-full"},
			want: "file based",
		},
		{
			name: "unknown type",
			spec: datasource.Spec{Name: "x", Type: "oracle", Host: "h"},
			want: "unknown data source type",
		},
		{
			name: "bad port",
			spec: datasource.Spec{Name: "x", Type: "mysql", Host: "h", Port: 70000},
			want: "out of range",
		},
		{
			name: "bad password env name",
			spec: datasource.Spec{Name: "x", Type: "mysql", Host: "h", PasswordEnv: "not valid"},
			want: "not a valid environment variable name",
		},
		{
			name: "empty file path",
			spec: datasource.Spec{Name: "x", Type: "sqlite"},
			want: "requires a path",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, _ := newStore(t)
			_, err := store.Add(tc.spec)
			var invalid *datasource.InvalidError
			if !errors.As(err, &invalid) {
				t.Fatalf("err = %v, want InvalidError", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %q, want it to contain %q", err, tc.want)
			}
		})
	}
}

// TestOldRecordStillLoads protects existing datasources.json files: a version 1
// record has no connection fields and must survive list, show and a rewrite.
func TestOldRecordStillLoads(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, datasource.FileName)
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
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatalf("write old file: %v", err)
	}
	store, err := datasource.Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	ds, ok := store.Find("demo")
	if !ok {
		t.Fatal("old record not found")
	}
	if ds.ID != "ds_37db451686d8" || ds.Type != "sqlite" || ds.Path != "/tmp/demo.db" {
		t.Errorf("record = %+v", ds)
	}

	// Writing the store back must keep the old entry usable.
	if _, err := store.Add(datasource.Spec{Name: "second", Type: "sqlite", Path: "/tmp/second.db"}); err != nil {
		t.Fatalf("add: %v", err)
	}
	reloaded, err := datasource.Load(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if _, ok := reloaded.Find("demo"); !ok {
		t.Error("old record lost after save")
	}
}

// TestPasswordResolvesFromEnvironment keeps the secret out of the record and
// makes a missing variable a typed error.
func TestPasswordResolvesFromEnvironment(t *testing.T) {
	env := map[string]string{"APP_DB_PASSWORD": "s3cret", "EMPTY_PASSWORD": ""}
	lookup := func(name string) (string, bool) {
		v, ok := env[name]
		return v, ok
	}

	got, err := datasource.Password(datasource.Spec{Name: "app", PasswordEnv: "APP_DB_PASSWORD"}, lookup)
	if err != nil || got != "s3cret" {
		t.Errorf("password = %q, %v; want s3cret", got, err)
	}

	got, err = datasource.Password(datasource.Spec{Name: "app", PasswordEnv: "EMPTY_PASSWORD"}, lookup)
	if err != nil || got != "" {
		t.Errorf("empty password = %q, %v; want empty and no error", got, err)
	}

	_, err = datasource.Password(datasource.Spec{Name: "app", PasswordEnv: "MISSING_PASSWORD"}, lookup)
	var missing *datasource.CredentialError
	if !errors.As(err, &missing) {
		t.Fatalf("err = %v, want CredentialError", err)
	}
	if missing.Env != "MISSING_PASSWORD" || !strings.Contains(err.Error(), "MISSING_PASSWORD") {
		t.Errorf("error %q does not name the environment variable", err)
	}

	_, err = datasource.Password(datasource.Spec{Name: "app"}, lookup)
	if !errors.As(err, &missing) || missing.Env != "" {
		t.Fatalf("err = %v, want CredentialError without env", err)
	}
	if !strings.Contains(err.Error(), "password-env") {
		t.Errorf("error %q does not point at --password-env", err)
	}
}

// TestVersion2RecordStillLoads keeps pre-credential files working: a version 2
// record resolves its password through password_env and gains no credential
// reference.
func TestVersion2RecordStillLoads(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, datasource.FileName)
	old := `{
  "version": 2,
  "datasources": [
    {
      "id": "ds_36a9440836ae",
      "name": "app",
      "type": "tidb",
      "host": "db.internal",
      "port": 4000,
      "username": "app",
      "password_env": "APP_DB_PASSWORD",
      "database": "app",
      "tls": "skip-verify"
    }
  ]
}
`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatalf("write old file: %v", err)
	}
	store, err := datasource.Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	ds, ok := store.Find("app")
	if !ok {
		t.Fatal("version 2 record not found")
	}
	if ds.Credential != "" || ds.PasswordEnv != "APP_DB_PASSWORD" || ds.Port != 4000 {
		t.Errorf("record = %+v", ds)
	}
	lookup := func(name string) (string, bool) { return "s3cret", name == "APP_DB_PASSWORD" }
	password, err := datasource.Password(ds, lookup)
	if err != nil || password != "s3cret" {
		t.Errorf("password = %q, %v; want s3cret", password, err)
	}

	// Rewriting keeps the old entry and bumps the file to the current version.
	if _, err := store.Add(datasource.Spec{Name: "second", Type: "sqlite", Path: "/tmp/second.db"}); err != nil {
		t.Fatalf("add: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !strings.Contains(string(raw), "\"version\": "+strconv.Itoa(datasource.Version)) {
		t.Errorf("file was not upgraded to version %d:\n%s", datasource.Version, raw)
	}
	reloaded, err := datasource.Load(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if _, ok := reloaded.Find("app"); !ok {
		t.Error("version 2 record lost after save")
	}
}

// TestUpdateSwitchesCredentialReference covers the write path behind
// credential import-env.
func TestUpdateSwitchesCredentialReference(t *testing.T) {
	store, path := newStore(t)
	ds, err := store.Add(datasource.Spec{
		Name:        "app",
		Type:        "mysql",
		Host:        "127.0.0.1",
		Username:    "app",
		PasswordEnv: "APP_DB_PASSWORD",
	})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	ds.Credential = "prod-app"
	updated, err := store.Update(ds)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Credential != "prod-app" || updated.PasswordEnv != "APP_DB_PASSWORD" {
		t.Errorf("updated = %+v", updated)
	}
	reloaded, err := datasource.Load(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	got, ok := reloaded.Find("app")
	if !ok || got.ID != ds.ID || got.Credential != "prod-app" {
		t.Errorf("reloaded = %+v, ok = %v", got, ok)
	}

	// Updating an id that is gone is a typed not-found.
	ds.ID = "ds_000000000000"
	_, err = store.Update(ds)
	var missing *datasource.NotFoundError
	if !errors.As(err, &missing) {
		t.Errorf("err = %v, want NotFoundError", err)
	}
}

// TestFileTypeRejectsCredential keeps credentials out of file data sources.
func TestFileTypeRejectsCredential(t *testing.T) {
	store, _ := newStore(t)
	_, err := store.Add(datasource.Spec{Name: "x", Type: "sqlite", Path: "/tmp/a.db", Credential: "prod-app"})
	var invalid *datasource.InvalidError
	if !errors.As(err, &invalid) {
		t.Fatalf("err = %v, want InvalidError", err)
	}
	if !strings.Contains(err.Error(), "credential") {
		t.Errorf("err = %q, want it to name the credential field", err)
	}
}

// TestSSHBlockIsNormalizedAndStored pins the tunnel block: defaults, trimming
// and the fact that only the passphrase variable name is persisted.
func TestSSHBlockIsNormalizedAndStored(t *testing.T) {
	store, path := newStore(t)
	ds, err := store.Add(datasource.Spec{
		Name:        "prod",
		Type:        "mysql",
		Host:        "db.internal",
		PasswordEnv: "DB_PASS",
		SSH: &datasource.SSH{
			Alias:         "  prod-bastion ",
			Auth:          "PASSWORD",
			HostKeyCheck:  "NONE",
			PassphraseEnv: "SSH_PASS",
		},
	})
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if ds.SSH == nil {
		t.Fatal("ssh block was dropped")
	}
	if ds.SSH.Alias != "prod-bastion" || ds.SSH.Port != 0 || ds.SSH.Auth != "password" || ds.SSH.HostKeyCheck != "none" {
		t.Errorf("ssh = %+v", ds.SSH)
	}

	reloaded, err := datasource.Load(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	got, ok := reloaded.Find("prod")
	if !ok || got.SSH == nil || got.SSH.PassphraseEnv != "SSH_PASS" || got.SSH.HostKeyCheck != "none" {
		t.Fatalf("reloaded = %+v", got)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	text := string(raw)
	if !strings.Contains(text, `"ssh"`) || !strings.Contains(text, `"passphrase_env": "SSH_PASS"`) {
		t.Errorf("stored file lacks the ssh block:\n%s", text)
	}
	if strings.Contains(text, "hunter2") {
		t.Errorf("stored file leaked a passphrase value:\n%s", text)
	}
	if !strings.Contains(text, `"version": 4`) {
		t.Errorf("stored file is not version 4:\n%s", text)
	}
}

// TestSSHBlockRejectsBadValues keeps typos at add time.
func TestSSHBlockRejectsBadValues(t *testing.T) {
	cases := []struct {
		name string
		spec datasource.Spec
		want string
	}{
		{"file type", datasource.Spec{Name: "l", Type: "sqlite", Path: "/tmp/a.db", SSH: &datasource.SSH{Alias: "b"}}, "file based"},
		{"auth", datasource.Spec{Name: "n", Type: "mysql", Host: "h", PasswordEnv: "P", SSH: &datasource.SSH{Alias: "b", Auth: "kerberos"}}, "ssh auth"},
		{"host key", datasource.Spec{Name: "n", Type: "mysql", Host: "h", PasswordEnv: "P", SSH: &datasource.SSH{Alias: "b", HostKeyCheck: "tofu"}}, "host_key_check"},
		{"no host", datasource.Spec{Name: "n", Type: "mysql", Host: "h", PasswordEnv: "P", SSH: &datasource.SSH{Auth: "agent"}}, "needs --ssh"},
		{"port", datasource.Spec{Name: "n", Type: "mysql", Host: "h", PasswordEnv: "P", SSH: &datasource.SSH{Host: "b", Port: 70000}}, "out of range"},
		{"password without env", datasource.Spec{Name: "n", Type: "mysql", Host: "h", PasswordEnv: "P", SSH: &datasource.SSH{Host: "b", Auth: "password"}}, "ssh-passphrase-env"},
		{"bad env", datasource.Spec{Name: "n", Type: "mysql", Host: "h", PasswordEnv: "P", SSH: &datasource.SSH{Host: "b", PassphraseEnv: "not a name"}}, "passphrase_env"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, _ := newStore(t)
			_, err := store.Add(tc.spec)
			var invalid *datasource.InvalidError
			if !errors.As(err, &invalid) {
				t.Fatalf("err = %v, want InvalidError", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("message = %q, want it to contain %q", err.Error(), tc.want)
			}
		})
	}
}

// TestOldSchemaVersionsStillLoad reads one record per historical version: the
// fields are additive, so v1/v2/v3 must keep working unchanged.
func TestOldSchemaVersionsStillLoad(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"v1", `{"version":1,"datasources":[{"id":"ds_1","name":"local","type":"sqlite","path":"/tmp/a.db"}]}`},
		{"v2", `{"version":2,"datasources":[{"id":"ds_2","name":"app","type":"mysql","host":"db.internal","port":3306,"username":"app","password_env":"APP_PASS"}]}`},
		{"v3", `{"version":3,"datasources":[{"id":"ds_3","name":"app3","type":"postgres","host":"pg.internal","port":5432,"username":"app","credential":"prod","database":"app"}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, datasource.FileName)
			if err := os.WriteFile(path, []byte(tc.raw), 0o600); err != nil {
				t.Fatalf("write: %v", err)
			}
			store, err := datasource.Load(path)
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			items := store.List()
			if len(items) != 1 {
				t.Fatalf("items = %d, want 1", len(items))
			}
			if items[0].SSH != nil {
				t.Errorf("old record gained an ssh block: %+v", items[0].SSH)
			}
			if items[0].Name == "" || items[0].Type == "" {
				t.Errorf("record = %+v", items[0])
			}
			t.Logf("%s loaded: %+v", tc.name, items[0])
		})
	}
}

// TestNewerSchemaIsRefused makes a downgrade explicit instead of dropping
// fields the binary does not know.
func TestNewerSchemaIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), datasource.FileName)
	if err := os.WriteFile(path, []byte(`{"version":99,"datasources":[]}`), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := datasource.Load(path); err == nil {
		t.Fatal("Load accepted a newer schema version")
	}
}

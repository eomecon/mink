package datasource_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	ds, err := store.Add(datasource.DataSource{Name: "local", Type: "sqlite", Path: "/tmp/app.db"})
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
	if !strings.Contains(text, "\n  \"version\": 1") || !strings.HasSuffix(text, "\n") {
		t.Errorf("file is not two-space indented JSON with a trailing newline:\n%s", text)
	}
	var decoded struct {
		Version     int                     `json:"version"`
		DataSources []datasource.DataSource `json:"datasources"`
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
	if _, err := store.Add(datasource.DataSource{Name: "local", Type: "sqlite", Path: "/tmp/a.db"}); err != nil {
		t.Fatalf("add: %v", err)
	}
	_, err := store.Add(datasource.DataSource{Name: "local", Type: "sqlite", Path: "/tmp/b.db"})
	var exists *datasource.ExistsError
	if !errors.As(err, &exists) {
		t.Fatalf("err = %v, want ExistsError", err)
	}
}

// TestFindByIDOrNameAndRemove covers lookup and deletion across reloads.
func TestFindByIDOrNameAndRemove(t *testing.T) {
	store, path := newStore(t)
	added, err := store.Add(datasource.DataSource{Name: "local", Type: "sqlite", Path: "/tmp/a.db"})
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

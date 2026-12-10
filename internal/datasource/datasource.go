// Package datasource stores data source definitions in ~/.mink/datasources.json.
//
// v1 records id/name/type/path only. There are no credentials and no
// encryption: that arrives with the first driver that needs a password.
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
)

// FileName is the store file name inside the mink home directory.
const FileName = "datasources.json"

// File permissions, pinned because the file describes local paths.
const (
	dirMode  os.FileMode = 0o700
	fileMode os.FileMode = 0o600
)

// Version is the on-disk schema version.
const Version = 1

// ExistsError reports a duplicate data source name.
type ExistsError struct{ Name string }

// Error implements error.
func (e *ExistsError) Error() string { return fmt.Sprintf("datasource: %q already exists", e.Name) }

// NotFoundError reports a reference that matches no data source.
type NotFoundError struct{ Ref string }

// Error implements error.
func (e *NotFoundError) Error() string { return fmt.Sprintf("datasource: %q not found", e.Ref) }

// DataSource is one stored data source.
type DataSource struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	Path string `json:"path"`
}

// file is the on-disk shape of datasources.json.
type file struct {
	Version     int          `json:"version"`
	DataSources []DataSource `json:"datasources"`
}

// Store is a loaded datasources.json file.
type Store struct {
	path  string
	items []DataSource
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
	s := &Store{path: path, items: make([]DataSource, 0)}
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
	for _, item := range f.DataSources {
		s.items = append(s.items, item)
	}
	return s, nil
}

// Path is the file backing the store.
func (s *Store) Path() string { return s.path }

// List returns the stored data sources sorted by name.
func (s *Store) List() []DataSource {
	out := make([]DataSource, len(s.items))
	copy(out, s.items)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Find resolves a reference by exact id, then by exact name.
func (s *Store) Find(ref string) (DataSource, bool) {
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
	return DataSource{}, false
}

// Add validates and stores a data source, then writes the file.
func (s *Store) Add(ds DataSource) (DataSource, error) {
	ds.Name = strings.TrimSpace(ds.Name)
	ds.Type = strings.TrimSpace(ds.Type)
	ds.Path = strings.TrimSpace(ds.Path)
	if ds.Name == "" {
		return DataSource{}, errors.New("datasource: name must not be empty")
	}
	if ds.Type == "" {
		return DataSource{}, errors.New("datasource: type must not be empty")
	}
	if ds.Path == "" {
		return DataSource{}, errors.New("datasource: path must not be empty")
	}
	for _, item := range s.items {
		if item.Name == ds.Name {
			return DataSource{}, &ExistsError{Name: ds.Name}
		}
	}
	if strings.TrimSpace(ds.ID) == "" {
		id, err := NewID()
		if err != nil {
			return DataSource{}, err
		}
		ds.ID = id
	}
	s.items = append(s.items, ds)
	if err := s.Save(); err != nil {
		s.items = s.items[:len(s.items)-1]
		return DataSource{}, err
	}
	return ds, nil
}

// Remove deletes a data source by id or name and writes the file.
func (s *Store) Remove(ref string) (DataSource, error) {
	ds, ok := s.Find(ref)
	if !ok {
		return DataSource{}, &NotFoundError{Ref: ref}
	}
	kept := make([]DataSource, 0, len(s.items))
	for _, item := range s.items {
		if item.ID != ds.ID {
			kept = append(kept, item)
		}
	}
	previous := s.items
	s.items = kept
	if err := s.Save(); err != nil {
		s.items = previous
		return DataSource{}, err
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
		payload.DataSources = make([]DataSource, 0)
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

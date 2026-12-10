package credential

import (
	"os"
	"strings"
)

// Sources reported in Resolved.Source. They mirror the documented priority
// order, so a caller can say which rule won.
const (
	SourceFlag        = "flag"         // --credential on the command line
	SourceDataSource  = "datasource"   // the data source's stored credential
	SourcePasswordEnv = "password_env" // the data source's password_env variable
	SourceDefault     = "default"      // the store's default credential
)

// Request is everything a data source contributes to password resolution.
//
// It is a neutral struct on purpose: the credential layer does not import the
// data source store, and the caller decides which fields to fill.
type Request struct {
	// CredentialRef is the explicit --credential value; it wins over all.
	CredentialRef string
	// DataSourceCredential is the credential name or id stored on the data
	// source.
	DataSourceCredential string
	// PasswordEnv names the environment variable the data source configures.
	PasswordEnv string
	// Username is the data source's own username. When set it wins over the
	// credential's username, because connection coordinates and identity both
	// belong to the more specific side.
	Username string
	// DataSource names the record in error messages.
	DataSource string
}

// Resolved is the password and identity chosen for one connection.
//
// Password is the only field that is secret; it is never written to a file,
// an envelope or an error message by this package.
type Resolved struct {
	Password       string
	Username       string
	CredentialID   string
	CredentialName string
	Source         string
}

// Resolve picks a password using the documented priority: explicit flag, the
// data source's credential, its password_env variable, the default credential,
// then a MissingError.
//
// A configured but unset password_env is a hit that fails: it names the
// variable instead of silently falling through to the default credential, so a
// dead environment variable never turns into a different identity.
func (s *Store) Resolve(req Request, lookup func(string) (string, bool)) (Resolved, error) {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	if ref := strings.TrimSpace(req.CredentialRef); ref != "" {
		return s.resolveEntry(ref, req, SourceFlag)
	}
	if ref := strings.TrimSpace(req.DataSourceCredential); ref != "" {
		return s.resolveEntry(ref, req, SourceDataSource)
	}
	if env := strings.TrimSpace(req.PasswordEnv); env != "" {
		value, ok := lookup(env)
		if !ok {
			return Resolved{}, &MissingError{DataSource: req.DataSource, Env: env}
		}
		return Resolved{Password: value, Username: strings.TrimSpace(req.Username), Source: SourcePasswordEnv}, nil
	}
	if entry, ok := s.Default(); ok {
		return s.resolveEntry(entry.ID, req, SourceDefault)
	}
	return Resolved{}, &MissingError{DataSource: req.DataSource}
}

// resolveEntry decrypts one credential and merges its identity with the data
// source's.
func (s *Store) resolveEntry(ref string, req Request, source string) (Resolved, error) {
	entry, ok := s.Find(ref)
	if !ok {
		if source == SourceFlag {
			return Resolved{}, &NotFoundError{Ref: ref}
		}
		return Resolved{}, &MissingError{DataSource: req.DataSource, Ref: ref}
	}
	password, err := s.Decrypt(entry)
	if err != nil {
		return Resolved{}, err
	}
	username := strings.TrimSpace(req.Username)
	if username == "" {
		username = entry.Username
	}
	return Resolved{
		Password:       password,
		Username:       username,
		CredentialID:   entry.ID,
		CredentialName: entry.Name,
		Source:         source,
	}, nil
}

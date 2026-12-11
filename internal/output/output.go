// Package output owns the CLI's stdout contract: exactly one JSON object per
// run, two-space indented, newline terminated. Commands build values here
// instead of formatting JSON themselves, so the contract lives in one place.
package output

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/eomecon/mink"
)

// Error codes carried in the envelope. They are stable and machine readable;
// agents branch on these, not on messages.
const (
	CodeUsage             = "usage"
	CodeNotFound          = "not_found"
	CodeConflict          = "conflict"
	CodeInvalidArgument   = "invalid_argument"
	CodeStore             = "store_error"
	CodeMissingCredential = "missing_credential"
	CodeCredentialLocked  = "credential_locked"
	CodeCredentialInUse   = "credential_in_use"
	CodeConnect           = "connect_failed"
	CodeSSHTunnel         = mink.CodeSSHTunnelFailed
	CodeStatement         = "statement_failed"
	CodeUpdate            = "update_failed"
	CodeInternal          = "internal"
)

// Error is the failure half of the envelope.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Error lets a command return a coded failure as a Go error.
func (e *Error) Error() string { return e.Code + ": " + e.Message }

// DataSource is the JSON shape of a stored data source. The CLI maps the
// storage record onto it so the store stays free of output concerns.
//
// Path stays third so a SQLite record keeps the exact three-field shape it had
// before connection fields existed; the rest are omitted when empty.
type DataSource struct {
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
	SSH         *DataSourceSSH    `json:"ssh,omitempty"`
}

// DataSourceSSH is the JSON shape of a stored tunnel configuration. It mirrors
// the record field by field and carries only the passphrase variable *name*:
// there is no field for the secret.
type DataSourceSSH struct {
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

// Credential is the JSON shape of a stored credential. It carries metadata
// only: there is no field for the secret and no field for its ciphertext, so a
// list or show run cannot echo either.
type Credential struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Username  string `json:"username,omitempty"`
	Default   bool   `json:"default"`
	KeyID     string `json:"key_id,omitempty"`
	HasSecret bool   `json:"has_secret"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// Envelope is the single JSON object written to stdout.
//
// Version, Results and Skipped are present for statement runs. Data is present
// for the management commands. Error is present exactly when Success is false.
type Envelope struct {
	Success bool           `json:"success"`
	Version int            `json:"version,omitempty"`
	Results []mink.Result  `json:"results,omitempty"`
	Skipped []mink.Skipped `json:"skipped,omitempty"`
	Data    any            `json:"data,omitempty"`
	Error   *Error         `json:"error,omitempty"`
}

// Write encodes one envelope to w: two-space indent, trailing newline, no HTML
// escaping (SQL and JSON snippets stay readable).
func Write(w io.Writer, env Envelope) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(env)
}

// Batch maps a mink.Batch onto the envelope.
func Batch(b mink.Batch) Envelope {
	env := Envelope{
		Success: b.Success,
		Version: b.Version,
		Results: b.Results,
		Skipped: b.Skipped,
	}
	if !b.Success {
		env.Error = batchError(b)
	}
	return env
}

// batchError reports the first failed statement of a batch.
func batchError(b mink.Batch) *Error {
	for i, res := range b.Results {
		if res.Error == nil {
			continue
		}
		code := res.Error.Code
		if code == "" {
			code = CodeStatement
		}
		return &Error{
			Code:    code,
			Message: fmt.Sprintf("statement %d failed: %s", i+1, res.Error.Message),
		}
	}
	for _, sk := range b.Skipped {
		return &Error{Code: CodeStatement, Message: "no statement ran: " + sk.Reason}
	}
	return &Error{Code: CodeStatement, Message: "batch failed"}
}

// Failure builds a failure envelope with no statement detail.
func Failure(code, message string) Envelope {
	return Envelope{Success: false, Error: &Error{Code: code, Message: message}}
}

// Success builds a success envelope carrying command data.
func Success(data any) Envelope {
	return Envelope{Success: true, Data: data}
}

// Run builds the envelope for a statement run that produced a library error
// before any statement could run.
func RunError(code string, err error) Envelope {
	return Failure(code, err.Error())
}

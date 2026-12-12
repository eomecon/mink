// Package cli wires the mink library into the mink command line.
//
// The command line is a thin shell: every command validates its flags, calls
// the library, and hands the result to internal/output. Nothing here formats
// JSON, and nothing here decides an exit code independently of the envelope:
// emit derives both from the same Success field, so they cannot disagree.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/eomecon/mink"
	"github.com/eomecon/mink/internal/credential"
	"github.com/eomecon/mink/internal/datasource"
	"github.com/eomecon/mink/internal/output"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// errReported marks a run whose failure envelope is already on stdout.
var errReported = errors.New("mink: failure already reported")

// usageError is a flag or argument mistake. It is reported as one line plus the
// correct usage, never as a full help page.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

func usagef(format string, args ...any) error {
	return &usageError{msg: fmt.Sprintf(format, args...)}
}

// App holds the streams and store location one CLI run uses. Tests build an App
// directly instead of spawning a process.
type App struct {
	Stdout io.Writer
	Stderr io.Writer
	// Stdin is where --password-stdin reads one line. Empty means os.Stdin.
	Stdin io.Reader
	// Home is the directory holding datasources.json and credentials.json.
	// Empty means the default (~/.mink).
	Home    string
	Version string
	// LookupEnv resolves environment variables such as a data source's
	// PasswordEnv. Empty means os.LookupEnv; tests inject a fake.
	LookupEnv func(string) (string, bool)
	// PromptSecret reads a password without echo when --password-stdin is not
	// given. Empty means the built-in terminal prompt, which refuses to read
	// from a non-terminal so a pipe can never hang waiting for input.
	PromptSecret func() (string, error)
	// ExecutablePath is the binary `mink update` replaces. Empty means
	// os.Executable; tests point it at a temporary file instead of the binary
	// running the test.
	ExecutablePath string
	// HTTPClient carries `mink update`'s region probe and downloads. Empty
	// means http.DefaultClient; tests point it at a fake release server so no
	// test touches the network.
	HTTPClient *http.Client
}

// New returns an App writing to stdout and stderr.
func New(stdout, stderr io.Writer, home string) *App {
	return &App{Stdout: stdout, Stderr: stderr, Stdin: os.Stdin, Home: home, Version: mink.Version, LookupEnv: os.LookupEnv}
}

// Run executes args and returns the process exit code.
func (a *App) Run(args []string) int {
	root := a.root()
	root.SetArgs(args)
	err := root.Execute()
	if err == nil {
		return 0
	}
	if errors.Is(err, errReported) {
		return 1
	}
	code := output.CodeInternal
	message := err.Error()
	var ue *usageError
	var oe *output.Error
	switch {
	case errors.As(err, &ue), isFlagError(err):
		code = output.CodeUsage
	case errors.As(err, &oe):
		code = oe.Code
	case looksLikeUsage(err.Error()):
		code = output.CodeUsage
	}
	// A usage mistake gets one line plus the correct usage, never a help page.
	if code == output.CodeUsage && !strings.Contains(message, "usage:") {
		if cmd, _, findErr := root.Find(args); findErr == nil && cmd != nil {
			message += ". usage: " + cmd.UseLine()
		}
	}
	_ = output.Write(a.Stdout, output.Failure(code, message))
	return 1
}

// isFlagError reports whether err came from pflag while parsing flags.
func isFlagError(err error) bool {
	var notExist *pflag.NotExistError
	var valueRequired *pflag.ValueRequiredError
	var invalidValue *pflag.InvalidValueError
	var invalidSyntax *pflag.InvalidSyntaxError
	return errors.As(err, &notExist) ||
		errors.As(err, &valueRequired) ||
		errors.As(err, &invalidValue) ||
		errors.As(err, &invalidSyntax)
}

// looksLikeUsage catches the errors cobra produces before a command runs.
func looksLikeUsage(msg string) bool {
	for _, prefix := range []string{
		"unknown command", "unknown flag", "unknown shorthand flag",
		"flag needs an argument", "invalid argument", "accepts ",
		"requires at least", "required flag",
	} {
		if strings.HasPrefix(msg, prefix) {
			return true
		}
	}
	return false
}

// emit writes the envelope and reports failure so Run can set the exit code.
func (a *App) emit(env output.Envelope) error {
	if err := output.Write(a.Stdout, env); err != nil {
		return err
	}
	if !env.Success {
		return errReported
	}
	return nil
}

// fail writes a coded failure envelope.
func (a *App) fail(code, message string) error {
	return a.emit(output.Failure(code, message))
}

// ctx is the context for one run. v1 has no timeout flag: agents decide their
// own deadline by killing the process.
func (a *App) ctx() context.Context { return context.Background() }

// storePath resolves the datasources.json location.
func (a *App) storePath() (string, error) {
	if a.Home != "" {
		return filepath.Join(a.Home, datasource.FileName), nil
	}
	return datasource.DefaultPath()
}

// store loads the data source store.
func (a *App) store() (*datasource.Store, error) {
	path, err := a.storePath()
	if err != nil {
		return nil, err
	}
	return datasource.Load(path)
}

// credentialPath resolves the credentials.json location.
func (a *App) credentialPath() (string, error) {
	if a.Home != "" {
		return filepath.Join(a.Home, credential.FileName), nil
	}
	path, err := credential.DefaultPath()
	if err != nil {
		return "", err
	}
	return path, nil
}

// credentialStore loads the credential store.
func (a *App) credentialStore() (*credential.Store, error) {
	path, err := a.credentialPath()
	if err != nil {
		return nil, err
	}
	return credential.Load(path)
}

// stdin is where commands that read a pipe get their input.
func (a *App) stdin() io.Reader {
	if a.Stdin != nil {
		return a.Stdin
	}
	return os.Stdin
}

// root builds the command tree.
func (a *App) root() *cobra.Command {
	root := &cobra.Command{
		Use:   "mink",
		Short: "Agent-first SQL CLI: one JSON object per run",
		Long: `mink runs SQL against a saved data source and prints exactly one JSON object on
stdout. Progress, warnings and hints go to stderr, so a caller can pipe stdout
straight into a JSON parser.

SQLite files, ClickHouse, SQL Server and Azure SQL, the MySQL protocol family,
the PostgreSQL protocol family and document engines that answer per statement
are supported. ` + "`datasource`" + ` manages saved data sources, ` + "`credential`" + ` manages
encrypted passwords, ` + "`sql execute`" + ` runs statements in order and stops at the first
failure.`,
		Example: `  mink version
  mink datasource add --name local --type sqlite --path ./app.db
  mink credential add --name prod-app --username app --password-stdin --default
  mink datasource add --name app --type mysql --host 127.0.0.1 --username app --credential prod-app --database app
  mink sql execute --datasource local --command 'select 1 as id'`,
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	// A plain bool help flag keeps the usage line readable; cobra's built-in one
	// renders as --help[=true|false], which reads like an optional argument.
	root.PersistentFlags().BoolP("help", "h", false, "show help for mink or one of its commands")
	// JSON is the only output format, so --json is accepted everywhere as a
	// no-op: an agent that learned the flag on one command must not hit an
	// unknown-flag error on the next.
	root.PersistentFlags().Bool("json", false, "emit JSON (always on; accepted for compatibility)")
	root.SetOut(a.Stdout)
	root.SetErr(a.Stderr)
	root.CompletionOptions.DisableDefaultCmd = true
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return usagef("%s", err.Error())
	})

	root.AddCommand(a.datasourceCmd(), a.credentialCmd(), a.sqlCmd(), a.updateCmd(), a.versionCmd())
	return root
}

// enumFlag is a pflag.Value that pins a flag to a closed set of values, so the
// error message lists the same enum the help text documents.
type enumFlag struct {
	value   string
	label   string
	allowed []string
	aliases map[string]string
}

func newEnumFlag(label, def string, allowed []string, aliases map[string]string) *enumFlag {
	return &enumFlag{value: def, label: label, allowed: allowed, aliases: aliases}
}

// String implements pflag.Value.
func (f *enumFlag) String() string { return f.value }

// Type implements pflag.Value.
func (f *enumFlag) Type() string { return f.label }

// Set implements pflag.Value.
func (f *enumFlag) Set(raw string) error {
	v := strings.ToLower(strings.TrimSpace(raw))
	if canonical, ok := f.aliases[v]; ok {
		f.value = canonical
		return nil
	}
	for _, item := range f.allowed {
		if item == v {
			f.value = v
			return nil
		}
	}
	names := append(append([]string{}, f.allowed...), sortedKeys(f.aliases)...)
	return fmt.Errorf("must be one of: %s", strings.Join(names, ", "))
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

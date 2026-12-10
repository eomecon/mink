package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/eomecon/mink"
	"github.com/eomecon/mink/internal/credential"
	"github.com/eomecon/mink/internal/datasource"
	"github.com/eomecon/mink/internal/output"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// One-line usages, reused by error messages so a missing argument still tells
// the caller exactly what to type.
const (
	usageCredentialAdd    = `mink credential add --name <name> [--username <user>] [--password-stdin] [--default]`
	usageCredentialRef    = `mink credential %s <name|id>`
	usageCredentialRename = `mink credential rename <old> <new>`
	usageCredentialTarget = `mink credential add|list|show|set-default|rename|remove|test|import-env`
)

// toCredentialOutput converts a stored credential into its metadata-only JSON
// shape. The secret has no field there, so no command can echo it.
func toCredentialOutput(entry credential.Entry) output.Credential {
	view := output.Credential{
		ID:        entry.ID,
		Name:      entry.Name,
		Username:  entry.Username,
		Default:   entry.Default,
		HasSecret: !entry.Secret.Empty(),
		CreatedAt: entry.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt: entry.UpdatedAt.UTC().Format(time.RFC3339),
	}
	if view.HasSecret {
		view.KeyID = entry.Secret.KeyID
	}
	return view
}

// failCredential maps a typed credential failure onto its envelope code.
func (a *App) failCredential(err error) error {
	var locked *credential.LockedError
	var inUse *credential.InUseError
	var missing *credential.MissingError
	var notFound *credential.NotFoundError
	var exists *credential.ExistsError
	var invalid *credential.InvalidError
	var storeErr *credential.StoreError
	switch {
	case errors.As(err, &locked):
		return a.fail(output.CodeCredentialLocked, locked.Error())
	case errors.As(err, &inUse):
		return a.fail(output.CodeCredentialInUse, inUse.Error())
	case errors.As(err, &missing):
		return a.fail(output.CodeMissingCredential, missing.Error())
	case errors.As(err, &notFound):
		return a.fail(output.CodeNotFound, notFound.Error())
	case errors.As(err, &exists):
		return a.fail(output.CodeConflict, exists.Error())
	case errors.As(err, &invalid):
		return a.fail(output.CodeInvalidArgument, invalid.Error())
	case errors.As(err, &storeErr):
		return a.fail(output.CodeStore, storeErr.Error())
	default:
		return a.fail(output.CodeInternal, err.Error())
	}
}

func (a *App) credentialCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "credential",
		Short: "Store encrypted passwords and pick a default one",
		Long: `Credentials live in ~/.mink/credentials.json (mode 0600, directory 0700). Each
one has a unique name, an optional username and an AES-256-GCM encrypted
password; the plaintext is never part of the file.

The master key is 32 random bytes in ~/.mink/key (mode 0600), created when the
first password is written. MINK_MASTER_KEY, base64 of 32 bytes, takes precedence
over that file and is the headless/CI path. A different or missing key cannot
decrypt existing records: commands report code=credential_locked and leave the
file untouched.

Back up ~/.mink/key together with ~/.mink/credentials.json. There is no system
keychain integration in this version.`,
		Example: `  mink credential add --name prod-app --username app --password-stdin --default
  mink credential list
  mink credential test prod-app`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return usagef("missing subcommand. usage: " + usageCredentialTarget)
		},
	}
	cmd.AddCommand(
		a.credentialAddCmd(),
		a.credentialListCmd(),
		a.credentialShowCmd(),
		a.credentialSetDefaultCmd(),
		a.credentialRenameCmd(),
		a.credentialRemoveCmd(),
		a.credentialTestCmd(),
		a.credentialImportEnvCmd(),
	)
	return cmd
}

func (a *App) credentialAddCmd() *cobra.Command {
	var (
		name        string
		username    string
		fromStdin   bool
		makeDefault bool
	)
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Store an encrypted password",
		Long: `Store a password under a unique name.

The password is read from stdin with --password-stdin (one line), or from a
hidden terminal prompt when stdin is a terminal. There is deliberately no
--password flag: argv is visible to other processes and lands in shell history.

A credential may carry only a username (omit the password input), which keeps
--password-env as the password source while the identity is shared.`,
		Example: `  printf '%s\n' "$PASSWORD" | mink credential add --name prod-app --username app --password-stdin
  mink credential add --name prod-app --default
  mink credential add --name ci-app --username app --password-stdin`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if strings.TrimSpace(name) == "" {
				return usagef("--name is required. usage: " + usageCredentialAdd)
			}
			password, err := a.readCredentialPassword(fromStdin)
			if err != nil {
				return err
			}
			store, err := a.credentialStore()
			if err != nil {
				return a.failCredential(err)
			}
			entry, err := store.Add(name, username, password, makeDefault)
			if err != nil {
				return a.failCredential(err)
			}
			return a.emit(output.Success(map[string]any{"credential": toCredentialOutput(entry)}))
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "credential name, unique (required)")
	cmd.Flags().StringVar(&username, "username", "", "user name stored with the credential (optional)")
	cmd.Flags().BoolVar(&fromStdin, "password-stdin", false, "read the password from one line on stdin")
	cmd.Flags().BoolVar(&makeDefault, "default", false, "make this the fallback credential for data sources without one")
	return cmd
}

func (a *App) credentialListCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List credentials without secrets",
		Example: `  mink credential list`,
		Args:    cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			store, err := a.credentialStore()
			if err != nil {
				return a.failCredential(err)
			}
			items := store.List()
			data := struct {
				Credentials []output.Credential `json:"credentials"`
				Count       int                 `json:"count"`
			}{Credentials: make([]output.Credential, 0, len(items)), Count: len(items)}
			for _, item := range items {
				data.Credentials = append(data.Credentials, toCredentialOutput(item))
			}
			return a.emit(output.Success(data))
		},
	}
	cmd.Flags().Bool("json", true, "JSON is the only output format; accepted so scripts can pass --json")
	return cmd
}

func (a *App) credentialShowCmd() *cobra.Command {
	const use = "show"
	cmd := &cobra.Command{
		Use:     use + " <name|id>",
		Short:   "Show one credential's metadata",
		Example: `  mink credential show prod-app`,
		Args: func(_ *cobra.Command, args []string) error {
			return requireCredentialRef(use, args)
		},
		RunE: func(_ *cobra.Command, args []string) error {
			store, err := a.credentialStore()
			if err != nil {
				return a.failCredential(err)
			}
			entry, ok := store.Find(args[0])
			if !ok {
				return a.failCredential(&credential.NotFoundError{Ref: args[0]})
			}
			return a.emit(output.Success(map[string]any{"credential": toCredentialOutput(entry)}))
		},
	}
	cmd.Flags().Bool("json", true, "JSON is the only output format; accepted so scripts can pass --json")
	return cmd
}

func (a *App) credentialSetDefaultCmd() *cobra.Command {
	const use = "set-default"
	return &cobra.Command{
		Use:     use + " <name|id>",
		Short:   "Make one credential the fallback",
		Long:    "Make one credential the fallback for data sources that name none. The previous default is cleared, so the store holds at most one.",
		Example: `  mink credential set-default prod-app`,
		Args: func(_ *cobra.Command, args []string) error {
			return requireCredentialRef(use, args)
		},
		RunE: func(_ *cobra.Command, args []string) error {
			store, err := a.credentialStore()
			if err != nil {
				return a.failCredential(err)
			}
			entry, err := store.SetDefault(args[0])
			if err != nil {
				return a.failCredential(err)
			}
			return a.emit(output.Success(map[string]any{"credential": toCredentialOutput(entry)}))
		},
	}
}

func (a *App) credentialRenameCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rename <old> <new>",
		Short: "Rename a credential and its data source references",
		Long: `Rename a credential. The secret is untouched (the AAD binds the id, not the
name), and data sources pointing at the old name are updated in the same run.`,
		Example: `  mink credential rename prod-app prod-app-2026`,
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) == 2 && strings.TrimSpace(args[0]) != "" && strings.TrimSpace(args[1]) != "" {
				return nil
			}
			return usagef("exactly two names are required. usage: " + usageCredentialRename)
		},
		RunE: func(_ *cobra.Command, args []string) error {
			creds, err := a.credentialStore()
			if err != nil {
				return a.failCredential(err)
			}
			previous, ok := creds.Find(args[0])
			if !ok {
				return a.failCredential(&credential.NotFoundError{Ref: args[0]})
			}
			entry, err := creds.Rename(args[0], args[1])
			if err != nil {
				return a.failCredential(err)
			}
			refs, err := a.repointDataSources(previous, entry)
			if err != nil {
				return a.fail(output.CodeStore, err.Error())
			}
			return a.emit(output.Success(map[string]any{
				"credential":  toCredentialOutput(entry),
				"datasources": refs,
			}))
		},
	}
}

func (a *App) credentialRemoveCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "remove <name|id>",
		Short: "Remove a credential",
		Long: `Remove a credential. When a data source still references it the command is
refused with code=credential_in_use and the referring data source names; pass
--force to remove it anyway (the data source then fails to resolve its
password until it is re-pointed).`,
		Example: `  mink credential remove prod-app
  mink credential remove prod-app --force`,
		Args: func(_ *cobra.Command, args []string) error {
			return requireCredentialRef("remove", args)
		},
		RunE: func(_ *cobra.Command, args []string) error {
			store, err := a.credentialStore()
			if err != nil {
				return a.failCredential(err)
			}
			entry, ok := store.Find(args[0])
			if !ok {
				return a.failCredential(&credential.NotFoundError{Ref: args[0]})
			}
			refs, err := a.credentialReferences(entry)
			if err != nil {
				return a.fail(output.CodeStore, err.Error())
			}
			if len(refs) > 0 && !force {
				return a.failCredential(&credential.InUseError{Name: entry.Name, DataSources: refs})
			}
			removed, err := store.Remove(entry.ID)
			if err != nil {
				return a.failCredential(err)
			}
			data := struct {
				Removed      output.Credential `json:"removed"`
				ReferencedBy []string          `json:"referenced_by,omitempty"`
			}{Removed: toCredentialOutput(removed), ReferencedBy: refs}
			return a.emit(output.Success(data))
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "remove even when data sources still reference it")
	return cmd
}

func (a *App) credentialTestCmd() *cobra.Command {
	var datasourceRef string
	cmd := &cobra.Command{
		Use:   "test <name|id> [--datasource <name|uuid>]",
		Short: "Decrypt a credential, optionally by connecting",
		Long: `Decrypt the credential once, which proves the master key matches. With
--datasource, open that data source with this credential and run "select 1":
the password travels through the normal resolution path, so a failure names its
actual cause (missing key, wrong server, bad password).`,
		Example: `  mink credential test prod-app
  mink credential test prod-app --datasource app`,
		Args: func(_ *cobra.Command, args []string) error {
			return requireCredentialRef("test", args)
		},
		RunE: func(_ *cobra.Command, args []string) error {
			store, err := a.credentialStore()
			if err != nil {
				return a.failCredential(err)
			}
			entry, ok := store.Find(args[0])
			if !ok {
				return a.failCredential(&credential.NotFoundError{Ref: args[0]})
			}
			if _, err := store.Decrypt(entry); err != nil {
				return a.failCredential(err)
			}
			data := map[string]any{
				"credential":      toCredentialOutput(entry),
				"secret_readable": !entry.Secret.Empty(),
			}
			if strings.TrimSpace(datasourceRef) == "" {
				return a.emit(output.Success(data))
			}

			ref := strings.TrimSpace(datasourceRef)
			dsStore, err := a.store()
			if err != nil {
				return a.fail(output.CodeStore, err.Error())
			}
			ds, ok := dsStore.Find(ref)
			if !ok {
				return a.fail(output.CodeNotFound, fmt.Sprintf("datasource %q not found", ref))
			}
			spec, err := a.openSpec(ds, entry.Name)
			if err != nil {
				return a.failOpen(ds, err)
			}
			ctx := a.ctx()
			start := time.Now()
			conn, err := mink.Open(ctx, spec)
			if err != nil {
				return a.fail(output.CodeConnect, fmt.Sprintf("datasource %q: %v", ds.Name, err))
			}
			defer conn.Close()
			batch, err := conn.Exec(ctx, []mink.Stmt{{SQL: "select 1"}}, mink.Opts{})
			if err != nil {
				return a.fail(output.CodeConnect, fmt.Sprintf("datasource %q: %v", ds.Name, err))
			}
			if !batch.Success {
				return a.fail(output.CodeConnect, fmt.Sprintf("datasource %q: %s", ds.Name, batch.Results[0].Error.Message))
			}
			data["datasource"] = toOutput(ds)
			data["connected"] = true
			data["latency_ms"] = time.Since(start).Milliseconds()
			return a.emit(output.Success(data))
		},
	}
	cmd.Flags().StringVar(&datasourceRef, "datasource", "", "data source to open with this credential")
	return cmd
}

func (a *App) credentialImportEnvCmd() *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:   "import-env <datasource> [--name <name>]",
		Short: "Move a data source's password_env value into a credential",
		Long: `Read a data source's password_env variable once, store the value as a new
encrypted credential, and point the data source at it. The password_env name
stays on the record for documentation, but the credential now wins.

The credential is named after the data source unless --name is given.`,
		Example: `  export APP_DB_PASSWORD='...'
  mink credential import-env app
  mink credential import-env app --name prod-app`,
		Args: func(_ *cobra.Command, args []string) error {
			return requireOneRef("import-env", args)
		},
		RunE: func(_ *cobra.Command, args []string) error {
			dsStore, err := a.store()
			if err != nil {
				return a.fail(output.CodeStore, err.Error())
			}
			ref := strings.TrimSpace(args[0])
			ds, ok := dsStore.Find(ref)
			if !ok {
				return a.fail(output.CodeNotFound, fmt.Sprintf("datasource %q not found", ref))
			}
			env := strings.TrimSpace(ds.PasswordEnv)
			if env == "" {
				return a.fail(output.CodeInvalidArgument, fmt.Sprintf("datasource %q has no password_env to import; create a credential with \"mink credential add\" and attach it with --credential", ds.Name))
			}
			value, ok := a.lookupEnv(env)
			if !ok || value == "" {
				return a.fail(output.CodeMissingCredential, fmt.Sprintf("datasource %q: environment variable %s is not set", ds.Name, env))
			}
			credName := strings.TrimSpace(name)
			if credName == "" {
				credName = ds.Name
			}
			creds, err := a.credentialStore()
			if err != nil {
				return a.failCredential(err)
			}
			entry, err := creds.Add(credName, ds.Username, value, false)
			if err != nil {
				return a.failCredential(err)
			}
			ds.Credential = entry.Name
			updated, err := dsStore.Update(ds)
			if err != nil {
				// The switch failed, so drop the new credential instead of
				// leaving an orphan the user did not ask for.
				_, _ = creds.Remove(entry.ID)
				var invalid *datasource.InvalidError
				var exists *datasource.ExistsError
				switch {
				case errors.As(err, &invalid):
					return a.fail(output.CodeInvalidArgument, err.Error())
				case errors.As(err, &exists):
					return a.fail(output.CodeConflict, err.Error())
				default:
					return a.fail(output.CodeStore, err.Error())
				}
			}
			return a.emit(output.Success(map[string]any{
				"credential": toCredentialOutput(entry),
				"datasource": toOutput(updated),
			}))
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "credential name (default: the data source name)")
	return cmd
}

// credentialReferences lists the data sources that point at entry, by name or
// by id, sorted as the data source store lists them.
func (a *App) credentialReferences(entry credential.Entry) ([]string, error) {
	store, err := a.store()
	if err != nil {
		return nil, err
	}
	refs := make([]string, 0)
	for _, ds := range store.List() {
		if ds.Credential == entry.Name || ds.Credential == entry.ID {
			refs = append(refs, ds.Name)
		}
	}
	return refs, nil
}

// repointDataSources rewrites references to the old credential name after a
// rename, so a rename does not strand data sources on a name that is gone.
func (a *App) repointDataSources(previous, current credential.Entry) ([]string, error) {
	store, err := a.store()
	if err != nil {
		return nil, err
	}
	refs := make([]string, 0)
	for _, ds := range store.List() {
		if ds.Credential != previous.Name && ds.Credential != previous.ID {
			continue
		}
		ds.Credential = current.Name
		updated, err := store.Update(ds)
		if err != nil {
			return refs, err
		}
		refs = append(refs, updated.Name)
	}
	return refs, nil
}

// readCredentialPassword gets a password without ever taking it from argv.
func (a *App) readCredentialPassword(fromStdin bool) (string, error) {
	if fromStdin {
		line, err := readPasswordLine(a.stdin())
		if err != nil {
			return "", err
		}
		if line == "" {
			return "", &credential.InvalidError{Msg: "no password on stdin"}
		}
		return line, nil
	}
	if a.PromptSecret != nil {
		return a.PromptSecret()
	}
	return a.promptHidden()
}

// promptHidden reads a password from the terminal with echo disabled. A
// non-terminal stdin is refused so a pipe can never hang waiting for input.
func (a *App) promptHidden() (string, error) {
	f, ok := a.stdin().(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return "", usagef("stdin is not a terminal; use --password-stdin. usage: " + usageCredentialAdd)
	}
	fmt.Fprint(a.Stderr, "password: ")
	raw, err := term.ReadPassword(int(f.Fd()))
	fmt.Fprintln(a.Stderr)
	if err != nil {
		return "", fmt.Errorf("read password: %w", err)
	}
	return string(raw), nil
}

// readPasswordLine reads exactly one line; only line terminators are trimmed so
// a password may contain spaces.
func readPasswordLine(r io.Reader) (string, error) {
	reader := bufio.NewReader(r)
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read stdin: %w", err)
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// requireCredentialRef validates a single <name|id> argument.
func requireCredentialRef(sub string, args []string) error {
	if len(args) == 1 && strings.TrimSpace(args[0]) != "" {
		return nil
	}
	return usagef("exactly one <name|id> is required. usage: %s", fmt.Sprintf(usageCredentialRef, sub))
}

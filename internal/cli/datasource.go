package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/eomecon/mink"
	"github.com/eomecon/mink/internal/credential"
	"github.com/eomecon/mink/internal/datasource"
	"github.com/eomecon/mink/internal/output"

	"github.com/spf13/cobra"
)

// One-line usages, reused by error messages so a missing flag still tells the
// caller exactly what to type.
const (
	usageDatasourceAdd    = `mink datasource add --name <name> --type <type> --path <file|:memory:>` + "\n" + `  mink datasource add --name <name> --type <type> --host <host> [--port <n>] [--username <user>] [--credential <name|id> | --password-env <ENV>] [--database <db>] [--tls <mode>] [--ssh <alias> | --ssh-host <host>] [--property <key=value> ...]`
	usageDatasourceList   = `mink datasource list`
	usageDatasourceRef    = `mink datasource %s <name|uuid>`
	usageDatasourceTarget = `mink datasource add|list|show|remove|test`
)

// toOutput converts a stored record into its JSON shape.
func toOutput(ds datasource.Spec) output.DataSource {
	out := output.DataSource{
		ID:          ds.ID,
		Name:        ds.Name,
		Type:        ds.Type,
		Path:        ds.Path,
		Host:        ds.Host,
		Port:        ds.Port,
		Username:    ds.Username,
		PasswordEnv: ds.PasswordEnv,
		Credential:  ds.Credential,
		Database:    ds.Database,
		TLS:         ds.TLS,
		Props:       ds.Props,
	}
	if ds.SSH != nil {
		out.SSH = &output.DataSourceSSH{
			Alias:         ds.SSH.Alias,
			Host:          ds.SSH.Host,
			Port:          ds.SSH.Port,
			User:          ds.SSH.User,
			IdentityFile:  ds.SSH.IdentityFile,
			PassphraseEnv: ds.SSH.PassphraseEnv,
			Auth:          ds.SSH.Auth,
			HostKeyCheck:  ds.SSH.HostKeyCheck,
			ProxyJump:     ds.SSH.ProxyJump,
		}
	}
	return out
}

// lookupEnv resolves an environment variable, letting tests inject a fake.
func (a *App) lookupEnv(name string) (string, bool) {
	if a.LookupEnv != nil {
		return a.LookupEnv(name)
	}
	return os.LookupEnv(name)
}

// openSpec maps a stored record onto a library Spec. The password is resolved
// by the credential layer from the explicit reference, the data source's
// credential, its password environment variable or the default credential — in
// that order — and never stored or echoed.
func (a *App) openSpec(ds datasource.Spec, credentialRef string) (mink.Spec, error) {
	typ, ok := datasource.LookupType(ds.Type)
	if !ok {
		return mink.Spec{}, &datasource.InvalidError{Msg: fmt.Sprintf("unknown data source type %q", ds.Type)}
	}
	spec := mink.Spec{
		Driver:   typ.Driver,
		DSN:      ds.Path,
		Path:     ds.Path,
		Host:     ds.Host,
		Port:     ds.Port,
		Username: ds.Username,
		Database: ds.Database,
		TLS:      ds.TLS,
		Props:    ds.Props,
	}
	if ds.SSH != nil {
		spec.SSH = &mink.SSH{
			Alias:         ds.SSH.Alias,
			Host:          ds.SSH.Host,
			Port:          ds.SSH.Port,
			User:          ds.SSH.User,
			IdentityFile:  ds.SSH.IdentityFile,
			PassphraseEnv: ds.SSH.PassphraseEnv,
			Auth:          ds.SSH.Auth,
			HostKeyCheck:  ds.SSH.HostKeyCheck,
			ProxyJump:     ds.SSH.ProxyJump,
		}
	}
	if typ.Kind == datasource.KindNetwork {
		store, err := a.credentialStore()
		if err != nil {
			return mink.Spec{}, err
		}
		resolved, err := store.Resolve(credential.Request{
			CredentialRef:        credentialRef,
			DataSourceCredential: ds.Credential,
			PasswordEnv:          ds.PasswordEnv,
			Username:             ds.Username,
			DataSource:           ds.Name,
		}, a.lookupEnv)
		if err != nil {
			// A type whose server may accept anonymous connections (Redis) with
			// nothing configured at all resolves to an empty password instead of
			// missing_credential. A configured-but-broken reference or unset
			// password_env still fails, so configuration errors never silently
			// become anonymous access.
			var missing *credential.MissingError
			if typ.AllowAnonymous && errors.As(err, &missing) && missing.Ref == "" && missing.Env == "" {
				resolved = credential.Resolved{}
			} else {
				return mink.Spec{}, err
			}
		}
		spec.Password = resolved.Password
		if spec.Username == "" {
			spec.Username = resolved.Username
		}
		if spec.SSH != nil && spec.SSH.PassphraseEnv != "" {
			// The record keeps the variable name; the value is read here and
			// handed to the tunnel layer, never stored or echoed.
			value, ok := a.lookupEnv(spec.SSH.PassphraseEnv)
			if !ok {
				return mink.Spec{}, &datasource.CredentialError{Name: ds.Name, Env: spec.SSH.PassphraseEnv}
			}
			spec.SSH.Secret = value
		}
	}
	return spec, nil
}

// warnTunnel writes the one-line warning a disabled host key check deserves.
// The library never prints; the CLI owns stderr.
func (a *App) warnTunnel(ds datasource.Spec) {
	if ds.SSH == nil || !strings.EqualFold(strings.TrimSpace(ds.SSH.HostKeyCheck), "none") {
		return
	}
	fmt.Fprintf(a.Stderr, "mink: warning: datasource %q does not verify the SSH host key (--ssh-host-key none)\n", ds.Name)
}

// failConnect reports an open failure, keeping a tunnel stage separate from a
// generic driver connect failure.
func (a *App) failConnect(ds datasource.Spec, err error) error {
	var tunnel *mink.SSHTunnelError
	if errors.As(err, &tunnel) {
		return a.fail(output.CodeSSHTunnel, fmt.Sprintf("datasource %q: %v", ds.Name, err))
	}
	return a.fail(output.CodeConnect, fmt.Sprintf("datasource %q: %v", ds.Name, err))
}

// failOpen reports a failure that happened before or while opening a data
// source, with the code that matches its cause.
func (a *App) failOpen(ds datasource.Spec, err error) error {
	var locked *credential.LockedError
	if errors.As(err, &locked) {
		return a.fail(output.CodeCredentialLocked, locked.Error())
	}
	var credMissing *credential.MissingError
	if errors.As(err, &credMissing) {
		return a.fail(output.CodeMissingCredential, credMissing.Error())
	}
	var credNotFound *credential.NotFoundError
	if errors.As(err, &credNotFound) {
		return a.fail(output.CodeNotFound, credNotFound.Error())
	}
	var storeErr *credential.StoreError
	if errors.As(err, &storeErr) {
		return a.fail(output.CodeStore, storeErr.Error())
	}
	var missing *datasource.CredentialError
	if errors.As(err, &missing) {
		return a.fail(output.CodeMissingCredential, missing.Error())
	}
	var invalid *datasource.InvalidError
	if errors.As(err, &invalid) {
		return a.fail(output.CodeInvalidArgument, invalid.Error())
	}
	return a.fail(output.CodeConnect, fmt.Sprintf("datasource %q: %v", ds.Name, err))
}

func (a *App) datasourceCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "datasource",
		Short: "Add, list, show, remove and test saved data sources",
		Long: `Data sources live in ~/.mink/datasources.json (mode 0600).

A data source is referenced by name or by its id. It never stores a password:
either --credential names a saved credential (see "mink credential --help"), or
--password-env names the environment variable that holds the password. The
value is read at connect time.`,

		Example: `  mink datasource list
  mink datasource show local
  mink datasource test local`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return usagef("missing subcommand. usage: " + usageDatasourceTarget)
		},
	}
	cmd.AddCommand(
		a.datasourceAddCmd(),
		a.datasourceListCmd(),
		a.datasourceShowCmd(),
		a.datasourceRemoveCmd(),
		a.datasourceTestCmd(),
	)
	return cmd
}

func (a *App) datasourceAddCmd() *cobra.Command {
	var (
		name          string
		path          string
		host          string
		username      string
		passwordEnv   string
		credentialRef string
		database      string
		tlsMode       string
		port          int
		props         []string
		sshAlias      string
		sshHost       string
		sshPort       int
		sshUser       string
		sshIdentity   string
		sshPassEnv    string
		sshProxyJump  string
	)
	typ := newEnumFlag("type", "sqlite", datasource.TypeNames(), nil)
	sshAuth := newEnumFlag("string", "", []string{mink.SSHAuthKey, mink.SSHAuthAgent, mink.SSHAuthPassword}, nil)
	sshHostKey := newEnumFlag("string", "", []string{mink.SSHHostKeyKnownHosts, mink.SSHHostKeyNone}, nil)
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Save a data source",
		Long: `Save a data source under a unique name.

File types (sqlite, sqlite3) need --path; relative paths are resolved to
absolute ones so later runs from another directory still reach the same file.
Network types (the MySQL and PostgreSQL protocol families, SQL Server and
Azure SQL, ClickHouse and document engines that answer per statement) need
--host and take --port,
--username, --credential, --password-env, --database, --tls, --ssh-* and
--property. A namespaced engine writes both names into --database as ns/db.

A jump host is described either by --ssh <alias>, which reuses the HostName,
Port, User, IdentityFile and ProxyJump of a ~/.ssh/config Host block, or by the
explicit --ssh-* fields. Explicit fields override the alias one by one. The SSH
password or key passphrase is never accepted on the command line: --ssh-passphrase-env
names an environment variable that is read only when connecting.

The password itself is never accepted on the command line: --credential names a
saved credential, and --password-env names an environment variable. Both are
read only when connecting.`,
		Example: `  mink datasource add --name local --type sqlite --path ./app.db
  mink datasource add --name scratch --path :memory:
  mink credential add --name prod-app --username app --password-stdin --default
  mink datasource add --name app --type mysql --host 127.0.0.1 --username app --credential «redacted-secret» --database app
  mink datasource add --name tidb --type tidb --host tidb.internal --password-env TIDB_PASSWORD --tls skip-verify
  mink datasource add --name pg --type postgres --host pg.internal --username app --password-env PG_PASSWORD --database app --tls verify-full
  mink datasource add --name prod --type mysql --host db.internal --username app --credential prod-app --ssh prod-bastion --tls verify-full`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if strings.TrimSpace(name) == "" {
				return usagef("--name is required. usage: " + usageDatasourceAdd)
			}
			spec := datasource.Spec{
				Name:        name,
				Type:        typ.String(),
				Host:        host,
				Port:        port,
				Username:    username,
				PasswordEnv: passwordEnv,
				Credential:  credentialRef,
				Database:    database,
				TLS:         tlsMode,
			}
			if sshAlias != "" || sshHost != "" || sshPort != 0 || sshUser != "" ||
				sshIdentity != "" || sshPassEnv != "" || sshAuth.String() != "" ||
				sshHostKey.String() != "" || sshProxyJump != "" {
				spec.SSH = &datasource.SSH{
					Alias:         sshAlias,
					Host:          sshHost,
					Port:          sshPort,
					User:          sshUser,
					IdentityFile:  sshIdentity,
					PassphraseEnv: sshPassEnv,
					Auth:          sshAuth.String(),
					HostKeyCheck:  sshHostKey.String(),
					ProxyJump:     sshProxyJump,
				}
			}
			if strings.TrimSpace(path) != "" {
				resolved, err := normalizePath(path)
				if err != nil {
					return a.fail(output.CodeInvalidArgument, err.Error())
				}
				spec.Path = resolved
			}
			parsed, err := parseProperties(props)
			if err != nil {
				return err
			}
			spec.Props = parsed

			// Fail on a typo here instead of at connect time; the check reads
			// metadata only, so a locked store still stores the reference.
			if ref := strings.TrimSpace(credentialRef); ref != "" {
				creds, err := a.credentialStore()
				if err != nil {
					return a.failCredential(err)
				}
				if _, ok := creds.Find(ref); !ok {
					return a.fail(output.CodeNotFound, fmt.Sprintf("credential %q not found: create it with \"mink credential add --name <name> --password-stdin\"", ref))
				}
			}

			store, err := a.store()
			if err != nil {
				return a.fail(output.CodeStore, err.Error())
			}
			ds, err := store.Add(spec)
			if err != nil {
				var exists *datasource.ExistsError
				var invalid *datasource.InvalidError
				switch {
				case errors.As(err, &exists):
					return a.fail(output.CodeConflict, err.Error())
				case errors.As(err, &invalid):
					return a.fail(output.CodeInvalidArgument, err.Error())
				default:
					return a.fail(output.CodeStore, err.Error())
				}
			}
			a.warnTunnel(ds)
			return a.emit(output.Success(map[string]any{"datasource": toOutput(ds)}))
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "data source name, unique (required)")
	cmd.Flags().Var(typ, "type", "data source type, one of: "+datasource.TypeHelp())
	cmd.Flags().StringVar(&path, "path", "", "file path or :memory: (file types, required)")
	cmd.Flags().StringVar(&host, "host", "", "server host (network types, required)")
	cmd.Flags().IntVar(&port, "port", 0, "server port (default: the type's default port)")
	cmd.Flags().StringVar(&username, "username", "", "user name (network types)")
	cmd.Flags().StringVar(&credentialRef, "credential", "", "saved credential name or id; the password itself is never stored")
	cmd.Flags().StringVar(&passwordEnv, "password-env", "", "environment variable that holds the password; the password itself is never stored")
	cmd.Flags().StringVar(&database, "database", "", "database (schema) name; a namespaced engine takes it as ns/db, and only db means the engine's default namespace")
	cmd.Flags().StringVar(&tlsMode, "tls", "", "TLS mode, one of: "+strings.Join(mink.TLSModes(), ", ")+" (default "+mink.DefaultTLS+")")
	cmd.Flags().StringVar(&sshAlias, "ssh", "", "ssh config Host alias; when set, HostName/Port/User/IdentityFile/ProxyJump come from it")
	cmd.Flags().StringVar(&sshHost, "ssh-host", "", "jump host name or address; overrides the alias HostName")
	cmd.Flags().IntVar(&sshPort, "ssh-port", 0, "jump host SSH port (default 22; an ssh config alias's Port wins when this is unset)")
	cmd.Flags().StringVar(&sshUser, "ssh-user", "", "jump host user; overrides the alias User")
	cmd.Flags().StringVar(&sshIdentity, "ssh-identity", "", "private key file; overrides the alias IdentityFile")
	cmd.Flags().StringVar(&sshPassEnv, "ssh-passphrase-env", "", "environment variable that holds the key passphrase or SSH password; the value itself is never stored")
	cmd.Flags().Var(sshAuth, "ssh-auth", "SSH auth method, one of: key, agent, password (default key)")
	cmd.Flags().Var(sshHostKey, "ssh-host-key", "SSH host key policy, one of: known_hosts, none (default known_hosts; none is unsafe)")
	cmd.Flags().StringVar(&sshProxyJump, "ssh-proxy-jump", "", "ProxyJump chain, [user@]host[:port][,...]; overrides the alias ProxyJump")
	cmd.Flags().StringArrayVar(&props, "property", nil, "extra driver parameter, key=value, repeatable")
	return cmd
}

// parseProperties turns repeated key=value flags into a map.
func parseProperties(raw []string) (map[string]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(raw))
	for _, item := range raw {
		key, value, ok := strings.Cut(item, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" {
			return nil, usagef("--property %q must be key=value. usage: %s", item, usageDatasourceAdd)
		}
		out[key] = strings.TrimSpace(value)
	}
	return out, nil
}

func (a *App) datasourceListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Short:   "List saved data sources",
		Example: `  mink datasource list`,
		Args:    cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			store, err := a.store()
			if err != nil {
				return a.fail(output.CodeStore, err.Error())
			}
			items := store.List()
			data := struct {
				DataSources []output.DataSource `json:"datasources"`
				Count       int                 `json:"count"`
			}{DataSources: make([]output.DataSource, 0, len(items)), Count: len(items)}
			for _, item := range items {
				data.DataSources = append(data.DataSources, toOutput(item))
			}
			return a.emit(output.Success(data))
		},
	}
}

func (a *App) datasourceShowCmd() *cobra.Command {
	const use = "show"
	return &cobra.Command{
		Use:   use + " <name|uuid>",
		Short: "Show one data source",
		Example: `  mink datasource show local
  mink datasource show ds_1a2b3c4d5e6f`,
		Args: func(_ *cobra.Command, args []string) error {
			return requireOneRef(use, args)
		},
		RunE: func(_ *cobra.Command, args []string) error {
			store, err := a.store()
			if err != nil {
				return a.fail(output.CodeStore, err.Error())
			}
			ds, ok := store.Find(args[0])
			if !ok {
				return a.fail(output.CodeNotFound, fmt.Sprintf("datasource %q not found", args[0]))
			}
			return a.emit(output.Success(map[string]any{"datasource": toOutput(ds)}))
		},
	}
}

func (a *App) datasourceRemoveCmd() *cobra.Command {
	const use = "remove"
	return &cobra.Command{
		Use:   use + " <name|uuid>",
		Short: "Remove a data source",
		Long:  "Remove a saved data source. The database file itself is left untouched.",
		Example: `  mink datasource remove local
  mink datasource remove ds_1a2b3c4d5e6f`,
		Args: func(_ *cobra.Command, args []string) error {
			return requireOneRef(use, args)
		},
		RunE: func(_ *cobra.Command, args []string) error {
			store, err := a.store()
			if err != nil {
				return a.fail(output.CodeStore, err.Error())
			}
			ds, err := store.Remove(args[0])
			if err != nil {
				var missing *datasource.NotFoundError
				if errors.As(err, &missing) {
					return a.fail(output.CodeNotFound, err.Error())
				}
				return a.fail(output.CodeStore, err.Error())
			}
			return a.emit(output.Success(map[string]any{"removed": toOutput(ds)}))
		},
	}
}

// probeStatement is the statement `datasource test` runs. The driver supplies
// it: an engine whose language has no "select 1" names its own probe, and the
// CLI never has to know which engine that is.
func probeStatement(driver string) string {
	if d, ok := mink.DriverFor(driver); ok && strings.TrimSpace(d.Probe) != "" {
		return d.Probe
	}
	return "select 1"
}

func (a *App) datasourceTestCmd() *cobra.Command {
	const use = "test"
	var credentialRef string
	cmd := &cobra.Command{
		Use:   use + " <name|uuid>",
		Short: "Open a data source and run one statement",
		Long: `Open the data source, run one probe statement, and report whether it answered. A
probe is "select 1" unless the driver names its own (a language without that
statement, or one that answers with documents instead of a row). A failure is a
normal envelope: code connect_failed for the driver, or code ssh_tunnel_failed
with the tunnel stage when a jump host cannot be reached.

--credential «redacted-secret» the data source's own credential for this run only.`,
		Example: `  mink datasource test local
  mink datasource test scratch
  mink datasource test app --credential prod-app`,
		Args: func(_ *cobra.Command, args []string) error {
			return requireOneRef(use, args)
		},
		RunE: func(_ *cobra.Command, args []string) error {
			store, err := a.store()
			if err != nil {
				return a.fail(output.CodeStore, err.Error())
			}
			ds, ok := store.Find(args[0])
			if !ok {
				return a.fail(output.CodeNotFound, fmt.Sprintf("datasource %q not found", args[0]))
			}
			spec, err := a.openSpec(ds, credentialRef)
			if err != nil {
				return a.failOpen(ds, err)
			}
			ctx := a.ctx()
			start := time.Now()
			a.warnTunnel(ds)
			conn, err := mink.Open(ctx, spec)
			if err != nil {
				return a.failConnect(ds, err)
			}
			defer conn.Close()
			batch, err := conn.Exec(ctx, []mink.Stmt{{SQL: probeStatement(spec.Driver)}}, mink.Opts{})
			if err != nil {
				return a.fail(output.CodeConnect, fmt.Sprintf("datasource %q: %v", ds.Name, err))
			}
			if !batch.Success {
				return a.fail(output.CodeConnect, fmt.Sprintf("datasource %q: %s", ds.Name, batch.Results[0].Error.Message))
			}
			return a.emit(output.Success(map[string]any{
				"datasource": toOutput(ds),
				"connected":  true,
				"latency_ms": time.Since(start).Milliseconds(),
			}))
		},
	}
	cmd.Flags().StringVar(&credentialRef, "credential", "", "saved credential name or id for this run only")
	return cmd
}

// requireOneRef validates a single <name|uuid> argument.
func requireOneRef(sub string, args []string) error {
	if len(args) == 1 && strings.TrimSpace(args[0]) != "" {
		return nil
	}
	return usagef("exactly one <name|uuid> is required. usage: %s", fmt.Sprintf(usageDatasourceRef, sub))
}

// normalizePath resolves a data source path. ":memory:" is kept verbatim, and
// everything else becomes absolute and clean.
func normalizePath(path string) (string, error) {
	p := strings.TrimSpace(path)
	if p == "" {
		return "", errors.New("path must not be empty")
	}
	if p == ":memory:" {
		return p, nil
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("resolve path %q: %w", p, err)
	}
	return filepath.Clean(abs), nil
}

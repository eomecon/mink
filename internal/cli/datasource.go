package cli

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/eomecon/mink"
	"github.com/eomecon/mink/driver/sqlite"
	"github.com/eomecon/mink/internal/datasource"
	"github.com/eomecon/mink/internal/output"

	"github.com/spf13/cobra"
)

// One-line usages, reused by error messages so a missing flag still tells the
// caller exactly what to type.
const (
	usageDatasourceAdd    = `mink datasource add --name <name> --type <sqlite|sqlite3> --path <file|:memory:>`
	usageDatasourceList   = `mink datasource list`
	usageDatasourceRef    = `mink datasource %s <name|uuid>`
	usageDatasourceTarget = `mink datasource add|list|show|remove|test`
)

// toOutput converts a stored record into its JSON shape.
func toOutput(ds datasource.DataSource) output.DataSource {
	return output.DataSource{ID: ds.ID, Name: ds.Name, Type: ds.Type, Path: ds.Path}
}

func (a *App) datasourceCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "datasource",
		Short: "Add, list, show, remove and test saved data sources",
		Long: `Data sources live in ~/.mink/datasources.json (mode 0600).

A data source is referenced by name or by its id. v1 stores no credentials: the
file holds a local path only.`,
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
	var name, path string
	typ := newEnumFlag(sqlite.Type, sqlite.Type, []string{sqlite.Type}, map[string]string{sqlite.AliasType: sqlite.Type})
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Save a data source",
		Long: `Save a data source under a unique name. Relative paths are resolved to absolute
paths so later runs from another directory still reach the same file.`,
		Example: `  mink datasource add --name local --type sqlite --path ./app.db
  mink datasource add --name scratch --path :memory:
  mink datasource add --name app --type sqlite3 --path /tmp/app.db`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if strings.TrimSpace(name) == "" {
				return usagef("--name is required. usage: " + usageDatasourceAdd)
			}
			if strings.TrimSpace(path) == "" {
				return usagef("--path is required. usage: " + usageDatasourceAdd)
			}
			resolved, err := normalizePath(path)
			if err != nil {
				return a.fail(output.CodeInvalidArgument, err.Error())
			}
			store, err := a.store()
			if err != nil {
				return a.fail(output.CodeStore, err.Error())
			}
			ds, err := store.Add(datasource.DataSource{Name: name, Type: typ.String(), Path: resolved})
			if err != nil {
				var exists *datasource.ExistsError
				if errors.As(err, &exists) {
					return a.fail(output.CodeConflict, err.Error())
				}
				return a.fail(output.CodeStore, err.Error())
			}
			return a.emit(output.Success(map[string]any{"datasource": toOutput(ds)}))
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "data source name, unique (required)")
	cmd.Flags().Var(typ, "type", "data source type, one of: "+typ.Values())
	cmd.Flags().StringVar(&path, "path", "", "SQLite file path or :memory: (required)")
	return cmd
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

func (a *App) datasourceTestCmd() *cobra.Command {
	const use = "test"
	return &cobra.Command{
		Use:   use + " <name|uuid>",
		Short: "Open a data source and run one statement",
		Long: `Open the data source, run "select 1", and report whether it answered. A failure
is a normal envelope with success=false and code connect_failed.`,
		Example: `  mink datasource test local
  mink datasource test scratch`,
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
			ctx := a.ctx()
			start := time.Now()
			conn, err := mink.Open(ctx, mink.Spec{Driver: ds.Type, DSN: ds.Path})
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
			return a.emit(output.Success(map[string]any{
				"datasource": toOutput(ds),
				"connected":  true,
				"latency_ms": time.Since(start).Milliseconds(),
			}))
		},
	}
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

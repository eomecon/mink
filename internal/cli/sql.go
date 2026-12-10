package cli

import (
	"fmt"

	"github.com/eomecon/mink"
	"github.com/eomecon/mink/internal/output"

	"github.com/spf13/cobra"
)

// usageSQLExecute is the one-line usage for sql execute.
const usageSQLExecute = `mink sql execute --datasource <name|uuid> --command <sql> [--command <sql> ...] [--credential <name|id>] [--preview <rows>] [--full]`

func (a *App) sqlCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sql",
		Short: "Run SQL against a saved data source",
		Long: `Run SQL against a saved data source and print one JSON object.

Statements run in the order given, on one connection, and stop at the first
failure. The failing statement carries its own error; statements that never ran
are listed under "skipped". Nothing is ever replayed.`,
		Example: `  mink sql execute --datasource local --command 'select 1 as id'
  mink sql execute --datasource local --command 'select name from users' --preview 5`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return usagef("missing subcommand. usage: " + usageSQLExecute)
		},
	}
	cmd.AddCommand(a.sqlExecuteCmd())
	return cmd
}

func (a *App) sqlExecuteCmd() *cobra.Command {
	var (
		datasourceRef string
		credentialRef string
		commands      []string
		preview       int
		full          bool
	)
	cmd := &cobra.Command{
		Use:   "execute",
		Short: "Execute statements against one data source",
		Long: `Execute statements against one data source.

Each --command is one statement. Values come back as strings: integers, big
integers and decimals are never rewritten by JSON number formatting, and binary
columns are Base64 encoded with the encoding given as the third element of the
column tuple. Nested values (array, map, tuple) come back as compact JSON text
with encoding "json". "count" is the number of rows affected for statements
without a result set, and the total number of rows produced by a query even when
"rows" was truncated by --preview. Some engines do not report affected rows for
a write, so count may be 0 even when the statement wrote data.

Exit code is 0 when success is true and 1 otherwise.`,
		Example: `  mink sql execute --datasource local --command 'select 1 as id'
  mink sql execute --datasource local --command 'create table t(id integer)' --command 'insert into t values (1)'
  mink sql execute --datasource local --command 'select * from t' --full`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if len(commands) == 0 {
				return usagef("--command is required. usage: " + usageSQLExecute)
			}
			if preview < 0 {
				return usagef("--preview must be >= 0. usage: " + usageSQLExecute)
			}
			stmts := make([]mink.Stmt, 0, len(commands))
			for i, text := range commands {
				if len(text) == 0 {
					return usagef("--command %d is empty. usage: %s", i+1, usageSQLExecute)
				}
				stmts = append(stmts, mink.Stmt{SQL: text})
			}

			store, err := a.store()
			if err != nil {
				return a.fail(output.CodeStore, err.Error())
			}
			ds, ok := store.Find(datasourceRef)
			if !ok {
				return a.fail(output.CodeNotFound, fmt.Sprintf("datasource %q not found", datasourceRef))
			}

			spec, err := a.openSpec(ds, credentialRef)
			if err != nil {
				return a.failOpen(ds, err)
			}

			ctx := a.ctx()
			conn, err := mink.Open(ctx, spec)
			if err != nil {
				return a.fail(output.CodeConnect, fmt.Sprintf("datasource %q: %v", ds.Name, err))
			}
			defer conn.Close()

			batch, err := conn.Exec(ctx, stmts, mink.Opts{Preview: preview, Full: full})
			if err != nil {
				return a.fail(output.CodeStatement, err.Error())
			}
			return a.emit(output.Batch(batch))
		},
	}
	cmd.Flags().StringVar(&datasourceRef, "datasource", "", "saved data source name or id (required)")
	cmd.Flags().StringVar(&credentialRef, "credential", "", "saved credential name or id; overrides the data source's own")
	cmd.Flags().StringArrayVar(&commands, "command", nil, "one SQL statement, repeat for ordered execution (required, repeatable)")
	cmd.Flags().IntVar(&preview, "preview", 0, fmt.Sprintf("rows returned per statement (default %d)", mink.DefaultPreview))
	cmd.Flags().BoolVar(&full, "full", false, "return every row, ignoring --preview")
	return cmd
}

func (a *App) versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "version",
		Short:   "Print version, output schema version and registered drivers",
		Example: `  mink version`,
		Args:    cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return a.emit(output.Success(struct {
				Name          string   `json:"name"`
				Version       string   `json:"version"`
				SchemaVersion int      `json:"schema_version"`
				Drivers       []string `json:"drivers"`
			}{
				Name:          "mink",
				Version:       a.Version,
				SchemaVersion: mink.SchemaVersion,
				Drivers:       mink.Drivers(),
			}))
		},
	}
}

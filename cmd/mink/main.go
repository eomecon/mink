// Command mink is the agent-facing CLI for the mink library.
//
// It is a shell only: argument parsing and a single JSON object on stdout. The
// library in the repository root does the work.
package main

import (
	"os"

	"github.com/eomecon/mink/internal/cli"

	// Drivers register themselves from init. The entry point owns that
	// dependency so internal packages never import a driver.
	_ "github.com/eomecon/mink/driver/clickhouse"
	_ "github.com/eomecon/mink/driver/mssql"
	_ "github.com/eomecon/mink/driver/mysql"
	_ "github.com/eomecon/mink/driver/pg"
	_ "github.com/eomecon/mink/driver/redis"
	_ "github.com/eomecon/mink/driver/sqlite"
	_ "github.com/eomecon/mink/driver/surrealdb"
	_ "github.com/eomecon/mink/driver/trino"
)

func main() {
	app := cli.New(os.Stdout, os.Stderr, "")
	os.Exit(app.Run(os.Args[1:]))
}

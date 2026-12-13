# mink

<p align="right">
  <a href="README.zh-CN.md">简体中文</a> | <strong>English</strong>
</p>

[![CI](https://github.com/eomecon/mink/actions/workflows/ci.yml/badge.svg)](https://github.com/eomecon/mink/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/eomecon/mink)](https://github.com/eomecon/mink/releases)
[![Go Reference](https://pkg.go.dev/badge/github.com/eomecon/mink.svg)](https://pkg.go.dev/github.com/eomecon/mink)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

A database CLI and Go library for agents: one statement, one JSON object. Passwords never touch the command line. SSH tunneling built in.

[Install](#install) • [30-second quickstart](#30-second-quickstart) • [Supported databases](#supported-databases) • [Output contract](#output-contract) • [Non-goals](#non-goals)

## 30-second quickstart

```sh
# 1. Install
curl -fsSL https://eomecon.com/mink/install.sh | sh

# 2. Add a local datasource
mink datasource add --name local --type sqlite --path ./app.db

# 3. Run
mink sql execute --datasource local --command 'select 1 as n'
```

```json
{
  "success": true,
  "version": 1,
  "results": [
    {
      "stmt": "select 1 as n",
      "outcome": "rows",
      "count": 1,
      "cols": [
        [
          "n",
          "INTEGER",
          ""
        ]
      ],
      "rows": [
        [
          "1"
        ]
      ]
    }
  ]
}
```

## Features

- **One statement, one JSON**: stdout is a single JSON object, progress goes to stderr, exit code equals the `success` field. Zero ambiguity for agents.
- **Passwords never touch the command line**: only from environment variables or the encrypted credential store, never in argv, logs, or error messages.
- **SSH tunneling without weakening TLS**: multi-hop ProxyJump, certificates still verified against the real host name, tunnels don't downgrade TLS.
- **Type fidelity**: wide integers, exact decimals, zone-less timestamps, nested structures all survive intact, each driver shapes values by its own rules.
- **Auto-select mirror on update**: picks GitHub, Gitee, or GitCode by egress region, silently falls back to GitHub on detection failure.

## Install

### One-liner (Linux / macOS)

```sh
curl -fsSL https://eomecon.com/mink/install.sh | sh
```

The script detects platform via `uname`, downloads `checksums.txt` from the same directory, verifies SHA-256, and installs to `/usr/local/bin` (falls back to `~/.local/bin` if not writable).

Specify mirror or version:

```sh
curl -fsSL https://eomecon.com/mink/install.sh | sh -s -- --repo gitee
curl -fsSL https://eomecon.com/mink/install.sh | sh -s -- --repo gitcode
curl -fsSL https://eomecon.com/mink/install.sh | sh -s -- --repo github v0.4.0
curl -fsSL https://eomecon.com/mink/install.sh | sh -s -- v0.4.0
```

Environment variables:

```sh
MINK_INSTALL_DIR=$HOME/bin sh <(curl -fsSL https://eomecon.com/mink/install.sh)
```

### From source

Requires Go 1.27 or later.

```sh
go build -o bin/mink ./cmd/mink
go install github.com/eomecon/mink/cmd/mink@latest
```

## Supported databases

One driver serves multiple databases on the same wire protocol. `--type` picks the default port; default ports belong to the datasource layer, not the driver.

| `--type` | Driver | Default port | Notes |
| --- | --- | --- | --- |
| `sqlite` | `sqlite` | — | Local file |
| `mysql` | `mysql` | 3306 | MySQL |
| `mariadb` | `mysql` | 3306 | MariaDB |
| `tidb` | `mysql` | 4000 | TiDB |
| `postgres` | `postgres` | 5432 | PostgreSQL |
| `cockroach` | `postgres` | 5432 | CockroachDB |
| `timescaledb` | `postgres` | 5432 | TimescaleDB |
| `clickhouse` | `clickhouse` | 9000 | ClickHouse native; `--property protocol=http` for HTTP 8123 |
| `surrealdb` | `surrealdb` | 8000 | SurrealDB HTTP `/sql` endpoint; `--database ns/db` |
| `mssql` | `mssql` | 1433 | SQL Server and Azure SQL (TDS protocol); SQL auth only |
| `trino` | `trino` | 8080 | Trino HTTP client protocol; `--database catalog/schema`, not Presto |
| `redis` | `redis` | 6379 | Redis; `--command` for commands, `--database` is DB number 0-15 |

Full matrix with all aliases and port details in the [Chinese README](README.md#支持矩阵).

## Output contract

- **stdout is a single JSON object**, 2-space indented, trailing newline. No logs, no tables, no progress bars mixed in; those go to stderr.
- **Numbers are always strings**: `integer`, `bigint` (including 2^63-1), `DECIMAL`/`NUMERIC`, floats all come as strings to avoid JSON number precision loss.
- **Times keep server format (MySQL)**: MySQL `DATETIME`/`TIMESTAMP`/`DATE` are not parsed by the driver, returned as-is, no timezone conversion.
- **PostgreSQL times shaped by declared type**: `date` → `YYYY-MM-DD`; zone-less `timestamp` → `YYYY-MM-DDTHH:MM:SS[.fraction]`, no `Z`; `timestamptz` → RFC3339Nano in UTC (ends with `Z`).
- **Binary columns output Base64**, encoding written into the third element of `cols`: `["blob_col", "BLOB", "base64"]`.
- **`success` is also the process exit code**: 0 for success, 1 for failure.
- **Errors use the same envelope**: `{"success": false, "error": {"code": "...", "message": "..."}}`.

Full contract with per-driver details in the [Chinese README](README.md#输出契约).

## Non-goals

- ClickHouse batch inserts, `INSERT ... FORMAT` native formats, distributed tables, cluster management commands; DuckDB and other protocol drivers.
- SurrealDB LIVE SELECT long connections, RPC/WebSocket protocols, GraphQL endpoints, parameter binding (SurrealQL `$name` placeholders); HTTP `/sql` endpoint only, one statement at a time.
- Redis transactions (`MULTI`/`EXEC`), Pub/Sub, Streams (`XADD`/`XREAD` and other commands requiring long connections or blocking reads), connection reuse, client-side caching, cluster and sentinel topologies (connects to single `Addr` only); one command per invocation, no persistent connections.
- SQL Server Windows integrated auth (NTLM, Kerberos), Azure AD and access tokens, Always Encrypted and column encryption, named instances / SQL Browser, named pipes, shared memory, TDS 8.0 `strict` encryption, failover partners, multiple result sets (only the first is taken), stored procedure output parameters and table-valued parameters; TCP only, SQL auth only.
- Protocol alias engine-specific adaptation: GaussDB SHA256/SM3 auth handshake, engine-private types and SQL dialects. Aliases only reuse the parent wire protocol driver.
- Trino OAuth2, browser external auth, JWT/access tokens, Kerberos, client certificate auth; Presto compatibility (different protocol headers, no `presto` alias); `variant` column type shaping (output as-is per client Go shape); multiple result sets; request retries (fixed to one attempt, see above).
- MCP server, local UI, charts, result dump directories and cleanup policies.
- Analytics, query history, metrics.
- System keychains (macOS Keychain, libsecret, wincred), TUI wizards, key rotation automation.
- Passwords in argv or shell history, passwords stored as plaintext; connection pool tuning.
- Multi-statement concatenation, automatic statement retries, on-demand worker downloads / release manifest verification.
- Interactive mode: except for the explicit stdin read path in `credential add --password-stdin`, non-TTY never reads stdin, never prompts for hidden input, never blocks waiting for input.

## Security

Report vulnerabilities privately: open a [Security Advisory](https://github.com/eomecon/mink/security/advisories/new) on GitHub, or email eomecono@gmail.com. Do not post credentials or reproducible attack details in public issues.

Credential and password design tradeoffs are in the [Chinese README](README.md#凭据) and [threat model](README.md#威胁模型边界).

## Contributing

Development environment, test commands, commit conventions are in [AGENTS.md](AGENTS.md).

```sh
go build ./...
go vet ./...
go test ./...
```

Unit tests don't connect to real databases, so they pass locally without Docker. Integration tests require setting the corresponding `MINK_TEST_*_DSN` environment variables.

## Maintainers

- [eomecon](https://github.com/eomecon) — primary maintainer

## AI Assistance Notice

This project is developed with AI assistance (code, documentation, tests). Please verify and validate on your own when using it. AI-generated content may contain errors or be incomplete.

## License

[MIT](LICENSE)

# AGENTS.md

本文件写给在本仓库里工作的 agent：构建、测试、注释与命名约束，以及不要碰的边界。

## 构建与测试

```sh
go build ./...
go vet ./...
go test ./...
```

- Go 版本下限由 `go.mod` 的 `go` 指令决定（目前 1.27，`modernc.org/sqlite`
  自身要求 1.26）；不要为了用新语法随手抬高它。
- 直接依赖只有四个：`github.com/spf13/cobra`、`github.com/spf13/pflag`、
  `modernc.org/sqlite`、`github.com/go-sql-driver/mysql`。加新依赖前先问：能不能用
  标准库做。
- 不要引入 viper 或第二个 CLI 框架；flag 解析与命令树都在 cobra/pflag 里完成。
- 测试只用 `:memory:` SQLite 和 `t.TempDir()` 下的临时文件，不连真实数据库服务，
  不联网抓数据。CLI 测试直接构造 `internal/cli.App` 并传入临时 home，不启动子进程。
  需要真实服务器的地方只放 gated 集成测试：环境变量（如 `MINK_TEST_MYSQL_DSN`）
  未设置时必须 `t.Skip`。
- `go test ./...` 必须全绿；`gofmt -l .` 必须为空。

## 分层与职责

| 位置 | 职责 |
| --- | --- |
| root package `mink` | 库本体：`Open` / `Conn.Exec` / `Conn.Close`，语句分类、按序执行、首错即停、值规范化与列类型/编码判定 |
| `driver/sqlite` | 只做注册（`TimeHintUTC`）与 DSN 拼装，`init()` 注册 `sqlite` / `sqlite3` |
| `driver/mysql` | MySQL 协议驱动的注册与 DSN 拼装（parseTime / interpolateParams / charset / TLS），服务 mysql、mariadb、tidb 等别名 |
| `driver/pg` | PostgreSQL 协议驱动的注册（`TimeHintDeclared`）与连接配置（pgx stdlib、sslmode 映射、固定 libpq 凭据来源），服务 postgres、cockroachdb、yugabytedb 等别名 |
| `internal/datasource` | `~/.mink/datasources.json` 的读写（0600、2 空格缩进、原子替换）、类型目录与默认端口、连接参数校验、密码环境变量解析 |
| `internal/output` | 输出契约：信封结构、JSON 编码、错误码 |
| `internal/cli` | cobra 命令树、flag 校验、把库结果交给 output |
| `cmd/mink` | 只有 `main`，注册驱动（blank import），调用 `cli.App.Run` 并 `os.Exit` |

硬约束：

- **输出只从 `internal/output` 出去**。命令里不要自己 `json.Marshal` 到 stdout，
  也不要自己决定退出码：`emit` 由 `success` 同时决定 stdout 内容与退出码。
- **stdout 只有一个 JSON 对象**，缩进 2 空格，末尾换行；诊断信息走 stderr。
- **不重放语句**。`Exec` 里任何失败都只记录，不重试；不要为了“帮忙”加自动重放。
- **一条 `Stmt` 一条语句**。不要用 `multiStatements=true` 拼语句，否则错误归属丢失。
- 库层不打印任何东西，也不读环境变量；I/O 由调用方注入。密码只在 CLI 层从
  `PasswordEnv` 读取，库层收到的始终是已解析的值。
- **通用代码里不出现引擎名分支**：`mink` 与 `internal/` 不许有 `if type == "mysql"`
  这类判断，引擎知识只放 `driver/<engine>`；类型目录（`internal/datasource`）只存
  数据（名字、驱动、kind、默认端口）。
- `internal/` 的生产代码不许 import 任何驱动包；驱动只在 `cmd/mink` 里 blank import
  注册（`internal/cli` 的测试文件为了端到端覆盖可以 blank import，见文件内注释）。
- 不要加 MCP、UI、结果落盘、analytics、加密存储。

## 注释

- 代码注释用英文；README / AGENTS 的中文说明为主，命令和示例保持原文。
- 注释解释“为什么”，不复述函数名。导出的标识符都要有 doc comment，以标识符名开头。
- 不写 `// TODO: implement` 之类的占位注释；没做的事写进 README 的“不支持”清单。

## 命名与风格

- 包名短、单数、小写：`mink`、`output`、`datasource`。
- 导出的类型用名词（`Conn`、`Batch`、`Result`、`Stmt`），错误码用 `Code*` 常量，
  结果状态用 `Outcome*` 常量，避免散落的字符串字面量。
- CLI 里一条命令一个文件/一个构造函数，构造函数叫 `xxxCmd()`；用法字符串提成
  `usageXxx` 常量，错误信息里复用，保证“报错时给出的用法”和 help 里一致。
- 值规范化只有一个入口：`mink.NormalizeColumnValue`（不知道声明类型时用
  `mink.NormalizeValue`，它等价于声明类型为空）；列类型名与编码只由
  `mink.ColumnTypeName` / `mink.ColumnEncoding` 决定。不要在命令层或驱动层再做一次
  类型转换。
- 测试函数名描述行为（`TestStopsAtFirstErrorAndSkipsRest`），不用 `Test1` 之类的编号。

## 新增驱动 checklist

以 MySQL 驱动为样板，新增 PostgreSQL / ClickHouse 时按顺序改这几处：

1. **注册**：新建 `driver/<engine>/<engine>.go`，在 `init()` 里调用
   `mink.Register(mink.Driver{Type: ..., Open: open})`。`Open` 只负责把 `mink.Spec`
   变成驱动配置并打开一个句柄，然后 `SetMaxOpenConns(1)`。MySQL 用 `sql.Open`；
   PostgreSQL 用 `pgx.ParseConfig` + `stdlib.OpenDB(*cfg)`，避免二次解析和二次读环境。
2. **DSN / 配置与 TLS 映射**：连接串构造、TLS 映射、非法组合报错都留在
   `driver/<engine>`；通用代码只认 `mink.Spec` 的字段和 `mink.TLS*` 常量。驱动必须
   拒绝自己表达不了的 TLS 模式，不许静默降级。PostgreSQL 的 `skip-verify` 只能映射成
   `sslmode=require`（加密、不校验证书），并应把 `sslrootcert`/`sslcert`/`sslkey`/
   `passfile` 显式置空，防止本机 libpq 环境或 `~/.pgpass` 改变信任链。
3. **类型目录**：在 `internal/datasource` 的 `types` 表里加条目（名字、驱动、
   `Kind`、默认端口），按名字排序。默认端口只写在这里，不写进驱动；同协议别名指向
   同一个驱动。
4. **类型保真**：先确认 `Rows.ColumnTypes()` 的 `DatabaseTypeName()` 在驱动的
   database/sql 适配层给出什么名字（pgx stdlib 对已知 OID 给大写类型名，未知 OID 给
   数字）。二进制类型要加进 `values.go` 的 `isBinaryType`（PostgreSQL 是 `BYTEA`）。
   值可能是 `time.Time`、`[]byte`、字符串或 `driver.Valuer`：日期/时间的成形方式由
   驱动在 `Register` 时声明的 `TimeHint` 决定——列类型可信的库用 `TimeHintDeclared`
   （PostgreSQL 的 DATE/TIMESTAMP/TIMESTAMPTZ 分开成形），不强制列类型的库用
   `TimeHintUTC`（SQLite 一律输出带 `Z` 的 UTC 瞬时）。具体格式化放进 root package 的
   `NormalizeColumnValue`，普通数值/文本保持 `NormalizeValue` 的行为；不要把引擎分支
   写进 `values.go`。输出契约（信封字段、`version`、`--full/--preview`、`skipped`、
   `a#2`、Base64 标记）不许改。
5. **CLI**：`datasource add` 的 `--type` 帮助由类型目录自动生成，无需手写；如果新驱动
   需要新 flag，先问能否用 `--property` 表达。凭证仍然只走 `--password-env`，永远
   不加 `--password`。
6. **测试**：驱动配置 / DSN / TLS 表驱动测试 + 值编码表驱动测试（可用驱动的类型库
   直接解码，如 `pgtype.Map`）+ 缺凭证的信封测试 + 更新类型目录、`mink version`、
   `datasource add --help` 这三处断言；真实服务器只放 gated 集成测试（环境变量
   `MINK_TEST_<ENGINE>_DSN` 未设置时 `t.Skip`）。
7. **文档**：README 的支持矩阵、TLS 说明与“明确不做”清单；AGENTS 的分层表与本
   checklist；CHANGELOG 加一条。`go build ./...`、`go vet ./...`、
   `go test ./... -count=1`、`gofmt -l .` 全绿才算完成。

## 改动的边界

- 只改本仓库工作区内的文件，不碰其它项目目录，不碰主 checkout。
- 不 `git push`；需要留痕就本地 commit。
- 新增行为先加测试：`go test ./...` 红了就不算完成。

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
- 直接依赖只有三个：`github.com/spf13/cobra`、`github.com/spf13/pflag`、
  `modernc.org/sqlite`。加新依赖前先问：能不能用标准库做。
- 不要引入 viper 或第二个 CLI 框架；flag 解析与命令树都在 cobra/pflag 里完成。
- 测试只用 `:memory:` SQLite 和 `t.TempDir()` 下的临时文件，不连真实数据库服务，
  不联网抓数据。CLI 测试直接构造 `internal/cli.App` 并传入临时 home，不启动子进程。
- `go test ./...` 必须全绿；`gofmt -l .` 必须为空。

## 分层与职责

| 位置 | 职责 |
| --- | --- |
| root package `mink` | 库本体：`Open` / `Conn.Exec` / `Conn.Close`，语句分类、按序执行、首错即停、值规范化 |
| `driver/sqlite` | 只做注册与 DSN 拼装，`init()` 注册 `sqlite` / `sqlite3` |
| `internal/datasource` | `~/.mink/datasources.json` 的读写，0600、2 空格缩进、原子替换 |
| `internal/output` | 输出契约：信封结构、JSON 编码、错误码 |
| `internal/cli` | cobra 命令树、flag 校验、把库结果交给 output |
| `cmd/mink` | 只有 `main`，调用 `cli.App.Run` 并 `os.Exit` |

硬约束：

- **输出只从 `internal/output` 出去**。命令里不要自己 `json.Marshal` 到 stdout，
  也不要自己决定退出码：`emit` 由 `success` 同时决定 stdout 内容与退出码。
- **stdout 只有一个 JSON 对象**，缩进 2 空格，末尾换行；诊断信息走 stderr。
- **不重放语句**。`Exec` 里任何失败都只记录，不重试；不要为了“帮忙”加自动重放。
- **一条 `Stmt` 一条语句**。不要用 `multiStatements=true` 拼语句，否则错误归属丢失。
- 库层不打印任何东西，也不读环境变量；I/O 由调用方注入。
- v1 只支持 SQLite。不要加其它驱动、MCP、UI、结果落盘、analytics、加密存储。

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
- 值规范化只有一个入口：`mink.NormalizeValue`。不要在命令层再做一次类型转换。
- 测试函数名描述行为（`TestStopsAtFirstErrorAndSkipsRest`），不用 `Test1` 之类的编号。

## 改动的边界

- 只改本仓库工作区内的文件，不碰其它项目目录，不碰主 checkout。
- 不 `git push`；需要留痕就本地 commit。
- 新增行为先加测试：`go test ./...` 红了就不算完成。

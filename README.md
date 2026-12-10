# mink

面向 agent 的轻量数据库 CLI，同时是可被 Go 程序 import 的库。v1 只支持 SQLite。

mink 的消费者是 agent，不是人。所以 `--help` 和输出格式优先于人类手感：每次运行在
stdout 上只写一个 JSON 对象，进度、警告、提示一律走 stderr，进程退出码等于
`success` 字段。核心是库（root package `mink`），`cmd/mink` 只是解析参数、按序执行、
把结果交给 `internal/output` 的薄壳。

对标 [sqlx](https://github.com/OtterMind/sqlx) 的思路，但更轻：不做 worker 按需下载、
不做发布清单与校验、不做私有 JRE / JDBC 桥、不做本地 UI 与图表、不做 Skill 安装器。

## 安装

### 一键安装（Linux / macOS）

```sh
curl -fsSL https://raw.githubusercontent.com/eomecon/mink/main/scripts/install.sh | sh
```

脚本按 `uname` 选平台，下载同目录的 `checksums.txt` 校验 SHA-256，装到 `/usr/local/bin`
（不可写时退回 `~/.local/bin`）。固定版本或换目录：

```sh
curl -fsSL https://raw.githubusercontent.com/eomecon/mink/main/scripts/install.sh | sh -s -- v0.0.1
curl -fsSL https://raw.githubusercontent.com/eomecon/mink/main/scripts/install.sh | MINK_INSTALL_DIR=$HOME/bin sh
```

`MINK_BASE_URL` 可以指向镜像（需同时给 `MINK_VERSION`），脚本只认
`mink_<version>_<os>_<arch>.tar.gz` 和 `checksums.txt` 两个文件名。

### 发布制品

| 平台 | 文件 |
| --- | --- |
| Linux x86-64 | `mink_0.0.1_linux_amd64.tar.gz` |
| Linux arm64 | `mink_0.0.1_linux_arm64.tar.gz` |
| macOS Apple silicon | `mink_0.0.1_darwin_arm64.tar.gz` |
| macOS Intel | `mink_0.0.1_darwin_amd64.tar.gz` |

压缩包里是 `mink`、`LICENSE`、`README.md`；`checksums.txt` 是四个包的 SHA-256。纯 Go
编译，不需要 cgo，也没有运行时依赖。

### 从源码

需要 Go 1.27 或更高（`go.mod` 的 `go` 指令是下限，`modernc.org/sqlite` 自身要求 1.26）。

```sh
go build -o bin/mink ./cmd/mink   # 本地构建
go install github.com/eomecon/mink/cmd/mink@latest
```

## 示例

```sh
# 1. 保存一个数据源（相对路径会解析成绝对路径）
mink datasource add --name local --type sqlite --path ./app.db

# 2. 一次运行里按序建表、写入；出错就停，不重放
mink sql execute --datasource local \
  --command 'create table metrics(name text, value integer)' \
  --command "insert into metrics values ('rows', 42)"

# 3. 查询；默认每语句最多 20 行，--full 返回全部，--preview N 自定义
mink sql execute --datasource local --command 'select name, value from metrics'
```

## 真实输出

`mink sql execute --datasource demo --command 'select name, value from metrics'`：

```json
{
  "success": true,
  "version": 1,
  "results": [
    {
      "stmt": "select name, value from metrics",
      "outcome": "rows",
      "count": 1,
      "cols": [
        [
          "name",
          "TEXT",
          ""
        ],
        [
          "value",
          "INTEGER",
          ""
        ]
      ],
      "rows": [
        [
          "rows",
          "42"
        ]
      ]
    }
  ]
}
```

退出码 0。整数列 `value` 在 JSON 里是字符串 `"42"`，这是契约的一部分，不是意外。

一次运行里有两条语句时（`create table` + `insert`），`results` 有两个元素，
`outcome` 分别是 `affected`，第二条的 `count` 是受影响行数：

```json
{
  "success": true,
  "version": 1,
  "results": [
    {
      "stmt": "create table metrics(name text, value integer)",
      "outcome": "affected",
      "count": 0,
      "cols": [],
      "rows": []
    },
    {
      "stmt": "insert into metrics values ('rows', 42)",
      "outcome": "affected",
      "count": 1,
      "cols": [],
      "rows": []
    }
  ]
}
```

失败的形状（`mink sql execute --datasource demo --command 'oops'`，退出码 1）：

```json
{
  "success": false,
  "version": 1,
  "results": [
    {
      "stmt": "oops",
      "outcome": "failed",
      "count": 0,
      "cols": [],
      "rows": [],
      "error": {
        "code": "statement_failed",
        "message": "SQL logic error: near \"oops\": syntax error (1)"
      }
    }
  ],
  "error": {
    "code": "statement_failed",
    "message": "statement 1 failed: SQL logic error: near \"oops\": syntax error (1)"
  }
}
```

## 输出契约

- **stdout 只有一个 JSON 对象**，缩进 2 空格，末尾换行。没有日志、没有表格、没有
  进度条混在里面；这些都走 stderr。
- **数值一律输出为字符串**：`integer`、`bigint`（含 2^63-1）、无符号整型、浮点、
  十进制列都按字符串给，避开 JSON number 对 64 位整数与精度的损失。
- **二进制列输出 Base64**，并把编码写进 `cols` 的第三项：`["blob_col", "BLOB", "base64"]`。
  非二进制列第三项是空串。
- **列是三元组** `[name, declared_type, encoding]`，`declared_type` 是驱动给出的声明
  类型（表达式列可能是空串）。
- **重复列名保留区分**：`select 1 as a, 2 as a, 3 as a` 得到 `a`、`a#2`、`a#3`，三列
  都在，不会互相覆盖。
- **`count`**：无结果集的语句是受影响行数；查询是命中的总行数，即使 `rows` 被
  `--preview` 截断也照实计数，所以 `len(rows) < count` 就是被截断了。
- **`success` 同时是进程退出码**：0 成功，1 失败。
- **错误也走同一个信封**：`{"success": false, "error": {"code": "...", "message": "..."}}`。
  语句失败的运行还会带上 `results`（含失败语句自己的 `error`）和 `skipped`
  （没跑到的语句），方便定位是哪一条出的问题。

错误码：

| code | 含义 |
| --- | --- |
| `usage` | flag / 参数用法不对，message 里带正确用法 |
| `not_found` | 数据源引用不存在 |
| `conflict` | 数据源重名 |
| `invalid_argument` | 参数值非法（例如空路径） |
| `store_error` | `datasources.json` 读写失败 |
| `connect_failed` | 打开数据源失败 |
| `statement_failed` | SQL 语句失败 |
| `internal` | 未归类的内部错误 |

## 执行语义

- 一次 `sql execute` 只开一个连接，`--command` 按给定顺序执行。
- 首错即停：失败语句带自己的 `error`，后面的语句进 `skipped`，**绝不自动重放**。
- 一条 `--command` 就是一条语句，不靠 `multiStatements=true` 拼多语句，所以错误
  永远归属到具体语句。

## 数据源

存于 `~/.mink/datasources.json`，文件权限 `0600`，JSON 缩进 2 空格：

```json
{
  "version": 1,
  "datasources": [
    {
      "id": "ds_37db451686d8",
      "name": "demo",
      "type": "sqlite",
      "path": "/tmp/demo.db"
    }
  ]
}
```

`type` 只有 `sqlite`（别名 `sqlite3`）；`path` 是文件路径或 `:memory:`。数据源可以用
`name` 或 `id` 引用。

**已知延后项：本版不存凭证，也没有加密。** 加密会跟着第一个需要密码的驱动一起做
（那样才有东西可加密），现在把一个明文 SQLite 路径塞进加密容器只会增加使用成本。

## 作为库使用

```go
import (
	"context"

	"github.com/eomecon/mink"
	_ "github.com/eomecon/mink/driver/sqlite"
)

conn, err := mink.Open(ctx, mink.Spec{Driver: "sqlite", DSN: ":memory:"})
if err != nil {
	return err
}
defer conn.Close()

batch, err := conn.Exec(ctx, []mink.Stmt{
	{SQL: "create table t(i integer)"},
	{SQL: "insert into t values (1)"},
	{SQL: "select i from t"},
}, mink.Opts{})
```

`Exec` 返回的 `Batch` 与 CLI 的 JSON 结构一一对应：`Batch.Success`、`Batch.Results`、
`Batch.Skipped`。语句执行失败会写在 `Result.Error` 里而不是作为 Go error 返回；
`Exec` 的 error 只留给“根本没跑起来”的情况（没有语句、连接已关闭、context 已取消）。

## v1 明确不做

- 除 SQLite 之外的驱动（MySQL / PostgreSQL / DuckDB …）。
- MCP server、本地 UI、图表、结果落盘目录与清理策略。
- analytics、查询历史、指标统计。
- 凭证存储与加密、连接池调参、SSH 隧道。
- 多语句拼接、语句自动重试、按需下载 worker / 校验发布清单。
- 交互模式：非 TTY 时不读 stdin、不弹提示，永远不阻塞等输入。

## 开发

```sh
go build ./...
go vet ./...
go test ./...
```

约定见 [AGENTS.md](AGENTS.md)。

## 发布

版本号只有一个来源：`mink.go` 的 `mink.Version`，tag 是 `v` + 版本号。

1. 改 `mink.Version`，在 [CHANGELOG.md](CHANGELOG.md) 顶部补一条。
2. `git tag v0.0.1 && git push origin main --tags`。
3. [`.github/workflows/release.yml`](.github/workflows/release.yml) 校验 tag 与
   `mink.Version` 一致，跑 `go vet` / `go test`，交叉编译 linux/darwin × amd64/arm64，
   生成 `checksums.txt`，用 `gh release create` 建 release。

tag 和版本号对不上时 workflow 直接失败，不会产出名字与内容不一致的制品。

## 许可

[MIT](LICENSE)

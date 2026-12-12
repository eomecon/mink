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
- 直接依赖有十三个：`github.com/spf13/cobra`、`github.com/spf13/pflag`、
  `modernc.org/sqlite`、`github.com/go-sql-driver/mysql`、
  `github.com/ClickHouse/clickhouse-go/v2`、`github.com/jackc/pgx/v5`、
  `github.com/microsoft/go-mssqldb`（TDS 协议）、
  `github.com/trinodb/trino-go-client`（Trino HTTP 客户端协议）、
  `github.com/redis/go-redis/v9`（Redis 命令协议，不引 SDK 之外的东西）、
  `golang.org/x/term`（隐藏输入）、`golang.org/x/crypto`（SSH）与
  `github.com/kevinburke/ssh_config`（ssh config 解析）。其中
  `github.com/alicebob/miniredis/v2` 只在测试里用到（假 Redis 服务端）。加新依赖前先问：
  能不能用标准库做。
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
| `driver/clickhouse` | ClickHouse 驱动的注册（`TimeHintUTC` + `DateTypes` + 嵌套类型判定）与连接配置（native / HTTP 协议切换、TLS 开关、settings 透传） |
| `driver/surrealdb` | SurrealDB 驱动的注册（`QueryOnly` + `Probe` + 嵌套类型判定）与 HTTP `/sql` 端点实现（`database/sql` 的 `Connector`/`Conn`/`Rows`，用标准库 `net/http`，不引 SDK） |
| `driver/redis` | Redis 驱动的注册（`QueryOnly` + `Probe` + 嵌套类型判定）与命令协议实现（go-redis v9，自实现 `database/sql` 的 `Connector`/`Conn`/`Rows`）：命令按空格+引号拆分、`Do` 执行、按返回 Go 值形状封装、`--property binary_keys` 走 Base64、三档 TLS 拒绝 `preferred`、匿名访问；一次调用一条命令 |
| `driver/mssql` | SQL Server（TDS 协议）驱动的注册与连接配置（`msdsn.Config` + `NewConnectorConfig`、加密与证书校验映射、只允许 SQL 认证、四个白名单 property、隧道拨号器），以及在值到达核心之前把驱动形状转成规范 Go 值的 Connector/Conn/Stmt/Rows 包装；服务 mssql、sqlserver 两个类型名 |
| `driver/trino` | Trino（HTTP 客户端协议）驱动的注册与连接配置（`trino.Config` + `NewConnector`、`catalog/schema` 拆分、三档 TLS 与拒绝 `preferred`、六个白名单 property、自建 `http.Client` 以控制代理与隧道拨号、`RequestRetryMaxAttempts=1`），以及把 `TIME`/`ROW` 等驱动形状转成规范值的 Connector/Conn/Stmt/Rows 包装 |
| `internal/datasource` | `~/.mink/datasources.json` 的读写（0600、2 空格缩进、原子替换）、类型目录与默认端口、每类型可用的 TLS 模式与是否允许匿名连接、连接参数校验、密码环境变量解析 |
| `internal/credential` | `~/.mink/credentials.json` 与 `~/.mink/key`：AES-256-GCM 加解密、AAD 绑定、主密钥解析（`MINK_MASTER_KEY` 优先）、默认凭据互斥、密码解析优先级；不 import `datasource`，调用方传中性的 `Resolve(Request)` |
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
  数据（名字、驱动、kind、默认端口、该类型可表达的 TLS 模式）。
- `internal/` 的生产代码不许 import 任何驱动包；驱动只在 `cmd/mink` 里 blank import
  注册（`internal/cli` 的测试文件为了端到端覆盖可以 blank import，见文件内注释）。
- 不要加 MCP、UI、结果落盘、analytics、系统钥匙串、TUI 交互向导。

### 凭据层

- **明文只存在于内存**。`credential.Secret` 只有 `key_id`/`nonce`/`ciphertext`；
  `credential.Entry.Secret` 带 `json:"-"`，磁盘形状是包内的 `diskEntry`；
  CLI 只用 `output.Credential`（没有 secret/密文字段）。任何命令、错误 message、
  stderr、日志都不许出现密码；报错点名凭据名或环境变量名，不点名值。
- **主密钥**：`~/.mink/key` 32 字节随机、0600，只在第一次加密密码时生成；
  `MINK_MASTER_KEY`（base64 的 32 字节）优先于文件，设置后不写 key 文件。密钥缺失、
  不匹配、密文被改动、AAD 错位，统一返回 `credential.LockedError` → CLI
  `code=credential_locked`：不 panic、不当空密码、不删 `credentials.json`。message
  必须带「`~/.mink/key` 和 `credentials.json` 一起备份」的提示。
- **AAD 绑 `id + key_id`**。不要为了“兼容”加无 AAD 的解密回退，也不要让密文能跨记录
  复用；默认凭据全库最多一条，`Add`/`SetDefault` 都要清掉其它记录上的 flag。
- **解析顺序只有一处**：`credential.Store.Resolve`（`--credential` > 数据源
  `credential` > `password_env` > 默认凭据 > `missing_credential`）。CLI 不许另写一套；
  数据源 username 非空时优先于凭据 username。配置了 `password_env` 但变量未设置时
  点名变量并停下，不回落默认凭据（保证 v2 行为不变）。
- **引用检查留在 CLI**：`credential remove` 在被数据源引用时返回
  `credential_in_use` 并列出引用者，`--force` 才删；`credential rename` 同一次运行里
  改写数据源引用。新增错误码只允许 `credential_locked` 与 `credential_in_use`。
- **密码入口只有 stdin 与隐藏提示**：绝不加 `--password`；隐藏输入只允许
  `golang.org/x/term`。非 TTY 不给 `--password-stdin` 时报
  `usage`，不阻塞读 stdin。
- **测试**：注入 `t.TempDir()` 作为 `Home`，并用 `t.Setenv("MINK_MASTER_KEY", "")`
  隔离本机 key；绝不读写真实 `~/.mink`，不连真实数据库。

### 隧道层

- **一次调用一条隧道，不常驻**：`net.Listen("tcp", "127.0.0.1:0")` 取随机端口，SSH
  `direct-tcpip` 转发到 `Host:Port`，驱动连本地端口，`Conn.Close` 同时关监听与所有
  SSH 连接（含每一跳）。只监听 `127.0.0.1`；没有 `--bind`、没有后台隧道、没有连接复用。
- **拨号地址与 TLS 名分开**：隧道只设置 `Spec.DialAddr`（`127.0.0.1:<port>`）和
  `Spec.TLSName`（仍是数据源真实 `Host`）。驱动只认 `Spec.ConnectAddr()` /
  `Spec.ServerName()`，不许在驱动里判断“有没有隧道”，也不许出现 ssh 字段分支。
  MySQL 用 connector + `tls.Config{ServerName}`，PostgreSQL 用 `pgconn.Config.DialFunc`，
  ClickHouse 用 `Options.DialContext`，SQL Server 用 `Connector.Dialer`（同时实现
  `HostDialer`，主机名交给隧道那头解析）；`verify-full` 的 `ServerName` 必须是真实主机名。
- **逐跳独立校验**：ProxyJump 的每一跳各自解析 ssh config、各自认证、各自用
  `known_hosts` 校验主机密钥。默认 `known_hosts` 严格模式；`none` 必须显式指定且只在
  CLI 层往 stderr 打一行警告（库不打印）。`known_hosts` 缺失报 `config`，不静默放行。
- **密码仍然只有环境变量入口**：`SSH.PassphraseEnv` 存变量名，CLI 在 `openSpec` 里读
  值放进运行时 `SSH.Secret`；没有 `--ssh-password`，库里没有明文字段，show/list 只输出
  `output.DataSourceSSH`（无 secret）。`~/.ssh/config` 只在填了 `Alias` 时读取，显式
  字段逐个覆盖。
- **存储只保留显式值**：tunnel 记录里 port 0 与空字符串表示“未指定”，默认值只在
  `resolveSSH`/`finishEndpoint` 阶段兜底。不要在 `normalizeSSH` 里写默认端口——存进去
  的 22 会盖掉 alias 的 Port。将来任何能从 ssh config 取值的字段（如 IdentityAgent）
  都必须遵守这条。
- **失败只有一个 code**：`ssh_tunnel_failed`，message 带阶段（`config`/`resolve`/`dial`/
  `handshake`/`auth`/`hostkey`/`forward`），退出码 1。建好隧道后先做一次探测连接，把
  “目标不可达”归到 `forward`，不要让驱动报成 `connect_failed`。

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
  `mink.NormalizeValue`，它等价于声明类型为空）。需要驱动的完整形状规则时用
  `mink.NormalizeColumnValueWithShape`，列类型名与编码只由
  `mink.ColumnTypeName` / `mink.ColumnEncoding`（带形状时是
  `mink.ColumnEncodingWithShape`）决定。不要在命令层或驱动层再做一次类型转换。
- 测试函数名描述行为（`TestStopsAtFirstErrorAndSkipsRest`），不用 `Test1` 之类的编号。

## 新增驱动 checklist

以 ClickHouse 驱动（settings 透传与嵌套类型的样板）和 SQL Server 驱动（驱动交出的 Go
形状与核心约定不一致时的样板）为准，新增其它驱动时按顺序改这几处：

1. **注册**：新建 `driver/<engine>/<engine>.go`，在 `init()` 里调用
   `mink.Register(mink.Driver{Type: ..., Open: open, ValueShape: shape})`。`Open` 只负责把
   `mink.Spec` 变成驱动配置并打开一个句柄，然后 `SetMaxOpenConns(1)` /
   `SetMaxIdleConns(1)` / `SetConnMaxLifetime(0)`。MySQL 用 `sql.Open`；PostgreSQL 用
   `pgx.ParseConfig` + `stdlib.OpenDB(*cfg)`；ClickHouse 用 `clickhouse.OpenDB(*Options)`，
   避免 DSN 二次解析；SQL Server 用 `mssql.NewConnectorConfig(cfg)` + `sql.OpenDB`，
   不拼连接串（连接串会把密码拼进去，再被上游解析一遍）。Trino 用
   `trino.NewConnector(cfg)` + `sql.OpenDB`，并自建 `*http.Client`（代理与隧道拨号只能从
   `Spec` 来）。
   形状规则（`ValueShape`）提成包级导出变量，测试与注册共用一份。
   包装 `driver.Conn` 时探活方法必须叫 `Ping(ctx) error`（`driver.Pinger` 的签名）；
   写成 `PingContext` 会静默失去 pinger，`Open` 里的 `db.PingContext` 变成空操作，
   连接失败要等第一条语句才暴露。
2. **DSN / 配置与 TLS 映射**：连接串构造、协议切换、TLS 映射、非法组合报错都留在
   `driver/<engine>`；通用代码只认 `mink.Spec` 的字段和 `mink.TLS*` 常量。驱动必须
   拒绝自己表达不了的 TLS 模式，不许静默降级。PostgreSQL 的 `skip-verify` 映射成
   `sslmode=require`（加密、不校验证书），并应把 `sslrootcert`/`sslcert`/`sslkey`/
   `passfile` 显式置空，防止本机 libpq 环境或 `~/.pgpass` 改变信任链。ClickHouse 的 TLS
   只有开/关：`skip-verify` → 加密不校验证书（README 要写明不安全），`verify-full` →
   加密并校验证书链与主机名，`preferred` 没有等价语义，返回 `invalid_argument`。
   协议变体的接口默认端口（ClickHouse HTTP 8123）跟协议切换一起留在驱动，类型默认端口
   仍只写类型目录。
   SQL Server 的加密是客户端请求加服务端协商：`disable` → `EncryptionDisabled`，
   `preferred` → `EncryptionOff`（只加密登录包），`skip-verify` → `EncryptionRequired` +
   信任任意证书（README 写明不安全），`verify-full` → `EncryptionRequired` + 系统根证书
   校验证书链与主机名。证书校验只由 `TLSConfig.InsecureSkipVerify` 决定，四个模式都显式
   设置它，不依赖上游默认（不写 `encrypt` 的连接串默认信任任意证书）。
   用 `NewConnectorConfig` 而不是解析 DSN 时，上游不会再跑 `msdsn.Parse`：`Protocols`
   必须显式给（空列表会让驱动跳过拨号再用 nil 连接），其余默认值逐个照 Parse 补齐，并用
   一条「Config 与等价 DSN 解析结果逐字段相同」的测试钉住。
3. **类型目录**：在 `internal/datasource` 的 `types` 表里加条目（名字、驱动、
   `Kind`、默认端口、可选 `TLSModes`），按名字排序。`TLSModes` 为 nil 表示接受
   `mink.TLSModes` 全集；驱动表达不了某个模式时在这里收窄，`datasource add` 会在保存前
   返回 `invalid_argument`，而不是等到连接时才失败。同协议别名指向同一个驱动。
4. **类型保真**：先确认 `Rows.ColumnTypes()` 的 `DatabaseTypeName()` 在驱动的
   database/sql 适配层给出什么名字（pgx stdlib 给大写类型名；clickhouse-go 给
   `UInt64`、`Decimal(38, 9)`、`Nullable(Int32)` 这类 ClickHouse 类型语法）。
   - **值的 Go 形状**要按驱动实际返回的类型核对：ClickHouse 的窄整数是 `int8`…`uint32`，
     `Int128`/`Int256` 是 `big.Int`，`Decimal` 经 `driver.Valuer` 变成字符串，嵌套类型是
     带类型的切片/map。宽整数一律十进制字符串，绝不经过 `float64`；新的整数宽度只需
     在 `values.go` 的规范化 switch 里加 case。
   - **时间**由驱动注册的 `ValueShape` 决定：`TimeHintUTC` 输出带 `Z` 的 UTC 瞬时；
     `TimeHintDeclared` 让声明类型挑形状（PostgreSQL 的 DATE/TIMESTAMP/TIMESTAMPTZ）。
     声明类型可信但需要“日期只要日期”的库，把类型名放进 `DateTypes`（ClickHouse 的
     `Date`/`Date32`），这样 `TimeHintUTC` 下 DATETIME 类列仍是瞬时；SQLite 不声明
     `DateTypes`，所以它的 `DATE` 列不会被吞掉时间。
   - **嵌套类型**统一输出紧凑 JSON 文本，并在 `cols` 第三项标 `EncodingJSON`。驱动提供
     `NestedType` 谓词（ClickHouse 认 `Array(`/`Map(`/`Tuple(`，并剥掉
     `Nullable`/`LowCardinality` 包装），root package 只负责反射递归成 JSON；不要在
     `values.go` 写引擎分支或引擎类型名。`[]byte` 是陷阱：`Array(UInt8)` 的 Go 值就是
     `[]byte`，嵌套判定必须优先于 Base64 判定。
   - **驱动交出的 Go 形状和核心约定对不上时，在驱动层转换**，`mink.go` / `values.go`
     不许加引擎类型名分支，也不许为某个引擎加「通用」case。样板是 `driver/mssql`：
     go-mssqldb 把小数、money、GUID 交成 `[]byte`，把无时区的日期时间交成解码在 UTC 的
     `time.Time`，核心分不清它们和二进制列、瞬时。驱动包一层 Connector/Conn/Stmt/Rows，
     在 `Next` 里按 `DatabaseTypeName` 转成核心认识的规范 Go 值（文本或 `time.Time`），
     列类型名保持原名。无时区的挂钟时间不写成带 `Z` 的瞬时；`TIME` 只给时间，不编造
     日期；只有带偏移的类型才交给核心当瞬时。上游对不认识的类型 id 会 panic 的
     ColumnType 方法不要转发，转发的那一个用 `recover` 兜住并返回空名（核心按值嗅探）。
   - 输出契约（信封字段、`version`、`--full/--preview`、`skipped`、`a#2`、Base64 标记）
     不许改；新增第三个编码标记 `json` 是唯一扩展。
   - 驱动不报告 affected rows 时 `count` 保持 0（ClickHouse 写语句如此），README 与
     `sql execute --help` 要写明这不代表没写入。
5. **CLI**：`datasource add` 的 `--type` 帮助由类型目录自动生成，无需手写。
   如果新驱动需要新 flag，先问能否用 `--property` 表达。凭证仍然只走 `--password-env`，永远
   不加 `--password`。`--property` 只能透传驱动真的会读的参数：走类型化配置而不是 DSN 的
   驱动（如 SQL Server 的 `NewConnectorConfig`）要先核实 `Parameters` 在这条路径上是否
   生效，不生效就只暴露映射到类型化字段的白名单，其余键显式报错；TLS 与身份相关的键
   一律拒绝，`--property` 不能削弱 `--tls`。
6. **测试**：驱动配置 / DSN / TLS 表驱动测试 + 值成形表驱动测试（用驱动实际返回的 Go
   值；可用 `pgtype.Map` 这类类型库解码，ClickHouse 则直接构造
   `uint64`/`big.Int`/`[]byte`/`map` 形状并走 `NormalizeColumnValueWithShape`）+
   一个 fake driver 的端到端信封测试（证明 `cols` 第三项与 `Result.Rows` 的接线）+
   缺凭证的信封测试 + 更新类型目录、`mink version`、`datasource add --help` 这三处
   断言；真实服务器只放 gated 集成测试（环境变量 `MINK_TEST_<ENGINE>_DSN` 未设置时
   `t.Skip`）。
7. **文档**：README 的支持矩阵、TLS 说明、`count` 语义、嵌套类型是 JSON 的决定与
   “明确不做”清单；AGENTS 的分层表与本 checklist；CHANGELOG 加一条。`go build ./...`、
   `go vet ./...`、`go test ./... -count=1`、`gofmt -l .` 全绿才算完成。
8. **非 SQL 引擎**：如果引擎的语言没有 SQL 语义（SurrealQL、Cypher、GraphQL 这类），
   按关键字猜分类必然猜错，驱动必须声明 `QueryOnly: true`，让 `Conn.execStmt` 一律走
   查询路径、`outcome` 恒为 `rows`。同时声明 `Probe`（`datasource test` 用的探活语句，
   因为 `select 1` 在它的语言里可能不合法）。如果引擎的响应不是 `database/sql` 能直接
   表达的（例如 SurrealDB 的 schema-free 文档），驱动自己实现 `database/sql/driver` 的
   `Connector`/`Conn`/`Rows`，让 `Open` 仍然返回 `*sql.DB`，从而不碰 `Conn.Exec` 的
   其余部分。列与值的映射规则（并集列、JSON 嵌套、数值原文）写进 README 的输出契约，
   不要改通用层的信封。

## 改动的边界

- 只改本仓库工作区内的文件，不碰其它项目目录，不碰主 checkout。
- 不 `git push`；需要留痕就本地 commit。
- 新增行为先加测试：`go test ./...` 红了就不算完成。
- 发版说明只来自 `CHANGELOG.md` 的 `## <版本>` 段落（`scripts/release-notes.sh` 提取，
  workflow 用 `--notes-file`）；不要用 `--generate-notes` 兜底，段落缺失就让 workflow
  失败，不发没有正文的 release。
- 本地发版用 `scripts/build-release.sh <版本>` 出 `dist/`，再 `scripts/upload-release.sh
  <版本>` 同时发 GitHub、Gitee 与 GitCode；三个脚本都幂等，重跑不重复建 release、不重复传
  附件。Gitee 令牌取自 `gitee auth` 存的 `~/.config/gitee/credentials.yml`，走
  `Authorization: token` 头（查询参数形式会 401）；GitCode 走 `gc` CLI（未装或未登录时跳过）。
  制品内容与 CI 产出一致。

# Changelog

## Unreleased

- 凭据（credential）：新增 `internal/credential` 与 `~/.mink/credentials.json`
  （0600、目录 0700、2 空格缩进）。每条凭据有唯一名字、可选 username 和一条
  AES-256-GCM 密文（`key_id`/`nonce`/`ciphertext`，无明文字段）；AAD 绑
  `id + key_id`，密文搬到另一条凭据会校验失败。
- 主密钥 `~/.mink/key`：32 字节随机、0600，第一次写入密码时生成；
  `MINK_MASTER_KEY`（base64 的 32 字节）优先于文件。密钥缺失/不匹配/密文被改动统一
  返回 `credential_locked`，不 panic、不当空密码、不删凭据文件，message 提示
  `~/.mink/key` 与 `credentials.json` 一起备份。默认凭据全库最多一条。
- 数据源 `Spec` 增加 `credential`，`datasources.json` 升到 `version: 3`；`version: 1`
  与 `version: 2` 记录仍能读，v2 继续走 `password_env`。
- 密码解析优先级：`--credential` > 数据源 `credential` > `password_env` > 默认凭据 >
  `missing_credential`；数据源 username 非空时优先于凭据 username。
- CLI：`credential add|list|show|set-default|rename|remove|test|import-env`；没有
  `--password`，`--password-stdin` 读一行，TTY 下用 `golang.org/x/term` 隐藏输入；
  `list/show` 只输出元数据，绝不含明文或密文。新增错误码只有 `credential_locked` 与
  `credential_in_use`（`remove` 在被引用时拒绝并列出数据源，`--force` 才删）。
  `import-env` 把数据源从 `password_env` 切到凭据，变量名保留。
- 所有命令通过 root persistent flag 接受 `--json`（无效但被接受，JSON 本来就是唯一
  输出格式），避免 agent 在一处学会后在另一处撞 `unknown flag`。
- 新增直接依赖 `golang.org/x/term` v0.49.0（隐藏输入），仍是 Go 1.27.0。
- README 增加「凭据」一节（存储、加密、主密钥、复用优先级、威胁模型边界），并写明
  这一版不做系统钥匙串与 TUI 向导。
- 数据源模型扩展：`Spec` 增加 host / port / username / password_env / database /
  tls / props，仍存 `~/.mink/datasources.json`（0600、2 空格缩进）；`version: 1` 的
  SQLite 记录可以原样读取，写入时升级（连接字段为 `version: 2`，凭据字段出现后为
  `version: 3`）。
- 凭证只存环境变量名（`--password-env`），密码不落盘、不进 argv；运行时变量未设置
  返回 `missing_credential`，message 点名该变量。
- 新驱动 `driver/mysql`（go-sql-driver/mysql v1.11.0）：`parseTime=false`、
  `interpolateParams=false`、`charset=utf8mb4`；TLS 映射 `disable`/`skip-verify`/
  `preferred`/`verify-full`，不支持的映射显式报错。
- `--type` 支持 mysql、mariadb、greatsql、tidb、starrocks、doris、oceanbase，
  默认端口写在数据源层。
- 类型保真：`DECIMAL`/`NUMERIC`/`BIGINT UNSIGNED` 与 `DATETIME`/`TIMESTAMP`/`DATE`
  按服务器原文输出字符串，`BLOB`/`BINARY`/`BIT` 走 Base64；声明类型为空时按值
  嗅探列类型，不留空、不写 `unknown`。
- 新驱动 `driver/pg`（pgx v5 stdlib）：`--type` 支持 postgres、postgresql、pgsql
  （5432）、cockroach、cockroachdb、crdb（5432）、yugabyte、yugabytedb、yb（5433）。
  TLS 映射 `disable` → `disable`、`skip-verify` → `require`（加密、不校验证书）、
  `preferred` → `prefer`、`verify-full` → `verify-full`；`sslrootcert`/`sslcert`/
  `sslkey`/`passfile` 固定为空，不受本机 libpq 配置影响。
- PostgreSQL 类型保真：`numeric` 以精确十进制文本输出（含 `NaN`、`Infinity`），
  `date` → `YYYY-MM-DD`，无时区 `timestamp` → ISO 字符串，`timestamptz` →
  RFC3339Nano；`bytea` 走 Base64；数组按 `{1,2,3}` 文本输出；`json`/`jsonb`、
  `uuid`、`inet`、`cidr`、`macaddr` 原文字符串。`mink.NormalizeColumnValue` 成为
  值规范化的入口，`NormalizeValue` 保持原有行为。
- 修正时间成形：时间形状改由驱动注册时声明的 `TimeHint` 决定（PostgreSQL 用
  `TimeHintDeclared`，SQLite 用 `TimeHintUTC`）。SQLite 的 `TIMESTAMP`/`DATETIME`
  列不再吞掉 UTC 的 `Z`；PostgreSQL `timestamptz` 统一按 UTC 输出（`Z` 结尾），
  瞬时不丢，服务器原始偏移不可恢复。MySQL 文本时间与整数输出未变。
- 新驱动 `driver/clickhouse`（ClickHouse/clickhouse-go v2.52.0，native 协议）：
  `--type clickhouse`，默认端口 9000；`--property protocol=http` 改走 HTTP 接口
  （默认 8123）。TLS 映射 `disable` → 不加密、`skip-verify` → 加密但不校验证书
  （不安全，README 已写明）、`verify-full` → 加密并校验证书链与主机名；
  `preferred` 没有等价语义：`datasource add` 返回 `invalid_argument`，驱动也拒绝该
  模式，不静默降级。
- ClickHouse 类型保真：`Int8`…`UInt64`、`Int128`/`Int256`、`UInt128`/`UInt256`
  一律十进制字符串，`UInt64` 上限不经过 `float64`；`Decimal(P,S)` 是精确十进制
  文本；`Float32`/`Float64` 用最短往返表示；`Date`/`Date32` → `YYYY-MM-DD`，
  `DateTime`/`DateTime64(P)` → UTC 的 RFC3339Nano；`Nullable(T)` 保留 JSON
  `null`；`Enum`、`UUID`、`IPv4`/`IPv6`、`FixedString` 是原文字符串。ClickHouse
  的写语句不报告 affected rows，`count` 可能是 0。
- 通用层新增能力（与引擎无关）：驱动可在注册时声明 `ValueShape`——日期型列名
  （`DateTypes`）和嵌套类型谓词（`NestedType`）。嵌套类型（`Array`/`Map`/`Tuple`）
  输出紧凑 JSON 文本，并在 `cols` 第三项标 `json`；这是对 issue #3 中“按
  ClickHouse 文本表示”的收窄，README 写明了理由。原有 Base64 标记与其余输出契约
  未变。

## 0.0.1 - 2026-12-11

首个发布版本。

- 库：`mink.Open` / `Conn.Exec` / `Conn.Close`；按序执行、首错即停、不重放，一条 `Stmt`
  一条语句，值规范化只有 `mink.NormalizeValue` 一个入口。
- CLI：`datasource add|list|show|remove|test`、`sql execute`、`version`；stdout 只有一个
  JSON 对象，退出码等于 `success`。
- 输出契约：数值一律字符串，二进制列 Base64 且编码写进 `cols` 第三项，重复列名变成
  `a#2`，`count` 在查询里是总行数（不受 `--preview` 截断影响）。
- 发布：Linux / macOS 的 amd64 与 arm64 制品、`checksums.txt`，`scripts/install.sh`
  一键安装。
- 依赖：Go 1.27.0，cobra 1.10.2、pflag 1.1.0、modernc.org/sqlite 1.64.0。

# Changelog

## Unreleased

- 数据源模型扩展：`Spec` 增加 host / port / username / password_env / database /
  tls / props，仍存 `~/.mink/datasources.json`（0600、2 空格缩进）；`version: 1` 的
  SQLite 记录可以原样读取，写入时升级为 `version: 2`。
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

# 支持矩阵

一个驱动可以服务多种同协议数据库，`--type` 决定默认端口；默认端口属于数据源层，
新增驱动不应把端口写死在驱动里。

| `--type` | 驱动 | 默认端口 | 说明 |
| --- | --- | --- | --- |
| `clickhouse` | `clickhouse` | 9000 | ClickHouse native；`--property protocol=http` 走 HTTP 8123 |
| `mysql` | `mysql` | 3306 | MySQL |
| `mariadb` | `mysql` | 3306 | MariaDB |
| `greatsql` | `mysql` | 3306 | GreatSQL |
| `tidb` | `mysql` | 4000 | TiDB |
| `starrocks` | `mysql` | 9030 | StarRocks |
| `surrealdb` | `surrealdb` | 8000 | SurrealDB HTTP `/sql` 端点；`--database ns/db` |
| `redis` | `redis` | 6379 | Redis；`--command` 给命令，`--database` 是 DB 编号 0-15 |
| `doris` | `mysql` | 9030 | Apache Doris |
| `oceanbase` | `mysql` | 2881 | OceanBase（MySQL 模式） |
| `databend` | `mysql` | 3307 | Databend 的 MySQL 线协议端口；`mysql` 驱动的别名 |
| `singlestore` | `mysql` | 3306 | SingleStore；`mysql` 驱动的别名 |
| `vitess` | `mysql` | 15306 | Vitess，连 vtgate 的 MySQL 协议端口；`mysql` 驱动的别名 |
| `polardb` | `mysql` | 3306 | PolarDB MySQL 版；`mysql` 驱动的别名 |
| `mssql` | `mssql` | 1433 | SQL Server 与 Azure SQL（TDS 协议）；只支持 SQL 认证 |
| `sqlserver` | `mssql` | 1433 | `mssql` 的别名 |
| `trino` | `trino` | 8080 | Trino（HTTP 客户端协议）；`--database` 是 `catalog/schema`，不连 Presto |
| `postgres` | `postgres` | 5432 | PostgreSQL |
| `postgresql` | `postgres` | 5432 | `postgres` 的别名 |
| `pgsql` | `postgres` | 5432 | `postgres` 的别名 |
| `pgvector` | `postgres` | 5432 | 装了 pgvector 扩展的 PostgreSQL；`postgres` 驱动的别名 |
| `timescaledb` | `postgres` | 5432 | TimescaleDB；`postgres` 驱动的别名 |
| `greenplum` | `postgres` | 5432 | Greenplum；`postgres` 驱动的别名 |
| `gaussdb` | `postgres` | 8000 | GaussDB（华为云实例默认端口 8000，不是 5432）；`postgres` 驱动的别名 |
| `hologres` | `postgres` | 80 | Hologres（阿里云实例端口 80，不是 5432）；`postgres` 驱动的别名 |
| `redshift` | `postgres` | 5439 | Amazon Redshift；`postgres` 驱动的别名 |
| `questdb` | `postgres` | 8812 | QuestDB 的 PostgreSQL 线协议端口；`postgres` 驱动的别名 |
| `polardb-pg` | `postgres` | 5432 | PolarDB PostgreSQL 版；`postgres` 驱动的别名 |
| `cockroach` | `postgres` | 5432 | CockroachDB |
| `cockroachdb` | `postgres` | 5432 | `cockroach` 的别名 |
| `crdb` | `postgres` | 5432 | `cockroach` 的别名 |
| `yugabyte` | `postgres` | 5433 | YugabyteDB（YSQL） |
| `yugabytedb` | `postgres` | 5433 | `yugabyte` 的别名 |
| `yb` | `postgres` | 5433 | `yugabyte` 的别名 |
| `sqlite` | `sqlite` | — | 本地文件 |
| `sqlite3` | `sqlite3` | — | `sqlite` 的别名 |

标了「驱动别名」的行没有自己的驱动，只是把 `--type` 映射到所属线协议的驱动和一个默认
端口。mink 只保证线协议这一层：TLS 模式按所属驱动映射（见下文），不因为这些名字收窄；
引擎私有的认证握手、类型和 SQL 方言不做适配，服务端是否在默认端口上接受 TLS 也由
服务本身决定。GaussDB 默认的 SHA256 认证握手不属于 PostgreSQL 协议，`postgres` 驱动不会
做这个握手；要连 GaussDB，按 openGauss 驱动文档的做法，把 `password_encryption_type`
设为 0（md5）、`pg_hba.conf` 用 md5，再重设账号密码。这一条没有对着真实 GaussDB 实测。

`mssql` 驱动走 TDS 协议，SQL Server 与 Azure SQL 都用它，不另设 Azure SQL / Synapse
别名。它只支持 SQL 认证：`--username` 必填，且不能是 `DOMAIN\user` 这种 Windows 账号
（连接前报错）。Azure SQL 上建于 master 的 SQL 登录名通常写作 `user@server`（数据库里的
contained user 不用），直接给即可；Azure AD、访问令牌与 Windows 集成认证不做。这一条没有
对着真实 Azure SQL 实测。

凭证有两种来源：`--credential prod-app` 指向 `~/.mink/credentials.json` 里加密保存的
凭据，或 `--password-env APP_DB_PASSWORD` 只存变量名、连接时读环境变量。密码本身
不落盘为明文、不进 argv。解析优先级见下文「凭据」。

TLS 由 `--tls` 选择：`disable`（默认）、`skip-verify`、`preferred`、`verify-full`。
驱动不支持的映射会显式报错，不会静默降级成明文。

任意网络类型都可以再经 SSH 跳板机访问（`--ssh <alias>` 或 `--ssh-host`），一次调用
一条隧道，见下文「通过 SSH 跳板机连库」。

PostgreSQL 的 `sslmode` 没有 `skip-verify`，驱动把它映射成 `require`：连接加密，但
不校验服务器证书。这正是 `skip-verify` 的含义，不存在“不校验也不加密”的可表达值，
所以没有模式需要因此被拒绝。其余映射是 `disable` → `disable`、`preferred` → `prefer`、
`verify-full` → `verify-full`（系统根证书 + 主机名校验）。库调用方也可以直接传
PostgreSQL 的 `require` 拼写，它和 `skip-verify` 落点相同。驱动会把 `sslrootcert`、
`sslcert`、`sslkey`、`passfile` 固定为空，避免本机 libpq 环境变量或 `~/.pgpass`
改变信任链或补上调用方没有配置的客户端证书。

ClickHouse 的 TLS 只有开和关：`disable` → 不加密；`verify-full` → 加密，并用系统根证书
校验证书链与主机名；`skip-verify` → 加密但不校验证书，**这不安全**，只有在你信任网络
路径（或服务器证书不受公共 CA 签发）时使用。`preferred` 在 ClickHouse 没有等价语义，
驱动显式返回 `invalid_argument`，不会静默降级成明文；`datasource add` 也会在保存前
拒绝它。

SurrealDB 走 HTTP：`disable`（默认）是 `http://`，`skip-verify` 是 `https://` 但不校验
证书（**不安全**，同样只在信任网络路径时用），`verify-full` 是 `https://` 并校验证书链
与主机名。它同样没有 `preferred` 的等价语义，`datasource add` 会在保存前拒绝。
`--database` 一次给 namespace 和 database 两段（`ns/db`，按第一个 `/` 切）；只给 `db`
时 namespace 用 SurrealDB 自己的默认值 `test`，也可以用 `--property ns=<ns>` 覆盖
namespace。SurrealQL 里没有 `select 1`，所以 `datasource test` 探活用 `RETURN 1`。
SSH 跳板机隧道同样适用：拨号地址走隧道，TLS 仍按真实主机名校验。

Redis 走原生命令协议，不是 SQL。`--command` 直接给 Redis 命令（按空格拆分，支持引号包裹
的参数，如 `SET key "value with spaces"`），一次调用一条命令；驱动声明为 `QueryOnly`，
所有命令都按查询处理、结果恒为 `rows`，不靠 SQL 关键字猜。`datasource test` 的探活用
`PING`。`--database` 是 Redis 的 DB 编号（0-15，默认 0），不是库名。认证只有密码：
`--username` 不用（Redis 没有用户名概念），密码从 `--password-env` 或 `--credential` 来；
不配置密码就是匿名访问（不再报 `missing_credential`），适合无鉴权或走受信网络的实例。

Redis 的 TLS 三档，`preferred` 被拒绝：

| `--tls` | 行为 |
| --- | --- |
| `disable` | 明文 TCP |
| `skip-verify` | TLS，**不校验证书**（**不安全**，只在信任网络路径时用） |
| `verify-full` | TLS，用系统根证书校验链与主机名 |
| `preferred` | 没有等价语义（Redis 是明文或 TLS，无“服务端支持就加密”的握手），`datasource add` 在保存前返回 `invalid_argument` |

`--property` 只认六个键：`dial_timeout`、`read_timeout`、`write_timeout`（Go duration）、
`pool_size`（正整数，默认 1——mink 一次调用只开一条连接）、`pool_timeout`（Go duration）
与 `binary_keys`（布尔，默认 false）。TLS 与身份相关的键（`tls`、`password`、`addr`、
`db`、`username` 等）报 `controlled by mink`，别的键报 `not supported`。

Redis 命令结果按返回的 Go 值形状封装：字符串 → 一列 `value`（`string`）；整数 → 一列
`value`（`integer`）；列表/集合 → 每个元素一行，列类型跟着元素走：全是字符串时是
`string`、全是整数时是 `integer`（值按普通标量输出，不加 JSON 引号），混合元素或含嵌套
（`[]any`/`map`，如 `JSON.GET`、`COMMAND INFO` 的模块返回）时是 `array` 并在 `cols` 第三
项标 `json`，每个单元格输出紧凑 JSON 文本（嵌套值只编码一次，不会出现 `"\"a\""` 这种双重
引号）；哈希（`HGETALL` 这类）→ 每个键一列、一行；`nil`（如 `GET` 不存在的键）→ 一列
`value`（`null`），值 `null`。
整数是 `int64`，直接输出；没有浮点数。字符串默认按 UTF-8 处理，Redis 的字符串可以是任意
字节，需要二进制时用 `--property binary_keys=true` 打开 Base64 编码（`cols` 第三项标
`base64`）。不支持事务、Pub/Sub、Streams、Lua 脚本里的长会话、连接复用：mink 一次调用
一条命令，不维护长连接。
SSH 跳板机隧道同样适用：拨号地址走隧道，TLS 仍按真实主机名校验。

SQL Server（TDS）的加密由 `--tls` 显式选择，四个模式都能表达，不依赖驱动的默认值
（驱动对不写 `encrypt` 的连接串默认信任任意证书）：

| `--tls` | 行为 |
| --- | --- |
| `disable` | 请求不加密；服务端强制加密时改为加密并校验证书（自签名证书会连接失败） |
| `preferred` | 登录包加密（服务端支持 TLS 时），**不校验证书**；服务端要求全程加密时全程加密 |
| `skip-verify` | 全程加密，**不校验证书**（**不安全**，只在信任的网络路径上用） |
| `verify-full` | 全程加密，用系统根证书校验证书链与主机名（TLS 1.2 起） |

`preferred` 和 MySQL、PostgreSQL 的 `preferred` 含义一致：防被动窃听，不防冒充服务端的
中间人；要防中间人用 `verify-full`。服务端把连接路由到另一台主机（可用性组、Azure SQL
重定向）时，`verify-full` 按路由后的主机名校验证书。TDS 8.0 的 `strict` 加密不暴露。
SSH 隧道下拨号地址是 `127.0.0.1:<端口>`，证书仍按数据源的真实 `host` 校验。

SQL Server 的 `--property` 只认四个键：`dial_timeout`（TCP 连接超时，Go duration，
默认 15s）、`connection_timeout`（每次网络读写的超时，不是整条连接的总时长）、
`app_name`（登录包里的应用名，默认 `mink`）与 `workstation_id`（登录包里的主机名，
默认取本机主机名）。其余键一律报错：`encrypt`、`trustservercertificate`、`certificate`、
`hostnameincertificate`、`host`、`port`、`user id`、`password`、`database`、`instance`、
`columnencryption` 这类 TLS 与身份相关的键报 `controlled by mink`，别的键报
`not supported`——`--property` 不能削弱 `--tls`。

Trino 走 HTTP 客户端协议（`X-Trino-*` 头），不是 JDBC，也不是 Presto 的协议，所以没有
`presto` 别名。认证只有 basic：`--username` 必填（客户端的 DSN 要求有用户），密码从
credential 或 `--password-env` 来。`--tls` 三档可选，`preferred` 被拒绝：

| `--tls` | 行为 |
| --- | --- |
| `disable` | `http://`，不加密；此时**不能带密码**，客户端直接拒绝，驱动报 `a password requires TLS` |
| `skip-verify` | `https://`，加密但**不校验证书**（**不安全**，只在信任网络路径时用） |
| `verify-full` | `https://`，用系统根证书校验证书链与主机名 |
| `preferred` | 没有等价语义（客户端协议没有“服务端支持就加密”的握手），`datasource add` 在保存前返回 `invalid_argument` |

`--database` 一次给 catalog 和 schema 两段（`hive/default`，按第一个 `/` 切）；只给
`hive` 时 schema 用会话默认值，留空则都用会话默认值。`--property` 只认六个键：
`source`（`X-Trino-Source`，默认 `mink`）、`time_zone`（会话时区，默认 `UTC`）、
`naive_time_zone`（无时区时间值的解码时区，默认 `UTC`）、`http_proxy` 与 `socks_proxy`
（`host:port`，互斥）、`query_timeout`（单条语句的超时，Go duration）。两个时区默认钉成
`UTC`，否则结果取决于运行 mink 的机器的本机时区。HTTP 代理只从 `--property` 来，
**不读** `HTTP_PROXY`/`HTTPS_PROXY` 环境变量；同理 `--property` 不能改 TLS、身份、
catalog/schema 或重试设置，这些键报 `controlled by mink`。OAuth2、浏览器外部认证、
JWT/access token、Kerberos、客户端证书都不做。

语句不会重发：客户端默认对每条 HTTP 请求重发 20 次（429/502/503/504 都算），
`POST /v1/statement` 也在其中——服务端已经执行、响应在代理处丢掉时，重发会让写语句执行
两次。驱动把 `request_retry_max_attempts` 钉成 1，所以整个连接只发一次，取结果的 GET
也不再重试；代价是这些瞬时错误直接报成 `statement_failed`，交给调用方决定。

本机没有 Docker 也能开发：单元测试不连真实服务器；只有设置了 `MINK_TEST_MYSQL_DSN`
时 `driver/mysql` 的集成测试才运行，只有设置了 `MINK_TEST_PG_DSN` 时 `driver/pg`
的集成测试才运行，只有设置了 `MINK_TEST_CLICKHOUSE_DSN` 时 `driver/clickhouse` 的
集成测试才运行，只有设置了 `MINK_TEST_SSH_TARGET` 时 SSH 隧道的 gated 集成测试才运行，
只有设置了 `MINK_TEST_SURREALDB_DSN` 时 `driver/surrealdb` 的集成测试才运行，
只有设置了 `MINK_TEST_MSSQL_DSN` 时 `driver/mssql` 的集成测试才运行，
只有设置了 `MINK_TEST_TRINO_DSN` 时 `driver/trino` 的集成测试才运行，
否则 `t.Skip`。隧道本身有一条默认就跑的进程内测试：测试进程里起一个最小 SSH 服务端
（含 `direct-tcpip` 转发）和一个 echo 服务，走真实字节往返，不需要 Docker 或跳板机。

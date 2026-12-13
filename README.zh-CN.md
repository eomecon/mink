# mink

<p align="right">
  <strong>简体中文</strong> | <a href="README.md">English</a>
</p>

[![CI](https://github.com/eomecon/mink/actions/workflows/ci.yml/badge.svg)](https://github.com/eomecon/mink/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/eomecon/mink)](https://github.com/eomecon/mink/releases)
[![Go Reference](https://pkg.go.dev/badge/github.com/eomecon/mink.svg)](https://pkg.go.dev/github.com/eomecon/mink)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

面向 agent 的数据库 CLI 与 Go 库：一条语句一条 JSON，密码不进命令行，可经 SSH 跳板机连库。

[安装](#安装) • [30 秒上手](#30-秒上手) • [支持矩阵](#支持矩阵) • [输出契约](#输出契约) • [明确不做](#明确不做)

## 30 秒上手

```sh
# 1. 安装
curl -fsSL https://eomecon.com/mink/install.sh | sh

# 2. 建一个本地数据源
mink datasource add --name local --type sqlite --path ./app.db

# 3. 执行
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

## 目录

- [30 秒上手](#30-秒上手)
- [特性](#特性)
- [安装](#安装)
- [支持矩阵](#支持矩阵)
- [示例](#示例)
- [真实输出](#真实输出)
- [输出契约](#输出契约)
- [执行语义](#执行语义)
- [数据源](#数据源)
- [凭据](#凭据)
- [通过 SSH 跳板机连库](#通过-ssh-跳板机连库)
- [作为库使用](#作为库使用)
- [明确不做](#明确不做)
- [开发](#开发)
- [发布](#发布)
- [Security](#security)
- [Contributing](#contributing)
- [Maintainers](#maintainers)
- [许可](#许可)

## 特性

- **一条语句一条 JSON**：stdout 只有一个 JSON 对象，进度走 stderr，退出码等于 `success` 字段。agent 解析零歧义。
- **密码不进命令行**：只从环境变量或加密凭据库来，不进 argv、不进日志、不进错误信息。
- **SSH 跳板不改证书校验名**：多级 ProxyJump，证书仍按数据源的真实主机名校验，隧道不降低 TLS。
- **类型保真**：宽整数、精确小数、无时区时间、嵌套结构都不走样，每个驱动按自己的规则成形。
- **update 自动选源**：按出口地区从 GitHub、Gitee 或 GitCode 取新版，识别失败静默回落 GitHub。

## 安装

### 一键安装（Linux / macOS）

```sh
curl -fsSL https://eomecon.com/mink/install.sh | sh
```

脚本按 `uname` 选平台，下载同目录的 `checksums.txt` 校验 SHA-256，装到 `/usr/local/bin`
（不可写时退回 `~/.local/bin`）。交互式运行时会提示选择下载源（GitHub 或 Gitee）；管道输入时默认 GitHub。

指定下载源或版本：

```sh
curl -fsSL https://eomecon.com/mink/install.sh | sh -s -- --repo gitee
curl -fsSL https://eomecon.com/mink/install.sh | sh -s -- --repo gitcode
curl -fsSL https://eomecon.com/mink/install.sh | sh -s -- --repo github v0.4.0
curl -fsSL https://eomecon.com/mink/install.sh | sh -s -- v0.4.0
```

环境变量：

```sh
MINK_INSTALL_DIR=$HOME/bin sh <(curl -fsSL https://eomecon.com/mink/install.sh)
```

`MINK_BASE_URL` 可以指向镜像（需同时给 `MINK_VERSION`），脚本只认
`mink_<version>_<os>_<arch>.tar.gz` 和 `checksums.txt` 两个文件名。

### 发布制品

| 平台 | 文件 |
| --- | --- |
| Linux x86-64 | `mink_0.4.0_linux_amd64.tar.gz` |
| Linux arm64 | `mink_0.4.0_linux_arm64.tar.gz` |
| macOS Apple silicon | `mink_0.4.0_darwin_arm64.tar.gz` |
| macOS Intel | `mink_0.4.0_darwin_amd64.tar.gz` |

压缩包里是 `mink`、`LICENSE`、`README.md`；`checksums.txt` 是四个包的 SHA-256。纯 Go
编译，不需要 cgo，也没有运行时依赖。

国内镜像在 [Gitee](https://gitee.com/eomecon/mink/releases) 与 [GitCode](https://gitcode.com/eomecon/mink/releases) 上有同一批制品。装镜像版用 `--repo gitee` 或 `--repo gitcode`：

```sh
curl -fsSL https://eomecon.com/mink/install.sh | sh -s -- --repo gitee
curl -fsSL https://eomecon.com/mink/install.sh | sh -s -- --repo gitcode
```

### 升级

装好之后不必再跑脚本：`mink update` 会下载 release、核对 `checksums.txt`、把当前
二进制换成新版，旧的留成 `<名字>.bak-<旧版本>`。

```sh
mink update --check      # 只看当前版本与最新版本，不下载不写盘
mink update              # 升到最新
mink update --repo gitee # 指定源：github / gitee / gitcode
mink update --version 0.4.0
mink update --version 0.0.9 --allow-downgrade  # 降级要显式同意
mink update --no-backup  # 不保留旧版
```

`--repo` 选源，和 `scripts/install.sh` 认同一套：`github`、`gitee`、`gitcode`。
不给 `--repo` 也不给 `--base-url` 时，`mink update` 会请求一次
`https://ipinfo.io/country`（3 秒超时），`CN` → Gitee，其余 → GitHub；识别失败
（超时、非 200、空 body、被墙）静默回落 GitHub，不会让升级失败。识别只做一次，
`--check` 也一样。结果里 `source` 字段给出实际使用的 release 根，方便确认这次升级
走的是哪个源。

`--base-url`（或 `MINK_BASE_URL`）指向任意镜像，优先级高于 `--repo`；同时给
`--base-url` 和 `--repo` 会报 `invalid_argument`，不会静默取其一。镜像没有
"latest" 跳转也没有 Gitee v5 API，必须同时给版本（`--version` 或 `MINK_VERSION`）。

版本按 `X.Y.Z` 比较，带 `-rc1` 这类预发布后缀时低于同号正式版（`1.0.0-rc1 <
1.0.0`），数字段按数值比较（`0.10.0 > 0.9.0`）。不带 `--version` 时，latest 不比
当前版本新就报 `up_to_date: true` 并直接返回，不下载；`--version` 低于当前版本
默认拒绝（`refusing to downgrade ...; pass --allow-downgrade`），加
`--allow-downgrade` 才会装，结果里 `downgrade: true`。

校验是硬门槛：`checksums.txt` 里没有该资产的行、或哈希对不上，都会中止，
原文件一个字节都不动，临时文件也一并清掉。替换是「写同目录临时文件 → fsync →
rename」，所以不会出现半截二进制。压缩包下载上限 64 MiB，解压出的单个文件上限
128 MiB，超限同样中止并报出限值与实际字节数。

替换前会先运行一次下载来的二进制，`version` 报出的版本与目标不一致就中止：坏包
不会落地，也不会留下 `.bak`。目标若是符号链接（Homebrew、`~/.local/bin` 的 shim），
替换发生在链接指向的真实文件上，链接本身保留；结果里 `installed` 是真实路径，另
有 `path` 给出传入的那个链接路径（两者相同时省略）。

`--base-url` / `MINK_BASE_URL` 用 `http://` 且不是本机时，stderr 会打一行警告：
`checksums.txt` 与资产同源，明文下两者可以被一起替换。checksum 只防下载损坏与
截断，不防发布源本身被攻破。旧的 `<名字>.bak-<版本>` 会一直累积，需要手工清理。

### 从源码

需要 Go 1.27 或更高（`go.mod` 的 `go` 指令是下限，`modernc.org/sqlite` 自身要求 1.26）。

```sh
go build -o bin/mink ./cmd/mink   # 本地构建
go install github.com/eomecon/mink/cmd/mink@latest
```

## 支持矩阵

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

## 示例

```sh
# 1. 保存一个数据源（相对路径会解析成绝对路径）
mink datasource add --name local --type sqlite --path ./app.db

# 1b. 保存一个 MySQL 家族数据源；密码来自环境变量
export APP_DB_PASSWORD='...'
mink datasource add --name app --type mysql --host 127.0.0.1 \
  --username app --password-env APP_DB_PASSWORD --database app --tls preferred

# 1b2. 或者先把密码存成加密凭据，再让数据源引用它（不依赖每次 export）
printf '%s\n' "$PASSWORD" | mink credential add --name prod-app --username app --password-stdin --default
mink datasource add --name app2 --type mysql --host 127.0.0.1 \
  --username app --credential prod-app --database app

# 1b3. 已有 password_env 的数据源可以一次性迁移到凭据，变量名保留
mink credential import-env app

# 1c. 保存一个 PostgreSQL 家族数据源；同协议的库换 --type 即可，默认端口跟着类型走
#     （--type yugabyte 是 5433，--type redshift 是 5439，--type hologres 是 80）
export PG_PASSWORD='...'
mink datasource add --name pg --type postgres --host 127.0.0.1 \
  --username app --password-env PG_PASSWORD --database app --tls verify-full

# 1d. 保存一个 ClickHouse 数据源；protocol=http 时改走 HTTP 接口（默认 8123）
export CH_PASSWORD='...'
mink datasource add --name ch --type clickhouse --host 127.0.0.1 \
  --username default --password-env CH_PASSWORD --database app --tls verify-full

# 1e. 保存一个 SurrealDB 数据源；--database 给 namespace/database
export SURREAL_PASSWORD='...'
mink datasource add --name surreal --type surrealdb --host 127.0.0.1 \
  --username root --password-env SURREAL_PASSWORD --database test/app

# 1f. 保存一个 SQL Server 数据源；Azure SQL 同样用 --type mssql，用户名形如 user@server
export MSSQL_PASSWORD='...'
mink datasource add --name mssql --type mssql --host db.internal \
  --username app --password-env MSSQL_PASSWORD --database app --tls verify-full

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
- **数值一律输出为字符串**：`integer`、`bigint`（含 2^63-1）、`BIGINT UNSIGNED`、
  `DECIMAL`/`NUMERIC`、浮点都按字符串给，避开 JSON number 对 64 位整数与精度的损失。
- **时间保持服务器原文（MySQL）**：MySQL 的 `DATETIME`/`TIMESTAMP`/`DATE` 不经过驱动的
  `parseTime`，原样以字符串返回，不做时区换算。
- **PostgreSQL 时间按声明类型成形**：pgx 把 `date`/`timestamp`/`timestamptz` 交给 mink
  时是 `time.Time`。`date` → `YYYY-MM-DD`；无时区的 `timestamp` →
  `YYYY-MM-DDTHH:MM:SS[.fraction]`，不加 `Z`；`timestamptz` → RFC3339Nano，统一按 UTC
  输出（`Z` 结尾）。瞬时不丢，但服务器渲染时的原始偏移不可恢复；要看服务器原文就用
  `col::text`。同一条记录在东京和上海的机器上输出相同，`--full` 结果可以哈希比对。
- **SQLite 时间一律是瞬时**：SQLite 不强制列类型，`TIMESTAMP`/`DATETIME` 只是提示。驱动
  声明所有 `time.Time` 按 UTC 的 RFC3339Nano 输出，所以 `'2026-12-11T05:00:00Z'` 仍是
  `2026-12-11T05:00:00Z`，不会因为列声明成 `TIMESTAMP` 就吞掉 `Z`。
- **PostgreSQL 数值不过 `float64`**：`numeric`/`decimal` 以服务器文本发送，`NaN`、
  `Infinity`、`-Infinity` 与高精度小数都原样输出；`money` 同样是服务器原文（受
  `lc_monetary` 影响，可能是 `$1,234.56` 这种形式）。若驱动把 `pgtype.Numeric` 作为
  值交上来，走它的 `driver.Valuer` 文本，不经过浮点。
- **PostgreSQL 数组是文本**：`int4[]`、`text[]` 等按 `{1,2,3}` 输出，不转成 Go 切片
  再编码；`json`/`jsonb` 按服务器发来的原文输出，不解析、不重排；`uuid`、`inet`、
  `cidr`、`macaddr` 是原文字符串；`bytea` 走 Base64 并在 `cols` 第三项标 `base64`。
- **ClickHouse 的类型保真**：`Int8`…`Int64`、`UInt8`…`UInt64`、`Int128`/`Int256`、
  `UInt128`/`UInt256` 一律是十进制字符串；`UInt64` 上限 `18446744073709551615` 不经过
  `float64`，逐位保留。`Decimal(P,S)` 是精确十进制文本（`123.456`、`0.000000001`），
  不用科学计数法。`Float32`/`Float64` 用最短往返表示（`strconv.FormatFloat` 的 `'g'`，
  `-1` 精度）。`Date`/`Date32` → `YYYY-MM-DD`；`DateTime`/`DateTime64(P)` → UTC 的
  RFC3339Nano（`Z` 结尾），和 PostgreSQL 的 `timestamptz` 一致。`Nullable(T)` 的 NULL
  仍是 JSON `null`，非空按 `T` 成形。`Enum8`/`Enum16`、`UUID`、`IPv4`/`IPv6`、
  `FixedString` 是原文字符串。
- **ClickHouse 的嵌套类型是 JSON 文本**：`Array(T)`、`Map(K,V)`、`Tuple(...)` 统一输出
  紧凑 JSON 文本，并在 `cols` 第三项标 `json`，例如 `Array(UInt8)` → `"[1,2,3]"`、
  `Map(String, UInt8)` → `"{\"a\":1}"`。这是对
  [issue #3](https://github.com/eomecon/mink/issues/3) 里“按 ClickHouse 文本表示”的
  收窄：ClickHouse 的文本表示要在这里重新实现一遍它的转义规则，收益不如直接给结构化
  JSON，调用方解析也更省事。嵌套值内部的 `time.Time` 仍按 UTC RFC3339Nano 写成字符串，
  `Nullable` 元素写成 `null`。
- **ClickHouse 的 `count` 可能为 0**：驱动对 INSERT 不一定报告 affected rows，mink 取
  驱动给的值，取不到时是 `0`。`count: 0` 不代表没写入，判断写入结果要看 `success` 或
  另跑一条查询。
- **SurrealDB 的列是并集**：一条 SurrealQL 可能返回若干文档，而文档字段逐行不同
  （schema-free）。列 = 该语句所有返回对象的 key **并集**，顺序按首次出现；某行没有这个
  key 时值是 JSON `null`，不会错位。列类型名是粗粒度 JSON 形状标签：
  `object`/`array`/`number`/`string`/`boolean`；没有任何一行能提供类型的列（全为 `null`）
  标 `any`。空结果没有列可推断，`cols` 是空数组。
- **SurrealDB 的数值是原文**：整数是 64 位，驱动解码响应时用 `json.Decoder.UseNumber()`，
  `9223372036854775807` 与 `1.25` 都按字符串原样输出，不经过 `float64`（不会变成
  `9.223372036854776e+18`）。嵌套结构里的数字同样保留原文。
- **SurrealDB 的嵌套值是 JSON 文本**：对象与数组输出紧凑 JSON（`json.Marshal`），`cols`
  第三项标 `json`；`null` 保持 JSON `null`，全为 `null` 的列第三项为空。
- **SurrealDB 的每条语句都返回结果集**：SurrealQL 没有 SQL 语义，`INFO FOR DB`、
  `RETURN 1`、`DEFINE ...`、`CREATE ...` 都可能带回文档。驱动声明 `QueryOnly`，所以
  `outcome` 恒为 `rows`，不会因为按关键字猜成写语句而把结果丢掉。标量结果（`RETURN 1`）
  包成单行单列，列名 `value`；`SELECT VALUE ...` 这类值列表也是单列 `value`。
- **SurrealDB 的 `count` 是返回的行数**：写语句只有在带 `RETURN` 时才有返回文档，其余是
  空数组，所以 `count` 不是受影响行数；`count: 0` 不代表没写入，判断依据是 `success`。
- **SurrealDB 的连接错误**：HTTP 401/403 是 `connect_failed` 且 message 点名认证失败，
  HTTP 5xx 与网络错误同样是 `connect_failed`——连库时会先发一条 `RETURN 1` 探活，认证和
  连通性在第一条语句之前就已经确认。语句自身的 `ERR` 仍是 `statement_failed`，message
  是服务端原文。
- **SQL Server 的时间按类型成形**：`DATE` → `YYYY-MM-DD`；`TIME` → `HH:MM:SS[.frac]`，
  没有日期，也不编造日期；`DATETIME2`、`DATETIME`、`SMALLDATETIME` 是无时区的挂钟时间，
  输出 `YYYY-MM-DDTHH:MM:SS[.frac]`，**不加 `Z`**；`DATETIMEOFFSET` 带偏移，是瞬时，转成
  UTC 输出（`Z` 结尾），和 PostgreSQL 的 `timestamptz` 一致，原始偏移不可恢复。驱动把
  无时区值解码在 UTC，所以同一条记录在任何时区的机器上输出相同。小数位按服务端给的
  精度保留，末尾的 0 不补（`datetime2(7)` 的 `.5` 就是 `.5`）。
- **SQL Server 的数值不过 `float64`**：`DECIMAL`/`NUMERIC`、`MONEY`/`SMALLMONEY` 是服务端
  的精确十进制文本（`money` 固定 4 位小数）；`TINYINT`…`BIGINT` 是十进制字符串；
  `REAL` 按 32 位最短往返输出（`0.1` 就是 `0.1`，不是加宽到 64 位后的
  `0.10000000149011612`），`FLOAT` 按 64 位最短往返输出。`BIT` 是 `true`/`false`。
  `UNIQUEIDENTIFIER` 是大写标准文本（`01234567-89AB-CDEF-0123-456789ABCDEF`）。
  `NUMERIC` 的列类型名是 `DECIMAL`（TDS 里两者是同一个类型），`ROWVERSION`/`TIMESTAMP`
  的列类型名是 `BINARY`，值走 Base64。`BINARY`/`VARBINARY` 同样走 Base64；`IMAGE` 与
  CLR 类型（`HIERARCHYID`、`GEOGRAPHY`、`GEOMETRY`）的类型名不在二进制名单里，值按内容
  判断，恰好是合法 UTF-8 的字节会原样输出成字符串且不带标记——要稳定的 Base64 就先
  `CAST` 成 `varbinary(max)`。
- **SQL Server 的 `SQL_VARIANT` 按值推断**：上游不报告变体里的基类型，所以日期在
  `0001-01-01` 的值按 `TIME` 输出、解码在 UTC 的值按无时区挂钟时间输出、带偏移的值按
  瞬时输出；变体里的 `date` 会带 `T00:00:00`，小数与二进制按内容判文本或 Base64。
  需要确定的形状就先 `CAST` 成具体类型。
- **SQL Server 的 `count`**：查询是第一结果集的总行数（一条语句返回多个结果集时只有第
  一个；`EXEC` 存储过程同样只取第一个）；DDL 是 0；DML 是受影响行数。语句里或同一连接
  上先执行过 `SET NOCOUNT ON`，之后的写语句 `count` 是 0，不代表没写入。
- **SQL Server 的语句分类有已知限制**：mink 在连库之前按首关键字决定走查询还是执行，
  被判成写语句的结果集会被丢弃，`count` 是服务端 DONE 计数的累加。`EXEC`/`EXECUTE`、
  `IF`、`PRINT`、`DBCC`、`WITH ... SELECT`、`BEGIN ... END`（含 `BEGIN TRY`）都走查询，
  行不丢；`BEGIN TRANSACTION` / `BEGIN TRAN` 走写；`INSERT`/`UPDATE`/`DELETE`/`MERGE`
  的 `OUTPUT` 子句按 `RETURNING` 处理，结果集不丢；`DECLARE ... SELECT` 开头的会丢，
  用 `SELECT` 开头即可。`GO` 是客户端工具的批分隔符，不是 T-SQL，不要写进 `--command`。
- **Trino 的时间按类型成形**：`date` → `YYYY-MM-DD`；`timestamp(p)` 是无时区挂钟时间 →
  `YYYY-MM-DDTHH:MM:SS[.frac]`，**不加 `Z`**；`timestamp(p) with time zone` 是瞬时 → UTC
  加 `Z`；`time(p)` → `HH:MM:SS[.frac]`，`time(p) with time zone` 保留钟面与数值偏移
  （`13:04:05.123+02:00`），都不编造日期。无时区值按 `naive_time_zone` 解码（默认 UTC），
  会话时区 `time_zone` 也是 UTC，所以同一条记录在任何时区的机器上输出相同。
- **Trino 的数值不过 `float64`**：`decimal(p,s)` 是服务端原文（`123.450000000`，末尾 0
  保留）；`tinyint`…`bigint` 是十进制字符串；`real`/`double` 按最短往返输出；`boolean`
  是 `true`/`false`；`varbinary` 走 Base64 并标 `base64`；`json`、`uuid`、`ipaddress`、
  `interval` 是原文字符串。
- **Trino 的嵌套类型是 JSON 文本**：`array(...)`、`map(...)`、`row(...)` 输出紧凑 JSON，
  `cols` 第三项标 `json`：`array(integer)` → `"[1,2]"`、`map(varchar, integer)` →
  `"{\"a\":1}"`、`row(a integer, b varchar)` → `"{\"a\":1,\"b\":\"x\"}"`（对象而不是位置
  数组；匿名字段叫 `field0`、`field1`）。嵌套里的 `varbinary` 是字节数组，嵌套里的
  `timestamp` 元素按 UTC RFC3339Nano 写成字符串——层内的无时区值也会带 `Z`，这是 JSON
  编码器的形状，要确定形状就先在 SQL 里 `CAST`。
- **Trino 的 `count`**：查询是返回的总行数；写语句是服务端的 `updateCount`
  （`INSERT`/`UPDATE`/`DELETE`/`MERGE`），DDL 是 0。
- **Trino 的语句分类有已知限制**：`SELECT`、`WITH … SELECT`、`VALUES`、`TABLE`、
  `SHOW …`、`DESCRIBE`、`EXPLAIN`、`EXPLAIN ANALYZE`、`CALL`、`EXECUTE` 走查询；
  `INSERT`/`UPDATE`/`DELETE`/`MERGE`、`CREATE`/`DROP`/`ALTER`/`TRUNCATE`、`USE`、
  `SET SESSION`、`RESET SESSION`、`START TRANSACTION`/`COMMIT`/`ROLLBACK`、
  `PREPARE`/`DEALLOCATE PREPARE`、`COMMENT ON`、`ANALYZE`、`GRANT`/`REVOKE` 走执行。
  **`DENY` 不在核心的写关键字名单里，会被当查询：`outcome` 是 `rows`、`count` 是 0，
  但语句确实执行了**，判断依据仍是 `success`。
- **二进制列输出 Base64**，并把编码写进 `cols` 的第三项：`["blob_col", "BLOB", "base64"]`。
  `BLOB`/`BINARY`/`BIT`/`BYTEA` 都算二进制；非二进制列第三项是空串。嵌套类型的标记是
  `json`，不是 `base64`。
- **列是三元组** `[name, declared_type, encoding]`，`declared_type` 取自驱动的
  `DatabaseTypeName()`；驱动没给类型时（例如 SQLite 表达式列）按第一个值嗅探成
  `INTEGER`/`REAL`/`TEXT`/`BLOB`，不会留空或写成 `unknown`。
- **重复列名保留区分**：`select 1 as a, 2 as a, 3 as a` 得到 `a`、`a#2`、`a#3`，三列
  都在，不会互相覆盖。
- **`count`**：无结果集的语句是受影响行数；查询是命中的总行数，即使 `rows` 被
  `--preview` 截断也照实计数，所以 `len(rows) < count` 就是被截断了。驱动不报告受影响
  行数时 `count` 为 0（ClickHouse 的写语句常见）。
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
| `missing_credential` | 没有可用密码：未指定凭据且无默认凭据，或指定的环境变量未设置，或数据源指向的凭据不存在 |
| `credential_locked` | 主密钥缺失或不匹配、密文被改动，凭据无法解密；不会 panic、不会当空密码、不会删除凭据 |
| `credential_in_use` | 凭据仍被数据源引用，`credential remove` 拒绝；message 列出引用者 |
| `connect_failed` | 打开数据源失败 |
| `statement_failed` | SQL 语句失败 |
| `internal` | 未归类的内部错误 |

## 执行语义

- 一次 `sql execute` 只开一个连接，`--command` 按给定顺序执行。
- 首错即停：失败语句带自己的 `error`，后面的语句进 `skipped`，**绝不自动重放**。
- 一条 `--command` 就是一条语句，不靠 `multiStatements=true` 拼多语句，所以错误
  永远归属到具体语句。

## 数据源

存于 `~/.mink/datasources.json`，文件权限 `0600`，JSON 缩进 2 空格。`version: 1`
（只有 `path` 的 SQLite 记录）、`version: 2`（连接字段）与 `version: 3`（新增
`credential`）可以直接读取，写入时升级为 `version: 4`（新增 `ssh`）：

```json
{
  "version": 4,
  "datasources": [
    {
      "id": "ds_37db451686d8",
      "name": "demo",
      "type": "sqlite",
      "path": "/tmp/demo.db"
    },
    {
      "id": "ds_36a9440836ae",
      "name": "app",
      "type": "tidb",
      "host": "db.internal",
      "port": 4000,
      "username": "app",
      "password_env": "APP_DB_PASSWORD",
      "credential": "prod-app",
      "database": "app",
      "tls": "skip-verify",
      "props": {
        "timeout": "5s"
      },
      "ssh": {
        "alias": "prod-bastion",
        "host": "bastion.example.com",
        "port": 2222,
        "user": "deploy",
        "identity_file": "~/.ssh/id_ed25519",
        "passphrase_env": "SSH_PASSPHRASE",
        "auth": "key",
        "host_key_check": "known_hosts",
        "proxy_jump": "ops-jump"
      }
    }
  ]
}
```

文件类型用 `path`（文件路径或 `:memory:`）；网络类型用 `host`、`port`、`username`、
`password_env`、`credential`、`database`、`ssh`，`port` 不填时写入该类型的默认端口，
`tls` 默认 `disable`，`props` 是透传给驱动的额外参数（`--property key=value`，可重复）。
数据源可以用 `name` 或 `id` 引用。

**数据源自己不存密码。** `password_env` 只是变量名，`credential` 只是凭据名或 id；
密码要么在连接时从环境变量读，要么从加密凭据库解密，见下一节。

## 凭据

凭据是独立于数据源的对象：一个唯一名字、可选 `username`、一条 AES-256-GCM 加密的
密码。存于 `~/.mink/credentials.json`（`0600`，目录 `0700`，JSON 缩进 2 空格）：

```json
{
  "version": 1,
  "credentials": [
    {
      "id": "cr_37db451686d8",
      "name": "prod-app",
      "username": "app",
      "secret": {
        "key_id": "k1",
        "nonce": "<b64>",
        "ciphertext": "<b64>"
      },
      "default": true,
      "created_at": "2026-12-11T05:00:00Z",
      "updated_at": "2026-12-11T05:00:00Z"
    }
  ]
}
```

`secret` 里只有 `key_id`、`nonce`、`ciphertext`，没有明文字段。代码里 `Secret` 字段
带 `json:"-"`，`credential list/show` 的输出结构根本没有这个字段，明文和密文都不会
出现在 stdout。

### 加密与主密钥

- 只用标准库 `crypto/aes` + `crypto/cipher` 的 AES-256-GCM。AAD 绑 `id + key_id`：
  把 A 的密文塞进 B，校验会失败，而不是解出 A 的密码。
- 主密钥 `~/.mink/key`：32 字节随机，`0600`，第一次写入密码时生成。
- `MINK_MASTER_KEY`（base64 的 32 字节）优先于 key 文件，适合 CI 与无头环境；设置
  后不会写 key 文件。
- 密钥缺失或不匹配、密文被改动一个字节、AAD 错位，一律 `code=credential_locked`、
  退出码 1：不 panic、不当空密码、不删 `credentials.json`。message 提示
  「`~/.mink/key` 要和 `credentials.json` 一起备份」——丢了 key 就解不回来。

### 解析优先级

连接数据源时按顺序取第一个命中的来源：

1. `--credential <name|id>`（命令行，`sql execute` / `datasource test`）
2. 数据源自身的 `credential`
3. 数据源的 `password_env` 环境变量（配置了但未设置会点名该变量，不回落到默认凭据）
4. 默认凭据（`default: true`，全库最多一条；设第二个默认会自动取消前一个）
5. 都没有 → `code=missing_credential`，message 说明「没有指定凭据且没有默认凭据」并
   给出下一步命令

`username` 冲突时数据源优先：数据源的 `username` 非空就用它，否则用凭据里的。

### 命令

```sh
printf '%s\n' "$PASSWORD" | mink credential add --name prod-app --username app --password-stdin --default
mink credential list
mink credential show prod-app
mink credential set-default prod-app
mink credential rename prod-app prod-app-2026
mink credential remove prod-app            # 仍被引用时拒绝并列出数据源；--force 才删
mink credential test prod-app [--datasource app]
mink credential import-env app [--name prod-app]
```

没有 `--password`：密码只从 stdin 或隐藏提示进，不进 argv 和 shell history。`--password-stdin`
读一行（脚本用）；TTY 下不给它时用 `golang.org/x/term` 隐藏输入，非 TTY 直接报
`usage` 错误而不是阻塞等输入。

`credential test` 解密一次，证明主密钥对得上；带 `--datasource` 时用这条凭据走正常
解析路径并执行 `select 1`。`remove` 在仍被引用时返回 `credential_in_use` 并列出引用
它的数据源；`--force` 删除后数据源会返回 `missing_credential`，直到重新指定凭据。
`rename` 会同时改写数据源里指向旧名字的引用。`import-env` 从数据源的 `password_env`
读一次写进新凭据、把数据源切到该凭据，`password_env` 变量名保留不动。
所有命令都接受 `--json`；它只是兼容 flag，输出本来就是 JSON。

### 威胁模型边界

文件型主密钥防的是：备份/同步目录泄漏、误把 `~/.mink` 发出去、在磁盘上直接抓明文。
防不住：同一 OS 用户下的恶意进程（它能读 key、密文和进程环境变量）、拿到整机或整份
home 目录备份的人、以及有 root 的对手。

这一版**不接系统钥匙串**（macOS Keychain、libsecret、wincred 都不做），也没有
**TUI 交互向导**；凭据能力只有 CLI。

## 通过 SSH 跳板机连库

数据源可以经一台或多台 SSH 跳板机访问。一次调用建一条隧道，调用结束就关闭：
`net.Listen("tcp", "127.0.0.1:0")` 取随机端口，SSH `direct-tcpip` 转发到数据源的
`host:port`，驱动连本地端口。只监听 `127.0.0.1`，不常驻，也没有 `--bind`。

最简单的方式是复用 `~/.ssh/config` 的 Host 块：

```sh
# ~/.ssh/config
# Host prod-bastion
#   HostName bastion.example.com
#   Port 2222
#   User deploy
#   IdentityFile ~/.ssh/id_ed25519
#   ProxyJump ops-jump
```

```sh
mink datasource add --name prod --type mysql --host db.internal \
  --username app --credential «redacted-secret» \
  --ssh prod-bastion --tls verify-full
```

`--ssh <alias>` 复用该 Host 块的 HostName / Port / User / IdentityFile / ProxyJump；
显式字段 `--ssh-host`、`--ssh-port`、`--ssh-user`、`--ssh-identity`、`--ssh-proxy-jump`
逐个覆盖。不填 alias 时不读 `~/.ssh/config`。记录里只写显式指定的值：没给
`--ssh-port` 就不写 `port`，连接时先取 alias 的 Port，再兜底成 22。`ProxyJump` 支持
多跳，按 ssh config 的链式语义逐跳连接，每一跳独立做认证与主机密钥校验。

认证由 `--ssh-auth` 选择：`key`（默认，用 IdentityFile，或 `~/.ssh/id_ed25519`、
`id_ecdsa`、`id_rsa`）、`agent`（走 `SSH_AUTH_SOCK`）、`password`。密钥口令与 SSH 密码
都只从 `--ssh-passphrase-env` 指的环境变量读；没有 `--ssh-password`，值也不落盘。

主机密钥默认按 `~/.ssh/known_hosts` 严格校验。`--ssh-host-key none` 会跳过校验，必须
显式指定，并在 stderr 打一行警告：**它让你暴露在中间人攻击下**，只在一次性调试时用。
`known_hosts` 不存在时直接报 `ssh_tunnel_failed`/`config`，不会静默放行。

隧道不降低 TLS。TCP 拨号目标是 `127.0.0.1:<随机端口>`，但证书仍按数据源的真实 `host`
校验：驱动拿到的拨号地址与 TLS `ServerName` 是分开的，`--tls verify-full` 时
`ServerName` 是 `db.internal`，不是 `127.0.0.1`。

隧道各阶段失败统一返回 `error.code = ssh_tunnel_failed`，`message` 里标明阶段：
`config`、`resolve`、`dial`、`handshake`、`auth`、`hostkey`、`forward`；退出码 1。
建隧道后会用一次探测连接确认目标可达，所以“目标拒绝”在驱动启动前就会报
`/forward`。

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

网络数据源用 `Spec` 的 `Host`、`Port`、`Username`、`Password`、`Database`、`TLS`、
`Props` 字段；库不读环境变量，`Password` 由调用方自己取好后传进来：

```go
conn, err := mink.Open(ctx, mink.Spec{
	Driver:   "mysql",
	Host:     "127.0.0.1",
	Port:     3306,
	Username: "app",
	Password: os.Getenv("APP_DB_PASSWORD"),
	Database: "app",
	TLS:      mink.TLSPreferred,
})
```

## 明确不做

- ClickHouse 的批量插入、`INSERT ... FORMAT` 原生格式、分布式表与集群管理命令；
  DuckDB 等其它协议的驱动。驱动扩展点已经就位，新增驱动的步骤见
  [AGENTS.md](AGENTS.md) 的 checklist。
- SurrealDB 的 LIVE SELECT 长连接、RPC/WebSocket 协议、GraphQL 端点、参数绑定（SurrealQL
  的 `$name` 占位符）；只走 HTTP `/sql` 端点，一次一条语句。
- Redis 的事务（`MULTI`/`EXEC`）、Pub/Sub、Streams（`XADD`/`XREAD` 等需要长连接或阻塞读的
  命令）、连接复用与后台隧道、客户端缓存、集群与哨兵拓扑（只连单机 `Addr`）；一次调用一条
  命令，不维护长连接。Redis 命令里含二进制键时请用 `--property binary_keys=true`，否则按
  UTF-8 处理可能损坏数据。
- SQL Server 的 Windows 集成认证（NTLM、Kerberos）、Azure AD 与访问令牌、Always Encrypted
  与列加密、命名实例 / SQL Browser、命名管道、共享内存、TDS 8.0 `strict` 加密、故障转移
  伙伴、多结果集（只取第一个）、存储过程的输出参数与表值参数；只走 TCP，只支持 SQL 认证。
- 协议别名的引擎特有适配：GaussDB 的 SHA256/SM3 认证握手、各引擎私有的类型与 SQL
  方言。别名只复用所属线协议的驱动。
- Trino 的 OAuth2、浏览器外部认证、JWT/access token、Kerberos、客户端证书认证；Presto
  兼容（协议头不同，不设 `presto` 别名）；`variant` 列的类型化成形（按客户端给的 Go 形状
  原样输出）；多结果集；请求重发（见上文，固定只发一次）。
- MCP server、本地 UI、图表、结果落盘目录与清理策略。
- analytics、查询历史、指标统计。
- 系统钥匙串（macOS Keychain、libsecret、wincred）、TUI 交互向导、密钥轮换自动化。
- 密码出现在 argv 或 shell history、密码落盘为明文；连接池调参。
- 多语句拼接、语句自动重试、按需下载 worker / 校验发布清单。
- 交互模式：除 `credential add --password-stdin` 这一显式读 stdin 的路径外，非 TTY
  不读 stdin、不弹隐藏提示，永远不阻塞等输入。

## 开发

```sh
go build ./...
go vet ./...
go test ./...
```

单元测试只用 `:memory:` SQLite 和临时文件，不连真实服务器，所以本机没有 Docker 也能
全绿。MySQL 驱动另有 gated 集成测试，只有设置了 DSN 才跑：

```sh
MINK_TEST_MYSQL_DSN='app:secret@tcp(127.0.0.1:3306)/app?tls=skip-verify' go test ./driver/mysql -count=1
MINK_TEST_PG_DSN='postgres://app:***@127.0.0.1:5432/app?sslmode=disable' go test ./driver/pg -count=1
MINK_TEST_CLICKHOUSE_DSN='clickhouse://app:secret@127.0.0.1:9000/app' go test ./driver/clickhouse -count=1
MINK_TEST_SURREALDB_DSN='surrealdb://root:root@127.0.0.1:8000/test/app' go test ./driver/surrealdb -count=1
MINK_TEST_MSSQL_DSN='sqlserver://app:***@127.0.0.1:1433?database=app&encrypt=disable' go test ./driver/mssql -count=1
MINK_TEST_TRINO_DSN='http://app:***@127.0.0.1:8080/hive/default' go test ./driver/trino -count=1
MINK_TEST_REDIS_DSN='redis://127.0.0.1:6379/0' go test ./driver/redis -count=1
```

约定见 [AGENTS.md](AGENTS.md)。

## 发布

版本号只有一个来源：`mink.go` 的 `mink.Version`，tag 是 `v` + 版本号。

1. 改 `mink.go` 的 `mink.Version`。
2. 在 [CHANGELOG.md](CHANGELOG.md) 顶部加一节 `## <版本号> - <日期>`，写清这一版改了什么。
3. `git tag vX.Y.Z && git push origin main --tags`。

[`.github/workflows/release.yml`](.github/workflows/release.yml) 校验 tag 与
`mink.Version` 一致，跑 `go vet` / `go test`，交叉编译 linux/darwin × amd64/arm64，
生成 `checksums.txt`，再由 `scripts/release-notes.sh` 取出 CHANGELOG 里的同名段落作为
release 正文，末尾自动追加「制品」一节（安装命令、制品文件名、`checksums.txt` 里的
SHA-256），最后 `gh release create --notes-file`。

**没有 CHANGELOG 段落会失败**：workflow 报 `tag vX.Y.Z 在 CHANGELOG.md 里没有对应段落，
先补 CHANGELOG` 并退出 1。这里没有 PR 流程，`--generate-notes` 只会产出空说明，所以不发
没有正文的 release。tag 和版本号对不上时同样直接失败，不会产出名字与内容不一致的制品。

本地预览正文（不需要 dist 也能跑，只列安装命令并提示制品由 CI 生成）：

```sh
scripts/release-notes.sh 0.4.0            # 用 dist/
scripts/release-notes.sh 0.4.0 some/dir   # 指定制品目录
```

### 本地构建与多平台上传

不想等 CI 时，本机交叉编译同一批制品并同时发到 GitHub 与 Gitee：

```sh
scripts/build-release.sh 0.4.0   # 写 dist/：四个 tar.gz + checksums.txt
scripts/upload-release.sh 0.4.0  # GitHub → Gitee → GitCode
```

`upload-release.sh` 从 `~/.config/gitee/credentials.yml` 取 `gitee auth` 存的令牌，用
`Authorization: token` 头发给 Gitee 的 `attach_files`（同一令牌放在 `?access_token=`
查询参数里会被拒成 401）；GitCode 走 `gc release upload`，所以要先 `gc auth login`
（没装或没登录时这一步跳过，不影响前两级）。三级都幂等，已存在的 release 和附件跳过，
可以重复跑。GitHub 用 `gh`，所以要先 `gh auth login`。

## Security

漏洞请私密上报：在 GitHub 上开 [Security Advisory](https://github.com/eomecon/mink/security/advisories/new)，或发邮件到 eomecono@gmail.com。不要在公开 issue 里贴凭据或可复现的攻击细节。

凭据与密码相关的设计取舍见上文「凭据」与「威胁模型边界」。

## Contributing

开发环境、测试命令、提交规范见 [AGENTS.md](AGENTS.md)。

```sh
go build ./...
go vet ./...
go test ./...
```

单元测试不连真实数据库，本机没有 Docker 也能全绿。集成测试需要设置对应的 `MINK_TEST_*_DSN` 环境变量。

## Maintainers

- [eomecon](https://github.com/eomecon) — 主要维护者

## AI 辅助说明

本项目由 AI 辅助开发（代码、文档、测试）。使用时请自行检查与验证，AI 生成内容可能存在错误或不完整。

## 许可

[MIT](LICENSE)

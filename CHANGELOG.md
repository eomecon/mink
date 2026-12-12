# Changelog

## 0.4.0 - 2026-12-12

- 新增 Redis 驱动 `driver/redis`（`github.com/redis/go-redis/v9` v9.24.1，Redis 命令协议）：
  类型目录加 `redis`（默认端口 6379）。Redis 命令不是 SQL，驱动声明 `QueryOnly`（所有命令
  按查询处理、结果恒为 `rows`）与 `Probe: PING`。`--command` 直接给命令（按空格拆分、支持
  引号包裹的参数，如 `SET key "value with spaces"`），`--database` 是 DB 编号 0-15（不是
  库名），`--username` 不用，密码走 `--password-env`/`--credential`，不配置密码即匿名访问
  （不再报 `missing_credential`）。
- Redis 的 TLS 三档：`disable` 明文；`skip-verify` 加密不校验证书（**不安全**）；
  `verify-full` 加密并用系统根证书校验链与主机名；`preferred` 没有等价语义，驱动返回
  `invalid_argument`，类型目录把 `TLSModes` 收窄成这三档，`datasource add` 保存前拒绝。
- Redis 的 `--property` 白名单六个键：`dial_timeout`、`read_timeout`、`write_timeout`、
  `pool_size`（默认 1）、`pool_timeout`、`binary_keys`（布尔，字符串按原始字节 Base64
  编码，默认关）。TLS 与身份相关的键报 `controlled by mink`，未知键报 `not supported`。
- 命令结果按返回的 Go 值形状封装：字符串 → 一列 `value`（string）；整数 → 一列 `value`
  （integer）；列表/集合 → 每元素一行，列类型跟着元素走——全字符串时 `string`、全整数时
  `integer`（按标量输出，不加 JSON 引号），混合或含嵌套时 `array` 并在 `cols` 第三项标
  `json`（嵌套值只编码一次）；哈希 → 每键一列、一行；nil → 一列 `value`（null）。
- 测试用 `github.com/alicebob/miniredis/v2` 起假 Redis 服务端做端到端验证（不连真实
  服务）；另加 gated 集成测试 `TestIntegrationRedis`（`MINK_TEST_REDIS_DSN` 未设置时跳过）。
  不支持事务、Pub/Sub、Streams、连接复用与集群/哨兵拓扑。
- `mink update` 支持 `--repo github|gitee|gitcode`，和 `scripts/install.sh` 认同一套
  源。不给 `--repo` 也不给 `--base-url` 时，请求一次 `https://ipinfo.io/country`
  （3 秒超时），`CN` → Gitee，其余 → GitHub；识别失败（超时、非 200、空 body、被墙）
  静默回落 GitHub，不会让升级失败。优先级：`--base-url` > `MINK_BASE_URL` > `--repo` >
  自动识别；同时给 `--base-url`（或 `MINK_BASE_URL`）和 `--repo` 报
  `invalid_argument`，不静默取其一。
- `mink update` 的 latest 解析按 host 分支：`github.com` 走原来的 `/releases/latest`
  302 跳转；`gitee.com` / `gitcode.com` 走 `https://<host>/api/v5/repos/<owner>/<repo>/
  releases/latest` 并解析 `tag_name`；其它 host（用户自建镜像、httptest）保持现有行为，
  既有测试和 `--base-url` 用法不受影响。
- `mink update` 的结果里新增 `source` 字段，给出实际使用的 release 根，方便确认这次
  升级走的是哪个源。
- GitCode（`gitcode.com/eomecon/mink`）成为第三个发布镜像，制品与 GitHub、Gitee 完全一致。
  `scripts/install.sh` 与 `mink update` 都认 `--repo gitcode`；`scripts/upload-release.sh`
  一次跑完 GitHub → Gitee → GitCode 三级，未装 `gc` 或未登录时跳过 GitCode，不影响前两级。
- `scripts/build-release.sh <版本>` 与 `scripts/upload-release.sh <版本>` 可以本机交叉编译并
  同时发三个平台，两级都幂等，重跑不重复建 release、不重复传附件。

## 0.3.1 - 2026-12-12

- 修复 SQL Server 的语句分类：`BEGIN ... END` 块（含 `BEGIN TRY`）不再被当成写语句，
  `INSERT`/`UPDATE`/`DELETE`/`MERGE` 的 `OUTPUT` 子句按 `RETURNING` 处理，结果集不再丢弃。

## 0.3.0 - 2026-12-12

- 新增 SQL Server 驱动 `driver/mssql`（`github.com/microsoft/go-mssqldb` v1.12.0，TDS 协议）：
  类型目录加 `mssql`（默认端口 1433）与别名 `sqlserver`；Azure SQL 走同一协议，用
  `--type mssql`。只支持 SQL 认证：`--username` 必填且不能是 `DOMAIN\user` 这种 Windows
  账号——上游在用户名为空（Windows）时改用本机身份、在带反斜杠时改走 NTLM，mink 把这两种
  情况在连接前拒绝。Windows 集成认证、Azure AD、access token、Always Encrypted、命名实例、
  命名管道与共享内存都不做。
- SQL Server 的 TLS 四档都由驱动显式表达，不依赖上游默认（连接串不写 `encrypt` 时上游
  信任任意证书）：`disable` → `EncryptionDisabled`；`preferred` → `EncryptionOff`（登录包
  加密，不校验证书，不防中间人）；`skip-verify` → `EncryptionRequired` + 信任任意证书
  （**不安全**）；`verify-full` → `EncryptionRequired` + 用系统根证书校验证书链与主机名
  （TLS 1.2 起）。TDS 8.0 的 `strict` 不暴露。SSH 隧道下拨号地址走隧道监听，`Host`、端口与
  证书校验名仍是真实主机。
- `--property` 只认四个键，映射到驱动的类型化字段：`dial_timeout`、`connection_timeout`、
  `app_name`、`workstation_id`。`NewConnectorConfig` 路径下驱动的 `Parameters` 只对集成
  认证和 Kerberos 生效，其余连接串关键字不会被读取，所以其它键一律报错：TLS 与身份相关的
  键（`encrypt`、`trustservercertificate`、`certificate`、`hostnameincertificate`、`host`、
  `port`、`user id`、`password`、`database`、`instance`、`columnencryption` 等）报
  「controlled by mink」，别的键报「not supported」。
- 驱动在值到达核心之前包了一层 Connector / Conn / Stmt / Rows（`mink.go`、`values.go`
  一行未改）：go-mssqldb v1.12.0 把 DECIMAL/NUMERIC/MONEY/SMALLMONEY 与 UNIQUEIDENTIFIER
  交成 `[]byte`，把所有日期时间类型交成 `time.Time`（无时区值解码在 UTC，与瞬时无法
  区分）。包装层按声明类型把它们转成规范 Go 值：小数与 money 是精确十进制文本，GUID 是
  大写标准文本；`DATE` → `YYYY-MM-DD`，`TIME` → `HH:MM:SS[.frac]`，`DATETIME2`/
  `DATETIME`/`SMALLDATETIME` → 不带时区后缀的 `YYYY-MM-DDTHH:MM:SS[.frac]`，
  `DATETIMEOFFSET` → UTC 瞬时（`Z` 结尾）；`REAL` 按 32 位最短往返输出。列类型名保持
  驱动给的原名。
- 新增 gated 集成测试 `TestIntegrationMSSQL`（`MINK_TEST_MSSQL_DSN` 未设置时 `t.Skip`）。
  单元测试不连真实 SQL Server：配置与 TLS 映射、值成形表、假驱动的端到端信封、假端点的
  连接失败路径、隧道拨号都默认就跑。
- 新增 Trino 驱动 `driver/trino`（`github.com/trinodb/trino-go-client` v1.6.0，HTTP 客户端
  协议）：类型目录只加 `trino`（默认端口 8080），不加 `presto` 别名（协议头不同）。认证只有
  basic，`--username` 必填；OAuth2、浏览器外部认证、JWT/access token、Kerberos、客户端证书
  都不做。`--database` 是 `catalog/schema`（按第一个 `/` 切）。
- Trino 的 TLS 三档由驱动显式表达，`preferred` 拒绝并在类型目录把 `TLSModes` 收窄成
  `disable, skip-verify, verify-full`（`datasource add` 在保存前返回 `invalid_argument`）：
  `disable` → `http://`；`skip-verify` → `https://` 不校验证书（**不安全**）；
  `verify-full` → `https://` + 系统根证书与主机名校验。`http` + 密码被驱动在连接前拒绝。
  SSH 隧道下 `http.Client` 的 `DialContext` 拨隧道监听，证书名仍是真实主机。
- Trino 的 `--property` 只认 `source`、`time_zone`、`naive_time_zone`、`http_proxy`、
  `socks_proxy`、`query_timeout`；TLS、身份、catalog/schema 与重试相关的键报
  「controlled by mink」，别的键报「not supported」。`TimeZone` 与 `NaiveTimeZone` 默认
  都钉成 `UTC`，结果不依赖本机时区；代理只从 property 来，HTTP 客户端不读
  `HTTP_PROXY` 环境变量。
- Trino 的请求重发钉成一次：客户端默认对每条请求重发 20 次（429/502/503/504），
  `POST /v1/statement` 也在其中，重发会让写语句执行两次；驱动设
  `RequestRetryMaxAttempts=1`，代价是取结果的 GET 也不再重试。
- Trino 的类型保真在驱动内完成（`mink.go`、`values.go` 一行未改）：`TIME`/`TIME WITH TIME
  ZONE` 转成钟面文本（后者带数值偏移）而不是虚构日期的瞬时；`ROW`（含嵌套在 array/map 里
  的）转成按字段名的 JSON 对象；`array`/`map`/`row` 由 `ValueShape.NestedType` 标 `json`。
  `timestamp(p)` 无时区 → 不带 `Z` 的挂钟时间，`timestamp(p) with time zone` → UTC + `Z`，
  `date` → `YYYY-MM-DD`，`decimal` 保持服务端原文。
- 新增 gated 集成测试 `TestIntegrationTrino`（`MINK_TEST_TRINO_DSN` 未设置时 `t.Skip`），
  以及默认就跑的 `httptest` 假 coordinator 端到端测试（覆盖 `cols` 类型名、`json`/`base64`
  标记、时间与嵌套值形状、`updateCount`）、配置/TLS/property/隧道表驱动测试与
  `IsQuery` 判定表。

- 类型目录新增 12 个协议别名，纯数据，不加驱动、不加依赖、不加 flag：复用 `postgres`
  驱动的 `timescaledb`、`greenplum`、`gaussdb`、`hologres`、`pgvector`、`redshift`、
  `questdb`、`polardb-pg`，与复用 `mysql` 驱动的 `databend`、`singlestore`、`vitess`、
  `polardb`。`datasource add --type` 的帮助由类型目录自动生成；这些别名的 TLS 模式不
  收窄，仍接受全集。别名只保证线协议这一层，引擎私有的认证握手、类型与 SQL 方言不做
  适配（例如 GaussDB 默认的 SHA256 认证，`postgres` 驱动不会做这个握手）。
- 默认端口按官方文档核对：`gaussdb` 8000（华为云 GaussDB 实例默认端口）、`hologres` 80
  （阿里云 Hologres 实例端口）、`redshift` 5439、`questdb` 8812（PostgreSQL 线协议
  端口）、`databend` 3307（MySQL 线协议端口）、`vitess` 15306（vtgate 的 MySQL 协议
  端口）；其余与所属协议的默认端口一致（5432 或 3306）。
- 类型目录改为严格按名字排序：已有的 `pgsql` 挪到 `pgvector` 之前，`--type` 帮助与
  「known types」报错里的列出顺序随之变化。既有类型名、驱动、默认端口都没变。

## 0.2.0 - 2026-12-12

- 新增 SurrealDB 驱动：走 HTTP `/sql` 端点，用标准库 `net/http`，不引 SDK。`--database`
  一次给 namespace 和 database 两段（`ns/db`，按第一个 `/` 切）；只给 `db` 时 namespace
  用 SurrealDB 的默认值 `test`，也可以用 `--property ns=<ns>` 覆盖。`datasource test`
  探活用 `RETURN 1`（SurrealQL 没有 `select 1`）。
- 核心新增 `mink.Driver.QueryOnly` 与 `mink.Driver.Probe`：`QueryOnly` 让 `Conn.execStmt`
  不再用 `IsQuery` 猜分类，一律走查询路径、`outcome` 恒为 `rows`；`Probe` 让
  `datasource test` 用驱动自己的探活语句。`QueryOnly == false` 的现有分支一字未改。
- SurrealDB 的列是并集：一条 SurrealQL 可能返回若干文档，文档字段逐行不同（schema-free），
  列 = 所有返回对象的 key 并集，顺序按首次出现；某行缺这个 key 时值是 JSON `null`。列类型
  名是粗粒度 JSON 形状标签（`object`/`array`/`number`/`string`/`boolean`），没有任何一行
  能提供类型的列标 `any`。嵌套对象与数组输出紧凑 JSON，`cols` 第三项标 `json`。
- SurrealDB 的数值是原文：驱动解码响应时用 `json.Decoder.UseNumber()`，`9223372036854775807`
  与 `1.25` 都按字符串原样输出，不经过 `float64`。核心 `NormalizeColumnValueWithShape`
  新增 `json.Number` case，其它驱动不受影响。
- SurrealDB 的 TLS 只有开和关：`disable`（默认）→ `http://`；`skip-verify` → `https://`
  但不校验证书（README 写明不安全）；`verify-full` → `https://` 并校验证书链与主机名；
  `preferred` 没有等价语义，`datasource add` 会在保存前拒绝。
- 新增 gated 集成测试 `TestIntegrationSurrealDB`（`MINK_TEST_SURREALDB_DSN` 未设置时
  `t.Skip`）；`driver/surrealdb` 另有 17 条默认就跑的单元测试，用 `httptest.NewServer`
  假服务端覆盖并集列、大整数与小数、嵌套 JSON、ERR、401、`RETURN 1` 标量、`INFO FOR DB`
  与 `CREATE` 的 `QueryOnly` 证据、请求头、`--property ns=` 覆盖、匿名访问、隧道拨号、
  preview 截断。
- 新增 `mink update`：从 release 下载、核对 `checksums.txt`、原地替换二进制，旧版留成
  `<名字>.bak-<旧版本>`（`--no-backup` 不留）。`--check` 只报告不写盘；`--version` /
  `MINK_VERSION` 指定版本；`MINK_BASE_URL` 指向镜像（镜像必须显式给版本，因为没有
  "latest" 跳转）。与 `scripts/install.sh` 共用同一套 release 布局，不新增依赖。
- `mink update` 按 `X.Y.Z`（含 `-pre` 后缀）比较版本：latest 不比当前新时报
  `up_to_date: true` 且不下载；`--version` 低于当前版本默认拒绝，需
  `--allow-downgrade` 才装，结果新增 `downgrade` 字段。显式版本时 `latest` 填该版本，
  不再留空。
- `mink update` 增加体积上限：资产下载 64 MiB、解压出的单个文件 128 MiB，超限中止并
  报出限值与实际字节数，临时文件随即删除。
- `mink update` 保留符号链接：替换发生在链接指向的真实文件上，`installed` 报真实
  路径，新增 `path` 字段报传入的链接路径（两者相同时省略）。
- `mink update` 在替换前运行一次下载来的二进制，`version` 与目标版本不符则中止，坏包
  不落地、不产生 `.bak`。release 源用非本机 `http://` 时向 stderr 打一行警告（stdout
  仍是单个 JSON）；checksum 只防损坏与截断，不防发布源被攻破。
- 新增错误码 `update_failed`：下载失败、校验不过、归档损坏、平台不支持（Windows 上
  无法 rename 覆盖正在运行的 exe）统一用它，`--check` 不受影响。

## 0.1.1 - 2026-12-11

修复 `SHOW` / `DESC` / `DESCRIBE` / `HELP` 拿不到结果集。输出信封、退出码语义、
`datasources.json` 的版本与格式都没变。

- **语句分类改成按「写」的一侧判定**：`IsQuery` 原先只把 `select/with/values/pragma/
  explain/table` 当查询，`SHOW`、`DESC`、`DESCRIBE`、`HELP` 落进默认分支被判成写语句，
  于是走 `Exec`，而 `Exec` 天然丢弃结果集——CLI 因此对 `show databases` 回
  `{"outcome":"affected","count":0,"cols":[],"rows":[]}`，服务端其实发了 5 行。
  现在只有 `writeKeywords` 里的关键字按写语句处理，其余一律按查询；
  `insert/update/delete/replace/merge` 仍按是否带 `RETURNING` 判定。
- 新增 gated 集成测试 `TestIntegrationShowKeepsRows`（`MINK_TEST_MYSQL_DSN` 未设置时
  `t.Skip`，`go test ./...` 不依赖外部服务）；`TestIsQuery` 从 10 条扩到 30 条。

## 0.1.0 - 2026-12-11

MySQL、PostgreSQL、ClickHouse 三个网络驱动，加密凭据库与默认回落，SSH 跳板机隧道。
`datasources.json` 升到 `version: 4`，`version: 1/2/3` 仍原样读取；输出信封与退出码
语义未变（`version: 1`、`a#2` 去重、`success` 即退出码）。

- 新驱动：`mysql`（含 mariadb/tidb/greatsql/starrocks/doris/oceanbase）、`postgres`
  （含 cockroachdb/yugabytedb）、`clickhouse`；默认端口属于数据源层，不进驱动。
- 凭据：`credential add|list|show|set-default|remove|rename|test|import-env`，
  AES-256-GCM 存在 `~/.mink/credentials.json`，主密钥 `~/.mink/key`（`MINK_MASTER_KEY`
  可覆盖）；五档解析优先级 `--credential` > 数据源 `credential` > `password_env` >
  默认凭据 > `missing_credential`。这一版不接系统钥匙串、不做 TUI。
- 错误码新增 `credential_locked`、`credential_in_use`、`ssh_tunnel_failed`。

- 修复 `--ssh <alias>` 的端口被存储默认值覆盖：`datasource add` 不再把未指定的
  `port` 写成 22（0 即“未指定”，`omitempty` 不落字段），连接时先取 alias 的 Port，
  再由解析兜底成 22；显式 `--ssh-port` 仍覆盖 alias。`show` 对未指定端口也不再显示。

- SSH 隧道：数据源增加 `ssh` 块（`alias`、`host`、`port`、`user`、`identity_file`、
  `passphrase_env`、`auth`、`host_key_check`、`proxy_jump`），`datasources.json` 升到
  `version: 4`；`version: 1/2/3` 记录仍原样读取。`--ssh <alias>` 复用 `~/.ssh/config`
  的 Host 块（HostName/Port/User/IdentityFile/ProxyJump），显式字段逐个覆盖；不填
  alias 时不读 config。`auth` 为 `key`（默认）/`agent`/`password`，没有
  `--ssh-password`，密钥口令与 SSH 密码只从 `--ssh-passphrase-env` 指的环境变量读。
- 隧道生命周期：一次调用一条，`net.Listen("tcp", "127.0.0.1:0")` 随机端口 +
  SSH `direct-tcpip` 转发，`Conn.Close` 同时关闭监听与所有 SSH 连接；只监听
  `127.0.0.1`，不常驻、没有 `--bind`。`ProxyJump` 支持多跳，每一跳独立认证与主机密钥
  校验；主机密钥默认 `known_hosts` 严格模式，`none` 必须显式指定并在 stderr 警告。
- 隧道不降低 TLS：拨号地址与证书校验名分开（`Spec.DialAddr` / `Spec.TLSName`），
  MySQL 用 connector + `tls.Config{ServerName}`、PostgreSQL 用 `pgconn.Config.DialFunc`、
  ClickHouse 用 `Options.DialContext`；`--tls verify-full` 时 `ServerName` 仍是真实
  `host`，不是 `127.0.0.1`。
- 新增错误码 `ssh_tunnel_failed`：message 标出 `config` / `resolve` / `dial` /
  `handshake` / `auth` / `hostkey` / `forward` 阶段，退出码 1；建隧道后一次探测连接把
  目标不可达归到 `forward`。
- CLI：`datasource add` 增加 `--ssh`、`--ssh-host`、`--ssh-port`、`--ssh-user`、
  `--ssh-identity`、`--ssh-passphrase-env`、`--ssh-auth`、`--ssh-host-key`、
  `--ssh-proxy-jump`；`datasource show/list` 输出 ssh 块，只含口令变量名。
- 测试：默认就跑的进程内最小 SSH 服务端（含 `direct-tcpip`）+ echo 字节往返；
  hostkey/auth/forward 三类失败、两跳 ProxyJump、ssh config 解析与覆盖、TLS
  `ServerName`、只监听 loopback、v1/v2/v3 读取；真实隧道用
  `MINK_TEST_SSH_TARGET` 门控。
- 新增直接依赖 `golang.org/x/crypto`（SSH、known_hosts、agent）与
  `github.com/kevinburke/ssh_config`；仍是 Go 1.27.0。
- README 增加「通过 SSH 跳板机连库」（ssh config 复用、安全默认、`none` 的风险、
  隧道下 TLS 仍按真实主机名校验）；AGENTS 增加隧道层边界。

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

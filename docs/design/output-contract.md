# 输出契约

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

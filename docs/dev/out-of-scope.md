# 明确不做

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

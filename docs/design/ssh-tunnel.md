# 通过 SSH 跳板机连库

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

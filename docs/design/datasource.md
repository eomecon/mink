# 数据源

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

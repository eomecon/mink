# 凭据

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

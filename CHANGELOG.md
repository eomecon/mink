# Changelog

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

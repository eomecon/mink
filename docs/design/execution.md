# 执行语义

- 一次 `sql execute` 只开一个连接，`--command` 按给定顺序执行。
- 首错即停：失败语句带自己的 `error`，后面的语句进 `skipped`，**绝不自动重放**。
- 一条 `--command` 就是一条语句，不靠 `multiStatements=true` 拼多语句，所以错误
  永远归属到具体语句。

# 作为库使用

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

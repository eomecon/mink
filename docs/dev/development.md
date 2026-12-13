# 开发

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

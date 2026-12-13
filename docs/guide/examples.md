# 示例

```sh
# 1. 保存一个数据源（相对路径会解析成绝对路径）
mink datasource add --name local --type sqlite --path ./app.db

# 1b. 保存一个 MySQL 家族数据源；密码来自环境变量
export APP_DB_PASSWORD='...'
mink datasource add --name app --type mysql --host 127.0.0.1 \
  --username app --password-env APP_DB_PASSWORD --database app --tls preferred

# 1b2. 或者先把密码存成加密凭据，再让数据源引用它（不依赖每次 export）
printf '%s\n' "$PASSWORD" | mink credential add --name prod-app --username app --password-stdin --default
mink datasource add --name app2 --type mysql --host 127.0.0.1 \
  --username app --credential prod-app --database app

# 1b3. 已有 password_env 的数据源可以一次性迁移到凭据，变量名保留
mink credential import-env app

# 1c. 保存一个 PostgreSQL 家族数据源；同协议的库换 --type 即可，默认端口跟着类型走
#     （--type yugabyte 是 5433，--type redshift 是 5439，--type hologres 是 80）
export PG_PASSWORD='...'
mink datasource add --name pg --type postgres --host 127.0.0.1 \
  --username app --password-env PG_PASSWORD --database app --tls verify-full

# 1d. 保存一个 ClickHouse 数据源；protocol=http 时改走 HTTP 接口（默认 8123）
export CH_PASSWORD='...'
mink datasource add --name ch --type clickhouse --host 127.0.0.1 \
  --username default --password-env CH_PASSWORD --database app --tls verify-full

# 1e. 保存一个 SurrealDB 数据源；--database 给 namespace/database
export SURREAL_PASSWORD='...'
mink datasource add --name surreal --type surrealdb --host 127.0.0.1 \
  --username root --password-env SURREAL_PASSWORD --database test/app

# 1f. 保存一个 SQL Server 数据源；Azure SQL 同样用 --type mssql，用户名形如 user@server
export MSSQL_PASSWORD='...'
mink datasource add --name mssql --type mssql --host db.internal \
  --username app --password-env MSSQL_PASSWORD --database app --tls verify-full

# 2. 一次运行里按序建表、写入；出错就停，不重放
mink sql execute --datasource local \
  --command 'create table metrics(name text, value integer)' \
  --command "insert into metrics values ('rows', 42)"

# 3. 查询；默认每语句最多 20 行，--full 返回全部，--preview N 自定义
mink sql execute --datasource local --command 'select name, value from metrics'
```

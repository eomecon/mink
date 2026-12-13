# 真实输出

`mink sql execute --datasource demo --command 'select name, value from metrics'`：

```json
{
  "success": true,
  "version": 1,
  "results": [
    {
      "stmt": "select name, value from metrics",
      "outcome": "rows",
      "count": 1,
      "cols": [
        [
          "name",
          "TEXT",
          ""
        ],
        [
          "value",
          "INTEGER",
          ""
        ]
      ],
      "rows": [
        [
          "rows",
          "42"
        ]
      ]
    }
  ]
}
```

退出码 0。整数列 `value` 在 JSON 里是字符串 `"42"`，这是契约的一部分，不是意外。

一次运行里有两条语句时（`create table` + `insert`），`results` 有两个元素，
`outcome` 分别是 `affected`，第二条的 `count` 是受影响行数：

```json
{
  "success": true,
  "version": 1,
  "results": [
    {
      "stmt": "create table metrics(name text, value integer)",
      "outcome": "affected",
      "count": 0,
      "cols": [],
      "rows": []
    },
    {
      "stmt": "insert into metrics values ('rows', 42)",
      "outcome": "affected",
      "count": 1,
      "cols": [],
      "rows": []
    }
  ]
}
```

失败的形状（`mink sql execute --datasource demo --command 'oops'`，退出码 1）：

```json
{
  "success": false,
  "version": 1,
  "results": [
    {
      "stmt": "oops",
      "outcome": "failed",
      "count": 0,
      "cols": [],
      "rows": [],
      "error": {
        "code": "statement_failed",
        "message": "SQL logic error: near \"oops\": syntax error (1)"
      }
    }
  ],
  "error": {
    "code": "statement_failed",
    "message": "statement 1 failed: SQL logic error: near \"oops\": syntax error (1)"
  }
}
```

package mssql_test

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/eomecon/mink"
)

// TestConnectFailureIsReportedWithoutTheSecret runs the real driver against a
// listener that accepts and closes: the failure must come back as an error
// from Open (the CLI reports it as connect_failed), never as a hang or a
// panic, and it must not carry the password.
func TestConnectFailureIsReportedWithoutTheSecret(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port

	spec := base()
	spec.Host = "127.0.0.1"
	spec.Port = port
	spec.Password = "s3cret-p@ss:word/with?chars"

	done := make(chan error, 1)
	go func() {
		conn, err := mink.Open(context.Background(), spec)
		if err == nil {
			conn.Close()
		}
		done <- err
	}()
	select {
	case err = <-done:
	case <-time.After(60 * time.Second):
		t.Fatal("Open did not return: the driver's dial timeout is not in effect")
	}
	if err == nil {
		t.Fatal("open: want an error against a listener that speaks no TDS")
	}
	if !strings.Contains(err.Error(), "open mssql") {
		t.Errorf("err = %v, want it to name the driver", err)
	}
	if strings.Contains(err.Error(), spec.Password) || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("err = %q, leaks the password", err)
	}
}

// TestStatementClassification documents how the core sorts T-SQL. The core
// decides between Query and Exec before touching the server, so a statement
// that returns rows but is sorted as a write loses them; those cases are the
// known limits README lists.
func TestStatementClassification(t *testing.T) {
	queries := []string{
		"SELECT 1",
		"select 1",
		"WITH x AS (SELECT 1 AS n) SELECT n FROM x",
		"SELECT * INTO t2 FROM t1", // a query by keyword: it answers with no rows
		"EXEC dbo.proc",
		"EXECUTE ('SELECT 1')",
		"EXECUTE dbo.proc @p = 1",
		"sp_who",
		"IF 1 = 1 SELECT 1",
		"PRINT 'hello'", // answers with a message and no result set
		"DBCC CHECKDB('app')",
		"BACKUP DATABASE app TO DISK = '/tmp/app.bak'",
		"RECONFIGURE",
		"INSERT INTO t(i) OUTPUT inserted.i VALUES (1)", // OUTPUT is T-SQL's RETURNING
		"UPDATE t SET i = 2 OUTPUT inserted.i, deleted.i",
		"DELETE FROM t OUTPUT deleted.*",
		"MERGE INTO t USING s ON t.i = s.i WHEN MATCHED THEN UPDATE SET i = s.i OUTPUT $action, inserted.*, deleted.*",
		"BEGIN TRY SELECT 1 END TRY BEGIN CATCH SELECT 2 END CATCH",
		"BEGIN SELECT 1 END",
	}
	writes := []string{
		"CREATE TABLE t(i int)",
		"CREATE PROCEDURE dbo.p AS BEGIN SELECT 1 END",
		"CREATE OR ALTER VIEW v AS SELECT 1",
		"ALTER TABLE t ADD c int",
		"DROP TABLE t",
		"TRUNCATE TABLE t",
		"UPDATE t SET i = 2",
		"DELETE FROM t",
		"MERGE INTO t USING s ON t.i = s.i WHEN MATCHED THEN UPDATE SET i = s.i",
		"SET NOCOUNT ON",
		"USE master",
		"DECLARE @i int = 1",
		"BEGIN TRANSACTION",
		"BEGIN TRAN",
		"COMMIT",
		"ROLLBACK",
		"GRANT SELECT ON t TO app",
		"SHUTDOWN",
		"KILL 52",
	}
	for _, sqlText := range queries {
		if !mink.IsQuery(sqlText) {
			t.Errorf("IsQuery(%q) = false, want true: the server's rows would be dropped", sqlText)
		}
	}
	for _, sqlText := range writes {
		if mink.IsQuery(sqlText) {
			t.Errorf("IsQuery(%q) = true, want false", sqlText)
		}
	}
}

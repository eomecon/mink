package mysql_test

import (
	"context"
	"encoding/base64"
	"net"
	"os"
	"strconv"
	"testing"

	"github.com/eomecon/mink"
	"github.com/eomecon/mink/driver/mysql"

	mysqldriver "github.com/go-sql-driver/mysql"
)

// TestIntegrationAgainstServer exercises the real driver end to end. It is
// skipped unless MINK_TEST_MYSQL_DSN points at a live server, because the unit
// tests must run without Docker or network access.
func TestIntegrationAgainstServer(t *testing.T) {
	raw := os.Getenv("MINK_TEST_MYSQL_DSN")
	if raw == "" {
		t.Skip("set MINK_TEST_MYSQL_DSN to run against a real MySQL server")
	}
	parsed, err := mysqldriver.ParseDSN(raw)
	if err != nil {
		t.Fatalf("parse MINK_TEST_MYSQL_DSN: %v", err)
	}
	host, portText, err := net.SplitHostPort(parsed.Addr)
	if err != nil {
		t.Fatalf("addr %q: %v", parsed.Addr, err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("port %q: %v", portText, err)
	}
	spec := mink.Spec{
		Driver:   mysql.Type,
		Host:     host,
		Port:     port,
		Username: parsed.User,
		Password: parsed.Passwd,
		Database: parsed.DBName,
		TLS:      mink.TLSDisable,
	}
	switch parsed.TLSConfig {
	case "skip-verify":
		spec.TLS = mink.TLSSkipVerify
	case "preferred":
		spec.TLS = mink.TLSPreferred
	case "true":
		spec.TLS = mink.TLSVerifyFull
	}

	ctx := context.Background()
	conn, err := mink.Open(ctx, spec)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()

	batch, err := conn.Exec(ctx, []mink.Stmt{{SQL: `select
  cast(1.25 as decimal(10,2)) as d,
  cast('2024-01-02 03:04:05' as datetime) as dt,
  unhex('00ff') as b,
  b'1010' as bits,
  cast(18446744073709551615 as unsigned) as u`}}, mink.Opts{})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !batch.Success {
		t.Fatalf("statement failed: %+v", batch.Results[0].Error)
	}
	res := batch.Results[0]
	row := res.Rows[0]
	if got, want := row[0], "1.25"; got != want {
		t.Errorf("decimal = %#v, want %q", got, want)
	}
	if got, want := row[1], "2024-01-02 03:04:05"; got != want {
		t.Errorf("datetime = %#v, want the server text %q", got, want)
	}
	if got, want := row[2], base64.StdEncoding.EncodeToString([]byte{0x00, 0xff}); got != want {
		t.Errorf("binary = %#v, want base64 %q", got, want)
	}
	if got, want := row[3], base64.StdEncoding.EncodeToString([]byte{0x0a}); got != want {
		t.Errorf("bit = %#v, want base64 %q", got, want)
	}
	if got, want := row[4], "18446744073709551615"; got != want {
		t.Errorf("unsigned bigint = %#v, want %q", got, want)
	}
	if enc := res.Cols[2][2]; enc != mink.EncodingBase64 {
		t.Errorf("binary encoding = %q, want %q", enc, mink.EncodingBase64)
	}
	if name := res.Cols[1][1]; name == "" {
		t.Error("datetime column carries no declared type")
	}
}

// TestIntegrationShowKeepsRows is the gated end-to-end guard for the SHOW
// regression: classification is what decides whether a statement is handed to
// Query or Exec, and Exec drops the result set. Without this the CLI answers
// `show databases` with `outcome: affected, rows: []` even though the server
// sent the rows.
func TestIntegrationShowKeepsRows(t *testing.T) {
	raw := os.Getenv("MINK_TEST_MYSQL_DSN")
	if raw == "" {
		t.Skip("set MINK_TEST_MYSQL_DSN to run against a real MySQL server")
	}
	parsed, err := mysqldriver.ParseDSN(raw)
	if err != nil {
		t.Fatalf("parse MINK_TEST_MYSQL_DSN: %v", err)
	}
	host, portText, err := net.SplitHostPort(parsed.Addr)
	if err != nil {
		t.Fatalf("addr %q: %v", parsed.Addr, err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("port %q: %v", portText, err)
	}

	ctx := context.Background()
	conn, err := mink.Open(ctx, mink.Spec{
		Driver:   mysql.Type,
		Host:     host,
		Port:     port,
		Username: parsed.User,
		Password: parsed.Passwd,
		Database: parsed.DBName,
		TLS:      mink.TLSDisable,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()

	batch, err := conn.Exec(ctx, []mink.Stmt{{SQL: "show databases"}}, mink.Opts{})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	res := batch.Results[0]
	if res.Outcome != mink.OutcomeRows {
		t.Fatalf("show databases outcome = %q, want %q", res.Outcome, mink.OutcomeRows)
	}
	if len(res.Rows) == 0 {
		t.Error("show databases returned no rows; the server always answers with at least information_schema")
	}
}

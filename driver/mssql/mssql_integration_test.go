package mssql_test

import (
	"context"
	"encoding/base64"
	"net"
	"os"
	"strconv"
	"testing"

	"github.com/eomecon/mink"
	"github.com/eomecon/mink/driver/mssql"

	"github.com/microsoft/go-mssqldb/msdsn"
)

// TestIntegrationMSSQL runs only when MINK_TEST_MSSQL_DSN names a reachable
// server, for example:
//
//	MINK_TEST_MSSQL_DSN='sqlserver://app:secret@127.0.0.1:1433?database=app&encrypt=disable' go test ./driver/mssql -count=1
//
// The unit tests never talk TDS, so a machine without Docker is still fully
// green. This test is the only place a connection string is parsed, and it
// exists to turn the environment variable into a Spec.
func TestIntegrationMSSQL(t *testing.T) {
	dsn := os.Getenv("MINK_TEST_MSSQL_DSN")
	if dsn == "" {
		t.Skip("MINK_TEST_MSSQL_DSN is not set")
	}
	parsed, err := msdsn.Parse(dsn)
	if err != nil {
		t.Fatalf("parse MINK_TEST_MSSQL_DSN: %v", err)
	}
	_, portText, err := net.SplitHostPort(net.JoinHostPort(parsed.Host, strconv.FormatUint(parsed.Port, 10)))
	if err != nil {
		t.Fatalf("address %q: %v", parsed.Host, err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("port %q: %v", portText, err)
	}

	spec := mink.Spec{
		Driver:   mssql.Type,
		Host:     parsed.Host,
		Port:     port,
		Username: parsed.User,
		Password: parsed.Password,
		Database: parsed.Database,
		TLS:      mink.TLSDisable,
	}
	switch parsed.Encryption {
	case msdsn.EncryptionOff:
		spec.TLS = mink.TLSPreferred
	case msdsn.EncryptionRequired:
		spec.TLS = mink.TLSSkipVerify
		if parsed.TLSConfig != nil && !parsed.TLSConfig.InsecureSkipVerify {
			spec.TLS = mink.TLSVerifyFull
		}
	}

	ctx := context.Background()
	conn, err := mink.Open(ctx, spec)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()

	batch, err := conn.Exec(ctx, []mink.Stmt{{SQL: `
select
  cast(123.4567 as decimal(10, 4))                      as dec,
  cast(0x00FF as varbinary(8))                          as bin,
  cast('2026-12-11' as date)                            as d,
  cast('2026-12-11T13:04:05.1234567' as datetime2(7))   as dt2,
  cast('2026-12-11T13:04:05.1234567+08:00' as datetimeoffset(7)) as dto,
  cast(0.1 as real)                                     as r,
  cast(9223372036854775807 as bigint)                   as bi
`}}, mink.Opts{})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !batch.Success {
		t.Fatalf("statement failed: %+v", batch.Results[0].Error)
	}
	res := batch.Results[0]
	want := []any{
		"123.4567", base64.StdEncoding.EncodeToString([]byte{0x00, 0xff}),
		"2026-12-11", "2026-12-11T13:04:05.1234567", "2026-12-11T05:04:05.1234567Z",
		"0.1", "9223372036854775807",
	}
	for i, w := range want {
		if got := res.Rows[0][i]; got != w {
			t.Errorf("column %d (%s) = %#v, want %#v", i, res.Cols[i][0], got, w)
		}
	}
	if enc := res.Cols[1][2]; enc != mink.EncodingBase64 {
		t.Errorf("binary encoding = %q, want %q", enc, mink.EncodingBase64)
	}
}

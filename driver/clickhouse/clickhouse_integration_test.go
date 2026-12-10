package clickhouse_test

import (
	"context"
	"net"
	"os"
	"strconv"
	"testing"

	"github.com/eomecon/mink"

	ch "github.com/ClickHouse/clickhouse-go/v2"
)

// TestIntegrationClickHouse runs only when MINK_TEST_CLICKHOUSE_DSN names a
// reachable server, for example:
//
//	MINK_TEST_CLICKHOUSE_DSN='clickhouse://app:secret@127.0.0.1:9000/app' go test ./driver/clickhouse -count=1
//
// The unit tests never dial, so a machine without Docker is still fully green.
func TestIntegrationClickHouse(t *testing.T) {
	dsn := os.Getenv("MINK_TEST_CLICKHOUSE_DSN")
	if dsn == "" {
		t.Skip("MINK_TEST_CLICKHOUSE_DSN is not set")
	}
	opts, err := ch.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse DSN: %v", err)
	}
	if len(opts.Addr) == 0 {
		t.Fatal("DSN carries no address")
	}
	host, portText, err := net.SplitHostPort(opts.Addr[0])
	if err != nil {
		t.Fatalf("split address %q: %v", opts.Addr[0], err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("port %q: %v", portText, err)
	}

	spec := mink.Spec{
		Driver:   "clickhouse",
		Host:     host,
		Port:     port,
		Username: opts.Auth.Username,
		Password: opts.Auth.Password,
		Database: opts.Auth.Database,
	}
	if opts.TLS != nil {
		spec.TLS = mink.TLSVerifyFull
	}
	ctx := context.Background()
	conn, err := mink.Open(ctx, spec)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()

	batch, err := conn.Exec(ctx, []mink.Stmt{{SQL: `
select
  toUInt64(18446744073709551615) as u64,
  toDecimal128('123.456', 9)     as dec,
  [toUInt8(1), toUInt8(2)]      as arr,
  map('a', toUInt8(1))          as m,
  toNullable(toInt32(42))       as n,
  toDate('2026-12-11')          as d,
  toDateTime64('2026-12-11 05:00:00.123', 3, 'UTC') as dt
`}}, mink.Opts{})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !batch.Success {
		t.Fatalf("success = false: %+v", batch.Results[0].Error)
	}
	row := batch.Results[0].Rows[0]
	want := []any{
		"18446744073709551615",
		"123.456000000",
		"[1,2]",
		`{"a":1}`,
		"42",
		"2026-12-11",
		"2026-12-11T05:00:00.123Z",
	}
	for i, w := range want {
		if got := row[i]; got != w {
			t.Errorf("column %d (%s) = %#v, want %#v", i, batch.Results[0].Cols[i][0], got, w)
		}
	}
	if enc := batch.Results[0].Cols[2][2]; enc != mink.EncodingJSON {
		t.Errorf("array encoding = %q, want json", enc)
	}
	if enc := batch.Results[0].Cols[3][2]; enc != mink.EncodingJSON {
		t.Errorf("map encoding = %q, want json", enc)
	}
}

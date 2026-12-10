package pg_test

import (
	"context"
	"encoding/base64"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eomecon/mink"
	"github.com/eomecon/mink/driver/pg"

	"github.com/jackc/pgx/v5"
)

// TestIntegrationAgainstServer exercises the real driver end to end. It is
// skipped unless MINK_TEST_PG_DSN points at a live PostgreSQL server, because
// the unit tests must run without Docker or network access.
func TestIntegrationAgainstServer(t *testing.T) {
	raw := os.Getenv("MINK_TEST_PG_DSN")
	if raw == "" {
		t.Skip("set MINK_TEST_PG_DSN to run against a real PostgreSQL server")
	}
	parsed, err := pgx.ParseConfig(raw)
	if err != nil {
		t.Fatalf("parse MINK_TEST_PG_DSN: %v", err)
	}
	spec := mink.Spec{
		Driver:   pg.Type,
		Host:     parsed.Host,
		Port:     int(parsed.Port),
		Username: parsed.User,
		Password: parsed.Password,
		Database: parsed.Database,
		TLS:      mink.TLSDisable,
	}
	if parsed.TLSConfig != nil {
		spec.TLS = mink.TLSSkipVerify
		if parsed.TLSConfig.ServerName != "" && !parsed.TLSConfig.InsecureSkipVerify {
			spec.TLS = mink.TLSVerifyFull
		}
	}

	ctx := context.Background()
	conn, err := mink.Open(ctx, spec)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()

	batch, err := conn.Exec(ctx, []mink.Stmt{{SQL: `select
  0.12345678901234567890123456789::numeric as n,
  'NaN'::numeric as nan,
  'Infinity'::numeric as inf,
  date '2024-01-02' as d,
  timestamp '2024-01-02 03:04:05.123456' as ts,
  timestamptz '2024-01-02 03:04:05.123456+08' as tstz,
  '\x00ff'::bytea as b,
  '{"b":1,"a":2}'::json as j,
  '{1,2,3}'::int4[] as arr,
  '550e8400-e29b-41d4-a716-446655440000'::uuid as u`}}, mink.Opts{})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !batch.Success {
		t.Fatalf("statement failed: %+v", batch.Results[0].Error)
	}
	res := batch.Results[0]
	row := res.Rows[0]

	checks := []struct {
		index int
		want  string
	}{
		{0, "0.12345678901234567890123456789"},
		{1, "NaN"},
		{2, "Infinity"},
		{3, "2024-01-02"},
		{4, "2024-01-02T03:04:05.123456"},
		{6, base64.StdEncoding.EncodeToString([]byte{0x00, 0xff})},
		{7, `{"b":1,"a":2}`},
		{8, "{1,2,3}"},
		{9, "550e8400-e29b-41d4-a716-446655440000"},
	}
	for _, check := range checks {
		if got, want := row[check.index], check.want; got != want {
			t.Errorf("column %d = %#v, want %q", check.index, got, want)
		}
	}

	tstz, err := time.Parse(time.RFC3339Nano, row[5].(string))
	if err != nil {
		t.Fatalf("timestamptz %#v is not RFC3339: %v", row[5], err)
	}
	if got, want := row[5], "2024-01-01T19:04:05.123456Z"; got != want {
		t.Errorf("timestamptz = %#v, want %q", got, want)
	}
	want := time.Date(2024, 1, 2, 3, 4, 5, 123456000, time.FixedZone("+08", 8*3600))
	if !tstz.Equal(want) {
		t.Errorf("timestamptz = %s, want instant %s", tstz, want)
	}

	if enc := res.Cols[6][2]; enc != mink.EncodingBase64 {
		t.Errorf("bytea encoding = %q, want %q", enc, mink.EncodingBase64)
	}
	for i, col := range res.Cols {
		if strings.TrimSpace(col[1]) == "" {
			t.Errorf("column %d carries no declared type", i)
		}
	}
}

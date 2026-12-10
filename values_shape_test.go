package mink_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"math/big"
	"testing"
	"time"

	"github.com/eomecon/mink"
	"github.com/eomecon/mink/driver/clickhouse"
)

// The fake driver below returns the Go shapes clickhouse-go's database/sql
// adapter hands back. It reuses the rows plumbing from values_core_test.go, and
// registers the real driver's ValueShape so the envelope is produced exactly as
// it would be against a server.

func init() {
	mink.Register(mink.Driver{Type: "fake-clickhouse-values", Open: func(context.Context, mink.Spec) (*sql.DB, error) {
		big256 := new(big.Int).Exp(big.NewInt(2), big.NewInt(200), nil)
		big256.Neg(big256)
		rows := &fakeRows{
			columns: []fakeColumn{
				{name: "u64", dbType: "UInt64"},
				{name: "dec", dbType: "Decimal(38, 9)"},
				{name: "arr", dbType: "Array(UInt8)"},
				{name: "m", dbType: "Map(String, UInt8)"},
				{name: "n", dbType: "Nullable(Int32)"},
				{name: "d", dbType: "Date"},
				{name: "dt", dbType: "DateTime64(3)"},
				{name: "i256", dbType: "Int256"},
				{name: "n_arr", dbType: "Nullable(Array(UInt8))"},
			},
			values: [][]driver.Value{{
				uint64(18446744073709551615),
				"123.456000000", // what clickhouse-go hands over for Decimal, via driver.Valuer
				[]byte{1, 2, 3},
				map[string]uint8{"a": 1},
				int32(42),
				time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC),
				time.Date(2026, 12, 11, 5, 0, 0, 123000000, time.UTC),
				*big256,
				nil,
			}},
		}
		return sql.OpenDB(fakeConnector{rows: rows}), nil
	}, ValueShape: clickhouse.Shape})
}

// TestClickHouseValueShapesGoThroughExec drives the ClickHouse shapes through
// Conn.Exec and checks the whole envelope: digit-exact integers, exact decimals,
// nested values as JSON with the json marker, Nullable NULL, and Date versus
// DateTime64 time shapes.
func TestClickHouseValueShapesGoThroughExec(t *testing.T) {
	conn, err := mink.Open(context.Background(), mink.Spec{Driver: "fake-clickhouse-values", DSN: "fake"})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()

	batch := exec(t, conn, mink.Opts{Full: true}, "select * from fake")
	if !batch.Success {
		t.Fatalf("success = false: %+v", batch.Results)
	}
	res := batch.Results[0]
	if len(res.Rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(res.Rows))
	}
	row := res.Rows[0]
	big256 := new(big.Int).Exp(big.NewInt(2), big.NewInt(200), nil)
	big256.Neg(big256)
	want := []any{
		"18446744073709551615",
		"123.456000000",
		"[1,2,3]",
		`{"a":1}`,
		"42",
		"2026-12-11",
		"2026-12-11T05:00:00.123Z",
		big256.String(),
		nil,
	}
	for i, w := range want {
		if got := row[i]; got != w {
			t.Errorf("column %d (%s) = %#v, want %#v", i, res.Cols[i][0], got, w)
		}
	}

	wantTypes := []string{"UInt64", "Decimal(38, 9)", "Array(UInt8)", "Map(String, UInt8)", "Nullable(Int32)", "Date", "DateTime64(3)", "Int256", "Nullable(Array(UInt8))"}
	for i, w := range wantTypes {
		if got := res.Cols[i][1]; got != w {
			t.Errorf("column %d type = %q, want %q", i, got, w)
		}
	}
	for _, i := range []int{2, 3, 8} {
		if got := res.Cols[i][2]; got != mink.EncodingJSON {
			t.Errorf("column %d (%s) encoding = %q, want %q", i, res.Cols[i][0], got, mink.EncodingJSON)
		}
	}
	for _, i := range []int{0, 1, 4, 5, 6, 7} {
		if got := res.Cols[i][2]; got != "" {
			t.Errorf("column %d (%s) encoding = %q, want empty", i, res.Cols[i][0], got)
		}
	}
	// The nested NULL keeps its column marked json even though the value is
	// JSON null, and no column claims Base64.
	if row[8] != nil {
		t.Errorf("nullable array = %#v, want nil", row[8])
	}
	t.Logf("u64=%q dec=%q array=%q map=%q nullable=%q date=%q datetime64=%q int256=%q nullable_array=%v",
		row[0], row[1], row[2], row[3], row[4], row[5], row[6], row[7], row[8])
}

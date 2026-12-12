package trino

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eomecon/mink"
)

// fakeCoordinator answers the three requests the client makes: the server info
// Ping reads, the HEAD Ping sends to check credentials, and the statement
// itself. One page is answered with data and no nextUri, so the driver never
// asks for another.
const queryResponse = `{
  "id": "20261211_00001_abcde",
  "columns": [
    {"name": "n", "type": "bigint", "typeSignature": {"rawType": "bigint"}},
    {"name": "dec", "type": "decimal(38, 9)", "typeSignature": {"rawType": "decimal", "arguments": [{"kind": "LONG", "value": 38}, {"kind": "LONG", "value": 9}]}},
    {"name": "ts", "type": "timestamp(3)", "typeSignature": {"rawType": "timestamp", "arguments": [{"kind": "LONG", "value": 3}]}},
    {"name": "tsz", "type": "timestamp(3) with time zone", "typeSignature": {"rawType": "timestamp with time zone", "arguments": [{"kind": "LONG", "value": 3}]}},
    {"name": "d", "type": "date", "typeSignature": {"rawType": "date"}},
    {"name": "t", "type": "time(3)", "typeSignature": {"rawType": "time", "arguments": [{"kind": "LONG", "value": 3}]}},
    {"name": "bin", "type": "varbinary", "typeSignature": {"rawType": "varbinary"}},
    {"name": "arr", "type": "array(integer)", "typeSignature": {"rawType": "array", "arguments": [{"kind": "TYPE", "value": {"rawType": "integer"}}]}},
    {"name": "m", "type": "map(varchar, integer)", "typeSignature": {"rawType": "map", "arguments": [{"kind": "TYPE", "value": {"rawType": "varchar"}}, {"kind": "TYPE", "value": {"rawType": "integer"}}]}},
    {"name": "r", "type": "row(a integer, b varchar)", "typeSignature": {"rawType": "row", "arguments": [
      {"kind": "NAMED_TYPE", "value": {"fieldName": {"name": "a"}, "typeSignature": {"rawType": "integer"}}},
      {"kind": "NAMED_TYPE", "value": {"fieldName": {"name": "b"}, "typeSignature": {"rawType": "varchar"}}}
    ]}},
    {"name": "j", "type": "json", "typeSignature": {"rawType": "json"}},
    {"name": "f", "type": "double", "typeSignature": {"rawType": "double"}},
    {"name": "u", "type": "uuid", "typeSignature": {"rawType": "uuid"}},
    {"name": "none", "type": "varchar", "typeSignature": {"rawType": "varchar"}}
  ],
  "data": [[
    9223372036854775807,
    "123.450000000",
    "2026-12-11 13:04:05.123",
    "2026-12-11 13:04:05.123 UTC",
    "2026-12-11",
    "13:04:05.123",
    "AP8=",
    [1, 2],
    {"a": 1},
    [1, "x"],
    "{\"k\":1}",
    1.5,
    "6ba7b810-9dad-11d1-80b4-00c04fd430c8",
    null
  ]],
  "stats": {"state": "FINISHED"},
  "updateCount": 0
}`

const writeResponse = `{
  "id": "20261211_00002_abcde",
  "stats": {"state": "FINISHED"},
  "updateType": "INSERT",
  "updateCount": 5
}`

// trinoServer starts a coordinator stand-in and returns its host and port.
//
// The POST answers with a query id and a nextUri, the way a coordinator does,
// and the page that follows carries the columns and the row; the client reads
// data only from the pages, never from the POST response.
func trinoServer(t *testing.T) (host string, port int) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/info":
			io.WriteString(w, `{"nodeVersion":{"version":"476"},"environment":"test","coordinator":true,"starting":false,"uptime":"1.00s"}`)
		case r.Method == http.MethodHead && r.URL.Path == "/v1/statement":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/statement":
			body, _ := io.ReadAll(r.Body)
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(string(body))), "insert") {
				io.WriteString(w, writeResponse)
				return
			}
			io.WriteString(w, `{"id": "q1", "nextUri": "http://`+r.Host+`/v1/statement/q1/1", "stats": {"state": "RUNNING"}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/statement/q1/1":
			io.WriteString(w, queryResponse)
		default:
			http.Error(w, "unexpected request "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)

	address := server.Listener.Addr().String()
	host, rawPort, ok := strings.Cut(address, ":")
	if !ok {
		t.Fatalf("listener address %q has no port", address)
	}
	if _, err := fmt.Sscanf(rawPort, "%d", &port); err != nil {
		t.Fatalf("port %q: %v", rawPort, err)
	}
	return host, port
}

// TestEnvelopeOfRealClient drives the real client against a stand-in
// coordinator and checks the whole envelope: the server's type names in cols,
// the Base64 and JSON markers, and the rendered values, including a zone-less
// timestamp that must not claim a zone and a ROW that must come out as an
// object.
func TestEnvelopeOfRealClient(t *testing.T) {
	host, port := trinoServer(t)
	conn, err := mink.Open(context.Background(), mink.Spec{
		Driver: Type, Host: host, Port: port, Username: "app", TLS: mink.TLSDisable,
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()

	batch, err := conn.Exec(context.Background(), []mink.Stmt{
		{SQL: "select * from t"},
		{SQL: "insert into t values 1"},
	}, mink.Opts{})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !batch.Success {
		t.Fatalf("success = false: %+v", batch.Results)
	}
	res := batch.Results[0]
	if res.Outcome != mink.OutcomeRows || res.Count != 1 || len(res.Rows) != 1 {
		t.Fatalf("query result = outcome %q count %d rows %d", res.Outcome, res.Count, len(res.Rows))
	}
	row := res.Rows[0]
	want := []any{
		"9223372036854775807", "123.450000000", "2026-12-11T13:04:05.123", "2026-12-11T13:04:05.123Z",
		"2026-12-11", "13:04:05.123", base64.StdEncoding.EncodeToString([]byte{0x00, 0xff}),
		"[1,2]", `{"a":1}`, `{"a":1,"b":"x"}`, `{"k":1}`, "1.5",
		"6ba7b810-9dad-11d1-80b4-00c04fd430c8", nil,
	}
	for i, w := range want {
		if got := row[i]; got != w {
			t.Errorf("column %d (%s) = %#v, want %#v", i, res.Cols[i][0], got, w)
		}
	}
	wantTypes := []string{
		"BIGINT", "DECIMAL", "TIMESTAMP", "TIMESTAMP WITH TIME ZONE", "DATE", "TIME", "VARBINARY",
		"ARRAY(INTEGER)", "MAP(VARCHAR, INTEGER)", "ROW(a INTEGER, b VARCHAR)", "JSON", "DOUBLE", "UUID", "VARCHAR",
	}
	for i, w := range wantTypes {
		if got := res.Cols[i][1]; got != w {
			t.Errorf("column %d type = %q, want %q", i, got, w)
		}
	}
	for _, i := range []int{7, 8, 9} {
		if got := res.Cols[i][2]; got != mink.EncodingJSON {
			t.Errorf("column %d (%s) encoding = %q, want %q", i, res.Cols[i][0], got, mink.EncodingJSON)
		}
	}
	if got := res.Cols[6][2]; got != mink.EncodingBase64 {
		t.Errorf("varbinary encoding = %q, want %q", got, mink.EncodingBase64)
	}

	affected := batch.Results[1]
	if affected.Outcome != mink.OutcomeAffected || affected.Count != 5 {
		t.Errorf("insert result = outcome %q count %d, want affected with the server's update count", affected.Outcome, affected.Count)
	}
}

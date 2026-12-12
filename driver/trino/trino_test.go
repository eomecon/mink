package trino

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/eomecon/mink"
)

// TestOpenUnreachableFails pins the failure path Open depends on: a connection
// that cannot be made is an error before any statement runs, and the error
// never carries the password.
func TestOpenUnreachableFails(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()

	_, err = mink.Open(context.Background(), mink.Spec{
		Driver: Type, Host: "127.0.0.1", Port: port,
		Username: "app", Password: "s3cret-canary", TLS: mink.TLSSkipVerify,
	})
	if err == nil {
		t.Fatal("open succeeded against a closed port")
	}
	if !strings.Contains(err.Error(), "mink: open trino") {
		t.Errorf("error = %v, want it to name the driver", err)
	}
	if strings.Contains(err.Error(), "s3cret") {
		t.Errorf("error leaks the password: %v", err)
	}
}

// TestConnectorRefusesAnonymousLogin keeps the client's requirement at the
// connector edge: every Trino request identifies its user.
func TestConnectorRefusesAnonymousLogin(t *testing.T) {
	_, err := Connector(mink.Spec{Driver: Type, Host: "coordinator.internal", Port: 8080})
	if err == nil || !strings.Contains(err.Error(), "username is required") {
		t.Fatalf("Connector error = %v, want it to refuse an empty user name", err)
	}
}

// TestIntegrationTrino runs against a real coordinator. It is skipped unless
// MINK_TEST_TRINO_DSN names one, so the default test run needs no server.
func TestIntegrationTrino(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("MINK_TEST_TRINO_DSN"))
	if dsn == "" {
		t.Skip("MINK_TEST_TRINO_DSN is not set")
	}
	spec, err := integrationSpec(dsn)
	if err != nil {
		t.Fatalf("MINK_TEST_TRINO_DSN: %v", err)
	}
	conn, err := mink.Open(context.Background(), spec)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()

	batch, err := conn.Exec(context.Background(), []mink.Stmt{
		{SQL: "select 1 as one, cast('2026-12-11 13:04:05.123' as timestamp(3)) as ts"},
	}, mink.Opts{})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !batch.Success {
		t.Fatalf("success = false: %+v", batch.Results)
	}
	res := batch.Results[0]
	if res.Outcome != mink.OutcomeRows || res.Count != 1 {
		t.Fatalf("result = outcome %q count %d", res.Outcome, res.Count)
	}
	if got := res.Rows[0][0]; got != "1" {
		t.Errorf("column 1 = %#v, want \"1\"", got)
	}
	if got, _ := res.Rows[0][1].(string); strings.HasSuffix(got, "Z") {
		t.Errorf("zone-less timestamp = %q, want no zone suffix", got)
	}
}

// integrationSpec turns a coordinator URL into a spec: http is a plaintext
// endpoint, https is verified against the system roots.
func integrationSpec(dsn string) (mink.Spec, error) {
	parsed, err := url.Parse(dsn)
	if err != nil {
		return mink.Spec{}, err
	}
	if parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return mink.Spec{}, fmt.Errorf("expected http(s)://[user[:password]@]host[:port][/catalog/schema]")
	}
	port := 8080
	if rawPort := parsed.Port(); rawPort != "" {
		if port, err = strconv.Atoi(rawPort); err != nil {
			return mink.Spec{}, fmt.Errorf("port %q: %w", rawPort, err)
		}
	}
	spec := mink.Spec{
		Driver: Type,
		Host:   parsed.Hostname(),
		Port:   port,
		TLS:    mink.TLSDisable,
	}
	if parsed.Scheme == "https" {
		spec.TLS = mink.TLSVerifyFull
	}
	if parsed.User != nil {
		spec.Username = parsed.User.Username()
		spec.Password, _ = parsed.User.Password()
	}
	spec.Database = strings.Trim(parsed.Path, "/")
	return spec, nil
}

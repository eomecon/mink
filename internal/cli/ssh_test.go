package cli_test

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/eomecon/mink/internal/sshtest"
	"golang.org/x/crypto/ssh/knownhosts"
)

// sshUserHome prepares a private HOME with a known_hosts file and points the
// process at it, so no test reads the real ~/.ssh.
func sshUserHome(t *testing.T, knownHosts string) string {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir .ssh: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "known_hosts"), []byte(knownHosts), 0o600); err != nil {
		t.Fatalf("write known_hosts: %v", err)
	}
	t.Setenv("HOME", home)
	return home
}

// addSSHMySQL saves a MySQL data source reached through the given bastion.
func addSSHMySQL(t *testing.T, home, bastionAddr string, targetHost string, targetPort int) {
	t.Helper()
	bastionHost, bastionPort := splitHostPort(t, bastionAddr)
	code, stdout, _ := run(t, home,
		"datasource", "add",
		"--name", "prod",
		"--type", "mysql",
		"--host", targetHost,
		"--port", strconv.Itoa(targetPort),
		"--username", "app",
		"--password-env", "DB_PASS",
		"--ssh-host", bastionHost,
		"--ssh-port", strconv.Itoa(bastionPort),
		"--ssh-user", "tester",
		"--ssh-auth", "password",
		"--ssh-passphrase-env", "SSH_PASS",
	)
	if code != 0 {
		t.Fatalf("datasource add exit = %d\n%s", code, stdout)
	}
}

func splitHostPort(t *testing.T, addr string) (string, int) {
	t.Helper()
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("split %q: %v", addr, err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("port %q: %v", portText, err)
	}
	return host, port
}

// TestDatasourceSSHIsStoredAndShown covers the storage shape: the tunnel block
// is persisted, shown and listed, and the passphrase value never appears.
func TestDatasourceSSHIsStoredAndShown(t *testing.T) {
	sshUserHome(t, "")
	home := t.TempDir()
	t.Setenv("SSH_PASS", "hunter2-should-not-leak")

	code, stdout, stderr := run(t, home,
		"datasource", "add",
		"--name", "prod",
		"--type", "mysql",
		"--host", "db.internal",
		"--password-env", "DB_PASS",
		"--ssh", "prod-bastion",
		"--ssh-host", "bastion.internal",
		"--ssh-port", "2222",
		"--ssh-user", "deploy",
		"--ssh-identity", "/keys/prod",
		"--ssh-passphrase-env", "SSH_PASS",
		"--ssh-proxy-jump", "ops-jump",
		"--ssh-host-key", "none",
	)
	if code != 0 {
		t.Fatalf("add exit = %d\n%s%s", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "warning") || !strings.Contains(stderr, "host key") {
		t.Errorf("missing host key warning on stderr: %q", stderr)
	}
	if strings.Contains(stdout, "hunter2") {
		t.Fatalf("stdout leaked the passphrase value:\n%s", stdout)
	}
	env := envelope(t, stdout)
	data, _ := env["data"].(map[string]any)
	ds, _ := data["datasource"].(map[string]any)
	sshBlock, ok := ds["ssh"].(map[string]any)
	if !ok {
		t.Fatalf("datasource has no ssh block: %v", ds)
	}
	want := map[string]any{
		"alias":          "prod-bastion",
		"host":           "bastion.internal",
		"port":           float64(2222),
		"user":           "deploy",
		"identity_file":  "/keys/prod",
		"passphrase_env": "SSH_PASS",
		"auth":           "key",
		"host_key_check": "none",
		"proxy_jump":     "ops-jump",
	}
	for key, value := range want {
		if sshBlock[key] != value {
			t.Errorf("ssh.%s = %v, want %v", key, sshBlock[key], value)
		}
	}
	if _, present := sshBlock["secret"]; present {
		t.Errorf("ssh block has a secret field: %v", sshBlock)
	}

	for _, sub := range []string{"show", "list"} {
		args := []string{"datasource", sub}
		if sub == "show" {
			args = append(args, "prod")
		}
		code, stdout, _ := run(t, home, args...)
		if code != 0 {
			t.Fatalf("%s exit = %d\n%s", sub, code, stdout)
		}
		if strings.Contains(stdout, "hunter2") {
			t.Fatalf("%s leaked the passphrase value:\n%s", sub, stdout)
		}
		if !strings.Contains(stdout, `"passphrase_env": "SSH_PASS"`) {
			t.Errorf("%s does not show the tunnel config:\n%s", sub, stdout)
		}
	}
}

// TestDatasourceAddHelpListsSSHFlags keeps help and flags in sync.
func TestDatasourceAddHelpListsSSHFlags(t *testing.T) {
	code, stdout, stderr := run(t, t.TempDir(), "datasource", "add", "--help")
	if code != 0 {
		t.Fatalf("help exit = %d\n%s%s", code, stdout, stderr)
	}
	help := stdout + stderr
	for _, flag := range []string{
		"--ssh ", "--ssh-host", "--ssh-port", "--ssh-user", "--ssh-identity",
		"--ssh-passphrase-env", "--ssh-auth", "--ssh-host-key", "--ssh-proxy-jump",
	} {
		if !strings.Contains(help, flag) {
			t.Errorf("help lacks %q:\n%s", flag, help)
		}
	}
	for _, value := range []string{"key, agent, password", "known_hosts, none"} {
		if !strings.Contains(help, value) {
			t.Errorf("help lacks enum %q:\n%s", value, help)
		}
	}
}

// TestDatasourceTestReportsTunnelStages runs the real CLI against an in-process
// bastion and pins each failure envelope plus its exit code.
func TestDatasourceTestReportsTunnelStages(t *testing.T) {
	const password = "bastion-password"

	t.Run("hostkey", func(t *testing.T) {
		srv := sshtest.Start(t, sshtest.Options{Password: password})
		t.Cleanup(srv.Close)
		_, other := sshtest.GenerateKey(t)
		sshUserHome(t, knownhosts.Line([]string{srv.Addr}, other.PublicKey())+"\n")
		home := t.TempDir()
		t.Setenv("SSH_PASS", password)
		t.Setenv("DB_PASS", "db-secret")
		addSSHMySQL(t, home, srv.Addr, "127.0.0.1", 3306)

		code, stdout, _ := run(t, home, "datasource", "test", "prod")
		assertTunnelEnvelope(t, code, stdout, "hostkey")
	})

	t.Run("auth", func(t *testing.T) {
		srv := sshtest.Start(t, sshtest.Options{Password: password})
		t.Cleanup(srv.Close)
		sshUserHome(t, srv.KnownHostsLine())
		home := t.TempDir()
		t.Setenv("SSH_PASS", "wrong-password")
		t.Setenv("DB_PASS", "db-secret")
		addSSHMySQL(t, home, srv.Addr, "127.0.0.1", 3306)

		code, stdout, _ := run(t, home, "datasource", "test", "prod")
		assertTunnelEnvelope(t, code, stdout, "auth")
	})

	t.Run("forward", func(t *testing.T) {
		srv := sshtest.Start(t, sshtest.Options{Password: password})
		t.Cleanup(srv.Close)
		sshUserHome(t, srv.KnownHostsLine())
		home := t.TempDir()
		t.Setenv("SSH_PASS", password)
		t.Setenv("DB_PASS", "db-secret")
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		closedAddr := ln.Addr().String()
		ln.Close()
		host, port := splitHostPort(t, closedAddr)
		addSSHMySQL(t, home, srv.Addr, host, port)

		code, stdout, _ := run(t, home, "datasource", "test", "prod")
		assertTunnelEnvelope(t, code, stdout, "forward")
	})
}

// assertTunnelEnvelope decodes the single failure envelope and checks both the
// code and the stage in the message, plus the exit code.
func assertTunnelEnvelope(t *testing.T, code int, stdout, stage string) {
	t.Helper()
	if code != 1 {
		t.Errorf("exit = %d, want 1\n%s", code, stdout)
	}
	env := envelope(t, stdout)
	if env["success"] != false {
		t.Fatalf("success = %v, want false\n%s", env["success"], stdout)
	}
	errBlock, _ := env["error"].(map[string]any)
	if errBlock["code"] != "ssh_tunnel_failed" {
		t.Fatalf("code = %v, want ssh_tunnel_failed\n%s", errBlock["code"], stdout)
	}
	message, _ := errBlock["message"].(string)
	if !strings.Contains(message, "ssh tunnel "+stage) {
		t.Errorf("message = %q, want the %q stage", message, stage)
	}
	t.Logf("exit=%d code=%v message=%q", code, errBlock["code"], message)
	// A failure envelope still carries exactly one JSON object and no rows.
	var only map[string]any
	if err := json.Unmarshal([]byte(stdout), &only); err != nil {
		t.Errorf("stdout is not one JSON object: %v", err)
	}
}

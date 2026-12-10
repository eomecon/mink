package mink

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eomecon/mink/internal/sshtest"
	"golang.org/x/crypto/ssh/knownhosts"
)

const tunnelPassword = "bastion-password"

// startEcho listens on loopback and echoes every byte back.
func startEcho(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("echo listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				io.Copy(conn, conn)
			}()
		}
	}()
	return ln.Addr().String()
}

// sshHomeWithKnownHosts writes a private ~/.ssh/known_hosts for one server.
func sshHomeWithKnownHosts(t *testing.T, lines ...string) string {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir .ssh: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "known_hosts"), []byte(strings.Join(lines, "")), 0o600); err != nil {
		t.Fatalf("write known_hosts: %v", err)
	}
	return home
}

// tunnelConfig builds the SSH block for one test server.
func tunnelConfig(t *testing.T, srv *sshtest.Server, home string) SSH {
	t.Helper()
	host, port := splitAddr(t, srv.Addr)
	return SSH{
		Host:         host,
		Port:         port,
		User:         "tester",
		Auth:         SSHAuthPassword,
		Secret:       tunnelPassword,
		HostKeyCheck: SSHHostKeyKnownHosts,
		Home:         home,
	}
}

func splitAddr(t *testing.T, addr string) (string, int) {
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

func assertStage(t *testing.T, err error, stage string) {
	t.Helper()
	var tunnelErr *SSHTunnelError
	if !errors.As(err, &tunnelErr) {
		t.Fatalf("err = %v, want *SSHTunnelError stage %q", err, stage)
	}
	if tunnelErr.Stage != stage {
		t.Fatalf("stage = %q, want %q (err: %v)", tunnelErr.Stage, stage, tunnelErr)
	}
}

// TestTunnelForwardsBytesOverLoopback is the default end-to-end test: an
// in-process SSH server, a loopback listener, a real byte round trip.
func TestTunnelForwardsBytesOverLoopback(t *testing.T) {
	srv := sshtest.Start(t, sshtest.Options{Password: tunnelPassword})
	t.Cleanup(srv.Close)
	target := startEcho(t)
	home := sshHomeWithKnownHosts(t, srv.KnownHostsLine())

	tunnel, err := dialTunnel(context.Background(), tunnelConfig(t, srv, home), target)
	if err != nil {
		t.Fatalf("dialTunnel: %v", err)
	}
	defer tunnel.Close()

	host, portText, err := net.SplitHostPort(tunnel.Addr())
	if err != nil {
		t.Fatalf("tunnel addr %q: %v", tunnel.Addr(), err)
	}
	if host != "127.0.0.1" {
		t.Errorf("listener host = %q, want 127.0.0.1", host)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port == 0 {
		t.Fatalf("listener port = %q, want a random non-zero port", portText)
	}

	conn, err := net.Dial("tcp", tunnel.Addr())
	if err != nil {
		t.Fatalf("dial tunnel %s: %v", tunnel.Addr(), err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	payload := []byte("hello through 127.0.0.1:" + portText)
	if _, err := conn.Write(payload); err != nil {
		t.Fatalf("write: %v", err)
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatalf("read: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("echo = %q, want %q", got, payload)
	}
	t.Logf("tunnel %s -> %s; wrote %q and read %q", tunnel.Addr(), target, payload, got)
}

// TestTunnelReportsHostKeyMismatch pins the hostkey stage.
func TestTunnelReportsHostKeyMismatch(t *testing.T) {
	srv := sshtest.Start(t, sshtest.Options{Password: tunnelPassword})
	t.Cleanup(srv.Close)
	_, other := sshtest.GenerateKey(t)
	// The file knows a different key for this address.
	home := sshHomeWithKnownHosts(t, knownhosts.Line([]string{srv.Addr}, other.PublicKey())+"\n")

	_, err := dialTunnel(context.Background(), tunnelConfig(t, srv, home), startEcho(t))
	assertStage(t, err, StageHostKey)
}

// TestTunnelReportsAuthFailure pins the auth stage.
func TestTunnelReportsAuthFailure(t *testing.T) {
	srv := sshtest.Start(t, sshtest.Options{Password: tunnelPassword})
	t.Cleanup(srv.Close)
	home := sshHomeWithKnownHosts(t, srv.KnownHostsLine())
	cfg := tunnelConfig(t, srv, home)
	cfg.Secret = "wrong-password"

	_, err := dialTunnel(context.Background(), cfg, startEcho(t))
	assertStage(t, err, StageAuth)
}

// TestTunnelReportsForwardFailure pins the forward stage: the bastion rejects
// the direct-tcpip channel, so the setup probe fails before any driver runs.
func TestTunnelReportsForwardFailure(t *testing.T) {
	srv := sshtest.Start(t, sshtest.Options{Password: tunnelPassword, RefuseForward: true})
	t.Cleanup(srv.Close)
	home := sshHomeWithKnownHosts(t, srv.KnownHostsLine())

	_, err := dialTunnel(context.Background(), tunnelConfig(t, srv, home), startEcho(t))
	assertStage(t, err, StageForward)
}

// TestTunnelThroughProxyJumpChain connects through two in-process bastions.
func TestTunnelThroughProxyJumpChain(t *testing.T) {
	jump := sshtest.Start(t, sshtest.Options{Password: tunnelPassword})
	t.Cleanup(jump.Close)
	final := sshtest.Start(t, sshtest.Options{Password: tunnelPassword})
	t.Cleanup(final.Close)
	target := startEcho(t)
	home := sshHomeWithKnownHosts(t, jump.KnownHostsLine(), final.KnownHostsLine())

	cfg := tunnelConfig(t, final, home)
	cfg.ProxyJump = jump.Addr

	tunnel, err := dialTunnel(context.Background(), cfg, target)
	if err != nil {
		t.Fatalf("dialTunnel with ProxyJump: %v", err)
	}
	defer tunnel.Close()

	conn, err := net.Dial("tcp", tunnel.Addr())
	if err != nil {
		t.Fatalf("dial tunnel: %v", err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	payload := []byte("jump chain")
	if _, err := conn.Write(payload); err != nil {
		t.Fatalf("write: %v", err)
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatalf("read: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("echo = %q, want %q", got, payload)
	}
}

// TestProxyJumpChainChecksEveryHostKey drops the final hop's known_hosts entry
// and expects a host key failure on that hop, not a pass-through.
func TestProxyJumpChainChecksEveryHostKey(t *testing.T) {
	jump := sshtest.Start(t, sshtest.Options{Password: tunnelPassword})
	t.Cleanup(jump.Close)
	final := sshtest.Start(t, sshtest.Options{Password: tunnelPassword})
	t.Cleanup(final.Close)
	home := sshHomeWithKnownHosts(t, jump.KnownHostsLine())

	cfg := tunnelConfig(t, final, home)
	cfg.ProxyJump = jump.Addr

	_, err := dialTunnel(context.Background(), cfg, startEcho(t))
	assertStage(t, err, StageHostKey)
}

// TestSSHConfigAliasResolvesAndExplicitFieldsOverride pins the alias semantics:
// the Host block is the base, explicit fields override one by one.
func TestSSHConfigAliasResolvesAndExplicitFieldsOverride(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	config := `Host prod-bastion
  HostName bastion.internal
  Port 2222
  User deploy
  IdentityFile ~/.ssh/prod_key
  ProxyJump ops-jump

Host ops-jump
  HostName jump.internal
  Port 2200
  User ops
`
	if err := os.WriteFile(filepath.Join(dir, "config"), []byte(config), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	endpoint, jumps, err := resolveSSH(SSH{Alias: "prod-bastion", Home: home})
	if err != nil {
		t.Fatalf("resolveSSH: %v", err)
	}
	if endpoint.Host != "bastion.internal" || endpoint.Port != 2222 || endpoint.User != "deploy" {
		t.Errorf("endpoint = %s:%d user %s", endpoint.Host, endpoint.Port, endpoint.User)
	}
	wantIdentity := filepath.Join(home, ".ssh", "prod_key")
	if len(endpoint.Identities) != 1 || endpoint.Identities[0] != wantIdentity {
		t.Errorf("identities = %v, want [%s]", endpoint.Identities, wantIdentity)
	}
	if len(jumps) != 1 || jumps[0].Host != "jump.internal" || jumps[0].Port != 2200 || jumps[0].User != "ops" {
		t.Errorf("jumps = %+v", jumps)
	}

	overridden, _, err := resolveSSH(SSH{
		Alias:        "prod-bastion",
		Host:         "override.internal",
		Port:         2022,
		User:         "me",
		IdentityFile: "/tmp/other_key",
		ProxyJump:    "direct-jump:2201",
		Home:         home,
	})
	if err != nil {
		t.Fatalf("resolveSSH override: %v", err)
	}
	if overridden.Host != "override.internal" || overridden.Port != 2022 || overridden.User != "me" {
		t.Errorf("overridden = %s:%d user %s", overridden.Host, overridden.Port, overridden.User)
	}
	if len(overridden.Identities) != 1 || overridden.Identities[0] != "/tmp/other_key" {
		t.Errorf("identities = %v", overridden.Identities)
	}

	if _, directJumps, err := resolveSSH(SSH{Alias: "prod-bastion", ProxyJump: "direct-jump:2201", Home: home}); err != nil {
		t.Fatalf("resolveSSH direct jump: %v", err)
	} else if len(directJumps) != 1 || directJumps[0].Host != "direct-jump" || directJumps[0].Port != 2201 {
		t.Errorf("direct jumps = %+v", directJumps)
	}
}

// TestSSHConfigIsNotReadWithoutAlias keeps the zero-cost promise: without
// --ssh the file is never opened, even when it is unreadable.
func TestSSHConfigIsNotReadWithoutAlias(t *testing.T) {
	home := t.TempDir()
	// A directory named "config" makes any read attempt fail loudly.
	if err := os.MkdirAll(filepath.Join(home, ".ssh", "config"), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	endpoint, jumps, err := resolveSSH(SSH{Host: "db.internal", Port: 2222, User: "app", Home: home})
	if err != nil {
		t.Fatalf("resolveSSH: %v", err)
	}
	if endpoint.Host != "db.internal" || endpoint.Port != 2222 || endpoint.User != "app" {
		t.Errorf("endpoint = %+v", endpoint)
	}
	if len(jumps) != 0 {
		t.Errorf("jumps = %+v, want none", jumps)
	}
}

// TestSSHConfigUsesHomeDirectory resolves through the process HOME when no
// explicit home is given, and never touches the real ~/.ssh.
func TestSSHConfigUsesHomeDirectory(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config"), []byte("Host home-alias\n  HostName home.internal\n  Port 2201\n  User homeuser\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	t.Setenv("HOME", home)

	endpoint, _, err := resolveSSH(SSH{Alias: "home-alias"})
	if err != nil {
		t.Fatalf("resolveSSH: %v", err)
	}
	if endpoint.Host != "home.internal" || endpoint.Port != 2201 || endpoint.User != "homeuser" {
		t.Errorf("endpoint = %+v", endpoint)
	}
}

// TestSSHConfigAliasPortIsUsedWithoutExplicitPort is the regression for the
// stored default port: with no --ssh-port, an alias's Port must survive into
// the resolved endpoint instead of being shadowed by 22.
func TestSSHConfigAliasPortIsUsedWithoutExplicitPort(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	config := "Host jump\n  HostName 127.0.0.1\n  Port 2222\n  User deploy\n"
	if err := os.WriteFile(filepath.Join(dir, "config"), []byte(config), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	endpoint, _, err := resolveSSH(SSH{Alias: "jump", Home: home})
	if err != nil {
		t.Fatalf("resolveSSH: %v", err)
	}
	if endpoint.Port != 2222 {
		t.Fatalf("endpoint port = %d, want the alias port 2222 (not the default 22)", endpoint.Port)
	}
	if endpoint.Host != "127.0.0.1" || endpoint.User != "deploy" {
		t.Errorf("endpoint = %+v", endpoint)
	}
}

// TestSSHExplicitPortOverridesAliasPort keeps the override order: an explicit
// --ssh-port beats the alias even when the alias names a different port.
func TestSSHExplicitPortOverridesAliasPort(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	config := "Host jump\n  HostName 127.0.0.1\n  Port 22\n  User deploy\n"
	if err := os.WriteFile(filepath.Join(dir, "config"), []byte(config), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	endpoint, _, err := resolveSSH(SSH{Alias: "jump", Port: 2222, Home: home})
	if err != nil {
		t.Fatalf("resolveSSH: %v", err)
	}
	if endpoint.Port != 2222 {
		t.Fatalf("endpoint port = %d, want the explicit 2222", endpoint.Port)
	}
}

// TestSSHDefaults pins the default port and auth policy.
func TestSSHDefaults(t *testing.T) {
	endpoint, _, err := resolveSSH(SSH{Host: "db.internal", User: "app", Home: t.TempDir()})
	if err != nil {
		t.Fatalf("resolveSSH: %v", err)
	}
	if endpoint.Port != DefaultSSHPort {
		t.Errorf("port = %d, want %d", endpoint.Port, DefaultSSHPort)
	}
	if endpoint.hostKeyMode != "" {
		t.Errorf("host key mode = %q; the empty value is the strict default", endpoint.hostKeyMode)
	}
	if endpoint.auth != "" {
		t.Errorf("auth = %q; the empty value means key", endpoint.auth)
	}
}

// TestTunnelKeyAuthUsesPassphraseFile covers key auth with an encrypted
// identity file: the passphrase reaches the key, not the command line.
func TestTunnelKeyAuthUsesPassphraseFile(t *testing.T) {
	priv, signer := sshtest.GenerateKey(t)
	srv := sshtest.Start(t, sshtest.Options{AuthorizedKey: signer.PublicKey()})
	t.Cleanup(srv.Close)
	home := sshHomeWithKnownHosts(t, srv.KnownHostsLine())
	keyPath := filepath.Join(home, "id_test")
	if err := os.WriteFile(keyPath, sshtest.PrivateKeyPEM(t, priv, "key-passphrase"), 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}

	cfg := tunnelConfig(t, srv, home)
	cfg.Auth = SSHAuthKey
	cfg.IdentityFile = keyPath
	cfg.Secret = "key-passphrase"

	tunnel, err := dialTunnel(context.Background(), cfg, startEcho(t))
	if err != nil {
		t.Fatalf("dialTunnel key auth: %v", err)
	}
	tunnel.Close()

	cfg.Secret = ""
	_, err = dialTunnel(context.Background(), cfg, startEcho(t))
	assertStage(t, err, StageAuth)
}

// TestConnCloseClosesTunnel proves the listener does not outlive the Conn.
func TestConnCloseClosesTunnel(t *testing.T) {
	srv := sshtest.Start(t, sshtest.Options{Password: tunnelPassword})
	t.Cleanup(srv.Close)
	home := sshHomeWithKnownHosts(t, srv.KnownHostsLine())
	tunnel, err := dialTunnel(context.Background(), tunnelConfig(t, srv, home), startEcho(t))
	if err != nil {
		t.Fatalf("dialTunnel: %v", err)
	}
	addr := tunnel.Addr()
	db := sql.OpenDB(&probeConnector{addr: addr})
	conn := &Conn{db: db, tunnel: tunnel}
	if err := conn.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		c.Close()
		t.Fatalf("tunnel %s still accepts connections after Close", addr)
	}
}

// TestOpenBuildsTunnelAndSetsTLSName covers the library plumbing: Open sets
// DialAddr to the loopback listener and TLSName to the host the caller gave.
func TestOpenBuildsTunnelAndSetsTLSName(t *testing.T) {
	srv := sshtest.Start(t, sshtest.Options{Password: tunnelPassword})
	t.Cleanup(srv.Close)
	target := startEcho(t)
	home := sshHomeWithKnownHosts(t, srv.KnownHostsLine())
	host, port := splitAddr(t, target)

	probe.reset()
	spec := Spec{Driver: probeDriverName, Host: host, Port: port, SSH: ptrSSH(tunnelConfig(t, srv, home))}
	conn, err := Open(context.Background(), spec)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer conn.Close()

	got := probe.snapshot()
	if got.DialAddr == "" || got.DialAddr == net.JoinHostPort(host, strconv.Itoa(port)) {
		t.Errorf("DialAddr = %q, want the tunnel listener", got.DialAddr)
	}
	dialHost, _, err := net.SplitHostPort(got.DialAddr)
	if err != nil || dialHost != "127.0.0.1" {
		t.Errorf("DialAddr host = %q (%v), want 127.0.0.1", dialHost, err)
	}
	if got.TLSName != host {
		t.Errorf("TLSName = %q, want %q", got.TLSName, host)
	}
	if got.ServerName() != host {
		t.Errorf("ServerName = %q, want %q", got.ServerName(), host)
	}
	if reply := probe.snapshotReply(); reply != "ping" {
		t.Errorf("probe reply = %q, want the echo of ping through the tunnel", reply)
	}
}

func ptrSSH(s SSH) *SSH { return &s }

// probeDriverName is registered once and dials spec.DialAddr, which proves the
// tunnel wiring without a real database.
const probeDriverName = "ssh-tunnel-probe"

// probeState records what the fake driver saw.
type probeState struct {
	mu      sync.Mutex
	spec    Spec
	target  string
	reply   string
	connect int
}

var probe probeState

func (p *probeState) reset() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.spec = Spec{}
	p.reply = ""
	p.connect = 0
}

func (p *probeState) record(spec Spec) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.spec = spec
	p.connect++
}

func (p *probeState) snapshot() Spec {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.spec
}

func (p *probeState) snapshotReply() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.reply
}

func init() {
	Register(Driver{Type: probeDriverName, Open: func(ctx context.Context, spec Spec) (*sql.DB, error) {
		probe.record(spec)
		target := probe.target
		conn, err := net.Dial("tcp", spec.DialAddr)
		if err != nil {
			return nil, err
		}
		// Prove the socket really reaches the bastion-side target: the echo
		// server answers through the tunnel.
		if _, err := conn.Write([]byte("ping")); err != nil {
			conn.Close()
			return nil, fmt.Errorf("probe write to %s: %w", target, err)
		}
		reply := make([]byte, 4)
		if _, err := io.ReadFull(conn, reply); err != nil {
			conn.Close()
			return nil, fmt.Errorf("probe read via %s: %w", target, err)
		}
		probe.mu.Lock()
		probe.reply = string(reply)
		probe.mu.Unlock()
		return sql.OpenDB(&probeConnector{conn: conn}), nil
	}})
}

// probeConnector hands the already-dialed connection to database/sql once.
type probeConnector struct {
	addr string
	conn net.Conn
	used bool
}

func (c *probeConnector) Connect(context.Context) (driver.Conn, error) {
	if c.conn == nil {
		conn, err := net.Dial("tcp", c.addr)
		if err != nil {
			return nil, err
		}
		c.conn = conn
	}
	if c.used {
		return nil, errors.New("probe connection reused")
	}
	c.used = true
	return &probeConn{Conn: c.conn}, nil
}

func (c *probeConnector) Driver() driver.Driver { return probeDriver{} }

type probeDriver struct{}

func (probeDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("probe driver cannot open by name")
}

type probeConn struct{ net.Conn }

func (c *probeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("probe: not supported")
}
func (c *probeConn) Close() error              { return c.Conn.Close() }
func (c *probeConn) Begin() (driver.Tx, error) { return nil, errors.New("probe: not supported") }

// TestTunnelIntegration is gated: it needs a real bastion and a reachable
// target, so it never runs in the default suite.
//
//	MINK_TEST_SSH_TARGET=prod-bastion go test . -run TestTunnelIntegration
//	MINK_TEST_SSH_TARGET=deploy@bastion.internal:2222 go test . -run TestTunnelIntegration
//
// MINK_TEST_SSH_DB_TARGET (default 127.0.0.1:3306) names the endpoint as seen
// from the bastion.
func TestTunnelIntegration(t *testing.T) {
	target := strings.TrimSpace(os.Getenv("MINK_TEST_SSH_TARGET"))
	if target == "" {
		t.Skip("set MINK_TEST_SSH_TARGET=<alias | [user@]host[:port]> to run the real tunnel")
	}
	cfg := SSH{Auth: SSHAuthAgent}
	if user, host, ok := strings.Cut(target, "@"); ok {
		cfg.User, target = user, host
	}
	if strings.Contains(target, ":") {
		host, port := splitAddr(t, target)
		cfg.Host, cfg.Port = host, port
	} else {
		cfg.Alias = target
	}
	dbTarget := strings.TrimSpace(os.Getenv("MINK_TEST_SSH_DB_TARGET"))
	if dbTarget == "" {
		dbTarget = "127.0.0.1:3306"
	}
	tunnel, err := dialTunnel(context.Background(), cfg, dbTarget)
	if err != nil {
		t.Fatalf("dialTunnel: %v", err)
	}
	defer tunnel.Close()
	conn, err := net.DialTimeout("tcp", tunnel.Addr(), 5*time.Second)
	if err != nil {
		t.Fatalf("dial tunnel: %v", err)
	}
	conn.Close()
	t.Logf("tunnel %s -> %s works", tunnel.Addr(), dbTarget)
}

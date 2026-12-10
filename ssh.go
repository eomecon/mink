package mink

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kevinburke/ssh_config"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

// SSH auth methods accepted in SSH.Auth.
const (
	SSHAuthKey      = "key"
	SSHAuthAgent    = "agent"
	SSHAuthPassword = "password"
)

// SSH host key policies accepted in SSH.HostKeyCheck.
const (
	// SSHHostKeyKnownHosts verifies the bastion key against known_hosts. It is
	// the default and the only safe choice on an untrusted network.
	SSHHostKeyKnownHosts = "known_hosts"
	// SSHHostKeyNone accepts any host key. It must be requested explicitly and
	// the CLI prints a warning on stderr.
	SSHHostKeyNone = "none"
)

// DefaultSSHPort is the port used when neither the record nor ssh config names
// one.
const DefaultSSHPort = 22

// Tunnel stages reported in SSHTunnelError.Stage.
const (
	StageConfig    = "config"    // ssh config file, identity file or option problem
	StageResolve   = "resolve"   // a host, user or port could not be determined
	StageDial      = "dial"      // TCP connect to a bastion failed
	StageHandshake = "handshake" // SSH protocol negotiation failed
	StageAuth      = "auth"      // no usable method, or the server rejected it
	StageHostKey   = "hostkey"   // the bastion key did not verify
	StageForward   = "forward"   // the target could not be reached through the tunnel
)

// sshDialTimeout bounds one TCP connect to a bastion. The tunnel is built
// inside a single CLI call, so a hung connect must not hang the command.
const sshDialTimeout = 15 * time.Second

// SSH describes a jump-host tunnel for one Open call.
//
// Alias names a Host block in ~/.ssh/config; when set, HostName, Port, User,
// IdentityFile and ProxyJump are read from it and the explicit fields override
// them one by one. Without an alias the ssh config file is never read.
//
// A zero port and empty strings mean "not specified": the alias and then the
// resolver supply the default. A caller that fills in storage from this struct
// must keep them zero so the alias's values are not shadowed.
//
// PassphraseEnv names the environment variable holding the key passphrase or
// the password. The CLI resolves it into Secret; a record never stores the
// value.
type SSH struct {
	Alias         string
	Host          string
	Port          int
	User          string
	IdentityFile  string
	PassphraseEnv string
	Auth          string
	HostKeyCheck  string
	ProxyJump     string

	// Secret is the resolved key passphrase or password. It is runtime only:
	// the data source record keeps the environment variable name instead.
	Secret string
	// Home is the directory holding .ssh/config and .ssh/known_hosts. Empty
	// means the OS home directory.
	Home string
	// KnownHosts overrides the known_hosts path. Empty means
	// Home/.ssh/known_hosts.
	KnownHosts string
	// AgentSocket overrides SSH_AUTH_SOCK. Empty means the environment.
	AgentSocket string
}

// Configured reports whether any tunnel option is set, so a record without an
// SSH block costs nothing.
func (s SSH) Configured() bool {
	return strings.TrimSpace(s.Alias) != "" ||
		strings.TrimSpace(s.Host) != "" ||
		s.Port != 0 ||
		strings.TrimSpace(s.User) != "" ||
		strings.TrimSpace(s.IdentityFile) != "" ||
		strings.TrimSpace(s.PassphraseEnv) != "" ||
		strings.TrimSpace(s.Auth) != "" ||
		strings.TrimSpace(s.HostKeyCheck) != "" ||
		strings.TrimSpace(s.ProxyJump) != ""
}

// SSHTunnelError reports a tunnel that could not be built. Stage is one of the
// Stage* constants; the wrapped error is the underlying cause.
type SSHTunnelError struct {
	Stage string
	Err   error
}

// Error implements error, naming the stage before the cause.
func (e *SSHTunnelError) Error() string {
	return fmt.Sprintf("ssh tunnel %s: %v", e.Stage, e.Err)
}

// Unwrap exposes the underlying cause.
func (e *SSHTunnelError) Unwrap() error { return e.Err }

func tunnelError(stage string, err error) error {
	return &SSHTunnelError{Stage: stage, Err: err}
}

// hostKeyError marks a callback rejection so it is reported as a host key
// failure rather than a generic handshake failure.
type hostKeyError struct{ err error }

func (e *hostKeyError) Error() string { return e.err.Error() }
func (e *hostKeyError) Unwrap() error { return e.err }

// sshEndpoint is one resolved hop: the final target or a jump host.
type sshEndpoint struct {
	Host        string
	Port        int
	User        string
	Identities  []string
	Alias       string
	secret      string
	auth        string
	hostKeyMode string
	home        string
	agentSocket string
}

func (e sshEndpoint) addr() string {
	return net.JoinHostPort(e.Host, strconv.Itoa(e.Port))
}

// Tunnel is one loopback listener forwarding to the data source through a
// chain of SSH connections. It lives exactly as long as the Conn that owns it.
type Tunnel struct {
	listener net.Listener
	client   *ssh.Client
	// clients holds every hop from the first bastion to the last, so Close can
	// shut them down in reverse order.
	clients []*ssh.Client
	target  string

	once sync.Once
}

// Addr is the loopback address a driver dials.
func (t *Tunnel) Addr() string { return t.listener.Addr().String() }

// Close stops the listener and every SSH connection. It is safe to call more
// than once.
func (t *Tunnel) Close() error {
	var err error
	t.once.Do(func() {
		if cerr := t.listener.Close(); cerr != nil && !errors.Is(cerr, net.ErrClosed) {
			err = cerr
		}
		for i := len(t.clients) - 1; i >= 0; i-- {
			t.clients[i].Close()
		}
	})
	return err
}

// serve accepts local connections and opens one forwarded channel per
// connection. A driver that cannot reach the target sees a closed socket; the
// setup probe is what reports a forward failure as a tunnel error.
func (t *Tunnel) serve() {
	for {
		local, err := t.listener.Accept()
		if err != nil {
			return
		}
		go func() {
			remote, err := t.client.Dial("tcp", t.target)
			if err != nil {
				local.Close()
				return
			}
			copyBoth(local, remote)
		}()
	}
}

// copyBoth shuttles bytes until either side is done, then closes both.
func copyBoth(local, remote net.Conn) {
	done := make(chan struct{}, 2)
	go func() {
		io.Copy(remote, local)
		done <- struct{}{}
	}()
	go func() {
		io.Copy(local, remote)
		done <- struct{}{}
	}()
	<-done
	local.Close()
	remote.Close()
}

// dialTunnel resolves the SSH chain, connects every hop, starts a loopback
// listener and verifies that the target is reachable through it.
func dialTunnel(ctx context.Context, s SSH, target string) (*Tunnel, error) {
	endpoint, jumps, err := resolveSSH(s)
	if err != nil {
		return nil, err
	}
	hostKey, err := hostKeyCallback(s, endpoint)
	if err != nil {
		return nil, err
	}

	hops := append(append([]sshEndpoint{}, jumps...), endpoint)
	clients := make([]*ssh.Client, 0, len(hops))
	closeAll := func() {
		for i := len(clients) - 1; i >= 0; i-- {
			clients[i].Close()
		}
	}
	var previous *ssh.Client
	for _, hop := range hops {
		network := "tcp"
		var conn net.Conn
		if previous == nil {
			conn, err = (&net.Dialer{Timeout: sshDialTimeout}).DialContext(ctx, network, hop.addr())
		} else {
			conn, err = previous.Dial(network, hop.addr())
		}
		if err != nil {
			closeAll()
			return nil, tunnelError(StageDial, fmt.Errorf("%s: %w", hop.addr(), err))
		}
		auth, authErr := authMethods(hop)
		if authErr != nil {
			conn.Close()
			closeAll()
			return nil, authErr
		}
		cfg := &ssh.ClientConfig{
			User:            hop.User,
			Auth:            auth,
			HostKeyCallback: hostKey,
			Timeout:         sshDialTimeout,
		}
		clientConn, chans, reqs, handshakeErr := ssh.NewClientConn(conn, hop.addr(), cfg)
		if handshakeErr != nil {
			conn.Close()
			closeAll()
			return nil, tunnelError(classifyHandshake(handshakeErr), handshakeErr)
		}
		previous = ssh.NewClient(clientConn, chans, reqs)
		clients = append(clients, previous)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		closeAll()
		return nil, tunnelError(StageForward, err)
	}
	// Probe once so an unreachable target is reported here, with its stage,
	// instead of surfacing later as an opaque connect failure in a driver.
	probe, err := previous.Dial("tcp", target)
	if err != nil {
		listener.Close()
		closeAll()
		return nil, tunnelError(StageForward, fmt.Errorf("%s: %w", target, err))
	}
	probe.Close()

	t := &Tunnel{
		listener: listener,
		client:   previous,
		clients:  clients,
		target:   target,
	}
	go t.serve()
	return t, nil
}

// classifyHandshake maps a client handshake failure onto a stage. x/crypto/ssh
// does not type its auth errors, so the check is textual, but both messages it
// can produce for a rejected login are stable.
func classifyHandshake(err error) string {
	var hke *hostKeyError
	if errors.As(err, &hke) {
		return StageHostKey
	}
	message := err.Error()
	if strings.Contains(message, "unable to authenticate") || strings.Contains(message, "no supported methods remain") {
		return StageAuth
	}
	return StageHandshake
}

// resolveSSH turns the record and, when an alias is set, the user's ssh config
// into concrete endpoints. The alias is the base; explicit fields override one
// by one. Only an unspecified value (zero port, empty string) falls back to the
// config, so a stored default can never shadow the alias.
func resolveSSH(s SSH) (sshEndpoint, []sshEndpoint, error) {
	home, err := sshHome(s)
	if err != nil {
		return sshEndpoint{}, nil, err
	}
	var cfg *ssh_config.Config
	alias := strings.TrimSpace(s.Alias)
	if alias != "" {
		path := filepath.Join(home, ".ssh", "config")
		f, err := os.Open(path)
		if err != nil {
			return sshEndpoint{}, nil, tunnelError(StageConfig, fmt.Errorf("alias %q: %w", alias, err))
		}
		cfg, err = ssh_config.Decode(f)
		f.Close()
		if err != nil {
			return sshEndpoint{}, nil, tunnelError(StageConfig, fmt.Errorf("%s: %w", path, err))
		}
	}

	base := s
	if cfg != nil {
		if base.Host == "" {
			base.Host = configValue(cfg, alias, "HostName")
		}
		if base.Port == 0 {
			base.Port = configPort(cfg, alias)
		}
		if base.User == "" {
			base.User = configValue(cfg, alias, "User")
		}
		if base.IdentityFile == "" {
			base.IdentityFile = configValue(cfg, alias, "IdentityFile")
		}
		if base.ProxyJump == "" {
			base.ProxyJump = configValue(cfg, alias, "ProxyJump")
		}
	}
	if base.Host == "" {
		// ssh treats an alias with no HostName as the host name itself.
		base.Host = alias
	}
	endpoint, err := finishEndpoint(base, home)
	if err != nil {
		return sshEndpoint{}, nil, err
	}
	if alias != "" {
		endpoint.Alias = alias
	}

	jumps, err := resolveJumps(base, cfg, home)
	if err != nil {
		return sshEndpoint{}, nil, err
	}
	return endpoint, jumps, nil
}

// finishEndpoint fills the defaults every hop shares.
func finishEndpoint(s SSH, home string) (sshEndpoint, error) {
	host := strings.TrimSpace(s.Host)
	if host == "" {
		return sshEndpoint{}, tunnelError(StageResolve, errors.New("no host: set --ssh-host or --ssh <alias>"))
	}
	port := s.Port
	if port == 0 {
		port = DefaultSSHPort
	}
	if port < 1 || port > 65535 {
		return sshEndpoint{}, tunnelError(StageResolve, fmt.Errorf("ssh port %d is out of range 1-65535", port))
	}
	user := strings.TrimSpace(s.User)
	if user == "" {
		user = osUserName()
	}
	if user == "" {
		return sshEndpoint{}, tunnelError(StageResolve, errors.New("no ssh user: set --ssh-user"))
	}
	s.Auth = strings.ToLower(strings.TrimSpace(s.Auth))
	switch s.Auth {
	case "", SSHAuthKey, SSHAuthAgent, SSHAuthPassword:
	default:
		return sshEndpoint{}, tunnelError(StageConfig, fmt.Errorf("auth %q is not supported (use %s)", s.Auth, strings.Join([]string{SSHAuthKey, SSHAuthAgent, SSHAuthPassword}, ", ")))
	}
	s.HostKeyCheck = strings.ToLower(strings.TrimSpace(s.HostKeyCheck))
	switch s.HostKeyCheck {
	case "", SSHHostKeyKnownHosts, SSHHostKeyNone:
	default:
		return sshEndpoint{}, tunnelError(StageConfig, fmt.Errorf("host key check %q is not supported (use %s)", s.HostKeyCheck, strings.Join([]string{SSHHostKeyKnownHosts, SSHHostKeyNone}, ", ")))
	}
	identities := make([]string, 0, 1)
	if file := strings.TrimSpace(s.IdentityFile); file != "" {
		identities = append(identities, expandHome(file, home))
	}
	return sshEndpoint{
		Host:        host,
		Port:        port,
		User:        user,
		Identities:  identities,
		secret:      s.Secret,
		auth:        s.Auth,
		hostKeyMode: s.HostKeyCheck,
		home:        home,
		agentSocket: s.AgentSocket,
	}, nil
}

// resolveJumps resolves a ProxyJump list. Each entry is [user@]host[:port];
// an entry that names an alias takes that Host block's host name, port, user
// and identity file. A jump host's own ProxyJump is not followed: mink
// supports one chain, not nested config.
func resolveJumps(s SSH, cfg *ssh_config.Config, home string) ([]sshEndpoint, error) {
	raw := strings.TrimSpace(s.ProxyJump)
	if raw == "" {
		return nil, nil
	}
	if strings.EqualFold(raw, "none") {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	out := make([]sshEndpoint, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		user, host, port, err := parseJump(part)
		if err != nil {
			return nil, tunnelError(StageConfig, err)
		}
		hop := SSH{Host: host, Port: port, User: user, Secret: s.Secret, Auth: s.Auth, HostKeyCheck: s.HostKeyCheck, Home: home, AgentSocket: s.AgentSocket}
		if cfg != nil {
			// A jump entry may name an ssh alias; its HostName wins the same
			// way it does for the final hop.
			if hostname := configValue(cfg, host, "HostName"); hostname != "" {
				hop.Host = hostname
			}
			if hop.Port == 0 {
				hop.Port = configPort(cfg, host)
			}
			if hop.User == "" {
				hop.User = configValue(cfg, host, "User")
			}
			if hop.IdentityFile == "" {
				hop.IdentityFile = configValue(cfg, host, "IdentityFile")
			}
		}
		if hop.Host == "" {
			hop.Host = host
		}
		endpoint, err := finishEndpoint(hop, home)
		if err != nil {
			return nil, tunnelError(StageConfig, fmt.Errorf("proxy jump %q: %w", part, err))
		}
		out = append(out, endpoint)
	}
	return out, nil
}

// parseJump splits [user@]host[:port], accepting bracketed IPv6 hosts.
func parseJump(raw string) (user, host string, port int, err error) {
	rest := raw
	if at := strings.LastIndex(rest, "@"); at >= 0 {
		user = rest[:at]
		rest = rest[at+1:]
	}
	if strings.HasPrefix(rest, "[") {
		end := strings.Index(rest, "]")
		if end < 0 {
			return "", "", 0, fmt.Errorf("proxy jump %q: unclosed [", raw)
		}
		host = rest[1:end]
		rest = rest[end+1:]
		if strings.HasPrefix(rest, ":") {
			port, err = strconv.Atoi(rest[1:])
			if err != nil {
				return "", "", 0, fmt.Errorf("proxy jump %q: %w", raw, err)
			}
		} else if rest != "" {
			return "", "", 0, fmt.Errorf("proxy jump %q: unexpected %q after host", raw, rest)
		}
		return user, host, port, nil
	}
	if colon := strings.LastIndex(rest, ":"); colon >= 0 && strings.Count(rest, ":") == 1 {
		host = rest[:colon]
		port, err = strconv.Atoi(rest[colon+1:])
		if err != nil {
			return "", "", 0, fmt.Errorf("proxy jump %q: %w", raw, err)
		}
		return user, host, port, nil
	}
	return user, rest, 0, nil
}

// configValue reads one ssh config key, treating a parse problem as absent
// rather than trusting a half-parsed alias. The parser panics on Match
// directives; a value it cannot resolve must not take the CLI down.
func configValue(cfg *ssh_config.Config, alias, key string) (value string) {
	defer func() {
		if recover() != nil {
			value = ""
		}
	}()
	v, err := cfg.Get(alias, key)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(v)
}

// configPort reads the ssh config Port, which is text in the file.
func configPort(cfg *ssh_config.Config, alias string) int {
	value := configValue(cfg, alias, "Port")
	if value == "" {
		return 0
	}
	port, err := strconv.Atoi(value)
	if err != nil {
		return 0
	}
	return port
}

// hostKeyCallback builds the verifier every hop shares. known_hosts is the
// default; "none" is accepted only when explicitly configured.
func hostKeyCallback(s SSH, endpoint sshEndpoint) (ssh.HostKeyCallback, error) {
	mode := endpoint.hostKeyMode
	switch mode {
	case "", SSHHostKeyKnownHosts:
		path, err := knownHostsPath(s)
		if err != nil {
			return nil, err
		}
		callback, err := knownhosts.New(path)
		if err != nil {
			return nil, tunnelError(StageConfig, fmt.Errorf("known_hosts %s: %w", path, err))
		}
		return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
			if err := callback(hostname, remote, key); err != nil {
				return &hostKeyError{err: err}
			}
			return nil
		}, nil
	case SSHHostKeyNone:
		return ssh.InsecureIgnoreHostKey(), nil
	default:
		return nil, tunnelError(StageConfig, fmt.Errorf("host key check %q is not supported", mode))
	}
}

// knownHostsPath resolves the known_hosts file. A missing file is a config
// error: silently trusting nothing would fail every host anyway.
func knownHostsPath(s SSH) (string, error) {
	if path := strings.TrimSpace(s.KnownHosts); path != "" {
		return expandHome(path, ""), nil
	}
	home, err := sshHome(s)
	if err != nil {
		return "", err
	}
	path := filepath.Join(home, ".ssh", "known_hosts")
	if _, err := os.Stat(path); err != nil {
		return "", tunnelError(StageConfig, fmt.Errorf("%s: %w (create it, or pass --ssh-host-key none to skip verification)", path, err))
	}
	return path, nil
}

// authMethods builds the auth methods for one hop from its auth mode.
func authMethods(hop sshEndpoint) ([]ssh.AuthMethod, error) {
	switch hop.auth {
	case "", SSHAuthKey:
		methods, err := keyAuth(hop)
		if err != nil {
			return nil, err
		}
		return methods, nil
	case SSHAuthAgent:
		methods, err := agentAuth(hop)
		if err != nil {
			return nil, err
		}
		return methods, nil
	case SSHAuthPassword:
		if hop.secret == "" {
			return nil, tunnelError(StageAuth, errors.New("auth=password needs a password: set --ssh-passphrase-env to the variable that holds it"))
		}
		return []ssh.AuthMethod{ssh.Password(hop.secret)}, nil
	default:
		return nil, tunnelError(StageConfig, fmt.Errorf("auth %q is not supported", hop.auth))
	}
}

// keyAuth loads configured identity files, or the usual defaults when none is
// configured. An encrypted key needs the passphrase from PassphraseEnv.
func keyAuth(hop sshEndpoint) ([]ssh.AuthMethod, error) {
	files := hop.Identities
	explicit := len(files) > 0
	if !explicit {
		for _, name := range []string{"id_ed25519", "id_ecdsa", "id_rsa"} {
			if hop.home == "" {
				continue
			}
			path := filepath.Join(hop.home, ".ssh", name)
			if _, err := os.Stat(path); err == nil {
				files = append(files, path)
			}
		}
	}
	signers := make([]ssh.Signer, 0, len(files))
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			if explicit {
				return nil, tunnelError(StageAuth, fmt.Errorf("identity file %s: %w", file, err))
			}
			continue
		}
		signer, err := ssh.ParsePrivateKey(raw)
		if err != nil {
			var missing *ssh.PassphraseMissingError
			if errors.As(err, &missing) {
				if hop.secret == "" {
					return nil, tunnelError(StageAuth, fmt.Errorf("identity file %s is encrypted: set --ssh-passphrase-env to the variable that holds the passphrase", file))
				}
				signer, err = ssh.ParsePrivateKeyWithPassphrase(raw, []byte(hop.secret))
			}
			if err != nil {
				return nil, tunnelError(StageAuth, fmt.Errorf("identity file %s: %w", file, err))
			}
		}
		signers = append(signers, signer)
	}
	if len(signers) == 0 {
		return nil, tunnelError(StageAuth, errors.New("no ssh identity: set --ssh-identity, --ssh <alias> with IdentityFile, or --ssh-auth agent"))
	}
	return []ssh.AuthMethod{ssh.PublicKeys(signers...)}, nil
}

// agentAuth uses the running ssh-agent.
func agentAuth(hop sshEndpoint) ([]ssh.AuthMethod, error) {
	socket := strings.TrimSpace(hop.agentSocket)
	if socket == "" {
		socket = strings.TrimSpace(os.Getenv("SSH_AUTH_SOCK"))
	}
	if socket == "" {
		return nil, tunnelError(StageAuth, errors.New("auth=agent needs a running ssh-agent: SSH_AUTH_SOCK is not set"))
	}
	conn, err := net.DialTimeout("unix", socket, sshDialTimeout)
	if err != nil {
		return nil, tunnelError(StageAuth, fmt.Errorf("ssh-agent %s: %w", socket, err))
	}
	signers, err := agent.NewClient(conn).Signers()
	if err != nil {
		conn.Close()
		return nil, tunnelError(StageAuth, fmt.Errorf("ssh-agent %s: %w", socket, err))
	}
	if len(signers) == 0 {
		conn.Close()
		return nil, tunnelError(StageAuth, errors.New("ssh-agent holds no keys"))
	}
	return []ssh.AuthMethod{ssh.PublicKeys(signers...)}, nil
}

// sshHome resolves the directory that holds .ssh.
func sshHome(s SSH) (string, error) {
	if home := strings.TrimSpace(s.Home); home != "" {
		return home, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", tunnelError(StageConfig, fmt.Errorf("locate home directory: %w", err))
	}
	return home, nil
}

// osUserName is the login name ssh would use when the alias names none.
func osUserName() string {
	if u, err := user.Current(); err == nil && strings.TrimSpace(u.Username) != "" {
		return strings.TrimSpace(u.Username)
	}
	return strings.TrimSpace(os.Getenv("USER"))
}

// expandHome expands a leading ~ or ~/ in a path.
func expandHome(path, home string) string {
	path = strings.TrimSpace(path)
	if !strings.HasPrefix(path, "~") {
		return path
	}
	if home == "" {
		resolved, err := os.UserHomeDir()
		if err != nil {
			return path
		}
		home = resolved
	}
	switch {
	case path == "~":
		return home
	case strings.HasPrefix(path, "~/"):
		return filepath.Join(home, path[2:])
	default:
		// ~user is rare in a mink record; leave it untouched.
		return path
	}
}

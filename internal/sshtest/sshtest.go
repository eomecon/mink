// Package sshtest runs a minimal in-process SSH server for tunnel tests.
//
// The server accepts password and public-key logins and forwards
// direct-tcpip channels to the requested address, which is all mink's tunnel
// needs. Tests use it instead of Docker or a real bastion.
package sshtest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Fatalf is the subset of testing.TB this package needs.
type Fatalf interface {
	Helper()
	Fatalf(format string, args ...any)
}

// Options tunes the test server.
type Options struct {
	// Password is accepted when non-empty.
	Password string
	// AuthorizedKey is accepted when non-nil.
	AuthorizedKey ssh.PublicKey
	// HostKey is the server key. Nil means a fresh ed25519 key.
	HostKey ssh.Signer
	// RefuseForward rejects every direct-tcpip channel, to exercise a failed
	// forward.
	RefuseForward bool
}

// Server is a running in-process SSH server.
type Server struct {
	Addr    string
	HostKey ssh.Signer

	listener net.Listener
	once     sync.Once
}

// Start listens on a loopback port and serves SSH in the background.
func Start(t Fatalf, opts Options) *Server {
	t.Helper()
	hostKey := opts.HostKey
	if hostKey == nil {
		_, hostKey = GenerateKey(t)
	}
	cfg := &ssh.ServerConfig{}
	if opts.Password == "" && opts.AuthorizedKey == nil {
		cfg.NoClientAuth = true
	}
	if opts.Password != "" {
		cfg.PasswordCallback = func(_ ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if string(password) == opts.Password {
				return nil, nil
			}
			return nil, fmt.Errorf("password rejected")
		}
	}
	if opts.AuthorizedKey != nil {
		cfg.PublicKeyCallback = func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if bytes.Equal(key.Marshal(), opts.AuthorizedKey.Marshal()) {
				return nil, nil
			}
			return nil, fmt.Errorf("public key rejected")
		}
	}
	cfg.AddHostKey(hostKey)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("sshtest: listen: %v", err)
	}
	s := &Server{Addr: listener.Addr().String(), HostKey: hostKey, listener: listener}
	go s.serve(cfg, opts.RefuseForward)
	return s
}

// Close stops the listener. Established connections are closed when their
// client goes away.
func (s *Server) Close() {
	s.once.Do(func() { s.listener.Close() })
}

// KnownHostsLine renders the server key as a known_hosts entry for Addr.
func (s *Server) KnownHostsLine() string {
	return knownhosts.Line([]string{s.Addr}, s.HostKey.PublicKey()) + "\n"
}

// GenerateKey returns a fresh ed25519 private key and its SSH signer, usable as
// a host key or a client identity.
func GenerateKey(t Fatalf) (ed25519.PrivateKey, ssh.Signer) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("sshtest: generate key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("sshtest: signer: %v", err)
	}
	return priv, signer
}

// PrivateKeyPEM renders a private key as an OpenSSH private key file,
// optionally protected by a passphrase.
func PrivateKeyPEM(t Fatalf, key ed25519.PrivateKey, passphrase string) []byte {
	t.Helper()
	var block *pem.Block
	var err error
	if passphrase == "" {
		block, err = ssh.MarshalPrivateKey(key, "mink-test")
	} else {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(key, "mink-test", []byte(passphrase))
	}
	if err != nil {
		t.Fatalf("sshtest: marshal key: %v", err)
	}
	return pem.EncodeToMemory(block)
}

// serve accepts connections until the listener closes.
func (s *Server) serve(cfg *ssh.ServerConfig, refuseForward bool) {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go handle(conn, cfg, refuseForward)
	}
}

// handle runs one SSH connection and its channels.
func handle(conn net.Conn, cfg *ssh.ServerConfig, refuseForward bool) {
	serverConn, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		conn.Close()
		return
	}
	defer serverConn.Close()
	go ssh.DiscardRequests(reqs)
	for newChannel := range chans {
		if newChannel.ChannelType() != "direct-tcpip" {
			newChannel.Reject(ssh.UnknownChannelType, "only direct-tcpip is supported")
			continue
		}
		if refuseForward {
			newChannel.Reject(ssh.Prohibited, "forwarding is disabled")
			continue
		}
		var target struct {
			Host       string
			Port       uint32
			OriginHost string
			OriginPort uint32
		}
		if err := ssh.Unmarshal(newChannel.ExtraData(), &target); err != nil {
			newChannel.Reject(ssh.ConnectionFailed, "bad direct-tcpip payload")
			continue
		}
		remote, err := net.Dial("tcp", net.JoinHostPort(target.Host, strconv.Itoa(int(target.Port))))
		if err != nil {
			newChannel.Reject(ssh.ConnectionFailed, err.Error())
			continue
		}
		channel, requests, err := newChannel.Accept()
		if err != nil {
			remote.Close()
			continue
		}
		go ssh.DiscardRequests(requests)
		go pipe(channel, remote)
	}
}

// pipe copies in both directions and closes both sides when either ends.
func pipe(channel ssh.Channel, remote net.Conn) {
	done := make(chan struct{}, 2)
	go func() {
		io.Copy(channel, remote)
		done <- struct{}{}
	}()
	go func() {
		io.Copy(remote, channel)
		done <- struct{}{}
	}()
	<-done
	channel.Close()
	remote.Close()
}

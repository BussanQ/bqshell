package transport

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// Each fixture accepts one TCP connection, generates fresh host keys, and
// serves only an echo shell. It never invokes sshd, a shell or an OS agent.
type sshFixture struct {
	cfg    Config
	cb     Callbacks
	events chan *ssh.Request
	agent  chan int
	probes chan struct{}
}

func waitFor[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for fixture")
		var zero T
		return zero
	}
}

func keyPair(t *testing.T) (ed25519.PrivateKey, ssh.Signer) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return private, signer
}

func startSSH(t *testing.T, config *ssh.ServerConfig) *sshFixture {
	t.Helper()
	_, signer := keyPair(t)
	l := listenFixture(t)
	cfg := Config{Protocol: "ssh", Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, User: "tester", Password: "fixture"}
	if config == nil {
		config = &ssh.ServerConfig{
			PasswordCallback: func(user ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
				if user.User() == cfg.User && string(password) == cfg.Password {
					return nil, nil
				}
				return nil, errors.New("fixture login refused")
			},
		}
	}
	config.AddHostKey(signer)
	f := &sshFixture{
		cfg: cfg, cb: Callbacks{HostKey: ssh.FixedHostKey(signer.PublicKey())},
		events: make(chan *ssh.Request, 16), agent: make(chan int, 1),
		probes: make(chan struct{}, 8),
	}
	ctx := t.Context()
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		stop := context.AfterFunc(ctx, func() { conn.Close() })
		defer stop()
		server, channels, requests, err := ssh.NewServerConn(conn, config)
		if err != nil {
			return
		}
		defer server.Close()
		go f.serveRequests(server, requests)
		for ch := range channels {
			switch ch.ChannelType() {
			case "session":
				go f.echo(server, ch)
			case "direct-tcpip":
				go serveDirect(ch)
			default:
				ch.Reject(ssh.UnknownChannelType, "")
			}
		}
	}()
	return f
}

func (f *sshFixture) echo(server *ssh.ServerConn, incoming ssh.NewChannel) {
	ch, requests, err := incoming.Accept()
	if err != nil {
		return
	}
	defer ch.Close()
	for req := range requests {
		f.events <- req
		req.Reply(true, nil)
		switch req.Type {
		case "shell":
			go io.Copy(ch, ch)
		case "auth-agent-req@openssh.com":
			a, reqs, err := server.OpenChannel("auth-agent@openssh.com", nil)
			if err == nil {
				go ssh.DiscardRequests(reqs)
				keys, _ := agent.NewClient(a).List()
				f.agent <- len(keys)
				a.Close()
			}
		}
	}
}

func TestSSHShell(t *testing.T) {
	f := startSSH(t, nil)
	f.cfg.Cols, f.cfg.Rows = 90, 28
	f.cfg.Erase = 8
	s := fixtureDial(t, f.cfg, f.cb)
	if s.SSH() == nil {
		t.Fatal("missing shared client")
	}
	pty := waitFor(t, f.events)
	var meta struct {
		Term                         string
		Columns, Rows, Width, Height uint32
		Modes                        string
	}
	if pty.Type != "pty-req" || ssh.Unmarshal(pty.Payload, &meta) != nil ||
		meta.Term != "xterm-256color" || meta.Columns != 90 || meta.Rows != 28 {
		t.Fatalf("invalid PTY request %v", meta)
	}
	if meta.Modes != string([]byte{ssh.VERASE, 0, 0, 0, 8, 0}) {
		t.Fatalf("unexpected PTY modes %x", meta.Modes)
	}
	if waitFor(t, f.events).Type != "shell" {
		t.Fatal("missing shell request")
	}
	if err := s.Resize(154, 37); err != nil {
		t.Fatal(err)
	}
	window := waitFor(t, f.events)
	var size struct{ Columns, Rows, Width, Height uint32 }
	if window.Type != "window-change" || ssh.Unmarshal(window.Payload, &size) != nil ||
		size.Columns != 154 || size.Rows != 37 {
		t.Fatalf("invalid resize %v", size)
	}
	buf := []byte("\x1b[200~中文\rx\xff\x00\x1b[201~")
	if _, err := s.Write(buf); err != nil {
		t.Fatal(err)
	}
	readExact(t, s, buf)
	if duration, err := s.Ping(t.Context()); err != nil || duration <= 0 {
		t.Fatal(duration, err)
	}
}

func TestSSHTrustRequired(t *testing.T) {
	f := startSSH(t, nil)
	_, unknown := keyPair(t)
	f.cb.HostKey = ssh.FixedHostKey(unknown.PublicKey())
	if _, err := Dial(t.Context(), f.cfg, f.cb); err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("wrong host key accepted or unexpected error %v", err)
	}
}

func TestSSHKeepAliveAndLargePaste(t *testing.T) {
	f := startSSH(t, nil)
	f.cfg.KeepAlive = 1
	s := fixtureDial(t, f.cfg, f.cb)
	data := bytes.Repeat([]byte("多字节\r\n\x00\xff"), 1<<16)
	done := make(chan error, 1)
	go func() {
		n, err := s.Write(data)
		if err == nil && n != len(data) {
			err = io.ErrShortWrite
		}
		done <- err
	}()
	readExact(t, s, data)
	if err := waitFor(t, done); err != nil {
		t.Fatal(err)
	}
	waitFor(t, f.probes)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Ping(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	fwd, err := s.StartForward(Forward{Type: "dynamic", Listen: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.DialTimeout("tcp", fwd.Listen, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	c.Write([]byte{5, 1, 0})
	readExact(t, c, []byte{5, 0})
	s.Close()
	if _, err := c.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) || len(s.Forwards()) != 0 {
		t.Fatalf("forward was not closed with session: %v", err)
	}
}

func TestSSHCancelDuringTrustPrompt(t *testing.T) {
	f := startSSH(t, nil)
	prompt := make(chan struct{})
	resume := make(chan struct{})
	defer close(resume)
	f.cb.HostKey = func(string, net.Addr, ssh.PublicKey) error {
		close(prompt)
		<-resume
		return nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := Dial(ctx, f.cfg, f.cb)
		done <- err
	}()
	waitFor(t, prompt)
	cancel()
	if err := waitFor(t, done); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestSSHAuthAndFileOnly(t *testing.T) {
	t.Run("password-prompt", func(t *testing.T) {
		f := startSSH(t, nil)
		f.cfg.Password, f.cfg.Protocol = "", "sftp"
		f.cb.Challenge = func(user, instruction string, prompts []string, echo []bool) ([]string, error) {
			if len(prompts) != 1 || echo[0] || user != "tester" {
				return nil, errors.New("invalid password prompt")
			}
			return []string{"fixture"}, nil
		}
		s := fixtureDial(t, f.cfg, f.cb)
		if s.SSH() == nil || len(f.events) > 0 {
			t.Fatal("file-only session must avoid shell requests")
		}
		if _, err := s.Write([]byte("x")); err == nil {
			t.Fatal("file-only session accepted input")
		}
		done := make(chan error, 1)
		go func() { _, err := s.Read(make([]byte, 8)); done <- err }()
		s.Close()
		if err := waitFor(t, done); err == nil {
			t.Fatal("missing disconnect signal")
		}
	})
	t.Run("interactive", func(t *testing.T) {
		f := startSSH(t, &ssh.ServerConfig{
			KeyboardInteractiveCallback: func(_ ssh.ConnMetadata, ask ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
				a, err := ask("tester", "fixture", []string{"first", "second"}, []bool{true, false})
				if err == nil && len(a) == 2 && a[0] == "ok" && a[1] == "next" {
					return nil, nil
				}
				return nil, errors.New("invalid challenge response")
			},
		})
		f.cfg.Auth = "interactive"
		f.cb.Challenge = func(user, instruction string, prompts []string, echo []bool) ([]string, error) {
			if len(prompts) != 2 || prompts[1] != "second" || !echo[0] || echo[1] {
				return nil, errors.New("invalid challenge")
			}
			return []string{"ok", "next"}, nil
		}
		fixtureDial(t, f.cfg, f.cb)
	})
	for _, mode := range []string{"key", "encrypted", "agent"} {
		t.Run(mode, func(t *testing.T) {
			private, signer := keyPair(t)
			f := startSSH(t, &ssh.ServerConfig{
				PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
					if !bytes.Equal(key.Marshal(), signer.PublicKey().Marshal()) {
						return nil, errors.New("unexpected public key")
					}
					return nil, nil
				},
			})
			f.cfg.Auth = "key"
			switch mode {
			case "agent":
				startAgent(t, private)
				f.cfg.Auth, f.cfg.AgentForward = "agent", true
			case "key", "encrypted":
				var block *pem.Block
				var err error
				if mode == "encrypted" {
					f.cfg.Passphrase = "fixture-only"
					block, err = ssh.MarshalPrivateKeyWithPassphrase(private, "", []byte(f.cfg.Passphrase))
				} else {
					block, err = ssh.MarshalPrivateKey(private, "")
				}
				if err != nil {
					t.Fatal(err)
				}
				f.cfg.KeyPath = filepath.Join(t.TempDir(), "id")
				if err := os.WriteFile(f.cfg.KeyPath, pem.EncodeToMemory(block), 0600); err != nil {
					t.Fatal(err)
				}
			}
			fixtureDial(t, f.cfg, f.cb)
			if mode == "agent" && waitFor(t, f.agent) != 1 {
				t.Fatal("fixture key not forwarded")
			}
		})
	}
}

func startAgent(t *testing.T, key ed25519.PrivateKey) {
	t.Helper()
	keyring := agent.NewKeyring()
	if err := keyring.Add(agent.AddedKey{PrivateKey: key}); err != nil {
		t.Fatal(err)
	}
	// Darwin limits Unix socket paths to 104 bytes.
	dir, err := os.MkdirTemp("/tmp", "bq-agent-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "socket")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	t.Setenv("SSH_AUTH_SOCK", socket)
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				agent.ServeAgent(keyring, conn)
			}()
		}
	}()
}

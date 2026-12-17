package transport

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func bridgeFixture(a, b io.ReadWriteCloser) {
	defer a.Close()
	defer b.Close()
	go func() { io.Copy(a, b); a.Close() }()
	io.Copy(b, a)
}

type channelRoute struct {
	Host       string
	Port       uint32
	OriginHost string
	OriginPort uint32
}

func serveDirect(incoming ssh.NewChannel) {
	var target channelRoute
	if ssh.Unmarshal(incoming.ExtraData(), &target) != nil || target.Host != "127.0.0.1" {
		incoming.Reject(ssh.Prohibited, "fixture loopback only")
		return
	}
	addr := net.JoinHostPort(target.Host, strconv.Itoa(int(target.Port)))
	conn, err := net.DialTimeout("tcp4", addr, 2*time.Second)
	if err != nil {
		incoming.Reject(ssh.ConnectionFailed, "")
		return
	}
	ch, requests, err := incoming.Accept()
	if err != nil {
		conn.Close()
		return
	}
	go ssh.DiscardRequests(requests)
	bridgeFixture(conn, ch)
}

func (f *sshFixture) serveRequests(server *ssh.ServerConn, requests <-chan *ssh.Request) {
	var listener net.Listener
	defer func() {
		if listener != nil {
			listener.Close()
		}
	}()
	for req := range requests {
		switch req.Type {
		case "keepalive@openssh.com":
			req.Reply(false, nil)
			select {
			case f.probes <- struct{}{}:
			default:
			}
		case "tcpip-forward":
			var r struct {
				Host string
				Port uint32
			}
			if ssh.Unmarshal(req.Payload, &r) != nil || r.Host != "127.0.0.1" || r.Port != 0 || listener != nil {
				req.Reply(false, nil)
				continue
			}
			l, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				req.Reply(false, nil)
				continue
			}
			listener = l
			port := uint32(l.Addr().(*net.TCPAddr).Port)
			req.Reply(true, ssh.Marshal(struct{ Port uint32 }{port}))
			go func() {
				conn, err := l.Accept()
				if err != nil {
					return
				}
				route := channelRoute{"127.0.0.1", port, "127.0.0.1", uint32(conn.RemoteAddr().(*net.TCPAddr).Port)}
				ch, reqs, err := server.OpenChannel("forwarded-tcpip", ssh.Marshal(route))
				if err != nil {
					conn.Close()
					return
				}
				go ssh.DiscardRequests(reqs)
				bridgeFixture(conn, ch)
			}()
		case "cancel-tcpip-forward":
			if listener != nil {
				listener.Close()
				listener = nil
			}
			req.Reply(true, nil)
		default:
			req.Reply(false, nil)
		}
	}
}

func TestSSHForwarding(t *testing.T) {
	f := startSSH(t, nil)
	s := fixtureDial(t, f.cfg, f.cb)
	for _, spec := range []Forward{
		{Type: "dynamic", Listen: "0.0.0.0:0"},
		{Type: "dynamic", Listen: "[::]:0"},
		{Type: "remote", Listen: "127.0.0.1:0", Target: "bad"},
		{Type: "local", Listen: "127.0.0.1:0", Target: "127.0.0.1:0"},
	} {
		if _, err := s.StartForward(spec); err == nil {
			t.Fatalf("unexpectedly accepted %+v", spec)
		}
	}
	for _, typ := range []string{"local", "remote", "dynamic"} {
		t.Run(typ, func(t *testing.T) {
			target := listenFixture(t)
			go func() {
				c, err := target.Accept()
				if err == nil {
					defer c.Close()
					io.Copy(c, c)
				}
			}()
			spec, err := s.StartForward(Forward{Type: typ, Listen: "0", Target: target.Addr().String()})
			if err != nil {
				t.Fatal(err)
			}
			if active := s.Forwards(); len(active) != 1 || spec.ID == "" || active[0] != spec || strings.HasSuffix(spec.Listen, ":0") {
				t.Fatalf("unexpected active forwards %v", active)
			}
			const message = "loopback"
			if typ == "dynamic" {
				host, port, _ := net.SplitHostPort(spec.Listen)
				n, _ := strconv.Atoi(port)
				cfg := Config{
					Protocol: "telnet", Host: "127.0.0.1", Port: target.Addr().(*net.TCPAddr).Port,
					Proxy: &Proxy{Type: "socks5", Host: host, Port: n},
				}
				tunnel := fixtureDial(t, cfg, Callbacks{})
				if _, err := io.WriteString(tunnel, message); err != nil {
					t.Fatal(err)
				}
				readExact(t, tunnel, []byte(message))
				tunnel.Close()
			} else {
				tunnel, err := net.DialTimeout("tcp4", spec.Listen, 2*time.Second)
				if err != nil {
					t.Fatal(err)
				}
				defer tunnel.Close()
				tunnel.SetDeadline(time.Now().Add(3 * time.Second))
				if _, err := io.WriteString(tunnel, message); err != nil {
					t.Fatal(err)
				}
				readExact(t, tunnel, []byte(message))
			}
			if err := s.StopForward(spec.ID); err != nil || len(s.Forwards()) != 0 {
				t.Fatalf("stop failed %v", err)
			}
			if conn, err := net.DialTimeout("tcp4", spec.Listen, time.Second); err == nil {
				conn.Close()
				t.Fatal("listener still active")
			}
		})
	}
}

func TestSSHJumpHost(t *testing.T) {
	jump, target := startSSH(t, nil), startSSH(t, nil)
	target.cfg.Jump = &jump.cfg
	targetKey := target.cb.HostKey
	target.cb.HostKey = func(addr string, remote net.Addr, key ssh.PublicKey) error {
		if addr == net.JoinHostPort(jump.cfg.Host, strconv.Itoa(jump.cfg.Port)) {
			return jump.cb.HostKey(addr, remote, key)
		}
		return targetKey(addr, remote, key)
	}
	s := fixtureDial(t, target.cfg, target.cb)
	if _, err := io.WriteString(s, "echo"); err != nil {
		t.Fatal(err)
	}
	readExact(t, s, []byte("echo"))
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	loop := target.cfg
	loop.Jump = &loop
	if _, err := Dial(t.Context(), loop, target.cb); err == nil || !strings.Contains(err.Error(), "循环") {
		t.Fatal("jump cycle not rejected", err)
	}
}

func TestConnectProxy(t *testing.T) {
	l := listenFixture(t)
	proxy := &Proxy{Type: "http", Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, User: "test", Password: "demo"}
	for _, status := range []string{"200 OK", "407 Proxy Authentication Required"} {
		t.Run(status[:3], func(t *testing.T) {
			req := make(chan *http.Request, 1)
			go func() {
				conn, err := l.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(3 * time.Second))
				request, err := http.ReadRequest(bufio.NewReader(conn))
				if err == nil {
					req <- request
					io.WriteString(conn, "HTTP/1.1 "+status+"\r\n\r\nfirst bytes")
				}
			}()
			cfg := Config{Protocol: "telnet", Host: "example.invalid", Proxy: proxy}
			if strings.HasPrefix(status, "200") {
				s := fixtureDial(t, cfg, Callbacks{})
				readExact(t, s, []byte("first bytes"))
			} else if _, err := Dial(t.Context(), cfg, Callbacks{}); err == nil || !strings.Contains(err.Error(), "407") {
				t.Fatal(err)
			}
			r := waitFor(t, req)
			if r.Method != "CONNECT" || r.Host != "example.invalid:23" || r.Header.Get("Proxy-Authorization") != "Basic dGVzdDpkZW1v" {
				t.Fatal("incorrect CONNECT request")
			}
		})
	}
}

func TestConnectCancellation(t *testing.T) {
	l := listenFixture(t)
	proxy := &Proxy{Type: "http", Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := Dial(ctx, Config{Protocol: "telnet", Host: "example.invalid", Proxy: proxy}, Callbacks{})
		done <- err
	}()
	l.SetDeadline(time.Now().Add(2 * time.Second))
	c, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	cancel()
	if err := waitFor(t, done); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestDialProxyDirect(t *testing.T) {
	l := listenFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	tunnel, err := DialProxy(ctx, nil, "tcp4", l.Addr().String())
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	defer tunnel.Close()
	peer, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	tunnel.SetDeadline(time.Now().Add(2 * time.Second))
	peer.Write([]byte("220 fixture\r\n"))
	readExact(t, tunnel, []byte("220 fixture\r\n"))
}

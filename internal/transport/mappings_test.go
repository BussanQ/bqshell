package transport

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestLocalMapping(t *testing.T) {
	for _, proxyType := range []string{"", "http", "socks5"} {
		l := listenFixture(t)
		port := l.Addr().(*net.TCPAddr).Port
		rule := Mapping{ID: "test", Host: "127.0.0.1", Port: port}
		var routes Mappings
		t.Cleanup(routes.Close)
		var proxy *Proxy
		if proxyType != "" {
			rule.ProxyID = "local-" + proxyType
			rule.Host = "example.invalid"
			rule.Port = 22
			if _, err := routes.Start(rule, nil); err == nil {
				t.Fatal("missing proxy silently ignored")
			}
			proxy = &Proxy{Type: proxyType, Host: "127.0.0.1", Port: port}
		}
		v, err := routes.Start(rule, proxy)
		if err != nil {
			t.Fatal(err)
		}
		host, _, _ := net.SplitHostPort(v.Listen)
		if host != "127.0.0.1" {
			t.Fatal(v)
		}
		if _, err := routes.Start(rule, proxy); err == nil {
			t.Fatal("duplicate rule")
		}
		conn, err := net.DialTimeout("tcp4", v.Listen, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(3 * time.Second))
		l.SetDeadline(time.Now().Add(3 * time.Second))
		target, err := l.Accept()
		if err != nil {
			t.Fatal(err)
		}
		defer target.Close()
		target.SetDeadline(time.Now().Add(3 * time.Second))
		if proxyType == "socks5" {
			got, err := socksDestination(target)
			if err != nil || got != "example.invalid:22" {
				t.Fatal(got, err)
			}
			if err = socksReply(target, 0); err != nil {
				t.Fatal(err)
			}
		} else if proxyType == "http" {
			req, err := http.ReadRequest(bufio.NewReader(target))
			if err != nil || req.Method != "CONNECT" || req.Host != "example.invalid:22" {
				t.Fatal(err, req)
			}
			io.WriteString(target, "HTTP/1.1 200 OK\r\n\r\n")
		}
		io.WriteString(conn, "request")
		conn.(*net.TCPConn).CloseWrite()
		b, err := io.ReadAll(target)
		if err != nil || string(b) != "request" {
			t.Fatal("request", err)
		}
		io.WriteString(target, "response")
		readExact(t, conn, []byte("response"))
		if list := routes.List(); len(list) != 1 || list[0].Active != 1 || list[0].Error != "" {
			t.Fatal(list)
		}
		if err := routes.Stop(v.ID); err != nil {
			t.Fatal(err)
		}
		if n, err := conn.Read(make([]byte, 1)); n != 0 || err != io.EOF {
			t.Fatal("listener not stopped", err)
		}
		if len(routes.List()) != 0 {
			t.Fatal("stale mappings")
		}
		if _, err := routes.Start(rule, proxy); err != nil {
			t.Fatal(err)
		}
		routes.Close()
		if _, err := routes.Start(rule, proxy); err == nil {
			t.Fatal("started after shutdown")
		}
	}
}

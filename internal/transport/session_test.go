package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

func fixtureDial(t *testing.T, cfg Config, cb Callbacks) *Session {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	t.Cleanup(cancel)
	s, err := Dial(ctx, cfg, cb)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func readExact(t *testing.T, r io.Reader, want []byte) {
	t.Helper()
	got := make([]byte, len(want))
	if _, err := io.ReadFull(r, got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestConfigAndValidation(t *testing.T) {
	cfg := Config{
		Password: "secret-one", Passphrase: "secret-two", AgentForward: true,
		Proxy: &Proxy{Password: "secret-three"}, Jump: &Config{Password: "secret-four"},
	}
	data, err := json.Marshal(cfg)
	if err != nil || bytes.Contains(data, []byte("secret")) || !bytes.Contains(data, []byte("agentForward")) {
		t.Fatal("profile must omit secrets")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Dial(ctx, Config{Protocol: "local"}, Callbacks{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected cancel error %v", err)
	}
	for _, cfg := range []Config{
		{Protocol: "ssh", Host: "127.0.0.1", User: "tester"},
		{Protocol: "local", Rows: -1}, {Protocol: "local", Cols: 65536},
		{Protocol: "local", Encoding: "invalid"}, {Protocol: "ssh", Timeout: -1},
		{Protocol: "serial", Device: t.TempDir()}, {Protocol: "serial", DataBits: 1},
		{Protocol: "telnet", Host: "where\r\nHeader: other"},
		{Protocol: "unknown"},
	} {
		if _, err := Dial(t.Context(), cfg, Callbacks{}); err == nil {
			t.Fatalf("accepted invalid config %+v", cfg)
		}
	}
}

func TestLocalPTY(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ENV", "")
	s := fixtureDial(t, Config{Protocol: "local", Shell: "/bin/sh", Cols: 83, Rows: 21, Dir: home}, Callbacks{})
	if s.SSH() != nil {
		t.Fatal("local shell should not expose an SSH client")
	}
	check := func(size string) {
		t.Helper()
		if _, err := io.WriteString(s, "printf '[%s:%s]' \"$(stty size)\" \"$TERM\"\r"); err != nil {
			t.Fatal(err)
		}
		var output strings.Builder
		buf := make([]byte, 4096)
		for !strings.Contains(output.String(), "["+size+":xterm-256color]") {
			n, err := s.Read(buf)
			output.Write(buf[:n])
			if err != nil || output.Len() > 128<<10 {
				t.Fatalf("pty not reporting %q: %v; got %q", size, err, output.String())
			}
		}
	}
	check("21 83")
	if err := s.Resize(121, 45); err != nil {
		t.Fatal(err)
	}
	check("45 121")
	if _, err := io.WriteString(s, "exit\r"); err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, s); err != nil {
		t.Fatal(err)
	}
}

func TestPTYCloseInterruptsRead(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("ENV", "")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s, err := Dial(ctx, Config{Protocol: "local", Shell: "/bin/sh"}, Callbacks{})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		io.Copy(io.Discard, s)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("read did not return after cancellation")
	}
	s.Close()
	if _, err := s.Write([]byte("x")); !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
}

func TestSerialUsingPseudoTerminal(t *testing.T) {
	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer slave.Close()
	s := fixtureDial(t, Config{Protocol: "serial", Device: slave.Name(), BaudRate: 9600, Encoding: "raw"}, Callbacks{})
	payload := []byte{0, 1, '\r', '\n', 0xff, 0x80}
	if _, err := master.Write(payload); err != nil {
		t.Fatal(err)
	}
	readExact(t, s, payload)
	if _, err := s.Write(payload); err != nil {
		t.Fatal(err)
	}
	readExact(t, master, payload)
	for _, parity := range []string{"none", "odd", "even"} {
		mode, err := serialMode(Config{StopBits: 2, DataBits: 7, Parity: parity})
		if err != nil || mode.DataBits != 7 || mode.BaudRate != 115200 {
			t.Fatalf("mode %v, err %v", mode, err)
		}
	}
}

type fragmentWriter struct{ bytes.Buffer }

func (w *fragmentWriter) Write(p []byte) (int, error) {
	return w.Buffer.Write(p[:min(len(p), 3)])
}

func TestSerialShortWrites(t *testing.T) {
	partial := &fragmentWriter{}
	data := []byte("多字节\r\n\x00\xff")
	n, err := (serialWriter{partial}).Write(data)
	if err != nil || n != len(data) || !bytes.Equal(data, partial.Bytes()) {
		t.Fatalf("partial write lost data %d %v", n, err)
	}
}

func listenFixture(t *testing.T) *net.TCPListener {
	t.Helper()
	l, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func TestTelnetNegotiationAndData(t *testing.T) {
	l := listenFixture(t)
	cfg := Config{Protocol: "telnet", Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, Cols: 255, Rows: 20, Term: "vt100"}
	s := fixtureDial(t, cfg, Callbacks{})
	peer, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	peer.SetDeadline(time.Now().Add(5 * time.Second))
	commands := []byte{
		tnIAC, tnWill, tnEcho, tnIAC, tnWill, tnEcho,
		tnIAC, tnDo, tnType, tnIAC, tnSB, tnType, 1, tnIAC, tnSE,
		tnIAC, tnDo, tnNAWS, tnIAC, tnDo, 99, tnIAC, tnWill, 98,
		'a', '\r', 0, 'b', tnIAC, tnIAC,
	}
	for _, b := range commands {
		if _, err := peer.Write([]byte{b}); err != nil {
			t.Fatal(err)
		}
	}
	// Single-byte reads force every command to cross read boundaries.
	for _, b := range []byte{'a', '\r', 'b', 255} {
		readExact(t, s, []byte{b})
	}
	readExact(t, peer, []byte{
		tnIAC, tnDo, tnEcho, tnIAC, tnWill, tnType,
		tnIAC, tnSB, tnType, 0, 'v', 't', '1', '0', '0', tnIAC, tnSE,
		tnIAC, tnWill, tnNAWS, tnIAC, tnSB, tnNAWS, 0, 255, 255, 0, 20, tnIAC, tnSE,
		tnIAC, tnWont, 99, tnIAC, tnDont, 98,
	})
	if err := s.Resize(132, 33); err != nil {
		t.Fatal(err)
	}
	readExact(t, peer, []byte{tnIAC, tnSB, tnNAWS, 0, 132, 0, 33, tnIAC, tnSE})
	if _, err := s.Write([]byte("a\r\nb\r\xff")); err != nil {
		t.Fatal(err)
	}
	readExact(t, peer, []byte("a\r\nb\r\n\xff\xff"))
	peer.Write([]byte{tnIAC, tnDo, tnBinary, tnIAC, tnWill, tnBinary, '\r', 0})
	readExact(t, s, []byte{'\r', 0})
	readExact(t, peer, []byte{tnIAC, tnWill, tnBinary, tnIAC, tnDo, tnBinary})
	if _, err := s.Write([]byte("a\r")); err != nil {
		t.Fatal(err)
	}
	readExact(t, peer, []byte("a\r"))
}

func TestSplitGBK(t *testing.T) {
	l := listenFixture(t)
	cfg := Config{Protocol: "telnet", Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, Encoding: "GBK"}
	s := fixtureDial(t, cfg, Callbacks{})
	peer, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	peer.SetDeadline(time.Now().Add(5 * time.Second))
	encoded := []byte{0xd6, 0xd0, 0xce, 0xc4}
	for _, b := range []byte("中文") {
		if _, err := s.Write([]byte{b}); err != nil {
			t.Fatal(err)
		}
	}
	readExact(t, peer, encoded)
	peer.Write(encoded)
	readExact(t, s, []byte("中文"))
}

func TestAddress(t *testing.T) {
	for _, host := range []string{"[::1]", "::1"} {
		if addr, err := address(host, 22); err != nil || addr != "[::1]:22" {
			t.Fatal(addr, err)
		}
	}
	for _, host := range []string{"", "a:9", "a b", "demo\nother", "a@host", "proto://host"} {
		if addr, err := address(host, 22); err == nil {
			t.Fatalf("accepted %s", addr)
		}
	}
}

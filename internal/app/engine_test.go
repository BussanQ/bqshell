package app

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bqshell/internal/files"
	"bqshell/internal/monitor"
	"bqshell/internal/transport"
	"bqshell/internal/workspace"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type fakeHost struct {
	port   int
	public ssh.PublicKey
	server *ssh.ServerConfig
	fs     sftp.Handlers
	count  atomic.Int32
}

func serve(t *testing.T) *fakeHost {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	cfg := &ssh.ServerConfig{PasswordCallback: func(c ssh.ConnMetadata, secret []byte) (*ssh.Permissions, error) {
		if c.User() == "lab" && string(secret) == "fixture" {
			return nil, nil
		}
		return nil, errors.New("fixture rejected login")
	}}
	cfg.AddHostKey(signer)
	s := &fakeHost{port: listener.Addr().(*net.TCPAddr).Port, public: signer.PublicKey(), server: cfg, fs: sftp.InMemHandler()}
	ctx := t.Context()
	go func() {
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			go s.accept(ctx, c)
		}
	}()
	return s
}

func (s *fakeHost) accept(ctx context.Context, c net.Conn) {
	defer c.Close()
	end := context.AfterFunc(ctx, func() { c.Close() })
	defer end()
	server, channels, requests, err := ssh.NewServerConn(c, s.server)
	if err != nil {
		return
	}
	s.count.Add(1)
	defer server.Close()
	go ssh.DiscardRequests(requests)
	for ch := range channels {
		if ch.ChannelType() != "session" {
			ch.Reject(ssh.UnknownChannelType, "test only")
			continue
		}
		go s.handle(ch)
	}
}

// Only return controlled test data. No request executes commands on the host.
func (s *fakeHost) handle(channel ssh.NewChannel) {
	c, reqs, err := channel.Accept()
	if err != nil {
		return
	}
	defer c.Close()
	for req := range reqs {
		switch req.Type {
		case "env", "pty-req", "window-change":
			req.Reply(true, nil)
		case "shell":
			req.Reply(true, nil)
			fmt.Fprint(c, "Welcome to BQShell's SSH test server\r\n\x1b[32mlab@loopback\x1b[0m:~$ ")
			go ssh.DiscardRequests(reqs)
			io.Copy(c, c)
			return
		case "subsystem":
			req.Reply(true, nil)
			go ssh.DiscardRequests(reqs)
			srv := sftp.NewRequestServer(c, s.fs)
			srv.Serve()
			srv.Close()
			return
		case "exec":
			req.Reply(true, nil)
			go ssh.DiscardRequests(reqs)
			// Consume the monitor script before closing the channel, without executing it.
			io.Copy(io.Discard, c)
			io.WriteString(c, `BQ_MACHINE loopback 6.6.2 x86_64
BQ_OS "Linux reference fixture"
BQ_MODEL Test CPU
BQ_CPU cpu 500 0 0 1000 0 0 0 0
BQ_CPU cpu0 500 0 0 1000 0 0 0 0
BQ_UP 43201
BQ_LOAD 0.11 0.25 0.41
BQ_MEM MemTotal: 8388608
BQ_MEM MemAvailable: 3145728
BQ_MEM SwapTotal: 2097152
BQ_MEM SwapFree: 1572864
BQ_NET eth0 32100 12340
BQ_IO vda 2048 1024
BQ_BLOCK vda
BQ_DISK /dev/vda1 ext4 16777216 4194304 12582912 25% /
BQ_PROC 1491 100 100 1 lab 1.0 8192 S demo
BQ_COUNT 1
`)
			c.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
			return
		default:
			req.Reply(false, nil)
		}
	}
}

// Optional desktop fixture. Build this test binary explicitly and feed it a
// newline to stop. It uses a random loopback port, an ephemeral host key,
// fixed test credentials, and an in-memory filesystem.
func TestUITarget(t *testing.T) {
	if os.Getenv("BQ_UI_FIXTURE") != "1" {
		t.Skip("manual loopback fixture")
	}
	s := serve(t)
	fmt.Printf("127.0.0.1:%d\n", s.port)
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
}

func call[T any](t *testing.T, e *Engine, method string, params any) T {
	t.Helper()
	b, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	v, err := e.Call(method, b)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out T
	if err = json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

type args map[string]any

func TestSaveReturnsOnlyCredentialReferences(t *testing.T) {
	store, err := workspace.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	engine := New(store, func(string, any) {})
	defer engine.Close()
	state := workspace.Empty()
	state.Profiles = []workspace.Profile{{ID: "server", SecretRef: "stale"}}
	state.Proxies = []workspace.Proxy{{ID: "proxy", SecretRef: "stale"}}
	state.History = []string{"echo test"}
	refs := call[map[string]string](t, engine, "save", args{"state": state})
	if len(refs) != 2 {
		t.Fatalf("unexpected save response: %v", refs)
	}
	for _, id := range []string{"server", "proxy"} {
		if value, ok := refs[id]; !ok || value != "" {
			t.Fatalf("missing cleared credential reference for %q", id)
		}
	}
	if history := store.Snapshot().History; len(history) != 1 || history[0] != state.History[0] {
		t.Fatal("incomplete persisted workspace")
	}
}

func TestTransferSpeed(t *testing.T) {
	var j job
	start := time.Now()
	j.activate(start)
	j.Progress = files.Progress{Bytes: 8192, Transferred: 1024}
	j.sampleSpeed(start.Add(500 * time.Millisecond))
	if j.BytesPerSecond != 2048 {
		t.Fatal("unexpected speed after partial resume", j.BytesPerSecond)
	}
	j.sampleSpeed(start.Add(time.Second))
	if j.BytesPerSecond != 1024 {
		t.Fatal("short gap should still count the previous block", j.BytesPerSecond)
	}
	j.stopTiming(start.Add(time.Second))
	j.activate(start.Add(6 * time.Second))
	j.Progress.Transferred += 512
	j.sampleSpeed(start.Add(7 * time.Second))
	if j.BytesPerSecond != 512 {
		t.Fatal("incorrect speed after pause", j.BytesPerSecond)
	}
	j.stopTiming(start.Add(7 * time.Second))
	if j.activeTime != 2*time.Second || j.BytesPerSecond != 0 {
		t.Fatal("pause counted as transfer time or speed not cleared", j.activeTime, j.BytesPerSecond)
	}
}

func TestTransferSpeedBetweenBlocks(t *testing.T) {
	var j job
	start := time.Now()
	j.activate(start)
	const poll = 450 * time.Millisecond
	// A 512 KiB SFTP block arrives every third UI refresh.
	for i := 1; i <= 30; i++ {
		if i%3 == 0 {
			j.Progress.Transferred += 512 << 10
		}
		j.sampleSpeed(start.Add(time.Duration(i) * poll))
		if i >= 3 && j.BytesPerSecond <= 0 {
			t.Fatalf("speed dropped to zero at refresh %d", i)
		}
	}
	j.sampleSpeed(start.Add(30*poll + 4*time.Second))
	if j.BytesPerSecond != 0 {
		t.Fatal("stalled transfer still showing speed", j.BytesPerSecond)
	}
}

func TestWindowSSHFilesAndMonitor(t *testing.T) {
	s := serve(t)
	dir := t.TempDir()
	store, err := workspace.Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	var engine *Engine
	var asked atomic.Int32
	engine = New(store, func(name string, data any) {
		if name != "prompt" {
			return
		}
		p := data.(prompt)
		if p.Type == "auth" && !p.CanStore {
			t.Error("login prompt not recognized")
		}
		asked.Add(1)
		b, _ := json.Marshal(request{Answer: answer{ID: p.ID, OK: true, Remember: true, Values: []string{"fixture"}}})
		_, _ = engine.Call("reply", b)
	})
	defer engine.Close()
	profile := workspace.Profile{Name: "Test", ID: "loop", Config: transport.Config{Protocol: "ssh", Host: "127.0.0.1", User: "lab", Port: s.port, Auth: "password", Timeout: 5}}
	call[any](t, engine, "open", args{"session": "test", "profile": profile})
	if asked.Load() != 2 || len(store.Hosts()) != 1 {
		t.Fatal("missing host or password prompt")
	}
	session := args{"session": "test"}
	call[any](t, engine, "resize", args{"session": "test", "cols": 90, "rows": 32})
	call[any](t, engine, "write", args{"session": "test", "text": "中文回显"})
	var received bytes.Buffer
	for !strings.Contains(received.String(), "中文回显") && received.Len() < 1024 {
		r := call[map[string]string](t, engine, "read", session)
		block, err := base64.StdEncoding.DecodeString(r["bytes"])
		if err != nil || len(block) == 0 {
			t.Fatal("missing terminal output")
		}
		received.Write(block)
	}
	if !strings.Contains(received.String(), "中文回显") {
		t.Fatal("missing UTF-8")
	}
	snap := call[monitor.Snapshot](t, engine, "system.sample", session)
	if snap.Host != "loopback" || len(snap.Processes) != 1 || snap.Memory.Total != 8<<30 {
		t.Fatal("wrong monitor sample", snap)
	}
	src := filepath.Join(dir, "测试.yaml")
	if err = os.WriteFile(src, []byte("label: 数据\n"), 0600); err != nil {
		t.Fatal(err)
	}
	upload := transfer{Source: "local", Destination: "test", From: src, To: "/test.yaml", Options: files.Options{Verify: true, Resume: true}}
	run := func(tr transfer) jobState {
		t.Helper()
		id := call[string](t, engine, "queue.add", args{"transfer": tr})
		for range 300 {
			for _, j := range call[[]jobState](t, engine, "queue.list", args{}) {
				if j.ID == id && j.Ended != 0 {
					return j
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("queue timed out")
		return jobState{}
	}
	if j := run(upload); j.State != "done" || j.Direction != "upload" || j.BytesPerSecond <= 0 {
		t.Fatal(j)
	}
	file := args{"session": "test", "path": "/test.yaml"}
	doc := call[files.Document](t, engine, "file.read", file)
	if doc.Text != "label: 数据\n" {
		t.Fatal(doc)
	}
	doc.Text = "label: updated\n"
	file["document"] = doc
	call[any](t, engine, "file.write", file)
	if j := run(upload); !j.Conflict {
		t.Fatal("file conflict was lost", j)
	}
	download := transfer{Source: "test", Destination: "local", From: "/test.yaml", To: src + ".copy", Options: files.Options{Verify: true}}
	if j := run(download); j.State != "done" || j.Direction != "download" || j.BytesPerSecond <= 0 {
		t.Fatal(j)
	}
	if b, err := os.ReadFile(download.To); err != nil || string(b) != doc.Text {
		t.Fatal("download mismatch", err)
	}
	ls := call[struct{ Entries []files.Entry }](t, engine, "file.list", args{"session": "test", "path": "/"})
	if len(ls.Entries) != 1 {
		t.Fatal("wrong remote directory", ls)
	}
	if s.count.Load() != 1 {
		t.Fatal("expected to reuse the SSH connection")
	}
	call[any](t, engine, "close", session)
	profile.NoExec = true
	opened := call[struct{ Monitor bool }](t, engine, "open", args{"session": "new", "profile": profile, "password": "fixture"})
	if opened.Monitor {
		t.Fatal("monitor enabled with Exec Channel disabled")
	}
	if asked.Load() != 2 {
		t.Fatal("host key was not remembered")
	}
}

func TestClosePendingPrompt(t *testing.T) {
	target := serve(t)
	s, err := workspace.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	asked := make(chan struct{}, 1)
	engine := New(s, func(event string, v any) {
		if event == "prompt" {
			asked <- struct{}{}
		}
	})
	defer engine.Close()
	done := make(chan error, 1)
	go func() {
		_, e := engine.open(request{Session: "pending", Profile: workspace.Profile{Config: transport.Config{Protocol: "ssh", Host: "127.0.0.1", Port: target.port, User: "lab"}}})
		done <- e
	}()
	select {
	case <-asked:
	case <-time.After(4 * time.Second):
		t.Fatal("missing prompt")
	}
	engine.disconnect("pending")
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("connection opened")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancel did not stop handshake")
	}
}

func TestEncryptedSessionSync(t *testing.T) {
	server := serve(t)
	store, err := workspace.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	e := New(store, func(string, any) {})
	defer e.Close()
	cfg := transport.Config{Protocol: "sftp", Host: "127.0.0.1", Port: server.port, User: "lab", Auth: "password"}
	d := workspace.Empty()
	d.Profiles = []workspace.Profile{{ID: "fixture", Name: "server", Config: cfg, Startup: "private"}}
	d.History = []string{"private"}
	if _, err = store.Save(d, nil); err != nil {
		t.Fatal(err)
	}
	address := fmt.Sprintf("127.0.0.1:%d", server.port)
	err = store.Verify(workspace.Host{Address: address, Algorithm: server.public.Type(), Fingerprint: ssh.FingerprintSHA256(server.public)}, func() (bool, error) { return true, nil })
	if err != nil {
		t.Fatal(err)
	}
	call[any](t, e, "open", args{"session": "sync", "profile": d.Profiles[0], "password": "fixture"})
	r := args{"session": "sync", "path": "/encrypted.bqf", "password": "temporary passphrase"}
	type read struct {
		Missing  bool
		Revision string
		Preview  workspace.Preview
	}
	if !call[read](t, e, "sync.read", r).Missing {
		t.Fatal("unexpected backup")
	}
	old := call[string](t, e, "sync.write", r)
	reject := func(method string) {
		t.Helper()
		raw, _ := json.Marshal(r)
		if _, err := e.Call(method, raw); err == nil {
			t.Fatal("unexpected success", method)
		}
	}
	reject("sync.write")
	readback := call[read](t, e, "sync.read", r)
	result := readback.Preview.Data
	if readback.Revision != old || len(result.Profiles) != 1 || result.Profiles[0].Startup != "" || len(result.History) != 0 {
		t.Fatal("sync leaked or lost data")
	}
	r["id"] = old
	next := call[string](t, e, "sync.write", r)
	if next == old {
		t.Fatal("encrypted backup missing random salt")
	}
	reject("sync.write")
	r["password"] = "wrong password"
	reject("sync.read")
}

func TestEditorWorkingCopy(t *testing.T) {
	e := New(nil, func(string, any) {})
	makeDraft := func(path string) map[string]string {
		return call[map[string]string](t, e, "draft.create", args{"path": path, "text": "data: 测试\n"})
	}
	a := makeDraft("../../example.yaml")
	file := a["path"]
	if filepath.Base(file) != "document.yaml" {
		t.Fatal("unexpected extension")
	}
	st, err := os.Stat(file)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("working copy is not private")
	}
	if err = os.WriteFile(file, []byte("changed: yes\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if s := call[string](t, e, "draft.read", a); s != "changed: yes\n" {
		t.Fatal("external change missing")
	}
	call[any](t, e, "draft.close", a)
	if _, err = os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("copy not removed")
	}
	b := makeDraft("unknown.command")
	if filepath.Ext(b["path"]) != ".txt" {
		t.Fatal("unsafe file type")
	}
	e.Close()
	if _, err = os.Stat(b["path"]); !os.IsNotExist(err) {
		t.Fatal("stale draft on exit")
	}
}

package monitor

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// loopbackSSH accepts only one loopback connection. Fixtures select fixed
// responses or predefined commands. Never execute incoming command strings.
func loopbackSSH(t *testing.T, reply func(string, ssh.Channel)) *ssh.Client {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(signer)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		c, err := listener.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		listener.Close()
		server, channels, reqs, err := ssh.NewServerConn(c, cfg)
		if err != nil {
			return
		}
		defer server.Close()
		go ssh.DiscardRequests(reqs)
		var wg sync.WaitGroup
		defer wg.Wait()
		for pending := range channels {
			if pending.ChannelType() != "session" {
				_ = pending.Reject(ssh.UnknownChannelType, "session only")
				continue
			}
			ch, requests, err := pending.Accept()
			if err != nil {
				continue
			}
			wg.Go(func() {
				defer ch.Close()
				for req := range requests {
					var in struct{ Command string }
					if req.Type != "exec" || ssh.Unmarshal(req.Payload, &in) != nil {
						_ = req.Reply(false, nil)
						continue
					}
					_ = req.Reply(true, nil)
					reply(in.Command, ch)
					_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{}))
					return
				}
			})
		}
	}()
	client, err := ssh.Dial("tcp", listener.Addr().String(), &ssh.ClientConfig{
		User: "fixture", HostKeyCallback: ssh.FixedHostKey(signer.PublicKey()), Timeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		client.Close()
		select {
		case <-stopped:
		case <-time.After(2 * time.Second):
			t.Error("SSH fixture did not shut down")
		}
	})
	return client
}

func TestSSHFlow(t *testing.T) {
	commands := make(chan string, 8)
	client := loopbackSSH(t, func(cmd string, ch ssh.Channel) {
		if cmd != "sh -s" {
			t.Errorf("unexpected command %q", cmd)
			return
		}
		script, _ := io.ReadAll(ch)
		commands <- string(script)
		switch string(script) {
		case linuxSample:
			_, _ = io.WriteString(ch, linuxFixture)
		case linuxSockets:
			_, _ = io.WriteString(ch, "BQ_SS\ntcp LISTEN 0 128 [::]:22 [::]:*\n")
		}
	})
	m := New(client)
	s, err := m.Sample(t.Context())
	if err != nil || s.Host != "demo" || <-commands != linuxSample {
		t.Fatalf("sample: %v", err)
	}
	if err := m.Signal(t.Context(), 22, "TERM; exit"); err == nil {
		t.Fatal("invalid signal was not rejected")
	}
	if err := m.Signal(t.Context(), 222, "TERM"); err == nil {
		t.Fatal("unsampled process was not rejected")
	}
	if err := m.Signal(t.Context(), 22, "TERM", "1111"); err == nil {
		t.Fatal("stale start identifier was not rejected")
	}
	if err := m.Signal(t.Context(), 22, "TERM", "1234"); err != nil {
		t.Fatal(err)
	}
	signal := <-commands
	if !strings.Contains(signal, "/proc/22/stat") || !strings.Contains(signal, `= "1234"`) || !strings.HasSuffix(signal, "kill -TERM 22\n") {
		t.Fatalf("wrong signal guard: %s", signal)
	}
	rows, err := m.Connections(t.Context())
	if err != nil || len(rows) != 1 || <-commands != linuxSockets {
		t.Fatalf("socket read: %v", err)
	}
}

func TestSSHSpeed(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	client := loopbackSSH(t, func(cmd string, ch ssh.Channel) {
		var job *exec.Cmd
		switch cmd {
		case uploadCmd:
			job = exec.CommandContext(ctx, "/bin/sh", "-c", uploadCmd)
			job.Stdin = ch
		case downloadCmd:
			job = exec.CommandContext(ctx, "/bin/sh", "-c", downloadCmd)
		default:
			t.Errorf("unexpected command %q", cmd)
			return
		}
		job.Stdout = ch
		if err := job.Run(); err != nil {
			t.Errorf("fixed test command: %v", err)
		}
	})
	s, err := New(client).SpeedTest(ctx)
	if err != nil || s.Bytes != 4<<20 || s.Upload <= 0 || s.Download <= 0 {
		t.Fatalf("speed: %+v, %v", s, err)
	}
}

func TestSSHShortDownload(t *testing.T) {
	client := loopbackSSH(t, func(cmd string, ch ssh.Channel) {
		if cmd == uploadCmd {
			n, _ := io.Copy(io.Discard, ch)
			_, _ = fmt.Fprintln(ch, n)
			return
		}
		_, _ = io.WriteString(ch, "truncated")
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if _, err := New(client).SpeedTest(ctx); err == nil {
		t.Fatal("short download accepted")
	}
}

func TestSSHCancelKeepsClient(t *testing.T) {
	started := make(chan struct{})
	unblock := make(chan struct{})
	client := loopbackSSH(t, func(_ string, ch ssh.Channel) {
		script, _ := io.ReadAll(ch)
		if string(script) == linuxSample {
			close(started)
			<-unblock
			return
		}
		_, _ = io.WriteString(ch, "BQ_SS\n")
	})
	defer close(unblock)
	m := New(client)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := m.Sample(ctx)
		done <- err
	}()
	select {
	case <-started:
		cancel()
	case <-time.After(2 * time.Second):
		t.Fatal("fixture was never reached")
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("wrong cancellation: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("sample did not cancel")
	}
	if _, err := m.Connections(t.Context()); err != nil {
		t.Fatalf("client closed by cancellation: %v", err)
	}
}

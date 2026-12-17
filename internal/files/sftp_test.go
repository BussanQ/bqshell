package files

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io/fs"
	"net"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// Serve SFTP entirely in memory over a preconnected loopback pair. The
// listener is closed before SSH starts. No local account or key is used.
func memorySSH(t *testing.T) *ssh.Client {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	requireOK(t, err)
	hostKey, err := ssh.NewSignerFromKey(private)
	requireOK(t, err)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	requireOK(t, err)
	defer listener.Close()
	addr := listener.Addr().String()
	client, err := net.DialTimeout("tcp4", addr, 2*time.Second)
	requireOK(t, err)
	t.Cleanup(func() { client.Close() })
	server, err := listener.Accept()
	requireOK(t, err)
	t.Cleanup(func() { server.Close() })
	if server.RemoteAddr().String() != client.LocalAddr().String() {
		t.Fatal("unexpected loopback peer")
	}
	requireOK(t, listener.Close())
	requireOK(t, client.SetDeadline(time.Now().Add(15*time.Second)))
	go func() {
		cfg := &ssh.ServerConfig{NoClientAuth: true}
		cfg.AddHostKey(hostKey)
		conn, channels, requests, err := ssh.NewServerConn(server, cfg)
		if err != nil {
			return
		}
		defer conn.Close()
		go ssh.DiscardRequests(requests)
		mem := sftp.InMemHandler()
		for incoming := range channels {
			if incoming.ChannelType() != "session" {
				incoming.Reject(ssh.UnknownChannelType, "only SFTP")
				continue
			}
			ch, reqs, err := incoming.Accept()
			if err != nil {
				return
			}
			go func() {
				defer ch.Close()
				for req := range reqs {
					var r struct{ Name string }
					if req.Type != "subsystem" || ssh.Unmarshal(req.Payload, &r) != nil || r.Name != "sftp" {
						req.Reply(false, nil)
						continue
					}
					req.Reply(true, nil)
					s := sftp.NewRequestServer(ch, mem)
					_ = s.Serve()
					_ = s.Close()
					return
				}
			}()
		}
	}()
	conn, ch, reqs, err := ssh.NewClientConn(client, addr, &ssh.ClientConfig{
		User: "fixture", HostKeyCallback: ssh.FixedHostKey(hostKey.PublicKey()),
	})
	requireOK(t, err)
	c := ssh.NewClient(conn, ch, reqs)
	t.Cleanup(func() { c.Close() })
	return c
}

func TestSFTPTransferAndEditing(t *testing.T) {
	ctx, local, dir := t.Context(), Local(), t.TempDir()
	sshClient := memorySSH(t)
	remote, err := SFTP(sshClient)
	requireOK(t, err)
	defer remote.Close()
	requireOK(t, remote.Mkdir(ctx, "/project"))
	payload := strings.Repeat("中文 + text\n", 10000)
	src, dst := path.Join(dir, "in"), path.Join(dir, "out")
	requireOK(t, os.WriteFile(src, []byte(payload), 0600))
	opts := Options{Resume: true, Verify: true}
	requireOK(t, remote.store(ctx, remote.resumePath("/project/测试.txt"), strings.NewReader(payload[:1777]), 0))
	requireOK(t, Copy(ctx, local, src, remote, "/project/测试.txt", opts, nil))
	list, err := remote.List(ctx, "~/project")
	requireOK(t, err)
	if len(list) != 1 || list[0].Size != int64(len(payload)) || list[0].Path != "/project/测试.txt" {
		t.Fatalf("unexpected SFTP listing: %+v", list)
	}
	doc, err := remote.ReadText(ctx, list[0].Path, "")
	requireOK(t, err)
	if doc.Text != payload {
		t.Fatal("SFTP upload mismatch")
	}
	doc.Text += "tail"
	_, err = remote.WriteText(ctx, list[0].Path, doc)
	requireOK(t, err)
	requireOK(t, remote.Rename(ctx, list[0].Path, "/project/new"))
	if err := remote.Create(ctx, "/project/new"); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("SFTP duplicate: %v", err)
	}
	requireOK(t, remote.Close())
	// Closing files must leave the SSH transport available to the terminal.
	again, err := SFTP(sshClient)
	requireOK(t, err)
	defer again.Close()
	requireOK(t, Copy(ctx, again, "/project/new", local, dst, opts, nil))
	got, err := os.ReadFile(dst)
	requireOK(t, err)
	if !bytes.Equal(got, []byte(doc.Text)) {
		t.Fatal("SFTP download mismatch")
	}
	requireOK(t, again.sftp.Symlink("/project", "/alias"))
	if err := again.Create(ctx, "/alias/redirect"); err == nil {
		t.Fatal("SFTP wrote through linked parent")
	}
	requireOK(t, again.Remove(ctx, "/alias", true))
	if _, err := again.Stat(ctx, "/project/new"); err != nil {
		t.Fatalf("SFTP traversed a link during delete: %v", err)
	}
	requireOK(t, again.Remove(ctx, "/project", true))
	_, err = again.Stat(ctx, "/project")
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("removed directory not reported missing: %v", err)
	}
}

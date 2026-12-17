package files

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/unix"
)

// Both ends of this SSH connection are in this test process. There is no
// listening socket. The tar command is exercised only inside our temp tree.
func packedSSH(t *testing.T, dir string) *ssh.Client {
	t.Helper()
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	requireOK(t, err)
	socket := func(fd int) net.Conn {
		f := os.NewFile(uintptr(fd), "packed-test")
		c, err := net.FileConn(f)
		f.Close()
		requireOK(t, err)
		requireOK(t, c.SetDeadline(time.Now().Add(25*time.Second)))
		t.Cleanup(func() { c.Close() })
		return c
	}
	a, b := socket(fds[0]), socket(fds[1])
	_, key, err := ed25519.GenerateKey(rand.Reader)
	requireOK(t, err)
	host, err := ssh.NewSignerFromKey(key)
	requireOK(t, err)
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(host)
	ctx := t.Context()
	go func() {
		conn, channels, reqs, err := ssh.NewServerConn(b, cfg)
		if err != nil {
			return
		}
		defer conn.Close()
		go ssh.DiscardRequests(reqs)
		for stream := range channels {
			ch, requests, err := stream.Accept()
			if err != nil {
				return
			}
			go func() {
				defer ch.Close()
				for req := range requests {
					var p struct{ Value string }
					if ssh.Unmarshal(req.Payload, &p) != nil {
						req.Reply(false, nil)
						continue
					}
					if req.Type == "subsystem" && p.Value == "sftp" {
						req.Reply(true, nil)
						svc, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(dir))
						if err != nil {
							return
						}
						defer svc.Close()
						svc.Serve()
						return
					}
					if req.Type != "exec" || !strings.Contains(p.Value, "exec tar ") || !strings.Contains(p.Value, dir) {
						req.Reply(false, nil)
						continue
					}
					req.Reply(true, nil)
					cmd := exec.CommandContext(ctx, "/bin/sh", "-c", p.Value)
					cmd.Dir = dir
					cmd.Env = []string{"PATH=/bin:/usr/bin", "COPYFILE_DISABLE=1"}
					cmd.Stdin = ch
					cmd.Stdout = ch
					cmd.Stderr = ch.Stderr()
					var code uint32
					if err = cmd.Run(); err != nil {
						code = 1
					}
					ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{code}))
					return
				}
			}()
		}
	}()
	cc, channels, reqs, err := ssh.NewClientConn(a, "test", &ssh.ClientConfig{User: "fixture", HostKeyCallback: ssh.FixedHostKey(host.PublicKey())})
	requireOK(t, err)
	client := ssh.NewClient(cc, channels, reqs)
	t.Cleanup(func() { client.Close() })
	return client
}

func TestPackedDirectory(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	l := Local()
	root, err := l.CanonicalDir(ctx, dir)
	requireOK(t, err)
	remote, err := SFTP(packedSSH(t, root))
	requireOK(t, err)
	defer remote.Close()
	from := path.Join(root, "incoming")
	dest := path.Join(root, "含 ' 引号 $HOME")
	final := path.Join(root, "received")
	tree := "a/b"
	filename := "中文 - log.txt"
	text := strings.Repeat("Pack files.\n", 65537)
	requireOK(t, os.MkdirAll(path.Join(from, tree), 0700))
	requireOK(t, os.WriteFile(path.Join(from, tree, filename), []byte(text), 0600))
	requireOK(t, os.WriteFile(path.Join(from, "empty"), nil, 0600))
	opts := Options{Packed: true, Verify: true, PreserveTime: true}
	var end Progress
	requireOK(t, Copy(ctx, l, from, remote, dest, opts, func(v Progress) { end = v }))
	if end.Files != 2 || end.Bytes != int64(len(text)) || end.Total != end.Bytes {
		t.Fatal("incorrect progress", end)
	}
	requireOK(t, Copy(ctx, remote, dest, l, final, opts, nil))
	data, err := os.ReadFile(path.Join(final, tree, filename))
	requireOK(t, err)
	if string(data) != text {
		t.Fatal("corrupt archive")
	}
	if _, err = os.Stat(path.Join(final, "empty")); err != nil {
		t.Fatal(err)
	}
	if err = Copy(ctx, l, from, remote, dest, opts, nil); !errors.Is(err, fs.ErrExist) {
		t.Fatal("overwrote existing target", err)
	}
	requireOK(t, os.Symlink("empty", path.Join(from, "link")))
	if err = Copy(ctx, l, from, remote, path.Join(root, "blocked"), opts, nil); err == nil {
		t.Fatal("packed a link")
	}
	var steps int
	opts.Wait = func(context.Context) error {
		steps++
		if steps > 8 {
			return context.Canceled
		}
		return nil
	}
	if err = Copy(ctx, remote, dest, l, path.Join(root, "cancel"), opts, nil); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation", err)
	}
	names, _ := os.ReadDir(root)
	if len(names) != 3 {
		t.Fatal("unexpected partial staging files", names)
	}
}

func TestPackedUntrustedInput(t *testing.T) {
	cases := []struct {
		name    string
		kind    byte
		size    int64
		corrupt bool
	}{
		{"../other", tar.TypeReg, 1, false},
		{"/file", tar.TypeReg, 1, false},
		{"file", tar.TypeSymlink, 0, false},
		{"file", tar.TypeReg, 200, false},
		{"file", tar.TypeReg, 1, true},
	}
	for _, c := range cases {
		var b bytes.Buffer
		gz := gzip.NewWriter(&b)
		tw := tar.NewWriter(gz)
		requireOK(t, tw.WriteHeader(&tar.Header{Name: c.name, Typeflag: c.kind, Size: c.size}))
		_, err := tw.Write(make([]byte, c.size))
		requireOK(t, err)
		requireOK(t, tw.Close())
		requireOK(t, gz.Close())
		if c.corrupt {
			b.Bytes()[b.Len()-1] ^= 1
		}
		stage := t.TempDir()
		tr := &transfer{ctx: t.Context(), dst: Local(), progress: Progress{Total: 1}}
		err = tr.readArchive(&b, stage, []transferItem{{src: Entry{Path: "/file", Name: "file", Size: 1}}})
		if err == nil {
			t.Fatalf("accepted %+v", c)
		}
	}
}

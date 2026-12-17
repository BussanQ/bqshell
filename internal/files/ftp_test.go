package files

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Only the commands exercised by the file pane. No paths leave this map.
type ftpFixture struct {
	mode  string
	tls   *tls.Config
	mu    sync.Mutex
	files map[string][]byte
}

func testFTP(t *testing.T, mode string) FTPConfig {
	t.Helper()
	cert := httptest.NewTLSServer(http.NotFoundHandler())
	defer cert.Close()
	roots := x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	server := &ftpFixture{
		mode: mode, files: make(map[string][]byte),
		tls: &tls.Config{Certificates: cert.TLS.Certificates, MinVersion: tls.VersionTLS12},
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	requireOK(t, err)
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go server.serve(conn)
		}
	}()
	return FTPConfig{
		Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port,
		TLS: mode, RootCAs: roots, User: "fixture", Password: "fixture-password",
	}
}

func (s *ftpFixture) serve(control net.Conn) {
	defer control.Close()
	control.SetDeadline(time.Now().Add(15 * time.Second))
	if s.mode == "implicit" {
		control = tls.Server(control, s.tls)
	}
	reply := func(format string, args ...any) {
		fmt.Fprintf(control, format+"\r\n", args...)
	}
	reply("220 fixture")
	reader := bufio.NewReader(control)
	var data net.Listener
	defer func() {
		if data != nil {
			data.Close()
		}
	}()
	var offset int
	var rename string
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		cmd, arg, _ := strings.Cut(strings.TrimRight(line, "\r\n"), " ")
		switch cmd {
		case "AUTH":
			reply("234 ready")
			control = tls.Server(control, s.tls)
			reader = bufio.NewReader(control)
		case "USER":
			reply("331 password")
		case "PASS":
			reply("230 logged in")
		case "FEAT":
			reply("211-features\r\n MLST type*;size*;\r\n211 end")
		case "TYPE", "PBSZ", "PROT", "SITE":
			reply("200 OK")
		case "PWD":
			reply("257 \"/\"")
		case "MLST":
			if arg == "/alias" {
				reply("250-entry\r\n type=dir; /alias\r\n250 end")
				continue
			}
			s.mu.Lock()
			v, ok := s.files[arg]
			s.mu.Unlock()
			if !ok {
				reply("550 missing")
			} else {
				reply("250-entry\r\n type=file;size=%d; %s\r\n250 end", len(v), arg)
			}
		case "EPSV":
			data, err = net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				return
			}
			data.(*net.TCPListener).SetDeadline(time.Now().Add(5 * time.Second))
			reply("229 passive (|||%d|)", data.Addr().(*net.TCPAddr).Port)
		case "REST":
			offset, _ = strconv.Atoi(arg)
			reply("350 ready")
		case "MLSD", "LIST", "RETR", "STOR":
			d, err := data.Accept()
			data.Close()
			data = nil
			if err != nil {
				return
			}
			d.SetDeadline(time.Now().Add(5 * time.Second))
			reply("150 transfer")
			if s.mode != "" {
				d = tls.Server(d, s.tls)
			}
			switch cmd {
			case "LIST":
				fmt.Fprint(d, "lrwxrwxrwx  1 u g 5 Jun 1 2025 alias -> /real\r\n")
			case "MLSD":
				s.mu.Lock()
				for name, v := range s.files {
					fmt.Fprintf(d, "type=file;size=%d; %s\r\n", len(v), path.Base(name))
				}
				s.mu.Unlock()
			case "RETR":
				s.mu.Lock()
				v := s.files[arg]
				s.mu.Unlock()
				_, err = d.Write(v[offset:])
			case "STOR":
				var v []byte
				v, err = io.ReadAll(d)
				s.mu.Lock()
				s.files[arg] = append(bytes.Clone(s.files[arg][:offset]), v...)
				s.mu.Unlock()
			}
			d.Close()
			offset = 0
			if err != nil {
				reply("426 transfer failed")
			} else {
				reply("226 done")
			}
		case "RNFR":
			rename = arg
			reply("350 ready")
		case "RNTO":
			s.mu.Lock()
			s.files[arg] = s.files[rename]
			delete(s.files, rename)
			s.mu.Unlock()
			reply("250 done")
		case "DELE":
			s.mu.Lock()
			delete(s.files, arg)
			s.mu.Unlock()
			reply("250 done")
		case "QUIT":
			return
		default:
			reply("502 unsupported")
		}
	}
}

func TestFTPTransfer(t *testing.T) {
	for _, mode := range []string{"", "explicit", "implicit"} {
		t.Run("ftp-"+mode, func(t *testing.T) {
			ctx, conf, local := t.Context(), testFTP(t, mode), Local()
			var dataDials atomic.Int32
			if mode != "" {
				conf.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
					host, port, _ := net.SplitHostPort(addr)
					if host != conf.Host {
						return nil, errors.New("unexpected data connection host")
					}
					if port != strconv.Itoa(conf.Port) {
						dataDials.Add(1)
					}
					return (&net.Dialer{}).DialContext(ctx, network, addr)
				}
			}
			remote, err := FTP(ctx, conf)
			requireOK(t, err)
			defer remote.Close()
			if err := remote.Create(ctx, "/line\nbreak"); err == nil {
				t.Fatal("FTP accepted embedded newline")
			}
			requireOK(t, remote.Create(ctx, "/zero"))
			requireOK(t, remote.Remove(ctx, "/zero", false))
			p := path.Join(t.TempDir(), "source")
			payload := bytes.Repeat([]byte("测试 abc\n"), 10000)
			requireOK(t, os.WriteFile(p, payload, 0600))
			opts := Options{Verify: true, Resume: true}
			requireOK(t, remote.store(ctx, remote.resumePath("/up"), bytes.NewReader(payload[:1777]), 0))
			requireOK(t, Copy(ctx, local, p, remote, "/up", opts, nil))
			requireOK(t, remote.Chmod(ctx, "/up", 0600))
			if err := remote.Remove(ctx, "/alias", true); err == nil || !strings.Contains(err.Error(), "符号链接") {
				t.Fatalf("FTP treated a linked directory as a safe recursive target: %v", err)
			}
			requireOK(t, Copy(ctx, remote, "/up", remote, "/second", opts, nil))
			items, err := remote.List(ctx, "/")
			requireOK(t, err)
			if len(items) != 2 || items[0].Name != "second" || items[1].Size != int64(len(payload)) {
				t.Fatalf("FTP listing: %+v", items)
			}
			requireOK(t, Copy(ctx, remote, "/second", local, p+".down", opts, nil))
			download, err := os.ReadFile(p + ".down")
			requireOK(t, err)
			if !bytes.Equal(download, payload) {
				t.Fatal("FTP data changed")
			}
			if mode != "" && dataDials.Load() == 0 {
				t.Fatal("FTP ignored proxy for passive connections")
			}
		})
	}
}

func TestFTPSRequiresTrustedCertificate(t *testing.T) {
	conf := testFTP(t, "explicit")
	conf.RootCAs = x509.NewCertPool()
	if f, err := FTP(t.Context(), conf); err == nil {
		f.Close()
		t.Fatal("untrusted certificate accepted")
	}
}

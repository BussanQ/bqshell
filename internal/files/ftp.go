package files

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/textproto"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jlaffaye/ftp"
)

type FTPConfig struct {
	Host        string                                                  `json:"host"`
	Port        int                                                     `json:"port"`
	User        string                                                  `json:"user"`
	Password    string                                                  `json:"-"`
	TLS         string                                                  `json:"tls"` // "", explicit, implicit
	DialContext func(context.Context, string, string) (net.Conn, error) `json:"-"`
	RootCAs     *x509.CertPool                                          `json:"-"`
}

// A RETR or STOR owns one control connection until the last transfer reply.
// Leasing a second connection also permits a copy within the same FTP pane.
type ftpBackend struct {
	conf    FTPConfig
	addr    string
	tls     *tls.Config
	mu      sync.Mutex
	idle    []*ftpSession
	ctx     context.Context
	closeFn context.CancelFunc
	listing *ftpBackend
}

func FTP(ctx context.Context, conf FTPConfig) (*FS, error) {
	conf.Host = strings.TrimSpace(conf.Host)
	if strings.HasPrefix(conf.Host, "[") && strings.HasSuffix(conf.Host, "]") {
		conf.Host = conf.Host[1 : len(conf.Host)-1]
	}
	if conf.Host == "" || strings.ContainsAny(conf.User+conf.Password+conf.Host, "\r\n\x00") {
		return nil, errors.New("FTP 地址或认证参数无效")
	}
	if conf.TLS != "" && conf.TLS != "explicit" && conf.TLS != "implicit" {
		return nil, errors.New("FTPS 模式必须为 explicit 或 implicit")
	}
	if conf.Port == 0 {
		conf.Port = 21
		if conf.TLS == "implicit" {
			conf.Port = 990
		}
	}
	if conf.Port < 1 || conf.Port > 65535 {
		return nil, errors.New("FTP 端口超出范围")
	}
	if conf.User == "" {
		conf.User = "anonymous"
	}
	b := &ftpBackend{conf: conf, addr: net.JoinHostPort(conf.Host, strconv.Itoa(conf.Port))}
	b.ctx, b.closeFn = context.WithCancel(context.Background())
	if conf.TLS != "" {
		b.tls = &tls.Config{
			MinVersion: tls.VersionTLS12, ServerName: conf.Host, RootCAs: conf.RootCAs,
			ClientSessionCache: tls.NewLRUClientSessionCache(8),
		}
	}
	// MLSD can describe a directory link as its target type. Keep a lazy
	// LIST connection for a second opinion before traversing such entries.
	b.listing = &ftpBackend{conf: conf, addr: b.addr, tls: b.tls, ctx: b.ctx, closeFn: b.closeFn}
	var home string
	err := b.do(ctx, func(c *ftp.ServerConn) error {
		var err error
		home, err = c.CurrentDir()
		return err
	})
	if err != nil {
		b.close()
		return nil, err
	}
	if !path.IsAbs(home) || strings.ContainsAny(home, "\r\n\x00") {
		home = "/"
	}
	return &FS{ftp: b, home: path.Clean(home)}, nil
}

func (b *ftpBackend) close() {
	b.closeFn()
	if b.listing != nil {
		b.listing.close()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, s := range b.idle {
		s.abort()
	}
	b.idle = nil
}

type ftpSession struct {
	b       *ftpBackend
	client  *ftp.ServerConn
	ctx     context.Context
	lastUse time.Time
	mu      sync.Mutex
	control net.Conn
	data    net.Conn
}

func (s *ftpSession) abort() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.control != nil {
		s.control.Close()
	}
	if s.data != nil {
		s.data.Close()
	}
}

// The FTP library requires a TCP peer address. A proxy may return an SSH
// channel instead. All passive data connections still use the same proxy.
type ftpSocket struct{ net.Conn }

func (c ftpSocket) RemoteAddr() net.Addr {
	if addr, ok := c.Conn.RemoteAddr().(*net.TCPAddr); ok && addr != nil {
		return addr
	}
	return &net.TCPAddr{IP: net.IPv4zero}
}

func (c ftpSocket) Read(p []byte) (int, error) {
	_ = c.SetReadDeadline(time.Now().Add(60 * time.Second))
	return c.Conn.Read(p)
}

func (c ftpSocket) Write(p []byte) (int, error) {
	_ = c.SetWriteDeadline(time.Now().Add(60 * time.Second))
	return c.Conn.Write(p)
}

func (s *ftpSession) dial(network, address string) (net.Conn, error) {
	data := s.control != nil
	dial := s.b.conf.DialContext
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	} else if data {
		_, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		address = net.JoinHostPort(s.b.conf.Host, port)
	}
	ctx, cancel := context.WithTimeout(s.ctx, 15*time.Second)
	defer cancel()
	raw, err := dial(ctx, network, address)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		raw.Close()
		return nil, s.ctx.Err()
	}
	if data {
		s.data = raw
	} else {
		s.control = raw
	}
	socket := ftpSocket{raw}
	// A custom DialFunc replaces the library's implicit TLS and data TLS.
	// In explicit mode the library handles only the control AUTH upgrade.
	if s.b.tls != nil && (data || s.b.conf.TLS == "implicit") {
		return tls.Client(socket, s.b.tls), nil
	}
	return socket, nil
}

func (s *ftpSession) connect() error {
	opts := []ftp.DialOption{ftp.DialWithDialFunc(s.dial)}
	if s.b.listing == nil {
		opts = append(opts, ftp.DialWithDisabledMLSD(true))
	}
	switch s.b.conf.TLS {
	case "implicit":
		opts = append(opts, ftp.DialWithTLS(s.b.tls))
	case "explicit":
		opts = append(opts, ftp.DialWithExplicitTLS(s.b.tls))
	}
	c, err := ftp.Dial(s.b.addr, opts...)
	if err != nil {
		return err
	}
	s.client = c
	return c.Login(s.b.conf.User, s.b.conf.Password)
}

func (b *ftpBackend) lease(ctx context.Context) (*ftp.ServerConn, func(bool), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	b.mu.Lock()
	if b.ctx.Err() != nil {
		b.mu.Unlock()
		return nil, nil, fs.ErrClosed
	}
	s := &ftpSession{b: b}
	if n := len(b.idle); n > 0 {
		s = b.idle[n-1]
		b.idle = b.idle[:n-1]
	}
	b.mu.Unlock()
	op, cancel := context.WithCancel(ctx)
	s.ctx = op
	stopClosing := context.AfterFunc(b.ctx, cancel)
	stopAbort := context.AfterFunc(op, s.abort)
	release := func(reuse bool) {
		stopClosing()
		idle := stopAbort()
		cancel()
		b.mu.Lock()
		defer b.mu.Unlock()
		if reuse && idle && b.ctx.Err() == nil && len(b.idle) < 2 {
			s.lastUse = time.Now()
			b.idle = append(b.idle, s)
			return
		}
		s.abort()
	}
	if s.client == nil {
		if err := s.connect(); err != nil {
			release(false)
			return nil, nil, err
		}
	} else if time.Since(s.lastUse) > 20*time.Second {
		if err := s.client.NoOp(); err != nil {
			release(false)
			return b.lease(ctx)
		}
	}
	return s.client, release, nil
}

func (b *ftpBackend) do(ctx context.Context, op func(*ftp.ServerConn) error) error {
	c, release, err := b.lease(ctx)
	if err != nil {
		return err
	}
	err = op(c)
	release(err == nil)
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func ftpEntry(p string, e *ftp.Entry) Entry {
	out := Entry{
		Name: path.Base(p), Path: p, Size: int64(e.Size), Target: e.Target,
		Dir: e.Type == ftp.EntryTypeFolder, Link: e.Type == ftp.EntryTypeLink,
	}
	if !e.Time.IsZero() {
		out.Modified = e.Time.Unix()
	}
	return out
}

func (b *ftpBackend) list(ctx context.Context, p string) ([]Entry, error) {
	out := make([]Entry, 0)
	err := b.do(ctx, func(c *ftp.ServerConn) error {
		entries, err := c.List(p)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.Name == "." || e.Name == ".." {
				continue
			}
			if !safeName(e.Name) || strings.ContainsAny(e.Name, "\r\n") {
				return fmt.Errorf("FTP 返回无效名称 %q", e.Name)
			}
			out = append(out, ftpEntry(path.Join(p, e.Name), e))
		}
		return nil
	})
	return out, err
}

func (b *ftpBackend) stat(ctx context.Context, p string) (Entry, error) {
	if p == "/" {
		return Entry{Name: "/", Path: "/", Dir: true}, nil
	}
	var entry *ftp.Entry
	err := b.do(ctx, func(c *ftp.ServerConn) error {
		if c.IsTimePreciseInList() {
			if e, err := c.GetEntry(p); err == nil {
				entry = e
				return nil
			}
		}
		entries, err := c.List(path.Dir(p))
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.Name == path.Base(p) {
				entry = e
				return nil
			}
		}
		// LIST may omit hidden files.
		if strings.HasPrefix(path.Base(p), ".") {
			if size, err := c.FileSize(p); err == nil && size >= 0 {
				entry = &ftp.Entry{Size: uint64(size), Name: path.Base(p)}
			}
		}
		return nil
	})
	if err != nil {
		return Entry{}, err
	}
	if entry == nil {
		return Entry{}, &fs.PathError{Op: "stat", Path: p, Err: fs.ErrNotExist}
	}
	return ftpEntry(p, entry), nil
}

// A directory may be entered recursively only if a conventional listing of
// its parent also identifies a directory. An unrecognized entry fails closed.
func (b *ftpBackend) checkDir(ctx context.Context, p string) error {
	if p == "/" {
		return nil
	}
	return b.listing.do(ctx, func(c *ftp.ServerConn) error {
		dir := path.Dir(p)
		if strings.HasPrefix(path.Base(p), ".") {
			dir = "-a " + dir
		}
		list, err := c.List(dir)
		if err != nil {
			return fmt.Errorf("FTP 无法用 LIST 检查目录 %s: %w", p, err)
		}
		for _, e := range list {
			if e.Name == path.Base(p) {
				if e.Type == ftp.EntryTypeFolder {
					return nil
				}
				break
			}
		}
		return fmt.Errorf("FTP 无法确认 %s 是普通目录，请检查符号链接", p)
	})
}

func (b *ftpBackend) mkdir(ctx context.Context, p string) error {
	return b.do(ctx, func(c *ftp.ServerConn) error { return c.MakeDir(p) })
}

func (b *ftpBackend) remove(ctx context.Context, p string, dir bool) error {
	return b.do(ctx, func(c *ftp.ServerConn) error {
		if dir {
			return c.RemoveDir(p)
		}
		return c.Delete(p)
	})
}

func (b *ftpBackend) rename(ctx context.Context, from, to string) error {
	return b.do(ctx, func(c *ftp.ServerConn) error { return c.Rename(from, to) })
}

func (b *ftpBackend) setTime(ctx context.Context, p string, t time.Time) error {
	return b.do(ctx, func(c *ftp.ServerConn) error {
		if c.IsSetTimeSupported() {
			return c.SetTime(p, t)
		}
		return nil
	})
}

type ftpReader struct {
	*ftp.Response
	release func(bool)
	once    sync.Once
}

func (r *ftpReader) Close() (err error) {
	r.once.Do(func() {
		err = r.Response.Close()
		r.release(err == nil)
	})
	return err
}

func (b *ftpBackend) open(ctx context.Context, p string, offset int64) (io.ReadCloser, error) {
	c, release, err := b.lease(ctx)
	if err != nil {
		return nil, err
	}
	r, err := c.RetrFrom(p, uint64(offset))
	if err != nil {
		release(false)
		return nil, err
	}
	return &ftpReader{Response: r, release: release}, nil
}

func (b *ftpBackend) store(ctx context.Context, p string, r io.Reader, offset int64) error {
	return b.do(ctx, func(c *ftp.ServerConn) error {
		return c.StorFrom(p, r, uint64(offset))
	})
}

// SITE is outside the library's API. Use a separate authenticated control
// connection and never splice commands into a pooled or encrypted stream.
func (b *ftpBackend) chmod(ctx context.Context, p string, mode uint32) error {
	op, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	stopClosing := context.AfterFunc(b.ctx, cancel)
	defer stopClosing()
	s := &ftpSession{b: b, ctx: op}
	stop := context.AfterFunc(op, s.abort)
	defer stop()
	conn, err := s.dial("tcp", b.addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	control := textproto.NewConn(conn)
	cmd := func(expected int, format string, args ...any) (int, error) {
		if _, err := control.Cmd(format, args...); err != nil {
			return 0, err
		}
		code, _, err := control.ReadResponse(expected)
		return code, err
	}
	if _, _, err := control.ReadResponse(220); err != nil {
		return err
	}
	if b.conf.TLS == "explicit" {
		if _, err := cmd(234, "AUTH TLS"); err != nil {
			return err
		}
		control = textproto.NewConn(tls.Client(conn, b.tls))
	}
	code, err := cmd(-1, "USER %s", b.conf.User)
	if err != nil {
		return err
	}
	if code == 331 {
		code, err = cmd(230, "PASS %s", b.conf.Password)
	}
	if err != nil || code != 230 {
		return errors.New("FTP 权限修改会话登录失败")
	}
	_, err = cmd(2, "SITE CHMOD %03o %s", mode, p)
	return err
}

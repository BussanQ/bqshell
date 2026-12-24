// Package transport opens one independent terminal or file-only connection.
// A Session owns its TCP connections, optional jump hosts and port forwards.
package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/transform"
)

// Config may be saved as a connection profile. Inject secrets only at dial time.
// A jump host can have its own key, user, proxy, and jump host.
type Config struct {
	Protocol     string  `json:"protocol"`
	Host         string  `json:"host,omitempty"`
	Port         int     `json:"port,omitempty"`
	User         string  `json:"user,omitempty"`
	Auth         string  `json:"auth,omitempty"`
	KeyPath      string  `json:"keyPath,omitempty"`
	Password     string  `json:"-"`
	Passphrase   string  `json:"-"`
	AgentForward bool    `json:"agentForward,omitempty"`
	Proxy        *Proxy  `json:"proxy,omitempty"`
	Jump         *Config `json:"jump,omitempty"`
	Timeout      int     `json:"timeout,omitempty"`   // Connection setup timeout in seconds.
	KeepAlive    int     `json:"keepAlive,omitempty"` // SSH probe interval in seconds, 0 disables probes.
	Cols         int     `json:"cols,omitempty"`
	Rows         int     `json:"rows,omitempty"`
	Term         string  `json:"term,omitempty"`
	Encoding     string  `json:"encoding,omitempty"`
	Locale       string  `json:"locale,omitempty"`
	Erase        uint32  `json:"-"` // PTY VERASE when Backspace sends a single byte.
	Shell        string  `json:"shell,omitempty"`
	Dir          string  `json:"dir,omitempty"`
	Device       string  `json:"device,omitempty"`
	BaudRate     int     `json:"baudRate,omitempty"`
	DataBits     int     `json:"dataBits,omitempty"`
	StopBits     int     `json:"stopBits,omitempty"`
	Parity       string  `json:"parity,omitempty"`
}

type Proxy struct {
	Type     string `json:"type"` // http (CONNECT) or socks5
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user,omitempty"`
	Password string `json:"-"`
}

type Callbacks struct {
	HostKey     ssh.HostKeyCallback
	JumpHostKey ssh.HostKeyCallback // Optional verifier for jumps, defaults to HostKey.
	Challenge   ssh.KeyboardInteractiveChallenge
	// LoginSecret is reserved for client-generated login prompts. Server
	// challenges (including OTPs) must always go through Challenge.
	LoginSecret func(user, host string, port int, label string, primary bool) (string, error)
	Banner      ssh.BannerCallback
}

type endpoint struct {
	in     io.Reader
	out    io.Writer
	resize func(int, int) error
	close  func() error
	client *ssh.Client
}

type Session struct {
	endpoint
	ctx       context.Context
	cancel    context.CancelFunc
	closeOnce sync.Once
	closeErr  error
	writeMu   sync.Mutex
	probe     chan struct{}
	forwardMu sync.Mutex
	forwards  map[string]*forwarder
}

func dimensions(cols, rows int) error {
	if cols < 1 || rows < 1 || cols > 65535 || rows > 65535 {
		return fmt.Errorf("终端尺寸无效 %d × %d", cols, rows)
	}
	return nil
}

func terminalCodec(name string) (encoding.Encoding, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	switch name {
	case "", "raw", "utf8", "utf-8":
		// Preserve bytes, including incomplete UTF-8 and binary transfers.
		return nil, nil
	case "utf-16", "utf-16le", "utf-16be", "replacement":
		return nil, fmt.Errorf("不支持的终端编码 %q", name)
	}
	codec, err := htmlindex.Get(name)
	if err != nil {
		return nil, fmt.Errorf("未知的终端编码 %q", name)
	}
	return codec, nil
}

// Dial opens a PTY (local), SSH shell (ssh), SSH transport without a shell
// (sftp), Telnet or serial port. Cancel ctx to abort setup or close the session.
func Dial(ctx context.Context, c Config, callbacks Callbacks) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.Cols == 0 {
		c.Cols = 100
	}
	if c.Rows == 0 {
		c.Rows = 30
	}
	if err := dimensions(c.Cols, c.Rows); err != nil {
		return nil, err
	}
	if c.Term == "" {
		c.Term = "xterm-256color"
	}
	switch c.Locale {
	case "", "C.UTF-8", "zh_CN.UTF-8", "en_US.UTF-8":
	default:
		return nil, errors.New("不支持的终端区域设置")
	}
	if len(c.Term) > 128 || strings.ContainsAny(c.Term, "\x00\r\n") {
		return nil, errors.New("终端类型无效")
	}
	if c.Timeout == 0 {
		c.Timeout = 30
	}
	if c.Timeout < 0 || c.Timeout > 86400 || c.KeepAlive < 0 || c.KeepAlive > 86400 {
		return nil, errors.New("连接超时和保活间隔应在 0 到 86400 秒之间")
	}
	codec, err := terminalCodec(c.Encoding)
	if err != nil {
		return nil, err
	}
	setup, stop := context.WithTimeout(ctx, time.Duration(c.Timeout)*time.Second)
	defer stop()
	var ep endpoint
	switch strings.ToLower(c.Protocol) {
	case "local":
		ep, err = openLocal(c)
	case "ssh", "sftp":
		ep, err = openSSH(setup, c, callbacks)
	case "telnet":
		ep, err = openTelnet(setup, c, callbacks)
	case "serial":
		ep, err = openSerial(c)
	default:
		return nil, fmt.Errorf("不支持的终端协议 %q", c.Protocol)
	}
	if err != nil {
		if setup.Err() != nil {
			return nil, setup.Err()
		}
		return nil, err
	}
	if err := setup.Err(); err != nil {
		ep.close()
		return nil, err
	}
	if codec != nil {
		ep.in = transform.NewReader(ep.in, codec.NewDecoder())
		ep.out = transform.NewWriter(ep.out, encoding.ReplaceUnsupported(codec.NewEncoder()))
	}
	life, cancel := context.WithCancel(ctx)
	s := &Session{
		endpoint: ep, ctx: life, cancel: cancel, probe: make(chan struct{}, 1),
		forwards: make(map[string]*forwarder),
	}
	context.AfterFunc(life, func() { s.Close() })
	if ep.client != nil && c.KeepAlive > 0 {
		go s.keepAlive(time.Duration(c.KeepAlive) * time.Second)
	}
	return s, nil
}

// Read has a single consumer. On sftp sessions it waits for disconnection.
func (s *Session) Read(p []byte) (int, error) { return s.in.Read(p) }

func (s *Session) Write(p []byte) (int, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.ctx.Err() != nil {
		return 0, net.ErrClosed
	}
	return s.out.Write(p)
}

func (s *Session) Resize(cols, rows int) error {
	if err := dimensions(cols, rows); err != nil {
		return err
	}
	if s.ctx.Err() != nil {
		return net.ErrClosed
	}
	if s.resize == nil {
		return nil
	}
	return s.resize(cols, rows)
}

// SSH returns the shared client for SFTP, monitoring, etc. The Session owns it.
func (s *Session) SSH() *ssh.Client { return s.client }

func (s *Session) Close() error {
	s.closeOnce.Do(func() {
		s.cancel()
		// Break blocked SSH requests before closing remote listeners.
		s.closeErr = s.close()
		s.stopForwards()
	})
	return s.closeErr
}

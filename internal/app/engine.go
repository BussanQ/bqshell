// Package app is the typed boundary between the desktop and the Go modules.
// A request never listens on a TCP port. Each window uses its own native bridge.
package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"bqshell/internal/files"
	"bqshell/internal/monitor"
	"bqshell/internal/transport"
	"bqshell/internal/workspace"
	"golang.org/x/crypto/ssh"
)

type Engine struct {
	store     *workspace.Store
	local     *files.FS
	preview   *monitor.Monitor
	notify    func(string, any)
	mu        sync.Mutex
	sessions  map[string]*session
	pending   map[string]context.CancelFunc
	questions map[string]chan answer
	closed    bool
	transfers *queue
	mappings  transport.Mappings
	drafts    map[string]string
}

type session struct {
	id       string
	protocol string
	ctx      context.Context
	cancel   context.CancelFunc
	term     *transport.Session
	mon      *monitor.Monitor
	fileMu   sync.Mutex
	fs       *files.FS
	readMu   sync.Mutex
	logMu    sync.Mutex
	log      *os.File
}

type prompt struct {
	ID          string          `json:"id"`
	Session     string          `json:"session"`
	Type        string          `json:"type"`
	Host        *workspace.Host `json:"host,omitempty"`
	User        string          `json:"user,omitempty"`
	Instruction string          `json:"instruction,omitempty"`
	Prompts     []string        `json:"prompts,omitempty"`
	Echo        []bool          `json:"echo,omitempty"`
	CanStore    bool            `json:"canStore,omitempty"`
}

type answer struct {
	ID       string   `json:"id"`
	OK       bool     `json:"ok"`
	Remember bool     `json:"remember"`
	Values   []string `json:"values"`
}

func New(store *workspace.Store, notify func(string, any)) *Engine {
	return &Engine{store: store, local: files.Local(), preview: monitor.New(nil), notify: notify, sessions: make(map[string]*session), pending: make(map[string]context.CancelFunc), questions: make(map[string]chan answer), transfers: newQueue()}
}

func (e *Engine) ask(ctx context.Context, p prompt) (answer, error) {
	p.ID = rand.Text()
	ch := make(chan answer, 1)
	e.mu.Lock()
	e.questions[p.ID] = ch
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.questions, p.ID)
		e.mu.Unlock()
		e.notify("dismiss", p.ID)
	}()
	e.notify("prompt", p)
	select {
	case a := <-ch:
		if !a.OK {
			return a, errors.New("已取消认证")
		}
		return a, nil
	case <-ctx.Done():
		return answer{}, ctx.Err()
	}
}

func (e *Engine) callbacks(ctx context.Context, id string, profile workspace.Profile) transport.Callbacks {
	verify := func(p workspace.Profile) ssh.HostKeyCallback {
		return func(addr string, _ net.Addr, key ssh.PublicKey) error {
			h := workspace.Host{Address: strings.ToLower(addr), Algorithm: key.Type(), Fingerprint: ssh.FingerprintSHA256(key)}
			return e.store.VerifyProfile(p, h, func() (bool, error) {
				a, err := e.ask(ctx, prompt{Session: id, Type: "host", Host: &h})
				return a.Remember, err
			})
		}
	}
	return transport.Callbacks{
		HostKey:     verify(profile),
		JumpHostKey: verify(workspace.Profile{}),
		Challenge: func(user, instruction string, prompts []string, echo []bool) ([]string, error) {
			a, err := e.ask(ctx, prompt{Session: id, Type: "auth", User: user, Instruction: instruction, Prompts: prompts, Echo: echo})
			return a.Values, err
		},
		LoginSecret: func(user, host string, port int, label string, primary bool) (string, error) {
			target := net.JoinHostPort(host, fmt.Sprint(port))
			if !primary {
				target = "跳板机 · " + target
			}
			a, err := e.ask(ctx, prompt{Session: id, Type: "auth", User: user, Instruction: target, Prompts: []string{label}, Echo: []bool{false}, CanStore: primary})
			if err != nil {
				return "", err
			}
			if len(a.Values) != 1 {
				return "", errors.New("未输入认证信息")
			}
			return a.Values[0], nil
		},
		Banner: func(msg string) error { e.notify("banner", map[string]string{"session": id, "text": msg}); return nil },
	}
}

func (e *Engine) open(r request) (any, error) {
	p := r.Profile
	id := r.Session
	if id == "" || id == "local" {
		return nil, errors.New("无效的会话编号")
	}
	e.mu.Lock()
	if e.closed || e.pending[id] != nil || e.sessions[id] != nil {
		e.mu.Unlock()
		return nil, errors.New("重复或已关闭的会话")
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.pending[id] = cancel
	e.mu.Unlock()
	s := &session{id: id, protocol: p.Protocol, ctx: ctx, cancel: cancel}
	owned := true
	defer func() {
		if owned {
			s.close()
			e.mu.Lock()
			delete(e.pending, id)
			e.mu.Unlock()
		}
	}()
	c, err := e.store.Resolve(p, r.Password)
	if err != nil {
		return nil, err
	}
	c.Cols, c.Rows = r.Cols, r.Rows
	c.Erase = map[string]uint32{"bs": 8, "del": 127}[p.Backspace]
	for hop := &c; hop != nil; hop = hop.Jump {
		proxy := hop.Proxy
		if proxy == nil || proxy.User == "" || proxy.Password != "" {
			continue
		}
		a, err := e.ask(ctx, prompt{Session: id, Type: "auth", User: proxy.User, Instruction: fmt.Sprintf("代理 %s · %s:%d", proxy.Type, proxy.Host, proxy.Port), Prompts: []string{"代理密码"}, Echo: []bool{false}})
		if err != nil {
			return nil, err
		}
		if len(a.Values) != 1 {
			return nil, errors.New("未输入代理密码")
		}
		proxy.Password = a.Values[0]
	}
	var warnings []string
	if p.Protocol == "ftp" {
		if c.Jump != nil {
			return nil, errors.New("FTP 连接不支持 SSH 跳板机")
		}
		conf := files.FTPConfig{Host: c.Host, Port: c.Port, User: c.User, Password: c.Password, TLS: p.TLS}
		if conf.User != "" && conf.User != "anonymous" && conf.Password == "" {
			a, err := e.ask(ctx, prompt{Session: id, Type: "auth", User: c.User, Instruction: c.Host, Prompts: []string{"FTP 密码"}, Echo: []bool{false}, CanStore: true})
			if err != nil {
				return nil, err
			}
			if len(a.Values) != 1 {
				return nil, errors.New("未输入密码")
			}
			conf.Password = a.Values[0]
		}
		if c.Proxy != nil {
			conf.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
				return transport.DialProxy(ctx, c.Proxy, network, address)
			}
		}
		timeout := c.Timeout
		if timeout <= 0 {
			timeout = 60
		}
		dialCtx, stop := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
		s.fs, err = files.FTP(dialCtx, conf)
		stop()
		if err != nil {
			return nil, err
		}
	} else {
		s.term, err = transport.Dial(ctx, c, e.callbacks(ctx, id, p))
		if err != nil {
			return nil, err
		}
		if c.Protocol == "local" || s.term.SSH() != nil && !p.NoExec {
			s.mon = monitor.New(s.term.SSH())
		}
		if c.Protocol == "sftp" {
			s.fs, err = files.SFTP(s.term.SSH())
			if err != nil {
				return nil, err
			}
		}
		if s.term.SSH() != nil {
			for _, rule := range p.Rules {
				if !rule.Enabled {
					continue
				}
				if _, err = s.term.StartForward(rule.Forward); err != nil {
					warnings = append(warnings, "隧道 "+rule.Name+" 未启动 · "+err.Error())
				}
			}
		}
		if p.Log && c.Protocol != "sftp" {
			if _, err = s.record(e.store.Dir, true); err != nil {
				warnings = append(warnings, err.Error())
			}
		}
	}
	e.mu.Lock()
	if e.closed || ctx.Err() != nil {
		e.mu.Unlock()
		return nil, context.Canceled
	}
	delete(e.pending, id)
	e.sessions[id] = s
	owned = false
	e.mu.Unlock()
	return map[string]any{"monitor": s.mon != nil, "log": s.log != nil, "warnings": warnings}, nil
}

func (s *session) record(root string, on bool) (string, error) {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	if !on {
		if s.log == nil {
			return "", nil
		}
		f := s.log
		s.log = nil
		return f.Name(), f.Close()
	}
	if s.ctx.Err() != nil {
		return "", s.ctx.Err()
	}
	if s.log != nil {
		return s.log.Name(), nil
	}
	dir := filepath.Join(root, "logs")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, time.Now().Format("2006-01-02_15-04-05")+"-*.log")
	if err != nil {
		return "", err
	}
	s.log = f
	return f.Name(), nil
}

func (s *session) read() (any, error) {
	s.readMu.Lock()
	defer s.readMu.Unlock()
	// The renderer asks for the next block after xterm consumed the last one.
	// This bounds in-flight terminal output even when a tab is hidden.
	buf := make([]byte, 64<<10)
	n, err := s.term.Read(buf)
	if n > 0 {
		s.logMu.Lock()
		var warning string
		if s.log != nil {
			if _, e := s.log.Write(buf[:n]); e != nil {
				warning = e.Error()
				s.log.Close()
				s.log = nil
			}
		}
		s.logMu.Unlock()
		return map[string]any{"bytes": buf[:n], "warning": warning}, nil
	}
	if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) || s.ctx.Err() != nil {
		return map[string]bool{"eof": true}, nil
	}
	if err != nil {
		return nil, err
	}
	return map[string]string{"bytes": ""}, nil
}

func (s *session) close() {
	s.cancel()
	if s.term != nil {
		_ = s.term.Close()
	}
	s.fileMu.Lock()
	if s.fs != nil {
		_ = s.fs.Close()
	}
	s.fileMu.Unlock()
	_, _ = s.record("", false)
}

func (e *Engine) disconnect(id string) {
	e.mu.Lock()
	if cancel := e.pending[id]; cancel != nil {
		cancel()
	}
	s := e.sessions[id]
	delete(e.sessions, id)
	e.mu.Unlock()
	if s != nil {
		s.close()
	}
}

func (e *Engine) Close() {
	e.mu.Lock()
	e.closed = true
	drafts := e.drafts
	e.drafts = nil
	for _, cancel := range e.pending {
		cancel()
	}
	old := e.sessions
	e.sessions = make(map[string]*session)
	e.mu.Unlock()
	for _, file := range drafts {
		_ = removeDraft(file)
	}
	var wg sync.WaitGroup
	// Cancel jobs and close their network transports together. An outstanding
	// network read may not return until the SSH client is closed.
	wg.Go(e.transfers.close)
	wg.Go(e.mappings.Close)
	for _, s := range old {
		wg.Go(s.close)
	}
	wg.Wait()
}

func (e *Engine) get(id string) (*session, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.sessions[id]
	if s == nil || s.ctx.Err() != nil {
		return nil, errors.New("会话未连接")
	}
	return s, nil
}

func (e *Engine) fileSystem(id string) (*files.FS, context.Context, error) {
	if id == "local" {
		return e.local, context.Background(), nil
	}
	s, err := e.get(id)
	if err != nil {
		return nil, nil, err
	}
	if s.protocol == "local" {
		return e.local, s.ctx, nil
	}
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	if s.fs == nil {
		if s.term == nil || s.term.SSH() == nil {
			return nil, nil, errors.New("当前会话不支持文件传输")
		}
		s.fs, err = files.SFTP(s.term.SSH())
		if err != nil {
			return nil, nil, fmt.Errorf("启动 SFTP 失败: %w", err)
		}
	}
	return s.fs, s.ctx, nil
}

package transport

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Mapping runs independently of a terminal. It binds only on the local
// machine, and dials one fixed destination per accepted client.
type Mapping struct {
	ID        string `json:"id"`
	LocalPort int    `json:"localPort"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	ProxyID   string `json:"proxyId"`
}

type MappingStatus struct {
	Mapping
	Listen string `json:"listen"`
	Active int    `json:"active"`
	Error  string `json:"error"`
}

type runningMapping struct {
	state  MappingStatus
	ln     net.Listener
	cancel context.CancelFunc
	done   chan struct{}
}

// The zero value has no listeners. Close terminates existing relays and
// prevents a late start request from resurrecting them during shutdown.
type Mappings struct {
	mu     sync.Mutex
	live   map[string]*runningMapping
	closed bool
}

func (m *Mappings) List() []MappingStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]MappingStatus, 0, len(m.live))
	for _, r := range m.live {
		out = append(out, r.state)
	}
	return out
}

func (m *Mappings) Start(rule Mapping, proxy *Proxy) (MappingStatus, error) {
	var status MappingStatus
	target, err := address(rule.Host, rule.Port)
	if err != nil {
		return status, err
	}
	if rule.LocalPort < 0 || rule.LocalPort > 65535 || rule.ID == "" {
		return status, errors.New("请指定有效的映射和本地端口")
	}
	if (proxy == nil) != (rule.ProxyID == "") || proxy != nil && proxy.Type == "" {
		return status, errors.New("请检查映射的代理设置")
	}
	if proxy != nil {
		if _, err = address(proxy.Host, proxy.Port); err != nil {
			return status, err
		}
		snapshot := *proxy
		proxy = &snapshot
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return status, net.ErrClosed
	}
	if m.live == nil {
		m.live = make(map[string]*runningMapping)
	}
	if m.live[rule.ID] != nil {
		return status, errors.New("该映射已启动")
	}
	ln, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(rule.LocalPort)))
	if err != nil {
		return status, err
	}
	host, port := rule.Host, rule.Port
	if proxy != nil {
		host, port = proxy.Host, proxy.Port
	}
	host = strings.Trim(strings.TrimSpace(host), "[]")
	ip := net.ParseIP(host)
	if ln.Addr().(*net.TCPAddr).Port == port && (ip.IsLoopback() || ip.IsUnspecified() || strings.EqualFold(host, "localhost")) {
		ln.Close()
		return status, errors.New("目标或代理不能指向映射自身")
	}
	ctx, cancel := context.WithCancel(context.Background())
	status = MappingStatus{Mapping: rule, Listen: ln.Addr().String()}
	r := &runningMapping{state: status, ln: ln, cancel: cancel, done: make(chan struct{})}
	m.live[rule.ID] = r
	go m.serve(ctx, r, target, proxy)
	return status, nil
}

func (m *Mappings) serve(ctx context.Context, r *runningMapping, target string, proxy *Proxy) {
	var wg sync.WaitGroup
	defer close(r.done)
	defer wg.Wait()
	for {
		incoming, err := r.ln.Accept()
		if err != nil {
			r.cancel()
			r.ln.Close()
			m.mu.Lock()
			if m.live[r.state.ID] == r {
				delete(m.live, r.state.ID)
			}
			m.mu.Unlock()
			return
		}
		m.mu.Lock()
		if r.state.Active >= 128 {
			m.mu.Unlock()
			incoming.Close()
			continue
		}
		r.state.Active++
		m.mu.Unlock()
		wg.Go(func() {
			defer func() {
				incoming.Close()
				m.mu.Lock()
				r.state.Active--
				m.mu.Unlock()
			}()
			stop := context.AfterFunc(ctx, func() { incoming.Close() })
			defer stop()
			dial, cancel := context.WithTimeout(ctx, 20*time.Second)
			conn, err := DialProxy(dial, proxy, "tcp", target)
			cancel()
			m.mu.Lock()
			r.state.Error = ""
			if err != nil {
				r.state.Error = err.Error()
			}
			m.mu.Unlock()
			if err != nil {
				return
			}
			defer conn.Close()
			stopTarget := context.AfterFunc(ctx, func() { conn.Close() })
			defer stopTarget()
			bridgeStreams(incoming, conn)
		})
	}
}

func (r *runningMapping) stop() {
	r.cancel()
	r.ln.Close()
	<-r.done
}
func (m *Mappings) Stop(id string) error {
	m.mu.Lock()
	r := m.live[id]
	m.mu.Unlock()
	if r == nil {
		return errors.New("映射未运行")
	}
	r.stop()
	return nil
}
func (m *Mappings) Close() {
	m.mu.Lock()
	m.closed = true
	list := make([]*runningMapping, 0, len(m.live))
	for _, r := range m.live {
		list = append(list, r)
	}
	m.mu.Unlock()
	for _, r := range list {
		r.stop()
	}
}

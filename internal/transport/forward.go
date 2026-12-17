package transport

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Forward models SSH -L, -R and -D. A listen port of 0 requests an
// automatically assigned port, returned in StartForward's result.
type Forward struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Listen string `json:"listen"`
	Target string `json:"target,omitempty"`
}

type forwarder struct {
	Forward
	listener net.Listener
	ctx      context.Context
	cancel   context.CancelFunc
}

func (f *Forward) normalize() error {
	f.Type = strings.ToLower(f.Type)
	switch f.Type {
	case "local", "remote":
		target, err := targetAddress(f.Target)
		if err != nil {
			return err
		}
		f.Target = target
	case "dynamic":
		f.Target = ""
	default:
		return errors.New("未知的转发类型")
	}
	if !strings.Contains(f.Listen, ":") {
		f.Listen = ":" + f.Listen
	}
	host, port, err := net.SplitHostPort(f.Listen)
	if err != nil {
		return fmt.Errorf("监听地址应为 IP:端口: %w", err)
	}
	if host == "" || strings.EqualFold(host, "localhost") {
		host = "127.0.0.1"
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return errors.New("监听地址应为 IP 或 localhost")
	}
	if f.Type == "dynamic" && !ip.IsLoopback() {
		return errors.New("动态 SOCKS5 转发只允许监听回环地址")
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return errors.New("监听端口无效")
	}
	f.Listen = net.JoinHostPort(ip.String(), strconv.FormatUint(n, 10))
	if f.ID == "" {
		f.ID = rand.Text()
	}
	return nil
}

func (s *Session) StartForward(spec Forward) (Forward, error) {
	if s.client == nil {
		return Forward{}, errors.New("端口转发需要 SSH 连接")
	}
	if err := spec.normalize(); err != nil {
		return Forward{}, err
	}
	if s.ctx.Err() != nil {
		return Forward{}, net.ErrClosed
	}
	var listener net.Listener
	var err error
	if spec.Type == "remote" {
		listener, err = s.client.Listen("tcp", spec.Listen)
	} else {
		listener, err = (&net.ListenConfig{}).Listen(s.ctx, "tcp", spec.Listen)
	}
	if err != nil {
		return Forward{}, err
	}
	spec.Listen = listener.Addr().String()
	s.forwardMu.Lock()
	if s.ctx.Err() != nil || s.forwards[spec.ID] != nil {
		s.forwardMu.Unlock()
		listener.Close()
		if s.ctx.Err() != nil {
			return Forward{}, net.ErrClosed
		}
		return Forward{}, errors.New("该转发规则已经启动")
	}
	ctx, cancel := context.WithCancel(s.ctx)
	f := &forwarder{spec, listener, ctx, cancel}
	s.forwards[spec.ID] = f
	s.forwardMu.Unlock()
	go s.serveForward(f)
	return spec, nil
}

func (s *Session) Forwards() []Forward {
	s.forwardMu.Lock()
	defer s.forwardMu.Unlock()
	result := make([]Forward, 0, len(s.forwards))
	for _, f := range s.forwards {
		result = append(result, f.Forward)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Listen < result[j].Listen })
	return result
}

func (s *Session) StopForward(id string) error {
	s.forwardMu.Lock()
	f := s.forwards[id]
	delete(s.forwards, id)
	s.forwardMu.Unlock()
	if f == nil {
		return errors.New("转发规则未运行")
	}
	f.cancel()
	return f.listener.Close()
}

func (s *Session) stopForwards() {
	s.forwardMu.Lock()
	current := s.forwards
	s.forwards = nil
	s.forwardMu.Unlock()
	for _, f := range current {
		f.cancel()
		f.listener.Close()
	}
}

func (s *Session) serveForward(f *forwarder) {
	for {
		conn, err := f.listener.Accept()
		if err != nil {
			// The rule might already have been stopped and restarted.
			s.forwardMu.Lock()
			owned := s.forwards[f.ID] == f
			if owned {
				delete(s.forwards, f.ID)
			}
			s.forwardMu.Unlock()
			if owned {
				f.cancel()
				f.listener.Close()
			}
			return
		}
		go s.relay(f, conn)
	}
}

func (s *Session) relay(f *forwarder, a net.Conn) {
	defer a.Close()
	stopA := context.AfterFunc(f.ctx, func() { a.Close() })
	defer stopA()
	target := f.Target
	if f.Type == "dynamic" {
		a.SetDeadline(time.Now().Add(15 * time.Second))
		var err error
		target, err = socksDestination(a)
		if err != nil {
			return
		}
	}
	ctx, cancel := context.WithTimeout(f.ctx, 20*time.Second)
	var b net.Conn
	var err error
	if f.Type == "remote" {
		b, err = (&net.Dialer{}).DialContext(ctx, "tcp", target)
	} else {
		b, err = s.client.DialContext(ctx, "tcp", target)
	}
	cancel()
	if err != nil {
		if f.Type == "dynamic" {
			socksReply(a, 5)
		}
		return
	}
	defer b.Close()
	stopB := context.AfterFunc(f.ctx, func() { b.Close() })
	defer stopB()
	if f.Type == "dynamic" {
		a.SetDeadline(time.Now().Add(5 * time.Second))
		if socksReply(a, 0) != nil {
			return
		}
		a.SetDeadline(time.Time{})
	}
	bridgeStreams(a, b)
}

func bridgeStreams(a, b net.Conn) {
	// Preserve half-closes, so request/response protocols can read through
	// EOF on one side before producing the final reply on the other side.
	done := make(chan struct{})
	go func() {
		copyStream(b, a)
		close(done)
	}()
	copyStream(a, b)
	<-done
}

func copyStream(dst, src net.Conn) {
	_, err := io.Copy(dst, src)
	if closer, ok := dst.(interface{ CloseWrite() error }); ok && err == nil {
		closer.CloseWrite()
		return
	}
	dst.Close()
	src.Close()
}

// Dynamic forwards expose SOCKS5 CONNECT only, strictly on a loopback IP.
// Keep domain names intact for resolution by the SSH server.
func socksDestination(conn net.Conn) (string, error) {
	var buf [260]byte
	if _, err := io.ReadFull(conn, buf[:2]); err != nil {
		return "", err
	}
	if buf[0] != 5 || buf[1] == 0 {
		return "", errors.New("无效的 SOCKS5 握手")
	}
	methods := buf[:int(buf[1])]
	if _, err := io.ReadFull(conn, methods); err != nil {
		return "", err
	}
	found := false
	for _, method := range methods {
		found = found || method == 0
	}
	if !found {
		conn.Write([]byte{5, 255})
		return "", errors.New("SOCKS5 认证方式不受支持")
	}
	if _, err := conn.Write([]byte{5, 0}); err != nil {
		return "", err
	}
	if _, err := io.ReadFull(conn, buf[:4]); err != nil {
		return "", err
	}
	if buf[0] != 5 || buf[1] != 1 || buf[2] != 0 {
		socksReply(conn, 7)
		return "", errors.New("SOCKS5 仅支持 CONNECT")
	}
	addrType := buf[3]
	size := 0
	switch addrType {
	case 1:
		size = net.IPv4len
	case 4:
		size = net.IPv6len
	case 3:
		if _, err := io.ReadFull(conn, buf[:1]); err != nil {
			return "", err
		}
		size = int(buf[0])
	default:
		socksReply(conn, 8)
		return "", errors.New("SOCKS5 地址类型不受支持")
	}
	if _, err := io.ReadFull(conn, buf[:size+2]); err != nil {
		return "", err
	}
	host := string(buf[:size])
	if addrType != 3 {
		host = net.IP(buf[:size]).String()
	}
	target, err := address(host, int(binary.BigEndian.Uint16(buf[size:])))
	if err != nil {
		socksReply(conn, 8)
	}
	return target, err
}

func socksReply(conn net.Conn, code byte) error {
	_, err := conn.Write([]byte{5, code, 0, 1, 0, 0, 0, 0, 0, 0})
	return err
}

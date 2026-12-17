package transport

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/net/proxy"
)

// Accept bracketed and plain IPv6 literals. Hostnames must not introduce
// request-line or header delimiters into HTTP CONNECT requests.
func address(host string, port int) (string, error) {
	host = strings.TrimSpace(host)
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	if host == "" || strings.ContainsAny(host, "[]/?#@\\") ||
		strings.IndexFunc(host, func(r rune) bool { return r <= ' ' || r == 127 }) >= 0 {
		return "", errors.New("主机名无效")
	}
	if strings.Contains(host, ":") {
		if _, err := netip.ParseAddr(host); err != nil {
			return "", errors.New("无效的 IPv6 地址，请单独填写端口")
		}
	}
	if port < 1 || port > 65535 {
		return "", fmt.Errorf("无效的端口 %d", port)
	}
	return net.JoinHostPort(host, strconv.Itoa(port)), nil
}

func targetAddress(target string) (string, error) {
	host, port, err := net.SplitHostPort(target)
	if err != nil {
		return "", fmt.Errorf("目标地址应为 主机:端口: %w", err)
	}
	number, err := strconv.Atoi(port)
	if err != nil {
		return "", errors.New("目标端口无效")
	}
	return address(host, number)
}

// Every dial through a jump host creates an independent SSH connection.
// Closing the outermost transport unblocks requests on all nested channels.
type jumpConn struct {
	net.Conn
	parent io.Closer
}

func (c *jumpConn) Close() error {
	err := c.parent.Close()
	c.Conn.Close()
	return err
}

func dialTCP(ctx context.Context, c Config, target string, cb Callbacks, depth int) (net.Conn, error) {
	if c.Jump != nil {
		if depth >= 8 {
			return nil, errors.New("跳板机链过长，请检查是否循环引用")
		}
		jump := *c.Jump
		if jump.Protocol != "" && !strings.EqualFold(jump.Protocol, "ssh") {
			return nil, errors.New("跳板机必须使用 SSH")
		}
		// If both options are selected, connect to the jump host via the
		// proxy, then have that host open the destination channel.
		if c.Proxy != nil && c.Proxy.Type != "" {
			if jump.Proxy != nil && jump.Proxy.Type != "" {
				return nil, errors.New("目标与跳板机重复设置了代理")
			}
			jump.Proxy = c.Proxy
		}
		parent, err := dialSSH(ctx, jump, cb, depth+1)
		if err != nil {
			return nil, fmt.Errorf("跳板机 %s 连接失败: %w", jump.Host, err)
		}
		conn, err := parent.DialContext(ctx, "tcp", target)
		if err != nil {
			parent.Close()
			return nil, fmt.Errorf("跳板机连接目标失败: %w", err)
		}
		return &jumpConn{conn, parent}, nil
	}

	return DialProxy(ctx, c.Proxy, "tcp", target)
}

// DialProxy dials a TCP destination directly or through an HTTP CONNECT or
// SOCKS5 proxy. The context controls setup only, as with net.Dialer.DialContext.
// FTP clients should use this for both control and passive data connections.
func DialProxy(ctx context.Context, p *Proxy, network, target string) (net.Conn, error) {
	switch network {
	case "tcp", "tcp4", "tcp6":
	default:
		return nil, net.UnknownNetworkError(network)
	}
	target, err := targetAddress(target)
	if err != nil {
		return nil, err
	}
	var dialer net.Dialer
	if p == nil || p.Type == "" {
		return dialer.DialContext(ctx, network, target)
	}
	addr, err := address(p.Host, p.Port)
	if err != nil {
		return nil, fmt.Errorf("代理地址无效: %w", err)
	}
	switch strings.ToLower(p.Type) {
	case "socks5":
		var auth *proxy.Auth
		if p.User != "" {
			auth = &proxy.Auth{User: p.User, Password: p.Password}
		}
		// x/net's SOCKS wrapper exposes net.Conn but hides TCP CloseWrite.
		// Retain the underlying TCP socket for half-closed requests.
		var upstream tcpUpstream
		d, err := proxy.SOCKS5("tcp", addr, auth, &upstream)
		if err != nil {
			return nil, err
		}
		conn, err := d.(proxy.ContextDialer).DialContext(ctx, network, target)
		if err != nil {
			return nil, fmt.Errorf("SOCKS5 代理连接失败: %w", err)
		}
		return throughProxy(conn, upstream.socket), nil
	case "http", "connect":
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, fmt.Errorf("HTTP 代理连接失败: %w", err)
		}
		stop := context.AfterFunc(ctx, func() { conn.Close() })
		defer stop()
		tunnel, err := httpConnect(conn, p, target)
		if err != nil {
			conn.Close()
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("HTTP 代理连接失败: %w", err)
		}
		return throughProxy(tunnel, conn), nil
	default:
		return nil, fmt.Errorf("未知代理类型 %q", p.Type)
	}
}

type tcpUpstream struct {
	net.Dialer
	socket net.Conn
}

func (d *tcpUpstream) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	c, err := d.Dialer.DialContext(ctx, network, addr)
	d.socket = c
	return c, err
}

type writeCloser interface{ CloseWrite() error }
type tunnelConn struct {
	net.Conn
	writeCloser
}

func throughProxy(stream, socket net.Conn) net.Conn {
	if closer, ok := socket.(writeCloser); ok {
		return &tunnelConn{stream, closer}
	}
	return stream
}

// Preserve bytes that arrived with the HTTP response, e.g. an SSH banner.
type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(b []byte) (int, error) { return c.r.Read(b) }

func httpConnect(conn net.Conn, p *Proxy, target string) (net.Conn, error) {
	req := &http.Request{
		Method: http.MethodConnect, URL: &url.URL{Opaque: target},
		Host: target, Header: make(http.Header),
	}
	if p.User != "" {
		token := base64.StdEncoding.EncodeToString([]byte(p.User + ":" + p.Password))
		req.Header.Set("Proxy-Authorization", "Basic "+token)
	}
	if err := req.Write(conn); err != nil {
		return nil, err
	}
	limit := &io.LimitedReader{R: conn, N: 64 << 10}
	reader := bufio.NewReader(limit)
	response, err := http.ReadResponse(reader, req)
	if err != nil {
		return nil, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("CONNECT 返回 HTTP %d", response.StatusCode)
	}
	// A CONNECT success upgrades the stream immediately after the headers.
	// Do not drain an HTTP body: these bytes belong to the tunnel.
	limit.N = 1<<63 - 1
	return &bufferedConn{conn, reader}, nil
}

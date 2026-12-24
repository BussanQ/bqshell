package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// callback lets a canceled connection stop waiting for a modal prompt. A UI
// that opens a dialog should also dismiss it when the owning session ends.
func callback[T any](ctx context.Context, f func() (T, error)) (T, error) {
	var v T
	if err := ctx.Err(); err != nil {
		return v, err
	}
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	go func() {
		value, err := f()
		done <- result{value, err}
	}()
	select {
	case <-ctx.Done():
		return v, ctx.Err()
	case res := <-done:
		return res.value, res.err
	}
}

// Pin the accepted host key for subsequent rekeys on this same connection.
// The interactive setup context is only valid during the first key exchange.
func verifyHost(ctx context.Context, verify ssh.HostKeyCallback) ssh.HostKeyCallback {
	var pinned ssh.HostKeyCallback
	return func(host string, remote net.Addr, key ssh.PublicKey) error {
		if pinned != nil {
			return pinned(host, remote, key)
		}
		_, err := callback(ctx, func() (struct{}, error) {
			return struct{}{}, verify(host, remote, key)
		})
		if err == nil {
			pinned = ssh.FixedHostKey(key)
		}
		return err
	}
}

func authMethods(ctx context.Context, c Config, callbacks Callbacks, primary bool) ([]ssh.AuthMethod, func(), error) {
	challenge := callbacks.Challenge
	ask := func(user, instruction string, prompts []string, echo []bool) ([]string, error) {
		if challenge == nil {
			return nil, errors.New("需要交互式认证")
		}
		answers, err := callback(ctx, func() ([]string, error) {
			return challenge(user, instruction, prompts, echo)
		})
		if err != nil {
			return nil, err
		}
		if len(answers) != len(prompts) {
			return nil, errors.New("认证回答数量不匹配")
		}
		return answers, nil
	}
	secret := func(prompt string) (string, error) {
		if callbacks.LoginSecret != nil {
			return callback(ctx, func() (string, error) { return callbacks.LoginSecret(c.User, c.Host, c.Port, prompt, primary) })
		}
		answers, err := ask(c.User, c.Host, []string{prompt}, []bool{false})
		if err != nil {
			return "", err
		}
		return answers[0], nil
	}

	var methods []ssh.AuthMethod
	cleanup := func() {}
	if c.Auth == "" && c.KeyPath != "" {
		c.Auth = "key"
	}
	switch strings.ToLower(c.Auth) {
	case "", "password":
		if c.Password == "" && (challenge != nil || callbacks.LoginSecret != nil) {
			methods = append(methods, ssh.PasswordCallback(func() (string, error) {
				return secret("SSH 密码")
			}))
		} else {
			methods = append(methods, ssh.Password(c.Password))
		}
	case "key":
		signer, err := keySigner(c.KeyPath, c.Passphrase, secret)
		if err != nil {
			return nil, nil, fmt.Errorf("SSH 私钥错误: %w", err)
		}
		methods = append(methods, ssh.PublicKeys(signer))
	case "agent":
		socket := os.Getenv("SSH_AUTH_SOCK")
		if socket == "" {
			return nil, nil, errors.New("找不到本地 SSH agent，请检查 SSH_AUTH_SOCK")
		}
		conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
		if err != nil {
			return nil, nil, fmt.Errorf("连接 SSH agent 失败: %w", err)
		}
		stop := context.AfterFunc(ctx, func() { conn.Close() })
		cleanup = func() {
			stop()
			conn.Close()
		}
		methods = append(methods, ssh.PublicKeysCallback(agent.NewClient(conn).Signers))
	case "interactive":
		if challenge == nil {
			return nil, nil, errors.New("未提供交互式认证回调")
		}
	default:
		return nil, nil, fmt.Errorf("不支持的 SSH 认证方式 %q", c.Auth)
	}
	// Useful for MFA. Never replay the saved password as an OTP or as an
	// answer to arbitrary server questions.
	if challenge != nil {
		methods = append(methods, ssh.KeyboardInteractive(ask))
	}
	return methods, cleanup, nil
}

func keySigner(path, passphrase string, secret func(string) (string, error)) (ssh.Signer, error) {
	file, err := expandHome(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(file)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 4<<20 {
		return nil, errors.New("请选择有效的私钥文件")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	defer clear(data)
	signer, err := ssh.ParsePrivateKey(data)
	var missing *ssh.PassphraseMissingError
	if !errors.As(err, &missing) {
		return signer, err
	}
	if passphrase == "" {
		passphrase, err = secret("私钥口令")
		if err != nil {
			return nil, err
		}
	}
	return ssh.ParsePrivateKeyWithPassphrase(data, []byte(passphrase))
}

// SSHAddress uses the same host spelling and default port as the handshake.
func SSHAddress(host string, port int) (string, error) {
	if port == 0 {
		port = 22
	}
	return address(host, port)
}

func dialSSH(ctx context.Context, c Config, callbacks Callbacks, depth int) (*ssh.Client, error) {
	if depth > 0 && callbacks.JumpHostKey != nil {
		callbacks.HostKey = callbacks.JumpHostKey
	}
	if callbacks.HostKey == nil {
		return nil, errors.New("未提供 SSH 主机指纹验证回调")
	}
	if c.User == "" {
		return nil, errors.New("SSH 用户名不能为空")
	}
	if c.Port == 0 {
		c.Port = 22
	}
	addr, err := SSHAddress(c.Host, c.Port)
	if err != nil {
		return nil, err
	}
	auth, cleanup, err := authMethods(ctx, c, callbacks, depth == 0)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	conn, err := dialTCP(ctx, c, addr, callbacks, depth)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	cfg := &ssh.ClientConfig{
		User: c.User, Auth: auth, HostKeyCallback: verifyHost(ctx, callbacks.HostKey),
		BannerCallback: callbacks.Banner,
	}
	transport, channels, requests, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		return nil, err // NewClientConn closes conn on a failed handshake.
	}
	return ssh.NewClient(transport, channels, requests), nil
}

type fileOnly struct{ client *ssh.Client }

func (f fileOnly) Read([]byte) (int, error) {
	err := f.client.Wait()
	if err == nil {
		err = io.EOF
	}
	return 0, err
}

func (fileOnly) Write([]byte) (int, error) { return 0, errors.New("SFTP 会话不支持终端输入") }

func openSSH(ctx context.Context, c Config, cb Callbacks) (endpoint, error) {
	client, err := dialSSH(ctx, c, cb, 0)
	if err != nil {
		return endpoint{}, err
	}
	if strings.EqualFold(c.Protocol, "sftp") {
		stream := fileOnly{client}
		return endpoint{in: stream, out: stream, client: client, close: client.Close}, nil
	}
	stop := context.AfterFunc(ctx, func() { client.Close() })
	defer stop()
	ep, err := openShell(client, c)
	if err != nil {
		client.Close()
		return endpoint{}, err
	}
	return ep, nil
}

func openShell(client *ssh.Client, c Config) (endpoint, error) {
	session, err := client.NewSession()
	if err != nil {
		return endpoint{}, err
	}
	if c.AgentForward {
		if err := agent.ForwardToRemote(client, os.Getenv("SSH_AUTH_SOCK")); err != nil {
			return endpoint{}, fmt.Errorf("本地 SSH agent 不可用: %w", err)
		}
		if err := agent.RequestAgentForwarding(session); err != nil {
			return endpoint{}, fmt.Errorf("SSH agent 转发失败: %w", err)
		}
	}
	if c.Locale != "" {
		// Servers decide which locale variables to accept. A rejected
		// environment request must not prevent opening the PTY.
		_ = session.Setenv("LC_CTYPE", c.Locale)
	}
	modes := ssh.TerminalModes{}
	if c.Erase == 8 || c.Erase == 127 {
		modes[ssh.VERASE] = c.Erase
	}
	if err := session.RequestPty(c.Term, c.Rows, c.Cols, modes); err != nil {
		return endpoint{}, fmt.Errorf("SSH 终端分配失败: %w", err)
	}
	input, err := session.StdinPipe()
	if err != nil {
		return endpoint{}, err
	}
	reader, output := io.Pipe()
	session.Stdout, session.Stderr = output, output
	if err := session.Shell(); err != nil {
		reader.Close()
		output.Close()
		return endpoint{}, err
	}
	go func() { output.CloseWithError(session.Wait()) }()
	return endpoint{
		in: reader, out: input, client: client,
		resize: func(cols, rows int) error { return session.WindowChange(rows, cols) },
		close: func() error {
			reader.Close()
			return client.Close()
		},
	}, nil
}

// Ping measures a round trip over this SSH connection. An unsupported request
// still elicits a reply. Only one pending probe is allowed per client.
func (s *Session) Ping(ctx context.Context) (time.Duration, error) {
	if s.client == nil {
		return 0, errors.New("仅 SSH 会话支持延迟探测")
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if s.ctx.Err() != nil {
		return 0, net.ErrClosed
	}
	select {
	case <-s.ctx.Done():
		return 0, net.ErrClosed
	case <-ctx.Done():
		return 0, ctx.Err()
	case s.probe <- struct{}{}:
	}
	start := time.Now()
	done := make(chan error, 1)
	go func() {
		defer func() { <-s.probe }()
		_, _, err := s.client.SendRequest("keepalive@openssh.com", true, nil)
		done <- err
	}()
	select {
	case <-s.ctx.Done():
		return 0, net.ErrClosed
	case <-ctx.Done():
		return 0, ctx.Err()
	case err := <-done:
		return time.Since(start), err
	}
}

func (s *Session) keepAlive(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(s.ctx, max(5*time.Second, min(interval, 30*time.Second)))
			_, err := s.Ping(ctx)
			cancel()
			if err != nil {
				s.Close()
				return
			}
		}
	}
}

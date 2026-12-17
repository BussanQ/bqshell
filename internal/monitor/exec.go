package monitor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"golang.org/x/crypto/ssh"
)

// These commands return aggregate system information or process names only.
// Keep stdout bounded if a command is replaced or the target misbehaves.
// Discard overflow without blocking the channel's SSH window.
const maxOutput = 2 << 20

type output struct {
	buf      bytes.Buffer
	overflow bool
}

func (b *output) Write(p []byte) (int, error) {
	n := len(p)
	if n > maxOutput-b.buf.Len() {
		p = p[:maxOutput-b.buf.Len()]
		b.overflow = true
	}
	_, _ = b.buf.Write(p)
	return n, nil
}

func (b *output) result(err error) (string, error) {
	if b.overflow {
		return "", errors.New("监控命令输出超过 2 MiB 限制")
	}
	if err != nil {
		return "", fmt.Errorf("监控命令执行失败: %w", err)
	}
	return b.buf.String(), nil
}

func local(ctx context.Context, stdin, path string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin:/usr/sbin:/sbin"}
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout output
	cmd.Stdout = &stdout
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return stdout.result(err)
}

// The exec request itself is constant. Commands and their structured arguments
// are internal to this package. A sample needs just one SSH channel and no
// remote helper, persistent background process or file.
func (m *Monitor) script(ctx context.Context, script string) (string, error) {
	if m.client == nil {
		return local(ctx, script, "/bin/sh", "-s")
	}
	return withSession(ctx, m, func(session *ssh.Session) (string, error) {
		var stdout output
		session.Stdout = &stdout
		session.Stdin = strings.NewReader(script)
		return stdout.result(session.Run("sh -s"))
	})
}

func withSession[T any](ctx context.Context, m *Monitor, run func(*ssh.Session) (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	select {
	case m.slots <- struct{}{}:
	case <-ctx.Done():
		return zero, ctx.Err()
	}
	type result struct {
		data T
		err  error
	}
	started := make(chan *ssh.Session)
	done := make(chan result, 1)
	// NewSession has no context API. Cap unfinished channel negotiations even
	// when a broken connection never acknowledges open/close. The SSH client
	// belongs to the terminal, so a failed sample must not close the transport.
	go func() {
		defer func() { <-m.slots }()
		session, err := m.client.NewSession()
		if err != nil {
			done <- result{zero, fmt.Errorf("无法建立监控通道: %w", err)}
			return
		}
		defer session.Close()
		select {
		case started <- session:
		case <-ctx.Done():
			return
		}
		if ctx.Err() != nil {
			return
		}
		data, err := run(session)
		done <- result{data, err}
	}()
	var session *ssh.Session
	for {
		select {
		case session = <-started:
		case out := <-done:
			return out.data, out.err
		case <-ctx.Done():
			if session != nil {
				go session.Close()
			}
			return zero, ctx.Err()
		}
	}
}

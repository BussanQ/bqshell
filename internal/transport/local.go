package transport

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

func expandHome(path string) (string, error) {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, path[1:]), nil
}

// Open the PTY master in nonblocking mode before handing it to the Go
// poller. Otherwise a read waiting for terminal input can survive Close.
func pollableMaster(master *os.File) (*os.File, error) {
	defer master.Close()
	fd, err := unix.FcntlInt(master.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		unix.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), master.Name()), nil
}

type localReader struct{ *os.File }

func (r localReader) Read(p []byte) (int, error) {
	n, err := r.File.Read(p)
	if errors.Is(err, syscall.EIO) {
		// On Linux the last close of a PTY slave reports EIO on the master.
		return n, io.EOF
	}
	return n, err
}

func openLocal(c Config) (endpoint, error) {
	shell := c.Shell
	if shell == "" {
		shell = os.Getenv("SHELL")
	}
	if shell == "" {
		shell = "/bin/sh"
		if runtime.GOOS == "darwin" {
			shell = "/bin/zsh"
		}
	}
	shell, err := expandHome(shell)
	if err != nil {
		return endpoint{}, err
	}
	if c.Dir == "" {
		c.Dir = "~"
	}
	dir, err := expandHome(c.Dir)
	if err != nil {
		return endpoint{}, err
	}
	// A login shell picks up the user's normal macOS PATH even when launched
	// from Finder. The shell path is a single argument, never a command line.
	cmd := exec.Command(shell, "-l")
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "TERM="+c.Term, "COLORTERM=truecolor")
	master, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(c.Cols), Rows: uint16(c.Rows)})
	if err != nil {
		return endpoint{}, fmt.Errorf("启动本地终端失败: %w", err)
	}
	tty, err := pollableMaster(master)
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return endpoint{}, err
	}
	done := make(chan struct{})
	go func() {
		cmd.Wait()
		close(done)
	}()
	return endpoint{
		in: localReader{tty}, out: tty,
		resize: func(cols, rows int) error {
			// Use SyscallConn to hold the descriptor across a concurrent Close.
			raw, err := tty.SyscallConn()
			if err != nil {
				return err
			}
			var result error
			err = raw.Control(func(fd uintptr) {
				result = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(cols), Row: uint16(rows)})
			})
			return errors.Join(err, result)
		},
		close: func() error {
			err := tty.Close()
			cmd.Process.Signal(syscall.SIGHUP)
			go func() {
				select {
				case <-done:
				case <-time.After(time.Second):
					cmd.Process.Kill()
				}
			}()
			return err
		},
	}, nil
}

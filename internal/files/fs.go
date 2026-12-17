// Package files presents local files, SFTP and FTP as a pair of file panes.
// All paths are slash-separated. A relative path starts at the pane's home.
package files

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/unix"
)

type Entry struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Dir      bool   `json:"dir"`
	Link     bool   `json:"link"`
	Target   string `json:"target"`
	Special  bool   `json:"special"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"` // Unix seconds
	Mode     uint32 `json:"mode"`     // Unix permission bits
	Owner    string `json:"owner"`
	Group    string `json:"group"`

	info fs.FileInfo
}

// FS is safe to share between a file pane and its background transfers.
// Closing an SFTP pane closes only its subsystem, leaving the SSH shell alive.
type FS struct {
	home   string
	sftp   *sftp.Client
	server *ssh.Client
	ftp    *ftpBackend
	closed atomic.Bool
	commit sync.Mutex
}

func Local() *FS {
	home, err := os.UserHomeDir()
	if err != nil || !path.IsAbs(home) {
		home = "/"
	}
	return &FS{home: path.Clean(home)}
}

func SFTP(conn *ssh.Client) (*FS, error) {
	if conn == nil {
		return nil, errors.New("SSH 会话未连接")
	}
	c, err := sftp.NewClient(conn, sftp.UseConcurrentWrites(true))
	if err != nil {
		return nil, err
	}
	home, err := c.Getwd()
	if err != nil || !path.IsAbs(home) {
		// Some restricted servers do not implement REALPATH but accept '/'.
		home = "/"
	}
	return &FS{home: path.Clean(home), sftp: c, server: conn}, nil
}

func (f *FS) Home() string { return f.home }

func (f *FS) Close() error {
	if f.closed.Swap(true) {
		return nil
	}
	switch {
	case f.sftp != nil:
		return f.sftp.Close()
	case f.ftp != nil:
		f.ftp.close()
	}
	return nil
}

func (f *FS) resolve(ctx context.Context, p string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if f.closed.Load() {
		return "", fs.ErrClosed
	}
	if !utf8.ValidString(p) || strings.IndexByte(p, 0) >= 0 ||
		(f.ftp != nil && strings.ContainsAny(p, "\r\n")) {
		return "", fmt.Errorf("路径包含不支持的字符: %w", fs.ErrInvalid)
	}
	switch {
	case p == "~":
		return f.home, nil
	case strings.HasPrefix(p, "~/"):
		return path.Join(f.home, p[2:]), nil
	case !path.IsAbs(p):
		return path.Join(f.home, p), nil
	default:
		return path.Clean(p), nil
	}
}

// Destructive operations must target a concrete name. In particular, an
// empty selection must never expand to the home directory.
func (f *FS) target(ctx context.Context, p string) (string, error) {
	full, err := f.resolve(ctx, p)
	if err != nil {
		return "", err
	}
	if p == "" || p == "~" || strings.Contains("/"+p+"/", "/../") || path.Base(p) == "." || full == "/" || full == f.home {
		return "", fmt.Errorf("请选择具体的文件或子目录: %w", fs.ErrInvalid)
	}
	return full, nil
}

// CanonicalDir is for explicit pane navigation. A client can display and pass
// the returned real path to subsequent operations, even under a linked home.
func (f *FS) CanonicalDir(ctx context.Context, p string) (string, error) {
	p, err := f.resolve(ctx, p)
	if err != nil {
		return "", err
	}
	switch {
	case f.ftp != nil:
		return p, nil // FTP has no portable REALPATH command.
	case f.sftp != nil:
		real, err := f.sftp.RealPath(p)
		if err != nil || !path.IsAbs(real) {
			return p, nil
		}
		return path.Clean(real), nil
	default:
		return filepath.EvalSymlinks(p)
	}
}

// SFTP and FTP lack openat. Refuse to cross a reported symlink when operating
// on a child path. Local operations are anchored by localAt instead.
func (f *FS) checkParents(ctx context.Context, p string) error {
	if f.sftp == nil && f.ftp == nil {
		return ctx.Err()
	}
	for parent := path.Dir(p); parent != "/"; parent = path.Dir(parent) {
		if parent == f.home {
			break
		}
		if f.ftp != nil {
			if err := f.ftp.checkDir(ctx, parent); err != nil {
				return err
			}
			continue
		}
		e, err := f.Stat(ctx, parent)
		if err != nil {
			return err
		}
		if e.Link {
			dest := e.Target
			if !path.IsAbs(dest) {
				dest = path.Join(path.Dir(parent), dest)
			}
			if parent == "/var/run" && dest == "/run" ||
				(parent == "/var" || parent == "/tmp" || parent == "/etc") && dest == "/private"+parent {
				continue
			}
		}
		if e.Link || !e.Dir {
			return fmt.Errorf("父目录 %s 有链接或类型变化，请进入真实路径后重试", parent)
		}
	}
	return ctx.Err()
}

func (f *FS) entry(p string, info fs.FileInfo, resolveLink bool) Entry {
	e := Entry{
		Name: path.Base(p), Path: p, Size: info.Size(), Modified: info.ModTime().Unix(),
		Dir: info.IsDir(), Link: info.Mode()&os.ModeSymlink != 0,
		Mode: uint32(info.Mode().Perm()), info: info,
	}
	e.Special = !e.Dir && !e.Link && !info.Mode().IsRegular()
	switch stat := info.Sys().(type) {
	case *syscall.Stat_t:
		e.Owner = strconv.FormatUint(uint64(stat.Uid), 10)
		e.Group = strconv.FormatUint(uint64(stat.Gid), 10)
	case *sftp.FileStat:
		e.Owner = strconv.FormatUint(uint64(stat.UID), 10)
		e.Group = strconv.FormatUint(uint64(stat.GID), 10)
	}
	if e.Link && resolveLink {
		if f.sftp != nil {
			e.Target, _ = f.sftp.ReadLink(p)
		} else {
			e.Target, _ = os.Readlink(p)
		}
	}
	return e
}

// Stat describes a symbolic link itself. Never follow it during recursion.
func (f *FS) Stat(ctx context.Context, p string) (Entry, error) {
	p, err := f.resolve(ctx, p)
	if err != nil {
		return Entry{}, err
	}
	var info fs.FileInfo
	switch {
	case f.ftp != nil:
		return f.ftp.stat(ctx, p)
	case f.sftp != nil:
		info, err = f.sftp.Lstat(p)
	default:
		info, err = os.Lstat(p)
	}
	if err != nil {
		return Entry{}, err
	}
	return f.entry(p, info, true), nil
}

func (f *FS) List(ctx context.Context, p string) ([]Entry, error) {
	p, err := f.resolve(ctx, p)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0)
	switch {
	case f.ftp != nil:
		out, err = f.ftp.list(ctx, p)
	case f.sftp != nil:
		var entries []fs.FileInfo
		entries, err = f.sftp.ReadDirContext(ctx, p)
		for _, info := range entries {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !safeName(info.Name()) {
				return nil, fmt.Errorf("SFTP 返回无效名称 %q", info.Name())
			}
			// One READLINK per alias would turn /usr/bin into hundreds of
			// sequential round-trips. Fetch the target on demand via Stat.
			out = append(out, f.entry(path.Join(p, info.Name()), info, false))
		}
	default:
		var entries []os.DirEntry
		entries, err = os.ReadDir(p)
		for _, d := range entries {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if !safeName(d.Name()) {
				return nil, fmt.Errorf("本地文件名无法以 UTF-8 表示: %q", d.Name())
			}
			info, statErr := d.Info()
			if errors.Is(statErr, fs.ErrNotExist) {
				continue // directory changed during enumeration
			}
			if statErr != nil {
				return nil, statErr
			}
			out = append(out, f.entry(path.Join(p, d.Name()), info, true))
		}
	}
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func safeName(name string) bool {
	return name != "" && name != "." && name != ".." &&
		!strings.ContainsAny(name, "/\x00") && utf8.ValidString(name)
}

func (f *FS) absent(ctx context.Context, p string) error {
	_, err := f.Stat(ctx, p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	default:
		return &fs.PathError{Op: "目标已存在", Path: p, Err: fs.ErrExist}
	}
}

func (f *FS) Mkdir(ctx context.Context, p string) error {
	p, err := f.target(ctx, p)
	if err != nil {
		return err
	}
	if err = f.absent(ctx, p); err != nil {
		return err
	}
	if err := f.checkParents(ctx, p); err != nil {
		return err
	}
	switch {
	case f.ftp != nil:
		return f.ftp.mkdir(ctx, p)
	case f.sftp != nil:
		return f.sftp.Mkdir(p)
	default:
		return localAt(p, func(fd int, name string) error {
			return unix.Mkdirat(fd, name, 0755)
		})
	}
}

func (f *FS) Create(ctx context.Context, p string) error {
	p, err := f.target(ctx, p)
	if err != nil {
		return err
	}
	f.commit.Lock()
	defer f.commit.Unlock()
	if err := f.absent(ctx, p); err != nil {
		return err
	}
	return f.store(ctx, p, strings.NewReader(""), 0)
}

func (f *FS) Rename(ctx context.Context, from, to string) error {
	from, err := f.target(ctx, from)
	if err != nil {
		return err
	}
	to, err = f.target(ctx, to)
	if err != nil {
		return err
	}
	f.commit.Lock()
	defer f.commit.Unlock()
	if err := f.absent(ctx, to); err != nil {
		return err
	}
	return f.rename(ctx, from, to, false)
}

func (f *FS) rename(ctx context.Context, from, to string, replace bool) error {
	if err := f.checkParents(ctx, from); err != nil {
		return err
	}
	if path.Dir(from) != path.Dir(to) {
		if err := f.checkParents(ctx, to); err != nil {
			return err
		}
	}
	switch {
	case f.ftp != nil:
		return f.ftp.rename(ctx, from, to)
	case f.sftp != nil:
		if _, ok := f.sftp.HasExtension("posix-rename@openssh.com"); ok && replace {
			return f.sftp.PosixRename(from, to)
		}
		return f.sftp.Rename(from, to)
	default:
		return localRename(from, to, replace)
	}
}

func (f *FS) Chmod(ctx context.Context, p string, mode uint32) error {
	if mode > 0777 {
		return errors.New("权限应在 000 到 777 之间（八进制）")
	}
	p, err := f.target(ctx, p)
	if err != nil {
		return err
	}
	e, err := f.Stat(ctx, p)
	if err != nil {
		return err
	}
	if e.Link {
		return errors.New("请直接修改链接目标的权限")
	}
	if err := f.checkParents(ctx, p); err != nil {
		return err
	}
	switch {
	case f.ftp != nil:
		return f.ftp.chmod(ctx, p, mode)
	case f.sftp != nil:
		return f.sftp.Chmod(p, os.FileMode(mode))
	default:
		return localAt(p, func(fd int, name string) error {
			err := unix.Fchmodat(fd, name, mode, unix.AT_SYMLINK_NOFOLLOW)
			if !errors.Is(err, unix.EOPNOTSUPP) || e.Special {
				return err
			}
			// Kernels without fchmodat2 cannot honor AT_SYMLINK_NOFOLLOW.
			// Pin the object instead of dropping the link check.
			file, openErr := unix.Openat(fd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
			if openErr != nil {
				return openErr
			}
			defer unix.Close(file)
			return unix.Fchmod(file, mode)
		})
	}
}

func (f *FS) setTime(ctx context.Context, p string, modified int64) error {
	if err := f.checkParents(ctx, p); err != nil {
		return err
	}
	t := time.Unix(modified, 0)
	switch {
	case f.ftp != nil:
		return f.ftp.setTime(ctx, p, t)
	case f.sftp != nil:
		return f.sftp.Chtimes(p, t, t)
	default:
		return localAt(p, func(fd int, name string) error {
			ts := unix.Timespec{Sec: modified}
			return unix.UtimesNanoAt(fd, name, []unix.Timespec{ts, ts}, unix.AT_SYMLINK_NOFOLLOW)
		})
	}
}

func (f *FS) Remove(ctx context.Context, p string, recursive bool) error {
	p, err := f.target(ctx, p)
	if err != nil {
		return err
	}
	if strings.HasPrefix(f.home, p+"/") {
		return errors.New("不能删除主目录的上级目录")
	}
	if f.sftp == nil && f.ftp == nil {
		return localAt(p, func(fd int, name string) error {
			return localRemove(ctx, fd, name, recursive)
		})
	}
	if err := f.checkParents(ctx, p); err != nil {
		return err
	}
	e, err := f.Stat(ctx, p)
	if err != nil {
		return err
	}
	if e.Dir && recursive {
		if f.ftp != nil {
			if err := f.ftp.checkDir(ctx, p); err != nil {
				return err
			}
		}
		children, err := f.List(ctx, p)
		if err != nil {
			return err
		}
		for _, child := range children {
			if err := f.Remove(ctx, child.Path, true); err != nil {
				return err
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	switch {
	case f.ftp != nil:
		return f.ftp.remove(ctx, p, e.Dir)
	case f.sftp != nil && e.Dir:
		return f.sftp.RemoveDirectory(p)
	default:
		return f.sftp.Remove(p)
	}
}

// Search matches a case-insensitive substring, or a glob when * or ? is used.
// Breadth-first ordering makes shallow hits visible before deep results.
func (f *FS) Search(ctx context.Context, root, pattern string, limit int) ([]Entry, error) {
	if limit <= 0 || limit > 10000 {
		limit = 1000
	}
	pattern = strings.ToLower(pattern)
	glob := strings.ContainsAny(pattern, "*?")
	if glob {
		if _, err := path.Match(pattern, ""); err != nil {
			return nil, err
		}
	}
	found := make([]Entry, 0)
	dirs := []string{root}
	for len(dirs) > 0 {
		current := dirs[0]
		dirs = dirs[1:]
		if f.ftp != nil && current != root {
			if err := f.ftp.checkDir(ctx, current); err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				continue
			}
		}
		entries, err := f.List(ctx, current)
		if err != nil {
			if current != root && (errors.Is(err, fs.ErrPermission) || errors.Is(err, fs.ErrNotExist)) {
				continue
			}
			return nil, err
		}
		for _, e := range entries {
			name := strings.ToLower(e.Name)
			match := strings.Contains(name, pattern)
			if glob {
				match, _ = path.Match(pattern, name)
			}
			if match {
				found = append(found, e)
				if len(found) >= limit {
					return found, nil
				}
			}
			if e.Dir && !e.Link {
				dirs = append(dirs, e.Path)
			}
		}
	}
	return found, nil
}

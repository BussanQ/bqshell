package files

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"runtime"
	"strings"

	"golang.org/x/sys/unix"
)

const openDir = unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_RDONLY

func privateDir(p string) error {
	return localAt(p, func(fd int, name string) error { return unix.Mkdirat(fd, name, 0700) })
}

// Pin every parent with openat. A directory exchanged for a symbolic link
// between a listing and a later write must not redirect that write.
func localAt(p string, op func(int, string) error) error {
	if !path.IsAbs(p) || !safeName(path.Base(p)) {
		return fs.ErrInvalid
	}
	parent := path.Dir(p)
	// macOS's standard /tmp, /var and /etc aliases are used by NSTemporaryDirectory
	// and many shells. Address their real system directories explicitly.
	if runtime.GOOS == "darwin" {
		first, _, _ := strings.Cut(strings.TrimPrefix(parent, "/"), "/")
		if first == "tmp" || first == "var" || first == "etc" {
			parent = "/private" + parent
		}
	}
	fd, err := unix.Open("/", openDir, 0)
	if err != nil {
		return err
	}
	for _, name := range strings.Split(parent, "/") {
		if name == "" {
			continue
		}
		next, err := unix.Openat(fd, name, openDir, 0)
		unix.Close(fd)
		if err != nil {
			return fmt.Errorf("无法安全打开父目录 %s，请使用真实路径: %w", parent, err)
		}
		fd = next
	}
	defer unix.Close(fd)
	if err := op(fd, path.Base(p)); err != nil {
		return &fs.PathError{Op: "本地文件", Path: p, Err: err}
	}
	return nil
}

func localOpen(p string, flags int) (*os.File, error) {
	var file *os.File
	err := localAt(p, func(parent int, name string) error {
		fd, err := unix.Openat(parent, name, flags|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0600)
		if err != nil {
			return err
		}
		file = os.NewFile(uintptr(fd), p)
		return nil
	})
	return file, err
}

func localRename(from, to string, replace bool) error {
	return localAt(from, func(src int, old string) error {
		return localAt(to, func(dst int, name string) error {
			if replace {
				return unix.Renameat(src, old, dst, name)
			}
			return renameExclusive(src, old, dst, name)
		})
	})
}

func localRemove(ctx context.Context, parent int, name string, recursive bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var info unix.Stat_t
	if err := unix.Fstatat(parent, name, &info, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if info.Mode&unix.S_IFMT != unix.S_IFDIR {
		return unix.Unlinkat(parent, name, 0)
	}
	if recursive {
		fd, err := unix.Openat(parent, name, openDir, 0)
		if err != nil {
			return err
		}
		dir := os.NewFile(uintptr(fd), name)
		defer dir.Close()
		names, err := dir.Readdirnames(-1)
		if err != nil {
			return err
		}
		for _, child := range names {
			if err := localRemove(ctx, fd, child, true); err != nil {
				return fmt.Errorf("%s: %w", child, err)
			}
		}
	}
	return unix.Unlinkat(parent, name, unix.AT_REMOVEDIR)
}

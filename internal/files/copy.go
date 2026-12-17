package files

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Options struct {
	Overwrite    bool                        `json:"overwrite"`
	Resume       bool                        `json:"resume"`
	PreserveTime bool                        `json:"preserveTime"`
	Verify       bool                        `json:"verify"`
	Packed       bool                        `json:"packed"`
	Wait         func(context.Context) error `json:"-"`
}

type Progress struct {
	// Transferred counts only new file data, excluding verified resume offsets and skipped files.
	Transferred int64  `json:"-"`
	Path        string `json:"path"`
	Bytes       int64  `json:"bytes"`
	Total       int64  `json:"total"`
	Files       int    `json:"files"`
	FileCount   int    `json:"fileCount"`
}

type transfer struct {
	ctx       context.Context
	src, dst  *FS
	options   Options
	progress  Progress
	report    func(Progress)
	lastEvent time.Time
}

func (t *transfer) wait() error {
	if err := t.ctx.Err(); err != nil {
		return err
	}
	if t.options.Wait != nil {
		if err := t.options.Wait(t.ctx); err != nil {
			return err
		}
	}
	return t.ctx.Err()
}

func (t *transfer) emit(force bool) {
	if t.report != nil && (force || time.Since(t.lastEvent) >= 100*time.Millisecond) {
		t.lastEvent = time.Now()
		t.report(t.progress)
	}
}

type transferItem struct {
	src   Entry
	dst   string
	check bool
}

// Copy transfers a file or a directory to an exact destination path. Files
// are committed independently; retrying a directory with Resume skips files
// whose bytes match. A canceled transfer never publishes an unfinished file.
func Copy(ctx context.Context, src *FS, from string, dst *FS, to string, options Options, report func(Progress)) error {
	if src == nil || dst == nil || from == "" {
		return fs.ErrInvalid
	}
	to, err := dst.target(ctx, to)
	if err != nil {
		return err
	}
	root, err := src.Stat(ctx, from)
	if err != nil {
		return err
	}
	if src == dst || src.server == dst.server && src.ftp == dst.ftp {
		a, b := root.Path, to
		if src.sftp == nil && src.ftp == nil {
			if existing, err := os.Lstat(to); err == nil && os.SameFile(existing, root.info) {
				return errors.New("源和目标是同一个文件")
			}
			if real, err := filepath.EvalSymlinks(a); err == nil {
				a = real
			}
			if real, err := filepath.EvalSymlinks(path.Dir(to)); err == nil {
				b = path.Join(real, path.Base(to))
			}
		}
		if a == b || root.Dir && (strings.HasPrefix(b, strings.TrimSuffix(a, "/")+"/") || strings.HasPrefix(a, b+"/")) {
			return errors.New("源路径和目标路径不能相同或互相包含")
		}
	}
	for _, endpoint := range []struct {
		f *FS
		p string
	}{{src, root.Path}, {dst, to}} {
		if endpoint.f.sftp == nil && endpoint.f.ftp == nil {
			if err := localAt(endpoint.p, func(int, string) error { return nil }); err != nil {
				return err
			}
		} else if err := endpoint.f.checkParents(ctx, endpoint.p); err != nil {
			return err
		}
	}
	t := &transfer{ctx: ctx, src: src, dst: dst, options: options, report: report}
	// Scan before creating directories. Unexpected links, devices, unreadable
	// subdirectories and malformed names cannot redirect a recursive copy.
	items := []transferItem{{src: root, dst: to, check: true}}
	for i := 0; i < len(items); i++ {
		if err := t.wait(); err != nil {
			return err
		}
		item := items[i]
		checkChildren := false
		if item.check {
			existing, err := dst.Stat(ctx, item.dst)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			if err == nil {
				if options.Packed || existing.Dir != item.src.Dir || existing.Link || existing.Special || (!options.Overwrite && !options.Resume) {
					return &fs.PathError{Op: "目标类型或名称冲突", Path: item.dst, Err: fs.ErrExist}
				}
				checkChildren = true
			}
		}
		if !item.src.Dir {
			if err := item.src.regular(); err != nil {
				return err
			}
			if item.src.Size > math.MaxInt64-t.progress.Total {
				return errors.New("总文件大小超出范围")
			}
			t.progress.FileCount++
			t.progress.Total += item.src.Size
			continue
		}
		if src.ftp != nil {
			if err := src.ftp.checkDir(ctx, item.src.Path); err != nil {
				return err
			}
		}
		children, err := src.List(ctx, item.src.Path)
		if err != nil {
			return err
		}
		for _, child := range children {
			p, err := dst.target(ctx, path.Join(item.dst, child.Name))
			if err != nil {
				return err
			}
			items = append(items, transferItem{src: child, dst: p, check: checkChildren})
		}
	}
	t.progress.Path = root.Path
	t.emit(true)
	if options.Packed {
		return t.packed(items)
	}
	for _, item := range items {
		if err := t.wait(); err != nil {
			return err
		}
		t.progress.Path = item.src.Path
		if item.src.Dir {
			existing, err := dst.Stat(ctx, item.dst)
			switch {
			case errors.Is(err, fs.ErrNotExist):
				if err := dst.Mkdir(ctx, item.dst); err != nil {
					return err
				}
			case err != nil:
				return err
			case !existing.Dir || existing.Link || (!options.Overwrite && !options.Resume):
				return &fs.PathError{Op: "目标目录冲突", Path: item.dst, Err: fs.ErrExist}
			}
			continue
		}
		if err := t.copyFile(item); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("传输 %s: %w", item.src.Path, err)
		}
		t.progress.Files++
		t.emit(false)
	}
	if options.PreserveTime {
		// Creating children touches their parent. Restore directories last.
		for i := len(items) - 1; i >= 0; i-- {
			item := items[i]
			if item.src.Dir && item.src.Modified != 0 {
				if err := t.wait(); err != nil {
					return err
				}
				if err := dst.setTime(ctx, item.dst, item.src.Modified); err != nil {
					return err
				}
			}
		}
	}
	t.emit(true)
	return nil
}

// Keep two local tasks from opening the same resumable partial at once, even
// when separate panes refer to the same underlying local filesystem.
var activeCopies sync.Map

func (t *transfer) copyFile(item transferItem) error {
	key := struct {
		server any
		ftp    *ftpBackend
		path   string
	}{t.dst.server, t.dst.ftp, item.dst}
	if _, busy := activeCopies.LoadOrStore(key, struct{}{}); busy {
		return errors.New("另一个任务正在写入同一目标")
	}
	defer activeCopies.Delete(key)

	ctx, dst := t.ctx, t.dst
	before, err := dst.Stat(ctx, item.dst)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if exists {
		if err = before.regular(); err != nil {
			return err
		}
		if t.options.Resume && before.Size == item.src.Size {
			same, err := t.compare(item.src.Path, item.dst, before.Size)
			if err == nil && same {
				if err := t.src.unchanged(ctx, item.src); err != nil {
					return err
				}
				if err := dst.unchanged(ctx, before); err != nil {
					return err
				}
				t.progress.Bytes += before.Size
				return nil
			}
			if err != nil && !t.options.Overwrite {
				return err
			}
		}
		if !t.options.Overwrite {
			return &fs.PathError{Op: "目标已存在", Path: item.dst, Err: fs.ErrExist}
		}
	}

	temp := dst.stagingPath(item.dst, rand.Text())
	var offset int64
	if t.options.Resume {
		// The partial belongs to the destination name. Verify all of its
		// bytes before resuming so a stale upload cannot silently corrupt it.
		temp = dst.resumePath(item.dst)
		if t.src.server == dst.server && t.src.ftp == dst.ftp && temp == item.src.Path {
			return errors.New("源文件与续传临时路径冲突")
		}
		offset, err = t.resumeOffset(item.src, temp)
		if err != nil {
			return err
		}
	}
	t.progress.Bytes += offset
	base := t.progress.Bytes
	if offset < item.src.Size || offset == 0 {
		if err := t.stream(item.src, temp, offset); err != nil {
			if !t.options.Resume && !errors.Is(err, fs.ErrExist) {
				dst.discard(temp)
			}
			return err
		}
	}
	published := false
	defer func() {
		if !published && !t.options.Resume {
			dst.discard(temp)
		}
	}()
	if err := t.wait(); err != nil {
		return err
	}
	staged, err := dst.Stat(ctx, temp)
	if err != nil {
		return err
	}
	if staged.regular() != nil || staged.Size != item.src.Size {
		return errors.New("传输后目标文件长度不符")
	}
	if t.options.Verify || offset > 0 && dst.ftp != nil {
		ok, err := t.compare(item.src.Path, temp, item.src.Size)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("传输后内容校验失败")
		}
	}
	if err := t.src.unchanged(ctx, item.src); err != nil {
		return err
	}
	if dst.ftp == nil {
		mode := uint32(0600) | item.src.Mode&0100
		if exists {
			mode = before.Mode
		}
		if mode != staged.Mode {
			if err := dst.Chmod(ctx, temp, mode); err != nil {
				return err
			}
		}
	}
	if t.options.PreserveTime && item.src.Modified != 0 {
		if err := dst.setTime(ctx, temp, item.src.Modified); err != nil {
			return err
		}
	}
	dst.commit.Lock()
	defer dst.commit.Unlock()
	if exists {
		if err := dst.unchanged(ctx, before); err != nil {
			return err
		}
	}
	if err := dst.publish(ctx, temp, item.dst, exists); err != nil {
		return err
	}
	published = true
	t.progress.Bytes = base + item.src.Size - offset
	return nil
}

func (f *FS) unchanged(ctx context.Context, before Entry) error {
	now, err := f.Stat(ctx, before.Path)
	if err != nil {
		return err
	}
	if now.regular() != nil || now.Modified != before.Modified || now.Size != before.Size || now.Mode != before.Mode {
		return ErrChanged
	}
	if f.sftp == nil && f.ftp == nil &&
		(!os.SameFile(before.info, now.info) || !before.info.ModTime().Equal(now.info.ModTime())) {
		return ErrChanged
	}
	return nil
}

func (f *FS) resumePath(dest string) string {
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(path.Base(dest))))[:24]
	return f.stagingPath(dest, id)
}

func (t *transfer) resumeOffset(src Entry, temp string) (int64, error) {
	part, err := t.dst.Stat(t.ctx, temp)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if err = part.regular(); err != nil {
		return 0, err
	}
	if part.info != nil {
		if stat, ok := part.info.Sys().(*syscall.Stat_t); ok && stat.Nlink != 1 {
			return 0, errors.New("断点文件含硬链接，拒绝写入")
		}
	}
	if part.Size == 0 {
		return 0, t.dst.Remove(t.ctx, temp, false)
	}
	if part.Size <= src.Size {
		same, err := t.compare(src.Path, temp, part.Size)
		if err != nil {
			return 0, err
		}
		if same {
			return part.Size, nil
		}
	}
	return 0, fmt.Errorf("断点文件与源内容不符，请关闭续传或检查 %s", temp)
}

func (t *transfer) compare(src, dst string, size int64) (bool, error) {
	a, err := t.src.open(t.ctx, src, 0)
	if err != nil {
		return false, err
	}
	defer a.Close()
	b, err := t.dst.open(t.ctx, dst, 0)
	if err != nil {
		return false, err
	}
	defer b.Close()
	x, y := make([]byte, min(size, blockSize)), make([]byte, min(size, blockSize))
	for size > 0 {
		if err := t.wait(); err != nil {
			return false, err
		}
		n := min(size, blockSize)
		if _, err := io.ReadFull(a, x[:n]); err != nil {
			return false, err
		}
		if _, err := io.ReadFull(b, y[:n]); err != nil {
			return false, err
		}
		if !bytes.Equal(x[:n], y[:n]) {
			return false, nil
		}
		size -= n
	}
	return true, nil
}

type transferReader struct {
	t *transfer
	r io.Reader
}

func (r transferReader) Read(p []byte) (int, error) {
	if err := r.t.wait(); err != nil {
		return 0, err
	}
	n, err := r.r.Read(p)
	r.t.progress.Bytes += int64(n)
	r.t.progress.Transferred += int64(n)
	r.t.emit(false)
	return n, err
}

func (t *transfer) stream(src Entry, temp string, offset int64) error {
	r, err := t.src.open(t.ctx, src.Path, offset)
	if err != nil {
		return err
	}
	limited := &io.LimitedReader{R: r, N: src.Size - offset}
	err = t.dst.store(t.ctx, temp, transferReader{t, limited}, offset)
	err = errors.Join(err, r.Close())
	if err == nil && limited.N != 0 {
		return io.ErrUnexpectedEOF
	}
	return err
}

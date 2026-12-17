package files

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"time"
)

const (
	maxTextSize = 8 << 20
	maxPreview  = 32 << 20
	blockSize   = 512 << 10
)

var (
	ErrChanged  = errors.New("文件已被修改，请刷新后重试")
	ErrTooLarge = errors.New("文件超出预览或编辑大小限制")
)

func (e Entry) regular() error {
	if e.Dir || e.Link || e.Special {
		return fmt.Errorf("只处理普通文件，不跟随链接或读取设备: %s", e.Path)
	}
	if e.Size < 0 {
		return fmt.Errorf("文件大小无效: %s", e.Path)
	}
	return nil
}

func (f *FS) open(ctx context.Context, p string, offset int64) (io.ReadCloser, error) {
	if err := f.checkParents(ctx, p); err != nil {
		return nil, err
	}
	var (
		r   io.ReadSeekCloser
		err error
	)
	switch {
	case f.ftp != nil:
		return f.ftp.open(ctx, p, offset)
	case f.sftp != nil:
		r, err = f.sftp.Open(p)
	default:
		r, err = localOpen(p, os.O_RDONLY)
	}
	if err != nil {
		return nil, err
	}
	if offset > 0 {
		if _, err := r.Seek(offset, io.SeekStart); err != nil {
			r.Close()
			return nil, err
		}
	}
	return r, nil
}

// ReadFile is for bounded previews. Transfers use streaming I/O.
func (f *FS) ReadFile(ctx context.Context, p string, limit int64) ([]byte, error) {
	if limit <= 0 {
		limit = maxTextSize
	}
	limit = min(limit, maxPreview)
	e, err := f.Stat(ctx, p)
	if err != nil {
		return nil, err
	}
	if err := e.regular(); err != nil {
		return nil, err
	}
	if e.Size > limit {
		return nil, ErrTooLarge
	}
	r, err := f.open(ctx, e.Path, 0)
	if err != nil {
		return nil, err
	}
	buf, err := io.ReadAll(io.LimitReader(r, limit+1))
	closeErr := r.Close()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if int64(len(buf)) > limit {
		return nil, ErrTooLarge
	}
	return buf, errors.Join(err, closeErr)
}

type fileWriter interface {
	io.WriteCloser
	io.Seeker
	Stat() (fs.FileInfo, error)
}

// store writes a new file exclusively, or continues a checked partial file.
// The original destination is not opened for writing.
func (f *FS) store(ctx context.Context, p string, r io.Reader, offset int64) (err error) {
	if err := f.checkParents(ctx, p); err != nil {
		return err
	}
	if f.ftp != nil {
		return f.ftp.store(ctx, p, r, offset)
	}
	flags := os.O_WRONLY
	if offset == 0 {
		flags |= os.O_CREATE | os.O_EXCL
	}
	var w fileWriter
	if f.sftp != nil {
		w, err = f.sftp.OpenFile(p, flags)
	} else {
		w, err = localOpen(p, flags)
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, w.Close()) }()
	if offset > 0 {
		info, err := w.Stat()
		if err != nil {
			return err
		}
		if info.Size() != offset || !info.Mode().IsRegular() {
			return ErrChanged
		}
		if _, err := w.Seek(offset, io.SeekStart); err != nil {
			return err
		}
	}
	// Hide ReaderFrom to keep cancellation and progress aligned with blocks
	// actually written. pkg/sftp parallelizes the packets within each block.
	if _, err := io.CopyBuffer(struct{ io.Writer }{w}, r, make([]byte, blockSize)); err != nil {
		return err
	}
	if local, ok := w.(*os.File); ok {
		return local.Sync()
	}
	return nil
}

func (f *FS) stagingPath(p, id string) string {
	prefix := ".bqshell-"
	if f.ftp != nil {
		// Traditional FTP LIST often suppresses dot files.
		prefix = "bqshell-"
	}
	return path.Join(path.Dir(p), prefix+id+".part")
}

func (f *FS) discard(temp string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = f.Remove(ctx, temp, false)
}

// publish is called with the commit lock held. Never remove the destination
// before the new file has been written and verified.
func (f *FS) publish(ctx context.Context, temp, dest string, replace bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !replace {
		if err := f.absent(ctx, dest); err != nil {
			return err
		}
	}
	if f.sftp != nil && replace {
		if _, ok := f.sftp.HasExtension("posix-rename@openssh.com"); !ok {
			// SFTP v3's ordinary RENAME cannot overwrite. Keep a rollback
			// copy on this server until the staged file has its final name.
			backup := f.stagingPath(dest, rand.Text()+"-backup")
			if err := f.rename(ctx, dest, backup, false); err != nil {
				return err
			}
			if err := f.rename(ctx, temp, dest, false); err != nil {
				if restoreErr := f.rename(ctx, backup, dest, false); restoreErr != nil {
					return fmt.Errorf("原文件保留在 %s，恢复失败: %w", backup, errors.Join(err, restoreErr))
				}
				return err
			}
			f.discard(backup)
			return nil
		}
	}
	return f.rename(ctx, temp, dest, replace)
}

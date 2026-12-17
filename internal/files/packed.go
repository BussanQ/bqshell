package files

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"time"
)

// Packed transfers reuse the authenticated connection for one tar stream.
// Names used on disk always come from the preflight listing. Never use an
// arbitrary archive header as a local path, permission mask or link target.
func (t *transfer) packed(items []transferItem) error {
	upload := t.dst.server != nil
	if upload == (t.src.server != nil) || t.src.ftp != nil || t.dst.ftp != nil {
		return errors.New("打包传输需要本机与 SSH 连接")
	}
	root := items[0]
	if root.src.Path == "/" || !safeName(root.src.Name) {
		return fs.ErrInvalid
	}
	stage := t.dst.stagingPath(root.dst, rand.Text())
	if upload {
		if err := t.dst.Mkdir(t.ctx, stage); err != nil {
			return err
		}
	} else if err := privateDir(stage); err != nil {
		return err
	}
	defer func() {
		ctx, stop := context.WithTimeout(context.Background(), 8*time.Second)
		defer stop()
		_ = t.dst.Remove(ctx, stage, true)
	}()
	if upload {
		if err := t.dst.Chmod(t.ctx, stage, 0700); err != nil {
			return err
		}
	}
	if err := t.exchangeArchive(upload, stage, items); err != nil {
		if t.ctx.Err() != nil {
			return t.ctx.Err()
		}
		return fmt.Errorf("打包传输未完成，请检查远端 tar、gzip 和目录权限: %w", err)
	}
	staged := path.Join(stage, root.src.Name)
	for i := len(items) - 1; i >= 0; i-- {
		if err := t.wait(); err != nil {
			return err
		}
		e := items[i].src
		dest := path.Join(stage, relativeName(root.src, e))
		if t.options.Verify && !e.Dir {
			ok, err := t.compare(e.Path, dest, e.Size)
			if err != nil {
				return err
			}
			actual, err := t.dst.Stat(t.ctx, dest)
			if err != nil {
				return err
			}
			if !ok || actual.Size != e.Size || actual.regular() != nil {
				return ErrChanged
			}
		}
		if !upload && t.options.PreserveTime && e.Modified != 0 {
			if err := t.dst.setTime(t.ctx, dest, e.Modified); err != nil {
				return err
			}
		}
	}
	if err := t.dst.Rename(t.ctx, staged, root.dst); err != nil {
		return err
	}
	t.emit(true)
	return nil
}

func relativeName(root, current Entry) string {
	return strings.TrimPrefix(current.Path, strings.TrimSuffix(path.Dir(root.Path), "/")+"/")
}

func shellArgument(name string) string {
	return "'" + strings.ReplaceAll(name, "'", "'\\''") + "'"
}

// No shell is started for local files. The two remote command forms have
// fixed switches, absolute working directories and quoted path arguments.
func (t *transfer) exchangeArchive(upload bool, stage string, items []transferItem) error {
	root := items[0].src
	client := t.src.server
	if upload {
		client = t.dst.server
	}
	s, err := client.NewSession()
	if err != nil {
		return err
	}
	defer s.Close()
	stop := context.AfterFunc(t.ctx, func() { _ = s.Close() })
	defer stop()
	const prefix = "unset CDPATH TAR_OPTIONS GZIP; umask 077; cd "
	if upload {
		stdin, err := s.StdinPipe()
		if err != nil {
			return err
		}
		if err = s.Start(prefix + shellArgument(stage) + " && exec tar -xzf -"); err != nil {
			return err
		}
		err = t.writeArchive(stdin, items)
		closed := stdin.Close()
		if err != nil {
			return err
		}
		if closed != nil {
			return closed
		}
	} else {
		stdout, err := s.StdoutPipe()
		if err != nil {
			return err
		}
		if err = s.Start(prefix + shellArgument(path.Dir(root.Path)) + " && exec tar -czf - " + shellArgument("./"+root.Name)); err != nil {
			return err
		}
		if err = t.readArchive(stdout, stage, items); err != nil {
			return err
		}
	}
	return s.Wait()
}

func (t *transfer) writeArchive(out io.Writer, items []transferItem) error {
	gz, err := gzip.NewWriterLevel(out, gzip.BestSpeed)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(gz)
	for _, item := range items {
		if err = t.wait(); err != nil {
			return err
		}
		e := item.src
		t.progress.Path = e.Path
		name := relativeName(items[0].src, e)
		if !fs.ValidPath(name) || name == "." || e.Link || e.Special {
			return fs.ErrInvalid
		}
		h := &tar.Header{Name: name, Typeflag: tar.TypeReg, Size: e.Size, Mode: 0600 | int64(e.Mode&0100)}
		if t.options.PreserveTime && e.Modified != 0 {
			h.ModTime = time.Unix(e.Modified, 0)
		} else {
			h.ModTime = time.Now()
		}
		if e.Dir {
			h.Name += "/"
			h.Typeflag = tar.TypeDir
			h.Size = 0
			h.Mode = 0700
		}
		if err = tw.WriteHeader(h); err != nil {
			return err
		}
		if e.Dir {
			continue
		}
		if err = t.src.unchanged(t.ctx, e); err != nil {
			return err
		}
		file, err := t.src.open(t.ctx, e.Path, 0)
		if err != nil {
			return err
		}
		_, err = io.CopyN(tw, transferReader{t, file}, e.Size)
		if err = errors.Join(err, file.Close()); err != nil {
			return err
		}
		if err = t.src.unchanged(t.ctx, e); err != nil {
			return err
		}
		t.progress.Files++
		t.emit(false)
	}
	if err = tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

func (t *transfer) readArchive(in io.Reader, stage string, items []transferItem) error {
	expected := make(map[string]Entry, len(items))
	for _, item := range items {
		name := relativeName(items[0].src, item.src)
		if !fs.ValidPath(name) || name == "." || item.src.Link || item.src.Special {
			return fs.ErrInvalid
		}
		if _, ok := expected[name]; ok {
			return fs.ErrInvalid
		}
		expected[name] = item.src
	}
	buffered := bufio.NewReader(in)
	gz, err := gzip.NewReader(buffered)
	if err != nil {
		return err
	}
	gz.Multistream(false)
	defer gz.Close()
	// Bound total decompression, including padding and extended headers.
	allowance := int64(len(items))*8192 + 2<<20
	if t.progress.Total > (1<<63-1)-allowance {
		return fs.ErrInvalid
	}
	bounded := &io.LimitedReader{R: gz, N: t.progress.Total + allowance}
	tr := tar.NewReader(bounded)
	for {
		if err = t.wait(); err != nil {
			return err
		}
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(strings.TrimPrefix(h.Name, "./"), "/")
		e, ok := expected[name]
		if !ok || h.Linkname != "" || e.Dir && (h.Typeflag != tar.TypeDir || h.Size != 0) || !e.Dir && (h.Typeflag != tar.TypeReg || h.Size != e.Size) {
			return errors.New("归档与目录清单不一致或包含链接")
		}
		delete(expected, name)
		dest := path.Join(stage, relativeName(items[0].src, e))
		t.progress.Path = e.Path
		if e.Dir {
			if err = privateDir(dest); err != nil {
				return err
			}
			continue
		}
		if err = t.dst.store(t.ctx, dest, transferReader{t, tr}, 0); err != nil {
			return err
		}
		if e.Mode&0100 != 0 {
			if err = t.dst.Chmod(t.ctx, dest, 0700); err != nil {
				return err
			}
		}
		t.progress.Files++
		t.emit(false)
	}
	if len(expected) > 0 {
		return io.ErrUnexpectedEOF
	}
	// Consume gzip's checksum, even when tar stops at its end markers.
	if _, err = io.Copy(io.Discard, bounded); err != nil {
		return err
	}
	if bounded.N <= 0 {
		return errors.New("归档超出清单大小限制")
	}
	// BSD tar pads a compressed archive to a record boundary on stdout.
	// Read the end marker before Wait, rejecting other members or junk.
	const maxPad = 64 << 10
	pad, err := io.ReadAll(io.LimitReader(buffered, maxPad+1))
	if err != nil {
		return err
	}
	if len(pad) > maxPad || len(bytes.Trim(pad, "\x00")) != 0 {
		return errors.New("归档结尾异常")
	}
	return nil
}

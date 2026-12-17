package files

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestLocalPane(t *testing.T) {
	ctx, f, dir := t.Context(), Local(), t.TempDir()
	f.home = dir
	requireOK(t, f.Mkdir(ctx, "~/子 目录"))
	requireOK(t, f.Create(ctx, "子 目录/a.TXT"))
	requireOK(t, f.Chmod(ctx, "子 目录/a.TXT", 0640))
	requireOK(t, f.Create(ctx, "notes"))
	requireOK(t, os.Symlink(dir, path.Join(dir, "子 目录/cycle")))
	for _, p := range []string{"", ".", "~", "/", "子 目录/.."} {
		if err := f.Remove(ctx, p, true); !errors.Is(err, fs.ErrInvalid) {
			t.Fatalf("unsafe deletion accepted %q: %v", p, err)
		}
	}
	items, err := f.List(ctx, "")
	requireOK(t, err)
	if len(items) != 2 || !items[0].Dir || items[0].Name != "子 目录" || items[1].Name != "notes" {
		t.Fatalf("unexpected entries: %+v", items)
	}
	matches, err := f.Search(ctx, "", "*.txt", 10)
	requireOK(t, err)
	if len(matches) != 1 || matches[0].Name != "a.TXT" || matches[0].Mode != 0640 || matches[0].Owner == "" {
		t.Fatalf("unexpected search: %+v", matches)
	}
	if err := f.Rename(ctx, "notes", "子 目录/a.TXT"); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("rename would overwrite: %v", err)
	}
	if err := f.Create(ctx, "notes"); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("create would overwrite: %v", err)
	}
	if err := f.Remove(ctx, "子 目录", false); err == nil {
		t.Fatal("non-recursive remove on a non-empty folder succeeded")
	}
	if err := f.Chmod(ctx, "子 目录/cycle", 0600); err == nil {
		t.Fatal("chmod followed a symbolic link")
	}
	requireOK(t, f.Remove(ctx, "子 目录", true))
	requireOK(t, f.Rename(ctx, "notes", "renamed"))
	requireOK(t, f.Close())
	_, err = f.List(ctx, "")
	if !errors.Is(err, fs.ErrClosed) {
		t.Fatalf("closed pane: %v", err)
	}
}

func TestTextEncodingAndRevision(t *testing.T) {
	ctx, f := t.Context(), Local()
	p := path.Join(t.TempDir(), "中文文件.txt")
	var original = []byte("\xef\xbb\xbf甲乙\r\n")
	requireOK(t, os.WriteFile(p, original, 0700))
	doc, err := f.ReadText(ctx, p, "")
	requireOK(t, err)
	if !doc.BOM || doc.LineEnding != "crlf" || doc.Text != "甲乙\n" || doc.Encoding != "utf-8" {
		t.Fatalf("BOM or CRLF lost: %+v", doc)
	}
	doc.Text = "丙丁\n"
	updated, err := f.WriteText(ctx, p, doc)
	requireOK(t, err)
	if updated.Revision == doc.Revision {
		t.Fatal("revision did not change")
	}
	data, err := f.ReadFile(ctx, p, 100)
	requireOK(t, err)
	if !bytes.Equal(data, []byte("\xef\xbb\xbf丙丁\r\n")) {
		t.Fatalf("saved bytes: %q", data)
	}
	info, err := f.Stat(ctx, p)
	requireOK(t, err)
	if info.Mode != 0700 {
		t.Fatalf("lost mode: %o", info.Mode)
	}
	if _, err := f.ReadFile(ctx, p, 2); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("unbounded preview: %v", err)
	}
	_, err = f.WriteText(ctx, p, doc)
	if !errors.Is(err, ErrChanged) {
		t.Fatalf("stale editor overwritten: %v", err)
	}
	raw, err := os.ReadFile(p)
	requireOK(t, err)
	if !bytes.Equal(raw, data) {
		t.Fatal("stale save corrupted data")
	}
	for _, name := range []string{"utf-8", "utf-16le", "utf-16be", "gbk", "gb18030", "big5", "shift-jis", "iso-8859-1"} {
		t.Run(name, func(t *testing.T) {
			text := "中文\n"
			if name == "iso-8859-1" {
				text = "Âç\n"
			}
			raw, err := encode(Document{Text: text, Encoding: name, BOM: strings.HasPrefix(name, "utf-16")})
			requireOK(t, err)
			decoded, err := decode(raw, name)
			requireOK(t, err)
			if text != decoded.Text || name != decoded.Encoding {
				t.Fatalf("wrong encoding: %+v", decoded)
			}
		})
	}
	if _, err := decode([]byte("bad\x00value"), "utf-8"); err == nil {
		t.Fatal("accepted binary data")
	}
}

func TestConcurrentEditors(t *testing.T) {
	ctx, f := t.Context(), Local()
	p := path.Join(t.TempDir(), "note")
	requireOK(t, f.Create(ctx, p))
	doc, err := f.ReadText(ctx, p, "")
	requireOK(t, err)
	result := make(chan error, 2)
	var workers sync.WaitGroup
	for _, value := range []string{"one", "two"} {
		workers.Go(func() {
			d := doc
			d.Text = value
			_, err := f.WriteText(ctx, p, d)
			result <- err
		})
	}
	workers.Wait()
	errA, errB := <-result, <-result
	if (errA == nil) == (errB == nil) || !errors.Is(errors.Join(errA, errB), ErrChanged) {
		t.Fatalf("want exactly one successful writer, got %v / %v", errA, errB)
	}
}

func TestCopyTree(t *testing.T) {
	ctx, f := t.Context(), Local()
	dir := t.TempDir()
	src, dst := path.Join(dir, "source"), path.Join(dir, "out")
	requireOK(t, os.MkdirAll(path.Join(src, "empty"), 0700))
	requireOK(t, os.WriteFile(path.Join(src, ".内容"), []byte("payload"), 0600))
	requireOK(t, os.WriteFile(path.Join(src, "zero"), nil, 0600))
	when := time.Unix(1718001300, 0)
	requireOK(t, os.Chtimes(src, when, when))
	var events []Progress
	opts := Options{Verify: true, PreserveTime: true}
	requireOK(t, Copy(ctx, f, src, Local(), dst, opts, func(p Progress) { events = append(events, p) }))
	end := events[len(events)-1]
	if len(events) < 2 || end.Files != 2 || end.FileCount != 2 || end.Bytes != 7 || end.Total != 7 {
		t.Fatalf("progress: %+v", events)
	}
	info, err := f.Stat(ctx, dst)
	requireOK(t, err)
	if info.Modified != when.Unix() {
		t.Fatalf("directory timestamp: %d", info.Modified)
	}
	items, err := f.List(ctx, dst)
	requireOK(t, err)
	if len(items) != 3 || items[0].Name != "empty" || !items[0].Dir {
		t.Fatalf("incomplete copy: %+v", items)
	}
	if err := Copy(ctx, f, src, f, dst, opts, nil); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("duplicate without permission: %v", err)
	}
	opts.Resume = true
	requireOK(t, Copy(ctx, f, src, f, dst, opts, nil))
	if err := Copy(ctx, f, src, Local(), path.Join(src, "child"), opts, nil); err == nil {
		t.Fatal("accepted recursive self-copy")
	}
	requireOK(t, os.Symlink(dir, path.Join(src, "link")))
	if err := Copy(ctx, f, src, f, path.Join(dir, "traversal"), opts, nil); err == nil {
		t.Fatal("recursive symlink unexpectedly followed")
	}
}

func TestCancelAndResume(t *testing.T) {
	dir, f := t.TempDir(), Local()
	src, dst := path.Join(dir, "source"), path.Join(dir, "dest")
	data := bytes.Repeat([]byte("0123456789"), 200000)
	requireOK(t, os.WriteFile(src, data, 0600))
	requireOK(t, os.WriteFile(dst, []byte("original"), 0600))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	opts := Options{Overwrite: true, Resume: true}
	opts.Wait = func(ctx context.Context) error {
		files, _ := os.ReadDir(dir)
		for _, file := range files {
			if strings.HasSuffix(file.Name(), ".part") {
				info, _ := file.Info()
				if info.Size() > 0 {
					cancel()
				}
			}
		}
		return ctx.Err()
	}
	if err := Copy(ctx, f, src, f, dst, opts, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel not honored: %v", err)
	}
	out, err := os.ReadFile(dst)
	requireOK(t, err)
	if string(out) != "original" {
		t.Fatalf("incomplete copy replaced the destination: %d bytes", len(out))
	}
	entries, err := f.List(t.Context(), dir)
	requireOK(t, err)
	if len(entries) != 3 || !strings.HasSuffix(entries[0].Name, ".part") || entries[0].Size != blockSize {
		t.Fatalf("missing checkpoint: %+v", entries)
	}
	opts.Wait = nil
	requireOK(t, os.WriteFile(src, append([]byte{'x'}, data[1:]...), 0600))
	if err := Copy(t.Context(), f, src, f, dst, opts, nil); err == nil {
		t.Fatal("resumed mismatched prefix")
	}
	requireOK(t, os.WriteFile(src, data, 0600))
	var end Progress
	report := func(p Progress) { end = p }
	requireOK(t, Copy(t.Context(), f, src, f, dst, opts, report))
	if end.Bytes != int64(len(data)) || end.Transferred != end.Bytes-entries[0].Size {
		t.Fatal("resumed transfer counted existing bytes", end)
	}
	requireOK(t, Copy(t.Context(), f, src, f, dst, opts, report))
	if end.Transferred != 0 || end.Bytes != int64(len(data)) {
		t.Fatal("skipped file counted as transferred", end)
	}
	out, err = os.ReadFile(dst)
	requireOK(t, err)
	if !bytes.Equal(out, data) {
		t.Fatal("resumed copy differs from input")
	}
	if _, err := os.Stat(entries[0].Path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("successful resume left partial")
	}
}

func TestMutationBoundaries(t *testing.T) {
	ctx, f, dir := t.Context(), Local(), t.TempDir()
	f.home = dir
	real, alias := path.Join(dir, "protected"), path.Join(dir, "alias")
	requireOK(t, os.Mkdir(real, 0700))
	requireOK(t, os.Symlink(real, alias))
	requireOK(t, os.WriteFile(path.Join(real, "old"), []byte("safe"), 0600))
	requireOK(t, os.WriteFile(path.Join(dir, "in"), []byte("replacement"), 0600))
	opts := Options{Overwrite: true, Resume: true}
	for name, err := range map[string]error{
		"create": f.Create(ctx, "alias/new"),
		"remove": f.Remove(ctx, "alias/old", true),
		"mkdir":  f.Mkdir(ctx, "alias/sub"),
		"rename": f.Rename(ctx, "in", "alias/new"),
		"chmod":  f.Chmod(ctx, "alias/old", 0777),
		"copy":   Copy(ctx, f, "in", f, "alias/old", opts, nil),
		"dotdot": f.Remove(ctx, "other/../protected/old", false),
	} {
		if err == nil {
			t.Errorf("unsafe %s accepted", name)
		}
	}
	canonical, err := f.CanonicalDir(ctx, alias)
	requireOK(t, err)
	opened, err := os.Stat(canonical)
	requireOK(t, err)
	target, err := os.Stat(real)
	requireOK(t, err)
	if !os.SameFile(opened, target) {
		t.Fatalf("explicit linked directory did not resolve: %s", canonical)
	}
	requireOK(t, f.Remove(ctx, "alias", true))
	content, err := os.ReadFile(path.Join(real, "old"))
	requireOK(t, err)
	if string(content) != "safe" {
		t.Fatal("operation crossed a parent link")
	}
	fifo := path.Join(dir, "pipe")
	requireOK(t, unix.Mkfifo(fifo, 0600))
	if _, err := f.ReadFile(ctx, fifo, 100); err == nil {
		t.Fatal("opened a pipe for preview")
	}
	if err := Copy(ctx, f, "in", f, fifo, opts, nil); err == nil {
		t.Fatal("replaced a pipe")
	}
	if err := Copy(ctx, f, fifo, f, "in", opts, nil); err == nil {
		t.Fatal("read a pipe")
	}
}

func TestDirectoryMergeChecksBeforeWriting(t *testing.T) {
	ctx, f, dir := t.Context(), Local(), t.TempDir()
	f.home = dir
	for _, d := range []string{"from", "from/a", "from/a/nested", "to", "to/a", "protected"} {
		requireOK(t, f.Mkdir(ctx, d))
	}
	write := func(name, text string) {
		requireOK(t, os.WriteFile(path.Join(dir, name), []byte(text), 0600))
	}
	write("from/replace", "updated")
	write("to/replace", "original")
	write("to/unrelated", "keep")
	write("from/a/nested/new", "nested")
	requireOK(t, os.Symlink(path.Join(dir, "protected"), path.Join(dir, "to/a/nested")))
	opts := Options{Overwrite: true}
	if err := Copy(ctx, f, "from", f, "to", opts, nil); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("expected link collision: %v", err)
	}
	expect := func(name, text string) {
		d, err := f.ReadText(ctx, name, "")
		requireOK(t, err)
		if d.Text != text {
			t.Fatalf("%s: %q != %q", name, d.Text, text)
		}
	}
	expect("to/replace", "original")
	requireOK(t, f.Remove(ctx, "to/a/nested", true))
	requireOK(t, Copy(ctx, f, "from", f, "to", opts, nil))
	expect("to/replace", "updated")
	expect("to/unrelated", "keep")
	expect("to/a/nested/new", "nested")
}

func TestPauseProtectsExistingFile(t *testing.T) {
	f, dir := Local(), t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	from, to := path.Join(dir, "in"), path.Join(dir, "out")
	requireOK(t, os.WriteFile(from, bytes.Repeat([]byte("x"), blockSize*2), 0600))
	requireOK(t, os.WriteFile(to, []byte("before"), 0600))
	paused, resume := make(chan struct{}), make(chan struct{})
	var once sync.Once
	options := Options{Overwrite: true}
	options.Wait = func(ctx context.Context) error {
		files, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range files {
			if strings.HasSuffix(e.Name(), ".part") {
				once.Do(func() {
					close(paused)
					select {
					case <-ctx.Done():
					case <-resume:
					}
				})
			}
		}
		return ctx.Err()
	}
	result := make(chan error, 1)
	go func() { result <- Copy(ctx, f, from, f, to, options, nil) }()
	select {
	case <-ctx.Done():
		t.Fatal("copy did not pause")
	case <-paused:
	}
	if err := Copy(ctx, f, from, Local(), to, Options{Overwrite: true}, nil); err == nil {
		t.Fatal("second transfer to the same target was accepted")
	}
	requireOK(t, os.WriteFile(to, []byte("edited externally"), 0600))
	close(resume)
	if err := <-result; !errors.Is(err, ErrChanged) {
		t.Fatalf("concurrent external change: %v", err)
	}
	content, err := os.ReadFile(to)
	requireOK(t, err)
	entries, err := os.ReadDir(dir)
	requireOK(t, err)
	if string(content) != "edited externally" || len(entries) != 2 {
		t.Fatalf("stale transfer damaged the destination, content %q, entries %d", content, len(entries))
	}
}

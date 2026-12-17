package files

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/encoding/unicode"
)

type Document struct {
	Text       string `json:"text"`
	Encoding   string `json:"encoding"`
	Revision   string `json:"revision"`
	BOM        bool   `json:"bom"`
	LineEnding string `json:"lineEnding"`
}

type codec struct {
	name string
	enc  encoding.Encoding
	bom  string
}

func codecFor(name string) (codec, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "auto", "utf-8", "utf8":
		return codec{"utf-8", nil, "\xef\xbb\xbf"}, nil
	case "utf-16le", "utf16le":
		return codec{"utf-16le", unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM), "\xff\xfe"}, nil
	case "utf-16be", "utf16be":
		return codec{"utf-16be", unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM), "\xfe\xff"}, nil
	case "gbk", "gb2312":
		return codec{"gbk", simplifiedchinese.GBK, ""}, nil
	case "gb18030":
		return codec{"gb18030", simplifiedchinese.GB18030, ""}, nil
	case "big5":
		return codec{"big5", traditionalchinese.Big5, ""}, nil
	case "shift-jis", "shift_jis":
		return codec{"shift-jis", japanese.ShiftJIS, ""}, nil
	case "iso-8859-1", "latin1":
		return codec{"iso-8859-1", charmap.ISO8859_1, ""}, nil
	}
	return codec{}, fmt.Errorf("不支持的编码 %q", name)
}

func revision(raw []byte) string { return fmt.Sprintf("%x", sha256.Sum256(raw)) }

func decode(raw []byte, name string) (Document, error) {
	if name == "" || strings.EqualFold(name, "auto") {
		switch {
		case bytes.HasPrefix(raw, []byte{0xff, 0xfe}):
			name = "utf-16le"
		case bytes.HasPrefix(raw, []byte{0xfe, 0xff}):
			name = "utf-16be"
		}
	}
	c, err := codecFor(name)
	if err != nil {
		return Document{}, err
	}
	doc := Document{Encoding: c.name, Revision: revision(raw), LineEnding: "lf"}
	if c.bom != "" && bytes.HasPrefix(raw, []byte(c.bom)) {
		raw = raw[len(c.bom):]
		doc.BOM = true
	}
	if c.enc != nil {
		raw, err = c.enc.NewDecoder().Bytes(raw)
		if err != nil || bytes.ContainsRune(raw, utf8.RuneError) {
			return Document{}, errors.New("无法无损解码，请选择其他编码")
		}
	}
	if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) != -1 {
		return Document{}, errors.New("文件包含二进制数据或编码不匹配")
	}
	doc.Text = string(raw)
	if strings.Contains(doc.Text, "\r\n") {
		if strings.Count(doc.Text, "\r\n") == strings.Count(doc.Text, "\n") {
			doc.LineEnding = "crlf"
			doc.Text = strings.ReplaceAll(doc.Text, "\r\n", "\n")
		} else {
			doc.LineEnding = "mixed"
		}
	}
	return doc, nil
}

func encode(doc Document) ([]byte, error) {
	if !utf8.ValidString(doc.Text) || strings.IndexByte(doc.Text, 0) != -1 {
		return nil, errors.New("文本包含无效字符")
	}
	c, err := codecFor(doc.Encoding)
	if err != nil {
		return nil, err
	}
	text := doc.Text
	switch doc.LineEnding {
	case "crlf":
		text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n")
	case "lf":
		text = strings.ReplaceAll(text, "\r\n", "\n")
	case "", "mixed":
	default:
		return nil, errors.New("无法识别换行格式")
	}
	data := []byte(text)
	if c.enc != nil {
		if data, err = c.enc.NewEncoder().Bytes(data); err != nil {
			return nil, fmt.Errorf("无法以 %s 编码保存: %w", c.name, err)
		}
	}
	if doc.BOM && c.bom != "" {
		data = append([]byte(c.bom), data...)
	}
	if len(data) > maxTextSize {
		return nil, ErrTooLarge
	}
	return data, nil
}

func (f *FS) ReadText(ctx context.Context, p, enc string) (Document, error) {
	raw, err := f.ReadFile(ctx, p, maxTextSize)
	if err != nil {
		return Document{}, err
	}
	return decode(raw, enc)
}

// WriteText saves only an opened revision. For a new document, call Create
// followed by ReadText. Compare bytes, not modification times with one-second
// resolution. Editors on the same FS cannot race through this check.
func (f *FS) WriteText(ctx context.Context, p string, doc Document) (Document, error) {
	p, err := f.target(ctx, p)
	if err != nil {
		return Document{}, err
	}
	if doc.Revision == "" {
		return Document{}, ErrChanged
	}
	raw, err := encode(doc)
	if err != nil {
		return Document{}, err
	}
	updated, err := decode(raw, doc.Encoding)
	if err != nil {
		return Document{}, err
	}
	if err = f.writeRevision(ctx, p, raw, doc.Revision, maxTextSize); err != nil {
		return Document{}, err
	}
	return updated, nil
}

// ReadBlob and WriteBlob are used by encrypted SFTP backups. An empty
// revision means "create only". A regular existing file is never replaced
// without a preceding read of that exact revision.
func (f *FS) ReadBlob(ctx context.Context, p string) ([]byte, string, error) {
	raw, err := f.ReadFile(ctx, p, maxPreview)
	if err != nil {
		return nil, "", err
	}
	return raw, revision(raw), nil
}

func (f *FS) WriteBlob(ctx context.Context, p string, raw []byte, expected string) (string, error) {
	if len(raw) > maxPreview {
		return "", ErrTooLarge
	}
	p, err := f.target(ctx, p)
	if err != nil {
		return "", err
	}
	if err = f.writeRevision(ctx, p, raw, expected, maxPreview); err != nil {
		return "", err
	}
	return revision(raw), nil
}

func (f *FS) writeRevision(ctx context.Context, p string, raw []byte, expected string, limit int64) error {
	f.commit.Lock()
	defer f.commit.Unlock()
	var old Entry
	var err error
	if expected != "" {
		old, err = f.Stat(ctx, p)
		if err != nil {
			return err
		}
		if err = old.regular(); err != nil {
			return err
		}
	} else if err = f.absent(ctx, p); err != nil {
		return err
	}
	temp := f.stagingPath(p, rand.Text())
	if err = f.store(ctx, temp, bytes.NewReader(raw), 0); err != nil {
		if !errors.Is(err, fs.ErrExist) {
			f.discard(temp)
		}
		return err
	}
	saved := false
	defer func() {
		if !saved {
			f.discard(temp)
		}
	}()
	if expected == "" || limit == maxPreview {
		if err = f.Chmod(ctx, temp, 0600); err != nil {
			return err
		}
	} else if f.ftp == nil {
		if err := f.Chmod(ctx, temp, old.Mode); err != nil {
			return err
		}
	}
	if expected != "" {
		current, err := f.ReadFile(ctx, p, limit)
		if err != nil {
			return err
		}
		if revision(current) != expected {
			return ErrChanged
		}
		if err = f.unchanged(ctx, old); err != nil {
			return err
		}
	}
	if err = f.publish(ctx, temp, p, expected != ""); err != nil {
		return err
	}
	saved = true
	return nil
}

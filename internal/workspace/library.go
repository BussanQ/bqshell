package workspace

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

type Library struct {
	Path   string   `json:"path"`
	Fonts  []string `json:"fonts"`
	Images []string `json:"images"`
}

func openLibrary(source string) (*zip.ReadCloser, error) {
	if strings.HasSuffix(source, ".app") {
		source = filepath.Join(source, "Contents", "app", "finalshell.jar")
	}
	if !filepath.IsAbs(source) || !strings.HasSuffix(source, ".jar") {
		return nil, fs.ErrInvalid
	}
	return zip.OpenReader(source)
}

// Users may link their local app as an optional resource library. Only names
// are saved. Individual assets are read on demand and never extracted.
func resourceKind(name string) string {
	if !fs.ValidPath(name) || len(name) > 128 {
		return ""
	}
	if path.Dir(name) == "resources/font" && path.Ext(name) == ".ttf" {
		return "font"
	}
	if ok, _ := path.Match("resources/images/bg[1-5].jpg", name); ok {
		return "image"
	}
	return ""
}

func InspectLibrary(source string) (Library, error) {
	lib := Library{Path: source, Fonts: []string{}, Images: []string{}}
	z, err := openLibrary(source)
	if err != nil {
		return lib, err
	}
	defer z.Close()
	for _, item := range z.File {
		if item.UncompressedSize64 > 8<<20 || !item.Mode().IsRegular() {
			continue
		}
		switch resourceKind(item.Name) {
		case "font":
			lib.Fonts = append(lib.Fonts, path.Base(item.Name))
		case "image":
			lib.Images = append(lib.Images, path.Base(item.Name))
		}
		if len(lib.Fonts)+len(lib.Images) >= 128 {
			break
		}
	}
	slices.Sort(lib.Fonts)
	slices.Sort(lib.Images)
	return lib, nil
}

func Resource(source, kind, name string) ([]byte, error) {
	if path.Base(name) != name || !safeAssetName(name) {
		return nil, fs.ErrInvalid
	}
	entry := "resources/font/" + name
	if kind == "image" {
		entry = "resources/images/" + name
	}
	if kind == "" || resourceKind(entry) != kind {
		return nil, fs.ErrInvalid
	}
	z, err := openLibrary(source)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	f, err := z.Open(entry)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, (8<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(b) > 8<<20 {
		return nil, errors.New("资源超过 8 MiB 限制")
	}
	if kind == "font" && !bytes.HasPrefix(b, []byte{0, 1, 0, 0}) && !bytes.HasPrefix(b, []byte("OTTO")) {
		return nil, errors.New("字体文件无效")
	}
	return b, nil
}

func safeAssetName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "\\\x00")
}

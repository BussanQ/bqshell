package workspace

import (
	"archive/zip"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestResourceLibrary(t *testing.T) {
	root := t.TempDir()
	bundle := filepath.Join(root, "Example.app")
	dir := filepath.Join(bundle, "Contents", "app")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	theme := Theme{Background: "#001122", Foreground: "#ffffff", Cursor: "#ffeedd", Selection: "#abcdef80", ANSI: slices.Repeat([]string{"#123456"}, 16)}
	data, err := json.Marshal(theme)
	if err != nil {
		t.Fatal(err)
	}
	single := filepath.Join(root, "sample.json")
	if err := os.WriteFile(single, data, 0600); err != nil {
		t.Fatal(err)
	}
	archive := func(name string, files map[string]string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		w := zip.NewWriter(f)
		for entry, content := range files {
			item, err := w.Create(entry)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = item.Write([]byte(content)); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return path
	}
	archive("dependency.jar", map[string]string{"other/sample.json": string(data)})
	if _, err := Themes(bundle); err == nil {
		t.Fatal("accepted unrelated archive")
	}
	jar := archive("styles.jar", map[string]string{
		"resources/theme/sample.json": string(data),
		"resources/font/test.ttf":     "OTTOsample",
		"resources/images/bg2.jpg":    "image",
	})
	for _, source := range []string{single, jar, bundle} {
		themes, err := Themes(source)
		if err != nil || len(themes) != 1 || themes[0].Name != "sample" || themes[0].Selection != theme.Selection {
			t.Fatalf("themes %s: %v %v", source, themes, err)
		}
		if source == single {
			continue
		}
		lib, err := InspectLibrary(source)
		if err != nil || lib.Path != source || !slices.Equal(lib.Fonts, []string{"test.ttf"}) || !slices.Equal(lib.Images, []string{"bg2.jpg"}) {
			t.Fatal(lib, err)
		}
		font, err := Resource(lib.Path, "font", lib.Fonts[0])
		if err != nil || string(font) != "OTTOsample" {
			t.Fatal("font", err)
		}
		image, err := Resource(lib.Path, "image", lib.Images[0])
		if err != nil || string(image) != "image" {
			t.Fatal("image", err)
		}
		if _, err := Resource(lib.Path, "font", "../test.ttf"); err == nil {
			t.Fatal("accepted invalid path")
		}
	}
}

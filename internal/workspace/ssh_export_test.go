package workspace

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"bqshell/internal/transport"
)

func TestExportSSHSelection(t *testing.T) {
	d := Empty()
	p := Profile{Config: transport.Config{Protocol: "ssh", Host: "sample.test", Port: 2201, User: "demo", Encoding: "UTF-8", Auth: "key", KeyPath: "SENSITIVE", Password: "SENSITIVE"}, Name: "测试主机", ID: "chosen", Note: "test", SecretRef: "SENSITIVE", Startup: "SENSITIVE", Rules: []Rule{{Name: "SENSITIVE", Enabled: true}}, NoExec: true, Backspace: "bs", DeleteKey: "vt"}
	second := p
	second.ID = "second"
	second.Auth = "interactive"
	second.Name = "../group/host"
	d.Profiles = []Profile{p, second}
	s := &Store{data: d}
	root := t.TempDir()
	if _, err := s.ExportSSH(root, []string{"chosen", "unknown"}); err == nil {
		t.Fatal("should fail on stale selection")
	}
	if dirs, _ := os.ReadDir(root); len(dirs) != 0 {
		t.Fatal("incomplete output left behind")
	}
	out, err := s.ExportSSH(root, []string{"chosen", "second"})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := os.ReadDir(out)
	if err != nil || len(rows) != 2 {
		t.Fatal(err, len(rows))
	}
	file := filepath.Join(out, rows[0].Name())
	b, err := os.ReadFile(file)
	if err != nil || bytes.Contains(b, []byte("SENSITIVE")) {
		t.Fatal("SSH configuration", err)
	}
	one, err := PreviewConnections(file)
	if err != nil || len(one.Data.Profiles) != 1 {
		t.Fatal("single record", err)
	}
	back := one.Data.Profiles[0]
	if back.Name != p.Name || back.Auth != "key" || back.Port != 2201 || !back.NoExec || back.Backspace != "bs" || back.KeyPath != "" || back.ID == p.ID || back.User != p.User || len(back.Rules) > 0 {
		t.Fatal(back)
	}
	all, err := PreviewConnections(out)
	if err != nil || len(all.Data.Profiles) != 2 || all.Data.Profiles[1].Auth != "interactive" {
		t.Fatal("folder import", err)
	}
	// Optional round-trip fixtures must be in an isolated directory.
	if sandbox := os.Getenv("BQ_TEST_EXPORT"); sandbox != "" {
		path, err := s.ExportSSH(sandbox, []string{"chosen"})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("exported sample %s", path)
		sample, err := PreviewConnections(filepath.Join(sandbox, "key-layout_connect_config.json"))
		if err != nil || len(sample.Data.Profiles) != 1 || sample.Data.Profiles[0].Auth != "key" {
			t.Fatal("import sample", err)
		}
	}
}

package workspace

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bqshell/internal/transport"
)

type memoryVault map[string]string

func (v memoryVault) Get(k string) (string, error) { return v[k], nil }
func (v memoryVault) Put(k, p string) error        { v[k] = p; return nil }
func (v memoryVault) Delete(k string) error        { delete(v, k); return nil }

func TestSecretBindingAndTrust(t *testing.T) {
	v := memoryVault{}
	s, err := Open(t.TempDir(), v)
	if err != nil {
		t.Fatal(err)
	}
	d := Empty()
	d.Profiles = []Profile{{ID: "test", Name: "test", Config: transport.Config{Protocol: "ssh", Host: "localhost", Port: 22, User: "lab", Auth: "password"}}}
	saved, err := s.Save(d, map[string]string{"test": "temporary-secret"})
	if err != nil {
		t.Fatal(err)
	}
	p := saved.Profiles[0]
	c, err := s.Resolve(p, "")
	if err != nil || c.Password != "temporary-secret" {
		t.Fatal("did not resolve stored credential", err)
	}
	p.Protocol = "sftp"
	c, err = s.Resolve(p, "")
	if err != nil || c.Password != "temporary-secret" {
		t.Fatal("same saved SSH profile failed to resolve in SFTP view")
	}
	p.Host = "different.test"
	c, err = s.Resolve(p, "")
	if err != nil || c.Password != "" {
		t.Fatal("credential reused on a different host")
	}
	export := filepath.Join(t.TempDir(), "backup.json")
	if err = s.Export(export); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{export, filepath.Join(s.Dir, "workspace.json")} {
		b, err := os.ReadFile(f)
		if err != nil || strings.Contains(string(b), "temporary-secret") {
			t.Fatal("secret on disk", err)
		}
		if st, _ := os.Stat(f); st.Mode().Perm() != 0600 {
			t.Fatal(st.Mode())
		}
	}
	back, err := ImportBackup(export)
	if err != nil || back.Data.Profiles[0].SecretRef != "" || back.Data.Profiles[0].ID == "test" {
		t.Fatal("backup not isolated", err)
	}
	h := Host{Address: "localhost:22", Fingerprint: "one"}
	calls := 0
	ask := func() (bool, error) { calls++; return true, nil }
	if e := s.Verify(h, ask); e != nil {
		t.Fatal(e)
	}
	s, err = Open(s.Dir, v)
	if err != nil {
		t.Fatal(err)
	}
	if e := s.Verify(h, ask); e != nil {
		t.Fatal(e)
	}
	h.Fingerprint = "two"
	if e := s.Verify(h, ask); e == nil || calls != 1 {
		t.Fatal("changed key not rejected")
	}
	_, err = s.Save(Empty(), nil)
	if err != nil || len(v) > 0 {
		t.Fatal("stale credential", err)
	}
}

func TestImportExecDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test_connect_config.json")
	for flag, wantNoExec := range map[string]bool{
		"": true, `,"exec_channel_enable":false`: true, `,"exec_channel_enable":true`: false,
	} {
		record := `{"conection_type":100,"host":"example.test","port":22,"authentication_type":1` + flag + "}"
		if err := os.WriteFile(path, []byte(record), 0600); err != nil {
			t.Fatal(err)
		}
		p, err := PreviewFinalShell(path)
		if err != nil || len(p.Data.Profiles) != 1 || p.Data.Profiles[0].NoExec != wantNoExec {
			t.Fatal(record, p, err)
		}
	}
}

func TestImportFolders(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "conn", "g"), 0700); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		"conn/g/folder.json":              `{"name":"Cluster","id":"g"}`,
		"conn/g/one_connect_config.json":  `{"name":"Example","conection_type":100,"host":"example.test","port":22,"user_name":"alice","authentication_type":1,"password":"ignore","exec_channel_enable":false,"port_forwarding_list":[{"name":"test","type":300,"port":18181,"ip":"127.0.0.1"}]}`,
		"conn/g/gone_connect_config.json": `{"delete_time":1,"host":"example.test","port":22,"conection_type":100,"authentication_type":1}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	p, err := PreviewFinalShell(dir)
	if err != nil || len(p.Data.Profiles) != 1 || p.Skipped != 1 {
		t.Fatal(p, err)
	}
	v := p.Data.Profiles[0]
	if v.Folder != "Cluster" || v.Password != "" || !v.NoExec || v.Rules[0].Type != "dynamic" || v.Rules[0].Enabled {
		t.Fatal(v)
	}
}

func TestIsolatedReference(t *testing.T) {
	root := os.Getenv("BQ_TEST_SAMPLE")
	if root == "" {
		t.Skip("requires synthetic fixture created in the isolated app")
	}
	p, err := PreviewFinalShell(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("connections=%d folders=%d proxies=%d skipped=%d", len(p.Data.Profiles), len(p.Data.Folders), len(p.Data.Proxies), p.Skipped)
	rules := map[string]bool{}
	for _, v := range p.Data.Profiles {
		for _, r := range v.Rules {
			rules[r.Type] = true
		}
	}
	if len(p.Data.Profiles) != 2 || len(rules) != 3 || len(p.Data.Proxies) != 1 {
		t.Fatal("unexpected fixture")
	}
	themes, err := Themes("/Applications/FinalShell.app")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("color schemes=%d", len(themes))
	if len(themes) != 124 {
		t.Fail()
	}
	lib, err := InspectLibrary("/Applications/FinalShell.app")
	if err != nil || len(lib.Fonts) == 0 || len(lib.Images) != 5 {
		t.Fatal("app library", err)
	}
	for _, name := range lib.Fonts {
		if _, err = Resource(lib.Path, "font", name); err != nil {
			t.Fatal(name, err)
		}
	}
	for _, name := range lib.Images {
		if _, err = Resource(lib.Path, "image", name); err != nil {
			t.Fatal(name, err)
		}
	}
	if _, err = Resource(lib.Path, "font", "../st.class"); err == nil {
		t.Fatal("unexpected resource")
	}
	t.Logf("optional local assets: %d fonts, %d backgrounds", len(lib.Fonts), len(lib.Images))
}

func TestImportCommandGroups(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "conn"), 0700); err != nil {
		t.Fatal(err)
	}
	sample := `{"quick_commands":[{"name":"默认分类","commands":[{"name":"示例模板","command":"echo [p#1 主机名] [p#2 备注]","append_cr":true,"param_history":{"#1":["hidden"]}},{"name":"gone","delete_time":2,"command":"gone"}]},{"name":"运维","commands":[]},{"name":"ignored","delete_time":5,"commands":[{"command":"gone"}]}],"password":"hidden","cmd_history":["hidden"]}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(sample), 0600); err != nil {
		t.Fatal(err)
	}
	roots := []string{dir}
	if real := os.Getenv("BQ_COMMAND_SAMPLE"); real != "" {
		roots = append(roots, real)
	}
	for _, root := range roots {
		p, err := PreviewFinalShell(root)
		if err != nil || len(p.Data.Commands) != 1 || len(p.Data.CommandGroups) != 2 {
			t.Fatal("unexpected groups", err)
		}
		c := p.Data.Commands[0]
		if c.Group != "默认分类" || c.Name != "示例模板" || !c.Enter || c.Text != "echo [p#1 主机名] [p#2 备注]" {
			t.Fatal("wrong command")
		}
		out, _ := json.Marshal(p)
		if bytes.Contains(out, []byte("hidden")) || bytes.Contains(out, []byte("gone")) {
			t.Fatal("unwanted history or deleted command")
		}
		t.Logf("groups=%v, parameterized commands=%d", p.Data.CommandGroups, len(p.Data.Commands))
	}
}

func TestProtectedBackup(t *testing.T) {
	s, err := Open(t.TempDir(), memoryVault{})
	if err != nil {
		t.Fatal(err)
	}
	d := Empty()
	d.Profiles = []Profile{{ID: "p", Name: "example.test", Config: transport.Config{Protocol: "ssh", Host: "example.test", AgentForward: true, KeyPath: "ignored"}, Startup: "ignored", Log: true, Rules: []Rule{{Enabled: true}}}}
	d.Commands = []Command{{ID: "c", Text: "echo [p#1 主机名]", Group: "运维"}}
	d.CommandGroups = []string{"运维", "empty"}
	d.History = []string{"ignored"}
	if _, err = s.Save(d, map[string]string{"p": "ignored"}); err != nil {
		t.Fatal(err)
	}
	pass := "临时测试口令123"
	file := filepath.Join(s.Dir, "export.bqf")
	if err = s.ExportFile(file, pass); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil || bytes.Contains(data, []byte("example.test")) || bytes.Contains(data, []byte(pass)) {
		t.Fatal("unencrypted export", err)
	}
	if _, err = OpenBackup(file, "wrong"); err == nil {
		t.Fatal("accepted wrong password")
	}
	res, err := OpenBackup(file, pass)
	if err != nil || len(res.Data.Profiles) != 1 || len(res.Data.Commands) != 1 || len(res.Data.CommandGroups) != 2 {
		t.Fatal("round trip", err)
	}
	b, _ := json.Marshal(res)
	p := res.Data.Profiles[0]
	if p.AgentForward || p.Log || p.Rules[0].Enabled || p.SecretRef != "" || bytes.Contains(b, []byte("ignored")) {
		t.Fatal("re-enabled private fields")
	}
	data[len(data)-1] ^= 1
	if _, err = unprotect(data, pass); err == nil {
		t.Fatal("accepted modified archive")
	}
	if _, err = unprotect(data[:8], pass); err == nil {
		t.Fatal("accepted truncated archive")
	}
}

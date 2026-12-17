package workspace

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"bqshell/internal/transport"
)

// Decode only non-secret fields from an explicitly selected FinalShell export.
// Unknown connection types, deleted records, and symlinks are never followed.
type legacyRecord struct {
	Name        string
	ID          string
	Parent      string `json:"parent_id"`
	Deleted     int64  `json:"delete_time"`
	Kind        int    `json:"conection_type"` // The spelling is part of the on-disk format.
	Host        string
	Port        int
	User        string `json:"user_name"`
	Description string
	Auth        int    `json:"authentication_type"`
	Exec        *bool  `json:"exec_channel_enable"`
	Encoding    string `json:"terminal_encoding"`
	Backspace   int    `json:"backspace_key_sequence"`
	Delete      int    `json:"delete_key_sequence"`
	ProxyID     string `json:"proxy_id"`
	Forwards    []struct {
		Name    string
		Type    int
		IP      string
		Port    int
		Dst     string `json:"dst_address"`
		DstPort int    `json:"dst_port"`
	} `json:"port_forwarding_list"`
}

type Preview struct {
	Data     Data     `json:"data"`
	Skipped  int      `json:"skipped"`
	Warnings []string `json:"warnings"`
}

func (p *Preview) warn(s string) {
	if len(p.Warnings) < 20 {
		p.Warnings = append(p.Warnings, s)
	}
}

func (p *Preview) readConfiguration(path string) map[string]string {
	ids := map[string]string{}
	stat, err := os.Lstat(path)
	if err != nil || !stat.Mode().IsRegular() {
		return ids
	}
	b, err := Read(path, 16<<20)
	var config struct {
		Proxies []struct {
			ID      string
			Name    string
			User    string `json:"user_name"`
			Type    int
			Host    string
			Port    int
			Deleted int64 `json:"delete_time"`
		} `json:"proxy_list"`
		Groups []struct {
			Name     string
			Deleted  int64 `json:"delete_time"`
			Commands []struct {
				Name    string
				Command string
				Deleted int64 `json:"delete_time"`
				Append  bool  `json:"append_cr"`
			}
		} `json:"quick_commands"`
	}
	if err != nil || json.Unmarshal(b, &config) != nil {
		p.warn("无法解析代理列表和快捷命令")
		return ids
	}
	for _, group := range config.Groups {
		if group.Deleted != 0 || group.Name == "" {
			continue
		}
		p.Data.CommandGroups = append(p.Data.CommandGroups, group.Name)
		for _, c := range group.Commands {
			if c.Deleted != 0 || strings.TrimSpace(c.Command) == "" {
				continue
			}
			p.Data.Commands = append(p.Data.Commands, Command{ID: rand.Text(), Group: group.Name, Name: c.Name, Text: c.Command, Enter: c.Append})
		}
	}
	for _, v := range config.Proxies {
		kind := map[int]string{100: "socks5", 200: "http"}[v.Type]
		if v.Deleted != 0 || kind == "" || v.ID == "" || v.Host == "" || v.Port < 1 || v.Port > 65535 {
			continue
		}
		id := rand.Text()
		ids[v.ID] = id
		p.Data.Proxies = append(p.Data.Proxies, Proxy{ID: id, Name: v.Name, Proxy: transport.Proxy{Type: kind, Host: v.Host, Port: v.Port, User: v.User}})
	}
	return ids
}

func PreviewFinalShell(root string) (Preview, error) {
	p := Preview{Data: Empty(), Warnings: []string{}}
	if !filepath.IsAbs(root) {
		return p, errors.New("请选择 FinalShell 目录、conn 目录或导出的连接文件")
	}
	var single os.DirEntry
	if st, err := os.Lstat(root); err == nil && st.Mode().IsRegular() {
		if !strings.HasSuffix(st.Name(), "_connect_config.json") {
			return p, errors.New("请选择 FinalShell 导出的 *_connect_config.json 文件")
		}
		single = fs.FileInfoToDirEntry(st)
		root = filepath.Dir(root)
	}
	if info, err := os.Lstat(filepath.Join(root, "conn")); single == nil && err == nil && info.IsDir() {
		root = filepath.Join(root, "conn")
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() {
		return p, errors.New("未找到连接目录")
	}
	proxyIDs := map[string]string{}
	if single == nil && filepath.Base(root) == "conn" {
		proxyIDs = p.readConfiguration(filepath.Join(filepath.Dir(root), "config.json"))
	}
	count := 0
	var walk func(string, string, int) error
	walk = func(dir, group string, depth int) error {
		if depth > 32 {
			return errors.New("分组层级过深")
		}
		entries := []os.DirEntry{single}
		if single == nil {
			var err error
			entries, err = os.ReadDir(dir)
			if err != nil {
				return err
			}
		}
		for _, e := range entries {
			count++
			if count > 25000 {
				return errors.New("目录过大，请仅选择 conn 目录")
			}
			path := filepath.Join(dir, e.Name())
			if e.Type()&os.ModeSymlink != 0 {
				continue
			}
			if e.IsDir() {
				meta := filepath.Join(path, "folder.json")
				st, err := os.Lstat(meta)
				if err != nil || !st.Mode().IsRegular() {
					continue
				}
				b, err := Read(meta, 1<<20)
				var f legacyRecord
				if err != nil || json.Unmarshal(b, &f) != nil || f.Deleted != 0 || f.Name == "" {
					p.Skipped++
					continue
				}
				name := strings.Trim(group+"/"+strings.ReplaceAll(f.Name, "/", "／"), "/")
				p.Data.Folders = append(p.Data.Folders, name)
				if err := walk(path, name, depth+1); err != nil {
					return err
				}
			} else if e.Type().IsRegular() && strings.HasSuffix(e.Name(), "_connect_config.json") {
				b, err := Read(path, 2<<20)
				var v legacyRecord
				if err != nil || json.Unmarshal(b, &v) != nil || v.Deleted != 0 || v.Kind != 100 || v.Host == "" || v.Port < 1 || v.Port > 65535 {
					p.Skipped++
					continue
				}
				if v.Name == "" {
					v.Name = v.Host
				}
				auth := map[int]string{1: "password", 2: "key", 3: "interactive"}[v.Auth]
				if auth == "" {
					p.Skipped++
					continue
				}
				key := func(n int) string { return map[int]string{0: "vt", 1: "del", 2: "bs"}[n] }
				q := Profile{ID: rand.Text(), Name: v.Name, Folder: group, Note: v.Description, NoExec: v.Exec != nil && !*v.Exec, Backspace: key(v.Backspace), DeleteKey: key(v.Delete), ProxyID: proxyIDs[v.ProxyID], Config: transport.Config{Protocol: "ssh", Host: v.Host, Port: v.Port, User: v.User, Auth: auth, Encoding: v.Encoding, Timeout: 60, KeepAlive: 30}}
				if v.ProxyID != "" && v.ProxyID != "0" && q.ProxyID == "" {
					p.warn(v.Name + " 缺少对应的代理，已跳过，避免误用直连")
					p.Skipped++
					continue
				}
				for _, f := range v.Forwards {
					kind := map[int]string{100: "local", 200: "remote", 300: "dynamic"}[f.Type]
					if kind == "" || f.Port < 1 || f.Port > 65535 {
						p.warn(v.Name + " 包含不支持的转发规则")
						continue
					}
					spec := transport.Forward{ID: rand.Text(), Type: kind, Listen: net.JoinHostPort(f.IP, strconv.Itoa(f.Port))}
					if kind != "dynamic" {
						spec.Target = net.JoinHostPort(f.Dst, strconv.Itoa(f.DstPort))
					}
					q.Rules = append(q.Rules, Rule{Name: f.Name, Forward: spec})
				}
				p.Data.Profiles = append(p.Data.Profiles, q)
			}
		}
		return nil
	}
	if err = walk(root, "", 0); err != nil {
		return p, err
	}
	if len(p.Data.Profiles)+len(p.Data.Folders)+len(p.Data.Commands)+len(p.Data.Proxies) == 0 {
		if len(p.Warnings) > 0 {
			return p, errors.New(p.Warnings[0])
		}
		return p, errors.New("没有找到可导入的 FinalShell 连接、分组、代理或快捷命令")
	}
	return p, nil
}

type Theme struct {
	Name       string   `json:"name"`
	ANSI       []string `json:"ansi_color"`
	Background string   `json:"background_color"`
	Foreground string   `json:"foreground_color"`
	Cursor     string   `json:"cursor_color"`
	Selection  string   `json:"selected_color"`
}

// Themes reads JSON color definitions, without executing Java or extracting
// arbitrary files. Only user-selected inputs are read. No original assets ship.
func Themes(path string) ([]Theme, error) {
	var themes []Theme
	read := func(name string, r io.Reader) {
		b, err := io.ReadAll(io.LimitReader(r, 64<<10))
		var t Theme
		if err != nil || json.Unmarshal(b, &t) != nil || len(t.ANSI) != 16 {
			return
		}
		for _, c := range append(slices.Clone(t.ANSI), t.Background, t.Foreground, t.Cursor, t.Selection) {
			if (len(c) != 7 && len(c) != 9) || c[0] != '#' {
				return
			}
			if _, err := strconv.ParseUint(c[1:], 16, 32); err != nil {
				return
			}
		}
		t.Name = strings.TrimSuffix(filepath.Base(name), ".json")
		themes = append(themes, t)
	}
	if strings.HasSuffix(path, ".json") {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		read(path, f)
	} else {
		if strings.HasSuffix(path, ".app") {
			path = filepath.Join(path, "Contents", "app", "finalshell.jar")
		}
		z, err := zip.OpenReader(path)
		if err != nil {
			return nil, err
		}
		defer z.Close()
		for _, f := range z.File {
			if strings.HasPrefix(f.Name, "resources/theme/") && strings.HasSuffix(f.Name, ".json") && f.UncompressedSize64 <= 64<<10 {
				r, err := f.Open()
				if err != nil {
					continue
				}
				read(f.Name, r)
				r.Close()
				if len(themes) >= 500 {
					break
				}
			}
		}
	}
	if len(themes) == 0 {
		return nil, errors.New("未找到有效的 FinalShell 配色 JSON 文件")
	}
	return themes, nil
}

func (s *Store) Export(file string) error {
	return s.ExportFile(file, "")
}

// ExportFile writes a portable snapshot, excluding anything that could
// authenticate a user or run a command on the next connection.
func (s *Store) ExportFile(file, passphrase string) error {
	b, err := s.Portable(passphrase)
	if err != nil {
		return err
	}
	return AtomicWrite(file, b)
}

func (s *Store) Portable(passphrase string) ([]byte, error) {
	d := s.Snapshot()
	out := Empty()
	out.Commands = d.Commands
	out.CommandGroups = d.CommandGroups
	out.Folders = d.Folders
	for _, v := range d.Profiles {
		if v.Deleted != 0 {
			continue
		}
		v.SecretRef = ""
		v.Startup = ""
		v.KeyPath = ""
		v.AgentForward = false
		v.Last = 0
		if v.Protocol == "local" {
			v.Shell = ""
			v.Dir = ""
		}
		v.Rules = slices.Clone(v.Rules)
		for i := range v.Rules {
			v.Rules[i].Enabled = false
		}
		out.Profiles = append(out.Profiles, v)
	}
	out.Proxies = slices.Clone(d.Proxies)
	for i := range out.Proxies {
		out.Proxies[i].SecretRef = ""
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return nil, err
	}
	if passphrase != "" {
		b, err = protect(b, passphrase)
		if err != nil {
			return nil, err
		}
	}
	if len(b) > 32<<20 {
		return nil, errors.New("备份超过 32 MiB 限制")
	}
	return b, nil
}

func ImportBackup(file string) (Preview, error) {
	return OpenBackup(file, "")
}

func OpenBackup(file, passphrase string) (Preview, error) {
	p := Preview{Data: Empty(), Warnings: []string{}}
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() {
		return p, fs.ErrInvalid
	}
	b, err := Read(file, 32<<20)
	if err != nil {
		return p, err
	}
	return ParseBackup(b, passphrase)
}

func ParseBackup(b []byte, passphrase string) (Preview, error) {
	p := Preview{Data: Empty(), Warnings: []string{}}
	if len(b) > 32<<20 {
		return p, errors.New("备份超过 32 MiB 限制")
	}
	if bytes.HasPrefix(b, []byte(backupMagic)) {
		var err error
		b, err = unprotect(b, passphrase)
		if err != nil {
			return p, err
		}
	} else if passphrase != "" {
		return p, errors.New("文件不是 BQShell 加密备份")
	}
	d := Data{}
	if err := json.Unmarshal(b, &d); err != nil || d.Version != 1 {
		return p, fmt.Errorf("不是受支持的 BQShell 备份")
	}
	ids := map[string]string{}
	for _, v := range d.Proxies {
		if v.ID == "" || ids[v.ID] != "" {
			return p, fs.ErrInvalid
		}
		ids[v.ID] = rand.Text()
		v.ID, v.SecretRef = ids[v.ID], ""
		p.Data.Proxies = append(p.Data.Proxies, v)
	}
	for _, v := range d.Profiles {
		if v.ID == "" || ids[v.ID] != "" {
			return p, fs.ErrInvalid
		}
		ids[v.ID] = rand.Text()
	}
	for _, v := range d.Profiles {
		if v.Deleted != 0 {
			continue
		}
		if v.ProxyID != "" && ids[v.ProxyID] == "" || v.JumpID != "" && ids[v.JumpID] == "" {
			p.Skipped++
			continue
		}
		v.ID, v.ProxyID, v.JumpID = ids[v.ID], ids[v.ProxyID], ids[v.JumpID]
		v.Proxy, v.Jump = nil, nil
		v.SecretRef, v.Startup, v.KeyPath, v.Shell, v.Dir = "", "", "", "", ""
		v.AgentForward, v.Reconnect, v.Log = false, false, false
		for i := range v.Rules {
			v.Rules[i].Enabled = false
		}
		p.Data.Profiles = append(p.Data.Profiles, v)
	}
	for _, v := range d.Commands {
		v.ID = rand.Text()
		p.Data.Commands = append(p.Data.Commands, v)
	}
	p.Data.CommandGroups = append(p.Data.CommandGroups, d.CommandGroups...)
	p.Data.Folders = append(p.Data.Folders, d.Folders...)
	return p, nil
}

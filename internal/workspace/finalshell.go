package workspace

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// ExportFinalShell creates flat, portable SSH records. The legacy importer
// expects one file per host. Never serialize our Profile or copy old records
// wholesale: neither key paths nor automatically executed actions may travel.
func (s *Store) ExportFinalShell(dir string, ids []string) (string, error) {
	if len(ids) == 0 || !filepath.IsAbs(dir) {
		return "", errors.New("请选择要导出的 SSH 连接和目录")
	}
	lookup := map[string]Profile{}
	for _, p := range s.Snapshot().Profiles {
		if p.Deleted == 0 && p.Protocol == "ssh" && p.JumpID == "" && p.ProxyID == "" {
			lookup[p.ID] = p
		}
	}
	out, err := os.MkdirTemp(dir, "BQShell-SSH-")
	if err != nil {
		return "", err
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.RemoveAll(out)
		}
	}()
	for i, id := range ids {
		p, ok := lookup[id]
		if !ok {
			return "", errors.New("仅支持导出已保存的直连 SSH 连接")
		}
		delete(lookup, id)
		content, err := legacyJSON(p)
		if err != nil {
			return "", err
		}
		base := strings.Map(func(r rune) rune {
			if r == '/' || r == '\\' || r == ':' || unicode.IsControl(r) {
				return '_'
			}
			return r
		}, p.Name)
		if r := []rune(base); len(r) > 42 {
			base = string(r[:42])
		}
		file := fmt.Sprintf("%03d-%s_connect_config.json", i+1, base)
		if err := os.WriteFile(filepath.Join(out, file), content, 0600); err != nil {
			return "", err
		}
	}
	complete = true
	return out, nil
}

func legacyJSON(p Profile) ([]byte, error) {
	auth := map[string]int{"": 1, "password": 1, "key": 2, "interactive": 3}[p.Auth]
	if auth == 0 {
		return nil, fmt.Errorf("%s 使用的认证方式无法导出到 FinalShell", p.Name)
	}
	keys := map[string]int{"vt": 0, "del": 1, "bs": 2}
	if p.Encoding == "" {
		p.Encoding = "UTF-8"
	}
	now := time.Now().UnixMilli()
	return json.MarshalIndent(map[string]any{
		"name": p.Name, "host": p.Host, "port": p.Port, "description": p.Note, "user_name": p.User,
		"id": strings.ToLower(rand.Text()[:16]), "parent_id": "root", "conection_type": 100,
		"authentication_type": auth, "secret_key_id": "", "password": "", "proxy_id": "0",
		"exec_channel_enable": !p.NoExec, "terminal_encoding": p.Encoding,
		"backspace_key_sequence": keys[p.Backspace], "delete_key_sequence": keys[p.DeleteKey],
		"port_forwarding_list": []any{}, "remote_port_forwarding": map[string]any{}, "forwarding_auto_reconnect": false,
		"create_time": now, "modified_time": now, "delete_time": 0, "access_time": 0, "rename_time": 0,
		"parent_update_time": 0, "sort_time": 0, "order": 0, "height": 0, "width": 0,
		"custom_size": false, "fullscreen": false, "accelerate": false, "drivestoredirect": false,
	}, "", "  ")
}

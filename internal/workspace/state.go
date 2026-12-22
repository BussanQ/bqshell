// Package workspace persists settings and locally encrypted credentials.
package workspace

import (
	"bytes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"bqshell/internal/transport"
)

type Rule struct {
	transport.Forward
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

type Profile struct {
	transport.Config
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Folder    string   `json:"folder"`
	Note      string   `json:"note"`
	Favorite  bool     `json:"favorite"`
	Deleted   int64    `json:"deleted"`
	Last      int64    `json:"last"`
	ProxyID   string   `json:"proxyId"`
	JumpID    string   `json:"jumpId"`
	SecretRef string   `json:"secretRef,omitempty"`
	NoExec    bool     `json:"noExec"`
	TLS       string   `json:"tls"`
	Backspace string   `json:"backspace"`
	DeleteKey string   `json:"deleteKey"`
	RemoteDir string   `json:"remoteDir"`
	Reconnect bool     `json:"reconnect"`
	Startup   string   `json:"startup"`
	Log       bool     `json:"log"`
	Rules     []Rule   `json:"rules"`
	Bookmarks []string `json:"bookmarks"`
}

type Proxy struct {
	transport.Proxy
	ID        string `json:"id"`
	Name      string `json:"name"`
	SecretRef string `json:"secretRef,omitempty"`
}

type Command struct {
	ID    string `json:"id"`
	Group string `json:"group"`
	Name  string `json:"name"`
	Text  string `json:"text"`
	Enter bool   `json:"enter"`
}

type Key struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	Fingerprint string `json:"fingerprint"`
	PublicKey   string `json:"publicKey"`
}

type Data struct {
	Version        int             `json:"version"`
	Folders        []string        `json:"folders"`
	Profiles       []Profile       `json:"profiles"`
	Proxies        []Proxy         `json:"proxies"`
	Keys           []Key           `json:"keys"`
	Commands       []Command       `json:"commands"`
	CommandGroups  []string        `json:"commandGroups"`
	History        []string        `json:"history"`
	LocalBookmarks []string        `json:"localBookmarks"`
	Settings       json.RawMessage `json:"settings"`
}

func Empty() Data {
	return Data{Version: 1, Folders: []string{}, Profiles: []Profile{}, Proxies: []Proxy{}, Keys: []Key{}, Commands: []Command{}, CommandGroups: []string{}, History: []string{}, LocalBookmarks: []string{}, Settings: json.RawMessage("{}")}
}

type Vault interface {
	Get(string) (string, error)
	Put(string, string) error
	Delete(string) error
}

type Store struct {
	Dir         string
	vault       Vault
	mu          sync.Mutex
	data        Data
	credentials map[string][]byte
	keyID       string
	cipher      cipher.AEAD
	hostMu      sync.Mutex
	hosts       []Host
}

func Read(path string, limit int64) ([]byte, error) {
	// Reject devices and FIFOs before opening. Check the opened descriptor
	// again in case the path was replaced in between.
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("需要常规文件，或文件超过大小限制")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > limit {
		return nil, errors.New("需要常规文件，或文件超过大小限制")
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		return nil, errors.New("文件过大")
	}
	return b, err
}

func Open(dir string, vault Vault) (*Store, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	s := &Store{Dir: dir, vault: vault, hosts: []Host{}}
	disk := workspaceFile{Data: Empty()}
	for file, out := range map[string]any{"workspace.json": &disk, "hosts.json": &s.hosts} {
		b, err := Read(filepath.Join(dir, file), 32<<20)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err == nil {
			err = json.Unmarshal(b, out)
		}
		if err != nil {
			return nil, fmt.Errorf("读取 %s 失败，已保留原文件: %w", file, err)
		}
	}
	switch disk.Version {
	case 1:
		if len(disk.Credentials) != 0 {
			return nil, errors.New("工作区凭据格式与版本不符，已保留原文件")
		}
		s.credentials = make(map[string][]byte)
	case 2:
		if disk.KeyID == "" || len(disk.Credentials) == 0 {
			return nil, errors.New("工作区加密凭据不完整，已保留原文件")
		}
		s.credentials, s.keyID = disk.Credentials, disk.KeyID
		disk.Version = 1
	default:
		return nil, errors.New("工作区版本不兼容，已保留原文件")
	}
	s.data = disk.Data
	return s, nil
}

// AtomicWrite publishes only complete files. The temporary file is created
// on the destination filesystem and is never made group or world readable.
func AtomicWrite(path string, b []byte) error {
	if len(b) > 32<<20 {
		return errors.New("配置超过 32 MiB 限制")
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".bqshell-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (s *Store) save(name string, value any) error {
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return AtomicWrite(filepath.Join(s.Dir, name), b)
}

func (s *Store) Snapshot() Data {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Once published, snapshots are immutable.
	return s.data
}

func (p Profile) account() string {
	return account("connection", p.ID, p.Protocol, p.Host, p.Port, p.User, p.Auth, p.KeyPath, p.TLS)
}

func (p Proxy) account() string {
	return account("proxy", p.ID, p.Type, p.Host, p.Port, p.User)
}

func account(fields ...any) string {
	b, _ := json.Marshal(fields)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func (d Data) refs() map[string]string {
	refs := make(map[string]string)
	for _, p := range d.Profiles {
		if p.SecretRef != "" {
			refs[p.ID] = p.SecretRef
		}
	}
	for _, p := range d.Proxies {
		if p.SecretRef != "" {
			refs[p.ID] = p.SecretRef
		}
	}
	return refs
}

// secrets is a patch keyed by profile/proxy ID. Missing means retain the
// previous credential if and only if the destination is unchanged.
func (s *Store) Save(d Data, secrets map[string]string) (Data, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d.Version != 1 || !bytes.HasPrefix(bytes.TrimSpace(d.Settings), []byte("{")) {
		return Data{}, errors.New("无效的工作区")
	}
	previous := s.data.refs()
	credentials := make(map[string][]byte)
	d.Profiles = slices.Clone(d.Profiles)
	d.Proxies = slices.Clone(d.Proxies)
	seen := map[string]bool{}
	update := func(id, origin, ref string) (string, error) {
		if id == "" || seen[id] {
			return "", errors.New("连接或代理标识重复或为空")
		}
		seen[id] = true
		if password, ok := secrets[id]; ok {
			if password == "" {
				return "", nil
			}
			key := origin + "." + rand.Text()
			sealed, err := s.encryptCredential(key, password)
			if err != nil {
				return "", err
			}
			credentials[key] = sealed
			return key, nil
		}
		if ref != "" && previous[id] == ref && strings.HasPrefix(ref, origin+".") {
			if sealed, ok := s.credentials[ref]; ok {
				credentials[ref] = sealed
			}
			return ref, nil
		}
		return "", nil
	}
	for i := range d.Profiles {
		p := &d.Profiles[i]
		p.Jump, p.Proxy = nil, nil
		p.Cols, p.Rows = 0, 0
		ref, err := update(p.ID, p.account(), p.SecretRef)
		if err != nil {
			return Data{}, err
		}
		p.SecretRef = ref
	}
	for i := range d.Proxies {
		p := &d.Proxies[i]
		ref, err := update(p.ID, p.account(), p.SecretRef)
		if err != nil {
			return Data{}, err
		}
		p.SecretRef = ref
	}
	old := s.credentials
	if err := s.commitWorkspace(d, credentials); err != nil {
		return Data{}, err
	}
	current := d.refs()
	var removed []string
	for id, ref := range previous {
		// Only legacy accounts have a 64-character binding and a suffix.
		if _, sealed := old[ref]; !sealed && current[id] != ref && len(ref) > 65 && ref[64] == '.' && !strings.ContainsRune(ref, 0) {
			removed = append(removed, ref)
		}
	}
	s.retireLegacyCredentials(removed)
	return d, nil
}

func (s *Store) Resolve(p Profile, password string) (transport.Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.data
	refs := d.refs()
	secret := func(id, ref, origin string) (string, error) {
		if ref == "" || ref != refs[id] || !strings.HasPrefix(ref, origin+".") {
			return "", nil
		}
		return s.readCredential(ref)
	}
	seen := map[string]bool{}
	var build func(Profile, string) (transport.Config, error)
	build = func(p Profile, password string) (transport.Config, error) {
		c := p.Config
		c.Jump, c.Proxy = nil, nil
		if seen[p.ID] || len(seen) >= 6 {
			return c, errors.New("跳板机链路循环或过长")
		}
		seen[p.ID] = true
		var err error
		if password == "" {
			password, err = secret(p.ID, p.SecretRef, p.account())
			if err == nil && password == "" && p.Protocol == "sftp" && p.SecretRef != "" {
				// "Open in SFTP" on a saved SSH profile keeps the exact user,
				// address, key and host-key verification of that SSH login.
				original := p
				original.Protocol = "ssh"
				password, err = secret(original.ID, original.SecretRef, original.account())
			}
			if err != nil {
				return c, err
			}
		}
		if c.Auth == "key" {
			c.Passphrase = password
		} else {
			c.Password = password
		}
		if p.ProxyID != "" && p.JumpID != "" {
			return c, errors.New("请在代理服务器和 SSH 跳板机中选择一种")
		}
		if p.ProxyID != "" {
			i := slices.IndexFunc(d.Proxies, func(v Proxy) bool { return v.ID == p.ProxyID })
			if i < 0 {
				return c, errors.New("找不到代理服务器，请检查连接配置")
			}
			v := d.Proxies[i]
			v.Password, err = secret(v.ID, v.SecretRef, v.account())
			if err != nil {
				return c, err
			}
			c.Proxy = &v.Proxy
		}
		if p.JumpID != "" {
			i := slices.IndexFunc(d.Profiles, func(v Profile) bool { return v.ID == p.JumpID && v.Deleted == 0 && v.Protocol == "ssh" })
			if i < 0 {
				return c, errors.New("找不到 SSH 跳板机，请检查连接配置")
			}
			jump, err := build(d.Profiles[i], "")
			if err != nil {
				return c, err
			}
			c.Jump = &jump
		}
		return c, nil
	}
	return build(p, password)
}

type Host struct {
	Address     string `json:"address"`
	Algorithm   string `json:"algorithm"`
	Fingerprint string `json:"fingerprint"`
	Added       int64  `json:"added"`
}

func (s *Store) Hosts() []Host {
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	return slices.Clone(s.hosts)
}

func (s *Store) Forget(h Host) error {
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	next := slices.DeleteFunc(slices.Clone(s.hosts), func(old Host) bool { return old.Address == h.Address && old.Fingerprint == h.Fingerprint })
	if err := s.save("hosts.json", next); err != nil {
		return err
	}
	s.hosts = next
	return nil
}

// Verify rechecks the binding under the lock after a user prompt. Concurrent
// first connections to the same address cannot replace one another's pins.
func (s *Store) Verify(h Host, ask func() (bool, error)) error {
	check := func() (bool, error) {
		for _, old := range s.hosts {
			if old.Address == h.Address {
				if old.Fingerprint != h.Fingerprint {
					return true, fmt.Errorf("主机 %s 的指纹已变更，连接已拒绝。\n已记录 %s\n本次 %s\n请先与管理员核对，再到设置中移除旧指纹。", h.Address, old.Fingerprint, h.Fingerprint)
				}
				return true, nil
			}
		}
		return false, nil
	}
	s.hostMu.Lock()
	found, err := check()
	s.hostMu.Unlock()
	if found {
		return err
	}
	save, err := ask()
	if err != nil {
		return err
	}
	s.hostMu.Lock()
	defer s.hostMu.Unlock()
	if found, err = check(); found || !save {
		return err
	}
	h.Added = time.Now().UnixMilli()
	next := append(s.hosts, h)
	if err := s.save("hosts.json", next); err != nil {
		return err
	}
	s.hosts = next
	return nil
}

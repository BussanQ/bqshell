package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"bqshell/internal/transport"
)

type recordingVault struct {
	memoryVault
	reads  []string
	denied string
}

func (v *recordingVault) Get(key string) (string, error) {
	v.reads = append(v.reads, key)
	if key == v.denied {
		return "", errors.New("access denied")
	}
	return v.memoryVault.Get(key)
}

func credentialFixture() Data {
	d := Empty()
	d.Profiles = []Profile{
		{ID: "server", ProxyID: "gateway", Config: transport.Config{Protocol: "ssh", Host: "server.example", Port: 22, User: "test", Auth: "password"}},
		{ID: "key", Config: transport.Config{Protocol: "ssh", Host: "archive.example", Port: 22, User: "test", Auth: "key", KeyPath: "/test/id"}},
	}
	d.Proxies = []Proxy{{ID: "gateway", Proxy: transport.Proxy{Type: "socks5", Host: "gateway.example", Port: 1080, User: "test"}}}
	return d
}

func TestSharedMasterKey(t *testing.T) {
	v := &recordingVault{memoryVault: memoryVault{}}
	s, err := Open(t.TempDir(), v)
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.Save(credentialFixture(), map[string]string{"server": "server-test-password", "key": "key-test-passphrase", "gateway": "gateway-test-password"})
	if err != nil {
		t.Fatal(err)
	}
	if len(v.memoryVault) != 1 || v.memoryVault[masterAccount] == "" || len(s.credentials) != 3 {
		t.Fatal("expected one Keychain item and three encrypted credentials")
	}
	disk, err := os.ReadFile(filepath.Join(s.Dir, "workspace.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file workspaceFile
	if err := json.Unmarshal(disk, &file); err != nil || file.Version != 2 || d.Version != 1 || len(file.Credentials) != 3 {
		t.Fatal("unexpected workspace format", err)
	}
	for _, secret := range []string{"server-test-password", "key-test-passphrase", "gateway-test-password", v.memoryVault[masterAccount]} {
		if bytes.Contains(disk, []byte(secret)) {
			t.Fatal("unprotected secret in workspace file")
		}
	}
	backup, err := s.Portable("")
	if err != nil || bytes.Contains(backup, []byte(`"credentials"`)) || bytes.Contains(backup, []byte(`"secretRef"`)) || bytes.Contains(backup, []byte(`"keyId"`)) {
		t.Fatal("credential storage included in portable backup", err)
	}
	v.reads = nil
	s, err = Open(s.Dir, v)
	if err != nil || len(v.reads) != 0 {
		t.Fatal("workspace opened Keychain eagerly", err)
	}
	t.Run("parallel connections", func(t *testing.T) {
		t.Run("password and proxy", func(t *testing.T) {
			t.Parallel()
			if c, err := s.Resolve(d.Profiles[0], ""); err != nil || c.Password != "server-test-password" || c.Proxy == nil || c.Proxy.Password != "gateway-test-password" {
				t.Fatal("password or proxy failed to resolve after reopen", err)
			}
		})
		t.Run("passphrase", func(t *testing.T) {
			t.Parallel()
			if c, err := s.Resolve(d.Profiles[1], ""); err != nil || c.Passphrase != "key-test-passphrase" {
				t.Fatal("passphrase failed to resolve after reopen", err)
			}
		})
	})
	if len(v.reads) != 1 || v.reads[0] != masterAccount {
		t.Fatal("expected one Keychain read for all credentials")
	}
	old := d.Profiles[0].SecretRef
	d, err = s.Save(d, map[string]string{"server": "replacement-password", "gateway": ""})
	if err != nil || d.Proxies[0].SecretRef != "" || len(s.credentials) != 2 || s.credentials[old] != nil {
		t.Fatal("replacement or deletion retained stale credentials", err)
	}
	if c, err := s.Resolve(d.Profiles[0], ""); err != nil || c.Password != "replacement-password" || c.Proxy == nil || c.Proxy.Password != "" {
		t.Fatal("credential update was not applied", err)
	}
}

func TestLegacyCredentialMigration(t *testing.T) {
	d := credentialFixture()
	d.Profiles[0].SecretRef = d.Profiles[0].account() + ".old"
	d.Proxies[0].SecretRef = d.Proxies[0].account() + ".old"
	profileRef, proxyRef := d.Profiles[0].SecretRef, d.Proxies[0].SecretRef
	v := &recordingVault{memoryVault: memoryVault{profileRef: "legacy-password", proxyRef: "legacy-proxy-password"}, denied: profileRef}
	s, err := Open(t.TempDir(), v)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.save("workspace.json", d); err != nil {
		t.Fatal(err)
	}
	s, err = Open(s.Dir, v)
	if err != nil || len(v.reads) != 0 {
		t.Fatal("opening legacy workspace read credentials", err)
	}
	if _, err := s.Resolve(d.Profiles[0], ""); err == nil || len(s.credentials) != 0 || len(v.memoryVault) != 2 {
		t.Fatal("denied access changed legacy credentials", err)
	}
	v.denied = ""
	// Fail the atomic write without altering the existing workspace file.
	workingDir := s.Dir
	s.Dir = filepath.Join(workingDir, "missing")
	if _, err := s.Resolve(d.Profiles[0], ""); err == nil || v.memoryVault[profileRef] == "" || len(s.credentials) != 0 {
		t.Fatal("failed migration discarded the old password", err)
	}
	s.Dir = workingDir
	if c, err := s.Resolve(d.Profiles[0], ""); err != nil || c.Password != "legacy-password" || c.Proxy == nil || c.Proxy.Password != "legacy-proxy-password" {
		t.Fatal("legacy migration did not resolve both credentials", err)
	}
	if len(v.memoryVault) != 1 || v.memoryVault[masterAccount] == "" || s.Snapshot().Profiles[0].SecretRef != profileRef {
		t.Fatal("migration changed references or left legacy items")
	}
	if _, err := s.Save(d, nil); err != nil {
		t.Fatal("a pre-migration snapshot must still be saveable", err)
	}
	s, err = Open(s.Dir, v)
	if err != nil {
		t.Fatal(err)
	}
	v.reads = nil
	if _, err := s.Resolve(d.Profiles[0], ""); err != nil || len(v.reads) != 1 || v.reads[0] != masterAccount {
		t.Fatal("migrated credentials still depend on old entries", err)
	}
}

func TestMissingMasterKeyAndSwappedCiphertext(t *testing.T) {
	v := memoryVault{}
	s, err := Open(t.TempDir(), v)
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.Save(credentialFixture(), map[string]string{"server": "test-password", "key": "test-passphrase"})
	if err != nil {
		t.Fatal(err)
	}
	key := v[masterAccount]
	delete(v, masterAccount)
	s, err = Open(s.Dir, v)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(d, map[string]string{"server": "new-password"}); err == nil || v[masterAccount] != "" {
		t.Fatal("a missing master key was silently replaced", err)
	}
	v[masterAccount] = key
	if _, err := s.Resolve(d.Profiles[0], ""); err != nil {
		t.Fatal("credential did not recover after restoring the master key", err)
	}
	first, second := d.Profiles[0].SecretRef, d.Profiles[1].SecretRef
	s.credentials[first] = s.credentials[second]
	if _, err := s.Resolve(d.Profiles[0], ""); err == nil {
		t.Fatal("accepted ciphertext belonging to a different destination")
	}
}

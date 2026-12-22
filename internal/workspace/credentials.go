package workspace

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"os"
)

const masterAccount = "credentials.master.v1"

// Only the on-disk workspace contains ciphertext. Snapshots, UI requests and
// portable backups use Data and never carry this map or the master key ID.
type workspaceFile struct {
	Data
	KeyID       string            `json:"keyId,omitempty"`
	Credentials map[string][]byte `json:"credentials,omitempty"`
}

// Called under Store.mu. Cache only a successfully loaded cipher, so a denied
// Keychain request can be retried and parallel connections share one unlock.
func (s *Store) credentialCipher() (cipher.AEAD, error) {
	if s.cipher != nil {
		return s.cipher, nil
	}
	if s.vault == nil {
		return nil, errors.New("系统钥匙串不可用")
	}
	encoded, err := s.vault.Get(masterAccount)
	if err != nil {
		return nil, err
	}
	if encoded == "" {
		if len(s.credentials) != 0 {
			return nil, errors.New("钥匙串中缺少 BQShell 主密钥，已保留本地加密凭据")
		}
		encoded, err = s.createMasterKey()
		if err != nil {
			return nil, err
		}
	}
	key, err := base64.StdEncoding.DecodeString(encoded)
	defer clear(key)
	if err != nil || len(key) != 32 {
		return nil, errors.New("钥匙串中的 BQShell 主密钥格式无效")
	}
	id := fmt.Sprintf("%x", sha256.Sum256(key))
	if len(s.credentials) != 0 && id != s.keyID {
		return nil, errors.New("钥匙串中的 BQShell 主密钥与本地凭据不匹配")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	s.cipher, s.keyID = aead, id
	return aead, nil
}

func (s *Store) createMasterKey() (string, error) {
	var key [32]byte
	defer clear(key[:])
	if _, err := rand.Read(key[:]); err != nil {
		return "", err
	}
	encoded := base64.StdEncoding.EncodeToString(key[:])
	if err := s.vault.Put(masterAccount, encoded); err != nil {
		// SecItemAdd refuses to overwrite a key created by another workspace.
		if existing, getErr := s.vault.Get(masterAccount); getErr == nil && existing != "" {
			return existing, nil
		}
		return "", err
	}
	return encoded, nil
}

func (s *Store) encryptCredential(ref, password string) ([]byte, error) {
	aead, err := s.credentialCipher()
	if err != nil {
		return nil, err
	}
	// The reference includes the destination binding and a unique suffix.
	return aead.Seal(nil, nil, []byte(password), []byte(ref)), nil
}

func (s *Store) readCredential(ref string) (string, error) {
	if sealed, ok := s.credentials[ref]; ok {
		aead, err := s.credentialCipher()
		if err != nil {
			return "", err
		}
		plain, err := aead.Open(nil, nil, sealed, []byte(ref))
		if err != nil {
			return "", errors.New("本地登录凭据已损坏或与连接不匹配")
		}
		defer clear(plain)
		return string(plain), nil
	}

	// Keep the legacy reference stable for open tabs and pending UI saves.
	if s.vault == nil {
		return "", errors.New("系统钥匙串不可用")
	}
	password, err := s.vault.Get(ref)
	if err != nil || password == "" {
		return "", err
	}
	sealed, err := s.encryptCredential(ref, password)
	if err != nil {
		return "", err
	}
	next := maps.Clone(s.credentials)
	next[ref] = sealed
	if err := s.commitWorkspace(s.data, next); err != nil {
		return "", err
	}
	s.retireLegacyCredentials([]string{ref})
	return password, nil
}

func (s *Store) retireLegacyCredentials(refs []string) {
	if len(refs) == 0 || s.vault == nil {
		return
	}
	// Keep old items unless the directory entry for the replacement file
	// has reached disk. A power loss must not undo the rename after deletion.
	dir, err := os.Open(s.Dir)
	if err != nil {
		return
	}
	err = dir.Sync()
	_ = dir.Close()
	if err != nil {
		return
	}
	for _, ref := range refs {
		_ = s.vault.Delete(ref)
	}
}

func (s *Store) commitWorkspace(d Data, credentials map[string][]byte) error {
	file := workspaceFile{Data: d, Credentials: credentials}
	if len(credentials) != 0 {
		// Older builds must not silently discard the private fields on save.
		file.Version = 2
		file.KeyID = s.keyID
	}
	if err := s.save("workspace.json", file); err != nil {
		return err
	}
	s.data, s.credentials = d, credentials
	return nil
}

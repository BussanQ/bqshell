package workspace

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"sync"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Version 1 uses a fixed KDF cost. Never honor a work factor from the file.
// A single in-flight derivation bounds the memory used by concurrent previews.
const backupMagic = "BQSHELL\x00\x01"
const saltSize = 16

var deriveMu sync.Mutex

func backupCipher(passphrase string, salt []byte) (cipher.AEAD, error) {
	if passphrase == "" {
		return nil, errors.New("请输入备份口令")
	}
	deriveMu.Lock()
	defer deriveMu.Unlock()
	key := argon2.IDKey([]byte(passphrase), salt, 3, 64*1024, 2, 32)
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func protect(data []byte, passphrase string) ([]byte, error) {
	if utf8.RuneCountInString(passphrase) < 8 {
		return nil, errors.New("备份口令至少需要 8 个字符")
	}
	header := make([]byte, len(backupMagic)+saltSize)
	copy(header, backupMagic)
	salt := header[len(backupMagic):]
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	aead, err := backupCipher(passphrase, salt)
	if err != nil {
		return nil, err
	}
	return append(header, aead.Seal(nil, nil, data, header)...), nil
}

func unprotect(data []byte, passphrase string) ([]byte, error) {
	const start = len(backupMagic) + saltSize
	if len(data) < start+28 || string(data[:len(backupMagic)]) != backupMagic {
		return nil, errors.New("加密备份格式无效或内容不完整")
	}
	aead, err := backupCipher(passphrase, data[len(backupMagic):start])
	if err != nil {
		return nil, err
	}
	plain, err := aead.Open(nil, nil, data[start:], data[:start])
	if err != nil {
		return nil, errors.New("备份口令不正确或内容已损坏")
	}
	return plain, nil
}

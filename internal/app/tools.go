package app

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"bqshell/internal/workspace"
	"golang.org/x/crypto/ssh"
)

func writeNew(path string, data []byte, mode os.FileMode) (string, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return "", err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

func publicInfo(path string, k ssh.PublicKey) workspace.Key {
	return workspace.Key{Name: filepath.Base(path), Path: path, Fingerprint: ssh.FingerprintSHA256(k), PublicKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))}
}

func keyInfo(path, password string) (workspace.Key, error) {
	var empty workspace.Key
	b, err := workspace.Read(path, 4<<20)
	if err != nil {
		return empty, err
	}
	defer clear(b)
	signer, err := ssh.ParsePrivateKey(b)
	var encrypted *ssh.PassphraseMissingError
	if errors.As(err, &encrypted) {
		if password == "" && encrypted.PublicKey != nil {
			return publicInfo(path, encrypted.PublicKey), nil
		}
		if password == "" {
			return empty, errors.New("私钥已加密，请输入口令")
		}
		signer, err = ssh.ParsePrivateKeyWithPassphrase(b, []byte(password))
	}
	if err != nil {
		return empty, err
	}
	return publicInfo(path, signer.PublicKey()), nil
}

func newKey(path, password, kind string) (workspace.Key, error) {
	var empty workspace.Key
	var key crypto.PrivateKey
	var err error
	switch kind {
	case "rsa":
		key, err = rsa.GenerateKey(rand.Reader, 4096)
	case "ed25519":
		_, key, err = ed25519.GenerateKey(rand.Reader)
	default:
		return empty, errors.New("请选择 Ed25519 或 RSA")
	}
	if err != nil {
		return empty, err
	}
	var block *pem.Block
	if password == "" {
		block, err = ssh.MarshalPrivateKey(key, "BQShell")
	} else {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(key, "BQShell", []byte(password))
	}
	if err != nil {
		return empty, err
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		return empty, err
	}
	info := publicInfo(path, signer.PublicKey())
	encoded := pem.EncodeToMemory(block)
	defer clear(encoded)
	if _, err = writeNew(path, encoded, 0600); err != nil {
		return empty, err
	}
	if _, err = writeNew(path+".pub", []byte(info.PublicKey+"\n"), 0644); err != nil {
		return info, fmt.Errorf("私钥已保存到 %s，写入公钥失败: %w", path, err)
	}
	return info, nil
}

func imageURL(b []byte) (string, error) {
	mime := http.DetectContentType(b)
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp":
		return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(b), nil
	}
	return "", errors.New("请使用 PNG、JPEG、GIF、WebP 或 BMP 图片")
}

// Only trace the numeric peer of the active connection, with bounded hops,
// one probe per hop and no reverse name lookups.
func route(ctx context.Context, addr string) (string, error) {
	ip := net.ParseIP(addr)
	if ip == nil {
		return "", errors.New("当前会话没有可用的直连 IP")
	}
	path := "/usr/sbin/traceroute"
	if ip.To4() == nil {
		path += "6"
	}
	child, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	b, err := exec.CommandContext(child, path, "-n", "-m", "24", "-q", "1", "-w", "1", ip.String()).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s %w", strings.TrimSpace(string(b)), err)
	}
	return string(b), nil
}

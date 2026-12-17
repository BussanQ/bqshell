//go:build darwin && cgo

package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"

	"bqshell/internal/app"
	"bqshell/internal/desktop"
	"bqshell/internal/workspace"
)

//go:embed all:web
var assets embed.FS

func main() {
	runtime.LockOSThread()
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		desktop.Alert(err.Error())
	}
}

func run() error {
	ui, err := fs.Sub(assets, "web/dist")
	if err != nil {
		return err
	}
	if _, err = fs.Stat(ui, "index.html"); err != nil {
		return fmt.Errorf("请先执行 make ui，再编译 BQShell")
	}
	dir := os.Getenv("BQSHELL_HOME")
	if dir == "" {
		root, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		dir = filepath.Join(root, "BQShell")
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "app.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("此工作区已由另一个 BQShell 窗口打开")
	}
	store, err := workspace.Open(dir, desktop.Keychain{})
	if err != nil {
		return err
	}
	engine := app.New(store, desktop.Send)
	defer engine.Close()
	desktop.Run(ui, func(name string, body json.RawMessage) (any, error) {
		return engine.Call(name, body)
	})
	return nil
}

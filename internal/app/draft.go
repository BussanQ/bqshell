package app

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// An external application only sees a private UTF-8 working copy. Never
// launch an arbitrary remote filename using its default file association.
func (e *Engine) newDraft(source, text string) (any, error) {
	if len(text) > 8<<20 {
		return nil, errors.New("外部编辑仅支持 8 MiB 以内的文本")
	}
	extension := strings.ToLower(filepath.Ext(source))
	switch extension {
	case ".json", ".yaml", ".yml", ".toml", ".ini", ".conf", ".log", ".md", ".go", ".py", ".rs", ".js", ".ts", ".css", ".xml", ".csv", ".sql", ".txt", ".sh":
	default:
		extension = ".txt"
	}
	dir, err := os.MkdirTemp("", "BQShell-edit-")
	if err != nil {
		return nil, err
	}
	path, err := writeNew(filepath.Join(dir, "document"+extension), []byte(text), 0600)
	if err != nil {
		_ = os.Remove(dir)
		return nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		_ = removeDraft(path)
		return nil, context.Canceled
	}
	if e.drafts == nil {
		e.drafts = map[string]string{}
	}
	id := rand.Text()
	e.drafts[id] = path
	return map[string]string{"id": id, "path": path}, nil
}

func (e *Engine) readDraft(id string) (string, error) {
	e.mu.Lock()
	path := e.drafts[id]
	e.mu.Unlock()
	if path == "" {
		return "", os.ErrNotExist
	}
	d, err := e.local.ReadText(context.Background(), path, "utf-8")
	return d.Text, err
}

func (e *Engine) discardDraft(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	path := e.drafts[id]
	if path == "" {
		return nil
	}
	if err := removeDraft(path); err != nil {
		return err
	}
	delete(e.drafts, id)
	return nil
}

func removeDraft(file string) error {
	// Only remove the path created by this instance, never sibling files.
	if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Remove(filepath.Dir(file)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

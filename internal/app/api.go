package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bqshell/internal/files"
	"bqshell/internal/transport"
	"bqshell/internal/workspace"
)

type request struct {
	Session  string            `json:"session"`
	ID       string            `json:"id"`
	IDs      []string          `json:"ids"`
	Profile  workspace.Profile `json:"profile"`
	Password string            `json:"password"`
	State    workspace.Data    `json:"state"`
	Secrets  map[string]string `json:"secrets"`
	Cols     int               `json:"cols"`
	Rows     int               `json:"rows"`
	Text     string            `json:"text"`
	Bytes    []byte            `json:"bytes"`
	Path     string            `json:"path"`
	To       string            `json:"to"`
	Encoding string            `json:"encoding"`
	Mode     uint32            `json:"mode"`
	Flag     bool              `json:"flag"`
	PID      int               `json:"pid"`
	Host     workspace.Host    `json:"host"`
	Forward  transport.Forward `json:"forward"`
	Mapping  transport.Mapping `json:"mapping"`
	Answer   answer            `json:"answer"`
	Transfer transfer          `json:"transfer"`
	Document files.Document    `json:"document"`

	HostChange *workspace.HostChange `json:"hostChange"`
}

func (e *Engine) Call(method string, body json.RawMessage) (any, error) {
	var r request
	if len(body) > 0 {
		if err := json.Unmarshal(body, &r); err != nil {
			return nil, fmt.Errorf("请求参数无效: %w", err)
		}
	}
	switch method {
	case "init":
		return map[string]any{"state": e.store.Snapshot(), "home": e.local.Home(), "config": e.store.Dir, "user": os.Getenv("USER"), "shell": os.Getenv("SHELL")}, nil
	case "save":
		saved, err := e.store.SaveWithHostChange(r.State, r.Secrets, r.HostChange)
		if err != nil {
			return nil, err
		}
		// Only credential references can change during a save. Include cleared
		// references, but leave items created while the request ran untouched.
		refs := make(map[string]string, len(saved.Profiles)+len(saved.Proxies))
		for i := range saved.Profiles {
			p := &saved.Profiles[i]
			refs[p.ID] = p.SecretRef
		}
		for _, p := range saved.Proxies {
			refs[p.ID] = p.SecretRef
		}
		return refs, nil
	case "import":
		return workspace.PreviewConnections(r.Path)
	case "export.ssh":
		return e.store.ExportSSH(r.Path, r.IDs)
	case "backup.read":
		return workspace.OpenBackup(r.Path, r.Password)
	case "backup.write":
		return nil, e.store.ExportFile(r.Path, r.Password)
	case "sync.read", "sync.write":
		return e.syncBackup(method, r)
	case "themes":
		return workspace.Themes(r.Path)
	case "library.list":
		return workspace.InspectLibrary(r.Path)
	case "library.asset":
		data, err := workspace.Resource(r.Path, r.Text, r.ID)
		if err != nil {
			return nil, err
		}
		if r.Text == "image" {
			return imageURL(data)
		}
		return data, nil
	case "hosts":
		return e.store.Hosts(), nil
	case "host.change":
		return e.store.PendingHostChange(r.ID), nil
	case "host.forget":
		return nil, e.store.Forget(r.Host)
	case "key.info":
		return keyInfo(r.Path, r.Password)
	case "key.generate":
		return newKey(r.Path, r.Password, r.Text)
	case "key.public":
		return writeNew(r.Path, []byte(r.Text+"\n"), 0644)
	case "serial":
		return transport.SerialPorts()
	case "mapping.list":
		return e.mappings.List(), nil
	case "mapping.start":
		c, err := e.store.Resolve(workspace.Profile{ProxyID: r.Mapping.ProxyID}, "")
		if err != nil {
			return nil, err
		}
		if proxy := c.Proxy; proxy != nil && proxy.User != "" && proxy.Password == "" {
			if r.Password == "" {
				return nil, errors.New("此代理需要密码")
			}
			proxy.Password = r.Password
		}
		return e.mappings.Start(r.Mapping, c.Proxy)
	case "mapping.stop":
		return nil, e.mappings.Stop(r.ID)
	case "draft.create":
		return e.newDraft(r.Path, r.Text)
	case "draft.read":
		return e.readDraft(r.ID)
	case "draft.close":
		return nil, e.discardDraft(r.ID)
	case "preview.sample":
		return e.preview.Sample(context.Background())
	case "preview.sockets":
		return e.preview.Connections(context.Background())
	case "open":
		return e.open(r)
	case "close":
		e.disconnect(r.Session)
		return nil, nil
	case "reply":
		e.mu.Lock()
		ch := e.questions[r.Answer.ID]
		e.mu.Unlock()
		if ch != nil {
			select {
			case ch <- r.Answer:
			default:
			}
		}
		return nil, nil
	case "queue.add":
		return e.enqueue(r.Transfer)
	case "queue.list":
		return e.transfers.list(), nil
	case "queue.control":
		return nil, e.transfers.control(r.ID, r.Text)
	case "export.text":
		return nil, workspace.AtomicWrite(r.Path, []byte(r.Text))
	case "file.list", "file.stat", "file.mkdir", "file.create", "file.rename", "file.remove", "file.chmod", "file.read", "file.write", "file.image", "file.search":
		return e.file(method, &r)
	}
	s, err := e.get(r.Session)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(method, "system.") {
		if s.mon == nil {
			return nil, errors.New("此会话未启用系统监控")
		}
		switch method {
		case "system.sample":
			return s.mon.Sample(s.ctx)
		case "system.signal":
			if r.ID == "" {
				return nil, errors.New("无法核对进程启动时间")
			}
			return nil, s.mon.Signal(s.ctx, r.PID, r.Text, r.ID)
		case "system.sockets":
			return s.mon.Connections(s.ctx)
		case "system.speed":
			return s.mon.SpeedTest(s.ctx)
		}
	}
	if s.term == nil {
		return nil, errors.New("当前会话没有终端")
	}
	switch method {
	case "read":
		return s.read()
	case "write":
		data := r.Bytes
		if data == nil {
			data = []byte(r.Text)
		}
		for len(data) > 0 {
			n, err := s.term.Write(data)
			if err != nil {
				return nil, err
			}
			if n == 0 {
				return nil, io.ErrShortWrite
			}
			data = data[n:]
		}
		return nil, nil
	case "resize":
		return nil, s.term.Resize(r.Cols, r.Rows)
	case "record":
		return s.record(e.store.Dir, r.Flag)
	case "ping":
		ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
		defer cancel()
		d, err := s.term.Ping(ctx)
		return float64(d) / float64(time.Millisecond), err
	case "route":
		if s.term.SSH() == nil {
			return nil, errors.New("请选择已经连接的 SSH 主机")
		}
		addr, _, err := net.SplitHostPort(s.term.SSH().RemoteAddr().String())
		if err != nil {
			return nil, err
		}
		return route(s.ctx, addr)
	case "forward.start":
		return s.term.StartForward(r.Forward)
	case "forward.list":
		return s.term.Forwards(), nil
	case "forward.stop":
		return nil, s.term.StopForward(r.ID)
	}
	return nil, errors.New("未知的操作")
}

func (e *Engine) syncBackup(method string, r request) (any, error) {
	s, err := e.get(r.Session)
	if err != nil {
		return nil, err
	}
	if s.protocol != "ssh" && s.protocol != "sftp" {
		return nil, errors.New("同步需要已连接的 SSH 或 SFTP 会话")
	}
	if r.Password == "" || !strings.HasSuffix(strings.ToLower(r.Path), ".bqf") {
		return nil, errors.New("请输入加密口令和以 .bqf 结尾的远程文件路径")
	}
	f, ctx, err := e.fileSystem(s.id)
	if err != nil {
		return nil, err
	}
	if method == "sync.write" {
		b, err := e.store.Portable(r.Password)
		if err != nil {
			return nil, err
		}
		return f.WriteBlob(ctx, r.Path, b, r.ID)
	}
	b, rev, err := f.ReadBlob(ctx, r.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]bool{"missing": true}, nil
	}
	if err != nil {
		return nil, err
	}
	preview, err := workspace.ParseBackup(b, r.Password)
	if err != nil {
		return nil, err
	}
	return map[string]any{"preview": preview, "revision": rev}, nil
}

func (e *Engine) file(method string, r *request) (any, error) {
	f, parent, err := e.fileSystem(r.Session)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(parent, 90*time.Second)
	defer cancel()
	switch method {
	case "file.list":
		p, err := f.CanonicalDir(ctx, r.Path)
		if err != nil {
			return nil, err
		}
		list, err := f.List(ctx, p)
		if err != nil {
			return nil, err
		}
		if list == nil {
			list = []files.Entry{}
		}
		return map[string]any{"path": filepath.Clean(p), "home": f.Home(), "entries": list}, nil
	case "file.stat":
		return f.Stat(ctx, r.Path)
	case "file.mkdir":
		return nil, f.Mkdir(ctx, r.Path)
	case "file.create":
		return nil, f.Create(ctx, r.Path)
	case "file.rename":
		return nil, f.Rename(ctx, r.Path, r.To)
	case "file.remove":
		return nil, f.Remove(ctx, r.Path, r.Flag)
	case "file.chmod":
		return nil, f.Chmod(ctx, r.Path, r.Mode)
	case "file.read":
		return f.ReadText(ctx, r.Path, r.Encoding)
	case "file.write":
		return f.WriteText(ctx, r.Path, r.Document)
	case "file.image":
		b, err := f.ReadFile(ctx, r.Path, 16<<20)
		if err != nil {
			return nil, err
		}
		return imageURL(b)
	case "file.search":
		return f.Search(ctx, r.Path, r.Text, 2000)
	}
	return nil, errors.New("不支持的文件操作")
}

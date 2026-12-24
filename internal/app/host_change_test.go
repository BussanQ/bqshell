package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"bqshell/internal/transport"
	"bqshell/internal/workspace"
	"golang.org/x/crypto/ssh"
)

func TestEditRejectedHost(t *testing.T) {
	server := serve(t)
	store, err := workspace.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	e := New(store, func(name string, data any) {
		if name == "prompt" {
			t.Errorf("unexpected prompt: %v", data)
		}
	})
	defer e.Close()
	cfg := transport.Config{Protocol: "ssh", Host: "127.0.0.1", Port: server.port, User: "lab", Timeout: 2}
	p := workspace.Profile{ID: "target", Config: cfg}
	d := workspace.Empty()
	// Even when a jump resolves to the same address, its failed handshake
	// must not offer a replacement in the destination editor.
	jump := workspace.Profile{ID: "jump", Config: cfg}
	via := workspace.Profile{ID: "via", JumpID: jump.ID, Config: cfg}
	d.Profiles = []workspace.Profile{p, jump, via}
	call[any](t, e, "save", args{"state": d})
	addr := fmt.Sprintf("127.0.0.1:%d", server.port)
	old := workspace.Host{Address: addr, Algorithm: "ssh-rsa", Fingerprint: "previous"}
	if err := store.Verify(old, func() (bool, error) { return true, nil }); err != nil {
		t.Fatal(err)
	}
	reject := func(profile workspace.Profile) {
		t.Helper()
		b, _ := json.Marshal(args{"session": "rejected", "profile": profile, "password": "fixture"})
		if _, err := e.Call("open", b); err == nil || !strings.Contains(err.Error(), "指纹已变更") {
			t.Fatalf("expected host key rejection, got %v", err)
		}
	}
	pending := func(id string) *workspace.HostChange {
		return call[*workspace.HostChange](t, e, "host.change", args{"id": id})
	}
	reject(via)
	if pending(via.ID) != nil || pending(jump.ID) != nil {
		t.Fatal("jump handshake leaked into an editor")
	}

	fileOnly := p
	fileOnly.Protocol = "sftp"
	reject(fileOnly)
	change := pending(p.ID)
	if change == nil || change.Old.Fingerprint != old.Fingerprint || change.New.Fingerprint != ssh.FingerprintSHA256(server.public) || pending(jump.ID) != nil {
		t.Fatal("unexpected editor preview", change)
	}
	// Cancel by discarding the preview. Background saves and ordinary
	// retries must still see the old pin.
	d.Profiles[0].Note = "background"
	call[any](t, e, "save", args{"state": d})
	reject(p)
	if store.Hosts()[0].Fingerprint != old.Fingerprint {
		t.Fatal("unexpected replacement without explicit approval")
	}
	call[any](t, e, "save", args{"state": d, "hostChange": pending(p.ID)})
	if pending(p.ID) != nil {
		t.Fatal("approval not consumed")
	}
	for _, profile := range []workspace.Profile{p, fileOnly} {
		call[any](t, e, "open", args{"session": profile.Protocol, "profile": profile, "password": "fixture"})
		call[any](t, e, "close", args{"session": profile.Protocol})
	}
	reopened, err := workspace.Open(store.Dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	hosts := reopened.Hosts()
	if len(hosts) != 1 || hosts[0].Fingerprint != change.New.Fingerprint || hosts[0].Algorithm != server.public.Type() || hosts[0].Added == 0 {
		t.Fatal("replacement not persisted", hosts)
	}
}

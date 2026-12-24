package workspace

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"bqshell/internal/transport"
)

func TestHostChangeScope(t *testing.T) {
	s, err := Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	p := Profile{ID: "one", Config: transport.Config{Protocol: "sftp", Host: "[2001:DB8::1]"}}
	d := Empty()
	d.Profiles = []Profile{p, {ID: "two", Config: p.Config}}
	if _, err = s.Save(d, nil); err != nil {
		t.Fatal(err)
	}
	old := Host{Address: "[2001:db8::1]:22", Fingerprint: "old"}
	other := Host{Address: "[2001:db8::1]:2222", Fingerprint: "other"}
	for _, h := range []Host{old, other} {
		if err = s.Verify(h, func() (bool, error) { return true, nil }); err != nil {
			t.Fatal(err)
		}
	}
	before := s.Hosts()
	reject := func(fp string) *HostChange {
		t.Helper()
		h := Host{Address: old.Address, Fingerprint: fp}
		if err := s.VerifyProfile(p, h, func() (bool, error) { t.Fatal("unexpected prompt"); return false, nil }); err == nil {
			t.Fatal("accepted changed key", fp)
		}
		c := s.PendingHostChange(p.ID)
		if c == nil || c.New != h {
			t.Fatal("missing conflict", c)
		}
		return c
	}
	stale := reject("first")
	if err := s.Verify(old, nil); err != nil || s.PendingHostChange(p.ID) != nil {
		t.Fatal("trusted key did not invalidate the pending change", err)
	}
	reject("first")
	if _, err := s.SaveWithHostChange(d, nil, stale); err == nil {
		t.Fatal("accepted a stale approval after the original key returned")
	}
	stale = reject("first")
	change := reject("second")
	forged := *change
	forged.ProfileID = "two"
	for _, invalid := range []*HostChange{stale, &forged} {
		if _, err := s.SaveWithHostChange(d, nil, invalid); err == nil {
			t.Fatal("accepted wrong approval")
		}
	}
	moved := d
	moved.Profiles = slices.Clone(d.Profiles)
	moved.Profiles[0].Port = 2222
	if _, err = s.SaveWithHostChange(moved, nil, change); err == nil {
		t.Fatal("accepted changed destination")
	}
	for _, data := range []Data{moved, d} {
		if _, err = s.Save(data, nil); err != nil {
			t.Fatal(err)
		}
	}
	if s.PendingHostChange(p.ID) != nil || !slices.Equal(s.Hosts(), before) {
		t.Fatal("stale conflict survived a move or altered hosts")
	}
	change = reject("second")
	if _, err = s.SaveWithHostChange(d, nil, change); err != nil {
		t.Fatal(err)
	}
	d.Profiles[0].Note = "unrelated edit"
	if _, err = s.Save(d, nil); err != nil {
		t.Fatal(err)
	}
	third := reject("third")
	if _, err = s.SaveWithHostChange(d, nil, change); err == nil {
		t.Fatal("replayed approval")
	}
	if got := s.Hosts(); len(got) != 2 || got[0].Fingerprint != "second" || got[1] != before[1] {
		t.Fatal("unexpected host records", got)
	}
	if err := s.Forget(third.Old); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveWithHostChange(d, nil, third); err == nil || s.PendingHostChange(p.ID) != nil {
		t.Fatal("restored a forgotten record")
	}
}

func TestHostChangeFailedSave(t *testing.T) {
	for _, file := range []string{"workspace.json", "hosts.json"} {
		t.Run(file, func(t *testing.T) {
			s, err := Open(t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			p := Profile{ID: "one", Config: transport.Config{Protocol: "ssh", Host: "example.test", Port: 22}}
			d := Empty()
			d.Profiles = []Profile{p}
			if _, err = s.Save(d, nil); err != nil {
				t.Fatal(err)
			}
			h := Host{Address: "example.test:22", Fingerprint: "old"}
			if err = s.Verify(h, func() (bool, error) { return true, nil }); err != nil {
				t.Fatal(err)
			}
			h.Fingerprint = "new"
			if err = s.VerifyProfile(p, h, nil); err == nil {
				t.Fatal("missing rejection")
			}
			path := filepath.Join(s.Dir, file)
			if err = os.Rename(path, path+".bak"); err != nil {
				t.Fatal(err)
			}
			if err = os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
			d.Profiles[0].Note = "unsaved"
			if _, err = s.SaveWithHostChange(d, nil, s.PendingHostChange(p.ID)); err == nil {
				t.Fatal("save succeeded with blocked path")
			}
			if err = os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err = os.Rename(path+".bak", path); err != nil {
				t.Fatal(err)
			}
			reopened, err := Open(s.Dir, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, store := range []*Store{s, reopened} {
				if store.Hosts()[0].Fingerprint != "old" || store.Snapshot().Profiles[0].Note != "" {
					t.Fatal("partial save")
				}
			}
		})
	}
}

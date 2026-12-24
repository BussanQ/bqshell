package workspace

import (
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"bqshell/internal/transport"
)

type Host struct {
	Address     string `json:"address"`
	Algorithm   string `json:"algorithm"`
	Fingerprint string `json:"fingerprint"`
	Added       int64  `json:"added"`
}

// HostChange is a session-local observation, never part of a workspace or backup.
type HostChange struct {
	ProfileID string `json:"profileId"`
	JumpID    string `json:"jumpId"`
	ProxyID   string `json:"proxyId"`
	Token     string `json:"token"`
	Old       Host   `json:"old"`
	New       Host   `json:"new"`
}

func (c HostChange) matches(d Data) bool {
	for _, p := range d.Profiles {
		if p.ID != c.ProfileID {
			continue
		}
		if p.Deleted != 0 || (p.Protocol != "ssh" && p.Protocol != "sftp") || p.JumpID != c.JumpID || p.ProxyID != c.ProxyID {
			return false
		}
		addr, err := transport.SSHAddress(p.Host, p.Port)
		return err == nil && strings.ToLower(addr) == c.New.Address
	}
	return false
}

func (s *Store) PendingHostChange(id string) *HostChange {
	s.mu.Lock()
	defer s.mu.Unlock()
	if change, ok := s.hostChanges[id]; ok {
		return &change
	}
	return nil
}

func (s *Store) clearHostChanges(address string) {
	for id, c := range s.hostChanges {
		if c.Old.Address == address {
			delete(s.hostChanges, id)
		}
	}
}

func (s *Store) replacingHost(d Data, c HostChange) ([]Host, error) {
	pending, ok := s.hostChanges[c.ProfileID]
	i := slices.Index(s.hosts, c.Old)
	if !ok || pending != c || i < 0 || !c.matches(s.data) || !c.matches(d) {
		return nil, errors.New("连接或主机指纹已变化，请重新连接并核对指纹")
	}
	next := slices.Clone(s.hosts)
	next[i] = pending.New
	next[i].Added = time.Now().UnixMilli()
	return next, nil
}

func (s *Store) Hosts() []Host {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.hosts)
}

func (s *Store) Forget(h Host) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := slices.DeleteFunc(slices.Clone(s.hosts), func(old Host) bool { return old.Address == h.Address && old.Fingerprint == h.Fingerprint })
	if err := s.save("hosts.json", next); err != nil {
		return err
	}
	if len(next) != len(s.hosts) {
		s.clearHostChanges(h.Address)
	}
	s.hosts = next
	return nil
}

func (s *Store) Verify(h Host, ask func() (bool, error)) error {
	return s.VerifyProfile(Profile{}, h, ask)
}

// VerifyProfile rechecks the binding under the lock after a user prompt. Concurrent
// first connections to the same address cannot replace one another's pins.
func (s *Store) VerifyProfile(p Profile, h Host, ask func() (bool, error)) error {
	check := func() (bool, error) {
		for _, old := range s.hosts {
			if old.Address != h.Address {
				continue
			}
			// An intervening observation of a different key makes any
			// previously displayed replacement for this address stale.
			for id, c := range s.hostChanges {
				if c.New.Address == h.Address && c.New != h {
					delete(s.hostChanges, id)
				}
			}
			if old.Fingerprint == h.Fingerprint {
				return true, nil
			}
			hint := "请先与管理员核对，再到设置中移除旧指纹。"
			change := HostChange{ProfileID: p.ID, JumpID: p.JumpID, ProxyID: p.ProxyID, Old: old, New: h}
			if p.ID != "" && change.matches(s.data) {
				// Repeated retries against the same rejected key do not
				// invalidate an open editor, but a new observation does.
				if _, ok := s.hostChanges[p.ID]; !ok {
					change.Token = rand.Text()
					s.hostChanges[p.ID] = change
				}
				hint = "请与管理员核对新指纹，确认后编辑并保存该连接以覆盖旧指纹。"
			}
			return true, fmt.Errorf("主机 %s 的指纹已变更，连接已拒绝。\n已记录 %s\n本次 %s\n%s", h.Address, old.Fingerprint, h.Fingerprint, hint)
		}
		return false, nil
	}
	s.mu.Lock()
	found, err := check()
	s.mu.Unlock()
	if found {
		return err
	}
	save, err := ask()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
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

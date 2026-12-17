package monitor

import (
	"context"
	"net"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestLocalLinuxSample(t *testing.T) {
	m := New(nil)
	s, err := m.Sample(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if s.Cores == 0 || s.Memory.Total == 0 || len(s.Network) == 0 || len(s.Processes) == 0 || len(s.Disks) == 0 {
		t.Fatalf("local Linux sample incomplete: %v", s.Warnings)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	rows, err := m.Connections(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Local == ln.Addr().String() && row.State == "LISTEN" && row.Protocol == "TCP" {
			return
		}
	}
	t.Fatalf("local fixture listener missing, got %d socket(s)", len(rows))
}

func TestLinuxSignalOwnChild(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, "/bin/sh", "-c", "exec sleep 30")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if child.ProcessState == nil {
			_ = child.Process.Kill()
			_ = child.Wait()
		}
	}()
	m := New(nil)
	s, err := m.Sample(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range s.Processes {
		if p.PID != child.Process.Pid {
			continue
		}
		if p.StartID == "" {
			t.Fatal("missing start identifier for test helper")
		}
		if err := m.Signal(ctx, p.PID, "TERM", p.StartID); err != nil {
			t.Fatal(err)
		}
		if err := child.Wait(); err == nil || ctx.Err() != nil {
			t.Fatalf("test helper did not receive TERM: %v, %v", err, ctx.Err())
		}
		return
	}
	t.Fatal("test helper missing from sample")
}

// This assertion is limited to dedicated one-process containers, where
// every ps/awk is started by the sampling script.
func TestIsolatedSampler(t *testing.T) {
	if os.Getenv("BQ_MONITOR_ALONE") != "1" {
		t.Skip("requires an isolated PID namespace")
	}
	s, err := New(nil).Sample(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, p := range s.Processes {
		if p.PID == os.Getpid() {
			seen = true
		}
		if p.Name == "ps" || p.Name == "awk" || p.Name == "sh" {
			t.Errorf("sampler appeared: %+v", p)
		}
	}
	if !seen {
		t.Fatal("sampling removed unrelated processes")
	}
}

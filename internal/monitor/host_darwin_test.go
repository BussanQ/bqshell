package monitor

import (
	"encoding/json"
	"testing"
)

func TestMacCounters(t *testing.T) {
	s := newSample()
	macNetwork(s, "lo0 16384 <Link#1> 33 0 123 66 0 444 0\nen0 1500 <Link#3> a:b:c:d:e:f 17 0 777 22 0 888 0\nen0 1500 192.0.2 192.0.2.1 1 - 2 3 - 4 -\n")
	if len(s.Network) != 2 || s.Network[0].RX != 123 || s.Network[1].TX != 888 {
		t.Fatalf("network: %+v", s.Network)
	}
	macDiskIO(s, `+-o IOBlockStorageDriver
      "Statistics" = {"Bytes (Write)"=1234,"Bytes (Read)"=9001}
      "BSD Name" = "disk0"
      "BSD Name" = "disk0s1"
`)
	if len(s.IO) != 1 || s.IO[0].Name != "disk0" || s.IO[0].Read != 9001 || s.IO[0].Write != 1234 {
		t.Fatalf("storage: %+v", s.IO)
	}
	macProcesses(s, "42 1 user 4.2 123 R Mon Nov  2 10:24:15 2026 /Applications/Example App.app/Contents/MacOS/Example App\n")
	if s.Processes[0].Name != "Example App" || s.tasks[42].birth != "Mon Nov 2 10:24:15 2026" {
		t.Fatalf("process: %+v", s.Processes)
	}
}

func TestLocalMacSample(t *testing.T) {
	m := New(nil)
	for i := 0; i < 2; i++ {
		s, err := m.Sample(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if s.CPU < 0 || s.CPU > 100 || s.Cores == 0 || s.Memory.Total == 0 || s.Uptime == 0 || len(s.Processes) == 0 || len(s.Network) == 0 || len(s.Disks) == 0 {
			t.Fatalf("local sample incomplete, warnings: %v", s.Warnings)
		}
		if _, err := json.Marshal(s); err != nil {
			t.Fatal(err)
		}
		t.Logf("sample %d: cores=%d, disks=%d, storage counters=%d, interfaces=%d, processes=%d, warnings=%v",
			i, s.Cores, len(s.Disks), len(s.IO), len(s.Network), len(s.Processes), s.Warnings)
	}
}

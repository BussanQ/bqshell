package monitor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strings"
	"testing"
	"time"
)

const linuxFixture = `welcome
BQ_MACHINE demo 6.0 x86_64
BQ_OS "Example Linux"
BQ_MODEL Example CPU
BQ_CPU cpu 100 0 50 800 50 0 0 0 120 50
BQ_CPU cpu0 50 0 25 400 25 0 0 0
BQ_CPU cpu1 50 0 25 400 25 0 0 0
BQ_UP 250.2
BQ_LOAD 0.17 2.1 3.0
BQ_MEM MemTotal: 2000
BQ_MEM MemAvailable: 1000
BQ_MEM SwapTotal: 500
BQ_MEM SwapFree: 100
BQ_NET eth0 1000 400
BQ_IO nvme0n1 20 50
BQ_IO nvme0n1p1 20 50
BQ_BLOCK nvme0n1
BQ_DISK /dev/nvme0n1p1 ext4 200 170 20 90% /data files
BQ_PROC 1234 500 22 1 alice 0.2 100 S process name
BQ_PROC 4567 10 23 1 bob 0.7 50 R worker
BQ_COUNT 2
`

func TestLinuxSamplingRates(t *testing.T) {
	s := newSample()
	if err := parseLinux(linuxFixture, s); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.finish(nil, now)
	if s.OS != "Example Linux" || s.Host != "demo" || s.Uptime != 250 || s.Load[1] != 2.1 {
		t.Fatalf("host metadata: %+v", s.Snapshot)
	}
	if s.CPU != 15 || s.Cores != 2 || len(s.CPUByCore) != 2 || s.CPUByCore[0] != 15 {
		t.Fatalf("guest CPU ticks or iowait miscounted: %+v", s.Snapshot)
	}
	if s.Memory.Used != 1000*1024 || s.Swap.Used != 400*1024 || s.Disks[0].Mount != "/data files" {
		t.Fatal("wrong memory or mount point")
	}
	if len(s.IO) != 1 || s.IO[0].Read != 20*512 || s.Network[0].RXRate != 0 {
		t.Fatal("partition counted twice, sector size incorrect or first rate not zero")
	}
	if s.Processes[0].PID != 23 || s.Processes[1].Name != "process name" || s.Processes[1].Memory != 100*1024 {
		t.Fatal("wrong process order, command or resident memory")
	}
	data := strings.NewReplacer(
		"cpu 100 0 50 800 50", "cpu 200 0 100 1000 100",
		"BQ_UP 250.2", "BQ_UP 252.2",
		"eth0 1000 400", "eth0 2800 200",
		"nvme0n1 20 50", "nvme0n1 24 60",
		"1234 500", "1234 520",
		"4567 10", "5000 1000",
	).Replace(linuxFixture)
	next := newSample()
	if err := parseLinux(data, next); err != nil {
		t.Fatal(err)
	}
	next.finish(&s.baseline, now.Add(5*time.Second))
	if next.CPU != 37.5 || next.Network[0].RXRate != 900 || next.Network[0].TXRate != 0 || next.IO[0].WriteRate != 2560 {
		t.Fatalf("wrong interval or counter reset: %+v", next.Snapshot)
	}
	if next.Processes[0].CPU != 10 || next.Processes[1].CPU != 0.7 {
		t.Fatalf("wrong interval CPU or PID reuse handling: %+v", next.Processes)
	}
}

func TestPartialAndMalformedData(t *testing.T) {
	for _, data := range []string{"", "BQ_NOLINUX\n", "BQ_CPU cpu\nBQ_MEM bad\n"} {
		if err := parseLinux(data, newSample()); err == nil {
			t.Fatalf("accepted empty metrics: %q", data)
		}
	}
	s := newSample()
	if err := parseLinux("BQ_MEM MemTotal: 500\nBQ_MEM MemFree: 100\nBQ_MEM Cached: 60\nBQ_MEM Shmem: 10\nBQ_LOAD NaN +Inf -1\n", s); err != nil {
		t.Fatal(err)
	}
	s.finish(nil, time.Now())
	if s.Memory.Available != 150*1024 || s.Load != [3]float64{} || len(s.Warnings) == 0 {
		t.Fatalf("unexpected fallback: %+v", s.Snapshot)
	}
	b, err := json.Marshal(s.Snapshot)
	if err != nil || bytes.Contains(b, []byte(":null")) {
		t.Fatalf("snapshot should contain valid arrays: %s, %v", b, err)
	}
	if rate(5, 100, 1) != 0 || rate(500, 100, 0) != 0 || math.IsNaN(cpuPercent(ticks{}, ticks{})) {
		t.Fatal("invalid initial or reset rate")
	}
}

func TestOutputLimit(t *testing.T) {
	var b output
	n, err := io.Copy(&b, io.LimitReader(zeroReader{}, maxOutput*2))
	if n != maxOutput*2 || err != nil || b.buf.Len() > maxOutput {
		t.Fatalf("unexpected drain behavior: %d, %v, %d", n, err, b.buf.Len())
	}
	if _, err := b.result(nil); err == nil {
		t.Fatal("oversized result accepted")
	}
}

func TestSocketParsers(t *testing.T) {
	ss, err := parseLinuxSockets(`BQ_SS
tcp LISTEN 0 128 [::]:22 [::]:* users:(("sshd",pid=99,fd=3))
udp UNCONN 0 0 0.0.0.0:123 0.0.0.0:*
`)
	if err != nil || len(ss) != 2 || ss[0].PID != 99 || ss[0].Process != "sshd" || ss[1].PID != 0 {
		t.Fatalf("ss: %+v, %v", ss, err)
	}
	netstat, err := parseLinuxSockets(`BQ_NETSTAT
tcp6 0 0 :::80 :::* LISTEN 12/web server
udp 0 0 0.0.0.0:5353 0.0.0.0:* 102/dns
`)
	if err != nil || len(netstat) != 2 || netstat[0].Process != "web server" || netstat[1].State != "UNCONN" || netstat[1].PID != 102 {
		t.Fatalf("netstat: %+v, %v", netstat, err)
	}
	darwin := parseLsof("p123\ncapp\nf4\nPTCP\nn127.0.0.1:80->127.0.0.1:2000\nTST=ESTABLISHED\np456\nctool\nf3\nPUDP\nn*:2222\n")
	if len(darwin) != 2 || darwin[0].Remote != "127.0.0.1:2000" || darwin[0].PID != 123 || darwin[1].State != "UNCONN" || darwin[1].Process != "tool" {
		t.Fatalf("lsof: %+v", darwin)
	}
	if _, err := parseLinuxSockets("BQ_NONE\n"); err == nil {
		t.Fatal("missing socket provider must be reported")
	}
	proc, err := parseLinuxSockets("BQ_PROC_LE\ntcp 0100007F:0016 00000000:0000 0A\nudp6 00000000000000000000000001000000:0035 00000000000000000000000000000000:0000 07\n")
	if err != nil || len(proc) != 2 || proc[0].Local != "127.0.0.1:22" || proc[0].State != "LISTEN" || proc[1].Local != "[::1]:53" || proc[1].State != "UNCONN" {
		t.Fatalf("proc: %+v, %v", proc, err)
	}
	if procEndpoint("7F000001:01BB", false) != "127.0.0.1:443" || procEndpoint("bad:01BB", false) != "" {
		t.Fatal("big endian or malformed endpoint")
	}
}

func TestLocalGuards(t *testing.T) {
	m := New(nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := m.Sample(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("cancellation: %v", err)
	}
	if _, err := m.SpeedTest(t.Context()); err == nil {
		t.Fatal("local host must not trigger a speed test")
	}
	for _, pid := range []int{-1, 0, 1, 23456} {
		if err := m.Signal(t.Context(), pid, "TERM"); err == nil {
			t.Errorf("accepted unsafe or unsampled pid %d", pid)
		}
	}
}

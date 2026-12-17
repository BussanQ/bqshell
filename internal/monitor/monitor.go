package monitor

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	timeout      = 8 * time.Second
	maxProcesses = 4096
)

// Monitor owns rate baselines for exactly one host. The caller owns client,
// whose lifetime should match the associated terminal. No polling goroutines
// run between calls.
type Monitor struct {
	client       *ssh.Client
	slots        chan struct{}
	gate         chan struct{}
	testingSpeed atomic.Bool

	mu   sync.RWMutex
	last *baseline
}

// New selects the local machine if client is nil. Non-nil clients must support
// exec requests on a Linux host with a POSIX shell.
func New(client *ssh.Client) *Monitor {
	return &Monitor{client: client, slots: make(chan struct{}, 3), gate: make(chan struct{}, 1)}
}

type ticks struct{ busy, total uint64 }
type pair struct{ in, out uint64 }

type processRef struct {
	birth string
	ticks uint64
}

type baseline struct {
	when    time.Time
	uptime  float64
	cpu     map[string]ticks
	network map[string]pair
	io      map[string]pair
	tasks   map[int]processRef
}

type sample struct {
	Snapshot
	baseline
	coreNames []string
}

func newSample() *sample {
	return &sample{
		Snapshot: Snapshot{
			CPUByCore: []float64{}, Disks: []Disk{}, Network: []Interface{},
			IO: []DiskIO{}, Processes: []Process{}, Warnings: []string{},
		},
		baseline: baseline{
			cpu: make(map[string]ticks), network: make(map[string]pair),
			io: make(map[string]pair), tasks: make(map[int]processRef),
		},
	}
}

func (s *sample) warn(msg string) {
	s.Warnings = append(s.Warnings, msg)
}

func (s *sample) addCPU(name string, counter ticks) {
	if _, exists := s.cpu[name]; !exists && name != "cpu" {
		s.coreNames = append(s.coreNames, name)
	}
	s.cpu[name] = counter
}

// Sample performs one bounded read. Concurrent polls queue with the caller's
// deadline so a second poll cannot race the previous one and corrupt rates.
func (m *Monitor) Sample(ctx context.Context) (Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	select {
	case m.gate <- struct{}{}:
		defer func() { <-m.gate }()
	case <-ctx.Done():
		return Snapshot{}, ctx.Err()
	}
	s := newSample()
	var err error
	if m.client == nil {
		err = m.sampleLocal(ctx, s)
	} else {
		err = m.sampleLinux(ctx, s)
	}
	if ctx.Err() != nil {
		return Snapshot{}, ctx.Err()
	}
	if err != nil {
		return Snapshot{}, err
	}
	m.mu.RLock()
	prev := m.last
	m.mu.RUnlock()
	s.finish(prev, time.Now())
	m.mu.Lock()
	history := s.baseline
	m.last = &history
	m.mu.Unlock()
	return s.Snapshot, nil
}

func cpuPercent(now, prev ticks) float64 {
	if now.total < prev.total || now.busy < prev.busy {
		prev = ticks{}
	}
	if now.total == prev.total {
		return 0
	}
	return min(100, 100*float64(now.busy-prev.busy)/float64(now.total-prev.total))
}

func rate(now, prev uint64, dt float64) float64 {
	if now < prev || dt <= 0 {
		return 0
	}
	return float64(now-prev) / dt
}

func (s *sample) finish(prev *baseline, now time.Time) {
	s.when = now
	s.Timestamp = now.UnixMilli()
	s.Uptime = uint64(s.uptime)
	if len(s.coreNames) > 0 {
		s.Cores = len(s.coreNames)
	}
	if prev == nil || prev.uptime > s.uptime {
		prev = &baseline{}
	}
	// Prefer the target's uptime for SSH so irregular network delays do not
	// distort throughput. Fall back to the client's monotonic clock.
	dt := s.uptime - prev.uptime
	if dt <= 0 {
		dt = now.Sub(prev.when).Seconds()
	}
	if total, ok := s.cpu["cpu"]; ok {
		s.CPU = cpuPercent(total, prev.cpu["cpu"])
	}
	for _, name := range s.coreNames {
		s.CPUByCore = append(s.CPUByCore, cpuPercent(s.cpu[name], prev.cpu[name]))
	}
	for i := range s.Network {
		n := &s.Network[i]
		if old, ok := prev.network[n.Name]; ok {
			n.RXRate, n.TXRate = rate(n.RX, old.in, dt), rate(n.TX, old.out, dt)
		}
		s.network[n.Name] = pair{n.RX, n.TX}
	}
	for i := range s.IO {
		d := &s.IO[i]
		if old, ok := prev.io[d.Name]; ok {
			d.ReadRate, d.WriteRate = rate(d.Read, old.in, dt), rate(d.Write, old.out, dt)
		}
		s.io[d.Name] = pair{d.Read, d.Write}
	}
	// On Linux use process tick deltas when available. procps %CPU, the
	// fallback on the first sample, is an average over the process lifetime.
	nowCPU, oldCPU := s.cpu["cpu"].total, prev.cpu["cpu"].total
	if nowCPU > oldCPU {
		for i := range s.Processes {
			p := &s.Processes[i]
			cur, old := s.tasks[p.PID], prev.tasks[p.PID]
			if cur.birth != "" && cur.birth == old.birth && cur.ticks >= old.ticks && cur.ticks != 0 {
				p.CPU = min(100*float64(s.Cores), 100*float64(cur.ticks-old.ticks)*float64(s.Cores)/float64(nowCPU-oldCPU))
			}
		}
	}
	sort.Slice(s.Processes, func(i, j int) bool {
		a, b := s.Processes[i], s.Processes[j]
		if a.CPU != b.CPU {
			return a.CPU > b.CPU
		}
		if a.Memory != b.Memory {
			return a.Memory > b.Memory
		}
		return a.PID < b.PID
	})
	if s.ProcessCount > len(s.Processes) {
		s.warn(fmt.Sprintf("共 %d 个进程，当前显示 %d 个", s.ProcessCount, len(s.Processes)))
	}
}

// Signal operates only on a recently sampled process. The UI should confirm
// the target and pass the selected Process.StartID so a later sample cannot
// substitute another process that reused the same PID.
func (m *Monitor) Signal(ctx context.Context, pid int, signal string, startID ...string) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	switch signal {
	case "TERM", "KILL", "STOP", "CONT":
	default:
		return errors.New("不支持的进程信号")
	}
	if pid <= 1 || pid > math.MaxInt32 || (m.client == nil && (pid == os.Getpid() || pid == os.Getppid())) {
		return errors.New("不允许操作此进程")
	}
	m.mu.RLock()
	last := m.last
	m.mu.RUnlock()
	if last == nil || time.Since(last.when) > 2*time.Minute || last.tasks[pid].birth == "" {
		return errors.New("进程信息已失效，请刷新后再操作")
	}
	birth := last.tasks[pid].birth
	if len(startID) > 1 || (len(startID) == 1 && startID[0] != birth) {
		return errors.New("所选 PID 已变化，请重新选择进程")
	}
	if m.client == nil {
		return m.signalLocal(ctx, pid, signal, birth)
	}
	return m.signalLinux(ctx, pid, signal, birth)
}

func (m *Monitor) signalLinux(ctx context.Context, pid int, signal, birth string) error {
	start, err := strconv.ParseUint(birth, 10, 64)
	if err != nil {
		return errors.New("进程启动标识无效")
	}
	// Strip through the last closing parenthesis in /proc/PID/stat because
	// a process name may itself contain spaces or parentheses. With pid and
	// comm removed, starttime (field 22) is positional parameter 20.
	script := fmt.Sprintf(`set -f
IFS= read -r stat < /proc/%d/stat || exit 1
set -- ${stat##*) }
[ "${20}" = "%d" ] || exit 1
kill -%s %d
`, pid, start, signal, pid)
	if _, err := m.script(ctx, script); err != nil {
		return fmt.Errorf("操作失败，进程已变化或权限不足: %w", err)
	}
	return nil
}

func number(s string) uint64 {
	i, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0
	}
	return i
}

func decimal(s string) float64 {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
		return 0
	}
	return f
}

func capacity(total, available uint64) Capacity {
	available = min(available, total)
	return Capacity{Total: total, Available: available, Used: total - available}
}

func (s *sample) addProcess(fields []string, name string, ref processRef) {
	if len(fields) < 6 || len(s.Processes) >= maxProcesses {
		return
	}
	pid, err := strconv.Atoi(fields[0])
	if err != nil || pid <= 0 || pid > math.MaxInt32 {
		return
	}
	ppid, _ := strconv.Atoi(fields[1])
	if len(name) > 512 {
		name = name[:512]
	}
	s.Processes = append(s.Processes, Process{
		PID: pid, PPID: ppid, StartID: ref.birth, User: fields[2], CPU: decimal(fields[3]),
		Memory: number(fields[4]) * 1024, State: fields[5], Name: strings.ToValidUTF8(name, "�"),
	})
	s.tasks[pid] = ref
}

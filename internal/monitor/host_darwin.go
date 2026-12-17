package monitor

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func (m *Monitor) sampleLocal(ctx context.Context, s *sample) error {
	s.Host, _ = os.Hostname()
	s.Kernel, _ = unix.Sysctl("kern.osrelease")
	s.Arch, _ = unix.Sysctl("hw.machine")
	s.CPUModel, _ = unix.Sysctl("machdep.cpu.brand_string")
	version, _ := unix.Sysctl("kern.osproductversion")
	s.OS = strings.TrimSpace("macOS " + version)
	if boot, err := unix.SysctlTimeval("kern.boottime"); err == nil {
		s.uptime = max(0, time.Since(time.Unix(boot.Sec, int64(boot.Usec)*1000)).Seconds())
	}
	if err := macVitals(ctx, s); err != nil {
		return err
	}
	if data, err := unix.SysctlRaw("vm.swapusage"); err == nil && len(data) >= 24 {
		// xsw_usage begins with three 64-bit counters in bytes.
		s.Swap = Capacity{Total: binary.NativeEndian.Uint64(data),
			Available: binary.NativeEndian.Uint64(data[8:]), Used: binary.NativeEndian.Uint64(data[16:])}
	} else {
		s.warn("无法读取交换空间统计")
	}
	if err := macDisks(s); err != nil {
		s.warn("无法读取本地磁盘容量")
	}
	network, err := local(ctx, "", "/usr/sbin/netstat", "-ibn")
	if err == nil {
		macNetwork(s, network)
	}
	if len(s.Network) == 0 {
		s.warn("无法读取网卡统计")
	}
	devices, err := local(ctx, "", "/usr/sbin/ioreg", "-rd2", "-c", "IOBlockStorageDriver", "-l")
	if err == nil {
		macDiskIO(s, devices)
	}
	if len(s.IO) == 0 {
		s.warn("未找到提供读写统计的磁盘")
	}
	processes, err := local(ctx, "", "/bin/ps", "-axo", "pid=,ppid=,user=,%cpu=,rss=,state=,lstart=,comm=")
	if err == nil {
		macProcesses(s, processes)
	}
	if len(s.Processes) == 0 {
		s.warn("无法读取进程列表")
	}
	return ctx.Err()
}

func macDisks(s *sample) error {
	// MNT_NOWAIT uses cached kernel statistics and won't wait on network mounts.
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil {
		return err
	}
	volumes := make([]unix.Statfs_t, n+4)
	n, err = unix.Getfsstat(volumes, unix.MNT_NOWAIT)
	if err != nil {
		return err
	}
	for i := range min(n, len(volumes)) {
		v := &volumes[i]
		mount, device := unix.ByteSliceToString(v.Mntonname[:]), unix.ByteSliceToString(v.Mntfromname[:])
		if v.Flags&unix.MNT_LOCAL == 0 || !strings.HasPrefix(device, "/dev/") || v.Blocks == 0 {
			continue
		}
		if strings.HasPrefix(mount, "/System/") && mount != "/System/Volumes/Data" {
			continue
		}
		unit := uint64(v.Bsize)
		d := Disk{Device: device, Mount: mount, FS: unix.ByteSliceToString(v.Fstypename[:])}
		d.Total, d.Used = v.Blocks*unit, (v.Blocks-min(v.Blocks, v.Bfree))*unit
		d.Available = min(v.Blocks, v.Bavail) * unit
		s.Disks = append(s.Disks, d)
	}
	// Present the writable APFS data volume first. The read-only root usually
	// consumes just a fraction of the space in its shared APFS container.
	for i, d := range s.Disks {
		if d.Mount == "/System/Volumes/Data" {
			s.Disks[0], s.Disks[i] = d, s.Disks[0]
			break
		}
	}
	return nil
}

func macNetwork(s *sample, data string) {
	for line := range strings.SplitSeq(data, "\n") {
		f := strings.Fields(line)
		n := len(f)
		if n < 10 || !strings.HasPrefix(f[2], "<Link#") {
			continue
		}
		// The hardware address may be absent. Count from the final Coll field.
		s.Network = append(s.Network, Interface{
			Name: strings.TrimSuffix(f[0], "*"), RX: number(f[n-5]), TX: number(f[n-2]),
		})
	}
}

func macDiskIO(s *sample, data string) {
	var pending *DiskIO
	for line := range strings.SplitSeq(data, "\n") {
		if strings.Contains(line, "+-o IOBlockStorageDriver ") {
			pending = nil
			continue
		}
		if strings.Contains(line, `"Statistics" = {`) {
			read, write := storageNumber(line, `"Bytes (Read)"=`), storageNumber(line, `"Bytes (Write)"=`)
			pending = &DiskIO{Read: read, Write: write}
			continue
		}
		if _, name, ok := strings.Cut(line, `"BSD Name" = "`); ok && pending != nil {
			pending.Name, _, _ = strings.Cut(name, `"`)
			s.IO = append(s.IO, *pending)
			pending = nil
		}
	}
}

func storageNumber(line, key string) uint64 {
	_, tail, _ := strings.Cut(line, key)
	if i := strings.IndexAny(tail, ",}"); i >= 0 {
		tail = tail[:i]
	}
	return number(strings.TrimSpace(tail))
}

func macProcesses(s *sample, data string) {
	for line := range strings.SplitSeq(data, "\n") {
		f := strings.Fields(line)
		if len(f) < 12 {
			continue
		}
		s.ProcessCount++
		birth := strings.Join(f[6:11], " ")
		name := filepath.Base(strings.Join(f[11:], " "))
		s.addProcess(f[:6], name, processRef{birth: birth})
	}
}

func (m *Monitor) signalLocal(ctx context.Context, pid int, signal, birth string) error {
	data, err := local(ctx, "", "/bin/ps", "-p", strconv.Itoa(pid), "-o", "lstart=")
	if err != nil || strings.Join(strings.Fields(data), " ") != birth {
		return errors.New("进程已退出或启动标识发生变化，请刷新")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	sig := unix.SignalNum("SIG" + signal)
	if sig == 0 {
		return errors.New("不支持的进程信号")
	}
	if err := unix.Kill(pid, sig); err != nil {
		return fmt.Errorf("无法操作进程: %w", err)
	}
	return nil
}

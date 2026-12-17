//go:build darwin && !cgo

package monitor

import (
	"context"
	"strings"

	"golang.org/x/sys/unix"
)

// Pure Go builds do not have Mach bindings. The standard command-line tools
// still provide aggregate CPU, load and a page-based memory estimate.
func macVitals(ctx context.Context, s *sample) error {
	data, err := local(ctx, "", "/usr/bin/top", "-l", "1", "-n", "0")
	if err != nil {
		return err
	}
	cores, _ := unix.SysctlUint32("hw.logicalcpu")
	s.Cores = int(cores)
	for line := range strings.SplitSeq(data, "\n") {
		f := strings.Fields(line)
		if strings.HasPrefix(line, "Load Avg:") && len(f) >= 5 {
			for i := range s.Load {
				s.Load[i] = decimal(strings.TrimSuffix(f[2+i], ","))
			}
		}
		if strings.HasPrefix(line, "CPU usage:") && len(f) >= 8 {
			s.CPU = 100 - min(100, decimal(strings.TrimSuffix(f[6], "%")))
		}
	}
	total, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return err
	}
	data, err = local(ctx, "", "/usr/bin/vm_stat")
	if err != nil {
		return err
	}
	var available uint64
	for line := range strings.SplitSeq(data, "\n") {
		key, value, _ := strings.Cut(line, ":")
		if key == "Pages free" || key == "Pages inactive" {
			available += number(strings.TrimSuffix(strings.TrimSpace(value), "."))
		}
	}
	s.Memory = capacity(total, available*uint64(unix.Getpagesize()))
	return nil
}

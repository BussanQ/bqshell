//go:build darwin && cgo

package monitor

/*
#include <mach/mach.h>
#include <mach/processor_info.h>
#include <stdlib.h>
#include <unistd.h>

typedef struct {
    uint64_t busy, total;
} cpu_sample;

typedef struct {
    uint64_t available;
    double load[3];
    unsigned int count;
    cpu_sample cores[512];
} host_sample;

// The Mach APIs return cumulative CPU ticks. Reading them directly avoids
// keeping a "top" subprocess alive or sleeping between two internal samples.
static kern_return_t read_host(host_sample *s) {
    host_t host = mach_host_self();
    vm_statistics64_data_t vm;
    mach_msg_type_number_t count = HOST_VM_INFO64_COUNT;
    kern_return_t err = host_statistics64(host, HOST_VM_INFO64, (host_info64_t)&vm, &count);
    if (err == KERN_SUCCESS) {
        s->available = ((uint64_t)vm.free_count + vm.inactive_count) * getpagesize();
        getloadavg(s->load, 3);
        processor_info_array_t info = NULL;
        natural_t n = 0;
        err = host_processor_info(host, PROCESSOR_CPU_LOAD_INFO, &n, &info, &count);
        if (err == KERN_SUCCESS) {
            processor_cpu_load_info_t cpus = (processor_cpu_load_info_t)info;
            s->count = n < 512 ? n : 512;
            for (unsigned i = 0; i < s->count; i++) {
                natural_t *ticks = cpus[i].cpu_ticks;
                s->cores[i].busy = (uint64_t)ticks[CPU_STATE_USER] + ticks[CPU_STATE_NICE] + ticks[CPU_STATE_SYSTEM];
                s->cores[i].total = s->cores[i].busy + ticks[CPU_STATE_IDLE];
            }
            vm_deallocate(mach_task_self(), (vm_address_t)info, count * sizeof(integer_t));
        }
    }
    mach_port_deallocate(mach_task_self(), host);
    return err;
}
*/
import "C"

import (
	"context"
	"fmt"
	"strconv"

	"golang.org/x/sys/unix"
)

func macVitals(ctx context.Context, s *sample) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var metrics C.host_sample
	if rc := C.read_host(&metrics); rc != 0 {
		return fmt.Errorf("获取 macOS 系统计数器失败 (%d)", rc)
	}
	total, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return err
	}
	s.Memory = capacity(total, uint64(metrics.available))
	for i, load := range metrics.load {
		s.Load[i] = float64(load)
	}
	var all ticks
	for i := range int(metrics.count) {
		v := metrics.cores[i]
		t := ticks{busy: uint64(v.busy), total: uint64(v.total)}
		s.addCPU("cpu"+strconv.Itoa(i), t)
		all.busy += t.busy
		all.total += t.total
	}
	s.addCPU("cpu", all)
	return nil
}

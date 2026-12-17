package monitor

import (
	"context"
	"errors"
	"strings"
)

const shellEnv = `LC_ALL=C
PATH=/usr/bin:/bin:/usr/sbin:/sbin
export LC_ALL PATH
`

// All records carry a fixed prefix. No target file is sourced or evaluated.
// Keep the process command name (comm) only, never args or environ. GNU ps
// sorts before truncation, BusyBox provides an alternate reduced ps format.
const linuxSample = shellEnv + `
if [ ! -r /proc/stat ]; then
  echo BQ_NOLINUX
  exit 0
fi
printf 'BQ_MACHINE %s %s %s\n' "$(uname -n)" "$(uname -r)" "$(uname -m)"
awk '/^PRETTY_NAME=/ {sub(/^PRETTY_NAME=/,""); print "BQ_OS", $0; exit}' /etc/os-release 2>/dev/null
awk -F ': *' '/^(model name|Hardware|Processor)[[:space:]]*:/ {print "BQ_MODEL", $2; exit}' /proc/cpuinfo 2>/dev/null
set --
for file in /proc/stat /proc/uptime /proc/loadavg /proc/meminfo /proc/net/dev /proc/diskstats; do
  if [ -r "$file" ]; then set -- "$@" "$file"; fi
done
awk '
FILENAME == "/proc/stat" && $1 ~ /^cpu[0-9]*$/ {print "BQ_CPU", $0}
FILENAME == "/proc/uptime" {print "BQ_UP", $1}
FILENAME == "/proc/loadavg" {print "BQ_LOAD", $1, $2, $3}
FILENAME == "/proc/meminfo" && $1 ~ /^(MemTotal|MemFree|MemAvailable|Cached|Buffers|SReclaimable|Shmem|SwapTotal|SwapFree):$/ {print "BQ_MEM", $1, $2}
FILENAME == "/proc/net/dev" && NF >= 10 && $1 ~ /:$/ {sub(/:$/, "", $1); print "BQ_NET", $1, $2, $10}
FILENAME == "/proc/diskstats" && NF >= 10 && $3 !~ /^(loop|ram|zram|fd|sr)[0-9]+$/ {print "BQ_IO", $3, $6, $10}
' "$@"
for file in /sys/block/*; do
  if [ -d "$file" ]; then printf 'BQ_BLOCK %s\n' "${file##*/}"; fi
done
(df -kPlT 2>/dev/null || df -kPT 2>/dev/null) | awk 'NR > 1 && $2 !~ /^(tmpfs|devtmpfs|squashfs|ramfs|efivarfs)$/ && $3 > 0 {print "BQ_DISK", $0}'
(
  if command -v ps >/dev/null 2>&1; then
    ps -e -o pid=,ppid=,user=,pcpu=,rss=,stat=,comm= --sort=-pcpu 2>/dev/null ||
    ps -o pid,ppid,user,rss,stat,comm 2>/dev/null | awk 'NR>1 {print $1,$2,$3,0,$4,$5,substr($0,index($0,$6))}'
  else
    # Minimal images may only expose procfs. Read numeric UIDs directly.
    for file in /proc/[0-9]*/status; do printf '%s\n' "$file"; done | awk '
    {
      file=$0
      name=state=pid=ppid=uid=""
      rss=0
      while ((getline line < file) > 0) {
        split(line, f, " ")
        if (f[1]=="Name:") {sub(/^Name:[[:space:]]*/, "", line); name=line}
        if (f[1]=="State:") state=f[2]
        if (f[1]=="Pid:") pid=f[2]
        if (f[1]=="PPid:") ppid=f[2]
        if (f[1]=="Uid:") uid=f[2]
        if (f[1]=="VmRSS:") {rss=f[2]; break}
      }
      close(file)
      if (pid!="") print pid,ppid,uid,0,rss,state,name
    }'
  fi
) | awk -v sampler="$$" '
# A short-lived ps or awk can dominate the lifetime CPU column. Exclude
# just this sampling shell and its pipeline, independent of process names.
function collecting(pid, depth) {
  for (depth=0; depth<8 && pid>0; depth++) {
    if (pid==sampler) return 1
    if (!(pid in parent)) break
    pid=parent[pid]
  }
  return 0
}
$1 ~ /^[0-9]+$/ && NF >= 7 {
  count++
  if (count > 4096) next
  parent[$1]=$2
  ids[count]=$1
  file = "/proc/" $1 "/stat"
  start = "-"
  ticks = 0
  if ((getline line < file) > 0) {
    sub(/^.*\) /, "", line)
    if (split(line, stat, " ") >= 20) {
      start = stat[20]
      ticks = stat[12] + stat[13]
    }
  }
  close(file)
  $1 = $1
  lines[count]=sprintf("BQ_PROC %s %.0f %s", start, ticks, $0)
}
END {
  for (i=1; i<=count && i<=4096; i++) {
    if (collecting(ids[i])) skipped++
    else print lines[i]
  }
  print "BQ_COUNT", count-skipped
}'
`

func (m *Monitor) sampleLinux(ctx context.Context, s *sample) error {
	data, err := m.script(ctx, linuxSample)
	if err != nil {
		return err
	}
	return parseLinux(data, s)
}

func parseLinux(data string, s *sample) error {
	mem := map[string]uint64{}
	whole := map[string]bool{}
	devices := []DiskIO{}
	s.OS = "Linux"
	for line := range strings.SplitSeq(data, "\n") {
		if !strings.HasPrefix(line, "BQ_") {
			continue
		}
		kind, value, _ := strings.Cut(line, " ")
		fields := strings.Fields(value)
		switch kind {
		case "BQ_NOLINUX":
			return errors.New("远程监控需要 Linux 和可读的 /proc 文件系统")
		case "BQ_MACHINE":
			if len(fields) == 3 {
				s.Host, s.Kernel, s.Arch = fields[0], fields[1], fields[2]
			}
		case "BQ_OS":
			s.OS = strings.Trim(value, "\"' \t\r")
		case "BQ_MODEL":
			s.CPUModel = strings.TrimSpace(value)
		case "BQ_CPU":
			if len(fields) < 5 {
				continue
			}
			// Exclude guest/guest_nice: Linux includes them in user/nice.
			var cpu ticks
			for i, f := range fields[1:min(9, len(fields))] {
				n := number(f)
				cpu.total += n
				if i != 3 && i != 4 { // idle, iowait
					cpu.busy += n
				}
			}
			s.addCPU(fields[0], cpu)
		case "BQ_UP":
			s.uptime = decimal(value)
		case "BQ_LOAD":
			if len(fields) == 3 {
				for i, f := range fields {
					s.Load[i] = decimal(f)
				}
			}
		case "BQ_MEM":
			if len(fields) == 2 {
				mem[strings.TrimSuffix(fields[0], ":")] = number(fields[1]) * 1024
			}
		case "BQ_NET":
			if len(fields) == 3 {
				s.Network = append(s.Network, Interface{Name: fields[0], RX: number(fields[1]), TX: number(fields[2])})
			}
		case "BQ_IO":
			if len(fields) == 3 {
				// The kernel's diskstats sectors are units of 512 bytes.
				devices = append(devices, DiskIO{
					Name: fields[0], Read: number(fields[1]) * 512, Write: number(fields[2]) * 512,
				})
			}
		case "BQ_BLOCK":
			whole[value] = true
		case "BQ_DISK":
			if len(fields) >= 7 && number(fields[2]) > 0 {
				s.Disks = append(s.Disks, Disk{
					Device: fields[0], FS: fields[1], Mount: strings.Join(fields[6:], " "),
					Capacity: Capacity{
						Total: number(fields[2]) * 1024, Used: number(fields[3]) * 1024,
						Available: number(fields[4]) * 1024,
					},
				})
			}
		case "BQ_PROC":
			if len(fields) >= 9 {
				ref := processRef{}
				if number(fields[0]) > 0 {
					ref = processRef{birth: fields[0], ticks: number(fields[1])}
				}
				s.addProcess(fields[2:8], strings.Join(fields[8:], " "), ref)
			}
		case "BQ_COUNT":
			s.ProcessCount = int(number(value))
		}
	}
	if s.cpu["cpu"].total == 0 && mem["MemTotal"] == 0 {
		return errors.New("未收到 Linux 指标，请检查远端 sh、awk 和 /proc 权限")
	}
	for _, d := range devices {
		if len(whole) == 0 || whole[d.Name] {
			s.IO = append(s.IO, d)
		}
	}
	avail, ok := mem["MemAvailable"]
	if !ok {
		avail = mem["MemFree"] + mem["Cached"] + mem["Buffers"] + mem["SReclaimable"]
		avail -= min(avail, mem["Shmem"])
	}
	s.Memory = capacity(mem["MemTotal"], avail)
	s.Swap = capacity(mem["SwapTotal"], mem["SwapFree"])
	if s.CPUModel == "" {
		s.CPUModel = s.Arch
	}
	if len(s.cpu) == 0 || s.Memory.Total == 0 {
		s.warn("CPU 或内存数据不完整")
	}
	if len(s.Disks) == 0 {
		s.warn("未获取到本地磁盘容量，请检查 df")
	}
	if len(s.Network) == 0 {
		s.warn("未获取到网卡统计")
	}
	if len(s.Processes) == 0 {
		s.warn("未获取到进程列表，请检查 ps")
	}
	return nil
}

package monitor

import (
	"context"
	"encoding/hex"
	"errors"
	"net/netip"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
)

const linuxSockets = shellEnv + `
if command -v ss >/dev/null 2>&1; then
  echo BQ_SS
  ss -H -n -a -t -u -p && exit 0
fi
if command -v netstat >/dev/null 2>&1; then
  echo BQ_NETSTAT
  netstat -antup && exit 0
fi
if [ -r /proc/net/tcp ]; then
  # Minimal images need no additional package. procfs emits addresses as
  # native-endian 32-bit words, even for IPv6.
  endian=$(printf '\001\000' | od -An -tu2 2>/dev/null | awk '{print $1}')
  if [ "$endian" = 256 ]; then echo BQ_PROC_BE; else echo BQ_PROC_LE; fi
  for proto in tcp tcp6 udp udp6; do
    if [ -r "/proc/net/$proto" ]; then
      awk -v proto="$proto" 'NR > 1 {print proto, $2, $3, $4}' "/proc/net/$proto"
    fi
  done
else
  echo BQ_NONE
fi
`

// Connections reads the current host's existing socket table on demand.
// Numeric output avoids DNS lookups. No connection or probe is initiated.
func (m *Monitor) Connections(ctx context.Context) ([]Socket, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var rows []Socket
	if m.client == nil && runtime.GOOS == "darwin" {
		data, err := local(ctx, "", "/usr/sbin/lsof", "-nP", "-iTCP", "-iUDP", "-FpcfnPT")
		if err != nil {
			return nil, err
		}
		rows = parseLsof(data)
	} else {
		data, err := m.script(ctx, linuxSockets)
		if err != nil {
			return nil, err
		}
		rows, err = parseLinuxSockets(data)
		if err != nil {
			return nil, err
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if (a.State == "LISTEN") != (b.State == "LISTEN") {
			return a.State == "LISTEN"
		}
		if a.Local != b.Local {
			return a.Local < b.Local
		}
		return a.Remote < b.Remote
	})
	return rows, nil
}

func parseLsof(data string) []Socket {
	rows := []Socket{}
	var owner string
	var pid int
	var row Socket
	flush := func() {
		if row.Local == "" || (row.Protocol != "TCP" && row.Protocol != "UDP") {
			return
		}
		if row.State == "" && row.Protocol == "UDP" {
			row.State = "UNCONN"
			if row.Remote != "" {
				row.State = "ESTAB"
			}
		}
		rows = append(rows, row)
	}
	for line := range strings.SplitSeq(data, "\n") {
		if len(line) == 0 {
			continue
		}
		value := line[1:]
		switch line[0] {
		case 'p':
			flush()
			row, owner = Socket{}, ""
			pid, _ = strconv.Atoi(value)
		case 'c':
			owner = value
		case 'f':
			flush()
			row = Socket{PID: pid, Process: owner}
		case 'P':
			row.Protocol = value
		case 'n':
			row.Local, row.Remote, _ = strings.Cut(value, "->")
		case 'T':
			if state, ok := strings.CutPrefix(value, "ST="); ok {
				row.State = state
			}
		}
	}
	flush()
	return rows
}

var ownerPattern = regexp.MustCompile(`\("([^"]*)",pid=(\d+)`)

func parseLinuxSockets(data string) ([]Socket, error) {
	rows := []Socket{}
	mode := ""
	for line := range strings.SplitSeq(data, "\n") {
		switch line {
		case "BQ_SS", "BQ_NETSTAT", "BQ_PROC_LE", "BQ_PROC_BE", "BQ_NONE":
			rows = rows[:0]
			mode = line
			continue
		}
		f := strings.Fields(line)
		if len(f) < 4 || mode == "" {
			continue
		}
		proto := strings.ToUpper(strings.TrimSuffix(strings.TrimSuffix(f[0], "6"), "4"))
		if proto != "TCP" && proto != "UDP" {
			continue
		}
		row := Socket{Protocol: proto}
		switch mode {
		case "BQ_PROC_LE", "BQ_PROC_BE":
			row.Local = procEndpoint(f[1], mode == "BQ_PROC_LE")
			row.Remote = procEndpoint(f[2], mode == "BQ_PROC_LE")
			if row.Local == "" || row.Remote == "" {
				continue
			}
			row.State = procStates[f[3]]
			if proto == "UDP" && f[3] == "07" {
				row.State = "UNCONN"
			}
		case "BQ_SS":
			if len(f) < 6 {
				continue
			}
			row.State, row.Local, row.Remote = f[1], f[4], f[5]
			if parts := ownerPattern.FindStringSubmatch(line); len(parts) > 0 {
				row.Process, row.PID = parts[1], int(number(parts[2]))
			}
		case "BQ_NETSTAT":
			if len(f) < 5 {
				continue
			}
			row.Local, row.Remote = f[3], f[4]
			i := 5
			if len(f) > i && f[i] != "-" && !strings.Contains(f[i], "/") {
				row.State = f[i]
				i++
			}
			if row.State == "" && proto == "UDP" {
				row.State = "UNCONN"
			}
			if len(f) > i {
				if pid, owner, ok := strings.Cut(strings.Join(f[i:], " "), "/"); ok {
					row.PID, row.Process = int(number(pid)), owner
				}
			}
		}
		rows = append(rows, row)
	}
	if mode == "" || mode == "BQ_NONE" {
		return nil, errors.New("查看网络连接需要远端提供 ss、netstat 或可读的 /proc/net")
	}
	return rows, nil
}

var procStates = map[string]string{
	"01": "ESTAB", "02": "SYN-SENT", "03": "SYN-RECV", "04": "FIN-WAIT-1",
	"05": "FIN-WAIT-2", "06": "TIME-WAIT", "07": "CLOSE", "08": "CLOSE-WAIT",
	"09": "LAST-ACK", "0A": "LISTEN", "0B": "CLOSING", "0C": "NEW-SYN-RECV",
}

func procEndpoint(value string, littleEndian bool) string {
	host, port, ok := strings.Cut(value, ":")
	if !ok || (len(host) != 8 && len(host) != 32) {
		return ""
	}
	data, err := hex.DecodeString(host)
	if err != nil {
		return ""
	}
	if littleEndian {
		for i := 0; i < len(data); i += 4 {
			slices.Reverse(data[i : i+4])
		}
	}
	addr, _ := netip.AddrFromSlice(data)
	n, err := strconv.ParseUint(port, 16, 16)
	if err != nil {
		return ""
	}
	return netip.AddrPortFrom(addr, uint16(n)).String()
}

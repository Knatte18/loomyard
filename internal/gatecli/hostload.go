// hostload.go reads how busy this machine's CPUs are from the kernel's CPU counters.
// A host busy with other work slows every test it runs, so a timing taken on it depends on that load.

package gatecli

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"
)

// hostLoadProbe returns the share of this machine's CPU time, from 0 to 1, that was busy over a short window.
// A probe also reports 0 when no load could be measured, as off Linux or when ctx ends during the window.
type hostLoadProbe func(ctx context.Context) float64

// loadedHostBusyShare is the busy share of the host's CPU time at which timings stop counting.
// Past it, other work held at least half the CPUs, so wall time measures that work as much as the tests themselves.
const loadedHostBusyShare = 0.5

// hostLoadWindow is how long a probe of the host's load watches its CPU counters.
const hostLoadWindow = time.Second

// procStatPath is the Linux file whose first line sums the time every CPU of the host spent in each state.
const procStatPath = "/proc/stat"

// probeHostLoad returns the busy share of this machine's CPU time over hostLoadWindow, read from procStatPath.
// It also returns 0 when no load could be measured, as off Linux or when ctx ends during the window.
func probeHostLoad(ctx context.Context) float64 {
	before, ok := readCPUTimes()
	if !ok {
		return 0
	}
	timer := time.NewTimer(hostLoadWindow)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return 0
	case <-timer.C:
	}
	after, ok := readCPUTimes()
	if !ok {
		return 0
	}
	share, _ := busyShare(before, after)
	return share
}

// cpuTimes is the host's CPU time summed over its CPUs, in clock ticks, split into busy and idle time.
type cpuTimes struct {
	busy uint64
	idle uint64
}

// readCPUTimes returns the host's CPU times from procStatPath, and reports whether they could be read.
func readCPUTimes() (cpuTimes, bool) {
	data, err := os.ReadFile(procStatPath)
	if err != nil {
		return cpuTimes{}, false
	}
	return parseCPUTimes(string(data))
}

// parseCPUTimes returns the CPU times from the summed `cpu` line that opens stat, a /proc/stat text,
// and reports whether that line could be read.
// Idle time is the idle and iowait fields, and busy time the user, nice, system, irq, softirq and steal fields;
// the guest fields are left out, since user already counts them.
func parseCPUTimes(stat string) (cpuTimes, bool) {
	line, _, _ := strings.Cut(stat, "\n")
	fields := strings.Fields(line)
	const counted = 8
	if len(fields) <= counted || fields[0] != "cpu" {
		return cpuTimes{}, false
	}
	var ticks [counted]uint64
	for i := range ticks {
		value, err := strconv.ParseUint(fields[i+1], 10, 64)
		if err != nil {
			return cpuTimes{}, false
		}
		ticks[i] = value
	}
	user, nice, system, idle, iowait, irq, softirq, steal := ticks[0], ticks[1], ticks[2], ticks[3], ticks[4], ticks[5], ticks[6], ticks[7]
	return cpuTimes{busy: user + nice + system + irq + softirq + steal, idle: idle + iowait}, true
}

// busyShare returns the share of the CPU time passed from before to after that was busy,
// and reports whether it could be computed.
// after must count at least as much as before in busy and idle time,
// and some time must pass between them.
func busyShare(before, after cpuTimes) (float64, bool) {
	if after.busy < before.busy || after.idle < before.idle {
		return 0, false
	}
	busy, idle := after.busy-before.busy, after.idle-before.idle
	if busy+idle == 0 {
		return 0, false
	}
	return float64(busy) / float64(busy+idle), true
}

// Package cpuload measures how busy the CPUs are that this process may use.
// Work beside a program slows it, so a time measured then depends on that load.
//
// A process may be held to some of its machine's CPUs, by its affinity or by its cgroup's CPU set.
// The load is that of those CPUs alone, since the rest of the machine takes none of its work.
// A limit on CPU time, or one that a virtual machine's host sets, shows in no measurement.
package cpuload

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/lymnet/netlog"
)

// window is how long a measurement watches the kernel's CPU counters.
const window = time.Second

// statPath is the Linux file whose `cpu<N>` lines hold the time each CPU spent in each state.
const statPath = "/proc/stat"

// BusyShare returns the share, from 0 to 1, of the time of the CPUs this process may use that was busy over one second.
// It counts every process on them, the caller's own included.
// It is 0 when no load could be measured, as off Linux or when ctx ends during that second.
func BusyShare(ctx context.Context) float64 {
	cpus, err := allowedCPUs()
	if err != nil {
		netlog.Debug("cpuload: the CPUs this process may use did not read, so no load is measured", "err", err)
		return 0
	}
	before, ok := readTimes(cpus)
	if !ok {
		return 0
	}
	timer := time.NewTimer(window)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return 0
	case <-timer.C:
	}
	after, ok := readTimes(cpus)
	if !ok {
		return 0
	}
	share, _ := busyShare(before, after)
	return share
}

// cpuTimes is CPU time summed over some CPUs, in clock ticks, split into busy and idle time.
type cpuTimes struct {
	busy uint64
	idle uint64
}

// readTimes returns the times of the CPUs numbered cpus from statPath, and reports whether they could be read.
func readTimes(cpus []int) (cpuTimes, bool) {
	data, err := os.ReadFile(statPath)
	if err != nil {
		netlog.Debug("cpuload: the CPU counters did not read, so no load is measured", "err", err)
		return cpuTimes{}, false
	}
	return parseTimes(string(data), cpus)
}

// parseTimes returns the summed times of the CPUs numbered cpus in stat, a /proc/stat text.
// It reports false when the line of one of them is missing or does not read.
func parseTimes(stat string, cpus []int) (cpuTimes, bool) {
	unread := make(map[string]bool, len(cpus))
	for _, cpu := range cpus {
		unread["cpu"+strconv.Itoa(cpu)] = true
	}
	var sum cpuTimes
	for line := range strings.Lines(stat) {
		fields := strings.Fields(line)
		if len(fields) == 0 || !unread[fields[0]] {
			continue
		}
		times, ok := parseLine(fields)
		if !ok {
			return cpuTimes{}, false
		}
		sum.busy += times.busy
		sum.idle += times.idle
		delete(unread, fields[0])
	}
	return sum, len(unread) == 0
}

// parseLine returns the times in fields, the words of one CPU's line, and reports whether they could be read.
// Idle time is the idle and iowait fields, and busy time the user, nice, system, irq, softirq and steal fields;
// the guest fields are left out, since user already counts them.
func parseLine(fields []string) (cpuTimes, bool) {
	const counted = 8
	if len(fields) <= counted {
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

// busyShare returns the busy share of the CPU time passed from before to after.
// It reports false when a counter went back or no time passed.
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

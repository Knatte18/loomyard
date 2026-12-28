// recordedprocess.go tells whether the process a record names still runs, and not a later one under the same pid.

package proc

import "strconv"

// StartReading returns a reading of when the process identified by pid started, for a record to hold beside the pid.
// No later process under that pid has the same reading.
func StartReading(pid int) (string, bool) {
	if started, ok := StartTime(pid); ok {
		return started, true
	}
	// Windows has no start time in ticks, only the creation time.
	created, ok := CreationTime(pid)
	if !ok {
		return "", false
	}
	return strconv.FormatInt(created.UnixNano(), 10), true
}

// RecordedProcessRuns reports whether the process a record names by pid and start still runs.
// start is the start reading the record holds, or empty when it holds none:
// such a record is judged by its pid alone.
// A process that exited and is not yet reaped does not run, and a pid of zero or below names no process.
func RecordedProcessRuns(pid int, start string) bool {
	if pid <= 0 || !IsRunning(pid) {
		return false
	}
	if start == "" {
		return true
	}
	current, _ := StartReading(pid)
	return current == start
}

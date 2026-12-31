// logread.go reads the dobby's own log back into dated entries.
// It holds the opening text of every line it reads, which the loop writes the line with.

package dobbyengine

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// The openings of the log lines ReadLog reads.
const (
	logOpenHeartbeat   = "heartbeat: "
	logOpenStart       = "start "
	logOpenRefused     = "refused start "
	logOpenHoldStarts  = "hold starts: "
	logOpenResume      = "starts resume: "
	logOpenHoldStart   = "hold start "
	logOpenCatchUp     = "catch-up "
	logCatchUpSucceeds = logOpenCatchUp + "succeeds again"
	logOpenReexecStart = "start re-exec pid "
	logOpenOwnStart    = "start fresh pid "
)

// logBuildMark stands in a start line between the process id and the revision of the build.
const logBuildMark = " build "

// logBuildModified follows the revision in the start line of a modified build.
const logBuildModified = " modified"

// StartLine returns the log line of a dobby that began as process pid on the lym build of revision build.
// A true modified marks a build that differs from that revision.
// An empty build is left out of the line, its mark included.
func StartLine(reexec bool, pid int, build string, modified bool) string {
	line := logOpenOwnStart
	if reexec {
		line = logOpenReexecStart
	}
	line += strconv.Itoa(pid)
	if build != "" {
		line += logBuildMark + build
		if modified {
			line += logBuildModified
		}
	}
	return line
}

// The heartbeat texts that name no run.
const (
	heartbeatNoRuns         = "no runs"
	heartbeatUnreadableOpen = "runs unreadable: "
)

// heartbeatUnjudged stands as the state of a run whose state could not be judged.
const heartbeatUnjudged = "unjudged"

// heartbeatSeparator stands between two runs of a heartbeat.
const heartbeatSeparator = "; "

// LogKind is what a line of the dobby's log tells.
type LogKind string

// The kinds of log line.
const (
	// LogHeartbeat lists the runs the dobby drives.
	LogHeartbeat LogKind = "heartbeat"
	// LogStarted is a task's first pass started.
	LogStarted LogKind = "started"
	// LogStartRefused is a task the dobby could not start.
	LogStartRefused LogKind = "start-refused"
	// LogStartHeld is a task that waits for room on an account.
	LogStartHeld LogKind = "start-held"
	// LogStartsHeld opens an episode in which no task starts.
	LogStartsHeld LogKind = "starts-held"
	// LogStartsResumed ends such an episode.
	LogStartsResumed LogKind = "starts-resumed"
	// LogCatchUpFailed is a catch-up from origin that failed, during which the dobby schedules nothing.
	LogCatchUpFailed LogKind = "catch-up-failed"
	// LogCatchUpSucceeded ends such a failure.
	LogCatchUpSucceeded LogKind = "catch-up-succeeded"
	// LogRestarted is a dobby that began on another process or another lym binary.
	LogRestarted LogKind = "restarted"
	// LogOther is any other line.
	LogOther LogKind = "other"
)

// LoggedRun is one run a heartbeat lists: its slug, and its state as the run's status names it.
type LoggedRun struct {
	Slug  string
	State string
}

// LogEntry is one line of the dobby's log.
type LogEntry struct {
	At   time.Time
	Kind LogKind
	// Slug is the task of a line about one task's start.
	Slug string
	// Runs is what a heartbeat lists.
	Runs []LoggedRun
	// Detail is the rest of a line of any kind but LogHeartbeat, such as why starts are held.
	Detail string
	// Build is the revision of the lym build a LogRestarted dobby began on, empty when its line names none.
	Build string
	// BuildModified marks a Build whose binary differs from that revision.
	BuildModified bool
}

// ReadLog returns the entries of the dobby log at path, its rotated file's first, in written order.
// An absent file holds no entries, and a line that opens with no time is left out.
// A heartbeat that could not read the runs is of kind LogOther.
func ReadLog(path string) ([]LogEntry, error) {
	var entries []LogEntry
	for _, file := range []string{path + ".1", path} {
		data, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read the dobby log: %w", err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			stamp, text, _ := strings.Cut(line, " ")
			at, err := time.Parse(time.RFC3339, stamp)
			if err != nil {
				continue
			}
			entry := parseLogText(text)
			entry.At = at
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

// parseLogText returns the entry of a log line's text, with no time.
func parseLogText(text string) LogEntry {
	if strings.HasPrefix(text, logOpenReexecStart) || strings.HasPrefix(text, logOpenOwnStart) {
		_, build, _ := strings.Cut(text, logBuildMark)
		build, modified := strings.CutSuffix(build, logBuildModified)
		return LogEntry{Kind: LogRestarted, Detail: text, Build: build, BuildModified: modified}
	}
	if text == logCatchUpSucceeds {
		return LogEntry{Kind: LogCatchUpSucceeded}
	}
	if beat, found := strings.CutPrefix(text, logOpenHeartbeat); found && !strings.HasPrefix(beat, heartbeatUnreadableOpen) {
		return LogEntry{Kind: LogHeartbeat, Runs: heartbeatRuns(beat)}
	}
	if detail, found := strings.CutPrefix(text, logOpenHoldStarts); found {
		return LogEntry{Kind: LogStartsHeld, Detail: detail}
	}
	if detail, found := strings.CutPrefix(text, logOpenResume); found {
		return LogEntry{Kind: LogStartsResumed, Detail: detail}
	}
	if rest, found := strings.CutPrefix(text, logOpenRefused); found {
		slug, detail, _ := strings.Cut(rest, ": ")
		return LogEntry{Kind: LogStartRefused, Slug: slug, Detail: detail}
	}
	if rest, found := strings.CutPrefix(text, logOpenHoldStart); found {
		slug, detail, _ := strings.Cut(rest, ": ")
		return LogEntry{Kind: LogStartHeld, Slug: slug, Detail: detail}
	}
	if slug, found := strings.CutPrefix(text, logOpenStart); found && !strings.Contains(slug, " ") {
		return LogEntry{Kind: LogStarted, Slug: slug}
	}
	for _, reason := range []string{CatchUpWaitOrigin, CatchUpWaitRefused, CatchUpWaitFailed} {
		if strings.HasPrefix(text, logOpenCatchUp+reason+": ") {
			return LogEntry{Kind: LogCatchUpFailed, Detail: strings.TrimPrefix(text, logOpenCatchUp)}
		}
	}
	return LogEntry{Kind: LogOther, Detail: text}
}

// heartbeatRuns returns the runs that beat, a heartbeat's text after its opening, lists.
func heartbeatRuns(beat string) []LoggedRun {
	if beat == heartbeatNoRuns {
		return nil
	}
	var runs []LoggedRun
	for _, item := range strings.Split(beat, heartbeatSeparator) {
		slug, rest, _ := strings.Cut(item, " ")
		state, _, _ := strings.Cut(rest, " ")
		runs = append(runs, LoggedRun{Slug: slug, State: state})
	}
	return runs
}

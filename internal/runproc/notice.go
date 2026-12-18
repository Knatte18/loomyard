// notice.go holds the end notice: the record of which process ended another, written before the signal.
// A signalled process reads its own notice to name its sender.

package runproc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/state"
)

// endNoticeSuffix ends the name of an end notice file.
// The file sits in an owner's directory under the name a record of the signalled process has there.
// It is not the record suffix, so a listing never reads a notice as a record.
const endNoticeSuffix = ".end"

// EndNotice records the process that ran an end sequence over a process it signals.
// The sequence writes it before its first signal, so a process that catches the signal can read who sent it.
type EndNotice struct {
	// CallerPID is the pid of the process that ran the end sequence.
	CallerPID int `json:"caller_pid"`
	// CallerArgv is that process's command line.
	CallerArgv []string `json:"caller_argv"`
	// At is when the sequence wrote the notice.
	At time.Time `json:"at"`
	// Resumes is true when the end marks the signalled process's run for its next driver to resume, as after a pause.
	// It is false for every other end, such as a teardown or a hand-over to another machine.
	Resumes bool `json:"resumes,omitempty"`
}

// String names the ending process by its pid and command line, and the time of the end.
func (n EndNotice) String() string {
	return fmt.Sprintf("process %d (%s) at %s", n.CallerPID, strings.Join(n.CallerArgv, " "), n.At.UTC().Format(time.RFC3339))
}

// ReadOwnEndNotice returns the end notice of the calling process under owner in dir.
// It reports false when no end sequence of lym has named the process there, as when a signal came from outside lym.
func ReadOwnEndNotice(dir, owner string) (EndNotice, bool) {
	pid := os.Getpid()
	startTime, _ := proc.StartTime(pid)
	return readEndNotice(dir, owner, Record{PID: pid, StartTime: startTime})
}

// writeNotices writes the end notice of each process a pass is about to signal, and of each record in todo it ends.
// Each is written under owner, and under every other owner in dir whose live record names the same process.
// records are the live records of owner.
// It returns the processes with no record under owner, whose notices there no listing prunes.
func (e ender) writeNotices(dir, owner string, records, todo []Record, units []unit, callerPID int) (unrecorded []watched) {
	var targets []watched
	for _, record := range todo {
		targets = append(targets, watched{pid: record.PID, startTime: record.StartTime})
	}
	for _, u := range units {
		for _, member := range u.members {
			if !contains(targets, member) {
				targets = append(targets, member)
			}
		}
	}
	owners, err := e.recordLister().owners(dir)
	if err != nil {
		logger.Warn("runproc: could not list the other owners for the end notices", "owner", owner, "error", err.Error())
	}
	notice := EndNotice{CallerPID: callerPID, CallerArgv: e.callerArgv, At: e.now(), Resumes: e.resumes}
	for _, target := range targets {
		rec := Record{PID: target.pid, StartTime: target.startTime}
		writeEndNotice(dir, owner, rec, notice)
		if !holdsRecord(records, target) {
			unrecorded = append(unrecorded, target)
		}
		for other, otherRecords := range owners {
			if other != owner && holdsRecord(otherRecords, target) {
				writeEndNotice(dir, other, rec, notice)
			}
		}
	}
	return unrecorded
}

// removeNotices deletes the end notices under owner in dir of those processes that no longer run.
func (e ender) removeNotices(dir, owner string, processes []watched) {
	if len(processes) == 0 {
		return
	}
	stats, err := e.stats()
	if err != nil {
		logger.Warn("runproc: could not read processes to remove the end notices", "owner", owner, "error", err.Error())
		return
	}
	for _, process := range processes {
		if hasRunning(process, stats) {
			continue
		}
		if err := removeEndNotice(dir, owner, Record{PID: process.pid, StartTime: process.startTime}); err != nil {
			logger.Warn("runproc: could not remove an end notice", "owner", owner, "pid", process.pid, "error", err.Error())
		}
	}
}

// holdsRecord reports whether records name the process, by pid and start time.
func holdsRecord(records []Record, process watched) bool {
	return slices.ContainsFunc(records, func(record Record) bool {
		return record.PID == process.pid && record.StartTime == process.startTime
	})
}

// readEndNotice returns the end notice of rec's process under owner in dir.
// It reports false when there is none or it does not decode.
func readEndNotice(dir, owner string, rec Record) (EndNotice, bool) {
	path := endNoticePath(dir, owner, rec)
	notice, found, err := state.ReadJSON[EndNotice](path, path+".lock")
	if err != nil {
		logger.Warn("runproc: could not read an end notice", "path", path, "error", err.Error())
		return EndNotice{}, false
	}
	return notice, found
}

// writeEndNotice writes notice for rec's process under owner in dir.
// A failure is logged and never stops the end, since the notice only names the sender.
func writeEndNotice(dir, owner string, rec Record, notice EndNotice) {
	path := endNoticePath(dir, owner, rec)
	if err := state.WriteJSON(path, path+".lock", notice); err != nil {
		logger.Warn("runproc: could not write an end notice", "owner", owner, "pid", rec.PID, "error", err.Error())
	}
}

// removeEndNotice deletes the end notice beside rec's record under owner in dir, with its lock file.
// A notice already gone is no error.
func removeEndNotice(dir, owner string, rec Record) error {
	path := endNoticePath(dir, owner, rec)
	for _, name := range []string{path, path + ".lock"} {
		if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("runproc: remove the end notice of %s: %w", owner, err)
		}
	}
	return nil
}

// endNoticePath returns the end notice file of rec under owner's directory in dir.
func endNoticePath(dir, owner string, rec Record) string {
	return filepath.Join(dir, owner, fmt.Sprintf("%d-%s%s", rec.PID, rec.StartTime, endNoticeSuffix))
}

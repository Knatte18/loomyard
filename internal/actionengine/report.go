// report.go gathers what the orch and the operator are told of the hub's actions:
// each one that ended, each draft that only its release keeps from starting,
// and each released one that waits on a project removed before it landed.

package actionengine

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	// outputLines is how many of the last lines of a script's output a report holds.
	outputLines = 40
	// outputBytes caps the output a report holds.
	outputBytes = 16 << 10
)

// Report is the state of one action that someone must hear of.
type Report struct {
	Slug, Handle, Script string
	// Key names the state: each settling of the action has its own, and every draft state shares one.
	Key string
	// Status is the action's status: done, failed, draft, or empty for a released action that can never start.
	Status string
	// Settled is when the action ended, zero for one that has not.
	Settled time.Time
	// Commit is the commit the script ran at, and Failure the step that failed and how.
	Commit, Failure string
	// Blocked says why a released action can never start and the way forward, empty for any other.
	Blocked string
	// OperatorRelease reports that only the operator releases the action.
	OperatorRelease bool
	// RestartOwed reports that the script replaced lym and this process still runs another binary.
	RestartOwed bool
	// Output is the end of a failed script's output, and LogPath the file that holds the whole.
	Output, LogPath string
	// Waiting names the entries that still wait on the action, each by handle and slug.
	// The tasks whose landing it holds are among them.
	Waiting []string
}

// removedWaitKey opens the key of a released action that waits on removed projects, whose slugs follow it.
const removedWaitKey = "removed-wait-"

// Reports returns a report of every action that is done, has failed, or is a draft that waits only for its release.
// It also reports every released action, bar a parked one, that waits on a project removed before it landed.
// A report whose key told accepts for its slug holds only that slug, key and status.
func (k *Keeper) Reports(told func(slug, key string) bool) ([]Report, error) {
	reading, err := k.Read()
	if err != nil {
		return nil, err
	}
	parks := boardengine.NewParks(reading.Tasks)
	var reports []Report
	for _, action := range reading.Tasks {
		if action.Kind != boardengine.KindAction {
			continue
		}
		report := Report{Slug: action.Slug}
		if action.Status != nil {
			report.Status, report.Key = *action.Status, *action.Status
		}
		switch report.Status {
		case "":
			removed := reading.Dependencies.RemovedWait(action)
			if _, parkedBy := parks.Of(action.Slug); parkedBy != "" || removed == nil {
				continue
			}
			report.Key = removedWaitKey + strings.Join(removed.Removed, ",")
		case boardengine.StatusDone, boardengine.StatusFailed:
			report.Key = fmt.Sprintf("%s-%d", report.Status, action.ActionSettled.Unix())
		case boardengine.StatusDraft:
			if _, parkedBy := parks.Of(action.Slug); parkedBy != "" || len(reading.Dependencies.Pending(action)) > 0 {
				continue
			}
		default:
			continue
		}
		if !told(report.Slug, report.Key) {
			k.fillReport(&report, action, reading)
		}
		reports = append(reports, report)
	}
	return reports, nil
}

// fillReport adds to report every fact of action it lacks.
func (k *Keeper) fillReport(report *Report, action boardengine.Task, reading Reading) {
	report.Handle, report.Script = action.Handle, action.Script
	report.Settled, report.Commit, report.Failure = action.ActionSettled, action.ActionCommit, action.ActionFailure
	if removed := reading.Dependencies.RemovedWait(action); report.Status == "" && removed != nil {
		report.Blocked = removed.Error()
	}
	script, err := k.Settings(action.Script)
	if err != nil {
		// A config that does not load hides who may release the action, and the operator always may.
		logger.Warn("actionengine: the script's settings do not read, so the report leaves the release to the operator", "action", action.Slug, "script", action.Script, "error", err)
		script.OperatorRelease = true
	}
	report.OperatorRelease = script.OperatorRelease
	report.RestartOwed = report.Status == boardengine.StatusDone && script.ReplacesLym && !k.RunsInstalled()
	for _, waiting := range boardengine.WaitedOnBy(reading.Tasks, action) {
		report.Waiting = append(report.Waiting, strings.TrimSpace(waiting.Handle+" "+waiting.Slug))
	}
	if report.Status != boardengine.StatusFailed || action.ActionRun == "" || !reading.IsHere(action.ActionMachine) {
		return
	}
	logPath := RunOf(k.RunsDir, action.Slug, action.ActionRun).path(scriptLogName)
	output, err := lastLines(logPath)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		logger.Warn("actionengine: the script's output does not read, so the report names only its log", "action", action.Slug, "log", logPath, "error", err)
	}
	report.Output, report.LogPath = output, logPath
}

// lastLines returns the last lines of the file at path, within the line and byte limits of a report's output.
func lastLines(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	end, err := io.ReadAll(io.NewSectionReader(file, max(info.Size()-outputBytes, 0), outputBytes))
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.TrimRight(strings.ToValidUTF8(string(end), "\uFFFD"), "\r\n"), "\n")
	return strings.Join(lines[max(len(lines)-outputLines, 0):], "\n"), nil
}

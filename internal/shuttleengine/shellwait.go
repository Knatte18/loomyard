// shellwait.go tracks the background work a turn end waits on:
// how long a shell may stay outstanding, when the turn end expires, and which shells the run left at its end.
// Every shell outstanding when the run ends, by whatever exit, is recorded in Result.EndedShells.

package shuttleengine

import (
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// recordWaiting keeps a waiting turn end's outstanding list and logs what it waits on.
// It records the current time as first sight of each shell id not seen before.
func (run *Run) recordWaiting(ev Event) {
	run.waitingTasks = ev.Outstanding
	tasks := make([]string, 0, len(ev.Outstanding))
	for _, task := range ev.Outstanding {
		tasks = append(tasks, fmt.Sprintf("kind=%s id=%s label=%q signal=%s", task.Kind, task.ID, task.Label, task.Signal))
	}
	logger.Info("shuttle: turn end waiting on background work", "strandGUID", run.record().StrandGUID, "outstanding", strings.Join(tasks, "; "))
	now := run.clock.Now()
	for _, task := range ev.Outstanding {
		if task.Kind != BackgroundShell {
			continue
		}
		if _, seen := run.shellFirstSeen[task.ID]; !seen {
			if run.shellFirstSeen == nil {
				run.shellFirstSeen = map[string]time.Time{}
			}
			run.shellFirstSeen[task.ID] = now
		}
	}
}

// shellWaitBound returns how long a shell may stay outstanding before it is logged and shown in the wait marker.
func (run *Run) shellWaitBound() time.Duration {
	return ShellWaitBound(run.runner.cfg)
}

// ShellWaitBound returns how long a background shell of either signal may stay outstanding before it is logged.
// From then on the wait marker shows it too.
// The bound is cfg.BackgroundShellWaitMin minutes, or the template default when that value is not positive.
// It is also the bound after which a waiting turn end whose every outstanding task is a shell expires:
// The expiry turns an ungated turn end with an output file missing into a held turn end.
// It turns a gated one with every output file present into a Done.
func ShellWaitBound(cfg Config) time.Duration {
	minutes := cfg.BackgroundShellWaitMin
	if minutes <= 0 {
		minutes = defaultBackgroundShellWaitMin
	}
	return time.Duration(minutes) * time.Minute
}

// defaultBackgroundShellWaitMin is the template.yaml default shell wait bound in minutes.
const defaultBackgroundShellWaitMin = 10

// expiredTurnEnd decides the recorded waiting turn end:
// it counts it as a Done, expires it into a held turn end, or keeps it waiting.
// A kept turn end waits until the task's completion starts the next turn, the run's deadline or the liveness check.
// A shell outstanding past the bound is logged once per shell.
// A counted or expired turn end no longer waits, and its tasks are kept for the run's record.
// Returns outcome == "" and a nil held turn end while the turn keeps waiting.
func (run *Run) expiredTurnEnd() (Outcome, *heldTurnEnd, error) {
	if len(run.waitingTasks) == 0 {
		return "", nil, nil
	}
	now := run.clock.Now()
	bound := run.shellWaitBound()
	for _, task := range run.waitingTasks {
		if task.Kind == BackgroundShell {
			run.logPayloadShellPastBound(task, now.Sub(run.shellFirstSeen[task.ID]), bound)
		}
	}
	choice := chooseTurnEnd(turnEndFacts{
		gated:           len(run.gate) != 0,
		filesExist:      allOutputFilesExist(run.spec.OutputFiles),
		turnEndRecorded: run.waitingTurnEnd != nil,
		shellsPastBound: run.shellsPastBound(now),
	})
	if choice == turnEndKeepWaiting {
		return "", nil, nil
	}
	run.countedTasks, run.waitingTasks = run.waitingTasks, nil
	if choice == turnEndHold {
		return "", run.waitingTurnEnd, nil
	}
	return OutcomeDone, nil, nil
}

// shellsPastBound reports whether every outstanding task of the waiting turn end is a shell.
// Each such shell must have been outstanding for at least the shell wait bound at now.
func (run *Run) shellsPastBound(now time.Time) bool {
	if !shellsOnly(run.waitingTasks) {
		return false
	}
	bound := run.shellWaitBound()
	for _, task := range run.waitingTasks {
		if now.Sub(run.shellFirstSeen[task.ID]) < bound {
			return false
		}
	}
	return true
}

// shellsOnly reports whether tasks is non-empty and holds only background shells.
func shellsOnly(tasks []BackgroundTask) bool {
	if len(tasks) == 0 {
		return false
	}
	for _, task := range tasks {
		if task.Kind != BackgroundShell {
			return false
		}
	}
	return true
}

// logPayloadShellPastBound logs at Warn that a background shell has been outstanding for at least bound.
// It logs once per shell id.
// It names the run and the shell's label and changes no decision.
func (run *Run) logPayloadShellPastBound(task BackgroundTask, outstanding, bound time.Duration) {
	if outstanding < bound || run.payloadShellLogged[task.ID] {
		return
	}
	if run.payloadShellLogged == nil {
		run.payloadShellLogged = map[string]bool{}
	}
	run.payloadShellLogged[task.ID] = true
	logger.Warn("shuttle: background shell past wait min", "runDir", run.runDir, "strandGUID", run.record().StrandGUID, "signal", task.Signal, "shell", task.Label)
}

// logEndedShells logs at Info the shells outstanding at the run's end.
// With the strand removed, it says the removal ended them.
// On every other end, it says the run ended with them outstanding and the strand is left to its caller.
// lym kills no shell itself, so a shell detached from the pane's process tree survives the removal.
func (run *Run) logEndedShells(ended []EndedShell, strandRemoved bool) {
	if len(ended) == 0 {
		return
	}
	labels := make([]string, 0, len(ended))
	for _, shell := range ended {
		labels = append(labels, fmt.Sprintf("%s (%s, outstanding %s)", shell.Label, shell.Signal, shell.Outstanding.Round(time.Second)))
	}
	message := "shuttle: run ended with background shells outstanding; the strand is left to its caller"
	if strandRemoved {
		message = "shuttle: strand removal ended the background shells it could"
	}
	logger.Info(message, "runDir", run.runDir, "strandGUID", run.record().StrandGUID, "shells", strings.Join(labels, "; "))
}

// endedShells lists the shells outstanding when the run ends.
// Each entry's duration runs from the shell's first sighting to now.
func (run *Run) endedShells(now time.Time) []EndedShell {
	tasks := run.waitingTasks
	if len(tasks) == 0 {
		tasks = run.countedTasks
	}
	var ended []EndedShell
	for _, task := range tasks {
		if task.Kind != BackgroundShell {
			continue
		}
		ended = append(ended, EndedShell{Label: task.Label, ID: task.ID, Signal: task.Signal, Outstanding: now.Sub(run.shellFirstSeen[task.ID])})
	}
	return ended
}

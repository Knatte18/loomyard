// runner.go implements the detached side of a run: the locks, the level prime, the script and the recorded outcome.

package actionengine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/operatorcommand"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/verifyrun"
)

// ErrPullPaused marks the error of a pull that a pause of the hub ended.
var ErrPullPaused = errors.New("a pause of the hub stands")

// Script is the command of an action, as the hub's config holds it.
type Script struct {
	Command string
	// Timeout is how long the command may run, above zero.
	Timeout time.Duration
}

// Standing is what the board and the hub say of a run right before its script starts.
type Standing struct {
	// Script is the name of the script the action runs.
	Script string
	// Commit is the full id of the one commit the script may run at, empty when it may run at any.
	Commit string
	// Blocked says why the script must not start now, empty when it may.
	Blocked string
}

// Runner runs one action's script in the prime;
// every field must be set.
type Runner struct {
	Run Run
	// Waits holds the reads and the wording of the waits for a lock, a clean prime and a pushed tip.
	Waits battenshed.PrimeWaits
	// HoldJob ties every process of the run to this one until it exits, where the system needs a job for that.
	HoldJob func() error
	// LandLock keeps every landing out,
	// and PrimeLock keeps the hub's worktree changes out during the pull.
	LandLock, PrimeLock battenshed.PrimeLock
	// ParentLocks holds the parent lock of the prime's branch, which the run takes as ParentOwner.
	ParentLocks *parentlock.Store
	ParentOwner parentlock.Owner
	// Branch and Head read the prime's branch and HEAD.
	Branch, Head func() (string, error)
	// Pull brings the prime level with origin;
	// a recordsStop says why the records side alone did not follow.
	// It must give up when ctx ends, and start no network call while a pause stands.
	// The error of a call a pause kept it from matches ErrPullPaused.
	Pull func(ctx context.Context) (recordsStop string, err error)
	// Standing reads whether the script may still start.
	Standing func() (Standing, error)
	// ScriptOf returns the script called name, and false when the config names none.
	ScriptOf func(name string) (Script, bool, error)
	// PrimeDir is the directory the script runs in, and Env its whole environment.
	PrimeDir string
	Env      []string
}

// ending is how a step ended the run;
// the zero ending lets the run go on.
type ending struct {
	result Result
	reason string
}

// failed returns the ending of a run that failed for the formatted reason.
func failed(format string, args ...any) ending {
	return ending{result: ResultFailed, reason: fmt.Sprintf(format, args...)}
}

// notStarted returns the ending of a run that gives way for reason.
func notStarted(reason string) ending {
	return ending{result: ResultNotStarted, reason: reason}
}

// waitEnding returns the ending the three results of a wait stand for.
func waitEnding(reason string, paused bool, err error) ending {
	switch {
	case err != nil:
		return failed("%s", err.Error())
	case paused:
		return notStarted(reason)
	case reason != "":
		return failed("%s", reason)
	}
	return ending{}
}

// attempt is the state of a run between its steps.
type attempt struct {
	Runner
	branch, commit string
	script         Script
	// held frees what the run holds, in the order it was taken.
	held []func() error
}

// Execute claims the run, runs the script under the locks and records the outcome.
// The recorded outcome, not the error, says how the run ended.
func (r Runner) Execute(ctx context.Context) error {
	if err := r.Run.claim(); err != nil {
		return err
	}
	a := &attempt{Runner: r}
	defer a.free()
	end := a.steps(ctx)
	if end.result == ResultNotStarted {
		a.free()
	}
	err := r.Run.update(func(record *RunRecord) error {
		// The mark is read under the record's lock, so no other outcome is recorded once a stop has marked the run.
		if record.StoppedBy != "" {
			end = failed("%s", stoppedFailure(record.StoppedBy))
		}
		record.Result, record.Reason, record.Ended = end.result, end.reason, r.Waits.Now().UTC()
		return nil
	})
	logger.Info("actionengine: an action's run ended", "action", r.Waits.Slug, "run", r.Run.Dir, "result", end.result, "reason", end.reason, "commit", a.commit)
	return err
}

// steps takes the run's steps and returns how the run ended.
func (a *attempt) steps(ctx context.Context) ending {
	for _, step := range []func(context.Context) ending{
		a.holdJob, a.heedStop, a.takeLandLock, a.takeParentLock, a.levelPrime, a.confirmStart, a.heedStop, a.runScript,
	} {
		if end := step(ctx); end.result != "" {
			return end
		}
	}
	return ending{result: ResultDone}
}

// free frees everything the run holds, the last taken first, and may be called again.
func (a *attempt) free() {
	for _, release := range slices.Backward(a.held) {
		if err := release(); err != nil {
			logger.Warn("actionengine: a lock of an action's run was not released; it ends with the runner", "action", a.Waits.Slug, "error", err)
		}
	}
	a.held = nil
}

// heedStop ends a run that has been stopped.
func (a *attempt) heedStop(context.Context) ending {
	record, err := a.Run.read()
	if err != nil {
		return failed("read the run's stop mark: %s", err.Error())
	}
	if record.StoppedBy != "" {
		return failed("%s", stoppedFailure(record.StoppedBy))
	}
	return ending{}
}

// holdJob ties every process of the run to this one until it exits, where the system needs a job for that.
func (a *attempt) holdJob(context.Context) ending {
	if err := a.HoldJob(); err != nil {
		return failed("the run's job object was refused: %s", err.Error())
	}
	return ending{}
}

// takeLandLock takes the land lock, which keeps every landing out.
func (a *attempt) takeLandLock(ctx context.Context) ending {
	release, reason, paused, err := a.Waits.Lock(ctx, a.LandLock, "land lock", 0)
	if release != nil {
		a.held = append(a.held, release)
		if err := a.Run.update(func(record *RunRecord) error { record.HoldsLandLock = true; return nil }); err != nil {
			logger.Warn("actionengine: the held land lock was not recorded, so a wait for it cannot name the action", "action", a.Waits.Slug, "error", err)
		}
	}
	return waitEnding(reason, paused, err)
}

// takeParentLock queues for the parent lock of the prime's branch.
func (a *attempt) takeParentLock(ctx context.Context) ending {
	branch, err := a.Branch()
	if err != nil {
		return failed("read the prime's branch: %s", err.Error())
	}
	a.branch = branch
	var pauseErr error
	_, err = a.ParentLocks.Acquire(ctx, branch, a.ParentOwner, parentlock.Waiter{
		OnWait: func(holder parentlock.Record) {
			logger.Info("actionengine: an action's run waits for the parent lock", "action", a.Waits.Slug, "branch", branch, "holder", holder.Owner.Slug)
		},
		Paused: func() bool {
			var paused bool
			paused, pauseErr = a.Waits.PauseRequested()
			return paused || pauseErr != nil
		},
		Sleep: func(ctx context.Context, d time.Duration) error {
			a.Waits.Sleep(ctx, d)
			return ctx.Err()
		},
		Now: a.Waits.Now,
	})
	switch {
	case pauseErr != nil:
		return failed("parent lock failed: read the pause flag: %s", pauseErr.Error())
	case errors.Is(err, parentlock.ErrPaused):
		return notStarted(a.Waits.PausedReason("the parent lock of " + branch))
	case err != nil:
		return failed("parent lock failed: %s", err.Error())
	}
	a.held = append(a.held, func() error {
		_, err := a.ParentLocks.Release(branch, a.ParentOwner)
		return err
	})
	return ending{}
}

// levelPrime waits for a clean prime, pulls it and waits until origin holds its tip.
func (a *attempt) levelPrime(ctx context.Context) ending {
	if end := waitEnding(a.Waits.CleanPrime(ctx)); end.result != "" {
		return end
	}
	if end := a.pull(ctx); end.result != "" {
		return end
	}
	return waitEnding(a.Waits.TipLanded(ctx, a.branch))
}

// pull pulls the prime under the prime lock, which it holds no longer than the pull.
func (a *attempt) pull(ctx context.Context) ending {
	release, reason, paused, err := a.Waits.Lock(ctx, a.PrimeLock, "prime lock", battenshed.PrimeWaitBound)
	if release == nil {
		return waitEnding(reason, paused, err)
	}
	defer func() {
		if err := release(); err != nil {
			logger.Warn("actionengine: the prime lock of an action's run was not released; it ends with the runner", "action", a.Waits.Slug, "error", err)
		}
	}()
	pausedBefore, err := a.Waits.PauseRequested()
	if err != nil {
		return failed("read the pause flag before the pull: %s", err.Error())
	}
	if pausedBefore {
		return notStarted(a.Waits.PausedReason("the pull of the prime"))
	}
	pullCtx, cancel := context.WithTimeout(ctx, battenshed.PrimeWaitBound)
	defer cancel()
	recordsStop, err := a.Pull(pullCtx)
	if err != nil {
		paused, pauseErr := a.Waits.PauseRequested()
		switch {
		case pauseErr != nil:
			return failed("read the pause flag after the failed pull: %s; the pull: %s", pauseErr.Error(), err.Error())
		case paused || errors.Is(err, ErrPullPaused):
			return notStarted(a.Waits.PausedReason("the pull of the prime"))
		case ctx.Err() == nil && pullCtx.Err() != nil:
			return failed("the pull of the prime was not done after %s; way forward: mend the connection to origin, then %s", battenshed.PrimeWaitBound, a.Waits.Retry)
		}
		return failed("the pull of the prime was refused: %s", err.Error())
	}
	if recordsStop != "" {
		logger.Warn("actionengine: the prime's records did not follow the pull; the script needs only its code", "action", a.Waits.Slug, "cause", recordsStop)
	}
	return ending{}
}

// confirmStart reads, under both locks, whether the script may still start, and which commit and command it runs.
func (a *attempt) confirmStart(context.Context) ending {
	standing, err := a.Standing()
	if err != nil {
		return failed("read the board before the script: %s", err.Error())
	}
	if standing.Blocked != "" {
		return notStarted(standing.Blocked)
	}
	script, configured, err := a.ScriptOf(standing.Script)
	if err != nil {
		return failed("read the script's settings: %s", err.Error())
	}
	if !configured {
		return failed("%s", boardengine.ScriptGoneFailure(standing.Script))
	}
	a.script = script
	if a.commit, err = a.Head(); err != nil {
		return failed("read the prime's HEAD before the script: %s", err.Error())
	}
	if err := a.Run.update(func(record *RunRecord) error { record.Commit = a.commit; return nil }); err != nil {
		return failed("record the commit the script runs at: %s", err.Error())
	}
	if standing.Commit != "" && standing.Commit != a.commit {
		return failed("the operator confirmed the commit %s and the prime now stands at %s, so the script did not start; way forward: the operator sends `%s` in Slack again, and once that deploy is done removes this failed action, since what waits on it or is held by it stands until then",
			standing.Commit, a.commit, operatorcommand.Command{Verb: operatorcommand.Deploy})
	}
	paused, err := a.Waits.PauseRequested()
	if err != nil {
		return failed("read the pause flag before the script: %s", err.Error())
	}
	if paused {
		return notStarted(a.Waits.PausedReason("the script's start"))
	}
	return ending{}
}

// runScript runs the script and judges how it ended and whether it moved the prime's HEAD.
func (a *attempt) runScript(ctx context.Context) ending {
	logPath := a.Run.path(scriptLogName)
	output, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return failed("open the script's log: %s", err.Error())
	}
	defer output.Close()

	scriptCtx, cancel := context.WithTimeout(ctx, a.script.Timeout)
	defer cancel()
	logger.Info("actionengine: running an action's script", "action", a.Waits.Slug, "command", a.script.Command, "dir", a.PrimeDir, "commit", a.commit, "log", logPath)
	exitCode, err := verifyrun.RunTied(scriptCtx, a.script.Command, a.PrimeDir, a.Env, output, func(tree proc.TreeRecord) {
		if err := a.Run.update(func(record *RunRecord) error { record.Script = tree; return nil }); err != nil {
			logger.Warn("actionengine: the script's process was not recorded, so nothing can end it once the runner is gone", "action", a.Waits.Slug, "pid", tree.PID, "error", err)
		}
	})
	switch {
	case ctx.Err() != nil:
		return failed("the runner was ended while the script ran; its output is in %s", logPath)
	case errors.Is(err, context.DeadlineExceeded):
		return failed("the script ran past its timeout of %s and was ended; its output is in %s", a.script.Timeout, logPath)
	case err != nil:
		return failed("the script's shell did not start: %s", err.Error())
	case exitCode != 0:
		return failed("the script exited with code %d; its output is in %s", exitCode, logPath)
	}
	head, err := a.Head()
	if err != nil {
		return failed("read the prime's HEAD after the script: %s", err.Error())
	}
	if head != a.commit {
		return failed("the script moved the prime's HEAD from %s to %s; its output is in %s", a.commit, head, logPath)
	}
	return ending{}
}

// skip.go decides which pairs skip the quiet wait.
// It waits for such a pair's run lock before the owned processes are ended.
// A holder that a pause or a network-gate wait leaves behind passes at once, with no wait.
// So does one that an agent's question leaves behind, when the request reads it as quiet.
// The owned-process end and the loop end reach such a holder.
// It also holds EndBeforeSessionDown:
// the local-state reading and owned-process end that `lym reed down` runs before it kills a pair's session.

package pairteardown

import (
	"context"
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
)

// driverChecksSkipped reports whether the pair has nothing left to do, so the quiet wait is not run.
// It is read only while the task worktree is present.
// It returns true at the first of these readings that holds:
// an ended or owned_elsewhere verdict;
// a live pause entry covering the slug;
// a board entry that reads done;
// a Finalize Done in the task worktree's status history with no live registered batten;
// or, with req.QuietAtQuestion, agents that are idle at a question.
// The batten condition holds because batten still runs Land and deploy after Finalize Done.
// A read error is returned.
func (t *Teardown) driverChecksSkipped(req Request) (bool, error) {
	facts := skipFacts{verdict: req.Verdict}
	if skipDriverChecks(facts) {
		return true, nil
	}
	var err error
	facts.paused, _, err = t.paused(req.Slug)
	if err != nil {
		return false, err
	}
	if skipDriverChecks(facts) {
		return true, nil
	}
	facts.claimStatus, facts.claimFound, err = t.readClaim(req.Slug)
	if err != nil {
		return false, err
	}
	if skipDriverChecks(facts) {
		return true, nil
	}
	facts.landed, err = t.landed(req.Slug)
	if err != nil {
		return false, err
	}
	if facts.landed {
		facts.battenAlive, err = t.battenAlive(req.Slug)
		if err != nil {
			return false, err
		}
		facts.battenRead = true
		if skipDriverChecks(facts) {
			return true, nil
		}
	}
	facts.quietAtQuestion = req.QuietAtQuestion
	facts.atQuestion = facts.quietAtQuestion && t.atQuestion(req.Slug)
	return skipDriverChecks(facts), nil
}

// ErrRunRunning marks a refusal to end a pair's processes because its run is running and no pause covers it.
var ErrRunRunning = errors.New("the run is running and unpaused")

// EndBeforeSessionDown ends the pair's registered processes ahead of a session end that is not part of a teardown,
// and it returns the processes it ended.
// It reads only local state, in order, and stops at the first reading that holds:
// a live pause entry covers the slug;
// the slug's board entry reads done;
// the status history holds a Finalize Done with no registered batten alive;
// or the run is not running:
// no Go-driver lock is held, the loop lock is free, no live unparked driver strand exists,
// and no registered batten is alive.
// For a run judged parked from its committed park mark, only a registered batten process counts as a batten alive.
// It then waits for the run lock and ends the registered processes;
// a holder that a pause or a network-gate wait leaves behind passes at once,
// and any other holder is waited for, bounded.
// A run that is running and unpaused is refused with an error that wraps ErrRunRunning, and nothing is ended.
// A refused run-lock wait is returned as it is;
// processes that survive the end are returned wrapped with each survivor's pid.
func (t *Teardown) EndBeforeSessionDown(ctx context.Context, slug string) ([]runproc.Ended, error) {
	covered, hubEntry, err := t.paused(slug)
	if err != nil {
		return nil, err
	}
	settled := covered
	if !settled {
		settled, err = t.settledForSessionDown(slug)
		if err != nil {
			return nil, err
		}
	}
	if !settled {
		return nil, fmt.Errorf("%w: pair %q; pause it with `lym tender pause %s`, then run `lym reed down` again", ErrRunRunning, slug, slug)
	}

	if err := t.awaitOrPass(ctx, slug, covered, hubEntry, false, "`lym reed down`"); err != nil {
		return nil, err
	}
	ended, err := t.endOwned(slug, runproc.RoleDobby)
	var survivors *runproc.SurvivorsError
	if errors.As(err, &survivors) {
		return ended, fmt.Errorf("processes of pair %q survived the end: %s; run `lym reed down` again once they are gone: %w", slug, survivorNames(survivors.Survivors), err)
	}
	if err != nil {
		return ended, fmt.Errorf("end the pair's registered processes: %w", err)
	}
	return ended, nil
}

// settledForSessionDown reports whether the run has nothing left to do without a pause.
// It is settled when its board entry reads done;
// when it finished a Finalize with no registered batten alive;
// or when it is not running, a parked run included.
// A parked run's batten state still reads running between the passes of a live dobby.
// For a parked run, only a registered batten process therefore counts as a batten alive.
// A driver strand that wrote its park marker is not live work; one without the marker is.
func (t *Teardown) settledForSessionDown(slug string) (bool, error) {
	var facts sessionDownFacts
	var err error
	facts.claimStatus, facts.claimFound, err = t.readClaim(slug)
	if err != nil {
		return false, err
	}
	if sessionDownSettled(facts) {
		return true, nil
	}
	facts.landed, err = t.landed(slug)
	if err != nil {
		return false, err
	}
	facts.parked, err = t.parked(slug)
	if err != nil {
		return false, err
	}
	if facts.parked {
		records, err := t.ownedProcesses(slug)
		if err != nil {
			return false, err
		}
		facts.battenAlive = hasRole(records, runproc.RoleBatten)
	} else {
		facts.battenAlive, err = t.battenAlive(slug)
		if err != nil {
			return false, err
		}
	}
	facts.battenRead = true
	// A live batten leaves the run unsettled whatever the driver reads, so the driver is not read for it.
	if settled := sessionDownSettled(facts); settled || facts.battenAlive {
		return settled, nil
	}
	state, err := t.quiet(slug)
	if err != nil {
		return false, err
	}
	facts.quietRead, facts.goDriver, facts.loop, facts.driver = true, state.goDriver, state.loop, state.driver
	return sessionDownSettled(facts), nil
}

// pausedIn reads the hub's pause record.
// It reports whether a live entry covers the slug and whether a hub entry is live.
func (t *Teardown) pausedIn(slug string) (covered, hubEntry bool, err error) {
	geometry, err := hubgeom.PauseGeometry(t.prime)
	if err != nil {
		return false, false, err
	}
	record, err := pauserecord.Read(geometry.RecordPath)
	if err != nil {
		return false, false, err
	}
	_, covered = record.Covering(slug)
	for _, entry := range record.Live {
		if entry.Scope == pauserecord.ScopeHub {
			hubEntry = true
		}
	}
	return covered, hubEntry, nil
}

// awaitRunLockOrPass returns once the present task worktree's run lock is free or its holder passes.
// It returns nil when the holder passes:
// a waiting marker of the slug names the holder's pid,
// or the pair's agents are stopped and no parent lock record names the slug.
// A pause stops them, and so does a question when quietAtQuestion is set.
// Such a holder is passed at once, with no wait, and left to the owned-process and loop ends.
// Any other holder is waited for, bounded by runLockWait.
// One still holding the lock then is refused with an error that names retry as the step to run again.
func (t *Teardown) awaitRunLockOrPass(ctx context.Context, slug string, paused, hubEntry, quietAtQuestion bool, retry string) error {
	task, err := t.taskLocation(slug)
	if err != nil {
		return err
	}
	lockPath := shedrun.RunLock(task, shedrun.SelfRunID)
	err = awaitRunLockFree(ctx, lockPath, 0, t.sleep)
	if !errors.Is(err, errRunLockHeld) {
		return err
	}
	if err := t.judgeRunLockHolder(task, slug, lockPath, paused, hubEntry, quietAtQuestion, retry); !errors.Is(err, ErrDriverBusy) {
		return err
	}
	err = awaitRunLockFree(ctx, lockPath, int(runLockWait/quietPollInterval), t.sleep)
	if !errors.Is(err, errRunLockHeld) {
		return err
	}
	return t.judgeRunLockHolder(task, slug, lockPath, paused, hubEntry, quietAtQuestion, retry)
}

// judgeRunLockHolder reads the holder of the held run lock at lockPath:
// the newest unfinished step's pid, or else the slug's registered driver.
// It returns nil when the holder passes, and otherwise the ErrDriverBusy refusal naming retry;
// a failed read is returned as it is.
func (t *Teardown) judgeRunLockHolder(task *lymcwd.Location, slug, lockPath string, paused, hubEntry, quietAtQuestion bool, retry string) error {
	holder, holderKnown := shedverbs.RunningStepPID(shedrun.StepsDir(task, shedrun.SelfRunID))
	if !holderKnown {
		holder, holderKnown = t.driverPID(slug)
	}
	geometry, err := hubgeom.PauseGeometry(t.prime)
	if err != nil {
		return err
	}
	waiting, err := pauserecord.ListWaiting(geometry.RecordPath, parentlock.ProcessAlive)
	if err != nil {
		return err
	}
	store := &parentlock.Store{Dir: parentlock.Dir(fabriclayout.BoltDir(t.prime.HubPath))}
	parentLocked, err := store.HeldBy(slug)
	if err != nil {
		return err
	}
	// The agents are stopped by what would skip the driver checks too: a pause,
	// or a question that counts as quiet, which it does not while a parent lock record names the pair.
	agents := skipFacts{paused: paused, quietAtQuestion: quietAtQuestion && !parentLocked}
	agents.atQuestion = !paused && agents.quietAtQuestion && t.atQuestion(slug)
	stopped := skipDriverChecks(agents)
	if runLockHolderPasses(holder, holderKnown, waiting, slug, stopped, parentLocked) {
		return nil
	}
	return runLockRefusal(holder, holderKnown, slug, lockPath, t.goos, retry, paused, hubEntry, parentLocked)
}

// runLockHolderPasses reports whether the run lock's holder is left for the owned-process and loop ends to reach.
// It passes when a waiting marker of the slug names the holder's own pid;
// that holder is waiting at the network gate.
// It also passes when the pair's agents are stopped and no parent lock record names the slug.
// A pause or a question stops an agent, and such a holder is a step waiting on it.
// The stopped pass applies to a known and an unknown holder alike.
func runLockHolderPasses(holder int, holderKnown bool, waiting []pauserecord.WaitingMarker, slug string, stopped, parentLocked bool) bool {
	if holderKnown {
		for _, marker := range waiting {
			if marker.Slug == slug && marker.PID == holder {
				return true
			}
		}
	}
	return stopped && !parentLocked
}

// runLockRefusal builds the ErrDriverBusy refusal for a run lock holder that does not pass;
// it names the holder and the way forward.
// A paused holder is told to resume the run so its step finishes its merge, in the form that hubEntry selects.
// An unpaused holder is told to pause the run first, unless a parent lock record names the slug.
// An unknown holder also gets the lock's path and the goos-specific way to find its holder.
// Every way forward ends with running retry again.
func runLockRefusal(holder int, holderKnown bool, slug, lockPath, goos, retry string, paused, hubEntry, parentLocked bool) error {
	holderText := "an unknown process"
	if holderKnown {
		holderText = fmt.Sprintf("pid %d", holder)
	}
	base := fmt.Errorf("%w: the run lock %s of pair %q is held by %s", ErrDriverBusy, lockPath, slug, holderText)

	if paused {
		resume := fmt.Sprintf("`lym tender resume %s`", slug)
		if hubEntry {
			resume = "`lym tender resume` with no slug, which lifts every live entry of the hub that is not a hold, other pairs' pauses and a pause held for another machine included,"
		}
		return fmt.Errorf("%w, and a parent lock record names the pair; resume the run with %s so the step finishes its merge, then run %s again;"+
			" under a pause held for another machine the run is not resumed: run %s again once the holder ends, and never lift that pause",
			base, resume, retry, retry)
	}

	pauseStep := ""
	if !parentLocked {
		pauseStep = fmt.Sprintf("pause the run with `lym tender pause %s`, then run %s again; ", slug, retry)
	}
	if holderKnown {
		return fmt.Errorf("%w; %srun %s again once that pid ends", base, pauseStep, retry)
	}
	find := "find its holder in the replaced-binary part of `lym tender status` or with `ps` and end it"
	if goos == "windows" {
		find = "end the pair's `lym loom drive` process in Task Manager"
	}
	return fmt.Errorf("%w; %s%s, then run %s again", base, pauseStep, find, retry)
}

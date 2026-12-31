// holdcheck.go runs the adopt check over the subjects of this machine's Bolt hold and settles its end.
// The end keeps the try counts in the hold, clears it on green, and brings each subject's worktree up.

package adoptcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/tendercli"
	"github.com/Knatte18/loomyard/internal/tenderengine"
)

// The states of a hold check's result, beside the green and failed states of a check record.
const (
	// holdStateNoHold is the state of a check that found no hold of this machine, so it checked nothing.
	holdStateNoHold = "no_hold"
	// holdStateAlreadyRunning is the state of a check that stopped because another check of a subject holds its lock.
	holdStateAlreadyRunning = "already_running"
	// holdStateLost is the state of a check whose hold was taken, replaced or cleared before the check's end.
	holdStateLost = "hold_lost"
	// holdStateNotCleared is the state of a green check whose end could not finish, so the hold stands.
	holdStateNotCleared = "not_cleared"
)

// holdCheckDeps holds the seams of one hold check.
// PullBolt brings the local Bolt level with origin.
// Hold reads the hold standing in the local Bolt for the subject first.
// It picks in this order: this machine's hold that covers first, its first hold with a subject, its first hold.
// With none of these it reads another machine's first hold.
// It reports whether that hold reads as this machine's, and found false when no hold stands.
// Check runs the adopt check of one subject, reporting whether it ran, with rerun the command that checks the hold again.
// Fix runs the fix loop of a subject's failed check, given the subject's tries from the hold.
// It returns the task filed or standing, its lines, and the refusal the hold write met, nil when none.
// Green runs a subject's green end and returns its lines.
// RemoveLandedFixTasks removes the fix tasks left under landed beams and returns its lines.
// ClearHold removes this machine's hold, reporting whether one stood.
// DropBoltHold lifts this machine's bolt-hold entries from the pause record, turning one with a hold reason into a hold.
// BeamUp brings the subject's worktree up; a nil BeamUp brings nothing up.
// Notice posts a line about a subject to its nearest live orch, and LimitNotice posts it as the subject's dobby notice.
// Notice posts from the prime for a subject whose worktree does not resolve.
type holdCheckDeps struct {
	PullBolt             func() error
	Hold                 func(first string) (hold boardengine.Hold, own, found bool, err error)
	Check                func(ctx context.Context, subject, rerun string) (record CheckRecord, ran bool, err error)
	Fix                  func(subject string, tries int, record CheckRecord, rerun string) (task string, lines []string, lost *boardengine.HoldRefusal)
	Green                func(subject, rerun string) []string
	RemoveLandedFixTasks func() []string
	ClearHold            func() (bool, error)
	DropBoltHold         func() error
	BeamUp               func(subject string) error
	Notice               func(subject, line string) error
	LimitNotice          func(subject, line string) error
}

// holdCheckResult is what one hold check did.
// State is green, failed, no_hold, already_running, hold_lost or not_cleared.
// Green reports whether every subject was green and the hold was cleared.
// Ran reports whether every subject's check ran.
// States holds each checked subject's check state.
// FixTask is the fix task filed or standing, empty when none.
// HoldLost reports that the hold the check covered no longer stood at its end, so nothing was brought up.
// Lines holds every line posted.
type holdCheckResult struct {
	State    string
	Green    bool
	Ran      bool
	States   map[string]string
	FixTask  string
	HoldLost bool
	Lines    []string
}

// holdCheckRun is one hold check in flight.
type holdCheckRun struct {
	deps   holdCheckDeps
	result holdCheckResult
	// names holds the hold's subjects in the hold's order, and rerun the command that checks them again.
	// Until the hold is read, both cover the subject asked for alone.
	names []string
	rerun string
}

// say records line in the result and posts it to the orch of subject.
func (r *holdCheckRun) say(subject, line string) {
	r.result.Lines = append(r.result.Lines, line)
	if err := r.deps.Notice(subject, line); err != nil {
		logger.Warn("adoptcli: the adopt check notice was not posted", "subject", subject, "line", line, "error", err)
	}
}

// sayLimit records line in the result and posts it as the dobby notice of subject.
func (r *holdCheckRun) sayLimit(subject, line string) {
	r.result.Lines = append(r.result.Lines, line)
	if err := r.deps.LimitNotice(subject, line); err != nil {
		logger.Warn("adoptcli: the adopt check's dobby notice was not posted", "subject", subject, "line", line, "error", err)
	}
}

// runHoldCheck checks every subject of this machine's hold, first first, and settles the end.
// A hold of this machine that stands is the only thing it checks for:
// with none, or with another machine's, it checks nothing and returns the result no_hold with no error.
// A first outside the hold's subjects is refused, naming the hold's subjects.
// A hold with no subject, as of one whose every beam has landed, is cleared with no check, whatever first is.
// A check that did not run because its lock is held ends the call with Ran false.
// With every subject green it reads the hold once more.
// A take-hold during the checks then leaves the hold and the fix task alone.
// So does a hold of this machine that now covers a subject the checks did not.
// It then removes each subject's fix task and those left under landed beams, and clears the hold.
// It brings each subject's worktree up and lifts the bolt-hold entries.
// An entry with a hold reason is not lifted and stays as a hold.
// With a subject failed it files the fix task of the first failing subject in the hold's order.
// It keeps that subject's tries in the hold.
// It brings each subject's worktree up so the task's dobby starts it.
// A hold of this machine that by then covers a subject the checks did not is left alone, with nothing filed.
// An error it returns is posted too, saying that the hold still stands.
func runHoldCheck(ctx context.Context, deps holdCheckDeps, first string) (holdCheckResult, error) {
	run := &holdCheckRun{
		deps: deps, result: holdCheckResult{States: map[string]string{}},
		names: []string{first}, rerun: checkAgain(first),
	}
	err := run.check(ctx, first)
	if err != nil {
		run.say(first, fmt.Sprintf("the adopt check of %s ended early, so the hold over %s still stands: %v; run %s to check it again", first, boardengine.SubjectList(run.names), err, run.rerun))
	}
	return run.result, err
}

// checkAgain returns the command that runs the check of subject again, which takes nothing over.
func checkAgain(subject string) string {
	return "lym adopt check " + subject
}

// check checks every subject of this machine's hold, first first, and settles the end in the run's result.
func (r *holdCheckRun) check(ctx context.Context, first string) error {
	if err := r.deps.PullBolt(); err != nil {
		return fmt.Errorf("pull Bolt before the adopt check of %s: %w; way forward: re-run %s once origin answers", first, err, checkAgain(first))
	}
	hold, own, found, err := r.deps.Hold(first)
	if err != nil {
		return fmt.Errorf("read the hold before the adopt check of %s: %w; way forward: fix the cause it names, then run %s", first, err, checkAgain(first))
	}
	if !found {
		r.result.State = holdStateNoHold
		r.say(first, fmt.Sprintf("no hold of this machine stands for %s, so nothing was checked; way forward: only to take %s over, run lym adopt %s, which writes the hold and checks", first, first, first))
		return nil
	}
	if !own {
		r.result.State = holdStateNoHold
		r.say(first, fmt.Sprintf("no hold of this machine stands for %s, so nothing was checked: machine %s holds the hub; way forward: wait for its adopt to finish, and only to take %s over then run lym adopt %s", first, hold.Machine, first, first))
		return nil
	}

	r.names = holdSubjectNames(hold)
	r.rerun = rerunOf(r.names)
	if len(r.names) == 0 {
		r.result.Ran = true
		r.endGreen(first)
		return nil
	}
	if !slices.Contains(r.names, first) {
		return fmt.Errorf("the adopt check of %s is outside this machine's hold, which covers %s; way forward: run %s", first, boardengine.SubjectList(r.names), r.rerun)
	}

	order := append([]string{first}, slices.DeleteFunc(slices.Clone(r.names), func(name string) bool { return name == first })...)
	records := map[string]CheckRecord{}
	for _, subject := range order {
		record, ran, err := r.deps.Check(ctx, subject, r.rerun)
		if err != nil {
			return err
		}
		if !ran {
			r.result.State = holdStateAlreadyRunning
			r.say(subject, fmt.Sprintf("the adopt check of %s is already running and posts its own end; way forward: wait for it, then run %s if the hold still stands", subject, r.rerun))
			return nil
		}
		records[subject] = record
		r.result.States[subject] = record.State
	}
	r.result.Ran = true

	failing := slices.IndexFunc(hold.Subjects, func(subject boardengine.HoldSubject) bool {
		return records[subject.Subject].State != checkGreen
	})
	if failing < 0 {
		r.endGreen(first)
		return nil
	}
	subject := hold.Subjects[failing]
	return r.endFailed(first, subject.Subject, subject.Tries, records[subject.Subject])
}

// endGreen settles a check whose every subject is green.
// It clears no hold, removes no fix task and brings nothing up in two cases, each judged as the end begins:
// this machine's hold no longer stands, or it covers a subject the check did not.
func (r *holdCheckRun) endGreen(first string) {
	notCleared := func(cause string) {
		r.result.State = holdStateNotCleared
		r.say(first, fmt.Sprintf("the adopt check of %s is green, but its end did not finish: %s; way forward: re-run %s, whose check goes green again and clears the hold", first, cause, r.rerun))
	}
	if err := r.deps.PullBolt(); err != nil {
		notCleared(fmt.Sprintf("Bolt was not pulled (%v)", err))
		return
	}
	hold, own, found, err := r.deps.Hold(first)
	if err != nil {
		notCleared(fmt.Sprintf("the hold was not read (%v)", err))
		return
	}
	if !found || !own {
		holder := ""
		if found {
			holder = hold.Machine
		}
		r.lost(first, holder)
		return
	}
	if r.lostToReplacement(first, hold) {
		return
	}

	for _, subject := range r.names {
		for _, line := range r.deps.Green(subject, r.rerun) {
			r.say(subject, line)
		}
	}
	for _, line := range r.deps.RemoveLandedFixTasks() {
		r.say(first, line)
	}
	cleared, err := r.deps.ClearHold()
	var refusal *boardengine.HoldRefusal
	switch {
	case errors.As(err, &refusal) && !refusal.OwnStands:
		r.lost(first, refusal.Machine)
		return
	case err != nil:
		notCleared(fmt.Sprintf("the hold was not cleared (%v)", err))
		return
	case !cleared:
		r.lost(first, "")
		return
	}

	r.bringUp()
	if err := r.deps.DropBoltHold(); err != nil {
		r.say(first, fmt.Sprintf("the bolt-hold entries of the runs were not lifted (%v); the worktree's dobby lifts them at its next tick, or run lym beam start %s when none runs; one carrying a hold reason stays as a hold", err, first))
	}
	r.result.State, r.result.Green = checkGreen, true
}

// lost ends the check with the hold lost: holder is the machine that took it, empty when it cleared.
// Nothing is brought up, so a fix task another machine's take-hold now owns stays standing.
func (r *holdCheckRun) lost(subject, holder string) {
	r.result.State, r.result.HoldLost = holdStateLost, true
	if holder == "" {
		r.say(subject, fmt.Sprintf("the hold of this machine no longer stands: it cleared meanwhile, so nothing was brought up here; way forward: run %s if the runs do not go on", r.rerun))
		return
	}
	r.say(subject, fmt.Sprintf("the hold of this machine no longer stands: machine %s took it, so nothing was brought up here; way forward: wait for its adopt to finish, then run %s if needed", holder, r.rerun))
}

// lostToReplacement ends the check with the hold lost when hold covers a subject the check did not.
// It reports whether it did.
func (r *holdCheckRun) lostToReplacement(subject string, hold boardengine.Hold) bool {
	// A subject that landed leaves the hold, so only an added one tells that another adopt replaced it.
	held := holdSubjectNames(hold)
	if !slices.ContainsFunc(held, func(name string) bool { return !slices.Contains(r.names, name) }) {
		return false
	}
	r.result.State, r.result.HoldLost = holdStateLost, true
	r.say(subject, fmt.Sprintf("another adopt of this machine replaced the hold, which now covers %s, so nothing was brought up here; way forward: wait for that adopt's own check, then run %s if the hold still stands", boardengine.SubjectList(held), rerunOf(held)))
	return true
}

// bringUp brings each subject's worktree up, adding a line naming `lym beam start` for each that fails.
func (r *holdCheckRun) bringUp() {
	if r.deps.BeamUp == nil {
		return
	}
	for _, subject := range r.names {
		if err := r.deps.BeamUp(subject); err != nil {
			r.say(subject, fmt.Sprintf("the beam steps of %s failed (%v); way forward: fix the cause it names, then run lym beam start %s", subject, err, subject))
		}
	}
}

// endFailed settles a check with a failed subject.
// failing is the first failed subject in the hold's order, and tries is its count recorded in the hold.
// A subject that failed before any tier ended gets no fix task.
// A hold write that lost the hold to another machine brings nothing up.
// A hold that another adopt of this machine replaced gets no fix task.
func (r *holdCheckRun) endFailed(first, failing string, tries int, record CheckRecord) error {
	r.result.State = checkFailed
	if record.FailedTier == nil {
		r.say(failing, fmt.Sprintf("the adopt check of %s failed before any tier ended, so no fix task was filed; way forward: fix what its notice names, then run %s", failing, r.rerun))
		return nil
	}
	if err := r.deps.PullBolt(); err != nil {
		return fmt.Errorf("pull Bolt before the fix task of %s: %w", failing, err)
	}
	hold, own, found, err := r.deps.Hold(first)
	if err != nil {
		return fmt.Errorf("read the hold before the fix task of %s: %w", failing, err)
	}
	// A hold that cleared or moved to another machine is left to the hold write, which refuses it.
	if found && own && r.lostToReplacement(first, hold) {
		return nil
	}
	task, lines, lost := r.deps.Fix(failing, tries, record, r.rerun)
	r.result.FixTask = task
	for _, line := range lines {
		if strings.HasPrefix(line, fixLimitLineOpening) {
			r.sayLimit(failing, line)
			continue
		}
		r.say(failing, line)
	}
	if lost != nil && !lost.OwnStands {
		r.result.State, r.result.HoldLost = holdStateLost, true
		return nil
	}
	r.bringUp()
	return nil
}

// hubHoldCheckDeps fills holdCheckDeps over the hub of prime.
// A non-nil terminal also receives the gate's output, and noOrch brings each worktree up without its orch.
// Its BeamUp refuses under a test binary, which must start no session or process.
func hubHoldCheckDeps(prime *lymcwd.Location, terminal io.Writer, noOrch bool) (holdCheckDeps, error) {
	boardDir := fabriclayout.BoardDir(prime.HubPath)
	geometry, err := hubgeom.PauseGeometry(prime)
	if err != nil {
		return holdCheckDeps{}, err
	}
	return holdCheckDeps{
		PullBolt: func() error { return boardengine.PullBolt(context.Background(), boardDir) },
		Hold:     func(first string) (boardengine.Hold, bool, bool, error) { return readOwnHold(boardDir, first) },
		Check: func(ctx context.Context, subject, rerun string) (CheckRecord, bool, error) {
			deps, err := hubCheckDeps(prime, subject, terminal)
			if err != nil {
				return CheckRecord{}, false, fmt.Errorf("%w, then re-run %s", err, rerun)
			}
			deps.Rerun = rerun
			return runCheck(ctx, deps)
		},
		Fix: func(subject string, tries int, record CheckRecord, rerun string) (string, []string, *boardengine.HoldRefusal) {
			fix, err := hubFixDeps(prime, subject)
			if err != nil {
				return "", []string{fmt.Sprintf("the fix loop of the adopt check of %s did not run (%v); way forward: fix the cause it names, then re-run %s, the hold standing meanwhile", subject, err, rerun)}, nil
			}
			fix.Tries, fix.Rerun = tries, rerun
			return failedEnd(fix, record)
		},
		Green: func(subject, rerun string) []string {
			green, err := hubGreenDeps(prime, subject, rerun)
			if err != nil {
				return []string{fmt.Sprintf("the green end of the adopt check of %s did not run (%v); way forward: fix the cause it names, then re-run %s", subject, err, rerun)}
			}
			return greenEnd(green)
		},
		RemoveLandedFixTasks: func() []string {
			green, err := hubGreenDeps(prime, boardengine.RootSubject, "")
			if err != nil {
				return []string{fmt.Sprintf("the fix tasks left under landed beams were not looked for (%v); way forward: remove any that `lym board list` shows under a done beam", err)}
			}
			return removeLandedFixTasks(green)
		},
		ClearHold: func() (bool, error) {
			here, err := machinename.ReadIdentity()
			if err != nil {
				return false, err
			}
			return boardengine.ClearHold(boardDir, here)
		},
		DropBoltHold: func() error { return dropBoltHoldEntries(prime, geometry.RecordPath) },
		BeamUp: func(subject string) error {
			if testing.Testing() {
				return orchcli.ErrBeamUpUnderTest
			}
			worktree := subject
			if subject == boardengine.RootSubject {
				worktree = prime.WorktreeName
			}
			location, err := lymcwd.ResolveWorktree(fabricengine.WorktreePath(prime, worktree))
			if err != nil {
				return err
			}
			here, err := machinename.Name()
			if err != nil {
				return err
			}
			_, err = orchcli.BeamUp(location, orchcli.BeamUpOptions{Here: here, SkipOrch: noOrch})
			return err
		},
		Notice: func(subject, line string) error {
			worktree, err := resolveSubjectWorktree(prime, subject)
			if err != nil {
				logger.Warn("adoptcli: posting the adopt check notice from the prime", "subject", subject, "error", err)
				worktree = prime
			}
			return requirePosted(orchcli.NotifyFrom(worktree, runOfSubject(subject), checkProgram, line))
		},
		LimitNotice: func(subject, line string) error {
			worktree, err := resolveSubjectWorktree(prime, subject)
			if err != nil {
				return err
			}
			slug := runOfSubject(subject)
			return requirePosted(orchcli.NotifyRunFrom(worktree, slug, orchcli.DobbyProgram, creelengine.PostTags{Run: slug}, line))
		},
	}, nil
}

// requirePosted turns a notice that no live orch strand received into an error.
func requirePosted(posted bool, err error) error {
	if err == nil && !posted {
		return errors.New("no live orch strand to post to")
	}
	return err
}

// readOwnHold reads the hold the local Bolt records for the subject first.
// It picks in this order: this machine's hold that covers first, its first hold with a subject, its first hold.
// With none of these it reads another machine's first hold.
// The hold comes without the subjects that landed since it was written.
// own reports whether that hold reads as this machine's, and found is false when no hold stands.
func readOwnHold(boardDir, first string) (hold boardengine.Hold, own, found bool, err error) {
	owners, err := boardengine.ReadOwners(boardDir)
	if err != nil {
		return boardengine.Hold{}, false, false, err
	}
	here, err := machinename.ReadIdentity()
	if err != nil {
		return boardengine.Hold{}, false, false, err
	}
	var ownHolds, otherHolds []boardengine.Hold
	for _, standing := range owners.Holds {
		if owners.Registry.ReadsAsHere(standing.Machine, here) {
			ownHolds = append(ownHolds, standing)
		} else {
			otherHolds = append(otherHolds, standing)
		}
	}
	hold, own, found = selectHold(ownHolds, otherHolds, first)
	return hold, own, found, nil
}

// selectHold returns the hold a check of first reads, of this machine's ownHolds and the other machines' otherHolds.
// It picks in this order: the own hold that covers first, the first own hold with a subject, the first own hold.
// With none of these it picks the first of another machine.
// own reports whether it is one of ownHolds, and found is false when both are empty.
func selectHold(ownHolds, otherHolds []boardengine.Hold, first string) (hold boardengine.Hold, own, found bool) {
	for _, standing := range ownHolds {
		if slices.ContainsFunc(standing.Subjects, func(subject boardengine.HoldSubject) bool { return subject.Subject == first }) {
			return standing, true, true
		}
	}
	// A check of an empty hold clears every own hold, so one with a subject left goes ahead of it.
	for _, standing := range ownHolds {
		if len(standing.Subjects) > 0 {
			return standing, true, true
		}
	}
	switch {
	case len(ownHolds) > 0:
		return ownHolds[0], true, true
	case len(otherHolds) > 0:
		return otherHolds[0], false, true
	}
	return boardengine.Hold{}, false, false
}

// dropBoltHoldEntries lifts every bolt-hold entry of the pause record at recordPath that carries no hold reason.
// One carrying a hold reason becomes a hold that stays live.
// It reads the record again after the lift and lifts once more,
// so an entry a dobby tick wrote from the hold it read before the clear does not outlive it.
func dropBoltHoldEntries(prime *lymcwd.Location, recordPath string) error {
	if err := dropBoltHoldEntriesOnce(prime, recordPath); err != nil {
		return err
	}
	return dropBoltHoldEntriesOnce(prime, recordPath)
}

// dropBoltHoldEntriesOnce settles the bolt-hold entries the record at recordPath holds now:
// it lifts each, or turns one with a hold reason into a hold.
// Only a bolt-hold entry of a slug scope is lifted, so an operator's entry stands.
func dropBoltHoldEntriesOnce(prime *lymcwd.Location, recordPath string) error {
	record, err := pauserecord.Read(recordPath)
	if err != nil {
		return err
	}
	var scope []string
	for _, entry := range record.Live {
		if entry.Caller == pauserecord.BoltHoldCaller && entry.Scope != pauserecord.ScopeHub {
			scope = append(scope, entry.Scope)
		}
	}
	if len(scope) == 0 {
		return nil
	}
	deps, _, err := tendercli.HubDeps(prime, os.Getenv(agentname.StrandNameEnv))
	if err != nil {
		return err
	}
	_, err = tenderengine.SyncBoltHold(deps, tenderengine.BoltHoldRequest{Scope: scope})
	return err
}

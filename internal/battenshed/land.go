// land.go implements the land row, which lands a finished child run into the prime.
// It first hands the run's friction notes on (landfriction.go).
// It pulls the prime, runs the hub-wide deploy command once origin holds the landed tip, and prunes the board.
// Inside an area it records the landed commit as a pending deploy, which the operator runs with `lym area deploy`.
// When the pull's records side stopped, or a deploy was recorded inside an area, the row tells the orch.
// A child run that landed no code only prunes the board.

package battenshed

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

const (
	// deployLogFileSuffix is the fixed suffix of the deploy command's output file, joined onto the row's name.
	deployLogFileSuffix = "-deploy.log"
	// deployRetryLogFileSuffix is the suffix of the output file of a deploy run again after a failure.
	deployRetryLogFileSuffix = "-retry" + deployLogFileSuffix
	// landLockPollBase is the first pause between two attempts on a contended land lock.
	landLockPollBase = time.Second
	// landLockPollCeiling is the longest pause between two attempts on a contended land lock.
	landLockPollCeiling = 30 * time.Second
	// primeDirtyWaitBound is how long the row waits for the prime's tracked files to be clean before it gives up with Stuck.
	primeDirtyWaitBound = 10 * time.Minute
	// primeDirtyPollInterval is the pause between two reads of the prime's uncommitted tracked paths.
	primeDirtyPollInterval = 5 * time.Second
	// landedPushWaitBound is how long the row waits for origin to hold the landed tip before it gives up with Stuck.
	landedPushWaitBound = 10 * time.Minute
	// landedPushPollInterval is the pause between two reads of whether origin holds the landed tip.
	landedPushPollInterval = 5 * time.Second
	// DeployTimeout bounds how long one deploy command may run before it is ended.
	DeployTimeout = 30 * time.Minute
	// recordsStopMarkerLine is the row-notice marker line recording that the records-stop notice was posted.
	recordsStopMarkerLine = "records-stop"
)

// LandingSettings holds the hub-wide landing config that a landing reads.
type LandingSettings struct {
	// Deploy is the shell command run in the prime after a landing; empty runs nothing.
	Deploy string
	// DeployBranches lists the base branches whose landings are deployed; an empty list deploys nothing.
	DeployBranches []string
}

// DeployResult is how a deploy command ended once its shell started.
type DeployResult struct {
	// ExitCode is the command's exit code.
	ExitCode int
	// TimedOut reports that the command was ended for running past its timeout.
	TimedOut bool
}

// LandDeps carries every outside effect a landing needs, each behind a seam.
// The seams keep this package from importing the effects, and the caller supplies every path and command.
type LandDeps struct {
	// ChildLanded reports whether the child run landed code, which only a run that finished a Finalize did.
	// A child that landed nothing is neither pulled for nor deployed, and posts no landing notice.
	ChildLanded func() (bool, error)
	// ParentBranch returns the child's recorded parent branch; empty means the origin record carries none.
	ParentBranch func() (string, error)
	// PrimeBranch returns the branch the prime is on.
	PrimeBranch func() (string, error)
	// PrimeDirty returns the prime code worktree's uncommitted tracked paths.
	PrimeDirty func() ([]string, error)
	// Pull pulls the prime; a refusal, a diverged prime included, is an error carrying the reason.
	// A nil error with a non-empty recordsStop means only the records side did not pull; the landing goes on and names it.
	// An error carrying a transient class ends the row as that error rather than as Stuck.
	Pull func(ctx context.Context) (recordsStop string, err error)
	// Landing reads the hub-wide landing config; it is read on every Call.
	Landing func() (LandingSettings, error)
	// RunDeploy runs command in the prime with its output to logPath, ending it after timeout.
	// An error means the shell could not start.
	RunDeploy func(ctx context.Context, command, logPath string, timeout time.Duration) (DeployResult, error)
	// InsideArea reports whether this process runs inside a closed area, where a due deploy is recorded, not run.
	// A nil InsideArea reads as outside.
	InsideArea func() (bool, error)
	// RecordAreaDeploy records the prime's HEAD commit as the pending deploy through the area's supervisor.
	// It answers that commit, and runs only inside an area.
	RecordAreaDeploy func() (commit string, err error)
	// LandedOnOrigin reports whether origin's branch parent holds the prime's HEAD, the tip the pull landed.
	// The deploy refuses a tip origin lacks.
	LandedOnOrigin func(parent string) (bool, error)
	// PushLanded asks the pusher of the prime's landings to push at once, and starts it when none runs.
	PushLanded func() error
	// PruneBoard prunes the done tasks off the board.
	PruneBoard func() error
	// LandLock is the hub-level lock one landing holds for its whole body, acquired without blocking.
	LandLock PrimeLock
	// FrictionHandOff carries the seams that hand the run's friction notes on before the landing.
	// A nil FrictionHandOff.Copy hands nothing on.
	FrictionHandOff FrictionHandOff
	// PauseRequested reports a pending `lym batten pause`; nil reads as never paused.
	PauseRequested func() (bool, error)
	// Sleep is the pause between two polls; a test replaces it to keep the waits out of real time.
	// A nil Sleep resolves to waitOrCancel.
	Sleep func(ctx context.Context, d time.Duration)
	// Now is the clock the dirty-prime bound is measured on; a nil Now resolves to time.Now.
	Now func() time.Time
	// Notices carries the seams the row's notices go through.
	Notices RowNoticeDeps
}

// landProducer lands one finished child run.
type landProducer struct {
	name       string
	slug       string
	deps       LandDeps
	primeLock  PrimeLock
	scratchDir string
	notifier   rowNotifier
}

var _ shedengine.ShedProducer = (*landProducer)(nil)

// NewLand returns a shedengine.ShedProducer that lands the task worktree identified by slug.
// Under the land lock it pulls the prime, runs the deploy command and prunes the board.
// The deploy waits until origin holds the landed tip, which the row asks the landing pusher to push at once.
// Inside an area a due deploy is recorded as pending, with a notice naming `lym area deploy`.
// The row's only other notice is posted when the pull's records side stopped.
// A child that landed no code only prunes the board.
// A failed step ends the row as Stuck naming the step, except a pull that failed transiently, which is its error.
// A pause seen during a wait ends it as Stuck naming the goto that clears the pause.
// Neither posts a notice: the driver's hand-back tells the orch of a stop the stop chain did not settle.
func NewLand(name, slug string, deps LandDeps, primeLock PrimeLock, scratchDir string) shedengine.ShedProducer {
	if deps.Sleep == nil {
		deps.Sleep = waitOrCancel
	}
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.PauseRequested == nil {
		deps.PauseRequested = func() (bool, error) { return false, nil }
	}
	if deps.InsideArea == nil {
		deps.InsideArea = func() (bool, error) { return false, nil }
	}
	return &landProducer{
		name:       name,
		slug:       slug,
		deps:       deps,
		primeLock:  primeLock,
		scratchDir: scratchDir,
		notifier:   newRowNotifier(name, slug, scratchDir, deps.Notices),
	}
}

// stop returns the Stuck verdict for a failed step, or the cancelled-during-run error when ctx ended first.
// It records the reason and posts no notice: the orch hears of the stop only if the stop chain gives it back.
func (p *landProducer) stop(ctx context.Context, reason string) (shedengine.Outcome, shedengine.OutputPointer, error) {
	return p.stuck(ctx, reason, reportStuck)
}

// pause returns the Stuck verdict for a pause request honoured while waiting.
// When ctx ended first, it returns the cancelled-during-run error instead.
// It records the reason as a wait, since the operator asked for the pause.
func (p *landProducer) pause(ctx context.Context, reason string) (shedengine.Outcome, shedengine.OutputPointer, error) {
	return p.stuck(ctx, reason, reportWait)
}

// stuck records reason through record and returns the Stuck verdict.
func (p *landProducer) stuck(ctx context.Context, reason string, record func(producer, reason, scratchDir string, attrs ...any)) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if cerr := cancelErr(ctx, p.name); cerr != nil {
		return "", shedengine.OutputPointer{}, cerr
	}
	record(p.name, reason, p.scratchDir, "slug", p.slug)
	return shedengine.Stuck, shedengine.OutputPointer{Reason: reason}, nil
}

// failure returns the Stuck verdict for a step that failed with err.
func (p *landProducer) failure(ctx context.Context, step string, err error) (shedengine.Outcome, shedengine.OutputPointer, error) {
	return p.stop(ctx, fmt.Sprintf("%s failed: %s", step, err.Error()))
}

// PauseHonouredPrefix leads the reason of a Land Stuck that honours a pause request seen while it waited.
const PauseHonouredPrefix = "pause honoured"

// pausedReason is the reason of a Stuck that honours a pause request seen while waiting for what.
// Shed's blocked persist leaves the pause flag set,
// so the way forward clears it with a goto before the run re-enters the row.
func (p *landProducer) pausedReason(what string) string {
	return fmt.Sprintf("%s: a pause was requested while waiting for %s; batten stays blocked at %s, so run \"lym batten goto %s --to %s\" and then \"lym batten run %s\"",
		PauseHonouredPrefix, what, p.name, p.slug, p.name, p.slug)
}

// Call implements shedengine.ShedProducer.
// It first hands the run's friction notes on, outside the land lock, whether or not the child landed code.
// It then runs, under the land lock, the prime check, the pull, the deploy, the board prune and the records-stop notice.
// Each step is idempotent, so a resume re-runs the row from the top.
// A child that landed nothing skips all but the board prune.
// Every failed step, a seam read error included, is Stuck naming the step; a failed hand-off only warns.
// A cancelled context and a pull error carrying a transient class are the hard errors.
func (p *landProducer) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, p.name); err != nil {
		return "", shedengine.OutputPointer{}, err
	}

	pauseReason, err := p.handOffFriction(ctx)
	if err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	if pauseReason != "" {
		return p.pause(ctx, pauseReason)
	}

	release, reason, paused, err := p.acquireLandLock(ctx)
	if err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	if release == nil {
		if paused {
			return p.pause(ctx, reason)
		}
		return p.stop(ctx, reason)
	}
	defer func() {
		if rerr := release(); rerr != nil {
			logger.Warn("battenshed: release land lock failed", "producer", p.name, "slug", p.slug, "path", p.deps.LandLock.Path, "error", rerr)
		}
	}()

	landed, err := p.deps.ChildLanded()
	if err != nil {
		return p.failure(ctx, "landing check", err)
	}
	if !landed {
		logger.Info("battenshed: the child run landed no code; skipping pull and deploy", "producer", p.name, "slug", p.slug)
		if err := p.deps.PruneBoard(); err != nil {
			return p.failure(ctx, "board prune", err)
		}
		return shedengine.Done, shedengine.OutputPointer{}, nil
	}

	parent, err := p.deps.ParentBranch()
	if err != nil {
		return p.failure(ctx, "prime check", err)
	}
	if parent == "" {
		return p.stop(ctx, "prime check failed: the child's origin record carries no parent branch, so it cannot be compared with the prime's branch")
	}
	primeBranch, err := p.deps.PrimeBranch()
	if err != nil {
		return p.failure(ctx, "prime check", err)
	}

	var recordsStop string
	if parent != primeBranch {
		logger.Info("battenshed: parent branch is not the prime's branch; skipping pull and deploy", "producer", p.name, "slug", p.slug, "parent", parent, "prime", primeBranch)
	} else {
		reason, paused, err := p.waitCleanPrime(ctx)
		if err != nil {
			return "", shedengine.OutputPointer{}, err
		}
		if paused {
			return p.pause(ctx, reason)
		}
		if reason != "" {
			return p.stop(ctx, reason)
		}
		reason, recordsStop, err = p.pull(ctx)
		if err != nil {
			return "", shedengine.OutputPointer{}, err
		}
		if reason != "" {
			return p.stop(ctx, reason)
		}
		reason, paused, err = p.deploy(ctx, parent)
		if err != nil {
			return "", shedengine.OutputPointer{}, err
		}
		if paused {
			return p.pause(ctx, reason)
		}
		if reason != "" {
			return p.stop(ctx, reason)
		}
	}

	if err := p.deps.PruneBoard(); err != nil {
		return p.failure(ctx, "board prune", err)
	}

	p.notifier.recordsStopped(ctx, p.slug, recordsStop)
	return shedengine.Done, shedengine.OutputPointer{}, nil
}

// pull pulls the prime under the prime lock.
// A non-empty reason is the Stuck reason of a failed lock or pull.
// A non-empty recordsStop is the records side's stop message from a pull that otherwise succeeded;
// the deploy runs regardless.
// A non-nil err is the cancelled-during-run diagnosis, or a pull error carrying a transient class.
func (p *landProducer) pull(ctx context.Context) (reason, recordsStop string, err error) {
	release, lockReason, err := acquirePrimeLock(ctx, p.name, p.slug, p.primeLock)
	if err != nil {
		if ctx.Err() != nil {
			return "", "", err
		}
		return "prime lock failed: " + err.Error(), "", nil
	}
	if release == nil {
		return lockReason, "", nil
	}
	recordsStop, pullErr := p.deps.Pull(ctx)
	if rerr := release(); rerr != nil {
		logger.Warn("battenshed: release prime lock failed", "producer", p.name, "slug", p.slug, "path", p.primeLock.Path, "error", rerr)
	}
	if shedengine.TransientOf(pullErr) != "" {
		return "", "", fmt.Errorf("battenshed: %s: pull failed: %w", p.name, pullErr)
	}
	if pullErr != nil {
		return "pull failed: " + pullErr.Error(), "", nil
	}
	return "", recordsStop, nil
}

// deploy runs the deploy command outside the prime lock.
// It runs only when the landing config names one and lists parent in landing.deploy_branches.
// Inside an area it records the landed commit as a pending deploy and posts a notice instead.
// It first waits until origin's parent holds the landed tip, since the deploy refuses a tip origin lacks.
// A deploy that fails while origin's parent still lacks the tip waits for it again and runs once more.
// A non-empty reason is the Stuck reason of the failed step; paused tells a pause honoured in a wait from the failures.
// A non-nil err is the cancelled-during-run diagnosis.
func (p *landProducer) deploy(ctx context.Context, parent string) (reason string, paused bool, err error) {
	settings, err := p.deps.Landing()
	if err != nil {
		return "deploy failed: read the landing config: " + err.Error(), false, nil
	}
	if settings.Deploy == "" {
		return "", false, nil
	}
	if !slices.Contains(settings.DeployBranches, parent) {
		logger.Info("battenshed: parent branch is not in "+configengine.KeyName("landing", "deploy_branches")+"; skipping deploy", "producer", p.name, "slug", p.slug, "parent", parent)
		return "", false, nil
	}
	inside, err := p.deps.InsideArea()
	if err != nil {
		return "deploy failed: find out whether the row runs inside an area: " + err.Error(), false, nil
	}
	if inside {
		return p.recordAreaDeploy(ctx, parent), false, nil
	}

	logPath := filepath.Join(p.scratchDir, p.name+deployLogFileSuffix)
	if err := os.MkdirAll(p.scratchDir, 0o755); err != nil {
		return "deploy failed: " + err.Error(), false, nil
	}
	if reason, paused, err := p.waitLandedOnOrigin(ctx, parent); reason != "" || err != nil {
		return reason, paused, err
	}
	result, err := p.deps.RunDeploy(ctx, settings.Deploy, logPath, DeployTimeout)
	if err == nil && !result.TimedOut && result.ExitCode != 0 {
		held, readErr := p.deps.LandedOnOrigin(parent)
		if readErr != nil {
			logger.Warn("battenshed: could not read whether origin holds the landed tip after a failed deploy, so the deploy does not run again", "producer", p.name, "slug", p.slug, "parent", parent, "error", readErr)
		}
		if readErr == nil && !held {
			logger.Warn("battenshed: the deploy failed while origin lacked the landed tip; it runs again once origin holds it", "producer", p.name, "slug", p.slug, "parent", parent, "exitCode", result.ExitCode, "log", logPath)
			if reason, paused, err := p.waitLandedOnOrigin(ctx, parent); reason != "" || err != nil {
				if reason != "" && !paused {
					reason += fmt.Sprintf("; the first deploy failed with exit code %d, log: %s", result.ExitCode, logPath)
				}
				return reason, paused, err
			}
			logPath = filepath.Join(p.scratchDir, p.name+deployRetryLogFileSuffix)
			result, err = p.deps.RunDeploy(ctx, settings.Deploy, logPath, DeployTimeout)
		}
	}
	wayForward := fmt.Sprintf("log: %s; way forward: fix the cause, then run \"lym batten run %s\" from the prime", logPath, p.slug)
	switch {
	case err != nil:
		return fmt.Sprintf("deploy failed: the shell could not start (%s); %s", err.Error(), wayForward), false, nil
	case result.TimedOut:
		return fmt.Sprintf("deploy failed: timed out after %s; %s", DeployTimeout, wayForward), false, nil
	case result.ExitCode != 0:
		return fmt.Sprintf("deploy failed: exit code %d; %s", result.ExitCode, wayForward), false, nil
	}
	return "", false, nil
}

// recordAreaDeploy records the landed commit as a pending deploy, asks for the push of the tip, and posts the notice.
// The deploy itself runs on the host, by the operator's `lym area deploy`.
// A non-empty reason is the Stuck reason of a failed record or push request.
func (p *landProducer) recordAreaDeploy(ctx context.Context, parent string) (reason string) {
	commit, err := p.deps.RecordAreaDeploy()
	if err != nil {
		return fmt.Sprintf("deploy failed: record the pending deploy of the landed commit through the area's supervisor: %s; way forward: run \"lym batten run %s\" from the prime once the area's supervisor runs", err.Error(), p.slug)
	}
	if err := p.deps.PushLanded(); err != nil {
		return fmt.Sprintf("deploy held: ask for the push of the landed tip: %s; way forward: run \"lym batten run %s\" from the prime", err.Error(), p.slug)
	}
	logger.Info("battenshed: the row runs inside an area; recorded the pending deploy for the operator", "producer", p.name, "slug", p.slug, "parent", parent, "commit", commit)
	p.notifier.deployRecorded(ctx, parent, commit)
	return ""
}

// waitLandedOnOrigin waits, for at most a fixed time bound, until origin's branch parent holds the landed tip.
// A tip origin lacks is first handed to the landing pusher, marked to push at once.
// A non-empty stuckReason is a pause honoured, a failed read or push request, or the bound spent.
// paused tells the pause from the failures.
// A non-nil err is the cancelled-during-run diagnosis.
func (p *landProducer) waitLandedOnOrigin(ctx context.Context, parent string) (stuckReason string, paused bool, err error) {
	var deadline time.Time
	for {
		held, readErr := p.deps.LandedOnOrigin(parent)
		if cerr := cancelErr(ctx, p.name); cerr != nil {
			return "", false, cerr
		}
		if readErr != nil {
			return fmt.Sprintf("deploy held: read whether origin's %s holds the landed tip: %s", parent, readErr.Error()), false, nil
		}
		if held {
			return "", false, nil
		}
		if deadline.IsZero() {
			if pushErr := p.deps.PushLanded(); pushErr != nil {
				return fmt.Sprintf("deploy held: ask for the push of the landed tip: %s", pushErr.Error()), false, nil
			}
			deadline = p.deps.Now().Add(landedPushWaitBound)
			logger.Info("battenshed: origin lacks the landed tip, so the row asked for its push and waits for it before the deploy", "producer", p.name, "slug", p.slug, "parent", parent)
		} else if !p.deps.Now().Before(deadline) {
			return fmt.Sprintf("deploy held: origin's %s still lacks the landed tip after %s; way forward: from the prime, run `lym loom pusher --worktree . --landing --push-now` and mend what keeps the push from landing, then run \"lym batten run %s\" from the prime", parent, landedPushWaitBound, p.slug), false, nil
		}
		pauseRequested, pauseErr := p.deps.PauseRequested()
		if cerr := cancelErr(ctx, p.name); cerr != nil {
			return "", false, cerr
		}
		if pauseErr != nil {
			return fmt.Sprintf("deploy held: read the pause flag: %s", pauseErr.Error()), false, nil
		}
		if pauseRequested {
			return p.pausedReason("origin to hold the landed tip"), true, nil
		}
		p.deps.Sleep(ctx, landedPushPollInterval)
		if cerr := cancelErr(ctx, p.name); cerr != nil {
			return "", false, cerr
		}
	}
}

// acquireLandLock takes the land lock, polling a contended one with no time limit.
// Its results are those of acquirePolled.
func (p *landProducer) acquireLandLock(ctx context.Context) (release func() error, stuckReason string, paused bool, err error) {
	return p.acquirePolled(ctx, p.deps.LandLock, "land lock", 0)
}

// acquirePolled takes lock, polling a contended one until bound is spent; a zero bound polls with no time limit.
// The poll interval starts at a base, doubles on each attempt, and stops growing at a ceiling.
// label names the lock in the log line and in every reason.
// A non-nil release means the lock is held and the caller must call it exactly once.
// A non-empty stuckReason is a pause honoured between two polls, a failed pause-flag read or acquire, or the bound spent.
// paused tells the pause from the failures.
// A non-nil err is the cancelled-during-run diagnosis.
func (p *landProducer) acquirePolled(ctx context.Context, lock PrimeLock, label string, bound time.Duration) (release func() error, stuckReason string, paused bool, err error) {
	poll := landLockPollBase
	var deadline time.Time
	if bound > 0 {
		deadline = p.deps.Now().Add(bound)
	}
	for attempt := 0; ; attempt++ {
		rel, ok, acquireErr := lock.Acquire()
		if cerr := cancelErr(ctx, p.name); cerr != nil {
			return nil, "", false, cerr
		}
		if acquireErr != nil {
			return nil, fmt.Sprintf("%s failed: acquire %q: %s", label, lock.Path, acquireErr.Error()), false, nil
		}
		if ok {
			return rel, "", false, nil
		}
		if attempt == 0 {
			logger.Info("battenshed: "+label+" contended, waiting", "producer", p.name, "path", lock.Path, "slug", p.slug)
		}
		if bound > 0 && !p.deps.Now().Before(deadline) {
			return nil, fmt.Sprintf("%s failed: %q still held after %s", label, lock.Path, bound), false, nil
		}
		pauseRequested, pauseErr := p.deps.PauseRequested()
		if cerr := cancelErr(ctx, p.name); cerr != nil {
			return nil, "", false, cerr
		}
		if pauseErr != nil {
			return nil, fmt.Sprintf("%s failed: read the pause flag: %s", label, pauseErr.Error()), false, nil
		}
		if pauseRequested {
			return nil, p.pausedReason("the " + label), true, nil
		}
		p.deps.Sleep(ctx, poll)
		if cerr := cancelErr(ctx, p.name); cerr != nil {
			return nil, "", false, cerr
		}
		poll = min(poll*2, landLockPollCeiling)
	}
}

// waitCleanPrime waits, for at most a fixed time bound, until the prime has no uncommitted tracked paths.
// A non-empty stuckReason is a pause honoured, a failed read, or the bound spent, naming the uncommitted paths.
// paused tells the pause from the failures.
// A non-nil err is the cancelled-during-run diagnosis.
func (p *landProducer) waitCleanPrime(ctx context.Context) (stuckReason string, paused bool, err error) {
	deadline := p.deps.Now().Add(primeDirtyWaitBound)
	for {
		dirty, readErr := p.deps.PrimeDirty()
		if cerr := cancelErr(ctx, p.name); cerr != nil {
			return "", false, cerr
		}
		if readErr != nil {
			return fmt.Sprintf("prime check failed: read the prime's uncommitted paths: %s", readErr.Error()), false, nil
		}
		if len(dirty) == 0 {
			return "", false, nil
		}
		if !p.deps.Now().Before(deadline) {
			return fmt.Sprintf("prime check failed: the prime still has uncommitted tracked paths after %s: %s; way forward: commit or discard them, then run \"lym batten run %s\" from the prime", primeDirtyWaitBound, strings.Join(dirty, ", "), p.slug), false, nil
		}
		pauseRequested, pauseErr := p.deps.PauseRequested()
		if cerr := cancelErr(ctx, p.name); cerr != nil {
			return "", false, cerr
		}
		if pauseErr != nil {
			return fmt.Sprintf("prime check failed: read the pause flag: %s", pauseErr.Error()), false, nil
		}
		if pauseRequested {
			return p.pausedReason("a clean prime"), true, nil
		}
		p.deps.Sleep(ctx, primeDirtyPollInterval)
		if cerr := cancelErr(ctx, p.name); cerr != nil {
			return "", false, cerr
		}
	}
}

// deployRecorded posts the notice that the deploy of the parent branch waits for the operator.
// The deploy is recorded as pending for commit.
// The line names the landed slug, the commit and the way forward, `lym area deploy` from a host shell.
// A notice that could not be posted is held back or dropped with a Warn.
func (n rowNotifier) deployRecorded(ctx context.Context, parent, commit string) {
	if n.deps.Notify == nil || ctx.Err() != nil {
		return
	}
	n.send(ctx, fmt.Sprintf("%s %s: the deploy of %s is not run inside the area; commit %s is recorded as pending; way forward: run `lym area deploy` in the hub from a host shell", noticePrefix, n.slug, parent, commit))
}

// recordsStopped posts the notice of a records side that did not pull in a landing, once per batten run.
// The notice names the landed slug and the stop of the prime's records side.
// It posts nothing when recordsStop is empty, since the landing then needs nothing from the orch.
// The marker line is written only once the notice was posted,
// and a notice that could not be posted is held back or dropped with a Warn, never retried.
func (n rowNotifier) recordsStopped(ctx context.Context, landed, recordsStop string) {
	if recordsStop == "" || n.deps.Notify == nil || ctx.Err() != nil {
		return
	}
	if slices.Contains(n.readMarker(), recordsStopMarkerLine) {
		return
	}
	line := fmt.Sprintf("%s %s: landed; the prime's records did not pull: %s", noticePrefix, landed, recordsStop)
	if n.send(ctx, line) {
		n.setMarkerLine(recordsStopMarkerLine, recordsStopMarkerLine)
	}
}

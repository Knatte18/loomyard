// drive.go holds the shed driver's settle loop, which steps the run through the shared --until-stop loop body.
// It decides each stop by the closed rule table and carries the decision out.
// Each move leaves a settle record, and each hand-back leaves a stop report.
// The loop works over injected seams, so every branch is testable without a process;
// the seams a recipe has no use for are optional groups.

package sheddriver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// DriveWait records that a driver is waiting out a network failure.
// It stands from the first wait of a network stop and across the re-steps between its waits.
// The driver removes it when it settles a stop that is no network failure, and when it ends.
type DriveWait struct {
	// Producer is the row the run stopped at.
	Producer string `json:"producer"`
	// Class is the transient class of the failure.
	Class string `json:"class"`
	// Since is when the first wait started.
	Since time.Time `json:"since"`
}

// driveWaitLock returns the lock path guarding the wait record at recordPath.
func driveWaitLock(recordPath string) string {
	return recordPath + ".lock"
}

// ReadDriveWait reads the wait record at recordPath and whether a driver still holds the lock at driverLockPath.
// standing is true while the record exists, and driverGone is true when it stands with the lock free: its driver died.
// A missing record reads as not standing, and a record that does not read or decode returns its error.
// The lock is only probed, by a non-blocking shared try released at once.
func ReadDriveWait(recordPath, driverLockPath string) (wait DriveWait, standing, driverGone bool, err error) {
	// The lock is probed before the record is read: a driver removes its record before it releases the lock,
	// so a free lock never pairs with the record of a driver that ended on its own.
	free, err := driverLockFree(driverLockPath)
	if err != nil {
		return DriveWait{}, false, false, err
	}
	wait, standing, err = state.ReadJSON[DriveWait](recordPath, driveWaitLock(recordPath))
	if err != nil {
		return DriveWait{}, false, false, fmt.Errorf("sheddriver: read the wait record %s: %w", recordPath, err)
	}
	return wait, standing, standing && free, nil
}

// driverLockFree reports whether no process holds the driver lock at path.
// A lock whose directory does not exist was never taken.
func driverLockFree(path string) (bool, error) {
	if _, err := os.Stat(filepath.Dir(path)); errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	probe, free, err := lock.TryAcquireReadLock(path)
	if err != nil {
		return false, fmt.Errorf("sheddriver: probe the driver lock %s: %w", path, err)
	}
	if !free {
		return false, nil
	}
	if err := probe.Release(); err != nil {
		return false, fmt.Errorf("sheddriver: release the driver lock probe %s: %w", path, err)
	}
	return true, nil
}

// Exit is how a driver run ended.
type Exit string

const (
	// ExitDone is a run that finished.
	ExitDone Exit = "done"
	// ExitHandBack is a run handed back to its parent and parked.
	ExitHandBack Exit = "hand-back"
	// ExitHandOver is a run handed over to a fresh driver of a newer build.
	ExitHandOver Exit = "hand-over"
	// ExitBusy is a step that reported another holder of the run.
	ExitBusy Exit = "busy"
	// ExitRunningElsewhere is a recheck that found the run running or its run lock held.
	ExitRunningElsewhere Exit = "running-elsewhere"
	// ExitYield is a pass that ended on a step that yielded, with nothing decided and the run left as it was.
	ExitYield Exit = "yield"
)

// Deps is the shed driver's whole surface to the world.
// The groups below the required seams are optional: a nil group only removes rows or agents from the rule table,
// and a stop a removed row would have caught meets the later rows unchanged.
type Deps struct {
	// RunID is the run the driver settles.
	RunID string
	// Step runs one --until-stop step, consuming attempt when it is non-empty, and returns the envelope it printed.
	Step func(ctx context.Context, attempt string) ([]byte, error)
	// Goto moves the halted run onto target.
	Goto func(ctx context.Context, target string) error
	// ReadStatus reads the run's status; found is false when it has no status file.
	ReadStatus func() (status shedengine.Status, found bool, err error)
	// RunLockHeld reports whether another process holds the run lock.
	RunLockHeld func() (bool, error)
	// SaveEnvelope keeps a stop envelope under the run's drive-reports directory and returns its path.
	SaveEnvelope func(raw []byte) (string, error)
	// SettlePath is the run's settle-records file.
	SettlePath string
	// FrictionDir is the run's friction directory, which the stop report quotes; empty reads none.
	FrictionDir string
	// Pause reads what the hub's pause record says about the run's slug at now.
	Pause func(now time.Time) (pauserecord.Coverage, error)
	// PauseHold waits until no pause covers the run's slug.
	PauseHold func(ctx context.Context) error
	// NewReportPath returns a fresh stop report path.
	NewReportPath func() string
	// HandBack holds what a hand-back reads; its report path is a fresh one for each hand-back.
	HandBack HandBackDeps
	// Tackler spawns the tackler for stop, or returns the verdict of an earlier attempt, writing its report at reportPath.
	Tackler func(stop Stop, reportPath string) (TacklerEnvelope, error)
	// ConsumeTackler applies the resume of the tackler attempt in attemptDir to the run.
	ConsumeTackler func(attemptDir string) error
	// OpenAttempts names the newest tackler and arbiter attempts for key, empty if none, and whether the tackler applied.
	OpenAttempts func(key StopKey) (tackler, arbiter string, tacklerApplied bool, err error)
	// Now is the clock.
	Now func() time.Time

	// Wait waits delay before a re-step, returning early with ctx's error once ctx ends; nil waits on the real clock.
	Wait func(ctx context.Context, delay time.Duration) error
	// NetworkWaitCeiling is the longest wait before a re-step of a network failure;
	// zero caps every such wait at the first one.
	NetworkWaitCeiling time.Duration
	// WaitRecordPath is where the driver keeps its DriveWait record while it waits out a network failure;
	// empty keeps none.
	WaitRecordPath string
	// CommitRecords commits the run's records at a done stop; nil commits nothing.
	// A done stop that reported friction: failed calls it again after its hand-back report; repeat calls must do nothing.
	CommitRecords func() error
	// WriteFrictionNote writes the friction note of a paused stop that carries no reason; nil writes none.
	WriteFrictionNote func(stop Stop) error
	// Watched reports whether a live batten watches the run; nil is never watched.
	Watched func() bool
	// Arbiter is the stronger agent a tackler escalates to; nil means none is wired.
	Arbiter *ArbiterSeam
	// HandOver hands the run to a fresh driver of a newer build; nil means the driver reads no build and never hands over.
	HandOver *HandOverSeam
	// Tamper compares the worktree with the snapshot the tackler recorded; nil acts on a verdict without the comparison.
	Tamper *TamperSeam
	// StartCheck judges a blocked row before any step; a refusal hands the run back, and nil checks nothing.
	StartCheck func(row string) (refusal string, err error)
	// HandsBack reports whether a blocked stop with a producer and persisted error goes to the orch; nil marks none.
	HandsBack func(producer, reason string) bool
	// CompletedWake reads the stamp of the row's last completed wake, and whether one is recorded; nil reads none.
	// A stamp at least wakeRestartGap after a key's last re-step restarts its repair count, so a long wait gets re-stepped.
	CompletedWake func(row string) (at time.Time, found bool, err error)
	// StopRecord is where the driver keeps the stop record that gives each stop its identity.
	// An empty Path keeps the record in memory.
	// A restarted driver then neither takes an identity over nor opens one at the stop it finds.
	// A record that cannot be read gives the found stop the identity the settle records last name at its key,
	// and a new one when none names it.
	StopRecord StopRecordPaths
	// Autonomy reads the run's beam.autonomy level at a hand-back; nil reads the level "false".
	Autonomy func() stopclass.Level
	// RecordHalt writes a hand-back's halt facts on the halt entry at index of the run's status, an entry at row;
	// nil writes them on the stop record alone.
	RecordHalt func(index int, row string, facts shedengine.HaltFacts) error
	// PreconditionHaltsLeaveNoEntry is true when the run's precondition-unmet halts append no history entry.
	// Such a halt comes from a restore that fails before any row runs.
	// False takes the newest entry as such a halt's own.
	PreconditionHaltsLeaveNoEntry bool
	// BoardSync brings the board level with origin before the re-step of a refused board claim;
	// nil removes the board-claim rows, and such a stop meets the later rows.
	BoardSync func() error
}

// ArbiterSeam is the stronger agent a tackler escalation, or a stop only it may judge, goes to.
type ArbiterSeam struct {
	// EscalationPending reports whether the arbiter admits the awaiting stop at producer: its eligibility, not pendency.
	EscalationPending func(producer string) (bool, error)
	// Judge spawns the arbiter for the stop envelope at envelopePath, or returns the verdict of an earlier attempt.
	Judge func(envelopePath, reportPath, caseBriefPath string) (ArbiterOutcome, error)
	// AttemptEnvelope returns the stop envelope the arbiter attempt in attemptDir recorded, for the restart read of an open attempt.
	AttemptEnvelope func(attemptDir string) (envelopePath string, err error)
	// JudgesFirst reports whether a blocked stop goes to the arbiter before the tackler judges it; nil marks no stop.
	JudgesFirst func(producer, reason string) bool
	// BudgetEscalation reports whether the awaiting stop at producer is a review escalation of cause budget.
	// The stop's class names such an escalation; nil marks none.
	BudgetEscalation func(producer string) (bool, error)
	// AwaitsOperator reports whether the awaiting stop at producer is a review escalation recorded as the operator's alone.
	// Such a round is at or past its perch's hard cap and holds what no accept passes at full autonomy.
	// The driver reads it only at full autonomy, and nil marks none.
	AwaitsOperator func(producer string) (bool, error)
	// FileNote files note on the board, creating it or rewriting the entry of the same slug.
	// The driver calls it for an arbiter resume whose outcome carries a note, before the run goes on.
	FileNote func(note ArbiterNote) error
}

// ArbiterNote is a board note an arbiter's settle leaves for the driver to file.
type ArbiterNote struct {
	// Slug names the note's board entry, the same for every filing of one settle.
	Slug  string
	Title string
	Body  string
}

// FilingFailure returns what the run's parent is told when the note could not be filed for cause.
// The first entry names the failure and its way forward;
// the others carry the title and body that filing the note by hand needs.
func (n ArbiterNote) FilingFailure(cause error) []string {
	return []string{
		fmt.Sprintf("the board note %s of the arbiter's settle could not be filed: %v; way forward: file it with `lym board upsert`, kind note and one type label, then run `lym loom resume`", n.Slug, cause),
		"the note's title: " + n.Title,
		"the note's body:\n\n      " + strings.ReplaceAll(strings.TrimRight(n.Body, "\n"), "\n", "\n      "),
	}
}

// ArbiterOutcome is what the driver reads off the arbiter's verdict envelope.
type ArbiterOutcome struct {
	// Resume is true when the arbiter's verdict is to resume the run.
	Resume   bool
	Reason   string
	Question string
	Goto     string
	// Cause is empty for the agent's own verdict, else why the call itself handed the stop on.
	Cause       string
	Attempt     int
	AttemptDir  string
	VerdictPath string
	// Verdict is the verdict word the stop report's attempt line quotes.
	Verdict string
	// Role is the role name the stop report's attempt line quotes.
	Role string
	// Commits lists the commits the arbiter made on the task branch, each a short SHA and its subject.
	// It is empty when the arbiter made none.
	Commits []string
	// Note is the board note a resume leaves for the driver to file; nil when it leaves none.
	Note *ArbiterNote
}

// HandOverSeam hands the run to a fresh driver of a newer build.
type HandOverSeam struct {
	// OnDiskBuild reads the build identity of the lym executable now on disk.
	OnDiskBuild func() (buildvcs.Identity, error)
	// BuildChanged reports whether the last step ran a known build other than onDisk.
	BuildChanged func(onDisk buildvcs.Identity) bool
	// ReleaseLock releases the driver lock.
	ReleaseLock func() error
	// Executable is the on-disk lym path resolved when the driver was wired, before any deploy replaced it.
	Executable string
	// SpawnSuccessor starts a detached driver of the on-disk build from the lym at executable.
	SpawnSuccessor func(executable string) error
}

// TamperSeam compares the worktree with what the tackler found.
type TamperSeam struct {
	// Snapshot reads the worktree state a tackler must leave as it found it.
	Snapshot func() (WorktreeSnapshot, error)
	// AttemptSnapshot reads the worktree snapshot the tackler attempt in tacklerDir recorded at spawn.
	AttemptSnapshot func(tacklerDir string) (WorktreeSnapshot, error)
}

// goDriver settles one run's stops over its seams.
// rules and attempts are what the stop report quotes for the stop in hand.
// pendingAttempt is the arbiter attempt the next step consumes;
// pendingNotice is the outcome line held until that step consumes it.
// judged is whether the tackler or the arbiter was asked to judge a stop.
// judgedKey is the key of the stop it was asked about.
// A stop other than that one is not a judged stop, whatever judged says.
// waitSince is when the standing wait record's first wait started, zero while the driver keeps none.
// stops is the stop record, read once when stopsRead turns true, and stopsUnreadable is set when that read failed.
// tracked is whether this driver classified the stop at trackedKey since its last step.
// exit is how the run ended.
type goDriver struct {
	deps            Deps
	rules           []string
	attempts        []driveAttemptNote
	pendingAttempt  string
	pendingNotice   *arbiterSettledNotice
	judged          bool
	judgedKey       StopKey
	waitSince       time.Time
	stops           shedrun.StopRecord
	stopsRead       bool
	stopsUnreadable bool
	tracked         bool
	trackedKey      StopKey
	exit            Exit
}

// arbiterSettledNotice is what the parent hears once the arbiter's resume is consumed:
// the awaiting stop the arbiter settled and the path of its verdict.
type arbiterSettledNotice struct {
	stop        Stop
	verdictPath string
}

// Run steps the run and settles each stop until the run is done or another holder has it.
// A hand-back also ends the driver, and Run returns how it ended.
// A failure the driver cannot act on is handed back;
// only a failed hand-back or a cancelled context is returned as an error.
func Run(ctx context.Context, deps Deps) (Exit, error) {
	d := &goDriver{deps: deps}
	err := d.run(ctx)
	return d.exit, err
}

// run steps the run and settles each stop until the driver is finished.
func (d *goDriver) run(ctx context.Context) error {
	// A record a killed driver left must not read as a live wait under this driver's lock.
	d.removeWaitRecord()
	defer d.endWait()
	status, statusFound, err := d.deps.ReadStatus()
	if err != nil {
		return d.handBackFailure(fmt.Errorf("reading the status before the first step: %w", err))
	}
	d.openFoundStop(status, statusFound)
	stop, resumed, err := d.resumeOpenAttempt(ctx, status, statusFound)
	if err != nil {
		return d.handBackFailure(err)
	}
	if !resumed {
		if handedBack, err := d.checkBlockedStart(status, statusFound); err != nil || handedBack {
			return err
		}
	}
	attempt := ""
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !resumed {
			// A step handed an arbiter attempt keeps the open stop until its envelope is read.
			// The stop then closes unless the envelope refuses the attempt:
			// a step that refuses it leaves the run at the stop the arbiter judged, under that stop's identity.
			if attempt == "" {
				d.closeStop()
			}
			raw, err := d.deps.Step(ctx, attempt)
			if err != nil {
				return d.handBackFailure(fmt.Errorf("the step failed to run: %w", err))
			}
			stop, err = parseDriveStop(raw)
			if err != nil {
				return d.handBackFailure(err)
			}
			attemptHeld := attempt != "" && stop.Kind != shedverbs.KindBusy
			attemptRefused := attemptHeld && arbiterAttemptRefused(raw)
			if attempt != "" && !attemptRefused {
				d.closeStop()
			}
			if attemptHeld && !attemptRefused {
				d.noticeArbiterSettled()
			}
			// A yield decides nothing: no envelope, rule row, report, repair or budget applies,
			// and the pass ends with the run as it was.
			// A run waiting at a row yields on every pass, so a saved envelope would be one more file per pass for the whole wait.
			if stop.OK && stop.LoopState == string(shedengine.StateRunning) && stop.Outcome == string(shedengine.Yield) {
				logger.Debug("sheddriver: drive: the step yielded; ending the pass", "run", d.deps.RunID, "producer", stop.CurrentProducer)
				d.exit = ExitYield
				return nil
			}
			path, err := d.deps.SaveEnvelope(raw)
			if err != nil {
				return d.handBackFailure(fmt.Errorf("saving the stop envelope: %w", err))
			}
			stop.EnvelopePath = path
			if attemptRefused {
				return d.handBackRefusedAttempt(stop)
			}
		}
		if attempt == "" {
			d.rules, d.attempts, d.judged = nil, nil, false
		}
		resumed = false

		next, exit, err := d.settleStop(ctx, stop)
		if err != nil || exit {
			return err
		}
		attempt = next
	}
}

// arbiterAttemptRefused reports whether the step envelope refused the arbiter attempt it was handed.
func arbiterAttemptRefused(envelope []byte) bool {
	var decoded struct {
		ArbiterAttempt string `json:"arbiter_attempt"`
	}
	return json.Unmarshal(envelope, &decoded) == nil && decoded.ArbiterAttempt != ""
}

// handBackRefusedAttempt hands the run back after a step refused the arbiter attempt it was handed.
// The refusal's envelope names no stop, and a refused attempt leaves the run where it was,
// so the hand-back is at the stop the status shows.
// While the status still shows the stop the arbiter judged, the hand-back keeps that stop's identity and class.
// The stop report quotes the refusal's error.
// An unreadable or absent status hands back at the key of the stop the arbiter judged.
func (d *goDriver) handBackRefusedAttempt(refusal Stop) error {
	d.rules = append(d.rules, "the step refused the arbiter's attempt: "+refusal.Error)
	stop := refusal
	stop.CurrentProducer, stop.HistoryLength, stop.LoopState = d.judgedKey.CurrentProducer, d.judgedKey.HistoryLength, d.judgedKey.State
	if status, found, err := d.deps.ReadStatus(); err != nil {
		logger.Warn("sheddriver: drive: the status is unreadable; handing the refused attempt back at the judged stop", "run", d.deps.RunID, "error", err)
	} else if found {
		stop = stopFromStatus(status, d.deps.HandsBack)
		stop.EnvelopePath = refusal.EnvelopePath
	}
	return d.handBackAs(stop, driveHandBack{}, "the step refused the arbiter attempt")
}

// settleStop decides stop and carries the decision out.
// It returns the arbiter attempt the next step consumes, and exit true when the driver is finished.
func (d *goDriver) settleStop(ctx context.Context, stop Stop) (attempt string, exit bool, err error) {
	for {
		facts, err := d.facts(stop)
		if err != nil {
			d.trackUnreadableFacts(stop)
			return "", true, d.handBackStop(stop, driveDecision{Rule: "the driver could not read the facts of the stop"}, err)
		}
		decision := decideDrive(stop, facts)
		d.rules = append(d.rules, decision.Rule)
		if decision.Action != driveActionDone && decision.Action != driveActionBusyExit {
			d.trackStop(stop, classOf(stop, decision, facts))
		}
		if decision.Wait == 0 {
			d.endWait()
		}
		switch decision.Action {
		case driveActionDone:
			return "", true, d.finishDone(stop)
		case driveActionBusyExit:
			d.settle(stop, shedrun.SettlerGoRule, shedrun.SettleBusyExit, decision.Rule, "")
			logger.Info("sheddriver: drive: another holder has the run; exiting", "run", d.deps.RunID, "holder", stop.Error)
			d.exit = ExitBusy
			return "", true, nil
		}
		if decision.Wait > 0 {
			d.noteWait(stop)
			if err := d.wait(ctx, decision.Wait); err != nil {
				return "", true, err
			}
		}
		if decision.Action != driveActionHandBack && decision.Action != driveActionRelayHandBack {
			if err := d.holdPause(ctx); err != nil {
				return "", true, err
			}
		}
		next, exit, err := d.recheck(stop)
		if err != nil {
			return "", true, d.handBackStop(stop, decision, err)
		}
		if exit {
			return "", true, nil
		}
		if next.Restep {
			return d.takePendingAttempt(), false, nil
		}
		if next.Key() != stop.Key() {
			stop = next
			continue
		}

		switch decision.Action {
		case driveActionRestep:
			if decision.SyncBoard {
				if err := d.deps.BoardSync(); err != nil {
					failed := driveDecision{Rule: "a refused board claim: the board sync failed, hand back"}
					// The stop report quotes the rules applied, so this one takes the place of the re-step that never happened.
					d.rules[len(d.rules)-1] = failed.Rule
					return "", true, d.handBackStop(stop, failed, fmt.Errorf("syncing the board before the re-step: %w", err))
				}
			}
			d.settle(stop, shedrun.SettlerGoRule, shedrun.SettleRestep, decision.Rule, "")
			return "", false, nil
		case driveActionTackler, driveActionArbiter:
			d.judged, d.judgedKey = true, stop.Key()
			var moved Stop
			if decision.Action == driveActionTackler {
				moved, exit, err = d.tackle(ctx, stop)
			} else {
				moved, exit, err = d.arbitrate(ctx, stop, "")
			}
			switch {
			case err != nil || exit:
				return "", true, err
			case moved.Restep:
				return d.takePendingAttempt(), false, nil
			}
			stop = moved
			continue
		case driveActionHandBack, driveActionRelayHandBack:
			return "", true, d.handBackStop(stop, decision, nil)
		case driveActionHandOver:
			return "", true, d.handOver(ctx, stop)
		}
		panic(fmt.Sprintf("sheddriver: drive: the rule table returned the unhandled action %q", decision.Action))
	}
}

// handedOver reports whether the settle records hold a hand-over for key under the build labelled build.
func handedOver(records []SettleRecord, key StopKey, build string) bool {
	for _, record := range records {
		if record.StopKey == key && record.Action == shedrun.SettleHandOver && record.Build == build {
			return true
		}
	}
	return false
}

// handOver hands the run to a fresh driver of the on-disk build at a binary-eligible stop.
// It holds any pause first and runs only when the last step ran another build.
// It hands over whatever the tree holds.
// A step of the old build can fail midway, as on a board stencil installed after it started.
// Such a step leaves its producer's output uncommitted, and only the on-disk build can re-step it.
// An on-disk build that cannot be read hands the run back.
// The seam must be set: the rule table reaches a hand-over only over facts that seam reads.
func (d *goDriver) handOver(ctx context.Context, stop Stop) error {
	if err := d.holdPause(ctx); err != nil {
		return err
	}
	// A stop not handed over loses the hand-over's class and counts as a halt.
	untracked := classOf(stop, driveDecision{}, driveFacts{})
	onDisk, err := d.deps.HandOver.OnDiskBuild()
	if err != nil {
		d.trackStop(stop, untracked)
		return d.handBackAs(stop, driveHandBack{Rules: []string{"reading the on-disk build: " + err.Error()}}, "the on-disk build could not be read")
	}
	return d.handOverTo(stop, onDisk, untracked)
}

// handOverOnNewerBoardCopy hands the run over to a fresh driver of the on-disk build on a newer board copy refusal.
// The refusal is a judgeErr that wraps a stencilstore.NewerBoardCopyError.
// The tackler's or the arbiter's call returned it at stop.
// The running build refuses to render a stencil a newer build wrote, and the on-disk build may render it.
// agent names the agent whose call failed, for the rule the stop report quotes.
// On such a refusal, with the hand-over seam wired, it holds any pause before it reads the on-disk build.
// A build deployed during the pause is therefore the one read.
// Before the hand-over it retracks the stop under the stale-build class.
// The hand-over therefore counts as no halt.
// settled is false, and nothing is handed over, for any other error.
// It is also false when the hand-over seam is unwired.
// The same holds for an on-disk build that cannot be read or is the running build.
// It is also false when the settle records cannot be read.
// It holds too when the settle records already have a hand-over at the stop's key under the on-disk build.
// The caller hands the run back whenever settled is false.
// While settled is true, err is the hold's or the hand-over's own error.
func (d *goDriver) handOverOnNewerBoardCopy(ctx context.Context, stop Stop, agent string, judgeErr error) (settled bool, err error) {
	var newer *stencilstore.NewerBoardCopyError
	seam := d.deps.HandOver
	if !errors.As(judgeErr, &newer) || seam == nil {
		return false, nil
	}
	if err := d.holdPause(ctx); err != nil {
		return true, err
	}
	onDisk, err := seam.OnDiskBuild()
	if err != nil {
		logger.Warn("sheddriver: drive: the on-disk build is unreadable; handing back the newer board copy refusal", "run", d.deps.RunID, "error", err)
		return false, nil
	}
	build := onDisk.Label()
	if build == buildvcs.Running().Label() {
		logger.Warn("sheddriver: drive: the on-disk build is the running build; handing back the newer board copy refusal", "run", d.deps.RunID, "build", build)
		return false, nil
	}
	records, err := ReadSettleRecords(d.deps.SettlePath)
	if err != nil {
		logger.Warn("sheddriver: drive: the settle records are unreadable; handing back the newer board copy refusal", "run", d.deps.RunID, "error", err)
		return false, nil
	}
	if handedOver(records, stop.Key(), build) {
		return false, nil
	}

	d.rules = append(d.rules, fmt.Sprintf("the %s's prompt refused a stencil board copy a newer build wrote: hand over to a fresh driver of the on-disk build", agent))
	d.loadStops()
	untracked := classOf(stop, driveDecision{}, driveFacts{})
	if d.stops.Open && d.stops.Stop.StopKey == stop.Key() {
		untracked = stopclass.Class(d.stops.Stop.Class)
	}
	d.trackStop(stop, stopclass.ClassStaleBuild)
	return true, d.handOverTo(stop, onDisk, untracked)
}

// handOverTo hands the run at stop to a fresh driver of the build onDisk.
// It records the hand-over and leaves the stop report, the park and the unwatched parent's notice.
// It then releases the driver lock and spawns the successor.
// A hand-over that cannot be recorded hands back.
// Before that hand-back it retracks the stop under untracked, the class the stop holds when not handed over.
// A failed spawn leaves the run parked with its report for the parent;
// a watching batten re-steps it only over a tree with no uncommitted paths outside the run's records.
func (d *goDriver) handOverTo(stop Stop, onDisk buildvcs.Identity, untracked stopclass.Class) error {
	seam := d.deps.HandOver
	build := onDisk.Label()
	d.ensureTracked(stop)
	record := SettleRecord{StopKey: stop.Key(), Settler: shedrun.SettlerGoRule, Action: shedrun.SettleHandOver, Outcome: "handed over to a fresh driver", At: d.deps.Now(), Build: build}
	if err := AppendSettleRecord(d.deps.SettlePath, d.stamped(record)); err != nil {
		d.trackStop(stop, untracked)
		return d.handBackAs(stop, driveHandBack{Rules: []string{"recording the hand-over: " + err.Error()}}, "the hand-over could not be recorded")
	}
	if err := d.handBack(stop, driveHandBack{Rules: []string{"handing the run over to a fresh driver of the on-disk build " + build}}); err != nil {
		return err
	}
	d.exit = ExitHandOver
	if err := seam.ReleaseLock(); err != nil {
		return fmt.Errorf("sheddriver: drive: release the driver lock for the hand-over: %w", err)
	}
	if err := seam.SpawnSuccessor(seam.Executable); err != nil {
		logger.Warn("sheddriver: drive: spawning the successor driver failed; the run stays parked", "run", d.deps.RunID, "build", build, "error", err)
		return nil
	}
	logger.Info("sheddriver: drive: handed the run over to a fresh driver", "run", d.deps.RunID, "build", build)
	return nil
}

// DriveLock names the driver lock a recipe's drive verb holds, and what it says when another driver holds it.
type DriveLock struct {
	// Path is the driver lock file.
	Path string
	// Stale are the files removed once the lock is held, an absent one ignored.
	Stale []string
	// Refusal is the refusal printed when another driver holds the lock.
	Refusal string
	// RetryClause ends the way forward of every transient failure, naming what the operator re-runs.
	RetryClause string
}

// DriveVerb runs a driver under its driver lock and returns the exit code.
// It waits lock.ProbeGrace for the lock and refuses when another driver still holds it,
// so a second driver never stacks and a momentary probe never refuses one.
// With the lock held it removes each stale file, ignoring an absent one, and calls run.
// run receives release, which lets a hand-over free the lock early.
// The lock is released exactly once, whether run released it early or not.
// run returns the fields of the success envelope; a recipe whose verb prints its own envelope reuses the lock handling.
func DriveVerb(out io.Writer, driveLock DriveLock, run func(release func() error) (map[string]any, error)) int {
	transient := "; way forward: transient, " + driveLock.RetryClause
	if err := os.MkdirAll(filepath.Dir(driveLock.Path), 0o755); err != nil {
		return output.Err(out, "sheddriver: drive: create the driver lock directory: "+err.Error()+transient)
	}
	held, acquired, err := lock.AcquireWriteLockWithin(driveLock.Path, lock.ProbeGrace)
	if err != nil {
		return output.Err(out, "sheddriver: drive: take the driver lock: "+err.Error()+transient)
	}
	if !acquired {
		return output.Err(out, driveLock.Refusal)
	}
	released := false
	release := func() error {
		if released {
			return nil
		}
		released = true
		return held.Release()
	}

	for _, path := range driveLock.Stale {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			_ = release()
			return output.Err(out, "sheddriver: drive: remove the stale file "+path+": "+err.Error()+transient)
		}
	}

	fields, runErr := run(release)
	releaseErr := release()
	switch {
	case runErr != nil:
		return output.Err(out, runErr.Error())
	case releaseErr != nil:
		return output.Err(out, "sheddriver: drive: release the driver lock: "+releaseErr.Error())
	}
	return output.Ok(out, fields)
}

// takePendingAttempt returns the arbiter attempt the next step consumes, and clears it.
func (d *goDriver) takePendingAttempt() string {
	attempt := d.pendingAttempt
	d.pendingAttempt = ""
	return attempt
}

// tackle asks a cold tackler to judge stop and acts on its verdict, holding any pause first.
// The stop report so far is written for the tackler to read, and a fresh attempt leaves a spawn record.
// A verdict is acted on only when the run is where the tackler found it:
// a moved run discards the verdict and acts on the fresh state as a new stop,
// and a worktree the tackler changed hands back as tampered.
// It returns the stop to go on with, marked Restep when the run is to be stepped;
// or exit true when the driver is finished.
func (d *goDriver) tackle(ctx context.Context, stop Stop) (next Stop, exit bool, err error) {
	if err := d.holdPause(ctx); err != nil {
		return Stop{}, true, err
	}
	reportPath, err := d.startReport(stop)
	if err != nil {
		return Stop{}, true, d.handBackAs(stop, driveHandBack{Rules: []string{err.Error()}}, "the stop report could not be written")
	}
	before, _, _, err := d.deps.OpenAttempts(stop.Key())
	if err != nil {
		return Stop{}, true, d.handBackAs(stop, driveHandBack{Rules: []string{"listing the stop's attempts: " + err.Error()}}, "the stop's attempts could not be listed")
	}

	envelope, err := d.deps.Tackler(stop, reportPath)
	switch {
	case errors.Is(err, ErrTacklerResumeReturned):
		return d.arbitrate(ctx, stop, "")
	case err != nil:
		if settled, handOverErr := d.handOverOnNewerBoardCopy(ctx, stop, "tackler", err); settled {
			return Stop{}, true, handOverErr
		}
		return Stop{}, true, d.handBackAs(stop, driveHandBack{Rules: []string{"the tackler could not judge the stop: " + err.Error()}}, "the tackler was unavailable or refused the stop")
	}
	if envelope.AttemptDir != before {
		d.settle(stop, shedrun.SettlerTackler, shedrun.SettleSpawn, "tackler spawned", fmt.Sprintf("attempt-%d", envelope.Attempt))
	}
	note := driveAttemptNote{Role: TacklerRole, Number: envelope.Attempt, Verdict: envelope.Verdict, Cause: envelope.Cause, VerdictPath: envelope.VerdictPath}
	d.attempts = append(d.attempts, note)

	if moved, movedExit, err := d.recheckAfterVerdict(stop, reportPath, "tackler"); err != nil || movedExit || moved.Key() != stop.Key() || moved.Restep {
		if err != nil {
			return Stop{}, true, d.handBackAs(stop, driveHandBack{Rules: []string{"the driver could not act: " + err.Error()}}, "the run could not be rechecked")
		}
		return moved, movedExit, nil
	}

	if d.deps.Tamper != nil {
		tampered, err := d.worktreeChangedBy(envelope.AttemptDir)
		if err != nil {
			return Stop{}, true, d.handBackAs(stop, driveHandBack{Rules: []string{"comparing the worktree with the tackler's snapshot: " + err.Error()}}, "the tackler's worktree check could not run")
		}
		if tampered {
			d.attempts[len(d.attempts)-1].Cause = "tampered"
			h := driveHandBack{
				Rules:    []string{"the worktree differs from the snapshot taken when the tackler spawned: its verdict is not acted on"},
				Question: "The tackler left the worktree changed, so its verdict was not acted on; decide this stop yourself and report the choice in the stop report.",
			}
			return Stop{}, true, d.handBackAs(stop, h, "the tackler changed the worktree")
		}
	}

	switch envelope.Verdict {
	case TacklerVerdictResume:
		if err := d.deps.ConsumeTackler(envelope.AttemptDir); err != nil {
			logger.Warn("sheddriver: drive: the tackler's resume was refused", "run", d.deps.RunID, "error", err)
			moved, movedExit, recheckErr := d.recheck(stop)
			switch {
			case recheckErr != nil:
				return Stop{}, true, d.handBackAs(stop, driveHandBack{Rules: []string{"the driver could not act: " + recheckErr.Error()}}, "the run could not be rechecked")
			case movedExit:
				return Stop{}, true, nil
			case moved.Restep || moved.Key() != stop.Key():
				return moved, false, nil
			}
			return Stop{}, true, d.handBackAs(stop, driveHandBack{Rules: []string{"the tackler's resume was refused: " + err.Error()}}, "the tackler's resume was refused")
		}
		d.settle(stop, shedrun.SettlerTackler, shedrun.SettleRestep, "tackler resume", envelope.Goto)
		stop.Restep = true
		return stop, false, nil
	case TacklerVerdictEscalate:
		if d.deps.Arbiter == nil {
			h := driveHandBack{
				Question: fmt.Sprintf("The tackler escalated this stop and no stronger agent is wired; read its case brief at %s, decide the stop yourself and report the choice in the stop report.", envelope.CaseBriefPath),
				Rules:    []string{"the tackler escalated the stop and no arbiter is wired: hand back"},
			}
			return Stop{}, true, d.handBackAs(stop, h, "the tackler escalated and no arbiter is wired")
		}
		return d.arbitrate(ctx, stop, envelope.CaseBriefPath)
	}
	h := driveHandBack{Question: envelope.Question, Rules: []string{"the tackler handed the stop back: " + envelope.Reason}}
	return Stop{}, true, d.handBackAs(stop, h, "the tackler handed the stop back")
}

// withoutHandBackClause returns text without its clause that sends the reader to the run's parent.
// The clause runs to the next semicolon, and whatever follows is kept.
func withoutHandBackClause(text string) string {
	before, after, found := strings.Cut(text, "; "+HandBackWayForward)
	if !found {
		return text
	}
	if next := strings.Index(after, ";"); next >= 0 {
		return before + after[next:]
	}
	return before
}

// arbitrate asks the arbiter to judge stop and acts on its verdict, holding any pause first.
// A resume leaves the attempt the next step consumes;
// at an awaiting stop it also leaves the outcome notice that step sends once it has consumed the attempt.
// A refusal or a hand-on hands back, and at an awaiting stop relays its parent notice.
// A refusal, a failed spawn among them, also asks the parent to decide the stop.
// The question names why the arbiter did not judge it, so the parent learns of the failure at once.
// It leaves out the error's way forward that sends its reader to that parent, and keeps the rest of the error.
// With no arbiter wired it hands back at once, relaying the same notice.
// The moved-run and spawn-record rules are the tackler's.
func (d *goDriver) arbitrate(ctx context.Context, stop Stop, caseBriefPath string) (next Stop, exit bool, err error) {
	relay := ""
	if stop.Key().State == string(shedengine.StateAwaiting) {
		relay = stop.ParentNotice
	}
	if d.deps.Arbiter == nil {
		return Stop{}, true, d.handBackAs(stop, driveHandBack{Relay: relay, Rules: []string{"no arbiter is wired: hand back"}}, "no arbiter is wired")
	}
	if err := d.holdPause(ctx); err != nil {
		return Stop{}, true, err
	}
	reportPath, err := d.startReport(stop)
	if err != nil {
		return Stop{}, true, d.handBackAs(stop, driveHandBack{Relay: relay, Rules: []string{err.Error()}}, "the stop report could not be written")
	}
	_, before, _, err := d.deps.OpenAttempts(stop.Key())
	if err != nil {
		return Stop{}, true, d.handBackAs(stop, driveHandBack{Relay: relay, Rules: []string{"listing the stop's attempts: " + err.Error()}}, "the stop's attempts could not be listed")
	}

	outcome, err := d.deps.Arbiter.Judge(stop.EnvelopePath, reportPath, caseBriefPath)
	if err != nil {
		if settled, handOverErr := d.handOverOnNewerBoardCopy(ctx, stop, "arbiter", err); settled {
			return Stop{}, true, handOverErr
		}
		h := driveHandBack{
			Relay:    relay,
			Question: fmt.Sprintf("The arbiter did not judge this stop (%s); decide it yourself and report the choice in the stop report.", withoutHandBackClause(err.Error())),
			Rules:    []string{"the arbiter refused the stop: " + err.Error()},
		}
		return Stop{}, true, d.handBackAs(stop, h, "the arbiter refused the stop")
	}
	if outcome.AttemptDir != before {
		d.settle(stop, shedrun.SettlerArbiter, shedrun.SettleSpawn, "arbiter spawned", fmt.Sprintf("attempt-%d", outcome.Attempt))
	}
	d.attempts = append(d.attempts, driveAttemptNote{Role: outcome.Role, Number: outcome.Attempt, Verdict: outcome.Verdict, Cause: outcome.Cause, VerdictPath: outcome.VerdictPath, Commits: outcome.Commits})

	if moved, movedExit, err := d.recheckAfterVerdict(stop, reportPath, "arbiter"); err != nil || movedExit || moved.Key() != stop.Key() || moved.Restep {
		if err != nil {
			return Stop{}, true, d.handBackAs(stop, driveHandBack{Relay: relay, Rules: []string{"the driver could not act: " + err.Error()}}, "the run could not be rechecked")
		}
		return moved, movedExit, nil
	}

	if outcome.Resume {
		if outcome.Note != nil {
			if err := d.deps.Arbiter.FileNote(*outcome.Note); err != nil {
				h := driveHandBack{Relay: relay, Rules: outcome.Note.FilingFailure(err)}
				return Stop{}, true, d.handBackAs(stop, h, "the arbiter's board note could not be filed")
			}
		}
		d.appendSettle(SettleRecord{
			StopKey: stop.Key(), Settler: shedrun.SettlerArbiter, Action: shedrun.SettleRestep, Outcome: "arbiter resume",
			At: d.deps.Now(), Target: outcome.Goto, Commits: outcome.Commits,
		})
		if stop.Key().State == string(shedengine.StateAwaiting) {
			d.pendingNotice = &arbiterSettledNotice{stop: stop, verdictPath: outcome.VerdictPath}
		}
		d.pendingAttempt = strconv.Itoa(outcome.Attempt)
		stop.Restep = true
		return stop, false, nil
	}
	h := driveHandBack{Question: outcome.Question, Relay: relay, Rules: []string{"the arbiter handed the stop on: " + outcome.Reason}}
	return Stop{}, true, d.handBackAs(stop, h, "the arbiter handed the stop on")
}

// noticeArbiterSettled tells the run's parent that the arbiter settled the review escalation and resumed the run,
// so the parent hears the outcome and is asked nothing.
// It is called once a step has consumed the arbiter's resume, and does nothing when no outcome is pending;
// a refused resume hands back and sends no outcome line.
// With no orch strand recorded the line is logged and posted nowhere;
// a failed send is logged, and neither stops the driver.
func (d *goDriver) noticeArbiterSettled() {
	pending := d.pendingNotice
	if pending == nil {
		return
	}
	d.pendingNotice = nil
	line := fmt.Sprintf("Run %s: the arbiter settled the review escalation at %s and resumed the run; verdict %s. Nothing to answer.", d.deps.RunID, pending.stop.CurrentProducer, pending.verdictPath)
	recorded, err := d.deps.HandBack.OrchRecorded()
	if err != nil || !recorded {
		logger.Info("sheddriver: drive: no orch strand recorded; outcome notice posted nowhere", "run", d.deps.RunID, "notice", line, "error", err)
		return
	}
	if _, err := d.deps.HandBack.Notify(pending.stop, line); err != nil {
		logger.Warn("sheddriver: drive: outcome notice send failed", "run", d.deps.RunID, "error", err)
	}
}

// recheckAfterVerdict re-reads the run after an agent's verdict.
// When the run moved while the agent worked, it notes the discarded verdict in the stop report at reportPath.
// It returns the stop itself for an unmoved run.
func (d *goDriver) recheckAfterVerdict(stop Stop, reportPath, agent string) (next Stop, exit bool, err error) {
	next, exit, err = d.recheck(stop)
	if err != nil || exit {
		return Stop{}, exit, err
	}
	if next.Restep || next.Key() != stop.Key() {
		line := fmt.Sprintf("\n- The run moved while the %s worked, from stop key %+v to %+v; its verdict was discarded and the new state is acted on.\n", agent, stop.Key(), next.Key())
		if err := appendToFile(reportPath, line); err != nil {
			logger.Warn("sheddriver: drive: noting the moved run in the stop report failed", "run", d.deps.RunID, "error", err)
		}
	}
	return next, false, nil
}

// worktreeChangedBy reports whether the worktree differs from the snapshot recorded at spawn for attemptDir.
// The Tamper seam is set when it is called.
func (d *goDriver) worktreeChangedBy(attemptDir string) (bool, error) {
	spawned, err := d.deps.Tamper.AttemptSnapshot(attemptDir)
	if err != nil {
		return false, err
	}
	current, err := d.deps.Tamper.Snapshot()
	if err != nil {
		return false, err
	}
	return !spawned.Equal(current), nil
}

// startReport writes the stop report so far at a fresh path, for an agent to read, and returns the path.
func (d *goDriver) startReport(stop Stop) (string, error) {
	path := d.deps.NewReportPath()
	report := d.reportFor(stop, driveHandBack{Rules: slices.Clone(d.rules), Attempts: slices.Clone(d.attempts)}, path)
	report.At = d.deps.Now()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", fmt.Errorf("create the stop report directory: %w", err)
	}
	if err := os.WriteFile(path, []byte(report.render()), 0o644); err != nil {
		return "", fmt.Errorf("write the stop report %s: %w", path, err)
	}
	return path, nil
}

// appendToFile appends text to the file at path.
func appendToFile(path, text string) error {
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := file.WriteString(text); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

// checkBlockedStart runs the start check once, before the first step, for a run whose status shows a blocked stop.
// A refusal hands the run back at that stop with the refusal as the hand-back's rule,
// and a check error hands back as a failure; handedBack is true for both, and nothing is stepped.
// An admit, a nil check and a status that is absent or not blocked leave the driver to step as usual.
func (d *goDriver) checkBlockedStart(status shedengine.Status, statusFound bool) (handedBack bool, err error) {
	if d.deps.StartCheck == nil || !statusFound || status.State != shedengine.StateBlocked {
		return false, nil
	}
	refusal, checkErr := d.deps.StartCheck(status.CurrentProducer)
	if checkErr != nil {
		return true, d.handBackFailure(fmt.Errorf("the start check failed: %w", checkErr))
	}
	if refusal == "" {
		return false, nil
	}
	return true, d.handBackAs(stopFromStatus(status, d.deps.HandsBack), driveHandBack{Rules: []string{refusal}}, "the start check refused the blocked stop")
}

// resumeOpenAttempt finds, once before the first step, the stop a halted run left with an agent attempt still open,
// so a restarted driver reuses the attempt instead of spawning a second agent.
// It decides on status, the first status read of the driver.
// An attempt is open when the settle records hold no hand-back for its stop key later than its spawn:
// a stop the parent took and then resumed finds its attempt closed, and the driver steps.
// An arbiter attempt is ignored when no arbiter is wired.
// It returns the stop rebuilt from the envelope the attempt recorded;
// the rule table then sends it to the tackler or the arbiter, whose own call reuses the attempt.
func (d *goDriver) resumeOpenAttempt(ctx context.Context, status shedengine.Status, statusFound bool) (stop Stop, found bool, err error) {
	if !statusFound || status.State == shedengine.StateRunning || status.State == shedengine.StateDone {
		return Stop{}, false, nil
	}
	key := StopKeyOf(status)
	tacklerDir, arbiterDir, _, err := d.deps.OpenAttempts(key)
	if err != nil {
		return Stop{}, false, fmt.Errorf("listing the stop's attempts: %w", err)
	}
	if d.deps.Arbiter == nil {
		arbiterDir = ""
	}
	if tacklerDir == "" && arbiterDir == "" {
		return Stop{}, false, nil
	}
	records, err := ReadSettleRecords(d.deps.SettlePath)
	if err != nil {
		return Stop{}, false, err
	}
	if attemptClosed(records, key) {
		return Stop{}, false, nil
	}

	envelopePath := ""
	if tacklerDir != "" {
		if attempt, err := ReadTacklerAttempt(tacklerDir); err == nil {
			envelopePath = attempt.EnvelopePath
		}
	}
	if envelopePath == "" && arbiterDir != "" {
		if path, err := d.deps.Arbiter.AttemptEnvelope(arbiterDir); err == nil {
			envelopePath = path
		}
	}
	raw, err := os.ReadFile(envelopePath)
	if err != nil {
		logger.Warn("sheddriver: drive: the open attempt's stop envelope is unreadable; stepping instead", "run", d.deps.RunID, "path", envelopePath, "error", err)
		return Stop{}, false, nil
	}
	stop, err = parseDriveStop(raw)
	if err != nil || stop.Key() != key {
		logger.Warn("sheddriver: drive: the open attempt's stop envelope is not the run's stop; stepping instead", "run", d.deps.RunID, "path", envelopePath, "error", err)
		return Stop{}, false, nil
	}
	stop.EnvelopePath = envelopePath
	return stop, true, nil
}

// attemptClosed reports whether the settle records hold a hand-back for key later than the key's latest spawn.
// A key with no spawn record counts any hand-back as later.
func attemptClosed(records []SettleRecord, key StopKey) bool {
	var spawned time.Time
	for _, record := range records {
		if record.StopKey == key && record.Action == shedrun.SettleSpawn && record.At.After(spawned) {
			spawned = record.At
		}
	}
	for _, record := range records {
		if record.StopKey == key && record.Action == shedrun.SettleHandBack && record.At.After(spawned) {
			return true
		}
	}
	return false
}

// facts reads the disk facts decideDrive needs for stop; a group the recipe leaves unwired reads as its zero fact.
func (d *goDriver) facts(stop Stop) (driveFacts, error) {
	var facts driveFacts
	key := stop.Key()
	if key.State == string(shedengine.StateAwaiting) && d.deps.Arbiter != nil {
		pending, err := d.deps.Arbiter.EscalationPending(key.CurrentProducer)
		if err != nil {
			return driveFacts{}, fmt.Errorf("reading the pending escalation: %w", err)
		}
		facts.EscalationPending = pending
	}
	if key.State == string(shedengine.StateAwaiting) && d.deps.Arbiter != nil && d.deps.Arbiter.BudgetEscalation != nil {
		budget, err := d.deps.Arbiter.BudgetEscalation(key.CurrentProducer)
		if err != nil {
			logger.Warn("sheddriver: drive: the escalation's cause is unreadable; reading it as no budget escalation", "run", d.deps.RunID, "row", key.CurrentProducer, "error", err)
		}
		facts.BudgetEscalation = budget && err == nil
	}
	if key.State == string(shedengine.StateAwaiting) && d.deps.Arbiter != nil && d.deps.Arbiter.AwaitsOperator != nil && d.level() == stopclass.LevelFull {
		awaits, err := d.deps.Arbiter.AwaitsOperator(key.CurrentProducer)
		if err != nil {
			logger.Warn("sheddriver: drive: whether the escalation awaits the operator is unreadable; reading it as one the arbiter may judge", "run", d.deps.RunID, "row", key.CurrentProducer, "error", err)
		}
		facts.AwaitsOperator = awaits && err == nil
	}
	if key.State == string(shedengine.StateBlocked) && d.deps.Arbiter != nil && d.deps.Arbiter.JudgesFirst != nil {
		// A status-built stop carries the halt text in Error.
		reason := stop.Reason
		if stop.FromStatus {
			reason = stop.Error
		}
		facts.ArbiterFirst = d.deps.Arbiter.JudgesFirst(key.CurrentProducer, reason)
	}

	records, err := ReadSettleRecords(d.deps.SettlePath)
	if err != nil {
		return driveFacts{}, err
	}
	facts.RepairCount = repairCount(records, key)
	facts.NetworkCeiling = d.deps.NetworkWaitCeiling
	if facts.RepairCount > 0 && d.deps.CompletedWake != nil {
		stamp, found, err := d.deps.CompletedWake(key.CurrentProducer)
		if err != nil {
			logger.Warn("sheddriver: drive: the completed-wake stamp is unreadable; the re-step count stands", "run", d.deps.RunID, "row", key.CurrentProducer, "error", err)
		} else if last, restepped := lastRestepAt(records, key); found && restepped && stamp.Sub(last) >= wakeRestartGap {
			facts.RepairCount = 0
		}
	}
	facts.BoardSync = d.deps.BoardSync != nil
	// A blocked stop's cause is on its halt entry, and a bounded class counts the halts the history holds.
	if key.State == string(shedengine.StateBlocked) || lymClassOf(stop, "") != "" {
		status, found, err := d.deps.ReadStatus()
		if err != nil {
			return driveFacts{}, fmt.Errorf("reading the status for the stop's halt entry: %w", err)
		}
		var history []shedengine.HistoryEntry
		if found {
			history = status.History
		}
		facts.StuckCause = haltCause(stop, history)
		if class := lymClassOf(stop, facts.StuckCause); class != "" {
			facts.LymSettles = d.withinLymBound(stop, class, history, records)
		}
	}
	_, _, applied, err := d.deps.OpenAttempts(key)
	if err != nil {
		return driveFacts{}, fmt.Errorf("listing the stop's attempts: %w", err)
	}
	facts.ResumeReturned = applied
	facts.Watched = d.watched()

	if binaryEligible(stop) && d.deps.HandOver != nil {
		onDisk, err := d.deps.HandOver.OnDiskBuild()
		if err != nil {
			logger.Warn("sheddriver: drive: the on-disk build is unreadable; reading it as unchanged", "run", d.deps.RunID, "error", err)
		} else {
			facts.BuildChanged = d.deps.HandOver.BuildChanged(onDisk)
			facts.HandedOver = handedOver(records, key, onDisk.Label())
		}
	}

	return facts, nil
}

// watched reports whether a live batten watches the run; an unwired Watched is never watched.
func (d *goDriver) watched() bool {
	return d.deps.Watched != nil && d.deps.Watched()
}

// recheck re-reads the status before the driver acts on stop.
// Nothing the run's other actors did since the step goes unseen.
// A running status or a run lock another process holds ends the driver with a running-exit record.
// A status at another stop key is a moved run.
// It returns the stop to act on, marked Restep when an orch goto moved the run;
// otherwise the stop is decided afresh from the status.
// A moved run is never parked and gets no friction note.
// An unmoved run returns stop itself.
func (d *goDriver) recheck(stop Stop) (next Stop, exit bool, err error) {
	status, found, err := d.deps.ReadStatus()
	if err != nil {
		return Stop{}, false, fmt.Errorf("re-reading the status: %w", err)
	}
	if !found {
		return Stop{}, false, fmt.Errorf("re-reading the status: the run has no status file")
	}
	held, err := d.deps.RunLockHeld()
	if err != nil {
		return Stop{}, false, fmt.Errorf("probing the run lock: %w", err)
	}
	if held || (status.State == shedengine.StateRunning && stop.Key().State != string(shedengine.StateRunning)) {
		d.settle(stop, shedrun.SettlerGoRule, shedrun.SettleRunningExit, "another process is running the run", "")
		logger.Info("sheddriver: drive: the run is running elsewhere; exiting", "run", d.deps.RunID, "lock_held", held, "state", status.State)
		d.exit = ExitRunningElsewhere
		return stop, true, nil
	}
	if StopKeyOf(status) == stop.Key() {
		return stop, false, nil
	}

	if n := len(status.History); n > 0 && status.History[n-1].Outcome == shedengine.OutcomeGoto {
		d.settle(stop, shedrun.SettlerGoRule, shedrun.SettleMoved, "an orch goto moved the run: re-step", status.CurrentProducer)
		moved := stopFromStatus(status, d.deps.HandsBack)
		moved.Restep = true
		return moved, false, nil
	}

	moved := stopFromStatus(status, d.deps.HandsBack)
	raw, err := json.Marshal(map[string]any{
		"state":  moved.State,
		"reason": "",
		"loop":   map[string]any{"current_producer": status.CurrentProducer, "history_length": len(status.History)},
	})
	if err != nil {
		return Stop{}, false, fmt.Errorf("encoding the moved run's envelope: %w", err)
	}
	path, err := d.deps.SaveEnvelope(raw)
	if err != nil {
		return Stop{}, false, fmt.Errorf("saving the moved run's envelope: %w", err)
	}
	moved.Raw = raw
	moved.EnvelopePath = path
	d.settle(stop, shedrun.SettlerGoRule, shedrun.SettleMoved, "the run moved to another stop: decide it afresh", status.CurrentProducer)
	return moved, false, nil
}

// holdPause returns once no pause covers the run's slug, waiting in PauseHold while one does.
// An unreadable pause record holds nothing, with one Warn.
func (d *goDriver) holdPause(ctx context.Context) error {
	for {
		coverage, err := d.deps.Pause(d.deps.Now())
		if err != nil {
			logger.Warn("sheddriver: drive: the pause record is unreadable; not holding", "run", d.deps.RunID, "error", err)
			return nil
		}
		if !coverage.Covered {
			return nil
		}
		if err := d.deps.PauseHold(ctx); err != nil {
			return err
		}
	}
}

// settle appends one settle record for the action taken at stop.
func (d *goDriver) settle(stop Stop, settler, action, outcome, target string) {
	d.appendSettle(SettleRecord{StopKey: stop.Key(), Settler: settler, Action: action, Outcome: outcome, At: d.deps.Now(), Target: target})
}

// appendSettle appends record to the run's settle records, carrying the identity of the open stop it names.
// A failed append is logged and never stops the driver.
func (d *goDriver) appendSettle(record SettleRecord) {
	if err := AppendSettleRecord(d.deps.SettlePath, d.stamped(record)); err != nil {
		logger.Warn("sheddriver: drive: appending a settle record failed", "run", d.deps.RunID, "action", record.Action, "error", err)
	}
}

// finishDone commits the run's records when CommitRecords is wired.
// A run that finished with friction: failed is handed to the parent without being parked.
// The friction hand-back writes its report after the first commit,
// so the records are committed again once it is written.
func (d *goDriver) finishDone(stop Stop) error {
	d.exit = ExitDone
	if err := d.commitRecords(); err != nil {
		return err
	}
	if stop.Friction != "failed" {
		return nil
	}
	err := d.handBack(stop, driveHandBack{DoneFrictionFailed: true})
	d.exit = ExitDone
	if err != nil {
		return err
	}
	return d.commitRecords()
}

// commitRecords commits the run's records through CommitRecords, and does nothing when that seam is not wired.
func (d *goDriver) commitRecords() error {
	if d.deps.CommitRecords == nil {
		return nil
	}
	if err := d.deps.CommitRecords(); err != nil {
		return fmt.Errorf("sheddriver: drive: commit the run's records: %w", err)
	}
	return nil
}

// handBackStop hands the run back at stop on the decision's rule.
// It first writes the friction note that a paused stop without a reason asks for.
// cause, when set, is a failure that kept the driver from acting and goes into the rules the report quotes.
func (d *goDriver) handBackStop(stop Stop, decision driveDecision, cause error) error {
	if decision.FrictionNote && d.deps.WriteFrictionNote != nil {
		if err := d.deps.WriteFrictionNote(stop); err != nil {
			logger.Warn("sheddriver: drive: writing the friction note failed", "run", d.deps.RunID, "error", err)
		}
	}
	var h driveHandBack
	if cause != nil {
		logger.Warn("sheddriver: drive: the driver could not act at the stop; handing back", "run", d.deps.RunID, "error", cause)
		h.Rules = []string{"the driver could not act: " + cause.Error()}
	}
	if decision.Action == driveActionRelayHandBack {
		h.Relay = stop.ParentNotice
	}
	return d.handBackAs(stop, h, decision.Rule)
}

// noteWait writes the wait record for a wait at the network stop, keeping the first wait's start time.
// A failed write is logged and the driver waits all the same.
func (d *goDriver) noteWait(stop Stop) {
	if d.deps.WaitRecordPath == "" {
		return
	}
	if d.waitSince.IsZero() {
		d.waitSince = d.deps.Now()
	}
	record := DriveWait{Producer: stop.CurrentProducer, Class: stop.Transient, Since: d.waitSince}
	if err := state.WriteJSON(d.deps.WaitRecordPath, driveWaitLock(d.deps.WaitRecordPath), record); err != nil {
		logger.Warn("sheddriver: drive: writing the wait record failed", "run", d.deps.RunID, "error", err)
	}
}

// endWait removes the wait record this driver wrote, and does nothing when it keeps none.
func (d *goDriver) endWait() {
	if d.waitSince.IsZero() {
		return
	}
	d.waitSince = time.Time{}
	d.removeWaitRecord()
}

// removeWaitRecord removes whatever record stands at the wait record's path, an absent one ignored.
func (d *goDriver) removeWaitRecord() {
	if d.deps.WaitRecordPath == "" {
		return
	}
	if err := os.Remove(d.deps.WaitRecordPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		logger.Warn("sheddriver: drive: removing the wait record failed", "run", d.deps.RunID, "error", err)
	}
}

// wait waits delay before a re-step through the Wait seam, or on the real clock when it is unwired.
// A context that ends first returns its error.
func (d *goDriver) wait(ctx context.Context, delay time.Duration) error {
	logger.Info("sheddriver: drive: waiting for the remote before a re-step", "run", d.deps.RunID, "delay", delay)
	if d.deps.Wait != nil {
		return d.deps.Wait(ctx, delay)
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// handBackAs records the hand-back in the settle records, with outcome as its reason.
// Then the stop report is written, the run parked and the parent notified.
func (d *goDriver) handBackAs(stop Stop, h driveHandBack, outcome string) error {
	d.ensureTracked(stop)
	d.settle(stop, shedrun.SettlerParent, shedrun.SettleHandBack, outcome, "")
	return d.handBack(stop, h)
}

// handBackFailure hands the run back at the stop its status shows, or at an empty stop when the status cannot be read.
// It serves a failure that left no stop to decide.
func (d *goDriver) handBackFailure(cause error) error {
	var stop Stop
	if status, found, err := d.deps.ReadStatus(); err == nil && found {
		stop = stopFromStatus(status, d.deps.HandsBack)
	}
	rule := "a failure the driver cannot act on: hand back"
	d.rules = append(d.rules, rule)
	return d.handBackStop(stop, driveDecision{Action: driveActionHandBack, Rule: rule}, cause)
}

// handBack builds the stop report for stop and h.
// It records the stop's halt facts, then writes the report, parks the run and sends the parent's notices.
// The notices carry the facts.
// The report quotes the rules applied and the agents' attempts at the stop so far, then h's own.
func (d *goDriver) handBack(stop Stop, h driveHandBack) error {
	d.exit = ExitHandBack
	if facts := d.recordHalt(stop); facts.Class != "" {
		h.Stamp = haltStamp(facts)
		stop.HaltStamp, stop.HaltKey = h.Stamp, facts.Halt
	}
	reportPath := d.deps.NewReportPath()
	park := d.deps.HandBack
	park.ReportPath = reportPath

	if stop.Error != "" {
		logger.Warn("sheddriver: drive: handing the run back", "run", d.deps.RunID, "state", stop.Key().State, "producer", stop.CurrentProducer, "error", stop.Error, "detail", stop.Detail, "report", reportPath)
	} else {
		logger.Info("sheddriver: drive: handing the run back", "run", d.deps.RunID, "state", stop.Key().State, "producer", stop.CurrentProducer, "report", reportPath)
	}

	h.RunID = d.deps.RunID
	h.ReportPath = reportPath
	h.Stop = stop
	h.Judged = d.judged && stop.Key() == d.judgedKey
	h.Rules = append(slices.Clone(d.rules), h.Rules...)
	h.Attempts = append(slices.Clone(d.attempts), h.Attempts...)
	return handBackRun(park, h, d.reportFor(stop, h, reportPath), d.watched())
}

// reportFor builds the stop report of a hand-back at stop that is to be written at reportPath.
// Its reason is the stop's reason, else its error, else `paused with no recorded reason` for a paused stop, else the state.
func (d *goDriver) reportFor(stop Stop, h driveHandBack, reportPath string) driveReport {
	reason := stop.Reason
	if reason == "" {
		reason = stop.Error
	}
	if reason == "" && stop.Key().State == string(shedengine.StatePaused) {
		reason = "paused with no recorded reason"
	}
	if reason == "" {
		reason = stop.Key().State
	}
	return driveReport{
		RunID:         d.deps.RunID,
		HistoryLength: stop.HistoryLength,
		Progress:      fmt.Sprintf("%s at %s", stop.Key().State, stop.CurrentProducer),
		Reason:        reason,
		Rules:         h.Rules,
		Attempts:      h.Attempts,
		Question:      h.Question,
		FrictionDir:   d.deps.FrictionDir,
		RepairDir:     filepath.Dir(reportPath),
	}
}

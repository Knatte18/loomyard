// fixerrun.go implements the merge fixer loop that Finalize runs for one landing row.
// It starts one cold session per row entry and holds it to a turn budget kept in the attempt record;
// it judges each turn by what the session's report and the landing gate say after it.

package landingshed

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// LandingStopPrefix opens the reason of every halt a landing row hands back to the orch,
// so the hand-back check finds it.
const LandingStopPrefix = "landing stop: "

// EscalateStopPrefix opens the reason of a merge fixer's escalate halt when the arbiter judges the escalate first.
// Such a halt is no hand-back.
const EscalateStopPrefix = "landing escalate: "

// fixerGateName labels the fixer session's one gate entry.
const fixerGateName = "landing"

// fixerSeats is the seat runner the fixer session runs on; the seat engine satisfies it.
type fixerSeats interface {
	// Run starts table's seats fresh and returns once the chair has ended.
	Run(table seatengine.Table) (seatengine.Result, error)
}

var _ fixerSeats = (*seatengine.Engine)(nil)

// fixerEnd names how one fixer run ended.
type fixerEnd string

const (
	// fixerEndFixed is a turn whose report says fixed and over which the landing gate passes.
	fixerEndFixed fixerEnd = "fixed"
	// fixerEndEscalate is a report that escalates a conflict between the parent's change and a decision of the record.
	fixerEndEscalate fixerEnd = "escalate"
	// fixerEndSpent is a landing gate that still fails after the last turn the entry had left.
	fixerEndSpent fixerEnd = "spent"
	// fixerEndTimeout is a turn that outran landing.fixer_timeout_min,
	// or a session that outran the bound of every turn the entry had left.
	fixerEndTimeout fixerEnd = "timeout"
	// fixerEndNoReport is a turn that left no report, or one that does not parse.
	fixerEndNoReport fixerEnd = "no-report"
	// fixerEndDirty is a turn that left the working tree dirty with no turn left to clean it.
	fixerEndDirty fixerEnd = "dirty"
	// fixerEndPushed is a session during which the task branch's remote ref was deleted or moved.
	// A move counts only when the new tip holds commits that the task head after the session lacks.
	fixerEndPushed fixerEnd = "pushed"
	// fixerEndGateHalt is a landing gate after a turn whose result no turn mends.
	// That is a result that judged no code, such as a runner crash or a gate config refusal.
	// It is also a result whose failures are all over a time budget.
	fixerEndGateHalt fixerEnd = "gate-halt"
)

// fixerOutcome is how a fixer run ended and what the halt that follows names.
type fixerOutcome struct {
	end fixerEnd
	// reportPath is the report the session writes.
	reportPath string
	// session names the session by its engine session id, and by its run directory while that survives.
	session string
	// spent is the failed landing gate the last turn left; set for a spent end.
	spent spentGate
	// conflict is the report's conflict text; set for an escalate end.
	conflict string
	// remoteRef is the task branch's remote-tracking ref that moved; set for a pushed end.
	remoteRef string
	// remoteTip is remoteRef's tip after the session, "" for a deleted ref; set for a pushed end.
	remoteTip string
	// taskHead is the task head after the session; set for a pushed end whose ref still has a tip.
	taskHead string
	// dirty lists the uncommitted or untracked paths the last turn left; set for a dirty end.
	dirty []string
	// gateHalt is the landing gate's halt reason; set for a gate-halt end.
	gateHalt string
	// gateHaltKind is the landing-halt kind of the gate's result; set for a gate-halt end.
	gateHaltKind HaltKind
}

// spentGate is the failed landing gate a halt over spent fixer attempts names.
type spentGate struct {
	// log is the failed verify's own log, or the gate's reason as one line when the verify left none.
	log string
	// ranNoTest is set when that log shows the gate call ran no tier, with no failed build and no failure report.
	ranNoTest bool
	// repairedEarlier is set when the attempts went to an earlier failure that has since passed,
	// and no fixer turn ran on the failure the gate shows now.
	repairedEarlier bool
}

// spentGateOf returns the spent halt's view of result, the verify the row judged last, failed for reason.
// The view is taken from result alone.
// It never reads a landing failure record on disk, which an earlier failed verify may have left.
func spentGateOf(result verifytree.Result, reason string) spentGate {
	if result.Log == "" {
		return spentGate{log: singleLine(reason)}
	}
	gate := spentGate{log: result.Log}
	if content, err := os.ReadFile(result.Log); err == nil && !result.TimedOut {
		_, _, failed := gateslot.FailedTier(string(content))
		_, tierRan := gateslot.TierDiscovered(string(content))
		reported := slices.Contains(strings.Split(string(content), "\n"), gateslot.FailureReportHeader)
		gate.ranNoTest = !failed && !tierRan && !reported
	}
	return gate
}

// causeAndWayForward returns the clause of a spent halt of row that names the failed gate and its log,
// and the way forward that fits the failure.
// A gate call that ran no test, such as one that could not load its config, needs no fix on the task branch.
// Attempts spent on an earlier failure that has since passed are named as such.
func (s spentGate) causeAndWayForward(row string) (cause, wayForward string) {
	spent, fails := "the fixer spent every attempt of "+row, "still fails"
	if s.repairedEarlier {
		spent += " on an earlier failure, which has since passed,"
		fails = "fails again"
	}
	if s.ranNoTest {
		return fmt.Sprintf("%s and the landing gate's last call failed before it ran any test; log: %s", spent, s.log),
			"read the log for why the gate call ran no test, such as a gate config it could not load, mend that cause, then `lym loom resume`, which runs the gate again"
	}
	return fmt.Sprintf("%s and the landing gate %s; log: %s", spent, fails, s.log),
		"fix the failure on the task branch, then `lym loom resume`"
}

// fixerRun runs the merge fixer for one row.
type fixerRun struct {
	deps  Deps
	row   string
	gate  verifyGate
	seats fixerSeats
}

// newFixerRun returns the fixer loop of row over deps' seams, judging each turn through gate.
func newFixerRun(deps Deps, row string, gate verifyGate) fixerRun {
	return fixerRun{deps: deps, row: row, gate: gate, seats: deps.FixerSeats}
}

// run spends the turns rec has left on one fixer session in mode.
// It returns how the run ended and the attempt record as it stands then.
// cap is the row's turn cap, and mergedTip is the tip the merge left on the task branch.
// It is never called with no turn left, since a row takes its exhausted-entry path first.
// A turn is charged into the record when it starts, so a turn that never returns to the gate is still spent.
// A session that charged a turn records the HEAD it ended at as the record's FixerHead, however it ended.
// The first turn's charge is taken back when the session fails to start with an error marked transient.
// An escalate report takes its own turn back.
// A deletion of the task branch's remote ref during the session ends the run pushed.
// A move of that ref does too, except to a commit the task head holds after the session.
// Such a commit is in the task worktree: on a fixed end the landing gate passed over it,
// and any other end halts the row on its own reason.
// That holds for a commit older than the session and for one the session made and the branch's pusher sent.
func (f fixerRun) run(ctx context.Context, mode FixerMode, rec FixerAttempts, cap int, mergedTip string) (fixerOutcome, FixerAttempts, error) {
	reportPath := filepath.Join(f.deps.ScratchDir, f.row+"-fixer-report.md")
	attemptsPath := FixerAttemptsPath(f.deps.RecordsDir, f.row)
	turnsLeft := cap - rec.Spent
	turnLimit := time.Duration(f.deps.Config.FixerTimeoutMin) * time.Minute

	table, err := FixerTable(FixerInputs{
		StencilsDir:        f.deps.StencilsDir,
		Mode:               mode,
		DecisionRecordPath: f.deps.DecisionRecordPath,
		MergeRecordPath:    f.deps.MergeRecordPath,
		PlanDir:            f.deps.PlanDir,
		FailureRecordPath:  f.failureRecordPath(),
		FixReviewPath:      rec.FixReview,
		MergedTip:          mergedTip,
		ReportPath:         reportPath,
		TaskBranch:         f.deps.TaskBranch,
		ParentBranch:       f.deps.ParentBranch,
		Slug:               f.deps.Slug,
		LanguageSkills:     f.deps.LanguageSkills,
	}, f.deps.Config, f.deps.Registry)
	if err != nil {
		return fixerOutcome{}, rec, fmt.Errorf("landingshed: %s: %w", f.row, err)
	}
	if err := archiveStaleReport(reportPath, f.gate.now(), f.row, "fixer"); err != nil {
		return fixerOutcome{}, rec, err
	}
	remoteBefore, err := f.deps.TaskRemoteTip()
	if err != nil {
		return fixerOutcome{}, rec, fmt.Errorf("landingshed: %s: read the task branch's remote tip: %w", f.row, err)
	}

	original := rec
	session := &fixerSession{run: f, ctx: ctx, rec: rec, cap: cap, attemptsPath: attemptsPath, turnLimit: turnLimit, outcome: fixerOutcome{reportPath: reportPath}}
	if err := session.chargeTurn(); err != nil {
		return fixerOutcome{}, rec, err
	}
	table.Timeout = turnLimit * time.Duration(turnsLeft)
	table.Gate = shuttleengine.GateSpec{{Name: fixerGateName, Gate: session.check, Attempts: turnsLeft}}
	table.RowName = f.row

	result, runErr := f.seats.Run(table)
	if session.err != nil {
		return fixerOutcome{}, session.rec, session.err
	}
	if cause := startFailure(result, runErr); cause != nil {
		if err := WriteFixerAttempts(attemptsPath, original); err != nil {
			return fixerOutcome{}, session.rec, err
		}
		return fixerOutcome{}, original, markStartFailure(cause, fmt.Errorf("landingshed: %s: the fixer session did not start: %w", f.row, cause))
	}
	// A turn that timed out or died never reached the gate, which records the head after the other turns.
	if session.rec.Spent > original.Spent {
		head, err := f.deps.TaskHead()
		if err != nil {
			return fixerOutcome{}, session.rec, fmt.Errorf("landingshed: %s: read the task head after the fixer session: %w", f.row, err)
		}
		session.rec.FixerHead = head
		if err := WriteFixerAttempts(attemptsPath, session.rec); err != nil {
			return fixerOutcome{}, session.rec, err
		}
	}
	if runErr != nil {
		return fixerOutcome{}, session.rec, fmt.Errorf("landingshed: %s: run the fixer session: %w", f.row, runErr)
	}

	outcome := session.outcome
	outcome.session = sessionRef(result.Chair)
	ended := landingcore.FixerTurnFacts{
		Stage:    landingcore.SessionEnded,
		Halted:   session.end != "",
		Passed:   session.decided != nil && session.decided.Passed,
		TimedOut: result.Chair.Outcome == shuttleengine.OutcomeTimeout,
	}
	switch landingcore.FixerTurn(ended).Step {
	case landingcore.SessionHalted:
		outcome.end = session.end
	case landingcore.SessionFixed:
		outcome.end = fixerEndFixed
	case landingcore.SessionTimedOut:
		outcome.end = fixerEndTimeout
	default:
		outcome.end = fixerEndNoReport
	}

	remoteAfter, err := f.deps.TaskRemoteTip()
	if err != nil {
		return fixerOutcome{}, session.rec, fmt.Errorf("landingshed: %s: read the task branch's remote tip: %w", f.row, err)
	}
	remoteRef := "origin/" + f.deps.TaskBranch
	var taskHead string
	remote := landingcore.FixerTurnFacts{Stage: landingcore.SessionRemoteRead, Moved: remoteAfter != remoteBefore, Deleted: remoteAfter == ""}
	step := landingcore.FixerTurn(remote).Step
	if step == landingcore.SessionReadHeld {
		if taskHead, err = f.deps.TaskHead(); err != nil {
			return fixerOutcome{}, session.rec, fmt.Errorf("landingshed: %s: read the task head: %w", f.row, err)
		}
		held, err := f.deps.IsAncestor(remoteAfter, taskHead)
		if err != nil {
			return fixerOutcome{}, session.rec, fmt.Errorf("landingshed: %s: test whether the task head holds %s at %s: %w", f.row, remoteRef, remoteAfter, err)
		}
		step = landingcore.FixerTurn(landingcore.FixerTurnFacts{Stage: landingcore.SessionHeldRead, HeadHolds: held}).Step
	}
	switch step {
	case landingcore.SessionRemoteHeld:
		logger.Info("landingshed: the task branch's remote ref moved during the fixer session to a commit the task head holds", "row", f.row, "ref", remoteRef, "tip", remoteAfter, "taskHead", taskHead)
	case landingcore.SessionPushed:
		outcome.end = fixerEndPushed
		outcome.remoteRef, outcome.remoteTip, outcome.taskHead = remoteRef, remoteAfter, taskHead
	}
	logger.Info("landingshed: fixer run ended", "row", f.row, "mode", string(mode), "end", string(outcome.end), "spent", session.rec.Spent, "cap", cap)
	return outcome, session.rec, nil
}

// failureRecordPath returns the landing failure record's path when a failed gate left one.
// It returns "" before any gate has failed.
func (f fixerRun) failureRecordPath() string {
	if _, err := os.Stat(f.gate.paths.LandingFailure); err != nil {
		return ""
	}
	return f.gate.paths.LandingFailure
}

// archiveStaleReport renames a report an earlier session of row left at reportPath, stamped with now.
// The rename keeps a new session from starting beside a finished report.
// The what argument names the session in the error.
func archiveStaleReport(reportPath string, now time.Time, row, what string) error {
	stamp := now.UTC().Format("20060102T150405Z")
	archived := strings.TrimSuffix(reportPath, ".md") + "-" + stamp + ".md"
	if err := os.Rename(reportPath, archived); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("landingshed: %s: archive the stale %s report: %w", row, what, err)
	}
	return nil
}

// keepLandingReport copies the report at reportPath into the kept directory.
// The copy is the next one of row's entry and kind.
// It returns the report's file info as copied.
// last is the file info an earlier call returned, nil for none.
// A report whose modification time and size equal last's is not copied again.
// An absent report, an empty KeptDir and a failed copy keep nothing and return last.
// A report is a record and never changes the run's verdict; a failed copy is logged.
func keepLandingReport(deps Deps, row string, entry int, kind, reportPath string, last fs.FileInfo) fs.FileInfo {
	if deps.KeptDir == "" {
		return last
	}
	info, err := os.Stat(reportPath)
	if err != nil {
		return last
	}
	if last != nil && info.ModTime().Equal(last.ModTime()) && info.Size() == last.Size() {
		return last
	}
	content, err := os.ReadFile(reportPath)
	if err != nil {
		logger.Warn("landingshed: a report to keep could not be read", "row", row, "kind", kind, "path", reportPath, "cause", err)
		return last
	}
	if _, err := shedrun.KeepLandingReport(deps.KeptDir, row, entry, kind, content); err != nil {
		logger.Warn("landingshed: a report could not be kept", "row", row, "kind", kind, "path", reportPath, "cause", err)
		return last
	}
	return info
}

// sessionRef names a finished session for a halt reason by its engine and session id.
// Those outlive the run directory, which the session runner removes after a done outcome;
// the run directory is named too while it still exists, as after a timeout.
func sessionRef(chair shuttleengine.Result) string {
	var parts []string
	if chair.SessionID != "" {
		parts = append(parts, strings.TrimSpace(chair.Engine+" session "+chair.SessionID))
	}
	if chair.RunDir != "" {
		if _, err := os.Stat(chair.RunDir); err == nil {
			parts = append(parts, "run dir "+chair.RunDir)
		}
	}
	if len(parts) == 0 {
		return "none recorded"
	}
	return strings.Join(parts, ", ")
}

// startFailure returns why a seat run's chair session did not start, or nil when it started.
// A session that ended on its provider's setup screen returns an error that matches shuttleengine.ErrSetupScreen.
func startFailure(result seatengine.Result, runErr error) error {
	switch {
	case runErr != nil && errors.Is(runErr, shuttleengine.ErrNotStarted):
		return runErr
	case runErr == nil && result.Chair.NotStarted && result.Chair.SetupScreen:
		return fmt.Errorf("%w: %s", shuttleengine.ErrSetupScreen, result.Chair.StartError)
	case runErr == nil && result.Chair.NotStarted:
		return errors.New(result.Chair.StartError)
	}
	return nil
}

// markStartFailure marks err, the error of a session that did not start for cause, as a transient agent start.
// A session that ended on its provider's setup screen stays unmarked, since only the operator clears that screen.
func markStartFailure(cause, err error) error {
	if errors.Is(cause, shuttleengine.ErrSetupScreen) {
		return err
	}
	return shedengine.MarkTransient(shedengine.TransientAgentStart, err)
}

// fixerSession is the state one fixer run shares with the gate closure the seat run calls after each turn.
type fixerSession struct {
	run          fixerRun
	ctx          context.Context
	rec          FixerAttempts
	cap          int
	attemptsPath string
	turnLimit    time.Duration
	turnStart    time.Time
	outcome      fixerOutcome
	// lastReport is the report's file info at its last copy, nil before any copy.
	lastReport fs.FileInfo

	// end is the halting end the closure decided, "" while the run is fixed or undecided.
	end fixerEnd
	// decided holds the closure's last terminal answer.
	// A second evaluation of a finished run answers the same without charging again.
	// A passed answer is what makes the run fixed; nil means no turn has ended the run yet.
	decided *shuttleengine.GateResult
	// err is an infrastructure error the closure met, which the run returns after the seat run ends.
	err error
}

// chargeTurn counts the turn that starts now into the record and writes it.
func (s *fixerSession) chargeTurn() error {
	s.rec.Spent++
	s.turnStart = s.run.gate.now()
	return WriteFixerAttempts(s.attemptsPath, s.rec)
}

// halt records end as the run's end and answers the terminal gate result that finalizes the seat run at once.
func (s *fixerSession) halt(end fixerEnd, findings string) (shuttleengine.GateResult, error) {
	s.end = end
	result := shuttleengine.GateResult{Findings: findings, Terminal: true}
	s.decided = &result
	return result, nil
}

// check is the gate run after every fixer turn.
// It first records the HEAD the turn ended at as the attempt record's FixerHead.
// It judges the turn's duration, then the tree, then the report, and when the report says fixed, the landing gate.
// A dirty tree with a turn left charges that turn and re-prompts naming the paths,
// so the fixer commits or deletes what it left; with none left, the run ends dirty.
// A failing gate with a turn left charges that turn and re-prompts; with none left, the run ends spent.
// A gate whose result judged no code, or whose only failures are over a time budget, ends the run as a gate halt.
// It does so whatever turns are left, since no turn mends such a gate.
func (s *fixerSession) check() (shuttleengine.GateResult, error) {
	result, err := s.judge()
	if err != nil {
		s.err = err
		return shuttleengine.GateResult{}, err
	}
	return result, nil
}

func (s *fixerSession) judge() (shuttleengine.GateResult, error) {
	if s.decided != nil {
		return *s.decided, nil
	}
	head, err := s.run.deps.TaskHead()
	if err != nil {
		return shuttleengine.GateResult{}, fmt.Errorf("landingshed: %s: read the task head after the fixer's turn: %w", s.run.row, err)
	}
	s.rec.FixerHead = head
	if err := WriteFixerAttempts(s.attemptsPath, s.rec); err != nil {
		return shuttleengine.GateResult{}, err
	}
	s.lastReport = keepLandingReport(s.run.deps, s.run.row, s.rec.Entry, shedrun.LandingReportFixer, s.outcome.reportPath, s.lastReport)
	gate := s.run.gate
	turn := landingcore.FixerTurnFacts{
		Stage:      landingcore.TurnEnded,
		Cap:        s.cap,
		OverTime:   gate.now().Sub(s.turnStart) > s.turnLimit,
		TimeoutKey: keyName(fixerTimeoutMinKey),
	}
	if answer := landingcore.FixerTurn(turn); answer.Step == landingcore.TurnHaltTimeout {
		return s.halt(fixerEndTimeout, answer.Findings)
	}
	const point = "after the fixer's turn"
	dirty, err := gate.dirtyPaths(s.run.row, point)
	if err != nil {
		return shuttleengine.GateResult{}, err
	}
	turn.Stage, turn.Dirty, turn.Spent = landingcore.TurnTreeRead, len(dirty) > 0, s.rec.Spent
	switch landingcore.FixerTurn(turn).Step {
	case landingcore.TurnHaltDirty:
		s.outcome.dirty = dirty
		return s.halt(fixerEndDirty, dirtyReason(point, dirty))
	case landingcore.TurnRepromptDirty:
		if err := s.chargeTurn(); err != nil {
			return shuttleengine.GateResult{}, err
		}
		return shuttleengine.GateResult{Findings: verifytree.UncommittedFindings(dirty)}, nil
	}
	report, parseErr := ParseFixerReport(s.outcome.reportPath)
	turn.Stage, turn.NoReport = landingcore.TurnReportRead, parseErr != nil
	turn.Escalate = parseErr == nil && report.Verdict == FixerEscalate
	switch landingcore.FixerTurn(turn).Step {
	case landingcore.TurnHaltNoReport:
		return s.halt(fixerEndNoReport, parseErr.Error())
	case landingcore.TurnHaltEscalate:
		s.rec.Spent--
		if err := WriteFixerAttempts(s.attemptsPath, s.rec); err != nil {
			return shuttleengine.GateResult{}, err
		}
		s.outcome.conflict = report.Conflict
		return s.halt(fixerEndEscalate, report.Conflict)
	}

	reason, halting, result, err := gate.checkResult(s.ctx, s.run.row, s.run.deps.ParentBranch)
	if err != nil {
		return shuttleengine.GateResult{}, err
	}
	turn.Stage, turn.GateHalts, turn.GatePassed = landingcore.TurnGateRan, halting, reason == ""
	turn.Spent = s.rec.Spent
	switch landingcore.FixerTurn(turn).Step {
	case landingcore.TurnHaltGate:
		s.outcome.gateHalt, s.outcome.gateHaltKind = reason, gateHaltKind(result)
		return s.halt(fixerEndGateHalt, reason)
	case landingcore.TurnPass:
		passed := shuttleengine.GateResult{Passed: true}
		s.decided = &passed
		return passed, nil
	case landingcore.TurnHaltSpent:
		s.outcome.spent = spentGateOf(result, reason)
		return s.halt(fixerEndSpent, reason)
	}
	if err := s.chargeTurn(); err != nil {
		return shuttleengine.GateResult{}, err
	}
	findings := reason
	if path := s.run.failureRecordPath(); path != "" {
		findings += "\nlanding failure record: " + path
	}
	return shuttleengine.GateResult{Findings: findings}, nil
}

// haltReason returns the reason the row halts with when its fixer run did not end fixed.
// It returns the empty string for a fixed end.
// Each reason is one line.
// Every reason except a tapestry, arras, darn or sampler escalate opens with LandingStopPrefix.
// Each of those reasons also ends with a way forward.
// With escalateJudgedFirst true, an escalate end opens with EscalateStopPrefix instead;
// it names `lym loom decision add` as its way forward,
// and a board note with a fix on the task branch once the task's scope is closed.
// With escalateJudgedFirst false, a pawl run's arbiter has no decision verb to settle it with;
// so the way forward is to settle the conflict on the task branch.
// A gate-halt end's reason is the landing gate's own;
// it already opens with LandingStopPrefix and names its way forward.
func (o fixerOutcome) haltReason(row string, escalateJudgedFirst bool) string {
	prefix := LandingStopPrefix
	var cause, wayForward string
	switch o.end {
	case fixerEndGateHalt:
		return o.gateHalt
	case fixerEndSpent:
		cause, wayForward = o.spent.causeAndWayForward(row)
	case fixerEndEscalate:
		cause = fmt.Sprintf("the fixer of %s found a fix that needs a decision the decision record does not make; report: %s; conflict: %s", row, o.reportPath, singleLine(o.conflict))
		if escalateJudgedFirst {
			prefix = EscalateStopPrefix
			wayForward = "record the deciding decision with `lym loom decision add` in the task worktree, then `lym loom resume`; once the task's scope is closed, record the call as a ruling with `lym loom decision rule --by parent` and file only work the run does not do as a board note in the task's project, settle the conflict on the task branch so the record's decisions hold, then `lym loom resume`"
		} else {
			wayForward = "settle the conflict on the task branch, then `lym loom resume`"
		}
	case fixerEndTimeout, fixerEndNoReport:
		cause = fmt.Sprintf("the fixer session of %s ended without a usable turn (%s); session: %s; report: %s", row, o.end, o.session, o.reportPath)
		wayForward = "fix or clean the task branch, then `lym loom resume`"
	case fixerEndDirty:
		cause = fmt.Sprintf("the fixer session of %s left uncommitted or untracked paths in the task worktree after its last turn: %s; session: %s; report: %s", row, listShown(o.dirty), o.session, o.reportPath)
		wayForward = "commit or remove them on the task branch, then `lym loom resume`"
	case fixerEndPushed:
		if o.remoteTip == "" {
			cause = fmt.Sprintf("the remote ref %s was deleted during the fixer session of %s; session: %s", o.remoteRef, row, o.session)
			wayForward = "check why the task branch is gone from origin, then `lym loom resume`"
			break
		}
		cause = fmt.Sprintf("the remote ref %s moved during the fixer session of %s to %s, which holds commits the task head %s lacks after the session; session: %s", o.remoteRef, row, o.remoteTip, o.taskHead, o.session)
		wayForward = fmt.Sprintf("check the commits %s..%s are the task's, then `lym loom resume`", o.taskHead, o.remoteTip)
	default:
		return ""
	}
	return prefix + cause + "; way forward: " + wayForward
}

// haltKind returns the landing-halt kind of the halt the row makes when its fixer run did not end fixed.
// It returns none for a fixed end, and for an escalate end with escalateJudgedFirst true, which is no landing halt.
func (o fixerOutcome) haltKind(escalateJudgedFirst bool) HaltKind {
	switch o.end {
	case fixerEndGateHalt:
		return o.gateHaltKind
	case fixerEndSpent:
		return HaltFixerSpent
	case fixerEndEscalate:
		if escalateJudgedFirst {
			return ""
		}
		return HaltEscalate
	case fixerEndTimeout, fixerEndNoReport:
		return HaltUnusableTurn
	case fixerEndDirty:
		return HaltDirtyTree
	case fixerEndPushed:
		return HaltRemoteMoved
	}
	return ""
}

// haltRow halts row's call on the fixer run's end, with its halt reason and its landing-halt kind.
func (o fixerOutcome) haltRow(ctx context.Context, row string, escalateJudgedFirst bool) *ending {
	return landingHalt(ctx, row, o.haltKind(escalateJudgedFirst), o.haltReason(row, escalateJudgedFirst))
}

// singleLine returns text with every run of whitespace, line breaks included, replaced by one space;
// it also drops leading and trailing whitespace.
func singleLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// darnwrite.go implements the Darn-Write row's producer, which wraps the gated darn writer session.

package loomshed

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentdirs"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

const (
	// wayForwardLead opens the way forward of a halt reason.
	wayForwardLead = "way forward: "
	// darnResumeStep is the command that spawns the writer again after its gate failed.
	darnResumeStep = "run \"lym loom resume\" in the task worktree, which re-spawns Darn-Write with a fresh verify budget"
	// darnResumeWayForward ends the Reason of a Darn-Write session whose gate failed and named no way forward.
	darnResumeWayForward = wayForwardLead + darnResumeStep
	// darnResumeAfter ends the Reason of a Darn-Write session whose gate named a way forward of its own.
	darnResumeAfter = "to resume the run after that, " + darnResumeStep
	// darnParentWayForward ends the Reason of a Darn-Write session whose failed gate the run's parent settles.
	// It stands only where the gate named no way forward.
	darnParentWayForward = wayForwardLead + "the parent first settles the findings, an intended change with \"lym drift amend <slug> --entries <file>\"; then " + darnResumeStep
)

// darnRecordGotoWayForward is the way forward of a Darn-Write call that finds the decision record or the support log missing.
// The goto keeps every entry the record holds.
const darnRecordGotoWayForward = "way forward: run \"lym loom goto --to Record-Write\", then \"lym loom resume\""

// darnRecordRestoreWayForward is the way forward when the decision record is missing from the working copy.
// The committed copy still holds it.
// Writing the record again from the board entry would drop the committed `Added after Discussion` entries.
const darnRecordRestoreWayForward = "way forward: restore the decision record from the committed copy under _lym with \"git -C _lym checkout HEAD -- discussion/decision-record.md\", then run \"lym loom resume\""

// darnStopWayForward follows the stop report in the Reason of a Darn-Write session whose writer stopped and wrote the stop marker.
const darnStopWayForward = "way forward: record the answer with \"lym loom decision add\", then run \"lym loom resume\"; once the task's scope is closed, record the call instead as a ruling with \"lym loom decision rule\", saying the scope is closed and filing only work the run does not do as a board note in the task's project, then run \"lym loom resume\""

// darnStopReportMissing stands in for the stop report when the writer wrote the stop marker and no report.
const darnStopReportMissing = "the writer stopped and wrote no stop report"

// darnConditionStopReportMissing formats the Reason of a Darn-Write session stopped on the task body's condition.
// The writer wrote an empty report, and the format takes the stop marker path as its argument.
const darnConditionStopReportMissing = "the writer stopped on the task body's condition and wrote no report; the stop marker %s marks the stop"

// decisionRecordRestoreWayForward is the way forward of a Darn-Write session that left the decision record invalid.
// Restoring keeps every `Added after Discussion` entry the record held.
const decisionRecordRestoreWayForward = "way forward: restore each failing file under _lym to its latest version \"lym loom validate-discussion\" accepts (the committed copy when the damage is uncommitted, restored with \"git -C _lym checkout HEAD -- discussion/<file>\"), commit it with \"lym fabric commit\", which the orch runs when a session lym refuses it from reports status: FAILED, then run \"lym loom resume\""

// decisionsWinLine tells the darn writer that a decision recorded after the Discussion wins over a gate finding
// it forbids fixing.
const decisionsWinLine = "Where a decision under `Added after Discussion` in the decision record forbids fixing a finding, follow the decision and leave that finding unfixed."

// DarnGateReprompt returns the re-prompt line renderer of a Darn-Write gate entry.
// The line names the findings file and the decision record.
// It asks for no fix of a finding the file itself says to leave.
// A decision recorded after the Discussion wins over a finding it forbids fixing.
// The rendered line carries no newline, as a gate re-prompt requires.
func DarnGateReprompt(decisionRecordPath string) func(findingsPath string) string {
	return func(findingsPath string) string {
		return fmt.Sprintf("Gate findings recorded at %s — read it and fix every finding, bar one it tells you to leave and one a decision under `Added after Discussion` in %s forbids fixing, which you leave unfixed; then end your turn.", findingsPath, decisionRecordPath)
	}
}

// priorWorkListLimit is how many commits or scratch entries the prior-work note lists before it counts the rest.
const priorWorkListLimit = 20

// DarnTold carries the token text the producer decides for one darn writer spawn, empty when it has nothing to tell.
type DarnTold struct {
	// PriorWork is the note on what is already on the task branch and in the scratch directory.
	PriorWork string
}

// branchWork is what the task branch and the scratch directory already hold, whether or not a spawn recorded an outcome.
type branchWork struct {
	// commits are the task branch's commits beyond its merge base, newest first, each a short SHA and its subject.
	commits []string
	// scratchDir is the absolute path of the scratch directory.
	scratchDir string
	// scratchEntries are the names of the direct children of scratchDir, a directory's name ending in a slash.
	scratchEntries []string
}

// DarnOutcome is the latest Darn-Write history entry as the producer reads it.
type DarnOutcome struct {
	// Outcome is the result the history entry recorded for the spawn.
	Outcome shedengine.Outcome
	// FindingsPath is the row's kept gate findings file, which holds the last failed gate's text.
	// It is empty when no file is kept, when the entry is not a Stuck, or when the file predates the Stuck's spawn.
	FindingsPath string
}

// DarnDeps carries the seams a Darn-Write producer uses for the record, the stop markers, the history and git.
// Every field but SwitchProfileTo is required.
type DarnDeps struct {
	// RecordPath is the absolute path of the decision record Record-Write wrote, the writer's scope.
	RecordPath string
	// SupportLogPath is the absolute path of the support log Record-Write wrote.
	SupportLogPath string
	// StopMarkerPath is the absolute path of the marker the writer creates to say it stopped instead of making the change.
	StopMarkerPath string
	// ConditionStopMarkerPath is the absolute path of the marker the writer creates beside the stop marker.
	// The writer creates it to say it stopped on a condition the task body names.
	ConditionStopMarkerPath string
	// ProfileSwitchMarkerPath is the absolute path of the file the writer writes its reason to when it hands the task back.
	ProfileSwitchMarkerPath string
	// SwitchProfileTo is the profile the run goes on under once its writer hands the task back.
	// Empty means the writer cannot hand it back,
	// and a marker left at ProfileSwitchMarkerPath is removed once a session returns.
	SwitchProfileTo string
	// SwitchProfile switches the run to SwitchProfileTo for the writer's reason, its branch back at the run's start commit.
	// A call after one that failed or was interrupted finishes that switch.
	SwitchProfile func(reason string) error
	// EarlierSwitch returns the switch the run has made; found is false when it has made none.
	EarlierSwitch func() (made ProfileSwitch, found bool, err error)
	// CommittedRecord reports whether the committed history holds the decision record.
	// The answer tells a record removed from the working copy apart from one never written.
	CommittedRecord func() (bool, error)
	// Commit commits the landing directory, so a session's work is kept even when the run halts.
	Commit func() error
	// LatestOutcome returns the latest Darn-Write history entry of the run that records a spawn;
	// found is false when the row has no such entry yet.
	LatestOutcome func() (DarnOutcome, bool, error)
	// BranchCommits lists the task branch's commits beyond its merge base, newest first, each a short SHA and its subject.
	// A spawn interrupted before it recorded an outcome leaves no history entry, but its commits stay on the branch.
	BranchCommits func() ([]string, error)
	// ForgetWriterCommit drops the recorded writer commit, so a writer started fresh records its own.
	ForgetWriterCommit func() error
	// RecordWriterCommit records the task branch's tip as the commit the writer's description was written over.
	// A commit already recorded stays, so a later commit by the writer or a fixer counts as made after the description.
	RecordWriterCommit func() error
	// ScratchDir is the absolute path of the task's scratch directory, which the writer shares with other agents.
	// It may be a link, and it need not exist.
	ScratchDir string
	// CheckRecord validates the decision record once the writer session returns, returning the findings that halt the run;
	// it commits nothing.
	CheckRecord func() ([]discussionparser.Finding, error)
}

// darnWrite decorates the gated darn writer session with the Go-owned steps around it.
type darnWrite struct {
	name    string
	session func(DarnTold) shedengine.ShedProducer
	deps    DarnDeps
	// settle waits for a writer session an earlier call left.
	// It returns that session's gate figures, or an empty pointer when there is none.
	settle func() (shedengine.OutputPointer, error)
}

var _ shedengine.ShedProducer = (*darnWrite)(nil)

// NewDarnWrite returns the Darn-Write producer identified as name.
// Each Call builds its session from session, handing it the token texts the producer decides.
// settle waits for a writer session an earlier call left.
// It returns that session's gate figures, or an empty pointer when there is none.
func NewDarnWrite(name string, session func(DarnTold) shedengine.ShedProducer, deps DarnDeps, settle func() (shedengine.OutputPointer, error)) shedengine.ShedProducer {
	return &darnWrite{name: name, session: session, deps: deps, settle: settle}
}

// Call implements shedengine.ShedProducer.
// A missing decision record, or a support log missing beside a present record, halts the run Stuck before any session.
// The reason carries the way forward that brings the file back.
// A writer that hands the task back has the run switch its profile and go on with a new writer.
// The verdict is then a rerouted Stuck whose reason holds the writer's own, and it wins over a stop marker.
// A hand-back an earlier call left unfinished is finished before any new session.
// The session that handed back is waited for first.
// The stop markers left by an earlier spawn are removed before each session.
// A hand-back marker that stands before a session is removed once that session returns.
// The commit runs on every non-empty output pointer, a gate-failed Stuck included,
// so a halted run leaves the work committed.
// A gate-failed Stuck keeps its pointer and gains the resume way forward.
// When its reason already names a way forward, it gains the resume step alone, so the reason holds one way forward.
// A Stuck the parent settles gains the way forward that names the drift amendment ahead of the resume.
// A stop marker the session wrote halts the run Stuck, Done or gate-failed alike.
// The reason is the session's output, since the writer stopped instead of making the change.
// When the condition stop marker is present beside it, the writer stopped on a condition the task body names.
// The reason is then the stop report alone, whose own way forward stands.
// When the report is empty, the reason is a fixed message that names the stop marker.
// A condition stop marker with no stop marker is no stop.
// A Done session that leaves the decision record invalid halts the run Stuck with no re-prompt.
// The writer does not write the record, so a re-prompt could only push it to edit it.
// The Stuck reason names the findings and the way forward that restores the record.
func (p *darnWrite) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, p.name); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	refusal, err := p.scopeRefusal()
	if err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	if refusal != "" {
		return shedengine.Stuck, shedengine.OutputPointer{Reason: refusal}, nil
	}
	if unfinished, err := p.profileSwitchAsked(); err != nil {
		return "", shedengine.OutputPointer{}, err
	} else if unfinished {
		settled, err := p.settle()
		if err != nil {
			return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: settle the writer's earlier session: %w", p.name, err)
		}
		return p.switchProfile(settled)
	}
	// A hand-back marker that stands here is one no session has returned since.
	handBackStood, err := fileExists(p.deps.ProfileSwitchMarkerPath)
	if err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: read the profile switch marker: %w", p.name, err)
	}
	if err := p.clearMarkers(); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	told, err := p.told(handBackStood)
	if err != nil {
		return "", shedengine.OutputPointer{}, err
	}

	outcome, pointer, err := runAndCommit(ctx, p.name, p.session(told), p.deps.Commit)
	if err != nil {
		return outcome, pointer, err
	}
	if handBackStood {
		if err := p.removeMarker(p.deps.ProfileSwitchMarkerPath); err != nil {
			return "", shedengine.OutputPointer{}, err
		}
	}
	if asked, err := p.profileSwitchAsked(); err != nil {
		return "", shedengine.OutputPointer{}, err
	} else if asked {
		return p.switchProfile(pointer)
	}
	if pointer.Path == "" {
		return outcome, pointer, nil
	}

	// A writer that an earlier build started leaves its markers where that build told it to.
	for _, marker := range []string{p.deps.StopMarkerPath, p.deps.ConditionStopMarkerPath} {
		if err := agentdirs.Adopt(marker); err != nil {
			return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: %w", p.name, err)
		}
	}
	stopped, err := fileExists(p.deps.StopMarkerPath)
	if err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: read the stop marker: %w", p.name, err)
	}
	if stopped {
		report, err := readStopReport(pointer.Path)
		if err != nil {
			return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: read the stop report: %w", p.name, err)
		}
		conditionStopped, err := fileExists(p.deps.ConditionStopMarkerPath)
		if err != nil {
			return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: read the condition stop marker: %w", p.name, err)
		}
		if conditionStopped {
			pointer.Reason = report
			if report == "" {
				pointer.Reason = fmt.Sprintf(darnConditionStopReportMissing, p.deps.StopMarkerPath)
			}
			return shedengine.Stuck, pointer, nil
		}
		pointer.Reason = strings.Join(nonEmpty(report, darnStopWayForward), "; ")
		return shedengine.Stuck, pointer, nil
	}

	if outcome == shedengine.Stuck {
		resume := darnResumeWayForward
		switch {
		case strings.Contains(pointer.Reason, wayForwardLead):
			resume = darnResumeAfter
		case pointer.StuckCause == shedengine.StuckGateParent:
			resume = darnParentWayForward
		}
		pointer.Reason = strings.Join(nonEmpty(pointer.Reason, resume), "; ")
		return outcome, pointer, nil
	}

	findings, err := p.deps.CheckRecord()
	if err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: check the decision record: %w", p.name, err)
	}
	if len(findings) > 0 {
		pointer.Reason = fmt.Sprintf("the writer left the decision record invalid: %s; %s", formatDiscussionFindings(findings), decisionRecordRestoreWayForward)
		return shedengine.Stuck, pointer, nil
	}
	return outcome, pointer, nil
}

// clearMarkers removes the stop markers an earlier spawn left.
// It also makes the folder each of the writer's markers is written in.
func (p *darnWrite) clearMarkers() error {
	for _, marker := range []string{p.deps.StopMarkerPath, p.deps.ConditionStopMarkerPath} {
		if err := p.removeMarker(marker); err != nil {
			return err
		}
	}
	for _, marker := range []string{p.deps.StopMarkerPath, p.deps.ConditionStopMarkerPath, p.deps.ProfileSwitchMarkerPath} {
		if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
			return fmt.Errorf("loomshed: %s: make the folder of the writer's marker %s: %w", p.name, marker, err)
		}
	}
	return nil
}

// removeMarker removes the writer's marker at path, if there is one.
func (p *darnWrite) removeMarker(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("loomshed: %s: remove the writer's marker %s: %w", p.name, path, err)
	}
	return nil
}

// told returns what the next session is told: a profile switch the run has made, and the work already there.
// handBackStood says a hand-back marker stood when the call began;
// after a switch that means no session has returned since, so an earlier outcome's work is off the branch.
func (p *darnWrite) told(handBackStood bool) (DarnTold, error) {
	latest, found, err := p.deps.LatestOutcome()
	if err != nil {
		return DarnTold{}, fmt.Errorf("loomshed: %s: read the latest outcome: %w", p.name, err)
	}
	work, err := p.readBranchWork()
	if err != nil {
		return DarnTold{}, err
	}
	made, switched, err := p.deps.EarlierSwitch()
	if err != nil {
		return DarnTold{}, fmt.Errorf("loomshed: %s: read the run's profile switch: %w", p.name, err)
	}
	var switchNote string
	if switched {
		switchNote = made.priorWork()
		found = found && !handBackStood
	}
	return DarnTold{PriorWork: strings.Join(nonEmpty(switchNote, renderPriorWork(latest, found, work)), "\n")}, nil
}

// scopeRefusal returns the Stuck reason for a run whose decision record or support log is missing.
// It returns empty when both are present.
// A record missing from the working copy but held by the committed history is restored from there:
// writing it again from the board entry would drop its `Added after Discussion` entries.
func (p *darnWrite) scopeRefusal() (string, error) {
	recordPresent, err := fileExists(p.deps.RecordPath)
	if err != nil {
		return "", fmt.Errorf("loomshed: %s: read the decision record: %w", p.name, err)
	}
	if !recordPresent {
		committed, err := p.deps.CommittedRecord()
		if err != nil {
			return "", fmt.Errorf("loomshed: %s: read the committed decision record: %w", p.name, err)
		}
		if committed {
			return fmt.Sprintf("the decision record %s is missing from the working copy; %s", p.deps.RecordPath, darnRecordRestoreWayForward), nil
		}
		return fmt.Sprintf("the decision record %s is missing; %s", p.deps.RecordPath, darnRecordGotoWayForward), nil
	}
	supportLogPresent, err := fileExists(p.deps.SupportLogPath)
	if err != nil {
		return "", fmt.Errorf("loomshed: %s: read the support log: %w", p.name, err)
	}
	if !supportLogPresent {
		return fmt.Sprintf("the support log %s is missing; %s", p.deps.SupportLogPath, darnRecordGotoWayForward), nil
	}
	return "", nil
}

// fileExists reports whether path exists.
func fileExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// readStopReport returns the trimmed text of the stop report at path, or darnStopReportMissing when the file is absent.
func readStopReport(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return darnStopReportMissing, nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

// readBranchWork reads the task branch's commits beyond its base and the entries of the scratch directory.
func (p *darnWrite) readBranchWork() (branchWork, error) {
	commits, err := p.deps.BranchCommits()
	if err != nil {
		return branchWork{}, fmt.Errorf("loomshed: %s: read the task branch's commits: %w", p.name, err)
	}
	entries, err := listScratchEntries(p.deps.ScratchDir)
	if err != nil {
		return branchWork{}, fmt.Errorf("loomshed: %s: list the scratch directory %s: %w", p.name, p.deps.ScratchDir, err)
	}
	return branchWork{commits: commits, scratchDir: p.deps.ScratchDir, scratchEntries: entries}, nil
}

// listScratchEntries returns the names of the direct children of dir in lexical order.
// A directory's name ends in a slash.// A dir that is a link is followed; an absent dir holds nothing.
func listScratchEntries(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			name += "/"
		}
		names = append(names, name)
	}
	return names, nil
}

// renderPriorWork returns the note on what is already on the task branch and in the scratch directory.
// After a recorded outcome, the note names that outcome and its kept gate findings file.
// When commits or scratch entries are listed, it adds that a later spawn may have been interrupted.
// With no recorded outcome, commits beyond the base mean an earlier spawn was interrupted,
// and the note says its work may be present.
// Scratch entries with neither are listed without that claim, since other agents of the task write there too.
// Every note lists the commits and scratch entries there are.
// It also tells the writer that a decision recorded after the Discussion wins over a finding it forbids fixing.
// A resumed spawn therefore never works against the parent's call.
// It is empty when the row has no earlier entry, the branch has no commit and the scratch directory holds nothing.
func renderPriorWork(latest DarnOutcome, found bool, work branchWork) string {
	if !found && len(work.commits) == 0 && len(work.scratchEntries) == 0 {
		return ""
	}
	var lines []string
	switch {
	case found:
		lines = append(lines,
			"An earlier spawn of this task already began the change, and its work is committed on the task branch.",
			"Read that work first and continue it instead of starting over.",
			fmt.Sprintf("That spawn ended %s.", latest.Outcome))
		if latest.FindingsPath != "" {
			lines = append(lines, fmt.Sprintf("Its last gate findings are kept at %s: read them and fix what they name.", latest.FindingsPath))
		}
		if len(work.commits) > 0 || len(work.scratchEntries) > 0 {
			lines = append(lines, "A later spawn may have been interrupted before it recorded an outcome, so what is listed below can go beyond the spawn that ended so.")
		}
	case len(work.commits) > 0:
		lines = append(lines,
			"An earlier spawn of this task was interrupted before it recorded an outcome, and its work may be present on the task branch and in the scratch directory.",
			"Read that work first and continue it instead of starting over.")
	default:
		lines = append(lines,
			"No earlier spawn of this task recorded an outcome, and the task branch holds no commits beyond its base.",
			"An interrupted spawn or another agent of this task may have left the scratch entries below.",
			"Read those that bear on the change before you redo or overwrite them.")
	}
	if len(work.commits) > 0 {
		lines = append(lines, "The task branch holds these commits beyond its base, newest first:")
		lines = append(lines, bulletList(work.commits)...)
	}
	if len(work.scratchEntries) > 0 {
		lines = append(lines, fmt.Sprintf("These entries survive under the scratch directory %s:", work.scratchDir))
		lines = append(lines, bulletList(work.scratchEntries)...)
	}
	lines = append(lines, decisionsWinLine)
	return strings.Join(lines, "\n")
}

// bulletList renders at most priorWorkListLimit of the items as markdown list lines.
// When items are left out, a closing line counts them.
func bulletList(items []string) []string {
	shown := items[:min(len(items), priorWorkListLimit)]
	lines := make([]string, 0, len(shown)+1)
	for _, item := range shown {
		lines = append(lines, "- "+item)
	}
	if left := len(items) - len(shown); left > 0 {
		lines = append(lines, fmt.Sprintf("- and %d more", left))
	}
	return lines
}

// nonEmpty returns the values that are not empty, in order.
func nonEmpty(values ...string) []string {
	var kept []string
	for _, v := range values {
		if v != "" {
			kept = append(kept, v)
		}
	}
	return kept
}

// triage.go holds every dobby's triage of the covered notes under its own beam:
// the memory of the notes it listed and held and of the ticks that read them.
// It also holds when a line goes and the `[dobby triage]` lines.

package dobbyengine

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/triageagent"
)

// triageGapFactor times the longest wait between two ticks is the gap bound:
// a tick that starts longer than that after the last recorded tick ended holds what was filed in between.
const triageGapFactor = 2

// triageGapBound returns the gap bound of a dobby whose probe interval is probe.
func triageGapBound(probe time.Duration) time.Duration {
	return triageGapFactor * max(idleCeiling, probe)
}

// TriageDeps are the seams of a dobby's triage.
// A nil Notes runs no triage.
type TriageDeps struct {
	// Notes reads every open board note but a recurring one, each with the triage reading of its board chain.
	Notes func() ([]NoteView, error)
	// Level reads the beam.autonomy the dobby's own worktree resolves to;
	// a failed read is an error, never a level.
	Level func() (AutonomyLevel, error)
	// Post carries one line for the orch of the dobby's own worktree alone;
	// level is the autonomy the line was drawn at.
	// While the autonomy module runs, the dobby hands it the line in place of this post.
	Post func(ctx context.Context, line string, level AutonomyLevel) error
	// Agent are the seams the dobby concludes the triage agent through.
	// A nil Agent.Shuttle concludes none, and the autonomy module then takes no triage line.
	Agent TriageAgentDeps
}

// NoteView is one open board note, as the triage reads it.
type NoteView struct {
	Slug   string
	Handle string
	Title  string
	// Created is when the note was added to the board.
	Created time.Time
	// ParentBeam is the slug of the self-driven beam whose dobby triages the note, empty for the prime.
	// A root-driven beam the note belongs to is passed for the beam that drives it.
	ParentBeam string
	// Labels are all of the note's labels, its type label and its module labels.
	Labels []string
	// ModuleLabels are the labels of Labels the board's vocabulary does not report as type labels.
	ModuleLabels []string
	// Touches are the repository-relative paths the note's change is expected to touch, none when it records none.
	Touches []string
	// ModuleWaits are the open tasks that overlap the note, run or stand released and do not wait on it.
	// Two entries overlap on their touches, or on their module labels where either records no touches.
	ModuleWaits []string
	// YieldingTasks are the released enhancements that overlap the note, a bug, and are to wait on its task.
	// None of them is among ModuleWaits.
	YieldingTasks []string
	// BundledFixesReading is the autonomy reading of the project bundled fixes go to, nil when the board names none.
	// A task bundled from the note may move there.
	BundledFixesReading *stopclass.Reading
	// Sketch reports whether the note is a Sketch, and Dossier whether it is a dossier.
	Sketch  bool
	Dossier bool
	// OutsiderText reports whether the note holds text an outsider wrote.
	OutsiderText bool
	// Parked reports whether the note stands under a park, its own or its project's.
	Parked bool
	// GoalApproved reports whether the note stands in a project whose goal the operator has approved.
	GoalApproved bool
	// WaitsForGoal reports whether the note is marked as one that can wait and stands under an approved goal.
	WaitsForGoal bool
	// UserStep reports whether the note is a step only the operator can take, and SetupStep whether an orch takes it.
	UserStep  bool
	SetupStep bool
	// SetupDue reports whether the note is a setup step of an approved goal that waits on no open entry.
	SetupDue bool
	// Level is the beam.autonomy the note's board chain resolves to.
	Level AutonomyLevel
	// Cells are the beam.autonomy_cells overrides the note's board chain resolves to.
	Cells AutonomyCells
	// Triage is the triage settings the note's board chain resolves to.
	Triage TriageSetting
	// ChainUnread reports that the note's chain did not read, so Level and Triage say nothing about it.
	ChainUnread bool
	// TriageSkip is the reason the triage with auto on leaves the note out, empty when the note is not skipped.
	TriageSkip string
	// Issues are the numbers of the GitHub issues the note records.
	Issues []int
	// FiledByRun reports that an agent of a driver run, one of the driver or evaluation run profile, filed the note.
	FiledByRun bool
	// FilerInFlight reports that the agent that filed the note is still in flight.
	// A driver run is while its task holds a run status and the run's records read it as neither ended, halted nor paused.
	// The intake agent is while its record stands.
	FilerInFlight bool
}

// waitsForItsFiler reports whether note waits for the agent that filed it before a line lists it.
// It does under every cadence but off while that agent is in flight,
// so the notes one agent files in a burst reach the triage together once it ends.
// It stops once the note has waited its beam.triage_batch_min since its creation, which bounds an agent that never ends.
// A note judged for an approved goal waits goalNoteWait at most.
func (note NoteView) waitsForItsFiler(now time.Time) bool {
	longest := time.Duration(note.Triage.BatchMin) * time.Minute
	if note.judgedForGoal() {
		longest = min(longest, goalNoteWait)
	}
	return note.Triage.Cadence != beamsetting.TriageCadenceOff && note.FilerInFlight && now.Sub(note.Created) < longest
}

// neverTriaged reports whether no triage line may list note, whatever its labels and level.
func (note NoteView) neverTriaged() bool {
	return note.ChainUnread || note.Sketch || note.Dossier || note.OutsiderText || note.Parked || note.WaitsForGoal ||
		note.UserStep || note.SetupStep
}

// moduleTakes reports whether the settlement table's note-to-task row gives the autonomy module note.
// The row is asked at the note's level under the note's cell overrides.
func (note NoteView) moduleTakes() bool {
	return moduleActs(stopclass.ActionNoteToTask, note.Cells.Reading(note.Level, true))
}

// covered reports whether the triage covers note.
// Its chain must read, it must be no Sketch or dossier, hold no outsider's text and stand under no park.
// It must not be one that waits for the goal above it, a step of the operator's or a setup step.
// It must hold a type label its triage_types names, and its cadence must not be off.
// These rules change where the settlement table's note-to-task row gives the autonomy module the note.
// A note with a TriageSkip is not covered.
// Nor is a feature note the operator keeps, or a research note the orch promotes itself.
// Nor is a note titled `Decision for <slug>:`.
// The type labels that cover it are its triage_types together with bug and enhancement.
// Under an approved goal every type label covers it, whatever its cadence.
func (note NoteView) covered() bool {
	if note.neverTriaged() || (note.Triage.Cadence == beamsetting.TriageCadenceOff && !note.judgedForGoal()) {
		return false
	}
	types := note.Triage.Types
	if note.moduleTakes() {
		if note.TriageSkip != "" || note.operatorKeepsFeature() || note.orchPromotesResearch() ||
			strings.HasPrefix(note.Title, decisionNoteTitlePrefix) {
			return false
		}
		if note.GoalApproved {
			return true
		}
		types = append(slices.Clone(types), boardengine.LabelBug, boardengine.LabelEnhancement)
	}
	return slices.ContainsFunc(note.Labels, func(label string) bool { return slices.Contains(types, label) })
}

// operatorKeepsFeature reports whether the operator keeps note, a feature note, out of lym's triage.
// It does when the settlement table's feature-note row reads operator for the note at its level.
// A feature needs design and the operator's input, which an approved goal has given.
func (note NoteView) operatorKeepsFeature() bool {
	return slices.Contains(note.Labels, boardengine.LabelFeature) &&
		stopclass.Decide(stopclass.ActionFeatureNote,
			stopclass.Reading{Level: note.Level, Read: true, GoalApproved: note.GoalApproved}) == stopclass.VerdictOperator
}

// orchPromotesResearch reports whether the orch promotes note, a research note, to a task itself.
// It does when the settlement table's research-note row, under the note's cell overrides, reads orch at the note's level.
// Under an approved goal the triage judges the note as any other.
func (note NoteView) orchPromotesResearch() bool {
	return !note.GoalApproved && slices.Contains(note.Labels, boardengine.LabelResearch) &&
		stopclass.Decide(stopclass.ActionResearchNote, note.Cells.Reading(note.Level, true)) == stopclass.VerdictOrch
}

// TriageState is a dobby's memory of the covered notes it listed for triage and of the ticks that read them.
type TriageState struct {
	// Since is when the dobby first ran triage; a record without it holds every covered note at the first triage.
	Since time.Time `json:"since,omitzero"`
	// Seen holds the covered notes a posted line listed as new.
	Seen []string `json:"seen,omitempty"`
	// Held holds the covered notes the dobby never lists, which wait for the operator or a sweep line.
	Held []string `json:"held,omitempty"`
	// DueListed holds the covered notes a posted line listed as due.
	DueListed []string `json:"due_listed,omitempty"`
	// LineOwed reports that a concluded agent or a listing that started none owes a line while a covered note is fresh.
	LineOwed bool `json:"line_owed,omitempty"`
	// SweptAt maps each note a sweep line listed to when its agent started, or when the verb refused the start;
	// a sweep line lists it again once beam.triage_wait_h has passed since.
	SweptAt map[string]time.Time `json:"swept_at,omitempty"`
	// LastTick is the last tick the dobby recorded, nil before the first.
	LastTick *TriageTick `json:"last_tick,omitempty"`
}

// TriageTick is one recorded tick of a dobby's triage.
type TriageTick struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	// Level is the dobby's own resolved beam.autonomy at the tick.
	Level AutonomyLevel `json:"level"`
	// Covered holds the notes covered at the tick.
	Covered []string `json:"covered,omitempty"`
	// Read holds each open, non-recurring note under the dobby's beam whose chain read at the tick, whatever its labels.
	// It leaves out a note that can wait for its goal.
	// A note whose chain did not read is recorded in Covered and Read as the previous recorded tick recorded it.
	Read []string `json:"read,omitempty"`
}

// triageReading is what one tick read for the triage.
type triageReading struct {
	// Start is the tick's start.
	Start time.Time
	// Notes are the board's open notes under the dobby's own beam.
	Notes []NoteView
	// GapBound is the gap after which the tick holds what was filed since the last recorded tick.
	GapBound time.Duration
}

// recordedTick returns the covered and read sets a tick records over notes.
// A note whose chain did not read is recorded in each set as last, the last recorded tick, recorded it.
// A note that can wait for its goal is recorded in neither set.
func recordedTick(notes []NoteView, last *TriageTick) (covered, read []string) {
	var previous TriageTick
	if last != nil {
		previous = *last
	}
	for _, note := range notes {
		if note.ChainUnread {
			if slices.Contains(previous.Covered, note.Slug) {
				covered = append(covered, note.Slug)
			}
			if slices.Contains(previous.Read, note.Slug) {
				read = append(read, note.Slug)
			}
			continue
		}
		if note.WaitsForGoal {
			continue
		}
		read = append(read, note.Slug)
		if note.covered() {
			covered = append(covered, note.Slug)
		}
	}
	return covered, read
}

// advanceTriage applies one tick's reading to memory, ahead of the tick's line.
// It drops the notes the board no longer holds under the beam from the seen, held, due and swept sets.
// It stamps the first triage.
// It puts in the held set each covered note outside the seen set that the dobby cannot vouch for:
//
//   - at the first triage, every one;
//   - at a gap past the bound after the last recorded tick ended, every one filed since that tick ended;
//   - every one the last recorded tick read and did not cover, such as a note filed while its cadence stood at off.
//
// A note judged for an approved goal is never held, and one held before the approval is held no longer.
// A note that can wait for its goal leaves every set, so it is fresh once marked as needed or once the approval ends.
// A note whose chain did not read changes no set.
// A note the last recorded tick did not read at all is fresh, unless the first triage or the gap rule holds it.
func advanceTriage(memory *TriageState, reading triageReading) {
	gone := func(slug string) bool {
		return !slices.ContainsFunc(reading.Notes, func(note NoteView) bool {
			return note.Slug == slug && (note.ChainUnread || !note.WaitsForGoal)
		})
	}
	memory.Seen = slices.DeleteFunc(memory.Seen, gone)
	memory.Held = slices.DeleteFunc(memory.Held, gone)
	memory.DueListed = slices.DeleteFunc(memory.DueListed, gone)
	maps.DeleteFunc(memory.SweptAt, func(slug string, _ time.Time) bool { return gone(slug) })

	first := memory.Since.IsZero()
	if first {
		memory.Since = reading.Start
		// A record of an older build keeps sets that name notes it listed;
		// the first triage holds every covered note.
		// A note whose chain did not read changes no set, so its slug stays.
		chainRead := func(slug string) bool {
			return slices.ContainsFunc(reading.Notes, func(note NoteView) bool { return note.Slug == slug && !note.ChainUnread })
		}
		memory.Seen = slices.DeleteFunc(memory.Seen, chainRead)
		memory.DueListed = slices.DeleteFunc(memory.DueListed, chainRead)
	}
	memory.Held = slices.DeleteFunc(memory.Held, func(slug string) bool {
		return slices.ContainsFunc(reading.Notes, func(note NoteView) bool {
			return note.Slug == slug && !note.ChainUnread && note.judgedForGoal()
		})
	})
	last := memory.LastTick
	for _, note := range reading.Notes {
		if !note.covered() || note.judgedForGoal() || slices.Contains(memory.Seen, note.Slug) || slices.Contains(memory.Held, note.Slug) {
			continue
		}
		filedInGap := last != nil && reading.Start.Sub(last.End) > reading.GapBound && note.Created.After(last.End)
		uncovered := last != nil && slices.Contains(last.Read, note.Slug) && !slices.Contains(last.Covered, note.Slug)
		if first || filedInGap || uncovered {
			memory.Held = append(memory.Held, note.Slug)
		}
	}
}

// triageLineGoes reports whether a tick sends lines over its fresh notes, the covered notes no posted line has listed.
// fresh holds no note that waits for its filer.
// It does when a fresh note's cadence is immediate.
// It does when a driver run's agent filed a fresh note:
// such a note is fresh only once that run has ended or its wait has run out, so the run's notes go at once.
// It does when every fresh batch note has waited its beam.triage_quiet_min since its creation.
// It does when a fresh batch note has waited its beam.triage_batch_min since its creation.
// It does when the fresh notes number at least the smallest nonzero beam.triage_batch_count among the batch ones.
// It does when owed is true and a fresh note stands.
// It does when a fresh note is judged for an approved goal, and idle is true or the note has waited goalNoteWait.
func triageLineGoes(fresh []NoteView, owed, idle bool, now time.Time) bool {
	if slices.ContainsFunc(fresh, func(note NoteView) bool {
		return note.judgedForGoal() && (idle || now.Sub(note.Created) >= goalNoteWait)
	}) {
		return true
	}
	if len(fresh) == 0 {
		return false
	}
	smallestCount := 0
	batch, quiet := false, true
	for _, note := range fresh {
		if note.FiledByRun {
			return true
		}
		switch note.Triage.Cadence {
		case beamsetting.TriageCadenceImmediate:
			return true
		case beamsetting.TriageCadenceBatch:
			waited := now.Sub(note.Created)
			if waited >= time.Duration(note.Triage.BatchMin)*time.Minute {
				return true
			}
			batch = true
			quiet = quiet && waited >= time.Duration(note.Triage.QuietMin)*time.Minute
			if count := note.Triage.BatchCount; count > 0 && (smallestCount == 0 || count < smallestCount) {
				smallestCount = count
			}
		}
	}
	return owed || (batch && quiet) || (smallestCount > 0 && len(fresh) >= smallestCount)
}

// triageStep runs one tick of the dobby's triage over the notes under its own beam.
// It advances the memory and posts the lines the tick owes.
// It then starts a triage agent on a sweep line where no triage agent is in flight.
// It returns the tick's reading, without an End, for the caller to record once the whole tick has ended.
// A failure to read the intake record is only logged, once per episode,
// and the tick goes on with no note marked as the intake agent's.
func (d *daemon) triageStep(ctx context.Context, now time.Time) (TriageTick, error) {
	level, err := d.deps.Triage.Level()
	if err != nil {
		return TriageTick{}, fmt.Errorf("read the dobby's %s: %w", keyName(AutonomyKey), err)
	}
	cfg, err := d.deps.LoadConfig()
	if err != nil {
		return TriageTick{}, fmt.Errorf("load beam.yaml: %w", err)
	}
	board, err := d.deps.Triage.Notes()
	if err != nil {
		return TriageTick{}, fmt.Errorf("read the board's notes: %w", err)
	}
	notes := slices.DeleteFunc(board, func(note NoteView) bool { return note.ParentBeam != d.geom.Slug })
	d.tellSetupSteps(ctx, notes)
	// Only the prime's dobby runs the intake, so only its notes wait for the intake agent.
	if d.geom.Slug == "" {
		stepFailed(&d.intakeMarkReads, d.geom.WorktreeName, "read the intake record to mark the intake agent's notes", d.markIntakeFiled(notes))
	}
	reading := triageReading{Start: now, Notes: notes, GapBound: triageGapBound(d.probe)}
	tick := TriageTick{Start: now, Level: level}
	err = UpdateState(d.geom.StatePath, func(s *State) error {
		tick.Covered, tick.Read = recordedTick(notes, s.Triage.LastTick)
		advanceTriage(&s.Triage, reading)
		return nil
	})
	if err != nil {
		return TriageTick{}, err
	}
	wait := time.Duration(cfg.TriageWaitH) * time.Hour
	d.postTriage(ctx, now, wait, notes)
	d.sweepStep(ctx, now, wait, notes)
	return tick, nil
}

// decisionNoteTitlePrefix opens the title of a note that records a decision for a task, `Decision for <slug>:`.
const decisionNoteTitlePrefix = "Decision for "

// sweepStep hands the autonomy module a sweep line over the notes triage did not take, while no triage record stands.
// It makes one only while the module runs, so no sweep line goes out with auto off.
// The line lists the candidates of the first level, in the order of the levels, that holds any, each marked due.
// A note the triage agent's start leaves out is recorded as swept now.
// So is every note of a line the module mailed the orch, such as one whose start was refused, so it goes once a wait.
// A line dropped while another agent lives records nothing.
// Neither does a line the module did not send, and its notes wait for a later tick.
// A line not sent is logged once per episode.
func (d *daemon) sweepStep(ctx context.Context, now time.Time, wait time.Duration, notes []NoteView) {
	if !d.triageAgentWired() {
		return
	}
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		stepFailed(&d.triageAgentFailures, d.geom.WorktreeName, "read the state record for a sweep line", err)
		return
	}
	stands, err := d.triageAgentStands()
	if err != nil {
		stepFailed(&d.triageAgentFailures, d.geom.WorktreeName, "read the triage record for a sweep line", err)
		return
	}
	if stands {
		return
	}
	candidates := sweepCandidates(notes, current.Triage.SweptAt, wait, now, d.sweepTakes)
	for _, level := range stopclass.Levels() {
		atLevel := slices.DeleteFunc(slices.Clone(candidates), func(note NoteView) bool { return note.Level != level })
		if len(atLevel) == 0 {
			continue
		}
		slugs := make([]string, len(atLevel))
		for i, note := range atLevel {
			slugs[i] = note.Slug
		}
		line := sweepLine(atLevel, now)
		outcome := d.deps.Module.Hand(ctx, moduleLine(autonomyengine.LineSweep, line, atLevel, nil, slugs))
		var swept []string
		switch outcome.Kind {
		case autonomyengine.OutcomeStarted, autonomyengine.OutcomeDroppedNoNote:
			swept = keptOf(outcome.LeftOut, slugs)
		case autonomyengine.OutcomeMailed:
			swept = slugs
		case autonomyengine.OutcomeNotSent:
			stepFailed(&d.triageAgentFailures, d.geom.WorktreeName, "hand the autonomy module a sweep line", outcome.Err)
		}
		if len(swept) > 0 {
			if err := UpdateState(d.geom.StatePath, func(s *State) error { markSwept(&s.Triage, swept, now); return nil }); err != nil {
				stepFailed(&d.triageAgentFailures, d.geom.WorktreeName, "record the notes of a sweep line as swept", err)
				return
			}
		}
		if outcome.Kind == autonomyengine.OutcomeStarted || outcome.Kind == autonomyengine.OutcomeMailed {
			d.recordEvent(hubevents.KindTriage, "", eventText(line))
			d.logLine(now, fmt.Sprintf("sweep line at %s %s: %d notes", level, outcome.Kind, len(atLevel)))
		}
		return
	}
}

// sweepTakes reports whether a sweep line takes note:
// the settlement table's note-to-task row gives the autonomy module the note, and the module takes triage lines.
func (d *daemon) sweepTakes(note NoteView) bool {
	return note.moduleTakes() && d.triageAgentWired()
}

// sweepCandidates returns the notes of notes a sweep line takes at now, each one takes answers true for.
// A note an earlier sweep line listed, in sweptAt, is not taken until wait has passed since.
// A note is taken only when its chain read and it is no Sketch or dossier.
// It must hold no outsider's text, stand under no park and not wait for the goal above it.
// It must be no step of the operator's and no setup step.
// It must also carry no triage_skip, be no feature note the operator keeps and be no note titled `Decision for <slug>:`.
// A research note the orch promotes itself is not taken.
// A note that waits for its filer is not taken.
// Of the others, a note triage covers is taken once it has waited wait since its creation, and any other note at once.
func sweepCandidates(notes []NoteView, sweptAt map[string]time.Time, wait time.Duration, now time.Time, takes func(NoteView) bool) []NoteView {
	var candidates []NoteView
	for _, note := range notes {
		swept, listed := sweptAt[note.Slug]
		switch {
		case note.neverTriaged(), note.TriageSkip != "", note.operatorKeepsFeature(),
			note.orchPromotesResearch(), strings.HasPrefix(note.Title, decisionNoteTitlePrefix), listed && now.Sub(swept) < wait, !takes(note):
			continue
		case note.waitsForItsFiler(now), note.covered() && now.Sub(note.Created) < wait:
			continue
		}
		candidates = append(candidates, note)
	}
	return candidates
}

// sweepLine returns the `[dobby triage]` sweep line listing listed, each note marked due.
// It asks for darn or motif tasks.
// Where the settlement table gives the orch the release of the tasks made from listed,
// it asks for each task's release in the same step.
// Each note's item then words its waits.
// Otherwise it asks for drafts and releases none, since each comes back as the autonomy module's draft offer.
func sweepLine(listed []NoteView, now time.Time) string {
	slugs := make([]string, len(listed))
	for i, note := range listed {
		slugs[i] = note.Slug
	}
	ask := "to bundle into draft darn or motif tasks, releasing none, since each comes back as the autonomy module's draft offer: "
	releases := TriageReleases(listed)
	if releases {
		ask = "to bundle into darn or motif tasks, " + releaseAsk
	}
	return triageLinePrefix + "sweep of the notes triage did not take, " + ask + strings.Join(triageItems(listed, nil, slugs, now, releases), "; ")
}

// releaseAsk asks the orch to release each task it makes from a line in the step that makes it.
// The waits a line's notes name go into the task's depends_on first.
const releaseAsk = "releasing each task in the same step once its depends_on holds what its notes wait on, " +
	"less a task it bundles itself: "

// TriageReleases reports whether the tasks made from listed are released in the step that makes them:
// by the orch from a line it gets, or by the triage agent from a line it takes.
// It does when the settlement table's release-draft row gives the orch the release at the level of every note of listed.
// Each note's cell overrides apply to its own reading of the row.
// Two or more notes may be bundled into the project bundled fixes go to, so the row must then give the release there too.
// A task made then skips the autonomy module's draft offer, which would only delay the same release.
func TriageReleases(listed []NoteView) bool {
	orchReleasesAt := func(reading stopclass.Reading) bool {
		return stopclass.Decide(stopclass.ActionReleaseDraft, reading) == stopclass.VerdictOrch
	}
	bundles := len(listed) > 1
	return len(listed) > 0 && !slices.ContainsFunc(listed, func(note NoteView) bool {
		return !orchReleasesAt(note.Cells.Reading(note.Level, true)) ||
			(bundles && note.BundledFixesReading != nil && !orchReleasesAt(*note.BundledFixesReading))
	})
}

// runTriage concludes the triage agent the state record holds, whatever hold stands.
// It then runs the dobby's triage step and records the tick it read, ended now.
// The triage step runs nothing while Triage.Notes is nil or an adopt hold stands.
// A failure is logged once per episode.
func (d *daemon) runTriage(ctx context.Context, now time.Time) {
	d.concludeTriageAgent(ctx, now)
	if d.deps.Triage.Notes == nil || d.adoptHolds {
		return
	}
	tick, err := d.triageStep(ctx, now)
	if err != nil {
		stepFailed(&d.triageFailures, d.geom.WorktreeName, "run the triage step", err)
		return
	}
	if err := d.recordTriageTick(tick); err != nil {
		stepFailed(&d.triageFailures, d.geom.WorktreeName, "record the triage tick", err)
	}
}

// recordTriageTick records tick as the last recorded tick, ended now.
func (d *daemon) recordTriageTick(tick TriageTick) error {
	tick.End = d.deps.Now()
	return UpdateState(d.geom.StatePath, func(s *State) error {
		s.Triage.LastTick = &tick
		return nil
	})
}

// postTriage posts the `[dobby triage]` lines a tick owes over notes, the open notes under the dobby's own beam.
// A note that waits for its filer is left out of every line and counts as no fresh note.
// Lines go when the fresh notes are ready for one by their cadence, age, number or filer, or one is owed for them.
// They also go on a probe tick for a listed note that has waited wait since its creation with no line listing it due.
// It sends one line per triage group that holds a fresh or due note among the listed ones.
// While the autonomy module takes triage lines, the dobby hands it each line in place of its post.
// While a triage record stands, a line of notes the module takes does not go, and its notes stay fresh.
// So do the notes of a line the module drops while an agent lives, or does not send.
// A line whose start leaves out every note is dropped and logged once per episode, and its notes stay fresh too.
// While the module does not run, every line is posted to the orch.
// A line of notes the module would take then asks for proposals to the operator.
// A note enters the seen set, or is recorded as listed due, only once its own line is sent or the start leaves it out.
// A note of a line an agent took does so once the agent settles or its hand-on is mailed.
// The owed flag clears at a tick that has no fresh note, and otherwise once every line holding a fresh note has gone.
// A failure is logged once per episode, and a note whose line failed stays fresh for a later tick.
func (d *daemon) postTriage(ctx context.Context, now time.Time, wait time.Duration, notes []NoteView) {
	healthy := true
	failed := func(what string, err error) {
		healthy = false
		stepFailed(&d.triageFailures, d.geom.WorktreeName, what, err)
	}
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		failed("read the state record", err)
		return
	}
	memory := current.Triage
	var listed, fresh []NoteView
	var due []string
	for _, note := range notes {
		if !note.covered() || slices.Contains(memory.Held, note.Slug) || note.waitsForItsFiler(now) {
			continue
		}
		listed = append(listed, note)
		if !slices.Contains(memory.Seen, note.Slug) {
			fresh = append(fresh, note)
		}
		if now.Sub(note.Created) >= wait && !slices.Contains(memory.DueListed, note.Slug) {
			due = append(due, note.Slug)
		}
	}
	freshFailed := false
	if triageLineGoes(fresh, memory.LineOwed, d.nothingRuns(current), now) || (d.probeDue && len(due) > 0) {
		for _, group := range triageGroups() {
			level := group.level
			atLevel := slices.DeleteFunc(slices.Clone(listed), func(note NoteView) bool { return !group.holds(note) })
			var levelFresh, levelDue []string
			for _, note := range atLevel {
				if !slices.Contains(memory.Seen, note.Slug) {
					levelFresh = append(levelFresh, note.Slug)
				}
				if slices.Contains(due, note.Slug) {
					levelDue = append(levelDue, note.Slug)
				}
			}
			if len(levelFresh) == 0 && len(levelDue) == 0 {
				continue
			}
			takes := d.triageAgentWired()
			// A line the module does not take asks for proposals to the operator.
			line := triageLine(group.module && takes, atLevel, levelFresh, levelDue, now)
			if takes {
				if group.module {
					stands, err := d.triageAgentStands()
					if err != nil {
						failed("read the triage record", err)
					}
					if err != nil || stands {
						freshFailed = freshFailed || len(levelFresh) > 0
						continue
					}
				}
				handed := moduleLine(autonomyengine.LineTriage, line, atLevel, levelFresh, levelDue)
				// A refusal that puts the line to the operator quotes the proposal wording, not the module's release ask.
				handed.OperatorText = triageLine(false, atLevel, levelFresh, levelDue, now)
				outcome := d.deps.Module.Hand(ctx, handed)
				switch outcome.Kind {
				case autonomyengine.OutcomeStarted:
					leftFresh, leftDue := keptOf(outcome.LeftOut, levelFresh), keptOf(outcome.LeftOut, levelDue)
					if err := UpdateState(d.geom.StatePath, func(s *State) error { markListed(&s.Triage, leftFresh, leftDue); return nil }); err != nil {
						failed("record the notes the triage agent's start left out", err)
					}
					d.triageDrops.Recover("dobbyengine: a triage line starts the triage agent again", "worktree", d.geom.WorktreeName)
					d.recordEvent(hubevents.KindTriage, "", eventText(line))
					d.logLine(now, fmt.Sprintf("triage agent started at %s: %d notes, %d new, %d due", level, len(atLevel), len(levelFresh), len(levelDue)))
					continue
				case autonomyengine.OutcomeDroppedNoNote:
					d.triageDrops.Fail("dobbyengine: a triage line was dropped, since the triage agent's start left out every note; its notes stay fresh",
						"worktree", d.geom.WorktreeName, "level", level, "notes", len(atLevel))
					continue
				case autonomyengine.OutcomeDroppedAgentLive:
					freshFailed = freshFailed || len(levelFresh) > 0
					continue
				case autonomyengine.OutcomeNotSent:
					failed("hand the autonomy module the triage line", outcome.Err)
					freshFailed = freshFailed || len(levelFresh) > 0
					continue
				}
			} else if err := d.deps.Triage.Post(ctx, line, level); err != nil {
				failed("post the triage line", err)
				freshFailed = freshFailed || len(levelFresh) > 0
				continue
			}
			err := UpdateState(d.geom.StatePath, func(s *State) error {
				s.Triage.Seen = append(s.Triage.Seen, levelFresh...)
				s.Triage.DueListed = append(s.Triage.DueListed, levelDue...)
				return nil
			})
			if err != nil {
				failed("record the triage line", err)
			}
			d.recordEvent(hubevents.KindTriage, "", eventText(line))
			d.logLine(now, fmt.Sprintf("triage line posted at %s: %d notes, %d new, %d due", level, len(atLevel), len(levelFresh), len(levelDue)))
		}
	}
	if memory.LineOwed && !freshFailed {
		err := UpdateState(d.geom.StatePath, func(s *State) error { s.Triage.LineOwed = false; return nil })
		if err != nil {
			failed("drop the owed triage line", err)
		}
	}
	if healthy {
		stepFailed(&d.triageFailures, d.geom.WorktreeName, "", nil)
	}
}

// triageGroup is the notes one triage line lists.
// They are those of one level that the autonomy module takes, or those it does not.
type triageGroup struct {
	// level is the autonomy level of the group's notes, at which its line is drawn.
	level AutonomyLevel
	// module says the settlement table's note-to-task row gives the autonomy module the group's notes.
	module bool
}

// triageGroups returns every triage group, in the order of the levels, a level's notes the module does not take first.
func triageGroups() []triageGroup {
	var groups []triageGroup
	for _, level := range stopclass.Levels() {
		groups = append(groups, triageGroup{level: level}, triageGroup{level: level, module: true})
	}
	return groups
}

// holds reports whether note belongs to the group.
func (g triageGroup) holds(note NoteView) bool {
	return note.Level == g.level && note.moduleTakes() == g.module
}

// triageLine is the `[dobby triage]` line listing every covered note of one triage group outside the held set.
// Each note is worded with its handle, slug, labels less its triage types, age and marks, oldest first.
// A line of notes the autonomy module does not take asks for proposals to the operator.
// A line of notes it takes, module, gives the orch the note-to-task step: it asks for the notes bundled into darn tasks.
// Where TriageReleases then answers true for listed, it asks for each task's release in the same step.
// Each note's item then words its waits.
// Otherwise it asks for drafts and releases none, since each comes back as the autonomy module's draft offer.
func triageLine(module bool, listed []NoteView, fresh, due []string, now time.Time) string {
	ask := "notes to propose to the operator as darn tasks, one per package group, releasing none until they approve: "
	releases := false
	if module {
		ask = "notes to bundle into draft darn tasks, releasing none, since each comes back as the autonomy module's draft offer: "
		if releases = TriageReleases(listed); releases {
			ask = "notes to bundle into darn tasks, " + releaseAsk
		}
	}
	return triageLinePrefix + ask + strings.Join(triageItems(listed, fresh, due, now, releases), "; ")
}

// triageItems words each note of listed, oldest first, as its handle, slug, labels less its triage types and age.
// A note is marked new when fresh holds it and due when due does.
// With waits set, each item ends with what the note's task waits on before its release.
func triageItems(listed []NoteView, fresh, due []string, now time.Time, waits bool) []string {
	notes := make([]triageagent.Note, len(listed))
	for i, note := range listed {
		notes[i] = note.TriageNote()
	}
	return triageagent.Items(notes, fresh, due, now, waits)
}

// releaseClause asks the orch to settle the tasks a triage agent made, releasing each task in the same step.
// items names, with their waits, the agent's tasks still drafts and the notes whose waits the orch still needs.
func releaseClause(items []string) string {
	return "; settle the tasks made, " + releaseAsk + strings.Join(items, "; ")
}

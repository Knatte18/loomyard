// intake_test.go pins the prime's dobby's conclusion of the intake agent and its call of the module's timers.
// It also pins every dobby's triage over a temp state record.
// It also pins the end of an agent session whose start was cut off.
// The intake agent runs through a real runner over a fake engine and a fake reed;
// the board's notes, the orch's mail and the autonomy module are stand-ins.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// bugNoteAt returns a covered note of the prime's own beam with auto on, created at, with the batch cadence and type bug.
func bugNoteAt(slug, handle string, at time.Time) NoteView {
	return NoteView{
		Slug: slug, Handle: handle, Created: at, Labels: []string{"bug", "board"}, Level: AutonomyOn,
		Triage: TriageSetting{Cadence: beamsetting.TriageCadenceBatch, Types: []string{"bug"}, QuietMin: 5, BatchMin: 60, BatchCount: 10},
	}
}

func TestIntakeStep_ConcludesAtEveryLevel(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name       string
		level      AutonomyLevel
		moduleRuns bool
	}{
		{"WithAutoOnWhileTheModuleRuns", AutonomyOn, true},
		{"WithAutoOffWhileTheModuleRuns", AutonomyOff, true},
		{"WithAutoOnWhileTheModuleDoesNotRun", AutonomyOn, false},
		{"WithAutoOffWhileTheModuleDoesNotRun", AutonomyOff, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newIntakeHarness(t, 60)
			h.level, h.moduleRuns = tt.level, tt.moduleRuns
			h.entries["older-entry"] = intakeStart.Add(-time.Hour)
			h.entries["old-label"] = intakeStart.Add(-2 * time.Hour)
			// An outsider commented on #2 and #7, and the board records #7, so only #2 waits for the operator's vetting.
			h.startAgent(intakeStart, intakeagent.ListedIssue{Number: 1}, intakeagent.ListedIssue{Number: 2, Untrusted: true},
				intakeagent.ListedIssue{Number: 7, Untrusted: true})
			h.writeReport("#1 new-bug bug old-label\n#2 waiting\n#3 closed already fixed\n#4 `failed` close refused\n#5 older-entry dobby\nnotes on the run\ndone\n")
			h.entries["new-bug"] = intakeStart.Add(30 * time.Second)
			h.recorded = map[int][]string{7: {"vetted-note"}}
			h.failPosts, h.failHands = 1, 1

			h.tick(intakeStart.Add(time.Minute), false)

			h.record()
			if len(h.posts) != 0 || len(h.handed) != 0 {
				t.Errorf("after a line not sent: posts %+v, handed %+v; want none", h.posts, h.handed)
			}

			h.tick(intakeStart.Add(90*time.Second), false)

			wantTail := "notes filed: `new-bug`; folded into: `older-entry`; issues closed: #3; " +
				"waiting for the operator's vetting, left open on GitHub and off the board: #2; failed: #4 `failed` close refused"
			if tt.moduleRuns {
				if len(h.posts) != 0 || len(h.handed) != 1 {
					t.Fatalf("posts %+v, handed %+v; want no post and one handed line", h.posts, h.handed)
				}
				got := h.handed[0]
				if got.Kind != autonomyengine.LineIntakeConclusion || !strings.HasPrefix(got.Text, intakeLinePrefix) ||
					!strings.HasSuffix(got.Text, wantTail) || !slices.Equal(got.FailedIssues, []int{4}) || !slices.Equal(got.WaitingIssues, []int{2}) {
					t.Errorf("handed line = %+v; want an intake conclusion ending %q, failed [4] and waiting [2]", got, wantTail)
				}
			} else {
				intake := h.postsWith(intakeLinePrefix)
				if len(intake) != 1 || len(h.handed) != 0 || !strings.HasSuffix(intake[0].line, wantTail) || intake[0].level != tt.level {
					t.Errorf("intake lines = %+v, handed %+v; want one ending %q, stamped %s, and none handed", intake, h.handed, wantTail, tt.level)
				}
			}
			if _, found, _ := intakeagent.ReadRecord(h.d.geom.IntakeRecord); found {
				t.Errorf("the intake record stands after the conclusion; want it cleared")
			}

			h.startAgent(intakeStart.Add(2 * time.Minute))
			h.reed.Strands = nil
			h.tick(intakeStart.Add(3*time.Minute), false)

			var texts []string
			for _, line := range h.handed {
				texts = append(texts, line.Text)
			}
			for _, post := range h.posts {
				texts = append(texts, post.line)
			}
			if len(texts) != 2 || !strings.Contains(texts[1], "no finished report") || !strings.Contains(texts[1], intakeStartVerb) {
				t.Errorf("intake texts = %q; want the conclusion, then the unfinished agent and its way forward", texts)
			}
			if _, found, _ := intakeagent.ReadRecord(h.d.geom.IntakeRecord); found {
				t.Errorf("the intake record stands after the second conclusion; want it cleared")
			}
		})
	}
}

func TestIntakeStep_LeavesAnAgentStartedWhileItConcludesTheLastOne(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	h := newIntakeHarness(t, 60)
	h.level = AutonomyOn
	h.startAgent(intakeStart)
	h.writeReport("#5 waiting\ndone\n")
	h.reed.Strands = nil
	later := intakeStart.Add(time.Minute)
	started := false
	h.d.deps.Intake.Post = func(_ context.Context, line string, level AutonomyLevel) error {
		// The finished agent's strand has ended, so the operator can start another while the line is on its way.
		h.startAgent(later, intakeagent.ListedIssue{Number: 9})
		started = true
		return h.post(line, level)
	}

	h.tick(later, false)

	if !started {
		t.Fatalf("the dobby posted no line of the finished agent; posts %+v", h.posts)
	}
	record, found, err := intakeagent.ReadRecord(h.d.geom.IntakeRecord)
	if err != nil || !found || !record.StartedAt.Equal(later) {
		t.Errorf("ReadRecord() = %+v, %v, %v; want the record of the agent started meanwhile", record, found, err)
	}
	if len(h.reed.Strands) != 1 {
		t.Errorf("strands = %+v, removed %q; want the newer agent left running", h.reed.Strands, h.reed.RemovedGUIDs)
	}
}

func TestCutOffStartStep_NamesAndEndsOnlyASessionWhoseStartWasCutOff(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	h := newIntakeHarness(t, 60)
	h.d.deps.CutOffStarts = h.runner
	h.d.deps.Notice = func(_ context.Context, line string) error { return h.post(line, AutonomyOff) }
	h.d.probeDue = true
	step := func() error { return h.d.cutOffStartStep(context.Background(), intakeStart) }

	// Goexit unwinds the start where a kill would stop it: its lock is freed, and nothing after it runs.
	var duringStart error
	cutOff := make(chan struct{})
	h.engine.StartupFn = func(string) shuttleengine.StartupState {
		duringStart = step()
		runtime.Goexit()
		return shuttleengine.StartupReady
	}
	go func() {
		defer close(cutOff)
		h.startAgent(intakeStart)
	}()
	<-cutOff
	h.engine.StartupFn = nil
	if duringStart != nil || len(h.posts) != 0 || len(h.reed.RemovedGUIDs) != 0 || len(h.reed.Strands) != 1 {
		t.Fatalf("while the start went on: step %v, posts %+v, removed %v, strands %+v; want one strand left alone",
			duringStart, h.posts, h.reed.RemovedGUIDs, h.reed.Strands)
	}
	idle := h.reed.Strands[0]

	h.failPosts = 1
	if err := step(); err == nil || len(h.reed.RemovedGUIDs) != 0 {
		t.Errorf("with the line not sent: step %v, removed %v; want an error and the session kept", err, h.reed.RemovedGUIDs)
	}
	h.reed.RemoveErr = errors.New("remove refused")
	if err := step(); err == nil || len(h.reed.Strands) != 1 {
		t.Errorf("with the removal failing: step %v, strands %+v; want an error and the session kept", err, h.reed.Strands)
	}
	h.reed.RemoveErr = nil
	if err := step(); err != nil {
		t.Errorf("cutOffStartStep() = %v; want nil", err)
	}
	lines := h.postsWith(cutOffStartLinePrefix)
	if len(lines) != 1 || !strings.Contains(lines[0].line, idle.Name) || !strings.Contains(lines[0].line, intakeStartVerb) {
		t.Errorf("posts = %+v; want one line naming %s and `%s`", h.posts, idle.Name, intakeStartVerb)
	}
	if !slices.Equal(h.reed.RemovedGUIDs, []string{idle.GUID}) {
		t.Errorf("removed strands = %v; want %s alone", h.reed.RemovedGUIDs, idle.GUID)
	}

	h.startAgent(intakeStart.Add(time.Minute))
	if err := step(); err != nil || len(h.posts) != 1 || len(h.reed.RemovedGUIDs) != 1 {
		t.Errorf("after a finished start: step %v, posts %+v, removed %v; want the new agent left at work", err, h.posts, h.reed.RemovedGUIDs)
	}
}

func TestModuleTick(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name       string
		probe      bool
		scheduling bool
		noIntake   bool
		// recordStands is a dobby whose intake record stands, an agent started and not yet concluded.
		recordStands bool
		owes         bool
		// wantCalls is how many times the module's timers run, and wantInterval the interval they are given.
		wantCalls    int
		wantInterval time.Duration
	}{
		{name: "AProbeTickOfThePrimeThatSchedulesGivesTheConfiguredInterval", probe: true, scheduling: true, wantCalls: 1, wantInterval: 90 * time.Minute},
		{name: "AProbeTickThatDoesNotScheduleGivesNone", probe: true, wantCalls: 1},
		{name: "ADobbyWithNoIntakeGivesNone", probe: true, scheduling: true, noIntake: true, wantCalls: 1},
		{name: "AProbeTickWhileAnIntakeRecordStandsGivesNone", probe: true, scheduling: true, recordStands: true, wantCalls: 1},
		{name: "ATickThatIsNoProbeTickRunsNoTimer", scheduling: true, owes: true},
		{name: "AnOutcomeOwingTheTriageLineSetsTheFlag", probe: true, scheduling: true, owes: true, wantCalls: 1, wantInterval: 90 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newIntakeHarness(t, 90)
			if tt.noIntake {
				h.d.deps.Intake.Level = nil
			}
			if tt.recordStands {
				h.startAgent(intakeStart)
			}
			h.tickOwes = tt.owes
			h.d.probeDue = tt.probe

			h.d.moduleTick(context.Background(), intakeStart, tt.scheduling)

			if len(h.tickInputs) != tt.wantCalls {
				t.Fatalf("module ticks = %+v; want %d", h.tickInputs, tt.wantCalls)
			}
			if tt.wantCalls > 0 && (!h.tickInputs[0].Now.Equal(intakeStart) || h.tickInputs[0].IntakeInterval != tt.wantInterval) {
				t.Errorf("module tick input = %+v; want now %v and interval %v", h.tickInputs[0], intakeStart, tt.wantInterval)
			}
			if owed, want := h.state().Triage.LineOwed, tt.owes && tt.wantCalls > 0; owed != want {
				t.Errorf("line owed = %t; want %t", owed, want)
			}
		})
	}
}

// oldTriageRecord is a state record as a build before the covered-note triage wrote it:
// the old first-triage stamp, the full-since and full-left times,
// and a last tick holding bug notes and the level `true`.
const oldTriageRecord = `{"triage":{"stamp":"2026-12-02T10:00:00Z","seen":["before-upgrade"],` +
	`"full_since":"2026-12-02T10:00:00Z","full_left":"2026-12-02T11:00:00Z",` +
	`"last_tick":{"start":"2026-12-02T11:58:00Z","end":"2026-12-02T11:59:00Z","bug_notes":["before-upgrade"],"level":"true"}}}`

func TestTriageStep_ListsCoveredNotesByCadenceAndLevel(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	minute := func(n int) time.Time { return intakeStart.Add(time.Duration(n) * time.Minute) }
	immediate := func(note NoteView) NoteView {
		note.Triage.Cadence = beamsetting.TriageCadenceImmediate
		return note
	}
	// started returns a dobby at level whose first tick stamped the triage with no note on the board.
	started := func(t *testing.T, level AutonomyLevel) *intakeHarness {
		t.Helper()
		h := newIntakeHarness(t, 60)
		h.level = level
		h.tick(minute(0), true)
		return h
	}
	lists := func(post intakePost, slug string) bool { return strings.Contains(post.line, "`"+slug+"`") }
	// tickEachMinute ticks h once a minute from minute from to minute to, both included,
	// so no tick starts past the gap bound after the last.
	tickEachMinute := func(h *intakeHarness, from, to int) {
		for m := from; m <= to; m++ {
			h.tick(minute(m), false)
		}
	}

	t.Run("OnlyCoveredNotesOfItsOwnBeam", func(t *testing.T) {
		t.Parallel()
		h := started(t, AutonomyOff)
		filed := minute(0).Add(30 * time.Second)
		elsewhere := immediate(bugNoteAt("elsewhere", "B2", filed))
		elsewhere.ParentBeam = "bm-other"
		wrongType := immediate(bugNoteAt("wrong-type", "B3", filed))
		wrongType.Labels = []string{"docs"}
		cadenceOff := bugNoteAt("cadence-off", "B4", filed)
		cadenceOff.Triage.Cadence = beamsetting.TriageCadenceOff
		dossier := immediate(bugNoteAt("dossier", "D5", filed))
		dossier.Dossier = true
		h.notes = []NoteView{immediate(bugNoteAt("mine", "B1", filed)), elsewhere, wrongType, cadenceOff, dossier}

		h.tick(minute(1), false)

		lines := h.postsWith(triageLinePrefix)
		if len(lines) != 1 || !lists(lines[0], "mine") || lines[0].level != AutonomyOn {
			t.Fatalf("triage lines = %+v; want one listing mine, stamped on", lines)
		}
		for _, slug := range []string{"elsewhere", "wrong-type", "cadence-off", "dossier"} {
			if lists(lines[0], slug) {
				t.Errorf("triage line %q lists %s; want it left out", lines[0].line, slug)
			}
		}
	})

	t.Run("OrchDownPostsNothingAndALaterTickListsOnce", func(t *testing.T) {
		t.Parallel()
		h := started(t, AutonomyOff)
		h.notes = []NoteView{immediate(bugNoteAt("mine", "B1", minute(0).Add(30*time.Second)))}
		h.orchDown = true

		h.tick(minute(1), false)

		if seen := h.state().Triage.Seen; len(h.posts) != 0 || len(seen) != 0 {
			t.Errorf("orch down: posts %+v and seen %v; want none", h.posts, seen)
		}
		h.orchDown = false
		h.tick(minute(2), false)
		h.tick(minute(3), false)

		if lines := h.postsWith(triageLinePrefix); len(lines) != 1 || !lists(lines[0], "mine") {
			t.Errorf("triage lines = %+v; want one listing mine", lines)
		}
	})

	t.Run("BatchWaitsForAQuietPeriod", func(t *testing.T) {
		t.Parallel()
		h := started(t, AutonomyOff)
		h.notes = []NoteView{bugNoteAt("first", "B1", minute(0).Add(30*time.Second))}
		tickEachMinute(h, 1, 3)
		h.notes = append(h.notes, bugNoteAt("second", "B2", minute(3).Add(30*time.Second)))

		tickEachMinute(h, 4, 8)
		if len(h.posts) != 0 {
			t.Fatalf("within the quiet period after second: posts %+v; want none", h.posts)
		}
		h.tick(minute(9), false)

		if lines := h.postsWith(triageLinePrefix); len(lines) != 1 || !lists(lines[0], "first") || !lists(lines[0], "second") {
			t.Errorf("after the quiet period: triage lines = %+v; want one listing first and second", lines)
		}
	})

	t.Run("ABurstThatNeverGoesQuietGoesAtItsCap", func(t *testing.T) {
		t.Parallel()
		h := started(t, AutonomyOff)
		// A note filed every four minutes keeps the five-minute quiet period from passing.
		for m := 1; m <= 61; m++ {
			if (m-1)%4 == 0 {
				note := bugNoteAt(fmt.Sprintf("n%d", (m-1)/4), fmt.Sprintf("B%d", m), minute(m-1).Add(30*time.Second))
				note.Triage.BatchCount = 0
				h.notes = append(h.notes, note)
			}
			h.tick(minute(m), false)
			if m < 61 && len(h.posts) != 0 {
				t.Fatalf("at minute %d: posts %+v; want none before the first note has waited its 60 minutes", m, h.posts)
			}
		}

		if lines := h.postsWith(triageLinePrefix); len(lines) != 1 || !lists(lines[0], "n0") || !lists(lines[0], "n15") {
			t.Errorf("at the cap: triage lines = %+v; want one listing n0 through n15", lines)
		}
	})

	t.Run("ANoteOfARunInFlightWaitsForTheRunThenGoesAtOnceOrAtItsCap", func(t *testing.T) {
		t.Parallel()
		h := started(t, AutonomyOff)
		filed := minute(0).Add(30 * time.Second)
		fromRun := func(note NoteView) NoteView {
			note.FiledByRun, note.FilerInFlight = true, true
			return note
		}
		ending := fromRun(bugNoteAt("ending", "B2", filed))
		lasting := fromRun(immediate(bugNoteAt("lasting", "B3", filed)))
		h.notes = []NoteView{immediate(bugNoteAt("operators", "B1", filed)), ending, lasting}

		tickEachMinute(h, 1, 2)
		ending.FilerInFlight = false
		h.notes = []NoteView{h.notes[0], ending, lasting}
		h.tick(minute(3), false)
		if lines := h.postsWith(triageLinePrefix); len(lines) != 2 {
			t.Fatalf("once ending's run ended: triage lines = %+v; want two, ending's going within its quiet period", lines)
		}
		tickEachMinute(h, 4, 61)

		lines := h.postsWith(triageLinePrefix)
		if len(lines) != 3 {
			t.Fatalf("triage lines = %+v; want three: operators' at once, the ended run's at once and the cap's", lines)
		}
		if !lists(lines[0], "operators") || lists(lines[0], "ending") || lists(lines[0], "lasting") {
			t.Errorf("first line %q; want operators alone, while both runs are in flight", lines[0].line)
		}
		if !lists(lines[1], "ending") || lists(lines[1], "lasting") {
			t.Errorf("second line %q; want ending, once its run ended, and not lasting", lines[1].line)
		}
		if !lists(lines[2], "lasting") {
			t.Errorf("third line %q; want lasting, once it waited its 60 minutes", lines[2].line)
		}
	})

	t.Run("AnIntakeAgentsNotesWaitForItsConclusionThenGoAsOneLine", func(t *testing.T) {
		t.Parallel()
		h := started(t, AutonomyOff)
		h.startAgent(minute(0))
		fromIntake := func(note NoteView) NoteView {
			note.Issues = []int{5}
			return note
		}
		h.notes = []NoteView{
			immediate(bugNoteAt("operators", "B1", minute(0).Add(30*time.Second))),
			fromIntake(immediate(bugNoteAt("issue-early", "B2", minute(0).Add(30*time.Second)))),
			fromIntake(bugNoteAt("issue-late", "B3", minute(2).Add(30*time.Second))),
		}

		tickEachMinute(h, 1, 3)
		if lines := h.postsWith(triageLinePrefix); len(lines) != 1 || !lists(lines[0], "operators") ||
			lists(lines[0], "issue-early") || lists(lines[0], "issue-late") {
			t.Fatalf("while the intake agent runs: triage lines = %+v; want one listing operators alone", lines)
		}
		h.writeReport("#5 issue-early issue-late\ndone\n")
		h.tick(minute(4), false)

		lines := h.postsWith(triageLinePrefix)
		if len(lines) != 2 || !lists(lines[1], "issue-early") || !lists(lines[1], "issue-late") {
			t.Errorf("once the intake agent concluded: triage lines = %+v; want a second listing both of its notes", lines)
		}
	})

	t.Run("AnUnreadableIntakeRecordStillListsNotes", func(t *testing.T) {
		t.Parallel()
		h := started(t, AutonomyOff)
		if err := os.WriteFile(h.d.geom.IntakeRecord, []byte("{"), 0o644); err != nil {
			t.Fatalf("WriteFile(%s) = %v; want nil", h.d.geom.IntakeRecord, err)
		}
		h.notes = []NoteView{immediate(bugNoteAt("mine", "B1", minute(0).Add(30*time.Second)))}

		h.tick(minute(1), false)

		if lines := h.postsWith(triageLinePrefix); len(lines) != 1 || !lists(lines[0], "mine") {
			t.Errorf("triage lines = %+v; want one listing mine", lines)
		}
	})

	t.Run("BatchCountSendsBeforeAnyNoteHasWaited", func(t *testing.T) {
		t.Parallel()
		h := started(t, AutonomyOff)
		filed := minute(0).Add(30 * time.Second)
		counted := func(slug string) NoteView {
			note := bugNoteAt(slug, "B-"+slug, filed)
			note.Triage.BatchCount = 3
			return note
		}
		h.notes = []NoteView{counted("a"), counted("b")}

		h.tick(minute(1), false)
		if len(h.posts) != 0 {
			t.Fatalf("two of three notes: posts %+v; want none", h.posts)
		}
		h.notes = append(h.notes, counted("c"))
		h.tick(minute(2), false)

		lines := h.postsWith(triageLinePrefix)
		if len(lines) != 1 || !lists(lines[0], "a") || !lists(lines[0], "b") || !lists(lines[0], "c") {
			t.Errorf("triage lines = %+v; want one listing a, b and c", lines)
		}
	})

	t.Run("DueLineOnAProbeTickAndHeldNotesNeverListed", func(t *testing.T) {
		t.Parallel()
		h := newIntakeHarness(t, 60)
		h.level = AutonomyOff
		h.notes = []NoteView{bugNoteAt("pre-existing", "B0", minute(-60))}
		h.tick(minute(0), true)
		h.notes = append(h.notes, immediate(bugNoteAt("mine", "B1", minute(0).Add(30*time.Second))))

		h.tick(minute(1), false)
		h.tick(minute(1).Add(25*time.Hour), true)
		h.tick(minute(2).Add(25*time.Hour), true)

		lines := h.postsWith(triageLinePrefix)
		if len(lines) != 2 || !strings.HasSuffix(lines[0].line, " new") || !strings.HasSuffix(lines[1].line, " due") {
			t.Fatalf("triage lines = %+v; want a new line, then one due line, and no more", lines)
		}
		for _, line := range lines {
			if lists(line, "pre-existing") {
				t.Errorf("triage line %q lists the note held at the first triage; want it left out", line.line)
			}
		}
		if held := h.state().Triage.Held; !reflect.DeepEqual(held, []string{"pre-existing"}) {
			t.Errorf("held = %v; want [pre-existing]", held)
		}

		// A note under an approved goal is listed at the first triage, and within minutes while a run is at work.
		goal := newIntakeHarness(t, 60)
		goal.level = AutonomyOn
		wanted := bugNoteAt("wanted", "B2", minute(-60))
		wanted.GoalApproved = true
		goal.notes = []NoteView{bugNoteAt("pre-existing", "B0", minute(-60)), wanted}
		goal.tick(minute(0), true)
		goal.d.runs = []RunView{runningRun("task")}
		found := wanted
		found.Slug, found.Handle, found.Created = "found", "B3", minute(1)
		found.Triage.Cadence = beamsetting.TriageCadenceOff
		goal.notes = append(goal.notes, found)
		tickEachMinute(goal, 1, 4)
		if lines := goal.postsWith(triageLinePrefix); len(lines) != 1 || !lists(lines[0], "wanted") || lists(lines[0], "pre-existing") {
			t.Fatalf("triage lines under an approved goal = %+v; want one, listing wanted at the first triage", lines)
		}
		goal.tick(minute(5), false)
		if lines := goal.postsWith(triageLinePrefix); len(lines) != 2 || !lists(lines[1], "found") {
			t.Errorf("triage lines once found has waited four minutes = %+v; want a second listing it", lines)
		}
	})

	t.Run("ANoteFiledWhileItsCadenceWasOffIsHeld", func(t *testing.T) {
		t.Parallel()
		h := started(t, AutonomyOff)
		note := immediate(bugNoteAt("was-off", "B1", minute(0).Add(30*time.Second)))
		note.Triage.Cadence = beamsetting.TriageCadenceOff
		h.notes = []NoteView{note}
		h.tick(minute(1), false)
		note.Triage.Cadence = beamsetting.TriageCadenceImmediate
		h.notes = []NoteView{note}

		h.tick(minute(2), false)

		if held := h.state().Triage.Held; len(h.posts) != 0 || !reflect.DeepEqual(held, []string{"was-off"}) {
			t.Errorf("posts %+v and held %v; want none and [was-off]", h.posts, held)
		}
	})

	t.Run("ANoteFiledAcrossAGapIsHeld", func(t *testing.T) {
		t.Parallel()
		h := started(t, AutonomyOff)
		h.tick(minute(1), false)
		h.notes = []NoteView{immediate(bugNoteAt("while-down", "B1", minute(10)))}
		h.restart()

		h.tick(minute(240), false)

		if held := h.state().Triage.Held; len(h.posts) != 0 || !reflect.DeepEqual(held, []string{"while-down"}) {
			t.Errorf("posts %+v and held %v; want none and [while-down]", h.posts, held)
		}
	})

	t.Run("ARecordOfAnOlderBuildCountsAsNoTriageYet", func(t *testing.T) {
		t.Parallel()
		h := newIntakeHarness(t, 60)
		h.level = AutonomyOff
		if err := os.WriteFile(h.d.geom.StatePath, []byte(oldTriageRecord), 0o644); err != nil {
			t.Fatalf("WriteFile(state record) = %v; want nil", err)
		}
		if last := h.state().Triage.LastTick; last == nil || last.Level != AutonomyOff {
			t.Fatalf("the old record's last tick = %+v; want one at level off, read through the alias reader", last)
		}
		h.notes = []NoteView{immediate(bugNoteAt("before-upgrade", "B1", minute(-30)))}

		h.tick(minute(0), false)

		memory := h.state().Triage
		if len(h.posts) != 0 || !reflect.DeepEqual(memory.Held, []string{"before-upgrade"}) || len(memory.Seen) != 0 || !memory.Since.Equal(minute(0)) {
			t.Fatalf("after the first tick: posts %+v, held %v, seen %v, since %v; want no post, [before-upgrade], none and %v",
				h.posts, memory.Held, memory.Seen, memory.Since, minute(0))
		}
		h.notes = append(h.notes, immediate(bugNoteAt("after-upgrade", "B2", minute(1))))
		h.tick(minute(2), false)

		lines := h.postsWith(triageLinePrefix)
		if len(lines) != 1 || !lists(lines[0], "after-upgrade") || lists(lines[0], "before-upgrade") {
			t.Errorf("triage lines = %+v; want one listing after-upgrade alone", lines)
		}
	})

	t.Run("AnIntakeConclusionOwesALineOnlyWhileANoteIsFresh", func(t *testing.T) {
		t.Parallel()
		withNote := started(t, AutonomyOff)
		withNote.startAgent(minute(0))
		withNote.writeReport("#5 closed noise\ndone\n")
		offNote := bugNoteAt("fresh", "B1", minute(0).Add(30*time.Second))
		offNote.Level = AutonomyOff
		withNote.notes = []NoteView{offNote}

		withNote.tick(minute(1), false)

		lines := withNote.postsWith(triageLinePrefix)
		if len(withNote.postsWith(intakeLinePrefix)) != 1 || len(lines) != 1 || !lists(lines[0], "fresh") ||
			lines[0].level != AutonomyOff || !strings.Contains(lines[0].line, "propose") {
			t.Errorf("posts %+v; want the intake line and one triage line proposing fresh, stamped off", withNote.posts)
		}

		noNote := started(t, AutonomyOff)
		noNote.startAgent(minute(0))
		noNote.writeReport("#5 closed noise\ndone\n")
		noNote.tick(minute(1), false)
		if noNote.state().Triage.LineOwed {
			t.Errorf("an intake conclusion with no fresh note left a line owed; want none")
		}
		noNote.notes = []NoteView{bugNoteAt("later", "B1", minute(1).Add(30*time.Second))}
		noNote.tick(minute(2), false)
		if lines := noNote.postsWith(triageLinePrefix); len(lines) != 0 {
			t.Errorf("triage lines = %+v; want none before the batch minutes", lines)
		}

		unreadLevel := started(t, AutonomyOff)
		unreadLevel.startAgent(minute(0))
		unreadLevel.writeReport("#5 closed noise\ndone\n")
		unreadLevel.notes = []NoteView{offNote}
		errLevel := errors.New("the level is unreadable")
		readLevel := unreadLevel.d.deps.Intake.Level
		unreadLevel.d.deps.Intake.Level = func() (AutonomyLevel, error) { return "", errLevel }
		if err := unreadLevel.d.intakeStep(context.Background(), minute(1)); !errors.Is(err, errLevel) {
			t.Errorf("intakeStep() = %v; want the level error", err)
		}
		if len(unreadLevel.postsWith(intakeLinePrefix)) != 1 || !unreadLevel.state().Triage.LineOwed {
			t.Errorf("posts %+v, line owed %t; want the intake line and a line owed",
				unreadLevel.posts, unreadLevel.state().Triage.LineOwed)
		}

		unreadLevel.d.deps.Intake.Level = readLevel
		unreadLevel.tick(minute(1), false)

		if lines := unreadLevel.postsWith(triageLinePrefix); len(lines) != 1 || !lists(lines[0], "fresh") {
			t.Errorf("triage lines = %+v; want the owed line, listing fresh", lines)
		}
	})

	t.Run("WithAutoOnTheSkipFlagAndTheFeatureLabelLeaveANoteOutAndEnhancementNotesComeIn", func(t *testing.T) {
		t.Parallel()
		h := started(t, AutonomyOn)
		filed := minute(0).Add(30 * time.Second)
		skipped := immediate(bugNoteAt("skipped", "B1", filed))
		skipped.TriageSkip = "needs the operator"
		enhancement := immediate(bugNoteAt("enhancement-note", "B2", filed))
		enhancement.Labels = []string{"enhancement"}
		feature := immediate(bugNoteAt("feature-note", "B3", filed))
		feature.Labels = []string{"feature"}
		goalFeature := feature
		goalFeature.Slug, goalFeature.Handle, goalFeature.GoalApproved = "wanted-note", "B8", true
		orchStudy := immediate(bugNoteAt("orch-study", "B4", filed))
		orchStudy.Labels = []string{"research"}
		orchStudy.Triage.Types = []string{"research"}
		operatorStudy := orchStudy
		operatorStudy.Slug, operatorStudy.Handle = "operator-study", "B5"
		operatorStudy.Cells.Overrides = map[stopclass.Cell]stopclass.Override{
			{Action: stopclass.ActionResearchNote, Level: stopclass.LevelOn}: {Verdict: stopclass.VerdictOperator},
		}
		decision := immediate(bugNoteAt("decision-note", "B6", filed))
		decision.Title = "Decision for x: keep it narrow"
		titled := immediate(bugNoteAt("titled-note", "B7", filed))
		titled.Title = "Fix for x: keep it narrow"
		later := immediate(bugNoteAt("later-note", "B9", filed))
		later.GoalApproved, later.WaitsForGoal = true, true
		goalStudy := orchStudy
		goalStudy.Slug, goalStudy.Handle, goalStudy.GoalApproved = "goal-study", "B10", true
		login := immediate(bugNoteAt("login-note", "B11", filed))
		login.GoalApproved, login.UserStep = true, true
		setup := immediate(bugNoteAt("setup-note", "B12", filed))
		setup.GoalApproved, setup.SetupStep, setup.SetupDue = true, true, true
		h.notes = []NoteView{skipped, enhancement, feature, goalFeature, orchStudy, operatorStudy, decision, titled, later, goalStudy, login, setup}
		var notices []string
		h.d.deps.Notice = func(_ context.Context, line string) error {
			notices = append(notices, line)
			return nil
		}

		h.tick(minute(1), false)
		h.tick(minute(2), false)

		if len(notices) != 1 || !strings.Contains(notices[0], "`setup-note`") {
			t.Errorf("notices = %q; want one, naming setup-note", notices)
		}

		lines := h.postsWith(triageLinePrefix)
		if len(lines) != 1 || lists(lines[0], "skipped") || !lists(lines[0], "enhancement-note") || lists(lines[0], "feature-note") ||
			!lists(lines[0], "wanted-note") || lists(lines[0], "orch-study") || !lists(lines[0], "operator-study") || lists(lines[0], "decision-note") || !lists(lines[0], "titled-note") || lists(lines[0], "later-note") ||
			!lists(lines[0], "goal-study") || lists(lines[0], "login-note") || lists(lines[0], "setup-note") {
			t.Errorf("triage lines = %+v; want one listing enhancement-note, wanted-note, operator-study, titled-note and goal-study, "+
				"and none of skipped, feature-note, orch-study, decision-note, later-note, login-note and setup-note", lines)
		}

		// A listed note that was then marked as one that can wait is listed anew once it is marked as needed.
		goalFeature.WaitsForGoal = true
		h.notes = []NoteView{goalFeature}
		h.tick(minute(3), false)
		goalFeature.WaitsForGoal = false
		h.notes = []NoteView{goalFeature}
		h.tick(minute(4), false)
		if lines := h.postsWith(triageLinePrefix); len(lines) != 2 || !lists(lines[1], "wanted-note") {
			t.Errorf("triage lines = %+v; want a second one listing wanted-note", lines)
		}
	})

	t.Run("WithAutoOffTheSkipFlagIsIgnoredAndEnhancementNotesStayOut", func(t *testing.T) {
		t.Parallel()
		h := started(t, AutonomyOff)
		filed := minute(0).Add(30 * time.Second)
		skipped := immediate(bugNoteAt("skipped", "B1", filed))
		skipped.TriageSkip = "needs the operator"
		skipped.Level = AutonomyOff
		enhancement := immediate(bugNoteAt("enhancement-note", "B2", filed))
		enhancement.Labels = []string{"enhancement"}
		enhancement.Level = AutonomyOff
		h.notes = []NoteView{skipped, enhancement}

		h.tick(minute(1), false)

		lines := h.postsWith(triageLinePrefix)
		if len(lines) != 1 || !lists(lines[0], "skipped") || lists(lines[0], "enhancement-note") {
			t.Errorf("triage lines = %+v; want one listing skipped and not enhancement-note", lines)
		}

		// A note that can wait for its goal is fresh once it is marked as needed, also where the module does not take it.
		later := immediate(bugNoteAt("later-note", "B3", filed))
		later.Level = AutonomyOff
		later.GoalApproved, later.WaitsForGoal = true, true
		h.notes = []NoteView{later}
		h.tick(minute(2), false)
		later.WaitsForGoal = false
		h.notes = []NoteView{later}
		h.tick(minute(3), false)
		if lines := h.postsWith(triageLinePrefix); len(lines) != 2 || !lists(lines[1], "later-note") {
			t.Errorf("triage lines = %+v; want a second one listing later-note", lines)
		}
	})

	t.Run("OneLinePerLevelEachAskingItsOwn", func(t *testing.T) {
		t.Parallel()
		h := started(t, AutonomyOff)
		h.wireTriageModule()
		filed := minute(0).Add(30 * time.Second)
		atOff := immediate(bugNoteAt("at-off", "B2", filed))
		atOff.Level = AutonomyOff
		atOn := immediate(bugNoteAt("at-on", "B1", filed))
		atOn.ModuleLabels, atOn.ModuleWaits = []string{"board"}, []string{"running-task"}
		sameModule := immediate(bugNoteAt("same-module", "B3", filed.Add(time.Second)))
		sameModule.ModuleLabels = []string{"board"}
		h.notes = []NoteView{sameModule, atOn, atOff}

		h.tick(minute(1), false)

		byLevel := map[AutonomyLevel]intakePost{}
		for _, post := range h.handedTriage() {
			byLevel[post.level] = post
		}
		on, off := byLevel[AutonomyOn], byLevel[AutonomyOff]
		if len(byLevel) != 2 || !lists(on, "at-on") || !lists(on, "same-module") || lists(on, "at-off") ||
			!strings.Contains(on.line, releaseAsk) || !strings.Contains(on.line, "`at-on` (board) 0m old new, waits on `running-task`; ") ||
			!strings.HasSuffix(on.line, "`same-module` (board) 0m old new, waits on the task made from `at-on`") ||
			!lists(off, "at-off") || lists(off, "at-on") || !strings.Contains(off.line, "propose") {
			t.Errorf("triage lines by level = %+v; want an on line releasing at-on and same-module with their waits, and an off line proposing at-off", byLevel)
		}
	})

	t.Run("AReleaseDraftReadingAtOperatorKeepsTheDraftOffer", func(t *testing.T) {
		t.Parallel()
		free := immediate(bugNoteAt("free", "B2", minute(0).Add(30*time.Second)))
		free.ModuleLabels, free.ModuleWaits = []string{"board"}, []string{"running-task"}
		held := free
		held.Slug, held.Handle = "held", "B1"
		held.Cells.Overrides = map[stopclass.Cell]stopclass.Override{
			{Action: stopclass.ActionReleaseDraft, Level: stopclass.LevelOn}: {Verdict: stopclass.VerdictOperator},
		}
		bundledAtOff := free
		bundledAtOff.BundledFixesReading = &stopclass.Reading{Level: stopclass.LevelOff, Read: true}
		otherBundledAtOff := bundledAtOff
		otherBundledAtOff.Slug, otherBundledAtOff.Handle = "other", "B3"

		tests := []struct {
			name     string
			notes    []NoteView
			releases bool
		}{
			{"OneNoteOfTheLineHeld", []NoteView{held, free}, false},
			{"BundledFixesProjectWithAutoOff", []NoteView{bundledAtOff, otherBundledAtOff}, false},
			{"LoneNoteNeverBundles", []NoteView{bundledAtOff}, true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := started(t, AutonomyOff)
				h.wireTriageModule()
				h.notes = tt.notes

				h.tick(minute(1), false)

				lines := h.handedTriage()
				const draftAsk = "releasing none, since each comes back as the autonomy module's draft offer"
				if len(lines) != 1 || strings.Contains(lines[0].line, releaseAsk) != tt.releases ||
					strings.Contains(lines[0].line, draftAsk) == tt.releases || strings.Contains(lines[0].line, "waits on") != tt.releases {
					t.Errorf("triage lines = %+v; want one line that asks for the release and names waits: %t, and for drafts alone otherwise", lines, tt.releases)
				}
			})
		}
	})

	t.Run("AFailedPostKeepsTheFlagAndTheNoteFresh", func(t *testing.T) {
		t.Parallel()
		h := started(t, AutonomyOn)
		h.startAgent(minute(0))
		h.writeReport("#5 closed noise\ndone\n")
		filed := minute(0).Add(30 * time.Second)
		atOff := bugNoteAt("at-off", "B2", filed)
		atOff.Level = AutonomyOff
		h.notes = []NoteView{bugNoteAt("at-on", "B1", filed), atOff}
		h.failLevel = AutonomyOff

		h.tick(minute(1), false)

		memory := h.state().Triage
		if lines := h.postsWith(triageLinePrefix); len(lines) != 1 || lines[0].level != AutonomyOn ||
			!memory.LineOwed || !reflect.DeepEqual(memory.Seen, []string{"at-on"}) {
			t.Fatalf("after the failed off post: triage lines %+v, owed %t, seen %v; want the on line alone, owed, [at-on]",
				h.postsWith(triageLinePrefix), memory.LineOwed, memory.Seen)
		}
		h.failLevel = ""
		h.tick(minute(2), false)

		memory = h.state().Triage
		lines := h.postsWith(triageLinePrefix)
		if len(lines) != 2 || lines[1].level != AutonomyOff || !lists(lines[1], "at-off") || memory.LineOwed || len(memory.Seen) != 2 {
			t.Errorf("after the retry: triage lines %+v, owed %t, seen %v; want the off line posted, the flag cleared, both seen",
				lines, memory.LineOwed, memory.Seen)
		}
	})

	t.Run("AnUnreadChainIsNeitherListedNorHeld", func(t *testing.T) {
		t.Parallel()
		h := started(t, AutonomyOff)
		flaky := immediate(bugNoteAt("flaky", "B1", minute(0).Add(30*time.Second)))
		unread := flaky
		unread.ChainUnread = true
		h.notes = []NoteView{unread}

		h.tick(minute(1), false)
		if memory := h.state().Triage; len(h.posts) != 0 || len(memory.Held) != 0 {
			t.Fatalf("the chain unread: posts %+v and held %v; want none", h.posts, memory.Held)
		}
		h.notes = []NoteView{flaky}
		h.tick(minute(2), false)

		if lines := h.postsWith(triageLinePrefix); len(lines) != 1 || !lists(lines[0], "flaky") {
			t.Errorf("triage lines = %+v; want one listing flaky, since the unread tick held nothing", lines)
		}

		batch := bugNoteAt("batch-flaky", "B2", minute(2).Add(30*time.Second))
		h.notes = []NoteView{flaky, batch}
		h.tick(minute(3), false)
		unreadBatch := batch
		unreadBatch.ChainUnread = true
		h.notes = []NoteView{flaky, unreadBatch}
		h.tick(minute(4), false)
		h.notes = []NoteView{flaky, batch}
		h.tick(minute(5), false)
		h.tick(minute(64), false)

		lines := h.postsWith(triageLinePrefix)
		if memory := h.state().Triage; len(lines) != 2 || !lists(lines[1], "batch-flaky") || len(memory.Held) != 0 {
			t.Errorf("triage lines %+v and held %v; want batch-flaky listed once its minutes passed and nothing held", lines, memory.Held)
		}
	})

	t.Run("ANoteFirstReadAfterATickDatedLaterThanItsCreationIsFresh", func(t *testing.T) {
		t.Parallel()
		h := started(t, AutonomyOff)
		h.tick(minute(10), false)
		h.notes = []NoteView{immediate(bugNoteAt("fetched", "B1", minute(5)))}

		h.tick(minute(11), false)

		if lines := h.postsWith(triageLinePrefix); len(lines) != 1 || !lists(lines[0], "fetched") {
			t.Errorf("triage lines = %+v; want one listing fetched", lines)
		}
	})
}

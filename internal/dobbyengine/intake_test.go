// intake_test.go pins the prime's dobby's issue intake and every dobby's triage over a temp state record.
// The intake agent runs through a real shuttle runner over the shuttlefake kit's engine and reed;
// the listing, the board's notes and the orch's mail are stand-ins.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// intakeKitEngine is the engine name the test runner registers its fake engine under.
const intakeKitEngine = "claude"

// intakePost is one line the dobby posted to the orch, with the autonomy it was stamped with.
type intakePost struct {
	line  string
	level AutonomyLevel
}

// intakeHarness drives the prime's dobby's intake step and triage step over a temp state record and a fake shuttle.
type intakeHarness struct {
	t       *testing.T
	d       *daemon
	shuttle *intakeagent.Shuttle
	engine  *shuttlefake.Engine
	reed    *shuttlefake.Reed
	cfg     Config
	level   AutonomyLevel
	cells   AutonomyCells
	// issues is what the listing answers, and listings counts the listings read.
	issues   []intakeagent.ListedIssue
	listings int
	// notes are the open notes of the board, whatever beam they belong to.
	notes []NoteView
	// entries maps each board entry other than the notes to when it was created.
	entries map[string]time.Time
	// recorded maps each issue number the board's entries record to their slugs.
	recorded map[int][]string
	posts    []intakePost
	// failPosts is how many of the next posts fail, recording nothing.
	failPosts int
	// orchDown makes every post fail, as when the dobby's own orch is not live.
	orchDown bool
	// failLevel makes every post stamped with it fail, while it is set.
	failLevel AutonomyLevel
	now       time.Time
}

func newIntakeHarness(t *testing.T, intervalMin int) *intakeHarness {
	t.Helper()
	engine := &shuttlefake.Engine{}
	reed := &shuttlefake.Reed{Shortname: "ly"}
	engines := shuttleengine.NewEngineSet(intakeKitEngine, map[string]shuttleengine.Engine{intakeKitEngine: engine})
	runDir := t.TempDir()
	runner := shuttleengine.NewRunner(reed, engines, runDir, runDir,
		shuttleengine.Config{RunDir: t.TempDir(), RunTimeoutMin: 60, StartupTimeoutS: 30, Agents: shuttlefake.Agents(t)})
	h := &intakeHarness{
		t: t, shuttle: intakeagent.NewShuttle(runner, reed), engine: engine, reed: reed,
		cfg:     Config{IntakeIntervalMin: intervalMin, TriageWaitH: 24},
		entries: map[string]time.Time{},
	}
	stencils := filepath.Join(t.TempDir(), "stencils")
	stencilkit.SeedInto(t, stencils)
	root := t.TempDir()
	h.d = h.daemonOver(Geometry{
		WorktreeName:  "prime",
		StatePath:     filepath.Join(root, StateFileName),
		IntakeRecord:  filepath.Join(root, "intake.json"),
		IntakeReports: filepath.Join(root, "intake"),
	}, stencils)
	return h
}

// post records a line the dobby posts, or fails it as the harness is told to.
func (h *intakeHarness) post(line string, level AutonomyLevel) error {
	switch {
	case h.orchDown:
		return errors.New("the orch is not live")
	case h.failLevel == level:
		return errors.New("post refused at " + string(level))
	case h.failPosts > 0:
		h.failPosts--
		return errors.New("post refused")
	}
	h.posts = append(h.posts, intakePost{line: line, level: level})
	return nil
}

// daemonOver builds a prime's dobby over geom, as a restarted dobby would build one over the same record.
func (h *intakeHarness) daemonOver(geom Geometry, stencils string) *daemon {
	return &daemon{
		geom:  geom,
		probe: 30 * time.Second,
		deps: Deps{
			Now:         func() time.Time { return h.now },
			LoadConfig:  func() (Config, error) { return h.cfg, nil },
			StencilsDir: stencils,
			NearestOrch: func() (string, error) { return "ly:orch", nil },
			Log:         func(string, string, bool) {},
			Intake: IntakeDeps{
				Level: func() (AutonomyLevel, error) { return h.level, nil },
				Cells: func() AutonomyCells { return h.cells },
				List: func() ([]intakeagent.ListedIssue, error) {
					h.listings++
					return slices.Clone(h.issues), nil
				},
				EntriesCreated: func() (map[string]time.Time, error) {
					created := map[string]time.Time{}
					for slug, at := range h.entries {
						created[slug] = at
					}
					for _, note := range h.notes {
						created[note.Slug] = note.Created
					}
					return created, nil
				},
				RecordedIssues: func() (map[int][]string, error) { return h.recorded, nil },
				Post: func(_ context.Context, line string, level AutonomyLevel) error {
					return h.post(line, level)
				},
				Shuttle: h.shuttle,
				Model:   shuttleengine.ModelChoice{Engine: intakeKitEngine, Model: "sonnet"},
			},
			Triage: TriageDeps{
				Notes: func() ([]NoteView, error) { return slices.Clone(h.notes), nil },
				Level: func() (AutonomyLevel, error) { return h.level, nil },
				Cells: func() AutonomyCells { return h.cells },
				Post: func(_ context.Context, line string, level AutonomyLevel) error {
					return h.post(line, level)
				},
			},
		},
	}
}

// restart replaces the daemon with a fresh one over the same record, as a dobby started again after an outage.
func (h *intakeHarness) restart() {
	h.d = h.daemonOver(h.d.geom, h.d.deps.StencilsDir)
}

// tick runs the intake step, then the triage step, at at, and records the tick; it is a probe tick when probe is set.
func (h *intakeHarness) tick(at time.Time, probe bool) {
	h.t.Helper()
	h.now = at
	h.d.probeDue = probe
	if err := h.d.intakeStep(context.Background(), at, true); err != nil {
		h.t.Fatalf("intakeStep(%s) = %v; want nil", at.Format(time.TimeOnly), err)
	}
	recorded, err := h.d.triageStep(context.Background(), at)
	if err != nil {
		h.t.Fatalf("triageStep(%s) = %v; want nil", at.Format(time.TimeOnly), err)
	}
	if err := h.d.recordTriageTick(recorded); err != nil {
		h.t.Fatalf("recordTriageTick(%s) = %v; want nil", at.Format(time.TimeOnly), err)
	}
}

func (h *intakeHarness) state() State {
	h.t.Helper()
	current, _, err := ReadState(h.d.geom.StatePath)
	if err != nil {
		h.t.Fatalf("ReadState() = %v; want nil", err)
	}
	return current
}

// record reads the intake record, failing the test when none stands.
func (h *intakeHarness) record() intakeagent.Record {
	h.t.Helper()
	record, found, err := intakeagent.ReadRecord(h.d.geom.IntakeRecord)
	if err != nil || !found {
		h.t.Fatalf("ReadRecord() = %v, %v; want a record", found, err)
	}
	return record
}

// startAgent starts an intake agent over issue #5 at at, as the operator's verb would.
func (h *intakeHarness) startAgent(at time.Time) {
	h.t.Helper()
	_, err := intakeagent.Start(h.shuttle, intakeagent.StartRequest{
		RecordPath: h.d.geom.IntakeRecord, ReportDir: h.d.geom.IntakeReports, StencilsDir: h.d.deps.StencilsDir,
		Parent: "ly:orch", Model: h.d.deps.Intake.Model, Starter: "operator",
		Issues: []intakeagent.ListedIssue{{Number: 5}}, Now: at,
	})
	if err != nil {
		h.t.Fatalf("Start() = %v; want nil", err)
	}
}

// writeReport writes the report of the agent of record.
func (h *intakeHarness) writeReport(text string) {
	h.t.Helper()
	path := h.record().ReportPath
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		h.t.Fatalf("WriteFile(%s) = %v; want nil", path, err)
	}
}

// postsWith returns the lines posted that open with prefix.
func (h *intakeHarness) postsWith(prefix string) []intakePost {
	var matching []intakePost
	for _, post := range h.posts {
		if strings.HasPrefix(post.line, prefix) {
			matching = append(matching, post)
		}
	}
	return matching
}

// bugNoteAt returns a covered note of the prime's own beam at full, created at, with the batch cadence and type bug.
func bugNoteAt(slug, handle string, at time.Time) NoteView {
	return NoteView{
		Slug: slug, Handle: handle, Created: at, Labels: []string{"bug", "board"}, Level: AutonomyFull,
		Triage: TriageSetting{Cadence: beamsetting.TriageCadenceBatch, Types: []string{"bug"}, QuietMin: 5, BatchMin: 60, BatchCount: 10},
	}
}

var intakeStart = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

// TestIntakeStep_UnderFull pins the prime's dobby under full autonomy.
// The listing holds one trusted issue and one an outsider commented on.
// The agent starts over both, and no second agent starts inside the interval.
// A report ending done yields one intake line.
// It names what the report's lines say, and the outsider's issue as waiting for vetting.
// It leaves out a second outsider's issue that the board records by the time the agent concludes.
// A failed issue stays out of later listings.
// A line that fails to post leaves the record standing and is posted again on the next tick.
// A later listing with no trusted issue starts no agent.
// It posts a line for a waiting issue no line has named, and none for one a line has.
func TestIntakeStep_UnderFull(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	h := newIntakeHarness(t, 60)
	h.level = AutonomyFull
	h.issues = []intakeagent.ListedIssue{{Number: 1}, {Number: 2, Untrusted: true}, {Number: 7, Untrusted: true}}
	h.entries["older-entry"] = intakeStart.Add(-time.Hour)
	h.entries["old-label"] = intakeStart.Add(-2 * time.Hour)
	h.entries["waiting"] = intakeStart.Add(-2 * time.Hour)

	h.tick(intakeStart, true)

	if got, want := h.record().Issues, h.issues; !reflect.DeepEqual(got, want) {
		t.Errorf("started agent's issues = %+v; want %+v", got, want)
	}

	h.writeReport("#1 new-bug bug old-label\n#2 waiting\n#3 closed already fixed\n#4 `failed` close refused\n#5 older-entry dobby\nnotes on the run\ndone\n")
	h.entries["new-bug"] = intakeStart.Add(30 * time.Second)
	h.recorded = map[int][]string{7: {"vetted-note"}}
	h.issues = []intakeagent.ListedIssue{{Number: 2, Untrusted: true}}

	h.failPosts = 1
	h.tick(intakeStart.Add(time.Minute), false)

	h.record()
	if len(h.posts) != 0 {
		t.Errorf("after a failed post: posts %+v; want none", h.posts)
	}

	h.tick(intakeStart.Add(90*time.Second), false)

	intake := h.postsWith(intakeLinePrefix)
	wantTail := "notes filed: `new-bug`; folded into: `older-entry`; issues closed: #3; " +
		"waiting for the operator's vetting, left open on GitHub and off the board: #2; failed: #4 `failed` close refused"
	if len(intake) != 1 || !strings.HasSuffix(intake[0].line, wantTail) || intake[0].level != AutonomyFull {
		t.Errorf("intake lines = %+v; want one ending %q, stamped full", intake, wantTail)
	}
	if failed := h.state().Intake.Failed; !reflect.DeepEqual(failed, []int{4}) {
		t.Errorf("failed issues = %v; want [4]", failed)
	}
	if _, found, _ := intakeagent.ReadRecord(h.d.geom.IntakeRecord); found {
		t.Errorf("the intake record stands after the conclusion; want it cleared")
	}

	h.tick(intakeStart.Add(2*time.Minute), true)
	if h.listings != 1 || h.engine.PrepareCalls != 1 || len(h.posts) != 1 {
		t.Errorf("inside the interval: %d listings, %d agents, %d posts; want 1, 1 and 1", h.listings, h.engine.PrepareCalls, len(h.posts))
	}

	h.issues = []intakeagent.ListedIssue{{Number: 2, Untrusted: true}, {Number: 4}}
	h.tick(intakeStart.Add(25*time.Hour), true)

	if h.listings != 2 || h.engine.PrepareCalls != 1 {
		t.Errorf("after the interval: %d listings, %d agents; want 2 and 1, since the listing holds no trusted issue and the failed one stays out", h.listings, h.engine.PrepareCalls)
	}
	if lines := h.postsWith(intakeLinePrefix); len(lines) != 1 {
		t.Errorf("intake lines = %+v; want no second line, since the first named #2", lines)
	}

	h.issues = []intakeagent.ListedIssue{{Number: 2, Untrusted: true}, {Number: 6, Untrusted: true}}
	h.failPosts = 1
	h.tick(intakeStart.Add(27*time.Hour), true)
	h.tick(intakeStart.Add(29*time.Hour), true)
	h.tick(intakeStart.Add(31*time.Hour), true)

	lines := h.postsWith(intakeLinePrefix)
	wantLine := intakeLinePrefix + "waiting for the operator's vetting, left open on GitHub and off the board: #6"
	if len(lines) != 2 || lines[1].line != wantLine || lines[1].level != AutonomyFull || h.engine.PrepareCalls != 1 {
		t.Errorf("intake lines = %+v, %d agents; want one more line, %q, after its failed post, and no further agent", lines, h.engine.PrepareCalls, wantLine)
	}
	if waiting := h.state().Intake.Waiting; !reflect.DeepEqual(waiting, []int{2, 6}) {
		t.Errorf("waiting issues = %v; want [2 6]", waiting)
	}
}

// TestIntakeStep_WhereTheModuleDoesNotTakeTheRowConcludesOnly pins that no listing runs without the module's intake.
// That is at halts, and at full under an operator override of the intake row's cell.
// An agent the verb started is still concluded:
// on its finished report, and with no report once its strand has ended.
func TestIntakeStep_WhereTheModuleDoesNotTakeTheRowConcludesOnly(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		level AutonomyLevel
		cells AutonomyCells
	}{
		{name: "AtHalts", level: AutonomyHalts},
		{name: "AtFullWithTheRowOverriddenToOperator", level: AutonomyFull, cells: AutonomyCells{
			Overrides: map[stopclass.Cell]stopclass.Override{
				{Action: stopclass.ActionIntake, Level: stopclass.LevelFull}: {Verdict: stopclass.VerdictOperator},
			},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newIntakeHarness(t, 60)
			h.level, h.cells = tt.level, tt.cells

			h.startAgent(intakeStart)
			h.writeReport("#5 closed noise\ndone\n")
			h.tick(intakeStart.Add(time.Minute), true)
			h.startAgent(intakeStart.Add(90 * time.Second))
			h.reed.Strands = nil
			h.tick(intakeStart.Add(2*time.Minute), true)

			intake := h.postsWith(intakeLinePrefix)
			if len(intake) != 2 || !strings.Contains(intake[0].line, "issues closed: #5") ||
				!strings.Contains(intake[1].line, "no finished report") || !strings.Contains(intake[1].line, intakeStartVerb) {
				t.Errorf("intake lines = %+v; want the closed issue, then the unfinished agent and its way forward", intake)
			}
			if h.listings != 0 {
				t.Errorf("%d listings; want none", h.listings)
			}
			if _, found, _ := intakeagent.ReadRecord(h.d.geom.IntakeRecord); found {
				t.Errorf("the intake record stands after the conclusions; want it cleared")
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

// TestTriageStep_ListsCoveredNotesByCadenceAndLevel pins the triage of covered notes under the dobby's own beam:
// which notes it lists, when a line goes, which notes it holds, and the line each level gets.
// Each case walks one dobby through ticks, with the dobby itself at halts unless it says otherwise.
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
		h := started(t, AutonomyHalts)
		filed := minute(0).Add(30 * time.Second)
		elsewhere := immediate(bugNoteAt("elsewhere", "B2", filed))
		elsewhere.ParentBeam = "bm-other"
		wrongType := immediate(bugNoteAt("wrong-type", "B3", filed))
		wrongType.Labels = []string{"docs"}
		cadenceOff := bugNoteAt("cadence-off", "B4", filed)
		cadenceOff.Triage.Cadence = beamsetting.TriageCadenceOff
		h.notes = []NoteView{immediate(bugNoteAt("mine", "B1", filed)), elsewhere, wrongType, cadenceOff}

		h.tick(minute(1), false)

		lines := h.postsWith(triageLinePrefix)
		if len(lines) != 1 || !lists(lines[0], "mine") || lines[0].level != AutonomyFull {
			t.Fatalf("triage lines = %+v; want one listing mine, stamped full", lines)
		}
		for _, slug := range []string{"elsewhere", "wrong-type", "cadence-off"} {
			if lists(lines[0], slug) {
				t.Errorf("triage line %q lists %s; want it left out", lines[0].line, slug)
			}
		}
	})

	t.Run("OrchDownPostsNothingAndALaterTickListsOnce", func(t *testing.T) {
		t.Parallel()
		h := started(t, AutonomyHalts)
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
		h := started(t, AutonomyHalts)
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
		h := started(t, AutonomyHalts)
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
		h := started(t, AutonomyHalts)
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
		h := started(t, AutonomyHalts)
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
		h := started(t, AutonomyHalts)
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
		h := started(t, AutonomyHalts)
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
		h.level = AutonomyHalts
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
	})

	t.Run("ANoteFiledWhileItsCadenceWasOffIsHeld", func(t *testing.T) {
		t.Parallel()
		h := started(t, AutonomyHalts)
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
		h := started(t, AutonomyHalts)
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
		h.level = AutonomyHalts
		if err := os.WriteFile(h.d.geom.StatePath, []byte(oldTriageRecord), 0o644); err != nil {
			t.Fatalf("WriteFile(state record) = %v; want nil", err)
		}
		if last := h.state().Triage.LastTick; last == nil || last.Level != AutonomyHalts {
			t.Fatalf("the old record's last tick = %+v; want one at level halts, read through the alias reader", last)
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
		withNote := started(t, AutonomyHalts)
		withNote.startAgent(minute(0))
		withNote.writeReport("#5 closed noise\ndone\n")
		halted := bugNoteAt("fresh", "B1", minute(0).Add(30*time.Second))
		halted.Level = AutonomyHalts
		withNote.notes = []NoteView{halted}

		withNote.tick(minute(1), false)

		lines := withNote.postsWith(triageLinePrefix)
		if len(withNote.postsWith(intakeLinePrefix)) != 1 || len(lines) != 1 || !lists(lines[0], "fresh") ||
			lines[0].level != AutonomyHalts || !strings.Contains(lines[0].line, "propose") {
			t.Errorf("posts %+v; want the intake line and one triage line proposing fresh, stamped halts", withNote.posts)
		}

		noNote := started(t, AutonomyHalts)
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
	})

	t.Run("AtFullTheSkipFlagAndTheFeatureLabelLeaveANoteOutAndEnhancementNotesComeIn", func(t *testing.T) {
		t.Parallel()
		h := started(t, AutonomyFull)
		filed := minute(0).Add(30 * time.Second)
		skipped := immediate(bugNoteAt("skipped", "B1", filed))
		skipped.TriageSkip = "needs the operator"
		enhancement := immediate(bugNoteAt("enhancement-note", "B2", filed))
		enhancement.Labels = []string{"enhancement"}
		feature := immediate(bugNoteAt("feature-note", "B3", filed))
		feature.Labels = []string{"feature"}
		orchStudy := immediate(bugNoteAt("orch-study", "B4", filed))
		orchStudy.Labels = []string{"research"}
		orchStudy.Triage.Types = []string{"research"}
		operatorStudy := orchStudy
		operatorStudy.Slug, operatorStudy.Handle = "operator-study", "B5"
		operatorStudy.Cells.Overrides = map[stopclass.Cell]stopclass.Override{
			{Action: stopclass.ActionResearchNote, Level: stopclass.LevelFull}: {Verdict: stopclass.VerdictOperator},
		}
		h.notes = []NoteView{skipped, enhancement, feature, orchStudy, operatorStudy}

		h.tick(minute(1), false)

		lines := h.postsWith(triageLinePrefix)
		if len(lines) != 1 || lists(lines[0], "skipped") || !lists(lines[0], "enhancement-note") || lists(lines[0], "feature-note") ||
			lists(lines[0], "orch-study") || !lists(lines[0], "operator-study") {
			t.Errorf("triage lines = %+v; want one listing enhancement-note and operator-study, and none of skipped, feature-note and orch-study", lines)
		}
	})

	t.Run("BelowFullTheSkipFlagIsIgnoredAndEnhancementNotesStayOut", func(t *testing.T) {
		t.Parallel()
		h := started(t, AutonomyHalts)
		filed := minute(0).Add(30 * time.Second)
		skipped := immediate(bugNoteAt("skipped", "B1", filed))
		skipped.TriageSkip = "needs the operator"
		skipped.Level = AutonomyHalts
		enhancement := immediate(bugNoteAt("enhancement-note", "B2", filed))
		enhancement.Labels = []string{"enhancement"}
		enhancement.Level = AutonomyHalts
		h.notes = []NoteView{skipped, enhancement}

		h.tick(minute(1), false)

		lines := h.postsWith(triageLinePrefix)
		if len(lines) != 1 || !lists(lines[0], "skipped") || lists(lines[0], "enhancement-note") {
			t.Errorf("triage lines = %+v; want one listing skipped and not enhancement-note", lines)
		}
	})

	t.Run("OneLinePerLevelEachAskingItsOwn", func(t *testing.T) {
		t.Parallel()
		h := started(t, AutonomyHalts)
		filed := minute(0).Add(30 * time.Second)
		atHalts := immediate(bugNoteAt("at-halts", "B2", filed))
		atHalts.Level = AutonomyHalts
		atFull := immediate(bugNoteAt("at-full", "B1", filed))
		atFull.ModuleLabels, atFull.ModuleWaits = []string{"board"}, []string{"running-task"}
		sameModule := immediate(bugNoteAt("same-module", "B3", filed.Add(time.Second)))
		sameModule.ModuleLabels = []string{"board"}
		h.notes = []NoteView{sameModule, atFull, atHalts}

		h.tick(minute(1), false)

		byLevel := map[AutonomyLevel]intakePost{}
		for _, post := range h.postsWith(triageLinePrefix) {
			byLevel[post.level] = post
		}
		full, halts := byLevel[AutonomyFull], byLevel[AutonomyHalts]
		if len(byLevel) != 2 || !lists(full, "at-full") || !lists(full, "same-module") || lists(full, "at-halts") ||
			!strings.Contains(full.line, releaseAsk) || !strings.Contains(full.line, "`at-full` (board) 0m old new, waits on `running-task`; ") ||
			!strings.HasSuffix(full.line, "`same-module` (board) 0m old new, waits on the task made from `at-full`") ||
			!lists(halts, "at-halts") || lists(halts, "at-full") || !strings.Contains(halts.line, "propose") {
			t.Errorf("triage lines by level = %+v; want a full line releasing at-full and same-module with their waits, and a halts line proposing at-halts", byLevel)
		}
	})

	t.Run("AReleaseDraftReadingAtOperatorKeepsTheDraftOffer", func(t *testing.T) {
		t.Parallel()
		free := immediate(bugNoteAt("free", "B2", minute(0).Add(30*time.Second)))
		free.ModuleLabels, free.ModuleWaits = []string{"board"}, []string{"running-task"}
		held := free
		held.Slug, held.Handle = "held", "B1"
		held.Cells.Overrides = map[stopclass.Cell]stopclass.Override{
			{Action: stopclass.ActionReleaseDraft, Level: stopclass.LevelFull}: {Verdict: stopclass.VerdictOperator},
		}
		bundledAtHalts := free
		bundledAtHalts.BundledFixesReading = &stopclass.Reading{Level: stopclass.LevelHalts, Read: true}
		otherBundledAtHalts := bundledAtHalts
		otherBundledAtHalts.Slug, otherBundledAtHalts.Handle = "other", "B3"

		tests := []struct {
			name     string
			notes    []NoteView
			releases bool
		}{
			{"OneNoteOfTheLineHeld", []NoteView{held, free}, false},
			{"BundledFixesProjectBelowFull", []NoteView{bundledAtHalts, otherBundledAtHalts}, false},
			{"LoneNoteNeverBundles", []NoteView{bundledAtHalts}, true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := started(t, AutonomyHalts)
				h.notes = tt.notes

				h.tick(minute(1), false)

				lines := h.postsWith(triageLinePrefix)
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
		h := started(t, AutonomyFull)
		h.startAgent(minute(0))
		h.writeReport("#5 closed noise\ndone\n")
		filed := minute(0).Add(30 * time.Second)
		atHalts := bugNoteAt("at-halts", "B2", filed)
		atHalts.Level = AutonomyHalts
		h.notes = []NoteView{bugNoteAt("at-full", "B1", filed), atHalts}
		h.failLevel = AutonomyHalts

		h.tick(minute(1), false)

		memory := h.state().Triage
		if lines := h.postsWith(triageLinePrefix); len(lines) != 1 || lines[0].level != AutonomyFull ||
			!memory.LineOwed || !reflect.DeepEqual(memory.Seen, []string{"at-full"}) {
			t.Fatalf("after the failed halts post: triage lines %+v, owed %t, seen %v; want the full line alone, owed, [at-full]",
				h.postsWith(triageLinePrefix), memory.LineOwed, memory.Seen)
		}
		h.failLevel = ""
		h.tick(minute(2), false)

		memory = h.state().Triage
		lines := h.postsWith(triageLinePrefix)
		if len(lines) != 2 || lines[1].level != AutonomyHalts || !lists(lines[1], "at-halts") || memory.LineOwed || len(memory.Seen) != 2 {
			t.Errorf("after the retry: triage lines %+v, owed %t, seen %v; want the halts line posted, the flag cleared, both seen",
				lines, memory.LineOwed, memory.Seen)
		}
	})

	t.Run("AnUnreadChainIsNeitherListedNorHeld", func(t *testing.T) {
		t.Parallel()
		h := started(t, AutonomyHalts)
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
		h := started(t, AutonomyHalts)
		h.tick(minute(10), false)
		h.notes = []NoteView{immediate(bugNoteAt("fetched", "B1", minute(5)))}

		h.tick(minute(11), false)

		if lines := h.postsWith(triageLinePrefix); len(lines) != 1 || !lists(lines[0], "fetched") {
			t.Errorf("triage lines = %+v; want one listing fetched", lines)
		}
	})
}

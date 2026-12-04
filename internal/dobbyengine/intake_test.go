// intake_test.go pins the prime's dobby's issue intake and bug-note triage over a temp state record.
// The intake agent runs through a real shuttle runner over the shuttlefake kit's engine and reed;
// the listing, the board's notes and the orch's mail are stand-ins.

package dobbyengine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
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

// intakeHarness drives the prime's dobby's intake step over a temp state record and a fake shuttle.
type intakeHarness struct {
	t       *testing.T
	d       *daemon
	shuttle *intakeagent.Shuttle
	engine  *shuttlefake.Engine
	reed    *shuttlefake.Reed
	cfg     Config
	level   AutonomyLevel
	// issues is what the listing answers, and listings counts the listings read.
	issues   []intakeagent.ListedIssue
	listings int
	notes    []NoteView
	// entries maps each board entry other than the notes to when it was created.
	entries map[string]time.Time
	posts   []intakePost
	// failPosts is how many of the next posts fail, recording nothing.
	failPosts int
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
				List: func() ([]intakeagent.ListedIssue, error) {
					h.listings++
					return slices.Clone(h.issues), nil
				},
				Notes: func() ([]NoteView, error) { return slices.Clone(h.notes), nil },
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
				Post: func(_ context.Context, line string, level AutonomyLevel) error {
					if h.failPosts > 0 {
						h.failPosts--
						return errors.New("post refused")
					}
					h.posts = append(h.posts, intakePost{line: line, level: level})
					return nil
				},
				Shuttle: h.shuttle,
				Model:   shuttleengine.ModelChoice{Engine: intakeKitEngine, Model: "sonnet"},
			},
		},
	}
}

// restart replaces the daemon with a fresh one over the same record, as a dobby started again after an outage.
func (h *intakeHarness) restart() {
	h.d = h.daemonOver(h.d.geom, h.d.deps.StencilsDir)
}

// tick runs the intake step at at, a probe tick when probe is set.
func (h *intakeHarness) tick(at time.Time, probe bool) {
	h.t.Helper()
	h.now = at
	h.d.probeDue = probe
	recorded, err := h.d.intakeStep(context.Background(), at, true)
	if err != nil {
		h.t.Fatalf("intakeStep(%s) = %v; want nil", at.Format(time.TimeOnly), err)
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

// bugNoteAt returns a bug note under a chain at full created at.
func bugNoteAt(slug, handle string, at time.Time) NoteView {
	return NoteView{Slug: slug, Handle: handle, Created: at, ModuleLabels: []string{"board"}, Level: AutonomyFull}
}

var intakeStart = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

// TestIntakeStep_UnderFull pins the prime's dobby under full autonomy.
// The listing holds one trusted issue and one an outsider commented on.
// The agent starts over the trusted issue alone, and no second agent starts inside the interval.
// A report ending done yields one intake line and a triage line listing the new bug note;
// the intake line names what the report's lines say, and a failed issue stays out of later listings.
// A line that fails to post leaves the record standing and is posted again on the next tick.
// A note held at the first triage, a marked note, a parked note and a note whose chain is below full are never listed,
// and a held note never comes due.
// A note past beam.triage_wait_h is listed due once.
func TestIntakeStep_UnderFull(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	h := newIntakeHarness(t, 60)
	h.level = AutonomyFull
	h.issues = []intakeagent.ListedIssue{{Number: 1}, {Number: 2, Untrusted: true}}
	h.notes = []NoteView{bugNoteAt("old-note", "B1", intakeStart.Add(-48*time.Hour))}
	h.entries["older-entry"] = intakeStart.Add(-time.Hour)
	h.entries["old-label"] = intakeStart.Add(-2 * time.Hour)

	h.tick(intakeStart, true)

	if got, want := h.record().Issues, []intakeagent.ListedIssue{{Number: 1}}; !reflect.DeepEqual(got, want) {
		t.Errorf("started agent's issues = %+v; want %+v", got, want)
	}
	if !strings.Contains(h.engine.LastPrompt, "- #1") || strings.Contains(h.engine.LastPrompt, "#2") {
		t.Errorf("prompt = %q; want it to list #1 alone", h.engine.LastPrompt)
	}

	h.writeReport("#1 new-bug bug old-label\n#3 closed already fixed\n#4 `failed` close refused\n#5 older-entry dobby\nnotes on the run\ndone\n")
	marked := bugNoteAt("marked-note", "B3", intakeStart.Add(40*time.Second))
	marked.OutsiderText = true
	below := bugNoteAt("below-note", "B4", intakeStart.Add(50*time.Second))
	below.Level = AutonomyOn
	parked := bugNoteAt("parked-note", "B5", intakeStart.Add(55*time.Second))
	parked.Parked = true
	h.notes = append(h.notes, bugNoteAt("new-bug", "B2", intakeStart.Add(30*time.Second)), marked, below, parked)
	h.issues = []intakeagent.ListedIssue{{Number: 2, Untrusted: true}}

	h.failPosts = 1
	h.tick(intakeStart.Add(time.Minute), false)

	h.record()
	if seen := h.state().Triage.Seen; len(seen) != 0 || len(h.posts) != 0 {
		t.Errorf("after a failed post: seen %v and posts %+v; want none", seen, h.posts)
	}

	h.tick(intakeStart.Add(90*time.Second), false)

	intake := h.postsWith(intakeLinePrefix)
	wantTail := "notes filed: `new-bug`; folded into: `older-entry`; issues closed: #3; failed: #4 `failed` close refused"
	if len(intake) != 1 || !strings.HasSuffix(intake[0].line, wantTail) || intake[0].level != AutonomyFull {
		t.Errorf("intake lines = %+v; want one ending %q, stamped full", intake, wantTail)
	}
	if failed := h.state().Intake.Failed; !reflect.DeepEqual(failed, []int{4}) {
		t.Errorf("failed issues = %v; want [4]", failed)
	}
	triage := h.postsWith(triageLinePrefix)
	if len(triage) != 1 || !strings.Contains(triage[0].line, "B2 `new-bug` (board)") || !strings.HasSuffix(triage[0].line, "new") || triage[0].level != AutonomyFull {
		t.Fatalf("triage lines = %+v; want one listing new-bug as new, stamped full", triage)
	}
	for _, slug := range []string{"old-note", "marked-note", "below-note", "parked-note"} {
		if strings.Contains(triage[0].line, slug) {
			t.Errorf("triage line %q lists %s; want it left out", triage[0].line, slug)
		}
	}
	if _, found, _ := intakeagent.ReadRecord(h.d.geom.IntakeRecord); found {
		t.Errorf("the intake record stands after the conclusion; want it cleared")
	}

	h.tick(intakeStart.Add(2*time.Minute), true)
	if h.listings != 1 || h.engine.PrepareCalls != 1 || len(h.posts) != 2 {
		t.Errorf("inside the interval: %d listings, %d agents, %d posts; want 1, 1 and 2", h.listings, h.engine.PrepareCalls, len(h.posts))
	}

	h.issues = []intakeagent.ListedIssue{{Number: 2, Untrusted: true}, {Number: 4}}
	h.tick(intakeStart.Add(25*time.Hour), true)
	h.tick(intakeStart.Add(25*time.Hour+time.Minute), true)

	due := h.postsWith(triageLinePrefix)[1:]
	if len(due) != 1 || !strings.Contains(due[0].line, "`new-bug` (board) 1d old due") || strings.Contains(due[0].line, "old-note") {
		t.Errorf("triage lines after the wait = %+v; want one listing new-bug due and never the held note", due)
	}
	if h.listings != 2 || h.engine.PrepareCalls != 1 {
		t.Errorf("after the interval: %d listings, %d agents; want 2 and 1, since the listing holds no trusted issue and the failed one stays out", h.listings, h.engine.PrepareCalls)
	}
}

// TestIntakeStep_HoldsWhatFullCannotVouchFor pins the held set across the prime's level and the dobby's outages.
// A bug note filed while the prime sat at true is held once the prime is back at full.
// An unlisted note filed under full before the dip is listed.
// A note filed while the dobby was down is held when the dobby restarts below full and the prime returns to full.
// It is also held when the dobby restarts at full, where only the gap rule holds it.
// A note whose level fails to read at one tick is not held at the next.
func TestIntakeStep_HoldsWhatFullCannotVouchFor(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	minute := func(n int) time.Time { return intakeStart.Add(time.Duration(n) * time.Minute) }

	t.Run("PrimeDip", func(t *testing.T) {
		t.Parallel()
		h := newIntakeHarness(t, 5)
		h.level = AutonomyFull
		h.tick(minute(0), true)
		h.notes = []NoteView{bugNoteAt("before-dip", "B1", minute(0).Add(30*time.Second))}
		h.tick(minute(1), false)
		h.level = AutonomyOn
		h.tick(minute(2), false)
		h.notes = append(h.notes, bugNoteAt("during-dip", "B2", minute(2).Add(30*time.Second)))
		h.tick(minute(3), false)
		h.level = AutonomyFull
		h.tick(minute(4), false)
		h.tick(minute(5), false)

		triage := h.postsWith(triageLinePrefix)
		if len(triage) != 1 || !strings.Contains(triage[0].line, "`before-dip`") || strings.Contains(triage[0].line, "during-dip") {
			t.Errorf("triage lines = %+v; want one listing before-dip and not during-dip", triage)
		}
		if held := h.state().Triage.Held; !reflect.DeepEqual(held, []string{"during-dip"}) {
			t.Errorf("held = %v; want [during-dip]", held)
		}
	})

	t.Run("OutageBelowFull", func(t *testing.T) {
		t.Parallel()
		h := newIntakeHarness(t, 5)
		h.level = AutonomyFull
		h.tick(minute(0), true)
		h.tick(minute(1), false)
		h.notes = []NoteView{bugNoteAt("while-down", "B1", minute(10))}
		h.level = AutonomyOn
		h.restart()
		h.tick(minute(30), false)
		h.level = AutonomyFull
		h.tick(minute(31), false)

		if len(h.postsWith(triageLinePrefix)) != 0 {
			t.Errorf("triage lines = %+v; want none", h.posts)
		}
		if held := h.state().Triage.Held; !reflect.DeepEqual(held, []string{"while-down"}) {
			t.Errorf("held = %v; want [while-down]", held)
		}
	})

	t.Run("OutageAtFull", func(t *testing.T) {
		t.Parallel()
		h := newIntakeHarness(t, 5)
		h.level = AutonomyFull
		h.tick(minute(0), true)
		h.tick(minute(1), false)
		h.notes = []NoteView{bugNoteAt("while-down", "B1", minute(10))}
		h.restart()
		h.tick(minute(30), false)

		if len(h.postsWith(triageLinePrefix)) != 0 {
			t.Errorf("triage lines = %+v; want none", h.posts)
		}
		if held := h.state().Triage.Held; !reflect.DeepEqual(held, []string{"while-down"}) {
			t.Errorf("held = %v; want [while-down]", held)
		}
	})

	t.Run("UnreadLevelHoldsNothing", func(t *testing.T) {
		t.Parallel()
		h := newIntakeHarness(t, 5)
		h.level = AutonomyFull
		h.tick(minute(0), true)
		h.notes = []NoteView{bugNoteAt("flaky-read", "B1", minute(0).Add(30*time.Second))}
		h.tick(minute(1), false)
		unread := h.notes[0]
		unread.Level, unread.LevelUnread = AutonomyOff, true
		h.notes = []NoteView{unread}
		h.tick(minute(2), false)
		h.notes = []NoteView{bugNoteAt("flaky-read", "B1", minute(0).Add(30*time.Second))}
		h.tick(minute(3), false)

		if held := h.state().Triage.Held; len(held) != 0 {
			t.Errorf("held = %v; want none, since one unread level is no change of the note's chain", held)
		}
	})
}

// TestIntakeStep_BelowFullConcludesOnly pins that under true no listing or triage runs,
// yet an agent the verb started is concluded:
// on its finished report, and with no report once its strand has ended.
func TestIntakeStep_BelowFullConcludesOnly(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	h := newIntakeHarness(t, 60)
	h.level = AutonomyOn
	h.notes = []NoteView{bugNoteAt("a-bug", "B1", intakeStart.Add(-time.Hour))}
	start := func(at time.Time) {
		t.Helper()
		_, err := intakeagent.Start(h.shuttle, intakeagent.StartRequest{
			RecordPath: h.d.geom.IntakeRecord, ReportDir: h.d.geom.IntakeReports, StencilsDir: h.d.deps.StencilsDir,
			Parent: "ly:orch", Model: h.d.deps.Intake.Model, Starter: "operator",
			Issues: []intakeagent.ListedIssue{{Number: 5}}, Now: at,
		})
		if err != nil {
			t.Fatalf("Start() = %v; want nil", err)
		}
	}

	start(intakeStart)
	h.writeReport("#5 closed noise\ndone\n")
	h.tick(intakeStart.Add(time.Minute), true)
	start(intakeStart.Add(90 * time.Second))
	h.reed.Strands = nil
	h.tick(intakeStart.Add(2*time.Minute), true)

	intake := h.postsWith(intakeLinePrefix)
	if len(intake) != 2 || !strings.Contains(intake[0].line, "issues closed: #5") ||
		!strings.Contains(intake[1].line, "no finished report") || !strings.Contains(intake[1].line, intakeStartVerb) {
		t.Errorf("intake lines = %+v; want the closed issue, then the unfinished agent and its way forward", intake)
	}
	if h.listings != 0 || len(h.postsWith(triageLinePrefix)) != 0 {
		t.Errorf("under true: %d listings and posts %+v; want no listing and no triage line", h.listings, h.posts)
	}
	if _, found, _ := intakeagent.ReadRecord(h.d.geom.IntakeRecord); found {
		t.Errorf("the intake record stands after the conclusions; want it cleared")
	}
}

// triageagent_test.go pins the triage agent over the triage harness.
// It covers when a `[dobby triage]` line starts an agent in place of the orch's post.
// It also covers how a settle, an escalate, a report that does not read, the deadline and a restart conclude the agent.

package dobbyengine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// triageAgentStrand is the full agent name the fake shuttle gives every triage agent's strand.
const triageAgentStrand = "ly:triage"

// triageAgentShuttleFake starts triage agents as the tidy fake starts agents, naming each strand triageAgentStrand.
type triageAgentShuttleFake struct {
	*tidyShuttleFake
	// startErr is what StartNamed returns in place of a start.
	startErr error
	// afterStart runs after a start that succeeded, when set.
	afterStart func()
}

func (f *triageAgentShuttleFake) StartNamed(spec shuttleengine.Spec) (string, string, error) {
	if f.startErr != nil {
		return "", "", f.startErr
	}
	guid, err := f.Start(spec)
	if err == nil && f.afterStart != nil {
		f.afterStart()
	}
	return guid, triageAgentStrand, err
}

// triageAgentFake holds what the triage agent's seams of one test answer, and what the dobby recorded through them.
type triageAgentFake struct {
	shuttle *triageAgentShuttleFake
	// entries are the board entries the board reading answers.
	entries []TaskView
	events  []hubevents.Draft
}

// wire gives d the triage agent's seams, the board reading and an event recorder.
func (f *triageAgentFake) wire(d *daemon) {
	d.deps.Triage.Agent = TriageAgentDeps{
		Shuttle: f.shuttle,
		Resolve: func(string) (shuttleengine.ModelChoice, error) {
			return shuttleengine.ModelChoice{Engine: "claude"}, nil
		},
	}
	d.deps.Tasks = func() ([]TaskView, error) { return slices.Clone(f.entries), nil }
	d.deps.RecordEvents = func(drafts ...hubevents.Draft) error {
		f.events = append(f.events, drafts...)
		return nil
	}
}

// eventsOf returns the recorded events of kind.
func (f *triageAgentFake) eventsOf(kind string) []hubevents.Draft {
	return slices.DeleteFunc(slices.Clone(f.events), func(draft hubevents.Draft) bool { return draft.Kind != kind })
}

// newTriageAgentHarness returns a prime's dobby at full, wired with the triage agent's seams.
// Its first triage ran with no note on the board.
func newTriageAgentHarness(t *testing.T) (*intakeHarness, *triageAgentFake) {
	t.Helper()
	h := newIntakeHarness(t, 60)
	h.level = AutonomyFull
	h.cfg.TriageAgent, h.cfg.TriageAgentTimeoutMin = "sonnet", 20
	root := t.TempDir()
	h.d.geom.TriageRecord = filepath.Join(root, "triage.json")
	h.d.geom.TriageAgentDir = filepath.Join(root, TriageAgentDirName)
	f := &triageAgentFake{shuttle: &triageAgentShuttleFake{tidyShuttleFake: &tidyShuttleFake{}}}
	f.wire(h.d)
	triageTick(h, triageMinute(0))
	return h, f
}

// triageMinute returns the time n minutes after the harness's start.
func triageMinute(n int) time.Time {
	return intakeStart.Add(time.Duration(n) * time.Minute)
}

// triageTick runs the end of a tick at at: the triage agent's conclusion, then the triage step.
func triageTick(h *intakeHarness, at time.Time) {
	h.now = at
	h.d.probeDue = false
	h.d.runTriage(context.Background(), at)
}

// immediateNote returns a covered note at full with the immediate cadence, filed half a minute after the start.
func immediateNote(slug string) NoteView {
	note := bugNoteAt(slug, "N-"+slug, triageMinute(0).Add(30*time.Second))
	note.Triage.Cadence = beamsetting.TriageCadenceImmediate
	return note
}

// skippedNote returns note with a triage skip reason the agent set.
func skippedNote(note NoteView) NoteView {
	note.TriageSkip = "triage agent 2026-12-02: needs the operator"
	return note
}

// agentInFlight returns the triage agent the state record holds, failing the test when none is.
func agentInFlight(h *intakeHarness) TriageAgentState {
	h.t.Helper()
	agent := h.state().TriageAgent
	if agent == nil {
		h.t.Fatalf("the state record holds no triage agent; want one")
	}
	return *agent
}

// writeTriageReport writes body as the report of the triage agent in flight.
func writeTriageReport(h *intakeHarness, body string) {
	h.t.Helper()
	path := filepath.Join(agentInFlight(h).Dir, triageAgentReportFile)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		h.t.Fatalf("WriteFile(%s) = %v; want nil", path, err)
	}
}

// recordListing reads the triage record, reporting nil when none stands.
func recordListing(t *testing.T, h *intakeHarness) []string {
	t.Helper()
	record, found, err := boardengine.ReadTriageRecord(h.d.geom.TriageRecord)
	if err != nil {
		t.Fatalf("ReadTriageRecord() = %v; want nil", err)
	}
	if !found {
		return nil
	}
	if record.Strand != triageAgentStrand {
		t.Errorf("triage record strand = %q; want %q", record.Strand, triageAgentStrand)
	}
	return record.Listing
}

func TestTriageAgent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("ALineAtFullStartsOneAgentAndHoldsTheNextLine", func(t *testing.T) {
		t.Parallel()
		h, f := newTriageAgentHarness(t)
		h.notes = []NoteView{immediateNote("alpha"), immediateNote("beta")}

		triageTick(h, triageMinute(1))

		if len(f.shuttle.started) != 1 || len(h.posts) != 0 {
			t.Fatalf("agents started %d, posts %+v; want 1 and none", len(f.shuttle.started), h.posts)
		}
		spec := f.shuttle.started[0]
		if spec.Role != TriageAgentRole || spec.ConfigRole != agentconfig.RoleTriage || spec.ContextCap != 0 || spec.Timeout != 20*time.Minute ||
			!strings.Contains(spec.Prompt, "N-alpha `alpha`") || !strings.Contains(spec.Prompt, "N-beta `beta`") {
			t.Errorf("agent spec role %q, config role %q, context cap %d, timeout %v, prompt %q; want the triage role, no cap, 20m and both notes",
				spec.Role, spec.ConfigRole, spec.ContextCap, spec.Timeout, spec.Prompt)
		}
		if listing := recordListing(t, h); !slices.Equal(listing, []string{"alpha", "beta"}) {
			t.Errorf("triage record listing = %v; want [alpha beta]", listing)
		}
		if record, _, err := boardengine.ReadTriageRecord(h.d.geom.TriageRecord); err != nil || !record.Releases ||
			!strings.Contains(spec.Prompt, triageAgentReleaseWrite) {
			t.Errorf("triage record %+v (%v), prompt %q; want the release write open in both", record, err, spec.Prompt)
		}
		if triage := f.eventsOf(hubevents.KindTriage); len(triage) != 1 {
			t.Errorf("triage events = %+v; want one", triage)
		}
		if seen := h.state().Triage.Seen; len(seen) != 0 {
			t.Errorf("seen while the agent runs = %v; want none", seen)
		}

		err := UpdateState(h.d.geom.StatePath, func(s *State) error {
			s.Triage.LineOwed = true
			return nil
		})
		if err != nil {
			t.Fatalf("UpdateState() = %v; want nil", err)
		}
		h.notes = append(h.notes, immediateNote("gamma"))
		triageTick(h, triageMinute(2))

		memory := h.state().Triage
		if len(f.shuttle.started) != 1 || len(h.posts) != 0 || !memory.LineOwed || slices.Contains(memory.Seen, "gamma") {
			t.Errorf("a second line: agents started %d, posts %+v, owed %t, seen %v; want 1, none, owed and gamma unseen",
				len(f.shuttle.started), h.posts, memory.LineOwed, memory.Seen)
		}
	})

	concluded := []struct {
		name string
		// batched is the dobby's beam.orch_wake_batched.
		batched string
		// report is the agent's report, empty for none; unreadable reports that it does not read before the deadline.
		report     string
		unreadable bool
		// at is the minute of the tick that concludes the agent.
		at int
		// prefix and contains describe the one line the orch gets, an empty prefix for none.
		prefix, contains string
		// held takes the release of the listed notes from the orch and the agent alike.
		held bool
		// released leaves the task the agent made released on the board, which otherwise reads it as a draft.
		released bool
		// asks reports that the one line asks the orch to release tasks.
		asks bool
		// settled is the delivery of the lym-settle event, empty for none.
		settled string
	}{
		{
			name: "ASettledReportPostsItsLymSettle", report: "verdict: settled\nwhy: alpha and beta touch the board\nnotes:\n  alpha: task alpha\n  beta: task alpha\n  gamma: skipped\n",
			at: 2, prefix: triageAgentLinePrefix, contains: "tasks made: `alpha` (`alpha`, `beta`); notes skipped: `gamma`; notes waiting: none; notes gone: none: ",
			held: true, settled: hubevents.DeliveryWake,
		},
		{
			name: "ASettledReportIsBatchedWhileOrchWakeBatchedListsLymSettle", batched: "lym-settle",
			report: "verdict: settled\nwhy: alpha and beta touch the board\nnotes:\n  alpha: task alpha\n  beta: task alpha\n  gamma: skipped\n",
			at:     2,
			held:   true, settled: hubevents.DeliveryBatched,
		},
		{
			name:   "ASettledReportNamesTheTasksTheAgentReleasedAndAsksNothing",
			report: "verdict: settled\nwhy: alpha and beta touch the board\nnotes:\n  alpha: task alpha\n  beta: task alpha\n  gamma: skipped\n",
			at:     2, prefix: triageAgentLinePrefix,
			contains: "tasks made: `alpha` (`alpha`, `beta`); notes skipped: `gamma`; notes waiting: none; notes gone: none; tasks released: `alpha`",
			settled:  hubevents.DeliveryWake,
			released: true,
		},
		{
			name: "AnEscalateHandsTheLineOnWithItsQuestion", report: "verdict: escalate\nwhy: unsure\nquestion: Keep beta apart? I recommend it.\n",
			at: 2, prefix: triageLinePrefix + "no listed note is left to bundle; ",
			contains: "; the triage agent made the tasks `alpha` and removed the notes `beta`; settle the tasks made, " + releaseAsk +
				"`alpha`, waits on `running-task`; the removed note `beta`, waits on the task made from `alpha`; " +
				"the triage agent escalated: Keep beta apart? I recommend it.",
			asks: true,
		},
		{
			name: "AReportThatDoesNotReadHandsTheLineOnAtTheDeadline", report: "verdict: [settled\n", unreadable: true,
			at: 22, prefix: triageLinePrefix, contains: "; the triage agent's report does not read: ", released: true,
		},
		{
			name: "NoReportByTheDeadlineHandsTheLineOn",
			at:   22, prefix: triageLinePrefix, contains: "; the triage agent wrote no report by its deadline", asks: true,
		},
	}
	for _, tt := range concluded {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, f := newTriageAgentHarness(t)
			h.cfg.OrchWakeBatched = tt.batched
			h.notes = []NoteView{immediateNote("alpha"), immediateNote("beta"), immediateNote("gamma")}
			for i := range h.notes {
				h.notes[i].ModuleLabels = []string{"board"}
			}
			h.notes[0].ModuleWaits = []string{"running-task"}
			if tt.held {
				h.notes[0].Cells.Overrides = map[stopclass.Cell]stopclass.Override{
					{Action: stopclass.ActionReleaseDraft, Level: stopclass.LevelFull}: {Verdict: stopclass.VerdictOperator},
				}
			}
			triageTick(h, triageMinute(1))
			// The agent folds beta into alpha, makes alpha a task and skips gamma.
			alpha := TaskView{Slug: "alpha", Kind: boardengine.KindTask}
			if !tt.released {
				draft := boardengine.StatusDraft
				alpha.Status = &draft
			}
			f.entries = []TaskView{alpha, {Slug: "gamma", Kind: boardengine.KindNote}}
			h.notes = []NoteView{skippedNote(immediateNote("gamma"))}
			if tt.report != "" {
				writeTriageReport(h, tt.report)
			}
			if tt.unreadable {
				triageTick(h, triageMinute(2))
				if len(h.posts) != 0 || len(f.shuttle.stopped) != 0 {
					t.Fatalf("before the deadline: posts %+v, strands stopped %q; want none", h.posts, f.shuttle.stopped)
				}
			}

			triageTick(h, triageMinute(tt.at))

			switch {
			case tt.prefix == "" && len(h.posts) != 0:
				t.Errorf("posts = %+v; want none", h.posts)
			case tt.prefix != "" && (len(h.posts) != 1 || !strings.HasPrefix(h.posts[0].line, tt.prefix) ||
				!strings.Contains(h.posts[0].line, tt.contains) || strings.Contains(h.posts[0].line, "N-gamma") || h.posts[0].level != AutonomyFull):
				t.Errorf("posts = %+v; want one at full opening %q and holding %q, gamma not listed", h.posts, tt.prefix, tt.contains)
			}
			if len(h.posts) == 1 && strings.Contains(h.posts[0].line, releaseAsk) != tt.asks {
				t.Errorf("posts = %+v; want the release asked: %t", h.posts, tt.asks)
			}
			settles := f.eventsOf(hubevents.KindSettle)
			switch {
			case tt.settled == "" && len(settles) != 0:
				t.Errorf("settle events = %+v; want none", settles)
			case tt.settled != "" && (len(settles) != 1 || settles[0].Actor != triageAgentStrand ||
				settles[0].Class != hubevents.ClassLymSettle || settles[0].Delivery != tt.settled):
				t.Errorf("settle events = %+v; want one lym-settle by %s delivered %s", settles, triageAgentStrand, tt.settled)
			}
			if agent := h.state().TriageAgent; agent != nil || recordListing(t, h) != nil || !slices.Equal(f.shuttle.stopped, []string{"strand-1"}) {
				t.Errorf("after the conclusion: agent %+v, strands stopped %q; want no agent, no record and strand-1 stopped", agent, f.shuttle.stopped)
			}
			if seen := h.state().Triage.Seen; !slices.Contains(seen, "gamma") {
				t.Errorf("seen = %v; want gamma, the note the agent skipped", seen)
			}

			// The orch clears gamma's skip: the next line lists it.
			h.notes = []NoteView{immediateNote("gamma"), immediateNote("delta")}
			triageTick(h, triageMinute(tt.at+1))
			if listing := recordListing(t, h); len(f.shuttle.started) != 2 || !slices.Equal(listing, []string{"gamma", "delta"}) {
				t.Errorf("after the skip is cleared: agents started %d, listing %v; want 2 and [gamma delta]", len(f.shuttle.started), listing)
			}
		})
	}

	t.Run("ASkipClearedWhileTheAgentRunsIsListedAfterTheConclusion", func(t *testing.T) {
		t.Parallel()
		h, f := newTriageAgentHarness(t)
		h.notes = []NoteView{immediateNote("alpha"), immediateNote("gamma")}
		triageTick(h, triageMinute(1))
		f.entries = []TaskView{{Slug: "alpha", Kind: boardengine.KindTask}, {Slug: "gamma", Kind: boardengine.KindNote}}
		h.notes = []NoteView{skippedNote(immediateNote("gamma"))}
		triageTick(h, triageMinute(2))
		h.notes = []NoteView{immediateNote("gamma")}
		triageTick(h, triageMinute(3))
		if held := h.state().Triage.Held; !slices.Equal(held, []string{"gamma"}) {
			t.Fatalf("held while the agent runs = %v; want [gamma]", held)
		}

		writeTriageReport(h, "verdict: settled\nwhy: alpha alone\nnotes:\n  alpha: task alpha\n  gamma: skipped\n")
		triageTick(h, triageMinute(4))
		if memory := h.state().Triage; len(memory.Held) != 0 || !slices.Contains(memory.Seen, "gamma") {
			t.Fatalf("after the conclusion: held %v, seen %v; want none held and gamma seen", memory.Held, memory.Seen)
		}
		h.notes = append(h.notes, immediateNote("delta"))
		triageTick(h, triageMinute(5))

		if listing := recordListing(t, h); !slices.Equal(listing, []string{"gamma", "delta"}) {
			t.Errorf("the next line's listing = %v; want [gamma delta]", listing)
		}
	})

	t.Run("AHandOnThatFailsIsRetriedAndItsNotesStayUnseen", func(t *testing.T) {
		t.Parallel()
		h, _ := newTriageAgentHarness(t)
		h.notes = []NoteView{immediateNote("alpha")}
		triageTick(h, triageMinute(1))
		writeTriageReport(h, "verdict: escalate\nwhy: unsure\nquestion: Build alpha?\n")
		h.orchDown = true

		triageTick(h, triageMinute(2))

		memory := h.state()
		if len(h.posts) != 0 || memory.TriageAgent == nil || memory.TriageAgent.HandOn == "" || slices.Contains(memory.Triage.Seen, "alpha") {
			t.Fatalf("the orch down: posts %+v, agent %+v, seen %v; want none, the hand-on owed and alpha unseen",
				h.posts, memory.TriageAgent, memory.Triage.Seen)
		}
		h.orchDown = false
		triageTick(h, triageMinute(3))

		memory = h.state()
		if len(h.posts) != 1 || !strings.HasSuffix(h.posts[0].line, "; the triage agent escalated: Build alpha?") ||
			memory.TriageAgent != nil || !slices.Contains(memory.Triage.Seen, "alpha") {
			t.Errorf("the orch back: posts %+v, agent %+v, seen %v; want the hand-on posted, no agent and alpha seen",
				h.posts, memory.TriageAgent, memory.Triage.Seen)
		}
	})

	t.Run("AHandOnKeepsAListedNotesWaitOnTheAgentsTask", func(t *testing.T) {
		t.Parallel()
		h, f := newTriageAgentHarness(t)
		h.notes = []NoteView{immediateNote("alpha"), immediateNote("beta")}
		for i := range h.notes {
			h.notes[i].ModuleLabels = []string{"board"}
		}
		triageTick(h, triageMinute(1))
		f.entries = []TaskView{{Slug: "alpha", Kind: boardengine.KindTask}, {Slug: "beta", Kind: boardengine.KindNote}}
		h.notes = h.notes[1:]
		writeTriageReport(h, "verdict: escalate\nwhy: unsure\nquestion: Build beta?\n")

		triageTick(h, triageMinute(2))

		// alpha reads as released, so the hand-on asks no release of it.
		want := "; settle the tasks made, " + releaseAsk + "the note `beta`, waits on the task made from `alpha`; "
		if len(h.posts) != 1 || !strings.Contains(h.posts[0].line, want) {
			t.Errorf("posts = %+v; want one holding %q", h.posts, want)
		}
	})

	t.Run("AFailedStartPostsTheLineAsToday", func(t *testing.T) {
		t.Parallel()
		h, f := newTriageAgentHarness(t)
		f.shuttle.startErr = errors.New("no window")
		h.notes = []NoteView{immediateNote("alpha")}

		triageTick(h, triageMinute(1))

		lines := h.postsWith(triageLinePrefix)
		if len(lines) != 1 || !strings.Contains(lines[0].line, releaseAsk) || h.state().TriageAgent != nil || recordListing(t, h) != nil {
			t.Errorf("triage lines %+v; want the line posted at full, no agent and no record", lines)
		}
	})

	t.Run("AStateWriteThatFailsAfterTheStartStopsTheAgentAndPostsTheLine", func(t *testing.T) {
		t.Parallel()
		h, f := newTriageAgentHarness(t)
		h.notes = []NoteView{immediateNote("alpha")}
		// A directory in place of the state record makes the write that follows the start fail.
		f.shuttle.afterStart = func() {
			if err := os.Remove(h.d.geom.StatePath); err != nil {
				t.Errorf("Remove(%s) = %v; want nil", h.d.geom.StatePath, err)
			}
			if err := os.Mkdir(h.d.geom.StatePath, 0o755); err != nil {
				t.Errorf("Mkdir(%s) = %v; want nil", h.d.geom.StatePath, err)
			}
		}

		triageTick(h, triageMinute(1))

		lines := h.postsWith(triageLinePrefix)
		if len(lines) != 1 || !slices.Equal(f.shuttle.stopped, []string{"strand-1"}) || recordListing(t, h) != nil {
			t.Errorf("triage lines %+v, strands stopped %q; want the line posted, strand-1 stopped and no record", lines, f.shuttle.stopped)
		}
	})

	t.Run("ALineOfNotesTheModuleDoesNotTakeGoesToTheOrchUnchanged", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			// change makes the note one the settlement table's note-to-task row does not give the module.
			change    func(note *NoteView)
			wantLevel AutonomyLevel
		}{
			{"AtHalts", func(note *NoteView) { note.Level = AutonomyHalts }, AutonomyHalts},
			{"AtFullWithTheRowOverriddenToOperator", func(note *NoteView) {
				note.Cells.Overrides = map[stopclass.Cell]stopclass.Override{
					{Action: stopclass.ActionNoteToTask, Level: stopclass.LevelFull}: {Verdict: stopclass.VerdictOperator},
				}
			}, AutonomyFull},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h, f := newTriageAgentHarness(t)
				note := immediateNote("alpha")
				tt.change(&note)
				h.notes = []NoteView{note}

				triageTick(h, triageMinute(1))

				lines := h.postsWith(triageLinePrefix)
				if len(f.shuttle.started) != 0 || len(lines) != 1 || lines[0].level != tt.wantLevel || !strings.Contains(lines[0].line, "propose") {
					t.Errorf("agents started %d, triage lines %+v; want none and one proposing line at %s", len(f.shuttle.started), lines, tt.wantLevel)
				}
			})
		}
	})

	t.Run("ASweepLineTakesTheNotesTriageDidNotTakeOncePerWait", func(t *testing.T) {
		t.Parallel()
		h, f := newTriageAgentHarness(t)
		uncovered := bugNoteAt("docs-note", "R-docs", triageMinute(0).Add(30*time.Second))
		uncovered.Labels = []string{"docs", "board"}
		decision := uncovered
		decision.Slug, decision.Handle, decision.Title = "decision-note", "R-decision", "Decision for alpha: keep it narrow"
		parked := uncovered
		parked.Slug, parked.Handle, parked.Parked = "parked-note", "R-parked", true
		feature := uncovered
		feature.Slug, feature.Handle, feature.Labels = "feature-note", "R-feature", []string{"feature", "board"}
		research := uncovered
		research.Slug, research.Handle, research.Labels = "research-note", "R-research", []string{"research", "board"}
		young := immediateNote("young")
		young.Triage.Cadence = beamsetting.TriageCadenceBatch
		// Past beam.triage_wait_h, and still within the beam.triage_batch_min it may wait for its run.
		waiting := immediateNote("waiting-for-run")
		waiting.Triage.Cadence, waiting.Triage.BatchMin = beamsetting.TriageCadenceBatch, 72*60
		waiting.Created = triageMinute(0).Add(-25 * time.Hour)
		waiting.FiledByRun, waiting.FilerInFlight = true, true
		h.notes = []NoteView{uncovered, decision, parked, feature, research, young, waiting}

		triageTick(h, triageMinute(1))

		if len(f.shuttle.started) != 1 || len(h.posts) != 0 || !agentInFlight(h).Sweep {
			t.Fatalf("agents started %d, posts %+v; want one sweep agent and no post", len(f.shuttle.started), h.posts)
		}
		if listing := recordListing(t, h); !slices.Equal(listing, []string{"docs-note"}) {
			t.Errorf("sweep listing = %v; want [docs-note]: the decision, parked, feature, research, young covered and run-waiting notes stay out", listing)
		}
		if prompt := f.shuttle.started[0].Prompt; !strings.Contains(prompt, "R-docs `docs-note` (docs, board)") ||
			!strings.Contains(prompt, " due") || !strings.Contains(prompt, "recipe `motif`") {
			t.Errorf("sweep prompt = %q; want docs-note marked due and the motif write open", prompt)
		}

		writeTriageReport(h, "verdict: settled\nwhy: docs alone\nnotes:\n  docs-note: skipped\n")
		triageTick(h, triageMinute(2))
		triageTick(h, triageMinute(3))

		if memory := h.state(); len(f.shuttle.started) != 1 || memory.TriageAgent != nil || !memory.Triage.SweptAt["docs-note"].Equal(triageMinute(1)) {
			t.Errorf("after the settle: agents started %d, agent %+v, swept %v; want 1, none and docs-note swept at minute 1",
				len(f.shuttle.started), memory.TriageAgent, memory.Triage.SweptAt)
		}

		// The note is still a note once beam.triage_wait_h has passed since its sweep.
		h.notes = []NoteView{uncovered}
		triageTick(h, triageMinute(1+24*60))

		if listing := recordListing(t, h); len(f.shuttle.started) != 2 || !slices.Equal(listing, []string{"docs-note"}) {
			t.Errorf("past the wait: agents started %d, listing %v; want 2 and [docs-note]", len(f.shuttle.started), listing)
		}
	})

	t.Run("ARestartedDobbyConcludesItsAgentFromTheStateRecord", func(t *testing.T) {
		t.Parallel()
		h, f := newTriageAgentHarness(t)
		h.notes = []NoteView{immediateNote("alpha")}
		triageTick(h, triageMinute(1))
		h.restart()
		f.wire(h.d)
		f.entries = []TaskView{{Slug: "alpha", Kind: boardengine.KindTask}}
		h.notes = nil
		writeTriageReport(h, "verdict: settled\nwhy: alpha alone\nnotes:\n  alpha: task alpha\n")

		triageTick(h, triageMinute(2))

		if lines := h.postsWith(triageAgentLinePrefix); len(lines) != 1 || h.state().TriageAgent != nil {
			t.Errorf("after the restart: settle lines %+v; want one, and no agent left", lines)
		}
	})
}

// triageagent_test.go pins the dobby's side of the triage agent over the triage harness.
// It covers when a `[dobby triage]` line is handed to the autonomy module in place of the orch's post.
// It covers what the dobby remembers of each outcome the module settles it with.
// It also covers how a settle, an escalate, a report that does not read, the deadline and a restart conclude the agent.
// It covers the restart of an agent whose line never reached its idle session.
// It covers how the records an older build left are concluded or removed.
// The module's Hand stands in for the module and its start verb's child process.
// It starts the agent through triageagent.Start.
// So the triage record the dobby concludes from is the one the verb writes.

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

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/triageagent"
)

// triageAgentStrand is the full agent name the fake shuttle gives every triage agent's strand.
const triageAgentStrand = "ly:triage"

// triageAgentShuttleFake starts triage agents as the tidy fake starts agents, naming each strand triageAgentStrand.
type triageAgentShuttleFake struct {
	*tidyShuttleFake
	// startErr is what StartNamed returns in place of a start.
	startErr error
	// recordPath is the triage record, read at each stop.
	recordPath string
	// endedAtStop holds, for each stop, whether the triage record then marked the strand ended.
	endedAtStop []bool
}

func (f *triageAgentShuttleFake) StartNamed(spec shuttleengine.Spec) (string, string, error) {
	if f.startErr != nil {
		return "", "", f.startErr
	}
	guid, err := f.Start(spec)
	return guid, triageAgentStrand, err
}

func (f *triageAgentShuttleFake) StopStrand(guid string) error {
	record, _, _ := triageagent.ReadRecord(f.recordPath)
	f.endedAtStop = append(f.endedAtStop, record.Ended)
	return f.tidyShuttleFake.StopStrand(guid)
}

// triageAgentFake holds what the triage agent's seams of one test answer, and what the dobby recorded through them.
type triageAgentFake struct {
	shuttle *triageAgentShuttleFake
	// payloads are the start verb's payloads, in order.
	payloads []triageagent.StartPayload
	// refusal, when set, is the verb's output in place of a start.
	refusal *triageagent.StartOutput
	// handed are the triage and sweep lines handed to the module, in order.
	handed []autonomyengine.Line
	// moduleOff makes the module's Runs answer false.
	moduleOff bool
	// entries are the board entries the board reading answers.
	entries []TaskView
	events  []hubevents.Draft
	// reading is what every agent's line reads as: the zero value is a held session with its line never started.
	reading TriageLineReading
}

// wire gives the daemon of h the triage agent's seams, a module, the board reading and an event recorder.
// The module's Hand settles each line as the module would.
func (f *triageAgentFake) wire(h *intakeHarness) {
	d := h.d
	f.shuttle.recordPath = d.geom.TriageRecord
	d.deps.Triage.Agent = TriageAgentDeps{Shuttle: f.shuttle, LineUndelivered: func(string) (TriageLineReading, error) { return f.reading, nil }}
	d.deps.Module = ModuleDeps{
		Runs: func() bool { return !f.moduleOff },
		Hand: func(_ context.Context, line autonomyengine.Line) autonomyengine.Outcome { return f.hand(h, line) },
	}
	d.deps.Tasks = func() ([]TaskView, error) { return slices.Clone(f.entries), nil }
	d.deps.RecordEvents = func(drafts ...hubevents.Draft) error {
		f.events = append(f.events, drafts...)
		return nil
	}
}

// mail records the text of a line the module mails the orch as a post stamped with level, as a post of the dobby is.
func (f *triageAgentFake) mail(h *intakeHarness, text string, level AutonomyLevel) autonomyengine.Outcome {
	if err := h.post(text, level); err != nil {
		return autonomyengine.Outcome{Kind: autonomyengine.OutcomeNotSent, Err: err}
	}
	return autonomyengine.Outcome{Kind: autonomyengine.OutcomeMailed}
}

// hand settles one line as the module does.
// A line of a kind other than triage or sweep, or one whose note-to-task row gives the module no step, is mailed.
// Any other line records its start payload and answers by the refusal the fake is set to give.
// With none it starts the agent over the notes h.notes holds, through triageagent.Start, and leaves out the rest.
// A refusal other than an agent that lives or a start that left out every note is mailed with the refusal quoted.
func (f *triageAgentFake) hand(h *intakeHarness, line autonomyengine.Line) autonomyengine.Outcome {
	level := line.Reading.Level
	if line.Kind != autonomyengine.LineTriage && line.Kind != autonomyengine.LineSweep {
		return f.mail(h, line.Text, h.level)
	}
	f.handed = append(f.handed, line)
	if stopclass.Decide(stopclass.ActionNoteToTask, line.Reading) != stopclass.VerdictModule {
		return f.mail(h, line.Text, level)
	}
	payload := triageagent.StartPayload{Sweep: line.Kind == autonomyengine.LineSweep, Level: level}
	for _, listed := range line.Notes {
		payload.Notes = append(payload.Notes, triageagent.PayloadNote{Slug: listed.Slug, New: listed.New, Due: listed.Due})
	}
	f.payloads = append(f.payloads, payload)
	if f.refusal != nil {
		switch f.refusal.Refusal {
		case triageagent.RefusalAgentLive:
			return autonomyengine.Outcome{Kind: autonomyengine.OutcomeDroppedAgentLive}
		case triageagent.RefusalNoNote:
			var leftOut []string
			for _, note := range f.refusal.LeftOut {
				leftOut = append(leftOut, note.Slug)
			}
			return autonomyengine.Outcome{Kind: autonomyengine.OutcomeDroppedNoNote, LeftOut: leftOut}
		}
		return f.mail(h, line.Text+"; the triage agent did not start: "+f.refusal.Error, level)
	}
	var taken []NoteView
	var leftOut, fresh, due []string
	for _, listed := range payload.Notes {
		if at := slices.IndexFunc(h.notes, func(note NoteView) bool { return note.Slug == listed.Slug }); at >= 0 {
			taken = append(taken, h.notes[at])
		} else {
			leftOut = append(leftOut, listed.Slug)
		}
		if listed.New {
			fresh = append(fresh, listed.Slug)
		}
		if listed.Due {
			due = append(due, listed.Slug)
		}
	}
	notes := make([]triageagent.Note, len(taken))
	for i, note := range taken {
		notes[i] = note.TriageNote()
	}
	_, err := triageagent.Start(f.shuttle, triageagent.StartRequest{
		RecordPath: h.d.geom.TriageRecord, AttemptsDir: h.d.geom.TriageAgentDir, StencilsDir: h.d.deps.StencilsDir,
		Model: shuttleengine.ModelChoice{Engine: "claude"}, Timeout: 20 * time.Minute, Level: level,
		Notes: notes, New: fresh, Due: due, Sweep: payload.Sweep, Releases: TriageReleases(taken), Now: h.now,
	})
	if err != nil {
		return f.mail(h, line.Text+"; the triage agent did not start: "+err.Error(), level)
	}
	return autonomyengine.Outcome{Kind: autonomyengine.OutcomeStarted, LeftOut: leftOut}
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
	root := t.TempDir()
	h.d.geom.TriageRecord = filepath.Join(root, "triage.json")
	h.d.geom.TriageAgentDir = filepath.Join(root, TriageAgentDirName)
	f := &triageAgentFake{shuttle: &triageAgentShuttleFake{tidyShuttleFake: &tidyShuttleFake{}}}
	f.wire(h)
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

// standingRecord reads the triage record, reporting false when none stands.
func standingRecord(t *testing.T, h *intakeHarness) (triageagent.Record, bool) {
	t.Helper()
	record, found, err := triageagent.ReadRecord(h.d.geom.TriageRecord)
	if err != nil {
		t.Fatalf("ReadRecord() = %v; want nil", err)
	}
	return record, found
}

// recordListing reads the triage record's listing, nil when none stands.
func recordListing(t *testing.T, h *intakeHarness) []string {
	t.Helper()
	record, found := standingRecord(t, h)
	if !found {
		return nil
	}
	if record.Strand != triageAgentStrand {
		t.Errorf("triage record strand = %q; want %q", record.Strand, triageAgentStrand)
	}
	return record.Listing
}

// writeTriageReport writes body as the report of the triage agent the record names.
func writeTriageReport(h *intakeHarness, body string) {
	h.t.Helper()
	record, found := standingRecord(h.t, h)
	if !found {
		h.t.Fatalf("no triage record stands; want one")
	}
	if err := os.WriteFile(record.ReportPath(), []byte(body), 0o644); err != nil {
		h.t.Fatalf("WriteFile(%s) = %v; want nil", record.ReportPath(), err)
	}
}

func TestTriageAgent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("ALineAtFullRunsTheStartVerbOnceAndHoldsTheNextLine", func(t *testing.T) {
		t.Parallel()
		h, f := newTriageAgentHarness(t)
		h.notes = []NoteView{immediateNote("alpha"), immediateNote("beta")}

		triageTick(h, triageMinute(1))

		want := triageagent.StartPayload{Level: AutonomyFull, Notes: []triageagent.PayloadNote{{Slug: "alpha", New: true}, {Slug: "beta", New: true}}}
		if len(f.payloads) != 1 || !slices.Equal(f.payloads[0].Notes, want.Notes) || f.payloads[0].Level != want.Level || f.payloads[0].Sweep {
			t.Fatalf("start payloads = %+v; want one, %+v", f.payloads, want)
		}
		if len(h.posts) != 0 {
			t.Errorf("posts = %+v; want none", h.posts)
		}
		record, _ := standingRecord(t, h)
		if !slices.Equal(record.Listing, []string{"alpha", "beta"}) || !record.Releases || record.Level != AutonomyFull ||
			!record.Deadline.Equal(triageMinute(21)) {
			t.Errorf("triage record = %+v; want alpha and beta listed, the release write open, at full, due at minute 21", record)
		}
		if triage := f.eventsOf(hubevents.KindTriage); len(triage) != 1 {
			t.Errorf("triage events = %+v; want one", triage)
		}
		if memory := h.state(); len(memory.Triage.Seen) != 0 || memory.TriageAgent != nil {
			t.Errorf("seen while the agent runs = %v, state agent %+v; want none and none", memory.Triage.Seen, memory.TriageAgent)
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
		if len(f.payloads) != 1 || len(h.posts) != 0 || !memory.LineOwed || slices.Contains(memory.Seen, "gamma") {
			t.Errorf("a second line: starts %d, posts %+v, owed %t, seen %v; want 1, none, owed and gamma unseen",
				len(f.payloads), h.posts, memory.LineOwed, memory.Seen)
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
			name: "NoReportByTheDeadlineHandsTheLineOnOnce",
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
			if recordListing(t, h) != nil || !slices.Equal(f.shuttle.stopped, []string{"strand-1"}) || !slices.Equal(f.shuttle.endedAtStop, []bool{true}) {
				t.Errorf("after the conclusion: strands stopped %q, record ended at each stop %v; want no record, strand-1 stopped once, the record ended first",
					f.shuttle.stopped, f.shuttle.endedAtStop)
			}
			if seen := h.state().Triage.Seen; !slices.Contains(seen, "gamma") {
				t.Errorf("seen = %v; want gamma, the note the agent skipped", seen)
			}

			// The orch clears gamma's skip: the next line starts a second agent and mails nothing.
			posts := len(h.posts)
			h.notes = []NoteView{immediateNote("gamma"), immediateNote("delta")}
			triageTick(h, triageMinute(tt.at+1))
			if listing := recordListing(t, h); len(f.payloads) != 2 || !slices.Equal(listing, []string{"gamma", "delta"}) || len(h.posts) != posts {
				t.Errorf("after the skip is cleared: starts %d, listing %v, posts %d; want 2, [gamma delta] and still %d",
					len(f.payloads), listing, len(h.posts), posts)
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

	t.Run("AHandOnThatFailsIsRetriedWhileTheBoardRefusesTheEndedStrand", func(t *testing.T) {
		t.Parallel()
		h, _ := newTriageAgentHarness(t)
		h.notes = []NoteView{immediateNote("alpha")}
		triageTick(h, triageMinute(1))
		writeTriageReport(h, "verdict: escalate\nwhy: unsure\nquestion: Build alpha?\n")
		h.orchDown = true

		triageTick(h, triageMinute(2))

		record, found := standingRecord(t, h)
		if len(h.posts) != 0 || !found || !record.Ended || record.HandOn == "" || record.Mailed || slices.Contains(h.state().Triage.Seen, "alpha") {
			t.Fatalf("the orch down: posts %+v, record %+v (standing %t), seen %v; want none, an ended record owing an unmailed hand-on and alpha unseen",
				h.posts, record, found, h.state().Triage.Seen)
		}
		boardDir := t.TempDir()
		boardkit.WriteBoard(t, boardDir, `{"id":1,"slug":"alpha","title":"Alpha","kind":"note","labels":["bug"],"depends_on":[]}`)
		board := boardengine.New(boardengine.Config{
			Path: boardDir, Readme: "Home.md", DesignPrefix: "proposal-", SkipGit: true, StrandName: triageAgentStrand,
			Types: []boardengine.Label{{Name: "bug"}}, TriageListing: triageagent.BoardListing(h.d.geom.TriageRecord),
		})
		if _, err := board.UpsertTask(map[string]any{"slug": "alpha", "triage_skip": "too late"}); err == nil || !strings.Contains(err.Error(), "marks the triage strand") {
			t.Errorf("the ended strand's write = %v; want the refusal of a strand its record marks ended", err)
		}

		h.orchDown = false
		triageTick(h, triageMinute(3))

		if _, found := standingRecord(t, h); len(h.posts) != 1 || !strings.HasSuffix(h.posts[0].line, "; the triage agent escalated: Build alpha?") ||
			found || !slices.Contains(h.state().Triage.Seen, "alpha") {
			t.Errorf("the orch back: posts %+v, record standing %t, seen %v; want the hand-on posted, no record and alpha seen",
				h.posts, found, h.state().Triage.Seen)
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

	t.Run("AStartRefusal", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			// refusal is the verb's output, nil for a start the shuttle fails.
			refusal *triageagent.StartOutput
			// posted is the text the one line the module mails ends with, empty for none.
			// A mailed line enters the seen set, and a dropped one leaves its note fresh.
			posted string
			// operatorWording says the handed line carries the proposal wording a refusal that puts the line to the operator quotes.
			operatorWording bool
		}{
			{name: "OfAStartThatFailsMailsTheLineWithTheRefusal", posted: "; the triage agent did not start: start the triage agent: no window"},
			{name: "OverALiveAgentHoldsTheLine", refusal: &triageagent.StartOutput{Error: "the triage agent lives", Refusal: triageagent.RefusalAgentLive}},
			{name: "OverAnEndedAgentMailsTheLineWithTheRefusal",
				refusal: &triageagent.StartOutput{Error: "its strand has ended", Refusal: triageagent.RefusalAgentEnded},
				posted:  "; the triage agent did not start: its strand has ended"},
			{name: "OfTheWorktreesOwnLevelMailsTheLineWithTheRefusal",
				refusal: &triageagent.StartOutput{Error: "no triage agent starts here", Refusal: triageagent.RefusalWorktreeLevel},
				posted:  "; the triage agent did not start: no triage agent starts here", operatorWording: true},
			{name: "ThatLeavesOutEveryNoteDropsTheLineAndKeepsTheNoteFresh", refusal: &triageagent.StartOutput{
				Error: "every listed note is left out", Refusal: triageagent.RefusalNoNote,
				LeftOut: []triageagent.LeftOut{{Slug: "alpha", Why: "it is parked"}},
			}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h, f := newTriageAgentHarness(t)
				f.shuttle.startErr = errors.New("no window")
				f.refusal = tt.refusal
				h.notes = []NoteView{immediateNote("alpha")}

				triageTick(h, triageMinute(1))

				lines := h.postsWith(triageLinePrefix)
				switch {
				case tt.posted == "" && len(lines) != 0:
					t.Errorf("triage lines = %+v; want none", lines)
				case tt.posted != "" && (len(lines) != 1 || !strings.HasSuffix(lines[0].line, tt.posted) ||
					!strings.Contains(lines[0].line, releaseAsk) || lines[0].level != AutonomyFull):
					t.Errorf("triage lines = %+v; want one at full asking for the release and ending %q", lines, tt.posted)
				}
				if seen := slices.Contains(h.state().Triage.Seen, "alpha"); seen != (tt.posted != "") {
					t.Errorf("alpha seen = %t; want %t", seen, tt.posted != "")
				}
				if _, found := standingRecord(t, h); found {
					t.Error("a triage record stands; want none")
				}
				if tt.operatorWording {
					handed := slices.DeleteFunc(slices.Clone(f.handed), func(line autonomyengine.Line) bool { return line.Kind != autonomyengine.LineTriage })
					if len(handed) != 1 || !strings.Contains(handed[0].OperatorText, "notes to propose to the operator as darn tasks") ||
						strings.Contains(handed[0].OperatorText, releaseAsk) {
						t.Errorf("handed triage lines = %+v; want one whose OperatorText words the proposal and asks no release", handed)
					}
				}
			})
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
				if len(f.payloads) != 0 || len(lines) != 1 || lines[0].level != tt.wantLevel || !strings.Contains(lines[0].line, "propose") {
					t.Errorf("starts %d, triage lines %+v; want none and one proposing line at %s", len(f.payloads), lines, tt.wantLevel)
				}
			})
		}
	})

	t.Run("WhileTheModuleDoesNotRunALineIsPostedAndAsksForProposals", func(t *testing.T) {
		t.Parallel()
		h, f := newTriageAgentHarness(t)
		f.moduleOff = true
		h.notes = []NoteView{immediateNote("alpha")}

		triageTick(h, triageMinute(1))

		lines := h.postsWith(triageLinePrefix)
		if len(f.payloads) != 0 || len(lines) != 1 || !strings.Contains(lines[0].line, "propose") ||
			strings.Contains(lines[0].line, releaseAsk) || !slices.Contains(h.state().Triage.Seen, "alpha") {
			t.Errorf("starts %d, triage lines %+v, seen %v; want none, one proposing line and alpha seen",
				len(f.payloads), lines, h.state().Triage.Seen)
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

		wantNotes := []triageagent.PayloadNote{{Slug: "docs-note", Due: true}}
		if record, _ := standingRecord(t, h); len(f.payloads) != 1 || !f.payloads[0].Sweep || !slices.Equal(f.payloads[0].Notes, wantNotes) ||
			len(h.posts) != 0 || !record.Sweep {
			t.Fatalf("start payloads %+v, posts %+v; want one sweep start over %+v alone, a sweep record and no post: "+
				"the decision, parked, feature, research, young covered and run-waiting notes stay out", f.payloads, h.posts, wantNotes)
		}

		writeTriageReport(h, "verdict: settled\nwhy: docs alone\nnotes:\n  docs-note: skipped\n")
		triageTick(h, triageMinute(2))
		triageTick(h, triageMinute(3))

		if memory := h.state(); len(f.payloads) != 1 || !memory.Triage.SweptAt["docs-note"].Equal(triageMinute(1)) {
			t.Errorf("after the settle: starts %d, swept %v; want 1 and docs-note swept at minute 1", len(f.payloads), memory.Triage.SweptAt)
		}

		// The note is still a note once beam.triage_wait_h has passed since its sweep.
		h.notes = []NoteView{uncovered}
		triageTick(h, triageMinute(1+24*60))

		if listing := recordListing(t, h); len(f.payloads) != 2 || !slices.Equal(listing, []string{"docs-note"}) {
			t.Errorf("past the wait: starts %d, listing %v; want 2 and [docs-note]", len(f.payloads), listing)
		}
	})

	t.Run("ARefusedSweepStartWaitsOutTheTriageWait", func(t *testing.T) {
		t.Parallel()
		h, f := newTriageAgentHarness(t)
		f.refusal = &triageagent.StartOutput{Error: "no triage agent starts here", Refusal: triageagent.RefusalWorktreeLevel}
		uncovered := bugNoteAt("docs-note", "R-docs", triageMinute(0).Add(30*time.Second))
		uncovered.Labels = []string{"docs", "board"}
		h.notes = []NoteView{uncovered}

		triageTick(h, triageMinute(1))
		triageTick(h, triageMinute(2))

		if len(f.payloads) != 1 {
			t.Errorf("starts within the wait = %d; want 1", len(f.payloads))
		}
		triageTick(h, triageMinute(1+24*60))
		if len(f.payloads) != 2 {
			t.Errorf("starts past the wait = %d; want 2", len(f.payloads))
		}
	})

	t.Run("ARestartedDobbyConcludesItsAgentFromTheTriageRecord", func(t *testing.T) {
		t.Parallel()
		h, f := newTriageAgentHarness(t)
		h.notes = []NoteView{immediateNote("alpha")}
		triageTick(h, triageMinute(1))
		h.restart()
		f.wire(h)
		f.entries = []TaskView{{Slug: "alpha", Kind: boardengine.KindTask}}
		h.notes = nil
		writeTriageReport(h, "verdict: settled\nwhy: alpha alone\nnotes:\n  alpha: task alpha\n")

		triageTick(h, triageMinute(2))

		if _, found := standingRecord(t, h); len(h.postsWith(triageAgentLinePrefix)) != 1 || found {
			t.Errorf("after the restart: settle lines %+v, record standing %t; want one, and no record left", h.postsWith(triageAgentLinePrefix), found)
		}
	})

	t.Run("AnAgentWhoseLineNeverReachedItsIdleSessionIsRestartedTwice", func(t *testing.T) {
		t.Parallel()
		h, f := newTriageAgentHarness(t)
		f.reading = TriageLineReading{Idle: true}
		h.notes = []NoteView{immediateNote("alpha")}
		triageTick(h, triageMinute(1))
		triageTick(h, triageMinute(2))
		triageTick(h, triageMinute(3))
		if len(f.payloads) != 1 || len(f.shuttle.stopped) != 0 {
			t.Fatalf("within the grace: starts %d, strands stopped %q; want 1 and none", len(f.payloads), f.shuttle.stopped)
		}

		triageTick(h, triageMinute(4))

		want := []triageagent.PayloadNote{{Slug: "alpha", New: true}}
		if len(f.payloads) != 2 || !slices.Equal(f.payloads[1].Notes, want) || !slices.Equal(f.shuttle.stopped, []string{"strand-1"}) ||
			!slices.Equal(f.shuttle.endedAtStop, []bool{true}) || len(h.posts) != 0 {
			t.Fatalf("past the grace: starts %+v, strands stopped %q, ended at each stop %v, posts %+v; "+
				"want a second start over alpha as new, strand-1 stopped once its record was ended, and no post",
				f.payloads, f.shuttle.stopped, f.shuttle.endedAtStop, h.posts)
		}
		if record, _ := standingRecord(t, h); record.StrandGUID != "strand-2" {
			t.Errorf("triage record strand = %q; want strand-2", record.StrandGUID)
		}

		// A restart whose record write failed after its strand stopped is finished on the next tick, with no reading.
		record, _ := standingRecord(t, h)
		err := triageagent.Update(h.d.geom.TriageRecord, record.StrandGUID, func(r *triageagent.Record) { r.Ended = true })
		if err != nil {
			t.Fatalf("Update() = %v; want nil", err)
		}
		triageTick(h, triageMinute(5))
		if len(f.payloads) != 3 || !slices.Equal(f.shuttle.stopped, []string{"strand-1"}) {
			t.Fatalf("after the interrupted restart: starts %d, strands stopped %q; want 3 and strand-1 alone", len(f.payloads), f.shuttle.stopped)
		}

		// A held reading with the line still untaken starts the grace again and leaves the restarts counted.
		f.reading = TriageLineReading{}
		triageTick(h, triageMinute(6))
		f.reading = TriageLineReading{Idle: true}
		for minute := 7; minute <= 14; minute++ {
			triageTick(h, triageMinute(minute))
		}
		if len(f.payloads) != 3 || !slices.Equal(f.shuttle.stopped, []string{"strand-1"}) {
			t.Errorf("past two restarts: starts %d, strands stopped %q; want 3 and strand-1 alone", len(f.payloads), f.shuttle.stopped)
		}

		// A line read as taken resets the count, so the next idle agent with its line never started is restarted again.
		f.reading = TriageLineReading{Taken: true, Idle: true}
		triageTick(h, triageMinute(15))
		f.reading = TriageLineReading{Idle: true}
		for minute := 16; minute <= 18; minute++ {
			triageTick(h, triageMinute(minute))
		}
		if len(f.payloads) != 4 || !slices.Equal(f.shuttle.stopped, []string{"strand-1", "strand-3"}) {
			t.Errorf("after a taken reading: starts %d, strands stopped %q; want 4, and strand-1 then strand-3", len(f.payloads), f.shuttle.stopped)
		}
	})

	t.Run("AnAgentWhoseLineWasTakenIsNeverRestarted", func(t *testing.T) {
		t.Parallel()
		h, f := newTriageAgentHarness(t)
		f.reading = TriageLineReading{Taken: true, Idle: true}
		h.notes = []NoteView{immediateNote("alpha")}
		for minute := 1; minute <= 10; minute++ {
			triageTick(h, triageMinute(minute))
		}
		if len(f.payloads) != 1 || len(f.shuttle.stopped) != 0 {
			t.Errorf("an idle agent that took its line: starts %d, strands stopped %q; want 1 and none", len(f.payloads), f.shuttle.stopped)
		}
	})

	t.Run("AnOlderBuildsRecords", func(t *testing.T) {
		t.Parallel()
		// bare is the triage record an older build wrote beside its state record's agent: the strand and its listing alone.
		const bare = `{"strand":"ly:triage","listing":["alpha"]}`
		tests := []struct {
			name string
			// record is the triage record's file, and kept the agent the state record keeps, nil for none.
			record string
			kept   *triageagent.Record
			// concluded reports that the kept agent's report concludes it with one settle line.
			concluded bool
		}{
			{name: "AnAgentTheStateRecordKeepsIsConcludedFromThatEntry", record: bare, concluded: true, kept: &triageagent.Record{
				StrandGUID: "strand-9", Strand: triageAgentStrand, Level: AutonomyFull, Listing: []string{"alpha"}, New: []string{"alpha"},
				Started: triageMinute(0), Deadline: triageMinute(20),
			}},
			{name: "AKeptAgentReplacesARecordThatDoesNotDecode", record: `{"strand":`, concluded: true, kept: &triageagent.Record{
				StrandGUID: "strand-9", Strand: triageAgentStrand, Level: AutonomyFull, Listing: []string{"alpha"}, New: []string{"alpha"},
				Started: triageMinute(0), Deadline: triageMinute(20),
			}},
			{name: "ABareRecordWithNoEntryIsRemovedWithNoMail", record: bare},
			{name: "ARecordThatDoesNotDecodeIsRemovedWithNoMail", record: `{"strand":`},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h, f := newTriageAgentHarness(t)
				if err := os.WriteFile(h.d.geom.TriageRecord, []byte(tt.record), 0o644); err != nil {
					t.Fatalf("WriteFile(triage record) = %v; want nil", err)
				}
				if tt.kept != nil {
					tt.kept.Dir = t.TempDir()
					if err := os.WriteFile(tt.kept.ReportPath(), []byte("verdict: settled\nwhy: alpha alone\nnotes:\n  alpha: task alpha\n"), 0o644); err != nil {
						t.Fatalf("WriteFile(report) = %v; want nil", err)
					}
					err := UpdateState(h.d.geom.StatePath, func(s *State) error {
						s.TriageAgent = tt.kept
						return nil
					})
					if err != nil {
						t.Fatalf("UpdateState() = %v; want nil", err)
					}
					// The note stays on the board, since the triage step drops a seen note the board no longer holds.
					h.notes = []NoteView{immediateNote("alpha")}
				}

				triageTick(h, triageMinute(1))

				memory := h.state()
				if _, found := standingRecord(t, h); found || memory.TriageAgent != nil {
					t.Errorf("record standing %t, state agent %+v; want neither", found, memory.TriageAgent)
				}
				settles := h.postsWith(triageAgentLinePrefix)
				if tt.concluded != (len(settles) == 1 && slices.Contains(memory.Triage.Seen, "alpha")) || len(h.posts) != len(settles) {
					t.Errorf("posts %+v, seen %v; want one settle line and alpha seen: %t", h.posts, memory.Triage.Seen, tt.concluded)
				}
				if len(f.payloads) != 0 {
					t.Errorf("starts = %d; want none", len(f.payloads))
				}
			})
		}
	})
}

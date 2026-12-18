// piecer_test.go pins the piecer over the run notice and knock-off harnesses.
// It covers when a run notice or a chase goes to a piecer in place of the orch.
// It also covers how a piecer's verdict, its deadline and a run that moved on end its stop.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// piecerStrand is the full agent name the fake shuttle gives every piecer's strand.
const piecerStrand = "ly:piecer"

// piecerShuttleFake starts piecers as the tidy fake starts agents, naming each strand piecerStrand.
type piecerShuttleFake struct {
	*tidyShuttleFake
}

func (f piecerShuttleFake) StartNamed(spec shuttleengine.Spec) (string, string, error) {
	guid, err := f.Start(spec)
	return guid, piecerStrand, err
}

// piecerFake is what the piecer's seams of one test report, and what they were asked.
type piecerFake struct {
	shuttle *tidyShuttleFake
	// timeoutMin is the beam.piecer_timeout_min the dobby reads.
	timeoutMin int
	// events are the hub events the dobby recorded, as kind/actor/class/delivery.
	events []string
}

// wirePiecer gives the harness's dobby the piecer's seams.
// Every run reads level, which decides only whether a lym settle is batched, as full has it, or wakes the orch.
func wirePiecer(t *testing.T, h *passHarness, level AutonomyLevel) *piecerFake {
	t.Helper()
	stencils := filepath.Join(t.TempDir(), "stencils")
	stencilkit.SeedInto(t, stencils)
	p := &piecerFake{shuttle: &tidyShuttleFake{}, timeoutMin: 10}
	h.d.deps.StencilsDir = stencils
	h.d.geom.PiecerDir = filepath.Join(t.TempDir(), PiecerDirName)
	h.d.deps.Piecer = PiecerDeps{
		Shuttle: piecerShuttleFake{p.shuttle},
		Resolve: func(string) (shuttleengine.ModelChoice, error) {
			return shuttleengine.ModelChoice{Engine: "claude"}, nil
		},
		KeepWarmCap: func(string) time.Duration { return 4 * time.Minute },
	}
	h.d.deps.Report.Level = func(string) (AutonomyLevel, error) { return level, nil }
	load := h.d.deps.LoadConfig
	h.d.deps.LoadConfig = func() (Config, error) {
		cfg, err := load()
		cfg.Piecer, cfg.PiecerTimeoutMin, cfg.OrchWakeBatched = "haiku", p.timeoutMin, "landing,lym-settle"
		return cfg, err
	}
	h.d.deps.RecordEvents = func(drafts ...hubevents.Draft) error {
		for _, draft := range drafts {
			p.events = append(p.events, fmt.Sprintf("%s/%s/%s/%s", draft.Kind, draft.Actor, draft.Class, draft.Delivery))
		}
		return nil
	}
	return p
}

// piecers returns the piecers the harness's state record holds.
func piecers(h *passHarness) []PiecerState {
	h.t.Helper()
	current, _, err := ReadState(h.d.geom.StatePath)
	if err != nil {
		h.t.Fatalf("ReadState() = %v; want nil", err)
	}
	return current.Piecers
}

// writeVerdict writes body as the verdict of the one piecer in flight.
func writeVerdict(h *passHarness, body string) {
	h.t.Helper()
	inFlight := piecers(h)
	if len(inFlight) != 1 {
		h.t.Fatalf("piecers in flight = %d; want 1", len(inFlight))
	}
	if err := os.WriteFile(filepath.Join(inFlight[0].Dir, piecerVerdictFile), []byte(body), 0o644); err != nil {
		h.t.Fatalf("WriteFile() = %v; want nil", err)
	}
}

// chasePiecers returns the piecers in flight that took a chase, leaving out those that took a run notice.
func chasePiecers(h *passHarness) []PiecerState {
	h.t.Helper()
	var chased []PiecerState
	for _, piecer := range piecers(h) {
		if piecer.Class == hubevents.ClassChase {
			chased = append(chased, piecer)
		}
	}
	return chased
}

func TestPiecer_TheDobbyNudgesTheAgentBeforeAPiecerTakesAnIdleStall(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const agent = "ly:task:impl"
	tests := []struct {
		name string
		// reading is what each read of the nudge's reply reports.
		reading NudgeReading
		// grewBefore grows the child's history after the idle stall opens and before the nudge.
		grewBefore bool
		// moves gives the agent fresh activity right after the nudge, so the idle stall ends.
		moves bool
		// advances grows the child's history right after the nudge, so the run leaves the row visit.
		advances bool
		// before and after are the probes after the nudge: no chase piecer starts by the first.
		before, after time.Duration
		// wantLineEnd is how the line of the one chase piecer started by the second probe ends, empty for no piecer.
		wantLineEnd string
		// wantSettles are the settle events recorded, as kind/actor/class/delivery.
		wantSettles []string
		// awaiting puts the child's row in a declared wait, which the nudge takes no idle stall of.
		awaiting bool
	}{
		{
			name:     "ADeclaredWaitLeavesTheQuietNoticeToAPiecer",
			awaiting: true,
		},
		{
			name:        "NoReplyHandsTheStallOnOnceTheWaitEnds",
			before:      9 * time.Minute,
			after:       2 * time.Minute,
			wantLineEnd: ", which gave no reply within 10 minutes",
		},
		{
			name:        "AReplyIsCarriedInTheLineOnceTheWaitEnds",
			reading:     NudgeReading{Replied: true, Reply: "waiting on\nthe gate"},
			before:      9 * time.Minute,
			after:       2 * time.Minute,
			wantLineEnd: ", which replied: waiting on the gate",
		},
		{
			name:        "AnUnansweredNudgeHandsTheStallOnAtOnce",
			reading:     NudgeReading{Unanswered: true},
			after:       time.Minute,
			wantLineEnd: ", which gave no reply: creel recorded the nudge unanswered or returned it",
		},
		{
			name:        "FreshActivityAtTheSameRowVisitSettlesNothingAndIsNotNudgedAgain",
			reading:     NudgeReading{Replied: true, Reply: "reading the mail"},
			moves:       true,
			before:      46 * time.Minute,
			after:       11 * time.Minute,
			wantLineEnd: ", which replied: reading the mail",
		},
		{
			name:        "HistoryThatGrewBeforeTheNudgeIsNoMoveAfterIt",
			grewBefore:  true,
			before:      9 * time.Minute,
			after:       2 * time.Minute,
			wantLineEnd: ", which gave no reply within 10 minutes",
		},
		{
			name:        "ARunThatLeavesTheRowVisitIsSettled",
			moves:       true,
			advances:    true,
			after:       time.Minute,
			wantSettles: []string{"settle//lym-settle/batched"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, f, _ := newKnockOffHarness(t)
			p := wirePiecer(t, h, AutonomyFull)
			f.runs = []AgentRun{{Producer: agent, LastActivity: h.clock.now()}}
			var nudges []string
			h.d.deps.KnockOff.Nudge = func(_ context.Context, slug, to, text string) (int64, error) {
				nudges = append(nudges, slug+" "+to+" "+text)
				return 41, nil
			}
			h.d.deps.KnockOff.NudgeReply = func(_ context.Context, id int64) (NudgeReading, error) {
				if id != 41 {
					t.Errorf("NudgeReply(%d); want the nudge's id 41", id)
				}
				return tt.reading, nil
			}

			if tt.awaiting {
				h.d.deps.KnockOff.AwaitRows = []string{f.child.CurrentProducer}
			}

			h.probeAfter(46 * time.Minute)
			if tt.awaiting {
				if inFlight := piecers(h); len(inFlight) != 1 || inFlight[0].Class != hubevents.ClassRunNotice {
					t.Errorf("piecers %+v once the quiet notice's condition held in a declared wait; want one for the run notice", inFlight)
				}
				return
			}
			if inFlight := piecers(h); len(inFlight) != 0 {
				t.Fatalf("piecers %+v once the quiet notice's condition held; want none, since the nudge takes the idle episode", inFlight)
			}
			if tt.grewBefore {
				f.child.HistoryLen++
			}
			h.probeAfter(11 * time.Minute)
			if len(nudges) != 1 || !strings.HasPrefix(nudges[0], "task "+agent+" "+nudgePrefix+" task: ") || len(chasePiecers(h)) != 0 {
				t.Fatalf("nudges %q, chase piecers %d once the chase fell due; want one nudge to %s and no piecer", nudges, len(chasePiecers(h)), agent)
			}
			if tt.moves {
				f.runs[0].LastActivity = h.clock.now()
			}
			if tt.advances {
				f.child.HistoryLen++
			}
			if tt.before > 0 {
				h.probeAfter(tt.before)
				if len(chasePiecers(h)) != 0 {
					t.Fatalf("chase piecers %d before the wait ended; want none", len(chasePiecers(h)))
				}
			}
			h.probeAfter(tt.after)

			chased := chasePiecers(h)
			switch {
			case tt.wantLineEnd == "" && len(chased) != 0:
				t.Errorf("chase piecers = %+v; want none", chased)
			case tt.wantLineEnd != "" && (len(chased) != 1 || !strings.HasSuffix(chased[0].Line, tt.wantLineEnd)):
				t.Errorf("chase piecers = %+v; want one whose line ends with %q", chased, tt.wantLineEnd)
			}
			if len(nudges) != 1 {
				t.Errorf("nudges = %q; want only the first", nudges)
			}
			var settles []string
			for _, event := range p.events {
				if strings.HasPrefix(event, hubevents.KindSettle+"/") {
					settles = append(settles, event)
				}
			}
			if diff := cmp.Diff(tt.wantSettles, settles); diff != "" {
				t.Errorf("settle events mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestPiecer_RunNotice(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const runNoticeWake = "run-notice//run-notice/wake"
	tests := []struct {
		name string
		// level is what the batched report reads the run at, unset reading full.
		level AutonomyLevel
		// verdict is the piecer's verdict file, written after its start; empty writes none.
		verdict string
		// after acts between the verdict and the tick that settles the piecer.
		after func(h *passHarness, f *noticeFake)
		// started is how many piecers start; tail is how the one notice the orch gets ends, empty for none.
		started int
		tail    string
		events  []string
		// settleLine opens the line that tells the orch of a settled stop, empty for none.
		settleLine string
	}{
		{
			name: "AtHaltsASettledVerdictWakesTheOrchWithThePiecersCall", level: AutonomyHalts,
			verdict: "verdict: settled\nverb: respawn\nwhy: the driver strand had died\n",
			started: 1, events: []string{"settle/piecer/lym-settle/wake"}, settleLine: "[dobby piecer] task: the piecer settled",
		},
		{
			name:    "ASettledVerdictRecordsThePiecersCallAsABatchedLymSettle",
			verdict: "verdict: settled\nverb: respawn\nwhy: the driver strand had died; lym loom start brought it back\n",
			started: 1, events: []string{"settle/piecer/lym-settle/batched"},
		},
		{
			name:    "AVerdictWhoseUnquotedWhyHoldsAColonIsRead",
			verdict: "verdict: settled\nverb: respawn\nwhy: the driver strand had died: lym loom start brought it back\n",
			started: 1, events: []string{"settle/piecer/lym-settle/batched"},
		},
		{
			name:    "ABrokenVerdictsYAMLWordsAreDecodedAndALaterKeyLineKeepsTheFirst",
			verdict: "verdict: \"settled\" # done\nverb: |-\n  respawn\nwhy: the driver strand had died: lym loom start brought it back\nverb: was dead\n",
			started: 1, events: []string{"settle/piecer/lym-settle/batched"},
		},
		{
			name:    "AnEscalateSendsTheNoticeOnWithItsQuestion",
			verdict: "verdict: escalate\nwhy: the driver dies at once\nquestion: Hold the run or file a selfreport? I recommend the hold.\n",
			started: 1, tail: "; the piecer escalated: Hold the run or file a selfreport? I recommend the hold.", events: []string{runNoticeWake},
		},
		{
			name:    "APiecerPastItsDeadlineHandsTheStopOn",
			after:   func(h *passHarness, _ *noticeFake) { h.advance(11 * time.Minute) },
			started: 1, tail: "; the piecer wrote no verdict by its deadline", events: []string{runNoticeWake},
		},
		{
			name:    "AVerbThePiecerHasNotHandsTheStopOn",
			verdict: "verdict: settled\nverb: cancel\nwhy: the run is stuck\n",
			after:   func(h *passHarness, _ *noticeFake) { h.advance(11 * time.Minute) },
			started: 1, tail: "; the piecer's verdict does not read: a settled verdict names the verb \"cancel\", which is none of `resume`, `respawn`, `nudge`, `goto`, `hold`, `none`",
			events: []string{runNoticeWake},
		},
		{
			name:    "AStopWhoseRunMovedOnIsDroppedAfterItsEscalate",
			verdict: "verdict: escalate\nwhy: unsure\nquestion: Resume it?\n",
			after:   func(_ *passHarness, f *noticeFake) { f.child.HistoryLen = 5 },
			started: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, f := newNoticeHarness(t)
			level := tt.level
			if level == "" {
				level = AutonomyFull
			}
			p := wirePiecer(t, h, level)
			f.alive = false
			h.advance(driverStartGrace)
			h.tick(true)
			if got := len(p.shuttle.started); got != tt.started {
				t.Fatalf("piecers started = %d; want %d", got, tt.started)
			}
			if tt.started > 0 {
				spec := p.shuttle.started[0]
				if spec.Role != PiecerRole || !strings.Contains(spec.Prompt, "[dobby notice] task: running at Plan-Write; driver strand is dead") {
					t.Errorf("piecer spec role %q, prompt naming the notice %v; want %q and true", spec.Role, strings.Contains(spec.Prompt, "[dobby notice]"), PiecerRole)
				}
				// Half of the harness piecer's ten minutes is above its four-minute keep-warm cap, so the nudge verb waits four.
				if want := "lym creel post --wait-reply --timeout 4m0s <agent>"; !strings.Contains(spec.Prompt, want) {
					t.Errorf("piecer prompt holds %q = false; want true", want)
				}
				if spec.ContextCap != 100000 {
					t.Errorf("piecer spec ContextCap = %d; want 100000", spec.ContextCap)
				}
				if run, found, err := PiecerRun(h.d.geom.StatePath, piecerStrand); err != nil || !found || run != "task" {
					t.Errorf("PiecerRun(%q) = %q, %v, %v; want %q, true, nil", piecerStrand, run, found, err, "task")
				}
				if got := h.runNotices(); len(got) != 0 {
					t.Errorf("run notices while the piecer works = %q; want none", got)
				}
				if tt.verdict != "" {
					writeVerdict(h, tt.verdict)
				}
				if tt.after != nil {
					tt.after(h, f)
				}
				h.tick(true)
				if left := piecers(h); len(left) != 0 {
					t.Errorf("piecers left = %+v; want none", left)
				}
				if len(p.shuttle.stopped) != 1 {
					t.Errorf("strands stopped = %q; want the piecer's", p.shuttle.stopped)
				}
			}
			notices := h.runNotices()
			switch {
			case tt.tail == "" && len(notices) != 0:
				t.Errorf("run notices = %q; want none", notices)
			case tt.tail != "" && (len(notices) != 1 || !strings.HasSuffix(notices[0], tt.tail)):
				t.Errorf("run notices = %q; want one ending %q", notices, tt.tail)
			}
			settled := slices.DeleteFunc(slices.Clone(h.fake.notices), func(line string) bool { return !strings.HasPrefix(line, piecerLinePrefix) })
			switch {
			case tt.settleLine == "" && len(settled) != 0:
				t.Errorf("settle lines = %q; want none", settled)
			case tt.settleLine != "" && (len(settled) != 1 || !strings.HasPrefix(settled[0], tt.settleLine)):
				t.Errorf("settle lines = %q; want one opening %q", settled, tt.settleLine)
			}
			if diff := cmp.Diff(tt.events, p.events); diff != "" {
				t.Errorf("events mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestPiecer_AVerdictThatDoesNotParseWaitsForTheDeadline(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	h, f := newNoticeHarness(t)
	p := wirePiecer(t, h, AutonomyFull)
	f.alive = false
	h.advance(driverStartGrace)
	h.tick(true)
	writeVerdict(h, "verdict: [settled\n")
	h.tick(true)
	if len(piecers(h)) != 1 || len(p.shuttle.stopped) != 0 || len(h.runNotices()) != 0 {
		t.Fatalf("piecers left %d, strands stopped %q, notices %q before the deadline; want 1, none and none",
			len(piecers(h)), p.shuttle.stopped, h.runNotices())
	}
	h.advance(11 * time.Minute)
	h.tick(true)
	if notices := h.runNotices(); len(notices) != 1 || !strings.Contains(notices[0], "; the piecer's verdict does not read: ") {
		t.Errorf("run notices after the deadline = %q; want one naming the unread verdict", notices)
	}
}

func TestPiecer_ChaseOfAnUnsettledHalt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// run sets the child up and drives the chase to its end.
		run func(t *testing.T, h *passHarness, f *noticeFake, s *knockOffFake, p *piecerFake)
	}{
		{
			name: "AnUnsettledHaltGoesToAPiecerAndReachesTheOrchOnItsEscalate",
			run: func(t *testing.T, h *passHarness, f *noticeFake, s *knockOffFake, p *piecerFake) {
				p.timeoutMin = 30
				stoppedAt(h, f, "blocked", "Code-Review")
				h.tick(true)
				h.probeAfter(11 * time.Minute)
				if len(p.shuttle.started) != 1 || len(s.orch) != 0 {
					t.Fatalf("piecers started %d, orch lines %q at the chase; want 1 and none", len(p.shuttle.started), s.orch)
				}

				// The chase's knock-off post would fall due here, but the piecer still works on the stall.
				h.probeAfter(15 * time.Minute)
				if len(s.slack) != 0 || len(s.orch) != 0 {
					t.Fatalf("Slack posts %q, orch lines %q while the piecer works; want none", s.slack, s.orch)
				}

				writeVerdict(h, "verdict: escalate\nwhy: the stop names a review finding\nquestion: Rule on the finding?\n")
				h.tick(true)
				if len(s.orch) != 1 || !strings.HasPrefix(s.orch[0], chasePrefix+" task unsettled-Code-Review-4-0:") || !strings.HasSuffix(s.orch[0], "; the piecer escalated: Rule on the finding?") {
					t.Fatalf("orch lines = %q; want the chase line with the piecer's question", s.orch)
				}

				// The next chase counts its interval from the hand-on, and the knock-off post follows it by one more.
				h.probeAfter(5 * time.Minute)
				if len(s.slack) != 0 || len(s.orch) != 1 {
					t.Fatalf("Slack posts %q, orch lines %q five minutes after the hand-on; want none and the one line", s.slack, s.orch)
				}
				h.probeAfter(6 * time.Minute)
				if len(s.slack) != 0 || len(s.orch) != 2 {
					t.Fatalf("Slack posts %q, orch lines %q eleven minutes after the hand-on; want none and the chase again", s.slack, s.orch)
				}
				h.probeAfter(11 * time.Minute)
				if len(s.slack) != 1 {
					t.Errorf("Slack posts an interval after the second chase = %q; want one", s.slack)
				}
			},
		},
		{
			name: "AHaltHandedToTheOrchIsChasedToTheOrchAndStartsNoPiecer",
			run: func(t *testing.T, h *passHarness, f *noticeFake, s *knockOffFake, p *piecerFake) {
				haltAt(h, f, "Code-Review/k1", "orch")
				h.probeAfter(11 * time.Minute)
				if len(p.shuttle.started) != 0 || len(s.orch) != 1 || !strings.HasPrefix(s.orch[0], chasePrefix+" task Code-Review/k1:") {
					t.Errorf("piecers started %d, orch lines %q; want 0 and the halt's chase line", len(p.shuttle.started), s.orch)
				}
			},
		},
		{
			name: "AnAgentsOpenQuestionIsChasedToTheOrchAndStartsNoPiecer",
			run: func(t *testing.T, h *passHarness, f *noticeFake, s *knockOffFake, p *piecerFake) {
				f.child = ChildReading{State: childStateRunning, CurrentProducer: "Code-Fix", Modified: h.clock.now(), PairDir: "/wt/task"}
				s.questions = []QuestionReading{{ID: 7, From: "ly:task:driver", Asked: h.clock.now()}}
				h.probeAfter(11 * time.Minute)
				if len(p.shuttle.started) != 0 || len(s.orch) != 1 || !strings.HasPrefix(s.orch[0], chasePrefix+" task question-7:") {
					t.Errorf("piecers started %d, orch lines %q; want 0 and the question's chase line", len(p.shuttle.started), s.orch)
				}
			},
		},
		{
			name: "AStopHandedOnWhileTheOrchIsUnreachableSurvivesFastTicksAndIsSentOnAProbeTick",
			run: func(t *testing.T, h *passHarness, f *noticeFake, s *knockOffFake, p *piecerFake) {
				stoppedAt(h, f, "blocked", "Code-Review")
				h.tick(true)
				h.probeAfter(11 * time.Minute)
				writeVerdict(h, "verdict: escalate\nwhy: unsure\nquestion: Rule on the finding?\n")
				down := errors.New("orch down")
				s.orchFails = []error{down, down, down, down, down}
				for range 4 {
					h.tick(false)
				}
				h.tick(true)
				s.orchFails = nil
				h.tick(true)
				if len(s.orch) != 1 || !strings.HasSuffix(s.orch[0], "; the piecer escalated: Rule on the finding?") {
					t.Errorf("orch lines = %q; want the one chase line with the piecer's question", s.orch)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, f, s := newKnockOffHarness(t)
			p := wirePiecer(t, h, AutonomyFull)
			tt.run(t, h, f, s, p)
		})
	}
}

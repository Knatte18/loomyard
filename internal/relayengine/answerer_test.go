// answerer_test.go pins the relay's answerer over a real creel store driven in process and a fake agent shuttle:
// its start on a question, its answer and its hand-ons, at the lowest autonomy level.
// It pins too what becomes of the asker's held-turn notice while the answerer works.

package relayengine_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/relayengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/creelfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	// answererTimeoutMin is the beam.answerer_timeout_min the module reads.
	answererTimeoutMin = 15
	// raddleStrand is a raddle agent of the run, whose questions only the orch settles.
	raddleStrand = "ly:p:raddle"
)

// shuttleFake is a fake agent shuttle: it records each spec it starts and each strand it stops.
type shuttleFake struct {
	started []shuttleengine.Spec
	stopped []string
}

func (s *shuttleFake) EngineName(shuttleengine.ModelChoice) (string, error) { return "claude", nil }

// Start records spec and returns a GUID numbered by the specs recorded so far.
func (s *shuttleFake) Start(spec shuttleengine.Spec) (string, error) {
	s.started = append(s.started, spec)
	return fmt.Sprintf("guid-%d", len(s.started)), nil
}

// LineUndelivered reads every line as taken.
func (s *shuttleFake) LineUndelivered(string) (dobbyengine.AgentLineReading, error) {
	return dobbyengine.AgentLineReading{Taken: true}, nil
}

// StopStrand records guid as stopped.
func (s *shuttleFake) StopStrand(guid string) error {
	s.stopped = append(s.stopped, guid)
	return nil
}

func (s *shuttleFake) UsageLimitWaitWithin(string, time.Time, time.Time) (time.Duration, error) {
	return 0, nil
}

// withAnswerer gives w's module answerer seams over shuttle.
func (w *relayWorld) withAnswerer(shuttle *shuttleFake) {
	w.answerer = relayengine.AnswererDeps{
		Shuttle: shuttle,
		Resolve: func(string) (shuttleengine.ModelChoice, error) {
			return shuttleengine.ModelChoice{Engine: "claude"}, nil
		},
		LoadConfig: func() (dobbyengine.Config, error) {
			return dobbyengine.Config{Answerer: "sonnet", AnswererTimeoutMin: answererTimeoutMin}, nil
		},
		Run: func(string) (relayengine.AnswererRun, error) {
			return relayengine.AnswererRun{WorktreeDir: "/hub/p", DecisionRecordPath: "/hub/p/record.md", PlanDir: "/hub/p/plan"}, nil
		},
	}
}

// writeVerdict writes document as the verdict of the answerer shuttle started last.
func writeVerdict(t *testing.T, shuttle *shuttleFake, document string) {
	t.Helper()
	path := shuttle.started[len(shuttle.started)-1].OutputFiles[0]
	if err := os.WriteFile(path, []byte(document), 0o644); err != nil {
		t.Fatalf("os.WriteFile(%q) = %v; want nil", path, err)
	}
}

// forwardFileOf reads the forward file the line forward names after prefix, and returns its content.
func forwardFileOf(t *testing.T, forward creelengine.Message, prefix string) string {
	t.Helper()
	path := strings.TrimPrefix(forward.Body, prefix)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = %v; want nil", path, err)
	}
	return string(raw)
}

func TestRelay_AnswersAQuestionAtEveryLevel(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const questionPrefix = "[relay] question p: "
	w := newRelayWorld(t, stopclass.LevelOff)
	shuttle := &shuttleFake{}
	w.withAnswerer(shuttle)
	module := w.newRelay()

	// A directory no answerer entry names, as a start that failed before its record leaves, goes at the next tick.
	stray := filepath.Join(w.paths.AnswerersDir, "99")
	if err := os.MkdirAll(stray, 0o755); err != nil {
		t.Fatalf("os.MkdirAll(%q) = %v; want nil", stray, err)
	}
	w.tick(module)
	assertRemoved(t, stray, "no answerer entry names it")

	// A question starts one read-only answerer on its own verdict file.
	// Nothing reaches the orch, not even the notice that the asker is held on its question.
	first := w.post("may I run the two measurement calls?", true)
	w.tick(module)
	w.postHeldNotice("waiting for the answer on the measurement calls")
	w.tick(module)
	if len(shuttle.started) != 1 {
		t.Fatalf("the module started %d answerers for one question; want 1", len(shuttle.started))
	}
	spec := shuttle.started[0]
	if !spec.ReadOnly || len(spec.OutputFiles) != 1 || filepath.Base(spec.OutputFiles[0]) != "verdict.yaml" {
		t.Errorf("answerer spec = ReadOnly %v, OutputFiles %v; want a read-only launch writing one verdict.yaml", spec.ReadOnly, spec.OutputFiles)
	}
	if spec.Role != "answerer" || !strings.Contains(spec.Prompt, "may I run the two measurement calls?") {
		t.Errorf("answerer spec = Role %q with a prompt lacking the question; want role answerer quoting it", spec.Role)
	}
	if mail := w.readAll(orchStrand); len(mail) != 0 {
		t.Errorf("the orch holds %d lines while the answerer works; want 0", len(mail))
	}

	// An answer is relayed to the asker as the module's reply, quoting it under the instruction.
	writeVerdict(t, shuttle, "verdict: answer\nanswer: \"yes, both calls; the record's Goal allows them\"\n")
	w.tick(module)
	replies := w.readAll(askerStrand)
	if len(replies) != 1 || replies[0].From != relaySender || replies[0].ReplyTo != first ||
		!strings.Contains(replies[0].Body, "yes, both calls; the record's Goal allows them") ||
		!strings.Contains(replies[0].Body, "answerer's reading of your run's records") {
		t.Errorf("the asker's mail = %+v; want one reply to #%d from %s quoting the answer under its instruction", replies, first, relaySender)
	}
	if len(shuttle.stopped) != 1 || shuttle.stopped[0] != "guid-1" {
		t.Errorf("stopped strands = %v; want [guid-1]", shuttle.stopped)
	}
	if mail := w.readAll(orchStrand); len(mail) != 0 {
		t.Errorf("the orch holds %+v once the answer was relayed; want nothing, the held-turn notice dropped", mail)
	}
	assertRemoved(t, filepath.Dir(spec.OutputFiles[0]), "the answerer's answer was relayed")

	// An escalate hands the question on to the orch, its reason quoted under the question.
	// A reason given as a list reads as one reason, its items joined.
	// It is the orch's only mail: the held-turn notice batched while the answerer worked says nothing more.
	w.post("which schema?", true)
	w.tick(module)
	w.postHeldNotice("waiting for the schema")
	w.tick(module)
	if mail := w.readAll(orchStrand); len(mail) != 0 {
		t.Errorf("the orch holds %+v while the answerer works; want nothing", mail)
	}
	writeVerdict(t, shuttle, "verdict: escalate\nreason:\n  - the record leaves the schema open\n  - the plan: names none\n")
	w.tick(module)
	handedOn := w.readAll(orchStrand)
	if len(handedOn) != 1 {
		t.Errorf("the orch holds %+v once the question was handed on; want the question alone", handedOn)
	}
	escalated := forwardFileOf(t, lineOpening(t, handedOn, questionPrefix), questionPrefix)
	if header, _, _ := strings.Cut(escalated, "\n"); header != "kind: question; verdict: orch" {
		t.Errorf("escalated forward's first line = %q; want %q", header, "kind: question; verdict: orch")
	}
	for _, want := range []string{"which schema?", "the answerer escalated: the record leaves the schema open; the plan: names none", "with the narrower reading"} {
		if !strings.Contains(escalated, want) {
			t.Errorf("escalated forward lacks %q:\n%s", want, escalated)
		}
	}
	assertRemoved(t, filepath.Dir(shuttle.started[1].OutputFiles[0]), "the answerer handed its question on")

	// An answerer past its deadline is stopped, and its question goes on to the orch with that reason.
	w.post("which index?", true)
	w.tick(module)
	w.tickAt(module, w.clock.Now().Add(answererTimeoutMin*time.Minute+time.Second))
	late := forwardFileOf(t, w.forwardOf(questionPrefix), questionPrefix)
	if !strings.Contains(late, "the answerer wrote no verdict by its deadline") {
		t.Errorf("the late answerer's forward lacks its reason:\n%s", late)
	}
	if len(shuttle.started) != 3 || len(shuttle.stopped) != 3 {
		t.Errorf("the module started %d and stopped %d answerers; want 3 and 3", len(shuttle.started), len(shuttle.stopped))
	}

	// An answer creel refuses to relay goes on to the orch with the question.
	w.post("which lock?", true)
	w.tick(module)
	writeVerdict(t, shuttle, "verdict: answer\nanswer: the lock the record names\n")
	w.refuseReplies = true
	w.tick(module)
	w.refuseReplies = false
	if refused := forwardFileOf(t, w.forwardOf(questionPrefix), questionPrefix); !strings.Contains(refused, "the lock the record names") {
		t.Errorf("the refused answer's forward lacks the answer:\n%s", refused)
	}

	// A second module over the same paths stands for a restart and relays the answer of an answerer it did not start.
	w.readAll(askerStrand)
	restartedOn := w.post("which cache?", true)
	w.tick(module)
	writeVerdict(t, shuttle, "verdict: answer\nanswer: the cache the plan names\n")
	restarted := w.newRelay()
	w.tick(restarted)
	relayed := w.readAll(askerStrand)
	if len(relayed) != 1 || relayed[0].ReplyTo != restartedOn || !strings.Contains(relayed[0].Body, "the cache the plan names") {
		t.Errorf("the asker's mail after the restart = %+v; want one reply to #%d quoting the answer", relayed, restartedOn)
	}

	// A raddle agent's question starts no answerer and reaches the orch once, as a question forward.
	w.del.SetStrands(creelfake.HookStrand(orchStrand), creelfake.HookStrand(askerStrand), creelfake.HookStrand(raddleStrand))
	if _, err := w.store.PostWith(creelengine.StrandSender(raddleStrand), relaySender, "approve the split at proposal.json?", creelengine.PostOptions{
		ExpectReply: true, Tags: creelengine.PostTags{Fallback: orchStrand, Run: runSlug},
	}); err != nil {
		t.Fatalf("PostWith(%s -> %s) = %v; want nil", raddleStrand, relaySender, err)
	}
	w.tick(restarted)
	if len(shuttle.started) != 5 {
		t.Errorf("the module started %d answerers once the raddle agent asked; want 5, none for the raddle question", len(shuttle.started))
	}
	approval := forwardFileOf(t, w.forwardOf(questionPrefix), questionPrefix)
	if header, _, _ := strings.Cut(approval, "\n"); header != "kind: question; verdict: orch" || !strings.Contains(approval, "approve the split at proposal.json?") {
		t.Errorf("the raddle question's forward opens %q; want %q, quoting the question:\n%s", header, "kind: question; verdict: orch", approval)
	}

	// An answerer whose run left the dobby is stopped, and its question is settled unanswered.
	orphaned := w.post("which queue?", true)
	w.tick(restarted)
	w.listedRuns = nil
	w.tick(restarted)
	if want := "guid-6"; len(shuttle.stopped) != 6 || shuttle.stopped[5] != want {
		t.Errorf("stopped strands = %v; want %s last of 6", shuttle.stopped, want)
	}
	assertSettled(t, w, orphaned)

	// A question asking for a step only the operator can take goes on to the orch,
	// and the step goes on the board as one user note naming its command.
	// The note closes once the run has moved on from the row and row exits it asked at.
	w.listedRuns = []string{runSlug}
	board := &boardNotes{t: t, notes: map[string]map[string]any{}}
	status := relayengine.RunStatus{State: shedengine.StateRunning, Row: "Darn-Write", RowExits: 4}
	w.verb = board.run
	w.runState = func(string) (relayengine.RunStatus, bool, error) { return status, true, nil }
	stepped := w.newRelay()
	w.post("please have the operator run lym peer join on my peer", true)
	w.tick(stepped)
	writeVerdict(t, shuttle, "verdict: escalate\nreason: only the operator can join a peer\noperator_step: \"`lym peer join`\"\n")
	w.tick(stepped)
	w.tick(stepped)
	if handed := forwardFileOf(t, w.forwardOf(questionPrefix), questionPrefix); !strings.Contains(handed, "the answerer escalated: only the operator can join a peer") {
		t.Errorf("the operator step's forward lacks the answerer's reason:\n%s", handed)
	}
	if board.upserts != 1 || len(board.notes) != 1 {
		t.Fatalf("the relay filed %d user notes, %d kept; want 1 and 1", board.upserts, len(board.notes))
	}
	var filed map[string]any
	for _, note := range board.notes {
		filed = note
	}
	if labels := fmt.Sprint(filed["labels"]); labels != "[user]" || !strings.Contains(fmt.Sprint(filed["body"]), "The step: `lym peer join`") {
		t.Errorf("the filed note = %v; want a note labelled [user] whose body names the step `lym peer join`", filed)
	}
	w.tick(stepped)
	if got := filed["status"]; got != nil {
		t.Errorf("the note's status while the run stands where it asked = %v; want none set", got)
	}
	status.State = shedengine.StateBlocked
	w.tick(stepped)
	if got := filed["status"]; got != nil {
		t.Errorf("the note's status while the run halts at the row it asked at = %v; want none set", got)
	}
	status.RowExits = 5
	w.tick(stepped)
	if got := filed["status"]; got != "done" {
		t.Errorf("the note's status once the run moved on = %v; want done", got)
	}
}

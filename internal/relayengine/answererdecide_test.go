// answererdecide_test.go pins the relay's answerer deciding a question, over the built lym on a real hub pair.
// It covers the entry the answerer records, and the hand-on of a decision the verb refuses or never answers.

package relayengine_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/relayengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// lymChild runs the relay's `lym` children as the built binary, recording each call's arguments.
type lymChild struct {
	exe, dir, caller string
	// timeout bounds the next children; one too short to start a child leaves the call unanswered.
	timeout time.Duration
	calls   [][]string
}

// run records args, runs the built binary with them, and decodes the envelope it prints into envelope.
func (c *lymChild) run(_ context.Context, envelope any, args ...string) error {
	c.calls = append(c.calls, args)
	env := []string{agentname.StrandNameEnv + "=" + c.caller, "FABRIC_SKIP_PUSH=1", "BOARD_SKIP_PUSH=1"}
	stdout, stderr, _, err := lymbin.RunWithEnvSplit(c.exe, c.dir, env, c.timeout, args...)
	if err != nil {
		return err
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), envelope); err != nil {
		return fmt.Errorf("lym %v printed no envelope: %w: %s", args, err, stderr)
	}
	return nil
}

// seedDecidableRun gives pair a tapestry run standing blocked at Plan-Write with a committable decision record.
func seedDecidableRun(t *testing.T, pair *lymcwd.Location) {
	t.Helper()
	recorded, found, err := fabricengine.ReadOrigin(pair)
	if err != nil || !found {
		t.Fatalf("ReadOrigin() = found %v, %v; want the pair's origin record", found, err)
	}
	seed := shedrun.Seed{Recipe: shedrun.RecipeTapestry, Driver: shedrun.DriverGo, Params: map[string]string{loomshed.SeedParentParam: recorded.ParentBranch}}
	if err := shedrun.WriteSeed(pair, shedrun.SelfRunID, seed); err != nil {
		t.Fatalf("WriteSeed() = %v; want nil", err)
	}
	writeStatus(t, pair, shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: loomshed.NamePlanWrite})
	recordPath := loomengine.DiscussionDecisionRecord(pair)
	if err := os.MkdirAll(filepath.Dir(recordPath), 0o755); err != nil {
		t.Fatalf("os.MkdirAll(%q) = %v; want nil", filepath.Dir(recordPath), err)
	}
	for path, content := range map[string][]byte{
		recordPath:                            loomshed.BoardRecord("Measure the calls."),
		loomengine.DiscussionSupportLog(pair): loomshed.StoredRecordSupportLog(),
	} {
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatalf("os.WriteFile(%q) = %v; want nil", path, err)
		}
	}
}

// writeStatus writes status as the status of pair's own run.
func writeStatus(t *testing.T, pair *lymcwd.Location, status shedengine.Status) {
	t.Helper()
	lockPath := shedrun.StatusLock(pair, shedrun.SelfRunID)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatalf("os.MkdirAll(%q) = %v; want nil", filepath.Dir(lockPath), err)
	}
	if err := state.WriteJSON(shedrun.StatusFile(pair, shedrun.SelfRunID), lockPath, status); err != nil {
		t.Fatalf("WriteJSON(status) = %v; want nil", err)
	}
}

func TestRelay_RecordsTheAnswerersDecision(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const questionPrefix = "[relay] question p: "
	hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, hub, runSlug)
	pair, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree(runSlug))
	if err != nil {
		t.Fatalf("ResolveWorktree() = %v; want nil", err)
	}
	seedDecidableRun(t, pair)
	caller, err := relayengine.Sender(hubforge.TestShortname, "")
	if err != nil {
		t.Fatalf("Sender() = %v; want nil", err)
	}
	const childTimeout = 2 * time.Minute
	child := &lymChild{exe: lymbin.Build(t), dir: hub.Location.AnchorPath(), caller: caller, timeout: childTimeout}

	w := newRelayWorld(t, stopclass.LevelHalts)
	shuttle := &shuttleFake{}
	w.withAnswerer(shuttle)
	w.verb = child.run
	module := w.newRelay()
	// The relay's first tick opens its mailbox, which a post to it needs.
	w.tick(module)

	// A decide verdict has lym record the decision under the relay's answerer label, then answers the asker with it.
	// The orch gets no mail: the decision is listed in its batched report.
	decidedOn := w.post("the record's Calls lack --all while its Question asks for the whole tree; may I add --all?", true)
	w.tick(module)
	writeVerdict(t, shuttle, "verdict: decide\ntitle: Measure the whole tree\ndecision: Add --all to the recorded calls.\n"+
		"rationale: The Question asks for the whole tree.\nrests_on: the record's Question\n")
	w.tick(module)
	wantAdd := []string{
		"loom", "decision", "add", runSlug, "--by", "answerer", "--title", "Measure the whole tree",
		"--decision", "Add --all to the recorded calls.", "--rationale", "The Question asks for the whole tree. It rests on: the record's Question",
	}
	if len(child.calls) != 1 || !slices.Equal(child.calls[0], wantAdd) {
		t.Errorf("the relay ran lym %q; want one call, %q", child.calls, wantAdd)
	}
	record, err := os.ReadFile(loomengine.DiscussionDecisionRecord(pair))
	if err != nil {
		t.Fatalf("os.ReadFile(decision record) = %v; want nil", err)
	}
	for _, want := range []string{"Added after Discussion (answerer, ", "): Measure the whole tree"} {
		if !strings.Contains(string(record), want) {
			t.Errorf("the decision record lacks %q:\n%s", want, record)
		}
	}
	decided := w.readAll(askerStrand)
	if len(decided) != 1 || decided[0].ReplyTo != decidedOn || !strings.Contains(decided[0].Body, `the entry by answerer titled "Measure the whole tree"`) {
		t.Errorf("the asker's mail = %+v; want one reply to #%d naming the recorded entry", decided, decidedOn)
	}
	if mail := w.readAll(orchStrand); len(mail) != 0 {
		t.Errorf("the orch holds %+v once the decision was recorded; want nothing", mail)
	}
	listed := slices.ContainsFunc(w.events, func(event hubevents.Draft) bool {
		return event.Delivery == hubevents.DeliveryBatched && event.What == `recorded the answerer's decision "Measure the whole tree" on question #`+fmt.Sprint(decidedOn)+" from "+askerStrand
	})
	if !listed {
		t.Errorf("the relay's hub events %+v list no recorded decision for the batched report", w.events)
	}

	// A decision the verb refuses, and one whose call ends unanswered, go on to the orch and reach no asker.
	writeStatus(t, pair, shedengine.Status{State: shedengine.StateRunning, CurrentProducer: loomshed.NameDiscussionWrite})
	handedOn := []struct {
		timeout time.Duration
		want    string
	}{
		{childTimeout, "lym's decision add refused the answerer's decision (loom: decision add: " + loomshed.NameDiscussionWrite + " is running and owns the decision record"},
		{time.Nanosecond, "so the record may already hold the answerer's decision"},
	}
	for _, tt := range handedOn {
		child.timeout = tt.timeout
		w.post("the fix is policy data the red-first overlay never swaps; may I record No test seam?", true)
		w.tick(module)
		writeVerdict(t, shuttle, "verdict: decide\ntitle: No test seam in policy data\ndecision: The fix changes policy data alone.\n"+
			"rationale: The overlay swaps no policy file.\nrests_on: the run's diff\n")
		w.tick(module)
		forward := forwardFileOf(t, w.forwardOf(questionPrefix), questionPrefix)
		for _, want := range []string{tt.want, `"No test seam in policy data"`} {
			if !strings.Contains(forward, want) {
				t.Errorf("the handed-on decision's forward lacks %q:\n%s", want, forward)
			}
		}
		if mail := w.readAll(askerStrand); len(mail) != 0 {
			t.Errorf("the asker's mail once the decision was handed on = %+v; want nothing", mail)
		}
	}
}

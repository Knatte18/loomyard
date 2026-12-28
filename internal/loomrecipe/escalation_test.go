// escalation_test.go drives the recipes' Stuck routes and review budgets through the real shed:
// a bounce to the declared target, a block without one, a spent budget up to the hard cap and its accept,
// and the budget New and Routing take from the caller.

package loomrecipe

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/envkit"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// budgetEscalationBudget is the small review budget the escalation rows run with;
// they run under a hard cap one above it.
const budgetEscalationBudget = 2

func TestEscalationAndReviewBudgetFlow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	rows := []struct {
		name  string
		check func(t *testing.T)
	}{
		{"a Stuck Discussion-Bouncer goes on at its declared target", stuckBouncerContinuesAtDeclaredTarget},
		{"a Stuck Weave with no on_stuck blocks the run", stuckWeaveBlocks},
		{"a spent Bouncer budget blocks", spentBouncerBudgetBlocks},
		{"the tapestry perch escalates at the hard cap and settles on an accept", tapestryPerchEscalatesThenAccepts},
		{"the darn perch escalates at the hard cap and settles on an accept", darnPerchEscalatesThenAccepts},
		{"a perch budget of one with auto-accept settles after a passing fix", perchBudgetOneAutoAccepts(
			[]burlerengine.FixResult{{Outcome: shuttleengine.OutcomeDone}}, true)},
		{"a perch budget of one with auto-accept blocks on a failing fix", perchBudgetOneAutoAccepts(
			[]burlerengine.FixResult{
				{Outcome: shuttleengine.OutcomeDone},
				{Outcome: shuttleengine.OutcomeDone},
				{Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{Passed: false, Attempts: 1}},
			}, false)},
		{"a zero Discussion-Review budget settles at once", zeroBudgetSettlesAtOnce(
			3, map[string]int{"Discussion-Review": 0}, loomshed.NameDiscussionBouncer)},
		{"a zero Plan-Review budget settles at once", zeroBudgetSettlesAtOnce(
			3, map[string]int{"Plan-Review": 0}, loomshed.NamePlanBouncer)},
		{"a zero Code-Review budget settles at once", zeroBudgetSettlesAtOnce(
			3, map[string]int{"Code-Review": 0}, loomshed.NameCodeBouncer)},
		{"every segment at 0 settles at once", zeroBudgetSettlesAtOnce(
			0, nil, loomshed.NameDiscussionBouncer, loomshed.NamePlanBouncer, loomshed.NameCodeBouncer)},
		{"a zero darn Code-Review budget settles at once", zeroDarnBudgetSettlesAtOnce},
		{"one budget reaches every review row", budgetReachesReviewRows(nil)},
		{"a segment's budget leaves the others", budgetReachesReviewRows(map[string]int{"Discussion-Review": 1})},
		{"a zero entry is zero rounds", budgetReachesReviewRows(map[string]int{"Plan-Review": 0})},
		{"every segment takes its own budget", budgetReachesReviewRows(
			map[string]int{"Discussion-Review": 1, "Plan-Review": 2, "Code-Review": 9})},
		{"Routing accepts a budget of 0 on every segment", routingAcceptsZeroBudgets},
		{"Routing refuses a negative budget", routingRefusesBudgets(
			map[string]int{"Discussion-Review": 1, "Plan-Review": 1, "Code-Review": -1}, "Code-Review", "-1")},
		{"Routing refuses a segment with no budget", routingRefusesBudgets(
			map[string]int{"Discussion-Review": 1, "Plan-Review": 1}, "Code-Review", "segment-to-perch table")},
		{"New refuses a negative budget", newRefusesSegments(func(env *shedrecipe.Env) {
			env.Segments["Plan-Review"] = shedrecipe.SegmentSettings{MaxBounces: -1, MaxBouncesKey: "plan.max_bounces", ConfigFile: "arras.yaml"}
		}, "Plan-Review", "plan.max_bounces", "arras.yaml")},
		{"New refuses a segment with no Env.Segments entry", newRefusesSegments(func(env *shedrecipe.Env) {
			delete(env.Segments, "Code-Review")
		}, "Code-Review", "segment-to-perch table")},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			row.check(t)
		})
	}
}

// runTapestry builds the tapestry shed over env with Preflight faked, and runs it to its halt.
func runTapestry(t *testing.T, env shedrecipe.Env, paths shedbuild.ShedPaths) shedengine.StepResult {
	t.Helper()

	shed, err := New(shedrun.RecipeTapestry, env, paths)
	if err != nil {
		t.Fatalf("New() error = %v; want nil", err)
	}
	setRowProducer(t, shed, loomshed.NamePreflight, fakeAlwaysDoneProducer{})
	result, err := shedfake.StepToStop(context.Background(), shed)
	if err != nil {
		t.Fatalf("StepToStop() error = %v; want nil", err)
	}
	return result
}

// stuckBouncerContinuesAtDeclaredTarget checks that a run whose every judge round is non-approving
// goes on at Discussion-Bouncer's on_stuck target.
func stuckBouncerContinuesAtDeclaredTarget(t *testing.T) {
	_, env, paths := buildSequenceFixture(t)
	blockBouncerJudge(env)

	result := runTapestry(t, env, paths)

	stuckIdx := slices.IndexFunc(result.History, func(e shedengine.HistoryEntry) bool {
		return e.Producer == loomshed.NameDiscussionBouncer && e.Outcome == shedengine.Stuck
	})
	if stuckIdx == -1 || stuckIdx+1 >= len(result.History) {
		t.Fatalf("history = %+v; want a %s Stuck entry with a following entry", result.History, loomshed.NameDiscussionBouncer)
	}
	if got := result.History[stuckIdx+1].Producer; got != loomshed.NameDiscussionBurlerReview {
		t.Errorf("History[%d].Producer (following the Stuck entry) = %q; want the declared bounce target %q", stuckIdx+1, got, loomshed.NameDiscussionBurlerReview)
	}
}

// stuckWeaveBlocks checks that Weave, a real producer made Stuck by a malformed on-disk batcher config,
// blocks the run with the batcher fault's own cause, as its row declares no on_stuck.
func stuckWeaveBlocks(t *testing.T) {
	_, env, paths := buildSequenceFixture(t)
	writeBatcherConfig(t, env.AnchorPath, "profiles: [not valid yaml\n")

	result := runTapestry(t, env, paths)

	if result.State != shedengine.StateBlocked || result.Next != loomshed.NameWeave {
		t.Errorf("run = %q at %q; want %q at %q", result.State, result.Next, shedengine.StateBlocked, loomshed.NameWeave)
	}
	const wantPrefix = "batchifier did not resolve: "
	if !strings.HasPrefix(result.Reason, wantPrefix) {
		t.Errorf("run Reason = %q; want prefix %q", result.Reason, wantPrefix)
	}
}

// spentBouncerBudgetBlocks checks that a run whose every judge round is non-approving,
// so Discussion-Bouncer never returns Done, blocks on the budget New applies to its row.
// Every Stuck entry Discussion-Bouncer authors therefore counts against that budget.
// The review and fix hand-backs are budget-exempt.
func spentBouncerBudgetBlocks(t *testing.T) {
	_, env, paths := buildSequenceFixture(t)
	blockBouncerJudge(env)

	result := runTapestry(t, env, paths)

	if result.State != shedengine.StateBlocked || result.Next != loomshed.NameDiscussionBouncer {
		t.Errorf("run = %q at %q; want %q at %q", result.State, result.Next, shedengine.StateBlocked, loomshed.NameDiscussionBouncer)
	}
	if !strings.HasPrefix(result.Reason, shedengine.ReasonBounceBudgetExhausted) {
		t.Errorf("run Reason = %q; want prefix %q", result.Reason, shedengine.ReasonBounceBudgetExhausted)
	}
	// The blocking Stuck entry is in the history too, so it counts: MaxBounces+1 in all.
	total, _ := countStuck(result.History, loomshed.NameDiscussionBouncer)
	if want := env.Segments["Discussion-Review"].MaxBounces + 1; total != want {
		t.Errorf("Discussion-Bouncer Stuck count = %d; want %d (MaxBounces+1)", total, want)
	}
}

// wireSegmentBounces wires env.SegmentBounces over env's status file through recipe's Routing.
func wireSegmentBounces(env *shedrecipe.Env, recipe string) {
	env.SegmentBounces = func(row string) (int, int, bool, error) {
		st, found, err := state.ReadJSON[shedengine.Status](env.StatusPath, env.StatusLockPath)
		if err != nil || !found {
			return 0, 0, false, err
		}
		routing, err := Routing(recipe, budgetsOf(*env))
		if err != nil {
			return 0, 0, false, err
		}
		count, budget, inSegment := routing.Bounces(row, st.History)
		return count, budget, inSegment, nil
	}
}

// autoAcceptSetting returns a setting lookup that answers loom.code.auto_accept as accept
// and every other setting from the templates.
func autoAcceptSetting(accept bool) func(module, key string) (any, error) {
	return func(module, key string) (any, error) {
		if module == "loom" && key == "code.auto_accept" {
			return accept, nil
		}
		return envkit.TemplateSetting(module, key)
	}
}

// haltingProducer is a fake row that counts its calls and returns Stuck with no on_stuck to bounce to,
// so a run halts on reaching it.
type haltingProducer struct{ calls int }

func (p *haltingProducer) Call(context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	p.calls++
	return shedengine.Stuck, shedengine.OutputPointer{Reason: "halting fake"}, nil
}

// countStuck reports how many of history's entries are producer's Stuck entries, and how many of those are budget-exempt.
func countStuck(history []shedengine.HistoryEntry, producer string) (total, exempt int) {
	for _, e := range history {
		if e.Producer == producer && e.Outcome == shedengine.Stuck {
			total++
			if e.BudgetExempt {
				exempt++
			}
		}
	}
	return total, exempt
}

// tapestryPerchEscalatesThenAccepts checks Discussion-Review's spent budget under a hard cap one above it,
// with a judge that rules CONTINUE over one open design-wrong entry every round:
// the soft-cap rule continues the spent budget with one automatic continue,
// the next round halts awaiting at the hard cap with a parent notice rather than blocked,
// and an accept settles the segment.
func tapestryPerchEscalatesThenAccepts(t *testing.T) {
	_, env, paths := buildSequenceFixture(t)
	designWrongBouncerJudge(env)
	discussion := env.Segments["Discussion-Review"]
	discussion.MaxBounces = budgetEscalationBudget
	discussion.HardMaxBounces = budgetEscalationBudget + 1
	env.Segments["Discussion-Review"] = discussion
	wireSegmentBounces(&env, shedrun.RecipeTapestry)

	shed, err := New(shedrun.RecipeTapestry, env, paths)
	if err != nil {
		t.Fatalf("New() error = %v; want nil", err)
	}
	setRowProducer(t, shed, loomshed.NamePreflight, fakeAlwaysDoneProducer{})
	runDir := filepath.Join(env.RunRoot, "discussion")
	burler := env.Burler.(*shedfake.BurlerHalfRunner)

	result, err := shedfake.StepToStop(context.Background(), shed)
	if err != nil {
		t.Fatalf("StepToStop() error = %v; want nil", err)
	}
	if result.State != shedengine.StateAwaiting {
		t.Fatalf("StepToStop() state = %q (reason %q); want %q", result.State, result.Reason, shedengine.StateAwaiting)
	}
	if result.Next != loomshed.NameDiscussionBouncer {
		t.Errorf("StepToStop() Next = %q; want %q", result.Next, loomshed.NameDiscussionBouncer)
	}
	if !strings.Contains(result.Reason, "(cause: hard-cap)") {
		t.Errorf("StepToStop() reason = %q; want the hard-cap cause", result.Reason)
	}
	st, found, err := state.ReadJSON[shedengine.Status](env.StatusPath, env.StatusLockPath)
	if err != nil || !found {
		t.Fatalf("read status file: found=%v err=%v", found, err)
	}
	if st.State != shedengine.StateAwaiting {
		t.Errorf("status State = %q; want %q", st.State, shedengine.StateAwaiting)
	}
	if st.ParentNotice == "" {
		t.Error("status ParentNotice is empty; want the Bouncer's one-line notice")
	}
	if want := budgetEscalationBudget + 1; burler.ReviewCalls != want {
		t.Errorf("review rounds run = %d; want %d", burler.ReviewCalls, want)
	}
	if burler.FixCalls != burler.ReviewCalls {
		t.Errorf("fix calls = %d, review calls = %d; want one fix per review", burler.FixCalls, burler.ReviewCalls)
	}
	if total, exempt := countStuck(result.History, loomshed.NameDiscussionBouncer); exempt != 1 || total <= exempt {
		t.Errorf("Discussion-Bouncer Stuck entries = %d, budget-exempt = %d; want exactly 1 exempt (the rule's continue) among the counted ones", total, exempt)
	}
	continued, err := os.ReadFile(filepath.Join(runDir, "round-2-circling-decision.md"))
	if err != nil {
		t.Fatalf("ReadFile(round 2 decision) = %v; want nil", err)
	}
	for _, want := range []string{"decision: continue", "cause: budget", "automatic: true"} {
		if !strings.Contains(string(continued), want) {
			t.Errorf("round 2 decision file = %q; want it to hold %q", continued, want)
		}
	}

	round, cause, err := shedadapters.RecordCirclingDecision(runDir, shedadapters.CirclingAccept)
	if err != nil {
		t.Fatalf("RecordCirclingDecision(accept) error = %v; want nil", err)
	}
	if round != budgetEscalationBudget+1 || cause != shedadapters.EscalationHardCap {
		t.Fatalf("RecordCirclingDecision(accept) = %d, %q; want round %d with cause %q", round, cause, budgetEscalationBudget+1, shedadapters.EscalationHardCap)
	}
	result, err = shedfake.StepToStop(context.Background(), shed)
	if err != nil {
		t.Fatalf("StepToStop() after accept error = %v; want nil", err)
	}
	settled := slices.ContainsFunc(result.History, func(e shedengine.HistoryEntry) bool {
		return e.Producer == loomshed.NameDiscussionBouncer && e.Outcome == shedengine.Done
	})
	if !settled {
		t.Errorf("History has no %s Done entry after the accept: %+v", loomshed.NameDiscussionBouncer, result.History)
	}
}

// darnPerchEscalatesThenAccepts checks the darn Code-Review perch past a budget of 1 under a hard cap of 2,
// with loom.code.auto_accept off:
// the soft-cap rule continues round 1 automatically,
// at the hard cap the Bouncer escalates to the parent with a rendered brief instead of blocking,
// and an accept settles the perch onto Describe and files the open finding under Code-Review.
func darnPerchEscalatesThenAccepts(t *testing.T) {
	_, env, paths := buildSequenceFixture(t)
	designWrongBouncerJudge(env)
	var carried []discussionparser.CarryOver
	env.CarryOver = func(entry discussionparser.CarryOver) error {
		carried = append(carried, entry)
		return nil
	}
	code := env.Segments["Code-Review"]
	code.MaxBounces, code.HardMaxBounces = 1, 2
	env.Segments["Code-Review"] = code
	env.Setting = autoAcceptSetting(false)
	wireSegmentBounces(&env, shedrun.RecipeDarn)

	shed, err := New(shedrun.RecipeDarn, env, paths)
	if err != nil {
		t.Fatalf("New() error = %v; want nil", err)
	}
	describe := &haltingProducer{}
	setRowProducer(t, shed, loomshed.NamePreflight, fakeAlwaysDoneProducer{})
	setRowProducer(t, shed, loomshed.NameDarnWrite, fakeAlwaysDoneProducer{})
	setRowProducer(t, shed, loomshed.NameDescribe, describe)
	runDir := filepath.Join(env.RunRoot, "code")

	result, err := shedfake.StepToStop(context.Background(), shed)
	if err != nil {
		t.Fatalf("StepToStop() error = %v; want nil", err)
	}
	if result.State != shedengine.StateAwaiting || result.Next != loomshed.NameCodeBouncer {
		t.Fatalf("StepToStop() = %q at %q (reason %q); want %q at %q", result.State, result.Next, result.Reason, shedengine.StateAwaiting, loomshed.NameCodeBouncer)
	}
	if !strings.Contains(result.Reason, "(cause: hard-cap)") || !strings.Contains(result.Reason, "brief at ") {
		t.Errorf("StepToStop() reason = %q; want the hard-cap cause and the rendered brief's path", result.Reason)
	}
	if st, _, err := state.ReadJSON[shedengine.Status](env.StatusPath, env.StatusLockPath); err != nil || st.ParentNotice == "" {
		t.Errorf("status ParentNotice = %q, %v; want the Bouncer's one-line notice", st.ParentNotice, err)
	}

	if _, cause, err := shedadapters.RecordCirclingDecision(runDir, shedadapters.CirclingAccept); err != nil || cause != shedadapters.EscalationHardCap {
		t.Fatalf("RecordCirclingDecision(accept) = _, %q, %v; want %q, nil", cause, err, shedadapters.EscalationHardCap)
	}
	result, err = shedfake.StepToStop(context.Background(), shed)
	if err != nil {
		t.Fatalf("StepToStop() after accept error = %v; want nil", err)
	}
	if result.Next != loomshed.NameDescribe || describe.calls != 1 {
		t.Errorf("run after accept halted at %q with Describe called %d times; want it to settle the perch and run Describe once", result.Next, describe.calls)
	}
	if len(carried) != 1 || carried[0].Segment != "Code-Review" || len(carried[0].Findings) != 1 || carried[0].Findings[0].Key != "design-gap" {
		t.Errorf("carry-over entries = %+v; want one for Code-Review holding the open design-gap finding", carried)
	}
}

// perchBudgetOneAutoAccepts returns a row over Code-Bouncer's own budget at 1, its auto-accept flag set,
// and a Code judge that rules CONTINUE, with the fix half answering fixResults.
// With wantAccepted the Code-Review segment runs one review and one fix.
// Code-Bouncer then settles Done with an automatic accept on disk, and the run reaches Describe.
// Without it no round is left to judge.
// The run then halts blocked, with no circling decision and no Code-Bouncer Done.
func perchBudgetOneAutoAccepts(fixResults []burlerengine.FixResult, wantAccepted bool) func(t *testing.T) {
	return func(t *testing.T) {
		_, env, paths := buildSequenceFixture(t)
		setBudgets(&env, 3, map[string]int{"Code-Review": 1})
		env.Setting = autoAcceptSetting(true)
		env.Burler.(*shedfake.BurlerHalfRunner).FixResults = fixResults

		shuttle := env.Shuttle.(*shedfake.Shuttle)
		dispatch := shuttle.RunFn
		codeRunDir := string(filepath.Separator) + "code" + string(filepath.Separator)
		shuttle.RunFn = func(spec shuttleengine.Spec) (shuttleengine.Result, error) {
			if spec.Role == "code-bouncer-judge" && len(spec.OutputFiles) > 0 && strings.Contains(spec.OutputFiles[0], codeRunDir) {
				return writeBouncerJudge(spec, "CONTINUE")
			}
			return dispatch(spec)
		}
		wireSegmentBounces(&env, shedrun.RecipeTapestry)

		shed, err := New(shedrun.RecipeTapestry, env, paths)
		if err != nil {
			t.Fatalf("New() error = %v; want nil", err)
		}
		setRowProducer(t, shed, loomshed.NamePreflight, fakeAlwaysDoneProducer{})
		haltAtPRReview(t, shed)

		result, err := shedfake.StepToStop(context.Background(), shed)
		if err != nil {
			t.Fatalf("StepToStop() error = %v; want nil", err)
		}
		if result.State != shedengine.StateBlocked {
			t.Fatalf("StepToStop() state = %q at %q (reason %q); want %q", result.State, result.Next, result.Reason, shedengine.StateBlocked)
		}

		bouncerDone, reviews, fixes, describeDone := 0, 0, 0, 0
		for _, e := range result.History {
			switch {
			case e.Producer == loomshed.NameCodeBouncer && e.Outcome == shedengine.Done:
				bouncerDone++
			case e.Producer == loomshed.NameCodeBurlerReview:
				reviews++
			case e.Producer == loomshed.NameCodeBurlerFix:
				fixes++
			case e.Producer == loomshed.NameDescribe && e.Outcome == shedengine.Done:
				describeDone++
			}
		}
		decision, err := os.ReadFile(filepath.Join(env.RunRoot, "code", "round-1-circling-decision.md"))

		if wantAccepted {
			if reviews != 1 || fixes != 1 {
				t.Errorf("Code-Review review/fix calls = %d/%d; want exactly 1/1", reviews, fixes)
			}
			if bouncerDone != 1 || describeDone != 1 {
				t.Errorf("Code-Bouncer Done = %d, Describe Done = %d; want 1 and 1, the accept reaching Describe", bouncerDone, describeDone)
			}
			if err != nil || !strings.Contains(string(decision), "automatic: true") || !strings.Contains(string(decision), "settled: true") {
				t.Errorf("round-1 decision = %q, %v; want a settled automatic accept", decision, err)
			}
			return
		}
		if bouncerDone != 0 || describeDone != 0 {
			t.Errorf("Code-Bouncer Done = %d, Describe Done = %d; want neither", bouncerDone, describeDone)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("round-1 decision = %q, %v; want none recorded", decision, err)
		}
	}
}

// builtProducer returns the producer of the named row of shed.
func builtProducer(t *testing.T, shed *shedengine.Shed, name string) shedengine.ShedProducer {
	t.Helper()
	return producerDef(t, shed, name).Producer
}

// assertSettlesWithoutShuttle fails unless each named Bouncer of shed reports Done and starts no shuttle spec.
func assertSettlesWithoutShuttle(t *testing.T, env shedrecipe.Env, shed *shedengine.Shed, bouncers ...string) {
	t.Helper()

	for _, bouncer := range bouncers {
		outcome, _, err := builtProducer(t, shed, bouncer).Call(context.Background())
		if err != nil || outcome != shedengine.Done {
			t.Errorf("%s Call() = %q, %v; want Done, nil", bouncer, outcome, err)
		}
	}
	if shuttle := env.Shuttle.(*shedfake.Shuttle); shuttle.Called {
		t.Errorf("shuttle started %d spec(s); want none from a zero-round Bouncer", len(shuttle.Specs))
	}
}

// zeroBudgetSettlesAtOnce returns a row asserting that, under the tapestry budgets runWide and own,
// each zeroed Bouncer settles Done with no shuttle start,
// and New and Routing keep each perch's route, the writers and Drift-Verify still handing to their Bouncer.
func zeroBudgetSettlesAtOnce(runWide int, own map[string]int, zeroed ...string) func(t *testing.T) {
	return func(t *testing.T) {
		_, env, paths := buildSequenceFixture(t)
		setBudgets(&env, runWide, own)
		routing, err := Routing(shedrun.RecipeTapestry, budgetsOf(env))
		if err != nil {
			t.Fatalf("Routing() = _, %v; want nil", err)
		}
		shed, err := New(shedrun.RecipeTapestry, env, paths)
		if err != nil {
			t.Fatalf("New() = _, %v; want nil", err)
		}

		for name, producers := range map[string][]shedengine.ProducerDef{"Routing": routing.Producers, "New": shed.Producers} {
			rows := map[string]shedengine.ProducerDef{}
			for _, def := range producers {
				rows[def.Name] = def
			}
			for write, bouncer := range map[string]string{
				loomshed.NameDiscussionWrite: loomshed.NameDiscussionBouncer,
				loomshed.NamePlanWrite:       loomshed.NamePlanBouncer,
				loomshed.NameDriftVerify:     loomshed.NameCodeBouncer,
			} {
				if got := rows[write].OnDone; got != bouncer {
					t.Errorf("%s: %s OnDone = %q; want %q", name, write, got, bouncer)
				}
			}
		}

		assertSettlesWithoutShuttle(t, env, shed, zeroed...)
	}
}

// zeroDarnBudgetSettlesAtOnce checks that the darn Code-Bouncer settles Done with no shuttle start
// under a zero Code-Review budget.
func zeroDarnBudgetSettlesAtOnce(t *testing.T) {
	_, env, paths := buildSequenceFixture(t)
	setCodeBudget(&env, 0)
	shed, err := New(shedrun.RecipeDarn, env, paths)
	if err != nil {
		t.Fatalf("New() = _, %v; want nil", err)
	}

	assertSettlesWithoutShuttle(t, env, shed, loomshed.NameCodeBouncer)
}

// assertReviewBudget fails unless every review-segment row carries its segment's entry in budgets, 0 included.
func assertReviewBudget(t *testing.T, producers []shedengine.ProducerDef, budgets map[string]int) {
	t.Helper()

	reviewRows := 0
	for _, def := range producers {
		if !slices.Contains(loomReviewSegments, def.Segment) {
			continue
		}
		reviewRows++
		want := budgets[def.Segment]
		if def.MaxBounces != want {
			t.Errorf("row %q (segment %q) MaxBounces = %d; want %d", def.Name, def.Segment, def.MaxBounces, want)
		}
	}
	if want := 3 * len(loomReviewSegments); reviewRows != want {
		t.Errorf("review-segment rows = %d; want %d, a Bouncer, a review row and a fix row per segment", reviewRows, want)
	}
}

// budgetReachesReviewRows returns a row asserting New and Routing stamp a run-wide budget on every review row.
// Each segment named in own takes its own budget instead.
func budgetReachesReviewRows(own map[string]int) func(t *testing.T) {
	return func(t *testing.T) {
		_, env, paths := buildSequenceFixture(t)
		setBudgets(&env, 7, own)
		budgets := budgetsOf(env)

		routing, err := Routing(shedrun.RecipeTapestry, budgets)
		if err != nil {
			t.Fatalf("Routing(%v) = _, %v; want nil", budgets, err)
		}
		assertReviewBudget(t, routing.Producers, budgets)

		shed, err := New(shedrun.RecipeTapestry, env, paths)
		if err != nil {
			t.Fatalf("New() = _, %v; want nil", err)
		}
		assertReviewBudget(t, shed.Producers, budgets)
	}
}

// routingAcceptsZeroBudgets checks that Routing takes a budget of 0 on every segment.
func routingAcceptsZeroBudgets(t *testing.T) {
	zeroes := map[string]int{"Discussion-Review": 0, "Plan-Review": 0, "Code-Review": 0}
	if _, err := Routing(shedrun.RecipeTapestry, zeroes); err != nil {
		t.Errorf("Routing(%v) error = %v; want nil", zeroes, err)
	}
}

// routingRefusesBudgets returns a row asserting Routing refuses budgets with an error holding every want.
func routingRefusesBudgets(budgets map[string]int, want ...string) func(t *testing.T) {
	return func(t *testing.T) {
		_, err := Routing(shedrun.RecipeTapestry, budgets)
		assertErrorNames(t, err, want)
	}
}

// newRefusesSegments returns a row asserting New refuses the mutated env with an error holding every want.
func newRefusesSegments(mutate func(env *shedrecipe.Env), want ...string) func(t *testing.T) {
	return func(t *testing.T) {
		_, env, paths := buildSequenceFixture(t)
		mutate(&env)
		_, err := New(shedrun.RecipeTapestry, env, paths)
		assertErrorNames(t, err, want)
	}
}

// assertErrorNames fails unless err is non-nil and its text holds every want.
func assertErrorNames(t *testing.T, err error, want []string) {
	t.Helper()

	if err == nil {
		t.Fatalf("error = nil; want one naming %v", want)
	}
	for _, text := range want {
		if !strings.Contains(err.Error(), text) {
			t.Errorf("error = %q; want it to contain %q", err, text)
		}
	}
}

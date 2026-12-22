// gate_test.go checks the landing gate's choices over made-up facts.

package landingcore_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRerunChoice(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.GateResultFacts
	const failed = landingcore.GateFailed
	flaky := facts{Stage: landingcore.StageFailedRun, Status: failed, ExitCode: 1, FlakyPassWired: true, HasLog: true}
	with := func(change func(*facts)) facts {
		f := flaky
		change(&f)
		return f
	}
	tests := []struct {
		name  string
		facts facts
		want  landingcore.Rerun
	}{
		{"refused config runs again", facts{Status: failed, ConfigRefused: true}, landingcore.RerunWhole},
		{"lost binary runs again", facts{Status: failed, PrebuiltLost: true}, landingcore.RerunWhole},
		{"plain failure runs once", facts{Status: failed}, landingcore.RerunNone},

		{"test failure reads the log", flaky, landingcore.RerunReadLog},
		{"no flaky seam", with(func(f *facts) { f.FlakyPassWired = false }), landingcore.RerunNone},
		{"timeout", with(func(f *facts) { f.TimedOut = true }), landingcore.RerunNone},
		{"unjudged", with(func(f *facts) { f.Unjudged = true }), landingcore.RerunNone},
		{"budget only", with(func(f *facts) { f.BudgetOnly = true }), landingcore.RerunNone},
		{"shell not started", with(func(f *facts) { f.ExitCode = -1 }), landingcore.RerunNone},
		{"no log", with(func(f *facts) { f.HasLog = false }), landingcore.RerunNone},
		{"tier runs alone", facts{Stage: landingcore.StageLogRead, TierRunsOnly: true}, landingcore.RerunNameTests},
		{"build failure", facts{Stage: landingcore.StageLogRead}, landingcore.RerunNone},
		{"named tests run", facts{Stage: landingcore.StageTestsNamed, TestsNamed: true}, landingcore.RerunFailedTests},
		{"unnamed tests do not", facts{Stage: landingcore.StageTestsNamed}, landingcore.RerunNone},
		{"passing rerun is flaky", facts{Stage: landingcore.StageRerunEnded, Status: landingcore.GatePassed}, landingcore.RerunFlaky},
		{"budget carried", facts{Stage: landingcore.StageRerunEnded, Status: landingcore.GateSkipped, CarriesBudget: true}, landingcore.RerunFlakyBudget},
		{"repeated failure stands", facts{Stage: landingcore.StageRerunEnded, Status: failed}, landingcore.RerunNone},

		{"probe covers the gate", facts{Stage: landingcore.StageProbeBuild, TestsNamed: true}, landingcore.RerunProbeCovers},
		{"probe misses a first failure", facts{Stage: landingcore.StageProbeBuild, TestsNamed: true, FirstRunMissed: true}, landingcore.RerunProbe},
		{"probe misses the budget", facts{Stage: landingcore.StageProbeBuild, TestsNamed: true, FirstRunOverBudget: true}, landingcore.RerunProbe},
		{"whole package is not probed", facts{Stage: landingcore.StageProbeBuild, TestsNamed: true, WholePackage: true}, landingcore.RerunNone},
		{"failed probe reads its log", facts{Stage: landingcore.StageProbeRan, Status: failed, ExitCode: 1}, landingcore.RerunReadLog},
		{"probe with no exit code", facts{Stage: landingcore.StageProbeRan, Status: failed}, landingcore.RerunNone},
		{"probed test failed again", facts{Stage: landingcore.StageProbeRead, TestsNamed: true, ProbedNamed: true}, landingcore.RerunRepeated},
		{"other test failed", facts{Stage: landingcore.StageProbeRead, TestsNamed: true}, landingcore.RerunNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := landingcore.RerunChoice(tt.facts); got != tt.want {
				t.Errorf("RerunChoice(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}

func TestJudgeGate(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.GateResultFacts
	merge := facts{Status: landingcore.GateFailed, ExitCode: 1, HaltPrefix: "halt: ", ResumeStep: "goto", BuildTimeoutKey: "gate.build", TierTimeoutKey: "gate.tier"}
	head := merge
	head.Head = true
	with := func(base facts, change func(*facts)) facts {
		change(&base)
		return base
	}
	tests := []struct {
		name    string
		facts   facts
		halting bool
		need    landingcore.GateRead
		names   []string
	}{
		{name: "passed", facts: facts{Status: landingcore.GatePassed}},
		{name: "dirty", facts: facts{Status: landingcore.GateDirty, DirtyReason: "dirty tree"}, names: []string{"dirty tree"}},
		{name: "build timeout", facts: with(merge, func(f *facts) { f.TimedOut, f.BuildTimeout = true, true }), names: []string{"lym config gate --set 'build=", "gate.build"}},
		{name: "tier timeout", facts: with(merge, func(f *facts) { f.TimedOut = true }), names: []string{"lym config gate --set 'tiers.", "gate.tier"}},
		{name: "unjudged halts", facts: with(merge, func(f *facts) { f.Unjudged = true }), halting: true, names: []string{"halt: ", "lym loom resume"}},
		{name: "budget halts", facts: with(merge, func(f *facts) { f.BudgetOnly, f.BudgetAdvice = true, "cut tests" }), halting: true, names: []string{"halt: ", "cut tests"}},
		{name: "failure reads the watchdog", facts: merge, need: landingcore.GateReadWatchdog},
		{name: "failure fixes forward", facts: with(merge, func(f *facts) { f.WatchdogRead, f.Watchdog = true, "; watchdog" }), names: []string{"; watchdog", "fix forward"}},

		{name: "head timeout", facts: with(head, func(f *facts) { f.TimedOut = true }), names: []string{"new commit"}},
		{name: "head unjudged", facts: with(head, func(f *facts) { f.Unjudged = true }), halting: true, names: []string{"halt: ", "lym loom resume"}},
		{name: "head budget", facts: with(head, func(f *facts) { f.BudgetOnly = true }), halting: true, names: []string{"halt: "}},
		{name: "head failure reads the log", facts: head, need: landingcore.GateReadLog},
		{name: "head build", facts: with(head, func(f *facts) { f.LogRead, f.TierFound, f.Build = true, true, true }), names: []string{"build failed"}},
		{name: "head tier", facts: with(head, func(f *facts) { f.LogRead, f.TierFound, f.FailedTier = true, true, 1 }), names: []string{"at tier 1"}},
		{name: "head without tier reads the key's", facts: with(head, func(f *facts) { f.LogRead = true }), need: landingcore.GateReadTiers},
		{name: "head takes the top tier", facts: with(head, func(f *facts) { f.LogRead, f.TiersRead, f.TiersListed, f.TopTier = true, true, true, 2 }), names: []string{"at tier 2"}},
		{name: "head takes a top tier of zero", facts: with(head, func(f *facts) { f.LogRead, f.TiersRead, f.TiersListed = true, true, true }), names: []string{"at tier 0"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := landingcore.JudgeGate(tt.facts)
			if got.Halting != tt.halting || got.Need != tt.need || got.Error != "" {
				t.Errorf("JudgeGate = %+v; want halting %t, need %d, no error", got, tt.halting, tt.need)
			}
			if len(tt.names) == 0 && got.Reason != "" {
				t.Errorf("JudgeGate.Reason = %q; want none", got.Reason)
			}
			for _, name := range tt.names {
				if !strings.Contains(got.Reason, name) {
					t.Errorf("JudgeGate.Reason = %q; want it to name %q", got.Reason, name)
				}
			}
		})
	}
	t.Run("unknown status", func(t *testing.T) {
		t.Parallel()
		if got := landingcore.JudgeGate(facts{StatusName: "odd"}); !strings.Contains(got.Error, `"odd"`) {
			t.Errorf("JudgeGate.Error = %q; want it to name the status", got.Error)
		}
	})
}

func TestNarrowingTrusted(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.NarrowingFacts
	tests := []struct {
		name  string
		facts facts
		want  bool
	}{
		{"nothing against it", facts{}, true},
		{"beam", facts{Beam: true}, false},
		{"no merge base", facts{NoMergeBase: true}, false},
		{"unwired", facts{Unwired: true}, false},
		{"key not whole", facts{KeyNotWhole: true}, false},
		{"failed read", facts{ReadFailed: true}, false},
		{"untrusted change", facts{Untrusted: true}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := landingcore.NarrowingTrusted(tt.facts); got != tt.want {
				t.Errorf("NarrowingTrusted(%+v) = %t; want %t", tt.facts, got, tt.want)
			}
		})
	}
}

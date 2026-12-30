// verifymerge_integration_test.go covers the plan-level verify and a batch attempt's gate over a real hub.
// It drives their parent merge over a real task and parent pair.
// It also covers how the verify reads a real gate call that names no test.

package weaverengine_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gatecli"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/mergekit"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

func TestRunVerify_OverARealHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, h, "task")
	hubforge.AddPair(t, h, "parent")
	task, parent := h.PairCodeWorktree("task"), h.PairCodeWorktree("parent")
	// The steps commit to the parent and push nothing, so the parent branch tracks no upstream.
	gitkit.Git(t, parent, "branch", "--unset-upstream")
	gitkit.CommitFile(t, parent, "landed.txt", "baselines\n", "land the baselines")

	report := filepath.Join(t.TempDir(), "budget.txt")
	budgetLine := gateslot.BudgetLine([]string{"example.com/m/a"}, nil, []string{"example.com/m/a"}, false)
	if err := os.WriteFile(report, []byte(budgetLine+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	failsBehind := "cat '" + filepath.ToSlash(report) + "'; exit 1"
	verifyDir := t.TempDir()
	paths := verifytree.NewPaths(task, verifyDir)
	deps := weaverengine.RunDeps{
		Geom: weaverengine.Geometry{
			PaneCwd: task, WorktreeRoot: task, RunDir: t.TempDir(), ReportsDir: t.TempDir(), VerifyDir: verifyDir,
			GateConfig: func() (gateslot.Config, error) { return testGateConfig(), nil },
		},
		Config:      weaverengine.Config{VerifyGate: "weave"},
		MergeParent: mergekit.CleanMerge(t, task, "task", "parent", "Implementer"),
	}
	inTask := func(name string) bool {
		_, err := os.Stat(filepath.Join(task, name))
		return err == nil
	}

	// requireBatchGateEnd runs a batch gate whose failed call leaves the log at logPath, under an OK report.
	// A call that judged no code must end the attempt so, and any other must fail it.
	requireBatchGateEnd := func(name, logPath string, judgedNoCode bool, want []string) {
		t.Helper()
		reportPath := filepath.Join(t.TempDir(), "report.yaml")
		if err := writeReport(reportPath, &runplan.Report{Status: runplan.ReportStatusOK, HeadSHA: gitkit.RevParse(t, task, "HEAD")}); err != nil {
			t.Fatal(err)
		}
		gate, end := weaverengine.BatchGate(deps, "cat '"+filepath.ToSlash(logPath)+"'; exit 1", reportPath)
		got, err := gate()
		if err != nil {
			t.Fatalf("batch gate over %s error = %v; want nil", name, err)
		}
		wantKind := "failed"
		if judgedNoCode {
			wantKind = "unjudged"
		}
		if kind, _ := end(got); got.Passed || got.Terminal != judgedNoCode || kind != wantKind {
			t.Errorf("batch gate over %s passed = %v, terminal %v, attempt end %q; want a failure with terminal %v and the end %s", name, got.Passed, got.Terminal, kind, judgedNoCode, wantKind)
		}
		for _, text := range want {
			if !strings.Contains(got.Findings, text) {
				t.Errorf("batch gate over %s findings = %q; want %q in them", name, got.Findings, text)
			}
		}
	}

	// The gate runs in this process over the prime, on a hub that declares no tier.
	// The comments lint reads Go files only on a hub that lists Go, which the template does not.
	gateConfig := strings.Replace(gateslot.ConfigTemplate(), "\nlanguages: {}", "\nlanguages: {go: {}}", 1)
	hubforge.SeedBoltConfig(t, h, map[string]string{"gate": gateConfig})
	prime := h.PrimeWorktree()
	plankit.WriteTree(t, prime, map[string]string{"wrapped.go": "package wrapped\n\n// This comment breaks in the\n// middle of its sentence.\nfunc wrapped() {}\n"})
	gitkit.Git(t, prime, "add", "wrapped.go")
	for _, tt := range []struct {
		// gate is the gate key the real call runs.
		gate  string
		halts bool
		want  []string
	}{
		{"no-such-key", true, []string{"the gate call ended before any run failed: ", "no-such-key"}},
		{"code-burler-fix", false, []string{"lint comments (1 finding): wrapped.go:"}},
	} {
		logPath := filepath.Join(t.TempDir(), "verify.log")
		primeDeps := deps
		primeDeps.Geom.PaneCwd, primeDeps.Geom.WorktreeRoot, primeDeps.Geom.ReportsDir = prime, prime, t.TempDir()
		primeDeps.Verify = func(verifytree.Site, string) (verifytree.Result, error) {
			var output bytes.Buffer
			code := gatecli.RunGate(context.Background(), prime, tt.gate, &output, &output, gatecli.TierObserver{})
			if err := os.WriteFile(logPath, output.Bytes(), 0o644); err != nil {
				return verifytree.Result{}, err
			}
			return verifytree.Result{Status: verifytree.StatusFailed, ExitCode: code, Log: logPath}, nil
		}

		passed, halts, findings, err := weaverengine.RunVerify(primeDeps)

		if err != nil {
			t.Fatalf("RunVerify() over the gate key %s error = %v; want nil", tt.gate, err)
		}
		if passed || halts != tt.halts {
			t.Errorf("RunVerify() over the gate key %s passed = %v, halts %v; want a failure with halts %v, findings %q", tt.gate, passed, halts, tt.halts, findings)
		}
		for _, want := range tt.want {
			if !strings.Contains(findings, want) {
				t.Errorf("RunVerify() over the gate key %s findings = %q; want %q in them", tt.gate, findings, want)
			}
		}

		requireBatchGateEnd(tt.gate, logPath, tt.halts, tt.want)
	}
	crashLog := filepath.Join(t.TempDir(), "crash.log")
	if err := os.WriteFile(crashLog, []byte(gateslot.Unjudged{Cause: gateslot.CauseRunnerCrash, Named: "tier0 (exit 134, SIGABRT)"}.Line()+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	requireBatchGateEnd("a runner crash", crashLog, true, []string{"no test judged the code", "tier0 (exit 134, SIGABRT)"})

	// A pass stands for the same call on the same tree only while the gate config the call runs under stands too.
	ranPath := filepath.Join(t.TempDir(), "ran.txt")
	gateCfg := testGateConfig()
	configDeps := deps
	configDeps.Geom.GateConfig = func() (gateslot.Config, error) { return gateCfg, nil }
	configGate, _ := weaverengine.BatchGate(configDeps, "echo --gate card >> '"+filepath.ToSlash(ranPath)+"'", filepath.Join(t.TempDir(), "report.yaml"))
	noReuse := false
	for _, step := range []struct {
		name     string
		change   func()
		wantRuns int
	}{
		{"the first arrival", func() {}, 1},
		{"an unchanged config", func() {}, 1},
		{"a tier added to the key", func() { gateCfg.Gates["card"] = gateslot.GateKey{Tiers: []int{0, 1}, Scope: "card"} }, 2},
		{"a changed tier command", func() { gateCfg.Tiers["tier0"] = gateslot.Tier{About: "unit", Command: "go test ./..."} }, 3},
		{"the changed config again", func() {}, 3},
		{"reuse turned off", func() {
			gateCfg.Gates["card"] = gateslot.GateKey{Tiers: []int{0, 1}, Scope: "card", Reuse: &noReuse}
		}, 4},
		{"reuse still off", func() {}, 5},
	} {
		step.change()
		if got, err := configGate(); err != nil || !got.Passed {
			t.Fatalf("batch gate after %s = %+v, %v; want a pass", step.name, got, err)
		}
		ran, err := os.ReadFile(ranPath)
		if err != nil {
			t.Fatal(err)
		}
		if runs := strings.Count(string(ran), "\n"); runs != step.wantRuns {
			t.Errorf("the gate call ran %d times after %s; want %d", runs, step.name, step.wantRuns)
		}
	}

	// The subtests and their steps run in order over one pair, so none is parallel.
	if !t.Run("the plan-level verify passes on the merged tree, and halts with the merged tip when the finding stands", func(t *testing.T) {
		// run runs the plan-level verify once; command stands in for the hub's gate call.
		run := func(command string) (passed, halts bool, findings string) {
			t.Helper()
			deps := deps
			deps.Verify = func(site verifytree.Site, _ string) (verifytree.Result, error) {
				return verifytree.Verify(context.Background(), paths, site, command)
			}
			passed, halts, findings, err := weaverengine.RunVerify(deps)
			if err != nil {
				t.Fatalf("RunVerify() error = %v; want nil", err)
			}
			return passed, halts, findings
		}

		if passed, _, findings := run("test -f landed.txt || { " + failsBehind + "; }"); !passed || !inTask("landed.txt") {
			t.Fatalf("RunVerify() passed = %v, findings %q, landed.txt merged: %v; want a pass with landed.txt merged in", passed, findings, inTask("landed.txt"))
		}

		tip := gitkit.CommitFile(t, parent, "later.txt", "later\n", "land a later change")
		passed, halts, findings := run(failsBehind)
		if passed || !halts || !strings.Contains(findings, "merged the parent branch's tip "+tip) || !strings.Contains(findings, "merge its parent branch") {
			t.Errorf("RunVerify() = passed %v, halts %v, findings %q; want a halt naming the merged tip %s, with the merge the verify still asks for", passed, halts, findings, tip)
		}
	}) {
		return
	}

	t.Run("a batch gate merges the parent itself and leaves only a conflict to the run's parent", func(t *testing.T) {
		reportPath := filepath.Join(t.TempDir(), "report.yaml")
		needsParent := runplan.Report{Status: runplan.ReportStatusNeedsParent, HeadSHA: gitkit.RevParse(t, task, "HEAD"), Need: "merge the parent branch"}
		if err := writeReport(reportPath, &needsParent); err != nil {
			t.Fatal(err)
		}
		arrive := func(gate shuttleengine.Gate) shuttleengine.GateResult {
			t.Helper()
			got, err := gate()
			if err != nil {
				t.Fatalf("batch gate error = %v; want nil", err)
			}
			return got
		}

		tip := gitkit.CommitFile(t, parent, "batch.txt", "baselines\n", "land the batch's baselines")
		gate, _ := weaverengine.BatchGate(deps, "test -f batch.txt || { "+failsBehind+"; }", reportPath)
		if got := arrive(gate); got.Passed || got.Terminal || !strings.Contains(got.Findings, tip) || !strings.Contains(got.Findings, reportPath) || !inTask("batch.txt") {
			t.Errorf("batch gate under a NEEDS_PARENT report = %+v, batch.txt merged: %v; want a re-prompt naming the merged tip %s and the report", got, inTask("batch.txt"), tip)
		}
		if got := arrive(gate); !got.Passed {
			t.Errorf("next arrival with the report unchanged = %+v; want a pass, so the report decides", got)
		}

		gitkit.CommitFile(t, parent, "clash.txt", "the parent's\n", "land one side of a conflict")
		head := gitkit.CommitFile(t, task, "clash.txt", "the task's\n", "commit the other side of a conflict")
		if err := writeReport(reportPath, &runplan.Report{Status: runplan.ReportStatusOK, HeadSHA: head}); err != nil {
			t.Fatal(err)
		}
		gate, end := weaverengine.BatchGate(deps, failsBehind, reportPath)
		got := arrive(gate)
		if got.Passed || !got.Terminal || !strings.Contains(got.Findings, "tried to merge the parent branch") {
			t.Errorf("batch gate over a conflicting parent = %+v; want a terminal failure naming the merge that did not happen", got)
		}
		if kind, need := end(got); kind != "needs_parent" || !strings.Contains(need, "tried to merge the parent branch") {
			t.Errorf("attempt end over a conflicting parent under an OK report = %q, need %q; want needs_parent, naming the merge that did not happen", kind, need)
		}
		if now := gitkit.RevParse(t, task, "HEAD"); now != head {
			t.Errorf("HEAD = %s after the conflicting merge; want it left at %s", now, head)
		}
	})
}

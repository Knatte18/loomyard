// wiringfamily_backendhub_test.go holds the wiring family's broad test over a hub anchored at a subdirectory.
// The steps cover where the Drift seams run each step and which directories the output-paths verb answers from.

package loomcli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// wiringBackendPairShape describes a hub anchored at the backend subdirectory, holding one pair.
var wiringBackendPairShape = hubforge.Shape{Anchor: "backend", Pairs: []string{hubforge.TemplatePairSlug}}

// TestWiring_SeamsResolveDirsOverABackendAnchoredHub covers the capture and compare seams and the output-paths verb.
// The hub is anchored at a subdirectory.
// Its hub shape is wiringBackendPairShape.
// Each declared drift command records its working directory.
// It must be the anchored directory for a step with no dir.
// For a step with dir `backend`, it must be the worktree root joined with that dir.
// A relative dir joined onto the anchored directory instead names a directory that does not exist, so the run is refused.
// The steps run in order over one copy, each drift step rewriting the drift config, so none is parallel.
func TestWiring_SeamsResolveDirsOverABackendAnchoredHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, wiringBackendPairShape)
	anchor := filepath.Join(h.PairCodeWorktree(hubforge.TemplatePairSlug), "backend")
	loc, err := lymcwd.Resolve(anchor)
	if err != nil {
		t.Fatal(err)
	}
	if loc.AnchorPath() != anchor || loc.AnchorPath() == loc.WorktreePath() {
		t.Fatalf("anchored path = %q, worktree = %q; want an anchor below the worktree root", loc.AnchorPath(), loc.WorktreePath())
	}
	driftFile := configengine.ConfigFile(h.BoardDir(), "drift")
	if err := os.MkdirAll(filepath.Dir(driftFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configengine.ConfigFile(h.BoardDir(), "env"), []byte("vars:\n  DRIFT_MODULE: from-env-module\n  DRIFT_OWN: from-env-module\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	statusPath, statusLockPath := shedrun.StatusFile(loc, shedrun.SelfRunID), shedrun.StatusLock(loc, shedrun.SelfRunID)
	if err := os.MkdirAll(filepath.Dir(statusLockPath), 0o755); err != nil {
		t.Fatal(err)
	}
	baseline := shedengine.Status{CurrentProducer: "Drift-Baseline", State: shedengine.StateRunning}
	if err := state.WriteJSON(statusPath, statusLockPath, baseline); err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(anchor)
	if err != nil {
		t.Fatal(err)
	}

	rows := []struct {
		name string
		// dirLine is the dir key of both steps, with its indentation and newline; empty sets none.
		dirLine string
	}{
		{"NoDirRunsInTheAnchor", ""},
		{"ARelativeDirJoinsTheWorktreeRoot", "  dir: backend\n"},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			cwds := filepath.Join(t.TempDir(), "cwds")
			envs := filepath.Join(filepath.Dir(cwds), "envs")
			driftYAML := fmt.Sprintf(`capture:
  command: |
    pwd >> %q
    echo "$DRIFT_MODULE $DRIFT_OWN" >> %q
    mkdir -p {baseline_dir} && echo ok > {baseline_dir}/profile.txt
  env:
    DRIFT_OWN: from-step
%s  timeout_min: 1
compare:
  command: 'pwd >> %q; echo "$DRIFT_MODULE $DRIFT_OWN" >> %q; : {baseline_dir}'
  env:
    DRIFT_OWN: from-step
%s  timeout_min: 1
`, cwds, envs, tt.dirLine, cwds, envs, tt.dirLine)
			if err := os.WriteFile(driftFile, []byte(driftYAML), 0o644); err != nil {
				t.Fatal(err)
			}

			deps := driftDeps(loc, statusPath, statusLockPath, driftTables{})
			record, err := deps.RunCapture(context.Background())
			if err != nil || record.State != driftengine.CapturePassed {
				t.Fatalf("RunCapture() = %+v, %v; want a passed capture", record, err)
			}
			result, err := deps.Compare(context.Background())
			if err != nil || !result.Passed {
				t.Fatalf("Compare() = %+v, %v; want a passed compare", result, err)
			}

			data, err := os.ReadFile(cwds)
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Split(strings.TrimSpace(string(data)), "\n")
			if len(got) != 2 {
				t.Fatalf("recorded working directories = %q; want one each from the capture and the compare", got)
			}
			for i, dir := range got {
				if dir != want {
					t.Errorf("command %d ran in %q; want the anchored directory %q", i, dir, want)
				}
			}

			envData, err := os.ReadFile(envs)
			if err != nil {
				t.Fatal(err)
			}
			gotEnvs := strings.Split(strings.TrimSpace(string(envData)), "\n")
			if len(gotEnvs) != 2 {
				t.Fatalf("recorded environments = %q; want one each from the capture and the compare", gotEnvs)
			}
			for i, line := range gotEnvs {
				if line != "from-env-module from-step" {
					t.Errorf("command %d ran with DRIFT_MODULE and DRIFT_OWN %q; want the env module's DRIFT_MODULE and the step's own DRIFT_OWN", i, line)
				}
			}
		})
	}

	t.Run("OutputPathsPrintTheRunsFilesFromAnyDirectory", func(t *testing.T) { wiringOutputPaths(t, h) })
}

// wiringOutputPaths runs the output-paths verb over hub, which is anchored at a subdirectory.
// A shuttle runner writes the records: a driver no step started, and two agents of one step.
// A caller in no strand reads both agents of the step, from every directory of the worktree.
// A caller in a strand reads that strand's run alone, and a worktree with no run is refused.
// A strand whose own record does not read is refused rather than given the step's files.
func wiringOutputPaths(t *testing.T, hub *hubforge.Hub) {
	root := hub.PairCodeWorktree(hubforge.TemplatePairSlug)
	anchor := filepath.Join(root, "backend")
	below := filepath.Join(anchor, "deeper")
	beside := filepath.Join(root, "frontend")
	for _, dir := range []string{below, beside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v; want nil", dir, err)
		}
	}

	runner := shuttleengine.NewRunner(&shuttlefake.Reed{}, shuttlefake.EngineSet(&shuttlefake.Engine{}), anchor, root,
		shuttleengine.Config{RunTimeoutMin: 60, StartupTimeoutS: 30, Agents: shuttlefake.Agents(t)})
	// start starts a run of role and returns the envelope entry the verb must print for it.
	start := func(role string, files ...string) any {
		spec := shuttleengine.Spec{Prompt: "write the files", Role: role}
		var outputs []any
		for _, file := range files {
			path := filepath.Join(anchor, "_lym", "landing", file)
			spec.OutputFiles = append(spec.OutputFiles, path)
			outputs = append(outputs, map[string]any{"name": file, "path": path})
		}
		run, err := runner.Start(spec)
		if err != nil {
			t.Fatalf("Start(%s) = %v; want nil", role, err)
		}
		return map[string]any{"strand": role, "prompt_path": filepath.Join(run.RunDir(), "start-prompt.md"), "outputs": outputs}
	}
	driver := start("driver", "report.md")
	lost := start("lost", "lost.md")
	runner.SetStepTie(shuttleengine.StepTie{StepsDir: filepath.Join(anchor, "steps"), TraceID: "trace-1"})
	darn := start("darn", "summary.md", "notes.md")
	advisor := start("advisor", "advice.md")
	lostRunDir := filepath.Dir(lost.(map[string]any)["prompt_path"].(string))
	if err := os.WriteFile(filepath.Join(lostRunDir, "run.json"), []byte("{"), 0o644); err != nil {
		t.Fatalf("WriteFile(run.json) = %v; want nil", err)
	}

	sibling := hub.PairRecordsSibling(hubforge.TemplatePairSlug)
	for _, tt := range []struct {
		name, cwd, strand string
		want              []any
		// wantRefusal is the text the refusal holds when want is nil.
		wantRefusal string
	}{
		{"FromTheAnchor", anchor, "", []any{advisor, darn}, ""},
		{"BelowTheAnchor", below, "", []any{advisor, darn}, ""},
		{"WorktreeRootAboveTheAnchor", root, "", []any{advisor, darn}, ""},
		{"BesideTheAnchor", beside, "", []any{advisor, darn}, ""},
		{"RecordsSibling", sibling, "", []any{advisor, darn}, ""},
		{"AStepsAgentReadsItsOwnRun", root, "darn", []any{darn}, ""},
		{"AnAgentNoStepStartedReadsItsOwnRun", root, "driver", []any{driver}, ""},
		{"AWorktreeWithNoRunIsRefused", hub.PrimeWorktree(), "", nil, "no agent run is in progress in " + hub.PrimeWorktree()},
		{"AStrandWhoseRecordDoesNotReadIsRefused", root, "lost", nil, "read run record in " + lostRunDir},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := newLoomCLI()
			c.strandName = tt.strand
			cmd := c.outputPathsCmd()
			cmd.PersistentPreRunE = c.resolvePersistentPreRun
			var out bytes.Buffer
			code := clihelp.ExecuteIn(cmd, tt.cwd, &out, nil)
			env := envelope.Decode(t, out.String())

			if tt.want == nil {
				if code != 1 || !strings.Contains(env.Error, tt.wantRefusal) {
					t.Errorf("output-paths = %d, %s; want 1 and a refusal holding %q", code, out.String(), tt.wantRefusal)
				}
				return
			}
			if got := env.Raw["runs"]; code != 0 || !reflect.DeepEqual(got, any(tt.want)) {
				t.Errorf("output-paths = %d, runs %v, error %q; want 0 and %v", code, got, env.Error, tt.want)
			}
		})
	}
}

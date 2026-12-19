// brokerrun_integration_test.go covers the hidden broker-run verb over a real wired pair, up to its kind's dispatch.
// A kind that runs to success needs a live provider session, which only a provider-backed tier reaches.

package loomcli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/strandbroker"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// putStandInTenterOnPath puts a stand-in tenter on PATH, which is what tenting.Look finds under test.
// A run then passes the tenter check.
// It sets PATH, so the caller does not run in parallel.
func putStandInTenterOnPath(t *testing.T) {
	t.Helper()
	stubDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(stubDir, tenting.Program), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write the stand-in tenter: %v", err)
	}
	t.Setenv("PATH", stubDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// runBrokerRun writes request to a new run directory and runs the broker-run verb over it from worktree.
// It returns the result the verb recorded.
func runBrokerRun(t *testing.T, worktree string, request strandbroker.RunRequest) strandbroker.RunResult {
	t.Helper()
	dir := t.TempDir()
	if err := strandbroker.WriteRunRequest(dir, request, ""); err != nil {
		t.Fatalf("WriteRunRequest: %v", err)
	}
	var out bytes.Buffer
	if code := clihelp.ExecuteIn(Command(), worktree, &out, []string{strandbroker.RunnerVerb, dir}); code != 0 {
		t.Fatalf("loom %s exit = %d, output %q; want 0 once the result is written", strandbroker.RunnerVerb, code, out.String())
	}
	result, found, err := strandbroker.ReadRunResult(dir)
	if err != nil || !found {
		t.Fatalf("ReadRunResult() = found %v, err %v; want a recorded result", found, err)
	}
	return result
}

// TestBrokerRunCmd_RecordsEachKindsRefusalAndRelaunchesInAPairOfAnyRecipe asserts each broker-run request's result.
// Each kind's refusal is recorded as a failed result.
// The pair holds no loom run and its hub no host git policy.
// The relaunch row then seeds a recipe `lym loom` does not serve.
// That relaunch reaches the relaunch itself, which fails on the strand it does not know,
// so it is not refused for the pair's recipe.
// The last row leaves the pair's worktree on another branch.
// It does not run in parallel since it sets PATH and XDG_STATE_HOME.
func TestBrokerRunCmd_RecordsEachKindsRefusalAndRelaunchesInAPairOfAnyRecipe(t *testing.T) {
	tiergate.Require(t, 1)
	_, loc, worktree, _ := newWiredPairFixture(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	putStandInTenterOnPath(t)

	// The rows share one fixture and run in order, so none is parallel.
	tests := []struct {
		name    string
		prepare func(t *testing.T)
		request strandbroker.RunRequest
		// wantAnyOf holds texts of which the recorded error names at least one, unchecked when empty.
		wantAnyOf []string
		// wantNone holds texts the recorded error names none of.
		wantNone []string
	}{
		{
			name:      "LoomStepWithNoRun",
			request:   strandbroker.RunRequest{Kind: strandbroker.KindLoomStep},
			wantAnyOf: []string{"no seed", "lym loom start"},
		},
		{
			name:      "MergeInWithNoHostGitPolicy",
			request:   strandbroker.RunRequest{Kind: strandbroker.KindFabricMerge, Step: strandbroker.MergeStepIn},
			wantAnyOf: []string{"copy internal/tenting/hostgitpolicy/"},
		},
		{
			name: "RelaunchInAPairOfAnyRecipe",
			prepare: func(t *testing.T) {
				if err := shedrun.WriteSeed(loc, shedrun.SelfRunID, shedrun.Seed{Recipe: shedrun.RecipeBatten, Driver: shedrun.DriverGo}); err != nil {
					t.Fatalf("shedrun.WriteSeed: %v", err)
				}
				// The rows that follow run over a pair that holds no loom run.
				t.Cleanup(func() {
					if err := os.Remove(shedrun.SeedFile(loc, shedrun.SelfRunID)); err != nil && !os.IsNotExist(err) {
						t.Errorf("remove the batten seed: %v", err)
					}
				})
			},
			request:  strandbroker.RunRequest{Relaunch: strandbroker.RelaunchReplay, TargetGUID: "no-such-strand"},
			wantNone: []string{"is not a loom recipe"},
		},
		{
			name:      "ResetWithHeadOnAnotherBranch",
			prepare:   func(t *testing.T) { gitkit.Git(t, worktree, "switch", "-q", "-c", "another-branch") },
			request:   strandbroker.RunRequest{Kind: strandbroker.KindWebsterReset, Batch: 1},
			wantAnyOf: []string{"git switch"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.prepare != nil {
				tt.prepare(t)
			}
			request := tt.request
			request.Worktree, request.WorktreePath, request.Hub = loc.WorktreeName, worktree, loc.HubPath

			result := runBrokerRun(t, worktree, request)
			if result.Outcome != "failed" {
				t.Errorf("result.Outcome = %q; want %q", result.Outcome, "failed")
			}
			if len(tt.wantAnyOf) > 0 {
				named := slices.ContainsFunc(tt.wantAnyOf, func(text string) bool { return strings.Contains(result.Error, text) })
				if !named {
					t.Errorf("result.Error = %q; want it to name one of %q", result.Error, tt.wantAnyOf)
				}
			}
			for _, text := range tt.wantNone {
				if strings.Contains(result.Error, text) {
					t.Errorf("result.Error = %q; want it not to name %q", result.Error, text)
				}
			}
		})
	}
}

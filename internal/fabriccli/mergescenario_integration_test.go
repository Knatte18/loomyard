// mergescenario_integration_test.go drives the "lym fabric merge", "merge-in", "merge-stage" and "status" verbs.
// It runs them as an ordered scenario, end-to-end through clihelp.ExecuteIn.
// Every step shares one real hubforge hub but the target-pair step, which copies a hub of its own.
// It checks the JSON envelope at the CLI boundary: exit codes and the sorted "conflicts" array.
// It also checks the "unresolved" paths of a refused conclusion and the paths "merge-stage" echoes.
// It checks that "partial" stays false on a conflict envelope, and that a pinned typed error shows its fixed text.
// Package fabriccli_test, sharing the single TestMain in testmain_test.go.

package fabriccli_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// commitOnBranchCLI checks out branch in dir, creating it off the current checkout when it does not exist yet.
// It writes filename with content, commits msg, then switches back to the branch that was checked out before.
func commitOnBranchCLI(t *testing.T, dir, branch, filename, content, msg string) {
	t.Helper()

	current := strings.TrimSpace(gitOutputCLI(t, dir, "branch", "--show-current"))
	if gitkit.BranchExists(t, dir, branch) {
		gitkit.Git(t, dir, "checkout", "-q", branch)
	} else {
		gitkit.Git(t, dir, "checkout", "-q", "-b", branch)
	}

	gitkit.CommitFile(t, dir, filename, content, msg)

	gitkit.Git(t, dir, "checkout", "-q", current)
}

// branchAtCurrentHEADCLI creates branch in dir at the current HEAD, without checking it out or adding a commit.
// It sets up the already-up-to-date fixture shape.
func branchAtCurrentHEADCLI(t *testing.T, dir, branch string) {
	t.Helper()
	gitkit.MustRun(t, dir, "git", "branch", branch)
}

// setupConflictingDivergenceCLI makes merging branch into dir's current branch conflict on filename.
// It seeds filename on the current branch and branches off it.
// It then diverges the branch's copy and the current branch's copy of filename.
func setupConflictingDivergenceCLI(t *testing.T, dir, branch, filename string) {
	t.Helper()

	gitkit.CommitFile(t, dir, filename, "seed content\n", "seed "+filename)
	commitOnBranchCLI(t, dir, branch, filename, "branch content\n", "diverge "+filename+" on "+branch)
	gitkit.CommitFile(t, dir, filename, "current content\n", "diverge "+filename+" on current")
}

// divergeConflicting makes merging branch into the prime pair conflict on filename.
// It also cuts the weft counterpart of branch at the weft's current HEAD.
func divergeConflicting(t *testing.T, h *hubforge.Hub, branch, filename string) {
	t.Helper()

	setupConflictingDivergenceCLI(t, h.PrimeWorktree(), branch, filename)
	branchAtCurrentHEADCLI(t, h.PrimeRecords(), branch+"-weft")
}

// mergeInExpectingConflict runs "merge-in branch" from the prime worktree.
// It requires the conflict exit code and returns the decoded envelope.
func mergeInExpectingConflict(t *testing.T, h *hubforge.Hub, branch string) envelope.Envelope {
	t.Helper()

	code, output := runFabric(t, h.PrimeWorktree(), "merge-in", branch)
	if code != 1 {
		t.Fatalf("Execute(merge-in %s) = %d; want 1 (a conflict envelope)\noutput: %s", branch, code, output)
	}
	return envelope.Decode(t, output)
}

// resolveConflictFile overwrites filename in the prime worktree with content.
func resolveConflictFile(t *testing.T, h *hubforge.Hub, filename, content string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(h.PrimeWorktree(), filename), []byte(content), 0o644); err != nil {
		t.Fatalf("write resolution %s: %v", filename, err)
	}
}

// stringSliceField reads fields[key] as a JSON array of strings.
// It fails the test when the key is absent or is not an array of strings.
func stringSliceField(t *testing.T, fields map[string]any, key string) []string {
	t.Helper()

	raw, ok := fields[key].([]any)
	if !ok {
		t.Fatalf("envelope[%q] = %v; want an array", key, fields[key])
	}
	values := make([]string, len(raw))
	for i, entry := range raw {
		values[i], ok = entry.(string)
		if !ok {
			t.Fatalf("envelope[%q][%d] = %v; want a string", key, i, entry)
		}
	}
	return values
}

// requireContinueRefused runs "merge --continue" from the prime worktree.
// It requires the unresolved-conflicts refusal listing exactly wantUnresolved and carrying no "conflicts" key.
// "conflicts" is the discriminator between a conflict result and a hard failure.
func requireContinueRefused(t *testing.T, h *hubforge.Hub, wantUnresolved ...string) {
	t.Helper()

	code, output := runFabric(t, h.PrimeWorktree(), "merge", "--continue")
	if code != 1 {
		t.Fatalf("Execute(merge --continue) with conflicts unstaged = %d; want 1\noutput: %s", code, output)
	}
	env := envelope.RequireErr(t, output, "unresolved conflicts remain")
	if got := stringSliceField(t, env.Raw, "unresolved"); !slices.Equal(got, wantUnresolved) {
		t.Errorf("Execute(merge --continue) unresolved = %v; want %v", got, wantUnresolved)
	}
	if _, present := env.Raw["conflicts"]; present {
		t.Errorf("Execute(merge --continue) carries a \"conflicts\" key; want the remaining paths under \"unresolved\" only")
	}
}

// TestCommand_MergeScenario runs the merge-family checks over one hub, but for the last step, which copies its own.
// Each step cuts its own branches and conflict files and leaves no merge parked, so steps do not disturb each other.
// The scenario calls t.Parallel as a whole; no step does, because they share the one hub.
func TestCommand_MergeScenario(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})

	steps := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"MergeInConflictIsStagedAndConcluded", func(t *testing.T) {
			// A merge-in conflicting on two warp-side paths yields the failure envelope's sorted "conflicts" array.
			// Its "partial" is false, and status then reports the parked merge.
			// The conclusion refuses while a path is unstaged, listing the remaining paths under "unresolved":
			// content edits do not clear an index entry, so a resolved but unstaged path still counts.
			// merge-stage refuses a path that is not conflicted, naming it and staging nothing of the call.
			// It echoes a path passed twice once.
			// The conclusion with -m then commits under that subject.
			setupConflictingDivergenceCLI(t, h.PrimeWorktree(), "flow-feature", "flow-a.txt")
			setupConflictingDivergenceCLI(t, h.PrimeWorktree(), "flow-feature", "flow-b.txt")
			// A webster run with no outcome is in flight, so merge-in warns for state under the hub's own anchor.
			// Its begun batch makes Webster the active implementer, whatever implementer the setting names.
			// The state is committed on the prime weft before the weft feature branch is cut, so the pair stays clean.
			websterDir := websterengine.Dir(h.Location.AnchorPath())
			if err := os.MkdirAll(websterDir, 0o755); err != nil {
				t.Fatalf("MkdirAll(%s): %v", websterDir, err)
			}
			if err := os.WriteFile(filepath.Join(websterDir, "state.json"), []byte(`{"batches":{"1":{}}}`+"\n"), 0o644); err != nil {
				t.Fatalf("WriteFile(state.json): %v", err)
			}
			gitkit.MustRun(t, h.PrimeRecords(), "git", "add", "-A")
			gitkit.MustRun(t, h.PrimeRecords(), "git", "commit", "-q", "-m", "seed webster state")
			branchAtCurrentHEADCLI(t, h.PrimeRecords(), "flow-feature-weft")

			mergeInEnv := mergeInExpectingConflict(t, h, "flow-feature")
			if mergeInEnv.OK {
				t.Errorf("Execute(merge-in) ok = true; want false on a conflict envelope")
			}
			if mergeInEnv.Partial == nil || *mergeInEnv.Partial {
				t.Errorf("Execute(merge-in) partial = %v; want present and false", mergeInEnv.Partial)
			}
			if got := stringSliceField(t, mergeInEnv.Raw, "conflicts"); !slices.Equal(got, []string{"flow-a.txt", "flow-b.txt"}) {
				t.Fatalf("Execute(merge-in) conflicts = %v; want [flow-a.txt flow-b.txt], both warp-side paths in order", got)
			}
			if _, present := mergeInEnv.Raw["mutations"]; !present {
				t.Errorf("Execute(merge-in) output missing 'mutations' key")
			}
			warnings := stringSliceField(t, mergeInEnv.Raw, "warnings")
			if len(warnings) != 1 || !strings.Contains(warnings[0], "Webster is mid-run in this worktree") {
				t.Errorf("Execute(merge-in) warnings = %q; want one entry naming the Webster run in flight", warnings)
			}

			code, output := runFabric(t, h.PrimeWorktree(), "status")
			if code != 0 {
				t.Fatalf("Execute(status) = %d; want 0\noutput: %s", code, output)
			}
			if inProgress, present := envelope.Decode(t, output).Raw["merge_in_progress"]; !present || inProgress != true {
				t.Errorf("Execute(status) merge_in_progress = %v (present %v); want true while the merge is parked", inProgress, present)
			}

			resolveConflictFile(t, h, "flow-a.txt", "resolved\n")
			requireContinueRefused(t, h, "flow-a.txt", "flow-b.txt")

			code, output = runFabric(t, h.PrimeWorktree(), "merge-stage", "flow-a.txt", "flow-a.txt")
			if code != 0 {
				t.Fatalf("Execute(merge-stage flow-a.txt flow-a.txt) = %d; want 0\noutput: %s", code, output)
			}
			stageEnv := envelope.RequireOK(t, output)
			if got := stringSliceField(t, stageEnv.Raw, "staged"); !slices.Equal(got, []string{"flow-a.txt"}) {
				t.Errorf("Execute(merge-stage) staged = %v; want [flow-a.txt], one entry for the duplicated path", got)
			}
			if _, present := stageEnv.Raw["mutations"]; !present {
				t.Errorf("Execute(merge-stage) output missing 'mutations' key; every mutating verb's envelope carries it")
			}
			if stageEnv.Partial == nil || *stageEnv.Partial {
				t.Errorf("Execute(merge-stage) partial = %v; want present and false", stageEnv.Partial)
			}

			const bogusPath = "not-conflicted-at-all.txt"
			resolveConflictFile(t, h, "flow-b.txt", "resolved\n")
			code, output = runFabric(t, h.PrimeWorktree(), "merge-stage", "flow-b.txt", bogusPath)
			if code != 1 {
				t.Fatalf("Execute(merge-stage flow-b.txt %s) = %d; want 1\noutput: %s", bogusPath, code, output)
			}
			if !strings.Contains(output, bogusPath) {
				t.Errorf("Execute(merge-stage) error output = %q; want it to name %q", output, bogusPath)
			}
			// The verb partitions every path before staging anything, so the good path of the refused call stays unmerged.
			unmerged := exec.Command("git", "diff", "--name-only", "--diff-filter=U")
			unmerged.Dir = h.PrimeWorktree()
			out, err := unmerged.Output()
			if err != nil {
				t.Fatalf("git diff --name-only --diff-filter=U: %v", err)
			}
			if strings.TrimSpace(string(out)) != "flow-b.txt" {
				t.Errorf("unmerged paths after a refused merge-stage = %q; want flow-b.txt alone", out)
			}
			requireContinueRefused(t, h, "flow-b.txt")

			if code, output := runFabric(t, h.PrimeWorktree(), "merge-stage", "flow-b.txt"); code != 0 {
				t.Fatalf("Execute(merge-stage flow-b.txt) = %d; want 0\noutput: %s", code, output)
			}
			const wantSubject = "crucible: chosen merge message"
			code, output = runFabric(t, h.PrimeWorktree(), "merge", "--continue", "-m", wantSubject)
			if code != 0 {
				t.Fatalf("Execute(merge --continue -m) = %d; want 0\noutput: %s", code, output)
			}
			if committed, _ := envelope.RequireOK(t, output).Raw["committed"].(bool); !committed {
				t.Errorf("Execute(merge --continue) committed = false; want true")
			}
			if got := strings.TrimSpace(gitOutputCLI(t, h.PrimeWorktree(), "log", "-1", "--format=%s")); got != wantSubject {
				t.Errorf("conclude-commit subject = %q; want %q", got, wantSubject)
			}
		}},
		{"MergeAbortRestoresTheParkedMerge", func(t *testing.T) {
			divergeConflicting(t, h, "abort-feature", "abort-conflict.txt")
			before := gitkit.RevParse(t, h.PrimeWorktree(), "HEAD")
			mergeInExpectingConflict(t, h, "abort-feature")

			if code, output := runFabric(t, h.PrimeWorktree(), "merge", "--abort"); code != 0 {
				t.Fatalf("Execute(merge --abort) = %d; want 0\noutput: %s", code, output)
			}
			if got := gitkit.RevParse(t, h.PrimeWorktree(), "HEAD"); got != before {
				t.Errorf("prime HEAD after merge --abort = %s; want the pre-merge %s", got, before)
			}
		}},
		{"MergeInOfAContainedBranchIsAlreadyUpToDate", func(t *testing.T) {
			branchAtCurrentHEADCLI(t, h.PrimeWorktree(), "uptodate-feature")
			branchAtCurrentHEADCLI(t, h.PrimeRecords(), "uptodate-feature-weft")

			code, output := runFabric(t, h.PrimeWorktree(), "merge-in", "uptodate-feature")
			if code != 0 {
				t.Fatalf("merge-in = %d; want 0\noutput: %s", code, output)
			}
			if upToDate, _ := envelope.RequireOK(t, output).Raw["already_up_to_date"].(bool); !upToDate {
				t.Errorf("already_up_to_date = false; want true\noutput: %s", output)
			}
		}},
		{"MergeIntoATargetPairSquashesOrSelfAborts", func(t *testing.T) {
			// A clean "merge <branch> --squash" run from a second pair's worktree commits.
			// A conflicting "merge <branch>" there reports the fixed ErrMergeInRequired message and leaves the target unchanged.
			// The source branches are seeded on the prime pair, and each merge runs with cwd on the target pair.
			// The step copies a hub of its own that already holds the target pair.
			const target = hubforge.TemplatePairSlug
			h := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{target}})

			commitOnBranchCLI(t, h.PrimeWorktree(), "squash-feature", "warp-feature.txt", "warp feature\n", "warp: add feature")
			commitOnBranchCLI(t, h.PrimeRecords(), "squash-feature-weft", "weft-feature.txt", "weft feature\n", "weft: add feature")
			code, output := runFabric(t, h.PairCodeWorktree(target), "merge", "squash-feature", "--squash")
			if code != 0 {
				t.Fatalf("Execute(merge squash-feature --squash) = %d; want 0\noutput: %s", code, output)
			}
			if committed, _ := envelope.RequireOK(t, output).Raw["committed"].(bool); !committed {
				t.Errorf("Execute(merge --squash) committed = false; want true")
			}

			gitkit.CommitFile(t, h.PairCodeWorktree(target), "selfabort-conflict.txt", "target content\n", "target: seed selfabort-conflict.txt")
			commitOnBranchCLI(t, h.PrimeWorktree(), "selfabort-feature", "selfabort-conflict.txt", "feature content\n", "feature: diverge selfabort-conflict.txt")
			commitOnBranchCLI(t, h.PrimeRecords(), "selfabort-feature-weft", "clean-weft.txt", "clean\n", "weft: clean branch")
			warpBefore := gitkit.RevParse(t, h.PairCodeWorktree(target), "HEAD")
			weftBefore := gitkit.RevParse(t, h.PairRecordsSibling(target), "HEAD")

			code, output = runFabric(t, h.PairCodeWorktree(target), "merge", "selfabort-feature")
			if code != 1 {
				t.Fatalf("Execute(merge selfabort-feature) [would conflict] = %d; want 1\noutput: %s", code, output)
			}
			result := envelope.RequireErr(t, output, "")
			wantErr := `fabricengine: merge produced conflicts and was aborted; run "lym fabric merge-in" in the source branch's own worktree first, then retry`
			if result.Error != wantErr {
				t.Errorf("Execute(merge) [would conflict] error = %q; want %q", result.Error, wantErr)
			}
			if got := gitkit.RevParse(t, h.PairCodeWorktree(target), "HEAD"); got != warpBefore {
				t.Errorf("target warp HEAD after self-aborted merge = %q; want unchanged %q", got, warpBefore)
			}
			if got := gitkit.RevParse(t, h.PairRecordsSibling(target), "HEAD"); got != weftBefore {
				t.Errorf("target weft HEAD after self-aborted merge = %q; want unchanged %q", got, weftBefore)
			}
		}},
	}
	for _, step := range steps {
		if !t.Run(step.name, step.run) {
			return
		}
	}
}

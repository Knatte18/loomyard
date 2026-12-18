// hubmutation_integration_test.go drives the fabric CLI's push, unwire, add and remove verbs as an ordered scenario.
// The steps share one real hub, but for the push-and-unwire step, which copies a hub of its own.
// It covers the two-sided bypass push, "push" from a task pair and from the prime, "unwire" and its dry run,
// and an add refused before any mutation.
// It asserts each verb's envelope and exit-code contract.
// A pre-flight failure is a bare error with neither "mutations" nor "partial".
// Package fabriccli_test, sharing the single TestMain in testmain_test.go.

package fabriccli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriccli"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCommand_HubMutationScenario runs the mutating-verb checks over one hub.
// The task pair's step alone copies a hub of its own.
// Steps run serially in this order, each one leaving state the next tolerates.
// The scenario calls t.Parallel as a whole; no step does, because they share the one hub.
func TestCommand_HubMutationScenario(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})

	steps := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"BypassPushAdvancesBothUpstreams", func(t *testing.T) {
			// With unpushed commits on both sides, --warp-path/--weft-path bypass push exits 0,
			// and both bare upstreams' HEAD matches their local checkout's HEAD.
			// Add one more commit on top of the weft side's already-pushed history,
			// so the weft side has something unpushed to push.
			placeholderFile := filepath.Join(h.PrimeRecords(), lymdirs.LymDirName, "placeholder")
			if err := os.WriteFile(placeholderFile, []byte("bypass push test"), 0o644); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
			gitkit.MustRun(t, h.PrimeRecords(), "git", "add", ".")
			gitkit.MustRun(t, h.PrimeRecords(), "git", "commit", "-q", "-m", "weft bypass push")

			// The prime pair's weft branch: the bare-side assertion below checks that branch, not the bare's own HEAD symref.
			// A real hub's weft bare also carries weft:main's own "main" branch, the board checkout,
			// and its default HEAD may not name the prime pair's branch.
			weftBranch := strings.TrimSpace(gitOutputCLI(t, h.PrimeRecords(), "rev-parse", "--abbrev-ref", "HEAD"))
			wantWeftSHA := gitkit.RevParse(t, h.PrimeRecords(), "HEAD")
			wantWarpSHA := gitkit.RevParse(t, h.PrimeWorktree(), "HEAD")

			// A real forked push child cannot be observed from a test binary, since it would re-exec the test binary.
			// The synchronous bypass handler that the child runs is the deterministic proof that a supplied path is pushed.
			// It runs from the hub's board worktree, where the real child starts.
			// The bypass branch resolves its hub from cwd and points the process-wide trace sink there.
			traceSinkMu.RLock()
			t.Cleanup(traceSinkMu.RUnlock)
			t.Cleanup(func() { logger.SetDurableSinkDir("") })
			var out bytes.Buffer
			exitCode := clihelp.ExecuteIn(fabriccli.Command(), h.BoardDir(), &out, []string{
				"--warp-path", h.PrimeWorktree(),
				"--weft-path", h.PrimeRecords(),
				"push",
			})
			if exitCode != 0 {
				t.Fatalf("Execute bypass push = %d; want 0\noutput: %s", exitCode, out.String())
			}

			envelope.RequireOK(t, out.String())

			if gotWeftSHA := gitkit.RevParse(t, h.RecordsBare, "refs/heads/"+weftBranch); gotWeftSHA != wantWeftSHA {
				t.Errorf("weft bare %s = %s; want %s (the unpushed commit was not pushed)", weftBranch, gotWeftSHA, wantWeftSHA)
			}
			if gotWarpSHA := gitkit.RevParse(t, h.CodeBare, "HEAD"); gotWarpSHA != wantWarpSHA {
				t.Errorf("warp bare HEAD = %s; want %s (the unpushed commit was not pushed)", gotWarpSHA, wantWarpSHA)
			}
		}},
		{"PushAndUnwireATaskPair", func(t *testing.T) {
			// With unpushed commits on both sides of a task pair, "lym fabric push" run from the pair's code worktree exits 0.
			// Both bare upstreams sit at their local checkout's HEAD, and nothing is reported as skipped.
			// Bare "lym fabric unwire" in the pair then exits 0 with "applied":false and no mutation.
			// "unwire --apply" then reports "applied":true, and removing the unwired pair exits 0.
			// The step copies a hub of its own that already holds the pair, so the later steps never see it.
			const slug = hubforge.TemplatePairSlug
			h := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{slug}})
			pairWarp, pairWeft := h.PairCodeWorktree(slug), h.PairRecordsSibling(slug)
			gitkit.CommitFile(t, pairWarp, "warp-push.txt", "warp\n", "warp push")
			gitkit.CommitFile(t, pairWeft, filepath.Join(lymdirs.LymDirName, "weft-push.txt"), "weft\n", "weft push")

			warpBranch := gitkit.CurrentBranch(t, pairWarp)
			weftBranch := gitkit.CurrentBranch(t, pairWeft)
			wantWeftSHA := gitkit.RevParse(t, pairWeft, "HEAD")
			wantWarpSHA := gitkit.RevParse(t, pairWarp, "HEAD")

			code, output := runFabric(t, pairWarp, "push")
			if code != 0 {
				t.Fatalf("Execute(push) = %d; want 0\noutput: %s", code, output)
			}
			env := envelope.RequireOK(t, output)
			if _, skipped := env.Raw["code_push_skipped"]; skipped {
				t.Errorf("push envelope carries code_push_skipped in a task pair: %s", output)
			}
			if got := gitkit.RevParse(t, h.RecordsBare, "refs/heads/"+weftBranch); got != wantWeftSHA {
				t.Errorf("weft bare %s = %s; want %s (the weft side was not pushed)", weftBranch, got, wantWeftSHA)
			}
			if got := gitkit.RevParse(t, h.CodeBare, "refs/heads/"+warpBranch); got != wantWarpSHA {
				t.Errorf("warp bare %s = %s; want %s (the warp side was not pushed)", warpBranch, got, wantWarpSHA)
			}

			code, output = runFabric(t, pairWarp, "unwire")
			if code != 0 {
				t.Fatalf("Execute(unwire) = %d; want 0\noutput: %s", code, output)
			}
			env = envelope.RequireOK(t, output)
			if applied, present := env.Raw["applied"]; !present || applied != false {
				t.Errorf("bare unwire envelope applied = %v (present %v); want false\noutput: %s", applied, present, output)
			}
			if mutations, _ := env.Raw["mutations"].([]any); len(mutations) != 0 {
				t.Errorf("bare unwire envelope mutations = %v; want none\noutput: %s", mutations, output)
			}

			code, output = runFabric(t, pairWarp, "unwire", "--apply")
			if code != 0 {
				t.Fatalf("Execute(unwire --apply) = %d; want 0\noutput: %s", code, output)
			}
			env = envelope.RequireOK(t, output)
			if applied, _ := env.Raw["applied"].(bool); !applied {
				t.Errorf("unwire --apply envelope applied = false; want true\noutput: %s", output)
			}

			code, output = runFabric(t, h.PrimeWorktree(), "remove", slug)
			if code != 0 {
				t.Fatalf("Execute(remove) of the unwired pair = %d; want 0\noutput: %s", code, output)
			}
		}},
		{"AddLeftoverWarpIsBarePreflightError", func(t *testing.T) {
			// A removed pair's landed warp branch still on origin, beside an archived weft branch and no local weft branch, blocks the re-add with a pre-flight failure, so a bare error carrying neither `mutations` nor `partial`.
			const slug = "leftover-slug"

			if code, output := runFabric(t, h.PrimeWorktree(), "add", slug); code != 0 {
				t.Fatalf("first add exit = %d; output: %s", code, output)
			}
			warp := h.PairCodeWorktree(slug)
			gitkit.CommitFile(t, warp, "work.txt", "work\n", "warp work")
			gitkit.MustRun(t, warp, "git", "push", "--quiet", "origin", slug)
			gitkit.MustRun(t, h.PrimeWorktree(), "git", "merge", "--squash", slug)
			gitkit.Git(t, h.PrimeWorktree(), "commit", "-m", "land "+slug)
			if code, output := runFabric(t, h.PrimeWorktree(), "remove", slug); code != 0 {
				t.Fatalf("remove exit = %d; output: %s", code, output)
			}

			code, output := runFabric(t, h.PrimeWorktree(), "add", slug)
			if code == 0 {
				t.Fatalf("second add exit = 0; want non-zero; output: %s", output)
			}
			env := envelope.RequireErr(t, output, slug)
			if _, present := env.Raw["mutations"]; present {
				t.Errorf("envelope carries \"mutations\"; a pre-flight failure must not")
			}
			if env.Partial != nil {
				t.Errorf("envelope carries \"partial\"; a pre-flight failure must not")
			}
		}},
		{"PrimePushReportsItsUnpushedCodeBranchAndPushesRecords", func(t *testing.T) {
			// With an unpushed commit on the prime's code branch, "lym fabric push" from the prime exits 0, pushes the records side, leaves the code branch on its bare unchanged, and names the skipped branch in code_push_skipped.
			warpBranch := gitkit.CurrentBranch(t, h.PrimeWorktree())
			warpBareBefore := gitkit.RevParse(t, h.CodeBare, "refs/heads/"+warpBranch)

			gitkit.CommitFile(t, h.PrimeWorktree(), "local-only.txt", "local\n", "local warp work")
			gitkit.CommitFile(t, h.PrimeRecords(), filepath.Join(lymdirs.LymDirName, "weft-after-skip.txt"), "weft\n", "weft after skip")
			weftBranch := gitkit.CurrentBranch(t, h.PrimeRecords())

			code, output := runFabric(t, h.PrimeWorktree(), "push")
			if code != 0 {
				t.Fatalf("Execute(push) from the prime = %d; want 0\noutput: %s", code, output)
			}
			env := envelope.RequireOK(t, output)
			skipped, _ := env.Raw["code_push_skipped"].(string)
			if !strings.Contains(skipped, warpBranch) {
				t.Errorf("code_push_skipped = %q; want it to name branch %q", skipped, warpBranch)
			}

			if got, want := gitkit.RevParse(t, h.RecordsBare, "refs/heads/"+weftBranch), gitkit.RevParse(t, h.PrimeRecords(), "HEAD"); got != want {
				t.Errorf("weft bare %s = %s; want %s (the records side must be pushed)", weftBranch, got, want)
			}
			if got := gitkit.RevParse(t, h.CodeBare, "refs/heads/"+warpBranch); got != warpBareBefore {
				t.Errorf("warp bare %s = %s; want unchanged %s (the prime's code side is never pushed)", warpBranch, got, warpBareBefore)
			}
		}},
	}
	for _, step := range steps {
		if !t.Run(step.name, step.run) {
			return
		}
	}
}

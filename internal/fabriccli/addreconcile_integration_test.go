// addreconcile_integration_test.go drives the fabric CLI's add, reconcile and merge-in verbs over one hub.
// It covers pairs forked with `add --parent` or adopted with `add --adopt-local`.
// It also covers a reconcile from a pair at another anchor, and the reconcile a merge-in runs before it merges.
// Package fabriccli_test, sharing the single TestMain in testmain_test.go.

package fabriccli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCommand_AddAndReconcileOverOneHub runs the add and reconcile checks over one hub.
// Steps run serially in this order, each over pairs and branches of its own.
// The merge-in step comes last: its merge conflicts and stays parked, and a reconcile skips a worktree that is mid-merge.
// The test calls t.Parallel as a whole; no step does, because they share the one hub.
func TestCommand_AddAndReconcileOverOneHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	prime := h.PrimeWorktree()

	// A member added with --parent forks from the parent pair's branch and records the parent worktree.
	t.Run("AddParentForksFromThePair", func(t *testing.T) {
		const beam = "beam"
		const slug = "member"
		if code, output := runFabric(t, prime, "add", beam); code != 0 {
			t.Fatalf("add %s exit = %d; output: %s", beam, code, output)
		}
		gitkit.CommitFile(t, h.PairCodeWorktree(beam), "beam-only.txt", "beam\n", "commit on the beam")
		beamHead := strings.TrimSpace(gitOutputCLI(t, h.PairCodeWorktree(beam), "rev-parse", "HEAD"))

		code, output := runFabric(t, prime, "add", slug, "--parent", beam)
		if code != 0 {
			t.Fatalf("add %s --parent %s exit = %d; output: %s", slug, beam, code, output)
		}
		envelope.RequireOK(t, output)
		if got := strings.TrimSpace(gitOutputCLI(t, h.PairCodeWorktree(slug), "rev-parse", "HEAD")); got != beamHead {
			t.Errorf("member HEAD = %s; want the beam's HEAD %s", got, beamHead)
		}
		origin, found, err := fabricengine.ReadOriginFor(h.Location, slug)
		if err != nil || !found || origin.ParentWorktree != beam {
			t.Errorf("ReadOriginFor(%q) = (%+v, %v, %v); want a record naming %q as the parent worktree", slug, origin, found, err, beam)
		}
	})

	// An existing local branch of the slug refuses a plain add, and --adopt-local adopts it.
	t.Run("AddAdoptLocalAdoptsTheBranch", func(t *testing.T) {
		const slug = "adopted"
		defaultBranch := strings.TrimSpace(gitOutputCLI(t, prime, "rev-parse", "--abbrev-ref", "HEAD"))
		gitkit.MustRun(t, prime, "git", "switch", "-c", slug)
		gitkit.CommitFile(t, prime, "adopted.txt", "adopted\n", "commit on the local branch")
		commit := strings.TrimSpace(gitOutputCLI(t, prime, "rev-parse", "HEAD"))
		gitkit.MustRun(t, prime, "git", "switch", defaultBranch)

		if code, output := runFabric(t, prime, "add", slug); code == 0 {
			t.Fatalf("add %s over an existing local branch exit = 0; want a refusal\noutput: %s", slug, output)
		}
		code, output := runFabric(t, prime, "add", slug, "--adopt-local")
		if code != 0 {
			t.Fatalf("add %s --adopt-local exit = %d; output: %s", slug, code, output)
		}
		envelope.RequireOK(t, output)
		if got := strings.TrimSpace(gitOutputCLI(t, h.PairCodeWorktree(slug), "rev-parse", "HEAD")); got != commit {
			t.Errorf("adopted pair HEAD = %s; want the branch's commit %s", got, commit)
		}
	})

	// A warp branch of the slug on origin whose tip the prime's HEAD lacks, with no records branch anywhere, refuses the add.
	// The refusal comes before any mutation, so it is a bare error carrying neither "mutations" nor "partial".
	t.Run("AddOverALeftoverWarpIsABarePreflightError", func(t *testing.T) {
		const slug = "leftover-slug"
		leftover := gitkit.Git(t, prime, "commit-tree", "HEAD^{tree}", "-p", "HEAD", "-m", "leftover warp work")
		gitkit.MustRun(t, prime, "git", "push", "--quiet", "origin", leftover+":refs/heads/"+slug)

		code, output := runFabric(t, prime, "add", slug)
		if code == 0 {
			t.Fatalf("add %s over a leftover warp exit = 0; want a refusal\noutput: %s", slug, output)
		}
		env := envelope.RequireErr(t, output, slug)
		if _, present := env.Raw["mutations"]; present {
			t.Errorf("envelope carries \"mutations\"; a pre-flight failure must not\noutput: %s", output)
		}
		if env.Partial != nil {
			t.Errorf("envelope carries \"partial\"; a pre-flight failure must not\noutput: %s", output)
		}
	})

	// A reconcile from another anchor reseeds a missing hub-wide file from the prime's own base directory.
	// The prime sits at "." and holds a non-template unit of the board module;
	// a read at <prime>/sub finds nothing and would seed the template only.
	t.Run("ReconcileFromAPairAtAnotherAnchor", func(t *testing.T) {
		const slug = "anchored-pair"
		const primeBoard = "types:\n  spike: A time-boxed investigation\n"
		hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{SkipPush: true})
		hubforge.ReanchorPair(t, h, slug, "sub")
		hubforge.SeedConfig(t, h, map[string]string{"board": primeBoard})
		boardPath := configengine.ConfigFile(h.BoardDir(), "board")
		if err := os.Remove(boardPath); err != nil {
			t.Fatalf("remove the hub-wide board config: %v", err)
		}

		code, output := runFabric(t, filepath.Join(h.PairCodeWorktree(slug), "sub"), "reconcile")
		if code != 0 {
			t.Fatalf("Execute(reconcile) from the pair = %d; want 0\noutput: %s", code, output)
		}

		boardYAML, err := os.ReadFile(boardPath)
		if err != nil {
			t.Fatalf("hub-wide board config not reseeded at %s: %v", boardPath, err)
		}
		if !strings.Contains(string(boardYAML), "spike:") {
			t.Errorf("board.yaml lacks the prime's unit, so it was not read from the prime's base directory:\n%s", boardYAML)
		}
	})

	// merge-in reconciles a hub whose build stamp is stale before it merges.
	// The merge conflicts, so the prime's old key moves only when the reconcile ran first.
	// The reconcile folds the prime's loom.yaml into the Bolt checkout's, the prime's own file, and nests the key there.
	t.Run("MergeInReconcilesBeforeItMerges", func(t *testing.T) {
		gitkit.CommitFile(t, h.PrimeRecords(), configengine.ConfigFileRel("loom"), "code_max_bounces: 2\n", "fixture: old loom key")
		divergeConflicting(t, h, "stale-feature", "stale-conflict.txt")

		mergeInExpectingConflict(t, h, "stale-feature")

		got, err := os.ReadFile(configengine.ConfigFile(h.BoardDir(), "loom"))
		if err != nil {
			t.Fatalf("read the Bolt checkout's loom.yaml: %v", err)
		}
		if !strings.Contains(string(got), "max_bounces: 2") || strings.Contains(string(got), "code_max_bounces") {
			t.Errorf("Bolt loom.yaml = %q; want the old key nested", got)
		}
		if _, err := os.Stat(configengine.ConfigFile(h.PrimeWorktree(), "loom")); !os.IsNotExist(err) {
			t.Errorf("Stat(the prime's loom.yaml) error = %v; want it removed by the fold", err)
		}
	})
}

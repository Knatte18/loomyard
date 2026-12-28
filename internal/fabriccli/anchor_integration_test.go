// anchor_integration_test.go tests `lym fabric anchor`.
// It covers the print and the move of a pair a cancel kept,
// and the refusal of a verb from the moved pair's records sibling.
// It also covers the integration of a prime's move on a second clone.

package fabriccli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// newAnchorCLIHub builds a "." hub whose prime warp tracks sub/.
// It pushes the prime's warp and records branches to the hub's remotes.
func newAnchorCLIHub(t *testing.T) *hubforge.Hub {
	t.Helper()

	traceSinkMu.RLock()
	t.Cleanup(traceSinkMu.RUnlock)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	// The verb points the process-wide trace sink into the hub it moves,
	// so the sink is reset before the hub's directories are removed:
	// a parallel test's record would otherwise recreate a logs directory inside them while they go.
	t.Cleanup(func() { logger.SetDurableSinkDir("") })
	gitkit.CommitFile(t, h.PrimeWorktree(), "sub/.keep", "", "track sub")
	pushPrime(t, h)
	return h
}

// pushPrime pushes the checked-out branches of the prime's warp and records worktrees to the hub's remotes.
func pushPrime(t *testing.T, h *hubforge.Hub) {
	t.Helper()

	for _, worktree := range []string{h.PrimeRecords(), h.PrimeWorktree()} {
		gitkit.MustRun(t, worktree, "git", "push", "--quiet", "origin", "HEAD")
	}
}

// newAnchorPairHub copies the "." hub that holds the pair hubforge.TemplatePairSlug.
// It makes sub/ a tracked directory of that pair's warp, left unpushed.
func newAnchorPairHub(t *testing.T) *hubforge.Hub {
	t.Helper()

	traceSinkMu.RLock()
	t.Cleanup(traceSinkMu.RUnlock)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}})
	// Registered after the copy, so the sink is reset before the hub's directories are removed.
	t.Cleanup(func() { logger.SetDurableSinkDir("") })
	gitkit.CommitFile(t, h.PairCodeWorktree(hubforge.TemplatePairSlug), "sub/.keep", "", "track sub")
	return h
}

// writeKeptCancel leaves the records of a cancelled run whose pair slug was kept:
// the prime's record finished as cancelled, and the pair's own status, committed, still paused.
func writeKeptCancel(t *testing.T, h *hubforge.Hub, slug string) {
	t.Helper()

	pair, err := lymcwd.NamedWorktree(h.Path, slug)
	if err != nil {
		t.Fatalf("NamedWorktree(%s): %v", slug, err)
	}
	for _, location := range []*lymcwd.Location{h.Location, pair} {
		paused := shedengine.Status{State: shedengine.StatePaused}
		if err := state.WriteJSON(shedrun.StatusFile(location, slug), shedrun.StatusLock(location, slug), paused); err != nil {
			t.Fatalf("write the run status of %s in %s: %v", slug, location.WorktreeName, err)
		}
	}
	rels := []string{shedrun.StatusRel(pair, slug)}
	if _, committed, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), pair, rels, "record the pair's run", fabricengine.SyncOptions{}); err != nil || !committed {
		t.Fatalf("commit the pair's run status: committed = %v, error = %v", committed, err)
	}
	if _, err := shedrun.WriteCancelIntent(h.Location, slug, shedengine.CancelIntent{}); err != nil {
		t.Fatalf("WriteCancelIntent(%s): %v", slug, err)
	}
	if _, err := shedrun.FinishCancel(h.Location, slug, shedengine.CancelFinish{}); err != nil {
		t.Fatalf("FinishCancel(%s): %v", slug, err)
	}
}

// requireAnchorOK runs the verb from cwd, requires exit 0 and returns the decoded envelope.
func requireAnchorOK(t *testing.T, cwd string, args ...string) envelope.Envelope {
	t.Helper()

	code, output := runFabric(t, cwd, append([]string{"anchor"}, args...)...)
	if code != 0 {
		t.Fatalf("Execute(anchor %s) = %d; want 0\noutput: %s", strings.Join(args, " "), code, output)
	}
	return envelope.RequireOK(t, output)
}

func TestCommand_Anchor(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("The verb prints the anchor and moves a pair a cancel kept to sub", func(t *testing.T) {
		t.Parallel()
		const slug = hubforge.TemplatePairSlug
		h := newAnchorPairHub(t)
		primeName := h.Location.WorktreeName

		printed := requireAnchorOK(t, h.PrimeWorktree())
		if printed.Raw["slug"] != primeName || printed.Raw["anchor"] != "." {
			t.Errorf("anchor printed = %v; want the acting prime's anchor .", printed.Raw)
		}
		if named := requireAnchorOK(t, h.PrimeWorktree(), slug); named.Raw["anchor"] != "." {
			t.Errorf("anchor %s printed = %v; want .", slug, named.Raw)
		}

		// A child forked before the move keeps its own anchor.
		hubforge.AddPairWith(t, h, "child", fabricengine.AddOptions{Parent: slug})
		writeKeptCancel(t, h, slug)

		moved := requireAnchorOK(t, h.PrimeWorktree(), slug, "--set", "sub")

		if marker := gitkit.Git(t, h.PairRecordsSibling("child"), "show", "HEAD:"+lymcwd.AnchorFileName); marker != "." {
			t.Errorf("child's committed marker after the move = %q; want .", marker)
		}
		if child, err := lymcwd.NamedWorktree(h.Path, "child"); err != nil || child.AnchorRel != "." {
			t.Errorf("NamedWorktree(child) after the move = (%+v, %v); want anchor .", child, err)
		}
		if moved.Raw["changed"] != true || moved.Raw["anchor"] != "sub" || moved.Raw["from"] != "." {
			t.Errorf("anchor --set sub envelope = %v; want a change from . to sub", moved.Raw)
		}
		weft := h.PairRecordsSibling(slug)
		if marker := gitkit.Git(t, weft, "show", "HEAD:"+lymcwd.AnchorFileName); marker != "sub" {
			t.Errorf("committed marker = %q; want sub", marker)
		}
		for _, name := range []string{lymdirs.LymDirName, lymdirs.DotLymDirName} {
			if isLink, err := fslink.IsLink(filepath.Join(h.PairCodeWorktree(slug), "sub", name)); err != nil || !isLink {
				t.Errorf("%s at sub is no link (%v); want the pair wired there", name, err)
			}
			if _, err := os.Lstat(filepath.Join(h.PairCodeWorktree(slug), name)); !os.IsNotExist(err) {
				t.Errorf("%s at the old anchor: %v; want it gone", name, err)
			}
		}
		if again := requireAnchorOK(t, h.PrimeWorktree(), slug); again.Raw["anchor"] != "sub" {
			t.Errorf("anchor %s printed after the move = %v; want sub", slug, again.Raw)
		}
		if noop := requireAnchorOK(t, h.PrimeWorktree(), slug, "--set", "sub"); noop.Raw["noop"] != true || noop.Raw["changed"] != false {
			t.Errorf("anchor --set sub again = %v; want a no-op", noop.Raw)
		}

		// The records sibling's root lies above the moved anchor, so it is no anchored directory.
		// A verb there gets the records-sibling refusal, never the generic cwd-gate error.
		// That error would direct the operator deeper into the records side.
		code, output := runFabric(t, weft, "pairs")
		if code == 0 {
			t.Fatalf("Execute(pairs) from the moved pair's records sibling = 0; want a refusal\noutput: %s", output)
		}
		envelope.RequireErr(t, output, "records sibling of a pair")
	})

	t.Run("A second clone stops at the prime's move and integrates it with its own records commits", func(t *testing.T) {
		t.Parallel()
		h := newAnchorCLIHub(t)
		second := hubforge.CloneSecond(t, h)
		secondRecords := second.PrimeRecords()
		gitkit.CommitFile(t, secondRecords, lymdirs.LymDirName+"/second.txt", "second\n", "records of the second machine")
		kept := filepath.Join(secondRecords, lymdirs.DotLymDirName, "kept.txt")
		if err := os.WriteFile(kept, []byte("kept\n"), 0o644); err != nil {
			t.Fatalf("write the untracked file in the second clone's .lym: %v", err)
		}

		requireAnchorOK(t, h.PrimeWorktree(), "--set", "sub")
		pushPrime(t, h)

		recordsHead, codeHead := gitkit.RevParse(t, secondRecords, "HEAD"), gitkit.RevParse(t, second.PrimeWorktree(), "HEAD")
		for _, verb := range []string{"pull", "push"} {
			code, output := runFabric(t, second.PrimeWorktree(), verb)
			if code == 0 {
				t.Errorf("Execute(%s) in the second clone = 0; want the stop at the marker change\noutput: %s", verb, output)
			}
			if !strings.Contains(output, "lym fabric anchor") {
				t.Errorf("Execute(%s) output = %s; want the stop to name `lym fabric anchor`", verb, output)
			}
		}
		if got := gitkit.RevParse(t, secondRecords, "HEAD"); got != recordsHead {
			t.Errorf("second clone's records HEAD = %s; want %s unchanged", got, recordsHead)
		}
		if got := gitkit.RevParse(t, second.PrimeWorktree(), "HEAD"); got != codeHead {
			t.Errorf("second clone's code HEAD = %s; want %s unchanged", got, codeHead)
		}

		report, err := fabricengine.ReconcileOrigin(second.Location, fabriclayout.ReconcileScope{}, fabricengine.OriginSeams{}, fabricengine.ReconcileOptions{})
		if err != nil {
			t.Fatalf("ReconcileOrigin() error = %v; want nil", err)
		}
		stopped := false
		for _, branch := range report.Branches {
			if branch.Prime && branch.Repo == "records" && branch.State == fabriclayout.BranchAnchorStopped {
				stopped = true
			}
		}
		if !stopped {
			t.Errorf("ReconcileOrigin() branches = %+v; want the prime's records branch anchor_stopped", report.Branches)
		}
		if got, err := os.ReadFile(kept); err != nil || string(got) != "kept\n" {
			t.Errorf(".lym file after the reconcile = (%q, %v); want it unchanged", got, err)
		}

		integrated := requireAnchorOK(t, second.PrimeWorktree(), "--set", "sub")

		if integrated.Raw["changed"] != true || integrated.Raw["anchor"] != "sub" {
			t.Errorf("anchor --set sub envelope = %v; want the integration to have changed the anchor to sub", integrated.Raw)
		}
		if message, _ := integrated.Raw["dobby_start_error"].(string); message == "" || integrated.Raw["way_forward"] != "lym beam start" {
			t.Errorf("anchor --set sub envelope = %v; want the dobby start the test binary refuses reported with `lym beam start`", integrated.Raw)
		}
		if marker := gitkit.Git(t, secondRecords, "show", "HEAD:"+lymcwd.AnchorFileName); marker != "sub" {
			t.Errorf("committed marker after the integration = %q; want sub", marker)
		}
		if got := gitkit.Git(t, secondRecords, "show", "HEAD:sub/"+lymdirs.LymDirName+"/second.txt"); got != "second" {
			t.Errorf("sub/_lym/second.txt at HEAD = %q; want the second machine's commit carried to sub", got)
		}
		if upstream := gitkit.RevParse(t, secondRecords, "@{upstream}"); !gitkit.IsAncestor(t, secondRecords, upstream, "HEAD") {
			t.Errorf("upstream tip %s is no ancestor of HEAD; want the commits replayed on it", upstream)
		}
		if got, err := os.ReadFile(filepath.Join(secondRecords, "sub", lymdirs.DotLymDirName, "kept.txt")); err != nil || string(got) != "kept\n" {
			t.Errorf("sub/.lym/kept.txt = (%q, %v); want the file moved with .lym", got, err)
		}
		for _, name := range []string{lymdirs.LymDirName, lymdirs.DotLymDirName} {
			if isLink, err := fslink.IsLink(filepath.Join(second.PrimeWorktree(), "sub", name)); err != nil || !isLink {
				t.Errorf("%s at sub is no link (%v); want the prime wired there", name, err)
			}
		}
	})
}

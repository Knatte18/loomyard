// anchor_integration_test.go drives `lym fabric anchor` through clihelp.ExecuteIn over hubforge hubs.
// It covers the print and the move of a pair and the refusal of a verb from the moved pair's records sibling.
// It covers the refusals of a move and the landings a standing queue mark owes.
// It covers a child forked before its parent's move, the wait of a prime's move for hub view actions,
// and the integration of a prime's move on a second clone.
// A prime-move hub's prime warp tracks sub/ and is pushed before any second clone is made.
// A pair-move hub's pair warp tracks sub/, left unpushed.
// Either way, sub is a directory git tracks in the checkout a move starts from.
// Package fabriccli_test, sharing the single TestMain in testmain_test.go.

package fabriccli_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// requireAnchorOK runs the verb from cwd, requires exit 0 and returns the decoded envelope.
func requireAnchorOK(t *testing.T, cwd string, args ...string) envelope.Envelope {
	t.Helper()

	code, output := runFabric(t, cwd, append([]string{"anchor"}, args...)...)
	if code != 0 {
		t.Fatalf("Execute(anchor %s) = %d; want 0\noutput: %s", strings.Join(args, " "), code, output)
	}
	return envelope.RequireOK(t, output)
}

// requireAnchorWaitsForViewAction registers a sleeping process as a hub view action of owner.
// It then moves the prime from cwd to set.
// It requires the move to stay unfinished while the process lives and to finish once it ended.
func requireAnchorWaitsForViewAction(t *testing.T, h *hubforge.Hub, owner, cwd, set string) {
	t.Helper()

	// unfinishedFor spans three of the verb's two-second poll intervals.
	const unfinishedFor = 6 * time.Second
	action := execkit.Command("sleep", "60")
	proc.Detach(action)
	if err := action.Start(); err != nil {
		t.Fatalf("start the view action: %v", err)
	}
	end := func() {
		_ = action.Process.Kill()
		_ = action.Wait()
	}
	t.Cleanup(end)
	record := runproc.ChildRecord(action.Process.Pid, runproc.RoleViewAction, action.Args)
	if err := runproc.Register(fabriclayout.RunProcDir(h.Path), owner, record); err != nil {
		t.Fatalf("register the view action: %v", err)
	}

	var code int
	var output string
	moved := make(chan struct{})
	go func() {
		defer close(moved)
		code, output = runFabric(t, cwd, "anchor", h.Location.WorktreeName, "--set", set)
	}()

	select {
	case <-moved:
		t.Fatalf("anchor --set %s finished with a live view action of %s; want it to wait\noutput: %s", set, owner, output)
	case <-time.After(unfinishedFor):
	}
	end()
	<-moved
	if code != 0 {
		t.Fatalf("Execute(anchor --set %s) = %d; want 0\noutput: %s", set, code, output)
	}
	if result := envelope.RequireOK(t, output); result.Raw["anchor"] != set {
		t.Errorf("anchor --set %s envelope = %v; want the prime moved", set, result.Raw)
	}
}

// TestCommand_Anchor drives the anchor verb over hubs that run in parallel.
// The pair's move and the child fork across its parent's move each run on a hub of their own.
// On another hub, a second clone integrates the prime's move.
// On a third, the prime's move waits for hub view actions.
func TestCommand_Anchor(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("The verb prints the anchor and moves a pair to sub", func(t *testing.T) {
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

		moved := requireAnchorOK(t, h.PrimeWorktree(), slug, "--set", "sub")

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

		code, output = runFabric(t, h.PrimeWorktree(), "anchor", "nobody", "--set", "sub")
		if code == 0 {
			t.Fatalf("Execute(anchor nobody) = 0; want a refusal\noutput: %s", output)
		}
		envelope.RequireErr(t, output, "lym fabric pairs")
	})

	// Each refusal's cause is undone before the next, and the moves at the end show none of them lingers.
	t.Run("A move is refused while its cause stands and writes the landings a standing queue mark owes", func(t *testing.T) {
		t.Parallel()
		const slug = hubforge.TemplatePairSlug
		h := newAnchorPairHub(t)
		pair, records := h.PairCodeWorktree(slug), h.PairRecordsSibling(slug)
		location, err := lymcwd.NamedWorktree(h.Path, slug)
		if err != nil {
			t.Fatalf("NamedWorktree(%s): %v", slug, err)
		}
		requireRefused := func(cause string) {
			t.Helper()
			if code, output := runFabric(t, h.PrimeWorktree(), "anchor", slug, "--set", "sub"); code == 0 {
				t.Fatalf("anchor --set sub with %s = 0; want a refusal\noutput: %s", cause, output)
			}
			if at, err := lymcwd.NamedWorktree(h.Path, slug); err != nil || at.AnchorRel != "." {
				t.Fatalf("anchor after the refusal for %s = (%v, %v); want . kept", cause, at, err)
			}
		}
		writeFile := func(path, content string) {
			t.Helper()
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatalf("mkdir for %s: %v", path, err)
			}
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatalf("write %s: %v", path, err)
			}
		}
		remove := func(path string) {
			t.Helper()
			if err := os.Remove(path); err != nil {
				t.Fatalf("remove %s: %v", path, err)
			}
		}

		boardFile := filepath.Join(h.BoardDir(), boardengine.BoardFileRel())
		boardkit.WriteBoard(t, h.BoardDir(), `{"slug":"`+slug+`","title":"Owned","kind":"project","beam":true,"owner_machine":"another-machine"}`)
		requireRefused("a foreign owner")
		remove(boardFile)

		lockPath := shedrun.DriverLock(location, shedrun.SelfRunID)
		if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
			t.Fatalf("mkdir the driver lock's directory: %v", err)
		}
		held, err := lock.AcquireWriteLock(lockPath)
		if err != nil {
			t.Fatalf("hold the driver lock: %v", err)
		}
		requireRefused("a held driver lock")
		if err := held.Release(); err != nil {
			t.Fatalf("release the driver lock: %v", err)
		}

		for cause, status := range map[string]string{
			"an unfinished run of its own":     shedrun.StatusFile(location, shedrun.SelfRunID),
			"an unfinished run from the prime": shedrun.StatusFile(h.Location, slug),
		} {
			writeFile(status, `{"state":"running"}`)
			requireRefused(cause)
			remove(status)
		}

		boltDir := fabriclayout.BoltDir(h.Path)
		branch := gitkit.CurrentBranch(t, pair)
		queue := &landingqueue.Store{Dir: landingqueue.Dir(boltDir), Branch: branch}
		ledger := filepath.Dir(pushledger.EntryPath(h.Path, pushledger.LandingKey))
		mark := landingqueue.MoveMark{Base: gitkit.RevParse(t, pair, "HEAD")}
		for _, member := range []string{"one", "two"} {
			commit := gitkit.CommitFile(t, pair, member+".txt", member, "land "+member)
			mark.Members = append(mark.Members, landingqueue.MarkMember{Slug: member, Commit: commit, Records: gitkit.RevParse(t, records, "HEAD")})
		}
		requireLandings := func(shape string) {
			t.Helper()
			if _, marked, err := queue.ReadMark(); err != nil || marked {
				t.Errorf("%s: the move mark = %v, %v; want it removed", shape, marked, err)
			}
			// The pair is the parent of these landings, so its own ledger entry holds them.
			entry, _, err := pushledger.Read(h.Path, pushledger.RecordsKey(records))
			if err != nil {
				t.Fatalf("%s: read the push ledger: %v", shape, err)
			}
			var runs []string
			for _, landing := range entry.Landings {
				runs = append(runs, landing.Run)
			}
			if !slices.Equal(runs, []string{"one", "two"}) {
				t.Errorf("%s: landed runs = %v; want one and two", shape, runs)
			}
		}

		if err := queue.WriteMark(mark); err != nil {
			t.Fatalf("WriteMark: %v", err)
		}
		if err := os.MkdirAll(ledger, 0o755); err != nil {
			t.Fatalf("create the push ledger: %v", err)
		}
		permkit.Chmod(t, ledger, 0o500)
		requireRefused("an unwritable ledger")
		if _, marked, err := queue.ReadMark(); err != nil || !marked {
			t.Fatalf("UnwritableLedgerKeepsTheMark: the move mark = %v, %v; want it kept", marked, err)
		}
		permkit.Chmod(t, ledger, 0o755)

		requireAnchorOK(t, h.PrimeWorktree(), slug, "--set", "sub")
		requireLandings("OneLandingPerOwedCommit")

		for member := range mark.Members {
			mark.Members[member].Commit = strings.Repeat("1", 40)
		}
		if err := queue.WriteMark(mark); err != nil {
			t.Fatalf("WriteMark: %v", err)
		}
		requireAnchorOK(t, h.PrimeWorktree(), slug, "--set", ".")
		requireLandings("CommitsTheRepositoryLacks")
	})

	t.Run("A child forked before its parent's move keeps its anchor, and merging it into the parent leaves the parent's", func(t *testing.T) {
		t.Parallel()
		const slug = hubforge.TemplatePairSlug
		h := newAnchorPairHub(t)
		hubforge.AddPairWith(t, h, "child", fabricengine.AddOptions{Parent: slug})
		requireAnchorOK(t, h.PrimeWorktree(), slug, "--set", "sub")

		child, err := lymcwd.NamedWorktree(h.Path, "child")
		if err != nil || child.AnchorRel != "." {
			t.Fatalf("anchor of the child = (%v, %v); want . kept", child, err)
		}
		if marker := gitkit.Git(t, h.PairRecordsSibling("child"), "show", "HEAD:"+lymcwd.AnchorFileName); marker != "." {
			t.Errorf("committed marker of the child = %q; want .", marker)
		}
		noteDir := filepath.Join(h.PairCodeWorktree("child"), lymdirs.LymDirName)
		if err := os.WriteFile(filepath.Join(noteDir, "child-note.txt"), []byte("note\n"), 0o644); err != nil {
			t.Fatalf("write the child's record: %v", err)
		}
		if code, output := runFabric(t, h.PairCodeWorktree("child"), "commit"); code != 0 {
			t.Fatalf("Execute(commit) in the child = %d; want 0\noutput: %s", code, output)
		}
		if got := gitkit.Git(t, h.PairRecordsSibling("child"), "show", "HEAD:"+lymdirs.LymDirName+"/child-note.txt"); got != "note" {
			t.Errorf("child-note.txt in the child's weft at its anchor = %q; want the record committed there", got)
		}

		gitkit.CommitFile(t, h.PairCodeWorktree("child"), "child-only.txt", "child\n", "child work")
		childBranch := gitkit.CurrentBranch(t, h.PairCodeWorktree("child"))
		parentAnchor := filepath.Join(h.PairCodeWorktree(slug), "sub")
		if code, output := runFabric(t, parentAnchor, "merge", childBranch); code != 0 {
			t.Fatalf("Execute(merge %s) in the parent = %d; want 0\noutput: %s", childBranch, code, output)
		}

		if marker := gitkit.Git(t, h.PairRecordsSibling(slug), "show", "HEAD:"+lymcwd.AnchorFileName); marker != "sub" {
			t.Errorf("committed marker of the parent after the merge = %q; want sub, the weft being no merge participant", marker)
		}
		if parent, err := lymcwd.NamedWorktree(h.Path, slug); err != nil || parent.AnchorRel != "sub" {
			t.Errorf("anchor of the parent after the merge = (%v, %v); want sub", parent, err)
		}
		if _, err := os.Stat(filepath.Join(h.PairCodeWorktree(slug), "child-only.txt")); err != nil {
			t.Errorf("the child's warp commit is not in the parent: %v", err)
		}
	})

	t.Run("The prime's move waits for a hub view action of the hub and of a local beam", func(t *testing.T) {
		t.Parallel()
		h := newAnchorCLIBeamHub(t)

		requireAnchorWaitsForViewAction(t, h, runproc.HubOwner, h.PrimeWorktree(), "sub")
		requireAnchorWaitsForViewAction(t, h, beamPairSlug, filepath.Join(h.PrimeWorktree(), "sub"), ".")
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
		if _, err := fabricengine.CoalescePushBothAt(h.PrimeWorktree(), h.PrimeRecords(), fabricengine.SyncOptions{}); err != nil {
			t.Fatalf("push the moved prime: %v", err)
		}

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

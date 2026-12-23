// cleanupremove_integration_test.go drives the branch sweeps of `lym fabric cleanup --remote` through the CLI.
// SetOpenPRHeadsForTest and SetMergedPRForTest substitute the pull request lookups, so no network is involved.
// An archive/<slug>/* tag on the weft origin makes a task branch fabric-managed, and the weft orphan sweep keeps it.
// Package fabriccli_test, sharing the single TestMain in testmain_test.go.

package fabriccli_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriccli"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// landedManagedBranch pushes the prime's HEAD to the warp origin as branch, so all its work is on the default branch.
// It also gives branch an archive tag on the weft origin, which makes it fabric-managed.
func landedManagedBranch(t *testing.T, h *hubforge.Hub, branch string) {
	t.Helper()

	gitkit.MustRun(t, h.Location.WorktreePath(), "git", "push", "origin", "HEAD:refs/heads/"+branch)

	weftRoot, err := fabricengine.RecordsRepoRoot(h.Location)
	if err != nil {
		t.Fatalf("RecordsRepoRoot: %v", err)
	}
	tag := "archive/" + branch + "/tip"
	gitkit.MustRun(t, weftRoot, "git", "tag", tag, "HEAD")
	gitkit.MustRun(t, weftRoot, "git", "push", "origin", "refs/tags/"+tag)
}

// branchEntry returns the element of env's array key that names branch, nil when none does.
func branchEntry(t *testing.T, env envelope.Envelope, raw, key, branch string) map[string]any {
	t.Helper()

	entries, ok := env.Raw[key].([]any)
	if !ok {
		t.Fatalf("envelope has no %q array\noutput: %s", key, raw)
	}
	for _, e := range entries {
		if entry, isMap := e.(map[string]any); isMap && entry["branch"] == branch {
			return entry
		}
	}
	return nil
}

// warpEntryOf returns the warp_entries element of env naming branch.
func warpEntryOf(t *testing.T, env envelope.Envelope, raw, branch string) map[string]any {
	t.Helper()

	entry := branchEntry(t, env, raw, "warp_entries", branch)
	if entry == nil {
		t.Fatalf("no warp_entries element for %q\noutput: %s", branch, raw)
	}
	return entry
}

// TestCommand_CleanupRemoveScenario runs the cleanup checks over one hub.
// It stays serial (no t.Parallel) because the steps that stub a pull request lookup swap a package-level variable.
// Steps run in this order, each tolerating the branches earlier steps leave behind.
func TestCommand_CleanupRemoveScenario(t *testing.T) {
	tiergate.Require(t, 1)
	boardkit.InstallReplay(t)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	weftRoot, err := fabricengine.RecordsRepoRoot(h.Location)
	if err != nil {
		t.Fatalf("RecordsRepoRoot: %v", err)
	}

	steps := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"CleanupRemoteSkipsTaskBranchesWhenGitHubUnreachable", func(t *testing.T) {
			// An unreachable GitHub skips every task-branch deletion while the weft sweep still runs.
			landedManagedBranch(t, h, "gone-landed-unreachable")

			// A records branch with no worktree checkout is an orphan.
			orphan := fabriclayout.RecordsBranchName("weft-orphan")
			gitkit.MustRun(t, weftRoot, "git", "branch", orphan, "HEAD")
			gitkit.MustRun(t, weftRoot, "git", "push", "origin", orphan)

			fabriccli.SetOpenPRHeadsForTest(t, func(context.Context, string) (map[string]bool, error) {
				return nil, errors.New("no GitHub token")
			})

			code, output := runFabric(t, h.PrimeWorktree(), "cleanup", "--apply", "--remote")
			if code != 0 {
				t.Fatalf("Execute(cleanup --apply --remote) = %d; want 0\noutput: %s", code, output)
			}

			env := envelope.Decode(t, output)
			reason, _ := env.Raw["warp_skipped_reason"].(string)
			if !strings.Contains(reason, "no GitHub token") {
				t.Errorf("warp_skipped_reason = %q; want it to name the cause", reason)
			}
			if entries, ok := env.Raw["warp_entries"].([]any); !ok || len(entries) != 0 {
				t.Errorf("warp_entries = %v; want an empty array\noutput: %s", env.Raw["warp_entries"], output)
			}
			if !gitkit.BranchExists(t, h.CodeBare, "gone-landed-unreachable") {
				t.Errorf("task branch gone-landed-unreachable was deleted from origin although GitHub was unreachable")
			}
			if gitkit.BranchExists(t, h.RecordsBare, orphan) {
				t.Errorf("weft orphan %q survives on the weft origin; the weft sweep must still run", orphan)
			}
		}},
		{"CleanupRemoteKeepsAnOpenPRBranchAndApplyDeletesTheLandedCandidate", func(t *testing.T) {
			// A reachable GitHub reports an open-PR branch as kept, and --apply deletes only the landed candidates.
			// Both squash-merged and never-merged hold a commit the default branch lacks;
			// only the first is the head of a merged pull request.
			landedManagedBranch(t, h, "gone-landed")
			landedManagedBranch(t, h, "has-pr")
			landedManagedBranch(t, h, "squash-merged")
			landedManagedBranch(t, h, "never-merged")
			squashTip := gitkit.CommitOnBare(t, h.CodeBare, "squash-merged", "squash.txt", "squashed\n", "work a squash merge took")
			gitkit.CommitOnBare(t, h.CodeBare, "never-merged", "never.txt", "never merged\n", "work no merge took")

			fabriccli.SetOpenPRHeadsForTest(t, func(context.Context, string) (map[string]bool, error) {
				return map[string]bool{"has-pr": true}, nil
			})
			fabriccli.SetMergedPRForTest(t, func(_ context.Context, _, branch, tip string) (int, error) {
				if branch == "squash-merged" && tip == squashTip {
					return 7, nil
				}
				return 0, nil
			})

			// --remote without --apply offers the landed branches and deletes neither.
			dryCode, dry := runFabric(t, h.PrimeWorktree(), "cleanup", "--remote")
			if dryCode != 0 {
				t.Fatalf("Execute(cleanup --remote) = %d; want 0\noutput: %s", dryCode, dry)
			}
			dryEnv := envelope.Decode(t, dry)
			for _, branch := range []string{"gone-landed", "squash-merged"} {
				if e := warpEntryOf(t, dryEnv, dry, branch); e["candidate"] != true || e["deleted"] != false {
					t.Errorf("%s dry-run entry = %v; want a candidate, not deleted", branch, e)
				}
				if !gitkit.BranchExists(t, h.CodeBare, branch) {
					t.Fatalf("dry run deleted %s from origin", branch)
				}
			}

			code, output := runFabric(t, h.PrimeWorktree(), "cleanup", "--apply", "--remote")
			if code != 0 {
				t.Fatalf("Execute(cleanup --apply --remote) = %d; want 0\noutput: %s", code, output)
			}
			env := envelope.Decode(t, output)
			if e := warpEntryOf(t, env, output, "has-pr"); e["candidate"] != false || !strings.Contains(e["reason"].(string), "open pull request") {
				t.Errorf("has-pr entry = %v; want a non-candidate with the open-PR reason", e)
			}
			if !gitkit.BranchExists(t, h.CodeBare, "has-pr") {
				t.Errorf("has-pr was deleted from origin although a pull request is open")
			}
			if e := warpEntryOf(t, env, output, "gone-landed"); e["candidate"] != true || e["deleted"] != true {
				t.Errorf("gone-landed apply entry = %v; want a deleted candidate", e)
			}
			if gitkit.BranchExists(t, h.CodeBare, "gone-landed") {
				t.Errorf("gone-landed still on origin after --apply")
			}
			if e := warpEntryOf(t, env, output, "squash-merged"); e["candidate"] != true || e["deleted"] != true {
				t.Errorf("squash-merged apply entry = %v; want a deleted candidate", e)
			}
			if gitkit.BranchExists(t, h.CodeBare, "squash-merged") {
				t.Errorf("squash-merged still on origin after --apply")
			}
			if e := warpEntryOf(t, env, output, "never-merged"); e["candidate"] != false || !strings.Contains(e["reason"].(string), "not landed") {
				t.Errorf("never-merged entry = %v; want a non-candidate whose work is not landed", e)
			}
			if !gitkit.BranchExists(t, h.CodeBare, "never-merged") {
				t.Errorf("never-merged was deleted from origin although its work is landed nowhere")
			}
		}},
		{"CleanupRemoteSweepsAWeftBranchOnlyOriginHolds", func(t *testing.T) {
			// A weft branch only origin holds is swept and archived unless a run or a review author needs it.
			left := fabriclayout.RecordsBranchName("left-on-origin")
			// unmarked-tag has a set-aside tag on a commit whose origin record lacks the review mark, which keeps nothing.
			unmarked := fabriclayout.RecordsBranchName("unmarked-tag")
			swept := []string{left, unmarked}
			// review-kept has a set-aside tag on a commit whose origin record carries the review mark: its author owns it.
			reviewKept := fabriclayout.RecordsBranchName("review-kept")
			adopted := fabriclayout.RecordsBranchName("adopted")
			// Another machine's run, an entry the local board lacks,
			// and a name that ends in the slug of a run that stands or another machine owns.
			// Such a name stays unlisted even when it is an entry of its own.
			// The names meet that rule under a prefix this machine does not strip.
			unlisted := []string{
				fabriclayout.RecordsBranchName("elsewhere"),
				fabriclayout.RecordsBranchName("unseen"),
				fabriclayout.RecordsBranchName("bob-adopted"),
				fabriclayout.RecordsBranchName("bob-elsewhere"),
				fabriclayout.RecordsBranchName("done-adopted"),
			}
			branches := append(append([]string{adopted, reviewKept}, swept...), unlisted...)
			for _, branch := range branches {
				gitkit.MustRun(t, weftRoot, "git", "push", "origin", "HEAD:refs/heads/"+branch)
			}
			// The set-aside tags sit on local copies of commits that carry an origin record.
			setAside := func(branch, slug, record string) {
				sha := gitkit.CommitOnBare(t, h.RecordsBare, branch, fabriclayout.OriginRecordRel(), record, "seed an origin record")
				gitkit.MustRun(t, weftRoot, "git", "fetch", "origin", "refs/heads/"+branch)
				gitkit.MustRun(t, weftRoot, "git", "tag", "set-aside/"+slug+"/"+sha[:7], sha)
			}
			setAside(reviewKept, "review-kept", `{"parent_branch":"main","review":true}`)
			setAside(unmarked, "unmarked-tag", `{"parent_branch":"main"}`)
			tip := gitkit.Git(t, h.RecordsBare, "rev-parse", "refs/heads/"+left)

			// Origin's board holds no board file yet, so the runs cannot be read and every branch is kept.
			code, output := runFabric(t, h.PrimeWorktree(), "cleanup", "--apply", "--remote")
			if code != 0 {
				t.Fatalf("Execute(cleanup --apply --remote) with no board file = %d; want 0\noutput: %s", code, output)
			}
			env := envelope.Decode(t, output)
			if reason, _ := env.Raw["origin_only_skipped_reason"].(string); reason == "" {
				t.Errorf("origin_only_skipped_reason with no board file is empty; want the cause\noutput: %s", output)
			}
			for _, branch := range branches {
				if entry := branchEntry(t, env, output, "entries", branch); entry != nil || !gitkit.BranchExists(t, h.RecordsBare, branch) {
					t.Errorf("entry of %s with no board file = %v; want none and the branch kept", branch, entry)
				}
			}

			// The local board lags origin's, so the skipped branch proves that origin's run statuses are read.
			boardkit.WriteBoard(t, fabriclayout.BoltDir(h.Location.HubPath),
				`{"slug":"elsewhere","title":"Elsewhere","kind":"project","beam":true}`,
				`{"slug":"adopted","title":"Adopted","kind":"task"}`,
				`{"slug":"done-adopted","title":"Done adopted","kind":"task"}`,
			)
			gitkit.CommitOnBare(t, h.RecordsBare, "main", boardengine.BoardFileRel(), boardkit.BoardFile(
				`{"slug":"elsewhere","title":"Elsewhere","kind":"project","beam":true,"owner_machine":"another-machine"}`,
				`{"slug":"adopted","title":"Adopted","kind":"task","status":"running · Webster"}`,
				`{"slug":"unseen","title":"Unseen","kind":"task"}`,
				`{"slug":"done-adopted","title":"Done adopted","kind":"task"}`,
			), "seed the board")

			code, output = runFabric(t, h.PrimeWorktree(), "cleanup", "--apply", "--remote")
			if code != 0 {
				t.Fatalf("Execute(cleanup --apply --remote) = %d; want 0\noutput: %s", code, output)
			}
			env = envelope.Decode(t, output)
			if reason := env.Raw["origin_only_skipped_reason"]; reason != "" {
				t.Errorf("origin_only_skipped_reason = %v; want it empty", reason)
			}
			for _, branch := range swept {
				entry := branchEntry(t, env, output, "entries", branch)
				if remoteDeleted, _ := entry["remote_deleted"].(bool); entry["origin_only"] != true || entry["deleted"] != false || !remoteDeleted {
					t.Errorf("entry of %s = %v; want it origin_only and remote_deleted", branch, entry)
				}
				if gitkit.BranchExists(t, h.RecordsBare, branch) {
					t.Errorf("origin still holds %s after the sweep", branch)
				}
			}
			for _, branch := range []string{adopted, reviewKept} {
				entry := branchEntry(t, env, output, "entries", branch)
				if entry["origin_only"] != true || entry["skipped"] != true || entry["skipped_reason"] == nil || !gitkit.BranchExists(t, h.RecordsBare, branch) {
					t.Errorf("entry of %s = %v; want it skipped with a reason and the branch kept", branch, entry)
				}
			}
			for _, branch := range unlisted {
				if entry := branchEntry(t, env, output, "entries", branch); entry != nil || !gitkit.BranchExists(t, h.RecordsBare, branch) {
					t.Errorf("entry of %s = %v; want none and the branch kept", branch, entry)
				}
			}
			tag := "refs/tags/" + fabriclayout.ArchiveTagName("left-on-origin", tip)
			if got := gitkit.Git(t, h.RecordsBare, "rev-parse", tag); got != tip {
				t.Errorf("origin's %s = %s; want the deleted branch's tip %s", tag, got, tip)
			}
		}},
	}
	for _, step := range steps {
		if !t.Run(step.name, step.run) {
			return
		}
	}
}

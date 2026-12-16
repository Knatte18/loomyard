// cleanupremove_integration_test.go drives `lym fabric cleanup`, `prune` and `remove` through the CLI.
// It covers the envelope and exit-code contract of `--remote`.
// It also covers the origin task-branch sweep, and `remove` through the pairteardown composite.
// Exit codes are observable only through the CLI seam, so these checks cannot live in fabricengine-level tests.
// SetOpenPRHeadsForTest and SetMergedPRForTest substitute the pull request lookups, so no network is involved.
// An archive/<slug>/* tag on the weft origin makes a task branch fabric-managed, and the weft orphan sweep keeps it.
// Package fabriccli_test, sharing the single TestMain in testmain_test.go.

package fabriccli_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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

// remoteEnvelopeCreateOrphanBranch creates branch in the weft repo at weftRoot, pointed at HEAD.
// It makes no worktree checkout, the shape Cleanup treats as an orphan candidate.
// The branch name also needs the "-weft" suffix WeftWarpSlug requires.
func remoteEnvelopeCreateOrphanBranch(t *testing.T, weftRoot, branch string) {
	t.Helper()
	gitkit.MustRun(t, weftRoot, "git", "branch", branch, "HEAD")
}

// remoteEnvelopePushBranch pushes branch from repoRoot to its configured origin remote.
func remoteEnvelopePushBranch(t *testing.T, repoRoot, branch string) {
	t.Helper()
	gitkit.MustRun(t, repoRoot, "git", "push", "origin", branch)
}

// remoteEnvelopeBreakOrigin points repoRoot's origin remote at a filesystem path that does not exist,
// so a push against it fails locally with no network involved.
func remoteEnvelopeBreakOrigin(t *testing.T, repoRoot string) {
	t.Helper()
	gitkit.MustRun(t, repoRoot, "git", "remote", "set-url", "origin", filepath.Join(t.TempDir(), "no-such-remote.git"))
}

// remoteEnvelopeRemoveOrigin removes repoRoot's origin remote entirely.
func remoteEnvelopeRemoveOrigin(t *testing.T, repoRoot string) {
	t.Helper()
	gitkit.MustRun(t, repoRoot, "git", "remote", "remove", "origin")
}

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

// TestCommand_CleanupRemoveScenario runs the cleanup and prune checks over one hub.
// It stays serial (no t.Parallel) because the steps that stub a pull request lookup swap a package-level variable.
// Such a variable is process-global state.
// Steps run serially in this order, each tolerating the branches earlier steps leave behind.
// The all-protected step runs first, because it needs a hub with no deletable branch.
// The steps that break or remove the weft origin run last, because every later push would fail.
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
		{"CleanupAllProtectedEntriesExitZero", func(t *testing.T) {
			// A cleanup run whose entries are all Protected still exits 0.
			// Here they are the primary weft branch, always present, and an unmanaged legacy branch.
			// The test asserts Protected with an empty Error: Cleanup never sets Error on a protected or unmanaged entry.
			// The branch has no "-weft" suffix, so it is unmanaged, reported but never deletable: WeftWarpSlug rejects it.
			const unmanagedBranch = "cli-cleanup-unmanaged-legacy"
			remoteEnvelopeCreateOrphanBranch(t, weftRoot, unmanagedBranch)

			code, output := runFabric(t, h.PrimeWorktree(), "cleanup", "--apply")
			if code != 0 {
				t.Fatalf("Execute(cleanup --apply) with only protected/unmanaged entries = %d; want 0\noutput: %s", code, output)
			}

			env := envelope.Decode(t, output)
			entries, ok := env.Raw["entries"].([]any)
			if !ok || len(entries) == 0 {
				t.Fatalf("envelope has no non-empty \"entries\" array\noutput: %s", output)
			}
			var sawProtected bool
			for _, raw := range entries {
				entry, isMap := raw.(map[string]any)
				if !isMap {
					continue
				}
				protected, _ := entry["protected"].(bool)
				if !protected {
					t.Fatalf("entry %v is not protected; want every entry protected in this fixture\noutput: %s", entry, output)
				}
				sawProtected = true
				if errStr, _ := entry["error"].(string); errStr != "" {
					t.Errorf("protected entry %v carries a non-empty \"error\"; want empty — Cleanup never sets Error on a protected entry", entry)
				}
			}
			if !sawProtected {
				t.Errorf("no entry reported at all\noutput: %s", output)
			}
		}},
		{"PruneProtectedOrUnownedEntryStillExitsZero", func(t *testing.T) {
			// A prune run with a Protected or Unowned entry still exits 0.
			// It is a regression guard: prune's carve-out for these entries must not change.
			// An ordinary operator directory, not a git checkout and never fabric's, with a name WeftWarpSlug accepts.
			// Prune's orphan pass enumerates it as Unowned.
			unowned := filepath.Join(h.Path, "cli-prune-unowned-weft")
			if err := os.MkdirAll(unowned, 0o755); err != nil {
				t.Fatalf("create unowned hub directory: %v", err)
			}

			code, output := runFabric(t, h.PrimeWorktree(), "prune")
			if code != 0 {
				t.Fatalf("Execute(prune) with an unowned entry = %d; want 0\noutput: %s", code, output)
			}

			env := envelope.RequireOK(t, output)
			entries, ok := env.Raw["entries"].([]any)
			if !ok {
				t.Fatalf("envelope has no \"entries\" array\noutput: %s", output)
			}
			var sawUnowned bool
			for _, raw := range entries {
				entry, isMap := raw.(map[string]any)
				if !isMap {
					continue
				}
				if unownedFlag, _ := entry["unowned"].(bool); unownedFlag {
					sawUnowned = true
				}
			}
			if !sawUnowned {
				t.Errorf("no entry reported \"unowned\":true\noutput: %s", output)
			}
		}},
		{"CleanupRemoteAloneWithoutApplyDeletesNothing", func(t *testing.T) {
			// --remote alone on cleanup, without --apply, deletes nothing on either side and exits 0.
			// It is the flag combination an operator most likely gets wrong, and the help text states it explicitly.
			branch := fabriclayout.RecordsBranchName("cli-remote-no-apply")
			remoteEnvelopeCreateOrphanBranch(t, weftRoot, branch)
			remoteEnvelopePushBranch(t, weftRoot, branch)

			code, output := runFabric(t, h.PrimeWorktree(), "cleanup", "--remote")
			if code != 0 {
				t.Fatalf("Execute(cleanup --remote) = %d; want 0\noutput: %s", code, output)
			}

			if !gitkit.BranchExists(t, weftRoot, branch) {
				t.Errorf("branch %q was removed locally by cleanup --remote with no --apply", branch)
			}
			if !gitkit.BranchExists(t, h.RecordsBare, branch) {
				t.Errorf("branch %q was removed on the remote by cleanup --remote with no --apply", branch)
			}
		}},
		{"CleanupRemoteSkipsTaskBranchesWhenGitHubUnreachable", func(t *testing.T) {
			// An unreachable GitHub skips every task-branch deletion while the weft sweep still runs.
			landedManagedBranch(t, h, "gone-landed-unreachable")

			orphan := fabriclayout.RecordsBranchName("weft-orphan")
			remoteEnvelopeCreateOrphanBranch(t, weftRoot, orphan)
			remoteEnvelopePushBranch(t, weftRoot, orphan)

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
		{"CleanupRemoteReportsOpenPRBranchAndApplyDeletesOnlyTheCandidate", func(t *testing.T) {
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

			dryCode, dry := runFabric(t, h.PrimeWorktree(), "cleanup", "--remote")
			if dryCode != 0 {
				t.Fatalf("Execute(cleanup --remote) = %d; want 0\noutput: %s", dryCode, dry)
			}
			dryEnv := envelope.Decode(t, dry)
			if e := warpEntryOf(t, dryEnv, dry, "has-pr"); e["candidate"] != false || !strings.Contains(e["reason"].(string), "open pull request") {
				t.Errorf("has-pr entry = %v; want a non-candidate with the open-PR reason", e)
			}
			if e := warpEntryOf(t, dryEnv, dry, "never-merged"); e["candidate"] != false || !strings.Contains(e["reason"].(string), "not landed") {
				t.Errorf("never-merged entry = %v; want a non-candidate whose work is not landed", e)
			}
			landed := []string{"gone-landed", "squash-merged"}
			for _, branch := range landed {
				if e := warpEntryOf(t, dryEnv, dry, branch); e["candidate"] != true || e["deleted"] != false {
					t.Errorf("%s dry-run entry = %v; want a candidate, not deleted", branch, e)
				}
				if !gitkit.BranchExists(t, h.CodeBare, branch) {
					t.Fatalf("dry run deleted %s from origin", branch)
				}
			}

			appliedCode, applied := runFabric(t, h.PrimeWorktree(), "cleanup", "--apply", "--remote")
			if appliedCode != 0 {
				t.Fatalf("Execute(cleanup --apply --remote) = %d; want 0\noutput: %s", appliedCode, applied)
			}
			appliedEnv := envelope.Decode(t, applied)
			for _, branch := range landed {
				if e := warpEntryOf(t, appliedEnv, applied, branch); e["deleted"] != true {
					t.Errorf("%s apply entry = %v; want deleted", branch, e)
				}
				if gitkit.BranchExists(t, h.CodeBare, branch) {
					t.Errorf("%s still on origin after --apply", branch)
				}
			}
			if !gitkit.BranchExists(t, h.CodeBare, "has-pr") {
				t.Errorf("has-pr was deleted from origin although a pull request is open")
			}
			if !gitkit.BranchExists(t, h.CodeBare, "never-merged") {
				t.Errorf("never-merged was deleted from origin although its work is landed nowhere")
			}
		}},
		{"CleanupRemoteSweepsAWeftBranchOnlyOriginHolds", func(t *testing.T) {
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

			for _, apply := range []bool{false, true} {
				args := []string{"cleanup", "--remote"}
				if apply {
					args = append(args, "--apply")
				}
				code, output := runFabric(t, h.PrimeWorktree(), args...)
				if code != 0 {
					t.Fatalf("Execute(%v) = %d; want 0\noutput: %s", args, code, output)
				}
				env := envelope.Decode(t, output)
				if reason := env.Raw["origin_only_skipped_reason"]; reason != "" {
					t.Errorf("origin_only_skipped_reason of %v = %v; want it empty", args, reason)
				}
				for _, branch := range swept {
					entry := branchEntry(t, env, output, "entries", branch)
					remoteDeleted, _ := entry["remote_deleted"].(bool)
					if entry["origin_only"] != true || entry["deleted"] != false || remoteDeleted != apply {
						t.Errorf("entry of %s under %v = %v; want it origin_only, remote_deleted %t", branch, args, entry, apply)
					}
					if held := gitkit.BranchExists(t, h.RecordsBare, branch); held == apply {
						t.Errorf("origin holds %s after %v = %t; want %t", branch, args, held, !apply)
					}
				}
				standing := branchEntry(t, env, output, "entries", adopted)
				if standing["origin_only"] != true || standing["skipped"] != true || standing["skipped_reason"] == nil || !gitkit.BranchExists(t, h.RecordsBare, adopted) {
					t.Errorf("entry of %s under %v = %v; want it skipped with a reason and the branch kept", adopted, args, standing)
				}
				authored := branchEntry(t, env, output, "entries", reviewKept)
				if authored["origin_only"] != true || authored["skipped"] != true || authored["skipped_reason"] == nil || !gitkit.BranchExists(t, h.RecordsBare, reviewKept) {
					t.Errorf("entry of %s under %v = %v; want it skipped with a reason and the branch kept", reviewKept, args, authored)
				}
				for _, branch := range unlisted {
					if entry := branchEntry(t, env, output, "entries", branch); entry != nil || !gitkit.BranchExists(t, h.RecordsBare, branch) {
						t.Errorf("entry of %s under %v = %v; want none and the branch kept", branch, args, entry)
					}
				}
			}
			tag := "refs/tags/" + fabriclayout.ArchiveTagName("left-on-origin", tip)
			if got := gitkit.Git(t, h.RecordsBare, "rev-parse", tag); got != tip {
				t.Errorf("origin's %s = %s; want the deleted branch's tip %s", tag, got, tip)
			}
		}},
		{"CleanupLocalFailureExitsNonZero", func(t *testing.T) {
			// A cleanup run where one entry carries a local Error — the git branch -D itself failed — exits non-zero.
			// It pins the verdict for a local failure, which nothing else in the suite would notice flipping back.
			// Induced by pre-creating the branch's own ref lock file, so `git branch -D` cannot acquire the lock it needs.
			branch := fabriclayout.RecordsBranchName("cli-cleanup-local-fail")
			remoteEnvelopeCreateOrphanBranch(t, weftRoot, branch)

			lockPath := filepath.Join(weftRoot, ".git", "refs", "heads", branch+".lock")
			if err := os.WriteFile(lockPath, nil, 0o644); err != nil {
				t.Fatalf("write ref lock %s: %v", lockPath, err)
			}
			t.Cleanup(func() { os.Remove(lockPath) })

			code, output := runFabric(t, h.PrimeWorktree(), "cleanup", "--apply")
			if code != 1 {
				t.Fatalf("Execute(cleanup --apply) with a locked ref = %d; want 1\noutput: %s", code, output)
			}

			env := envelope.Decode(t, output)
			if env.OK {
				t.Errorf("envelope ok = true; want false\noutput: %s", output)
			}

			entries, ok := env.Raw["entries"].([]any)
			if !ok {
				t.Fatalf("envelope has no \"entries\" array\noutput: %s", output)
			}
			var sawLocalError bool
			for _, raw := range entries {
				entry, isMap := raw.(map[string]any)
				if !isMap {
					continue
				}
				if b, _ := entry["branch"].(string); b == branch {
					if reason, _ := entry["error"].(string); reason != "" {
						sawLocalError = true
					}
				}
			}
			if !sawLocalError {
				t.Errorf("no entry for %q carries an \"error\"; want the local git branch -D failure reason\noutput: %s", branch, output)
			}
		}},
		{"CleanupRemoteFailureExitsNonZero", func(t *testing.T) {
			// A cleanup run whose weft origin is unreachable exits non-zero and emits "ok":false.
			// The envelope still carries the full entries array, with the failing branch's own reason.
			// The weft origin is pointed at a filesystem path that does not exist.
			// The remote steps run after the local delete, so the archive tag push fails.
			// The branch is already deleted locally under its local tag,
			// and the envelope reports "partial":true with the reason in the entry's error.
			// The envelope carries no "refusal" key, since a synthesised fmt.Errorf never matches `RefusalOf`.
			branch := fabriclayout.RecordsBranchName("cli-cleanup-remote-fail")
			remoteEnvelopeCreateOrphanBranch(t, weftRoot, branch)
			remoteEnvelopeBreakOrigin(t, weftRoot)

			code, output := runFabric(t, h.PrimeWorktree(), "cleanup", "--apply", "--remote")
			if code != 1 {
				t.Fatalf("Execute(cleanup --apply --remote) = %d; want 1\noutput: %s", code, output)
			}

			env := envelope.Decode(t, output)
			if env.OK {
				t.Errorf("envelope ok = true; want false\noutput: %s", output)
			}
			if env.Partial == nil || !*env.Partial {
				t.Errorf("envelope partial = %v; want true — the local delete precedes the failed remote archive\noutput: %s", env.Partial, output)
			}
			if _, present := env.Raw["refusal"]; present {
				t.Errorf("envelope carries a \"refusal\" key; want none — a synthesised error is never a gate refusal\noutput: %s", output)
			}

			entries, ok := env.Raw["entries"].([]any)
			if !ok || len(entries) == 0 {
				t.Fatalf("envelope has no non-empty \"entries\" array\noutput: %s", output)
			}
			var sawRemoteError bool
			for _, raw := range entries {
				entry, isMap := raw.(map[string]any)
				if !isMap {
					continue
				}
				if entryBranch, _ := entry["branch"].(string); entryBranch == branch {
					if reason, _ := entry["error"].(string); strings.Contains(reason, "archive") {
						sawRemoteError = true
					}
				}
			}
			if !sawRemoteError {
				t.Errorf("no entry carries an archive \"error\"; want the failing branch's own reason\noutput: %s", output)
			}
		}},
		{"CleanupNoOriginUnderApplyAndRemoteExitsZero", func(t *testing.T) {
			// The no-origin path from the CLI: cleanup over a weft repo with its remote removed exits 0.
			// The reason is in remote_skipped_reason, and there is no entries[].remote_error.
			// Only a CLI-level test can observe an exit code at all.
			branch := fabriclayout.RecordsBranchName("cli-cleanup-no-origin")
			remoteEnvelopeCreateOrphanBranch(t, weftRoot, branch)
			remoteEnvelopeRemoveOrigin(t, weftRoot)

			code, output := runFabric(t, h.PrimeWorktree(), "cleanup", "--apply", "--remote")
			if code != 0 {
				t.Fatalf("Execute(cleanup --apply --remote) with no origin = %d; want 0\noutput: %s", code, output)
			}

			env := envelope.Decode(t, output)
			reason, _ := env.Raw["remote_skipped_reason"].(string)
			if reason == "" {
				t.Errorf("envelope remote_skipped_reason is empty; want a reason naming the missing origin remote\noutput: %s", output)
			}
			// A two-repository hub has no plain archive tags to list, and the key still reports an empty list.
			if plainTags, ok := env.Raw["plain_archive_tags"].([]any); !ok || len(plainTags) != 0 {
				t.Errorf("envelope plain_archive_tags = %v; want an empty list\noutput: %s", env.Raw["plain_archive_tags"], output)
			}

			entries, ok := env.Raw["entries"].([]any)
			if !ok {
				t.Fatalf("envelope has no \"entries\" array\noutput: %s", output)
			}
			for _, raw := range entries {
				entry, isMap := raw.(map[string]any)
				if !isMap {
					continue
				}
				if reason, _ := entry["remote_error"].(string); reason != "" {
					t.Errorf("entry %v carries a \"remote_error\"; want empty — the reason lives on the verb-level field, not here", entry)
				}
			}
		}},
	}
	for _, step := range steps {
		if !t.Run(step.name, step.run) {
			return
		}
	}
}

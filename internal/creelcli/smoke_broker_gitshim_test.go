// smoke_broker_gitshim_test.go holds the tented flow's steps of a session's git.
// That git reaches the host through the shim and the broker, on the built binary, creel's daemon and a real tenter.

package creelcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// checkGitReachesTheHostThroughTheShim holds a tented session's git end to end on a broker hub.
// The hub's daemon runs, its host git policy is approved, and its writer and driver roles have the loaded keep-warm cap.
// Each tented call runs with the shim directory first on PATH, and refs are read on the host after it.
// The daemon's log may hold operations of earlier steps, so each count of served operations is a difference.
// The subtests run in order, each from the branch the one before left.
func checkGitReachesTheHostThroughTheShim(t *testing.T, hub *brokerHub) {
	shimDir, err := tenting.EnsureGitShimDir(hub.lym)
	if err != nil {
		t.Fatalf("EnsureGitShimDir() = %v", err)
	}
	shimPath := "PATH=" + shimDir + string(os.PathListSeparator) + os.Getenv("PATH")
	session := hub.tentedStrandIn(t, brokerPairSlug, brokerWriterRole)
	session.env = append(session.env, shimPath)

	worktree := hub.hub.PairCodeWorktree(brokerPairSlug)
	commonDir := gitkit.Git(t, worktree, "rev-parse", "--path-format=absolute", "--git-common-dir")
	own := gitkit.CurrentBranch(t, worktree)
	tip := func(t *testing.T) string {
		t.Helper()
		return gitkit.RevParse(t, worktree, "refs/heads/"+own)
	}
	subject := func(t *testing.T, repository string) string {
		t.Helper()
		return gitkit.Git(t, repository, "log", "-1", "--format=%s")
	}
	// served counts the daemon's log lines of the git operations it served, of one operation or, with "", of any.
	served := func(operation string) int {
		count := 0
		for line := range strings.SplitSeq(readOrNote(hub.geometry.DaemonLogPath), "\n") {
			if strings.Contains(line, "served a git operation") && (operation == "" || strings.Contains(line, "operation="+operation+" ")) {
				count++
			}
		}
		return count
	}
	gitIn := func(t *testing.T, repository string, args ...string) (int, string) {
		t.Helper()
		return session.run(t, append([]string{"git", "-C", repository}, args...)...)
	}
	requireGit := func(t *testing.T, repository string, args ...string) {
		t.Helper()
		if code, out := gitIn(t, repository, args...); code != 0 {
			t.Fatalf("tented git %v = %d: %s\ndaemon log:\n%s", args, code, out, readOrNote(hub.geometry.DaemonLogPath))
		}
	}
	// hook installs body as the code store's hook of name for the subtest's duration.
	hook := func(t *testing.T, name, body string) {
		t.Helper()
		path := filepath.Join(commonDir, "hooks", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("create the hooks directory = %v", err)
		}
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatalf("write the %s hook = %v", name, err)
		}
		t.Cleanup(func() { _ = os.Remove(path) })
	}

	t.Run("AStageAndACommitLandOnTheOwnBranch", func(t *testing.T) {
		before, stagesBefore, commitsBefore := tip(t), served("stage"), served("commit")
		writeTestFile(t, filepath.Join(worktree, "new.txt"), "new\n")
		requireGit(t, worktree, "add", "new.txt")
		requireGit(t, worktree, "commit", "-m", "add the new file")
		if parent := gitkit.RevParse(t, worktree, tip(t)+"^"); parent != before || subject(t, worktree) != "add the new file" {
			t.Errorf("the branch tip has parent %s and subject %q; want %s and %q", parent, subject(t, worktree), before, "add the new file")
		}
		if served("stage")-stagesBefore != 1 || served("commit")-commitsBefore != 1 {
			t.Errorf("the daemon's log = %s; want one served stage and one served commit", readOrNote(hub.geometry.DaemonLogPath))
		}
	})

	t.Run("AWriteOfAnotherRefIsRefused", func(t *testing.T) {
		gitkit.Git(t, worktree, "branch", "doomed")
		doomed, before := gitkit.RevParse(t, worktree, "refs/heads/doomed"), tip(t)
		for _, args := range [][]string{{"branch", "-D", "doomed"}, {"update-ref", "-d", "refs/heads/doomed"}} {
			if code, out := gitIn(t, worktree, args...); code == 0 || !strings.Contains(out, "host shell") {
				t.Errorf("tented git %v = %d, %s; want a refusal naming the host shell", args, code, out)
			}
		}
		if got := gitkit.RevParse(t, worktree, "refs/heads/doomed"); got != doomed || tip(t) != before {
			t.Errorf("doomed = %s and the own tip = %s; want %s and %s", got, tip(t), doomed, before)
		}
	})

	t.Run("ACommitInAScratchRepositoryPassesThrough", func(t *testing.T) {
		scratch := filepath.Join(worktree, ".scratch", "repository")
		writeTestFile(t, filepath.Join(scratch, "file.txt"), "scratch\n")
		gitkit.Git(t, scratch, "init", "-q")
		before, linesBefore := tip(t), served("")
		requireGit(t, scratch, "add", "file.txt")
		requireGit(t, scratch, "commit", "-m", "a scratch commit")
		if got := subject(t, scratch); got != "a scratch commit" || tip(t) != before || served("") != linesBefore {
			t.Errorf("scratch subject %q, own tip %s, served lines %d; want %q, %s, %d", got, tip(t), served(""), "a scratch commit", before, linesBefore)
		}
	})

	t.Run("AFailingPreCommitHookStopsTheCommit", func(t *testing.T) {
		hook(t, "pre-commit", "exit 1")
		writeTestFile(t, filepath.Join(worktree, "stopped.txt"), "stopped\n")
		requireGit(t, worktree, "add", "stopped.txt")
		before := tip(t)
		if code, out := gitIn(t, worktree, "commit", "-m", "stopped"); code == 0 || tip(t) != before {
			t.Errorf("tented commit under a failing hook = %d, %s, tip %s; want a failure at %s", code, out, tip(t), before)
		}
	})

	t.Run("APreCommitHooksStageLandsInTheCommit", func(t *testing.T) {
		hook(t, "pre-commit", "echo hooked > hooked.txt && git add hooked.txt")
		requireGit(t, worktree, "commit", "-m", "with the hook's file")
		if got := gitkit.Git(t, worktree, "show", own+":hooked.txt"); got != "hooked" {
			t.Errorf("hooked.txt in the commit = %q; want %q", got, "hooked")
		}
	})

	t.Run("ACommitAllsStageReachesItsPreCommitHook", func(t *testing.T) {
		hook(t, "pre-commit", "git diff --cached --name-only | grep -qx new.txt")
		writeTestFile(t, filepath.Join(worktree, "new.txt"), "changed\n")
		requireGit(t, worktree, "commit", "-am", "change the new file")
		if got := gitkit.Git(t, worktree, "show", own+":new.txt"); got != "changed" {
			t.Errorf("new.txt in the commit = %q; want %q", got, "changed")
		}
	})

	t.Run("ACommitMsgHooksTextLands", func(t *testing.T) {
		hook(t, "commit-msg", `echo 'rewritten by the hook' > "$1"`)
		code, out := gitIn(t, worktree, "commit", "-q", "--allow-empty", "-m", "as written")
		if code != 0 || strings.Contains(out, "["+own+" ") {
			t.Errorf("tented commit -q = %d, %q; want 0 and no commit line", code, out)
		}
		if got := subject(t, worktree); got != "rewritten by the hook" {
			t.Errorf("subject = %q; want %q", got, "rewritten by the hook")
		}
	})

	t.Run("ALymVerbsRecordsCommitLandsOnTheRecordsBranch", func(t *testing.T) {
		records := fabricengine.RecordsWorktree(hub.pair)
		recordsBranch := fabriclayout.RecordsBranchName(own)
		recordsTip := func() string { return gitkit.RevParse(t, records, "refs/heads/"+recordsBranch) }
		codeBefore, recordsBefore, servedBefore := tip(t), recordsTip(), served("records-commit")
		writeTestFile(t, filepath.Join(records, "_lym", "smoke", "note.md"), "note\n")
		// A driver's strand name keeps the fabric verbs' sandboxed-role guard from refusing the commit.
		// It also names a role whose keep-warm cap the hub raised.
		// The broker places the caller by its pane, not by this variable.
		shortname, found := fabricengine.ReadShortname(fabriclayout.BoltDir(hub.pair.HubPath))
		if !found {
			t.Fatalf("ReadShortname() found no shortname for the hub")
		}
		driver, err := agentname.Format(shortname, brokerPairSlug, agentname.RoleDriver)
		if err != nil {
			t.Fatalf("Format(%s, %s, driver) = %v", shortname, brokerPairSlug, err)
		}
		if code, out := session.run(t, agentname.StrandNameEnv+"="+driver, hub.lym, "fabric", "commit"); code != 0 {
			t.Fatalf("tented lym fabric commit = %d: %s\ndaemon log:\n%s", code, out, readOrNote(hub.geometry.DaemonLogPath))
		}
		if recordsTip() == recordsBefore {
			t.Errorf("the records branch %s still holds %s; want a new commit", recordsBranch, recordsBefore)
		}
		if got := gitkit.Git(t, records, "show", recordsBranch+":_lym/smoke/note.md"); got != "note" {
			t.Errorf("_lym/smoke/note.md on the records branch = %q; want %q", got, "note")
		}
		if got := tip(t); got != codeBefore {
			t.Errorf("the code branch tip = %s; want %s, unchanged", got, codeBefore)
		}
		if got := served("records-commit") - servedBefore; got != 1 {
			t.Errorf("the daemon served %d records commits; want 1\ndaemon log:\n%s", got, readOrNote(hub.geometry.DaemonLogPath))
		}
	})
}

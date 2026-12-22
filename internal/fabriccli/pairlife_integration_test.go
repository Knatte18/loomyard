// pairlife_integration_test.go drives one pair's life through the fabric verbs:
// clone, add, reconcile, sync, status, push, remove and cleanup --remote.
// It also drives the removals the verdict on a run's entry decides, over hubs that hold a pair already.
// Package fabriccli_test, sharing the single TestMain in testmain_test.go.

package fabriccli_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriccli"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weftname"
)

// TestCommand_PairLifeFlow runs the steps of one pair's life in order over one cloned hub.
// Each removal verdict then takes a hub of its own.
// It is serial: the sync step sets FABRIC_SKIP_PUSH and the cleanup step swaps the pull request lookups.
func TestCommand_PairLifeFlow(t *testing.T) {
	tiergate.Require(t, 1)
	boardkit.InstallReplay(t)
	// The first step clones through the verb, before any hub template is built.
	hubforge.InstallRequiredSeams()
	const slug = "life"

	codeBare := filepath.ToSlash(hubforge.CopyCodeBare(t, "main"))
	recordsBare := filepath.ToSlash(makeCLICloneWeftBare(t, t.TempDir(), "life-weft"))
	var hubPath, prime, pairCode, pairRecords, codeBranch, recordsBranch string

	if !t.Run("clone builds a wired hub", func(subtest *testing.T) {
		env, code := runFabricVerb(subtest, subtest.TempDir(), "clone", "--shortname", "tst", "--into", t.TempDir(), recordsBare, codeBare)
		if code != 0 {
			subtest.Fatalf("clone = %d; want 0", code)
		}
		hubPath, _ = env["hub"].(string)
		hubforge.RegisterTeardown(t, hubPath)
		prime = filepath.Join(hubPath, strings.TrimSuffix(filepath.Base(codeBare), ".git"))
		if isLink, err := fslink.IsLink(filepath.Join(prime, lymdirs.LymDirName)); err != nil || !isLink {
			subtest.Errorf("the prime's %s is no link (%v); want it wired", lymdirs.LymDirName, err)
		}
	}) {
		return
	}

	if !t.Run("add makes the pair and pushes both its branches", func(t *testing.T) {
		if _, code := runFabricVerb(t, prime, "add", slug); code != 0 {
			t.Fatalf("add = %d; want 0", code)
		}
		pairCode = filepath.Join(hubPath, slug)
		pairRecords = weftname.SiblingPath(hubPath, slug)
		codeBranch, recordsBranch = gitkit.CurrentBranch(t, pairCode), gitkit.CurrentBranch(t, pairRecords)
		if !gitkit.BranchExists(t, codeBare, codeBranch) || !gitkit.BranchExists(t, recordsBare, recordsBranch) {
			t.Errorf("origin lacks %s or %s; want both pushed", codeBranch, recordsBranch)
		}
	}) {
		return
	}

	t.Run("reconcile wires a lost junction again", func(t *testing.T) {
		link := filepath.Join(pairCode, lymdirs.LymDirName)
		if err := os.Remove(link); err != nil {
			t.Fatalf("remove the junction: %v", err)
		}
		if _, code := runFabricVerb(t, prime, "reconcile"); code != 0 {
			t.Fatalf("reconcile = %d; want 0", code)
		}
		if isLink, err := fslink.IsLink(link); err != nil || !isLink {
			t.Errorf("%s is no link (%v); want the pair wired again", link, err)
		}
	})

	t.Run("sync commits the pair's records and status reports no failed push", func(t *testing.T) {
		t.Setenv("FABRIC_SKIP_PUSH", "1")
		if err := os.WriteFile(filepath.Join(pairCode, lymdirs.LymDirName, "synced.txt"), []byte("synced\n"), 0o644); err != nil {
			t.Fatalf("write the record: %v", err)
		}
		if _, code := runFabricVerb(t, pairCode, "sync"); code != 0 {
			t.Fatalf("sync = %d; want 0", code)
		}
		if got := gitkit.Git(t, pairRecords, "show", "HEAD:"+lymdirs.LymDirName+"/synced.txt"); got != "synced" {
			t.Errorf("synced.txt at the records HEAD = %q; want the record committed", got)
		}
		env, code := runFabricVerb(t, pairCode, "status")
		if rows, isArray := env["failed_pushes"].([]any); code != 0 || !isArray || len(rows) != 0 {
			t.Errorf("status = %d, failed_pushes %v; want 0 and an empty array", code, env["failed_pushes"])
		}
	})

	t.Run("push carries both sides to origin", func(t *testing.T) {
		codeHead := gitkit.CommitFile(t, pairCode, "work.txt", "work\n", "work of the pair")
		if _, code := runFabricVerb(t, pairCode, "push"); code != 0 {
			t.Fatalf("push = %d; want 0", code)
		}
		if got := gitkit.RevParse(t, codeBare, "refs/heads/"+codeBranch); got != codeHead {
			t.Errorf("origin %s = %s; want %s", codeBranch, got, codeHead)
		}
		if got, want := gitkit.RevParse(t, recordsBare, "refs/heads/"+recordsBranch), gitkit.RevParse(t, pairRecords, "HEAD"); got != want {
			t.Errorf("origin %s = %s; want %s", recordsBranch, got, want)
		}
	})

	if !t.Run("remove takes the pair off this machine and leaves origin's branches", func(t *testing.T) {
		if _, code := runFabricVerb(t, prime, "remove", slug); code != 0 {
			t.Fatalf("remove = %d; want 0", code)
		}
		for _, dir := range []string{pairCode, pairRecords} {
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Errorf("stat %s = %v; want it removed", dir, err)
			}
		}
		if !gitkit.BranchExists(t, codeBare, codeBranch) || !gitkit.BranchExists(t, recordsBare, recordsBranch) {
			t.Errorf("origin lacks %s or %s; want both left", codeBranch, recordsBranch)
		}
	}) {
		return
	}

	t.Run("cleanup --remote sweeps the orphaned records branch and keeps the unlanded code branch", func(t *testing.T) {
		fabriccli.SetOpenPRHeadsForTest(t, func(context.Context, string) (map[string]bool, error) { return map[string]bool{}, nil })
		fabriccli.SetMergedPRForTest(t, func(context.Context, string, string, string) (int, error) { return 0, nil })
		gitkit.CommitOnBare(t, recordsBare, "main", boardengine.BoardFileRel(), boardkit.BoardFile(), "seed the board")

		if _, code := runFabricVerb(t, prime, "cleanup", "--remote"); code != 0 || !gitkit.BranchExists(t, recordsBare, recordsBranch) {
			t.Fatalf("cleanup --remote = %d; want 0 and %s kept without --apply", code, recordsBranch)
		}
		if _, code := runFabricVerb(t, prime, "cleanup", "--apply", "--remote"); code != 0 {
			t.Fatalf("cleanup --apply --remote = %d; want 0", code)
		}
		if gitkit.BranchExists(t, recordsBare, recordsBranch) {
			t.Errorf("origin still holds %s; want it swept", recordsBranch)
		}
		if !gitkit.BranchExists(t, codeBare, codeBranch) {
			t.Errorf("origin lost %s, whose work is not landed; want it kept", codeBranch)
		}
	})

	const pairSlug = hubforge.TemplatePairSlug
	doneEntry := `{"slug":"` + pairSlug + `","title":"Done","kind":"task","status":"done"}`

	// The reconcile judges an entry only when the prime holds a run record of it.
	// The record reads running: a done one reads as the run's own landing, which the reconcile leaves alone.
	recordRun := func(t *testing.T, h *hubforge.Hub) {
		t.Helper()
		path := shedrun.StatusFile(h.Location, pairSlug)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir the run record's directory: %v", err)
		}
		if err := os.WriteFile(path, []byte(`{"state":"running"}`), 0o644); err != nil {
			t.Fatalf("write the run record: %v", err)
		}
	}

	t.Run("a stopped entry refuses the removal", func(t *testing.T) {
		h := copyCLIHub(t)
		recordRun(t, h)
		pair := h.PairCodeWorktree(pairSlug)
		gitkit.CommitOnBare(t, h.CodeBare, gitkit.CurrentBranch(t, pair), "theirs.txt", "theirs\n", "work of another machine")
		gitkit.CommitFile(t, pair, "ours.txt", "ours\n", "work of this machine")

		if _, code := runFabricVerb(t, h.PrimeWorktree(), "remove", pairSlug); code == 0 {
			t.Error("remove of a diverged pair = 0; want a refusal")
		}
		if _, err := os.Stat(pair); err != nil {
			t.Errorf("stat the pair = %v; want it standing", err)
		}
	})

	// The entry reads done on origin's board in the first hub.
	// In the second it reads done on the local board, since those repositories have no origin to reconcile against.
	ended := []struct {
		name string
		end  func(t *testing.T, h *hubforge.Hub)
	}{
		{"an ended entry is removed locally", func(t *testing.T, h *hubforge.Hub) {
			recordRun(t, h)
			gitkit.CommitOnBare(t, h.RecordsBare, "main", boardengine.BoardFileRel(), boardkit.BoardFile(doneEntry), "the entry is done")
		}},
		{"an unreachable origin leaves the verdict to the local board", func(t *testing.T, h *hubforge.Hub) {
			gitkit.Git(t, h.PrimeWorktree(), "remote", "remove", "origin")
			boardkit.WriteBoard(t, h.BoardDir(), doneEntry)
		}},
	}
	for _, tt := range ended {
		t.Run(tt.name, func(t *testing.T) {
			h := copyCLIHub(t)
			branch := gitkit.CurrentBranch(t, h.PairCodeWorktree(pairSlug))
			tt.end(t, h)

			env, code := runFabricVerb(t, h.PrimeWorktree(), "remove", "--remote", pairSlug)

			if reason, _ := env["remote_skipped_reason"].(string); code != 0 || reason == "" {
				t.Errorf("remove --remote = %d, remote_skipped_reason %q; want 0 and --remote dropped", code, reason)
			}
			if _, err := os.Stat(h.PairCodeWorktree(pairSlug)); !os.IsNotExist(err) {
				t.Errorf("stat the pair = %v; want it removed", err)
			}
			if !gitkit.BranchExists(t, h.CodeBare, branch) {
				t.Errorf("origin lost %s; want it left", branch)
			}
		})
	}
}

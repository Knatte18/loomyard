// removelanding_integration_test.go covers `lym fabric remove` over owed and dropped landings
// and over work only a submodule holds.
// It shares the single TestMain in testmain_test.go.

package fabriccli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// landedPairSlug is the slug of the pair a landed-pair hub holds.
const landedPairSlug = hubforge.TemplatePairSlug

// landedPair holds the commits of a landed-pair hub:
// held is the records commit origin lacks, and tip is the landing commit left unpushed on the prime.
type landedPair struct {
	held string
	tip  string
}

// copyLandedPairHub copies the one-pair hub and lands its pair:
// the pair's records sibling gets a commit origin lacks, and the prime the pair's landing commit, unpushed.
func copyLandedPairHub(t *testing.T) (*hubforge.Hub, landedPair) {
	t.Helper()
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{landedPairSlug}})
	held := gitkit.CommitFile(t, h.PairRecordsSibling(landedPairSlug), "held.txt", "held\n", "held records of "+landedPairSlug)
	landing := "land " + landedPairSlug + "\n\n" + fabriclayout.LandingTrailerKey + ": " + landedPairSlug
	tip := gitkit.CommitFile(t, h.PrimeWorktree(), landedPairSlug+".txt", "landed\n", landing)
	return h, landedPair{held: held, tip: tip}
}

// seedLandedEntry gives h's board the task entry of the landed pair with status, and returns the board.
func seedLandedEntry(t *testing.T, h *hubforge.Hub, status string) *boardengine.Board {
	t.Helper()
	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
	if err != nil {
		t.Fatalf("load board config: %v", err)
	}
	cfg.Path = h.BoardDir()
	board := boardengine.New(cfg)
	entry := map[string]any{"slug": landedPairSlug, "title": landedPairSlug, "kind": "task", "labels": []string{"bug"}}
	if _, err := board.UpsertTask(entry); err != nil {
		t.Fatalf("seed the board entry of %s: %v", landedPairSlug, err)
	}
	if err := board.SetStatus(landedPairSlug, &status); err != nil {
		t.Fatalf("set the status of %s: %v", landedPairSlug, err)
	}
	return board
}

// writeRemoveLedger writes entry under key in the push ledger of h's hub, replacing any entry there.
func writeRemoveLedger(t *testing.T, h *hubforge.Hub, key pushledger.Key, entry pushledger.Entry) {
	t.Helper()
	err := pushledger.Update(h.Path, key, func(pushledger.Entry, bool) (pushledger.Entry, bool, error) {
		return entry, true, nil
	})
	if err != nil {
		t.Fatalf("pushledger.Update(%s): %v", key, err)
	}
}

// requireRemoveRefused runs remove of the landed pair and requires it to refuse.
// It requires the pair standing, origin's refs unchanged and the pair's board entry not done.
func requireRemoveRefused(t *testing.T, h *hubforge.Hub, board *boardengine.Board) {
	t.Helper()
	originRefs := func() string {
		return gitkit.Git(t, h.RecordsBare, "for-each-ref") + gitkit.Git(t, h.CodeBare, "for-each-ref")
	}
	before := originRefs()
	code, out := runFabric(t, h.PrimeWorktree(), "remove", landedPairSlug)
	if code == 0 {
		t.Fatalf("remove exit = 0; want a refusal: %s", out)
	}
	envelope.RequireErr(t, out, "wait for the pusher to push the parent branch")
	if _, err := os.Stat(h.PairCodeWorktree(landedPairSlug)); err != nil {
		t.Errorf("stat the pair = %v; want it standing", err)
	}
	if got := originRefs(); got != before {
		t.Errorf("origin refs after the refusal = %q; want them unchanged from %q", got, before)
	}
	task, found, err := board.GetTask(landedPairSlug)
	if err != nil || !found || (task.Status != nil && *task.Status == boardengine.StatusDone) {
		t.Errorf("board entry of %s = %+v, found %v, %v; want it not done", landedPairSlug, task, found, err)
	}
}

func TestCommand_RemoveScenario(t *testing.T) {
	// This test is serial: it replaces the process-wide board replay.
	tiergate.Require(t, 1)
	boardkit.InstallReplay(t)
	h, landed := copyLandedPairHub(t)

	if !t.Run("AnOwedLandingRefusesTheRemoveAndSoDoesALostLedger", func(t *testing.T) {
		board := seedLandedEntry(t, h, "running · Finalize")
		writeRemoveLedger(t, h, pushledger.LandingKey, pushledger.Entry{Landings: []pushledger.Landing{{
			Run: landedPairSlug, Tip: landed.tip, RecordsCommit: landed.held, ParentBranch: "main", At: time.Unix(1, 0),
		}}})
		requireRemoveRefused(t, h, board)

		// A lost ledger leaves the landing commit on the parent, which still holds the pair.
		if err := os.RemoveAll(filepath.Dir(pushledger.EntryPath(h.Path, pushledger.LandingKey))); err != nil {
			t.Fatalf("delete the ledger: %v", err)
		}
		requireRemoveRefused(t, h, board)
	}) {
		return
	}

	// The same landing, dropped, holds nothing but the records commit, which no ref on origin may reach.
	t.Run("ADroppedLandingIsRemoved", func(t *testing.T) {
		recordsRoot, err := fabricengine.RecordsRepoRoot(h.Location)
		if err != nil {
			t.Fatalf("RecordsRepoRoot: %v", err)
		}
		pair, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(landedPairSlug))
		if err != nil {
			t.Fatalf("ResolveWorktree: %v", err)
		}
		if err := fabricengine.KeepHeldRecords(pair, landedPairSlug, landed.held); err != nil {
			t.Fatalf("KeepHeldRecords: %v", err)
		}
		writeRemoveLedger(t, h, pushledger.LandingKey, pushledger.Entry{Dropped: map[string]string{landedPairSlug: landed.tip}})
		pairKey := pushledger.RecordsKey(h.PairRecordsSibling(landedPairSlug))
		writeRemoveLedger(t, h, pairKey, pushledger.Entry{Worktree: pair.WorktreePath(), Slug: landedPairSlug, HeldRecords: landed.held})

		code, out := runFabric(t, h.PrimeWorktree(), "remove", "--remote", landedPairSlug)

		if code != 0 {
			t.Fatalf("remove --remote of a dropped landing exit = %d: %s", code, out)
		}
		if reached := gitkit.Git(t, h.RecordsBare, "rev-list", "--all"); strings.Contains(reached, landed.held) {
			t.Errorf("a ref on origin reaches the held commit %s", landed.held)
		}
		if refs := gitkit.Git(t, recordsRoot, "for-each-ref", "refs/held-records/"+landedPairSlug); strings.TrimSpace(refs) != "" {
			t.Errorf("held-records ref = %q; want it gone", refs)
		}
		if entry, found, err := pushledger.Read(h.Path, pairKey); err != nil || found {
			t.Errorf("pair ledger entry = %+v, found %v, %v; want none", entry, found, err)
		}
	})

	t.Run("OnlyForceRemovesAPairWhoseSubmoduleHoldsUnpushedWork", func(t *testing.T) {
		const slug = "submodule-work"
		hubforge.AddPair(t, h, slug)
		code := h.PairCodeWorktree(slug)
		gitkit.Git(t, code, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", h.CodeBare, "sub")
		gitkit.Git(t, code, "commit", "--quiet", "-m", "add a submodule")
		gitkit.CommitFile(t, filepath.Join(code, "sub"), "work.txt", "work\n", "work only the submodule holds")
		gitkit.Git(t, code, "commit", "--quiet", "-m", "take the submodule's commit", "--", "sub")

		exit, out := runFabric(t, h.PrimeWorktree(), "remove", slug)
		if exit == 0 {
			t.Fatalf("remove exit = 0; want a refusal: %s", out)
		}
		envelope.RequireErr(t, out, "submodule sub holds 1 commit(s)")

		if exit, out := runFabric(t, h.PrimeWorktree(), "remove", "--force", slug); exit != 0 {
			t.Fatalf("remove --force exit = %d; want 0: %s", exit, out)
		}
		for _, path := range []string{code, h.PairRecordsSibling(slug)} {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Errorf("stat %s error = %v; want the pair gone", path, err)
			}
		}
	})
}

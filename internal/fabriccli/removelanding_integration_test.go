// removelanding_integration_test.go covers `lym fabric remove` over owed, dropped and pushes-off landings.
// It also covers the settling of the pending teardown record of a pair that is already gone.
// Package fabriccli_test, sharing the single TestMain in testmain_test.go.

package fabriccli_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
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
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// landedPair holds the commits of a copy of landedPairHub:
// held is the records commit origin lacks, and tip is the landing commit left unpushed on the prime.
type landedPair struct {
	held string
	tip  string
}

// copyLandedPairHub copies landedPairHub and reads its pair's held records commit and landing commit.
func copyLandedPairHub(t *testing.T) (*hubforge.Hub, landedPair) {
	t.Helper()
	h := hubforge.CopyRegistered(t, &landedPairHub)
	return h, landedPair{
		held: gitkit.RevParse(t, h.PairRecordsSibling(landedPairSlug), "HEAD"),
		tip:  gitkit.RevParse(t, h.PrimeWorktree(), "HEAD"),
	}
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

func writeRemoveLedger(t *testing.T, h *hubforge.Hub, key pushledger.Key, entry pushledger.Entry) {
	t.Helper()
	err := pushledger.Update(h.Path, key, func(pushledger.Entry, bool) (pushledger.Entry, bool, error) {
		return entry, true, nil
	})
	if err != nil {
		t.Fatalf("pushledger.Update(%s): %v", key, err)
	}
}

// requireRemoveRefused runs remove of the landed pair with every flag set and requires each to refuse.
// It requires the pair standing, origin's refs unchanged and the pair's board entry not done.
func requireRemoveRefused(t *testing.T, h *hubforge.Hub, board *boardengine.Board) {
	t.Helper()
	originRefs := func() string {
		return gitkit.Git(t, h.RecordsBare, "for-each-ref") + gitkit.Git(t, h.CodeBare, "for-each-ref")
	}
	before := originRefs()
	for _, flags := range [][]string{nil, {"--force"}, {"--remote"}} {
		code, out := runFabric(t, h.PrimeWorktree(), append(append([]string{"remove"}, flags...), landedPairSlug)...)
		if code == 0 {
			t.Fatalf("remove %v exit = 0; want a refusal: %s", flags, out)
		}
		envelope.RequireErr(t, out, "wait for the pusher to push the parent branch")
	}
	if _, err := os.Stat(h.PairCodeWorktree(landedPairSlug)); err != nil {
		t.Errorf("stat the pair = %v; want it standing", err)
	}
	if got := originRefs(); got != before {
		t.Errorf("origin refs after the refusals = %q; want them unchanged from %q", got, before)
	}
	task, found, err := board.GetTask(landedPairSlug)
	if err != nil || !found || (task.Status != nil && *task.Status == boardengine.StatusDone) {
		t.Errorf("board entry of %s = %+v, found %v, %v; want it not done", landedPairSlug, task, found, err)
	}
}

// TestCommand_RemoveScenario drives `lym fabric remove` and the pair teardown over copies of landedPairHub.
// The settling of a gone pair's record and the owed landing's refusals share one copy;
// every other step copies its own.
// It is serial: its last steps set FABRIC_SKIP_PUSH for the process.
func TestCommand_RemoveScenario(t *testing.T) {
	tiergate.Require(t, 1)
	boardkit.InstallReplay(t)
	// The settling of a gone pair's record and the owed landing's refusals share one copy:
	// the settling runs first and touches no pair.
	owedHub, owed := copyLandedPairHub(t)

	// Removing a slug of which only its pending record remains settles that record and nothing else.
	t.Run("RemoveRemoteSettlesThePendingRecordOfAGonePair", func(t *testing.T) {
		const slug = "gone-pending"
		h := owedHub
		record := filepath.Join(filepath.Dir(fabriclayout.TeardownLockPath(h.Path, slug)), slug+".pending.json")
		raw, err := json.Marshal(fabriclayout.PendingTeardown{Slug: slug, Kind: "remove", Worktree: h.PrimeWorktree()})
		if err != nil {
			t.Fatalf("marshal the record: %v", err)
		}
		if err := os.MkdirAll(filepath.Dir(record), 0o755); err != nil {
			t.Fatalf("mkdir the record's directory: %v", err)
		}
		if err := os.WriteFile(record, raw, 0o644); err != nil {
			t.Fatalf("write the record: %v", err)
		}

		code, output := runFabric(t, h.PrimeWorktree(), "remove", "--remote", slug)

		if code != 0 {
			t.Fatalf("Execute(remove --remote %s) = %d; want 0\noutput: %s", slug, code, output)
		}
		env := envelope.RequireOK(t, output)
		if steps := env.Raw["steps"]; !reflect.DeepEqual(steps, []any{fabriclayout.RemoveStepPendingTeardown}) {
			t.Errorf("steps = %v; want [%s]\noutput: %s", steps, fabriclayout.RemoveStepPendingTeardown, output)
		}
		// The settling's one mutation is the teardown lock file it brought into being.
		lockTarget, err := filepath.Rel(h.Path, fabriclayout.TeardownLockPath(h.Path, slug))
		if err != nil {
			t.Fatalf("relate the lock path to the hub: %v", err)
		}
		wantMutations := []any{map[string]any{"kind": string(fabriclayout.KindFileWritten), "target": filepath.ToSlash(lockTarget)}}
		if got := env.Raw["mutations"]; !reflect.DeepEqual(got, wantMutations) {
			t.Errorf("mutations = %v; want %v\noutput: %s", got, wantMutations, output)
		}
		if _, err := os.Stat(record); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("stat of the pending record = %v; want it removed", err)
		}
	})

	t.Run("AnOwedLandingRefusesEveryRemoveAndSoDoesALostLedger", func(t *testing.T) {
		h, landed := owedHub, owed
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
	})

	// A dropped landing holds nothing but the records commit, which no ref on origin may reach.
	for _, flags := range [][]string{nil, {"--remote"}} {
		t.Run("ADroppedLandingIsRemoved"+strings.Join(flags, ""), func(t *testing.T) {
			h, dropped := copyLandedPairHub(t)
			seedLandedEntry(t, h, "running · Finalize")
			recordsRoot, err := fabricengine.RecordsRepoRoot(h.Location)
			if err != nil {
				t.Fatalf("RecordsRepoRoot: %v", err)
			}
			pair, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(landedPairSlug))
			if err != nil {
				t.Fatalf("ResolveWorktree: %v", err)
			}
			if err := fabricengine.KeepHeldRecords(pair, landedPairSlug, dropped.held); err != nil {
				t.Fatalf("KeepHeldRecords: %v", err)
			}
			writeRemoveLedger(t, h, pushledger.LandingKey, pushledger.Entry{Dropped: map[string]string{landedPairSlug: dropped.tip}})
			pairKey := pushledger.RecordsKey(h.PairRecordsSibling(landedPairSlug))
			writeRemoveLedger(t, h, pairKey, pushledger.Entry{Worktree: pair.WorktreePath(), Slug: landedPairSlug, HeldRecords: dropped.held})

			code, out := runFabric(t, h.PrimeWorktree(), append(append([]string{"remove"}, flags...), landedPairSlug)...)

			if code != 0 {
				t.Fatalf("remove %v of a dropped landing exit = %d: %s", flags, code, out)
			}
			if reached := gitkit.Git(t, h.RecordsBare, "rev-list", "--all"); strings.Contains(reached, dropped.held) {
				t.Errorf("remove %v: a ref on origin reaches the held commit %s", flags, dropped.held)
			}
			if refs := gitkit.Git(t, recordsRoot, "for-each-ref", "refs/held-records/"+landedPairSlug); strings.TrimSpace(refs) != "" {
				t.Errorf("remove %v: held-records ref = %q; want it gone", flags, refs)
			}
			if entry, found, err := pushledger.Read(h.Path, pairKey); err != nil || found {
				t.Errorf("remove %v: pair ledger entry = %+v, found %v, %v; want none", flags, entry, found, err)
			}
		})
	}

	// A landing made with pushes off writes no entry and marks the board done itself, so it holds no pair.
	for _, tt := range []struct{ name, skipAtRemoval string }{{"PushesOffStillOff", "1"}, {"PushesOffBackOn", ""}} {
		t.Run("ALandingWithPushesOffIsTornDown"+tt.name, func(t *testing.T) {
			h, _ := copyLandedPairHub(t)
			seedLandedEntry(t, h, boardengine.StatusDone)
			td, err := pairteardown.New(h.Location)
			if err != nil {
				t.Fatalf("pairteardown.New: %v", err)
			}
			t.Setenv("FABRIC_SKIP_PUSH", tt.skipAtRemoval)

			if _, err := td.RemovePair(pairteardown.Request{Slug: landedPairSlug, Force: true}); err != nil {
				t.Errorf("RemovePair(%s) = %v; want nil", landedPairSlug, err)
			}
			if _, err := os.Stat(h.PairCodeWorktree(landedPairSlug)); !os.IsNotExist(err) {
				t.Errorf("stat the pair of %s = %v; want it removed", landedPairSlug, err)
			}
		})
	}
}

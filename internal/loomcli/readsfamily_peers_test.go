// readsfamily_peers_test.go holds the peers step of the reads family's pair hub test.
// It runs `lym loom peers` from a pair of the hub.

package loomcli

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
)

// readsPeersStep runs the peers verb over h, which holds the pairs peer and no-origin, and reads each peer's line.
// A peer's rows are those of its own recipe:
// its worktree's seed when it is on this machine, else the recipe the board entry seeds.
// A peer's line lists the paths it committed against its merge base with its parent and flags its decision record.
// The caller's parent commits are the parent's two new commits, newest first.
// A board task with no pair directory lists the pair as unreadable.
// A peer whose origin record is gone lists its branch as unreadable and is kept.
func readsPeersStep(t *testing.T, h *hubforge.Hub) {
	const caller = hubforge.TemplatePairSlug

	var entries []string
	for i, slug := range []string{caller, "peer", "no-origin", "ghost"} {
		// The recipe is named, since an entry with none runs board.default_recipe.
		// In the template that recipe is darn, which has no Plan-Write row.
		entries = append(entries, fmt.Sprintf(`{"id":%d,"slug":%q,"title":"Title of %s","kind":"task","labels":["bug"],"recipe":%q,"status":"running · Plan-Write"}`,
			i+1, slug, slug, shedrun.RecipeTapestry))
	}
	readsSeedBoard(t, h, entries...)

	gitkit.CommitFile(t, h.PairCodeWorktree(caller), "caller.txt", "c", "caller: change")
	gitkit.CommitFile(t, h.PairCodeWorktree("peer"), "z/last.txt", "z", "peer: last")
	gitkit.CommitFile(t, h.PairCodeWorktree("peer"), "a/first.txt", "a", "peer: first")
	firstOnParent := gitkit.CommitFile(t, h.PrimeWorktree(), "parent-one.txt", "1", "parent: one")
	secondOnParent := gitkit.CommitFile(t, h.PrimeWorktree(), "parent-two.txt", "2", "parent: two")

	peerLocation, err := lymcwd.ResolveWorktree(h.PairCodeWorktree("peer"))
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree(peer) error = %v; want nil", err)
	}
	recordPath := loomengine.DiscussionDecisionRecord(peerLocation)
	if err := os.MkdirAll(filepath.Dir(recordPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(recordPath), err)
	}
	if err := os.WriteFile(recordPath, []byte("# Decision record\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", recordPath, err)
	}
	noOriginPeer, err := lymcwd.ResolveWorktree(h.PairCodeWorktree("no-origin"))
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree(no-origin) error = %v; want nil", err)
	}
	if err := shedrun.WriteSeed(noOriginPeer, shedrun.SelfRunID, shedrun.Seed{Recipe: shedrun.RecipeDarn, Driver: shedrun.DriverGo}); err != nil {
		t.Fatalf("write the darn seed: %v", err)
	}
	if err := os.Remove(fabricengine.OriginRecordPathFor(h.Location, "no-origin")); err != nil {
		t.Fatalf("remove the origin record of no-origin: %v", err)
	}

	// WriteSeed refuses an empty recipe, so the seed an older lym wrote with none is written by hand.
	// The peer's own recipe then reads as tapestry, the recipe its board entry names too.
	emptySeedPath := shedrun.SeedFile(peerLocation, shedrun.SelfRunID)
	if err := os.MkdirAll(filepath.Dir(emptySeedPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(emptySeedPath), err)
	}
	if err := os.WriteFile(emptySeedPath, []byte(`{"recipe":"","driver":"go"}`), 0o644); err != nil {
		t.Fatalf("write the empty-recipe seed: %v", err)
	}

	callerLocation, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(caller))
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree(caller) error = %v; want nil", err)
	}
	rows, err := loomrecipe.RowNames(shedrun.RecipeTapestry)
	if err != nil {
		t.Fatalf("loomrecipe.RowNames(tapestry) error = %v; want nil", err)
	}
	wantRow := float64(slices.Index(rows, "Plan-Write") + 1)
	if wantRow == 0 {
		t.Fatal("tapestry recipe has no Plan-Write row")
	}

	code, out := wiringRunCLI(t, callerLocation.WorktreePath(), "peers")
	if code != 0 {
		t.Fatalf("peers exit = %d, out %s; want 0", code, out)
	}
	raw := envelope.RequireOK(t, out).Raw
	// The later steps read the peer as a plain pair, with no seed of its own.
	if err := os.Remove(emptySeedPath); err != nil {
		t.Fatalf("remove the empty-recipe seed: %v", err)
	}

	texts := func(value any) []string {
		var got []string
		for _, item := range value.([]any) {
			got = append(got, item.(string))
		}
		return got
	}
	lines := map[string]map[string]any{}
	for _, peer := range raw["peers"].([]any) {
		line := peer.(map[string]any)
		lines[line["slug"].(string)] = line
	}
	if len(lines) != 3 {
		t.Fatalf("peers = %v; want the three peers beside the caller", raw["peers"])
	}

	peer := lines["peer"]
	if want := []string{"a/first.txt", "z/last.txt"}; !slices.Equal(texts(peer["changed_paths"]), want) {
		t.Errorf("peer changed paths = %v; want %v", peer["changed_paths"], want)
	}
	if peer["decision_record"] != true || peer["plan"] != false || len(texts(peer["unreadable"])) != 0 {
		t.Errorf("peer line = %v; want a decision record, no plan and nothing unreadable", peer)
	}
	if peer["parent_branch"] == "" {
		t.Errorf("peer parent branch is empty; want the branch the origin record names")
	}
	// An empty seed recipe reads as tapestry.
	if peer["row"] != wantRow {
		t.Errorf("peer row = %v; want %v", peer["row"], wantRow)
	}

	// A seed recording darn wins over the board entry's tapestry, and darn has no Plan-Write row.
	noOrigin := lines["no-origin"]
	if unreadable := texts(noOrigin["unreadable"]); len(unreadable) != 1 || !strings.HasPrefix(unreadable[0], "branch: ") {
		t.Errorf("no-origin unreadable = %v; want one entry naming the branch", unreadable)
	}
	if noOrigin["row"] != float64(0) {
		t.Errorf("no-origin row = %v; want 0, the darn seed's recipe holding no Plan-Write row", noOrigin["row"])
	}

	// A worktree not on this machine follows the board entry's recipe.
	ghost := lines["ghost"]
	if unreadable := texts(ghost["unreadable"]); len(unreadable) != 1 || !strings.HasPrefix(unreadable[0], "pair: ") {
		t.Errorf("ghost unreadable = %v; want one entry naming the pair", unreadable)
	}
	if ghost["row"] != wantRow {
		t.Errorf("ghost row = %v; want %v", ghost["row"], wantRow)
	}

	if raw["own_row"] != wantRow {
		t.Errorf("own_row = %v; want %v", raw["own_row"], wantRow)
	}
	wantCommits := []string{secondOnParent[:7] + " parent: two", firstOnParent[:7] + " parent: one"}
	if got := texts(raw["parent_commits"]); !slices.Equal(got, wantCommits) {
		t.Errorf("parent_commits = %v; want %v", got, wantCommits)
	}
}

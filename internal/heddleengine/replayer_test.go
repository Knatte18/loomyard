// replayer_test.go drives heddle's Bolt replayer over a temporary directory standing in for the Bolt checkout.

package heddleengine

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// storeBytes encodes a store as the commit side of a replay request.
func storeBytes(t *testing.T, entries ...Entry) []byte {
	t.Helper()
	data, err := json.Marshal(Store{Entries: entries})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// compacted returns raw without insignificant whitespace, since a saved store re-indents the raw values it keeps.
func compacted(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var buffer bytes.Buffer
	if err := json.Compact(&buffer, raw); err != nil {
		t.Fatal(err)
	}
	return buffer.String()
}

// replayEntry builds an entry aimed at claude-file.
func replayEntry(slug, text string, order int) Entry {
	return entryFor(slug, text, order, "claude-file")
}

// seedOrigin saves origin and the Bolt files rendered from it into a fresh directory.
// A replay that changes neither then finds those files standing.
func seedOrigin(t *testing.T, origin Store) string {
	t.Helper()
	dir := t.TempDir()
	saveStore(t, dir, origin)
	renderBoltFiles(t, dir, true)
	return dir
}

// applyReplay seeds origin into a fresh directory and replays one commit onto it.
// It returns the result and the store afterwards.
func applyReplay(t *testing.T, origin Store, base, parent, commit []byte) (fabriclayout.ReplayResult, Store) {
	t.Helper()
	dir := seedOrigin(t, origin)
	result, err := Replayer{}.Apply(fabriclayout.ReplayRequest{
		Dir:   dir,
		Files: []fabriclayout.ReplayFile{{Path: FileName, Base: base, Before: parent, After: commit}},
	})
	if err != nil {
		t.Fatalf("Apply() = %v", err)
	}
	return result, loadStore(t, dir)
}

func TestReplayer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	a, b := replayEntry("a", "A", 1), replayEntry("b", "B", 2)

	t.Run("NameAndClaims", func(t *testing.T) {
		t.Parallel()
		r := Replayer{}
		if r.Name() != "heddle" || !r.Claims("heddle.json") ||
			r.Claims("board.json") || r.Claims("sub/heddle.json") || r.Claims(OverrideFileName) {
			t.Error("Replayer must be named heddle and claim heddle.json at the root, leaving the override file unclaimed")
		}
		for _, name := range []string{"HEDDLE.md", "AGENT-FILES.md", "SESSION-PROMPTS.md", "ORCH.md", "BOARD-POLICY.md", "CLAUDE-SETTINGS.md"} {
			if !r.Claims(name) || r.Claims("sub/"+name) {
				t.Errorf("Replayer claims %s = %v and sub/%s = %v; want it to claim the file at the root alone", name, r.Claims(name), name, r.Claims("sub/"+name))
			}
		}
		if _, isLedger := any(r).(fabricengine.RunLedger); isLedger {
			t.Error("Replayer is a run ledger")
		}
	})

	t.Run("FieldsOnlyTheCommitChangedAreApplied", func(t *testing.T) {
		t.Parallel()
		changed := replayEntry("a", "A local", 1)
		result, store := applyReplay(t, Store{Entries: []Entry{a, b}}, storeBytes(t, a, b), storeBytes(t, a, b), storeBytes(t, changed, b))
		if got, _ := store.Get("a"); got.Text != "A local" || result.Empty || len(result.Lost) != 0 {
			t.Errorf("entry a = %+v, result = %+v; want the local text applied", got, result)
		}

		conditioned := replayEntry("a", "A", 1)
		conditioned.When = &Condition{Tracks: "*.ipynb"}
		result, store = applyReplay(t, Store{Entries: []Entry{a, b}}, storeBytes(t, a, b), storeBytes(t, a, b), storeBytes(t, conditioned, b))
		if got, _ := store.Get("a"); got.When == nil || got.When.Tracks != "*.ipynb" || result.Empty || len(result.Lost) != 0 {
			t.Errorf("entry a = %+v, result = %+v; want the local condition applied", got, result)
		}
	})

	t.Run("OrderChangedOnBothSidesKeepsOriginsAndReportsLost", func(t *testing.T) {
		t.Parallel()
		local, origin := replayEntry("a", "A", 5), replayEntry("a", "A", 7)
		result, store := applyReplay(t, Store{Entries: []Entry{origin}}, storeBytes(t, a), storeBytes(t, a), storeBytes(t, local))
		if got, _ := store.Get("a"); got.Order != 7 {
			t.Errorf("order = %d; want origin's 7", got.Order)
		}
		if len(result.Lost) != 1 || result.Lost[0].Field != "order" || result.Lost[0].Local != "5" || !result.Empty {
			t.Errorf("result = %+v; want the local order 5 lost and nothing applied", result)
		}
	})

	t.Run("UnknownKeysSurviveAReplayedText", func(t *testing.T) {
		t.Parallel()
		withUnknown := a
		withUnknown.Unknown = map[string]json.RawMessage{"extra": json.RawMessage(`{"k":1}`)}
		changed := replayEntry("a", "A local", 1)
		_, store := applyReplay(t, Store{Entries: []Entry{withUnknown}, Unknown: map[string]json.RawMessage{"top": json.RawMessage(`true`)}},
			storeBytes(t, a), storeBytes(t, a), storeBytes(t, changed))
		got, _ := store.Get("a")
		if got.Text != "A local" || compacted(t, got.Unknown["extra"]) != `{"k":1}` || compacted(t, store.Unknown["top"]) != "true" {
			t.Errorf("entry = %+v, store unknown = %v; want the text replayed and every unknown key kept", got, store.Unknown)
		}
	})

	t.Run("AddedEntryIsAppendedAndRemovedOneDropped", func(t *testing.T) {
		t.Parallel()
		c := replayEntry("c", "C", 3)
		_, store := applyReplay(t, Store{Entries: []Entry{a, b}}, storeBytes(t, a, b), storeBytes(t, a, b), storeBytes(t, b, c))
		if _, held := store.Get("a"); held {
			t.Error("a was not dropped")
		}
		if got := store.Entries; len(got) != 2 || got[0].Slug != "b" || got[1].Slug != "c" {
			t.Errorf("entries = %+v; want b then c", got)
		}
	})

	t.Run("InvalidAddedEntryIsRefusedAndTheRestLands", func(t *testing.T) {
		t.Parallel()
		empty := replayEntry("c", "  ", 3)
		changed := replayEntry("a", "A local", 1)
		result, store := applyReplay(t, Store{Entries: []Entry{a, b}}, storeBytes(t, a, b), storeBytes(t, a, b), storeBytes(t, changed, b, empty))
		if len(result.Refused) != 1 || result.Refused[0].Entry != "c" {
			t.Errorf("refused = %+v; want c refused", result.Refused)
		}
		if _, held := store.Get("c"); held {
			t.Error("the refused entry was added")
		}
		if got, _ := store.Get("a"); got.Text != "A local" {
			t.Errorf("a.Text = %q; want the rest of the commit applied", got.Text)
		}
	})

	t.Run("CommitWithNoEntryChangeWritesNoStoreAndIsEmptyOnceTheOverviewStands", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		request := fabriclayout.ReplayRequest{
			Dir:   dir,
			Files: []fabriclayout.ReplayFile{{Path: FileName, Base: storeBytes(t, a), Before: storeBytes(t, a), After: storeBytes(t, a)}},
		}
		for _, wantEmpty := range []bool{false, true} {
			result, err := Replayer{}.Apply(request)
			if err != nil || result.Empty != wantEmpty {
				t.Fatalf("Apply() = %+v, %v; want Empty %v", result, err, wantEmpty)
			}
		}
		if got := loadStore(t, dir); len(got.Entries) != 0 {
			t.Errorf("store after an empty replay = %+v; want it unwritten", got)
		}
	})

	t.Run("AppliedChangeRendersTheOverviewFromWhatOriginHolds", func(t *testing.T) {
		t.Parallel()
		c := replayEntry("c", "C", 3)
		dir := seedOrigin(t, Store{Entries: []Entry{a, b}})
		result, err := Replayer{}.Apply(fabriclayout.ReplayRequest{
			Dir:   dir,
			Files: []fabriclayout.ReplayFile{{Path: FileName, Base: storeBytes(t, a, b), Before: storeBytes(t, a, b), After: storeBytes(t, a, b, c)}},
		})
		if err != nil || result.Empty {
			t.Fatalf("Apply() = %+v, %v; want a non-empty result", result, err)
		}
		data, err := os.ReadFile(filepath.Join(dir, OverviewFileName))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), "| **repo** | `c` |") {
			t.Errorf("%s = %q; want it to name the entry the commit added", OverviewFileName, data)
		}

		// Kept pages stand while the store takes the change.
		kept := Replayer{KeepsPages: func(boltDir string) bool { return boltDir == dir }}
		d := replayEntry("d", "D", 4)
		result, err = kept.Apply(fabriclayout.ReplayRequest{
			Dir:   dir,
			Files: []fabriclayout.ReplayFile{{Path: FileName, Base: storeBytes(t, a, b, c), Before: storeBytes(t, a, b, c), After: storeBytes(t, a, b, c, d)}},
		})
		if _, held := loadStore(t, dir).Get("d"); err != nil || result.Empty || !held {
			t.Fatalf("Apply() keeping the pages = %+v, %v, d held %v; want the entry added", result, err, held)
		}
		if after, err := os.ReadFile(filepath.Join(dir, OverviewFileName)); err != nil || !bytes.Equal(after, data) {
			t.Errorf("%s = %q, %v; want it as it stood, %q", OverviewFileName, after, err, data)
		}
	})

	t.Run("CommitsOwnOverviewNeverLands", func(t *testing.T) {
		t.Parallel()
		c := replayEntry("c", "C", 3)
		dir := seedOrigin(t, Store{Entries: []Entry{a, b}})
		stale := []byte("stale overview\n")
		_, err := Replayer{}.Apply(fabriclayout.ReplayRequest{
			Dir: dir,
			Files: []fabriclayout.ReplayFile{
				{Path: FileName, Base: storeBytes(t, a, b), Before: storeBytes(t, a, b), After: storeBytes(t, a, b, c)},
				{Path: OverviewFileName, Base: stale, Before: stale, After: []byte("local overview\n")},
			},
		})
		if err != nil {
			t.Fatalf("Apply() = %v", err)
		}
		got, err := os.ReadFile(filepath.Join(dir, OverviewFileName))
		if err != nil {
			t.Fatal(err)
		}
		want := t.TempDir()
		saveStore(t, want, Store{Entries: []Entry{a, b, c}})
		if _, err := RenderOverview(want); err != nil {
			t.Fatalf("RenderOverview() = %v", err)
		}
		wantText, err := os.ReadFile(filepath.Join(want, OverviewFileName))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(wantText) {
			t.Errorf("%s = %q; want the overview rendered from origin's merged store, %q", OverviewFileName, got, wantText)
		}
	})

	t.Run("ChangeToAnEntryOriginNoLongerHoldsIsLost", func(t *testing.T) {
		t.Parallel()
		changed := replayEntry("a", "A local", 1)
		result, store := applyReplay(t, Store{Entries: []Entry{b}}, storeBytes(t, a, b), storeBytes(t, a, b), storeBytes(t, changed, b))
		if _, held := store.Get("a"); held || len(result.Lost) != 1 || result.Lost[0].Entry != "a" {
			t.Errorf("result = %+v, store = %+v; want a reported lost and not added back", result, store)
		}
	})

	t.Run("RemovalOfAnEntryOriginChangedIsLostAndTheEntryKept", func(t *testing.T) {
		t.Parallel()
		originChanged := replayEntry("a", "A origin", 1)
		result, store := applyReplay(t, Store{Entries: []Entry{originChanged, b}}, storeBytes(t, a, b), storeBytes(t, a, b), storeBytes(t, b))
		if got, held := store.Get("a"); !held || got.Text != "A origin" || len(result.Lost) != 1 {
			t.Errorf("result = %+v, store = %+v; want the removal lost and a kept as origin holds it", result, store)
		}
	})

	t.Run("EntryAddedOnBothSidesReportsEachDifferingFieldLost", func(t *testing.T) {
		t.Parallel()
		local, origin := replayEntry("c", "local text", 3), replayEntry("c", "origin text", 3)
		result, store := applyReplay(t, Store{Entries: []Entry{origin}}, storeBytes(t), storeBytes(t), storeBytes(t, local))
		if got, _ := store.Get("c"); got.Text != "origin text" {
			t.Errorf("c.Text = %q; want origin's", got.Text)
		}
		if len(result.Lost) != 1 || result.Lost[0].Field != "text" || !result.Empty {
			t.Errorf("lost = %+v; want only the text field lost", result.Lost)
		}
	})
}

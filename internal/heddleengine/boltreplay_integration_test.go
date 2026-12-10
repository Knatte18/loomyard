// boltreplay_integration_test.go drives a Bolt pull whose local heddle.json commits are re-applied by entry.
// Its hubs are hubforge hubs, and the other machine writes on the hub's records origin.

package heddleengine_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// storeOf is a heddle store holding an entry per slug of texts, in slug order.
func storeOf(texts map[string]string) heddleengine.Store {
	var slugs []string
	for slug := range texts {
		slugs = append(slugs, slug)
	}
	slices.Sort(slugs)
	var store heddleengine.Store
	for order, slug := range slugs {
		store.Entries = append(store.Entries, heddleengine.Entry{Slug: slug, Text: texts[slug], Order: order, Targets: []string{"claude-file"}})
	}
	return store
}

// commitStore saves a store of texts in the Bolt checkout dir and commits it, returning the commit.
func commitStore(t *testing.T, dir string, texts map[string]string, message string) string {
	t.Helper()
	if err := heddleengine.Save(dir, storeOf(texts)); err != nil {
		t.Fatalf("save heddle.json: %v", err)
	}
	gitkit.Git(t, dir, "add", "--", heddleengine.FileName)
	gitkit.Git(t, dir, "commit", "--message", message)
	return gitkit.RevParse(t, dir, "HEAD")
}

// storeTexts reads the heddle.json in dir as a slug to text map.
func storeTexts(t *testing.T, dir string) map[string]string {
	t.Helper()
	store, err := heddleengine.Load(dir)
	if err != nil {
		t.Fatalf("load heddle.json: %v", err)
	}
	texts := map[string]string{}
	for _, entry := range store.Entries {
		texts[entry.Slug] = entry.Text
	}
	return texts
}

// originStoreCommit commits a store of texts and the Bolt files rendered from it on origin's board branch.
// It works from a clone of its own, as a heddle write on another machine does.
// It returns the new tip.
func originStoreCommit(t *testing.T, hub *hubforge.Hub, texts map[string]string) string {
	t.Helper()
	branch := gitkit.CurrentBranch(t, hub.BoardDir())
	clone := filepath.Join(t.TempDir(), "bolt-clone")
	gitkit.Git(t, filepath.Dir(clone), "clone", "--branch", branch, hub.RecordsBare, clone)
	if err := heddleengine.Save(clone, storeOf(texts)); err != nil {
		t.Fatalf("save heddle.json: %v", err)
	}
	for _, file := range heddleengine.BoltFiles() {
		if _, err := file.Render(clone); err != nil {
			t.Fatalf("render %s: %v", file.Name, err)
		}
	}
	gitkit.Git(t, clone, "add", "--all")
	gitkit.Git(t, clone, "commit", "--message", "heddle write on origin")
	gitkit.Git(t, clone, "push", "origin", branch)
	return gitkit.RevParse(t, clone, "HEAD")
}

// TestBoltReplayOfHeddleEntries pins what heddle's replayer makes a Bolt pull do with local heddle.json commits.
// It is not parallel: one of its subtests captures the process logger.
func TestBoltReplayOfHeddleEntries(t *testing.T) {
	tiergate.Require(t, 1)
	// A replay by entry reads the run ledger, which is the board's.
	boardkit.InstallReplay(t)
	t.Cleanup(fabricengine.RegisterBoltReplayer(heddleengine.Replayer{}))

	// sharedBase is a hub whose two sides share a store of texts.
	sharedBase := func(t *testing.T, texts map[string]string) *hubforge.Hub {
		t.Helper()
		hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		commitStore(t, hub.BoardDir(), texts, "base store")
		gitkit.Git(t, hub.BoardDir(), "push", "origin", gitkit.CurrentBranch(t, hub.BoardDir()))
		return hub
	}

	t.Run("EntriesChangedOnEachSideReplayByEntryWithNoConflict", func(t *testing.T) {
		t.Parallel()
		hub := sharedBase(t, map[string]string{"x": "X", "y": "Y"})
		board := hub.BoardDir()
		commitStore(t, board, map[string]string{"x": "X local", "y": "Y"}, "edit x")
		upstream := originStoreCommit(t, hub, map[string]string{"x": "X", "y": "Y origin"})

		pullBolt(t, hub)

		if !gitkit.IsAncestor(t, board, upstream, "HEAD") {
			t.Errorf("upstream %s is not under HEAD", upstream)
		}
		if got := storeTexts(t, board); got["x"] != "X local" || got["y"] != "Y origin" {
			t.Errorf("heddle texts = %v; want both changes on the tip", got)
		}
		if got := gitkit.Git(t, board, "tag", "--list", "set-aside/*"); got != "" {
			t.Errorf("set-aside tags = %q; want none", got)
		}
		if status := gitkit.GitStatusPorcelain(t, board); strings.TrimSpace(status) != "" {
			t.Errorf("board status = %q; want a clean tree", status)
		}
	})

	t.Run("AFieldChangedOnBothSidesKeepsOriginsValueAndTagsTheOriginalUnderTheReplayer", func(t *testing.T) {
		// Not parallel: it captures the process logger.
		logs := logcapture.Capture(t)
		hub := sharedBase(t, map[string]string{"x": "X"})
		board := hub.BoardDir()
		local := commitStore(t, board, map[string]string{"x": "X local"}, "edit x locally")
		upstream := originStoreCommit(t, hub, map[string]string{"x": "X origin"})

		pullBolt(t, hub)

		for _, want := range []string{"entry=x", "field=text"} {
			if !strings.Contains(logs.String(), want) {
				t.Errorf("pull log = %q; want the lost finding to name %s", logs.String(), want)
			}
		}
		if got, want := gitkit.Git(t, board, "tag", "--list", "set-aside/*"), "set-aside/replayer/heddle/"+local[:12]; got != want {
			t.Errorf("set-aside tags = %q; want %q", got, want)
		}
		if got := storeTexts(t, board); got["x"] != "X origin" {
			t.Errorf("heddle texts = %v; want origin's text", got)
		}
		if got := gitkit.RevParse(t, board, "HEAD"); got != upstream {
			t.Errorf("HEAD = %s; want upstream %s, since nothing of the commit survived", got, upstream)
		}
		if _, err := os.Stat(filepath.Join(board, heddleengine.OverviewFileName)); err != nil {
			t.Errorf("origin's overview is missing after the pull: %v", err)
		}
	})
}

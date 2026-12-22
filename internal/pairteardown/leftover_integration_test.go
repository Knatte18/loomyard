//go:build !windows

// leftover_integration_test.go drives the refusals of RemoveOrphanPair and RemoveBenchPairs over hub pairs.
// The orphan steps each take a copy of the primed pair hub and give its pair more local work.
// The bench test is one flow over a hub that holds a pair for each of its steps, so the steps run one after another.
// Its steps pin the archive-then-remove order and the checks that run first.

package pairteardown_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// requirePairStanding fails the test unless the code worktree and the records sibling of slug are both on disk.
func requirePairStanding(t *testing.T, h *hubforge.Hub, slug string) {
	t.Helper()

	for _, path := range []string{h.PairCodeWorktree(slug), h.PairRecordsSibling(slug)} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("stat %s error = %v; want the pair standing", path, err)
		}
	}
}

// refuseCodePushesNaming installs a pre-receive hook on the code origin that refuses every ref whose name holds part.
// An empty part refuses every push.
func refuseCodePushesNaming(t *testing.T, h *hubforge.Hub, part string) {
	t.Helper()

	hook := filepath.Join(h.CodeBare, "hooks", "pre-receive")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatalf("create the hooks directory: %v", err)
	}
	script := "#!/bin/sh\nwhile read old new ref; do\n  case \"$ref\" in *" + part + "*) exit 1 ;; esac\ndone\n"
	if err := os.WriteFile(hook, []byte(script), 0o755); err != nil {
		t.Fatalf("write the pre-receive hook: %v", err)
	}
}

// TestRemoveOrphanPair drives the refusals of RemoveOrphanPair over an orphan pair, each step over a hub copy of its own.
// The pair holds commits origin lacks on both sides and an uncommitted file.
func TestRemoveOrphanPair(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = hubforge.TemplatePairSlug
	// requireRefused fails the test unless the removal of slug errs with wantErr and leaves the pair standing, untagged.
	requireRefused := func(t *testing.T, h *hubforge.Hub, wantErr string) {
		t.Helper()
		_, err := pairteardown.RemoveOrphanPair(context.Background(), h.Location, slug)
		if err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("RemoveOrphanPair() error = %v; want one containing %q", err, wantErr)
		}
		requirePairStanding(t, h, slug)
		if tags := ownerArchiveTags(t, h.CodeBare, slug); len(tags) != 0 {
			t.Errorf("owner archive tags on the code origin = %q; want none", tags)
		}
	}

	t.Run("ABoardEntryNamingThePairRefusesTheRemoval", func(t *testing.T) {
		t.Parallel()
		h := orphanHub(t)
		holdBoardEntry(t, h, slug)

		requireRefused(t, h, "a board entry names it")
	})

	t.Run("ALiveRegisteredProcessRefusesTheRemoval", func(t *testing.T) {
		t.Parallel()
		h := orphanHub(t)
		registerLiveProcess(t, h, slug)

		requireRefused(t, h, "a process registered under it lives")
	})

	t.Run("ARefusedArchiveTagPushLeavesThePairStanding", func(t *testing.T) {
		t.Parallel()
		h := orphanHub(t)
		refuseCodePushesNaming(t, h, "")

		requireRefused(t, h, "archive the tips")
	})
}

// heldNetworkContext returns a context whose network gate reads a live pause of slug, and whether a call waited there.
// The first wait lifts the pause, so the held call goes on.
func heldNetworkContext(t *testing.T, slug string) (context.Context, *bool) {
	t.Helper()
	recordPath := filepath.Join(t.TempDir(), pauserecord.RecordFileName)
	pausedAt := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	setLive := func(live ...pauserecord.Entry) {
		if _, err := pauserecord.Update(recordPath, pausedAt, func(record *pauserecord.Record) error {
			record.Live = live
			return nil
		}); err != nil {
			t.Errorf("pauserecord.Update() = %v; want nil", err)
		}
	}
	setLive(pauserecord.Entry{Scope: slug, PausedAt: pausedAt})
	held := false
	gate := pauserecord.Gate{
		Geometry: pauserecord.Geometry{RecordPath: recordPath, Slug: slug},
		PID:      os.Getpid(),
		Notify:   func(string) {},
		Sleep: func(context.Context, time.Duration) error {
			held = true
			setLive()
			return nil
		},
	}
	return pauserecord.WithGate(context.Background(), gate), &held
}

// TestRemoveBenchPairs drives RemoveBenchPairs over a hub, in a flow of two calls for one task.
// The task has bench pairs and a pair whose slug only shares the task's prefix, which both calls leave standing.
// The call that has an archive tag push refused runs last, since its hook stays on the code origin.
func TestRemoveBenchPairs(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const (
		task         = "ta"
		ended        = "ta-b1"
		kept         = "ta-b2"
		sharedPrefix = "ta-notes"
	)
	h := hubforge.CopyHub(t, plainPairShape)
	// requireRemoved fails the test unless removed holds exactly the slugs of want, in any order.
	requireRemoved := func(t *testing.T, removed, want []string) {
		t.Helper()
		slices.Sort(removed)
		if !slices.Equal(removed, want) {
			t.Errorf("RemoveBenchPairs() = %q; want %q", removed, want)
		}
	}

	t.Run("LiveAndBoardNamedPairsAreEndedOrKeptAndTheRestArchivedAndRemoved", func(t *testing.T) {
		for _, slug := range []string{ended, kept, sharedPrefix} {
			hubforge.AddPair(t, h, slug)
		}
		code := h.PairCodeWorktree(ended)
		gitkit.CommitFile(t, code, "local.txt", "local\n", "a commit origin lacks")
		if err := os.WriteFile(filepath.Join(code, "uncommitted.txt"), []byte("uncommitted\n"), 0o644); err != nil {
			t.Fatalf("write the uncommitted file: %v", err)
		}
		holdRunLockFromLiveProcess(t, h, ended)
		holdBoardEntry(t, h, kept)
		network, held := heldNetworkContext(t, task)

		removed, err := pairteardown.RemoveBenchPairs(context.Background(), network, h.Location, task)

		if err != nil {
			t.Fatalf("RemoveBenchPairs() error = %v; want nil", err)
		}
		if !*held {
			t.Error("RemoveBenchPairs() waited at no gate; want the archive's pushes held by the pause its network context's gate reads")
		}
		requireRemoved(t, removed, []string{ended})
		requirePairGone(t, h, ended)
		requirePairStanding(t, h, kept)
		requirePairStanding(t, h, sharedPrefix)
		tags := ownerArchiveTags(t, h.CodeBare, ended)
		if len(tags) != 1 {
			t.Fatalf("owner archive tags of %s on the code origin = %q; want exactly one", ended, tags)
		}
		if got := gitkit.Git(t, h.CodeBare, "show", tags[0]+":uncommitted.txt"); got != "uncommitted" {
			t.Errorf("uncommitted.txt at the archive tag = %q; want %q", got, "uncommitted")
		}
	})

	t.Run("ARefusedArchiveTagPushKeepsTheBenchPair", func(t *testing.T) {
		// The archived pair holds nothing origin lacks, so its removal pins that a pair with nothing to archive goes too.
		const (
			archived = "ta-b3"
			refused  = "ta-b4"
		)
		for _, slug := range []string{archived, refused} {
			hubforge.AddPair(t, h, slug)
		}
		gitkit.CommitFile(t, h.PairCodeWorktree(refused), "second.txt", "second\n", "a commit origin lacks")
		refuseCodePushesNaming(t, h, refused)

		removed, err := pairteardown.RemoveBenchPairs(context.Background(), context.Background(), h.Location, task)

		if err == nil || !strings.Contains(err.Error(), "archive the tips of the bench pair") {
			t.Errorf("RemoveBenchPairs() error = %v; want one containing %q", err, "archive the tips of the bench pair")
		}
		requireRemoved(t, removed, []string{archived})
		requirePairGone(t, h, archived)
		requirePairStanding(t, h, refused)
		requirePairStanding(t, h, kept)
		requirePairStanding(t, h, sharedPrefix)
	})
}

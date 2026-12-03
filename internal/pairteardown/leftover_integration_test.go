//go:build !windows

// leftover_integration_test.go drives RemoveOrphanPair, RemoveReviewPair and RemoveBenchPairs over hub pairs.
// Each test is one flow over a hub that holds a pair for each of its steps, so the steps run one after another.
// Its steps pin the archive-then-remove order and the checks that run first.

package pairteardown_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/prreview"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shedrun"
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

// requirePairGone fails the test unless neither the code worktree nor the records sibling of slug is on disk.
func requirePairGone(t *testing.T, h *hubforge.Hub, slug string) {
	t.Helper()

	for _, path := range []string{h.PairCodeWorktree(slug), h.PairRecordsSibling(slug)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("stat %s error = %v; want the pair gone", path, err)
		}
	}
}

// ownerArchiveTags returns the owner archive tags of slug on the bare repository bare.
func ownerArchiveTags(t *testing.T, bare, slug string) []string {
	t.Helper()

	return strings.Fields(gitkit.Git(t, bare, "tag", "--list", fabriclayout.OwnerArchiveTagPrefix+slug+"/*"))
}

// addPairWithLocalWork adds the pair slug to h with a local commit origin lacks and an uncommitted file.
func addPairWithLocalWork(t *testing.T, h *hubforge.Hub, slug string) {
	t.Helper()

	hubforge.AddPair(t, h, slug)
	code := h.PairCodeWorktree(slug)
	gitkit.CommitFile(t, code, "local.txt", "local\n", "a commit origin lacks")
	if err := os.WriteFile(filepath.Join(code, "uncommitted.txt"), []byte("uncommitted\n"), 0o644); err != nil {
		t.Fatalf("write the uncommitted file: %v", err)
	}
}

// registerLiveProcess starts a sleeping process and registers it under slug in the hub's process registry.
// The process inherits the open files in inherited.
// The process group is killed when the test ends.
func registerLiveProcess(t *testing.T, h *hubforge.Hub, slug string, inherited ...*os.File) {
	t.Helper()

	sleeper := exec.Command("sleep", "300")
	sleeper.ExtraFiles = inherited
	sleeper.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := sleeper.Start(); err != nil {
		t.Fatalf("start the sleeping process: %v", err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-sleeper.Process.Pid, syscall.SIGKILL)
		_ = sleeper.Wait()
	})
	record := runproc.ChildRecord(sleeper.Process.Pid, runproc.RoleBatten, []string{"sleep", "300"})
	if err := runproc.Register(fabriclayout.RunProcDir(h.Path), slug, record); err != nil {
		t.Fatalf("register the sleeping process: %v", err)
	}
}

// holdRunLockFromLiveProcess takes the run lock of the pair slug.
// It leaves the lock held by a registered sleeping process alone.
func holdRunLockFromLiveProcess(t *testing.T, h *hubforge.Hub, slug string) {
	t.Helper()

	pair, err := lymcwd.NamedWorktree(h.Path, slug)
	if err != nil {
		t.Fatalf("locate the pair %s: %v", slug, err)
	}
	lockPath := shedrun.RunLock(pair, shedrun.SelfRunID)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatalf("create the run lock's directory: %v", err)
	}
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatalf("open the run lock: %v", err)
	}
	// The flock belongs to the open file, so it stays with the child that inherits it once this handle is closed.
	defer file.Close()
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatalf("take the run lock: %v", err)
	}
	registerLiveProcess(t, h, slug, file)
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

// TestRemoveOrphanPair drives RemoveOrphanPair over orphan pairs, one pair for each step of a flow over one hub.
// Each pair holds a local commit origin lacks and an uncommitted file.
// The step that has the archive tag push refused runs last, since its hook stays on the code origin.
func TestRemoveOrphanPair(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	// requireRefused fails the test unless slug's removal errs with wantErr and leaves the pair standing, untagged.
	requireRefused := func(t *testing.T, slug, wantErr string) {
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

	t.Run("AnOrphanPairIsArchivedAndRemoved", func(t *testing.T) {
		const slug = "orphan-run"
		addPairWithLocalWork(t, h, slug)

		if _, err := pairteardown.RemoveOrphanPair(context.Background(), h.Location, slug); err != nil {
			t.Fatalf("RemoveOrphanPair() error = %v; want nil", err)
		}

		requirePairGone(t, h, slug)
		tags := ownerArchiveTags(t, h.CodeBare, slug)
		if len(tags) != 1 {
			t.Fatalf("owner archive tags on the code origin = %q; want exactly one", tags)
		}
		for file, want := range map[string]string{"uncommitted.txt": "uncommitted", "local.txt": "local"} {
			if got := gitkit.Git(t, h.CodeBare, "show", tags[0]+":"+file); got != want {
				t.Errorf("%s at the archive tag = %q; want %q", file, got, want)
			}
		}
	})

	t.Run("ABoardEntryNamingThePairRefusesTheRemoval", func(t *testing.T) {
		const slug = "orphan-board"
		addPairWithLocalWork(t, h, slug)
		holdBoardEntry(t, h, slug)

		requireRefused(t, slug, "a board entry names it")
	})

	t.Run("ABattenRunDirectoryNamingThePairRefusesTheRemoval", func(t *testing.T) {
		const slug = "orphan-rundir"
		addPairWithLocalWork(t, h, slug)
		if err := os.MkdirAll(shedrun.RunDir(h.Location, slug), 0o755); err != nil {
			t.Fatalf("create the batten run directory: %v", err)
		}

		requireRefused(t, slug, "a batten run directory names it")
	})

	t.Run("ALiveRegisteredProcessRefusesTheRemoval", func(t *testing.T) {
		const slug = "orphan-live"
		addPairWithLocalWork(t, h, slug)
		registerLiveProcess(t, h, slug)

		requireRefused(t, slug, "a process registered under it lives")
	})

	t.Run("ARefusedArchiveTagPushLeavesThePairStanding", func(t *testing.T) {
		const slug = "orphan-refused"
		addPairWithLocalWork(t, h, slug)
		refuseCodePushesNaming(t, h, "")

		requireRefused(t, slug, "archive the tips")
	})
}

// TestRemoveReviewPair drives both removals of a review pair, one pair for each step of a flow over one hub.
// Neither removal pushes a branch or an archive tag to origin.
// RemoveReviewPair also refuses a pair the record does not name.
// The steps run one after another, since each compares the origins' refs from before its removal.
func TestRemoveReviewPair(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	tests := []struct {
		name     string
		slug     string
		recorded bool
		remove   func(slug string) error
		// wantErr is a substring of the expected error, empty when the removal succeeds.
		wantErr string
	}{
		{
			name:     "RemoveReviewPairRemovesARecordedPairLocally",
			slug:     "pr-7",
			recorded: true,
			remove: func(slug string) error {
				_, err := pairteardown.RemoveReviewPair(context.Background(), h.Location, slug, false)
				return err
			},
		},
		{
			name:     "RemoveOrphanPairRemovesARecordedPairLocally",
			slug:     "pr-8",
			recorded: true,
			remove: func(slug string) error {
				_, err := pairteardown.RemoveOrphanPair(context.Background(), h.Location, slug)
				return err
			},
		},
		{
			name: "RemoveReviewPairRefusesAPairTheRecordDoesNotName",
			slug: "pr-9",
			remove: func(slug string) error {
				_, err := pairteardown.RemoveReviewPair(context.Background(), h.Location, slug, false)
				return err
			},
			wantErr: "no review pair",
		},
	}
	for number, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hubforge.AddPair(t, h, tt.slug)
			gitkit.CommitFile(t, h.PairCodeWorktree(tt.slug), "local.txt", "local\n", "a commit origin lacks")
			if tt.recorded {
				pair := prreview.Pair{Number: 7 + number, Branch: "feature/colleague-" + tt.slug}
				if err := prreview.RecordPair(h.Location, tt.slug, pair); err != nil {
					t.Fatalf("RecordPair() error = %v", err)
				}
			}
			codeBefore := gitkit.Git(t, h.CodeBare, "for-each-ref")
			recordsBefore := gitkit.Git(t, h.RecordsBare, "for-each-ref")

			err := tt.remove(tt.slug)

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("removal error = %v; want one containing %q", err, tt.wantErr)
				}
				requirePairStanding(t, h, tt.slug)
				return
			}
			if err != nil {
				t.Fatalf("removal error = %v; want nil", err)
			}
			requirePairGone(t, h, tt.slug)
			if got := gitkit.Git(t, h.CodeBare, "for-each-ref"); got != codeBefore {
				t.Errorf("the code origin's refs after the removal = %q; want them as before, %q", got, codeBefore)
			}
			if got := gitkit.Git(t, h.RecordsBare, "for-each-ref"); got != recordsBefore {
				t.Errorf("the records origin's refs after the removal = %q; want them as before, %q", got, recordsBefore)
			}
		})
	}
}

// TestRemoveBenchPairs drives RemoveBenchPairs over a hub, in a flow of two calls for two tasks.
// Each task has its own bench pairs and a pair whose slug only shares the task's prefix.
// The call that has an archive tag push refused runs last, since its hook stays on the code origin.
func TestRemoveBenchPairs(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	// requireRemoved fails the test unless removed holds exactly the slugs of want, in any order.
	requireRemoved := func(t *testing.T, removed, want []string) {
		t.Helper()
		slices.Sort(removed)
		if !slices.Equal(removed, want) {
			t.Errorf("RemoveBenchPairs() = %q; want %q", removed, want)
		}
	}

	t.Run("LiveAndBoardNamedPairsAreEndedOrKeptAndTheRestArchivedAndRemoved", func(t *testing.T) {
		const (
			task         = "ta"
			ended        = "ta-b1"
			kept         = "ta-b2"
			clean        = "ta-b3"
			sharedPrefix = "ta-notes"
		)
		for _, slug := range []string{ended, kept, clean, sharedPrefix} {
			hubforge.AddPair(t, h, slug)
		}
		code := h.PairCodeWorktree(ended)
		gitkit.CommitFile(t, code, "local.txt", "local\n", "a commit origin lacks")
		if err := os.WriteFile(filepath.Join(code, "uncommitted.txt"), []byte("uncommitted\n"), 0o644); err != nil {
			t.Fatalf("write the uncommitted file: %v", err)
		}
		holdRunLockFromLiveProcess(t, h, ended)
		holdBoardEntry(t, h, kept)

		removed, err := pairteardown.RemoveBenchPairs(context.Background(), h.Location, task)

		if err != nil {
			t.Fatalf("RemoveBenchPairs() error = %v; want nil", err)
		}
		requireRemoved(t, removed, []string{ended, clean})
		requirePairGone(t, h, ended)
		requirePairGone(t, h, clean)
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
		const (
			task         = "tb"
			archived     = "tb-b1"
			refused      = "tb-b2"
			sharedPrefix = "tb-notes"
		)
		addPairWithLocalWork(t, h, archived)
		for _, slug := range []string{refused, sharedPrefix} {
			hubforge.AddPair(t, h, slug)
		}
		gitkit.CommitFile(t, h.PairCodeWorktree(refused), "second.txt", "second\n", "a commit origin lacks")
		refuseCodePushesNaming(t, h, refused)

		removed, err := pairteardown.RemoveBenchPairs(context.Background(), h.Location, task)

		if err == nil || !strings.Contains(err.Error(), "archive the tips of the bench pair") {
			t.Errorf("RemoveBenchPairs() error = %v; want one containing %q", err, "archive the tips of the bench pair")
		}
		requireRemoved(t, removed, []string{archived})
		requirePairGone(t, h, archived)
		requirePairStanding(t, h, refused)
		requirePairStanding(t, h, sharedPrefix)
	})
}

// statuspushed_integration_test.go covers Board.SetStatusPushed against a real board repository and a bare origin.
// It also covers the board writes BOARD_SKIP_GIT and BOARD_SKIP_PUSH cut short,
// and a done mark written after other writes, with origin moved meanwhile.
// It reuses the owner write's fixture, whose Bolt checkout sits beside the hub's records repository.

package boardengine

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// statusSlug is the fixture's entry whose status the tests write.
const statusSlug = "alpha"

// openStatusBoard opens the fixture's board under its own config and the skip variables of the environment.
// backoffSleep records the push's backoff delays; nil sleeps.
func openStatusBoard(t *testing.T, f *ownerFixture, backoffSleep func(time.Duration)) *Board {
	t.Helper()
	cfg, err := LoadConfig(configengine.Dirs{Board: f.boardDir}, "board")
	if err != nil {
		t.Fatalf("load the board config: %v", err)
	}
	cfg.Path = f.boardDir
	cfg.BackoffSleep = backoffSleep
	return New(ApplySkipEnv(cfg))
}

// originStatus returns the status origin's board.json records for statusSlug, "" for none.
func originStatus(t *testing.T, f *ownerFixture) string {
	t.Helper()
	tasks, err := ParseBoardTasks([]byte(gitkit.Git(t, f.bare, "show", "main:board.json")))
	if err != nil {
		t.Fatalf("parse origin board.json: %v", err)
	}
	i := slices.IndexFunc(tasks, func(task Task) bool { return task.Slug == statusSlug })
	if i < 0 {
		t.Fatalf("origin board.json holds no entry %q among %d entries", statusSlug, len(tasks))
	}
	return statusText(tasks[i].Status)
}

// localStatus returns the status board records for statusSlug, "" for none.
func localStatus(t *testing.T, board *Board) string {
	t.Helper()
	task, found, err := board.GetTask(statusSlug)
	if err != nil || !found {
		t.Fatalf("GetTask(%q) = found %v, error %v; want the entry", statusSlug, found, err)
	}
	return statusText(task.Status)
}

// TestBoard_SetStatusPushed asserts the status is on origin once the call returns.
// The detached sync, a no-op in a test binary, never makes that true.
// An unreachable push keeps the commit local and returns ErrOwnerOriginUnreachable.
func TestBoard_SetStatusPushed(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	done := StatusDone
	rows := []struct {
		name string
		// setup runs after the fixture is built and before the write.
		setup   func(t *testing.T, f *ownerFixture)
		wantErr error
		// wantOriginStatus is the status origin holds afterwards.
		wantOriginStatus string
		// wantBackoff is the delays the push waits out between its attempts.
		wantBackoff []time.Duration
	}{
		{
			name:             "PushesBeforeItReturns",
			setup:            func(*testing.T, *ownerFixture) {},
			wantOriginStatus: StatusDone,
		},
		{
			name: "UnreachablePushKeepsTheCommitLocal",
			setup: func(t *testing.T, f *ownerFixture) {
				gitkit.AllowHTTPTransport(t, f.boardDir)
				gitkit.Git(t, f.boardDir, "remote", "set-url", "--push", "origin", unreachableOrigin)
			},
			wantErr:     ErrOwnerOriginUnreachable,
			wantBackoff: []time.Duration{time.Second, 2 * time.Second, 4 * time.Second},
		},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newOwnerFixture(t, "neve")
			tt.setup(t, f)
			var delays []time.Duration
			board := openStatusBoard(t, f, func(delay time.Duration) { delays = append(delays, delay) })

			err := board.SetStatusPushed(statusSlug, &done)

			if !slices.Equal(delays, tt.wantBackoff) {
				t.Errorf("SetStatusPushed() backoff delays = %v; want %v", delays, tt.wantBackoff)
			}
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("SetStatusPushed() error = %v; want %v", err, tt.wantErr)
			}
			if got := originStatus(t, f); got != tt.wantOriginStatus {
				t.Errorf("origin status of %s = %q; want %q", statusSlug, got, tt.wantOriginStatus)
			}
			if got := localStatus(t, board); got != StatusDone {
				t.Errorf("local status of %s = %q; want %q", statusSlug, got, StatusDone)
			}
			if head := gitkit.RevParse(t, f.boardDir, "HEAD"); head == f.seedHead {
				t.Errorf("local head = %s; want the status commit on top of the seed", head)
			}
		})
	}
}

// uncommittedBoardFiles returns the board's own files in the checkout at dir that hold an uncommitted change.
func uncommittedBoardFiles(t *testing.T, dir string) []string {
	t.Helper()
	changed := strings.Fields(gitkit.Git(t, dir, "diff", "--name-only", "HEAD"))
	changed = append(changed, strings.Fields(gitkit.Git(t, dir, "ls-files", "--others", "--exclude-standard"))...)
	return slices.DeleteFunc(changed, func(path string) bool { return !(FabricReplay{}).Claims(path) })
}

// TestBoard_DoneMarkLandsAfterEarlierWritesOnAMovedOrigin asserts a done mark reaches origin after origin moved.
// It does so whatever board files the writes before it left, and the board is left with none of its files uncommitted.
// A run status write commits the files it saved and rendered.
// A board.json left uncommitted, as by a write that ended before its commit, is committed by the done mark's pull.
func TestBoard_DoneMarkLandsAfterEarlierWritesOnAMovedOrigin(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	installReplayers()

	rows := []struct {
		name string
		// before writes the board ahead of the done mark.
		before func(t *testing.T, f *ownerFixture, board *Board)
	}{
		{
			name: "AfterARunStatusWrite",
			before: func(t *testing.T, f *ownerFixture, board *Board) {
				if err := board.SetRunStatus(statusSlug, RunStatus("running", "Darn-Write")); err != nil {
					t.Fatalf("SetRunStatus() error = %v", err)
				}
				if left := uncommittedBoardFiles(t, f.boardDir); len(left) > 0 {
					t.Errorf("board files left uncommitted after SetRunStatus = %v; want none", left)
				}
				subjects := strings.Split(gitkit.Git(t, f.boardDir, "log", "--format=%s", f.seedHead+"..HEAD"), "\n")
				if !slices.Contains(subjects, boardWriteCommitMessage) {
					t.Errorf("commit subjects after SetRunStatus = %q; want one %q", subjects, boardWriteCommitMessage)
				}
			},
		},
		{
			name: "AfterAWriteLeftBoardJSONUncommitted",
			before: func(t *testing.T, f *ownerFixture, _ *Board) {
				store := NewStore(f.boardDir)
				if err := store.Load(); err != nil {
					t.Fatalf("load the board: %v", err)
				}
				if _, err := store.UpsertTask(map[string]any{"slug": "beta", "title": "Beta retitled"}); err != nil {
					t.Fatalf("retitle beta: %v", err)
				}
				if err := store.Save(); err != nil {
					t.Fatalf("save the board: %v", err)
				}
			},
		},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newOwnerFixture(t, "neve")
			board := openStatusBoard(t, f, nil)
			tt.before(t, f, board)
			f.pushFromOther(t, func(store *Store) {
				if _, err := store.UpsertTask(map[string]any{"slug": "grouping", "title": "Grouping retitled"}); err != nil {
					t.Fatalf("retitle grouping on the second clone: %v", err)
				}
			})
			done := StatusDone

			if err := board.SetStatusPushed(statusSlug, &done); err != nil {
				t.Fatalf("SetStatusPushed() error = %v; want nil", err)
			}

			if got := originStatus(t, f); got != StatusDone {
				t.Errorf("origin status of %s = %q; want %q", statusSlug, got, StatusDone)
			}
			if left := uncommittedBoardFiles(t, f.boardDir); len(left) > 0 {
				t.Errorf("board files left uncommitted = %v; want none", left)
			}
		})
	}
}

// TestBoardWrites_UnderTheSkipVariables runs an owner write under BOARD_SKIP_GIT.
// It then runs a status write under BOARD_SKIP_PUSH on the same board.
// The first writes board.json with no commit and the second commits without pushing; both leave origin at the seed.
//
// Not parallel: each step sets the environment, which a parallel ancestor forbids.
func TestBoardWrites_UnderTheSkipVariables(t *testing.T) {
	tiergate.Require(t, 1)
	f := newOwnerFixture(t, "neve")

	t.Run("SkipGitWritesTheOwnerWithNoCommit", func(t *testing.T) {
		t.Setenv("BOARD_SKIP_GIT", "1")

		got, err := SetOwners(f.boardDir, OwnerRequest{Machine: "neve", Slugs: []string{"beamer"}, Sleep: failOnSleep(t)})
		if err != nil {
			t.Fatalf("SetOwners() error = %v; want nil", err)
		}
		if !slices.Equal(got.Recorded, []string{"beamer"}) {
			t.Errorf("SetOwners() Recorded = %v; want [beamer]", got.Recorded)
		}
		owners, err := ReadOwners(f.boardDir)
		if err != nil {
			t.Fatalf("ReadOwners() error = %v", err)
		}
		if owners.Entries["beamer"].Owner != "neve" {
			t.Errorf("local owner of beamer = %q; want neve", owners.Entries["beamer"].Owner)
		}
		if head := gitkit.RevParse(t, f.boardDir, "HEAD"); head != f.seedHead {
			t.Errorf("local head = %s; want the seed %s, since BOARD_SKIP_GIT commits nothing", head, f.seedHead)
		}
	})

	t.Run("SkipPushCommitsTheStatusOnly", func(t *testing.T) {
		t.Setenv("BOARD_SKIP_PUSH", "1")
		board := openStatusBoard(t, f, nil)
		done := StatusDone

		if err := board.SetStatusPushed(statusSlug, &done); err != nil {
			t.Fatalf("SetStatusPushed() error = %v; want nil", err)
		}

		if got := originStatus(t, f); got != "" {
			t.Errorf("origin status of %s = %q; want none, since BOARD_SKIP_PUSH pushes nothing", statusSlug, got)
		}
		if got := localStatus(t, board); got != StatusDone {
			t.Errorf("local status of %s = %q; want %q", statusSlug, got, StatusDone)
		}
		if head := gitkit.RevParse(t, f.boardDir, "HEAD"); head == f.seedHead {
			t.Errorf("local head = %s; want the status commit on top of the seed", head)
		}
	})
}

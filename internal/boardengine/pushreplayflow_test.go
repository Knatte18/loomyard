// pushreplayflow_test.go drives the board's pushes and the replays they rest on:
// a status written and pushed, a rejected or parked push, and a Bolt pull of a board both machines moved.
// Its table holds the status writes; the pair-push and Bolt-pull rows it runs are functions of other files.

package boardengine_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestPushReplayFlow runs the status, pair and Bolt pushes and pulls against an origin another machine writes.
// How a replay merges entries is tested over in-memory boards.
//
// Not parallel: its last rows replace the process-wide board replayer and logger and set the environment.
func TestPushReplayFlow(t *testing.T) {
	tiergate.Require(t, 1)

	const slug = "alpha"
	// statusBoard is one row's board of a writerHub copy, with the reads of its own and origin's status of slug.
	// The board is opened under its own config and the skip variables of the environment.
	// Its push backoff delays are appended to delays.
	statusBoard := func(t *testing.T, delays *[]time.Duration) (h *hubforge.Hub, board *boardengine.Board, local, origin func() string) {
		t.Helper()
		h = hubforge.CopyRegistered(t, &writerHub)
		boardkit.InstallReplay(t)
		dir := h.BoardDir()
		cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: dir}, "board")
		if err != nil {
			t.Fatalf("load the board config: %v", err)
		}
		cfg.Path = dir
		cfg.BackoffSleep = func(delay time.Duration) { *delays = append(*delays, delay) }
		board = boardengine.New(boardengine.ApplySkipEnv(cfg))
		branch := gitkit.CurrentBranch(t, dir)
		statusOf := func(task boardengine.Task) string {
			if task.Status == nil {
				return ""
			}
			return *task.Status
		}
		local = func() string {
			t.Helper()
			return statusOf(mustGetEntry(t, board, slug))
		}
		origin = func() string {
			t.Helper()
			tasks, err := boardengine.ParseBoardTasks([]byte(gitkit.Git(t, h.RecordsBare, "show", branch+":"+boardengine.BoardFileRel())))
			if err != nil {
				t.Fatalf("parse origin's board: %v", err)
			}
			i := slices.IndexFunc(tasks, func(task boardengine.Task) bool { return task.Slug == slug })
			if i < 0 {
				t.Fatalf("origin's board holds no entry %q among %d entries", slug, len(tasks))
			}
			return statusOf(tasks[i])
		}
		return h, board, local, origin
	}
	// uncommitted returns the board's own files in the checkout at dir that hold an uncommitted change.
	uncommitted := func(t *testing.T, dir string) []string {
		t.Helper()
		changed := strings.Fields(gitkit.Git(t, dir, "diff", "--name-only", "HEAD"))
		changed = append(changed, strings.Fields(gitkit.Git(t, dir, "ls-files", "--others", "--exclude-standard"))...)
		return slices.DeleteFunc(changed, func(path string) bool { return !(boardengine.FabricReplay{}).Claims(path) })
	}
	// doneMarkLands runs before over the board, moves origin, then requires the done mark on origin with no backoff.
	doneMarkLands := func(before func(t *testing.T, dir string, board *boardengine.Board)) func(t *testing.T) {
		return func(t *testing.T) {
			var delays []time.Duration
			h, board, local, origin := statusBoard(t, &delays)
			dir := h.BoardDir()
			other := t.TempDir()
			gitkit.Git(t, other, "clone", "-q", "-b", gitkit.CurrentBranch(t, dir), h.RecordsBare, ".")
			before(t, dir, board)
			otherMachineEdits(t, other, func(_ map[string]any, entry func(string) map[string]any) {
				entry("grouping")["title"] = "Grouping retitled"
			})
			done := boardengine.StatusDone

			if err := board.SetStatusPushed(t.Context(), slug, &done); err != nil {
				t.Fatalf("SetStatusPushed() error = %v; want nil", err)
			}

			if len(delays) != 0 {
				t.Errorf("SetStatusPushed() backoff delays = %v; want none", delays)
			}
			if got := origin(); got != done {
				t.Errorf("origin status of %s = %q; want %q", slug, got, done)
			}
			if got := local(); got != done {
				t.Errorf("local status of %s = %q; want %q", slug, got, done)
			}
			if left := uncommitted(t, dir); len(left) > 0 {
				t.Errorf("board files left uncommitted = %v; want none", left)
			}
		}
	}

	rows := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"AStatusPushToAnUnreachableOriginKeepsTheCommitLocal", func(t *testing.T) {
			var delays []time.Duration
			h, board, local, origin := statusBoard(t, &delays)
			dir := h.BoardDir()
			seed := gitkit.RevParse(t, dir, "HEAD")
			gitkit.AllowHTTPTransport(t, dir)
			gitkit.Git(t, dir, "remote", "set-url", "--push", "origin", deadOrigin)
			done := boardengine.StatusDone

			err := board.SetStatusPushed(t.Context(), slug, &done)

			if want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}; !slices.Equal(delays, want) {
				t.Errorf("SetStatusPushed() backoff delays = %v; want %v", delays, want)
			}
			if !errors.Is(err, boardengine.ErrOwnerOriginUnreachable) {
				t.Fatalf("SetStatusPushed() error = %v; want %v", err, boardengine.ErrOwnerOriginUnreachable)
			}
			if got := origin(); got != "" {
				t.Errorf("origin status of %s = %q; want none", slug, got)
			}
			if got := local(); got != done {
				t.Errorf("local status of %s = %q; want %q", slug, got, done)
			}
			if head := gitkit.RevParse(t, dir, "HEAD"); head == seed {
				t.Errorf("local head = %s; want the status commit on top of the seed", head)
			}
		}},
		{"ADoneMarkAfterARunStatusWriteLandsOnAMovedOrigin", doneMarkLands(func(t *testing.T, dir string, board *boardengine.Board) {
			seed := gitkit.RevParse(t, dir, "HEAD")
			if err := board.SetRunStatus(slug, boardengine.RunStatus("running", "Darn-Write")); err != nil {
				t.Fatalf("SetRunStatus() error = %v", err)
			}
			if left := uncommitted(t, dir); len(left) > 0 {
				t.Errorf("board files left uncommitted after SetRunStatus = %v; want none", left)
			}
			subjects := strings.Split(gitkit.Git(t, dir, "log", "--format=%s", seed+"..HEAD"), "\n")
			if !slices.Contains(subjects, "board write") {
				t.Errorf("commit subjects after SetRunStatus = %q; want one %q", subjects, "board write")
			}
		})},
		// A board.json left uncommitted, as by a write that ended before its commit, is committed by the done mark's pull.
		{"ADoneMarkAfterAWriteLeftUncommittedLandsOnAMovedOrigin", doneMarkLands(func(t *testing.T, dir string, _ *boardengine.Board) {
			store := boardengine.NewStore(dir)
			if err := store.Load(); err != nil {
				t.Fatalf("load the board: %v", err)
			}
			if _, err := store.UpsertTask(map[string]any{"slug": "beta", "title": "Beta retitled"}); err != nil {
				t.Fatalf("retitle beta: %v", err)
			}
			if err := store.Save(); err != nil {
				t.Fatalf("save the board: %v", err)
			}
		})},
		{"PairPushesAgainstOriginsBoard", pairPushRows},
		{"BoltPullsAndPushesByEntry", boltReplayByEntryRows},
	}

	t.Run("Rows", func(t *testing.T) {
		for _, row := range rows {
			t.Run(row.name, func(t *testing.T) {
				t.Parallel()
				row.run(t)
			})
		}
	})

	// Serial: the rows replace the process-wide replayer registry's board replayer and capture the process-wide logger.
	t.Run("BoltPullsUnderAReplacedBoardReplayer", replacedBoardReplayerRows)

	t.Run("AStatusPushUnderBoardSkipPushCommitsOnly", func(t *testing.T) {
		t.Setenv("BOARD_SKIP_PUSH", "1")
		var delays []time.Duration
		h, board, local, origin := statusBoard(t, &delays)
		seed := gitkit.RevParse(t, h.BoardDir(), "HEAD")
		done := boardengine.StatusDone

		if err := board.SetStatusPushed(t.Context(), slug, &done); err != nil {
			t.Fatalf("SetStatusPushed() error = %v; want nil", err)
		}

		if got := origin(); got != "" {
			t.Errorf("origin status of %s = %q; want none, since BOARD_SKIP_PUSH pushes nothing", slug, got)
		}
		if got := local(); got != done {
			t.Errorf("local status of %s = %q; want %q", slug, got, done)
		}
		if head := gitkit.RevParse(t, h.BoardDir(), "HEAD"); head == seed {
			t.Errorf("local head = %s; want the status commit on top of the seed", head)
		}
	})
}

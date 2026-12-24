// landingdeps_markdone_test.go drives the board seams of landingDeps against a hub directory:
// the MarkTaskDone closure and the seams of a held landing.
// The hub holds only the board and its config, so the config load, the hub-board path and the writes run for real.
// No git and no hub fixture are involved.
// Every test sets the board skip variables, which are process-global, so none calls t.Parallel.

package loomcli

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// markDoneFixtureDir builds a hub directory whose board directory carries the board config.
// It returns the landingDeps of the pair markdone, and the board directory.
func markDoneFixtureDir(t *testing.T) (deps landingshed.Deps, boardDir string) {
	t.Helper()
	t.Setenv("BOARD_SKIP_GIT", "1")
	t.Setenv("BOARD_SKIP_PUSH", "1")

	location := &lymcwd.Location{HubPath: boardkit.HubWithBoardConfig(t), WorktreeName: "markdone", AnchorRel: "."}
	deps = landingDeps(location, shedrun.RecipeTapestry, weaverengine.Geometry{}, "task", "main",
		true, modelspec.Registry{}, &shuttleengine.Runner{}, landingshed.Config{}, "", nil, nil, nil, planVerifySource(location), parentLockDeps(location, shedrun.SelfRunID, "", ""))
	return deps, fabriclayout.BoardDir(location.HubPath)
}

// TestLandingDeps_MarkTaskDone asserts MarkTaskDone leaves the task done through the pushed write.
// It also asserts that MarkTaskDone fails for a slug with no board task.
// Before that, the hold seams read the open action that names the task and show it on the task's status.
// An unreadable board is an error of the hold's read, and so is an absent one.
// Under the skip variables the write commits and pushes nothing, so the board file alone holds the status.
func TestLandingDeps_MarkTaskDone(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name    string
		onBoard bool
	}{
		{"SetsStatusDone", true},
		{"UnknownSlugIsError", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps, boardDir := markDoneFixtureDir(t)
			if !tt.onBoard {
				if err := deps.MarkTaskDone(); err == nil {
					t.Error("MarkTaskDone() error = nil for a slug with no board task; want an error")
				}
				return
			}
			boardkit.WriteBoard(t, boardDir,
				`{"id":1,"handle":"B1","slug":"markdone","title":"Mark done","kind":"task","labels":["bug"],"status":"landing · Finalize"}`,
				`{"id":2,"handle":"A1","slug":"deploy","title":"Deploy","kind":"action","script":"deploy","holds":["markdone"],"status":"draft"}`,
				`{"id":3,"handle":"A2","slug":"deployed","title":"Deployed","kind":"action","script":"deploy","holds":["markdone"],"status":"done"}`,
			)
			requireStatus := func(after, want string) {
				t.Helper()
				tasks, err := boardengine.ReadTasks(boardDir)
				if err != nil {
					t.Fatal(err)
				}
				at := slices.IndexFunc(tasks, func(task boardengine.Task) bool { return task.Slug == "markdone" })
				if at < 0 || tasks[at].Status == nil || *tasks[at].Status != want {
					t.Errorf("board after %s = %+v; want the task's status %q", after, tasks, want)
				}
			}

			if got, err := deps.Hold.Actions(); err != nil || !slices.Equal(got, []string{"A1"}) {
				t.Errorf("Hold.Actions() = %v, %v; want the handle of the open action alone", got, err)
			}
			for _, shown := range []struct{ detail, want string }{{"A1", "landing · Finalize · A1"}, {"", "landing · Finalize"}} {
				if err := deps.Hold.ShowStatus(shown.detail); err != nil {
					t.Fatalf("Hold.ShowStatus(%q) error = %v; want nil", shown.detail, err)
				}
				requireStatus("Hold.ShowStatus("+shown.detail+")", shown.want)
			}

			if err := deps.MarkTaskDone(); err != nil {
				t.Fatalf("MarkTaskDone() error = %v; want nil", err)
			}
			requireStatus("MarkTaskDone()", boardengine.StatusDone)

			if err := os.WriteFile(filepath.Join(boardDir, boardengine.BoardFileRel()), []byte("{"), 0o644); err != nil {
				t.Fatal(err)
			}
			if got, err := deps.Hold.Actions(); err == nil {
				t.Errorf("Hold.Actions() on an unreadable board = %v, nil; want an error", got)
			}
			if err := os.Remove(filepath.Join(boardDir, boardengine.BoardFileRel())); err != nil {
				t.Fatal(err)
			}
			if got, err := deps.Hold.Actions(); err == nil {
				t.Errorf("Hold.Actions() on an absent board = %v, nil; want an error", got)
			}
		})
	}
}

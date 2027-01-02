// landingdeps_markdone_test.go tests MarkTaskDone and the held-landing seams of landingDeps
// against a real board and board config in a hub directory, with no git and no hub fixture.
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

// markDoneFixtureDir builds a hub directory whose board directory carries the board config,
// and sets the board skip variables.
// It returns the landing deps of the pair markdone, and the board directory.
func markDoneFixtureDir(t *testing.T) (deps landingshed.Deps, boardDir string) {
	t.Helper()
	t.Setenv("BOARD_SKIP_GIT", "1")
	t.Setenv("BOARD_SKIP_PUSH", "1")

	location := &lymcwd.Location{HubPath: boardkit.HubWithBoardConfig(t), WorktreeName: "markdone", AnchorRel: "."}
	deps = landingDeps(location, shedrun.RecipeTapestry, weaverengine.Geometry{}, "task", "main",
		true, modelspec.Registry{}, &shuttleengine.Runner{}, landingshed.Config{}, "", nil, nil, planVerifySource(location), parentLockDeps(location, shedrun.SelfRunID, "", ""))
	return deps, fabriclayout.BoardDir(location.HubPath)
}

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

			if got, err := deps.Hold.Actions(); err != nil || !slices.Equal(got, []string{"A1 deploy"}) {
				t.Errorf("Hold.Actions() = %v, %v; want the handle and slug of the open action alone", got, err)
			}
			for _, shown := range []struct{ detail, want string }{{"A1 deploy", "landing · Finalize · A1 deploy"}, {"", "landing · Finalize"}} {
				if err := deps.Hold.ShowStatus(shown.detail); err != nil {
					t.Fatalf("Hold.ShowStatus(%q) error = %v; want nil", shown.detail, err)
				}
				requireStatus("Hold.ShowStatus("+shown.detail+")", shown.want)
			}

			if err := deps.MarkTaskDone(); err != nil {
				t.Fatalf("MarkTaskDone() error = %v; want nil", err)
			}
			// Under the skip variables the write commits and pushes nothing, so the board file alone holds the status.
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

// landinghold.go builds the landing's hold seams over the hub's board:
// the read of the actions that hold a run's landing, and the board status that shows them.

package loomcli

import (
	"cmp"
	"fmt"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/runfsm"
)

// landingHoldDeps builds the hold seams of the run of the worktree l.
// Every call reads or writes the hub's local board anew.
// An action with no handle is named by its slug.
// A board that holds no entry is a failed read of the holds.
func landingHoldDeps(l *lymcwd.Location) landingshed.HoldDeps {
	slug := seedSlug(l.WorktreeName)
	boardDir := fabriclayout.BoardDir(l.HubPath)
	return landingshed.HoldDeps{
		Actions: func() ([]string, error) {
			tasks, err := boardengine.ReadTasks(boardDir)
			if err != nil {
				return nil, err
			}
			// An absent board file reads as an empty board, which would let a held run land.
			if len(tasks) == 0 {
				return nil, fmt.Errorf("the board at %s holds no entry, so it cannot tell what holds the landing", boardDir)
			}
			var handles []string
			for _, action := range boardengine.HoldingActions(tasks, slug) {
				handles = append(handles, cmp.Or(action.Handle, action.Slug))
			}
			return handles, nil
		},
		ShowStatus: func(detail string) error {
			board, err := boardengine.OpenHub(l.HubPath)
			if err != nil {
				return err
			}
			return board.SetRunStatus(slug, boardengine.RunStatusShowing(string(runfsm.Landing), loomshed.NameFinalize, detail))
		},
	}
}

// reinterpret.go names reed.yaml's reinterpretations and carries the board policy skill's rename across hub files.

package reedengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
)

// BoardPolicySkillReinterpretationID names the change that renamed the board-policy skill in reed's shortcuts.
const BoardPolicySkillReinterpretationID = "reed-board-policy-skill"

// RenameBoardPolicySkill carries a hub's reed.yaml across the board policy skill's rename.
// It renames the skill in the hub's base file, which existing holds, nil when the hub has none.
// A worktree's own reed.yaml stacks above the base file and is never rewritten,
// so each one that still names the retired skill is flagged with the way forward.
func RenameBoardPolicySkill(existing []byte, worktrees []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	rewritten, rewrote, flagged, err = agentconfig.RenameBoardPolicySkill(existing, worktrees)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, worktree := range worktrees {
		file := configengine.ConfigFile(worktree.Anchor, "reed")
		data, readErr := os.ReadFile(file)
		if errors.Is(readErr, fs.ErrNotExist) {
			continue
		}
		if readErr != nil {
			return nil, nil, nil, fmt.Errorf("read %s: %w", file, readErr)
		}
		if _, renames, _, _ := agentconfig.RenameBoardPolicySkill(data, nil); len(renames) > 0 {
			flagged = append(flagged, fmt.Sprintf("%s names the skill %s, which no longer ships; way forward: replace it with %s and commit",
				file, agentconfig.RetiredBoardPolicySkill, agentconfig.BoardPolicySkill))
		}
	}
	return rewritten, rewrote, flagged, nil
}

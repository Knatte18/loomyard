// reinterpret.go names the board policy's skill and carries a hub config file across its move out of the ly plugin.

package agentconfig

import (
	"fmt"
	"regexp"

	"github.com/Knatte18/loomyard/internal/configengine"
)

// ProjectSkillsDir is the slash-separated folder that holds a directory's project skills, relative to that directory.
// It holds one folder per skill.
const ProjectSkillsDir = ".claude/skills"

// BoardPolicySkill is the name a session loads the board policy under:
// a project skill rendered into every worktree, so a hub adds its own board rules with no lym release.
const BoardPolicySkill = "board-policy"

// RetiredBoardPolicySkill is the name the board policy had as a skill of the ly plugin.
const RetiredBoardPolicySkill = "ly:board-policy"

// BoardPolicySkillReinterpretationID names the change that renamed the board policy's skill in agents.yaml.
const BoardPolicySkillReinterpretationID = "agents-board-policy-skill"

// retiredBoardPolicySkillPattern matches RetiredBoardPolicySkill as a whole name.
// No word character comes before it.
// The character after it is none of a letter, a digit or a dash, and the match keeps it as its first group.
var retiredBoardPolicySkillPattern = regexp.MustCompile(`\b` + regexp.QuoteMeta(RetiredBoardPolicySkill) + `([^A-Za-z0-9-]|$)`)

// RenameBoardPolicySkill carries a hub config file across the board policy's move out of the ly plugin.
// Every RetiredBoardPolicySkill in the file becomes BoardPolicySkill, and the rewrite line says how many.
// A longer name that merely starts with RetiredBoardPolicySkill is left alone.
// It reads the file as text, so it serves a skill list and a command line that names the skill alike.
// A file that names no RetiredBoardPolicySkill is returned unchanged.
// The worktrees argument is unused, as the rewrite judges the file alone.
func RenameBoardPolicySkill(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	count := len(retiredBoardPolicySkillPattern.FindAllIndex(existing, -1))
	if count == 0 {
		return existing, nil, nil, nil
	}
	return retiredBoardPolicySkillPattern.ReplaceAll(existing, []byte(BoardPolicySkill+"$1")), []string{fmt.Sprintf(
		"renamed the skill %s to %s, which the board policy is now rendered into every worktree as; occurrences: %d",
		RetiredBoardPolicySkill, BoardPolicySkill, count)}, nil, nil
}

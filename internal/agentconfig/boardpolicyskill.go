// boardpolicyskill.go names the board policy's skill and the folder that holds a directory's project skills.

package agentconfig

// ProjectSkillsDir is the slash-separated folder that holds a directory's project skills, relative to that directory.
// It holds one folder per skill.
const ProjectSkillsDir = ".claude/skills"

// BoardPolicySkill is the name a session loads the board policy under:
// a project skill in every worktree, so a hub adds its own board rules with no lym release.
const BoardPolicySkill = "board-policy"

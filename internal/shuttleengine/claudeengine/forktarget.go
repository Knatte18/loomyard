// forktarget.go implements the fork-target hook: the PreToolUse entry that marks a run's target before its forks start.
// It also tells a fork's spawn in that hook's input.

package claudeengine

import (
	"encoding/json"
	"fmt"
	"runtime"

	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

var _ shuttleengine.ForkSpawnReader = (*Claude)(nil)

// toolAgent is the tool that spawns a subagent, a fork included.
const toolAgent = "Agent"

// forkTargetHookTimeoutSeconds bounds the hook, which reads the target's git state and its branch on origin.
const forkTargetHookTimeoutSeconds = 120

// forkTargetHookEntry returns the PreToolUse entry that marks the worktree at targetDir in the run directory runDir.
// The spawn waits for it, so the mark precedes everything the fork does.
// A missing or failing hook command never stops the spawn.
func forkTargetHookEntry(runDir, targetDir string) hookEntry {
	command := "lym shuttle " + shuttleengine.ForkTargetHookVerb + " " + engineName + " " + shell.Posix().Quote(runDir) + " " + shell.Posix().Quote(targetDir) + " >/dev/null 2>&1; true"
	return hookEntry{Matcher: toolAgent, Hooks: []hookCommand{{Type: "command", Command: command, Timeout: forkTargetHookTimeoutSeconds}}}
}

// addForkTargetHook returns the settings document with the fork-target hook added to its PreToolUse hooks.
func addForkTargetHook(settings []byte, runDir, targetDir string) ([]byte, error) {
	if runtime.GOOS == "windows" {
		for _, dir := range []*string{&runDir, &targetDir} {
			posix, err := shuttleengine.PosixPath(*dir)
			if err != nil {
				return nil, fmt.Errorf("convert %s to posix: %w", *dir, err)
			}
			*dir = posix
		}
	}
	return addPreToolUseEntry(settings, forkTargetHookEntry(runDir, targetDir))
}

// IsForkSpawn reports whether a PreToolUse hook input is an Agent call by which the session forks itself.
// A call a subagent or a fork makes is not the session's own, so it is none.
func (c *Claude) IsForkSpawn(payload []byte) (bool, error) {
	var input struct {
		AgentID   string `json:"agent_id"`
		ToolName  string `json:"tool_name"`
		ToolInput struct {
			SubagentType string `json:"subagent_type"`
		} `json:"tool_input"`
	}
	if err := json.Unmarshal(payload, &input); err != nil {
		return false, fmt.Errorf("claudeengine: parse the fork-target hook input: %w", err)
	}
	return input.AgentID == "" && input.ToolName == toolAgent && input.ToolInput.SubagentType == forkSubagentType, nil
}

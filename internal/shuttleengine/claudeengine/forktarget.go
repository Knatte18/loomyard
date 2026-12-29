// forktarget.go implements the fork-target hook: the PreToolUse entry that marks a run's target before its forks start.
// It also tells a fork's spawn in that hook's input, and holds the deny of a fork's edit tools.

package claudeengine

import (
	"encoding/json"
	"fmt"
	"runtime"

	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/shellguard"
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

// steerForkEditDeny refuses a fork's edit tool call and names where a trial file goes instead.
const steerForkEditDeny = "a fork of this session changes no file with the edit tools. Report what should change, and leave the change to the session. A trial file goes under " + shuttleengine.ScratchDirName + "/, written by a shell command. This call is refused."

// noticeForkEditDeny announces the deny of a fork's edit tools in the system prompt, which every fork inherits.
const noticeForkEditDeny = "The edit tools are refused in a fork of this session, whatever the path."

// forkEditDeny returns the deny of every edit tool call a fork makes.
// It is installed for a run whose forks must leave a worktree unchanged.
// A call of the session itself or of a fresh subagent passes.
func forkEditDeny() standingDeny {
	return standingDeny{
		matcher:   fileWritingToolsMatcher,
		command:   "grep -Eq " + shell.Posix().Quote(shellguard.ForkCallPattern) + " && echo '" + shellguard.DenyOutput(steerForkEditDeny) + "'; true",
		steer:     steerForkEditDeny,
		notice:    noticeForkEditDeny,
		installed: func(in denyInputs) bool { return in.forkTarget },
	}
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

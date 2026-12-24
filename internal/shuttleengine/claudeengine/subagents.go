// subagents.go resolves a launch's effort from agents.yaml and writes what a session gives the subagents it spawns:
// the appended passage naming their effort, skills, no-cd brief and gate rule,
// and the fallback effort in the session's settings.

package claudeengine

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/heddleengine"
)

// modelIDPrefix opens every full Claude model id, such as claude-haiku-5-5.
const modelIDPrefix = "claude-"

// subagentGateRule keeps gate calls out of the subagents and forks of a session whose prompt cache lives under an hour.
// Such a session's subagents and forks share its TTL.
// Claude Code moves their foreground Bash call to the background after 180 seconds,
// so a gate call there would return before its keep-warm cap.
const subagentGateRule = "Your prompt cache lives under an hour, and on it Claude Code moves a subagent's foreground Bash call to the background after 180 seconds," +
	" so every `lym gate test` and `lym gate card-verify` call runs in the main conversation:" +
	" a subagent's brief tells it to run none, and a fork of this session runs none and leaves its gate calls to the session that spawned it."

// effortFor returns effort when it is set, else the effort agents gives role on model.
func effortFor(agents agentconfig.Config, role agentconfig.Role, effort, model string) string {
	if effort != "" {
		return effort
	}
	return agents.Effort(role, modelAlias(model))
}

// modelAlias returns the alias of a full Claude model id, haiku for claude-haiku-5-5, and any other model as it is.
func modelAlias(model string) string {
	rest, isID := strings.CutPrefix(model, modelIDPrefix)
	if !isID {
		return model
	}
	alias, _, _ := strings.Cut(rest, "-")
	return alias
}

// subagentEffortEnv returns the settings environment that sets the effort a subagent of role falls back to.
// It returns nil when agents names no effort.
func subagentEffortEnv(agents agentconfig.Config, role agentconfig.Role) map[string]string {
	_, effort := agents.ModelEfforts(role)
	if effort == "" {
		return nil
	}
	return map[string]string{agentconfig.SubagentEffortEnv: effort}
}

// subagentPassage returns the appended-prompt passage that tells a session of role what each subagent it spawns gets.
// When agents names an effort, the passage names an explicit effort by model.
// It then also names those of skills that fit the subagent's work.
// It always tells the session to write the no-`cd` rule into each fresh subagent's brief.
// A fresh subagent's shell would otherwise move the working directory that later relative paths resolve against.
// When promptCacheTTL is under an hour, it also keeps every gate call out of the session's subagents and forks.
func subagentPassage(agents agentconfig.Config, role agentconfig.Role, skills []string, promptCacheTTL string) string {
	sentences := []string{subagentShellDirectoryBrief()}
	if text := subagentEffortText(agents, role, skills); text != "" {
		sentences = append([]string{text}, sentences...)
	}
	if promptCacheTTL != oneHourPromptCacheTTL {
		sentences = append(sentences, subagentGateRule)
	}
	return strings.Join(sentences, " ")
}

// subagentShellDirectoryBrief returns the text that tells a session
// to copy the shipped no-`cd` rule into each fresh subagent's brief.
func subagentShellDirectoryBrief() string {
	return "Write this rule into the brief of each fresh subagent you spawn: " + heddleengine.ShellDirectoryRule()
}

// subagentEffortText returns the sentences naming what each subagent a session of role spawns gets:
// its effort and the session's skills.
// It returns "" when agents names no effort.
func subagentEffortText(agents agentconfig.Config, role agentconfig.Role, skills []string) string {
	byModel, other := agents.ModelEfforts(role)
	if other == "" {
		return ""
	}
	efforts := make([]string, 0, len(byModel)+1)
	for _, entry := range byModel {
		efforts = append(efforts, fmt.Sprintf("`%s` on %s", entry.Effort, entry.Model))
	}
	if len(byModel) == 0 {
		efforts = append(efforts, fmt.Sprintf("`%s` on any model", other))
	} else {
		efforts = append(efforts, fmt.Sprintf("`%s` on any other model", other))
	}
	text := "Every subagent you spawn through the Agent tool gets an explicit `effort` in its Agent call: " +
		strings.Join(efforts, ", ") + "; a fork subagent shares your effort and takes none."
	if len(skills) == 0 {
		return text
	}
	return text + " Its brief names those of your skills that fit its work, for it to load with the Skill tool before anything else." +
		" Your skills are " + strings.Join(skills, ", ") + "." +
		" A subagent that writes or reviews code, tests or comments loads each of them that governs code, tests, comments or prose;" +
		" one that only looks things up loads none."
}

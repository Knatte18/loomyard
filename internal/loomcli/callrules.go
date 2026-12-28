// callrules.go builds the call-rules verb, which prints the hub's copy of the run-calls spec.

package loomcli

import (
	"github.com/Knatte18/loomyard/contracts/specs"
	"github.com/Knatte18/loomyard/internal/specverb"
	"github.com/spf13/cobra"
)

// callRulesVerb names the verb that prints the rules of the calls made on a run.
const callRulesVerb = "call-rules"

// callRulesCmd builds `lym loom call-rules`.
// The command prints the one shared text of the rules that settle a run's calls,
// also for a session that reads no deployed spec by path.
func callRulesCmd() *cobra.Command {
	return specverb.Command(callRulesVerb,
		"print the rules of the calls made on a run: escalation causes, recording a call, a closed scope",
		`Can be used to settle or record a call on a run by the same rules as every other session.

It prints the hub's copy of the spec `+specs.LoomRunCallsSpecName+`: what each
review escalation cause means, who settles a run-level call, how one is recorded before and after
the task's scope closes, and what parent and arbiter do at an escalation.
It prints as markdown, not JSON; an error prints as JSON.
It runs from any worktree of the hub, arms no run and writes nothing.

Example:
  lym loom call-rules`,
		specs.LoomRunCallsSpecName, specverb.HubOfCwd)
}

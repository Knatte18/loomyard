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
// It prints the one text that the run's parent, its forks and the arbiter settle a run's calls by.
// The orch reads no deployed spec by path, so the verb gives it the same rules a spawned session reads.
func callRulesCmd() *cobra.Command {
	return specverb.Command(callRulesVerb,
		"print the rules of the calls made on a run: escalation causes, recording a call, a closed scope",
		`Print the hub's copy of the run-calls spec: what each cause of a review escalation means,
who settles a run-level call, how a call is recorded before and after the task's scope closes,
and what the run's parent and the arbiter each do at a review escalation.
The rules are the spec `+specs.LoomRunCallsSpecName+`, read at call time from the hub's specs directory.
It prints as markdown, not JSON; an error prints as JSON.
It runs from any worktree of the hub, arms no run and writes nothing.

Example:
  lym loom call-rules`,
		specs.LoomRunCallsSpecName, specverb.HubOfCwd)
}

// timedhost.go builds `lym gate timed-host-rule`, the verb that prints the rule on the host of timed gate calls.

package gatecli

import (
	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/contracts/specs"
	"github.com/Knatte18/loomyard/internal/specverb"
)

// timedHostRuleVerb is the name of the verb under `lym gate` that prints the rule.
const timedHostRuleVerb = "timed-host-rule"

// timedHostRuleCmd builds `lym gate timed-host-rule`.
func timedHostRuleCmd() *cobra.Command {
	return specverb.Command(timedHostRuleVerb,
		"print the rule on the --host value of the gate calls whose times a run compares",
		`Print the hub's copy of the rule on the host of timed gate calls: which --host value
the calls of one comparison pass, and which of their runs compare.
The rule is the spec `+specs.GateTimedHostSpecName+`, read at call time from the hub's specs directory.
It prints as markdown, not JSON; an error prints as JSON. It runs from any worktree of the hub and writes nothing.

Example:
  lym gate timed-host-rule`,
		specs.GateTimedHostSpecName, specverb.HubOfCwd)
}

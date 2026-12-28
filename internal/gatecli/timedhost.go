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
		`Can be used to learn how to make the times of several gate calls comparable.
It reads the spec `+specs.GateTimedHostSpecName+` from the hub's specs directory at call time.
It prints as markdown, not JSON; an error prints as JSON. It runs from any worktree of the hub and writes nothing.

Example:
  lym gate timed-host-rule`,
		specs.GateTimedHostSpecName, specverb.HubOfCwd)
}

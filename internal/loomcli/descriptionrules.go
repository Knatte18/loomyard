// descriptionrules.go builds the description-rules verb, which prints the hub's copy of the final-summary spec.

package loomcli

import (
	"github.com/Knatte18/loomyard/contracts/specs"
	"github.com/Knatte18/loomyard/internal/specverb"
	"github.com/spf13/cobra"
)

// descriptionRulesVerb names the verb that prints the format and content rules of a change description.
const descriptionRulesVerb = "description-rules"

// descriptionRulesCmd builds `lym loom description-rules`.
// It prints the one text every writer and reviewer of a change description follows, a beam's orch among them,
// so a reader with no path to the hub's specs directory gets the same rules as one that has it.
func descriptionRulesCmd() *cobra.Command {
	return specverb.Command(descriptionRulesVerb,
		"print the format and content rules every change description follows, a beam's included",
		`Print the hub's copy of the final-summary spec: the format of a change description,
the content rules its writers follow and its reviewers check, and a section on a beam's description.
The rules are the spec `+specs.LoomFinalSummarySpecName+`, read at call time from the hub's specs directory.
It prints as markdown, not JSON; an error prints as JSON.
It runs from any worktree of the hub, arms no run and writes nothing.

Example:
  lym loom description-rules`,
		specs.LoomFinalSummarySpecName, specverb.HubOfCwd)
}

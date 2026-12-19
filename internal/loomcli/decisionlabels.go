// decisionlabels.go holds the caller rules of the decision labels that one caller alone may pass:
// the run's arbiter's label and the run relay's answerer label.

package loomcli

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/hubgeom"
)

// decisionByAnswerer labels the entries the run relay records for its answerer: decisions the run's own records settle.
const decisionByAnswerer = agentname.RoleAnswerer

// decisionWayAnswerer is the way forward of a caller that may not pass the answerer label.
const decisionWayAnswerer = `way forward: the "answerer" label is the run relay's, recording a call its answerer settled from the run's records; pass --by parent from the run's parent, or --by operator from the operator's own shell`

// arbiterCallerRefusal returns the refusal text for a caller of the arbiter label, or empty when the caller may pass it.
// The label is the run's own arbiter strand's alone.
func arbiterCallerRefusal(deps decisionDeps) string {
	if deps.strandName == "" || !deps.arbiterStrand(deps.strandName) {
		return fmt.Sprintf("the caller %q is not the run's arbiter; %s", deps.strandName, decisionWayArbiter)
	}
	return ""
}

// answererCallerRefusal returns the refusal text for a caller of the answerer label, or empty when it may pass it.
// The label is the run relay's alone: the RELAY program of the dobby beside an orch on the run's beam chain.
// That program's name is the orch's name with the program name in place of the orch role.
func answererCallerRefusal(deps decisionDeps) string {
	refusal := fmt.Sprintf("the caller %q is not the run relay of an orch on the run's beam chain; %s", deps.strandName, decisionWayAnswerer)
	if deps.strandName == "" {
		return refusal
	}
	chain, err := deps.orchChain()
	if err != nil {
		return fmt.Sprintf("the caller %q passes the answerer label, but the run's beam chain could not be read (%s); way forward: retry the call, or have the run's parent pass --by parent", deps.strandName, err)
	}
	if slices.ContainsFunc(chain, func(orch hubgeom.Parent) bool { return relayOfOrch(orch.Name) == deps.strandName }) {
		return ""
	}
	return refusal
}

// relayOfOrch returns the RELAY program name of the dobby beside the orch named orch.
// It returns empty for a name that does not parse.
func relayOfOrch(orch string) string {
	name, err := agentname.Parse(orch)
	if err != nil {
		return ""
	}
	relay, err := agentname.FormatScopedProgram(name.Shortname, name.Slug, agentname.ProgramRelay)
	if err != nil {
		return ""
	}
	return relay
}

// doc.go carries the package godoc for parentdirective.

// Package parentdirective renders the parent directive every spawned role's opening stencil carries,
// so a role that is blocked escalates to its parent session rather than the operator.
//
// # Variants
//
// In Directive and Ask, a non-empty parent name renders the parent variant.
// It names the parent and says a message from that name is the operator's delegate within the role's limits.
// It keeps the role's own judgment and every limit and deny in force.
// It also admits the notices `lym loom decision add`, `replace` and `rule` post as messages from the parent.
// Each notice is a `[creel]` line from the hub's `LOOM` program opening with a fixed phrase.
// No task agent can sign one, and every other session's message stays untrusted.
// A non-interactive role also gets the operator-ban line.
// An interactive role does not, since its interview questions go to the operator.
// Directive's parent variant ends with the run-parent block: how a session keeps the decision record of a run it parents.
// An empty parent name renders the no-parent variant: a blocked role writes its report and stops.
//
// Ask serves a non-interactive role that asks its parent but never parents a run.
// Its parent variant is Directive's without the run-parent block.
//
// HandBack serves a role whose output file is its only channel.
// A non-empty parent name renders the hand-back variant.
// That variant names the run's parent orch.
// It still sends a blocked role to its report.
// An empty one renders the no-parent variant.
//
// # Marker and parent name
//
// The text of Directive, Ask or HandBack is the value of the MarkerName marker an opening stencil carries.
// The parent name is told, never derived:
// it comes from the origin record, injected as `agentname.ParentEnv`.
//
// # Imports
//
// The package imports only the standard library, `stencil` and `stencilstore`.
// It derives no path:
// the stencils are read at call time from the told stencils directory.
// They are never embedded bytes.
package parentdirective

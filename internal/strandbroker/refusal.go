// refusal.go declares the refusal a rule answers with, which names the rule it breaks and a way forward.

package strandbroker

import "fmt"

// Rule names the rule a refusal breaks.
type Rule string

const (
	// RulePlatform refuses a daemon that runs off Linux, where no caller can be placed.
	RulePlatform Rule = "platform"
	// RuleProgram refuses a request that comes from a program and not from a strand.
	RuleProgram Rule = "program-sender"
	// RulePlacement refuses a caller that no identity record places.
	RulePlacement Rule = "placement"
	// RuleCaller refuses a caller whose role or worktree is no caller of the broker.
	RuleCaller Rule = "caller"
	// RuleScope refuses a strand, worktree or run outside the caller's scope.
	RuleScope Rule = "scope"
	// RuleTarget refuses a target that names no strand or worktree.
	RuleTarget Rule = "target"
	// RuleRequest refuses a request whose shape no verb takes.
	RuleRequest Rule = "request"
	// RuleStartRole refuses a start in a role no typed spec may start.
	RuleStartRole Rule = "start-role"
	// RuleSpecField refuses a spec that sets a field only the broker or lym sets.
	RuleSpecField Rule = "spec-field"
	// RuleOutputFile refuses an output file outside the target worktree.
	RuleOutputFile Rule = "output-file"
	// RuleEngine refuses an engine that starts no LLM provider session.
	RuleEngine Rule = "engine"
	// RuleGatedKind refuses a gated start of a kind outside the closed set.
	RuleGatedKind Rule = "gated-kind"
	// RuleGatedBody refuses a gated start whose body holds what its kind does not take.
	RuleGatedBody Rule = "gated-body"
	// RuleGatedCaller refuses a gated start of a kind another session of the worktree runs.
	RuleGatedCaller Rule = "gated-caller"
	// RuleTenting refuses a start or relaunch while the hub's tenting switch is off.
	RuleTenting Rule = "tenting-off"
	// RuleTenter refuses a start or relaunch while the host finds no tenter.
	RuleTenter Rule = "no-tenter"
	// RuleRelaunchKind refuses a relaunch of a kind outside the closed set.
	RuleRelaunchKind Rule = "relaunch-kind"
	// RuleBinding refuses a relaunch whose target's pane binding does not fit the kind.
	RuleBinding Rule = "binding"
	// RuleRunWideEnd refuses an end of every strand of a worktree from a caller that does not parent it.
	RuleRunWideEnd Rule = "run-wide-end"
)

// Refusal is the error a rule answers with.
type Refusal struct {
	Rule       Rule
	Detail     string
	WayForward string
}

// Error renders the refusal with its rule and way forward.
func (r *Refusal) Error() string {
	return fmt.Sprintf("strand broker refused (%s): %s; way forward: %s", r.Rule, r.Detail, r.WayForward)
}

// refuse builds a Refusal.
func refuse(rule Rule, detail, wayForward string) *Refusal {
	return &Refusal{Rule: rule, Detail: detail, WayForward: wayForward}
}

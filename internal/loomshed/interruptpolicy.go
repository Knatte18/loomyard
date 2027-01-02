// interruptpolicy.go declares the InterruptPolicies table and the InterruptPolicyFor accessor that reads it.
// The table maps each durable row name to the action an external supervisor takes once `lym loom step` is interrupted.

package loomshed

import (
	"github.com/Knatte18/loomyard/internal/pawlengine"
	"github.com/Knatte18/loomyard/internal/shedverbs"
)

// InterruptPolicies maps each durable row name to the action an external supervisor takes when a row is interrupted.
// The action is shedverbs.InterruptPolicyReinvoke or shedverbs.InterruptPolicyHandback.
// The constants are each row's durable on-disk identity; renaming one would silently desynchronize this table.
//
// Re-invoking an interrupted spawning row reattaches to the live agent rather than spawning a second one.
// A re-invoked Weave step does the same with a batch attempt,
// and counts a lost attempt before it starts the next.
//
// Weave is nevertheless handed back.
// It is the most expensive row in the list, and running it again is the operator's call, not the supervisor's.
var InterruptPolicies = map[string]string{
	NamePreflight:         shedverbs.InterruptPolicyReinvoke,
	NameDiscussionWrite:   shedverbs.InterruptPolicyReinvoke,
	NameDiscussionBouncer: shedverbs.InterruptPolicyReinvoke,
	NamePlanWrite:         shedverbs.InterruptPolicyReinvoke,
	NamePlanBouncer:       shedverbs.InterruptPolicyReinvoke,
	NameWeave:             shedverbs.InterruptPolicyHandback,
	NameCodeBouncer:       shedverbs.InterruptPolicyReinvoke,
	NameDescribe:          shedverbs.InterruptPolicyReinvoke,
	// A re-invoked PR-Review keeps the recorded pull request and session, and waits again.
	NamePRReview: shedverbs.InterruptPolicyReinvoke,
	// A re-invoked Darn-Write reattaches rather than spawning a second session.
	NameDarnWrite: shedverbs.InterruptPolicyReinvoke,
	NameFinalize:  shedverbs.InterruptPolicyReinvoke,

	// Re-invoking either half of a review segment resumes a live session rather than spawning a second one.
	NameDiscussionBurlerReview: shedverbs.InterruptPolicyReinvoke,
	NameDiscussionBurlerFix:    shedverbs.InterruptPolicyReinvoke,
	NamePlanBurlerReview:       shedverbs.InterruptPolicyReinvoke,
	NamePlanBurlerFix:          shedverbs.InterruptPolicyReinvoke,
	NameCodeBurlerReview:       shedverbs.InterruptPolicyReinvoke,
	NameCodeBurlerFix:          shedverbs.InterruptPolicyReinvoke,

	// A re-invoked Goal-Approval resumes a live session, and starts none once the operator has approved the record.
	NameGoalApproval: shedverbs.InterruptPolicyReinvoke,

	// A re-invoked Harden ring row resumes a live session, as every review segment's rows do.
	NameHardenBouncer:      shedverbs.InterruptPolicyReinvoke,
	NameHardenBurlerReview: shedverbs.InterruptPolicyReinvoke,
	NameHardenBurlerFix:    shedverbs.InterruptPolicyReinvoke,

	// A re-invoked Record-Write or Record-Seed keeps the files already written and completes what a crash left.
	NameRecordWrite: shedverbs.InterruptPolicyReinvoke,
	NameRecordSeed:  shedverbs.InterruptPolicyReinvoke,

	// A re-invoked Ahead-Check takes its snapshots afresh and spawns no second check session while one is live.
	NameAheadCheck: shedverbs.InterruptPolicyReinvoke,
	// A re-invoked Ahead-Await or Dependency-Await spawns nothing and repeats no step the plan-ahead record marks.
	NameAheadAwait:      shedverbs.InterruptPolicyReinvoke,
	NameDependencyAwait: shedverbs.InterruptPolicyReinvoke,

	// A re-invoked Drift row that spawns an agent reattaches to a live chair;
	// Drift-Await and Drift-Recheck spawn nothing.
	NameDriftBaseline: shedverbs.InterruptPolicyReinvoke,
	NameDriftAwait:    shedverbs.InterruptPolicyReinvoke,
	NameDriftExpect:   shedverbs.InterruptPolicyReinvoke,
	NameDriftVerify:   shedverbs.InterruptPolicyReinvoke,
	NameDriftRecheck:  shedverbs.InterruptPolicyReinvoke,

	// A re-invoked parts row resumes a live chair rather than spawning a second one.
	NamePartsWrite:     shedverbs.InterruptPolicyReinvoke,
	NamePartsPlanWrite: shedverbs.InterruptPolicyReinvoke,

	// A block row is Done at once, so re-invoking Motif or Arras repeats nothing.
	NameMotif: shedverbs.InterruptPolicyReinvoke,
	NameArras: shedverbs.InterruptPolicyReinvoke,

	// Sampler-Session reattaches the live session or resumes the recorded one rather than spawning a second.
	NameSamplerSession: shedverbs.InterruptPolicyReinvoke,

	// A re-invoked Raddle-Write resumes a live session rather than spawning a second one.
	NameRaddleWrite: shedverbs.InterruptPolicyReinvoke,
	// Every step of Raddle-File is idempotent, so a re-invocation finishes whatever a crash left.
	NameRaddleFile: shedverbs.InterruptPolicyReinvoke,

	// A re-invoked Dossier-File files the same report, which writes nothing once the entry holds it.
	NameDossierFile: shedverbs.InterruptPolicyReinvoke,
	// No-Change-Check and Lost-Checks only read the task branch.
	NameNoChangeCheck: shedverbs.InterruptPolicyReinvoke,
	NameLostChecks:    shedverbs.InterruptPolicyReinvoke,

	// Each pawl row spawns no agent and is idempotent, so re-invoking an interrupted one repeats nothing.
	pawlengine.NameBeamUp:    shedverbs.InterruptPolicyReinvoke,
	pawlengine.NameBeamAwait: shedverbs.InterruptPolicyReinvoke,
	pawlengine.NameBeamDown:  shedverbs.InterruptPolicyReinvoke,
}

// InterruptPolicyFor returns the policy action for name, or the empty string when name is empty or names no row.
// The empty return tells the caller to omit the key rather than treat it as a third policy value.
func InterruptPolicyFor(name string) string {
	return InterruptPolicies[name]
}

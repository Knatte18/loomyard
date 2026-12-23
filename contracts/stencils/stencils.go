// stencils.go declares every stencil's shipped-default byte var.
// It also holds the name-to-default registry that internal/stencilstore.Registry consumes.
// It is the one place a new stencil is registered, naming both its on-disk path and its Go identifier.
// Its //go:embed directives live at this package root, which sits above every family subfolder they reach.

package stencils

import (
	_ "embed"

	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// LandingTemplateConflict is the landing conflict-resolution producer's shipped-default prompt.
//
//go:embed landing/landing-template-conflict.md
var LandingTemplateConflict []byte

// LandingTemplateDescribe is the landing Describe producer's shipped-default prompt.
//
//go:embed landing/landing-template-describe.md
var LandingTemplateDescribe []byte

// LandingTemplateDescribeReview is the landing Describe reviewer's shipped-default prompt.
// It is the assistant seat that reviews the change description the Describe lead writes.
//
//go:embed landing/landing-template-describe-review.md
var LandingTemplateDescribeReview []byte

// LandingTemplateFixer is the landing merge fixer's shipped-default prompt.
//
//go:embed landing/landing-template-fixer.md
var LandingTemplateFixer []byte

// LandingTemplateAheadAlign is the ahead-align fixer's shipped-default prompt.
// It is the solo session that proposes the decision entries re-aligning a plan written ahead of its dependencies.
//
//go:embed landing/landing-template-ahead-align.md
var LandingTemplateAheadAlign []byte

// LandingTemplateFixReview is the landing fix review's shipped-default prompt.
// It is the solo session that judges an over-cap merge fixer change before Finalize lands it.
//
//go:embed landing/landing-template-fix-review.md
var LandingTemplateFixReview []byte

// LandingTemplatePRReview is the PR-Review session's shipped-default prompt.
// It is the interactive session the operator works a run's pull request with while the review waits.
//
//go:embed landing/landing-template-pr-review.md
var LandingTemplatePRReview []byte

// DarnTemplateWrite is the darn writer's shipped-default prompt.
// It is the whole instruction set of the one session that makes a board entry's change.
//
//go:embed darn/darn-template-write.md
var DarnTemplateWrite []byte

// DarnFragmentMakeChange is the darn writer prompt's Step 4 list when the verify gate has no cold fixer.
// The writer runs the gate in it, and its subagents run none.
// The writer asks its parent before the measurement calls of an entry whose deliverable is gate measurements.
//
//go:embed darn/darn-fragment-make-change.md
var DarnFragmentMakeChange []byte

// DarnFragmentMakeChangeGated is the darn writer prompt's Step 4 list when the verify gate has a cold fixer.
// The writer and its subagents run no gate in it, bar two single runs of the writer's own.
// One is of the test a task's reported failure names, before the writer diagnoses it; the other measures one test class.
// No `tier3` test is the writer's to run unasked: it asks its parent for the operator's leave first.
// The measuring run's call fills its measure_call marker, rendered from the hub's gate config.
// The writer asks its parent before the measurement calls of an entry whose deliverable is gate measurements.
//
//go:embed darn/darn-fragment-make-change-gated.md
var DarnFragmentMakeChangeGated []byte

// DarnFragmentMeasurements is the end of item 3 of the darn writer prompt's Step 4 list, whichever gate rule opens it:
// the rule for the measurement calls of an entry whose deliverable is gate measurements.
//
//go:embed darn/darn-fragment-measurements.md
var DarnFragmentMeasurements []byte

// DarnFragmentDocsAndCommits is the end of the darn writer prompt's Step 4 list, whichever gate rule opens it:
// the docs a change updates, the PATTERN changes it applies, and its commits.
//
//go:embed darn/darn-fragment-docs-and-commits.md
var DarnFragmentDocsAndCommits []byte

// DarnFragmentReport is the darn writer prompt's passage that has the writer commit the task's report as a file.
// It is rendered only for a run whose darn.yaml names a report directory.
//
//go:embed darn/darn-fragment-report.md
var DarnFragmentReport []byte

// DarnFragmentSealedExpectation is the darn writer prompt's passage on the sealed drift expectation.
// It is rendered only for a run that sealed one before the writer starts.
//
//go:embed darn/darn-fragment-sealed-expectation.md
var DarnFragmentSealedExpectation []byte

// DarnFragmentBugEntry is the darn writer prompt's passage on a bug entry: the red-first rule and the Root-Cause trailer.
// It is rendered only for a task whose board entry carries the `bug` label.
//
//go:embed darn/darn-fragment-bug-entry.md
var DarnFragmentBugEntry []byte

// OperatoragentTemplateStart is the shipped-default opening prompt of the agent a status-bar agent button starts.
// It tells the interactive session what it is, which hub and worktree it sits in, and what the worktree serves.
//
//go:embed operatoragent/operatoragent-template-start.md
var OperatoragentTemplateStart []byte

// SamplerTemplateAgent is the sampler agent's shipped-default prompt.
// It is the whole instruction set of the interactive session the operator works a change out with.
//
//go:embed sampler/sampler-template-agent.md
var SamplerTemplateAgent []byte

// DriftTemplateExpect is the drift expect agent's shipped-default prompt.
// It is the whole instruction set of the session that records which captured values a task is expected to change.
// It also records the reason for each.
//
//go:embed drift/drift-template-expect.md
var DriftTemplateExpect []byte

// DriftTemplateJudge is the drift judge's shipped-default prompt.
// It is the whole instruction set of the session that rules on each changed captured value of a task.
// It judges each change against the expectation that covers it.
//
//go:embed drift/drift-template-judge.md
var DriftTemplateJudge []byte

// LoomTemplateAheadCheck is the Ahead-Check session's shipped-default prompt.
// It is the whole instruction set of the session that judges whether a task plans ahead of its unlanded dependencies.
//
//go:embed loom/loom-template-ahead-check.md
var LoomTemplateAheadCheck []byte

// LoomTemplateDiscussion is the loom Discussion producer's shipped-default interview prompt.
//
//go:embed loom/loom-template-discussion.md
var LoomTemplateDiscussion []byte

// LoomTemplateDiscussionChair is the chair's shipped-default opening prompt when the Discussion-Write row runs as a seat table.
//
//go:embed loom/loom-template-discussion-chair.md
var LoomTemplateDiscussionChair []byte

// LoomTemplateDiscussionAdvisor is an advisor's shipped-default opening prompt when the Discussion-Write row runs as a seat table.
//
//go:embed loom/loom-template-discussion-advisor.md
var LoomTemplateDiscussionAdvisor []byte

// LoomDirectiveProjectRecord is the shipped-default project record directive a member run's Discussion-Write lead and darn writer render.
//
//go:embed loom/loom-directive-project-record.md
var LoomDirectiveProjectRecord []byte

// LoomTemplatePlan is the loom Plan producer's shipped-default autonomous prompt.
//
//go:embed loom/loom-template-plan.md
var LoomTemplatePlan []byte

// LoomBlockPlanGlyphs is the plan-format block holding the glyph lookup rule.
// Every plan writer's stencil includes it.
//
//go:embed loom/loom-block-plan-glyphs.md
var LoomBlockPlanGlyphs []byte

// LoomBlockPlanFormat is the plan-format block holding what a card is and the on-disk layout.
// Every plan writer's stencil includes it.
//
//go:embed loom/loom-block-plan-format.md
var LoomBlockPlanFormat []byte

// LoomBlockPlanOverview is the plan-format block holding the overview file format.
// It also holds the glyph and handle target rules, and every plan writer's stencil includes it.
//
//go:embed loom/loom-block-plan-overview.md
var LoomBlockPlanOverview []byte

// LoomBlockPlanCards is the plan-format block holding the card file format, the rename mechanic and the skeleton.
// Every plan writer's stencil includes it.
//
//go:embed loom/loom-block-plan-cards.md
var LoomBlockPlanCards []byte

// LoomTemplateParts is the loom Parts-Write producer's shipped-default autonomous prompt.
//
//go:embed loom/loom-template-parts.md
var LoomTemplateParts []byte

// LoomFragmentPartsLight is the light reading depth of the Parts-Write agent.
// It is filled into the Parts-Write prompt when arras.parts.depth is light.
//
//go:embed loom/loom-fragment-parts-light.md
var LoomFragmentPartsLight []byte

// LoomFragmentPartsMedium is the medium reading depth of the Parts-Write agent.
// It is filled into the Parts-Write prompt when arras.parts.depth is medium.
//
//go:embed loom/loom-fragment-parts-medium.md
var LoomFragmentPartsMedium []byte

// LoomFragmentSelfCheckPlan is the self-check step body of the Plan-Write prompt.
// It has the writer run the plan validator, and it is filled in when the plan gate has no cold fixer.
//
//go:embed loom/loom-fragment-self-check-plan.md
var LoomFragmentSelfCheckPlan []byte

// LoomFragmentSelfCheckPlanGated is the self-check step body of the Plan-Write prompt.
// It has the writer run no validator, and it is filled in when the plan gate has a cold fixer.
//
//go:embed loom/loom-fragment-self-check-plan-gated.md
var LoomFragmentSelfCheckPlanGated []byte

// LoomFragmentPlanAhead is the Plan-Write prompt's paragraph on the dependencies a run plans ahead of.
// It names their snapshot directories as design context.
// It is filled in while the run's plan-ahead record exists and is not marked merged.
//
//go:embed loom/loom-fragment-plan-ahead.md
var LoomFragmentPlanAhead []byte

// LoomFragmentSelfCheckDiscussion is the self-check step body of the Discussion-Write prompt.
// It has the writer run the discussion validator, and it is filled in when the discussion gate has no cold fixer.
//
//go:embed loom/loom-fragment-self-check-discussion.md
var LoomFragmentSelfCheckDiscussion []byte

// LoomFragmentSelfCheckDiscussionGated is the self-check step body of the Discussion-Write prompt.
// It has the writer run no validator, and it is filled in when the discussion gate has a cold fixer.
//
//go:embed loom/loom-fragment-self-check-discussion-gated.md
var LoomFragmentSelfCheckDiscussionGated []byte

// LoomTemplatePartWriter is a part writer's shipped-default opening prompt.
// It is the seat that turns one part of the parts file into plan cards.
//
//go:embed loom/loom-template-part-writer.md
var LoomTemplatePartWriter []byte

// LoomTemplatePartsChair is the Parts-Plan-Write chair's shipped-default opening prompt.
// It is the lead that checks the parts, joins them into one plan and writes the shared spots.
//
//go:embed loom/loom-template-parts-chair.md
var LoomTemplatePartsChair []byte

// LoomTemplateArbiter is the loom arbiter's shipped-default opening prompt.
// It is the cold session that settles one stop its run's driver could not.
//
//go:embed loom/loom-template-arbiter.md
var LoomTemplateArbiter []byte

// LoomFragmentArbiterFix is the arbiter's edit rules when its driver lets it make and commit one fix of its own.
//
//go:embed loom/loom-fragment-arbiter-fix.md
var LoomFragmentArbiterFix []byte

// LoomFragmentArbiterNoFix is the arbiter's edit rules when its driver keeps it to a verdict.
//
//go:embed loom/loom-fragment-arbiter-no-fix.md
var LoomFragmentArbiterNoFix []byte

// LoomFragmentLoosenedCheck is the Loosened-Check commit trailer rule.
// Every brief of a session that commits code includes it.
//
//go:embed loom/loom-fragment-loosened-check.md
var LoomFragmentLoosenedCheck []byte

// LoomFragmentToolingNames is the rule that a repository file names nothing of the tooling which wrote it.
// Every brief of a session that commits code includes it.
//
//go:embed loom/loom-fragment-tooling-names.md
var LoomFragmentToolingNames []byte

// LoomFragmentNoRecordLater is the rule that no note or issue asks to record a case from a live session later.
// A brief that carries the rule includes it by name.
//
//go:embed loom/loom-fragment-no-record-later.md
var LoomFragmentNoRecordLater []byte

// LoomFragmentTestEconomy is the rule on which tests a change adds, keeps or merges, and what a review raises about them.
// A brief includes it by name, and a review rubric points at it, so neither restates it.
//
//go:embed loom/loom-fragment-test-economy.md
var LoomFragmentTestEconomy []byte

// LoomFragmentRunLimits is the rule set of what a run's session is refused, and who acts in the run's place.
// Texts that write, review or judge a design, a plan or code include it by name.
//
//go:embed loom/loom-fragment-run-limits.md
var LoomFragmentRunLimits []byte

// LoomFragmentExternalTools is the rule for learning how an external tool behaves: from one test run through the gate.
// Every text that edits code and does not run the gate under rules of its own includes it by name.
//
//go:embed loom/loom-fragment-external-tools.md
var LoomFragmentExternalTools []byte

// LoomFragmentWorktreeRoot is where a session that changes code in a task's worktree runs its shell commands.
// The gate fixers' fix rules, the Webster implementer body and the Weaver batch template include it.
//
//go:embed loom/loom-fragment-worktree-root.md
var LoomFragmentWorktreeRoot []byte

// LoomFragmentCardClaims is the rule set every plan card keeps.
// The plan writer follows it and the plan reviewer checks it.
// The block that states the card format and the rubric that reviews plan cards include it by name.
//
//go:embed loom/loom-fragment-card-claims.md
var LoomFragmentCardClaims []byte

// LoomFragmentRenameMechanic is the `## Rename mechanic` section a plan with a `Rename` card carries verbatim.
// The block that states the card format includes it by name.
//
//go:embed loom/loom-fragment-rename-mechanic.md
var LoomFragmentRenameMechanic []byte

// LoomFragmentDesignWriteLimits is what a design agent may write: its own output files, and nothing else in the worktree.
// A design agent's prompt includes it by name to bound what that agent writes.
//
//go:embed loom/loom-fragment-design-write-limits.md
var LoomFragmentDesignWriteLimits []byte

// LoomRubricDiscussionReview is the Discussion-Review rubric, read by every row of the Discussion-Review perch.
//
//go:embed loom/loom-rubric-discussion-review.md
var LoomRubricDiscussionReview []byte

// LoomRubricPlanReview is the Plan-Review rubric, read by every row of the Plan-Review perch.
//
//go:embed loom/loom-rubric-plan-review.md
var LoomRubricPlanReview []byte

// LoomRubricCodeReview is the Code-Review rubric.
// The review row of the Code-Review perch reads it, in whichever recipes hold one.
//
//go:embed loom/loom-rubric-code-review.md
var LoomRubricCodeReview []byte

// LoomRubricCodeReviewBrief is the Code-Review rubric's brief form, read by the Code-Bouncer row's seed and judge:
// its dimension names, the heads of its Do not flag list and its finding classes.
//
//go:embed loom/loom-rubric-code-review-brief.md
var LoomRubricCodeReviewBrief []byte

// HardenRubricReview is the Hardener rubric, read by the Harden-Bouncer judge and the Harden-Burler-Review row alike.
//
//go:embed harden/harden-rubric-review.md
var HardenRubricReview []byte

// HardenTemplateSeed is the Harden-Bouncer's shipped-default seed prompt:
// the pass that reads the campaign's modules and writes its charter into round 1's focus file.
//
//go:embed harden/harden-template-seed.md
var HardenTemplateSeed []byte

// LoomTemplatePriorPlan is the prior-plan block appended to the end of the Plan prompt on a respawn.
//
//go:embed loom/loom-template-prior-plan.md
var LoomTemplatePriorPlan []byte

// RaddleTemplateAgent is the raddle agent's shipped-default prompt.
// It is the whole instruction set of the session that proposes how a decision record splits into entries.
// The operator approves those entries.
//
//go:embed raddle/raddle-template-agent.md
var RaddleTemplateAgent []byte

// BurlerStep1Explore is burler's shipped-default step-1 (explore) instruction prompt.
//
//go:embed burler/burler-step-1-explore.md
var BurlerStep1Explore []byte

// BurlerTemplateReviewer is burler's shipped-default reviewer seat stencil, the one seat of the review half's table.
//
//go:embed burler/burler-template-reviewer.md
var BurlerTemplateReviewer []byte

// BurlerTemplateFixer is burler's shipped-default fixer seat stencil, the one seat of the fix half's table.
//
//go:embed burler/burler-template-fixer.md
var BurlerTemplateFixer []byte

// BurlerStepReview is burler's shipped-default review instruction prompt of the review half.
//
//go:embed burler/burler-step-review.md
var BurlerStepReview []byte

// BurlerReviewFormat is burler's shipped-default review-file format, the one format both halves point at.
//
//go:embed burler/burler-review-format.md
var BurlerReviewFormat []byte

// BurlerStepFix is burler's shipped-default fix instruction prompt of the fix half.
//
//go:embed burler/burler-step-fix.md
var BurlerStepFix []byte

// BurlerFocusDirective is burler's shipped-default focus-directive block.
// It is the text a round's focus file reaches the explore step through, filled with the file's path.
//
//go:embed burler/burler-focus-directive.md
var BurlerFocusDirective []byte

// BurlerForkReading is burler's shipped-default fork-reading part.
// It is the pre-read a fanned round's handler does in the explore step, so every fork inherits the reading.
//
//go:embed burler/burler-fork-reading.md
var BurlerForkReading []byte

// BurlerDiffPieces is burler's shipped-default diff-pieces part.
// It lists a round's diff, written out in per-package pieces, in the explore step.
// A round whose profile carries no diff renders nothing there.
//
//go:embed burler/burler-diff-pieces.md
var BurlerDiffPieces []byte

// BurlerClusterSolo is burler's shipped-default cluster-rules part of a round that names no fan:
// the single-reviewer statement.
//
//go:embed burler/burler-cluster-solo.md
var BurlerClusterSolo []byte

// BurlerClusterFan is burler's shipped-default cluster-rules part of a fanned round:
// the spawn mechanics, the fork rules and the consolidation rules, filled with the round's lens list.
//
//go:embed burler/burler-cluster-fan.md
var BurlerClusterFan []byte

// BurlerFixSelfCheck is burler's shipped-default fix self-check part:
// the procedure by which a twill fixer has read-only forks check its own change set.
// It is filled with the deployed rubric's path and the fixer fan's lens list.
//
//go:embed burler/burler-fix-self-check.md
var BurlerFixSelfCheck []byte

// BurlerFixCheckRubric is burler's shipped-default fix-check rubric:
// the severity vocabulary and finding rules a twill fixer's self-check forks work under.
//
//go:embed burler/burler-fix-check-rubric.md
var BurlerFixCheckRubric []byte

// BouncerTemplateSeed is the Bouncer's shipped-default seed prompt:
// the focus-setting pass that runs before any round has been reviewed.
//
//go:embed bouncer/bouncer-template-seed.md
var BouncerTemplateSeed []byte

// BouncerTemplateJudge is the Bouncer's shipped-default per-round judge prompt.
//
//go:embed bouncer/bouncer-template-judge.md
var BouncerTemplateJudge []byte

// BouncerTemplateVerify is the Bouncer's shipped-default verify prompt:
// the check, at a spent budget, of the BLOCKING findings a round's fixer reported fixed.
//
//go:embed bouncer/bouncer-template-verify.md
var BouncerTemplateVerify []byte

// BouncerTemplateEscalation is the Bouncer's shipped-default escalation brief.
// A one-shot fork of the run's parent session reads it.
//
//go:embed bouncer/bouncer-template-escalation.md
var BouncerTemplateEscalation []byte

// BouncerFragmentDecideOpen is the Bouncer's shipped-default decide step of the escalation brief:
// it applies to a round below its perch's hard cap and fills the brief's decide_options marker.
//
//go:embed bouncer/bouncer-fragment-decide-open.md
var BouncerFragmentDecideOpen []byte

// BouncerFragmentDecideCapped is the Bouncer's shipped-default decide step of the escalation brief:
// it applies to a round at or past its perch's hard cap and fills the brief's decide_options marker.
//
//go:embed bouncer/bouncer-fragment-decide-capped.md
var BouncerFragmentDecideCapped []byte

// BouncerFragmentDecision is the Bouncer's shipped-default decision detail of the escalation brief:
// it fills the brief's cause_detail marker for cause decision.
//
//go:embed bouncer/bouncer-fragment-decision.md
var BouncerFragmentDecision []byte

// BouncerFragmentParentReview is the Bouncer's shipped-default parent-review section of the judge prompt:
// it tells a judge whose round asked the run's parent orch to wait for the answer and keep the parent's findings.
//
//go:embed bouncer/bouncer-fragment-parent-review.md
var BouncerFragmentParentReview []byte

// BouncerTemplateParentNotice is the Bouncer's shipped-default one-line parent notice:
// it points the parent at the escalation brief.
//
//go:embed bouncer/bouncer-template-parent-notice.md
var BouncerTemplateParentNotice []byte

// WebsterTemplateMaster is webster's shipped-default Master-session prompt template.
//
//go:embed webster/webster-template-master.md
var WebsterTemplateMaster []byte

// WebsterBodyVerifyFix is webster's shipped-default shared verify-gate fixer body.
// The fixer fork's prompt prefix is joined ahead of it to compose the fixer fork prompt,
// and the shared gate-fixer cold frame is joined ahead of it for the cold fixer strand.
//
//go:embed webster/webster-body-verify-fix.md
var WebsterBodyVerifyFix []byte

// WebsterPrefixVerifyFixFork is webster's shipped-default verify-gate fixer fork prompt prefix:
// it is joined ahead of the shared verify-gate fixer body to compose the fixer fork prompt.
//
//go:embed webster/webster-prefix-verify-fix-fork.md
var WebsterPrefixVerifyFixFork []byte

// WebsterTemplatePlanFix is webster's shipped-default cold plan fixer prompt:
// it matches a plan-conflict's cards to the tree.
//
//go:embed webster/webster-template-plan-fix.md
var WebsterTemplatePlanFix []byte

// WebsterPrefixFork is webster's shipped-default in-session fork prompt prefix:
// it is joined ahead of the shared implementer job body to compose the fork prompt.
//
//go:embed webster/webster-prefix-fork.md
var WebsterPrefixFork []byte

// WebsterPrefixRecovery is webster's shipped-default cold-start recovery prompt prefix:
// it is joined ahead of the shared implementer job body to compose the recovery prompt.
//
//go:embed webster/webster-prefix-recovery.md
var WebsterPrefixRecovery []byte

// WebsterFragmentCardFixer is the paragraph that fills the card_gate_fixer marker of the shared implementer job body:
// it applies when a failed card gate call goes through a cold fixer first.
//
//go:embed webster/webster-fragment-card-fixer.md
var WebsterFragmentCardFixer []byte

// WebsterBodyImplementer is webster's shipped-default shared implementer-job body:
// it is composed with both the in-session fork prefix and the cold-start recovery prefix.
//
//go:embed webster/webster-body-implementer.md
var WebsterBodyImplementer []byte

// WeaverTemplateBatch is weaver's shipped-default batch attempt prompt:
// the whole instruction set of the cold strand that builds one batch of the plan.
//
//go:embed weaver/weaver-template-batch.md
var WeaverTemplateBatch []byte

// WeaverBodyVerifyFix is weaver's shipped-default plan-level verify fixer body.
// The shared gate-fixer cold frame is joined ahead of it to compose the fixer prompt.
//
//go:embed weaver/weaver-body-verify-fix.md
var WeaverBodyVerifyFix []byte

// OrchTemplateStart is orch's shipped-default fresh-launch prompt.
//
//go:embed orch/orch-template-start.md
var OrchTemplateStart []byte

// OrchTemplateHandoff is orch's shipped-default handoff instruction.
//
//go:embed orch/orch-template-handoff.md
var OrchTemplateHandoff []byte

// OrchTemplateResume is orch's shipped-default one-line resume prompt.
//
//go:embed orch/orch-template-resume.md
var OrchTemplateResume []byte

// OrchTemplateHandoffSoft is orch's shipped-default soft-trigger handoff request.
//
//go:embed orch/orch-template-handoff-soft.md
var OrchTemplateHandoffSoft []byte

// OrchTemplateDeferRefused is orch's shipped-default refusal of a `defer` reply to a cycle that cannot be declined.
//
//go:embed orch/orch-template-defer-refused.md
var OrchTemplateDeferRefused []byte

// OrchTemplateCompact is orch's shipped-default one-line focus text typed after `/compact`.
//
//go:embed orch/orch-template-compact.md
var OrchTemplateCompact []byte

// OrchTemplateNote is orch's shipped-default handoff template, rendered to a file the session fills in.
//
//go:embed orch/orch-template-note.md
var OrchTemplateNote []byte

// OrchTemplateReload is orch's shipped-default one-line reload pointer typed after an auto-compaction.
//
//go:embed orch/orch-template-reload.md
var OrchTemplateReload []byte

// OrchTemplateRestart is orch's shipped-default one-line restart pointer typed into a resumed orch session.
//
//go:embed orch/orch-template-restart.md
var OrchTemplateRestart []byte

// OrchTemplateUsageLimitWake is orch's shipped-default one-line wake line:
// it is typed once a usage limit that stopped the orch should have reset.
//
//go:embed orch/orch-template-usage-limit-wake.md
var OrchTemplateUsageLimitWake []byte

// OrchTemplateExitRelaunch is orch's shipped-default one-line note:
// it joins the launch prompt of an orch relaunched after its session was ended from its pane.
//
//go:embed orch/orch-template-exit-relaunch.md
var OrchTemplateExitRelaunch []byte

// PatternDirectiveImplementer is the shipped-default PATTERN directive for the implementer role.
//
//go:embed pattern/pattern-directive-implementer.md
var PatternDirectiveImplementer []byte

// PatternDirectiveReviewFix is the shipped-default PATTERN directive for the review-fix role.
//
//go:embed pattern/pattern-directive-review-fix.md
var PatternDirectiveReviewFix []byte

// PatternDirectiveOrchestrator is the shipped-default PATTERN directive for the orchestrator role.
//
//go:embed pattern/pattern-directive-orchestrator.md
var PatternDirectiveOrchestrator []byte

// PatternDirectiveDesigner is the shipped-default PATTERN directive for the designer role.
//
//go:embed pattern/pattern-directive-designer.md
var PatternDirectiveDesigner []byte

// PatternDirectiveJudge is the shipped-default PATTERN directive for the judge role.
//
//go:embed pattern/pattern-directive-judge.md
var PatternDirectiveJudge []byte

// PatternDirectiveFixer is the shipped-default PATTERN directive for the cold gate fixer role.
//
//go:embed pattern/pattern-directive-fixer.md
var PatternDirectiveFixer []byte

// PatternFragmentChanges is the shipped-default fragment a PATTERN directive appends:
// it lists the task's declared PATTERN changes.
//
//go:embed pattern/pattern-fragment-changes.md
var PatternFragmentChanges []byte

// FrictionDirectiveImplementer is the shipped-default friction directive for the implementer role.
//
//go:embed friction/friction-directive-implementer.md
var FrictionDirectiveImplementer []byte

// FrictionDirectiveReviewFix is the shipped-default friction directive for the review-fix role.
//
//go:embed friction/friction-directive-review-fix.md
var FrictionDirectiveReviewFix []byte

// FrictionDirectiveOrchestrator is the shipped-default friction directive for the orchestrator role.
//
//go:embed friction/friction-directive-orchestrator.md
var FrictionDirectiveOrchestrator []byte

// FrictionDirectiveInterview is the shipped-default friction directive for the interview role.
//
//go:embed friction/friction-directive-interview.md
var FrictionDirectiveInterview []byte

// FrictionTemplateReflection is the reflection agent's shipped-default prompt template.
//
//go:embed friction/friction-template-reflection.md
var FrictionTemplateReflection []byte

// ShedTemplateDriver is the shed driver's shipped-default launch prompt:
// the whole procedure of the session that drives one seeded run.
//
//go:embed shed/shed-template-driver.md
var ShedTemplateDriver []byte

// ShedTemplateDriverGuide is the driver's shipped-default repair guide:
// the reference the one-shot fork a driver spawns at an error or interrupted stop reads.
//
//go:embed shed/shed-template-driver-guide.md
var ShedTemplateDriverGuide []byte

// ShedTemplateDriverNotify is the driver's shipped-default parent-notification rule for a run no batten watches.
//
//go:embed shed/shed-template-driver-notify.md
var ShedTemplateDriverNotify []byte

// ShedTemplateDriverNotifyWatched is the driver's shipped-default parent-notification rule for a run a batten watches.
//
//go:embed shed/shed-template-driver-notify-watched.md
var ShedTemplateDriverNotifyWatched []byte

// ShedTemplateTackler is the shed tackler's shipped-default opening prompt:
// the cold session that settles one stop the shed driver's rules could not.
// It escalates a stop it cannot settle to a stronger agent or the run's parent.
//
//go:embed shed/shed-template-tackler.md
var ShedTemplateTackler []byte

// ParentDirectiveParent is the shared parent directive's shipped-default variant for a run with a recorded parent.
//
//go:embed parent/parent-directive-parent.md
var ParentDirectiveParent []byte

// ParentDirectiveOperatorBan is the shipped-default operator-ban line:
// the parent variant carries it for a non-interactive role.
//
//go:embed parent/parent-directive-operator-ban.md
var ParentDirectiveOperatorBan []byte

// ParentDirectiveRunParent is the shipped-default run-parent block:
// the parent variant carries it for a role that may parent a run of its own.
//
//go:embed parent/parent-directive-run-parent.md
var ParentDirectiveRunParent []byte

// ParentDirectiveNone is the shared parent directive's shipped-default no-parent variant.
//
//go:embed parent/parent-directive-none.md
var ParentDirectiveNone []byte

// ParentDirectiveHandBack is the shared parent directive's shipped-default hand-back variant.
// It serves a role whose verdict is its only channel, and names the run's parent orch.
//
//go:embed parent/parent-directive-handback.md
var ParentDirectiveHandBack []byte

// TwillDirective is the twill directive's shipped default:
// the host-neutral procedure that has a writer review its finished record through fork lenses.
//
//go:embed twill/twill-directive.md
var TwillDirective []byte

// TwillWriterFork is the twill writer-fork part's shipped default:
// the host-neutral procedure in which one fork writes the reviewed files and the writer reviews what it wrote.
//
//go:embed twill/twill-writer-fork.md
var TwillWriterFork []byte

// TwillWriterForkGated is the twill writer-fork part's shipped default for a host whose gate checks the reviewed files:
// the writer-fork procedure with no validator run.
// A gate checks the reviewed files once the writer's turn ends.
//
//go:embed twill/twill-writer-fork-gated.md
var TwillWriterForkGated []byte

// TwillRelaunch is the twill relaunch part's shipped default:
// the host-neutral paragraphs that say what a writer relaunched around its lens spawn call does.
//
//go:embed twill/twill-relaunch.md
var TwillRelaunch []byte

// TwillJudgeCritical is the twill critical-judge part's shipped default:
// the host-neutral steps that have the writer judge each finding as a critical fixer and record each disposition.
//
//go:embed twill/twill-judge-critical.md
var TwillJudgeCritical []byte

// TwillJudgePlain is the twill plain-judge part's shipped default:
// the host-neutral steps that have the writer judge each finding and record whether it was fixed or rejected.
//
//go:embed twill/twill-judge-plain.md
var TwillJudgePlain []byte

// BeamTemplateBoardTidy is the board-tidy agent's shipped-default opening prompt:
// the cold session dobby spawns every few landings to bring the board's notes in line with what the landings built.
//
//go:embed beam/beam-template-board-tidy.md
var BeamTemplateBoardTidy []byte

// BeamTemplateIntake is the intake agent's shipped-default opening prompt:
// the cold session that takes the hub repository's open issues onto the board in its own window.
//
//go:embed beam/beam-template-intake.md
var BeamTemplateIntake []byte

// BeamFragmentBoardTidyUpkeep is the board-tidy prompt's upkeep step for the prime's agent, on the main branch.
// It has the agent run the upkeep gate call and file a board note for each failure.
//
//go:embed beam/beam-fragment-board-tidy-upkeep.md
var BeamFragmentBoardTidyUpkeep []byte

// BeamFragmentBoardTidyNoUpkeep is the board-tidy prompt's upkeep step for an agent that runs no upkeep checks.
//
//go:embed beam/beam-fragment-board-tidy-no-upkeep.md
var BeamFragmentBoardTidyNoUpkeep []byte

// BeamTemplateDescribe is the beam describer agent's shipped-default opening prompt.
// It opens the cold session a beam's dobby spawns after a member landing under a recorded pull request.
// The session rewrites the beam's change description as it now stands.
//
//go:embed beam/beam-template-describe.md
var BeamTemplateDescribe []byte

// BeamTemplatePiecer is the piecer's shipped-default opening prompt.
// It opens the cold session a worktree's dobby starts for one stop of a run it drives.
// The stop is a run notice, or the chase of a stall.
// The session settles the operational stop with the verbs its prompt names, or hands it to the orch.
//
//go:embed beam/beam-template-piecer.md
var BeamTemplatePiecer []byte

// BeamTemplateTriageAgent is the triage agent's shipped-default opening prompt.
// It opens the cold session `lym board triage start` starts for one `[dobby triage]` line or sweep line.
// The autonomy module runs the verb where the settlement table's note-to-task row gives it the line's notes.
// The session bundles the line's notes into darn or motif tasks, or skips a note, and hands the rest to the orch.
// It releases the tasks it makes where its prompt opens the release write.
//
//go:embed beam/beam-template-triage-agent.md
var BeamTemplateTriageAgent []byte

// RetroTemplateTask is the retro task's shipped-default board body.
// It is the goal of the darn task `lym retro` files: the scripts to run, the reading cap, the questions and the report.
//
//go:embed retro/retro-template-task.md
var RetroTemplateTask []byte

// RewriteTemplateTask is the shipped-default board body of the task `lym rewrite new` files.
//
//go:embed rewrite/rewrite-template-task.md
var RewriteTemplateTask []byte

// RewriteTemplateWorker is the shipped-default prompt of the worker of one rewrite block, which a lead hands it.
//
//go:embed rewrite/rewrite-template-worker.md
var RewriteTemplateWorker []byte

// SeatDirectiveChair is the chair seat block's shipped default:
// the channel rules a multi-seat step's chair works under, pulled into a seat stencil as an include.
//
//go:embed seat/seat-directive-chair.md
var SeatDirectiveChair []byte

// SeatDirectiveAdvisor is the advisor seat block's shipped default:
// the channel rules an advisor works under, pulled into a seat stencil as an include.
//
//go:embed seat/seat-directive-advisor.md
var SeatDirectiveAdvisor []byte

// SeatDirectiveWriter is the writer seat block's shipped default:
// the channel rules a writer works under, pulled into a writer seat's stencil as an include.
//
//go:embed seat/seat-directive-writer.md
var SeatDirectiveWriter []byte

// SeatDirectiveWriterChair is the writer chair seat block's shipped default:
// the channel rules the lead of a table of writer seats works under, pulled into the lead's stencil as an include.
//
//go:embed seat/seat-directive-writer-chair.md
var SeatDirectiveWriterChair []byte

// SeatDirectiveAssistant is the assistant seat block's shipped default:
// the rules an assistant works under, writing its outputs and nothing else.
// It is pulled into an assistant seat's stencil as an include.
//
//go:embed seat/seat-directive-assistant.md
var SeatDirectiveAssistant []byte

// SeatDirectiveAssistantFanned is the fanned assistant seat block's shipped default:
// the rules an assistant that runs subagents works under, writing its outputs and their reports and nothing else.
// It is pulled into that assistant's stencil as an include.
//
//go:embed seat/seat-directive-assistant-fanned.md
var SeatDirectiveAssistantFanned []byte

// SeatDirectiveAssistantChair is the assistant chair seat block's shipped default:
// how the lead of a table of assistant seats waits for each assistant's end marker.
// It is pulled into the lead's stencil as an include.
//
//go:embed seat/seat-directive-assistant-chair.md
var SeatDirectiveAssistantChair []byte

// BurlerTemplateReviewerAssisted is burler's reviewer seat stencil for a round with an assistant beside the chair:
// the reviewer stencil with the assistant chair's block.
//
//go:embed burler/burler-template-reviewer-assisted.md
var BurlerTemplateReviewerAssisted []byte

// BurlerTemplateAssistReviewer is the burler assistant reviewer seat stencil:
// the assistant seat of an assisted review round, on the engine its model-spec names.
//
//go:embed burler/burler-template-assist-reviewer.md
var BurlerTemplateAssistReviewer []byte

// BurlerTemplateAssistReviewerFanned is burler's assistant reviewer seat stencil for a fanned assistant:
// the assistant reviewer stencil with the lens reports on its write surface and the fanned assistant's block.
//
//go:embed burler/burler-template-assist-reviewer-fanned.md
var BurlerTemplateAssistReviewerFanned []byte

// BurlerAssistConsolidation is the review step's part of an assisted round:
// the chair waits for the assistant and judges its findings as one more report.
//
//go:embed burler/burler-assist-consolidation.md
var BurlerAssistConsolidation []byte

// BurlerParentConsolidation is the review step's part of a round that asked the parent orch:
// the chair waits for the parent's answer and keeps every finding of its report.
//
//go:embed burler/burler-parent-consolidation.md
var BurlerParentConsolidation []byte

// BurlerAssistClusterFan is an assistant reviewer's fanned cluster-rules part:
// its spawn and in-turn wait come from its engine's assist-fan engine block.
//
//go:embed burler/burler-assist-cluster-fan.md
var BurlerAssistClusterFan []byte

// EngineClaudeAssistFan is the Claude engine's assist-fan block:
// how an assistant reviewer on Claude runs its lens subagents inside its one turn.
//
//go:embed engine/claude/assist-fan.md
var EngineClaudeAssistFan []byte

// EngineCodexAssistFan is the Codex engine's assist-fan block:
// how an assistant reviewer on Codex runs its lens subagents inside its one turn.
//
//go:embed engine/codex/assist-fan.md
var EngineCodexAssistFan []byte

// EngineClaudeAssistReading is the Claude engine's assist-reading block:
// the reading directions an assistant reviewer on Claude follows.
//
//go:embed engine/claude/assist-reading.md
var EngineClaudeAssistReading []byte

// EngineCodexAssistReading is the Codex engine's assist-reading block:
// the reading directions an assistant reviewer on Codex follows.
//
//go:embed engine/codex/assist-reading.md
var EngineCodexAssistReading []byte

// EngineClaudeEditDirective is the Claude engine's copy of the edit directive:
// the edit rule every spawned role's opening stencil carries when its prompt launches on Claude.
//
//go:embed engine/claude/edit-directive.md
var EngineClaudeEditDirective []byte

// EngineCodexEditDirective is the Codex engine's copy of the edit directive:
// the same rule in Codex's tool wording, carried when a prompt launches on Codex.
//
//go:embed engine/codex/edit-directive.md
var EngineCodexEditDirective []byte

// EngineClaudeAwaitReady is the Claude engine's await-ready block:
// how a session on Claude runs a wait command until it answers ready.
//
//go:embed engine/claude/await-ready.md
var EngineClaudeAwaitReady []byte

// EngineCodexAwaitReady is the Codex engine's await-ready block:
// how a session on Codex runs a wait command until it answers ready.
//
//go:embed engine/codex/await-ready.md
var EngineCodexAwaitReady []byte

// EngineClaudeForkSpawn is the Claude engine's fork-spawn block:
// the phrase saying how a session on Claude spawns a fork that inherits its whole context.
//
//go:embed engine/claude/fork-spawn.md
var EngineClaudeForkSpawn []byte

// EngineCodexForkSpawn is the Codex engine's fork-spawn block:
// the phrase saying how a session on Codex spawns a fork that inherits its whole context.
//
//go:embed engine/codex/fork-spawn.md
var EngineCodexForkSpawn []byte

// EngineClaudeForkWait is the Claude engine's fork-wait block:
// how a session on Claude waits for every fork it spawned.
//
//go:embed engine/claude/fork-wait.md
var EngineClaudeForkWait []byte

// EngineCodexForkWait is the Codex engine's fork-wait block:
// how a session on Codex waits for every fork it spawned.
//
//go:embed engine/codex/fork-wait.md
var EngineCodexForkWait []byte

// EngineClaudeForkMessage is the Claude engine's fork-message block:
// the phrase saying how a session on Claude sends a message to a fork it spawned.
//
//go:embed engine/claude/fork-message.md
var EngineClaudeForkMessage []byte

// EngineCodexForkMessage is the Codex engine's fork-message block:
// the phrase saying how a session on Codex sends a message to a fork it spawned.
//
//go:embed engine/codex/fork-message.md
var EngineCodexForkMessage []byte

// EngineClaudeBackgroundCommand is the Claude engine's background-command block:
// the phrase saying how a session on Claude runs a long lym command and learns that it ended.
//
//go:embed engine/claude/background-command.md
var EngineClaudeBackgroundCommand []byte

// EngineCodexBackgroundCommand is the Codex engine's background-command block:
// the phrase saying how a session on Codex runs a long lym command and learns that it ended.
//
//go:embed engine/codex/background-command.md
var EngineCodexBackgroundCommand []byte

// EngineClaudeForegroundTimeout is the Claude engine's foreground-timeout block:
// the phrase that gives a long foreground wait command on Claude a timeout of an hour.
//
//go:embed engine/claude/foreground-timeout.md
var EngineClaudeForegroundTimeout []byte

// EngineCodexForegroundTimeout is the Codex engine's foreground-timeout block:
// the phrase that gives a long foreground wait command on Codex a timeout of an hour.
//
//go:embed engine/codex/foreground-timeout.md
var EngineCodexForegroundTimeout []byte

// EngineClaudeStandingInstructions is the Claude engine's standing-instructions block:
// the phrase naming where a session on Claude finds its standing rules.
//
//go:embed engine/claude/standing-instructions.md
var EngineClaudeStandingInstructions []byte

// EngineCodexStandingInstructions is the Codex engine's standing-instructions block:
// the phrase naming where a session on Codex finds its standing rules.
//
//go:embed engine/codex/standing-instructions.md
var EngineCodexStandingInstructions []byte

// EngineClaudeAbsolutePaths is the Claude engine's absolute-paths block:
// the line that keeps the paths a session on Claude passes to its file tools absolute.
//
//go:embed engine/claude/absolute-paths.md
var EngineClaudeAbsolutePaths []byte

// EngineCodexAbsolutePaths is the Codex engine's absolute-paths block:
// the line that keeps the paths a session on Codex passes to its file tools absolute.
//
//go:embed engine/codex/absolute-paths.md
var EngineCodexAbsolutePaths []byte

// EngineClaudeSubagentLookups is the Claude engine's subagent-lookups block:
// how a writer on Claude sends its independent lookups to fresh subagents in one batch.
//
//go:embed engine/claude/subagent-lookups.md
var EngineClaudeSubagentLookups []byte

// EngineCodexSubagentLookups is the Codex engine's subagent-lookups block:
// how a writer on Codex sends its independent lookups to fresh subagents in one batch.
//
//go:embed engine/codex/subagent-lookups.md
var EngineCodexSubagentLookups []byte

// EngineClaudeDarnSubagents is the Claude engine's darn-subagents block:
// how the darn writer on Claude hands lookups and per-package work to fresh subagents.
//
//go:embed engine/claude/darn-subagents.md
var EngineClaudeDarnSubagents []byte

// EngineCodexDarnSubagents is the Codex engine's darn-subagents block:
// how the darn writer on Codex hands lookups and per-package work to fresh subagents.
//
//go:embed engine/codex/darn-subagents.md
var EngineCodexDarnSubagents []byte

// EngineClaudeQuestionTool is the Claude engine's question-tool block:
// the name of the Claude tool that puts a question to the operator in a dialog.
//
//go:embed engine/claude/question-tool.md
var EngineClaudeQuestionTool []byte

// EngineCodexQuestionTool is the Codex engine's question-tool block:
// the name of the Codex tool that puts a question to the operator in a dialog.
//
//go:embed engine/codex/question-tool.md
var EngineCodexQuestionTool []byte

// GatefixFrameCold is the shared cold frame every gate fixer's prompt opens with:
// it is joined ahead of one caller body stencil.
//
//go:embed gatefix/gatefix-frame-cold.md
var GatefixFrameCold []byte

// GatefixBodyDarn is the job body of the cold fixer for the Darn-Write row's gate, joined behind the shared cold frame.
//
//go:embed gatefix/gatefix-body-darn.md
var GatefixBodyDarn []byte

// GatefixBodyGuards is the job body of the cold fixer for the Weave row's guard pass.
// It is joined behind the shared cold frame.
//
//go:embed gatefix/gatefix-body-guards.md
var GatefixBodyGuards []byte

// GatefixBodyPlan is the job body of the cold fixer for the Plan-Write row's gate, joined behind the shared cold frame.
//
//go:embed gatefix/gatefix-body-plan.md
var GatefixBodyPlan []byte

// GatefixBodyDiscussion is the job body of the cold fixer for the Discussion-Write row's gate:
// it is joined behind the shared cold frame.
//
//go:embed gatefix/gatefix-body-discussion.md
var GatefixBodyDiscussion []byte

// GatefixBodyCard is the job body of the cold fixer for a Webster card gate's red agent call:
// it is joined behind the shared cold frame.
//
//go:embed gatefix/gatefix-body-card.md
var GatefixBodyCard []byte

// GatefixFragmentStaleAllowlist is the rule for a guard's stale allowlist entry.
// A cold fixer updates the entry or names the choice, and never changes product behaviour to satisfy the guard.
// Every job body of a cold fixer that changes code includes it.
//
//go:embed gatefix/gatefix-fragment-stale-allowlist.md
var GatefixFragmentStaleAllowlist []byte

// GatefixFragmentFixRules is what every fixer that changes code to clear a failed gate does.
// The job body of each such fixer includes it.
//
//go:embed gatefix/gatefix-fragment-fix-rules.md
var GatefixFragmentFixRules []byte

// GatefixFragmentWhatToLeave is the rule every gate fixer follows on the failures it leaves:
// those whose fix would change a decision.
// The code fixers' rule set includes it, and so do the Discussion and plan fixers' job bodies.
//
//go:embed gatefix/gatefix-fragment-what-to-leave.md
var GatefixFragmentWhatToLeave []byte

// GatefixFragmentCommitRules is what every gate fixer that commits its fixes does with its commits and its worktree.
// The job body of each such fixer includes it.
//
//go:embed gatefix/gatefix-fragment-commit-rules.md
var GatefixFragmentCommitRules []byte

// GatefixFragmentCommitSubject is the subject, the path limit and the departure trailer of a gate fixer's commits.
// The commit-rules fragment includes it, and so does the job body of a fixer that commits only some of its edits.
//
//go:embed gatefix/gatefix-fragment-commit-subject.md
var GatefixFragmentCommitSubject []byte

// ImplementerFragmentCard is the rules every implementer follows for each card it builds, from its reads to its commit.
// The Webster implementer body and the Weaver batch prompt include it.
//
//go:embed implementer/implementer-fragment-card.md
var ImplementerFragmentCard []byte

// ImplementerFragmentReportFields is the batch report fields every implementer writes, and what each means.
// The Webster implementer body and the Weaver batch prompt include it ahead of their own fields.
//
//go:embed implementer/implementer-fragment-report-fields.md
var ImplementerFragmentReportFields []byte

// TwillFragmentWriterForkResume is the end both twill writer-fork parts share:
// the one lens review after fork0, and how a fresh, resumed or re-prompted writer goes on.
//
//go:embed twill/twill-fragment-writer-fork-resume.md
var TwillFragmentWriterForkResume []byte

// FanFragmentRun is how a session that ran one reviewer per lens saves their reports before it judges.
// The twill directive and burler's fix self-check and fanned cluster rules include it.
//
//go:embed fan/fan-fragment-run.md
var FanFragmentRun []byte

// FanFragmentDispositions is the judgment on each review finding:
// three dispositions, their order, and the grounds for a dispute.
// Burler's fix step and the twill critical judge include it.
//
//go:embed fan/fan-fragment-dispositions.md
var FanFragmentDispositions []byte

// AutonomyVerdictOrch is the forward file's instruction for an item the orch settles itself.
//
//go:embed autonomy/autonomy-verdict-orch.md
var AutonomyVerdictOrch []byte

// AutonomyVerdictOperator is the forward file's instruction for an item the orch relays to the operator.
//
//go:embed autonomy/autonomy-verdict-operator.md
var AutonomyVerdictOperator []byte

// AutonomyVerdictInfo is the forward file's instruction for an item that gives the orch no step.
//
//go:embed autonomy/autonomy-verdict-info.md
var AutonomyVerdictInfo []byte

// AutonomyKindQuestion is the rules fragment for an agent's question, filled into a forward file's instruction.
//
//go:embed autonomy/autonomy-kind-question.md
var AutonomyKindQuestion []byte

// AutonomyKindRunPost is the rules fragment for a post a run sent to its parent.
//
//go:embed autonomy/autonomy-kind-run-post.md
var AutonomyKindRunPost []byte

// AutonomyKindRunNotice is the rules fragment for a notice about a run, such as a halt, with the knock-off classes.
//
//go:embed autonomy/autonomy-kind-run-notice.md
var AutonomyKindRunNotice []byte

// AutonomyKindChase is the rules fragment for the chase of an operational stall.
//
//go:embed autonomy/autonomy-kind-chase.md
var AutonomyKindChase []byte

// AutonomyChasePosted is the closing rule of a chase whose standing stall is posted as a knock-off without the orch.
//
//go:embed autonomy/autonomy-chase-posted.md
var AutonomyChasePosted []byte

// AutonomyQuestionNarrow is the closing rule of a question the orch answers: it takes the narrower reading.
//
//go:embed autonomy/autonomy-question-narrow.md
var AutonomyQuestionNarrow []byte

// AutonomyKindGateHold is the rules fragment for the notice of a gate slot a run holds past its bound.
//
//go:embed autonomy/autonomy-kind-gate-hold.md
var AutonomyKindGateHold []byte

// AutonomyKindRunWatch is the description of a status line about a run the dobby watches.
//
//go:embed autonomy/autonomy-kind-run-watch.md
var AutonomyKindRunWatch []byte

// AutonomyKindTriage is the rules fragment for a `[dobby triage]` line.
//
//go:embed autonomy/autonomy-kind-triage.md
var AutonomyKindTriage []byte

// AutonomyKindIntake is the description of a `[dobby intake]` line.
//
//go:embed autonomy/autonomy-kind-intake.md
var AutonomyKindIntake []byte

// AutonomyKindReport is the description of a `[dobby report]` batch.
//
//go:embed autonomy/autonomy-kind-report.md
var AutonomyKindReport []byte

// AutonomyKindNotice is the description of a status line the dobby posts.
//
//go:embed autonomy/autonomy-kind-notice.md
var AutonomyKindNotice []byte

// AutonomyKindDraftOffer is the rules fragment for the module's offer of releasable drafts.
// It names the operator holds that keep a draft unreleased.
//
//go:embed autonomy/autonomy-kind-draft-offer.md
var AutonomyKindDraftOffer []byte

// AutonomyKindTidy is the rules fragment for the module's line on a board-tidy report and its removals.
//
//go:embed autonomy/autonomy-kind-tidy.md
var AutonomyKindTidy []byte

// AutonomyReachBoardAndSlack is the channel an instruction names for putting an item to the operator at full.
//
//go:embed autonomy/autonomy-reach-board-and-slack.md
var AutonomyReachBoardAndSlack []byte

// AutonomyReachPane is the channel an instruction names for putting an item to the operator at halts.
//
//go:embed autonomy/autonomy-reach-pane.md
var AutonomyReachPane []byte

// AutonomyReply is the instruction a relayed answer opens with, naming the answer's author.
//
//go:embed autonomy/autonomy-reply.md
var AutonomyReply []byte

// AutonomyReplyAnswerer is the instruction a relayed answer opens with when the relay's answerer wrote it.
//
//go:embed autonomy/autonomy-reply-answerer.md
var AutonomyReplyAnswerer []byte

// AutonomyHandOn is the note a forward file carries under a question the relay's answerer handed on.
//
//go:embed autonomy/autonomy-hand-on.md
var AutonomyHandOn []byte

// AutonomyAnswerer is the answerer's shipped-default opening prompt.
// It opens the cold session a dobby's run relay starts for one question a run's agent asked.
// The session answers the question within the run's records, or hands it on to the orch.
//
//go:embed autonomy/autonomy-answerer.md
var AutonomyAnswerer []byte

// registryEntry pairs one stencil's registered name with the embedded default bytes behind it.
type registryEntry struct {
	name string
	def  *[]byte
}

// entries is the ordered name-to-default registry,
// and `lym stencil list` prints the stencils in this order.
var entries = []registryEntry{
	{"landing-template-conflict", &LandingTemplateConflict},
	{"landing-template-describe", &LandingTemplateDescribe},
	{"landing-template-describe-review", &LandingTemplateDescribeReview},
	{"landing-template-fixer", &LandingTemplateFixer},
	{"landing-template-ahead-align", &LandingTemplateAheadAlign},
	{"landing-template-fix-review", &LandingTemplateFixReview},
	{"landing-template-pr-review", &LandingTemplatePRReview},
	{"darn-template-write", &DarnTemplateWrite},
	{"darn-fragment-make-change", &DarnFragmentMakeChange},
	{"darn-fragment-make-change-gated", &DarnFragmentMakeChangeGated},
	{"darn-fragment-measurements", &DarnFragmentMeasurements},
	{"darn-fragment-docs-and-commits", &DarnFragmentDocsAndCommits},
	{"darn-fragment-report", &DarnFragmentReport},
	{"darn-fragment-sealed-expectation", &DarnFragmentSealedExpectation},
	{"darn-fragment-bug-entry", &DarnFragmentBugEntry},
	{"operatoragent-template-start", &OperatoragentTemplateStart},
	{"sampler-template-agent", &SamplerTemplateAgent},
	{"raddle-template-agent", &RaddleTemplateAgent},
	{"drift-template-expect", &DriftTemplateExpect},
	{"drift-template-judge", &DriftTemplateJudge},
	{"loom-template-ahead-check", &LoomTemplateAheadCheck},
	{"loom-template-discussion", &LoomTemplateDiscussion},
	{"loom-template-discussion-chair", &LoomTemplateDiscussionChair},
	{"loom-template-discussion-advisor", &LoomTemplateDiscussionAdvisor},
	{"loom-directive-project-record", &LoomDirectiveProjectRecord},
	{"loom-template-plan", &LoomTemplatePlan},
	{"loom-block-plan-glyphs", &LoomBlockPlanGlyphs},
	{"loom-block-plan-format", &LoomBlockPlanFormat},
	{"loom-block-plan-overview", &LoomBlockPlanOverview},
	{"loom-block-plan-cards", &LoomBlockPlanCards},
	{"loom-template-parts", &LoomTemplateParts},
	{"loom-fragment-parts-light", &LoomFragmentPartsLight},
	{"loom-fragment-parts-medium", &LoomFragmentPartsMedium},
	{"loom-fragment-self-check-plan", &LoomFragmentSelfCheckPlan},
	{"loom-fragment-self-check-plan-gated", &LoomFragmentSelfCheckPlanGated},
	{"loom-fragment-plan-ahead", &LoomFragmentPlanAhead},
	{"loom-fragment-self-check-discussion", &LoomFragmentSelfCheckDiscussion},
	{"loom-fragment-self-check-discussion-gated", &LoomFragmentSelfCheckDiscussionGated},
	{"loom-template-part-writer", &LoomTemplatePartWriter},
	{"loom-template-parts-chair", &LoomTemplatePartsChair},
	{"loom-template-arbiter", &LoomTemplateArbiter},
	{"loom-fragment-arbiter-fix", &LoomFragmentArbiterFix},
	{"loom-fragment-arbiter-no-fix", &LoomFragmentArbiterNoFix},
	{"loom-fragment-loosened-check", &LoomFragmentLoosenedCheck},
	{"loom-fragment-tooling-names", &LoomFragmentToolingNames},
	{"loom-fragment-no-record-later", &LoomFragmentNoRecordLater},
	{"loom-fragment-test-economy", &LoomFragmentTestEconomy},
	{"loom-fragment-run-limits", &LoomFragmentRunLimits},
	{"loom-fragment-external-tools", &LoomFragmentExternalTools},
	{"loom-fragment-worktree-root", &LoomFragmentWorktreeRoot},
	{"loom-fragment-card-claims", &LoomFragmentCardClaims},
	{"loom-fragment-rename-mechanic", &LoomFragmentRenameMechanic},
	{"loom-fragment-design-write-limits", &LoomFragmentDesignWriteLimits},
	{"loom-rubric-discussion-review", &LoomRubricDiscussionReview},
	{"loom-rubric-plan-review", &LoomRubricPlanReview},
	{"loom-rubric-code-review", &LoomRubricCodeReview},
	{"loom-rubric-code-review-brief", &LoomRubricCodeReviewBrief},
	{"harden-rubric-review", &HardenRubricReview},
	{"harden-template-seed", &HardenTemplateSeed},
	{"loom-template-prior-plan", &LoomTemplatePriorPlan},
	{"burler-step-1-explore", &BurlerStep1Explore},
	{"burler-template-reviewer", &BurlerTemplateReviewer},
	{"burler-template-reviewer-assisted", &BurlerTemplateReviewerAssisted},
	{"burler-template-assist-reviewer", &BurlerTemplateAssistReviewer},
	{"burler-template-assist-reviewer-fanned", &BurlerTemplateAssistReviewerFanned},
	{"burler-assist-consolidation", &BurlerAssistConsolidation},
	{"burler-parent-consolidation", &BurlerParentConsolidation},
	{"burler-assist-cluster-fan", &BurlerAssistClusterFan},
	{"burler-template-fixer", &BurlerTemplateFixer},
	{"burler-step-review", &BurlerStepReview},
	{"burler-review-format", &BurlerReviewFormat},
	{"burler-step-fix", &BurlerStepFix},
	{"burler-focus-directive", &BurlerFocusDirective},
	{"burler-fork-reading", &BurlerForkReading},
	{"burler-diff-pieces", &BurlerDiffPieces},
	{"burler-cluster-solo", &BurlerClusterSolo},
	{"burler-cluster-fan", &BurlerClusterFan},
	{"burler-fix-self-check", &BurlerFixSelfCheck},
	{"burler-fix-check-rubric", &BurlerFixCheckRubric},
	{"bouncer-template-seed", &BouncerTemplateSeed},
	{"bouncer-template-judge", &BouncerTemplateJudge},
	{"bouncer-template-verify", &BouncerTemplateVerify},
	{"bouncer-template-escalation", &BouncerTemplateEscalation},
	{"bouncer-fragment-decide-open", &BouncerFragmentDecideOpen},
	{"bouncer-fragment-decide-capped", &BouncerFragmentDecideCapped},
	{"bouncer-fragment-decision", &BouncerFragmentDecision},
	{"bouncer-fragment-parent-review", &BouncerFragmentParentReview},
	{"bouncer-template-parent-notice", &BouncerTemplateParentNotice},
	{"webster-template-master", &WebsterTemplateMaster},
	{"webster-body-verify-fix", &WebsterBodyVerifyFix},
	{"webster-prefix-verify-fix-fork", &WebsterPrefixVerifyFixFork},
	{"webster-template-plan-fix", &WebsterTemplatePlanFix},
	{"webster-prefix-fork", &WebsterPrefixFork},
	{"webster-prefix-recovery", &WebsterPrefixRecovery},
	{"webster-body-implementer", &WebsterBodyImplementer},
	{"webster-fragment-card-fixer", &WebsterFragmentCardFixer},
	{"weaver-template-batch", &WeaverTemplateBatch},
	{"weaver-body-verify-fix", &WeaverBodyVerifyFix},
	{"implementer-fragment-card", &ImplementerFragmentCard},
	{"implementer-fragment-report-fields", &ImplementerFragmentReportFields},
	{"orch-template-start", &OrchTemplateStart},
	{"orch-template-handoff", &OrchTemplateHandoff},
	{"orch-template-resume", &OrchTemplateResume},
	{"orch-template-handoff-soft", &OrchTemplateHandoffSoft},
	{"orch-template-defer-refused", &OrchTemplateDeferRefused},
	{"orch-template-compact", &OrchTemplateCompact},
	{"orch-template-note", &OrchTemplateNote},
	{"orch-template-reload", &OrchTemplateReload},
	{"orch-template-restart", &OrchTemplateRestart},
	{"orch-template-usage-limit-wake", &OrchTemplateUsageLimitWake},
	{"orch-template-exit-relaunch", &OrchTemplateExitRelaunch},
	{"pattern-directive-implementer", &PatternDirectiveImplementer},
	{"pattern-directive-review-fix", &PatternDirectiveReviewFix},
	{"pattern-directive-orchestrator", &PatternDirectiveOrchestrator},
	{"pattern-directive-designer", &PatternDirectiveDesigner},
	{"pattern-directive-judge", &PatternDirectiveJudge},
	{"pattern-directive-fixer", &PatternDirectiveFixer},
	{"pattern-fragment-changes", &PatternFragmentChanges},
	{"friction-directive-implementer", &FrictionDirectiveImplementer},
	{"friction-directive-review-fix", &FrictionDirectiveReviewFix},
	{"friction-directive-orchestrator", &FrictionDirectiveOrchestrator},
	{"friction-directive-interview", &FrictionDirectiveInterview},
	{"friction-template-reflection", &FrictionTemplateReflection},
	{"shed-template-driver", &ShedTemplateDriver},
	{"shed-template-driver-guide", &ShedTemplateDriverGuide},
	{"shed-template-driver-notify", &ShedTemplateDriverNotify},
	{"shed-template-driver-notify-watched", &ShedTemplateDriverNotifyWatched},
	{"shed-template-tackler", &ShedTemplateTackler},
	{"parent-directive-parent", &ParentDirectiveParent},
	{"parent-directive-operator-ban", &ParentDirectiveOperatorBan},
	{"parent-directive-run-parent", &ParentDirectiveRunParent},
	{"parent-directive-none", &ParentDirectiveNone},
	{"parent-directive-handback", &ParentDirectiveHandBack},
	{"twill-directive", &TwillDirective},
	{"twill-writer-fork", &TwillWriterFork},
	{"twill-writer-fork-gated", &TwillWriterForkGated},
	{"twill-relaunch", &TwillRelaunch},
	{"twill-judge-critical", &TwillJudgeCritical},
	{"twill-judge-plain", &TwillJudgePlain},
	{"twill-fragment-writer-fork-resume", &TwillFragmentWriterForkResume},
	{"fan-fragment-run", &FanFragmentRun},
	{"fan-fragment-dispositions", &FanFragmentDispositions},
	{"seat-directive-chair", &SeatDirectiveChair},
	{"seat-directive-advisor", &SeatDirectiveAdvisor},
	{"seat-directive-writer", &SeatDirectiveWriter},
	{"seat-directive-writer-chair", &SeatDirectiveWriterChair},
	{"seat-directive-assistant", &SeatDirectiveAssistant},
	{"seat-directive-assistant-fanned", &SeatDirectiveAssistantFanned},
	{"seat-directive-assistant-chair", &SeatDirectiveAssistantChair},
	{"engine/claude/assist-fan", &EngineClaudeAssistFan},
	{"engine/codex/assist-fan", &EngineCodexAssistFan},
	{"engine/claude/assist-reading", &EngineClaudeAssistReading},
	{"engine/codex/assist-reading", &EngineCodexAssistReading},
	{"engine/claude/edit-directive", &EngineClaudeEditDirective},
	{"engine/codex/edit-directive", &EngineCodexEditDirective},
	{"engine/claude/fork-spawn", &EngineClaudeForkSpawn},
	{"engine/codex/fork-spawn", &EngineCodexForkSpawn},
	{"engine/claude/await-ready", &EngineClaudeAwaitReady},
	{"engine/codex/await-ready", &EngineCodexAwaitReady},
	{"engine/claude/fork-wait", &EngineClaudeForkWait},
	{"engine/codex/fork-wait", &EngineCodexForkWait},
	{"engine/claude/fork-message", &EngineClaudeForkMessage},
	{"engine/codex/fork-message", &EngineCodexForkMessage},
	{"engine/claude/background-command", &EngineClaudeBackgroundCommand},
	{"engine/codex/background-command", &EngineCodexBackgroundCommand},
	{"engine/claude/foreground-timeout", &EngineClaudeForegroundTimeout},
	{"engine/codex/foreground-timeout", &EngineCodexForegroundTimeout},
	{"engine/claude/standing-instructions", &EngineClaudeStandingInstructions},
	{"engine/codex/standing-instructions", &EngineCodexStandingInstructions},
	{"engine/claude/absolute-paths", &EngineClaudeAbsolutePaths},
	{"engine/codex/absolute-paths", &EngineCodexAbsolutePaths},
	{"engine/claude/subagent-lookups", &EngineClaudeSubagentLookups},
	{"engine/codex/subagent-lookups", &EngineCodexSubagentLookups},
	{"engine/claude/darn-subagents", &EngineClaudeDarnSubagents},
	{"engine/codex/darn-subagents", &EngineCodexDarnSubagents},
	{"engine/claude/question-tool", &EngineClaudeQuestionTool},
	{"engine/codex/question-tool", &EngineCodexQuestionTool},
	{"beam-template-board-tidy", &BeamTemplateBoardTidy},
	{"beam-fragment-board-tidy-upkeep", &BeamFragmentBoardTidyUpkeep},
	{"beam-fragment-board-tidy-no-upkeep", &BeamFragmentBoardTidyNoUpkeep},
	{"beam-template-intake", &BeamTemplateIntake},
	{"beam-template-describe", &BeamTemplateDescribe},
	{"beam-template-piecer", &BeamTemplatePiecer},
	{"beam-template-triage-agent", &BeamTemplateTriageAgent},
	{"retro-template-task", &RetroTemplateTask},
	{"rewrite-template-task", &RewriteTemplateTask},
	{"rewrite-template-worker", &RewriteTemplateWorker},
	{"gatefix-frame-cold", &GatefixFrameCold},
	{"gatefix-body-darn", &GatefixBodyDarn},
	{"gatefix-body-guards", &GatefixBodyGuards},
	{"gatefix-body-plan", &GatefixBodyPlan},
	{"gatefix-body-discussion", &GatefixBodyDiscussion},
	{"gatefix-body-card", &GatefixBodyCard},
	{"gatefix-fragment-stale-allowlist", &GatefixFragmentStaleAllowlist},
	{"gatefix-fragment-fix-rules", &GatefixFragmentFixRules},
	{"gatefix-fragment-what-to-leave", &GatefixFragmentWhatToLeave},
	{"gatefix-fragment-commit-rules", &GatefixFragmentCommitRules},
	{"gatefix-fragment-commit-subject", &GatefixFragmentCommitSubject},
	{"autonomy-verdict-orch", &AutonomyVerdictOrch},
	{"autonomy-verdict-operator", &AutonomyVerdictOperator},
	{"autonomy-verdict-info", &AutonomyVerdictInfo},
	{"autonomy-kind-question", &AutonomyKindQuestion},
	{"autonomy-kind-run-post", &AutonomyKindRunPost},
	{"autonomy-kind-run-notice", &AutonomyKindRunNotice},
	{"autonomy-kind-chase", &AutonomyKindChase},
	{"autonomy-chase-posted", &AutonomyChasePosted},
	{"autonomy-question-narrow", &AutonomyQuestionNarrow},
	{"autonomy-kind-gate-hold", &AutonomyKindGateHold},
	{"autonomy-kind-run-watch", &AutonomyKindRunWatch},
	{"autonomy-kind-triage", &AutonomyKindTriage},
	{"autonomy-kind-intake", &AutonomyKindIntake},
	{"autonomy-kind-report", &AutonomyKindReport},
	{"autonomy-kind-notice", &AutonomyKindNotice},
	{"autonomy-kind-draft-offer", &AutonomyKindDraftOffer},
	{"autonomy-kind-tidy", &AutonomyKindTidy},
	{"autonomy-reach-board-and-slack", &AutonomyReachBoardAndSlack},
	{"autonomy-reach-pane", &AutonomyReachPane},
	{"autonomy-reply", &AutonomyReply},
	{"autonomy-reply-answerer", &AutonomyReplyAnswerer},
	{"autonomy-hand-on", &AutonomyHandOn},
	{"autonomy-answerer", &AutonomyAnswerer},
}

// roleOpeningStencils maps each spawned role other than the orch to the stencils that open its session.
// A key names a role with any segment prefix left off: a review segment's session carries `<prefix>-<key>`.
// Each stencil carries both the parent directive marker and the edit directive marker.
// `parentdirective_test.go` enforces that.
var roleOpeningStencils = map[string][]string{
	"driver":               {"shed-template-driver"},
	"arbiter":              {"loom-template-arbiter"},
	"tackler":              {"shed-template-tackler"},
	"discussion":           {"loom-template-discussion-chair"},
	"discussion-advisor":   {"loom-template-discussion-advisor"},
	"plan":                 {"loom-template-plan"},
	"webster-master":       {"webster-template-master"},
	"weaver":               {"weaver-template-batch"},
	"webster-recovery":     {"webster-prefix-recovery"},
	"verify-fixer":         {"gatefix-frame-cold"},
	"plan-fixer":           {"webster-template-plan-fix"},
	"gate-fixer":           {"gatefix-frame-cold"},
	"burler-review":        {"burler-template-reviewer", "burler-template-reviewer-assisted"},
	"burler-review-assist": {"burler-template-assist-reviewer", "burler-template-assist-reviewer-fanned"},
	"burler-fix":           {"burler-template-fixer"},
	"conflict":             {"landing-template-conflict"},
	"fixer":                {"landing-template-fixer"},
	"ahead-align":          {"landing-template-ahead-align"},
	"fix-reviewer":         {"landing-template-fix-review"},
	"pr-reviewer":          {"landing-template-pr-review"},
	"bouncer-judge":        {"bouncer-template-judge"},
	"bouncer-verify":       {"bouncer-template-verify"},
	"bouncer-seed":         {"bouncer-template-seed", "harden-template-seed"},
	"friction":             {"friction-template-reflection"},
	"describe":             {"landing-template-describe"},
	"darn":                 {"darn-template-write"},
	"agent":                {"operatoragent-template-start"},
	"sampler":              {"sampler-template-agent"},
	"raddle":               {"raddle-template-agent"},
	"drift-expect":         {"drift-template-expect"},
	"drift-judge":          {"drift-template-judge"},
	"ahead-check":          {"loom-template-ahead-check"},
	"board-tidy":           {"beam-template-board-tidy"},
	"intake":               {"beam-template-intake"},
	"beam-describe":        {"beam-template-describe"},
	"piecer":               {"beam-template-piecer"},
	"triage":               {"beam-template-triage-agent"},
	"answerer":             {"autonomy-answerer"},
}

// askOperatorPhrases is the closed list of phrases that tell an agent to put a question to the operator in its pane.
var askOperatorPhrases = []string{
	"ask the operator",
	"ask the user",
	"ask the human",
	"ask your operator",
	"check with the operator",
	"confirm with the operator",
}

// editRulePhrases is the closed list of phrases distinctive to the edit rule's statement, matched case-insensitively.
var editRulePhrases = []string{
	"never by shell",
	"heredoc",
	"edit or write",
}

// askOperatorBounds are the words that make an ask-the-operator sentence a prohibition rather than an instruction.
var askOperatorBounds = []string{
	"do not",
	"don't",
	"never",
	"must not",
	"may not",
	"before",
}

// registry implements stencilstore.Registry over the stencils this package embeds.
type registry struct{}

// Names returns every registered stencil's name, in declaration order.
func (registry) Names() []string {
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.name
	}
	return names
}

// Default returns name's shipped default content, and whether name is a known stencil.
func (registry) Default(name string) ([]byte, bool) {
	for _, e := range entries {
		if e.name == name {
			return *e.def, true
		}
	}
	return nil, false
}

// Registry returns the stencilstore.Registry backed by this package's embedded defaults.
// No engine imports this package outside its tests.
// An engine reads a stencil at call time via stencilstore.Read.
// This package registers the registry with stencilstore at init.
// A read can then detect a board copy that a newer binary wrote.
func Registry() stencilstore.Registry {
	return registry{}
}

// init registers the embedded defaults with stencilstore,
// so a read can refuse a board copy a newer binary wrote instead of rendering text this binary does not understand.
func init() {
	stencilstore.RegisterShipped(Registry())
}

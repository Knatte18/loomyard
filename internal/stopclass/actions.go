// actions.go declares the autonomy actions, their setting keys and the action rows of the settlement table, and Decide.

package stopclass

import (
	"fmt"
	"slices"
	"strings"
)

// Action names one row of the settlement table's action rows: a step whose taker depends on the autonomy level.
type Action string

// SettingKey is a symbolic id for a config key an action row's text names.
// The package names no config key itself: a caller maps each id to the key's display name.
type SettingKey string

// The actions, one per action row.
const (
	// ActionResume is resuming a halted run, ruling a circling stop or running a goto.
	ActionResume Action = "resume"
	// ActionDecisionAdd is recording a design choice with `lym loom decision add`.
	ActionDecisionAdd Action = "decision-add"
	// ActionDesignQuestion is answering an agent's design question.
	ActionDesignQuestion Action = "design-question"
	// ActionAcceptClean is accepting a review round with no open BLOCKING finding and a green gate.
	ActionAcceptClean Action = "accept-clean"
	// ActionAcceptHeld is accepting a review round over an open BLOCKING finding, a red gate or an unreadable input.
	ActionAcceptHeld Action = "accept-held"
	// ActionBudgetAccept is the arbiter accepting a review round past its spent budget.
	ActionBudgetAccept Action = "budget-accept"
	// ActionBlockingEscalate is the Bouncer handing a round past its spent budget to the run's parent.
	// The round is not accepted.
	ActionBlockingEscalate Action = "blocking-escalate"
	// ActionScopeNote is filing a scope change as a board note and letting the run finish.
	ActionScopeNote Action = "scope-note"
	// ActionCancel is giving a run up with `lym batten cancel`.
	ActionCancel Action = "cancel"
	// ActionHold is holding a run with `lym tender pause --hold`.
	ActionHold Action = "hold"
	// ActionDarnFromTriage is bundling triaged notes into a darn task.
	// Where lym takes it, the notes go to the triage agent.
	ActionDarnFromTriage Action = "darn-from-triage"
	// ActionDarnFromNote is bundling a note triage did not take into a darn task.
	// Where lym takes it, the note goes to the triage agent on a sweep line.
	ActionDarnFromNote Action = "darn-from-note"
	// ActionReleaseDraft is releasing a draft task.
	// Where the orch takes it, the autonomy module offers it each releasable draft task, and the orch judges the release.
	// A triage line there also asks the orch to release each task it makes in the same step,
	// and a triage agent that takes the line releases the tasks it makes itself.
	// A line of several notes asks so only where the orch takes it for the project bundled fixes go to as well.
	ActionReleaseDraft Action = "release-draft"
	// ActionFileRecurring is filing and releasing the task a recurring note owes its period.
	ActionFileRecurring Action = "file-recurring"
	// ActionQueueMove is moving a task in the start queue.
	ActionQueueMove Action = "queue-move"
	// ActionPromoteSketch is promoting a motif run's Sketch to its raddle run.
	ActionPromoteSketch Action = "promote-sketch"
	// ActionDiscussion is running a Discussion with no operator interview.
	ActionDiscussion Action = "discussion"
	// ActionRaddleProposal is approving a raddle proposal at Raddle-Write, which files it.
	ActionRaddleProposal Action = "raddle-proposal"
	// ActionMotifFromNote is making a motif task of a note that the entry-type rule set gives one.
	// Where lym takes it, the note goes to the triage agent on a sweep line.
	ActionMotifFromNote Action = "motif-from-note"
	// ActionTaskFromNote is the orch's own triage of notes.
	// It bundles notes into a draft task, promotes a note to one, or sets `triage_skip` on a note.
	ActionTaskFromNote Action = "task-from-note"
	// ActionFeatureNote is making a task of a note labelled `feature`, or releasing a draft task so labelled.
	// A feature needs design and the operator's input.
	// Where the row reads operator, lym's triage leaves such a note out.
	ActionFeatureNote Action = "feature-note"
	// ActionResearchNote is the orch promoting a note labelled `research` that waits on no open entry.
	// It also covers releasing the task the note becomes.
	ActionResearchNote Action = "research-note"
	// ActionNoteRemoveMerge is removing a note, or merging notes into one entry.
	ActionNoteRemoveMerge Action = "note-remove-merge"
	// ActionProjectOrWide is making a project, or setting profile wide.
	ActionProjectOrWide Action = "project-or-wide"
	// ActionProfileOrProject is giving an entry a profile or a project, or taking it out of a project.
	// It counts only when the profile's block or the project's chain sets autonomy.
	ActionProfileOrProject Action = "profile-or-project"
	// ActionProfileTriageKeys is giving an entry a profile or a project, or taking it out of a project.
	// It counts only when the profile's block or the project's chain sets a triage key.
	ActionProfileTriageKeys Action = "profile-triage-keys"
	// ActionSetAutonomy is setting the autonomy key, in a worktree's beam.yaml or a task's run_settings.
	ActionSetAutonomy Action = "set-autonomy"
	// ActionSetTriageKeys is setting a triage key, in a worktree's beam.yaml or a task's run_settings.
	ActionSetTriageKeys Action = "set-triage-keys"
	// ActionSetOtherKey is setting any other per-worktree config key or run_settings key.
	ActionSetOtherKey Action = "set-other-key"
	// ActionSetCapacity is setting a key that bounds how much work runs at once or where gate runs go.
	ActionSetCapacity Action = "set-capacity"
	// ActionSetHubWideKey is setting any other hub-wide config key.
	ActionSetHubWideKey Action = "set-hub-wide-key"
	// ActionHeddleRule is setting or removing one of the hub's heddle instruction entries.
	ActionHeddleRule Action = "heddle-rule"
	// ActionEndReview is ending a pull request's review, or landing a beam.
	ActionEndReview Action = "end-review"
	// ActionAdopt is taking runs over from another machine with `lym adopt`, never with `--take-hold`.
	ActionAdopt Action = "adopt"
	// ActionOtherHub is setting up another hub, writing its board, or asking its orch by mail to start work.
	ActionOtherHub Action = "other-hub"
	// ActionOrchChoice is the orch picking among the options it would put to the operator.
	// It also covers a step no other row covers, bar the steps its text names, which stay the operator's.
	ActionOrchChoice Action = "orch-choice"
	// ActionChase is chasing the orch over an unsettled stall.
	ActionChase Action = "chase"
	// ActionKnockOff is posting a stall still standing after its second chase to Slack as a knock-off.
	ActionKnockOff Action = "knock-off"
	// ActionIntake is listing the hub's open issues and starting the intake agent on a timer.
	ActionIntake Action = "intake"
	// ActionIntakeByOrch is the orch starting the intake agent over the hub repository's open issues.
	ActionIntakeByOrch Action = "intake-by-orch"
	// ActionVetIssue is vetting an issue an account the hub does not trust wrote to, which lets intake import it.
	// It also covers listing an account as trusted, which lets intake import its issues with no vetting.
	ActionVetIssue Action = "vet-issue"
	// ActionDriftJudge is a Drift judge ruling with the run's parent and never an operator interview.
	ActionDriftJudge Action = "drift-judge"
	// ActionBeamDrained is posting `[beam drained]` to the orch once a beam's work is done.
	ActionBeamDrained Action = "beam-drained"
	// ActionOrchWake is how a run event of a batchable class reaches the orch:
	// a wake at once, or a line of the batched report its setting key lists the class for.
	ActionOrchWake Action = "orch-wake"
	// ActionArbiterRuling is the arbiter ruling a decision finding the record does not settle, after the scope closed.
	ActionArbiterRuling Action = "arbiter-ruling"
	// ActionHardCapExtend is one extra review round at the hard cap with an open BLOCKING finding.
	ActionHardCapExtend Action = "hard-cap-extend"
	// ActionTacklerHandBack is the arbiter taking a tackler's hand-back before the orch.
	ActionTacklerHandBack Action = "tackler-hand-back"
	// ActionLandingRerun is lym re-running a landing halted on transient failures only.
	ActionLandingRerun Action = "landing-rerun"
	// ActionNudgeAwait is the dobby nudging the agent holding a stalled row through creel and reading its reply itself.
	// It comes before a piecer or the orch takes the stall.
	ActionNudgeAwait Action = "nudge-await"
	// ActionPiecerStart is the dobby starting a cold piecer for a run notice or a chase in place of the orch's wake.
	ActionPiecerStart Action = "piecer-start"
	// ActionPiecerResume is a piecer resuming a run with `lym loom resume`.
	ActionPiecerResume Action = "piecer-resume"
	// ActionPiecerRespawn is a piecer bringing a dead driver or a session stalled on an API error back.
	ActionPiecerRespawn Action = "piecer-respawn"
	// ActionPiecerNudge is a piecer nudging an agent of a run through creel.
	ActionPiecerNudge Action = "piecer-nudge"
	// ActionPiecerGoto is a piecer moving a run back onto a row with `lym loom goto`.
	ActionPiecerGoto Action = "piecer-goto"
	// ActionPiecerHold is a piecer holding a run with `lym tender pause --hold`.
	ActionPiecerHold Action = "piecer-hold"
	// ActionTriageAgentStart is the dobby starting a cold triage agent for a `[dobby triage]` line in place of the orch.
	ActionTriageAgentStart Action = "triage-agent-start"
	// ActionTriageAgentDarn is a triage agent making darn or motif tasks from its line's notes.
	// A note waiting on a task is made a task too.
	// Where the release-draft row gives the release, the agent also sets each task's depends_on and releases it.
	// It never releases a feature task.
	ActionTriageAgentDarn Action = "triage-agent-darn"
	// ActionTriageAgentSkip is a triage agent setting `triage_skip` with its reason on a note of its line.
	ActionTriageAgentSkip Action = "triage-agent-skip"
	// ActionAutonomyRoute is routing a run's post or a dobby line to the autonomy module of the run's own dobby.
	// The orch is not the recipient.
	ActionAutonomyRoute Action = "autonomy-route"
	// ActionTidyRemoveNote is the board-tidy agent removing a note whose work a landed task's commit already did.
	ActionTidyRemoveNote Action = "tidy-remove-note"
	// ActionHeldRoundHold is lym holding a run over a review round that no accept or continue passes.
	// It also holds a run whose halt the table leaves to the operator.
	ActionHeldRoundHold Action = "held-round-hold"
	// ActionAnswererStart is the autonomy module starting a cold answerer for a run agent's question in place of the orch.
	ActionAnswererStart Action = "answerer-start"
)

// The setting keys an action row's text or setting verdict names.
const (
	// KeyAutonomy is the autonomy level key.
	KeyAutonomy SettingKey = "autonomy"
	// KeyAutonomyCells is the key that holds the operator's overrides of single cells of the table.
	KeyAutonomyCells SettingKey = "autonomy-cells"
	// KeyTriageCadence is the key for how often triage runs.
	KeyTriageCadence SettingKey = "triage-cadence"
	// KeyTriageTypes is the key for which note types triage takes.
	KeyTriageTypes SettingKey = "triage-types"
	// KeyTriageQuietMin is the key for the minutes with no new note after which a triage batch goes.
	KeyTriageQuietMin SettingKey = "triage-quiet-min"
	// KeyTriageBatchMin is the key for the most minutes a note waits for a triage batch.
	KeyTriageBatchMin SettingKey = "triage-batch-min"
	// KeyTriageBatchCount is the key for how many notes a triage batch holds.
	KeyTriageBatchCount SettingKey = "triage-batch-count"
	// KeyDiscussionInteractive is the key that has a Discussion interview the operator.
	KeyDiscussionInteractive SettingKey = "discussion-interactive"
	// KeyRaddleAutoApprove is the key that has a raddle proposal approve itself.
	KeyRaddleAutoApprove SettingKey = "raddle-auto-approve"
	// KeyDriftJudgeAskParent is the key that has a Drift judge rule with the run's parent.
	KeyDriftJudgeAskParent SettingKey = "drift-judge-ask-parent"
	// KeyOrchWakeBatched is the key that lists the event classes the batched report carries in place of a wake.
	KeyOrchWakeBatched SettingKey = "orch-wake-batched"
	// KeyReportBatchMin is the key for the minutes between two batched reports.
	KeyReportBatchMin SettingKey = "report-batch-min"
	// KeyMaxRuns is the key for how many runs a dobby drives at once.
	KeyMaxRuns SettingKey = "max-runs"
	// KeyGateHost is the key for where a task's gate tier runs go.
	KeyGateHost SettingKey = "gate-host"
	// KeyIntakeTrustedLogins is the key that lists the further accounts intake trusts as the operator's own.
	KeyIntakeTrustedLogins SettingKey = "intake-trusted-logins"
)

// reportsCell is how a rendered cell reads where the orch takes the action and then reports it to the operator.
const reportsCell = string(VerdictOrch) + ", reports"

// enforcement says what holds a row's cells.
// It is the code that asks Decide, or the shipped file whose rule points at the table.
// The empty value is no enforcement, which a row must never carry.
type enforcement string

// The values of enforcement.
const (
	// enforcedByCode is a row whose every cell production Go outside this package acts on after asking Decide.
	enforcedByCode enforcement = "code"
	// enforcedByOrchRole is a row the orch honours by reading the table, through the orch's role text.
	enforcedByOrchRole enforcement = "contracts/orchrole/orch-role.md"
	// enforcedByRoleTriage is a row the orch honours through the triage role text.
	enforcedByRoleTriage enforcement = "contracts/orchrole/role-triage.md"
	// enforcedByRoleIntake is a row the orch honours through the intake role text.
	enforcedByRoleIntake enforcement = "contracts/orchrole/role-intake.md"
	// enforcedByRoleBeams is a row the orch honours through the beams role text.
	enforcedByRoleBeams enforcement = "contracts/orchrole/role-beams.md"
	// enforcedByBoardPolicy is a row an agent honours through the board policy instructions.
	enforcedByBoardPolicy enforcement = "internal/heddleengine/board-policy.md"
)

// actionRow is one action row.
// It holds the row's text, the keys the text names and a verdict per level.
// It also holds the key a setting verdict names and the verdict given when the level does not read it.
// Last, it holds what enforces the row.
type actionRow struct {
	// enforcedBy is what holds the row's cells: enforcedByCode, or the shipped file whose rule points at the table.
	enforcedBy enforcement
	// text describes the action; each %s is filled by the display name of the next key in keys.
	text string
	// keys are the setting keys text names, in placeholder order.
	keys []SettingKey
	// off, halts and full are the row's verdicts at each level.
	off, halts, full Verdict
	// reports has the orch report the action to the operator after it takes it, at each level whose verdict is the orch:
	// the operator stays told of what the orch decided in their place.
	reports bool
	// settingKey is the key a VerdictSetting cell names; empty when no cell is a setting.
	settingKey SettingKey
	// unread is the verdict the row answers when the level did not read, whatever overrides were read.
	unread Verdict
	// noOverride closes every cell of the row to overrides, though each verdict is one an override could give.
	noOverride bool
}

// actionOrder lists the actions in the order of the table's rows.
var actionOrder = []Action{
	ActionResume, ActionDecisionAdd, ActionDesignQuestion, ActionAcceptClean, ActionAcceptHeld, ActionBudgetAccept,
	ActionBlockingEscalate,
	ActionScopeNote, ActionCancel, ActionHold, ActionDarnFromTriage, ActionDarnFromNote, ActionReleaseDraft,
	ActionFileRecurring, ActionQueueMove, ActionPromoteSketch, ActionDiscussion, ActionRaddleProposal,
	ActionMotifFromNote, ActionTaskFromNote, ActionFeatureNote, ActionResearchNote, ActionNoteRemoveMerge, ActionProjectOrWide,
	ActionProfileOrProject,
	ActionProfileTriageKeys, ActionSetAutonomy, ActionSetTriageKeys, ActionSetOtherKey, ActionSetCapacity, ActionSetHubWideKey, ActionHeddleRule,
	ActionEndReview, ActionAdopt, ActionOtherHub, ActionOrchChoice, ActionChase, ActionKnockOff, ActionIntake, ActionIntakeByOrch,
	ActionVetIssue,
	ActionDriftJudge, ActionBeamDrained, ActionOrchWake, ActionArbiterRuling, ActionHardCapExtend,
	ActionTacklerHandBack, ActionLandingRerun, ActionNudgeAwait, ActionPiecerStart, ActionPiecerResume, ActionPiecerRespawn, ActionPiecerNudge,
	ActionPiecerGoto, ActionPiecerHold, ActionTriageAgentStart, ActionTriageAgentDarn, ActionTriageAgentSkip,
	ActionAutonomyRoute, ActionTidyRemoveNote, ActionHeldRoundHold, ActionAnswererStart,
}

// actionTable is the action rows of the settlement table, one per action.
var actionTable = map[Action]actionRow{
	ActionResume: {
		text: "resume a halted run, rule a circling stop, run a goto",
		off:  VerdictOperator, halts: VerdictOrch, full: VerdictOrch, reports: true, unread: VerdictOperator,
		enforcedBy: enforcedByOrchRole,
	},
	ActionDecisionAdd: {
		text: "record a design choice with `lym loom decision add`",
		off:  VerdictOperator, halts: VerdictOrch, full: VerdictOrch, unread: VerdictOperator,
		enforcedBy: enforcedByOrchRole,
	},
	ActionDesignQuestion: {
		text: "answer an agent's design question",
		off:  VerdictOperator, halts: VerdictOrch, full: VerdictOrch, reports: true, unread: VerdictOperator,
		enforcedBy: enforcedByOrchRole,
	},
	ActionAcceptClean: {
		text: "accept a review round with no open BLOCKING finding and a green gate",
		off:  VerdictOperator, halts: VerdictOrch, full: VerdictOrch, unread: VerdictOperator,
		enforcedBy: enforcedByOrchRole,
	},
	ActionAcceptHeld: {
		text: "accept a review round over an open BLOCKING finding, a red gate or an input that could not be read",
		off:  VerdictOperator, halts: VerdictOrch, full: VerdictOrch, reports: true, unread: VerdictHeld,
		enforcedBy: enforcedByOrchRole,
	},
	ActionBudgetAccept: {
		text: "the arbiter accepts a review round past its spent budget",
		off:  VerdictNone, halts: VerdictLym, full: VerdictNone, unread: VerdictNone,
		enforcedBy: enforcedByCode,
	},
	ActionBlockingEscalate: {
		text: "hand a round past its spent budget with an open BLOCKING finding, a red gate or an unreadable input " +
			"to the run's parent instead of accepting it",
		off: VerdictNone, halts: VerdictNone, full: VerdictLym, unread: VerdictLym,
		enforcedBy: enforcedByCode,
	},
	ActionScopeNote: {
		text: "file a scope change as a board note and let the run finish",
		off:  VerdictOperator, halts: VerdictOrch, full: VerdictOrch, reports: true, unread: VerdictOperator,
		enforcedBy: enforcedByOrchRole,
	},
	ActionCancel: {
		text: "give a run up with `lym batten cancel`",
		off:  VerdictOperator, halts: VerdictOperator, full: VerdictOrch, reports: true, unread: VerdictOperator,
		enforcedBy: enforcedByOrchRole,
	},
	ActionHold: {
		text: "hold a run with `lym tender pause --hold`",
		off:  VerdictOrch, halts: VerdictOrch, full: VerdictOrch, unread: VerdictOrch,
		enforcedBy: enforcedByOrchRole,
	},
	ActionDarnFromTriage: {
		text: "hand triaged notes to the triage agent, to bundle into a darn task",
		off:  VerdictOperator, halts: VerdictOperator, full: VerdictLym, unread: VerdictOperator,
		enforcedBy: enforcedByRoleTriage,
	},
	ActionDarnFromNote: {
		text: "hand a note triage did not take to the triage agent, to bundle into a darn task",
		off:  VerdictOperator, halts: VerdictOperator, full: VerdictLym, unread: VerdictOperator,
		enforcedBy: enforcedByRoleTriage,
	},
	ActionReleaseDraft: {
		text: "release a draft task the autonomy module offers or a triage line asks to release, " +
			"when its body records no operator hold and it carries no `feature` label; " +
			"a triage agent that takes the line releases the tasks it makes itself",
		off: VerdictOperator, halts: VerdictOperator, full: VerdictOrch, reports: true, unread: VerdictOperator,
		enforcedBy: enforcedByBoardPolicy,
	},
	ActionFileRecurring: {
		text: "file and release the task a recurring note owes its period",
		off:  VerdictLym, halts: VerdictLym, full: VerdictLym, unread: VerdictLym,
		enforcedBy: enforcedByCode,
	},
	ActionQueueMove: {
		text: "move a task in the start queue",
		off:  VerdictOperator, halts: VerdictOrch, full: VerdictOrch, reports: true, unread: VerdictOperator,
		enforcedBy: enforcedByOrchRole,
	},
	ActionPromoteSketch: {
		text: "promote a motif run's Sketch to its raddle run",
		off:  VerdictOperator, halts: VerdictOrch, full: VerdictOrch, unread: VerdictOperator,
		enforcedBy: enforcedByOrchRole,
	},
	ActionDiscussion: {
		text: "run a Discussion with no operator interview; %s decides at the level off",
		keys: []SettingKey{KeyDiscussionInteractive},
		off:  VerdictSetting, halts: VerdictLym, full: VerdictLym, settingKey: KeyDiscussionInteractive, unread: VerdictSetting,
		enforcedBy: enforcedByCode,
	},
	ActionRaddleProposal: {
		text: "approve a raddle proposal at Raddle-Write, which files it; %s decides at the level off",
		keys: []SettingKey{KeyRaddleAutoApprove},
		off:  VerdictSetting, halts: VerdictOrch, full: VerdictOrch, settingKey: KeyRaddleAutoApprove, unread: VerdictSetting,
		enforcedBy: enforcedByOrchRole,
	},
	ActionMotifFromNote: {
		text: "hand a note the rule set makes a motif task to the triage agent, as a task of its own",
		off:  VerdictOperator, halts: VerdictOperator, full: VerdictLym, unread: VerdictOperator,
		enforcedBy: enforcedByRoleTriage,
	},
	ActionTaskFromNote: {
		text: "the orch triages notes itself: bundles notes into a draft task, promotes a note to one, or sets `triage_skip` on a note; " +
			"a `feature` note is the `feature-note` row's",
		off: VerdictOperator, halts: VerdictOperator, full: VerdictOrch, reports: true, unread: VerdictOperator,
		enforcedBy: enforcedByRoleTriage,
	},
	ActionFeatureNote: {
		text: "make a task of a `feature` note, by triage or by hand, or release a draft task labelled `feature`",
		off:  VerdictOperator, halts: VerdictOperator, full: VerdictOperator, unread: VerdictOperator, noOverride: true,
		enforcedBy: enforcedByBoardPolicy,
	},
	ActionResearchNote: {
		text: "promote a `research` note whose `depends_on` names no open entry to a task, and release that task",
		off:  VerdictOperator, halts: VerdictOperator, full: VerdictOrch, reports: true, unread: VerdictOperator,
		enforcedBy: enforcedByBoardPolicy,
	},
	ActionNoteRemoveMerge: {
		text: "remove a note, or merge notes into one entry",
		off:  VerdictOperator, halts: VerdictOperator, full: VerdictOrch, reports: true, unread: VerdictOperator,
		enforcedBy: enforcedByBoardPolicy,
	},
	ActionProjectOrWide: {
		text: "make a project, or set profile `wide`",
		off:  VerdictOperator, halts: VerdictOperator, full: VerdictOrch, reports: true, unread: VerdictOperator,
		enforcedBy: enforcedByOrchRole,
	},
	ActionProfileOrProject: {
		text: "give an entry, when making it or later, a profile or a project, or take it out of a project, " +
			"whose block or project chain sets %s",
		keys: []SettingKey{KeyAutonomy},
		off:  VerdictOperator, halts: VerdictOperator, full: VerdictOperator, unread: VerdictOperator, noOverride: true,
		enforcedBy: enforcedByOrchRole,
	},
	ActionProfileTriageKeys: {
		text: "give an entry, when making it or later, a profile or a project, or take it out of a project, " +
			"whose block or project chain sets %s, %s, %s, %s or %s",
		keys: []SettingKey{KeyTriageCadence, KeyTriageTypes, KeyTriageQuietMin, KeyTriageBatchMin, KeyTriageBatchCount},
		off:  VerdictOperator, halts: VerdictOperator, full: VerdictOrch, reports: true, unread: VerdictOperator,
		enforcedBy: enforcedByOrchRole,
	},
	ActionSetAutonomy: {
		text: "set %s in a worktree's beam.yaml or a task's `run_settings`, or %s in a beam's or the prime's beam.yaml",
		keys: []SettingKey{KeyAutonomy, KeyAutonomyCells},
		off:  VerdictOperator, halts: VerdictOperator, full: VerdictOperator, unread: VerdictOperator, noOverride: true,
		enforcedBy: enforcedByOrchRole,
	},
	ActionSetTriageKeys: {
		text: "set %s, %s, %s, %s or %s, in a worktree's beam.yaml or a task's `run_settings`, or %s or %s in a worktree's beam.yaml",
		keys: []SettingKey{KeyTriageCadence, KeyTriageTypes, KeyTriageQuietMin, KeyTriageBatchMin, KeyTriageBatchCount, KeyOrchWakeBatched, KeyReportBatchMin},
		off:  VerdictOperator, halts: VerdictOperator, full: VerdictOrch, reports: true, unread: VerdictOperator,
		enforcedBy: enforcedByOrchRole,
	},
	ActionSetOtherKey: {
		text: "set any other per-worktree config key or `run_settings` key",
		off:  VerdictOperator, halts: VerdictOrch, full: VerdictOrch, unread: VerdictOperator,
		enforcedBy: enforcedByOrchRole,
	},
	ActionSetCapacity: {
		text: "set a capacity key, such as %s or %s",
		keys: []SettingKey{KeyMaxRuns, KeyGateHost},
		off:  VerdictOperator, halts: VerdictOrch, full: VerdictOrch, reports: true, unread: VerdictOperator,
		enforcedBy: enforcedByOrchRole,
	},
	ActionSetHubWideKey: {
		text: "set any other hub-wide config key",
		off:  VerdictOperator, halts: VerdictOperator, full: VerdictOrch, reports: true, unread: VerdictOperator,
		enforcedBy: enforcedByOrchRole,
	},
	ActionHeddleRule: {
		text: "set or remove a heddle instruction entry",
		off:  VerdictOperator, halts: VerdictOperator, full: VerdictOrch, reports: true, unread: VerdictOperator,
		enforcedBy: enforcedByOrchRole,
	},
	ActionEndReview: {
		text: "end a pull request's review, or land a beam",
		off:  VerdictOperator, halts: VerdictOperator, full: VerdictOperator, unread: VerdictOperator, noOverride: true,
		enforcedBy: enforcedByRoleBeams,
	},
	ActionAdopt: {
		text: "take runs over from another machine with `lym adopt`, never `--take-hold`",
		off:  VerdictOperator, halts: VerdictOperator, full: VerdictOrch, reports: true, unread: VerdictOperator,
		enforcedBy: enforcedByOrchRole,
	},
	ActionOtherHub: {
		text: "set up another hub, write its board, or ask its orch by mail to start work",
		off:  VerdictOperator, halts: VerdictOperator, full: VerdictOrch, reports: true, unread: VerdictOperator,
		enforcedBy: enforcedByOrchRole,
	},
	ActionOrchChoice: {
		text: "pick among the options the orch would put to the operator, such as the design of a fix for a finding of its own " +
			"or the task to file for it, where an option another row covers keeps that row's cell, " +
			"and take a step no other row covers; never a step that needs the operator's terminal or hands, " +
			"such as `lym tenter approve`, the release of a task that runs in the operator's own pane, " +
			"or a choice that widens what an agent may reach, such as a grant or a weaker start guard",
		off: VerdictOperator, halts: VerdictOperator, full: VerdictOrch, reports: true, unread: VerdictOperator,
		enforcedBy: enforcedByOrchRole,
	},
	ActionChase: {
		text: "chase the orch over an unsettled stall",
		off:  VerdictNone, halts: VerdictLym, full: VerdictLym, unread: VerdictNone,
		enforcedBy: enforcedByCode,
	},
	ActionKnockOff: {
		text: "post a stall still standing after its second chase to Slack as a knock-off",
		off:  VerdictNone, halts: VerdictNone, full: VerdictLym, unread: VerdictNone,
		enforcedBy: enforcedByCode,
	},
	ActionIntake: {
		text: "list the hub's open issues and start the intake agent on a timer",
		off:  VerdictNone, halts: VerdictNone, full: VerdictLym, unread: VerdictNone,
		enforcedBy: enforcedByCode,
	},
	ActionIntakeByOrch: {
		text: "the orch starts the intake agent over the hub's open issues",
		off:  VerdictOperator, halts: VerdictOperator, full: VerdictOrch, reports: true, unread: VerdictOperator,
		enforcedBy: enforcedByRoleIntake,
	},
	ActionVetIssue: {
		text: "vet an issue an account the hub does not trust wrote to, which lets intake import it, or set %s, which trusts an account",
		keys: []SettingKey{KeyIntakeTrustedLogins},
		off:  VerdictOperator, halts: VerdictOperator, full: VerdictOperator, unread: VerdictOperator, noOverride: true,
		enforcedBy: enforcedByRoleIntake,
	},
	ActionDriftJudge: {
		text: "a Drift judge rules with the run's parent and never an operator interview; %s decides at the level off",
		keys: []SettingKey{KeyDriftJudgeAskParent},
		off:  VerdictSetting, halts: VerdictLym, full: VerdictLym, settingKey: KeyDriftJudgeAskParent, unread: VerdictSetting,
		enforcedBy: enforcedByCode,
	},
	ActionBeamDrained: {
		text: "post `[beam drained]` to the orch once a beam's work is done",
		off:  VerdictNone, halts: VerdictLym, full: VerdictLym, unread: VerdictNone,
		enforcedBy: enforcedByCode,
	},
	ActionOrchWake: {
		text: "deliver a run event of a batchable class to the orch: at once, or in the batched report when %s lists its class",
		keys: []SettingKey{KeyOrchWakeBatched},
		off:  VerdictOrch, halts: VerdictOrch, full: VerdictSetting, settingKey: KeyOrchWakeBatched, unread: VerdictOrch,
		enforcedBy: enforcedByCode,
	},
	ActionArbiterRuling: {
		text: "the arbiter rules a decision finding the record does not settle, after the scope closed",
		off:  VerdictNone, halts: VerdictNone, full: VerdictLym, unread: VerdictNone,
		enforcedBy: enforcedByCode,
	},
	ActionHardCapExtend: {
		text: "grant one extra review round at the hard cap with an open BLOCKING finding",
		off:  VerdictNone, halts: VerdictNone, full: VerdictLym, unread: VerdictNone,
		enforcedBy: enforcedByCode,
	},
	ActionTacklerHandBack: {
		text: "the arbiter takes a tackler's hand-back before the orch: it records its call and resumes the run, or hands the stop on",
		off:  VerdictNone, halts: VerdictNone, full: VerdictLym, unread: VerdictNone,
		enforcedBy: enforcedByCode,
	},
	ActionLandingRerun: {
		text: "re-run a landing halted on transient failures only",
		off:  VerdictNone, halts: VerdictNone, full: VerdictLym, unread: VerdictNone,
		enforcedBy: enforcedByCode,
	},
	ActionNudgeAwait: {
		text: "nudge the agent holding an idle or overrun row through creel and read its reply, before a piecer or the orch takes the stall",
		off:  VerdictNone, halts: VerdictNone, full: VerdictLym, unread: VerdictNone,
		enforcedBy: enforcedByCode,
	},
	ActionPiecerStart: {
		text: "start a cold piecer for a run notice or a chase in place of the orch's wake; what it cannot settle goes on to the orch",
		off:  VerdictNone, halts: VerdictNone, full: VerdictLym, unread: VerdictNone,
		enforcedBy: enforcedByCode,
	},
	ActionPiecerResume: {
		text: "a piecer resumes a run with `lym loom resume`",
		off:  VerdictNone, halts: VerdictNone, full: VerdictLym, unread: VerdictNone,
		enforcedBy: enforcedByCode,
	},
	ActionPiecerRespawn: {
		text: "a piecer brings a dead driver back with `lym loom start`, or a session stalled on an API error with `lym tender revive`",
		off:  VerdictNone, halts: VerdictNone, full: VerdictLym, unread: VerdictNone,
		enforcedBy: enforcedByCode,
	},
	ActionPiecerNudge: {
		text: "a piecer nudges an agent of a run through creel",
		off:  VerdictNone, halts: VerdictNone, full: VerdictLym, unread: VerdictNone,
		enforcedBy: enforcedByCode,
	},
	ActionPiecerGoto: {
		text: "a piecer moves a run back onto a row with `lym loom goto`",
		off:  VerdictNone, halts: VerdictNone, full: VerdictLym, unread: VerdictNone,
		enforcedBy: enforcedByCode,
	},
	ActionPiecerHold: {
		text: "a piecer holds a run with `lym tender pause --hold`",
		off:  VerdictNone, halts: VerdictNone, full: VerdictLym, unread: VerdictNone,
		enforcedBy: enforcedByCode,
	},
	ActionTriageAgentStart: {
		text: "start a cold triage agent for a `[dobby triage]` line in place of the orch; what it cannot settle goes on to the orch",
		off:  VerdictNone, halts: VerdictNone, full: VerdictLym, unread: VerdictNone,
		enforcedBy: enforcedByCode,
	},
	ActionTriageAgentDarn: {
		text: "a triage agent makes darn or motif tasks from its line's notes, a note waiting on a task included; " +
			"where the `release-draft` row gives the release, it sets each task's `depends_on` and releases it, bar a `feature` task",
		off: VerdictNone, halts: VerdictNone, full: VerdictLym, unread: VerdictNone,
		enforcedBy: enforcedByCode,
	},
	ActionTriageAgentSkip: {
		text: "a triage agent sets `triage_skip` with its reason on a note of its line",
		off:  VerdictNone, halts: VerdictNone, full: VerdictLym, unread: VerdictNone,
		enforcedBy: enforcedByCode,
	},
	ActionAutonomyRoute: {
		text: "route a run's post or a dobby line to the autonomy module of the run's dobby, which mails the orch the item's instruction",
		off:  VerdictNone, halts: VerdictLym, full: VerdictLym, unread: VerdictLym,
		enforcedBy: enforcedByCode,
	},
	ActionTidyRemoveNote: {
		text: "the board-tidy agent removes a note whose work a landed task's commit already did, with a why naming the commit",
		off:  VerdictOperator, halts: VerdictOperator, full: VerdictLym, unread: VerdictOperator,
		enforcedBy: enforcedByBoardPolicy,
	},
	ActionHeldRoundHold: {
		text: "hold a run with `lym tender pause --hold` over a round no accept or continue passes, or a halt that reads `settle: operator`",
		off:  VerdictNone, halts: VerdictNone, full: VerdictLym, unread: VerdictNone,
		enforcedBy: enforcedByCode,
	},
	ActionAnswererStart: {
		text: "start a cold answerer for a run agent's question in place of the orch; it answers within the run's records or hands the question on to the orch",
		off:  VerdictNone, halts: VerdictNone, full: VerdictLym, unread: VerdictNone,
		enforcedBy: enforcedByCode,
	},
}

// Decide answers the verdict of action's row for the reading, in this order:
// the row's unread verdict when the level did not read, whatever the reading holds;
// the shipped cell when the cell is closed to overrides;
// the narrowest verdict an override may give the cell while the reading holds an unread place;
// the override's verdict when the reading holds one for the cell and the cell allows it;
// the shipped cell otherwise, a disallowed override included.
// It panics on an action outside its constants, or a read level outside them, which only a caller's own bug produces.
func Decide(action Action, reading Reading) Verdict {
	row, ok := actionTable[action]
	if !ok {
		panic(fmt.Sprintf("stopclass: unknown action %q", action))
	}
	if !reading.Read {
		return row.unread
	}
	var shipped Verdict
	switch reading.Level {
	case LevelOff:
		shipped = row.off
	case LevelHalts:
		shipped = row.halts
	case LevelFull:
		shipped = row.full
	default:
		panic(fmt.Sprintf("stopclass: unknown level %q", reading.Level))
	}
	cell := Cell{Action: action, Level: reading.Level}
	allowed := AllowedOverrides(cell)
	if allowed == nil {
		return shipped
	}
	if len(reading.Unread) > 0 {
		return allowed[0]
	}
	if override, ok := reading.Overrides[cell]; ok && slices.Contains(allowed, override.Verdict) {
		return override.Verdict
	}
	return shipped
}

// RenderActions renders the action rows as one markdown table, in the order of the table's rows.
// The header reads `| Row | Action | off | halts | full | Enforcement |`.
// Each row holds its id in a code span, its text, its resolved verdict at each level and what enforces it:
// `code`, or `text: <path>` of the shipped file that holds it.
// Each %s of a row's text is filled with the display name keys maps its setting key to.
// A setting verdict reads `setting: <key name>`.
// An orch verdict the orch reports to the operator afterwards reads `orch, reports`.
// A cell an override decided also names the place that set it and its shipped verdict,
// and a cell narrowed by an unread place names that place and its shipped verdict.
// A reading holding no override and no unread place renders the shipped table, whatever its level.
// It panics when keys lacks a key a row names, which only a caller's own bug produces.
func RenderActions(keys map[SettingKey]string, reading Reading) string {
	names := rowNames{keys: keys}
	lines := []string{
		"| Row | Action | off | halts | full | Enforcement |",
		"| --- | --- | --- | --- | --- | --- |",
	}
	resolved := ResolveCells(reading)
	levels := len(Levels())
	for i, action := range actionOrder {
		row := actionTable[action]
		cells := resolved[i*levels : (i+1)*levels]
		line := "| `" + string(action) + "` | " + names.text(row)
		for _, cell := range cells {
			line += " | " + names.cell(row, cell)
		}
		lines = append(lines, line+" | "+row.enforcedBy.render()+" |")
	}
	return strings.Join(lines, "\n")
}

// render returns the enforcement as a table cell: `code`, or `text: <path>` for a shipped file.
func (e enforcement) render() string {
	if e == enforcedByCode {
		return string(e)
	}
	return "text: " + string(e)
}

// rowNames fills an action row's text and cells with the display names of its setting keys.
type rowNames struct {
	keys map[SettingKey]string
}

// name returns the display name of key, and panics when keys lacks it, which only a caller's own bug produces.
func (n rowNames) name(key SettingKey) string {
	name, ok := n.keys[key]
	if !ok {
		panic(fmt.Sprintf("stopclass: no display name for setting key %q", key))
	}
	return name
}

// text returns row's text with each %s filled by the display name of the next key it names.
func (n rowNames) text(row actionRow) string {
	if len(row.keys) == 0 {
		return row.text
	}
	names := make([]any, len(row.keys))
	for i, key := range row.keys {
		names[i] = n.name(key)
	}
	return fmt.Sprintf(row.text, names...)
}

// cell returns resolved as a cell of row.
// A setting verdict reads `setting: <key name>`, and an orch verdict of a reporting row `orch, reports`.
// Any other verdict reads as its own string.
// An overridden cell is followed by `(set in <source>; shipped <verdict>)`,
// and a narrowed one by `(narrowest while <place> does not read; shipped <verdict>)`.
func (n rowNames) cell(row actionRow, resolved ResolvedCell) string {
	text := string(resolved.Verdict)
	switch {
	case resolved.Verdict == VerdictSetting:
		text = "setting: " + n.name(row.settingKey)
	case resolved.Verdict == VerdictOrch && row.reports:
		text = reportsCell
	}
	switch {
	case resolved.Source != "":
		text += " (set in " + resolved.Source + "; shipped " + string(resolved.Shipped) + ")"
	case resolved.UnreadPlace != "":
		text += " (narrowest while " + resolved.UnreadPlace + " does not read; shipped " + string(resolved.Shipped) + ")"
	}
	return text
}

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
	// ActionCancel is giving a run up with `lym batten cancel`.
	ActionCancel Action = "cancel"
	// ActionNoteToTask is carrying a triage line's notes to tasks end to end.
	// Where the autonomy module takes it, the module starts the triage agent over the line's notes:
	// the agent bundles them into darn or motif tasks and skips notes with a reason,
	// and the module mails the orch what the agent hands on, with the instruction that gives the orch that step.
	ActionNoteToTask Action = "note-to-task"
	// ActionReleaseDraft is releasing a draft task, or a draft action whose script leaves the release to the row.
	// Where the orch takes it, the autonomy module offers it each releasable draft task, and the orch judges the release.
	// A triage line there also asks the orch to release each task it makes in the same step,
	// and a triage agent that takes the line releases the tasks it makes itself.
	// A line of several notes asks so only where the orch takes it for the project bundled fixes go to as well.
	ActionReleaseDraft Action = "release-draft"
	// ActionQueueMove is moving a task in the start queue.
	ActionQueueMove Action = "queue-move"
	// ActionFeatureNote is making a task of a note labelled `feature`, or releasing a draft task so labelled.
	// A feature needs design and the operator's input.
	// Where the row reads operator, the triage leaves such a note out.
	ActionFeatureNote Action = "feature-note"
	// ActionResearchNote is the orch promoting a note labelled `research` that waits on no open entry.
	// It also covers releasing the task the note becomes.
	ActionResearchNote Action = "research-note"
	// ActionNoteRemoveMerge is removing a note or an action, or merging notes into one entry.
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
	// ActionSetActionScript is writing the hub-wide config that names the scripts an action may run.
	ActionSetActionScript Action = "set-action-script"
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
	// ActionIntake is listing the hub's open issues and starting the intake agent on a timer.
	ActionIntake Action = "intake"
	// ActionIntakeByOrch is the orch starting the intake agent over the hub repository's open issues.
	ActionIntakeByOrch Action = "intake-by-orch"
	// ActionVetIssue is vetting an issue an account the hub does not trust wrote to, which lets intake import it.
	// It also covers listing an account as trusted, which lets intake import its issues with no vetting.
	ActionVetIssue Action = "vet-issue"
	// ActionTidyRemoveNote is removing a note the board-tidy agent reports as done by a landed task's commit.
	ActionTidyRemoveNote Action = "tidy-remove-note"
)

// The setting keys an action row's text names.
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
	// KeyActionScripts is the key that names the scripts an action may run.
	KeyActionScripts SettingKey = "action-scripts"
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
	// enforcedByRoleIntake is a row the orch honours through the intake role text.
	enforcedByRoleIntake enforcement = "contracts/orchrole/role-intake.md"
	// enforcedByRoleBeams is a row the orch honours through the beams role text.
	enforcedByRoleBeams enforcement = "contracts/orchrole/role-beams.md"
	// enforcedByBoardOperatorWord is a row an agent honours through the board policy's rule on the operator's go-ahead.
	enforcedByBoardOperatorWord enforcement = "contracts/specs/board-policy-operator-word-spec.md"
	// enforcedByBoardTasks is a row an agent honours through the board policy's rules for tasks.
	enforcedByBoardTasks enforcement = "contracts/specs/board-policy-tasks-spec.md"
	// enforcedByBoardIntake is a row an agent honours through the intake rule set.
	enforcedByBoardIntake enforcement = "contracts/specs/board-intake-spec.md"
)

// actionRow is one action row.
// It holds the row's text, the keys the text names, a verdict per level and what enforces the row.
type actionRow struct {
	// enforcedBy is what holds the row's cells: enforcedByCode, or the shipped file whose rule points at the table.
	enforcedBy enforcement
	// text describes the action; each %s is filled by the display name of the next key in keys.
	text string
	// keys are the setting keys text names, in placeholder order.
	keys []SettingKey
	// halts and full are the row's verdicts at each level.
	halts, full Verdict
	// reports has the orch report the action to the operator after it takes it, at each level whose verdict is the orch:
	// the operator stays told of what the orch decided in their place.
	reports bool
	// noOverride closes every cell of the row to overrides, though each verdict is one an override could give.
	noOverride bool
	// moduleItem marks a row whose item the autonomy module carries at full.
	// Its halts cell takes no orch override: the module runs only at full, so no one would hand the orch the item there.
	moduleItem bool
}

// actionOrder lists the actions in the order of the table's rows.
var actionOrder = []Action{
	ActionCancel, ActionNoteToTask, ActionReleaseDraft, ActionQueueMove,
	ActionFeatureNote, ActionResearchNote, ActionNoteRemoveMerge, ActionTidyRemoveNote, ActionProjectOrWide,
	ActionProfileOrProject,
	ActionProfileTriageKeys, ActionSetAutonomy, ActionSetTriageKeys, ActionSetOtherKey, ActionSetCapacity, ActionSetHubWideKey, ActionSetActionScript, ActionHeddleRule,
	ActionEndReview, ActionAdopt, ActionOtherHub, ActionOrchChoice, ActionIntake, ActionIntakeByOrch,
	ActionVetIssue,
}

// actionTable is the action rows of the settlement table, one per action.
var actionTable = map[Action]actionRow{
	ActionCancel: {
		text:  "give a run up with `lym batten cancel`",
		halts: VerdictOperator, full: VerdictOrch, reports: true,
		enforcedBy: enforcedByOrchRole,
	},
	ActionNoteToTask: {
		text: "carry a triage line's notes to tasks: start the triage agent, which bundles them into darn or motif tasks " +
			"and skips notes with a reason, and mail the orch what it hands on, with the instruction that gives the orch that step; " +
			"the orch bundles, promotes or skips a note this row covers only on such a mail; " +
			"a `feature` note is the `feature-note` row's",
		halts: VerdictOperator, full: VerdictModule, moduleItem: true,
		enforcedBy: enforcedByCode,
	},
	ActionReleaseDraft: {
		text: "release a draft task the autonomy module offers or a triage line asks to release, " +
			"when its body records no operator hold and it carries no `feature` label, " +
			"or a draft action whose script does not leave the release to the operator; " +
			"a triage agent that takes the line releases the tasks it makes itself",
		halts: VerdictOperator, full: VerdictOrch, reports: true, moduleItem: true,
		enforcedBy: enforcedByBoardOperatorWord,
	},
	ActionQueueMove: {
		text:  "move a task in the start queue",
		halts: VerdictOrch, full: VerdictOrch, reports: true,
		enforcedBy: enforcedByOrchRole,
	},
	ActionFeatureNote: {
		text:  "make a task of a `feature` note, by triage or by hand, or release a draft task labelled `feature`",
		halts: VerdictOperator, full: VerdictOperator, noOverride: true,
		enforcedBy: enforcedByBoardTasks,
	},
	ActionResearchNote: {
		text:  "promote a `research` note whose `depends_on` names no open entry to a task, and release that task",
		halts: VerdictOperator, full: VerdictOrch, reports: true,
		enforcedBy: enforcedByBoardTasks,
	},
	ActionNoteRemoveMerge: {
		text:  "remove a note or an action, or merge notes into one entry",
		halts: VerdictOperator, full: VerdictOrch, reports: true,
		enforcedBy: enforcedByBoardOperatorWord,
	},
	ActionTidyRemoveNote: {
		text:  "remove a note the board-tidy agent reports as done by a landed task's commit, with a why naming the commit",
		halts: VerdictOperator, full: VerdictModule, moduleItem: true,
		enforcedBy: enforcedByCode,
	},
	ActionProjectOrWide: {
		text:  "make a project, or set profile `wide`",
		halts: VerdictOperator, full: VerdictOrch, reports: true,
		enforcedBy: enforcedByOrchRole,
	},
	ActionProfileOrProject: {
		text: "give an entry, when making it or later, a profile or a project, or take it out of a project, " +
			"whose block or project chain sets %s",
		keys:  []SettingKey{KeyAutonomy},
		halts: VerdictOperator, full: VerdictOperator, noOverride: true,
		enforcedBy: enforcedByOrchRole,
	},
	ActionProfileTriageKeys: {
		text: "give an entry, when making it or later, a profile or a project, or take it out of a project, " +
			"whose block or project chain sets %s, %s, %s, %s or %s",
		keys:  []SettingKey{KeyTriageCadence, KeyTriageTypes, KeyTriageQuietMin, KeyTriageBatchMin, KeyTriageBatchCount},
		halts: VerdictOperator, full: VerdictOrch, reports: true,
		enforcedBy: enforcedByOrchRole,
	},
	ActionSetAutonomy: {
		text:  "set %s in a worktree's beam.yaml or a task's `run_settings`, or %s in a beam's or the prime's beam.yaml",
		keys:  []SettingKey{KeyAutonomy, KeyAutonomyCells},
		halts: VerdictOperator, full: VerdictOperator, noOverride: true,
		enforcedBy: enforcedByOrchRole,
	},
	ActionSetTriageKeys: {
		text:  "set %s, %s, %s, %s or %s, in a worktree's beam.yaml or a task's `run_settings`, or %s or %s in a worktree's beam.yaml",
		keys:  []SettingKey{KeyTriageCadence, KeyTriageTypes, KeyTriageQuietMin, KeyTriageBatchMin, KeyTriageBatchCount, KeyOrchWakeBatched, KeyReportBatchMin},
		halts: VerdictOperator, full: VerdictOrch, reports: true,
		enforcedBy: enforcedByOrchRole,
	},
	ActionSetOtherKey: {
		text:  "set any other per-worktree config key or `run_settings` key",
		halts: VerdictOrch, full: VerdictOrch,
		enforcedBy: enforcedByOrchRole,
	},
	ActionSetCapacity: {
		text:  "set a capacity key, such as %s or %s",
		keys:  []SettingKey{KeyMaxRuns, KeyGateHost},
		halts: VerdictOrch, full: VerdictOrch, reports: true,
		enforcedBy: enforcedByOrchRole,
	},
	ActionSetHubWideKey: {
		text:  "set any other hub-wide config key",
		halts: VerdictOperator, full: VerdictOrch, reports: true,
		enforcedBy: enforcedByOrchRole,
	},
	ActionSetActionScript: {
		text:  "set or unset %s, which names the scripts an action may run, or any other key of that module",
		keys:  []SettingKey{KeyActionScripts},
		halts: VerdictOperator, full: VerdictOperator, noOverride: true,
		enforcedBy: enforcedByOrchRole,
	},
	ActionHeddleRule: {
		text:  "set or remove a heddle instruction entry",
		halts: VerdictOperator, full: VerdictOrch, reports: true,
		enforcedBy: enforcedByOrchRole,
	},
	ActionEndReview: {
		text:  "end a pull request's review, or land a beam",
		halts: VerdictOperator, full: VerdictOperator, noOverride: true,
		enforcedBy: enforcedByRoleBeams,
	},
	ActionAdopt: {
		text:  "take runs over from another machine with `lym adopt`, never `--take-hold`",
		halts: VerdictOperator, full: VerdictOrch, reports: true,
		enforcedBy: enforcedByOrchRole,
	},
	ActionOtherHub: {
		text:  "set up another hub, write its board, or ask its orch by mail to start work",
		halts: VerdictOperator, full: VerdictOrch, reports: true,
		enforcedBy: enforcedByOrchRole,
	},
	ActionOrchChoice: {
		text: "pick among the options the orch would put to the operator, such as the design of a fix for a finding of its own " +
			"or the task to file for it, where an option another row covers keeps that row's cell, " +
			"and take a step no other row covers; never a step that needs the operator's terminal or hands, " +
			"such as `lym peer join`, the release of a task that runs in the operator's own pane, " +
			"or a choice that widens what an agent may reach, such as a grant or a weaker start guard",
		halts: VerdictOperator, full: VerdictOrch, reports: true,
		enforcedBy: enforcedByOrchRole,
	},
	ActionIntake: {
		text:  "list the hub's open issues and start the intake agent on a timer",
		halts: VerdictOperator, full: VerdictModule, moduleItem: true,
		enforcedBy: enforcedByCode,
	},
	ActionIntakeByOrch: {
		text:  "the orch starts the intake agent over the hub's open issues",
		halts: VerdictOperator, full: VerdictOrch, reports: true,
		enforcedBy: enforcedByRoleIntake,
	},
	ActionVetIssue: {
		text:  "vet an issue an account the hub does not trust wrote to, which lets intake import it, or set %s, which trusts an account",
		keys:  []SettingKey{KeyIntakeTrustedLogins},
		halts: VerdictOperator, full: VerdictOperator, noOverride: true,
		enforcedBy: enforcedByBoardIntake,
	},
}

// shipped returns the row's verdict at level.
// It panics on a level outside its constants, which only a caller's own bug produces.
func (r actionRow) shipped(level Level) Verdict {
	switch level {
	case LevelHalts:
		return r.halts
	case LevelFull:
		return r.full
	}
	panic(fmt.Sprintf("stopclass: unknown level %q", level))
}

// Decide answers the verdict of action's row for the reading, in this order:
// the row's halts cell when the level did not read, whatever overrides the reading holds;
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
		return row.halts
	}
	shipped := row.shipped(reading.Level)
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
// The header reads `| Row | Action | halts | full | Enforcement |`.
// Each row holds its id in a code span, its text, its resolved verdict at each level and what enforces it:
// `code`, or `text: <path>` of the shipped file that holds it.
// Each %s of a row's text is filled with the display name keys maps its setting key to.
// An orch verdict the orch reports to the operator afterwards reads `orch, reports`.
// A cell an override decided also names the place that set it and its shipped verdict,
// and a cell narrowed by an unread place names that place and its shipped verdict.
// A reading holding no override and no unread place renders the shipped table, whatever its level.
// It panics when keys lacks a key a row names, which only a caller's own bug produces.
func RenderActions(keys map[SettingKey]string, reading Reading) string {
	names := rowNames{keys: keys}
	lines := []string{
		"| Row | Action | halts | full | Enforcement |",
		"| --- | --- | --- | --- | --- |",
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
// An orch verdict of a reporting row reads `orch, reports`, and any other verdict reads as its own string.
// An overridden cell is followed by `(set in <source>; shipped <verdict>)`,
// and a narrowed one by `(narrowest while <place> does not read; shipped <verdict>)`.
func (n rowNames) cell(row actionRow, resolved ResolvedCell) string {
	text := string(resolved.Verdict)
	if resolved.Verdict == VerdictOrch && row.reports {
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

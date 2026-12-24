// Package beamsetting names the module, keys and values of beam.yaml's per-task settings.
// Those settings are beam.pull_request, beam.land_notice, beam.autonomy and beam.run_watch.
// beam.window_placement, beam.plan_ahead, beam.gate_host, beam.account and beam.task_account are per-task settings too.
// So are the triage settings beam.triage_cadence, beam.triage_types and beam.triage_quiet_min.
// So are beam.triage_batch_min and beam.triage_batch_count.
// It also names the two worktree-wide keys of the dobby's batched report.
// They are beam.orch_wake_batched and beam.report_batch_min.
// It names beam.autonomy_cells too, the key that holds the settlement table's cell overrides.
// Every package that reads, writes or refuses one of them takes its name from here, so each is declared once.
// It also reads the forms an account value is written in.
// Every validator of beam.account and of a board entry's account field takes those same forms.
package beamsetting

import (
	"strconv"

	"github.com/Knatte18/loomyard/internal/stopclass"
)

// Module is the name of the config module that holds the per-task settings.
const Module = "beam"

// The keys of beam.yaml's per-task settings.
const (
	// PullRequestKey decides whether a task's landing goes through a GitHub pull request.
	PullRequestKey = "pull_request"
	// LandNoticeKey decides whether dobby posts a line to the orch once a task's run lands or ends without landing.
	// A landed motif run's line goes whatever it reads, and so does the line of a landing that changed nothing.
	LandNoticeKey = "land_notice"
	// AutonomyKey decides which steps about a task's work lym and the orch take without the operator.
	AutonomyKey = "autonomy"
	// RunWatchKey decides which changes of a task's run dobby mails the orch as a watch line.
	RunWatchKey = "run_watch"
	// WindowPlacementKey decides which desktop a task's terminal window is placed on.
	WindowPlacementKey = "window_placement"
	// PlanAheadKey decides whether dobby may start a task ahead of unlanded dependencies whose plans are approved.
	PlanAheadKey = "plan_ahead"
	// GateHostKey decides where the gate's tier runs of a task's worktree go.
	// The choices are this machine, the farm, whichever is expected to finish the run first,
	// or the farm whenever it has a free slot.
	GateHostKey = "gate_host"
	// AccountKey decides the Claude account a worktree's sessions run under.
	// The prime's and a beam's beam.yaml set it.
	// A board entry holds its own value in its account field, never in its run_settings.
	AccountKey = "account"
	// TaskAccountKey decides the Claude account the tasks below a place run under, apart from the place's own orch.
	// Only the prime's and a beam's beam.yaml set it; no board entry carries it.
	TaskAccountKey = "task_account"
	// TriageCadenceKey decides when a note the triage covers reaches the orch: at once, in a batch, or never.
	TriageCadenceKey = "triage_cadence"
	// TriageTypesKey holds the type labels the triage covers, as one comma-separated text such as "bug,enhancement".
	TriageTypesKey = "triage_types"
	// TriageQuietMinKey is the minutes with no fresh covered note filed after which a batch goes.
	TriageQuietMinKey = "triage_quiet_min"
	// TriageBatchMinKey is the most minutes a covered note waits from its creation before a batch lists it.
	TriageBatchMinKey = "triage_batch_min"
	// TriageBatchCountKey is the count of fresh covered notes that sends a batch at once.
	// 0 sets no count.
	TriageBatchCountKey = "triage_batch_count"
)

// The worktree-wide keys of the dobby's batched report, which a worktree's beam.yaml sets and no run's run_settings does.
const (
	// OrchWakeBatchedKey lists the batchable event classes the batched report carries, as one comma-separated text.
	// It applies to the runs under the worktree at every autonomy level, whose dobby sends the report in place of a wake.
	OrchWakeBatchedKey = "orch_wake_batched"
	// ReportBatchMinKey is the minutes between two batched reports of a worktree's dobby.
	ReportBatchMinKey = "report_batch_min"
)

// The worktree-wide key of the settlement table's cell overrides.
// The tracked beam.yaml of each beam on a task's chain and the prime's Bolt beam.yaml set it,
// and no board entry's run_settings does.
const (
	// AutonomyCellsKey is the map of per-cell verdict overrides, each entry named <action>@<level>.
	// It is no per-task setting, so TaskKeys does not list it.
	AutonomyCellsKey = "autonomy_cells"
)

// The worktree-wide keys of the dobby's piecer, which a worktree's beam.yaml sets and no run's run_settings does.
const (
	// PiecerKey is the model-spec the piecer runs on.
	PiecerKey = "piecer"
	// PiecerTimeoutMinKey is the minutes one piecer may run before its stop goes on to the orch.
	PiecerTimeoutMinKey = "piecer_timeout_min"
)

// The worktree-wide keys of the dobby's triage agent, which a worktree's beam.yaml sets and no run's run_settings does.
const (
	// TriageAgentKey is the model-spec the triage agent runs on.
	TriageAgentKey = "triage_agent"
	// TriageAgentTimeoutMinKey is the minutes one triage agent may run before its line goes on to the orch.
	TriageAgentTimeoutMinKey = "triage_agent_timeout_min"
)

// The worktree-wide keys of the run relay's answerer.
// A worktree's beam.yaml sets them, and no run's run_settings does.
const (
	// AnswererKey is the model-spec the answerer runs on.
	AnswererKey = "answerer"
	// AnswererTimeoutMinKey is the minutes one answerer may run before its question goes on to the orch.
	AnswererTimeoutMinKey = "answerer_timeout_min"
)

// TaskKeys returns the keys of beam.yaml's per-task settings.
func TaskKeys() []string {
	return []string{
		PullRequestKey, LandNoticeKey, AutonomyKey, RunWatchKey, WindowPlacementKey, PlanAheadKey, GateHostKey, AccountKey, TaskAccountKey,
		TriageCadenceKey, TriageTypesKey, TriageQuietMinKey, TriageBatchMinKey, TriageBatchCountKey,
	}
}

// The values of beam.triage_cadence.
// Under immediate and batch alike, a driver run's or intake agent's note waits while that agent is in flight.
// It waits up to beam.triage_batch_min, so the agent's notes go together.
const (
	// TriageCadenceImmediate lists a covered note as soon as it is filed.
	TriageCadenceImmediate = "immediate"
	// TriageCadenceBatch lists covered notes together once none was filed for beam.triage_quiet_min.
	// It also lists them once one has waited beam.triage_batch_min or enough are fresh.
	TriageCadenceBatch = "batch"
	// TriageCadenceOff lists no note of the task's place.
	TriageCadenceOff = "off"
)

// TriageCadenceValues returns every value beam.triage_cadence takes.
func TriageCadenceValues() []string {
	return []string{TriageCadenceImmediate, TriageCadenceBatch, TriageCadenceOff}
}

// The values of beam.gate_host.
// A finalize gate call with no --host waits for a peer under every value but local, as under farm.
const (
	// GateHostAuto sends a tier run to the machine expected to finish it first: this machine or a connected farm.
	GateHostAuto = "auto"
	// GateHostLocal runs every tier run on this machine and never asks the farm.
	GateHostLocal = "local"
	// GateHostFarm waits for the slots of a connected listed peer alone.
	// It waits for a peer expected to connect and fails when none is.
	// A tier run runs on this machine only in two cases.
	// One is a tier that cannot go to a farm.
	// The other is a release gate call while every listed peer lacks only the release of this machine's own lym.
	GateHostFarm = "farm"
	// GateHostFarmFirst sends a tier run to the farm whenever the farm has free slots for it.
	// It waits a bounded time for a farm expected to take runs again, as through a listener's restart.
	// Otherwise it places as GateHostAuto does, so this machine's pool is the reserve.
	GateHostFarmFirst = "farm-first"
)

// GateHostValues returns every value beam.gate_host takes.
func GateHostValues() []string {
	return []string{GateHostAuto, GateHostLocal, GateHostFarm, GateHostFarmFirst}
}

// The named values beam.account and an entry's account take besides an account letter.
const (
	// AccountAuto lets the owner machine pick, among the hub's letters, the account its forecast pick ranks first.
	AccountAuto = "auto"
	// AccountLegacyDefault is the value an older build wrote for the machine's own login.
	// It reads as AccountAuto.
	AccountLegacyDefault = "default"
)

// The module and key of the hub's list of account letters.
const (
	// AccountLettersModule is the config module that holds the hub's account letters.
	AccountLettersModule = "claude"
	// AccountLettersKey is the key of the hub's account letters, single upper-case letters.
	AccountLettersKey = "account_letters"
)

// AccountFormsText names the forms an account value takes, for a refusal.
const AccountFormsText = AccountAuto + ", a letter A to Z, or a legacy account number 1 to 26"

// AccountForm is the form an account value is written in.
type AccountForm int

const (
	// AccountFormInvalid is a value in no form an account takes.
	AccountFormInvalid AccountForm = iota
	// AccountFormAuto is auto, or the legacy default that reads as auto.
	AccountFormAuto
	// AccountFormLetter is a single upper-case letter A to Z.
	AccountFormLetter
	// AccountFormLegacyNumber is an account number from 1 to 26 an older build wrote, which reads as its letter.
	// A legacy number counts as listed even while the hub's letter list lacks its letter.
	AccountFormLegacyNumber
	// AccountFormUnlettered is an account number above 26, which has no letter and is refused.
	AccountFormUnlettered
)

// accountLetterCount is the number of letters an account can be named by, A to Z.
const accountLetterCount = 26

// ReadAccount returns the letter value names and the form value is written in.
// auto and the legacy default read as AccountFormAuto with no letter.
// A single upper-case letter A to Z reads as itself.
// A positive number in plain decimal from 1 to 26 reads as the letter at that position, 1 as A.
// A larger one reads as AccountFormUnlettered, and any other text as AccountFormInvalid, both with no letter.
func ReadAccount(value string) (letter string, form AccountForm) {
	switch value {
	case AccountAuto, AccountLegacyDefault:
		return "", AccountFormAuto
	}
	if _, isLetter := AccountLetterPosition(value); isLetter {
		return value, AccountFormLetter
	}
	number, err := strconv.Atoi(value)
	if err != nil || number < 1 || strconv.Itoa(number) != value {
		return "", AccountFormInvalid
	}
	if letter, lettered := AccountLetter(number); lettered {
		return letter, AccountFormLegacyNumber
	}
	return "", AccountFormUnlettered
}

// AccountLetter returns the letter at position in the alphabet, 1 as A, and false outside 1 to 26.
func AccountLetter(position int) (string, bool) {
	if position < 1 || position > accountLetterCount {
		return "", false
	}
	return string(rune('A' + position - 1)), true
}

// AccountLetterPosition returns the position of letter in the alphabet, A as 1.
// It reports false for anything but one upper-case letter A to Z.
func AccountLetterPosition(letter string) (int, bool) {
	if len(letter) != 1 || letter[0] < 'A' || letter[0] > 'Z' {
		return 0, false
	}
	return int(letter[0]-'A') + 1, true
}

// AccountLetters returns every account letter, A to Z, in order.
func AccountLetters() []string {
	letters := make([]string, 0, accountLetterCount)
	for position := 1; position <= accountLetterCount; position++ {
		letter, _ := AccountLetter(position)
		letters = append(letters, letter)
	}
	return letters
}

// The values of beam.window_placement.
// All but WindowPlacementInherit are also the modes of the machine's desktop.window_placement.
const (
	// WindowPlacementInherit hands the decision over to the machine's desktop.window_placement.
	WindowPlacementInherit = ""
	// WindowPlacementOff leaves the window where the window manager opens it.
	WindowPlacementOff = "off"
	// WindowPlacementSame places the window from the desktop of its parent orch's window.
	WindowPlacementSame = "same"
	// WindowPlacementNext places the window from the desktop after its parent orch's window, or from the last desktop.
	WindowPlacementNext = "next"
)

// The values of beam.run_watch.
const (
	// RunWatchStops mails a line for each stop of the run.
	RunWatchStops = "stops"
	// RunWatchRows mails a line for every change of the run.
	RunWatchRows = "rows"
	// RunWatchOff mails none.
	RunWatchOff = "off"
)

// The values of beam.pull_request.
const (
	// PullRequestReview lands through a pull request when the origin allows one.
	// Its review ends on the operator's word, given on GitHub or through `lym loom pr-continue`.
	// A PR-Review session sits in the task's window meanwhile.
	PullRequestReview = "review"
	// PullRequestOff lands with no pull request unless GitHub's rules for the parent branch require one.
	PullRequestOff = "off"
	// PullRequestTrail lands through a pull request squash-merged on GitHub at once, with no review,
	// so the parent branch keeps a trail of pull requests to backtrack through.
	PullRequestTrail = "trail"
	// PullRequestMergeIn lands a beam's merge task with no pull request.
	// That task merges the beam's parent branch into the beam.
	// It is a true merge that keeps the merged commit as a parent.
	// No layer and no run_settings may set it: the per-task lookup answers it for a beam's merge task alone.
	PullRequestMergeIn = "merge-in"
)

// The values of beam.land_notice.
const (
	// LandNoticeOn sends the landing notice.
	LandNoticeOn = "on"
	// LandNoticeOff sends none.
	LandNoticeOff = "off"
)

// The values of beam.autonomy, each the name of a level.
const (
	// AutonomyHalts gives the orch the start queue and the runs' own settings, and leaves the board's notes to the operator.
	AutonomyHalts = string(stopclass.LevelHalts)
	// AutonomyFull has the autonomy module and the orch take every step they may; only a knock-off reaches the operator.
	AutonomyFull = string(stopclass.LevelFull)
)

// AutonomyValues returns every value beam.autonomy takes.
func AutonomyValues() []string {
	var values []string
	for _, level := range stopclass.Levels() {
		values = append(values, string(level))
	}
	return values
}

// PullRequestValues returns every value a layer or a task's run_settings may set for beam.pull_request.
func PullRequestValues() []string {
	return []string{PullRequestReview, PullRequestOff, PullRequestTrail}
}

// LandNoticeValues returns every value beam.land_notice takes.
func LandNoticeValues() []string {
	return []string{LandNoticeOn, LandNoticeOff}
}

// RunWatchValues returns every value beam.run_watch takes.
func RunWatchValues() []string {
	return []string{RunWatchStops, RunWatchRows, RunWatchOff}
}

// WindowPlacementValues returns every value beam.window_placement takes.
func WindowPlacementValues() []string {
	return append([]string{WindowPlacementInherit}, WindowPlacementModes()...)
}

// WindowPlacementModes returns the values that name a way of placing a window.
// They are the ones the machine's desktop.window_placement takes.
func WindowPlacementModes() []string {
	return []string{WindowPlacementOff, WindowPlacementSame, WindowPlacementNext}
}

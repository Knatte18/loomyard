// task.go defines the Task record stored in board.json,
// with its JSON encoding, its building and patching from raw field maps, and its field rules.

package boardengine

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/lymnet/jsonkeep"
)

// Task is the canonical record stored in board.json.
type Task struct {
	ID int `json:"id"`
	// Handle is the entry's short name, a letter and a number such as T4 or B2.
	// It stays empty until a load or write of the board assigns it.
	Handle string `json:"handle,omitempty"`
	// FormerHandles are the handles that led to the entry before a promote, a type change or a merge, oldest first.
	// One that another entry holds now is not among them.
	// Only the board writes them, and a payload naming the key is refused as an unknown field.
	FormerHandles []string `json:"former_handles,omitempty"`
	Slug          string   `json:"slug"`
	Title         string   `json:"title"`
	// Kind is KindTask, KindNote, KindProject or KindAction.
	Kind string `json:"kind"`
	// Labels holds type and plain labels, each from the board's vocabulary.
	Labels []string `json:"labels"`
	// Issues holds the numbers of the GitHub issues this entry records; a number is not checked against GitHub.
	Issues []int `json:"issues"`
	// Recipe names the recipe of the task's child worktree; empty takes board.default_recipe.
	// It is checked against the recipe vocabulary only at seeding.
	Recipe    string   `json:"recipe,omitempty"`
	Priority  string   `json:"priority,omitempty"`
	DependsOn []string `json:"depends_on"`
	// Touches are the repository-relative paths, directories or files, the entry's change is expected to touch;
	// nil when none are recorded.
	// A project carries none.
	Touches  []string `json:"touches,omitempty"`
	Isolated bool     `json:"isolated"`
	Brief    string   `json:"brief"`
	Body     string   `json:"body"`
	// Status is nil for an entry with no status.
	Status *string `json:"status,omitempty"`
	// ShortName is an optional short display label; ShortNameOrSlug falls back to Slug without it.
	ShortName string `json:"short_name,omitempty"`
	// Created is when the entry was added and Revised when its scope last changed, both in whole UTC seconds;
	// zero, stored as no key, means unknown.
	Created time.Time `json:"created,omitzero"`
	Revised time.Time `json:"revised,omitzero"`
	// Released is when a write last released the task, in whole UTC seconds, and orders its parent's release queue;
	// zero, stored as no key, means the release predates the stamp, and the queue then reads Created.
	// Only the write critical section and MoveInQueue set it.
	Released time.Time `json:"released,omitzero"`

	// OriginBranch names a branch origin already holds that the task's run reviews, pushing nothing;
	// empty for any other task.
	// A task that carries it runs the sampler recipe.
	OriginBranch string `json:"origin_branch,omitempty"`
	// ReviewPullRequest is the number of the pull request OriginBranch is the head of, zero for none.
	ReviewPullRequest int `json:"review_pull_request,omitempty"`

	// AheadOf lists the slugs of the dependencies whose plan this entry's run plans or parks ahead of.
	// It is a run fact like Status, written only by SetAheadOf and cleared with the run status.
	AheadOf []string `json:"ahead_of,omitempty"`

	// RunSettings maps a module name to a mapping of that module's config keys, nested as in its YAML file;
	// an empty value is stored as no field.
	RunSettings map[string]any `json:"run_settings,omitempty"`
	// Profile names the hub run profile whose settings lie under RunSettings at seeding; empty means none.
	Profile string `json:"profile,omitempty"`
	// LeanQuotes quotes from Body each change the entry asked for when a write gave it the profile lean, nil for none.
	// The quotes stay when the entry leaves that profile.
	LeanQuotes []LeanQuote `json:"lean_quotes,omitempty"`
	// Account names the Claude account the entry's runs take: beamsetting.AccountAuto or a hub letter.
	// It may hold the legacy default or account number an older build wrote.
	// Empty means unset.
	Account string `json:"account,omitempty"`
	// OwnerMachine names the machine that owns the entry; empty means none is recorded, and a note never carries one.
	OwnerMachine string `json:"owner_machine,omitempty"`
	// Project names the project entry this entry belongs to; empty means it belongs to none.
	Project string `json:"project,omitempty"`
	// Dossiers lists the slugs of the dossiers the entry came from, nil for none; an action carries none.
	// The board stores the report of each one.
	Dossiers []string `json:"dossiers,omitempty"`
	// Order lists the slugs of the project's member entries in plan order; only a project carries it.
	Order []string `json:"order,omitempty"`
	// Beam reports whether a project is a beam, a long-lived pair that runs its members; only a project carries it.
	Beam bool `json:"beam,omitempty"`
	// BeamColor is the #rrggbb colour a beam project's VS Code windows show, recorded once by the owner setter;
	// only a beam project carries it.
	BeamColor string `json:"beam_color,omitempty"`
	// RootDriven marks a beam project whose tasks are driven from above it.
	// The dobby and orch of the nearest self-driven worktree above it drive them, the prime's at the top.
	// False marks a self-driven beam, which runs a dobby and an orch of its own.
	// A root-driven beam records no owner, so it reads the owner of the worktree above it and moves with it.
	// Only the owner setter writes it: `lym beam create` sets it on a new beam,
	// and `lym adopt` or `lym beam start-goal` of the beam clears it.
	// Only a beam project carries it.
	RootDriven bool `json:"root_driven,omitempty"`
	// Lane names the lane a project's tasks start in, LaneFast or empty for the plain release queue;
	// only a project carries it.
	Lane string `json:"lane,omitempty"`
	// Budget is the limits a project's goal is worked under, nil for none; only a project carries it.
	// Once the goal is approved, only the operator changes it.
	Budget *GoalBudget `json:"budget,omitempty"`
	// EndPullRequest makes a beam project's own landing wait for the operator's approval of its pull request.
	// False leaves that to the beam's settings; only a project carries it.
	// Once the goal is approved, only the operator changes it.
	EndPullRequest bool `json:"end_pull_request,omitempty"`
	// GoalApproved is when the operator approved the goal the project's body states, in whole UTC seconds.
	// It is zero, stored as no key, while no approval stands.
	// Only ApproveGoal and WithdrawGoal write it, and a payload naming it is refused as an unknown field.
	GoalApproved time.Time `json:"goal_approved,omitzero"`
	// GoalLevel is the level the operator chose with the approval.
	// It is empty while no approval stands, and for an approval older than the field; ApprovedLevel reads both.
	// Only the writes that approve or withdraw a goal set it, and a payload naming it is refused as an unknown field.
	GoalLevel stopclass.BeamLevel `json:"goal_level,omitempty"`
	// GoalRuns are the starts of runs counted since the approval, oldest first.
	// Only ClaimRunStart adds to it, and a payload naming it is refused as an unknown field.
	GoalRuns []GoalRun `json:"goal_runs,omitempty"`
	// GoalAccepted are the shoulds of the goal accepted as good enough, in the order they were accepted.
	// Only AcceptCheck adds to it, and a payload naming it is refused as an unknown field.
	GoalAccepted []AcceptedCheck `json:"goal_accepted,omitempty"`
	// GoalEvaluations are the evaluations of the goal since the approval, oldest first.
	// Only RecordEvaluation adds to it, and a payload naming it is refused as an unknown field.
	GoalEvaluations []GoalEvaluation `json:"goal_evaluations,omitempty"`
	// GoalIdle are the stretches since the approval in which nothing could work towards the goal, oldest first.
	// The last one is open while the project is done.
	// Only the board itself changes it, from a reading of the idle time, the project's status or a replay.
	// A payload naming it is refused as an unknown field.
	GoalIdle []GoalIdle `json:"goal_idle,omitempty"`
	// GoalParentIn is the slug of the latest evaluation the parent branch was found in the project's branch for.
	// Only RecordGoalParentIn writes it, and a payload naming it is refused as an unknown field.
	GoalParentIn string `json:"goal_parent_in,omitempty"`
	// GoalPolish is the polish round of the approved goal, nil until a write first meets every check.
	// A write that finds every check met already sets none.
	// Only the board sets it, and a payload naming it is refused as an unknown field.
	GoalPolish *GoalPolish `json:"goal_polish,omitempty"`
	// GoalNeed marks a note under a goal as GoalNeedNeeded or GoalNeedCanWait, empty for no mark.
	// Only a note carries it.
	GoalNeed string `json:"goal_need,omitempty"`
	// Evaluation marks a task whose run evaluates the approved goal of its project; only a task carries it.
	Evaluation bool `json:"evaluation,omitempty"`
	// Front marks a task lym filed ahead of its worktree's other starts; only FileFrontTask sets it.
	Front bool `json:"front,omitempty"`
	// OnLand is the key of the action that runs when the front task lands; empty for any other entry.
	OnLand string `json:"on_land,omitempty"`
	// Discussed marks an entry whose run's Discussion was approved;
	// lym stored its decision record as decision-<slug>.md.
	// Only StoreDecisionRecord sets it.
	Discussed bool `json:"discussed,omitempty"`
	// RecordBodySHA256 is the hex sha256 of the body the entry had when a write last stored its decision record;
	// empty when no write has stamped it.
	// Only a write that stores the record sets it, and a payload naming it is refused as an unknown field.
	RecordBodySHA256 string `json:"record_body_sha256,omitempty"`
	// OutsiderText marks an entry holding unvetted text from a GitHub issue an account the hub does not trust wrote to.
	// Only an older build set the mark.
	// A merge and a recurring filing carry it over, and no write clears it.
	// A payload naming it is refused as an unknown field.
	OutsiderText bool `json:"outsider_text,omitempty"`
	// Parked is the operator's reason for parking the entry, empty when it is not parked.
	// No write releases a parked task or a task of a parked project, and no run of one starts;
	// the operator sets or clears it, or an orch on the operator's word.
	Parked string `json:"parked,omitempty"`
	// TriageSkip is the reason the triage with auto on leaves the note out, empty when the note is not skipped.
	// Only a note carries it, and any session may set or clear it.
	TriageSkip string `json:"triage_skip,omitempty"`
	// MotifReason is the stated reason a bug or enhancement task runs the motif recipe, empty when none is stated.
	// A bug or enhancement task on that recipe needs one, and no run's agent sets, changes or clears it.
	MotifReason string `json:"motif_reason,omitempty"`
	// Recur is how often a recurring note acts: RecurDaily, RecurWeekly, RecurMonthly, or an interval such as `36h`.
	// It is empty for a note that does not recur, and only a note carries it.
	Recur string `json:"recur,omitempty"`
	// RecurKind is what a recurring note does when it is due: RecurMail, or empty for one that files a task.
	RecurKind string `json:"recur_kind,omitempty"`
	// RecurTo is the full name of the strand a note of kind RecurMail mails, empty for the orch that serves the note.
	RecurTo string `json:"recur_to,omitempty"`
	// RecurFiled is the key of the last task filed or mail sent from the recurring note, empty before the first.
	// Only the write that files or records it stamps it, and a payload naming it is refused as an unknown field.
	RecurFiled string `json:"recur_filed,omitempty"`
	// RecurFiledAt is when the last task was filed or mail sent from the recurring note, in whole UTC seconds.
	// It is zero before the first, and for a note whose last task a build that stored no time filed.
	// Only the write that files or records it stamps it, and a payload naming it is refused as an unknown field.
	RecurFiledAt time.Time `json:"recur_filed_at,omitzero"`
	// RecurAt is the day and clock time within Recur's period the task is filed at, empty for the period's first check.
	// It reads `06:00` for a daily note, `Monday 06:00` for a weekly one and `15 06:00` for a monthly one.
	RecurAt string `json:"recur_at,omitempty"`
	// RecurSet is when Recur or RecurAt was last changed, in whole UTC seconds, zero for a note with no RecurAt.
	// Only the write critical section stamps it, and a payload naming it is refused as an unknown field.
	RecurSet time.Time `json:"recur_set,omitzero"`
	// RecurType is the type label the tasks a chore files carry, empty for an entry that is no chore.
	// The board takes it from the type label a write gives the note beside its recur,
	// and a payload naming it is refused as an unknown field.
	RecurType string `json:"recur_type,omitempty"`
	// Chore is the slug of the chore that filed the task, empty for any other entry.
	// Only the write that files the task stamps it, and a payload naming it is refused as an unknown field.
	Chore string `json:"chore,omitempty"`
	// FiledBy is the slug in the session name of the agent, of a run of the board's hub, that added the note.
	// It is empty for a note any other session added.
	// Only the write that adds the note stamps it, and no write changes it.
	// A payload naming it is refused as an unknown field.
	FiledBy string `json:"filed_by,omitempty"`
	// Followup is the slug of the user note a research task's result reaches the operator through.
	// It is empty before the task's first release and for a task that owes no such note.
	// Only the write critical section sets it, and a payload naming it is refused as an unknown field.
	Followup string `json:"followup,omitempty"`
	// FollowupWritten reports that the task's current run, or its last one, has written the body of that note.
	// Only the write critical section sets it, and a payload naming it is refused as an unknown field.
	FollowupWritten bool `json:"followup_written,omitempty"`
	// FollowupStub marks a follow-up note that still holds the body lym filed it with.
	// Only the write critical section sets it, and a payload naming it is refused as an unknown field.
	FollowupStub bool `json:"followup_stub,omitempty"`
	// FollowupOff has a release file no follow-up note for the task, whatever its labels.
	// A note may carry it for the task made of it; a project and an action carry none.
	FollowupOff bool `json:"followup_off,omitempty"`
	// Script is the name of the configured script an action runs; only an action carries it.
	Script string `json:"script,omitempty"`
	// Holds lists the slugs of the tasks that must not land before the action is done; only an action carries it.
	Holds []string `json:"holds,omitempty"`
	// OperatorRelease is the name of the script the operator released the action for, empty when no such release stands.
	// Only the write critical section sets it, and a payload naming it is refused as an unknown field.
	OperatorRelease string `json:"operator_release,omitempty"`
	// OperatorReleaseCommit is the full id of the one commit the operator's release holds for, empty when it holds for any.
	// It is written with OperatorRelease alone, and a payload naming it is refused as an unknown field.
	OperatorReleaseCommit string `json:"operator_release_commit,omitempty"`
	// ActionRun is the id of the last run of an action's script, empty when none started since its last release.
	// This field and the other Action fields are written by StartNextAction, RecordActionSuccess and SettleAction alone.
	// A release clears them, and a payload naming one is refused as an unknown field.
	ActionRun string `json:"action_run,omitempty"`
	// ActionMachine is the name of the machine that started that run.
	ActionMachine string `json:"action_machine,omitempty"`
	// ActionCommit is the commit the script ran at.
	// It is empty until the script's success is recorded or the run settles, and when the run recorded none.
	ActionCommit string `json:"action_commit,omitempty"`
	// ActionFailure says which step of the run failed and how, empty for a run in which nothing failed.
	// A done action carries one when a step after its script failed.
	ActionFailure string `json:"action_failure,omitempty"`
	// ActionSucceeded is when the success of the script of a running action was recorded, in whole UTC seconds.
	// The action then shows as done, and still holds what waits on it until it settles, which clears the time.
	ActionSucceeded time.Time `json:"action_succeeded,omitzero"`
	// ActionSettled is when the action was marked done or failed, in whole UTC seconds.
	ActionSettled time.Time `json:"action_settled,omitzero"`
	// ActionRunnerDeaths is how many runs in a row since the last release ended with the runner dead before the script.
	ActionRunnerDeaths int `json:"action_runner_deaths,omitempty"`

	// Unknown holds the decoded entry's keys this binary does not know, each with its raw JSON value, nil when there are none.
	// Encoding writes them back after the known fields in key order.
	Unknown map[string]json.RawMessage `json:"-"`
}

// onLandKey is the board.json key of Task.OnLand.
const onLandKey = "on_land"

// The board.json and upsert payload keys of Task.OriginBranch and Task.ReviewPullRequest.
const (
	OriginBranchKey      = "origin_branch"
	ReviewPullRequestKey = "review_pull_request"
)

// rootDrivenKey is the board.json key of Task.RootDriven.
const rootDrivenKey = "root_driven"

// TriageSkipKey is the board.json and upsert payload key of Task.TriageSkip.
const TriageSkipKey = "triage_skip"

// taskKeys is the set of lower-cased JSON keys Task declares; a decoded key outside it is kept in Unknown.
var taskKeys = jsonKeySet(reflect.TypeFor[Task]())

// jsonKeySet returns the lower-cased JSON key of each exported field of struct type t:
// the tag name, else the field name, skipping fields tagged "-".
// The fields of an embedded struct without a tag name count as t's own.
func jsonKeySet(t reflect.Type) map[string]bool {
	keys := map[string]bool{}
	for i := range t.NumField() {
		field := t.Field(i)
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if field.Anonymous && name == "" && field.Type.Kind() == reflect.Struct {
			maps.Copy(keys, jsonKeySet(field.Type))
			continue
		}
		if !field.IsExported() {
			continue
		}
		if name == "-" {
			continue
		}
		if name == "" {
			name = field.Name
		}
		keys[strings.ToLower(name)] = true
	}
	return keys
}

// UnmarshalJSON decodes the known fields over t's current values, so a caller's pre-set defaults survive.
// Every other key is kept in Unknown.
// A recipe stored under a recipe's former name is read under its current name.
func (t *Task) UnmarshalJSON(data []byte) error {
	type plain Task
	decoded := plain(*t)
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*t = Task(decoded)
	t.Recipe = shedrun.CurrentRecipeName(t.Recipe)
	t.Unknown = jsonkeep.UnknownMembers(data, taskKeys)
	return nil
}

// MarshalJSON encodes the known fields, then the Unknown members after them in key order.
func (t Task) MarshalJSON() ([]byte, error) {
	type plain Task
	object, err := json.Marshal(plain(t))
	if err != nil {
		return nil, err
	}
	return jsonkeep.AppendUnknown(object, t.Unknown)
}

const (
	// KindTask is an entry that can run; KindNote is an idea or observation;
	// KindProject groups entries and is a beam when its Beam flag is set;
	// KindAction runs one configured script in the prime and has no run.
	KindTask    = "task"
	KindNote    = "note"
	KindProject = "project"
	KindAction  = "action"
)

// StatusDone is the status of an entry whose work landed, or that was marked done by hand.
const StatusDone = "done"

// IsDoneStatus reports whether status is StatusDone.
func IsDoneStatus(status *string) bool {
	return status != nil && *status == StatusDone
}

// isDone reports whether t's status is StatusDone.
func isDone(t Task) bool {
	return IsDoneStatus(t.Status)
}

// The priority values a note accepts; a task carries none.
// A normal priority is stored as the empty value, so a write of PriorityNormal stores no key.
const (
	PriorityHigh   = "high"
	PriorityNormal = "normal"
	PriorityLow    = "low"
)

// LaneFast is the lane of a project its dobby keeps one run going for:
// a task of the project starts ahead of the rest of the release queue while the project has no run going.
const LaneFast = "fast"

// CheckAccount refuses an entry account value that is in no account form.
// It also refuses an account number above 26, which has no letter.
// It passes auto, a letter A to Z, and the legacy default and account number from 1 to 26 an older build wrote.
// The empty value, unset, passes.
func CheckAccount(value string) error {
	if value == "" {
		return nil
	}
	switch _, form := beamsetting.ReadAccount(value); form {
	case beamsetting.AccountFormInvalid:
		return fmt.Errorf("account %q is none of %s; way forward: give one of those forms, or \"\" to clear it",
			value, beamsetting.AccountFormsText)
	case beamsetting.AccountFormUnlettered:
		return fmt.Errorf("account %q is an account number above 26, which has no letter in %s; way forward: give %s or a letter of that list, or \"\" to clear it",
			value, configengine.KeyName(beamsetting.AccountLettersModule, beamsetting.AccountLettersKey), beamsetting.AccountAuto)
	}
	return nil
}

// normalizeTask puts t into its stored form, or refuses it when its fields do not fit its kind.
// A normal priority and empty run settings are stored as the empty value,
// and the dates are stored in whole UTC seconds.
// A park's reason, a note's triage skip reason, a motif reason and the texts of its lean quotes are stored trimmed.
// Touches are stored cleaned, each once, and a malformed path is refused; so are the dossiers it names.
// An entry that is not a note holds no triage skip.
// One that does not recur holds no filing time, kind, receiver or record of a filing.
// An interval and a filing time that read are stored in one form each.
// The owner, beam color and root-driven mark are cleared unless t is a beam project.
// An entry with no run status holds no ahead_of.
// Only a project carries order, beam or lane, and a task's recipe is never the project recipe.
// A project carries none of depends_on, touches, profile, priority or followup_off,
// and a beam project carries no run_settings.
// A plain project's run_settings hold only the per-task beam keys other than account.
// No entry's run_settings hold beam.task_account, which only the prime's and a beam's beam.yaml set.
// An account takes one of its forms, and a beam project carries none.
// The review fields fit the entry and name a review a run could make.
// An action names a script and carries none of the fields that belong to the other kinds.
// Only an action names a script or holds landings.
// Only a project carries a budget and the facts of an approved goal, and only a task is an evaluation.
func normalizeTask(t *Task) error {
	clearEndedRunFacts(t)
	if t.Kind != KindTask && t.Kind != KindNote && t.Kind != KindProject && t.Kind != KindAction {
		return fmt.Errorf("kind %q is not one of %s, %s, %s, %s", t.Kind, KindTask, KindNote, KindProject, KindAction)
	}
	if err := checkActionFields(*t); err != nil {
		return err
	}
	touches, err := normalizeTouches(t.Kind, t.Slug, t.Touches)
	if err != nil {
		return err
	}
	t.Touches = touches
	if t.Dossiers, err = normalizeDossiers(t.Slug, t.Dossiers); err != nil {
		return err
	}
	if t.Priority == PriorityNormal {
		t.Priority = ""
	}
	if len(t.RunSettings) == 0 {
		t.RunSettings = nil
	}
	t.Parked = strings.TrimSpace(t.Parked)
	t.TriageSkip = strings.TrimSpace(t.TriageSkip)
	t.MotifReason = strings.TrimSpace(t.MotifReason)
	t.LeanQuotes = trimLeanQuotes(t.LeanQuotes)
	if t.Kind != KindNote {
		t.TriageSkip = ""
	}
	if t.Recur == "" {
		t.RecurFiled, t.RecurFiledAt = "", time.Time{}
		t.RecurAt, t.RecurSet = "", time.Time{}
		t.RecurKind, t.RecurTo = "", ""
	}
	if t.RecurKind == RecurTask {
		t.RecurKind = ""
	}
	if interval, reads := parseRecurInterval(t.Recur); reads {
		t.Recur = recurIntervalText(interval)
	}
	if at, reads := parseRecurAt(t.Recur, t.RecurAt); reads {
		t.RecurAt = at.text(t.Recur)
	}
	if t.Kind != KindProject || !t.Beam {
		t.OwnerMachine = ""
		t.BeamColor = ""
		t.RootDriven = false
	}
	t.Created = entryTime(t.Created)
	t.Revised = entryTime(t.Revised)
	if t.Priority != "" && t.Priority != PriorityHigh && t.Priority != PriorityLow {
		return fmt.Errorf("entry %q has priority %q, and a priority is one of %s, %s, %s: correct it, or set %q to clear it",
			t.Slug, t.Priority, PriorityHigh, PriorityNormal, PriorityLow, PriorityNormal)
	}
	if t.Kind == KindTask && t.Priority != "" {
		return fmt.Errorf("task %q has priority %q, and only a note carries a priority: set %q to clear it, or make a note a task with \"lym board promote\", which clears it",
			t.Slug, t.Priority, PriorityNormal)
	}
	if err := CheckAccount(t.Account); err != nil {
		return fmt.Errorf("entry %q: %w", t.Slug, err)
	}
	if beam, isMap := t.RunSettings[beamsetting.Module].(map[string]any); isMap {
		if _, set := beam[beamsetting.TaskAccountKey]; set {
			return fmt.Errorf("%s %q has run_settings %s.%s, which only the prime's or a beam's beam.yaml sets; way forward: drop it, and set the account of the entry's tasks in its account field, or set %s with `lym config beam --set %s=<value>` in the worktree of the prime or a beam",
				t.Kind, t.Slug, beamsetting.Module, beamsetting.TaskAccountKey, configengine.KeyName(beamsetting.Module, beamsetting.TaskAccountKey), beamsetting.TaskAccountKey)
		}
	}
	if err := checkReviewFields(*t); err != nil {
		return err
	}
	if err := normalizeGoalFields(t); err != nil {
		return err
	}
	if t.Kind == KindProject {
		return checkProjectFields(*t)
	}
	if len(t.Order) > 0 {
		return fmt.Errorf("%s %q has order, and only a project carries a plan order: drop the order field", t.Kind, t.Slug)
	}
	if t.Beam {
		return fmt.Errorf("%s %q has beam, and only a project can be a beam: drop the beam field", t.Kind, t.Slug)
	}
	if t.Lane != "" {
		return fmt.Errorf("%s %q has lane %q, and only a project carries a lane: drop the lane field, or set it on the entry's project", t.Kind, t.Slug, t.Lane)
	}
	if t.Kind == KindTask && t.Recipe == ProjectRecipe {
		return fmt.Errorf("task %q has recipe %q, and a task's recipe is tapestry, motif, darn, hardener or sampler: %q belongs to a beam project, so set the recipe to tapestry, motif, darn, hardener or sampler", t.Slug, t.Recipe, ProjectRecipe)
	}
	return nil
}

// checkReviewFields refuses a review of a branch no run could make, naming the field to correct.
// A project reviews nothing, a pull request needs the branch it comes from, and a review task runs the sampler recipe.
// A branch name that starts with "-" or holds whitespace is refused too.
func checkReviewFields(t Task) error {
	switch {
	case t.OriginBranch == "" && t.ReviewPullRequest == 0:
		return nil
	case t.Kind == KindProject:
		return fmt.Errorf("project %q has %s or %s, and only a task reviews a branch: drop both fields", t.Slug, OriginBranchKey, ReviewPullRequestKey)
	case t.OriginBranch == "":
		return fmt.Errorf("%s %q has %s %d and no %s: set %s to the pull request's head branch, or file the review with `lym review %d`",
			t.Kind, t.Slug, ReviewPullRequestKey, t.ReviewPullRequest, OriginBranchKey, OriginBranchKey, t.ReviewPullRequest)
	case t.ReviewPullRequest < 0:
		return fmt.Errorf("%s %q has %s %d, and a pull request number is positive: correct it, or drop the field", t.Kind, t.Slug, ReviewPullRequestKey, t.ReviewPullRequest)
	case strings.HasPrefix(t.OriginBranch, "-") || strings.ContainsAny(t.OriginBranch, " \t\r\n"):
		return fmt.Errorf("%s %q has %s %q, which is no branch name: set it to the branch as origin names it, such as feature/login", t.Kind, t.Slug, OriginBranchKey, t.OriginBranch)
	case t.Kind == KindTask && t.Recipe != shedrun.RecipeSampler:
		return fmt.Errorf("task %q has %s and recipe %q, and a review runs the %s recipe: set the recipe to %s, or drop %s", t.Slug, OriginBranchKey, t.Recipe, shedrun.RecipeSampler, shedrun.RecipeSampler, OriginBranchKey)
	}
	return nil
}

// clearEndedRunFacts clears the facts only a run holds from t when its status is not a run status.
// It clears AheadOf, so an entry whose run ended, was cancelled or landed keeps no plan-ahead mark.
func clearEndedRunFacts(t *Task) {
	if !IsRunStatus(t.Status) {
		t.AheadOf = nil
	}
}

// checkProjectFields refuses a project that carries a field only a task carries, naming the field to drop.
// A project's recipe is accepted only when it is empty or the project recipe.
// Its lane is accepted only when it is empty or LaneFast.
// A beam project carries no account or run_settings, since a beam keeps its settings in its beam.yaml.
// A plain project's run_settings hold only per-task beam keys, which its member tasks inherit.
func checkProjectFields(t Task) error {
	if t.Beam && t.Account != "" {
		return fmt.Errorf("beam project %q has account, and a beam keeps its account in its beam.yaml: drop the account field, and set it with `lym config beam --set account=<value>` in the beam's worktree", t.Slug)
	}
	if t.Beam && len(t.RunSettings) > 0 {
		return fmt.Errorf("beam project %q has run_settings, and a beam keeps its settings in its beam.yaml: drop the run_settings field, and set them with `lym config beam --set <key>=<value>` in the beam's worktree", t.Slug)
	}
	if err := checkProjectRunSettings(t); err != nil {
		return err
	}
	if t.Recipe != "" && t.Recipe != ProjectRecipe {
		return fmt.Errorf("project %q has recipe %q, and a project's recipe is %s: set the recipe to %q, or drop the recipe field", t.Slug, t.Recipe, ProjectRecipe, ProjectRecipe)
	}
	if t.Lane != "" && t.Lane != LaneFast {
		return fmt.Errorf("project %q has lane %q, and a project's lane is %q: set the lane to %q, or to \"\" to clear it", t.Slug, t.Lane, LaneFast, LaneFast)
	}
	carried := []struct {
		field   string
		present bool
	}{
		{"depends_on", len(t.DependsOn) > 0},
		{TouchesKey, len(t.Touches) > 0},
		{"profile", t.Profile != ""},
		{"priority", t.Priority != ""},
		{followupOffKey, t.FollowupOff},
	}
	for _, c := range carried {
		if c.present {
			return fmt.Errorf("project %q has %s, and a project carries no %s: drop the %s field", t.Slug, c.field, c.field, c.field)
		}
	}
	return nil
}

// checkProjectRunSettings refuses run_settings on a plain project that hold anything but per-task beam keys.
// The account keys are no such keys: a project keeps its tasks' account in its account field.
func checkProjectRunSettings(t Task) error {
	perTaskKeys := slices.DeleteFunc(slices.Clone(beamsetting.TaskKeys()), func(key string) bool {
		return key == beamsetting.AccountKey || key == beamsetting.TaskAccountKey
	})
	for _, module := range slices.Sorted(maps.Keys(t.RunSettings)) {
		keys, isObject := t.RunSettings[module].(map[string]any)
		if module != beamsetting.Module || !isObject {
			return fmt.Errorf("project %q has run_settings for %q, and a project's run_settings hold only the %s module's per-task keys %s; way forward: drop it, or set it on the project's member tasks",
				t.Slug, module, beamsetting.Module, strings.Join(perTaskKeys, ", "))
		}
		for _, key := range slices.Sorted(maps.Keys(keys)) {
			if !slices.Contains(perTaskKeys, key) {
				return fmt.Errorf("project %q has run_settings %s.%s, and a project's run_settings hold only the per-task keys %s; way forward: drop it, or set it on the project's member tasks",
					t.Slug, module, key, strings.Join(perTaskKeys, ", "))
			}
		}
	}
	return nil
}

// ShortNameOrSlug returns the short name of t, or its slug when no short name is set.
func (t Task) ShortNameOrSlug() string {
	if t.ShortName != "" {
		return t.ShortName
	}
	return t.Slug
}

// MaxSlugLength caps a slug's length so that slugs fit in directory names without hitting MAX_PATH.
const MaxSlugLength = 32

// validateSlugLength returns an error when slug exceeds MaxSlugLength characters.
func validateSlugLength(slug string) error {
	if len(slug) > MaxSlugLength {
		return fmt.Errorf("slug exceeds max length of %d characters: %q (%d chars)", MaxSlugLength, slug, len(slug))
	}
	return nil
}

// validateSlugNotReserved returns an error when slug is RootSubject, the slug of the root project.
// A project of that slug would overwrite the board file project-root.md.
func validateSlugNotReserved(slug string) error {
	if slug == RootSubject {
		return fmt.Errorf("slug %q is reserved for the root project: pick another slug", RootSubject)
	}
	return nil
}

// validateSlugIsFileName returns an error when slug holds a path separator, a colon or "..".
// The board joins every entry's slug into the names of its files in the board directory.
// Such a slug would name a file outside it, or one some file systems refuse.
// A colon also separates another hub's shortname from its slug in depends_on.
func validateSlugIsFileName(slug string) error {
	if strings.ContainsAny(slug, `/\`+ForeignRefSeparator) || strings.Contains(slug, "..") {
		return fmt.Errorf("slug %q holds a path separator, a colon or \"..\", and a slug names files in the board directory: pick a slug of letters, digits and dashes", slug)
	}
	return nil
}

// validateSlugNamesRun returns an error when slug does not fit the grammar of the names a run takes from it.
func validateSlugNamesRun(slug string) error {
	if agentname.ValidateSlug(slug) == nil {
		return nil
	}
	return fmt.Errorf("slug %q does not match %s, and a run names its branch, folder and agents by the slug: pick a slug of %s",
		slug, agentname.SlugGrammar, agentname.SlugRule)
}

// ValidateEntrySlug applies the rules every write applies to a new slug, whatever the entry's kind.
// They are the length limit, the root reservation, the file-name rule and that the slug can name a run.
func ValidateEntrySlug(slug string) error {
	if err := ValidateStoredSlug(slug); err != nil {
		return err
	}
	return validateSlugNamesRun(slug)
}

// unfitSlugRun matches a run of the characters BranchSlug replaces with one dash.
var unfitSlugRun = regexp.MustCompile(`[^a-z0-9-]+`)

// slugStandIn is what BranchSlug opens a form with that would otherwise open with no letter.
const slugStandIn = "entry"

// BranchSlug returns slug unchanged when it is a valid new slug.
// Otherwise it returns a form of slug that a longer new slug can open with, which can be longer than slug.
// The form starts with a lower-case letter and holds only lower-case ASCII letters, digits and dashes.
func BranchSlug(slug string) string {
	if ValidateEntrySlug(slug) == nil {
		return slug
	}
	form := strings.Trim(unfitSlugRun.ReplaceAllString(strings.ToLower(slug), "-"), "-")
	switch {
	case form == "":
		return slugStandIn
	case agentname.ValidateSlug(form) != nil:
		return slugStandIn + "-" + form
	}
	return form
}

// ValidateStoredSlug applies the length limit, root reservation and file-name rule to the slug of a stored entry.
// It admits characters no new slug takes, since a stored slug can hold them.
// The file-name rule refuses a path separator, a colon or "..".
func ValidateStoredSlug(slug string) error {
	if err := validateSlugLength(slug); err != nil {
		return err
	}
	if err := validateSlugIsFileName(slug); err != nil {
		return err
	}
	return validateSlugNotReserved(slug)
}

// NewTask builds a Task from a raw field map, assigning nextID.
// The map must hold a slug, each field's value must have the type it has on disk,
// and an entry given no kind is a note.
// Unknown fields are not rejected here; the caller must validate them.
func NewTask(fields map[string]any, nextID int) (Task, error) {
	slugVal, hasSlug := fields["slug"]
	if !hasSlug {
		return Task{}, fmt.Errorf("slug key is missing")
	}

	slugStr, ok := slugVal.(string)
	if !ok || slugStr == "" {
		return Task{}, fmt.Errorf("slug must be a non-empty string")
	}

	if err := ValidateEntrySlug(slugStr); err != nil {
		return Task{}, err
	}

	task := Task{
		ID:        nextID,
		Kind:      KindNote,
		Labels:    []string{},
		Issues:    []int{},
		DependsOn: []string{},
		Isolated:  false,
		Brief:     "",
		Body:      "",
		Status:    nil,
	}

	fieldsJSON, err := json.Marshal(fields)
	if err != nil {
		return Task{}, fmt.Errorf("marshal fields: %w", err)
	}

	err = json.Unmarshal(fieldsJSON, &task)
	if err != nil {
		return Task{}, fmt.Errorf("unmarshal fields: %w", err)
	}

	task.ID = nextID
	task.Slug = slugStr
	if task.Labels == nil {
		task.Labels = []string{}
	}
	if task.Issues == nil {
		task.Issues = []int{}
	}

	if err := normalizeTask(&task); err != nil {
		return Task{}, err
	}

	return task, nil
}

// ApplyPatch overlays fields onto existing and returns the updated Task, keeping the fields the patch does not name.
// The existing entry's kept keys come back with their exact digits.
// Unknown fields are not rejected here; the caller must validate them.
func ApplyPatch(existing Task, fields map[string]any) (Task, error) {
	existingJSON, err := json.Marshal(existing)
	if err != nil {
		return Task{}, fmt.Errorf("marshal existing: %w", err)
	}

	var existingMap map[string]json.RawMessage
	err = json.Unmarshal(existingJSON, &existingMap)
	if err != nil {
		return Task{}, fmt.Errorf("unmarshal existing: %w", err)
	}

	for k, v := range fields {
		encoded, err := json.Marshal(v)
		if err != nil {
			return Task{}, fmt.Errorf("marshal field %q: %w", k, err)
		}
		existingMap[k] = encoded
	}

	mergedJSON, err := json.Marshal(existingMap)
	if err != nil {
		return Task{}, fmt.Errorf("marshal merged: %w", err)
	}

	var result Task
	err = json.Unmarshal(mergedJSON, &result)
	if err != nil {
		return Task{}, fmt.Errorf("unmarshal merged: %w", err)
	}

	if result.Labels == nil {
		result.Labels = []string{}
	}
	if result.Issues == nil {
		result.Issues = []int{}
	}

	if result.Slug == "" {
		return Task{}, fmt.Errorf("slug key is missing or empty after patch")
	}

	if err := validateSlugLength(result.Slug); err != nil {
		return Task{}, err
	}
	// An entry already stored under a refused slug stays patchable; only a patch that moves an entry onto one is refused.
	if result.Slug != existing.Slug {
		if err := ValidateEntrySlug(result.Slug); err != nil {
			return Task{}, err
		}
	}

	if err := checkActionKind(existing.Slug, existing.Kind, result.Kind); err != nil {
		return Task{}, err
	}
	if err := normalizeTask(&result); err != nil {
		return Task{}, err
	}

	return result, nil
}

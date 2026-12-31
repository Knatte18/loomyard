// replay.go implements FabricReplay, the board's Bolt replayer and run ledger:
// the by-entry merge of a local board commit onto origin's board.

package boardengine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/entrymerge"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
)

// Names and name parts of the overview, design and decision files a replay recognises at the Bolt root.
const (
	overviewFile       = "README.md"
	designFilePrefix   = "design-"
	designFileSuffix   = ".md"
	decisionFilePrefix = "decision-"
	decisionFileSuffix = ".md"
)

// FabricReplay is the board's Bolt replayer, named board, and the run ledger over the board's store.
// It holds no state: Apply takes the board config from the request's directory.
type FabricReplay struct{}

// Name returns the replayer's registry name.
func (FabricReplay) Name() string { return "board" }

// Claims reports whether path, a Bolt-root-relative slash path, is a file of the board:
// the entry store, a rendered overview file, the view projection or the viewer page;
// a design file, a decision record, a stored dossier report or a file of a raddle store directory.
func (FabricReplay) Claims(path string) bool {
	if path == boardFile || path == BoardDataFile || path == BoardPageFile || isBoardOverview(path) {
		return true
	}
	if _, design := boardDesignSlug(path); design {
		return true
	}
	if _, record := boardRecordSlug(path); record {
		return true
	}
	if _, report := dossierReportSlug(path); report {
		return true
	}
	_, store := raddleStorePath(path)
	return store
}

// raddleStorePath reports whether path, a Bolt-root-relative slash path, is a file directly in a raddle store directory:
// `raddle/<sketch>/<name>` with no deeper segment.
// On success it returns the sketch slug.
func raddleStorePath(path string) (sketch string, ok bool) {
	rest, found := strings.CutPrefix(path, raddleStoreDirName+"/")
	if !found {
		return "", false
	}
	sketch, name, found := strings.Cut(rest, "/")
	if !found || sketch == "" || name == "" || strings.Contains(name, "/") {
		return "", false
	}
	return sketch, true
}

// File returns the Bolt file holding the board's entries, the run ledger's file.
func (FabricReplay) File() string { return boardFile }

// boardDesignSlug returns the slug of the entry a design file belongs to, and reports whether path is a design file:
// `design-<slug>.md` at the Bolt root.
func boardDesignSlug(path string) (string, bool) {
	name, found := strings.CutPrefix(path, designFilePrefix)
	if !found || strings.Contains(path, "/") {
		return "", false
	}
	slug, found := strings.CutSuffix(name, designFileSuffix)
	return slug, found && slug != ""
}

// boardRecordSlug returns the slug of the entry a decision record belongs to, and reports whether path is a decision record:
// `decision-<slug>.md` at the Bolt root.
func boardRecordSlug(path string) (string, bool) {
	name, found := strings.CutPrefix(path, decisionFilePrefix)
	if !found || strings.Contains(path, "/") {
		return "", false
	}
	slug, found := strings.CutSuffix(name, decisionFileSuffix)
	return slug, found && slug != ""
}

// isBoardOverview reports whether path is a rendered overview file at the Bolt root:
// `README.md`, `AUTONOMY.md` or a project's `project-<slug>.md`.
// An overview is re-rendered output and names no entry change.
func isBoardOverview(path string) bool {
	if path == overviewFile || path == AutonomyPageFile {
		return true
	}
	name, found := strings.CutPrefix(path, projectFilePrefix)
	slug, isMarkdown := strings.CutSuffix(name, designFileSuffix)
	return found && isMarkdown && slug != "" && !strings.Contains(path, "/")
}

// entriesBySlug decodes the raw entries of a `board.json`, keyed by slug and compacted so two writes of the same entry compare equal.
// An absent or empty file holds none.
// It reads only the entries' slugs, never their meaning.
func entriesBySlug(data []byte) (map[string]string, error) {
	entries := map[string]string{}
	if len(bytes.TrimSpace(data)) == 0 {
		return entries, nil
	}
	var file struct {
		Entries []json.RawMessage `json:"entries"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, err
	}
	for _, raw := range file.Entries {
		var key struct {
			Slug string `json:"slug"`
		}
		if err := json.Unmarshal(raw, &key); err != nil {
			return nil, err
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, raw); err != nil {
			return nil, err
		}
		entries[key.Slug] = compact.String()
	}
	return entries, nil
}

// CommitRuns returns the slugs of the entries a commit of paths changes, sorted:
// each entry of `board.json` that differs between before and after, and each design file's and decision record's entry.
// before and after are the entry store as the commit's parent and the commit holds it.
// Both are read only when paths names the entry store.
// An overview file names no entry.
func (FabricReplay) CommitRuns(before, after []byte, paths []string) ([]string, error) {
	slugs := map[string]bool{}
	for _, path := range paths {
		if slug, design := boardDesignSlug(path); design {
			slugs[slug] = true
		}
		if slug, record := boardRecordSlug(path); record {
			slugs[slug] = true
		}
	}
	if slices.Contains(paths, boardFile) {
		beforeEntries, err := entriesBySlug(before)
		if err != nil {
			return nil, fmt.Errorf("parent %s: %w", boardFile, err)
		}
		afterEntries, err := entriesBySlug(after)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", boardFile, err)
		}
		for slug, entry := range afterEntries {
			if beforeEntries[slug] != entry {
				slugs[slug] = true
			}
		}
		for slug := range beforeEntries {
			if _, kept := afterEntries[slug]; !kept {
				slugs[slug] = true
			}
		}
	}
	result := make([]string, 0, len(slugs))
	for slug := range slugs {
		result = append(result, slug)
	}
	slices.Sort(result)
	return result, nil
}

// replayFields lists every entry field a replay merges, in the order a change reports them.
// Id, handle, created, revised, filed_by and unknown keys are not merged as fields:
// the id and handle are origin's, the dates follow the changes, filed_by is set once with the added note,
// and an unknown key stays as origin holds it.
var replayFields = entrymerge.Table[Task]{
	Key: func(t Task) string { return t.Slug },
	Fields: []entrymerge.Field[Task]{
		{Name: "title", Get: func(t Task) any { return t.Title }, Set: func(dst *Task, src Task) { dst.Title = src.Title }},
		{Name: "kind", Get: func(t Task) any { return t.Kind }, Set: func(dst *Task, src Task) { dst.Kind = src.Kind }},
		{Name: "labels", Get: func(t Task) any { return orEmpty(t.Labels) }, Set: func(dst *Task, src Task) { dst.Labels = slices.Clone(src.Labels) }},
		{Name: "issues", Get: func(t Task) any { return orEmpty(t.Issues) }, Set: func(dst *Task, src Task) { dst.Issues = slices.Clone(src.Issues) }},
		{Name: "recipe", Get: func(t Task) any { return t.Recipe }, Set: func(dst *Task, src Task) { dst.Recipe = src.Recipe }},
		{Name: "priority", Get: func(t Task) any { return t.Priority }, Set: func(dst *Task, src Task) { dst.Priority = src.Priority }},
		{Name: "depends_on", Get: func(t Task) any { return orEmpty(t.DependsOn) }, Set: func(dst *Task, src Task) { dst.DependsOn = slices.Clone(src.DependsOn) }},
		{Name: TouchesKey, Get: func(t Task) any { return orEmpty(t.Touches) }, Set: func(dst *Task, src Task) { dst.Touches = slices.Clone(src.Touches) }},
		{Name: "isolated", Get: func(t Task) any { return t.Isolated }, Set: func(dst *Task, src Task) { dst.Isolated = src.Isolated }},
		{Name: "brief", Get: func(t Task) any { return t.Brief }, Set: func(dst *Task, src Task) { dst.Brief = src.Brief }},
		{Name: "body", Get: func(t Task) any { return t.Body }, Set: func(dst *Task, src Task) { dst.Body = src.Body }},
		{Name: "status", Get: func(t Task) any { return statusText(t.Status) }, Set: func(dst *Task, src Task) { dst.Status = cloneTasks([]Task{src})[0].Status }},
		{Name: "short_name", Get: func(t Task) any { return t.ShortName }, Set: func(dst *Task, src Task) { dst.ShortName = src.ShortName }},
		{Name: "run_settings", Get: func(t Task) any { return orNilSettings(t.RunSettings) }, Set: func(dst *Task, src Task) { dst.RunSettings = cloneSettings(src.RunSettings) }},
		{Name: "profile", Get: func(t Task) any { return t.Profile }, Set: func(dst *Task, src Task) { dst.Profile = src.Profile }},
		{Name: "account", Get: func(t Task) any { return t.Account }, Set: func(dst *Task, src Task) { dst.Account = src.Account }},
		{Name: "owner_machine", Get: func(t Task) any { return t.OwnerMachine }, Set: func(dst *Task, src Task) { dst.OwnerMachine = src.OwnerMachine }},
		{Name: "project", Get: func(t Task) any { return t.Project }, Set: func(dst *Task, src Task) { dst.Project = src.Project }},
		{Name: DossiersKey, Get: func(t Task) any { return orEmpty(t.Dossiers) }, Set: func(dst *Task, src Task) { dst.Dossiers = slices.Clone(src.Dossiers) }},
		{Name: "order", Get: func(t Task) any { return orEmpty(t.Order) }, Set: func(dst *Task, src Task) { dst.Order = slices.Clone(src.Order) }},
		{Name: "lane", Get: func(t Task) any { return t.Lane }, Set: func(dst *Task, src Task) { dst.Lane = src.Lane }},
		{Name: OriginBranchKey, Get: func(t Task) any { return t.OriginBranch }, Set: func(dst *Task, src Task) { dst.OriginBranch = src.OriginBranch }},
		{Name: ReviewPullRequestKey, Get: func(t Task) any { return t.ReviewPullRequest }, Set: func(dst *Task, src Task) { dst.ReviewPullRequest = src.ReviewPullRequest }},
		{Name: "ahead_of", Get: func(t Task) any { return orEmpty(t.AheadOf) }, Set: func(dst *Task, src Task) { dst.AheadOf = slices.Clone(src.AheadOf) }},
		{Name: "beam", Get: func(t Task) any { return t.Beam }, Set: func(dst *Task, src Task) { dst.Beam = src.Beam }},
		{Name: budgetKey, Get: func(t Task) any { return t.Budget }, Set: func(dst *Task, src Task) { dst.Budget = cloneBudget(src.Budget) }},
		{Name: endPullRequestKey, Get: func(t Task) any { return t.EndPullRequest }, Set: func(dst *Task, src Task) { dst.EndPullRequest = src.EndPullRequest }},
		{Name: goalApprovedKey, Get: func(t Task) any { return t.GoalApproved }, Set: func(dst *Task, src Task) { dst.GoalApproved = src.GoalApproved }},
		{Name: goalLevelKey, Get: func(t Task) any { return t.GoalLevel }, Set: func(dst *Task, src Task) { dst.GoalLevel = src.GoalLevel }},
		// Two machines may each count a start, and a start left out would let the project pass its budget.
		{Name: goalRunsKey, Get: func(t Task) any { return orEmpty(t.GoalRuns) }, Set: func(dst *Task, src Task) { dst.GoalRuns = slices.Clone(src.GoalRuns) },
			Join: func(dst *Task, src Task) { dst.GoalRuns = joinGoalRuns(dst.GoalRuns, src.GoalRuns) }},
		{Name: goalAcceptedKey, Get: func(t Task) any { return orEmpty(t.GoalAccepted) }, Set: func(dst *Task, src Task) { dst.GoalAccepted = slices.Clone(src.GoalAccepted) }},
		// An evaluation left out would hide a check that passed or failed on the other machine.
		{Name: goalEvaluationsKey, Get: func(t Task) any { return orEmpty(t.GoalEvaluations) }, Set: func(dst *Task, src Task) { dst.GoalEvaluations = slices.Clone(src.GoalEvaluations) },
			Join: func(dst *Task, src Task) {
				dst.GoalEvaluations = joinGoalEvaluations(dst.GoalEvaluations, src.GoalEvaluations)
			}},
		{Name: goalIdleKey, Get: func(t Task) any { return orEmpty(t.GoalIdle) }, Set: func(dst *Task, src Task) { dst.GoalIdle = slices.Clone(src.GoalIdle) },
			Join: func(dst *Task, src Task) { dst.GoalIdle = joinGoalIdle(dst.GoalIdle, src.GoalIdle) }},
		{Name: goalParentInKey, Get: func(t Task) any { return t.GoalParentIn }, Set: func(dst *Task, src Task) { dst.GoalParentIn = src.GoalParentIn }},
		{Name: goalPolishKey, Get: func(t Task) any { return t.GoalPolish }, Set: func(dst *Task, src Task) { dst.GoalPolish = clonePolish(src.GoalPolish) }},
		{Name: goalNeedKey, Get: func(t Task) any { return t.GoalNeed }, Set: func(dst *Task, src Task) { dst.GoalNeed = src.GoalNeed }},
		{Name: evaluationKey, Get: func(t Task) any { return t.Evaluation }, Set: func(dst *Task, src Task) { dst.Evaluation = src.Evaluation }},
		{Name: followupKey, Get: func(t Task) any { return t.Followup }, Set: func(dst *Task, src Task) { dst.Followup = src.Followup }},
		{Name: followupWrittenKey, Get: func(t Task) any { return t.FollowupWritten }, Set: func(dst *Task, src Task) { dst.FollowupWritten = src.FollowupWritten }},
		{Name: followupStubKey, Get: func(t Task) any { return t.FollowupStub }, Set: func(dst *Task, src Task) { dst.FollowupStub = src.FollowupStub }},
		{Name: followupOffKey, Get: func(t Task) any { return t.FollowupOff }, Set: func(dst *Task, src Task) { dst.FollowupOff = src.FollowupOff }},
		{Name: "front", Get: func(t Task) any { return t.Front }, Set: func(dst *Task, src Task) { dst.Front = src.Front }},
		{Name: onLandKey, Get: func(t Task) any { return t.OnLand }, Set: func(dst *Task, src Task) { dst.OnLand = src.OnLand }},
		{Name: "discussed", Get: func(t Task) any { return t.Discussed }, Set: func(dst *Task, src Task) { dst.Discussed = src.Discussed }},
		{Name: "record_body_sha256", Get: func(t Task) any { return t.RecordBodySHA256 }, Set: func(dst *Task, src Task) { dst.RecordBodySHA256 = src.RecordBodySHA256 }},
		{Name: "beam_color", Get: func(t Task) any { return t.BeamColor }, Set: func(dst *Task, src Task) { dst.BeamColor = src.BeamColor }},
		{Name: rootDrivenKey, Get: func(t Task) any { return t.RootDriven }, Set: func(dst *Task, src Task) { dst.RootDriven = src.RootDriven }},
		{Name: "released", Get: func(t Task) any { return t.Released }, Set: func(dst *Task, src Task) { dst.Released = src.Released }},
		{Name: parkedKey, Get: func(t Task) any { return t.Parked }, Set: func(dst *Task, src Task) { dst.Parked = src.Parked }},
		{Name: TriageSkipKey, Get: func(t Task) any { return t.TriageSkip }, Set: func(dst *Task, src Task) { dst.TriageSkip = src.TriageSkip }},
		{Name: MotifReasonKey, Get: func(t Task) any { return t.MotifReason }, Set: func(dst *Task, src Task) { dst.MotifReason = src.MotifReason }},
		{Name: recurKey, Get: func(t Task) any { return t.Recur }, Set: func(dst *Task, src Task) { dst.Recur = src.Recur }},
		{Name: recurFiledKey, Get: func(t Task) any { return t.RecurFiled }, Set: func(dst *Task, src Task) { dst.RecurFiled = src.RecurFiled }},
		{Name: recurFiledAtKey, Get: func(t Task) any { return t.RecurFiledAt }, Set: func(dst *Task, src Task) { dst.RecurFiledAt = src.RecurFiledAt }},
		{Name: recurAtKey, Get: func(t Task) any { return t.RecurAt }, Set: func(dst *Task, src Task) { dst.RecurAt = src.RecurAt }},
		{Name: recurSetKey, Get: func(t Task) any { return t.RecurSet }, Set: func(dst *Task, src Task) { dst.RecurSet = src.RecurSet }},
		{Name: recurTypeKey, Get: func(t Task) any { return t.RecurType }, Set: func(dst *Task, src Task) { dst.RecurType = src.RecurType }},
		{Name: choreKey, Get: func(t Task) any { return t.Chore }, Set: func(dst *Task, src Task) { dst.Chore = src.Chore }},
		{Name: scriptKey, Get: func(t Task) any { return t.Script }, Set: func(dst *Task, src Task) { dst.Script = src.Script }},
		{Name: holdsKey, Get: func(t Task) any { return orEmpty(t.Holds) }, Set: func(dst *Task, src Task) { dst.Holds = slices.Clone(src.Holds) }},
		{Name: operatorReleaseKey, Get: func(t Task) any { return t.OperatorRelease }, Set: func(dst *Task, src Task) { dst.OperatorRelease = src.OperatorRelease }},
		{Name: operatorReleaseCommitKey, Get: func(t Task) any { return t.OperatorReleaseCommit }, Set: func(dst *Task, src Task) { dst.OperatorReleaseCommit = src.OperatorReleaseCommit }},
		{Name: actionRunKey, Get: func(t Task) any { return t.ActionRun }, Set: func(dst *Task, src Task) { dst.ActionRun = src.ActionRun }},
		{Name: actionMachineKey, Get: func(t Task) any { return t.ActionMachine }, Set: func(dst *Task, src Task) { dst.ActionMachine = src.ActionMachine }},
		{Name: actionCommitKey, Get: func(t Task) any { return t.ActionCommit }, Set: func(dst *Task, src Task) { dst.ActionCommit = src.ActionCommit }},
		{Name: actionFailureKey, Get: func(t Task) any { return t.ActionFailure }, Set: func(dst *Task, src Task) { dst.ActionFailure = src.ActionFailure }},
		{Name: actionSettledKey, Get: func(t Task) any { return t.ActionSettled }, Set: func(dst *Task, src Task) { dst.ActionSettled = src.ActionSettled }},
		{Name: actionSucceededKey, Get: func(t Task) any { return t.ActionSucceeded }, Set: func(dst *Task, src Task) { dst.ActionSucceeded = src.ActionSucceeded }},
		{Name: actionRunnerDeathsKey, Get: func(t Task) any { return t.ActionRunnerDeaths }, Set: func(dst *Task, src Task) { dst.ActionRunnerDeaths = src.ActionRunnerDeaths }},
		// The outsider mark is sticky: a side that set it wins, since no write clears it.
		{Name: outsiderTextKey, Get: func(t Task) any { return t.OutsiderText }, Set: func(dst *Task, src Task) { dst.OutsiderText = dst.OutsiderText || src.OutsiderText }},
	},
}

// outsiderTextKey is the board.json key of Task.OutsiderText.
const outsiderTextKey = "outsider_text"

// orEmpty returns values, or an empty slice for nil, so a nil and an empty slice compare equal.
func orEmpty[T any](values []T) []T {
	if values == nil {
		return []T{}
	}
	return values
}

// orNilSettings returns nil for an empty run settings map, so a nil and an empty map compare equal.
func orNilSettings(settings map[string]any) map[string]any {
	if len(settings) == 0 {
		return nil
	}
	return settings
}

// statusText returns the status an entry carries, empty when it carries none.
func statusText(status *string) string {
	if status == nil {
		return ""
	}
	return *status
}

// parsePrimeOwner decodes the top-level prime_owner of a board.json read from a commit.
// An absent or empty file, or an absent key, yields the empty string.
func parsePrimeOwner(data []byte) (string, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return "", nil
	}
	var decoded struct {
		PrimeOwner string `json:"prime_owner"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return "", err
	}
	return decoded.PrimeOwner, nil
}

// parseReplayBoard decodes a board.json read from a commit into its entries, keyed by slug and in file order.
// An absent or empty file is a board with no entry.
// A note with recur reads as a chore under vocab, as a load of the board reads it.
func parseReplayBoard(data []byte, vocab Vocabulary) (map[string]Task, []Task, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]Task{}, nil, nil
	}
	tasks, err := ParseBoardTasks(data)
	if err != nil {
		return nil, nil, err
	}
	bySlug := make(map[string]Task, len(tasks))
	for i := range tasks {
		settleChore(&tasks[i], vocab)
		bySlug[tasks[i].Slug] = tasks[i]
	}
	return bySlug, tasks, nil
}

// Runs decodes data, a `board.json`, into one run per entry, in file order.
// Each holds the entry's slug, whether it is done, whether its status is a run status and its created stamp.
// Empty data holds no entry.
func (FabricReplay) Runs(data []byte) ([]fabriclayout.LedgerRun, error) {
	_, tasks, err := parseReplayBoard(data, Vocabulary{})
	if err != nil {
		return nil, err
	}
	runs := make([]fabriclayout.LedgerRun, len(tasks))
	for i, task := range tasks {
		runs[i] = fabriclayout.LedgerRun{Slug: task.Slug, Ended: isDone(task), Running: IsRunStatus(task.Status), Created: task.Created}
	}
	return runs, nil
}

// replayRun is the state of one replay: origin's store, the three sides of the commit;
// and what has been applied or set aside so far.
type replayRun struct {
	store *Store
	// origin is the entries as origin's tip holds them, the baseline the run lock judges each change's net effect against.
	origin []Task
	// commit is the entries as the commit leaves them.
	commit      []Task
	base        map[string]Task
	refusedAdds map[string]bool
	// lostAdds holds the slugs of the added entries origin already held under a different entry, whose add was reported lost.
	lostAdds map[string]bool
	// removed holds the slugs of the entries the replay removed.
	removed []string
	// ownWait reports whether the commit's change of a wait on a slug is one the board made itself.
	ownWait func(slug string) bool
	result  fabriclayout.ReplayResult
	applied bool
	// The holds and machine registry of the merge base, the commit's parent and the commit.
	baseHolds, parentHolds, commitHolds          []Hold
	baseMachines, parentMachines, commitMachines Registry
	// The record of other hubs' entries of the commit's parent and of the commit.
	parentForeign, commitForeign map[string]ForeignEntry
}

// sameHold reports whether two holds are equal in every field.
func sameHold(a, b Hold) bool { return reflect.DeepEqual(a, b) }

// containsHold reports whether holds holds a hold equal to hold.
func containsHold(holds []Hold, hold Hold) bool {
	return slices.ContainsFunc(holds, func(candidate Hold) bool { return sameHold(candidate, hold) })
}

// refuseOverAnotherMachinesNewHold judges the commit's hold changes against origin's holds.
// It reports whether it refused.
// A commit that changes no hold is never refused.
// Otherwise it is refused whole when origin holds a hold the commit's parent did not hold.
// The refusal applies when that hold was written by a machine other than the one the commit's hold changes name.
// That machine is the machine of each hold the commit added, else the machine of each hold it removed.
// The refusal is one finding, and nothing of the commit's board.json change is applied.
func (r *replayRun) refuseOverAnotherMachinesNewHold() bool {
	if slices.EqualFunc(r.parentHolds, r.commitHolds, sameHold) {
		return false
	}
	var writers []string
	for _, hold := range r.commitHolds {
		if !containsHold(r.parentHolds, hold) {
			writers = append(writers, hold.Machine)
		}
	}
	if len(writers) == 0 {
		for _, hold := range r.parentHolds {
			if !containsHold(r.commitHolds, hold) {
				writers = append(writers, hold.Machine)
			}
		}
	}
	for _, standing := range r.store.holds {
		if containsHold(r.parentHolds, standing) {
			continue
		}
		written := slices.ContainsFunc(writers, func(writer string) bool { return r.store.machines.sameMachine(standing.Machine, writer) })
		if written {
			continue
		}
		r.refuse("holds", "", fmt.Errorf("origin holds the %s hold of machine %q written at %s, which this commit's parent did not hold, so the commit's whole %s change is refused",
			standing.Kind, standing.Machine, standing.At.Format(time.RFC3339), boardFile))
		return true
	}
	return false
}

// changeHolds applies the commit's hold changes onto origin's holds.
// A parent hold the commit removed or replaced is matched in origin's list by equality:
// a removed one leaves the list, and a replaced one is replaced at the same position as in the commit.
// One origin no longer holds is reported lost with its change not applied.
// Each hold the commit added is appended.
func (r *replayRun) changeHolds() {
	if slices.EqualFunc(r.parentHolds, r.commitHolds, sameHold) {
		return
	}
	replacement := make([]bool, len(r.commitHolds))
	for i, before := range r.parentHolds {
		if containsHold(r.commitHolds, before) {
			continue
		}
		replaced := i < len(r.commitHolds) && !containsHold(r.parentHolds, r.commitHolds[i])
		if replaced {
			replacement[i] = true
		}
		index := slices.IndexFunc(r.store.holds, func(candidate Hold) bool { return sameHold(candidate, before) })
		if index < 0 {
			r.lost("holds", "hold", "origin no longer holds the hold this commit changes", "")
			continue
		}
		if replaced {
			r.store.holds[index] = r.commitHolds[i]
		} else {
			r.store.holds = slices.Delete(r.store.holds, index, index+1)
		}
		r.applied = true
	}
	for i, added := range r.commitHolds {
		if replacement[i] || containsHold(r.parentHolds, added) || containsHold(r.store.holds, added) {
			continue
		}
		r.store.holds = append(r.store.holds, added)
		r.applied = true
	}
}

// changeRegistry sets each machine entry the commit added or changed onto origin's registry.
// An entry origin changed since the merge base keeps origin's and is reported lost.
func (r *replayRun) changeRegistry() {
	for _, id := range slices.Sorted(maps.Keys(r.commitMachines)) {
		entry := r.commitMachines[id]
		if before, held := r.parentMachines[id]; held && reflect.DeepEqual(before, entry) {
			continue
		}
		current, inOrigin := r.store.machines[id]
		if inOrigin && reflect.DeepEqual(current, entry) {
			continue
		}
		base, inBase := r.baseMachines[id]
		if inOrigin != inBase || (inOrigin && !reflect.DeepEqual(current, base)) {
			r.lost("machines", id, "origin changed the machine's entry since the merge base", "")
			continue
		}
		if r.store.machines == nil {
			r.store.machines = Registry{}
		}
		r.store.machines[id] = entry
		r.applied = true
	}
}

// Apply re-applies the request's commit onto the board directory:
// its entries, design files, decision records, dossier reports and raddle store files.
// It reports what it kept and what it set aside.
// A decision record the commit writes for an entry origin does not hold is reported lost and not written;
// every other record file lands by the design-file rule.
// So does a dossier report, except that one an entry of origin names is never removed.
// A new link to a report boardDir then lacks is dropped from its entry and reported lost.
// A dossier the commit closes for work that did not land stays open.
// A raddle store file lands by the same rule;
// unless the commit's store.json for its directory records as filed an entry whose add was refused or lost.
// The directory's files are then all set aside and reported refused, naming the decision record.
// Its staged store and part records stay committed under `_lym/raddle/`;
// so origin never holds a done marker without the entries it marks.
// The request's directory holds origin's board.json and the board config.
// It applies each change against its parent on its own, on the board as earlier kept changes left it.
// A change to an entry that a check refuses is tried again after the commit's other adds and changes.
// One that needs another of them thereby still lands.
// Removals and the changes that take a project to another kind apply after the other entry changes.
// Their order in the commit decides nothing: one that another of them unblocks still lands.
// The hub's prime_owner record replays like an entry field, reported lost under the entry name prime.
// Where both sides changed the same field of an entry or the same design file since the merge base,
// or the change touches an entry origin removed, origin's side is kept for that change and it is reported lost.
// A change only one side made never conflicts.
// A removal that lands leaves no ahead_of or order naming the removed entry.
// A change the replay's checks refuse is reported refused.
// They are the kind, label and dependency checks and the run lock;
// an add also meets the slug rule, and a removal or a change of a project's kind the project rule.
// So is a later change that depends on an entry a refused change added.
// The rest of the commit still lands.
// An added entry takes a handle free on origin's board,
// and a changed entry keeps origin's handle unless its letter changed.
// The commit's holds and machine registry replay too.
// A commit whose holds differ from its parent's is refused whole when origin gained a hold of another machine.
// None of its board.json change is applied then.
// A commit that changes neither key is not refused, even when origin gained a hold.
// It releases each never-released, raddle-filed draft task whose park the replay leaves lifted,
// except a part held for a beam while its filing's project is no beam.
// Such a task stood under a park in origin's entries or in the commit's,
// so a filing and a park lift made on two machines meet here.
// A park the commit itself adds counts as a standing park only when it was held in the commit's parent.
// It stamps each release.
// Where the replayed changes are the first to meet every check of an approved goal, it starts that goal's polish round.
// A raddle store it cannot read releases nothing, and that failure is only logged as a warning.
// It saves board.json and re-renders the board's output files when anything was applied;
// and writes nothing otherwise.
// The caller must hold the board and push locks: Apply takes no lock and spawns no sync.
func (FabricReplay) Apply(req fabriclayout.ReplayRequest) (fabriclayout.ReplayResult, error) {
	cfg, err := LoadConfig(configengine.Dirs{Board: req.Dir}, "board")
	if err != nil {
		return fabriclayout.ReplayResult{}, err
	}
	vocabulary := cfg.Vocabulary()

	var baseJSON, parentJSON, commitJSON []byte
	var designFiles, recordFiles, dossierReports []fabriclayout.ReplayFile
	storeFiles := map[string][]fabriclayout.ReplayFile{}
	for _, file := range req.Files {
		if file.Path == boardFile {
			baseJSON, parentJSON, commitJSON = file.Base, file.Before, file.After
		} else if _, design := boardDesignSlug(file.Path); design {
			designFiles = append(designFiles, file)
		} else if _, record := boardRecordSlug(file.Path); record {
			recordFiles = append(recordFiles, file)
		} else if _, report := dossierReportSlug(file.Path); report {
			dossierReports = append(dossierReports, file)
		} else if sketch, store := raddleStorePath(file.Path); store {
			storeFiles[sketch] = append(storeFiles[sketch], file)
		}
	}

	base, _, err := parseReplayBoard(baseJSON, vocabulary)
	if err != nil {
		return fabriclayout.ReplayResult{}, fmt.Errorf("merge base %s: %w", boardFile, err)
	}
	parent, parentTasks, err := parseReplayBoard(parentJSON, vocabulary)
	if err != nil {
		return fabriclayout.ReplayResult{}, fmt.Errorf("parent %s: %w", boardFile, err)
	}
	_, commitTasks, err := parseReplayBoard(commitJSON, vocabulary)
	if err != nil {
		return fabriclayout.ReplayResult{}, fmt.Errorf("commit %s: %w", boardFile, err)
	}

	basePrime, err := parsePrimeOwner(baseJSON)
	if err != nil {
		return fabriclayout.ReplayResult{}, fmt.Errorf("merge base %s: %w", boardFile, err)
	}
	parentPrime, err := parsePrimeOwner(parentJSON)
	if err != nil {
		return fabriclayout.ReplayResult{}, fmt.Errorf("parent %s: %w", boardFile, err)
	}
	commitPrime, err := parsePrimeOwner(commitJSON)
	if err != nil {
		return fabriclayout.ReplayResult{}, fmt.Errorf("commit %s: %w", boardFile, err)
	}

	store := NewStore(req.Dir)
	store.vocab = &vocabulary
	if err := store.Load(); err != nil {
		return fabriclayout.ReplayResult{}, err
	}
	baseOwners, err := ParseOwners(baseJSON)
	if err != nil {
		return fabriclayout.ReplayResult{}, fmt.Errorf("merge base %s: %w", boardFile, err)
	}
	parentOwners, err := ParseOwners(parentJSON)
	if err != nil {
		return fabriclayout.ReplayResult{}, fmt.Errorf("parent %s: %w", boardFile, err)
	}
	commitOwners, err := ParseOwners(commitJSON)
	if err != nil {
		return fabriclayout.ReplayResult{}, fmt.Errorf("commit %s: %w", boardFile, err)
	}

	parentForeign, err := parseForeignWaits(parentJSON)
	if err != nil {
		return fabriclayout.ReplayResult{}, fmt.Errorf("parent %s: %w", boardFile, err)
	}
	commitForeign, err := parseForeignWaits(commitJSON)
	if err != nil {
		return fabriclayout.ReplayResult{}, fmt.Errorf("commit %s: %w", boardFile, err)
	}

	run := &replayRun{
		parentForeign: parentForeign, commitForeign: commitForeign,
		store: store, origin: cloneTasks(store.Tasks()), commit: commitTasks, base: base, refusedAdds: map[string]bool{}, lostAdds: map[string]bool{},
		baseHolds: baseOwners.Holds, parentHolds: parentOwners.Holds, commitHolds: commitOwners.Holds,
		baseMachines: baseOwners.Registry, parentMachines: parentOwners.Registry, commitMachines: commitOwners.Registry,
	}

	// The hold check runs before any board.json change, so an adopt commit lands all or nothing.
	if !run.refuseOverAnotherMachinesNewHold() {
		inCommit := tasksBySlug(commitTasks)
		var retries, departures []replayStep
		run.ownWait = replayedOwnWaits(parentTasks, commitTasks, run.origin)
		for _, commit := range commitTasks {
			before, existed := parent[commit.Slug]
			change := replayStep{commit.Slug, func() (string, error) { return run.changeEntry(before, commit) }}
			switch {
			case !existed:
				run.addEntry(commit)
			case before.Kind == KindProject && commit.Kind != KindProject:
				departures = append(departures, change)
			default:
				mark := len(run.result.Lost)
				if _, err := change.apply(); err != nil {
					// The retry records the change's losses again.
					run.result.Lost = run.result.Lost[:mark]
					retries = append(retries, change)
				}
			}
		}
		run.settle(retries)
		for _, before := range parentTasks {
			if _, kept := inCommit[before.Slug]; !kept {
				departures = append(departures, replayStep{before.Slug, func() (string, error) { return "", run.removeEntry(before) }})
			}
		}
		run.settle(departures)
		run.dropRemovedReferences()

		run.changePrimeOwner(basePrime, parentPrime, commitPrime)
		run.changeHolds()
		run.changeRegistry()
		run.changeForeignWaits()
	}

	designsApplied := false
	for _, file := range designFiles {
		applied, err := run.applyDesignFile(req.Dir, "design file", file)
		if err != nil {
			return fabriclayout.ReplayResult{}, err
		}
		designsApplied = designsApplied || applied
	}
	// Record files go after the entry changes, so origin's store already reflects them.
	for _, file := range recordFiles {
		slug, _ := boardRecordSlug(file.Path)
		if _, _, held := run.originEntry(slug); !held && file.After != nil {
			run.lost(file.Path, "decision record", "origin does not hold the entry", "")
			continue
		}
		applied, err := run.applyDesignFile(req.Dir, "decision record", file)
		if err != nil {
			return fabriclayout.ReplayResult{}, err
		}
		designsApplied = designsApplied || applied
	}
	reportsApplied, err := run.applyDossierReports(req.Dir, dossierReports)
	if err != nil {
		return fabriclayout.ReplayResult{}, err
	}
	designsApplied = designsApplied || reportsApplied
	// Store files go last, since whether a directory lands depends on how the adds of the entries it records went.
	for _, sketch := range slices.Sorted(maps.Keys(storeFiles)) {
		files := storeFiles[sketch]
		if reason, setAside := run.storeSetAsideReason(files); setAside {
			for _, file := range files {
				run.refuse(file.Path, "raddle store", fmt.Errorf("%s, so the raddle store of Sketch %q is set aside: its staged store and part records stay in the raddle run's own committed `_lym/raddle/` records, from which `lym board upsert` re-files the parts that did not land once the clash is settled", reason, sketch))
			}
			continue
		}
		for _, file := range files {
			applied, err := run.applyDesignFile(req.Dir, "raddle store file", file)
			if err != nil {
				return fabriclayout.ReplayResult{}, err
			}
			designsApplied = designsApplied || applied
		}
	}
	// The release goes after the store files, since the store as the commit leaves it decides which drafts are owed one.
	released, err := releaseReplayedRaddleParts(run.origin, parentTasks, commitTasks, store.tasks, req.Dir, time.Now())
	if err != nil {
		logger.Warn("boardengine: the replay lifted a park over a draft task and released none, since the raddle store cannot be read", "cause", err)
	}
	run.applied = run.applied || len(released) > 0

	run.result.Empty = !run.applied && !designsApplied
	if run.result.Empty {
		return run.result, nil
	}
	if run.applied {
		// The merge of two machines' changes can meet checks that neither side's write met.
		startPolishRounds(run.origin, store.tasks, time.Now())
		assignHandles(store.tasks, store.vocab)
		if err := store.Save(); err != nil {
			return fabriclayout.ReplayResult{}, fmt.Errorf("save store: %w", err)
		}
	}
	if err := RenderToDisk(req.Dir, store.Tasks(), store.primeOwner, store.holds, cfg.Outputs(), time.Now()); err != nil {
		return fabriclayout.ReplayResult{}, fmt.Errorf("render: %w", err)
	}
	return run.result, nil
}

// lost adds a lost finding for field of entry to the result, with reason.
// local is the commit's value that was set aside, or empty.
func (r *replayRun) lost(entry, field, reason, local string) {
	r.result.Lost = append(r.result.Lost, fabriclayout.ReplayFinding{Entry: entry, Field: field, Reason: reason, Local: local})
}

// refuse adds a refused finding for field of entry to the result, with err's text as the reason.
func (r *replayRun) refuse(entry, field string, err error) {
	r.result.Refused = append(r.result.Refused, fabriclayout.ReplayFinding{Entry: entry, Field: field, Reason: err.Error()})
}

// originEntry returns the store's current entry for slug and its index, or false when the store holds none.
func (r *replayRun) originEntry(slug string) (Task, int, bool) {
	for i, task := range r.store.tasks {
		if task.Slug == slug {
			return task, i, true
		}
	}
	return Task{}, -1, false
}

// refusedDependency returns the slug in entry's depends_on or holds that a refused change added, if there is one.
func (r *replayRun) refusedDependency(entry Task) (string, bool) {
	for _, dep := range slices.Concat(entry.DependsOn, entry.Holds) {
		if r.refusedAdds[dep] {
			return dep, true
		}
	}
	return "", false
}

// addEntry appends commit's entry with a fresh id and no handle when origin holds no entry of its slug.
// An entry whose slug breaks the rules for a stored slug is reported refused.
// Where origin holds one, each field commit's entry carries differently is reported lost.
// The outsider mark is no loss, since it is sticky and the commit's entry sets it on origin's.
func (r *replayRun) addEntry(commit Task) {
	if origin, index, held := r.originEntry(commit.Slug); held {
		for _, clash := range replayFields.AddClash(origin, commit) {
			if clash.Field == outsiderTextKey {
				continue
			}
			r.lostAdds[commit.Slug] = true
			r.lost(clash.Entry, clash.Field, clash.Reason, clash.Local)
		}
		if commit.OutsiderText && !origin.OutsiderText {
			r.store.tasks[index].OutsiderText = true
			r.applied = true
		}
		return
	}
	incoming := cloneTasks([]Task{commit})[0]
	incoming.ID = r.store.nextID()
	// The local handle may already be origin's for another entry, so origin's board assigns a free one.
	incoming.Handle = ""
	incoming.Labels, incoming.Issues, incoming.DependsOn = orEmpty(incoming.Labels), orEmpty(incoming.Issues), orEmpty(incoming.DependsOn)
	if dep, refused := r.refusedDependency(incoming); refused {
		r.refusedAdds[incoming.Slug] = true
		r.refuse(incoming.Slug, "", fmt.Errorf("names %q in depends_on or holds, whose own change was refused", dep))
		return
	}
	// The commit may come from a build that took slugs this one refuses, and a refusal here would drop its entry.
	if err := ValidateStoredSlug(incoming.Slug); err != nil {
		r.refusedAdds[incoming.Slug] = true
		r.refuse(incoming.Slug, "", err)
		return
	}
	if err := normalizeTask(&incoming); err != nil {
		r.refusedAdds[incoming.Slug] = true
		r.refuse(incoming.Slug, "", err)
		return
	}
	if err := r.store.validateWrite(r.store.tasks, incoming); err != nil {
		r.refusedAdds[incoming.Slug] = true
		r.refuse(incoming.Slug, "", err)
		return
	}
	r.store.tasks = append(r.store.tasks, incoming)
	r.applied = true
}

// changePrimeOwner applies the commit's prime_owner change, made against its parent, onto origin's record.
// It does nothing when the commit left the field unchanged or origin already holds the commit's value.
// When origin changed the field since the merge base to a third value, origin's value is kept,
// and the change is reported lost.
func (r *replayRun) changePrimeOwner(base, before, commit string) {
	if before == commit {
		return
	}
	current := r.store.primeOwner
	if current == commit {
		return
	}
	if current != base && current != before {
		r.lost("prime", "prime_owner", "origin changed the field too", entrymerge.Render(commit))
		return
	}
	r.store.primeOwner = commit
	r.applied = true
}

// replayStep is one change of a commit to an entry origin may hold: a change of its fields or its removal.
// apply makes the change, or returns the refused fields and the reason, having changed no entry.
type replayStep struct {
	slug  string
	apply func() (field string, err error)
}

// settle applies each step that passes its checks, including one that passes only after another step is applied.
// A project that leaves with its members is thereby judged by the board the commit leaves, whatever its entry order.
// A step that never passes is reported refused.
func (r *replayRun) settle(steps []replayStep) {
	for len(steps) > 0 {
		var waiting []replayStep
		var refused, lost []fabriclayout.ReplayFinding
		for _, step := range steps {
			mark := len(r.result.Lost)
			field, err := step.apply()
			if err == nil {
				continue
			}
			waiting = append(waiting, step)
			refused = append(refused, fabriclayout.ReplayFinding{Entry: step.slug, Field: field, Reason: err.Error()})
			// A refused step may run again, so its losses are held back until its last run.
			lost = append(lost, r.result.Lost[mark:]...)
			r.result.Lost = r.result.Lost[:mark]
		}
		if len(waiting) == len(steps) {
			r.result.Refused = append(r.result.Refused, refused...)
			r.result.Lost = append(r.result.Lost, lost...)
			return
		}
		steps = waiting
	}
}

// replayCorrectsBody skips the run lock's body refusal during a replay.
// The lock judges every entry against origin, so it would otherwise refuse each change after an applied body correction.
// The replay judges an entry's own body change where it applies that change.
const replayCorrectsBody = true

// changeEntry applies the fields commit changed against before onto origin's entry as one change.
// A field origin already holds is skipped.
// A field origin changed since the merge base to a third value keeps origin's value and is reported lost.
// When origin no longer holds the entry, the change is reported lost.
// A change a check refuses changes nothing and returns the changed fields with the reason.
func (r *replayRun) changeEntry(before, commit Task) (string, error) {
	if len(replayFields.Changed(before, commit)) == 0 {
		return "", nil
	}

	origin, index, held := r.originEntry(commit.Slug)
	if !held {
		reason := "origin does not hold the entry"
		if _, inBase := r.base[commit.Slug]; inBase {
			reason = "origin removed the entry"
		}
		r.lost(commit.Slug, "", reason, "")
		return "", nil
	}

	incoming, applied, losses := replayFields.Change(r.base[commit.Slug], before, cloneTasks([]Task{origin})[0], commit)
	for _, loss := range losses {
		r.lost(loss.Entry, loss.Field, loss.Reason, loss.Local)
	}
	if len(applied) == 0 {
		return "", nil
	}
	restoreMergedGoalEnd(&incoming, origin, commit)
	if commit.Revised.After(incoming.Revised) {
		incoming.Revised = commit.Revised
	}
	label := strings.Join(applied, ", ")
	if dep, refused := r.refusedDependency(incoming); refused {
		return label, fmt.Errorf("names %q in depends_on or holds, whose own change was refused", dep)
	}
	incoming.GoalAccepted = dropStaleAcceptances(incoming.GoalAccepted, incoming.Body, func(accepted AcceptedCheck) string {
		if slices.Contains(origin.GoalAccepted, accepted) {
			return origin.Body
		}
		return commit.Body
	})
	// The labels and the recur may come from two sides, so the merged entry is settled again.
	// A commit that clears recur empties recur_type too, and the merge can still keep origin's chore label or recur.
	// Such a chore takes origin's former type back.
	if incoming.RecurType == "" && IsChore(incoming.Kind, incoming.Labels) {
		incoming.RecurType = origin.RecurType
	}
	r.store.settleChore(&incoming)
	if err := normalizeTask(&incoming); err != nil {
		return label, err
	}
	if err := checkReplayedApproval(before, origin, commit, incoming); err != nil {
		return label, err
	}
	if err := r.checkDossierClosed(origin, incoming); err != nil {
		return label, err
	}
	if err := r.store.validateWrite(r.store.tasks, incoming); err != nil {
		return label, err
	}
	after := cloneTasks(r.store.tasks)
	after[index] = incoming
	if origin.Kind == KindProject && incoming.Kind != KindProject {
		if err := checkRemovedProject(commit.Slug, after); err != nil {
			return label, err
		}
	}
	if err := checkRunLocks(r.origin, after, *r.store.vocab, replayCorrectsBody, r.ownWait); err != nil {
		return label, err
	}
	// A commit names no writer.
	// Its parent stands for the state the local write was judged against.
	// That write checked its writer only if the parent held the record.
	if !ProjectRecordHeld(before) && ProjectRecordHeld(origin) && origin.Body != incoming.Body {
		return label, &ProjectRecordLockedError{Slug: origin.Slug, Status: *origin.Status}
	}
	r.store.tasks[index] = incoming
	r.applied = true
	return "", nil
}

// removeEntry removes before's entry from origin's board when origin still holds it unchanged.
// An entry origin changed is kept and reported lost.
// A removal that a dependent entry, an open member of the removed project or the run lock refuses returns the reason.
// So does the removal of a task whose landing an action holds.
// A project removed before it landed leaves its dependents waiting on it.
func (r *replayRun) removeEntry(before Task) error {
	origin, index, held := r.originEntry(before.Slug)
	if !held {
		return nil
	}
	if !replayFields.Same(origin, before) {
		r.lost(before.Slug, "", "origin changed the entry this commit removes", "")
		return nil
	}
	unlanded := endsUnlanded(r.store.tasks, origin)
	for _, task := range r.store.tasks {
		if !unlanded && slices.Contains(task.DependsOn, before.Slug) {
			return fmt.Errorf("dangling dependency: %q depends on the entry", task.Slug)
		}
		if slices.Contains(task.Holds, before.Slug) {
			return fmt.Errorf("dangling hold: %q holds the entry's landing", task.Slug)
		}
	}
	after := slices.Delete(cloneTasks(r.store.tasks), index, index+1)
	if err := checkRemovedProject(before.Slug, after); err != nil {
		return err
	}
	// The run lock judges the board without the references the removal drops.
	dropReferences(after, []string{before.Slug})
	if err := checkRunLocks(r.origin, after, *r.store.vocab, replayCorrectsBody, r.ownWait); err != nil {
		return err
	}
	r.store.tasks = slices.Delete(r.store.tasks, index, index+1)
	r.removed = append(r.removed, before.Slug)
	r.applied = true
	return nil
}

// dropRemovedReferences drops each removed slug from every remaining entry's ahead_of and order.
// Call it only once every removal is settled,
// so that an entry the commit also removes or changes still compares equal to the one the commit was made against.
func (r *replayRun) dropRemovedReferences() {
	dropReferences(r.store.tasks, r.removed)
}

// dropReferences drops each of slugs from the ahead_of and order of every entry in tasks.
func dropReferences(tasks []Task, slugs []string) {
	removed := func(slug string) bool { return slices.Contains(slugs, slug) }
	for i := range tasks {
		tasks[i].AheadOf = slices.DeleteFunc(tasks[i].AheadOf, removed)
		tasks[i].Order = slices.DeleteFunc(tasks[i].Order, removed)
	}
}

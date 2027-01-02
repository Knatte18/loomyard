// replay_test.go — FabricReplay, the by-entry merge of a local board commit onto origin's board.

package boardengine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// replayEntry builds a task entry with the type label bug, the options applied after the defaults.
func replayEntry(slug string, options ...func(*Task)) Task {
	task := Task{
		Slug:      slug,
		Title:     slug,
		Kind:      KindTask,
		Labels:    []string{"bug"},
		Issues:    []int{},
		DependsOn: []string{},
	}
	for _, option := range options {
		option(&task)
	}
	return task
}

// withTitle gives the entry title as its title.
func withTitle(title string) func(*Task) {
	return func(task *Task) { task.Title = title }
}

// withHandle gives the entry handle as its handle.
func withHandle(handle string) func(*Task) {
	return func(task *Task) { task.Handle = handle }
}

// withBody gives the entry body as its body.
func withBody(body string) func(*Task) {
	return func(task *Task) { task.Body = body }
}

// withStatus gives the entry status as its status.
func withStatus(status string) func(*Task) {
	return func(task *Task) { task.Status = &status }
}

// withLabels gives the entry labels in place of the ones it has.
func withLabels(labels ...string) func(*Task) {
	return func(task *Task) { task.Labels = labels }
}

// withDependsOn gives the entry slugs as the entries it depends on.
func withDependsOn(slugs ...string) func(*Task) {
	return func(task *Task) { task.DependsOn = slugs }
}

// withHolds gives the entry slugs as the entries it holds.
func withHolds(slugs ...string) func(*Task) {
	return func(task *Task) { task.Holds = slugs }
}

// withIssues gives the entry numbers as its issue numbers.
func withIssues(numbers ...int) func(*Task) {
	return func(task *Task) { task.Issues = numbers }
}

// asIsolated marks the entry isolated.
func asIsolated(task *Task) { task.Isolated = true }

// asNote turns the entry into a note.
func asNote(task *Task) { task.Kind = KindNote }

// asDossier turns the entry into a dossier.
func asDossier(task *Task) { task.Kind, task.Labels = KindNote, []string{DossierType} }

// withDossiers gives the entry slugs as the dossiers it came from.
func withDossiers(slugs ...string) func(*Task) {
	return func(task *Task) { task.Dossiers = slugs }
}

// withOwner gives the entry owner as its owner machine.
func withOwner(owner string) func(*Task) {
	return func(task *Task) { task.OwnerMachine = owner }
}

// asProject turns the entry into a project.
func asProject(task *Task) { task.Kind = KindProject }

// withProject gives the entry project as its project.
func withProject(project string) func(*Task) {
	return func(task *Task) { task.Project = project }
}

// withOrder gives the entry slugs as its order.
func withOrder(slugs ...string) func(*Task) {
	return func(task *Task) { task.Order = slugs }
}

// asBeam marks the entry as a beam.
func asBeam(task *Task) { task.Beam = true }

// asDiscussed marks the entry discussed.
func asDiscussed(task *Task) { task.Discussed = true }

// asOutsider marks the entry as holding outsider text.
func asOutsider(task *Task) { task.OutsiderText = true }

// asAction turns the entry into an action at status.
func asAction(status string) func(*Task) {
	return func(task *Task) {
		task.Kind, task.Labels, task.Script, task.Status = KindAction, []string{}, "deploy", &status
	}
}

// withRecordStamp gives the entry stamp as its record body SHA-256.
func withRecordStamp(stamp string) func(*Task) {
	return func(task *Task) { task.RecordBodySHA256 = stamp }
}

// wantOriginFile returns a row check asserting that origin's board directory holds want under name.
// An empty want asserts that the file is absent.
func wantOriginFile(name, want string) func(t *testing.T, dir string, got map[string]Task) {
	return func(t *testing.T, dir string, _ map[string]Task) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(dir, name))
		switch {
		case want == "" && !os.IsNotExist(err):
			t.Errorf("%s = %q, %v; want it absent", name, got, err)
		case want != "" && (err != nil || string(got) != want):
			t.Errorf("%s = %q, %v; want %q", name, got, err, want)
		}
	}
}

// withBeamColor gives the entry color as its beam colour.
func withBeamColor(color string) func(*Task) {
	return func(task *Task) { task.BeamColor = color }
}

// withGoalRuns gives the entry one counted start of each slug, all at one time.
func withGoalRuns(slugs ...string) func(*Task) {
	return func(task *Task) {
		for _, slug := range slugs {
			task.GoalRuns = append(task.GoalRuns, GoalRun{Slug: slug, At: time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)})
		}
	}
}

// withGoalIdle gives the entry an approved goal with one idle stretch ending at to, open when to is zero.
func withGoalIdle(to time.Time) func(*Task) {
	return func(task *Task) {
		task.GoalApproved = time.Date(2026, 10, 1, 6, 0, 0, 0, time.UTC)
		task.GoalIdle = []GoalIdle{{From: time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC), To: to}}
	}
}

// withEvaluation gives the entry one evaluation of its goal by the task slug, with no answers.
func withEvaluation(slug string) func(*Task) {
	return func(task *Task) {
		task.GoalEvaluations = append(task.GoalEvaluations, GoalEvaluation{Slug: slug, At: time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)})
	}
}

// withParked gives the entry reason as the reason it is parked.
func withParked(reason string) func(*Task) {
	return func(task *Task) { task.Parked = reason }
}

// withTriageSkip gives the entry reason as the reason triage skips it.
func withTriageSkip(reason string) func(*Task) {
	return func(task *Task) { task.TriageSkip = reason }
}

// withAheadOf gives the entry slugs as the entries it is ahead of.
func withAheadOf(slugs ...string) func(*Task) {
	return func(task *Task) { task.AheadOf = slugs }
}

// withReleased gives the entry released as its release stamp.
func withReleased(released time.Time) func(*Task) {
	return func(task *Task) { task.Released = released }
}

// replayGoal is a project body that states a goal with a must and a should.
const replayGoal = "## Goal\n\nWin.\n\n## Checks\n\n" +
	"- M1 must\n  - run: make check\n  - expect: exit code 0\n" +
	"- S1 should\n  - run: make bench\n  - expect: 60 frames\n"

// withGoal gives the entry body as its body and a budget for its goal.
func withGoal(body string) func(*Task) {
	return func(task *Task) { task.Body, task.Budget = body, &GoalBudget{Hours: 10, Runs: 2, Evaluations: 1} }
}

// asApproved marks the goal of the entry approved.
func asApproved(task *Task) { task.GoalApproved = time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC) }

// withAcceptedShould gives the entry an accepted S1.
func withAcceptedShould(task *Task) {
	task.GoalAccepted = []AcceptedCheck{{Check: "S1", Reason: "close", AgreedBy: "judge", At: time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)}}
}

// boardJSON encodes tasks as a board.json, numbering the entries by position.
func boardJSON(t *testing.T, tasks []Task) []byte {
	t.Helper()
	return boardJSONWithPrime(t, tasks, "")
}

// boardJSONWithPrime encodes tasks as a board.json that records prime as the hub's prime owner, none when empty.
func boardJSONWithPrime(t *testing.T, tasks []Task, prime string) []byte {
	t.Helper()
	return boardJSONWithHolds(t, tasks, prime, nil, nil)
}

// boardJSONWithHolds encodes tasks as a board.json that records prime as the hub's prime owner.
// It adds the top-level holds and machines keys.
// Each key is absent when empty.
func boardJSONWithHolds(t *testing.T, tasks []Task, prime string, holds []Hold, machines Registry) []byte {
	t.Helper()
	numbered := make([]Task, len(tasks))
	for i, task := range tasks {
		task.ID = i
		numbered[i] = task
	}
	data, err := json.Marshal(struct {
		Version    int      `json:"version"`
		Entries    []Task   `json:"entries"`
		PrimeOwner string   `json:"prime_owner,omitempty"`
		Machines   Registry `json:"machines,omitempty"`
		Holds      []Hold   `json:"holds,omitempty"`
	}{1, numbered, prime, machines, holds})
	if err != nil {
		t.Fatalf("marshal board.json: %v", err)
	}
	return data
}

// withBoardMap returns the board.json data with values under the top-level key, and data itself when values is empty.
func withBoardMap[V any](t *testing.T, data []byte, key string, values map[string]V) []byte {
	t.Helper()
	if len(values) == 0 {
		return data
	}
	var file map[string]any
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("unmarshal board.json: %v", err)
	}
	file[key] = values
	data, err := json.Marshal(file)
	if err != nil {
		t.Fatalf("marshal board.json: %v", err)
	}
	return data
}

// recordJSON encodes a holds list, a registry or a record of other hubs' entries for comparison.
// It returns an empty string when empty is true, which the caller sets for a record that holds none.
func recordJSON(t *testing.T, record any, empty bool) string {
	t.Helper()
	if empty {
		return ""
	}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatalf("marshal record: %v", err)
	}
	return string(data)
}

// hubWithBoardConfig returns a temp hub whose board directory holds the board config template.
func hubWithBoardConfig(t *testing.T) string {
	t.Helper()
	hub := t.TempDir()
	configFile := configengine.ConfigFile(fabriclayout.BoardDir(hub), "board")
	if err := os.MkdirAll(filepath.Dir(configFile), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(configFile), err)
	}
	if err := os.WriteFile(configFile, []byte(ConfigTemplate()), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", configFile, err)
	}
	return hub
}

// replayRow is one scenario.
// It holds origin's board and files, the three sides of the local commit, and the checks after the replay.
type replayRow struct {
	name string
	// extraLabel adds the label area to the board config.
	extraLabel  bool
	origin      []Task
	base        []Task
	parent      []Task
	commit      []Task
	originFiles map[string]string
	// designs are the files the commit changes beside board.json.
	designs []fabriclayout.ReplayFile
	// originPrime, basePrime, parentPrime and commitPrime are each side's prime_owner;
	// wantPrime is held afterwards.
	originPrime, basePrime, parentPrime, commitPrime, wantPrime string
	wantEmpty                                                   bool
	// originHolds, baseHolds, parentHolds and commitHolds are each side's holds, nil leaving the key absent.
	// wantHolds is held afterwards.
	originHolds, baseHolds, parentHolds, commitHolds, wantHolds []Hold
	// originMachines, baseMachines, parentMachines and commitMachines are each side's registry, nil leaving the key absent.
	originMachines, baseMachines, parentMachines, commitMachines, wantMachines Registry
	// originForeign, parentForeign and commitForeign are each side's record of other hubs' entries.
	// wantForeign is held afterwards.
	originForeign, parentForeign, commitForeign, wantForeign map[string]ForeignEntry
	// originFreed, parentFreed and commitFreed are each side's handle_freed.
	originFreed, parentFreed, commitFreed map[string]time.Time
	wantLost                              []fabriclayout.ReplayFinding
	// wantRefused maps an entry to a substring of its refusal reason.
	wantRefused map[string]string
	// wantEntries maps a slug to the title the board holds afterwards, "" meaning the entry is absent.
	wantEntries map[string]string
	check       func(t *testing.T, dir string, got map[string]Task)
}

func TestFabricReplay(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	runLocked := RunStatus("running", "Implementer")
	ghostDependency := replayEntry("x", withDependsOn("ghost"))
	// A commit adds the raddle store directory.
	// store.json records the filed slugs p1 and p2, and proposal.yaml is a plain staged file.
	const (
		storeJSON         = `{"created":"2026-10-01T08:00:00Z","hash":"h","filed":["p1","p2"]}`
		storeJSONPath     = "raddle/plan/store.json"
		storeProposalPath = "raddle/plan/proposal.yaml"
	)
	storeFiles := []fabriclayout.ReplayFile{
		{Path: storeJSONPath, After: []byte(storeJSON)},
		{Path: storeProposalPath, After: []byte("proposal")},
	}
	holdAt := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	adoptHold := func(machine string, subjects ...string) Hold {
		hold := Hold{Kind: HoldKindAdopt, Machine: machine, At: holdAt}
		for _, subject := range subjects {
			hold.Subjects = append(hold.Subjects, HoldSubject{Subject: subject})
		}
		return hold
	}
	oneEntry := []Task{replayEntry("a")}
	beamEntry := []Task{replayEntry("a", asProject, asBeam)}
	looserGoal := strings.Replace(replayGoal, "60 frames", "30 frames", 1)
	unapproved := []Task{replayEntry("a", asProject, withGoal(replayGoal))}
	approved := []Task{replayEntry("a", asProject, withGoal(replayGoal), asApproved)}
	weekly := func(task *Task) { task.Recur = RecurWeekly }
	monthly := func(task *Task) { task.Recur = RecurMonthly }
	filesBugs := func(task *Task) { task.RecurType = "bug" }
	bugChore := []Task{replayEntry("a", asNote, weekly, withLabels(ChoreType), filesBugs)}
	longFree := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	justFreed := entryTime(time.Now().Add(-time.Hour))
	// storedFreed returns the free times the board file in dir holds.
	storedFreed := func(t *testing.T, dir string) map[string]time.Time {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, boardFile))
		if err != nil {
			t.Fatalf("ReadFile(%s) = %v; want nil", boardFile, err)
		}
		var file storeFile
		if err := json.Unmarshal(data, &file); err != nil {
			t.Fatalf("unmarshal %s: %v", boardFile, err)
		}
		return file.HandleFreed
	}
	rows := []replayRow{
		{
			name:        "AClearedRecurReplayedOntoNewLabelsLeavesTheNoteItsFormerType",
			extraLabel:  true,
			base:        bugChore,
			origin:      []Task{replayEntry("a", asNote, weekly, withLabels(ChoreType, "area"), filesBugs)},
			parent:      bugChore,
			commit:      []Task{replayEntry("a", asNote)},
			wantLost:    []fabriclayout.ReplayFinding{{Entry: "a", Field: "labels", Reason: "origin changed the field too", Local: `["bug"]`}},
			wantEntries: map[string]string{"a": "a"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if a := got["a"]; a.Recur != "" || !slices.Equal(a.Labels, []string{"bug", "area"}) || a.RecurType != "" {
					t.Errorf("entry a = %+v; want a bug note under origin's area with no recur", a)
				}
			},
		},
		{
			name:       "AClearedRecurReplayedOntoANewPeriodKeepsTheChoresFormerType",
			extraLabel: true,
			base:       bugChore,
			origin:     []Task{replayEntry("a", asNote, monthly, withLabels(ChoreType, "area"), filesBugs)},
			parent:     bugChore,
			commit:     []Task{replayEntry("a", asNote)},
			wantLost: []fabriclayout.ReplayFinding{
				{Entry: "a", Field: "labels", Reason: "origin changed the field too", Local: `["bug"]`},
				{Entry: "a", Field: "recur", Reason: "origin changed the field too", Local: `""`},
			},
			wantEntries: map[string]string{"a": "a"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if a := got["a"]; a.Recur != RecurMonthly || !slices.Equal(a.Labels, []string{ChoreType, "area"}) || a.RecurType != "bug" {
					t.Errorf("entry a = %+v; want origin's monthly chore, still filing bug tasks", a)
				}
			},
		},
		{
			name:   "AChoreReplayedOntoARecurringNoteStoredUnderItsOldTypeMerges",
			base:   []Task{replayEntry("a", asNote, weekly)},
			origin: []Task{replayEntry("a", asNote, weekly, withBody("origin"))},
			parent: []Task{replayEntry("a", asNote, weekly)},
			commit: []Task{replayEntry("a", asNote, weekly, withTitle("A2"), withLabels(ChoreType),
				func(task *Task) { task.RecurType = "bug" })},
			wantEntries: map[string]string{"a": "A2"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if a := got["a"]; a.Body != "origin" || !slices.Equal(a.Labels, []string{ChoreType}) || a.RecurType != "bug" {
					t.Errorf("entry a = %+v; want origin's body on a chore that files bug tasks", a)
				}
			},
		},
		{
			name:        "AnApprovalReplayedOntoAChangedCheckIsRefused",
			base:        unapproved,
			origin:      []Task{replayEntry("a", asProject, withGoal(looserGoal))},
			parent:      unapproved,
			commit:      approved,
			wantEmpty:   true,
			wantRefused: map[string]string{"a": "its approval was given over"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if !got["a"].GoalApproved.IsZero() {
					t.Errorf("goal_approved = %v; want none", got["a"].GoalApproved)
				}
			},
		},
		{
			name:        "ABodyChangeReplayedOntoAnApprovalItsParentDidNotHoldIsRefused",
			base:        unapproved,
			origin:      approved,
			parent:      unapproved,
			commit:      []Task{replayEntry("a", asProject, withGoal(looserGoal))},
			wantEmpty:   true,
			wantRefused: map[string]string{"a": "its approval was given over"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if got["a"].Body != replayGoal {
					t.Errorf("body = %q; want origin's approved one", got["a"].Body)
				}
			},
		},
		{
			name:   "AnAcceptanceReplayedOntoAChangedCheckIsDropped",
			base:   approved,
			origin: []Task{replayEntry("a", asProject, withGoal(looserGoal), asApproved)},
			parent: approved,
			commit: []Task{replayEntry("a", asProject, withGoal(replayGoal), asApproved, withAcceptedShould)},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if len(got["a"].GoalAccepted) != 0 {
					t.Errorf("goal_accepted = %+v; want none", got["a"].GoalAccepted)
				}
			},
		},
		{
			name:   "AnAcceptanceOriginMadeStaysUnderAnUnrelatedChange",
			base:   approved,
			origin: []Task{replayEntry("a", asProject, withGoal(looserGoal), asApproved, withAcceptedShould)},
			parent: approved,
			commit: []Task{replayEntry("a", asProject, withGoal(replayGoal), asApproved, withTitle("A2"))},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if len(got["a"].GoalAccepted) != 1 || got["a"].Title != "A2" {
					t.Errorf("goal_accepted, title = %+v, %q; want S1 kept beside A2", got["a"].GoalAccepted, got["a"].Title)
				}
			},
		},
		{
			name:        "ACommitThatSetsOnlyAnAccountLandsOnAMovedOrigin",
			base:        []Task{replayEntry("a", withTitle("A"))},
			origin:      []Task{replayEntry("a", withTitle("origin"))},
			parent:      []Task{replayEntry("a", withTitle("A"))},
			commit:      []Task{replayEntry("a", withTitle("A"), func(task *Task) { task.Account = "2" })},
			wantEntries: map[string]string{"a": "origin"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				t.Helper()
				if got["a"].Account != "2" {
					t.Errorf("entry a account = %q; want 2 kept beside origin's title", got["a"].Account)
				}
			},
		},
		{
			name:        "ACommitThatSetsTheOutsiderMarkKeepsItOnAMovedOrigin",
			base:        []Task{replayEntry("a", withTitle("A"))},
			origin:      []Task{replayEntry("a", withTitle("origin"))},
			parent:      []Task{replayEntry("a", withTitle("A"))},
			commit:      []Task{replayEntry("a", withTitle("A"), withBody("from an outsider"), asOutsider)},
			wantEntries: map[string]string{"a": "origin"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				t.Helper()
				if !got["a"].OutsiderText || got["a"].Body != "from an outsider" {
					t.Errorf("entry a = %+v; want the commit's body kept with the outsider mark", got["a"])
				}
			},
		},
		{
			name:        "ACommitThatAddsAnEntryOriginAddedTooCarriesTheOutsiderMark",
			origin:      []Task{replayEntry("a", withTitle("A"))},
			commit:      []Task{replayEntry("a", withTitle("A"), asOutsider)},
			wantEntries: map[string]string{"a": "A"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				t.Helper()
				if !got["a"].OutsiderText {
					t.Errorf("entry a = %+v; want the outsider mark carried onto origin's entry", got["a"])
				}
			},
		},
		{
			name:        "ACommitThatSetsOnlyAheadOfLandsOnAMovedOrigin",
			base:        []Task{replayEntry("a", withTitle("A"), withStatus(runLocked))},
			origin:      []Task{replayEntry("a", withTitle("origin"), withStatus(runLocked))},
			parent:      []Task{replayEntry("a", withTitle("A"), withStatus(runLocked))},
			commit:      []Task{replayEntry("a", withTitle("A"), withStatus(runLocked), withAheadOf("b"))},
			wantEntries: map[string]string{"a": "origin"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				t.Helper()
				if want := []string{"b"}; !reflect.DeepEqual(got["a"].AheadOf, want) {
					t.Errorf("entry a ahead_of = %v; want %v", got["a"].AheadOf, want)
				}
			},
		},
		{
			name:   "ACommitsFactsOnOtherHubsEntriesLandWithoutReopeningALandedWait",
			base:   oneEntry,
			origin: oneEntry,
			parent: oneEntry,
			commit: oneEntry,
			originForeign: map[string]ForeignEntry{
				"ten:landed": {Handle: "T1", State: ForeignDone}, "ten:open": {Handle: "T2", State: ForeignOpen},
				"ten:unwaited": {Handle: "T3", State: ForeignOpen}, "ten:reopened": {Handle: "P4", State: ForeignDone},
			},
			parentForeign: map[string]ForeignEntry{
				"ten:landed": {Handle: "T1", State: ForeignOpen}, "ten:open": {Handle: "T2", State: ForeignOpen},
				"ten:unwaited": {Handle: "T3", State: ForeignOpen}, "ten:reopened": {Handle: "P4", State: ForeignDone},
			},
			commitForeign: map[string]ForeignEntry{
				"ten:landed": {Handle: "T1", State: ForeignGone}, "ten:open": {Handle: "T2", State: ForeignDone},
				"ten:reopened": {Handle: "P4", State: ForeignOpen},
			},
			wantForeign: map[string]ForeignEntry{
				"ten:landed": {Handle: "T1", State: ForeignDone}, "ten:open": {Handle: "T2", State: ForeignDone},
				"ten:reopened": {Handle: "P4", State: ForeignOpen},
			},
			wantEntries: map[string]string{"a": "a"},
		},
		{
			name:        "AHoldTheCommitAddedLandsOnOrigin",
			base:        oneEntry,
			origin:      oneEntry,
			parent:      oneEntry,
			commit:      oneEntry,
			commitHolds: []Hold{adoptHold("neve", "beam")},
			wantHolds:   []Hold{adoptHold("neve", "beam")},
			wantEntries: map[string]string{"a": "a"},
		},
		{
			name:        "AHoldRemovedByTheCommitLeavesOrigin",
			base:        oneEntry,
			origin:      oneEntry,
			parent:      oneEntry,
			commit:      oneEntry,
			baseHolds:   []Hold{adoptHold("neve", "beam")},
			parentHolds: []Hold{adoptHold("neve", "beam")},
			originHolds: []Hold{adoptHold("neve", "beam")},
			wantEntries: map[string]string{"a": "a"},
		},
		{
			name:        "AHoldTheCommitRewroteToThisMachineReplacesOriginsCopy",
			base:        oneEntry,
			origin:      oneEntry,
			parent:      oneEntry,
			commit:      oneEntry,
			baseHolds:   []Hold{adoptHold("box", "beam")},
			parentHolds: []Hold{adoptHold("box", "beam")},
			originHolds: []Hold{adoptHold("box", "beam")},
			commitHolds: []Hold{adoptHold("neve", "beam")},
			wantHolds:   []Hold{adoptHold("neve", "beam")},
			wantEntries: map[string]string{"a": "a"},
		},
		{
			name:        "AParentHoldOriginNoLongerHoldsIsLost",
			base:        oneEntry,
			origin:      oneEntry,
			parent:      oneEntry,
			commit:      oneEntry,
			baseHolds:   []Hold{adoptHold("neve", "beam")},
			parentHolds: []Hold{adoptHold("neve", "beam")},
			wantEmpty:   true,
			wantLost:    []fabriclayout.ReplayFinding{{Entry: "holds", Field: "hold", Reason: "origin no longer holds the hold this commit changes"}},
			wantEntries: map[string]string{"a": "a"},
		},
		{
			name:           "AnAdoptCommitMeetingAnotherMachinesNewHoldIsRefusedWhole",
			base:           beamEntry,
			origin:         beamEntry,
			parent:         beamEntry,
			commit:         []Task{replayEntry("a", asProject, asBeam, withOwner("neve"))},
			basePrime:      "base",
			originPrime:    "base",
			parentPrime:    "base",
			commitPrime:    "neve",
			wantPrime:      "base",
			originHolds:    []Hold{adoptHold("box", "beam")},
			commitHolds:    []Hold{adoptHold("neve", "beam")},
			originMachines: Registry{"id-box": {Name: "box"}},
			commitMachines: Registry{"id-neve": {Name: "neve"}},
			wantHolds:      []Hold{adoptHold("box", "beam")},
			wantMachines:   Registry{"id-box": {Name: "box"}},
			wantEmpty:      true,
			wantRefused:    map[string]string{"holds": `machine "box" written at 2026-11-16T10:00:00Z`},
			wantEntries:    map[string]string{"a": "a"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if got["a"].OwnerMachine != "" {
					t.Errorf("owner_machine = %q; want it unchanged, since the commit is refused whole", got["a"].OwnerMachine)
				}
			},
		},
		{
			name:        "ACommitTouchingNoHoldReplaysOverAHoldOriginGained",
			base:        []Task{replayEntry("a", withTitle("A"))},
			origin:      []Task{replayEntry("a", withTitle("A"))},
			parent:      []Task{replayEntry("a", withTitle("A"))},
			commit:      []Task{replayEntry("a", withTitle("A2"))},
			originHolds: []Hold{adoptHold("box", "beam")},
			wantHolds:   []Hold{adoptHold("box", "beam")},
			wantEntries: map[string]string{"a": "A2"},
		},
		{
			name:           "AHoldOfTheSameMachineUnderAFormerNameIsNotAnotherMachines",
			base:           oneEntry,
			origin:         oneEntry,
			parent:         oneEntry,
			commit:         oneEntry,
			originMachines: Registry{"m1": {Name: "neve", Former: []string{"neve-old"}}},
			originHolds:    []Hold{adoptHold("neve-old", "beam")},
			commitHolds:    []Hold{adoptHold("neve", "root")},
			wantMachines:   Registry{"m1": {Name: "neve", Former: []string{"neve-old"}}},
			wantHolds:      []Hold{adoptHold("neve-old", "beam"), adoptHold("neve", "root")},
			wantEntries:    map[string]string{"a": "a"},
		},
		{
			name:           "ARegistryEntryTheCommitAddedLands",
			base:           oneEntry,
			origin:         oneEntry,
			parent:         oneEntry,
			commit:         oneEntry,
			commitMachines: Registry{"m1": {Name: "neve"}},
			wantMachines:   Registry{"m1": {Name: "neve"}},
			wantEntries:    map[string]string{"a": "a"},
		},
		{
			name:           "ARegistryEntryOriginChangedSinceTheBaseIsLost",
			base:           oneEntry,
			origin:         oneEntry,
			parent:         oneEntry,
			commit:         oneEntry,
			baseMachines:   Registry{"m1": {Name: "neve"}},
			parentMachines: Registry{"m1": {Name: "neve"}},
			originMachines: Registry{"m1": {Name: "neve", Former: []string{"x"}}},
			commitMachines: Registry{"m1": {Name: "neve", Former: []string{"y"}}},
			wantMachines:   Registry{"m1": {Name: "neve", Former: []string{"x"}}},
			wantEmpty:      true,
			wantLost:       []fabriclayout.ReplayFinding{{Entry: "machines", Field: "m1", Reason: "origin changed the machine's entry since the merge base"}},
			wantEntries:    map[string]string{"a": "a"},
		},
		{
			name:        "DifferentEntriesChangedOnTheTwoSidesBothLand",
			base:        []Task{replayEntry("a", withTitle("A")), replayEntry("b", withTitle("B"))},
			origin:      []Task{replayEntry("a", withTitle("A2")), replayEntry("b", withTitle("B"))},
			parent:      []Task{replayEntry("a", withTitle("A")), replayEntry("b", withTitle("B"))},
			commit:      []Task{replayEntry("a", withTitle("A")), replayEntry("b", withTitle("B2"))},
			wantEntries: map[string]string{"a": "A2", "b": "B2"},
			check: func(t *testing.T, dir string, _ map[string]Task) {
				readme, err := os.ReadFile(filepath.Join(dir, "README.md"))
				if err != nil {
					t.Fatalf("ReadFile(README.md) = %v; want nil", err)
				}
				if !strings.Contains(string(readme), "B2") {
					t.Errorf("README.md = %q; want it re-rendered with the title B2", readme)
				}
			},
		},
		{
			name:        "SameFieldChangedOnBothSidesKeepsOriginsValue",
			base:        []Task{replayEntry("a", withTitle("A"))},
			origin:      []Task{replayEntry("a", withTitle("origin"))},
			parent:      []Task{replayEntry("a", withTitle("A"))},
			commit:      []Task{replayEntry("a", withTitle("local"))},
			wantEmpty:   true,
			wantLost:    []fabriclayout.ReplayFinding{{Entry: "a", Field: "title", Reason: "origin changed the field too", Local: `"local"`}},
			wantEntries: map[string]string{"a": "origin"},
			check: func(t *testing.T, dir string, _ map[string]Task) {
				if _, err := os.Stat(filepath.Join(dir, "README.md")); !os.IsNotExist(err) {
					t.Errorf("Stat(README.md) = %v; want not-exist, since an empty replay writes nothing", err)
				}
			},
		},
		{
			name:        "CommitOriginAlreadyHoldsIsEmpty",
			base:        []Task{replayEntry("a", withTitle("A"))},
			origin:      []Task{replayEntry("a", withTitle("T"))},
			parent:      []Task{replayEntry("a", withTitle("A"))},
			commit:      []Task{replayEntry("a", withTitle("T"))},
			wantEmpty:   true,
			wantEntries: map[string]string{"a": "T"},
		},
		{
			name:        "BodyEditUnderRunStatusIsRefusedAndTheRestLands",
			base:        []Task{replayEntry("a"), replayEntry("b", withTitle("B"))},
			origin:      []Task{replayEntry("a", withStatus(runLocked)), replayEntry("b", withTitle("B"))},
			parent:      []Task{replayEntry("a"), replayEntry("b", withTitle("B"))},
			commit:      []Task{replayEntry("a", withBody("local body")), replayEntry("b", withTitle("B2"))},
			wantRefused: map[string]string{"a": "held by a run"},
			wantEntries: map[string]string{"a": "a", "b": "B2"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if got["a"].Body != "" {
					t.Errorf("held entry body = %q; want it unchanged", got["a"].Body)
				}
			},
		},
		{
			name:        "HeldTaskBecomingASketchIsNotRefused",
			base:        []Task{replayEntry("a")},
			origin:      []Task{replayEntry("a", withStatus(runLocked))},
			parent:      []Task{replayEntry("a", withStatus(runLocked))},
			commit:      []Task{replayEntry("a", withLabels("sketch"), asNote)},
			wantEntries: map[string]string{"a": "a"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if got["a"].Kind != KindNote || got["a"].Status != nil {
					t.Errorf("a kind, status = %q, %v; want note, none", got["a"].Kind, got["a"].Status)
				}
			},
		},
		{
			name:        "DependsOnAnEntryARefusedChangeAddedIsRefusedToo",
			base:        []Task{replayEntry("a"), replayEntry("b", withTitle("B"))},
			origin:      []Task{replayEntry("a"), replayEntry("b", withTitle("B"))},
			parent:      []Task{replayEntry("a"), replayEntry("b", withTitle("B"))},
			commit:      []Task{replayEntry("a"), replayEntry("b", withTitle("B2")), replayEntry("x", withLabels("bug", "nolabel")), replayEntry("y", withDependsOn("x"))},
			wantRefused: map[string]string{"x": "nolabel", "y": `"x"`},
			wantEntries: map[string]string{"b": "B2", "x": "", "y": ""},
		},
		{
			name:        "DanglingDependsOnIsRefused",
			base:        []Task{replayEntry("b", withTitle("B"))},
			origin:      []Task{replayEntry("b", withTitle("B"))},
			parent:      []Task{replayEntry("b", withTitle("B"))},
			commit:      []Task{replayEntry("b", withTitle("B2")), ghostDependency},
			wantRefused: map[string]string{"x": "dangling dependency"},
			wantEntries: map[string]string{"b": "B2", "x": ""},
		},
		{
			name:        "CyclicDependsOnIsRefused",
			base:        []Task{replayEntry("a"), replayEntry("b", withDependsOn("a")), replayEntry("c", withTitle("C"))},
			origin:      []Task{replayEntry("a"), replayEntry("b", withDependsOn("a")), replayEntry("c", withTitle("C"))},
			parent:      []Task{replayEntry("a"), replayEntry("b", withDependsOn("a")), replayEntry("c", withTitle("C"))},
			commit:      []Task{replayEntry("a", withDependsOn("b")), replayEntry("b", withDependsOn("a")), replayEntry("c", withTitle("C2"))},
			wantRefused: map[string]string{"a": "cycle detected"},
			wantEntries: map[string]string{"c": "C2"},
		},
		{
			name:        "DependingOnAnIsolatedEntryIsRefused",
			base:        []Task{replayEntry("a", asIsolated), replayEntry("b", withTitle("B"))},
			origin:      []Task{replayEntry("a", asIsolated), replayEntry("b", withTitle("B"))},
			parent:      []Task{replayEntry("a", asIsolated), replayEntry("b", withTitle("B"))},
			commit:      []Task{replayEntry("a", asIsolated), replayEntry("b", withTitle("B2")), replayEntry("x", withDependsOn("a"))},
			wantRefused: map[string]string{"x": "isolated"},
			wantEntries: map[string]string{"b": "B2", "x": ""},
		},
		{
			name:        "NoteWithDependsOnLands",
			base:        []Task{replayEntry("a"), replayEntry("b", withTitle("B"))},
			origin:      []Task{replayEntry("a"), replayEntry("b", withTitle("B"))},
			parent:      []Task{replayEntry("a"), replayEntry("b", withTitle("B"))},
			commit:      []Task{replayEntry("a"), replayEntry("b", withTitle("B2")), replayEntry("x", asNote, withDependsOn("a"))},
			wantEntries: map[string]string{"b": "B2", "x": "x"},
		},
		{
			name:        "InvalidIssueNumberIsRefused",
			base:        []Task{replayEntry("b", withTitle("B"))},
			origin:      []Task{replayEntry("b", withTitle("B"))},
			parent:      []Task{replayEntry("b", withTitle("B"))},
			commit:      []Task{replayEntry("b", withTitle("B2")), replayEntry("x", withIssues(0))},
			wantRefused: map[string]string{"x": "issue number is a positive integer"},
			wantEntries: map[string]string{"b": "B2", "x": ""},
		},
		{
			name:        "UnknownLabelIsRefused",
			base:        []Task{replayEntry("b", withTitle("B"))},
			origin:      []Task{replayEntry("b", withTitle("B"))},
			parent:      []Task{replayEntry("b", withTitle("B"))},
			commit:      []Task{replayEntry("b", withTitle("B2")), replayEntry("x", withLabels("bug", "area"))},
			wantRefused: map[string]string{"x": `label "area"`},
			wantEntries: map[string]string{"b": "B2", "x": ""},
		},
		{
			name:        "LabelKnownOnlyThroughTheBoardYamlLands",
			extraLabel:  true,
			base:        []Task{replayEntry("b", withTitle("B"))},
			origin:      []Task{replayEntry("b", withTitle("B"))},
			parent:      []Task{replayEntry("b", withTitle("B"))},
			commit:      []Task{replayEntry("b", withTitle("B2")), replayEntry("x", withLabels("bug", "area"))},
			wantEntries: map[string]string{"b": "B2", "x": "x"},
		},
		{
			name:        "AddedEntryTakesOriginsNextIDAndANewHandle",
			base:        []Task{replayEntry("a", withHandle("T1"))},
			origin:      []Task{replayEntry("a", withHandle("T1")), replayEntry("b", withHandle("T2"))},
			parent:      []Task{replayEntry("a", withHandle("T1"))},
			commit:      []Task{replayEntry("a", withHandle("T1")), replayEntry("c", withHandle("T2")), replayEntry("d", withHandle("T7"))},
			wantEntries: map[string]string{"a": "a", "b": "b", "c": "c", "d": "d"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if got["c"].ID != 2 {
					t.Errorf("added entry id = %d; want 2, origin's next", got["c"].ID)
				}
				if got["b"].Handle != "T2" || got["c"].Handle != "T8" || got["d"].Handle != "T7" {
					t.Errorf("handles b %q, c %q, d %q; want origin's T2 kept, T7 kept as origin never gave it out, and c on the next, T8",
						got["b"].Handle, got["c"].Handle, got["d"].Handle)
				}
			},
		},
		{
			name:        "AnAddedEntryKeepsAFreedNumberOnlyWhereOriginCanGiveItOut",
			base:        []Task{replayEntry("a", withHandle("T1"))},
			origin:      []Task{replayEntry("a", withHandle("T1")), replayEntry("b", withHandle("T2"))},
			parent:      []Task{replayEntry("a", withHandle("T1"))},
			commit:      []Task{replayEntry("a", withHandle("T1")), replayEntry("c", withHandle("T2")), replayEntry("d", withHandle("T3")), replayEntry("e", withHandle("T4"))},
			originFreed: map[string]time.Time{"T3": longFree, "T4": justFreed},
			parentFreed: map[string]time.Time{"T2": longFree, "T3": longFree, "T4": longFree},
			wantEntries: map[string]string{"a": "a", "b": "b", "c": "c", "d": "d", "e": "e"},
			check: func(t *testing.T, dir string, got map[string]Task) {
				if got["b"].Handle != "T2" || got["c"].Handle != "T5" || got["d"].Handle != "T3" || got["e"].Handle != "T6" {
					t.Errorf("handles b %q, c %q, d %q, e %q; want T2, T5, T3, T6: origin holds T2 and freed T4 within the day",
						got["b"].Handle, got["c"].Handle, got["d"].Handle, got["e"].Handle)
				}
				if freed := storedFreed(t, dir); len(freed) != 1 || !freed["T4"].Equal(justFreed) {
					t.Errorf("handle_freed = %v; want T4 alone, at origin's time %v", freed, justFreed)
				}
			},
		},
		{
			name:        "ANumberTheLocalSideFreedStaysWithTheEntryOriginGaveItTo",
			base:        []Task{replayEntry("a", withHandle("T1")), replayEntry("t", withHandle("T2"))},
			origin:      []Task{replayEntry("a", withHandle("T1")), replayEntry("b", withHandle("T2"))},
			parent:      []Task{replayEntry("a", withHandle("T1")), replayEntry("t", withHandle("T2"))},
			commit:      []Task{replayEntry("a", withHandle("T1")), replayEntry("n", withHandle("T3"))},
			commitFreed: map[string]time.Time{"T2": justFreed},
			wantEntries: map[string]string{"a": "a", "b": "b", "n": "n", "t": ""},
			check: func(t *testing.T, dir string, got map[string]Task) {
				if got["b"].Handle != "T2" || got["n"].Handle != "T3" {
					t.Errorf("handles b %q, n %q; want T2, T3", got["b"].Handle, got["n"].Handle)
				}
				if freed := storedFreed(t, dir); len(freed) != 0 {
					t.Errorf("handle_freed = %v; want none, since an entry holds T2", freed)
				}
			},
		},
		{
			name:        "TheTimeARemovalFreedANumberSurvives",
			base:        []Task{replayEntry("a", withHandle("T1")), replayEntry("t", withHandle("T2")), replayEntry("c", withHandle("T3"))},
			origin:      []Task{replayEntry("a", withTitle("A"), withHandle("T1")), replayEntry("t", withHandle("T2")), replayEntry("c", withHandle("T3"))},
			parent:      []Task{replayEntry("a", withHandle("T1")), replayEntry("t", withHandle("T2")), replayEntry("c", withHandle("T3"))},
			commit:      []Task{replayEntry("a", withHandle("T1")), replayEntry("c", withHandle("T3"))},
			commitFreed: map[string]time.Time{"T2": justFreed},
			wantEntries: map[string]string{"a": "A", "t": "", "c": "c"},
			check: func(t *testing.T, dir string, _ map[string]Task) {
				if freed := storedFreed(t, dir); len(freed) != 1 || !freed["T2"].Equal(justFreed) {
					t.Errorf("handle_freed = %v; want T2 at the commit's time %v", freed, justFreed)
				}
			},
		},
		{
			name:        "AMergedEntryIsFoundByTheHandleItTookOver",
			base:        []Task{replayEntry("a", withHandle("T1")), replayEntry("b", withHandle("T2"))},
			origin:      []Task{replayEntry("a", withHandle("T1")), replayEntry("b", withHandle("T3")), replayEntry("c", withHandle("T4"), func(task *Task) { task.FormerHandles = []string{"T2"} })},
			parent:      []Task{replayEntry("a", withHandle("T1")), replayEntry("b", withHandle("T2"))},
			commit:      []Task{replayEntry("a", withHandle("T1"), func(task *Task) { task.FormerHandles = []string{"T2"} })},
			wantEntries: map[string]string{"a": "a", "b": "", "c": "c"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if got["a"].Handle != "T1" || !slices.Equal(got["a"].FormerHandles, []string{"T3"}) {
					t.Errorf("a has handle %q and former handles %v; want T1 and [T3], origin's handle of b", got["a"].Handle, got["a"].FormerHandles)
				}
				if !slices.Equal(got["c"].FormerHandles, []string{"T2"}) {
					t.Errorf("former handles of c = %v; want [T2] kept", got["c"].FormerHandles)
				}
			},
		},
		{
			name:        "ARenamedEntryKeepsTheHandlesOriginHeldItUnder",
			base:        []Task{replayEntry("t", withHandle("T2"), func(task *Task) { task.FormerHandles = []string{"T1"} })},
			origin:      []Task{replayEntry("t", withHandle("T2"), func(task *Task) { task.FormerHandles = []string{"T1"} })},
			parent:      []Task{replayEntry("t", withHandle("T2"), func(task *Task) { task.FormerHandles = []string{"T1"} })},
			commit:      []Task{replayEntry("u", withTitle("t"), withHandle("T2"), func(task *Task) { task.FormerHandles = []string{"T1"} })},
			wantEntries: map[string]string{"t": "", "u": "t"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if got["u"].Handle != "T2" || !slices.Equal(got["u"].FormerHandles, []string{"T1"}) {
					t.Errorf("u has handle %q and former handles %v; want T2 and [T1]", got["u"].Handle, got["u"].FormerHandles)
				}
			},
		},
		{
			name:        "ChangeToAnEntryOriginRemovedIsLost",
			base:        []Task{replayEntry("a"), replayEntry("b", withTitle("B"))},
			origin:      []Task{replayEntry("a")},
			parent:      []Task{replayEntry("a"), replayEntry("b", withTitle("B"))},
			commit:      []Task{replayEntry("a"), replayEntry("b", withTitle("B2"))},
			wantEmpty:   true,
			wantLost:    []fabriclayout.ReplayFinding{{Entry: "b", Reason: "origin removed the entry"}},
			wantEntries: map[string]string{"a": "a", "b": ""},
		},
		{
			name:        "RemovalOfAnEntryOriginHoldsUnchangedLands",
			base:        []Task{replayEntry("a"), replayEntry("b", withTitle("B"))},
			origin:      []Task{replayEntry("a"), replayEntry("b", withTitle("B"))},
			parent:      []Task{replayEntry("a"), replayEntry("b", withTitle("B"))},
			commit:      []Task{replayEntry("a")},
			wantEntries: map[string]string{"a": "a", "b": ""},
		},
		{
			name:        "APruneThatStripsADoneActionsWaitLands",
			base:        []Task{replayEntry("a", asAction(StatusDone), withDependsOn("t")), replayEntry("t", withStatus(StatusDone))},
			origin:      []Task{replayEntry("a", asAction(StatusDone), withDependsOn("t")), replayEntry("t", withStatus(StatusDone))},
			parent:      []Task{replayEntry("a", asAction(StatusDone), withDependsOn("t")), replayEntry("t", withStatus(StatusDone))},
			commit:      []Task{replayEntry("a", asAction(StatusDone))},
			wantEntries: map[string]string{"a": "a", "t": ""},
		},
		{
			name:        "APruneWhoseRemovalIsLostKeepsADoneActionsWait",
			base:        []Task{replayEntry("a", asAction(StatusDone), withDependsOn("t")), replayEntry("t", withStatus(StatusDone))},
			origin:      []Task{replayEntry("a", asAction(StatusDone), withDependsOn("t")), replayEntry("t", withTitle("origin"), withStatus(StatusDone))},
			parent:      []Task{replayEntry("a", asAction(StatusDone), withDependsOn("t")), replayEntry("t", withStatus(StatusDone))},
			commit:      []Task{replayEntry("a", asAction(StatusDone))},
			wantEmpty:   true,
			wantRefused: map[string]string{"a": "is done"},
			wantLost:    []fabriclayout.ReplayFinding{{Entry: "t", Reason: "origin changed the entry this commit removes"}},
			wantEntries: map[string]string{"a": "a", "t": "origin"},
		},
		{
			name:   "APruneOfAnEntryOriginWaitsOnAnewKeepsADoneActionsWait",
			base:   []Task{replayEntry("a", asAction(StatusDone), withDependsOn("t")), replayEntry("t", withStatus(StatusDone))},
			origin: []Task{replayEntry("a", asAction(StatusDone), withDependsOn("t")), replayEntry("t", withStatus(StatusDone)), replayEntry("c", withDependsOn("t"))},
			parent: []Task{replayEntry("a", asAction(StatusDone), withDependsOn("t")), replayEntry("t", withStatus(StatusDone))},
			commit: []Task{replayEntry("a", asAction(StatusDone))},
			// Origin's new entry c waits on t, so the removal is refused.
			wantEmpty:   true,
			wantRefused: map[string]string{"a": "is done", "t": "depends on the entry"},
			wantEntries: map[string]string{"a": "a", "t": "t", "c": "c"},
		},
		{
			name:        "ARenameOfARunningActionsWaitLands",
			base:        []Task{replayEntry("t", withStatus(StatusDone)), replayEntry("a", asAction(StatusRunning), withDependsOn("t"))},
			origin:      []Task{replayEntry("t", withStatus(StatusDone)), replayEntry("a", asAction(StatusRunning), withDependsOn("t"))},
			parent:      []Task{replayEntry("t", withStatus(StatusDone)), replayEntry("a", asAction(StatusRunning), withDependsOn("t"))},
			commit:      []Task{replayEntry("u", withTitle("t"), withStatus(StatusDone)), replayEntry("a", asAction(StatusRunning), withDependsOn("u"))},
			wantEntries: map[string]string{"a": "a", "t": "", "u": "t"},
		},
		{
			name:        "ARenameOfARunningActionsHeldTaskLands",
			base:        []Task{replayEntry("t"), replayEntry("a", asAction(StatusRunning), withHolds("t"))},
			origin:      []Task{replayEntry("t"), replayEntry("a", asAction(StatusRunning), withHolds("t"))},
			parent:      []Task{replayEntry("t"), replayEntry("a", asAction(StatusRunning), withHolds("t"))},
			commit:      []Task{replayEntry("u", withTitle("t")), replayEntry("a", asAction(StatusRunning), withHolds("u"))},
			wantEntries: map[string]string{"a": "a", "t": "", "u": "t"},
		},
		{
			name:        "AMergeOfARunningActionsHeldTaskLands",
			base:        []Task{replayEntry("a", asAction(StatusRunning), withHolds("t")), replayEntry("t"), replayEntry("u")},
			origin:      []Task{replayEntry("a", asAction(StatusRunning), withHolds("t")), replayEntry("t"), replayEntry("u")},
			parent:      []Task{replayEntry("a", asAction(StatusRunning), withHolds("t")), replayEntry("t"), replayEntry("u")},
			commit:      []Task{replayEntry("a", asAction(StatusRunning), withHolds("u")), replayEntry("u")},
			wantEntries: map[string]string{"a": "a", "t": "", "u": "u"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if !slices.Equal(got["a"].Holds, []string{"u"}) {
					t.Errorf("holds of a = %v; want [u], the entry that took over t", got["a"].Holds)
				}
			},
		},
		{
			name:        "AMergeOfAHeldTaskLandsOverAnActionStartedSince",
			base:        []Task{replayEntry("a", asAction(""), withHolds("t")), replayEntry("t"), replayEntry("u")},
			origin:      []Task{replayEntry("a", asAction(StatusRunning), withHolds("t")), replayEntry("t"), replayEntry("u")},
			parent:      []Task{replayEntry("a", asAction(""), withHolds("t")), replayEntry("t"), replayEntry("u")},
			commit:      []Task{replayEntry("a", asAction(""), withHolds("u")), replayEntry("u")},
			wantEntries: map[string]string{"a": "a", "t": "", "u": "u"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if !slices.Equal(got["a"].Holds, []string{"u"}) {
					t.Errorf("holds of a = %v; want [u], the entry that took over t", got["a"].Holds)
				}
			},
		},
		{
			name:        "AMergeIntoANewEntryMovesTheWaitOfAnEarlierEntry",
			base:        []Task{replayEntry("a", withDependsOn("t")), replayEntry("t")},
			origin:      []Task{replayEntry("a", withDependsOn("t")), replayEntry("t"), replayEntry("c")},
			parent:      []Task{replayEntry("a", withDependsOn("t")), replayEntry("t")},
			commit:      []Task{replayEntry("a", withDependsOn("u")), replayEntry("u")},
			wantEntries: map[string]string{"a": "a", "t": "", "u": "u", "c": "c"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if !slices.Equal(got["a"].DependsOn, []string{"u"}) {
					t.Errorf("depends_on of a = %v; want [u], the entry that took over t", got["a"].DependsOn)
				}
			},
		},
		{
			name: "AMergeIntoAnExistingEntryMovesAWaitThatEntrysOwnChangeUnblocks",
			base: []Task{replayEntry("a", withDependsOn("t2")), replayEntry("t2"), replayEntry("t1", withDependsOn("a")), replayEntry("u", withDependsOn("t1"))},
			origin: []Task{replayEntry("a", withDependsOn("t2")), replayEntry("t2"), replayEntry("t1", withDependsOn("a")),
				replayEntry("u", withDependsOn("t1"))},
			parent: []Task{replayEntry("a", withDependsOn("t2")), replayEntry("t2"), replayEntry("t1", withDependsOn("a")),
				replayEntry("u", withDependsOn("t1"))},
			commit:      []Task{replayEntry("a", withDependsOn("u")), replayEntry("u")},
			wantEntries: map[string]string{"a": "a", "t1": "", "t2": "", "u": "u"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if !slices.Equal(got["a"].DependsOn, []string{"u"}) {
					t.Errorf("depends_on of a = %v; want [u]", got["a"].DependsOn)
				}
			},
		},
		{
			name:        "RemovalOfATaskAnActionOnOriginHoldsIsRefused",
			base:        []Task{replayEntry("t")},
			origin:      []Task{replayEntry("t"), replayEntry("a", asAction(StatusDraft), withHolds("t"))},
			parent:      []Task{replayEntry("t")},
			commit:      []Task{},
			wantEmpty:   true,
			wantRefused: map[string]string{"t": "holds the entry's landing"},
			wantEntries: map[string]string{"a": "a", "t": "t"},
		},
		{
			name:        "RemovalOfAProjectWithAnOpenMemberIsRefused",
			base:        []Task{replayEntry("p", asProject), replayEntry("a", withProject("p"))},
			origin:      []Task{replayEntry("p", asProject), replayEntry("a", withProject("p"))},
			parent:      []Task{replayEntry("p", asProject), replayEntry("a", withProject("p"))},
			commit:      []Task{replayEntry("a", withProject("p"))},
			wantEmpty:   true,
			wantRefused: map[string]string{"p": "open members"},
			wantEntries: map[string]string{"p": "p", "a": "a"},
		},
		{
			name:        "KindChangeOfAProjectWithAnOpenMemberIsRefused",
			base:        []Task{replayEntry("p", asProject), replayEntry("a", withProject("p"))},
			origin:      []Task{replayEntry("p", asProject), replayEntry("a", withProject("p"))},
			parent:      []Task{replayEntry("p", asProject), replayEntry("a", withProject("p"))},
			commit:      []Task{replayEntry("p"), replayEntry("a", withProject("p"))},
			wantEmpty:   true,
			wantRefused: map[string]string{"p": "open members"},
			wantEntries: map[string]string{"p": "p", "a": "a"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if got["p"].Kind != KindProject {
					t.Errorf("p.kind = %q; want it still a project", got["p"].Kind)
				}
			},
		},
		{
			name:        "KindChangeOfAProjectBesideItsMemberLeavingItLands",
			base:        []Task{replayEntry("p", asProject), replayEntry("a", withProject("p"))},
			origin:      []Task{replayEntry("p", asProject), replayEntry("a", withProject("p"))},
			parent:      []Task{replayEntry("p", asProject), replayEntry("a", withProject("p"))},
			commit:      []Task{replayEntry("p"), replayEntry("a")},
			wantEntries: map[string]string{"p": "p", "a": "a"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if got["p"].Kind != KindTask || got["a"].Project != "" {
					t.Errorf("p.kind = %q, a.project = %q; want task and none", got["p"].Kind, got["a"].Project)
				}
			},
		},
		{
			name:        "RemovalOfAProjectTogetherWithItsMemberLands",
			base:        []Task{replayEntry("p", asProject, withOrder("a")), replayEntry("a", withProject("p"))},
			origin:      []Task{replayEntry("p", asProject, withOrder("a")), replayEntry("a", withProject("p"))},
			parent:      []Task{replayEntry("p", asProject, withOrder("a")), replayEntry("a", withProject("p"))},
			commit:      nil,
			wantEntries: map[string]string{"p": "", "a": ""},
		},
		{
			name: "RemovalLeavesNoOrderOrAheadOfNamingTheRemovedEntry",
			base: []Task{replayEntry("p", asProject, withOrder("a", "b")), replayEntry("a", withProject("p")), replayEntry("b", withProject("p")),
				replayEntry("c", withStatus(runLocked), withAheadOf("b"))},
			origin: []Task{replayEntry("p", asProject, withOrder("a", "b")), replayEntry("a", withProject("p")), replayEntry("b", withProject("p")),
				replayEntry("c", withStatus(runLocked), withAheadOf("b"))},
			parent: []Task{replayEntry("p", asProject, withOrder("a", "b")), replayEntry("a", withProject("p")), replayEntry("b", withProject("p")),
				replayEntry("c", withStatus(runLocked), withAheadOf("b"))},
			commit:      []Task{replayEntry("p", asProject, withOrder("a", "b")), replayEntry("a", withProject("p")), replayEntry("c", withStatus(runLocked), withAheadOf("b"))},
			wantEntries: map[string]string{"p": "p", "a": "a", "b": "", "c": "c"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if want := []string{"a"}; !reflect.DeepEqual(got["p"].Order, want) {
					t.Errorf("p.order = %v; want %v", got["p"].Order, want)
				}
				if len(got["c"].AheadOf) != 0 {
					t.Errorf("c.ahead_of = %v; want it empty", got["c"].AheadOf)
				}
			},
		},
		{
			name:        "AddedEntryWhoseSlugLeavesTheBoardDirectoryIsRefused",
			base:        []Task{replayEntry("b", withTitle("B"))},
			origin:      []Task{replayEntry("b", withTitle("B"))},
			parent:      []Task{replayEntry("b", withTitle("B"))},
			commit:      []Task{replayEntry("b", withTitle("B2")), replayEntry("x/../y")},
			wantRefused: map[string]string{"x/../y": "path separator"},
			wantEntries: map[string]string{"b": "B2", "x/../y": ""},
		},
		{
			name:        "AddedEntryWhoseSlugOnlyAnOlderBuildTookLands",
			base:        []Task{replayEntry("b")},
			origin:      []Task{replayEntry("b")},
			parent:      []Task{replayEntry("b")},
			commit:      []Task{replayEntry("b"), replayEntry("Fix Login")},
			wantEntries: map[string]string{"b": "b", "Fix Login": "Fix Login"},
		},
		{
			name:        "RemovalOfAnEntryOriginChangedIsLost",
			base:        []Task{replayEntry("a"), replayEntry("b", withTitle("B"))},
			origin:      []Task{replayEntry("a"), replayEntry("b", withTitle("origin"))},
			parent:      []Task{replayEntry("a"), replayEntry("b", withTitle("B"))},
			commit:      []Task{replayEntry("a")},
			wantEmpty:   true,
			wantLost:    []fabriclayout.ReplayFinding{{Entry: "b", Reason: "origin changed the entry this commit removes"}},
			wantEntries: map[string]string{"a": "a", "b": "origin"},
		},
		{
			name:        "OwnerChangedOnBothSidesKeepsOriginsAndReportsTheLocalOneLost",
			base:        []Task{replayEntry("a", asProject, asBeam)},
			origin:      []Task{replayEntry("a", asProject, asBeam, withOwner("box"))},
			parent:      []Task{replayEntry("a", asProject, asBeam)},
			commit:      []Task{replayEntry("a", asProject, asBeam, withOwner("neve"))},
			wantEmpty:   true,
			wantLost:    []fabriclayout.ReplayFinding{{Entry: "a", Field: "owner_machine", Reason: "origin changed the field too", Local: `"neve"`}},
			wantEntries: map[string]string{"a": "a"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if got["a"].OwnerMachine != "box" {
					t.Errorf("owner_machine = %q; want origin's box", got["a"].OwnerMachine)
				}
			},
		},
		{
			name:        "BeamColorOnlyTheCommitChangedLandsOnABeamOriginLacksItOn",
			base:        []Task{replayEntry("a", asProject, asBeam)},
			origin:      []Task{replayEntry("a", asProject, asBeam)},
			parent:      []Task{replayEntry("a", asProject, asBeam)},
			commit:      []Task{replayEntry("a", asProject, asBeam, withBeamColor("#7d2d6b"))},
			wantEntries: map[string]string{"a": "a"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if got["a"].BeamColor != "#7d2d6b" {
					t.Errorf("beam_color = %q; want the commit's #7d2d6b", got["a"].BeamColor)
				}
			},
		},
		{
			name:        "RunStartsAndEvaluationsTwoMachinesCountedAreAllKept",
			base:        []Task{replayEntry("a", asProject, withGoalRuns("first"))},
			origin:      []Task{replayEntry("a", asProject, withGoalRuns("first", "theirs"), withEvaluation("theirs"))},
			parent:      []Task{replayEntry("a", asProject, withGoalRuns("first"))},
			commit:      []Task{replayEntry("a", asProject, withGoalRuns("first", "ours"), withEvaluation("ours"))},
			wantEntries: map[string]string{"a": "a"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if evaluations := got["a"].GoalEvaluations; len(evaluations) != 2 || evaluations[0].Slug != "ours" || evaluations[1].Slug != "theirs" {
					t.Errorf("goal_evaluations = %+v; want those of ours and theirs", evaluations)
				}
				var slugs []string
				for _, run := range got["a"].GoalRuns {
					slugs = append(slugs, run.Slug)
				}
				if want := []string{"first", "ours", "theirs"}; !slices.Equal(slugs, want) {
					t.Errorf("goal_runs = %v; want %v", slugs, want)
				}
			},
		},
		{
			name:        "AnEndStretchOriginClosedStaysOpenOnTheProjectTheCommitMarkedDone",
			base:        []Task{replayEntry("a", asProject, withGoalIdle(time.Time{}))},
			origin:      []Task{replayEntry("a", asProject, withGoalIdle(holdAt))},
			parent:      []Task{replayEntry("a", asProject, withGoalIdle(time.Time{}))},
			commit:      []Task{replayEntry("a", asProject, withGoalIdle(time.Time{}), withStatus(StatusDone))},
			wantEntries: map[string]string{"a": "a"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if idle := got["a"].GoalIdle; len(idle) != 1 || !idle[0].To.IsZero() {
					t.Errorf("goal_idle = %+v; want the one stretch open", idle)
				}
			},
		},
		{
			name:   "ALaterStretchTheCommitOpenedDoesNotMoveTheEndOfAProjectOriginMarkedDone",
			base:   []Task{replayEntry("a", asProject, withGoalIdle(time.Time{}))},
			origin: []Task{replayEntry("a", asProject, withGoalIdle(time.Time{}), withStatus(StatusDone))},
			parent: []Task{replayEntry("a", asProject, withGoalIdle(time.Time{}))},
			commit: []Task{replayEntry("a", asProject, withGoalIdle(holdAt), func(task *Task) {
				task.GoalIdle = append(task.GoalIdle, GoalIdle{From: holdAt.Add(time.Hour)})
			})},
			wantEntries: map[string]string{"a": "a"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if idle := got["a"].GoalIdle; len(idle) != 1 || !idle[0].To.IsZero() {
					t.Errorf("goal_idle = %+v; want the one stretch open", idle)
				}
			},
		},
		{
			name:        "ParkOnlyTheCommitChangedLandsOnOrigin",
			base:        oneEntry,
			origin:      oneEntry,
			parent:      oneEntry,
			commit:      []Task{replayEntry("a", withParked("waits for a kernel"))},
			wantEntries: map[string]string{"a": "a"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if got["a"].Parked != "waits for a kernel" {
					t.Errorf("parked = %q; want the commit's park", got["a"].Parked)
				}
			},
		},
		{
			name:        "TriageSkipOnlyTheCommitChangedLandsOnOrigin",
			base:        []Task{replayEntry("a", asNote)},
			origin:      []Task{replayEntry("a", asNote)},
			parent:      []Task{replayEntry("a", asNote)},
			commit:      []Task{replayEntry("a", asNote, withTriageSkip("needs the operator"))},
			wantEntries: map[string]string{"a": "a"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if got["a"].TriageSkip != "needs the operator" {
					t.Errorf("triage_skip = %q; want the commit's needs the operator", got["a"].TriageSkip)
				}
			},
		},
		{
			name:        "AReleaseStampOnlyTheCommitChangedLandsOnOrigin",
			base:        oneEntry,
			origin:      oneEntry,
			parent:      oneEntry,
			commit:      []Task{replayEntry("a", withReleased(holdAt))},
			wantEntries: map[string]string{"a": "a"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if !got["a"].Released.Equal(holdAt) {
					t.Errorf("released = %v; want the commit's %v", got["a"].Released, holdAt)
				}
			},
		},
		{
			name:      "AReleaseStampChangedOnBothSidesKeepsOriginsAndReportsTheLocalOneLost",
			base:      []Task{replayEntry("a", withReleased(holdAt))},
			origin:    []Task{replayEntry("a", withReleased(holdAt.Add(time.Hour)))},
			parent:    []Task{replayEntry("a", withReleased(holdAt))},
			commit:    []Task{replayEntry("a", withReleased(holdAt.Add(2*time.Hour)))},
			wantEmpty: true,
			wantLost: []fabriclayout.ReplayFinding{{Entry: "a", Field: "released", Reason: "origin changed the field too",
				Local: `"2026-11-16T12:00:00Z"`}},
			wantEntries: map[string]string{"a": "a"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if want := holdAt.Add(time.Hour); !got["a"].Released.Equal(want) {
					t.Errorf("released = %v; want origin's %v", got["a"].Released, want)
				}
			},
		},
		{
			name:        "BeamFlagClearedByTheCommitDropsTheColourOriginRecorded",
			base:        []Task{replayEntry("a", asProject, asBeam)},
			origin:      []Task{replayEntry("a", asProject, asBeam, withBeamColor("#7d2d6b"))},
			parent:      []Task{replayEntry("a", asProject, asBeam)},
			commit:      []Task{replayEntry("a", asProject)},
			wantEntries: map[string]string{"a": "a"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if got["a"].Beam || got["a"].BeamColor != "" {
					t.Errorf("beam = %v, beam_color = %q; want a non-beam entry with no colour", got["a"].Beam, got["a"].BeamColor)
				}
			},
		},
		{
			name:        "OwnerOnlyTheCommitChangedLandsOnARunHeldEntry",
			base:        []Task{replayEntry("a", asProject, asBeam, withStatus(runLocked))},
			origin:      []Task{replayEntry("a", asProject, asBeam, withStatus(runLocked))},
			parent:      []Task{replayEntry("a", asProject, asBeam, withStatus(runLocked))},
			commit:      []Task{replayEntry("a", asProject, asBeam, withStatus(runLocked), withOwner("neve"))},
			wantEntries: map[string]string{"a": "a"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if got["a"].OwnerMachine != "neve" {
					t.Errorf("owner_machine = %q; want the commit's neve", got["a"].OwnerMachine)
				}
			},
		},
		{
			name:        "ProjectAndOrderChangesLand",
			base:        []Task{replayEntry("p", asProject), replayEntry("a")},
			origin:      []Task{replayEntry("p", asProject), replayEntry("a")},
			parent:      []Task{replayEntry("p", asProject), replayEntry("a")},
			commit:      []Task{replayEntry("p", asProject, withOrder("a")), replayEntry("a", withProject("p"))},
			wantEntries: map[string]string{"p": "p", "a": "a"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if got["a"].Project != "p" || !reflect.DeepEqual(got["p"].Order, []string{"a"}) {
					t.Errorf("a.project = %q, p.order = %v; want p and [a]", got["a"].Project, got["p"].Order)
				}
			},
		},
		{
			name:        "OrderOrBeamOnATaskOrANoteIsRefusedNamingTheField",
			base:        []Task{replayEntry("b", withTitle("B"))},
			origin:      []Task{replayEntry("b", withTitle("B"))},
			parent:      []Task{replayEntry("b", withTitle("B"))},
			commit:      []Task{replayEntry("b", withTitle("B2")), replayEntry("task-order", withOrder("b")), replayEntry("note-order", asNote, withOrder("b")), replayEntry("task-beam", asBeam), replayEntry("note-beam", asNote, asBeam)},
			wantRefused: map[string]string{"task-order": "order", "note-order": "order", "task-beam": "beam", "note-beam": "beam"},
			wantEntries: map[string]string{"b": "B2", "task-order": "", "note-order": "", "task-beam": "", "note-beam": ""},
		},
		{
			name:        "PrimeOwnerChangedOnBothSidesKeepsOriginsAndReportsItLost",
			base:        []Task{replayEntry("a")},
			origin:      []Task{replayEntry("a")},
			parent:      []Task{replayEntry("a")},
			commit:      []Task{replayEntry("a")},
			basePrime:   "base",
			originPrime: "box",
			parentPrime: "base",
			commitPrime: "neve",
			wantPrime:   "box",
			wantEmpty:   true,
			wantLost:    []fabriclayout.ReplayFinding{{Entry: "prime", Field: "prime_owner", Reason: "origin changed the field too", Local: `"neve"`}},
			wantEntries: map[string]string{"a": "a"},
		},
		{
			name:        "PrimeOwnerOnlyTheCommitChangedLands",
			base:        []Task{replayEntry("a")},
			origin:      []Task{replayEntry("a")},
			parent:      []Task{replayEntry("a")},
			commit:      []Task{replayEntry("a")},
			basePrime:   "base",
			originPrime: "base",
			parentPrime: "base",
			commitPrime: "neve",
			wantPrime:   "neve",
			wantEntries: map[string]string{"a": "a"},
		},
		{
			name:        "DesignFileChangedOnBothSidesKeepsOriginsFile",
			base:        []Task{replayEntry("a")},
			origin:      []Task{replayEntry("a")},
			parent:      []Task{replayEntry("a")},
			commit:      []Task{replayEntry("a")},
			originFiles: map[string]string{"design-a.md": "origin"},
			designs:     []fabriclayout.ReplayFile{{Path: "design-a.md", Base: []byte("base"), Before: []byte("base"), After: []byte("local")}},
			wantEmpty:   true,
			wantLost:    []fabriclayout.ReplayFinding{{Entry: "design-a.md", Field: "design file", Reason: "origin changed the file too"}},
			check: func(t *testing.T, dir string, _ map[string]Task) {
				if got, _ := os.ReadFile(filepath.Join(dir, "design-a.md")); string(got) != "origin" {
					t.Errorf("design-a.md = %q; want origin's file", got)
				}
			},
		},
		{
			name:        "DesignFileOnlyTheCommitChangedLands",
			base:        []Task{replayEntry("a")},
			origin:      []Task{replayEntry("a")},
			parent:      []Task{replayEntry("a")},
			commit:      []Task{replayEntry("a")},
			originFiles: map[string]string{"design-a.md": "base"},
			designs:     []fabriclayout.ReplayFile{{Path: "design-a.md", Base: []byte("base"), Before: []byte("base"), After: []byte("local")}},
			check: func(t *testing.T, dir string, _ map[string]Task) {
				if got, _ := os.ReadFile(filepath.Join(dir, "design-a.md")); string(got) != "local" {
					t.Errorf("design-a.md = %q; want the commit's file", got)
				}
			},
		},
		{
			name:    "RecordFileAddedLandsWhenOriginLacksIt",
			base:    []Task{replayEntry("a")},
			origin:  []Task{replayEntry("a")},
			parent:  []Task{replayEntry("a")},
			commit:  []Task{replayEntry("a")},
			designs: []fabriclayout.ReplayFile{{Path: "decision-a.md", After: []byte("record")}},
			check:   wantOriginFile("decision-a.md", "record"),
		},
		{
			name:        "RecordFileChangedLandsWhenOriginHoldsTheParentsFile",
			base:        []Task{replayEntry("a")},
			origin:      []Task{replayEntry("a")},
			parent:      []Task{replayEntry("a")},
			commit:      []Task{replayEntry("a")},
			originFiles: map[string]string{"decision-a.md": "base"},
			designs:     []fabriclayout.ReplayFile{{Path: "decision-a.md", Base: []byte("base"), Before: []byte("base"), After: []byte("local")}},
			check:       wantOriginFile("decision-a.md", "local"),
		},
		{
			name:        "RecordFileRemovedLandsWhenOriginsFileIsUntouched",
			base:        []Task{replayEntry("a")},
			origin:      []Task{replayEntry("a")},
			parent:      []Task{replayEntry("a")},
			commit:      []Task{replayEntry("a")},
			originFiles: map[string]string{"decision-a.md": "base"},
			designs:     []fabriclayout.ReplayFile{{Path: "decision-a.md", Base: []byte("base"), Before: []byte("base")}},
			check:       wantOriginFile("decision-a.md", ""),
		},
		{
			name:        "RecordFileChangedOnBothSidesKeepsOriginsFileAndReportsItLost",
			base:        []Task{replayEntry("a")},
			origin:      []Task{replayEntry("a")},
			parent:      []Task{replayEntry("a")},
			commit:      []Task{replayEntry("a")},
			originFiles: map[string]string{"decision-a.md": "origin"},
			designs:     []fabriclayout.ReplayFile{{Path: "decision-a.md", Base: []byte("base"), Before: []byte("base"), After: []byte("local")}},
			wantEmpty:   true,
			wantLost:    []fabriclayout.ReplayFinding{{Entry: "decision-a.md", Field: "decision record", Reason: "origin changed the file too"}},
			check:       wantOriginFile("decision-a.md", "origin"),
		},
		{
			name:        "RecordFileWrittenForAnEntryOriginLacksIsLostAndNotWritten",
			base:        []Task{replayEntry("a", withTitle("A")), replayEntry("b")},
			origin:      []Task{replayEntry("b")},
			parent:      []Task{replayEntry("a", withTitle("A")), replayEntry("b")},
			commit:      []Task{replayEntry("a", withTitle("A2")), replayEntry("b")},
			designs:     []fabriclayout.ReplayFile{{Path: "decision-a.md", After: []byte("record")}},
			wantEmpty:   true,
			wantLost:    []fabriclayout.ReplayFinding{{Entry: "a", Reason: "origin removed the entry"}, {Entry: "decision-a.md", Field: "decision record", Reason: "origin does not hold the entry"}},
			wantEntries: map[string]string{"a": "", "b": "b"},
			check:       wantOriginFile("decision-a.md", ""),
		},
		{
			name:        "RemovedEntryAndItsRecordFileLeaveNoRecordOnOrigin",
			base:        []Task{replayEntry("a"), replayEntry("b")},
			origin:      []Task{replayEntry("a"), replayEntry("b")},
			parent:      []Task{replayEntry("a"), replayEntry("b")},
			commit:      []Task{replayEntry("b")},
			originFiles: map[string]string{"decision-a.md": "record"},
			designs:     []fabriclayout.ReplayFile{{Path: "decision-a.md", Base: []byte("record"), Before: []byte("record")}},
			wantEntries: map[string]string{"a": "", "b": "b"},
			check:       wantOriginFile("decision-a.md", ""),
		},
		{
			name:        "RenameCommitLeavesNoOldRecordFileOnOrigin",
			base:        []Task{replayEntry("a", asDiscussed)},
			origin:      []Task{replayEntry("a", asDiscussed)},
			parent:      []Task{replayEntry("a", asDiscussed)},
			commit:      []Task{replayEntry("c", asDiscussed)},
			originFiles: map[string]string{"decision-a.md": "record"},
			designs: []fabriclayout.ReplayFile{
				{Path: "decision-a.md", Base: []byte("record"), Before: []byte("record")},
				{Path: "decision-c.md", After: []byte("record")},
			},
			wantEntries: map[string]string{"a": "", "c": "c"},
			check: func(t *testing.T, dir string, _ map[string]Task) {
				wantOriginFile("decision-a.md", "")(t, dir, nil)
				wantOriginFile("decision-c.md", "record")(t, dir, nil)
			},
		},
		{
			name:   "WorkThatNamesADossierLandsWithTheDossierClosedItsWaitsMovedAndItsReport",
			base:   []Task{replayEntry("d", asDossier), replayEntry("w", withDependsOn("d"))},
			origin: []Task{replayEntry("d", asDossier), replayEntry("w", withDependsOn("d"))},
			parent: []Task{replayEntry("d", asDossier), replayEntry("w", withDependsOn("d"))},
			commit: []Task{replayEntry("d", asDossier, withStatus(StatusDone)), replayEntry("w", withDependsOn("t")),
				replayEntry("t", withDossiers("d"))},
			designs:     []fabriclayout.ReplayFile{{Path: "dossier/d.md", After: []byte("report")}},
			wantEntries: map[string]string{"d": "d", "w": "w", "t": "t"},
			check: func(t *testing.T, dir string, got map[string]Task) {
				if !isDone(got["d"]) || !reflect.DeepEqual(got["t"].Dossiers, []string{"d"}) || !reflect.DeepEqual(got["w"].DependsOn, []string{"t"}) {
					t.Errorf("d status, t dossiers, w depends_on = %v, %v, %v; want done, [d], [t]", got["d"].Status, got["t"].Dossiers, got["w"].DependsOn)
				}
				wantOriginFile("dossier/d.md", "report")(t, dir, nil)
			},
		},
		{
			name:        "DossierStaysOpenWhenTheWorkThatNamesItIsRefused",
			base:        []Task{replayEntry("d", asDossier)},
			origin:      []Task{replayEntry("d", asDossier)},
			parent:      []Task{replayEntry("d", asDossier)},
			commit:      []Task{replayEntry("d", asDossier, withStatus(StatusDone)), replayEntry("t", withDossiers("d"), withDependsOn("ghost"))},
			wantEmpty:   true,
			wantRefused: map[string]string{"t": "ghost", "d": "did not land"},
			wantEntries: map[string]string{"d": "d", "t": ""},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if isDone(got["d"]) {
					t.Error("d is done; want the dossier open, since no work on origin names it")
				}
			},
		},
		{
			name:        "RemovedReportStaysWhileAnEntryOfOriginNamesItsDossier",
			base:        []Task{replayEntry("a")},
			origin:      []Task{replayEntry("a"), replayEntry("t", withDossiers("d"))},
			parent:      []Task{replayEntry("a")},
			commit:      []Task{replayEntry("a")},
			originFiles: map[string]string{"dossier/d.md": "report"},
			designs:     []fabriclayout.ReplayFile{{Path: "dossier/d.md", Base: []byte("report"), Before: []byte("report")}},
			wantEmpty:   true,
			wantLost:    []fabriclayout.ReplayFinding{{Entry: "dossier/d.md", Field: "dossier report", Reason: "an entry on origin names the dossier"}},
			check:       wantOriginFile("dossier/d.md", "report"),
		},
		{
			name:        "ALinkToAReportOriginNoLongerStoresIsDropped",
			base:        []Task{replayEntry("a")},
			origin:      []Task{replayEntry("a")},
			parent:      []Task{replayEntry("a")},
			commit:      []Task{replayEntry("a"), replayEntry("t", withDossiers("d"))},
			wantEntries: map[string]string{"a": "a", "t": "t"},
			wantLost:    []fabriclayout.ReplayFinding{{Entry: "t", Field: "dossiers", Reason: "origin no longer stores the dossier's report", Local: "d"}},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if len(got["t"].Dossiers) != 0 {
					t.Errorf("t dossiers = %v; want none", got["t"].Dossiers)
				}
			},
		},
		{
			name:        "DiscussedFlagSetByTheCommitLandsOnOriginsEntry",
			base:        []Task{replayEntry("a")},
			origin:      []Task{replayEntry("a")},
			parent:      []Task{replayEntry("a")},
			commit:      []Task{replayEntry("a", asDiscussed)},
			wantEntries: map[string]string{"a": "a"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if !got["a"].Discussed {
					t.Errorf("a.discussed = false; want true")
				}
			},
		},
		{
			name:        "RecordStampChangedWithTheBodyLandsOnOriginsEntry",
			base:        []Task{replayEntry("a", asDiscussed, withBody("first"), withRecordStamp("stamp-1"))},
			origin:      []Task{replayEntry("a", asDiscussed, withBody("first"), withRecordStamp("stamp-1"))},
			parent:      []Task{replayEntry("a", asDiscussed, withBody("first"), withRecordStamp("stamp-1"))},
			commit:      []Task{replayEntry("a", asDiscussed, withBody("second"), withRecordStamp("stamp-2"))},
			wantEntries: map[string]string{"a": "a"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if got["a"].Body != "second" || got["a"].RecordBodySHA256 != "stamp-2" {
					t.Errorf("a body, record_body_sha256 = %q, %q; want second, stamp-2", got["a"].Body, got["a"].RecordBodySHA256)
				}
			},
		},
		{
			name:        "RaddleStoreDirectoryAndItsFiledEntriesReplayTogether",
			base:        []Task{replayEntry("a")},
			origin:      []Task{replayEntry("a")},
			parent:      []Task{replayEntry("a")},
			commit:      []Task{replayEntry("a"), replayEntry("p1"), replayEntry("p2")},
			designs:     storeFiles,
			wantEntries: map[string]string{"a": "a", "p1": "p1", "p2": "p2"},
			check: func(t *testing.T, dir string, got map[string]Task) {
				wantOriginFile(storeJSONPath, storeJSON)(t, dir, got)
				wantOriginFile(storeProposalPath, "proposal")(t, dir, got)
			},
		},
		{
			name:        "RaddleStoreReplaysBesideAConcurrentWriteOnOrigin",
			base:        []Task{replayEntry("a", withTitle("A"))},
			origin:      []Task{replayEntry("a", withTitle("A2"))},
			parent:      []Task{replayEntry("a", withTitle("A"))},
			commit:      []Task{replayEntry("a", withTitle("A")), replayEntry("p1"), replayEntry("p2")},
			designs:     storeFiles,
			wantEntries: map[string]string{"a": "A2", "p1": "p1", "p2": "p2"},
			check: func(t *testing.T, dir string, got map[string]Task) {
				wantOriginFile(storeJSONPath, storeJSON)(t, dir, got)
				wantOriginFile(storeProposalPath, "proposal")(t, dir, got)
			},
		},
		{
			name:    "RaddleStoreIsSetAsideWhenAFiledEntryOriginAlreadyHoldsUnderThatSlug",
			base:    []Task{replayEntry("a")},
			origin:  []Task{replayEntry("a"), replayEntry("p1", withTitle("other"))},
			parent:  []Task{replayEntry("a")},
			commit:  []Task{replayEntry("a"), replayEntry("p1"), replayEntry("p2")},
			designs: storeFiles,
			wantLost: []fabriclayout.ReplayFinding{
				{Entry: "p1", Field: "title", Reason: "origin added an entry with this slug too", Local: `"p1"`},
			},
			wantRefused: map[string]string{storeJSONPath: `Sketch "plan"`, storeProposalPath: "`_lym/raddle/`"},
			wantEntries: map[string]string{"a": "a", "p1": "other", "p2": "p2"},
			check: func(t *testing.T, dir string, got map[string]Task) {
				wantOriginFile(storeJSONPath, "")(t, dir, got)
				wantOriginFile(storeProposalPath, "")(t, dir, got)
			},
		},
		{
			name:        "RaddleStoreIsSetAsideWhenTheReplayRefusesAFiledEntry",
			base:        []Task{replayEntry("a")},
			origin:      []Task{replayEntry("a")},
			parent:      []Task{replayEntry("a")},
			commit:      []Task{replayEntry("a"), replayEntry("p1", withDependsOn("ghost")), replayEntry("p2")},
			designs:     storeFiles,
			wantRefused: map[string]string{"p1": "dangling dependency", storeJSONPath: `filed entry "p1" was refused`, storeProposalPath: "lym board upsert"},
			wantEntries: map[string]string{"a": "a", "p1": "", "p2": "p2"},
			check: func(t *testing.T, dir string, got map[string]Task) {
				wantOriginFile(storeJSONPath, "")(t, dir, got)
				wantOriginFile(storeProposalPath, "")(t, dir, got)
			},
		},
		{
			name:      "RaddleStorePathOneLevelDeeperIsNotClaimed",
			base:      []Task{replayEntry("a")},
			origin:    []Task{replayEntry("a")},
			parent:    []Task{replayEntry("a")},
			commit:    []Task{replayEntry("a")},
			designs:   []fabriclayout.ReplayFile{{Path: "raddle/plan/deeper/store.json", After: []byte(storeJSON)}},
			wantEmpty: true,
			check:     wantOriginFile("raddle/plan/deeper/store.json", ""),
		},
		{
			name:        "AParkLiftTheCommitMadeReleasesADraftPartOriginFiledUnderThePark",
			base:        []Task{replayEntry("p1", withStatus(StatusDraft), withParked("waits")), replayEntry("c", withStatus(StatusDraft), withParked("waits"))},
			origin:      []Task{replayEntry("p1", withStatus(StatusDraft), withParked("waits")), replayEntry("c", withStatus(StatusDraft), withParked("waits"))},
			parent:      []Task{replayEntry("p1", withStatus(StatusDraft), withParked("waits")), replayEntry("c", withStatus(StatusDraft), withParked("waits"))},
			commit:      []Task{replayEntry("p1", withStatus(StatusDraft)), replayEntry("c", withStatus(StatusDraft))},
			originFiles: map[string]string{storeJSONPath: storeJSON},
			wantEntries: map[string]string{"p1": "p1", "c": "c"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				t.Helper()
				if got["p1"].Status != nil || got["p1"].Released.IsZero() {
					t.Errorf("p1 status, released = %v, %v; want released and stamped", got["p1"].Status, got["p1"].Released)
				}
				if !isDraft(got["c"]) {
					t.Errorf("c status = %v; want draft, since the raddle store files no c", got["c"].Status)
				}
			},
		},
		{
			name:   "ADraftPartTheCommitFiledUnderAParkOriginLiftedIsReleased",
			base:   []Task{replayEntry("proj", asProject, withParked("waits"))},
			origin: []Task{replayEntry("proj", asProject)},
			parent: []Task{replayEntry("proj", asProject, withParked("waits"))},
			commit: []Task{replayEntry("proj", asProject, withParked("waits")),
				replayEntry("p1", withStatus(StatusDraft), withProject("proj")), replayEntry("p2", withStatus(StatusDraft), withProject("proj"))},
			designs:     storeFiles,
			wantEntries: map[string]string{"proj": "proj", "p1": "p1", "p2": "p2"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				t.Helper()
				for _, slug := range []string{"p1", "p2"} {
					if got[slug].Status != nil || got[slug].Released.IsZero() {
						t.Errorf("%s status, released = %v, %v; want released and stamped", slug, got[slug].Status, got[slug].Released)
					}
				}
			},
		},
		{
			name:   "AParkTheCommitAddsThatDoesNotLandReleasesNoDraftPart",
			base:   []Task{replayEntry("proj", asProject, asBeam), replayEntry("p1", withStatus(StatusDraft), withProject("proj")), replayEntry("p2", withStatus(StatusDraft), withProject("proj"))},
			origin: []Task{replayEntry("proj", asProject, asBeam), replayEntry("p1", withStatus(StatusDraft), withProject("proj")), replayEntry("p2", withStatus(StatusDraft), withProject("proj"))},
			parent: []Task{replayEntry("proj", asProject, asBeam), replayEntry("p1", withStatus(StatusDraft), withProject("proj")), replayEntry("p2", withStatus(StatusDraft), withProject("proj"))},
			commit: []Task{replayEntry("proj", asProject, asBeam), replayEntry("p1", withStatus(StatusDraft), withProject("proj"), withParked("waits")),
				replayEntry("p2", withStatus(StatusDraft), withProject("proj"))},
			originHolds:    []Hold{adoptHold("box", "beam")},
			commitHolds:    []Hold{adoptHold("neve", "beam")},
			originMachines: Registry{"id-box": {Name: "box"}},
			commitMachines: Registry{"id-neve": {Name: "neve"}},
			wantHolds:      []Hold{adoptHold("box", "beam")},
			wantMachines:   Registry{"id-box": {Name: "box"}},
			designs: []fabriclayout.ReplayFile{
				{Path: storeJSONPath, After: []byte(`{"created":"2026-10-01T08:00:00Z","hash":"h","filed":["p1","p2"],"project":"proj","held_for_beam":true}`)},
			},
			wantRefused: map[string]string{"holds": `machine "box" written at 2026-11-16T10:00:00Z`},
			wantEntries: map[string]string{"proj": "proj", "p1": "p1", "p2": "p2"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				t.Helper()
				for _, slug := range []string{"p1", "p2"} {
					if !isDraft(got[slug]) || !got[slug].Released.IsZero() {
						t.Errorf("%s status, released = %v, %v; want draft and unreleased", slug, got[slug].Status, got[slug].Released)
					}
				}
			},
		},
		{
			name:        "BodyEditMadeBeforeTheProjectRecordIsRefusedOnceOriginHoldsIt",
			base:        []Task{replayEntry("a", asProject, asBeam, withStatus(RunStatus("running", "Preflight")), withBody("old"))},
			parent:      []Task{replayEntry("a", asProject, asBeam, withStatus(RunStatus("running", "Preflight")), withBody("old"))},
			commit:      []Task{replayEntry("a", asProject, asBeam, withStatus(RunStatus("running", "Preflight")), withBody("new"))},
			origin:      []Task{replayEntry("a", asProject, asBeam, withStatus(RunStatus("running", "Beam-Await")), withBody("old"))},
			wantEmpty:   true,
			wantRefused: map[string]string{"a": "has a project record"},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if got["a"].Body != "old" {
					t.Errorf("body = %q; want %q", got["a"].Body, "old")
				}
			},
		},
		{
			name:   "BodyCorrectionOfAHeldProjectRecordLandsWithALaterRemoval",
			base:   []Task{replayEntry("a", asProject, asBeam, withStatus(RunStatus("running", "Beam-Await")), withBody("old")), replayEntry("b")},
			parent: []Task{replayEntry("a", asProject, asBeam, withStatus(RunStatus("running", "Beam-Await")), withBody("old")), replayEntry("b")},
			origin: []Task{replayEntry("a", asProject, asBeam, withStatus(RunStatus("running", "Beam-Await")), withBody("old")), replayEntry("b")},
			commit: []Task{replayEntry("a", asProject, asBeam, withStatus(RunStatus("running", "Beam-Await")), withBody("new"))},
			check: func(t *testing.T, _ string, got map[string]Task) {
				if _, held := got["b"]; held || got["a"].Body != "new" {
					t.Errorf("body = %q, b held = %v; want %q and b removed", got["a"].Body, held, "new")
				}
			},
		},
	}

	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			hub := hubWithBoardConfig(t)
			dir := fabriclayout.BoardDir(hub)
			if tt.extraLabel {
				configFile := configengine.ConfigFile(dir, "board")
				template, err := os.ReadFile(configFile)
				if err != nil {
					t.Fatalf("ReadFile(%q) = %v; want nil", configFile, err)
				}
				withLabel := strings.Replace(string(template), "labels: {}", "labels: {area: An area}", 1)
				if err := os.WriteFile(configFile, []byte(withLabel), 0o644); err != nil {
					t.Fatalf("WriteFile(%q) = %v; want nil", configFile, err)
				}
			}
			withMaps := func(data []byte, foreign map[string]ForeignEntry, freed map[string]time.Time) []byte {
				return withBoardMap(t, withBoardMap(t, data, "foreign_waits", foreign), "handle_freed", freed)
			}
			originBoard := withMaps(boardJSONWithHolds(t, tt.origin, tt.originPrime, tt.originHolds, tt.originMachines), tt.originForeign, tt.originFreed)
			if err := os.WriteFile(filepath.Join(dir, "board.json"), originBoard, 0o644); err != nil {
				t.Fatalf("WriteFile(board.json) = %v; want nil", err)
			}
			for name, content := range tt.originFiles {
				if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
					t.Fatalf("MkdirAll(%q) = %v; want nil", name, err)
				}
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
					t.Fatalf("WriteFile(%q) = %v; want nil", name, err)
				}
			}

			boardFileSides := fabriclayout.ReplayFile{
				Path:   boardFile,
				Base:   boardJSONWithHolds(t, tt.base, tt.basePrime, tt.baseHolds, tt.baseMachines),
				Before: withMaps(boardJSONWithHolds(t, tt.parent, tt.parentPrime, tt.parentHolds, tt.parentMachines), tt.parentForeign, tt.parentFreed),
				After:  withMaps(boardJSONWithHolds(t, tt.commit, tt.commitPrime, tt.commitHolds, tt.commitMachines), tt.commitForeign, tt.commitFreed),
			}
			result, err := FabricReplay{}.Apply(fabriclayout.ReplayRequest{
				Dir:   dir,
				Files: append([]fabriclayout.ReplayFile{boardFileSides}, tt.designs...),
			})
			if err != nil {
				t.Fatalf("Apply() error = %v; want nil", err)
			}

			if result.Empty != tt.wantEmpty {
				t.Errorf("Apply().Empty = %v; want %v", result.Empty, tt.wantEmpty)
			}
			if !reflect.DeepEqual(result.Lost, tt.wantLost) {
				t.Errorf("Apply().Lost = %+v; want %+v", result.Lost, tt.wantLost)
			}
			if len(result.Refused) != len(tt.wantRefused) {
				t.Errorf("Apply().Refused = %+v; want one refusal per entry of %v", result.Refused, tt.wantRefused)
			}
			for _, refusal := range result.Refused {
				want, ok := tt.wantRefused[refusal.Entry]
				if !ok || !strings.Contains(refusal.Reason, want) {
					t.Errorf("Apply().Refused entry %q reason = %q; want a refusal containing %q", refusal.Entry, refusal.Reason, want)
				}
			}

			board, err := OpenHub(hub)
			if err != nil {
				t.Fatalf("OpenHub() error = %v; want nil", err)
			}
			tasks, err := board.ListTasksFull()
			if err != nil {
				t.Fatalf("ListTasksFull() error = %v; want nil", err)
			}
			got := make(map[string]Task, len(tasks))
			for _, task := range tasks {
				got[task.Slug] = task
			}
			for slug, wantTitle := range tt.wantEntries {
				task, held := got[slug]
				if wantTitle == "" {
					if held {
						t.Errorf("board holds entry %q; want it absent", slug)
					}
					continue
				}
				if !held || task.Title != wantTitle {
					t.Errorf("board entry %q = %+v (held %v); want title %q", slug, task, held, wantTitle)
				}
			}
			stored := NewStore(dir)
			if err := stored.Load(); err != nil {
				t.Fatalf("Load() error = %v; want nil", err)
			}
			if stored.primeOwner != tt.wantPrime {
				t.Errorf("prime_owner = %q; want %q", stored.primeOwner, tt.wantPrime)
			}
			if got, want := recordJSON(t, stored.holds, len(stored.holds) == 0), recordJSON(t, tt.wantHolds, len(tt.wantHolds) == 0); got != want {
				t.Errorf("holds = %s; want %s", got, want)
			}
			if got, want := recordJSON(t, stored.machines, len(stored.machines) == 0), recordJSON(t, tt.wantMachines, len(tt.wantMachines) == 0); got != want {
				t.Errorf("machines = %s; want %s", got, want)
			}
			if got, want := recordJSON(t, stored.foreign.Entries, len(stored.foreign.Entries) == 0), recordJSON(t, tt.wantForeign, len(tt.wantForeign) == 0); got != want {
				t.Errorf("foreign_waits = %s; want %s", got, want)
			}
			if !tt.wantEmpty {
				readme, err := os.ReadFile(filepath.Join(dir, "README.md"))
				if err != nil {
					t.Fatalf("ReadFile(README.md) = %v; want nil", err)
				}
				wantLine := "Prime owner: none recorded.\n"
				if tt.wantPrime != "" {
					wantLine = "Prime owner: `" + tt.wantPrime + "`.\n"
				}
				if !strings.Contains(string(readme), wantLine) {
					t.Errorf("README.md = %q; want it to contain %q", readme, wantLine)
				}
			}
			if tt.check != nil {
				tt.check(t, dir, got)
			}
		})
	}

	t.Run("RunsReturnsEachEntrysSlugStateAndCreatedStamp", func(t *testing.T) {
		t.Parallel()
		created := time.Date(2026, 10, 12, 9, 30, 0, 0, time.UTC)
		held := replayEntry("a", withStatus("done"))
		held.Created = created
		data := boardJSON(t, []Task{held, replayEntry("b"), replayEntry("c", withStatus("halted · Weave"))})

		got, err := FabricReplay{}.Runs(data)
		if err != nil {
			t.Fatalf("Runs() error = %v; want nil", err)
		}
		want := []fabriclayout.LedgerRun{{Slug: "a", Ended: true, Created: created}, {Slug: "b"}, {Slug: "c", Running: true}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("Runs() = %+v; want %+v", got, want)
		}

		if got, err := (FabricReplay{}).Runs(nil); err != nil || len(got) != 0 {
			t.Errorf("Runs(nil) = %+v, %v; want no runs and no error", got, err)
		}
	})
}

func TestFabricReplay_Ledger(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("Claims", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			path string
			want bool
		}{
			{"Readme", "README.md", true},
			{"ProjectFile", "project-x.md", true},
			{"ProjectFileWithDashedSlug", "project-a-b.md", true},
			{"EmptySlug", "project-.md", false},
			{"SlugWithSlash", "project-a/b.md", false},
			{"ProjectFileInSubdirectory", "dir/project-x.md", false},
			{"NotMarkdown", "project-x.json", false},
			{"EntryStore", "board.json", true},
			{"DesignFile", "design-a.md", true},
			{"RecordFile", "decision-x.md", true},
			{"ViewProjection", "board-data.js", true},
			{"ViewerPage", "board.html", true},
			{"ViewerPageInSubdirectory", "sub/board.html", false},
			{"RecordFileInSubdirectory", "sub/decision-x.md", false},
			{"RecordFileEmptySlug", "decision-.md", false},
			{"RaddleStoreFile", "raddle/x/store.json", true},
			{"RaddleStoreFileOneLevelDeeper", "raddle/x/y/store.json", false},
			{"RaddleStoreDirectory", "raddle/x", false},
			{"RaddleStoreFileOfAnEmptySketch", "raddle//store.json", false},
			{"DossierReport", "dossier/x.md", true},
			{"DossierReportOneLevelDeeper", "dossier/x/y.md", false},
			{"NestedReadme", "dir/README.md", false},
			{"SubdirectoryReadme", "sub/README.md", false},
			{"OtherStore", "heddle.json", false},
			{"NestedNotes", "notes/x.md", false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := (FabricReplay{}).Claims(tt.path); got != tt.want {
					t.Errorf("Claims(%q) = %v; want %v", tt.path, got, tt.want)
				}
			})
		}
	})

	t.Run("CommitRuns", func(t *testing.T) {
		t.Parallel()
		two := boardJSON(t, []Task{replayEntry("a"), replayEntry("b")})
		retitled := boardJSON(t, []Task{replayEntry("a", withTitle("A2")), replayEntry("b")})
		onlyA := boardJSON(t, []Task{replayEntry("a")})
		tests := []struct {
			name          string
			before, after []byte
			paths         []string
			want          []string
		}{
			{"EntryChanged", two, retitled, []string{"board.json"}, []string{"a"}},
			{"EntryAdded", onlyA, two, []string{"board.json"}, []string{"b"}},
			{"EntryRemoved", two, onlyA, []string{"board.json"}, []string{"b"}},
			{"EntryStoreUnchanged", two, two, []string{"board.json"}, []string{}},
			{"DesignFileNamesItsEntry", nil, nil, []string{"design-a.md"}, []string{"a"}},
			{"RecordFileNamesItsEntry", nil, nil, []string{"decision-a.md"}, []string{"a"}},
			{"OverviewFileNamesNone", nil, nil, []string{"README.md", "project-x.md"}, []string{}},
			{"DesignFileAndEntryChange", two, retitled, []string{"board.json", "design-b.md"}, []string{"a", "b"}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got, err := (FabricReplay{}).CommitRuns(tt.before, tt.after, tt.paths)
				if err != nil {
					t.Fatalf("CommitRuns() error = %v; want nil", err)
				}
				if !reflect.DeepEqual(got, tt.want) {
					t.Errorf("CommitRuns() = %v; want %v", got, tt.want)
				}
			})
		}
	})
}

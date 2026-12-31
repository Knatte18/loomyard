// followup_test.go covers the follow-up note a research task's release files:
// which tasks get one, when it leaves the board, and when its run has written it.

package boardengine_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// studyLabels is a valid label set for a research task.
var studyLabels = []string{boardengine.LabelResearch}

// withStudyTypes gives cfg the types a study, its follow-up note and a chore need.
func withStudyTypes(cfg *boardengine.Config) {
	cfg.Types = append(slices.Clone(choreTypes), boardengine.Label{Name: boardengine.LabelResearch}, boardengine.Label{Name: boardengine.UserType})
}

// requireTasks returns every entry of b.
func requireTasks(t *testing.T, b *boardengine.Board) []boardengine.Task {
	t.Helper()
	tasks, err := b.ListTasksFull()
	if err != nil {
		t.Fatalf("ListTasksFull() = %v; want nil", err)
	}
	return tasks
}

func TestAReleasedResearchTaskHasOneFollowupNote(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	now := time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC)

	type write func(b *boardengine.Board) error
	upsert := func(fields map[string]any) write {
		return func(b *boardengine.Board) error {
			_, err := b.UpsertTask(fields)
			return err
		}
	}
	status := func(slug, value string) write {
		return func(b *boardengine.Board) error {
			if value == "" {
				return b.SetStatus(slug, nil)
			}
			return b.SetStatus(slug, &value)
		}
	}
	remove := func(slug string) write {
		return func(b *boardengine.Board) error { return b.RemoveTask(slug) }
	}
	study := func(slug string, more map[string]any) write {
		fields := map[string]any{"slug": slug, "title": "Study", "kind": "task", "labels": studyLabels}
		for key, value := range more {
			fields[key] = value
		}
		return upsert(fields)
	}
	chore := recurringNote("upkeep", boardengine.RecurDaily)
	chore["labels"] = studyLabels
	file := func(b *boardengine.Board) error {
		_, refused, err := b.FileRecurring(now)
		if len(refused) > 0 {
			return refused[0].Err
		}
		return err
	}
	plain, release := study("study", nil), status("study", "")

	tests := []struct {
		name   string
		writes []write
		// want holds the slugs of the notes on the board, and wantFollowup the note the task study names.
		want         []string
		wantFollowup string
	}{
		{"ADraftHasNone", []write{plain}, nil, ""},
		{"AReleaseFilesOne", []write{plain, release}, []string{"study-decisions"}, "study-decisions"},
		{"AReleaseMadeAgainFilesNoSecond", []write{plain, release, release, status("study", "draft"), release}, []string{"study-decisions"}, "study-decisions"},
		{"AChoresFilingFilesOne", []write{upsert(chore), file}, []string{"upkeep", "upkeep-20261214-decisions"}, ""},
		{"LongSlugsSharingTheirCutGetTheirOwn", []write{
			study("measure-timing-per-package-of-ab", nil), study("measure-timing-per-package-of-cd", nil),
			status("measure-timing-per-package-of-ab", ""), status("measure-timing-per-package-of-cd", ""),
		}, []string{"measure-timing-254595-decisions", "measure-timing-e18d8a-decisions"}, ""},
		{"AnOpenUserNoteWaitingOnTheTaskIsTaken", []write{
			plain, upsert(map[string]any{"slug": "settle", "title": "Settle", "labels": []string{boardengine.UserType}, "depends_on": []string{"study"}}), release,
		}, []string{"settle"}, "settle"},
		{"ATakenSlugIsNumbered", []write{
			plain, upsert(map[string]any{"slug": "study-decisions", "title": "Other", "labels": bugLabels}), release,
		}, []string{"study-decisions", "study-decisions-2"}, "study-decisions-2"},
		{"AnIsolatedTaskHasOneThatDoesNotWait", []write{study("study", map[string]any{"isolated": true}), release}, []string{"study-decisions"}, "study-decisions"},
		{"FollowupOffFilesNone", []write{study("study", map[string]any{"followup_off": true}), release}, nil, ""},
		{"FollowupOffWhileQueuedTakesTheNoteBack", []write{plain, release, upsert(map[string]any{"slug": "study", "followup_off": true})}, nil, ""},
		{"AGroundworkStudyHasNone", []write{study("study", map[string]any{"profile": runprofile.GroundworkProfile}), release}, nil, ""},
		{"AnEvaluationHasNone", []write{study("study", map[string]any{"evaluation": true}), release}, nil, ""},
		{"AReviewOfABranchHasNone", []write{study("study", map[string]any{"recipe": "sampler", "origin_branch": "feature/login"}), release}, nil, ""},
		{"ATaskOfAnotherTypeHasNone", []write{study("study", map[string]any{"labels": bugLabels}), release}, nil, ""},
		{"AnAbandonedTaskTakesItsNoteWithIt", []write{plain, release, status("study", boardengine.StatusAbandoned)}, nil, ""},
		{"ARemovedTaskTakesItsNoteWithIt", []write{plain, release, remove("study")}, nil, ""},
		{"ARemovedTaskLeavesAWrittenNote", []write{
			plain, release, upsert(map[string]any{"slug": "study-decisions", "body": "Keep this."}), remove("study"),
		}, []string{"study-decisions"}, ""},
		{"ANoteTheOperatorRemovedStaysAway", []write{plain, release, remove("study-decisions"), status("study", "draft"), release}, nil, "study-decisions"},
		{"ADoneTaskReleasedAgainGetsAnother", []write{
			plain, release, status("study", boardengine.StatusDone), status("study-decisions", boardengine.StatusDone), release,
		}, []string{"study-decisions", "study-decisions-2"}, "study-decisions-2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b, _ := newTestBoard(t, withStudyTypes, func(cfg *boardengine.Config) { cfg.Clock = func() time.Time { return now } })
			for i, write := range tt.writes {
				if err := write(b); err != nil {
					t.Fatalf("write %d = %v; want nil", i, err)
				}
			}
			var notes []string
			followup := ""
			for _, task := range requireTasks(t, b) {
				if task.Kind == boardengine.KindNote {
					notes = append(notes, task.Slug)
				}
				if task.Slug == "study" {
					followup = task.Followup
				}
			}
			if !slices.Equal(notes, tt.want) {
				t.Errorf("notes = %v; want %v", notes, tt.want)
			}
			if followup != tt.wantFollowup {
				t.Errorf("followup of study = %q; want %q", followup, tt.wantFollowup)
			}
		})
	}
}

func TestAFollowupNoteWaitsForItsRunsText(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	b, boardPath := newTestBoard(t, withStudyTypes)
	run := boardengine.New(boardengine.Config{Path: boardPath, Readme: "Home.md", DesignPrefix: "proposal-", SkipGit: true,
		Types:  append(slices.Clone(testTypes), boardengine.Label{Name: boardengine.LabelResearch}, boardengine.Label{Name: boardengine.UserType}),
		Labels: testLabels, StrandName: "ly:survey:loom", HubShortname: "ly"})
	must := func(step string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s = %v; want nil", step, err)
		}
	}
	wantUnfilled := func(step, want string) {
		t.Helper()
		if got := boardengine.UnfilledFollowup(requireTasks(t, b), "survey"); got != want {
			t.Errorf("%s: UnfilledFollowup(survey) = %q; want %q", step, got, want)
		}
	}
	write := func(on *boardengine.Board, body string) error {
		_, err := on.UpsertTask(map[string]any{"slug": "study-decisions", "body": body})
		return err
	}

	_, err := b.UpsertTask(map[string]any{"slug": "area", "title": "Area", "kind": "project", "labels": bugLabels,
		"body": goalBody, "budget": map[string]any{"hours": 10, "runs": 5, "evaluations": 1}})
	must("the project", err)
	_, err = b.UpsertTask(map[string]any{"slug": "study", "title": "How fast is it", "kind": "task", "labels": studyLabels, "project": "area"})
	must("the study", err)
	must("the release", b.SetStatus("study", nil))
	_, err = b.Rename("study", "survey")
	must("the rename", err)
	_, _, err = b.ApproveGoal("area", stopclass.BeamFullAuto)
	must("the approval", err)

	note, found, err := b.GetTask("study-decisions")
	if err != nil || !found {
		t.Fatalf("GetTask(study-decisions) = %v, %v; want the note", found, err)
	}
	if !slices.Equal(note.Labels, []string{boardengine.UserType}) || !slices.Equal(note.DependsOn, []string{"survey"}) || note.Project != "area" ||
		!strings.Contains(note.Body, "How fast is it") || note.GoalNeed != boardengine.GoalNeedCanWait {
		t.Errorf("note = %+v; want a user note in area that waits on survey, names the study and can wait", note)
	}

	must("the start", b.SetRunStatus("survey", boardengine.RunStatus("running", "Darn-Write")))
	wantUnfilled("a started run", "study-decisions")
	must("the operator's text", write(b, "A reminder."))
	wantUnfilled("text of another session", "study-decisions")
	done := boardengine.StatusDone
	if err := run.SetStatus("study-decisions", &done); err == nil || !strings.Contains(err.Error(), "way forward: leave the note open") {
		t.Errorf("the run closing its note = %v; want a refusal that says to leave it open", err)
	}
	_, err = run.UpsertTask(map[string]any{"slug": "study-decisions", "labels": bugLabels})
	if err == nil || !strings.Contains(err.Error(), "way forward: leave the note open") {
		t.Errorf("the run relabelling its note = %v; want a refusal that says to leave it open", err)
	}
	must("the run's text", write(run, "Nothing asks for a decision."))
	wantUnfilled("text of the run", "")

	restart := func() {
		t.Helper()
		must("the run's end", b.SetStatus("survey", nil))
		must("the next start", b.SetRunStatus("survey", boardengine.RunStatus("running", "Darn-Write")))
		wantUnfilled("a new run", "study-decisions")
	}
	restart()
	must("the same text again", write(run, "Nothing asks for a decision."))
	wantUnfilled("the same text from the run", "")
	restart()
	must("the operator's close", b.SetStatus("study-decisions", &done))
	wantUnfilled("a note the operator closed", "")

	abandoned := boardengine.StatusAbandoned
	must("the abandonment", b.SetStatus("survey", &abandoned))
	note, _, err = b.GetTask("study-decisions")
	must("the note", err)
	if len(note.DependsOn) != 0 {
		t.Errorf("depends_on of the written note of an abandoned task = %v; want none", note.DependsOn)
	}
}

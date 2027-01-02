// triageguard_test.go covers the triage strand's board guard under the triage record each test sets.

package boardengine_test

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// triageStrand is the agent name the triage strand writes under in these tests.
// The name carries a slug, as a run agent's name does.
const triageStrand = "ly:some-beam:triage"

// newTriageBoard seeds a new board in a temporary directory.
// It returns a config that writes as the triage strand, and the path of the board.json it seeds.
// The config's triage listing reports record, or no record when record is nil.
// The board holds the project proj, whose order names folded, and the notes and tasks below.
func newTriageBoard(t *testing.T, record *boardengine.TriageRecord) (boardengine.Config, string) {
	t.Helper()
	boardPath := t.TempDir()
	types := append(slices.Clone(testTypes), boardengine.Label{Name: boardengine.LabelFeature}, boardengine.Label{Name: "docs"})
	config := boardengine.Config{Path: boardPath, Readme: "Home.md", DesignPrefix: "proposal-", Types: types, Labels: testLabels, SkipGit: true}
	// No board write sets the outsider mark, so the marked note is in the board file before the writers run.
	seedBoardJSON(t, boardPath, `{"id":0,"slug":"outsider","title":"Issue","kind":"note","labels":["bug"],"issues":[5],"outsider_text":true}`)
	seeder := boardengine.New(config)
	note := func(slug string, extra map[string]any) map[string]any {
		fields := map[string]any{"slug": slug, "title": slug, "kind": "note", "labels": []string{"bug"}}
		maps.Copy(fields, extra)
		return fields
	}
	for _, seed := range []map[string]any{
		{"slug": "proj", "title": "Proj", "kind": "project", "labels": []string{"bug"}},
		note("plain", nil),
		note("kept", nil),
		note("doc-note", map[string]any{"labels": []string{"docs"}}),
		note("urgent", map[string]any{"priority": "high"}),
		note("folded", map[string]any{"issues": []int{7}, "project": "proj"}),
		note("member", map[string]any{"project": "proj"}),
		note("parked-note", map[string]any{"parked": "the operator holds it"}),
		note("skipped", map[string]any{"triage_skip": "waits on a design call"}),
		note("unlisted", nil),
		{"slug": "waiting", "title": "Waiting", "kind": "task", "labels": []string{"bug"}},
		note("dependent", map[string]any{"depends_on": []string{"waiting"}}),
		note("note-dependent", map[string]any{"depends_on": []string{"unlisted"}}),
		{"slug": "made", "title": "Made", "kind": "task", "labels": []string{"bug"}},
		{"slug": "made-feature", "title": "Made feature", "kind": "task", "labels": []string{"feature"}},
		{"slug": "wanted", "title": "Wanted", "kind": "project", "labels": []string{"bug"}, "body": goalBody,
			"budget": map[string]any{"hours": 1, "runs": 1, "evaluations": 1}},
		{"slug": "wanted-feature", "title": "Wanted feature", "kind": "task", "labels": []string{"feature"}, "project": "wanted"},
		note("goal-note", map[string]any{"project": "wanted"}),
		note("needed", map[string]any{"project": "wanted", "goal_need": boardengine.GoalNeedNeeded}),
		note("needed-too", map[string]any{"project": "wanted", "goal_need": boardengine.GoalNeedNeeded}),
		{"slug": "proj-task", "title": "Proj task", "kind": "task", "labels": []string{"bug"}, "project": "proj"},
		{"slug": "proj", "order": []string{"folded"}},
		{"slug": "made-bug", "title": "Made bug", "kind": "task", "labels": []string{"bug"}, "touches": []string{"internal/x"}},
		{"slug": "polish", "title": "Polish", "kind": "task", "labels": []string{"enhancement"}, "touches": []string{"internal/x/y.go"},
			"depends_on": []string{"waiting"}},
		{"slug": "polish-run", "title": "Polish run", "kind": "task", "labels": []string{"enhancement"}, "touches": []string{"internal/x"},
			"status": "running · Darn-Write"},
	} {
		if _, err := seeder.UpsertTask(seed); err != nil {
			t.Fatalf("seed %v: %v", seed["slug"], err)
		}
	}
	if _, _, err := seeder.ApproveGoal("wanted", stopclass.BeamFullAuto); err != nil {
		t.Fatalf("approve the goal of wanted: %v", err)
	}

	config.StrandName = triageStrand
	config.TriageListing = func() (boardengine.TriageRecord, bool, error) {
		if record == nil {
			return boardengine.TriageRecord{}, false, nil
		}
		return *record, true, nil
	}
	return config, filepath.Join(boardPath, "board.json")
}

func TestTriageStrandGuard(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	listed := &boardengine.TriageRecord{Strand: triageStrand,
		Listing: []string{"plain", "kept", "urgent", "folded", "member", "outsider", "parked-note", "skipped", "dependent", "note-dependent",
			"made", "made-bug", "made-feature", "wanted-feature", "vanished", "doc-note", "goal-note", "needed", "needed-too"}}
	releasing := &boardengine.TriageRecord{Strand: triageStrand, Listing: listed.Listing, Releases: true}
	darn := func(slug string, extra map[string]any) map[string]any {
		fields := map[string]any{"slug": slug, "kind": "task", "recipe": "darn", "profile": "light"}
		maps.Copy(fields, extra)
		return fields
	}
	upsert := func(fields map[string]any) func(b *boardengine.Board) error {
		return func(b *boardengine.Board) error {
			_, err := b.UpsertTask(fields)
			return err
		}
	}
	merge := func(remove []string, fields map[string]any) func(b *boardengine.Board) error {
		return func(b *boardengine.Board) error {
			_, _, err := b.MergeTasks(remove, fields, nil)
			return err
		}
	}

	tests := []struct {
		name string
		// nil stands for a record that names the strand and lists some of the seeded notes.
		record *boardengine.TriageRecord
		// noRecord reads as no record standing.
		noRecord bool
		act      func(b *boardengine.Board) error
		// wayForward is a fragment the refusal must hold; empty means the write passes.
		wayForward string
		// want checks the entries a passing write leaves, by slug.
		want func(t *testing.T, entries map[string]boardengine.Task)
	}{
		{name: "MergeIntoADarnTaskInNoProject", act: merge([]string{"plain"}, darn("kept", map[string]any{"body": "edited"})),
			want: func(t *testing.T, entries map[string]boardengine.Task) {
				wantDraftTask(t, entries, "kept", "")
				if _, held := entries["plain"]; held {
					t.Error("the folded note plain is still on the board")
				}
			}},
		{name: "MergeKeepingAPrioritisedNoteFoldingAnOrderedNoteWithIssues",
			act: merge([]string{"folded"}, darn("urgent", map[string]any{"profile": "solid", "priority": ""})),
			want: func(t *testing.T, entries map[string]boardengine.Task) {
				wantDraftTask(t, entries, "urgent", "proj")
				if got := entries["urgent"].Issues; !slices.Equal(got, []int{7}) {
					t.Errorf("urgent issues = %v; want [7]", got)
				}
				if got := entries["proj"].Order; !slices.Equal(got, []string{"urgent"}) {
					t.Errorf("proj order = %v; want [urgent]", got)
				}
			}},
		{name: "MergeTitlingTheBundle", act: merge([]string{"plain"}, darn("kept", map[string]any{"title": "Kept and plain"})),
			want: func(t *testing.T, entries map[string]boardengine.Task) {
				wantDraftTask(t, entries, "kept", "")
				if got := entries["kept"].Title; got != "Kept and plain" {
					t.Errorf("kept title = %q; want %q", got, "Kept and plain")
				}
			}},
		{name: "MotifTaskOfAListedNoteOfAnotherType", act: upsert(darn("doc-note", map[string]any{"recipe": "motif"})),
			want: func(t *testing.T, entries map[string]boardengine.Task) {
				if task := entries["doc-note"]; task.Kind != boardengine.KindTask || task.Recipe != "motif" || task.Status == nil || *task.Status != boardengine.StatusDraft {
					t.Errorf("doc-note = kind %q, recipe %q, status %v; want a draft task of recipe motif", task.Kind, task.Recipe, task.Status)
				}
			}},
		{name: "MotifTaskOfAListedBugNote", act: upsert(darn("kept", map[string]any{"recipe": "motif"})),
			wayForward: "give it recipe darn"},
		{name: "MotifTaskOfARelabelledBugNote", act: upsert(darn("kept", map[string]any{"recipe": "motif", "labels": []string{boardengine.LabelFeature}})),
			wayForward: "give it recipe darn"},
		{name: "MotifTaskFoldingABugNote", act: merge([]string{"plain"}, darn("doc-note", map[string]any{"recipe": "motif"})),
			wayForward: "give it recipe darn"},
		{name: "UpsertWithANullStatusInALiveProject", act: upsert(darn("member", map[string]any{"status": nil, "profile": "speed"})),
			want: func(t *testing.T, entries map[string]boardengine.Task) { wantDraftTask(t, entries, "member", "proj") }},
		{name: "UpsertOntoLeanWithItsQuotes", act: upsert(darn("kept", map[string]any{"profile": "lean", "body": "In a.go, F shall return 1.",
			"touches": []string{"a.go"}, "lean_quotes": []any{map[string]any{"where": "In a.go, F", "what": "shall return 1"}}})),
			want: func(t *testing.T, entries map[string]boardengine.Task) { wantDraftTask(t, entries, "kept", "") }},
		{name: "SkipOfAListedNote", act: upsert(map[string]any{"slug": "kept", "triage_skip": "waits on the operator"}),
			want: func(t *testing.T, entries map[string]boardengine.Task) {
				if got := entries["kept"].TriageSkip; got != "waits on the operator" {
					t.Errorf("kept triage_skip = %q; want %q", got, "waits on the operator")
				}
			}},
		{name: "CanWaitMarkUnderAnApprovedGoal", act: upsert(map[string]any{"slug": "goal-note", "goal_need": boardengine.GoalNeedCanWait}),
			want: func(t *testing.T, entries map[string]boardengine.Task) {
				if got := entries["goal-note"].GoalNeed; got != boardengine.GoalNeedCanWait {
					t.Errorf("goal-note goal_need = %q; want %q", got, boardengine.GoalNeedCanWait)
				}
			}},
		{name: "CanWaitMarkUnderNoGoal", act: upsert(map[string]any{"slug": "kept", "goal_need": boardengine.GoalNeedCanWait}), wayForward: "mark write"},
		{name: "PromoteOfANoteItsGoalNeeds", act: upsert(darn("needed", nil)),
			want: func(t *testing.T, entries map[string]boardengine.Task) { wantDraftTask(t, entries, "needed", "wanted") }},
		{name: "MergeOfNotesTheirGoalNeeds", act: merge([]string{"needed-too"}, darn("needed", nil)),
			want: func(t *testing.T, entries map[string]boardengine.Task) {
				wantDraftTask(t, entries, "needed", "wanted")
				if _, held := entries["needed-too"]; held {
					t.Error("the folded note needed-too is still on the board")
				}
			}},
		{name: "PromoteOfANoteWaitingOnATask", act: upsert(darn("dependent", nil)),
			want: func(t *testing.T, entries map[string]boardengine.Task) {
				wantDraftTask(t, entries, "dependent", "")
				if got := entries["dependent"].DependsOn; !slices.Equal(got, []string{"waiting"}) {
					t.Errorf("dependent depends_on = %v; want [waiting]", got)
				}
			}},
		{name: "MergeCarryingAFoldedNotesWait", act: merge([]string{"dependent"}, darn("kept", map[string]any{"depends_on": []string{"waiting"}})),
			want: func(t *testing.T, entries map[string]boardengine.Task) {
				wantDraftTask(t, entries, "kept", "")
				if got := entries["kept"].DependsOn; !slices.Equal(got, []string{"waiting"}) {
					t.Errorf("kept depends_on = %v; want [waiting]", got)
				}
			}},
		{name: "ReleaseWriteOfATaskItMade", record: releasing,
			act: func(b *boardengine.Board) error {
				if _, err := b.SetDeps("made", []string{"waiting"}); err != nil {
					return err
				}
				return b.SetStatus("made", nil)
			},
			want: func(t *testing.T, entries map[string]boardengine.Task) {
				if task := entries["made"]; task.Status != nil || !slices.Equal(task.DependsOn, []string{"waiting"}) {
					t.Errorf("made = status %v, depends_on %v; want released and waiting on [waiting]", task.Status, task.DependsOn)
				}
			}},
		{name: "AnOverlappingEnhancementMadeToWaitOnABugItMade", record: releasing,
			act: func(b *boardengine.Board) error {
				_, err := b.SetDeps("polish", []string{"waiting", "made-bug"})
				return err
			},
			want: func(t *testing.T, entries map[string]boardengine.Task) {
				if got := entries["polish"].DependsOn; !slices.Equal(got, []string{"waiting", "made-bug"}) {
					t.Errorf("polish depends_on = %v; want [waiting made-bug]", got)
				}
			}},
		{name: "ARunningEnhancementMadeToWaitOnABugItMade", record: releasing, wayForward: "no run holds",
			act: func(b *boardengine.Board) error {
				_, err := b.SetDeps("polish-run", []string{"made-bug"})
				return err
			}},
		{name: "AnEnhancementMadeToWaitOnATaskItDoesNotOverlap", record: releasing, wayForward: "no run holds",
			act: func(b *boardengine.Board) error {
				_, err := b.SetDeps("polish", []string{"waiting", "made"})
				return err
			}},
		{name: "AnEnhancementsOwnWaitDropped", record: releasing, wayForward: "no run holds",
			act: func(b *boardengine.Board) error {
				_, err := b.SetDeps("polish", []string{"made-bug"})
				return err
			}},
		{name: "ReleaseOfAFeatureTaskUnderAnApprovedGoal", record: releasing,
			act: func(b *boardengine.Board) error { return b.SetStatus("wanted-feature", nil) },
			want: func(t *testing.T, entries map[string]boardengine.Task) {
				if task := entries["wanted-feature"]; task.Status != nil {
					t.Errorf("wanted-feature status = %q; want it released", *task.Status)
				}
			}},

		{name: "UnlistedNote", act: upsert(map[string]any{"slug": "unlisted", "body": "edited"}), wayForward: "lym board merge"},
		{name: "BareRemove", act: func(b *boardengine.Board) error { return b.RemoveTask("plain") }, wayForward: "with no task made in the same write"},
		{name: "StatusOtherThanDraft", act: upsert(darn("member", map[string]any{"status": "review"})), wayForward: "leave the status unset"},
		{name: "DependsOnSet", act: upsert(darn("member", map[string]any{"depends_on": []string{"waiting"}})), wayForward: "the depends_on of"},
		{name: "MergeRemovingAnOutsiderNote", act: merge([]string{"outsider"}, darn("kept", nil)), wayForward: "report it `waits`"},
		{name: "ReleaseOfATaskTheWriteDidNotCreate", act: func(b *boardengine.Board) error { return b.SetStatus("waiting", nil) },
			wayForward: "lym board merge"},
		{name: "ProjectRelease", act: func(b *boardengine.Board) error {
			_, _, err := b.SetStatusReleasingProject("proj", nil)
			return err
		}, wayForward: "lym board merge"},
		{name: "TitleOfAGroupOfOne", act: upsert(darn("kept", map[string]any{"title": "Retitled"})), wayForward: "the title of"},
		{name: "ClearedProject", act: upsert(darn("member", map[string]any{"project": ""})), wayForward: "the project of"},
		{name: "RecipeRaddle", act: upsert(darn("kept", map[string]any{"recipe": "raddle"})), wayForward: `recipe "raddle"`},
		{name: "ProfileWide", act: upsert(darn("kept", map[string]any{"profile": "wide"})), wayForward: `profile "wide"`},
		{name: "PromoteOfAnOutsiderNote", act: upsert(darn("outsider", nil)), wayForward: "report it `waits`"},
		{name: "PromoteOfANoteWaitingOnANote", act: upsert(darn("note-dependent", nil)), wayForward: "report it `waits`"},
		{name: "MergeFoldingANoteWaitingOnANote", act: merge([]string{"note-dependent"}, darn("kept", nil)), wayForward: "report it `waits`"},
		{name: "ReleaseWithNoReleaseWriteOpen", act: func(b *boardengine.Board) error { return b.SetStatus("made", nil) },
			wayForward: "for the orch to set its depends_on and release it"},
		{name: "ReleaseOfAFeatureTask", record: releasing, act: func(b *boardengine.Board) error { return b.SetStatus("made-feature", nil) },
			wayForward: "leave it a draft"},
		{name: "ReleaseWriteChangingTheTitle", record: releasing, act: upsert(map[string]any{"slug": "made", "title": "Retitled"}),
			wayForward: "the title of the task"},
		{name: "PromoteOfAParkedNote", act: upsert(darn("parked-note", nil)), wayForward: "report it `waits`"},
		{name: "SkipOverASetReason", act: upsert(map[string]any{"slug": "skipped", "triage_skip": "another reason"}), wayForward: "as it stands"},
		{name: "ListedNoteGone", act: upsert(darn("vanished", map[string]any{"title": "Vanished", "labels": []string{"bug"}})),
			wayForward: "report it `gone`"},
		{name: "RecordGone", noRecord: true, act: upsert(map[string]any{"slug": "kept", "triage_skip": "waits"}), wayForward: "end this strand"},
		{name: "RecordNamesAnotherStrand", record: &boardengine.TriageRecord{Strand: "ly:other-beam:triage", Listing: listed.Listing},
			act: upsert(darn("kept", nil)), wayForward: "end this strand"},
		{name: "RecordMarksTheStrandEnded", record: &boardengine.TriageRecord{Strand: triageStrand, Listing: listed.Listing, Ended: true},
			act: upsert(map[string]any{"slug": "kept", "triage_skip": "waits"}), wayForward: "end this strand"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			record := tt.record
			if record == nil && !tt.noRecord {
				record = listed
			}
			config, boardFile := newTriageBoard(t, record)
			before, err := os.ReadFile(boardFile)
			if err != nil {
				t.Fatalf("read board.json: %v", err)
			}
			b := boardengine.New(config)

			err = tt.act(b)

			if tt.wayForward == "" {
				if err != nil {
					t.Fatalf("write refused: %v", err)
				}
				tasks, err := b.ListTasksFull()
				if err != nil {
					t.Fatalf("ListTasksFull: %v", err)
				}
				entries := make(map[string]boardengine.Task, len(tasks))
				for _, task := range tasks {
					entries[task.Slug] = task
				}
				tt.want(t, entries)
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wayForward) {
				t.Fatalf("write error = %v; want a refusal naming %q", err, tt.wayForward)
			}
			after, err := os.ReadFile(boardFile)
			if err != nil {
				t.Fatalf("read board.json: %v", err)
			}
			if string(after) != string(before) {
				t.Error("board.json changed on a refused write")
			}
		})
	}
}

// wantDraftTask checks that entries holds slug as a draft darn task in project.
func wantDraftTask(t *testing.T, entries map[string]boardengine.Task, slug, project string) {
	t.Helper()
	task, held := entries[slug]
	if !held {
		t.Fatalf("entry %q is not on the board", slug)
	}
	if task.Kind != boardengine.KindTask || task.Recipe != "darn" || task.Project != project {
		t.Errorf("entry %q = kind %q, recipe %q, project %q; want kind task, recipe darn, project %q", slug, task.Kind, task.Recipe, task.Project, project)
	}
	if task.Status == nil || *task.Status != boardengine.StatusDraft {
		t.Errorf("entry %q status = %v; want %q", slug, task.Status, boardengine.StatusDraft)
	}
}

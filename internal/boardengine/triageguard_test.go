// triageguard_test.go covers the triage strand's board guard, driven through the Board facade.
// The triage record is read through Config.TriageListing, which each test answers from a fixed record.

package boardengine_test

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// triageStrand is the agent name the triage strand writes under in these tests.
// It carries a slug, so the task-creation guard reads it as a run agent's.
const triageStrand = "ly:some-beam:triage"

// newTriageBoard seeds a board as the operator and returns a config that writes as the triage strand reading record.
// A nil record reads as no record standing.
// The board holds the project proj, whose order names the listed note folded.
// The listed notes are plain, kept, urgent with priority high, folded with issue 7 in proj, and member in proj.
// So are outsider with outsider text, the parked parked-note, and skipped with a triage skip.
// So is dependent, with depends_on naming the task waiting, and note-dependent, with depends_on naming the note unlisted.
// So are doc-note, labelled docs, and the draft tasks made and made-feature, labelled feature.
// The strand made both of those tasks from notes of its listing.
// The unlisted entries are the note unlisted, the draft task waiting and the draft task proj-task in proj.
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
		{"slug": "proj-task", "title": "Proj task", "kind": "task", "labels": []string{"bug"}, "project": "proj"},
		{"slug": "proj", "order": []string{"folded"}},
	} {
		if _, err := seeder.UpsertTask(seed); err != nil {
			t.Fatalf("seed %v: %v", seed["slug"], err)
		}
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

// TestTriageStrandGuard pins which writes the triage strand may make while its record names it.
// It also pins that the strand makes none after, and that the strand the record names may create a task.
// A passing row reads the entries the write leaves.
// A refused row leaves board.json byte-identical and names its way forward.
func TestTriageStrandGuard(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	listed := &boardengine.TriageRecord{Strand: triageStrand,
		Listing: []string{"plain", "kept", "urgent", "folded", "member", "outsider", "parked-note", "skipped", "dependent", "note-dependent",
			"made", "made-feature", "vanished", "doc-note"}}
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
		// record is the triage record; nil reads the record listing the seeded notes and naming the strand.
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
		{name: "UpsertWithANullStatusInALiveProject", act: upsert(darn("member", map[string]any{"status": nil})),
			want: func(t *testing.T, entries map[string]boardengine.Task) { wantDraftTask(t, entries, "member", "proj") }},
		{name: "SkipOfAListedNote", act: upsert(map[string]any{"slug": "kept", "triage_skip": "waits on the operator"}),
			want: func(t *testing.T, entries map[string]boardengine.Task) {
				if got := entries["kept"].TriageSkip; got != "waits on the operator" {
					t.Errorf("kept triage_skip = %q; want %q", got, "waits on the operator")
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

// wantDraftTask fails t unless entries holds slug as a draft darn task in project.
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

// raddlefile_test.go — the board writes of a raddle run: the one write that files with the raddle store,
// the merge rule over a Sketch's filed parts, and the end of the run's entry.
// A merge that removes a filed part passes only while each decision id of its record stays in a record the merge keeps.

package boardengine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// newRaddleTestBoard returns a board whose vocabulary carries the sketch, bug and enhancement type labels
// and the board label, and the board's directory.
// It judges every other hub listed and reads no other hub's board.
func newRaddleTestBoard(t *testing.T) (*Board, string) {
	t.Helper()
	path := t.TempDir()
	types := []Label{{Name: SketchType}, {Name: DossierType}, {Name: "bug"}, {Name: "enhancement"}}
	listed := func(string) error { return nil }
	return New(Config{Path: path, Readme: "Home.md", DesignPrefix: "proposal-", Types: types, Labels: []Label{{Name: "board"}}, SkipGit: true, ForeignHub: listed}), path
}

// upsertForRaddle upserts fields onto b, failing t on a refusal.
func upsertForRaddle(t *testing.T, b *Board, fields map[string]any) {
	t.Helper()
	if _, err := b.UpsertTask(fields); err != nil {
		t.Fatalf("UpsertTask(%v) error = %v; want nil", fields, err)
	}
}

// entryForRaddle returns the entry slug of b, failing t when it is absent.
func entryForRaddle(t *testing.T, b *Board, slug string) Task {
	t.Helper()
	task, found, err := b.GetTask(slug)
	if err != nil || !found {
		t.Fatalf("GetTask(%q) = %v, %v; want the entry", slug, found, err)
	}
	return task
}

// startRaddleRun makes the Sketch slug, with its record, a raddle run's entry inside project, and returns the entry.
func startRaddleRun(t *testing.T, b *Board, slug, project string) Task {
	t.Helper()
	fields := map[string]any{"slug": slug, "title": "Plan", "kind": "note", "labels": []string{SketchType, "board"}}
	if project != "" {
		fields["project"] = project
	}
	upsertForRaddle(t, b, fields)
	if err := b.StoreDecisionRecord(slug, []byte("sketch record\n")); err != nil {
		t.Fatalf("StoreDecisionRecord() error = %v; want nil", err)
	}
	if _, err := b.PromoteTo(slug, shedrun.RecipeRaddle, "", nil); err != nil {
		t.Fatalf("PromoteTo() error = %v; want nil", err)
	}
	return entryForRaddle(t, b, slug)
}

// raddlePart returns a filed task of recipe arras carrying the bug type label and the board label.
func raddlePart(slug string, dependsOn ...string) RaddleEntry {
	return RaddleEntry{Slug: slug, Title: slug, Kind: KindTask, Labels: []string{"bug", "board"}, Recipe: shedrun.RecipeArras, DependsOn: dependsOn, Body: RaddlePartBodyPrefix("plan") + ".\n\nbody of " + slug, Record: []byte("record of " + slug + "\n")}
}

// raddleProject returns the project a filing of the project or beam shape adds, with the type label enhancement.
func raddleProject(slug string) *RaddleEntry {
	return &RaddleEntry{Slug: slug, Title: slug, Kind: KindProject, Labels: []string{"enhancement", "board"}, Body: RaddleProjectBodyPrefix("plan") + ": body of " + slug + ".\n", Record: []byte("record of " + slug + "\n")}
}

// backdateBoardFile sets board.json's modification time an hour back and returns it, so a later write shows as a newer time.
func backdateBoardFile(t *testing.T, boardPath string) time.Time {
	t.Helper()
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(filepath.Join(boardPath, boardFile), old, old); err != nil {
		t.Fatalf("Chtimes(board.json) = %v; want nil", err)
	}
	return old
}

// boardFileWritten reports whether board.json was written after its modification time was set back to old.
func boardFileWritten(t *testing.T, boardPath string, old time.Time) bool {
	t.Helper()
	info, err := os.Stat(filepath.Join(boardPath, boardFile))
	if err != nil {
		t.Fatalf("Stat(board.json) = %v; want nil", err)
	}
	return !info.ModTime().Equal(old)
}

func TestFileRaddle(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// groupingProject, when set, is a project the Sketch lives in.
		groupingProject string
		projectEntry    *RaddleEntry
		parts           []RaddleEntry
		// wantProjectOf maps each filed slug to the project it belongs to.
		wantProjectOf map[string]string
		wantDependsOn map[string][]string
		// setup, when set, adds entries to the board once the run's entry stands.
		setup func(t *testing.T, b *Board)
		// wantStepsWarning is the steps warning the filing returns, "" for none.
		wantStepsWarning string
		// holdParts files the parts without ReleaseParts.
		holdParts bool
		// wantDraft lists the filed tasks left draft; every other filed task is released.
		wantDraft []string
		// wantDossiers is what every filed entry names as its dossiers.
		wantDossiers []string
	}{
		{
			name: "TapestryShapeFilesOneReleasedTask", parts: []RaddleEntry{raddlePart("plan-t")},
			wantProjectOf: map[string]string{"plan-t": ""},
		},
		{
			name:          "TasksShapeFilesReleasedPartsDropsAGoneDependencyAndKeepsAWaitOnAnotherHub",
			parts:         []RaddleEntry{raddlePart("plan-a"), raddlePart("plan-b", "plan-a", "gone", "plan", "ten:release-v1")},
			wantProjectOf: map[string]string{"plan-a": "", "plan-b": ""},
			wantDependsOn: map[string][]string{"plan-b": {"plan-a", "ten:release-v1"}},
		},
		{
			name:          "TasksShapeMovesOpenDependentsOntoTheSinkPartAndLeavesDoneOnes",
			parts:         []RaddleEntry{raddlePart("plan-a"), raddlePart("plan-b", "plan-a")},
			wantProjectOf: map[string]string{"plan-a": "", "plan-b": ""},
			wantDependsOn: map[string][]string{"waiter": {"other", "plan-b"}, "finished": {"plan"}},
			setup: func(t *testing.T, b *Board) {
				upsertForRaddle(t, b, map[string]any{"slug": "other", "title": "Other", "kind": "task", "labels": []string{"bug"}})
				upsertForRaddle(t, b, map[string]any{"slug": "waiter", "title": "Waiter", "kind": "task", "labels": []string{"bug"}, "depends_on": []string{"other", "plan"}})
				upsertForRaddle(t, b, map[string]any{"slug": "finished", "title": "Finished", "kind": "task", "labels": []string{"bug"}, "depends_on": []string{"plan"}})
				done := StatusDone
				if err := b.SetStatus("finished", &done); err != nil {
					t.Fatalf("SetStatus() error = %v; want nil", err)
				}
			},
		},
		{
			name:          "ProjectShapeFilesTheProjectAndReleasedParts",
			projectEntry:  raddleProject("plan-proj"),
			parts:         []RaddleEntry{raddlePart("plan-a"), raddlePart("plan-b")},
			wantProjectOf: map[string]string{"plan-proj": "", "plan-a": "plan-proj", "plan-b": "plan-proj"},
		},
		{
			name:          "EveryFiledEntryNamesTheDossierOfTheRunsEntry",
			projectEntry:  raddleProject("plan-proj"),
			parts:         []RaddleEntry{raddlePart("plan-a")},
			wantProjectOf: map[string]string{"plan-proj": "", "plan-a": "plan-proj"},
			setup: func(t *testing.T, b *Board) {
				upsertForRaddle(t, b, map[string]any{"slug": "study", "title": "Study", "kind": "note", "labels": []string{DossierType}, "body": "Report."})
				upsertForRaddle(t, b, map[string]any{"slug": "plan", "dossiers": []string{"study"}})
			},
			wantDossiers: []string{"study"},
		},
		{
			name:          "AFilingWithoutReleasePartsFilesThePartsDraft",
			projectEntry:  raddleProject("plan-proj"),
			parts:         []RaddleEntry{raddlePart("plan-a"), raddlePart("plan-b", "plan-a")},
			wantProjectOf: map[string]string{"plan-proj": "", "plan-a": "plan-proj", "plan-b": "plan-proj"},
			holdParts:     true,
			wantDraft:     []string{"plan-a", "plan-b"},
		},
		{
			name:            "APartUnderAParkedProjectStaysDraft",
			groupingProject: "grouping",
			parts:           []RaddleEntry{raddlePart("plan-a")},
			wantProjectOf:   map[string]string{"plan-a": "grouping"},
			setup: func(t *testing.T, b *Board) {
				upsertForRaddle(t, b, map[string]any{"slug": "grouping", "parked": "waits for the release"})
			},
			wantDraft: []string{"plan-a"},
		},
		{
			name:            "SketchInAGroupingProjectFilesTasksInThatProject",
			groupingProject: "grouping",
			parts:           []RaddleEntry{raddlePart("plan-a")},
			wantProjectOf:   map[string]string{"plan-a": "grouping"},
		},
		{
			name:            "SketchInAGroupingProjectFilesTheNewProjectInThatProject",
			groupingProject: "grouping",
			projectEntry:    raddleProject("plan-proj"),
			parts:           []RaddleEntry{raddlePart("plan-a")},
			wantProjectOf:   map[string]string{"plan-proj": "grouping", "plan-a": "plan-proj"},
		},
		{
			name: "APartWhoseBodyNamesARefusedStepWarns",
			parts: []RaddleEntry{func() RaddleEntry {
				part := raddlePart("plan-s")
				part.Body += "\n\nClone a sandbox hub for the trial."
				return part
			}()},
			wantProjectOf: map[string]string{"plan-s": ""},
			wantStepsWarning: `the body of task "plan-s" names cloning a hub, which a run's session is refused, ` +
				"except that it may write the hub-wide config, bar creel.yaml, and create tasks of a hub its own hub lists in creel.sandbox_hubs; " +
				"if its run is meant to take a refused step, move it into the steps the operator or the hub orch takes before the run starts",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b, boardPath := newRaddleTestBoard(t)
			if tt.groupingProject != "" {
				upsertForRaddle(t, b, map[string]any{"slug": tt.groupingProject, "title": "Grouping", "kind": "project", "labels": []string{"bug"}})
			}
			run := startRaddleRun(t, b, "plan", tt.groupingProject)
			if tt.setup != nil {
				tt.setup(t, b)
			}
			checks := 0
			filing := RaddleFiling{
				Sketch: "plan", Created: run.Created, Project: tt.groupingProject, Hash: "hash-1", RunEntry: "plan",
				ProjectEntry: tt.projectEntry, Parts: tt.parts,
				Proposal: []byte("proposal\n"), ColdProposal: []byte("cold\n"), SketchRecord: []byte("sketch record\n"),
				Check:        func([]Task, RaddleStore) error { checks++; return nil },
				ReleaseParts: !tt.holdParts,
			}

			stepsWarning, err := b.FileRaddle(filing)
			if err != nil {
				t.Fatalf("FileRaddle() error = %v; want nil", err)
			}
			if stepsWarning != tt.wantStepsWarning {
				t.Errorf("FileRaddle() steps warning = %q; want %q", stepsWarning, tt.wantStepsWarning)
			}

			var wantFiled []string
			for slug, wantProject := range tt.wantProjectOf {
				wantFiled = append(wantFiled, slug)
				entry := entryForRaddle(t, b, slug)
				if entry.Project != wantProject || !entry.Discussed {
					t.Errorf("entry %q project, discussed = %q, %t; want %q, true", slug, entry.Project, entry.Discussed, wantProject)
				}
				if !slices.Equal(entry.Dossiers, tt.wantDossiers) {
					t.Errorf("entry %q dossiers = %v; want %v", slug, entry.Dossiers, tt.wantDossiers)
				}
				wantRecipe := shedrun.RecipeArras
				if tt.projectEntry != nil && slug == tt.projectEntry.Slug {
					wantRecipe = ""
				}
				if entry.Recipe != wantRecipe {
					t.Errorf("entry %q recipe = %q; want %q: a filed part keeps its recipe and a project has none", slug, entry.Recipe, wantRecipe)
				}
				if record, held, err := b.DecisionRecord(slug); err != nil || !held || string(record) != "record of "+slug+"\n" {
					t.Errorf("DecisionRecord(%q) = %q, %t, %v; want the filed record", slug, record, held, err)
				}
				if entry.RecordBodySHA256 != sha256Hex(entry.Body) {
					t.Errorf("entry %q record_body_sha256 = %q; want %q, the digest of its body", slug, entry.RecordBodySHA256, sha256Hex(entry.Body))
				}
				if slices.Contains(entry.Labels, SketchType) {
					t.Errorf("entry %q labels = %v; want no sketch label", slug, entry.Labels)
				}
				if entry.Kind == KindProject && !slices.Contains(entry.Labels, "enhancement") {
					t.Errorf("project %q labels = %v; want the proposal's type label enhancement", slug, entry.Labels)
				}
				switch {
				case entry.Kind != KindTask:
				case slices.Contains(tt.wantDraft, slug):
					if !isDraft(entry) || !entry.Released.IsZero() {
						t.Errorf("entry %q status, released = %v, %v; want draft and no release stamp", slug, entry.Status, entry.Released)
					}
				case !IsEmptyStatus(entry.Status) || entry.Released.IsZero():
					t.Errorf("entry %q status, released = %v, %v; want released, with no status and a release stamp", slug, entry.Status, entry.Released)
				}
			}
			for slug, wantDeps := range tt.wantDependsOn {
				if got := entryForRaddle(t, b, slug).DependsOn; !slices.Equal(got, wantDeps) {
					t.Errorf("entry %q depends_on = %v; want %v", slug, got, wantDeps)
				}
			}
			if got := entryForRaddle(t, b, "plan"); got.Status != run.Status {
				t.Errorf("run entry status = %v; want it left as it was, open", got.Status)
			}

			store, err := ReadRaddleStore(boardPath)
			if err != nil {
				t.Fatalf("ReadRaddleStore() error = %v; want nil", err)
			}
			held, isHeld := store.Holds("plan")
			if !isHeld || held.Hash != "hash-1" || !held.Created.Equal(run.Created) || len(held.Filed) != len(wantFiled) {
				t.Errorf("store entry = %+v, held %t; want hash-1, the Sketch's created stamp and %d filed slugs", held, isHeld, len(wantFiled))
			}
			for _, slug := range wantFiled {
				if !slices.Contains(held.Filed, slug) {
					t.Errorf("store filed = %v; want it to hold %q", held.Filed, slug)
				}
			}
			wantProject := ""
			if tt.projectEntry != nil {
				wantProject = tt.projectEntry.Slug
			}
			if held.Project != wantProject {
				t.Errorf("store project = %q; want %q", held.Project, wantProject)
			}
			for name, want := range map[string]string{raddleProposalFileName: "proposal\n", raddleColdProposalFileName: "cold\n", raddleRecordFileName: "sketch record\n"} {
				if got, err := os.ReadFile(filepath.Join(RaddleStoreDir(boardPath, "plan"), name)); err != nil || string(got) != want {
					t.Errorf("store file %s = %q, %v; want %q", name, got, err, want)
				}
			}

			old := backdateBoardFile(t, boardPath)
			if _, err := b.FileRaddle(filing); err != nil {
				t.Fatalf("second FileRaddle() error = %v; want nil", err)
			}
			if boardFileWritten(t, boardPath, old) || checks != 1 {
				t.Errorf("second FileRaddle with the same hash wrote board.json = %t, ran the check %d times in all; want no write and the one check of the first call", boardFileWritten(t, boardPath, old), checks)
			}
		})
	}

	t.Run("ARetryAfterALostStoreWriteWritesTheStoreWithoutTheCheck", func(t *testing.T) {
		t.Parallel()
		b, boardPath := newRaddleTestBoard(t)
		run := startRaddleRun(t, b, "plan", "")
		checks := 0
		filing := RaddleFiling{
			Sketch: "plan", Created: run.Created, Hash: "hash-1", RunEntry: "plan", Parts: []RaddleEntry{raddlePart("plan-a")},
			Proposal: []byte("proposal\n"), ColdProposal: []byte("cold\n"), SketchRecord: []byte("sketch record\n"),
			Check: func([]Task, RaddleStore) error {
				checks++
				if checks > 1 {
					return errors.New("the filed slug counts as taken")
				}
				return nil
			},
		}
		if _, err := b.FileRaddle(filing); err != nil {
			t.Fatalf("FileRaddle() error = %v; want nil", err)
		}
		// Removing the store directory leaves what a crash between the board save and the store write leaves:
		// filed entries and no done marker.
		if err := os.RemoveAll(RaddleStoreDir(boardPath, "plan")); err != nil {
			t.Fatalf("RemoveAll(store directory) = %v; want nil", err)
		}

		if _, err := b.FileRaddle(filing); err != nil {
			t.Fatalf("retried FileRaddle() error = %v; want nil", err)
		}

		if checks != 1 {
			t.Errorf("check ran %d times in all; want the one of the first call", checks)
		}
		store, err := ReadRaddleStore(boardPath)
		if err != nil {
			t.Fatalf("ReadRaddleStore() error = %v; want nil", err)
		}
		held, isHeld := store.Holds("plan")
		if !isHeld || held.Hash != "hash-1" || !slices.Equal(held.Filed, []string{"plan-a"}) {
			t.Errorf("store entry = %+v, held %t; want hash-1 filing plan-a, the done marker the retry wrote", held, isHeld)
		}
		if entry := entryForRaddle(t, b, "plan-a"); !entry.Discussed {
			t.Errorf("entry plan-a discussed = false; want the filed entry kept")
		}
	})

	t.Run("ADifferentHashOrCreatedStampIsNotTheDoneMarker", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name         string
			hash         string
			createdShift time.Duration
		}{
			{"Hash", "hash-2", 0},
			{"CreatedStamp", "hash-1", time.Hour},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				b, boardPath := newRaddleTestBoard(t)
				run := startRaddleRun(t, b, "plan", "")
				filing := RaddleFiling{
					Sketch: "plan", Created: run.Created, Hash: "hash-1", RunEntry: "plan", Parts: []RaddleEntry{raddlePart("plan-a")},
					Proposal: []byte("proposal\n"), ColdProposal: []byte("cold\n"), SketchRecord: []byte("sketch record\n"),
				}
				if _, err := b.FileRaddle(filing); err != nil {
					t.Fatalf("FileRaddle() error = %v; want nil", err)
				}

				filing.Hash, filing.Created = tt.hash, run.Created.Add(tt.createdShift)
				if _, err := b.FileRaddle(filing); err != nil {
					t.Fatalf("second FileRaddle() error = %v; want nil", err)
				}

				store, err := ReadRaddleStore(boardPath)
				if err != nil {
					t.Fatalf("ReadRaddleStore() error = %v; want nil", err)
				}
				held, isHeld := store.Holds("plan")
				if !isHeld || held.Hash != tt.hash || !held.Created.Equal(filing.Created) {
					t.Errorf("store entry = %+v, held %t; want the second filing's hash %q and created stamp, since it is no done marker", held, isHeld, tt.hash)
				}
			})
		}
	})

	t.Run("CheckRefusalWritesNothingAndMatchesErrRaddleRecheck", func(t *testing.T) {
		t.Parallel()
		b, boardPath := newRaddleTestBoard(t)
		run := startRaddleRun(t, b, "plan", "")
		filing := RaddleFiling{
			Sketch: "plan", Created: run.Created, Hash: "hash-1", RunEntry: "plan", Parts: []RaddleEntry{raddlePart("plan-a")},
			Proposal: []byte("proposal\n"), SketchRecord: []byte("sketch record\n"),
			Check: func([]Task, RaddleStore) error { return errors.New("another entry took the slug") },
		}

		_, err := b.FileRaddle(filing)
		if !errors.Is(err, ErrRaddleRecheck) {
			t.Fatalf("FileRaddle() error = %v; want it to match ErrRaddleRecheck", err)
		}
		if _, found, _ := b.GetTask("plan-a"); found {
			t.Errorf("a refused filing left the entry plan-a on the board")
		}
		if _, err := os.Stat(RaddleStoreDir(boardPath, "plan")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Stat(store directory) error = %v; want it absent", err)
		}
		if _, err := os.Stat(filepath.Join(boardPath, DecisionFileName("plan-a"))); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Stat(decision record of plan-a) error = %v; want it absent", err)
		}
	})

	t.Run("ARepointTheBoardRefusesFilesNothing", func(t *testing.T) {
		t.Parallel()
		b, boardPath := newRaddleTestBoard(t)
		run := startRaddleRun(t, b, "plan", "")
		upsertForRaddle(t, b, map[string]any{"slug": "waiter", "title": "Waiter", "kind": "task", "labels": []string{"bug"}, "depends_on": []string{"plan"}, "status": RunStatus("running", "Weave")})
		filing := RaddleFiling{
			Sketch: "plan", Created: run.Created, Hash: "hash-1", RunEntry: "plan", Parts: []RaddleEntry{raddlePart("plan-a")},
			Proposal: []byte("proposal\n"), ColdProposal: []byte("cold\n"), SketchRecord: []byte("sketch record\n"),
		}

		_, err := b.FileRaddle(filing)

		if !errors.Is(err, ErrRaddleRepointRefused) || !errors.Is(err, ErrRunLocked) || !strings.Contains(err.Error(), `"waiter"`) {
			t.Fatalf("FileRaddle() error = %v; want the run lock refusal of waiter wrapped in ErrRaddleRepointRefused", err)
		}
		if _, found, _ := b.GetTask("plan-a"); found {
			t.Errorf("a refused filing left the entry plan-a on the board")
		}
		if _, err := os.Stat(filepath.Join(boardPath, DecisionFileName("plan-a"))); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Stat(decision record of plan-a) error = %v; want it absent", err)
		}
	})

	t.Run("ReleaseRaddlePartsReleasesTheDraftsUnderNoPark", func(t *testing.T) {
		t.Parallel()
		b, boardPath := newRaddleTestBoard(t)
		run := startRaddleRun(t, b, "plan", "")
		filing := RaddleFiling{
			Sketch: "plan", Created: run.Created, Hash: "hash-1", RunEntry: "plan",
			Parts:    []RaddleEntry{raddlePart("plan-a"), raddlePart("plan-b", "plan-a"), raddlePart("plan-c")},
			Proposal: []byte("proposal\n"), ColdProposal: []byte("cold\n"), SketchRecord: []byte("sketch record\n"),
		}
		if _, err := b.FileRaddle(filing); err != nil {
			t.Fatalf("FileRaddle() error = %v; want nil", err)
		}
		upsertForRaddle(t, b, map[string]any{"slug": "plan-c", "parked": "waits for the release"})

		if err := b.ReleaseRaddleParts([]string{"plan-a", "plan-b", "plan-c", "gone"}); err != nil {
			t.Fatalf("ReleaseRaddleParts() error = %v; want nil", err)
		}

		for _, slug := range []string{"plan-a", "plan-b"} {
			if entry := entryForRaddle(t, b, slug); !IsEmptyStatus(entry.Status) || entry.Released.IsZero() {
				t.Errorf("entry %q status, released = %v, %v; want released, with no status and a release stamp", slug, entry.Status, entry.Released)
			}
		}
		if entry := entryForRaddle(t, b, "plan-c"); !isDraft(entry) {
			t.Errorf("entry plan-c status = %v; want draft, since it is parked", entry.Status)
		}

		old := backdateBoardFile(t, boardPath)
		if err := b.ReleaseRaddleParts([]string{"plan-a", "plan-b", "plan-c"}); err != nil {
			t.Fatalf("second ReleaseRaddleParts() error = %v; want nil", err)
		}
		if boardFileWritten(t, boardPath, old) {
			t.Errorf("second ReleaseRaddleParts wrote board.json; want no write, since nothing is left to release")
		}
	})

	t.Run("LiftingAParkReleasesTheRaddleFiledDraftsItHeld", func(t *testing.T) {
		t.Parallel()
		b, _ := newRaddleTestBoard(t)
		upsertForRaddle(t, b, map[string]any{"slug": "grouping", "title": "Grouping", "kind": "project", "labels": []string{"bug"}})
		run := startRaddleRun(t, b, "plan", "grouping")
		upsertForRaddle(t, b, map[string]any{"slug": "grouping", "parked": "waits for the release"})
		upsertForRaddle(t, b, map[string]any{"slug": "hand-draft", "title": "Hand draft", "kind": "task", "labels": []string{"bug"}, "project": "grouping"})
		filing := RaddleFiling{
			Sketch: "plan", Created: run.Created, Project: "grouping", Hash: "hash-1", RunEntry: "plan",
			Parts:    []RaddleEntry{raddlePart("plan-a"), raddlePart("plan-b")},
			Proposal: []byte("proposal\n"), ColdProposal: []byte("cold\n"), SketchRecord: []byte("sketch record\n"),
			ReleaseParts: true,
		}
		if _, err := b.FileRaddle(filing); err != nil {
			t.Fatalf("FileRaddle() error = %v; want nil", err)
		}
		upsertForRaddle(t, b, map[string]any{"slug": "plan-b", "parked": "waits on its own"})

		upsertForRaddle(t, b, map[string]any{"slug": "grouping", "parked": ""})

		if entry := entryForRaddle(t, b, "plan-a"); !IsEmptyStatus(entry.Status) || entry.Released.IsZero() {
			t.Errorf("entry plan-a status, released = %v, %v; want released, with no status and a release stamp", entry.Status, entry.Released)
		}
		if entry := entryForRaddle(t, b, "plan-b"); !isDraft(entry) {
			t.Errorf("entry plan-b status = %v; want draft, since its own park still holds", entry.Status)
		}
		if entry := entryForRaddle(t, b, "hand-draft"); !isDraft(entry) {
			t.Errorf("entry hand-draft status = %v; want draft, since the raddle store does not list it", entry.Status)
		}

		draft := StatusDraft
		if err := b.SetStatus("plan-a", &draft); err != nil {
			t.Fatalf("SetStatus() error = %v; want nil", err)
		}
		upsertForRaddle(t, b, map[string]any{"slug": "plan-a", "parked": "waits again"})
		upsertForRaddle(t, b, map[string]any{"slug": "plan-a", "parked": ""})

		if entry := entryForRaddle(t, b, "plan-a"); !isDraft(entry) {
			t.Errorf("entry plan-a status = %v; want draft, since it was released before and set back by hand", entry.Status)
		}
	})

	t.Run("LiftingAParkHoldsABeamShapesPartsUntilTheProjectIsABeam", func(t *testing.T) {
		t.Parallel()
		b, _ := newRaddleTestBoard(t)
		upsertForRaddle(t, b, map[string]any{"slug": "grouping", "title": "Grouping", "kind": "project", "labels": []string{"bug"}})
		run := startRaddleRun(t, b, "plan", "grouping")
		upsertForRaddle(t, b, map[string]any{"slug": "grouping", "parked": "waits for the release"})
		filing := RaddleFiling{
			Sketch: "plan", Created: run.Created, Project: "grouping", Hash: "hash-1", RunEntry: "plan",
			ProjectEntry: raddleProject("plan-proj"), Parts: []RaddleEntry{raddlePart("plan-a")},
			Proposal: []byte("proposal\n"), ColdProposal: []byte("cold\n"), SketchRecord: []byte("sketch record\n"),
		}
		if _, err := b.FileRaddle(filing); err != nil {
			t.Fatalf("FileRaddle() error = %v; want nil", err)
		}

		upsertForRaddle(t, b, map[string]any{"slug": "grouping", "parked": ""})

		if entry := entryForRaddle(t, b, "plan-a"); !isDraft(entry) {
			t.Errorf("entry plan-a status = %v; want draft, since its beam is not made yet", entry.Status)
		}

		// The beam is made, and its release of the parts skips the one parked by then.
		if _, _, err := b.boardCriticalSection(func(store *Store) (any, error) {
			i, _ := store.index("plan-proj")
			store.tasks[i].Beam = true
			return nil, nil
		}, nil); err != nil {
			t.Fatalf("mark plan-proj a beam: error = %v; want nil", err)
		}
		upsertForRaddle(t, b, map[string]any{"slug": "plan-a", "parked": "waits on its own"})
		if err := b.ReleaseRaddleParts([]string{"plan-a"}); err != nil {
			t.Fatalf("ReleaseRaddleParts() error = %v; want nil", err)
		}
		upsertForRaddle(t, b, map[string]any{"slug": "plan-a", "parked": ""})

		if entry := entryForRaddle(t, b, "plan-a"); !IsEmptyStatus(entry.Status) || entry.Released.IsZero() {
			t.Errorf("entry plan-a status, released = %v, %v; want released, since its beam exists", entry.Status, entry.Released)
		}
	})

	t.Run("ARepointOntoASinkTheBoardDoesNotHoldIsRefusedNamingTheEntry", func(t *testing.T) {
		t.Parallel()
		store := NewStore("")
		store.tasks = []Task{
			{Slug: "plan", Title: "Plan", Kind: KindTask, Labels: []string{"bug"}},
			{Slug: "waiter", Title: "Waiter", Kind: KindTask, Labels: []string{"bug"}, DependsOn: []string{"plan"}},
		}

		err := repointDependents(store, "plan", []string{"gone"})

		if !errors.Is(err, ErrRaddleRepointRefused) || !strings.Contains(err.Error(), `"waiter"`) {
			t.Errorf("repointDependents() error = %v; want the board's refusal of waiter wrapped in ErrRaddleRepointRefused", err)
		}
		if got := store.tasks[1].DependsOn; !slices.Equal(got, []string{"plan"}) {
			t.Errorf("waiter depends_on = %v; want [plan], left as it was", got)
		}
	})

	t.Run("AnOpenRaddleTaskDropsItsWaitOnTheRunEntryInsteadOfTakingTheParts", func(t *testing.T) {
		t.Parallel()
		store := NewStore("")
		store.tasks = []Task{
			{Slug: "plan", Title: "Plan", Kind: KindTask, Labels: []string{"bug"}},
			{Slug: "other", Title: "Other", Kind: KindTask, Labels: []string{"bug"}},
			{Slug: "plan-a", Title: "Plan A", Kind: KindTask, Labels: []string{"bug"}},
			{Slug: "splitter", Title: "Splitter", Kind: KindTask, Labels: []string{"bug"}, Recipe: shedrun.RecipeRaddle, DependsOn: []string{"plan", "other"}},
			{Slug: "waiter", Title: "Waiter", Kind: KindTask, Labels: []string{"bug"}, DependsOn: []string{"plan"}},
		}

		if err := repointDependents(store, "plan", []string{"plan-a"}); err != nil {
			t.Fatalf("repointDependents() error = %v; want nil", err)
		}

		if got := store.tasks[3].DependsOn; !slices.Equal(got, []string{"other"}) {
			t.Errorf("splitter depends_on = %v; want [other], the run entry dropped and no part added", got)
		}
		if got := store.tasks[4].DependsOn; !slices.Equal(got, []string{"plan-a"}) {
			t.Errorf("waiter depends_on = %v; want [plan-a], the run entry moved onto the sink part", got)
		}
	})
}

func TestMergeKeepsFiledDecisionIDs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	record := func(ids ...string) []byte {
		text := "## Decisions\n"
		for _, id := range ids {
			text += "\n### " + id + " — Call\n\nThe call.\n"
		}
		return []byte(text)
	}
	part := func(slug string, ids ...string) RaddleEntry {
		filed := raddlePart(slug)
		filed.Record = record(ids...)
		return filed
	}

	tests := []struct {
		name  string
		parts []RaddleEntry
		// setup, when set, writes the board once the parts are filed.
		setup       func(t *testing.T, b *Board)
		removeSlugs []string
		// wantLost is the decision id the refusal names, empty when the merge passes.
		wantLost string
	}{
		{name: "KeptRecordLacksTheRemovedPartsDecision", parts: []RaddleEntry{part("plan-a", "D1"), part("plan-b", "D2")}, removeSlugs: []string{"plan-b"}, wantLost: "D2"},
		{name: "AnotherFiledPartHoldsTheRemovedDecision", parts: []RaddleEntry{part("plan-a", "D1"), part("plan-b", "D2"), part("plan-c", "D2")}, removeSlugs: []string{"plan-b"}},
		{name: "SiblingRemovedInTheSameMergeHoldsNothing", parts: []RaddleEntry{part("plan-a", "D1"), part("plan-b", "D2"), part("plan-c", "D2")}, removeSlugs: []string{"plan-b", "plan-c"}, wantLost: "D2"},
		{
			name: "KeptRecordStoredWithTheRemovedDecision", parts: []RaddleEntry{part("plan-a", "D1"), part("plan-b", "D2")}, removeSlugs: []string{"plan-b"},
			setup: func(t *testing.T, b *Board) {
				if err := b.StoreDecisionRecord("plan-a", record("D1", "D2")); err != nil {
					t.Fatalf("StoreDecisionRecord() error = %v; want nil", err)
				}
			},
		},
		{
			name: "AnEntryNoSketchFiledMerges", parts: []RaddleEntry{part("plan-a", "D1")}, removeSlugs: []string{"loose"},
			setup: func(t *testing.T, b *Board) {
				upsertForRaddle(t, b, map[string]any{"slug": "loose", "title": "Loose", "kind": "task", "labels": []string{"bug"}})
				if err := b.StoreDecisionRecord("loose", record("D7")); err != nil {
					t.Fatalf("StoreDecisionRecord() error = %v; want nil", err)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b, _ := newRaddleTestBoard(t)
			run := startRaddleRun(t, b, "plan", "")
			filing := RaddleFiling{
				Sketch: "plan", Created: run.Created, Hash: "hash-1", RunEntry: "plan", Parts: tt.parts,
				Proposal: []byte("proposal\n"), ColdProposal: []byte("cold\n"), SketchRecord: []byte("sketch record\n"),
				Check: func([]Task, RaddleStore) error { return nil },
			}
			if _, err := b.FileRaddle(filing); err != nil {
				t.Fatalf("FileRaddle() error = %v; want nil", err)
			}
			if tt.setup != nil {
				tt.setup(t, b)
			}

			_, _, err := b.MergeTasks(tt.removeSlugs, map[string]any{"slug": "plan-a"}, nil)

			if tt.wantLost == "" {
				if err != nil {
					t.Errorf("MergeTasks(%v into plan-a) error = %v; want nil", tt.removeSlugs, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "holds its "+tt.wantLost+";") || !strings.Contains(err.Error(), "--record-file") {
				t.Errorf("MergeTasks(%v into plan-a) error = %v; want a refusal naming %s and the record upsert", tt.removeSlugs, err, tt.wantLost)
			}
			if _, found, _ := b.GetTask(tt.removeSlugs[0]); !found {
				t.Errorf("GetTask(%q) found = false after a refused merge; want the entry kept", tt.removeSlugs[0])
			}
		})
	}
}

func TestHoldsRaddleFiling(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	b, _ := newRaddleTestBoard(t)
	run := startRaddleRun(t, b, "plan", "")
	filing := RaddleFiling{
		Sketch: "plan", Created: run.Created, Hash: "hash-1", RunEntry: "plan", ProjectEntry: raddleProject("plan-proj"),
		Parts:    []RaddleEntry{raddlePart("plan-a")},
		Proposal: []byte("proposal\n"), ColdProposal: []byte("cold\n"), SketchRecord: []byte("sketch record\n"),
	}
	if _, err := b.FileRaddle(filing); err != nil {
		t.Fatalf("FileRaddle() error = %v; want nil", err)
	}

	tests := []struct {
		name   string
		sketch string
		slugs  []string
		want   bool
	}{
		{"EveryFiledEntry", "plan", []string{"plan-proj", "plan-a"}, true},
		{"AnEntryNotOnTheBoard", "plan", []string{"plan-a", "gone"}, false},
		{"AnotherSketch", "other", []string{"plan-a"}, false},
		{"TheRunsOwnEntry", "plan", []string{"plan"}, false},
		{"NoSlug", "plan", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := b.HoldsRaddleFiling(tt.sketch, tt.slugs)
			if err != nil || got != tt.want {
				t.Errorf("HoldsRaddleFiling(%q, %v) = %t, %v; want %t, nil", tt.sketch, tt.slugs, got, err, tt.want)
			}
		})
	}
}

func TestEndRaddleEntry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("OpenEntryEnds", func(t *testing.T) {
		t.Parallel()
		b, boardPath := newRaddleTestBoard(t)
		upsertForRaddle(t, b, map[string]any{"slug": "run", "title": "Run", "kind": "task", "labels": []string{"bug"}})
		old := backdateBoardFile(t, boardPath)

		if err := b.EndRaddleEntry("run"); err != nil {
			t.Fatalf("EndRaddleEntry() error = %v; want nil", err)
		}

		entry := entryForRaddle(t, b, "run")
		if entry.Status == nil || *entry.Status != StatusDone {
			t.Errorf("entry status = %v; want done", entry.Status)
		}
		if !boardFileWritten(t, boardPath, old) {
			t.Errorf("EndRaddleEntry did not write board.json; want one write")
		}
	})

	t.Run("AbsentAndDoneEntriesWriteNothing", func(t *testing.T) {
		t.Parallel()
		b, boardPath := newRaddleTestBoard(t)
		upsertForRaddle(t, b, map[string]any{"slug": "landed", "title": "Landed", "kind": "task", "labels": []string{"bug"}})
		done := StatusDone
		if err := b.SetStatus("landed", &done); err != nil {
			t.Fatalf("SetStatus() error = %v; want nil", err)
		}
		old := backdateBoardFile(t, boardPath)

		for _, slug := range []string{"absent", "landed"} {
			if err := b.EndRaddleEntry(slug); err != nil {
				t.Errorf("EndRaddleEntry(%q) error = %v; want nil", slug, err)
			}
		}

		if boardFileWritten(t, boardPath, old) {
			t.Errorf("EndRaddleEntry of an absent or a done entry wrote board.json; want no write")
		}
	})
}

// parentbeam_test.go covers ParentBeam over a list of entries.
// It also covers the parent_beam that a Board's list and ParentBeamOf carry.

package boardengine_test

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestParentBeam pins the beam an entry resolves to over a plain list.
// It also pins the parent_beam that a Board's list and ParentBeamOf carry from the Config.ParentOf seam.
func TestParentBeam(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	done := "done"
	entry := func(slug, kind, project string, beam bool, status *string) boardengine.Task {
		return boardengine.Task{Slug: slug, Kind: kind, Project: project, Beam: beam, Status: status}
	}
	tests := []struct {
		name  string
		tasks []boardengine.Task
		slug  string
		want  string
	}{
		{"NoProjectIsThePrime", []boardengine.Task{entry("a", boardengine.KindTask, "", false, nil)}, "a", ""},
		{"AMemberOfABeamReturnsTheBeam", []boardengine.Task{
			entry("beam", boardengine.KindProject, "", true, nil),
			entry("a", boardengine.KindTask, "beam", false, nil),
		}, "a", "beam"},
		{"ATaskUnderAGroupingProjectUnderABeamReturnsTheBeam", []boardengine.Task{
			entry("beam", boardengine.KindProject, "", true, nil),
			entry("group", boardengine.KindProject, "beam", false, nil),
			entry("a", boardengine.KindTask, "group", false, nil),
		}, "a", "beam"},
		{"AMemberWhoseOnlyBeamIsDoneIsThePrime", []boardengine.Task{
			entry("beam", boardengine.KindProject, "", true, &done),
			entry("a", boardengine.KindTask, "beam", false, nil),
		}, "a", ""},
		{"AGroupingProjectAloneIsThePrime", []boardengine.Task{
			entry("group", boardengine.KindProject, "", false, nil),
			entry("a", boardengine.KindTask, "group", false, nil),
		}, "a", ""},
		{"NestedBeamsReturnTheNearest", []boardengine.Task{
			entry("outer", boardengine.KindProject, "", true, nil),
			entry("inner", boardengine.KindProject, "outer", true, nil),
			entry("a", boardengine.KindTask, "inner", false, nil),
		}, "a", "inner"},
		{"ADoneBeamIsSkippedForTheOneAboveIt", []boardengine.Task{
			entry("outer", boardengine.KindProject, "", true, nil),
			entry("inner", boardengine.KindProject, "outer", true, &done),
			entry("a", boardengine.KindTask, "inner", false, nil),
		}, "a", "outer"},
		{"AProjectChainWithACycleIsThePrime", []boardengine.Task{
			entry("one", boardengine.KindProject, "two", true, nil),
			entry("two", boardengine.KindProject, "one", true, nil),
			entry("a", boardengine.KindTask, "one", false, nil),
		}, "a", ""},
		{"ASlugTheListDoesNotHoldIsThePrime", []boardengine.Task{entry("a", boardengine.KindTask, "", false, nil)}, "ghost", ""},
		{"AProjectNamingNoEntryIsThePrime", []boardengine.Task{entry("a", boardengine.KindTask, "ghost", false, nil)}, "a", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := boardengine.ParentBeam(tt.tasks, tt.slug); got != tt.want {
				t.Errorf("ParentBeam(%q) = %q; want %q", tt.slug, got, tt.want)
			}
		})
	}

	t.Run("DrivingBeamPassesRootDrivenBeams", func(t *testing.T) {
		t.Parallel()
		beam := func(slug, project string, rootDriven bool, status *string) boardengine.Task {
			return boardengine.Task{Slug: slug, Kind: boardengine.KindProject, Project: project, Beam: true, RootDriven: rootDriven, Status: status}
		}
		task := func(slug, project string) boardengine.Task {
			return boardengine.Task{Slug: slug, Kind: boardengine.KindTask, Project: project}
		}
		tasks := []boardengine.Task{
			beam("selfdriven", "", false, nil),
			beam("rooted", "", true, nil),
			beam("nested", "selfdriven", true, nil),
			beam("deep", "rooted", true, nil),
			beam("landed", "", true, &done),
			task("underself", "selfdriven"),
			task("underroot", "rooted"),
			task("undernested", "nested"),
			task("underdeep", "deep"),
			task("underlanded", "landed"),
		}
		for slug, want := range map[string]string{
			"underself": "selfdriven", "underroot": "", "undernested": "selfdriven", "underdeep": "", "underlanded": "",
			"rooted": "", "nested": "selfdriven",
		} {
			if got := boardengine.DrivingBeam(tasks, slug); got != want {
				t.Errorf("DrivingBeam(%q) = %q; want %q", slug, got, want)
			}
		}
	})

	t.Run("BoardCarriesTheParentBeamTheSeamAnswers", func(t *testing.T) {
		t.Parallel()
		answers := map[string]string{"a": "beam"}
		b := newProjectBoard(t, func(cfg *boardengine.Config) {
			seedBoardJSON(t, cfg.Path,
				`{"id":0,"slug":"a","title":"A","kind":"task","labels":["bug"]}`,
				`{"id":1,"slug":"b","title":"B","kind":"task","labels":["bug"]}`,
			)
			cfg.ParentOf = func(slug string) (string, error) { return answers[slug], nil }
		})
		listed, err := b.ListTasksBrief(nil)
		if err != nil {
			t.Fatalf("ListTasksBrief() error = %v; want nil", err)
		}
		got := map[string]string{}
		for _, brief := range listed {
			got[brief.Slug] = brief.ParentBeam
		}
		if got["a"] != "beam" || got["b"] != boardengine.RootSubject {
			t.Errorf("listed parent_beam = %v; want a under beam and b under %s", got, boardengine.RootSubject)
		}
		if beam, err := b.ParentBeamOf("a"); err != nil || beam != "beam" {
			t.Errorf("ParentBeamOf(a) = %q, %v; want beam", beam, err)
		}
		if beam, err := b.ParentBeamOf("b"); err != nil || beam != "" {
			t.Errorf("ParentBeamOf(b) = %q, %v; want the empty slug for the prime", beam, err)
		}
	})

	t.Run("BoardWithoutASeamReadsItsOwnEntries", func(t *testing.T) {
		t.Parallel()
		b := newProjectBoard(t, func(cfg *boardengine.Config) {
			seedBoardJSON(t, cfg.Path,
				`{"id":0,"slug":"beam","title":"Beam","kind":"project","labels":["bug"],"beam":true}`,
				`{"id":1,"slug":"a","title":"A","kind":"task","labels":["bug"],"project":"beam"}`,
			)
		})
		if beam, err := b.ParentBeamOf("a"); err != nil || beam != "beam" {
			t.Errorf("ParentBeamOf(a) = %q, %v; want beam", beam, err)
		}
		listed, err := b.ListTasksBrief(nil)
		if err != nil {
			t.Fatalf("ListTasksBrief() error = %v; want nil", err)
		}
		for _, brief := range listed {
			if want := map[string]string{"a": "beam", "beam": boardengine.RootSubject}[brief.Slug]; brief.ParentBeam != want {
				t.Errorf("listed parent_beam of %s = %q; want %q", brief.Slug, brief.ParentBeam, want)
			}
		}
	})

	t.Run("BeamUnderAnswersFromTheProjectLink", func(t *testing.T) {
		t.Parallel()
		b := newProjectBoard(t, func(cfg *boardengine.Config) {
			seedBoardJSON(t, cfg.Path,
				`{"id":0,"slug":"beam","title":"Beam","kind":"project","labels":["bug"],"beam":true}`,
				`{"id":1,"slug":"group","title":"Group","kind":"project","labels":["bug"],"project":"beam"}`,
				`{"id":2,"slug":"closed","title":"Closed","kind":"project","labels":["bug"],"beam":true,"status":"done"}`,
				`{"id":3,"slug":"loose","title":"Loose","kind":"project","labels":["bug"]}`,
			)
		})
		for project, want := range map[string]string{"beam": "beam", "group": "beam", "closed": "", "loose": "", "ghost": "", "": ""} {
			if got, err := b.BeamUnder(project); err != nil || got != want {
				t.Errorf("BeamUnder(%q) = %q, %v; want %q", project, got, err, want)
			}
		}
	})

	t.Run("AFailingSeamLeavesTheCellEmptyAndTheListSucceeds", func(t *testing.T) {
		t.Parallel()
		errSeam := errors.New("origin record unreadable")
		b := newProjectBoard(t, func(cfg *boardengine.Config) {
			seedBoardJSON(t, cfg.Path, `{"id":0,"slug":"a","title":"A","kind":"task","labels":["bug"]}`)
			cfg.ParentOf = func(string) (string, error) { return "beam", errSeam }
		})
		listed, err := b.ListTasksBrief(nil)
		if err != nil || len(listed) != 1 || listed[0].ParentBeam != "" {
			t.Errorf("ListTasksBrief() = %+v, %v; want one entry with an empty parent_beam and no error", listed, err)
		}
		if _, err := b.ParentBeamOf("a"); !errors.Is(err, errSeam) {
			t.Errorf("ParentBeamOf(a) error = %v; want the seam's error", err)
		}
	})

	t.Run("ReadTasksReadsTheLocalFileAndAnAbsentOneIsEmpty", func(t *testing.T) {
		t.Parallel()
		var boardPath string
		newProjectBoard(t, func(cfg *boardengine.Config) {
			boardPath = cfg.Path
			seedBoardJSON(t, cfg.Path, `{"id":0,"slug":"a","title":"A","kind":"task","labels":["bug"]}`)
		})
		tasks, err := boardengine.ReadTasks(boardPath)
		if err != nil || len(tasks) != 1 || tasks[0].Slug != "a" {
			t.Errorf("ReadTasks() = %+v, %v; want entry a", tasks, err)
		}
		if tasks, err := boardengine.ReadTasks(t.TempDir()); err != nil || len(tasks) != 0 {
			t.Errorf("ReadTasks() on an absent file = %+v, %v; want an empty list", tasks, err)
		}
	})
}

// parentbeam_test.go covers ParentBeam over a list of entries.
// It also covers the parent_beam of a board's listing and the beam a board reports for one entry.
// The reads of a local board file are covered here too.

package boardengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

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

	t.Run("TheReadsOfTheLocalFileAgreeAndAnAbsentOneIsEmpty", func(t *testing.T) {
		t.Parallel()
		boardPath := t.TempDir()
		board := `{"version":1,"prime_owner":"neve","machines":{"id-neve":{"name":"neve"}},` +
			`"holds":[{"kind":"adopt","machine":"oslo","at":"2026-11-17T09:00:00Z","subjects":[]}],` +
			`"foreign_waits":{"ten:landed":{"handle":"T3","state":"done"},"ten:open":{"handle":"T4","state":"open"}},"entries":[` +
			`{"id":0,"slug":"a","title":"A","kind":"task","labels":["bug"],"project":"beam","owner_machine":"stray","depends_on":["ten:landed","ten:open"]},` +
			`{"id":1,"slug":"beam","title":"B","kind":"project","labels":["bug"],"beam":true,"beam_color":"green","owner_machine":"oslo","parked":"not now",` +
			`"goal_approved":"2026-10-01T08:00:00Z"},` +
			`{"id":2,"slug":"rooted","title":"R","kind":"project","labels":["bug"],"beam":true,"root_driven":true,"status":"done"},` +
			`{"id":3,"slug":"run","title":"U","kind":"task","labels":["bug"],"status":"running · Weave"}]}`
		if err := os.WriteFile(filepath.Join(boardPath, "board.json"), []byte(board), 0o644); err != nil {
			t.Fatalf("write board.json: %v", err)
		}
		reading, err := boardengine.Read(boardPath)
		if err != nil || len(reading.Tasks) != 4 {
			t.Fatalf("Read() = %+v, %v; want four entries", reading, err)
		}
		tasks, err := boardengine.ReadTasks(boardPath)
		if diff := cmp.Diff(tasks, reading.Tasks); err != nil || diff != "" {
			t.Errorf("Read() entries differ from ReadTasks(), error %v (-ReadTasks +Read):\n%s", err, diff)
		}
		owners, err := boardengine.ReadOwners(boardPath)
		if diff := cmp.Diff(owners, reading.Owners); err != nil || diff != "" {
			t.Errorf("Read() owners differ from ReadOwners(), error %v (-ReadOwners +Read):\n%s", err, diff)
		}
		if beam := reading.Owners.Entries["beam"]; reading.Owners.Prime != "neve" || beam.Owner != "oslo" || len(reading.Owners.Holds) != 1 {
			t.Errorf("Read() owners = %+v; want the prime of neve, the beam of oslo and one hold", reading.Owners)
		}
		if pending := reading.Waits().Pending(reading.Tasks[0]); !slices.Equal(pending, []string{"ten:open"}) {
			t.Errorf("Waits().Pending(a) = %v; want [ten:open]", pending)
		}
		if _, parkedBy := reading.Parks().Of("a"); parkedBy != "beam" || !reading.Goals().Approved("a") {
			t.Errorf("a is parked by %q and under an approved goal = %v; want beam and true", parkedBy, reading.Goals().Approved("a"))
		}
		absent := t.TempDir()
		if tasks, err := boardengine.ReadTasks(absent); err != nil || len(tasks) != 0 {
			t.Errorf("ReadTasks() on an absent file = %+v, %v; want an empty list", tasks, err)
		}
		if reading, err := boardengine.Read(absent); err != nil || len(reading.Tasks) != 0 || len(reading.Owners.Entries) != 0 {
			t.Errorf("Read() on an absent file = %+v, %v; want no entry", reading, err)
		}
	})
}

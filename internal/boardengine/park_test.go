// park_test.go covers the park in park.go through the Board facade:
// which sessions may park an entry or lift a park, the refusal of a release under a park, and the park a listing carries.

package boardengine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// newParkBoard returns a board written by strandName, and its path, over entries with parks.
// The parked project area holds a draft member and a draft front task.
// The draft task solo is parked, the draft task plain is not, and the done task gone is parked.
func newParkBoard(t *testing.T, strandName string) (*boardengine.Board, string) {
	t.Helper()
	var boardPath string
	b := newProjectBoard(t, func(cfg *boardengine.Config) {
		boardPath = cfg.Path
		cfg.StrandName = strandName
	})
	seedBoardJSON(t, boardPath,
		`{"id":0,"slug":"area","title":"Area","kind":"project","labels":["bug"],"parked":"waits for a kernel"}`,
		`{"id":1,"slug":"member","title":"M","kind":"task","labels":["bug"],"project":"area","status":"draft"}`,
		`{"id":2,"slug":"front-fix","title":"F","kind":"task","labels":["bug"],"project":"area","status":"draft","front":true,"on_land":"rebase"}`,
		`{"id":3,"slug":"solo","title":"S","kind":"task","labels":["bug"],"status":"draft","parked":"needs a probe"}`,
		`{"id":4,"slug":"plain","title":"P","kind":"task","labels":["bug"],"status":"draft"}`,
		`{"id":5,"slug":"gone","title":"G","kind":"task","labels":["bug"],"status":"done","parked":"old"}`,
	)
	return b, boardPath
}

// TestParkGuards pins who may park an entry or lift a park, and that no write releases a task under a park.
// The operator and an orch thread may.
// A run's agent may only edit a parked entry, carry its park through a merge and prune a done parked entry.
// A refused row leaves board.json byte-identical.
func TestParkGuards(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		orch       = "ly:orch"
		numberOrch = "ly:orch-2"
		beamOrch   = "ly:area:orch"
		runAgent   = "ly:other:darn"
	)

	tests := []struct {
		name       string
		strandName string
		act        func(b *boardengine.Board) error
		// refusal lists the texts the refusal holds; nil means the write passes.
		refusal []string
		// wantParks maps a slug to the park the passing write leaves on it.
		wantParks map[string]string
	}{
		{name: "the orch parks an entry", strandName: orch, wantParks: map[string]string{"plain": "hold"},
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "plain", "parked": "hold"})
				return err
			}},
		{name: "a numbered orch parks an entry", strandName: numberOrch, wantParks: map[string]string{"plain": "hold"},
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "plain", "parked": "hold"})
				return err
			}},
		{name: "the orch lifts a park", strandName: orch, wantParks: map[string]string{"solo": ""},
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "solo", "parked": ""})
				return err
			}},
		{name: "a beam's orch lifts a park", strandName: beamOrch, wantParks: map[string]string{"area": ""},
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "area", "parked": ""})
				return err
			}},
		{name: "a run agent parks an entry", strandName: runAgent, refusal: []string{runAgent, `"plain"`, `"parked"`},
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "plain", "parked": "hold"})
				return err
			}},
		{name: "a run agent lifts a park", strandName: runAgent, refusal: []string{runAgent, `"solo"`},
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "solo", "parked": ""})
				return err
			}},
		{name: "a run agent removes a parked entry", strandName: runAgent, refusal: []string{runAgent, `"solo"`},
			act: func(b *boardengine.Board) error { return b.RemoveTask("solo") }},
		{name: "a run agent edits a parked entry", strandName: runAgent, wantParks: map[string]string{"solo": "needs a probe"},
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "solo", "body": "more"})
				return err
			}},
		{name: "a run agent merges into a parked entry", strandName: runAgent, wantParks: map[string]string{"solo": "needs a probe"},
			act: func(b *boardengine.Board) error {
				_, _, err := b.MergeTasks([]string{"solo", "plain"},
					map[string]any{"slug": "solo", "title": "S", "kind": "task", "labels": []string{"bug"}, "status": "draft"}, nil)
				return err
			}},
		{name: "a run agent prunes a done parked entry", strandName: runAgent, wantParks: map[string]string{"solo": "needs a probe"},
			act: func(b *boardengine.Board) error {
				_, err := b.Prune(true)
				return err
			}},
		{name: "the operator parks an entry", wantParks: map[string]string{"plain": "hold for review"},
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "plain", "parked": "  hold for review  "})
				return err
			}},
		{name: "the operator releases a parked task",
			refusal: []string{`task "solo" is parked: needs a probe`, `lym board upsert '{"parked":"","slug":"solo"}'`},
			act:     func(b *boardengine.Board) error { return b.SetStatus("solo", nil) }},
		{name: "the operator releases a parked project's members",
			refusal: []string{`task "member" belongs to project "area", which is parked: waits for a kernel`, `"slug":"area"`},
			act: func(b *boardengine.Board) error {
				_, _, err := b.SetStatusReleasingProject("area", nil)
				return err
			}},
		{name: "the orch releases a parked task", strandName: orch, refusal: []string{`task "solo" is parked`},
			act: func(b *boardengine.Board) error { return b.SetStatus("solo", nil) }},
		{name: "the operator releases a parked project's front task",
			refusal: []string{`task "front-fix" belongs to project "area", which is parked: waits for a kernel`},
			act:     func(b *boardengine.Board) error { return b.SetStatus("front-fix", nil) }},
		{name: "the operator lifts a park and releases in one write", wantParks: map[string]string{"solo": ""},
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "solo", "parked": "", "status": nil})
				return err
			}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b, boardPath := newParkBoard(t, tt.strandName)
			before, err := os.ReadFile(filepath.Join(boardPath, "board.json"))
			if err != nil {
				t.Fatalf("read board.json: %v", err)
			}

			err = tt.act(b)

			if tt.refusal == nil {
				if err != nil {
					t.Fatalf("write refused: %v", err)
				}
				for slug, want := range tt.wantParks {
					task, found, err := b.GetTask(slug)
					if err != nil || !found {
						t.Fatalf("GetTask(%s) = found %v, %v; want the entry", slug, found, err)
					}
					if task.Parked != want {
						t.Errorf("park of %s = %q; want %q", slug, task.Parked, want)
					}
				}
				return
			}
			if err == nil {
				t.Fatal("write passed; want it refused")
			}
			for _, want := range tt.refusal {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("refusal %q lacks %q", err.Error(), want)
				}
			}
			after, readErr := os.ReadFile(filepath.Join(boardPath, "board.json"))
			if readErr != nil {
				t.Fatalf("read board.json: %v", readErr)
			}
			if string(after) != string(before) {
				t.Errorf("board.json changed on a refused write:\n%s\nwant:\n%s", after, before)
			}
		})
	}
}

// TestListTasksBrief_CarriesPark pins the park each listed entry stands under and the entry carrying it.
// A member of a parked project stands under its park, a front task included.
func TestListTasksBrief_CarriesPark(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	b, _ := newParkBoard(t, "")

	briefs, err := b.ListTasksBrief(nil)
	if err != nil {
		t.Fatalf("ListTasksBrief() error = %v; want nil", err)
	}

	type park struct{ reason, by string }
	want := map[string]park{
		"area":      {"waits for a kernel", "area"},
		"member":    {"waits for a kernel", "area"},
		"front-fix": {"waits for a kernel", "area"},
		"solo":      {"needs a probe", "solo"},
		"plain":     {},
		"gone":      {"old", "gone"},
	}
	for _, brief := range briefs {
		if got := (park{brief.Parked, brief.ParkedBy}); got != want[brief.Slug] {
			t.Errorf("park of %s = %+v; want %+v", brief.Slug, got, want[brief.Slug])
		}
	}
	if len(briefs) != len(want) {
		t.Errorf("ListTasksBrief() listed %d entries; want %d", len(briefs), len(want))
	}
}

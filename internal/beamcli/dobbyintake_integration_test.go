// dobbyintake_integration_test.go pins the board side of the prime's dobby's intake seams over a hubforge hub.
// The board is written through boardengine's own writers, and the seams are the ones hubIntakeDeps fills.

package beamcli

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// TestHubIntakeDeps_ReadsTheBoard drives the intake seams of a prime set to full.
// The board it reads holds every kind of entry.
// Notes lists the open bug notes alone, each with its chain's level:
// inherited from the prime, set on the note, or unread for a value the key does not take.
// An imported outsider issue's note carries its outsider mark.
// EntriesCreated names every entry.
func TestHubIntakeDeps_ReadsTheBoard(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	boardkit.InstallReplay(t)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	prime := h.Location
	full := []yamlengine.KV{{Key: dobbyengine.AutonomyKey, Value: string(dobbyengine.AutonomyFull)}}
	if _, err := configengine.Set(fabricengine.ConfigDirs(prime), dobbyengine.ConfigSpec(), configengine.LayerWorktree, full); err != nil {
		t.Fatalf("set the prime's %s: %v", dobbyengine.AutonomyKey, err)
	}

	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
	if err != nil {
		t.Fatalf("load board config: %v", err)
	}
	cfg.Path = h.BoardDir()
	board := boardengine.New(cfg)
	autonomy := func(value any) map[string]any {
		return map[string]any{"beam": map[string]any{dobbyengine.AutonomyKey: value}}
	}
	entries := []map[string]any{
		{"slug": "inherits-full", "title": "Inherits full", "kind": "note", "labels": []string{"bug"}},
		{"slug": "on-bug", "title": "On bug", "kind": "note", "labels": []string{"bug"}, "run_settings": autonomy(true)},
		{"slug": "bad-level", "title": "Bad level", "kind": "note", "labels": []string{"bug"}, "run_settings": autonomy("sometimes")},
		{"slug": "idea-note", "title": "Idea note", "kind": "note", "labels": []string{"enhancement"}},
		{"slug": "bug-task", "title": "Bug task", "kind": "task", "labels": []string{"bug"}},
		{"slug": "fixed-bug", "title": "Fixed bug", "kind": "note", "labels": []string{"bug"}},
	}
	for _, entry := range entries {
		if _, err := board.UpsertTask(entry); err != nil {
			t.Fatalf("UpsertTask(%v) = %v; want nil", entry["slug"], err)
		}
	}
	done := boardengine.StatusDone
	if err := board.SetStatus("fixed-bug", &done); err != nil {
		t.Fatalf("SetStatus(fixed-bug, done) = %v; want nil", err)
	}
	outsider := boardengine.ImportRequest{
		Issue:     boardengine.InboxIssue{Number: 7, Title: "Outsider report", Body: "It breaks.", Open: true, Labels: []string{"bug"}},
		Slug:      "outsider-bug",
		Untrusted: true,
	}
	if _, err := board.ImportIssue(outsider); err != nil {
		t.Fatalf("ImportIssue(#%d) = %v; want nil", outsider.Issue.Number, err)
	}

	deps, err := hubIntakeDeps(prime, h.BoardDir())
	if err != nil {
		t.Fatalf("hubIntakeDeps() = %v; want nil", err)
	}

	if level, err := deps.Level(); level != dobbyengine.AutonomyFull || err != nil {
		t.Errorf("Level() = %q, %v; want %q, nil", level, err, dobbyengine.AutonomyFull)
	}

	notes, err := deps.Notes()
	if err != nil {
		t.Fatalf("Notes() = %v; want nil", err)
	}
	slices.SortFunc(notes, func(a, b dobbyengine.NoteView) int { return strings.Compare(a.Slug, b.Slug) })
	want := []dobbyengine.NoteView{
		{Slug: "bad-level", Level: dobbyengine.AutonomyOff, LevelUnread: true},
		{Slug: "inherits-full", Level: dobbyengine.AutonomyFull},
		{Slug: "on-bug", Level: dobbyengine.AutonomyOn},
		{Slug: "outsider-bug", Level: dobbyengine.AutonomyFull, OutsiderText: true},
	}
	// The creation time is the board's own, checked against EntriesCreated below;
	// the handle is the board's own and goes unchecked.
	ignored := cmpopts.IgnoreFields(dobbyengine.NoteView{}, "Handle", "Created")
	if diff := cmp.Diff(want, notes, ignored, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("Notes() mismatch (-want +got):\n%s", diff)
	}

	created, err := deps.EntriesCreated()
	if err != nil {
		t.Fatalf("EntriesCreated() = %v; want nil", err)
	}
	wantSlugs := []string{"bad-level", "bug-task", "fixed-bug", "idea-note", "inherits-full", "on-bug", "outsider-bug"}
	if got := slices.Sorted(maps.Keys(created)); !slices.Equal(got, wantSlugs) {
		t.Errorf("EntriesCreated() slugs = %v; want %v", got, wantSlugs)
	}
	for _, note := range notes {
		if note.Created.IsZero() || !note.Created.Equal(created[note.Slug]) {
			t.Errorf("Notes() %s created %v; want the non-zero time EntriesCreated names, %v", note.Slug, note.Created, created[note.Slug])
		}
	}
}

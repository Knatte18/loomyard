// dobbyintake_integration_test.go pins the board side of the dobby's intake and triage seams over a hubforge hub.
// The board is written through boardengine's own writers.
// The seams are the ones hubIntakeDeps and hubTriageDeps fill.

package beamcli

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// TestHubIntakeDeps_ReadsTheBoard drives the intake and triage seams of a prime set to full, over a hub with one beam.
// The board it reads holds every kind of entry.
// triageNotes lists every open note, whatever its labels.
// Each comes with the beam it belongs to, its labels, and its chain's level and triage settings.
// A setting is inherited from the prime, set on the note, or unread for a value a key does not take.
// An imported outsider issue's note carries its outsider mark.
// EntriesCreated names every entry.
// The prime's triage post reaches the prime's orch, and the beam's, whose orch is not recorded, fails and posts nothing,
// so the prime's orch receives no line of the beam's dobby.
// It runs without t.Parallel: the strand environment variable is process-global.
func TestHubIntakeDeps_ReadsTheBoard(t *testing.T) {
	tiergate.Require(t, 1)
	t.Setenv(agentname.StrandNameEnv, "")

	boardkit.InstallReplay(t)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}})
	prime := h.Location
	beam := hubforge.TemplatePairSlug
	full := []yamlengine.KV{{Key: dobbyengine.AutonomyKey, Value: string(dobbyengine.AutonomyFull)}}
	if _, err := configengine.Set(fabricengine.ConfigDirs(prime), dobbyengine.ConfigSpec(), configengine.LayerWorktree, full); err != nil {
		t.Fatalf("set the prime's %s: %v", dobbyengine.AutonomyKey, err)
	}

	// A board write cannot make a beam, so the beam project is in the board file before the writers run.
	beamEntry := `{"version":1,"entries":[{"id":0,"slug":"` + beam + `","title":"Beam","kind":"project","labels":["bug"],"beam":true}]}`
	if err := os.WriteFile(filepath.Join(h.BoardDir(), "board.json"), []byte(beamEntry), 0o644); err != nil {
		t.Fatalf("write the board file: %v", err)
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
		{"slug": "on-bug", "title": "On bug", "kind": "note", "labels": []string{"bug"}, "run_settings": autonomy("halts")},
		{"slug": "bad-level", "title": "Bad level", "kind": "note", "labels": []string{"bug"}, "run_settings": autonomy("sometimes")},
		{"slug": "idea-note", "title": "Idea note", "kind": "note", "labels": []string{"enhancement"}},
		{"slug": "beam-note", "title": "Beam note", "kind": "note", "labels": []string{"bug"}, "project": beam},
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
	created, err := deps.EntriesCreated()
	if err != nil {
		t.Fatalf("EntriesCreated() = %v; want nil", err)
	}
	wantSlugs := []string{
		"bad-level", "beam-note", "bug-task", "fixed-bug", "idea-note", "inherits-full", "on-bug", "outsider-bug", beam,
	}
	slices.Sort(wantSlugs)
	if got := slices.Sorted(maps.Keys(created)); !slices.Equal(got, wantSlugs) {
		t.Errorf("EntriesCreated() slugs = %v; want %v", got, wantSlugs)
	}

	var chainReads logger.EpisodeSet
	notes, err := triageNotes(prime, h.BoardDir(), &chainReads)
	if err != nil {
		t.Fatalf("triageNotes() = %v; want nil", err)
	}
	slices.SortFunc(notes, func(a, b dobbyengine.NoteView) int { return strings.Compare(a.Slug, b.Slug) })
	template := dobbyengine.TriageSetting{Cadence: "batch", Types: []string{"bug"}, BatchMin: 60, BatchCount: 10}
	want := []dobbyengine.NoteView{
		{Slug: "bad-level", Labels: []string{"bug"}, Level: dobbyengine.AutonomyOff, ChainUnread: true},
		{Slug: "beam-note", ParentBeam: beam, Labels: []string{"bug"}, Level: dobbyengine.AutonomyFull, Triage: template},
		{Slug: "idea-note", Labels: []string{"enhancement"}, Level: dobbyengine.AutonomyFull, Triage: template},
		{Slug: "inherits-full", Labels: []string{"bug"}, Level: dobbyengine.AutonomyFull, Triage: template},
		{Slug: "on-bug", Labels: []string{"bug"}, Level: dobbyengine.AutonomyHalts, Triage: template},
		{Slug: "outsider-bug", Labels: []string{"bug"}, Level: dobbyengine.AutonomyFull, OutsiderText: true, Triage: template},
	}
	// The creation time is the board's own, checked against EntriesCreated below;
	// the handle is the board's own and goes unchecked.
	ignored := cmpopts.IgnoreFields(dobbyengine.NoteView{}, "Handle", "Created")
	if diff := cmp.Diff(want, notes, ignored, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("triageNotes() mismatch (-want +got):\n%s", diff)
	}
	for _, note := range notes {
		if note.Created.IsZero() || !note.Created.Equal(created[note.Slug]) {
			t.Errorf("triageNotes() %s created %v; want the non-zero time EntriesCreated names, %v", note.Slug, note.Created, created[note.Slug])
		}
	}

	primeDeps := hubTriageDeps(prime, prime, "", h.BoardDir(), configengine.Dirs{})
	if level, err := primeDeps.Level(); level != dobbyengine.AutonomyFull || err != nil {
		t.Errorf("the prime's triage Level() = %q, %v; want %q, nil", level, err, dobbyengine.AutonomyFull)
	}

	startPrimeOrch(t, h)
	beamLocation, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(beam))
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree(%s) = %v; want nil", beam, err)
	}
	beamDeps := hubTriageDeps(prime, beamLocation, beam, h.BoardDir(), configengine.Dirs{})
	if err := beamDeps.Post(t.Context(), "[dobby triage] a covered note", dobbyengine.AutonomyFull); err == nil {
		t.Errorf("the beam's triage Post() = nil; want an error while the beam's orch is not recorded")
	}
	if got := postedMails(t, prime); len(got) != 0 {
		t.Errorf("the mails after the beam's post = %q; want none, so the prime's orch receives no line of the beam's dobby", got)
	}
}

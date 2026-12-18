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

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// TestHubIntakeDeps_ReadsTheBoard drives the intake and triage seams of a prime set to full, over a hub with one beam.
// The board it reads holds every kind of entry.
// triageNotes lists every open note, whatever its labels.
// Each comes with its title, the beam it belongs to, its labels, and its chain's level and triage settings.
// A note with a module label also names it apart and names the running task sharing it.
// A released task that waits on the note or on its project is not named.
// Each note carries the reading of the project bundled fixes go to, at the level that project sets.
// A setting is inherited from the prime, set on the note, or unread for a value a key does not take.
// A note an older build imported from an outsider's issue carries its outsider mark.
// A note a driver run's agent filed while that run's task holds a run status reads as filed by a run in flight.
// The task takes the driver profile by its own field or by its recipe's default.
// One whose run's records read halted or paused does not, though its board status still reads running.
// One whose run has no record on this machine does.
// A note a done driver task's agent filed reads as filed by a run that is over.
// One another run's agent filed, or a beam's agent, reads as filed by no run.
// EntriesCreated names every entry.
// The prime's triage post reaches the prime's orch, and the beam's, whose orch is not recorded, fails and posts nothing,
// so the prime's orch receives no line of the beam's dobby.
func TestHubIntakeDeps_ReadsTheBoard(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	boardkit.InstallReplay(t)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}})
	prime := h.Location
	beam := hubforge.TemplatePairSlug
	full := []yamlengine.KV{{Key: dobbyengine.AutonomyKey, Value: string(dobbyengine.AutonomyFull)}}
	if _, err := configengine.Set(fabricengine.ConfigDirs(prime), dobbyengine.ConfigSpec(), configengine.LayerDefault, full); err != nil {
		t.Fatalf("set the prime's %s: %v", dobbyengine.AutonomyKey, err)
	}
	defaults := []yamlengine.KV{{Key: runprofile.DefaultsEntry, Value: `{"darn":"driver","tapestry":"solid"}`}}
	if _, err := configengine.Set(fabricengine.ConfigDirs(prime), runprofile.ConfigSpec(), configengine.LayerDefault, defaults); err != nil {
		t.Fatalf("set the run profiles' %s: %v", runprofile.DefaultsEntry, err)
	}

	// A board write can neither make a beam nor set the outsider mark,
	// so the beam project and the marked note are in the board file before the writers run.
	seeded := `{"version":1,"entries":[{"id":0,"slug":"` + beam + `","title":"Beam","kind":"project","labels":["bug"],"beam":true},` +
		`{"id":1,"slug":"outsider-bug","title":"Outsider report","kind":"note","labels":["bug"],"issues":[7],"outsider_text":true,"created":"2026-12-02T12:00:00Z"}]}`
	if err := os.WriteFile(filepath.Join(h.BoardDir(), "board.json"), []byte(seeded), 0o644); err != nil {
		t.Fatalf("write the board file: %v", err)
	}
	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
	if err != nil {
		t.Fatalf("load board config: %v", err)
	}
	cfg.Path = h.BoardDir()
	cfg.Labels = append(cfg.Labels, boardengine.Label{Name: "dobby"})
	board := boardengine.New(cfg)
	autonomy := func(value any) map[string]any {
		return map[string]any{"beam": map[string]any{dobbyengine.AutonomyKey: value}}
	}
	entries := []map[string]any{
		{"slug": "inherits-full", "title": "Inherits full", "kind": "note", "labels": []string{"bug"}},
		{"slug": "on-bug", "title": "On bug", "kind": "note", "labels": []string{"bug"}, "run_settings": autonomy("halts")},
		{"slug": "bad-level", "title": "Bad level", "kind": "note", "labels": []string{"bug"}, "run_settings": autonomy("sometimes")},
		{"slug": "fixes", "title": "Fixes", "kind": "project", "labels": []string{"bug"}, "run_settings": autonomy("halts")},
		{"slug": "ideas", "title": "Ideas", "kind": "project", "labels": []string{"bug"}},
		{"slug": "idea-note", "title": "Idea note", "kind": "note", "labels": []string{"enhancement", "dobby"}, "project": "ideas"},
		{"slug": "waits-on-note", "title": "Waits on note", "kind": "task", "labels": []string{"bug", "dobby"}, "depends_on": []string{"idea-note"}},
		{"slug": "waits-on-project", "title": "Waits on project", "kind": "task", "labels": []string{"bug", "dobby"}, "depends_on": []string{"ideas"}},
		{"slug": "beam-note", "title": "Beam note", "kind": "note", "labels": []string{"bug"}, "project": beam},
		{"slug": "bug-task", "title": "Bug task", "kind": "task", "labels": []string{"bug", "dobby"}, "recipe": "darn", "profile": runprofile.DriverProfile},
		{"slug": "fixed-bug", "title": "Fixed bug", "kind": "note", "labels": []string{"bug"}},
	}
	for _, entry := range entries {
		if _, err := board.UpsertTask(entry); err != nil {
			t.Fatalf("UpsertTask(%v) = %v; want nil", entry["slug"], err)
		}
	}
	for _, waiter := range []string{"waits-on-note", "waits-on-project"} {
		if err := board.SetStatus(waiter, nil); err != nil {
			t.Fatalf("SetStatus(%s, released) = %v; want nil", waiter, err)
		}
	}
	done := boardengine.StatusDone
	if err := board.SetStatus("fixed-bug", &done); err != nil {
		t.Fatalf("SetStatus(fixed-bug, done) = %v; want nil", err)
	}
	// Each filer run files one follow-up note.
	// Every filer's board status reads running, so only its run records tell a halted or paused run apart.
	const driving = `{"state":"running","current_producer":"Run-Shed"}`
	filers := []struct{ task, recipe, profile, batten, child, note, title string }{
		{"bug-task", "darn", runprofile.DriverProfile, driving, "", "run-followup", "Run follow-up"},
		{"halted-task", "darn", runprofile.DriverProfile, driving, `{"state":"blocked","current_producer":"Darn-Write"}`, "halted-followup", "Halted follow-up"},
		{"paused-task", "darn", runprofile.DriverProfile, `{"state":"running","current_producer":"Run-Shed","pause_intent":{"by":"operator","at":"2026-12-13T10:00:00Z"}}`, "", "paused-followup", "Paused follow-up"},
		// A run another machine drives, whose batten record this one does not hold.
		// Its task names no profile and takes darn's default.
		{"remote-task", "darn", "", "", "", "remote-followup", "Remote follow-up"},
		// An ordinary run, in flight, whose note does not wait for it.
		{"plain-task", "tapestry", "", driving, "", "plain-followup", "Plain follow-up"},
	}
	for _, filer := range filers {
		if filer.task != "bug-task" {
			task := map[string]any{"slug": filer.task, "title": filer.task, "kind": "task", "labels": []string{"bug"}, "recipe": filer.recipe, "profile": filer.profile}
			if _, err := board.UpsertTask(task); err != nil {
				t.Fatalf("UpsertTask(%s) = %v; want nil", filer.task, err)
			}
		}
		runAgent := cfg
		runAgent.StrandName, runAgent.HubShortname = "ly:"+filer.task+":webster", "ly"
		followUp := map[string]any{"slug": filer.note, "title": filer.title, "kind": "note", "labels": []string{"bug"}}
		if _, err := boardengine.New(runAgent).UpsertTask(followUp); err != nil {
			t.Fatalf("UpsertTask(%s) from %s = %v; want nil", filer.note, runAgent.StrandName, err)
		}
		if err := board.SetRunStatus(filer.task, boardengine.RunStatus("running", "Darn-Write")); err != nil {
			t.Fatalf("SetRunStatus(%s) = %v; want nil", filer.task, err)
		}
		if filer.batten == "" {
			continue
		}
		seedBattenRun(t, prime, filer.task)
		if err := os.WriteFile(shedrun.StatusFile(prime, filer.task), []byte(filer.batten), 0o644); err != nil {
			t.Fatalf("write the batten status of %s: %v", filer.task, err)
		}
		if filer.child == "" {
			continue
		}
		hubforge.AddPair(t, h, filer.task)
		childStatus := shedrun.StatusFile(&lymcwd.Location{HubPath: h.Path, WorktreeName: filer.task, AnchorRel: "."}, shedrun.SelfRunID)
		if err := os.MkdirAll(filepath.Dir(childStatus), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(childStatus), err)
		}
		if err := os.WriteFile(childStatus, []byte(filer.child), 0o644); err != nil {
			t.Fatalf("write the child status of %s: %v", filer.task, err)
		}
	}
	// A done task's agent and a beam's agent each file a note too.
	landed := map[string]any{"slug": "landed-task", "title": "landed-task", "kind": "task", "labels": []string{"bug"}, "recipe": "darn", "profile": runprofile.DriverProfile}
	if _, err := board.UpsertTask(landed); err != nil {
		t.Fatalf("UpsertTask(landed-task) = %v; want nil", err)
	}
	for _, filed := range []struct{ filer, note, title string }{
		{"landed-task", "landed-followup", "Landed follow-up"},
		{beam, "beam-filed", "Beam filed"},
	} {
		agent := cfg
		agent.StrandName, agent.HubShortname = "ly:"+filed.filer+":webster", "ly"
		followUp := map[string]any{"slug": filed.note, "title": filed.title, "kind": "note", "labels": []string{"bug"}}
		if _, err := boardengine.New(agent).UpsertTask(followUp); err != nil {
			t.Fatalf("UpsertTask(%s) from %s = %v; want nil", filed.note, agent.StrandName, err)
		}
	}
	if err := board.SetStatus("landed-task", &done); err != nil {
		t.Fatalf("SetStatus(landed-task, done) = %v; want nil", err)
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
		"bad-level", "beam-note", "bug-task", "fixed-bug", "idea-note", "inherits-full", "on-bug", "outsider-bug", "run-followup", beam,
		"halted-followup", "halted-task", "paused-followup", "paused-task", "remote-followup", "remote-task",
		"fixes", "ideas", "waits-on-note", "waits-on-project", "plain-followup", "plain-task",
		"beam-filed", "landed-followup", "landed-task",
	}
	slices.Sort(wantSlugs)
	if got := slices.Sorted(maps.Keys(created)); !slices.Equal(got, wantSlugs) {
		t.Errorf("EntriesCreated() slugs = %v; want %v", got, wantSlugs)
	}

	var chainReads logger.EpisodeSet
	isDriverRun := driverRunMatcher(fabricengine.ConfigDirs(prime), cfg.DefaultRecipe)
	notes, err := triageNotes(prime, h.BoardDir(), cfg.Vocabulary(), "fixes", isDriverRun, &chainReads)
	if err != nil {
		t.Fatalf("triageNotes() = %v; want nil", err)
	}
	slices.SortFunc(notes, func(a, b dobbyengine.NoteView) int { return strings.Compare(a.Slug, b.Slug) })
	template := dobbyengine.TriageSetting{Cadence: "batch", Types: []string{"bug"}, QuietMin: 5, BatchMin: 240, BatchCount: 10}
	want := []dobbyengine.NoteView{
		{Slug: "bad-level", Title: "Bad level", Labels: []string{"bug"}, Level: dobbyengine.AutonomyHalts, ChainUnread: true},
		{Slug: "beam-filed", Title: "Beam filed", Labels: []string{"bug"}, Level: dobbyengine.AutonomyFull, Triage: template},
		{Slug: "beam-note", Title: "Beam note", ParentBeam: beam, Labels: []string{"bug"}, Level: dobbyengine.AutonomyFull, Triage: template},
		{Slug: "halted-followup", Title: "Halted follow-up", Labels: []string{"bug"}, Level: dobbyengine.AutonomyFull, Triage: template, FiledByRun: true},
		{
			Slug: "idea-note", Title: "Idea note", Labels: []string{"enhancement", "dobby"}, ModuleLabels: []string{"dobby"}, ModuleWaits: []string{"bug-task"},
			Level: dobbyengine.AutonomyFull, Triage: template,
		},
		{Slug: "inherits-full", Title: "Inherits full", Labels: []string{"bug"}, Level: dobbyengine.AutonomyFull, Triage: template},
		{Slug: "landed-followup", Title: "Landed follow-up", Labels: []string{"bug"}, Level: dobbyengine.AutonomyFull, Triage: template, FiledByRun: true},
		{Slug: "on-bug", Title: "On bug", Labels: []string{"bug"}, Level: dobbyengine.AutonomyHalts, Triage: template},
		{
			Slug: "outsider-bug", Title: "Outsider report", Labels: []string{"bug"}, Issues: []int{7},
			Level: dobbyengine.AutonomyFull, OutsiderText: true, Triage: template,
		},
		{Slug: "paused-followup", Title: "Paused follow-up", Labels: []string{"bug"}, Level: dobbyengine.AutonomyFull, Triage: template, FiledByRun: true},
		{Slug: "plain-followup", Title: "Plain follow-up", Labels: []string{"bug"}, Level: dobbyengine.AutonomyFull, Triage: template},
		{
			Slug: "remote-followup", Title: "Remote follow-up", Labels: []string{"bug"}, Level: dobbyengine.AutonomyFull, Triage: template,
			FiledByRun: true, FilerInFlight: true,
		},
		{
			Slug: "run-followup", Title: "Run follow-up", Labels: []string{"bug"}, Level: dobbyengine.AutonomyFull, Triage: template,
			FiledByRun: true, FilerInFlight: true,
		},
	}
	// The creation time is the board's own, checked against EntriesCreated below;
	// the handle is the board's own and goes unchecked.
	// The bundled-fixes reading is every note's alike and is checked below.
	ignored := cmpopts.IgnoreFields(dobbyengine.NoteView{}, "Handle", "Created", "BundledFixesReading")
	if diff := cmp.Diff(want, notes, ignored, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("triageNotes() mismatch (-want +got):\n%s", diff)
	}
	for _, note := range notes {
		if reading := note.BundledFixesReading; reading == nil || !reading.Read || reading.Level != stopclass.LevelHalts {
			t.Errorf("triageNotes() %s bundled-fixes reading = %+v; want a read reading at %s", note.Slug, reading, stopclass.LevelHalts)
		}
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
	beamGeometry, err := hubgeom.DobbyGeometry(prime, beamLocation.WorktreeName)
	if err != nil {
		t.Fatalf("DobbyGeometry(%s) = %v; want nil", beam, err)
	}
	beamDeps, err := hubDobbyDeps(prime, beamGeometry)
	if err != nil {
		t.Fatalf("hubDobbyDeps(%s) = %v; want nil", beam, err)
	}
	if err := beamDeps.Triage.Post(t.Context(), "[dobby triage] a covered note", dobbyengine.AutonomyFull); err == nil {
		t.Errorf("the beam's triage Post() = nil; want an error while the beam's orch is not recorded")
	}
	if got := postedMails(t, prime); len(got) != 0 {
		t.Errorf("the mails after the beam's post = %q; want none, so the prime's orch receives no line of the beam's dobby", got)
	}
}

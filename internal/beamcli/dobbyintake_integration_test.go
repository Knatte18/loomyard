// dobbyintake_integration_test.go pins the board side of the dobby's intake and triage seams over a hub.

package beamcli

import (
	"maps"
	"os"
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

func TestHubIntakeDeps_ReadsTheBoard(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	boardkit.InstallReplay(t)
	h := hubforge.CopyRegistered(t, &taskHub)
	prime := h.Location
	beam := "task1"
	on := []yamlengine.KV{{Key: dobbyengine.AutonomyKey, Value: string(dobbyengine.AutonomyOn)}}
	if err := configengine.Set(fabricengine.ConfigDirs(prime), dobbyengine.ConfigSpec(), configengine.LayerDefault, on); err != nil {
		t.Fatalf("set the prime's %s: %v", dobbyengine.AutonomyKey, err)
	}
	defaults := []yamlengine.KV{{Key: runprofile.DefaultsEntry, Value: `{"darn":"driver","tapestry":"solid"}`}}
	if err := configengine.Set(fabricengine.ConfigDirs(prime), runprofile.ConfigSpec(), configengine.LayerDefault, defaults); err != nil {
		t.Fatalf("set the run profiles' %s: %v", runprofile.DefaultsEntry, err)
	}

	// An upsert can neither make a beam, set the outsider mark nor approve a goal,
	// and this board lists no other hub an upsert could name in a wait.
	// So the entries that need one of these are in the board file before the writers run.
	seeded := `{"version":1,"entries":[{"id":0,"slug":"` + beam + `","title":"Beam","kind":"project","labels":["bug"],"beam":true},` +
		`{"id":1,"slug":"outsider-bug","title":"Outsider report","kind":"note","labels":["bug"],"issues":[7],"outsider_text":true,"created":"2026-12-02T12:00:00Z"},` +
		`{"id":2,"slug":"game","title":"Game","kind":"project","labels":["bug"],"budget":{"hours":1000000,"runs":9,"evaluations":9},"goal_approved":"2026-12-02T12:00:00Z"},` +
		`{"id":3,"slug":"setup-step","title":"Setup step","kind":"note","labels":["bug"],"project":"game","goal_need":"needed",` +
		`"body":"## Setup step\n\nSet the config.\n","depends_on":["ten:landed"],"created":"2026-12-02T12:00:00Z"}]}`
	writeBoardFile(t, h, seeded)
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
		{"slug": "inherits-on", "title": "Inherits on", "kind": "note", "labels": []string{"bug"}},
		{"slug": "on-bug", "title": "On bug", "kind": "note", "labels": []string{"bug"}, "run_settings": autonomy("off"), "touches": []string{"internal/x"}},
		{"slug": "polish-task", "title": "Polish task", "kind": "task", "labels": []string{"enhancement"}, "touches": []string{"internal/x"}},
		{"slug": "bad-level", "title": "Bad level", "kind": "note", "labels": []string{"bug"}, "run_settings": autonomy("sometimes")},
		{"slug": "fixes", "title": "Fixes", "kind": "project", "labels": []string{"bug"}, "run_settings": autonomy("off")},
		{"slug": "ideas", "title": "Ideas", "kind": "project", "labels": []string{"bug"}},
		{"slug": "idea-note", "title": "Idea note", "kind": "note", "labels": []string{"enhancement", "dobby"}, "project": "ideas"},
		{"slug": "waits-on-note", "title": "Waits on note", "kind": "task", "labels": []string{"bug", "dobby"}, "depends_on": []string{"idea-note"}},
		{"slug": "waits-on-project", "title": "Waits on project", "kind": "task", "labels": []string{"bug", "dobby"}, "depends_on": []string{"ideas"}},
		{"slug": "beam-note", "title": "Beam note", "kind": "note", "labels": []string{"bug"}, "project": beam},
		{"slug": "bug-task", "title": "Bug task", "kind": "task", "labels": []string{"bug", "dobby"}, "recipe": "darn", "profile": runprofile.DriverProfile},
	}
	for _, entry := range entries {
		if _, err := board.UpsertTask(entry); err != nil {
			t.Fatalf("UpsertTask(%v) = %v; want nil", entry["slug"], err)
		}
	}
	// A released task that waits on a note or on its project is not named as sharing the note's module label.
	// polish-task, a released enhancement, is to wait on the bug note it overlaps.
	for _, waiter := range []string{"waits-on-note", "waits-on-project", "polish-task"} {
		if err := board.SetStatus(waiter, nil); err != nil {
			t.Fatalf("SetStatus(%s, released) = %v; want nil", waiter, err)
		}
	}
	const driving = `{"state":"running","current_producer":"Run-Shed"}`
	filers := []struct{ task, recipe, profile, batten, note, title string }{
		{"bug-task", "darn", runprofile.DriverProfile, driving, "run-followup", "Run follow-up"},
		// A run another machine drives, whose batten record this one does not hold.
		// Its task names no profile and takes darn's default.
		{"remote-task", "darn", "", "", "remote-followup", "Remote follow-up"},
		// An ordinary run, in flight, whose note does not wait for it.
		{"plain-task", "tapestry", "", driving, "plain-followup", "Plain follow-up"},
	}
	for _, filer := range filers {
		if filer.task != "bug-task" {
			task := map[string]any{"slug": filer.task, "title": filer.task, "kind": "task", "labels": []string{"bug"}, "recipe": filer.recipe, "profile": filer.profile}
			if _, err := board.UpsertTask(task); err != nil {
				t.Fatalf("UpsertTask(%s) = %v; want nil", filer.task, err)
			}
		}
		runAgent := cfg
		runAgent.StrandName, runAgent.HubShortname = "ly:"+filer.task+":weaver", "ly"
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
	}
	landed := map[string]any{"slug": "landed-task", "title": "landed-task", "kind": "task", "labels": []string{"bug"}, "recipe": "darn", "profile": runprofile.DriverProfile}
	if _, err := board.UpsertTask(landed); err != nil {
		t.Fatalf("UpsertTask(landed-task) = %v; want nil", err)
	}
	for _, filed := range []struct{ filer, note, title string }{
		{"landed-task", "landed-followup", "Landed follow-up"},
		{beam, "beam-filed", "Beam filed"},
	} {
		agent := cfg
		agent.StrandName, agent.HubShortname = "ly:"+filed.filer+":weaver", "ly"
		followUp := map[string]any{"slug": filed.note, "title": filed.title, "kind": "note", "labels": []string{"bug"}}
		if _, err := boardengine.New(agent).UpsertTask(followUp); err != nil {
			t.Fatalf("UpsertTask(%s) from %s = %v; want nil", filed.note, agent.StrandName, err)
		}
	}
	done := boardengine.StatusDone
	if err := board.SetStatus("landed-task", &done); err != nil {
		t.Fatalf("SetStatus(landed-task, done) = %v; want nil", err)
	}
	otherHub := func(string) ([]boardengine.Task, error) {
		return []boardengine.Task{{Slug: "landed", Handle: "T3", Title: "Landed", Kind: boardengine.KindTask, Status: &done}}, nil
	}
	if _, err := board.RefreshForeignWaits(otherHub, boardengine.ForeignRefs); err != nil {
		t.Fatalf("RefreshForeignWaits() = %v; want nil", err)
	}

	deps, err := hubIntakeDeps(prime, h.BoardDir())
	if err != nil {
		t.Fatalf("hubIntakeDeps() = %v; want nil", err)
	}
	if level, err := deps.Level(); level != dobbyengine.AutonomyOn || err != nil {
		t.Errorf("Level() = %q, %v; want %q, nil", level, err, dobbyengine.AutonomyOn)
	}
	created, err := deps.EntriesCreated()
	if err != nil {
		t.Fatalf("EntriesCreated() = %v; want nil", err)
	}
	wantSlugs := []string{
		"bad-level", "beam-note", "bug-task", "idea-note", "inherits-on", "on-bug", "outsider-bug", "run-followup", beam,
		"remote-followup", "remote-task",
		"fixes", "ideas", "polish-task", "waits-on-note", "waits-on-project", "plain-followup", "plain-task",
		"beam-filed", "landed-followup", "landed-task", "game", "setup-step",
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
		{Slug: "bad-level", Title: "Bad level", Labels: []string{"bug"}, Level: dobbyengine.AutonomyOff, ChainUnread: true},
		{Slug: "beam-filed", Title: "Beam filed", ParentBeam: beam, Labels: []string{"bug"}, Level: dobbyengine.AutonomyOn, Triage: template},
		{Slug: "beam-note", Title: "Beam note", ParentBeam: beam, Labels: []string{"bug"}, Level: dobbyengine.AutonomyOn, Triage: template},
		{
			Slug: "idea-note", Title: "Idea note", Labels: []string{"enhancement", "dobby"}, ModuleLabels: []string{"dobby"}, ModuleWaits: []string{"bug-task"},
			Level: dobbyengine.AutonomyOn, Triage: template,
		},
		{Slug: "inherits-on", Title: "Inherits on", Labels: []string{"bug"}, Level: dobbyengine.AutonomyOn, Triage: template},
		{Slug: "landed-followup", Title: "Landed follow-up", Labels: []string{"bug"}, Level: dobbyengine.AutonomyOn, Triage: template, FiledByRun: true},
		{
			Slug: "on-bug", Title: "On bug", Labels: []string{"bug"}, Touches: []string{"internal/x"}, YieldingTasks: []string{"polish-task"},
			Level: dobbyengine.AutonomyOff, Triage: template,
		},
		{
			Slug: "outsider-bug", Title: "Outsider report", Labels: []string{"bug"}, Issues: []int{7},
			Level: dobbyengine.AutonomyOn, OutsiderText: true, Triage: template,
		},
		{Slug: "plain-followup", Title: "Plain follow-up", Labels: []string{"bug"}, Level: dobbyengine.AutonomyOn, Triage: template},
		{
			Slug: "remote-followup", Title: "Remote follow-up", Labels: []string{"bug"}, Level: dobbyengine.AutonomyOn, Triage: template,
			FiledByRun: true, FilerInFlight: true,
		},
		{
			Slug: "run-followup", Title: "Run follow-up", Labels: []string{"bug"}, Level: dobbyengine.AutonomyOn, Triage: template,
			FiledByRun: true, FilerInFlight: true,
		},
		// Its one wait is on another hub's entry, which the board has recorded done.
		{
			Slug: "setup-step", Title: "Setup step", Labels: []string{"bug"}, Level: dobbyengine.AutonomyOn, Triage: template,
			GoalApproved: true, SetupStep: true, SetupDue: true,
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
		if reading := note.BundledFixesReading; reading == nil || !reading.Read || reading.Level != stopclass.LevelOff {
			t.Errorf("triageNotes() %s bundled-fixes reading = %+v; want a read reading at %s", note.Slug, reading, stopclass.LevelOff)
		}
		if note.Created.IsZero() || !note.Created.Equal(created[note.Slug]) {
			t.Errorf("triageNotes() %s created %v; want the non-zero time EntriesCreated names, %v", note.Slug, note.Created, created[note.Slug])
		}
	}

	for run, want := range map[string]string{"setup-step": "game", "bug-task": ""} {
		if project, err := hubGoalProject(prime)(run); err != nil || project != want {
			t.Errorf("hubGoalProject(%s) = %q, %v; want %q, nil", run, project, err, want)
		}
	}

	primeDeps := hubTriageDeps(prime, prime, "", h.BoardDir())
	if level, err := primeDeps.Level(); level != dobbyengine.AutonomyOn || err != nil {
		t.Errorf("the prime's triage Level() = %q, %v; want %q, nil", level, err, dobbyengine.AutonomyOn)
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
	if err := beamDeps.Triage.Post(t.Context(), "[dobby triage] a covered note", dobbyengine.AutonomyOn); err == nil {
		t.Errorf("the beam's triage Post() = nil; want an error while the beam's orch is not recorded")
	}
	if got := postedMails(t, prime); len(got) != 0 {
		t.Errorf("the mails after the beam's post = %q; want none, so the prime's orch receives no line of the beam's dobby", got)
	}
}

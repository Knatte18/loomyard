// dobbyreading_test.go pins what is read from the parent worktree's dobby:
// its pid, its recorded sleeps and the shared awake clock;
// the task views read from the board; and which runs only wait on other entries.

package battencli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDobbyReading(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	base := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	slept := pauserecord.Interval{Start: base.Add(10 * time.Minute), End: base.Add(40 * time.Minute)}
	dobby, self := proc.TreeRecord{PID: 424242, StartTime: "777"}, proc.SelfRecord()

	tests := []struct {
		name       string
		live       bool
		record     func(t *testing.T, path string)
		want       proc.TreeRecord
		wantSleeps []pauserecord.Interval
	}{
		{name: "DeadDobbyReadsThisProcess", live: false, record: writeDobbyState(dobby, slept), want: self},
		{name: "MissingRecordReadsThisProcess", live: true, want: self},
		{name: "LiveDobbyReadsItsProcessAndSleeps", live: true, record: writeDobbyState(dobby, slept), want: dobby, wantSleeps: []pauserecord.Interval{slept}},
		{name: "UndecodableRecordReadsAsNoDobby", live: true, record: func(t *testing.T, path string) {
			t.Helper()
			if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
				t.Fatalf("write undecodable record: %v", err)
			}
		}, want: self},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "state.json")
			if tt.record != nil {
				tt.record(t, path)
			}
			got, sleeps, err := dobbyStateReading(path, func() (bool, error) { return tt.live, nil })
			if err != nil {
				t.Fatalf("dobbyStateReading() error = %v; want nil", err)
			}
			if got != tt.want || !slices.Equal(sleeps, tt.wantSleeps) {
				t.Errorf("dobbyStateReading() = %+v, %v; want %+v, %v", got, sleeps, tt.want, tt.wantSleeps)
			}
		})
	}

	t.Run("AwakeReadingsDifferByTheWallGapLessTheSleep", func(t *testing.T) {
		t.Parallel()
		before, after := base, base.Add(time.Hour)
		gap := awakeReading(after, []pauserecord.Interval{slept}) - awakeReading(before, []pauserecord.Interval{slept})
		if want := time.Hour - slept.End.Sub(slept.Start); gap != want {
			t.Errorf("awake readings an hour apart with a thirty-minute sleep between differ by %v; want %v", gap, want)
		}
	})
}

// writeDobbyState returns a record writer that stores a state holding the dobby's process and sleeps.
func writeDobbyState(dobby proc.TreeRecord, sleeps ...pauserecord.Interval) func(t *testing.T, path string) {
	return func(t *testing.T, path string) {
		t.Helper()
		err := dobbyengine.UpdateState(path, func(s *dobbyengine.State) error {
			s.PID, s.StartTicks, s.Sleeps = dobby.PID, dobby.StartTime, sleeps
			return nil
		})
		if err != nil {
			t.Fatalf("write dobby state: %v", err)
		}
	}
}

func TestDobbyTasks_ReadsDependenciesAndParent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	prime := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "main", AnchorRel: "."}
	boardDir := fabriclayout.BoardDir(prime.HubPath)
	if err := os.MkdirAll(boardDir, 0o755); err != nil {
		t.Fatalf("create the board directory: %v", err)
	}
	entries := strings.Join([]string{
		`{"id":0,"slug":"released","title":"R","kind":"task","labels":["bug"],"parked":"waits for a kernel","depends_on":["open-dep","done-dep","removed-dep","beam-dep"]}`,
		`{"id":1,"slug":"open-dep","title":"O","kind":"task","labels":["bug"],"status":"draft"}`,
		`{"id":2,"slug":"done-dep","title":"D","kind":"task","labels":["bug"],"status":"done"}`,
		`{"id":3,"slug":"beam-dep","title":"B","kind":"project","labels":["bug"],"beam":true,"status":"running · Beam-Await"}`,
		`{"id":4,"slug":"beam-member","title":"M","kind":"task","labels":["bug"],"project":"beam-dep","status":"done"}`,
		`{"id":5,"slug":"landed","title":"L","kind":"task","labels":["bug"],"status":"done"}`,
		`{"id":6,"slug":"goal","title":"G","kind":"project","labels":["bug"],"project":"beam-dep","budget":{"hours":1000000,"runs":1,"evaluations":1},"goal_approved":"2026-10-01T08:00:00Z","goal_runs":[{"slug":"landed","at":"2026-10-01T09:00:00Z"}]}`,
		`{"id":7,"slug":"spent","title":"S","kind":"task","labels":["bug"],"project":"goal"}`,
		`{"id":8,"slug":"spent-front","title":"F","kind":"task","labels":["bug"],"project":"goal","front":true,"on_land":"rebase"}`,
		`{"id":9,"slug":"closed","title":"C","kind":"project","labels":["bug"],"status":"done","budget":{"hours":1000000,"runs":1,"evaluations":1},"goal_approved":"2026-10-01T08:00:00Z","goal_runs":[{"slug":"landed","at":"2026-10-01T09:00:00Z"}]}`,
		`{"id":10,"slug":"left","title":"T","kind":"task","labels":["bug"],"project":"closed"}`,
		`{"id":11,"slug":"built","title":"J","kind":"project","labels":["bug"],"body":"## Goal\n\nWin.\n\n## Checks\n\n- M1 must\n  - run: make\n  - expect: exit code 0\n","budget":{"hours":1000000,"runs":9,"evaluations":9},"goal_approved":"2026-10-01T08:00:00Z","goal_runs":[{"slug":"landed","at":"2026-10-01T09:00:00Z"}]}`,
		`{"id":12,"slug":"stepped","title":"E","kind":"project","labels":["bug"],"body":"## Goal\n\nWin.\n\n## Checks\n\n- M1 must\n  - run: make\n  - expect: exit code 0\n","budget":{"hours":1000000,"runs":9,"evaluations":9},"goal_approved":"2026-10-01T08:00:00Z"}`,
		`{"id":13,"slug":"step-now","title":"N","kind":"note","labels":["user"],"project":"stepped","depends_on":["ten:landed"]}`,
		`{"id":14,"slug":"step-later","title":"A","kind":"note","labels":["user"],"project":"stepped","depends_on":["ten:open"]}`,
		`{"id":15,"slug":"behind-step","title":"I","kind":"task","labels":["bug"],"project":"stepped","depends_on":["ten:landed","ten:open"]}`,
		`{"id":16,"slug":"404-x","title":"X","kind":"task","labels":["bug"]}`,
	}, ",")
	holds := `[{"kind":"adopt","machine":"oslo","at":"2026-11-17T09:00:00Z","subjects":[]}]`
	foreignWaits := `{"ten:landed":{"handle":"T3","state":"done"},"ten:open":{"handle":"T4","state":"open"}}`
	content := `{"version":1,"holds":` + holds + `,"foreign_waits":` + foreignWaits + `,"entries":[` + entries + `]}`
	if err := os.WriteFile(filepath.Join(boardDir, "board.json"), []byte(content), 0o644); err != nil {
		t.Fatalf("write board.json: %v", err)
	}
	parents := NewDobbyParents(prime)
	parents.known["behind-step"], parents.known["404-x"] = "", ""
	parents.known["released"] = "beam-a"
	parents.known["spent"], parents.known["spent-front"], parents.known["left"] = "beam-dep", "beam-dep", "beam-dep"

	views, err := DobbyTasks(prime, boardDir, parents)
	if err != nil {
		t.Fatalf("DobbyTasks() error = %v; want nil", err)
	}
	bySlug := map[string]dobbyengine.TaskView{}
	for _, view := range views {
		bySlug[view.Slug] = view
	}
	released := bySlug["released"]
	if want := []string{"open-dep", "beam-dep"}; !slices.Equal(released.PendingDependencies, want) {
		t.Errorf("DobbyTasks() released PendingDependencies = %v; want %v", released.PendingDependencies, want)
	}
	if !strings.Contains(released.StartRefusal, "removed-dep") || strings.Contains(released.StartRefusal, "open-dep") || bySlug["spent"].StartRefusal != "" {
		t.Errorf("DobbyTasks() StartRefusal of released and spent = %q, %q; want the removed project named for the first and none for the second",
			released.StartRefusal, bySlug["spent"].StartRefusal)
	}
	if refusal := bySlug["404-x"].StartRefusal; !strings.Contains(refusal, "lym board rename") {
		t.Errorf("DobbyTasks() StartRefusal of 404-x = %q; want the rename named for a slug no run can start on", refusal)
	}
	if released.Parked != "waits for a kernel" {
		t.Errorf("DobbyTasks() released Parked = %q; want the board entry's park", released.Parked)
	}
	if released.Parent != "beam-a" {
		t.Errorf("DobbyTasks() released Parent = %q; want %q", released.Parent, "beam-a")
	}
	if released.HeldBy != "oslo" || bySlug["open-dep"].HeldBy != "" {
		t.Errorf("DobbyTasks() HeldBy = %q, %q; want the hold's machine for the released task and none for the draft", released.HeldBy, bySlug["open-dep"].HeldBy)
	}
	reached := []boardengine.ReachedLimit{{Name: "runs", Used: 1, Limit: 1}}
	if goal := bySlug["goal"]; !slices.Equal(goal.BudgetReached, reached) || goal.GoalBeam != "beam-dep" || !goal.GoalStands {
		t.Errorf("DobbyTasks() goal BudgetReached, GoalBeam, GoalStands = %v, %q, %v; want %v, %q, true", goal.BudgetReached, goal.GoalBeam, goal.GoalStands, reached, "beam-dep")
	}
	if built, goal := bySlug["built"], bySlug["goal"]; !built.Round.Due || goal.Round.Due {
		t.Errorf("DobbyTasks() Round.Due of a goal with nothing left to do and of one at its limit = %v, %v; want true, false", built.Round.Due, goal.Round.Due)
	}
	if spent, front := bySlug["spent"], bySlug["spent-front"]; !slices.Equal(spent.BudgetReached, reached) || front.BudgetReached != nil {
		t.Errorf("DobbyTasks() BudgetReached of a task and a front task = %v, %v; want %v and none", spent.BudgetReached, front.BudgetReached, reached)
	}
	if closed := bySlug["closed"]; !slices.Equal(closed.BudgetReached, reached) || closed.GoalStands {
		t.Errorf("DobbyTasks() BudgetReached, GoalStands of a done project that holds a task = %v, %v; want %v, false", closed.BudgetReached, closed.GoalStands, reached)
	}
	// Another hub's entry recorded done ends the wait on it, for a task and for the operator's step that holds a goal.
	behind := bySlug["behind-step"]
	if want := []string{"ten:open"}; !slices.Equal(behind.PendingDependencies, want) {
		t.Errorf("DobbyTasks() PendingDependencies of a task that waits on other hubs' entries = %v; want %v", behind.PendingDependencies, want)
	}
	wantSteps := []string{"step-now"}
	if stepped := bySlug["stepped"]; !slices.Equal(boardengine.StepSlugs(stepped.OperatorSteps), wantSteps) || !slices.Equal(boardengine.StepSlugs(behind.OperatorSteps), wantSteps) {
		t.Errorf("DobbyTasks() OperatorSteps of a goal and of its task = %v, %v; want %v for both", stepped.OperatorSteps, behind.OperatorSteps, wantSteps)
	}
	if hold, err := hubStartGuard(prime, "behind-step").GoalHold(); err != nil || hold == nil || hold.Project != "stepped" || !slices.Equal(boardengine.StepSlugs(hold.Steps), wantSteps) {
		t.Errorf("GoalHold() of behind-step = %+v, %v; want stepped holding it for %v", hold, err, wantSteps)
	}
	if draft := bySlug["open-dep"]; draft.Parent != "" {
		t.Errorf("DobbyTasks() draft Parent = %q; want none read for a task with a status", draft.Parent)
	}
	if landed := bySlug["landed"]; landed.Parent != "" || landed.OwnedElsewhere {
		t.Errorf("DobbyTasks() landed Parent, OwnedElsewhere = %q, %v; want none read for a done entry", landed.Parent, landed.OwnedElsewhere)
	}
	if member, landed := bySlug["beam-member"].BoardParent, bySlug["landed"].BoardParent; member != "beam-dep" || landed != "main" {
		t.Errorf("DobbyTasks() BoardParent of a beam member and a prime entry = %q, %q; want %q, %q", member, landed, "beam-dep", "main")
	}
}

func TestDobbyParents_ReadsABoardDecidedParentAgainOnceForgotten(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	prime := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "main", AnchorRel: "."}
	hubBoard := fabriclayout.BoardDir(prime.HubPath)
	if err := os.MkdirAll(hubBoard, 0o755); err != nil {
		t.Fatalf("create the hub board directory: %v", err)
	}
	writeBoard := func(memberFields string) {
		t.Helper()
		entries := `{"id":0,"slug":"beam","title":"B","kind":"project","labels":["bug"],"beam":true,"status":"running · Beam-Await"},` +
			`{"id":1,"slug":"member","title":"M","kind":"task","labels":["bug"]` + memberFields + `}`
		if err := os.WriteFile(filepath.Join(hubBoard, "board.json"), []byte(`{"version":1,"entries":[`+entries+`]}`), 0o644); err != nil {
			t.Fatalf("write the hub board: %v", err)
		}
	}
	parents := NewDobbyParents(prime)

	// "member" has no pair, so the hub's board decides its parent.
	writeBoard("")
	if got, err := parents.Of("member"); err != nil || got != "" {
		t.Fatalf(`Of("member") on a board with no beam above it = %q, %v; want "", nil`, got, err)
	}
	writeBoard(`,"project":"beam"`)
	parents.ForgetBoardAnswers()
	if got, err := parents.Of("member"); err != nil || got != "beam" {
		t.Errorf(`Of("member") once moved under the beam and forgotten = %q, %v; want "beam", nil`, got, err)
	}
}

func TestDobbyTasks_ComeInReleaseQueueOrder(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	boardDir := t.TempDir()
	entries := strings.Join([]string{
		`{"id":0,"slug":"newer","title":"N","kind":"task","labels":["bug"],"released":"2026-11-02T10:00:00Z"}`,
		`{"id":1,"slug":"drafted","title":"D","kind":"task","labels":["bug"],"status":"draft"}`,
		`{"id":2,"slug":"held","title":"H","kind":"task","labels":["bug"],"depends_on":["drafted"],"released":"2026-11-02T08:00:00Z"}`,
		`{"id":3,"slug":"older","title":"O","kind":"task","labels":["bug"],"released":"2026-11-02T09:00:00Z"}`,
		`{"id":4,"slug":"claiming","title":"C","kind":"task","labels":["bug"],"status":"starting · Worktree-Create"}`,
		`{"id":5,"slug":"begun","title":"B","kind":"task","labels":["bug"],"status":"starting · Worktree-Create"}`,
		`{"id":6,"slug":"died","title":"S","kind":"task","labels":["bug"],"status":"starting · Worktree-Create"}`,
	}, ",")
	if err := os.WriteFile(filepath.Join(boardDir, "board.json"), []byte(`{"version":1,"entries":[`+entries+`]}`), 0o644); err != nil {
		t.Fatalf("write board.json: %v", err)
	}
	prime := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "main", AnchorRel: "."}
	parents := NewDobbyParents(prime)
	for _, slug := range []string{"newer", "held", "older", "claiming", "begun", "died"} {
		parents.known[slug] = ""
	}
	for _, slug := range []string{"claiming", "begun", "died"} {
		if err := shedrun.WriteSeed(prime, slug, shedrun.Seed{Recipe: shedrun.RecipeBatten, Driver: shedrun.DriverGo}); err != nil {
			t.Fatalf("write the seed of %s: %v", slug, err)
		}
	}
	// A start holds the status lock while it claims the entry and writes the status.
	holdLock(t, shedrun.StatusLock(prime, "claiming"))
	if err := os.WriteFile(shedrun.StatusFile(prime, "begun"), []byte(`{"state":"running","current_producer":"Worktree-Create"}`), 0o644); err != nil {
		t.Fatalf("write the status of begun: %v", err)
	}

	views, err := DobbyTasks(prime, boardDir, parents)
	if err != nil {
		t.Fatalf("DobbyTasks() error = %v; want nil", err)
	}
	var order, placed []string
	for _, view := range views {
		order = append(order, view.Slug)
		if view.Parent == "main" {
			placed = append(placed, view.Slug)
		}
	}
	if want := []string{"died", "held", "older", "newer", "drafted", "claiming", "begun"}; !slices.Equal(order, want) {
		t.Errorf("DobbyTasks() order = %v; want %v, the dead start first and the held task keeping its place ahead of later releases", order, want)
	}
	if want := []string{"died", "held", "older", "newer"}; !slices.Equal(placed, want) {
		t.Errorf("DobbyTasks() gives a parent to %v; want %v, none for a live start or a run with a status", placed, want)
	}
	shown := dobbyengine.BuildView(dobbyengine.ViewInput{
		Worktree: "main",
		Config:   dobbyengine.Config{MaxRuns: 4},
		Tasks:    views,
		Covers:   func(string) bool { return false },
	})
	var waiting []string
	for _, task := range shown.Waiting {
		waiting = append(waiting, task.Slug)
	}
	if want := []string{"died", "held", "older", "newer"}; !slices.Equal(waiting, want) {
		t.Errorf("BuildView() Waiting = %v; want %v, the dead start listed and no live start or run with a status", waiting, want)
	}
}

func TestDobbyTasks_AnUnreadableParentFailsOnlyAReleasedTask(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		entry   string
		wantErr bool
	}{
		{name: "ADoneEntryIsLeftWithNoParent", entry: `{"id":1,"slug":"broken","title":"B","kind":"task","labels":["bug"],"status":"done"}`},
		{name: "AReleasedTaskFailsTheRead", entry: `{"id":1,"slug":"broken","title":"B","kind":"task","labels":["bug"]}`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			boardDir := t.TempDir()
			content := `{"version":1,"entries":[{"id":0,"slug":"fine","title":"F","kind":"task","labels":["bug"],"status":"draft"},` + tt.entry + `]}`
			if err := os.WriteFile(filepath.Join(boardDir, "board.json"), []byte(content), 0o644); err != nil {
				t.Fatalf("write board.json: %v", err)
			}
			// The hub's own board is unreadable, which is what fails the parent read of a slug with no origin record.
			prime := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "main", AnchorRel: "."}
			hubBoard := fabriclayout.BoardDir(prime.HubPath)
			if err := os.MkdirAll(hubBoard, 0o755); err != nil {
				t.Fatalf("create the hub board directory: %v", err)
			}
			if err := os.WriteFile(filepath.Join(hubBoard, "board.json"), []byte("{not json"), 0o644); err != nil {
				t.Fatalf("write the hub board: %v", err)
			}

			views, err := DobbyTasks(prime, boardDir, NewDobbyParents(prime))
			if (err != nil) != tt.wantErr {
				t.Fatalf("DobbyTasks() error = %v; want an error = %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			bySlug := map[string]dobbyengine.TaskView{}
			for _, view := range views {
				bySlug[view.Slug] = view
			}
			if _, ok := bySlug["fine"]; !ok || len(views) != 2 {
				t.Errorf("DobbyTasks() slugs = %v; want fine and broken both returned", bySlug)
			}
			if broken := bySlug["broken"]; broken.Parent != "" || broken.OwnedElsewhere {
				t.Errorf("DobbyTasks() broken Parent, OwnedElsewhere = %q, %v; want none read", broken.Parent, broken.OwnedElsewhere)
			}
		})
	}
}

func TestDobbyTasks_ReadsTheStartRefusalOfAFinishedRunRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		status      string
		recipe      string
		childRecipe string
		// childRecipeUnreadable makes the child-recipe record a directory, so reading it fails.
		childRecipeUnreadable bool
		// defaultRecipe is `board.default_recipe`;
		// an empty value leaves the template's recipe in place.
		defaultRecipe string
		wantRefused   bool
		// wantCancelled expects the cancelled-record refusal in place of the done-slug one.
		wantCancelled bool
	}{
		{name: "NoRunRecordHoldsNothing"},
		{name: "ADoneRunRecordHoldsTheStart", status: `{"state":"done"}`, wantRefused: true},
		{name: "ACancelledRunRecordHoldsTheStartWithTheCancelledWording", status: `{"state":"cancelled"}`, wantCancelled: true},
		{name: "ARunningRunRecordHoldsNothing", status: `{"state":"running"}`},
		{name: "AnUndecodableRunRecordHoldsNothing", status: `{not json`},
		{name: "ADoneMotifRunOfARaddleEntryHoldsNothing", status: `{"state":"done"}`, recipe: shedrun.RecipeRaddle, childRecipe: shedrun.RecipeMotif},
		{name: "ADoneRaddleRunOfARaddleEntryHoldsTheStart", status: `{"state":"done"}`, recipe: shedrun.RecipeRaddle, childRecipe: shedrun.RecipeRaddle, wantRefused: true},
		{name: "ADoneRunOfARaddleEntryWhoseChildRecipeDoesNotReadHoldsTheStart", status: `{"state":"done"}`, recipe: shedrun.RecipeRaddle, childRecipeUnreadable: true, wantRefused: true},
		{name: "ADoneMotifRunOfADarnEntryHoldsTheStart", status: `{"state":"done"}`, recipe: shedrun.RecipeDarn, childRecipe: shedrun.RecipeMotif, wantRefused: true},
		{name: "ADoneMotifRunOfAnEntryWithNoRecipeUnderARaddleDefaultHoldsNothing", status: `{"state":"done"}`, childRecipe: shedrun.RecipeMotif, defaultRecipe: shedrun.RecipeRaddle},
		{name: "ADoneMotifRunOfAnEntryWithNoRecipeUnderTheTemplateDefaultHoldsTheStart", status: `{"state":"done"}`, childRecipe: shedrun.RecipeMotif, wantRefused: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			prime := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "main", AnchorRel: "."}
			writeBoardHub(t, prime, tt.defaultRecipe, `{"version":1,"entries":[{"id":0,"slug":"released","title":"R","kind":"task","labels":["bug"],"recipe":"`+tt.recipe+`"}]}`)
			if tt.status != "" {
				path := shedrun.StatusFile(prime, "released")
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("create the run directory: %v", err)
				}
				if err := os.WriteFile(path, []byte(tt.status), 0o644); err != nil {
					t.Fatalf("write the run status: %v", err)
				}
			}
			if tt.childRecipe != "" {
				if err := shedrun.WriteChildRecipe(prime, "released", tt.childRecipe); err != nil {
					t.Fatalf("write the child recipe: %v", err)
				}
			}
			if tt.childRecipeUnreadable {
				if err := os.MkdirAll(shedrun.ChildRecipeFile(prime, "released"), 0o755); err != nil {
					t.Fatalf("create the unreadable child recipe: %v", err)
				}
			}
			parents := NewDobbyParents(prime)
			parents.known["released"] = "main"

			views, err := DobbyTasks(prime, fabriclayout.BoardDir(prime.HubPath), parents)
			if err != nil {
				t.Fatalf("DobbyTasks() error = %v; want nil", err)
			}
			want := ""
			if tt.wantRefused {
				want = doneSlugRefusal(prime, "released").Error()
			}
			if tt.wantCancelled {
				want = cancelledRunRefusal("released").Error()
			}
			if len(views) != 1 || views[0].StartRefusal != want {
				t.Errorf("DobbyTasks() = %+v; want one task with StartRefusal %q", views, want)
			}
		})
	}
}

func TestDobbyTasks_PlanAhead(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const atWeave = `"kind":"task","recipe":"arras","status":"running · Weave"`
	tests := []struct {
		name string
		// task holds the fields of the released task b past its slug and depends_on.
		task string
		// dep holds the fields of its dependency a past its slug.
		dep  string
		want bool
	}{
		{name: "AArrasTaskStartsAheadOfAArrasDependencyAtWeave", task: `"recipe":"arras"`, dep: atWeave, want: true},
		{name: "ADiscussedTapestryTaskStartsAheadOfATapestryDependencyAtWeave", task: `"recipe":"tapestry","discussed":true`, dep: `"kind":"task","recipe":"tapestry","status":"running · Weave"`, want: true},
		{name: "ADependencyParkedAtDependencyAwaitWithNoMarkCountsAsPlanned", task: `"recipe":"arras"`, dep: `"kind":"task","recipe":"arras","status":"running · Dependency-Await"`, want: true},
		{name: "ADarnDependencyHolds", task: `"recipe":"arras"`, dep: `"kind":"task","recipe":"darn","status":"running · Darn-Write"`},
		{name: "AProjectDependencyHolds", task: `"recipe":"arras"`, dep: `"kind":"project","status":"running · Weave"`},
		{name: "ANoteDependencyHolds", task: `"recipe":"arras"`, dep: `"kind":"note","status":"running · Weave"`},
		{name: "ADependencyAtPlanWriteHolds", task: `"recipe":"arras"`, dep: `"kind":"task","recipe":"arras","status":"running · Plan-Write"`},
		{name: "ADependencyAtPlanBouncerHolds", task: `"recipe":"arras"`, dep: `"kind":"task","recipe":"arras","status":"running · Plan-Bouncer"`},
		{name: "ADependencyAtPlanBurlerReviewHolds", task: `"recipe":"arras"`, dep: `"kind":"task","recipe":"arras","status":"running · Plan-Burler-Review"`},
		{name: "ADependencyAtPlanBurlerFixHolds", task: `"recipe":"arras"`, dep: `"kind":"task","recipe":"arras","status":"blocked · Plan-Burler-Fix"`},
		{name: "ADependencyWithNoRunStatusHolds", task: `"recipe":"arras"`, dep: `"kind":"task","recipe":"arras","status":"draft"`},
		{name: "ADependencyCarryingAPlanAheadMarkHolds", task: `"recipe":"arras"`, dep: atWeave + `,"ahead_of":["z"]`},
		{name: "PlanAheadOffInTheTasksRunSettingsHolds", task: `"recipe":"arras","run_settings":{"beam":{"plan_ahead":false}}`, dep: atWeave},
		{name: "AnUndiscussedTapestryTaskIsHeld", task: `"recipe":"tapestry"`, dep: atWeave},
		{name: "ADarnTaskIsHeld", task: `"recipe":"darn"`, dep: atWeave},
		// No such recipe is embedded, so reading the dependency's rows fails.
		{name: "AJudgmentThatDoesNotReadHolds", task: `"recipe":"arras"`, dep: `"kind":"task","recipe":"nosuch","status":"running · Weave"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			prime := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "main", AnchorRel: "."}
			b := `{"id":0,"slug":"b","title":"B","kind":"task","labels":["bug"],"depends_on":["a"],` + tt.task + `}`
			a := `{"id":1,"slug":"a","title":"A","labels":["bug"],` + tt.dep + `}`
			writeBoardHub(t, prime, "", `{"version":1,"entries":[`+b+`,`+a+`]}`)
			parents := NewDobbyParents(prime)
			parents.known["b"] = "main"

			views, err := DobbyTasks(prime, fabriclayout.BoardDir(prime.HubPath), parents)
			if err != nil {
				t.Fatalf("DobbyTasks() error = %v; want nil", err)
			}
			index := slices.IndexFunc(views, func(view dobbyengine.TaskView) bool { return view.Slug == "b" })
			if index < 0 {
				t.Fatalf("DobbyTasks() = %+v; want the released task b", views)
			}
			if got := views[index]; got.PlanAhead != tt.want || !slices.Equal(got.PendingDependencies, []string{"a"}) {
				t.Errorf("DobbyTasks() b PlanAhead, PendingDependencies = %v, %v; want %v, [a]", got.PlanAhead, got.PendingDependencies, tt.want)
			}
		})
	}
}

func TestWaitsOnOthers(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	status := func(producer string) *string {
		value := boardengine.RunStatus("running", producer)
		return &value
	}
	done := boardengine.StatusDone
	entries := []boardengine.Task{
		{Slug: "deploy", Kind: boardengine.KindAction, Holds: []string{"held"}},
		{Slug: "deployed", Kind: boardengine.KindAction, Holds: []string{"freed"}, Status: &done},
	}
	tests := []struct {
		name string
		task boardengine.Task
		want bool
	}{
		{"HeldTaskAtFinalize", boardengine.Task{Slug: "held", Kind: boardengine.KindTask, Status: status("Finalize")}, true},
		{"HeldTaskBeforeFinalize", boardengine.Task{Slug: "held", Kind: boardengine.KindTask, Status: status("PR-Review")}, false},
		{"TaskOfADoneActionAtFinalize", boardengine.Task{Slug: "freed", Kind: boardengine.KindTask, Status: status("Finalize")}, false},
		{"BeamProjectAtBeamAwait", boardengine.Task{Kind: boardengine.KindProject, Beam: true, Status: status("Beam-Await")}, true},
		{"BeamProjectAtWorktreeCreate", boardengine.Task{Kind: boardengine.KindProject, Beam: true, Status: status("Worktree-Create")}, true},
		{"BeamProjectAtFinalize", boardengine.Task{Kind: boardengine.KindProject, Beam: true, Status: status("Finalize")}, false},
		{"BeamProjectWithNoRunStatus", boardengine.Task{Kind: boardengine.KindProject, Beam: true}, false},
		{"TaskAtBeamAwait", boardengine.Task{Kind: boardengine.KindTask, Status: status("Beam-Await")}, false},
		{"TaskWithNoRunStatus", boardengine.Task{Kind: boardengine.KindTask}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := waitsOnOthers(entries, tt.task); got != tt.want {
				t.Errorf("waitsOnOthers(%+v) = %v; want %v", tt.task, got, tt.want)
			}
		})
	}
}

func TestEntryEnded(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	done, running := boardengine.StatusDone, boardengine.RunStatus("running", "Run-Shed")
	tests := []struct {
		name    string
		entry   boardengine.Task
		onBoard bool
		want    bool
	}{
		{"DoneEntry", boardengine.Task{Status: &done}, true, true},
		{"EntryGoneFromTheBoard", boardengine.Task{}, false, true},
		{"EntryAtARunStatus", boardengine.Task{Status: &running}, true, false},
		{"EntryWithNoStatus", boardengine.Task{}, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := entryEnded(tt.entry, tt.onBoard); got != tt.want {
				t.Errorf("entryEnded(%+v, %v) = %v; want %v", tt.entry, tt.onBoard, got, tt.want)
			}
		})
	}
}

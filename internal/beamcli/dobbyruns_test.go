// dobbyruns_test.go pins, over one hub, what dobby reads of every run it drives.
// It pins where the pair reads place a task pair.
// It pins what DobbyRuns reads of a run's place against its Land row.
// It also pins the run's ended board entry, plan-ahead mark and pair, and what the Bolt hold reads.
// It pins which landings this machine counts, and the relay's run state of a pair awaiting at a Bouncer row.

package beamcli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDobbyRuns_ReadsEveryRunOfOneHubAndTheRelaysRunState(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	prime := h.Location
	runs := map[string]dobbyRunFixture{
		"moved":        {status: `{}`, pair: true},
		"broken":       {status: `{}`, pair: true},
		"ahead":        {status: `{"state":"running","current_producer":"Run-Shed"}`, pair: true},
		"paused":       {status: `{"state":"paused","current_producer":"Run-Shed"}`, pair: true},
		"cancelling":   {status: `{"state":"running","current_producer":"Run-Shed","cancel":{"started_at":"2026-11-15T09:00:00Z","machine":"other-machine","remove":false}}`, pair: true},
		"unlanded":     {status: `{"state":"done","current_producer":"Worktree-Teardown"}`, pair: true},
		"finalizedkid": {status: `{"state":"paused","current_producer":"Run-Shed"}`, pair: true},
		"landed":       {status: `{"state":"done","current_producer":"Worktree-Teardown","history":[{"producer":"Land","outcome":"done","output":"","at":"2026-10-31T10:00:00Z"}]}`},
		"unreadable":   {status: `{"state":"done","current_producer":"Worktree-Teardown","history":[{"producer":"Land","outcome":"done","output":"","at":"2026-10-31T10:00:00Z"}]}`},
		"pairless":     {status: `{"state":"done","current_producer":"Worktree-Teardown"}`},
		"teardown":     {status: `{"state":"paused","current_producer":"Worktree-Teardown"}`},
		"running":      {status: `{"state":"running","current_producer":"Worktree-Teardown"}`},
	}
	for slug, run := range runs {
		if run.pair {
			hubforge.AddPair(t, h, slug)
		}
		seedBattenRun(t, prime, slug)
		writeTextFile(t, shedrun.StatusFile(prime, slug), run.status)
	}
	commitAnchorMarker(t, h, "moved", "sub")
	movedStatus := shedrun.StatusFile(&lymcwd.Location{HubPath: h.Path, WorktreeName: "moved", AnchorRel: "sub"}, shedrun.SelfRunID)
	writeTextFile(t, movedStatus, `{}`)
	brokenStatus := shedrun.StatusFile(&lymcwd.Location{HubPath: h.Path, WorktreeName: "broken", AnchorRel: "."}, shedrun.SelfRunID)
	finalizedChild := shedrun.StatusFile(&lymcwd.Location{HubPath: h.Path, WorktreeName: "finalizedkid", AnchorRel: "."}, shedrun.SelfRunID)
	writeTextFile(t, finalizedChild, `{"state":"paused","current_producer":"Finalize","history":[{"producer":"Finalize","outcome":"done","output":"","at":"2026-10-31T10:00:00Z"}]}`)

	// "ahead", "unreadable", "cancelling", "paused" and "broken" stay open on the board.
	// "landed" is done, "unreadable" is a dossier,
	// and the others are gone from it.
	// "ahead" carries a plan-ahead mark and has no dependency.
	board := `{"version":1,"entries":[` +
		`{"id":1,"slug":"ahead","title":"Ahead","kind":"task","labels":["bug"],"ahead_of":["z"]},` +
		`{"id":2,"slug":"landed","title":"Landed","kind":"task","labels":["bug"],"status":"done"},` +
		`{"id":3,"slug":"unreadable","title":"Unreadable","kind":"note","labels":["dossier"]},` +
		`{"id":4,"slug":"cancelling","title":"Cancelling","kind":"task","labels":["bug"]},` +
		`{"id":5,"slug":"paused","title":"Paused","kind":"task","labels":["bug"]},` +
		`{"id":6,"slug":"broken","title":"Broken","kind":"task","labels":["bug"]}]}`
	writeTextFile(t, filepath.Join(h.BoardDir(), "board.json"), board)
	if err := shedrun.WriteLandedCommit(prime, "landed", shedrun.LandedCommit{Commit: "abc123", EmptyDiff: true}); err != nil {
		t.Fatalf("WriteLandedCommit() = %v; want nil", err)
	}
	// "landed" ran the motif recipe, and "unlanded" another one.
	for slug, recipe := range map[string]string{"landed": shedrun.RecipeMotif, "unlanded": shedrun.RecipeTapestry} {
		if err := shedrun.WriteChildRecipe(prime, slug, recipe); err != nil {
			t.Fatalf("WriteChildRecipe(%s) = %v; want nil", slug, err)
		}
	}
	// A directory where the landed-commit file belongs makes the read fail for a reason other than a missing file.
	if err := os.MkdirAll(shedrun.LandedCommitFile(prime, "unreadable"), 0o755); err != nil {
		t.Fatalf("make the landed-commit path a directory: %v", err)
	}

	pauseRecord := filepath.Join(t.TempDir(), "pause.json")
	geom := dobbyengine.Geometry{BoardDir: h.BoardDir()}
	listRuns := func() ([]dobbyengine.RunView, error) {
		return battencli.DobbyRuns(prime, geom, battencli.NewDobbyParents(prime), pauseRecord, runpusher.StartIfAhead)
	}

	// The subtests share the hub and its marker state, so they run in sequence.
	t.Run("EachRunsPlaceAgainstItsLandRowAndItsPairAndItsChildStatusAtThePairsAnchor", func(t *testing.T) {
		views, err := listRuns()
		if err != nil {
			t.Fatalf("DobbyRuns() = _, %v; want nil", err)
		}
		bySlug := map[string]dobbyengine.RunView{}
		for _, view := range views {
			bySlug[view.Slug] = view
		}

		type landing struct {
			pastLand, landed        bool
			commit                  string
			emptyLanding            bool
			entryEnded, pairPresent bool
			cancelMarker            bool
			motif, dossier          bool
			aheadMarked, depPending bool
		}
		type judged struct {
			run    runfsm.State
			answer runfsm.Answer
			reason runfsm.Reason
		}
		wantJudged := map[string]judged{
			"ahead":      {runfsm.Running, runfsm.AnswerAct, ""},
			"paused":     {runfsm.Paused, runfsm.AnswerWait, runfsm.ReasonPaused},
			"cancelling": {runfsm.Cancelling, runfsm.AnswerWait, runfsm.ReasonCancelling},
		}
		for slug, want := range wantJudged {
			view := bySlug[slug]
			if got := (judged{view.Run, view.Verdict.Answer, view.Verdict.Reason}); got != want {
				t.Errorf("DobbyRuns() %s Run, Verdict = %+v; want %+v", slug, got, want)
			}
		}
		wantLandings := map[string]landing{
			"ahead":      {pairPresent: true, aheadMarked: true},
			"paused":     {pairPresent: true},
			"cancelling": {pairPresent: true, cancelMarker: true},
			"landed":     {pastLand: true, landed: true, commit: "abc123", emptyLanding: true, entryEnded: true, motif: true},
			"unlanded":   {pastLand: true, entryEnded: true, pairPresent: true},
			"unreadable": {pastLand: true, landed: true, dossier: true},
			"pairless":   {pastLand: true, entryEnded: true},
		}
		gotLandings := map[string]landing{}
		for slug := range wantLandings {
			view := bySlug[slug]
			gotLandings[slug] = landing{view.PastLand, view.Landed, view.LandingCommit, view.EmptyLanding, view.EntryEnded, view.PairPresent, view.CancelMarker, view.Motif, view.Dossier, view.AheadMarked, view.DependencyPending}
		}
		if !reflect.DeepEqual(gotLandings, wantLandings) {
			t.Errorf("DobbyRuns() land readings = %+v; want %+v", gotLandings, wantLandings)
		}

		wantReached := map[string]bool{"teardown": true, "finalizedkid": true, "paused": false, "running": false}
		gotReached := map[string]bool{}
		for slug := range wantReached {
			gotReached[slug] = bySlug[slug].ReachedParent
		}
		if !reflect.DeepEqual(gotReached, wantReached) {
			t.Errorf("DobbyRuns() ReachedParent = %v; want %v", gotReached, wantReached)
		}

		wantModified := map[string]bool{"moved": true, "broken": false}
		gotModified := map[string]bool{}
		for slug := range wantModified {
			gotModified[slug] = !bySlug[slug].ChildStatusModified.IsZero()
		}
		if !reflect.DeepEqual(gotModified, wantModified) {
			t.Errorf("DobbyRuns() child status seen = %v; want %v", gotModified, wantModified)
		}

		requestPath := filepath.Join(h.Path, "hibernate", "request.json")
		dirs := dobbyWatchDirs(prime, pauseRecord, h.BoardDir(), requestPath)()
		if request := dirs[filepath.Dir(requestPath)]; !slices.Equal(request.names, []string{"request.json"}) || request.slug != "" {
			t.Errorf("dobbyWatchDirs() = %v; want the hibernate request's directory with its file name, naming no run", dirs)
		}
		if moved, listed := dirs[filepath.Dir(movedStatus)]; !listed || moved.slug != "moved" {
			t.Errorf("dobbyWatchDirs() = %v; want the moved pair's status directory %s naming the run moved", dirs, filepath.Dir(movedStatus))
		}
		if battenDir := dirs[filepath.Dir(shedrun.StatusFile(prime, "moved"))]; battenDir.slug != "moved" {
			t.Errorf("dobbyWatchDirs() = %v; want the run directory of moved naming the run moved", dirs)
		}
		if _, listed := dirs[filepath.Dir(brokenStatus)]; !listed {
			t.Errorf("dobbyWatchDirs() = %v; want the other pair's status directory %s", dirs, filepath.Dir(brokenStatus))
		}
		if _, listed := dirs[filepath.Dir(shedrun.StatusFile(&lymcwd.Location{HubPath: h.Path, WorktreeName: "moved", AnchorRel: "."}, shedrun.SelfRunID))]; listed {
			t.Errorf("dobbyWatchDirs() = %v; want no status directory of the moved pair at the prime's anchor", dirs)
		}
	})

	t.Run("InvalidMarkerLeavesOnlyItsOwnPairOutOfTheRunsAndTheWatch", func(t *testing.T) {
		// The cache holds the parent of "broken" from before its marker turns invalid, as a running dobby's does.
		cached := battencli.NewDobbyParents(prime)
		if _, err := cached.Of("broken"); err != nil {
			t.Fatalf("Of(broken) = _, %v; want nil", err)
		}
		commitAnchorMarker(t, h, "broken", "../out")
		if _, err := cached.Of("broken"); err != nil {
			t.Fatalf("Of(broken) with an invalid marker = _, %v; want the cached parent", err)
		}

		pairs, err := battencli.DobbyPairSlugs(prime, geom, cached)
		if err != nil || !slices.Contains(pairs, "ahead") || slices.Contains(pairs, "broken") {
			t.Errorf("DobbyPairSlugs() = %v, %v; want ahead and not broken, nil", pairs, err)
		}
		if _, err := hubgeom.DobbyStart(prime).Beams(); err != nil {
			t.Errorf("Beams() of the start = _, %v; want nil", err)
		}
		if _, err := hubgeom.LocalBeams(prime); err == nil {
			t.Errorf("LocalBeams() = _, nil; want the error of the pair with the invalid marker")
		}

		views, err := listRuns()
		if err != nil {
			t.Errorf("DobbyRuns() = _, %v; want the other runs", err)
		}
		var listed []string
		for _, view := range views {
			listed = append(listed, view.Slug)
		}
		slices.Sort(listed)
		want := []string{"ahead", "cancelling", "finalizedkid", "landed", "moved", "pairless", "paused", "running", "teardown", "unlanded", "unreadable"}
		if !slices.Equal(listed, want) {
			t.Errorf("DobbyRuns() lists %v; want every run but broken: %v", listed, want)
		}
		if _, err := battencli.MachineLandings(prime, battencli.NewDobbyParents(prime), []string{"m1"}); err != nil {
			t.Errorf("MachineLandings() = _, %v; want nil", err)
		}
		if _, err := battencli.HubSlots(prime, dobbyengine.Geometry{BoardDir: h.BoardDir(), Slug: "beam"}, battencli.NewDobbyParents(prime)); err != nil {
			t.Errorf("HubSlots() = _, %v; want nil", err)
		}
		tasks, err := battencli.DobbyTasks(prime, h.BoardDir(), battencli.NewDobbyParents(prime))
		if err != nil {
			t.Errorf("DobbyTasks() = _, %v; want the other tasks", err)
		}
		refused := map[string]bool{}
		for _, task := range tasks {
			refused[task.Slug] = task.StartRefusal != ""
		}
		if !refused["broken"] || refused["ahead"] {
			t.Errorf("DobbyTasks() refuses %v; want broken refused and ahead not", refused)
		}
		writeTextFile(t, filepath.Join(h.BoardDir(), "board.json"), strings.Replace(board,
			`"title":"Broken","kind":"task"`,
			`"title":"Broken","kind":"project","beam":true,"budget":{"hours":9,"runs":9,"evaluations":9},"goal_approved":"2026-10-01T08:00:00Z"`, 1))
		tasks, err = battencli.DobbyTasks(prime, h.BoardDir(), battencli.NewDobbyParents(prime))
		writeTextFile(t, filepath.Join(h.BoardDir(), "board.json"), board)
		if err != nil {
			t.Errorf("DobbyTasks() with a goal on broken = _, %v; want the other tasks", err)
		}
		if !slices.ContainsFunc(tasks, func(task dobbyengine.TaskView) bool { return task.Slug == "broken" && task.OwnedElsewhere }) {
			t.Errorf("DobbyTasks() with a goal on broken = %+v; want broken read as owned elsewhere", tasks)
		}

		dirs := dobbyWatchDirs(prime, pauseRecord, h.BoardDir(), "")()
		if _, listed := dirs[filepath.Dir(movedStatus)]; !listed {
			t.Errorf("dobbyWatchDirs() = %v; want the moved pair's status directory %s", dirs, filepath.Dir(movedStatus))
		}
		if _, listed := dirs[filepath.Dir(brokenStatus)]; listed {
			t.Errorf("dobbyWatchDirs() = %v; want the pair with the invalid marker left out", dirs)
		}
	})

	t.Run("BoltHoldCallerEntryReadsHeldAndAnOperatorEntryDoesNot", func(t *testing.T) {
		commitAnchorMarker(t, h, "broken", ".")
		for _, row := range []struct {
			caller   string
			wantHeld bool
		}{
			{pauserecord.BoltHoldCaller, true},
			{"EXTERNAL", false},
		} {
			content, err := json.Marshal(pauserecord.Record{Live: []pauserecord.Entry{{Scope: "moved", Caller: row.caller, PausedAt: time.Now()}}})
			if err != nil {
				t.Fatalf("marshal the pause record: %v", err)
			}
			writeTextFile(t, pauseRecord, string(content))
			views, err := listRuns()
			if err != nil {
				t.Fatalf("DobbyRuns() = _, %v; want nil", err)
			}
			for _, view := range views {
				if view.Slug == "moved" && (!view.Covered || view.Held != row.wantHeld) {
					t.Errorf("caller %q: moved view Covered, Held = %v, %v; want true, %v", row.caller, view.Covered, view.Held, row.wantHeld)
				}
				if view.Slug == "broken" && (view.Covered || view.Held) {
					t.Errorf("caller %q: broken view Covered, Held = %v, %v; want false, false", row.caller, view.Covered, view.Held)
				}
			}
		}
	})

	t.Run("LandingsCountOnlyThisMachine", func(t *testing.T) {
		const landDone = `{"history":[{"producer":"Land","outcome":"done","output":"","at":"2026-10-27T10:00:00Z"%s}]}`
		for slug, machine := range map[string]string{"here": `,"machine":"m1"`, "renamed": `,"machine":"m0"`, "elsewhere": `,"machine":"m2"`, "unstamped": ""} {
			seedBattenRun(t, prime, slug)
			writeTextFile(t, shedrun.StatusFile(prime, slug), fmt.Sprintf(landDone, machine))
		}

		got, err := battencli.DobbyLandings(prime, dobbyengine.Geometry{}, battencli.NewDobbyParents(prime), []string{"m1", "m0"})
		slices.Sort(got)
		if err != nil || !reflect.DeepEqual(got, []string{"here", "renamed"}) {
			t.Errorf("DobbyLandings([m1 m0]) = %v, %v; want [here renamed], nil", got, err)
		}

		// A beam's geometry reads no run whose parent is the prime;
		// the machine-wide read lists them whatever their parent.
		got, err = battencli.DobbyLandings(prime, dobbyengine.Geometry{Slug: "beam"}, battencli.NewDobbyParents(prime), []string{"m1", "m0"})
		if err != nil || len(got) != 0 {
			t.Errorf("DobbyLandings(beam geometry) = %v, %v; want none, nil", got, err)
		}
		got, err = battencli.MachineLandings(prime, battencli.NewDobbyParents(prime), []string{"m1", "m0"})
		slices.Sort(got)
		if err != nil || !reflect.DeepEqual(got, []string{"here", "renamed"}) {
			t.Errorf("MachineLandings([m1 m0]) = %v, %v; want [here renamed], nil", got, err)
		}
	})

	t.Run("RelayRunStateReadsWhetherTheEscalatedRoundOfAnAwaitingBouncerHoldsADecision", func(t *testing.T) {
		const bouncerRow = "Code-Bouncer"
		const decided = "---\nround: 1\ndecision: accept\ncause: budget\nsettled: false\n---\n"
		const escalationRecord = "---\nround: 1\ncause: budget\n---\nbrief\n"
		subdir, isBouncer, err := loomrecipe.BouncerRunSubdir(bouncerRow)
		if err != nil || !isBouncer {
			t.Fatalf("BouncerRunSubdir(%q) = %q, %v, %v; want a run_subdir", bouncerRow, subdir, isBouncer, err)
		}
		pair, err := pairLocation(prime, "unlanded")
		if err != nil {
			t.Fatalf("pairLocation(unlanded) = _, %v; want nil", err)
		}
		runDir := filepath.Join(loomengine.LoomReviewsDir(pair), subdir)
		tests := []struct {
			name  string
			state string
			// decisionFile is the round-1 circling decision file's content;
			// empty leaves it absent.
			decisionFile string
			want         bool
		}{
			{"Decided", "awaiting", decided, true},
			{"Undecided", "awaiting", "", false},
			{"Malformed", "awaiting", "accept\n", false},
			{"Running", "running", decided, false},
		}
		for _, tt := range tests {
			if err := os.RemoveAll(runDir); err != nil {
				t.Fatalf("clear the review run directory: %v", err)
			}
			files := map[string]string{
				shedrun.StatusFile(pair, shedrun.SelfRunID):                       `{"state":"` + tt.state + `","current_producer":"` + bouncerRow + `"}`,
				filepath.Join(runDir, "round-1", "reviewer", "round-1-review.md"): "review\n",
				filepath.Join(runDir, "round-1-escalation.md"):                    escalationRecord,
			}
			if tt.decisionFile != "" {
				files[filepath.Join(runDir, "round-1-circling-decision.md")] = tt.decisionFile
			}
			for path, content := range files {
				writeTextFile(t, path, content)
			}

			got, found, err := pairRunState(prime)("unlanded")

			if err != nil || !found || got.EscalationDecided != tt.want {
				t.Errorf("%s: pairRunState(unlanded) = %+v, %v, %v; want EscalationDecided %v, found, nil", tt.name, got, found, err, tt.want)
			}
		}
	})

	t.Run("UnreadableChildRecipeMarksOnlyItsOwnRunUnread", func(t *testing.T) {
		before, err := listRuns()
		if err != nil {
			t.Fatalf("DobbyRuns() = _, %v; want nil", err)
		}
		recipe := shedrun.ChildRecipeFile(prime, "ahead")
		if err := os.MkdirAll(recipe, 0o755); err != nil {
			t.Fatalf("make the child-recipe path a directory: %v", err)
		}

		views, err := listRuns()
		if err != nil || len(views) != len(before) {
			t.Fatalf("DobbyRuns() with an unreadable child recipe = %d runs, %v; want all %d", len(views), err, len(before))
		}
		for _, view := range views {
			if view.Slug == "ahead" {
				if !strings.Contains(view.Unread, recipe) {
					t.Errorf("DobbyRuns() ahead Unread = %q; want it to name %s", view.Unread, recipe)
				}
			} else if view.Unread != "" {
				t.Errorf("DobbyRuns() %s Unread = %q; want none", view.Slug, view.Unread)
			}
		}
	})
}

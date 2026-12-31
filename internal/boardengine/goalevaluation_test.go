// goalevaluation_test.go covers when an evaluation of an approved goal is filed and who answers its checks.
// It also covers what the answers settle and how the board files show it.

package boardengine_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStandingOf(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const pass, fail, skip = boardengine.AnswerPassed, boardengine.AnswerFailed, boardengine.AnswerNotTried
	approved := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	goal, err := boardengine.ParseGoal(goalBody)
	if err != nil {
		t.Fatalf("ParseGoal() error = %v; want nil", err)
	}
	tests := []struct {
		name string
		// rounds holds the answers to M1, a must, and S1, a should, of each evaluation, oldest first.
		rounds   [][2]string
		accepted bool
		// limit is the budget's limit on evaluations without progress, zero for none set.
		limit int
		// beam makes the project a beam.
		// met is whether every check is met while the parent branch keeps the goal from being reached.
		// parentIn names the evaluation the parent was in for.
		// mergedAfter counts the rounds before a merge of the parent ran.
		beam, met   bool
		parentIn    string
		mergedAfter int
		// unlanded is whether that merge never landed.
		unlanded bool
		// polishedAfter counts the rounds before the polish round began, and polished names the notes it took.
		// polishing is whether that round keeps the goal from being reached.
		polishedAfter int
		polished      []string
		polishing     bool
		// body is the project's body now, goalBody when empty.
		body             string
		reached, stalled bool
		// lastTry is whether one more evaluation without progress stops the work.
		lastTry bool
		// first is the check listed first, and regressed and stuck name the checks marked so.
		first            string
		regressed, stuck []string
	}{
		{name: "NothingEvaluated", first: "M1"},
		{name: "EveryCheckPassed", rounds: [][2]string{{pass, pass}}, reached: true, first: "M1"},
		{name: "EveryCheckOfABeamPassed", beam: true, rounds: [][2]string{{pass, pass}}, met: true, first: "M1"},
		{name: "EveryCheckOfABeamPassedWithTheParentIn", beam: true, parentIn: "a", rounds: [][2]string{{pass, pass}}, reached: true, first: "M1"},
		{name: "TheParentWasInForAnEarlierRound", beam: true, parentIn: "a", rounds: [][2]string{{pass, pass}, {pass, pass}}, met: true, first: "M1"},
		{name: "TheParentCameInAfterEveryCheckPassed", beam: true, mergedAfter: 1, rounds: [][2]string{{pass, pass}, {pass, pass}}, reached: true, first: "M1"},
		{name: "TheParentCameInBeforeEveryCheckPassed", beam: true, mergedAfter: 1, rounds: [][2]string{{pass, fail}, {pass, pass}}, met: true, first: "M1"},
		{name: "TheParentMergeNeverLanded", beam: true, mergedAfter: 1, unlanded: true, rounds: [][2]string{{pass, pass}, {pass, pass}}, met: true, first: "M1"},
		{name: "ThePolishRoundHasWorkLeft", beam: true, parentIn: "a", polishedAfter: 1, polished: []string{"wish"}, rounds: [][2]string{{pass, pass}}, polishing: true, first: "M1"},
		{name: "ThePolishRoundTookNothing", polishedAfter: 1, rounds: [][2]string{{pass, pass}}, reached: true, first: "M1"},
		{name: "EveryCheckPassedAfterThePolishRound", polishedAfter: 1, polished: []string{"wish"}, rounds: [][2]string{{pass, pass}, {pass, pass}}, reached: true, first: "M1"},
		{name: "ACheckFailedAfterThePolishRound", limit: 1, polishedAfter: 1, polished: []string{"wish"}, rounds: [][2]string{{pass, pass}, {pass, fail}}, lastTry: true, first: "S1", regressed: []string{"S1"}},
		{name: "ACheckFailedTwiceAfterThePolishRound", limit: 1, polishedAfter: 1, polished: []string{"wish"}, rounds: [][2]string{{pass, pass}, {pass, fail}, {pass, fail}}, stalled: true, first: "S1", regressed: []string{"S1"}},
		{name: "AShouldFailed", rounds: [][2]string{{pass, fail}}, first: "S1"},
		{name: "AnAcceptedShouldFailed", rounds: [][2]string{{pass, fail}}, accepted: true, reached: true, first: "M1"},
		{name: "AMustNotTried", rounds: [][2]string{{skip, pass}}, first: "M1"},
		{name: "ACheckThatPassedBeforeComesFirst", rounds: [][2]string{{fail, pass}, {fail, fail}}, lastTry: true, first: "S1", regressed: []string{"S1"}, stuck: []string{"M1"}},
		{name: "OneRoundWithoutProgressAfterTheFirst", rounds: [][2]string{{fail, fail}, {fail, fail}}, lastTry: true, first: "M1", stuck: []string{"M1"}},
		{name: "TwoRoundsWithoutProgress", rounds: [][2]string{{fail, fail}, {fail, fail}, {fail, fail}}, stalled: true, first: "M1", stuck: []string{"M1"}},
		{name: "OneRoundWithoutProgressAtALimitOfOne", limit: 1, rounds: [][2]string{{fail, fail}, {fail, fail}}, stalled: true, first: "M1", stuck: []string{"M1"}},
		{name: "TwoRoundsWithoutProgressAtALimitOfThree", limit: 3, rounds: [][2]string{{fail, fail}, {fail, fail}, {fail, fail}}, lastTry: true, first: "M1", stuck: []string{"M1"}},
		{name: "ThreeRoundsWithoutProgressAtALimitOfThree", limit: 3, rounds: [][2]string{{fail, fail}, {fail, fail}, {fail, fail}, {fail, fail}}, stalled: true, first: "M1", stuck: []string{"M1"}},
		{name: "ProgressInTheLastRoundButOne", rounds: [][2]string{{fail, fail}, {fail, pass}, {fail, pass}}, lastTry: true, first: "M1", stuck: []string{"M1"}},
		{name: "ProgressTooLongAgo", rounds: [][2]string{{fail, fail}, {fail, pass}, {fail, pass}, {fail, pass}}, stalled: true, first: "M1", stuck: []string{"M1"}},
		{name: "ACheckTriedAgainIsNoProgress", rounds: [][2]string{{pass, fail}, {skip, fail}, {pass, fail}}, stalled: true, first: "S1"},
		{name: "ACheckFirstTriedIsNoProgress", rounds: [][2]string{{skip, fail}, {skip, fail}, {pass, fail}}, stalled: true, first: "S1"},
		{name: "AnAnswerToAnotherWordingCountsNoMore", rounds: [][2]string{{pass, pass}}, body: strings.Replace(goalBody, "exit code 0", "exit code 1", 1), first: "M1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			project := boardengine.Task{
				Slug: "game", Kind: boardengine.KindProject, Body: goalBody, GoalApproved: approved,
				Budget: &boardengine.GoalBudget{Hours: 100, Runs: 100, Evaluations: 100, EvaluationsWithoutProgress: tt.limit},
				Beam:   tt.beam, GoalParentIn: tt.parentIn,
			}
			if tt.mergedAfter > 0 {
				project.GoalRuns = []boardengine.GoalRun{{Slug: "game" + fabriclayout.MergeTaskSuffix, At: approved.Add(time.Duration(tt.mergedAfter)*time.Hour + time.Minute), Landed: !tt.unlanded}}
			}
			if tt.polishedAfter > 0 {
				project.GoalPolish = &boardengine.GoalPolish{At: approved.Add(time.Duration(tt.polishedAfter)*time.Hour + time.Minute), Notes: tt.polished}
			}
			if tt.body != "" {
				project.Body = tt.body
			}
			if tt.accepted {
				project.GoalAccepted = []boardengine.AcceptedCheck{{Check: "S1"}}
			}
			for i, round := range tt.rounds {
				project.GoalEvaluations = append(project.GoalEvaluations, boardengine.GoalEvaluation{
					Slug: string(rune('a' + i)), At: approved.Add(time.Duration(i+1) * time.Hour),
					Answers: []boardengine.CheckAnswer{{Check: goal.Checks[0], Answer: round[0]}, {Check: goal.Checks[1], Answer: round[1]}},
				})
			}

			got, err := boardengine.StandingOf(project)

			if err != nil {
				t.Fatalf("StandingOf() error = %v; want nil", err)
			}
			var regressed, stuck []string
			for _, check := range got.Checks {
				if check.Regressed {
					regressed = append(regressed, check.Check)
				}
				if check.Stuck {
					stuck = append(stuck, check.Check)
				}
			}
			if got.Reached != tt.reached || got.Stalled != tt.stalled || got.Checks[0].Check != tt.first {
				t.Errorf("reached, stalled, first = %v, %v, %s; want %v, %v, %s", got.Reached, got.Stalled, got.Checks[0].Check, tt.reached, tt.stalled, tt.first)
			}
			if !slices.Equal(regressed, tt.regressed) || !slices.Equal(stuck, tt.stuck) {
				t.Errorf("regressed %v, stuck %v; want %v, %v", regressed, stuck, tt.regressed, tt.stuck)
			}
			if asks := strings.Contains(got.String(), "a clearly different solution"); asks != tt.lastTry {
				t.Errorf("String() = %q; want it to ask for a different solution: %v", got, tt.lastTry)
			}
			if limits := boardengine.UsedUpLimits(project, approved); (len(limits) == 1) != tt.stalled {
				t.Errorf("UsedUpLimits() = %v; want one limit exactly when the work has stalled", limits)
			}

			mark, late := "GOAL: working towards it", "GOAL: stopped by the limit on hours, 200 of 100"
			switch {
			case tt.reached:
				mark, late = "GOAL: reached", "GOAL: reached"
			case tt.met:
				mark = "GOAL: every check met, and the parent branch still to be brought in"
			case tt.polishing:
				mark = "GOAL: every check met, and the known bugs and enhancements still to be settled"
			case tt.stalled:
				rounds := map[int]string{0: "2", 1: "1", 3: "3"}[tt.limit]
				mark = "GOAL: stopped by " + rounds + " evaluations in a row without progress"
				late += " and " + rounds + " evaluations in a row without progress"
			}
			project.Handle, project.Title = "P1", "Game"
			heading := "# P1 Game · "
			if tt.beam {
				heading += "BEAM · self-driven · "
			}
			for at, want := range map[time.Time]string{approved.Add(9 * time.Hour): mark, approved.Add(200 * time.Hour): late} {
				files, err := boardengine.Render([]boardengine.Task{project}, "", nil, viewOutputs, at)
				if err != nil {
					t.Fatalf("Render() error = %v; want nil", err)
				}
				page := files["project-game.md"]
				if !strings.Contains(files["README.md"], " · "+want+"\n") || !strings.HasPrefix(page, heading+want+"\n") {
					t.Errorf("README.md = %q, project-game.md = %q; want the mark %q in both headings", files["README.md"], page, want)
				}
				if untried := strings.Contains(page, "No check has been tried yet"); untried != (len(tt.rounds) == 0) {
					t.Errorf("project-game.md = %q; want it to say that no check has been tried exactly before the first evaluation", page)
				}
				used := fmt.Sprintf("Used of the budget: 9 of 100 hours, %d of 100 runs and 0 of 100 evaluations.", len(project.GoalRuns))
				if at.Equal(approved.Add(9*time.Hour)) && !strings.Contains(page, used) {
					t.Errorf("project-game.md = %q; want %q", page, used)
				}
				if progress := "1 of 1 must checks and 0 of 1 should checks have passed"; tt.name == "AShouldFailed" &&
					(!strings.Contains(files["README.md"], progress) || !strings.Contains(page, "- S1, a should: failed · ")) {
					t.Errorf("README.md = %q, project-game.md = %q; want %q and the failed check", files["README.md"], page, progress)
				}
			}
		})
	}
}

func TestEvaluationRounds(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// One sequence with no subtests, since each step builds on the board the one before left.
	now := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	const evaluation = "game-eval-2610011000"
	var boardPath string
	boardOf := func(strandName string) *boardengine.Board {
		return newProjectBoard(t, func(cfg *boardengine.Config) {
			if boardPath == "" {
				boardPath = cfg.Path
			}
			cfg.Path, cfg.StrandName, cfg.HubShortname = boardPath, strandName, "ly"
			cfg.Types = append(cfg.Types, boardengine.Label{Name: boardengine.LabelResearch})
			cfg.Clock = func() time.Time { return now }
		})
	}
	operator := boardOf("")
	body, err := json.Marshal(goalBody)
	if err != nil {
		t.Fatal(err)
	}
	seedBoardJSON(t, boardPath,
		`{"id":0,"slug":"game","title":"Game","kind":"project","labels":["bug"],"beam":true,"body":`+string(body)+
			`,"budget":{"hours":100,"runs":100,"evaluations":9},"goal_approved":"2026-10-01T06:00:00Z"}`,
		`{"id":1,"slug":"levels","title":"Levels","kind":"project","labels":["bug"],"project":"game"}`,
		`{"id":2,"slug":"build","title":"Build","kind":"task","labels":["bug"],"project":"levels"}`,
		`{"id":3,"slug":"gap","title":"Gap","kind":"note","labels":["bug"],"project":"game","goal_need":"needed"}`,
		`{"id":4,"slug":"later","title":"Later","kind":"task","labels":["bug"],"project":"game","parked":"not now"}`,
		`{"id":5,"slug":"mailed","title":"Mailed","kind":"note","labels":["bug"],"project":"game","goal_need":"can_wait","outsider_text":true}`,
		`{"id":6,"slug":"dropped","title":"Dropped","kind":"task","labels":["bug"],"project":"game","status":"abandoned"}`,
	)
	do := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	files := func(when, want string) {
		t.Helper()
		if got, err := operator.FileEvaluation("game", now); err != nil || got != want {
			t.Fatalf("FileEvaluation() %s = %q, %v; want %q", when, got, err, want)
		}
	}
	done, starting := boardengine.StatusDone, "starting · Worktree-Create"
	start := func(slug string) {
		t.Helper()
		if claimed, err := operator.ClaimRunStart(slug, starting); err != nil || !claimed {
			t.Fatalf("ClaimRunStart(%s) = %v, %v; want it claimed", slug, claimed, err)
		}
	}
	refuses := func(what string, err error, want string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error = %v; want a refusal naming %q", what, err, want)
		}
	}

	approved := boardengine.Task{
		Slug: "game", Kind: boardengine.KindProject, Body: goalBody, GoalApproved: now,
		Budget: &boardengine.GoalBudget{Hours: 100, Runs: 100, Evaluations: 9},
	}
	for recipe, want := range map[string]bool{shedrun.RecipeMotif: false, shedrun.RecipeDarn: true} {
		landed := boardengine.Task{Slug: "first", Kind: boardengine.KindTask, Recipe: recipe, Project: "game", Status: &done}
		if got := boardengine.NewReading([]boardengine.Task{approved, landed}, boardengine.ForeignRecord{}).Goals().RoundOf(approved, now); got.Due != want {
			t.Errorf("RoundOf() after a done %s task alone: Due = %v; want %v", recipe, got.Due, want)
		}
	}

	// released adds a task under game and releases it.
	released := func(slug string) {
		t.Helper()
		_, err := operator.UpsertTask(map[string]any{"slug": slug, "title": slug, "kind": boardengine.KindTask, "labels": []string{"bug"}, "project": "game", "recipe": "darn"})
		do(err)
		do(operator.SetStatus(slug, nil))
	}
	note := func(b *boardengine.Board, slug, label, need string) {
		t.Helper()
		_, err := b.UpsertTask(map[string]any{"slug": slug, "title": slug, "labels": []string{label}, "project": "game", "goal_need": need})
		do(err)
	}

	files("with a task to run", "")
	start("build")
	do(operator.SetStatus("build", &done))
	files("with a needed note open", "")
	do(operator.SetStatus("gap", &done))
	released("side")
	start("side")
	_, err = operator.UpsertTask(map[string]any{"slug": "side", "parked": "held"})
	do(err)
	files("with a parked task that runs", "")
	do(operator.SetStatus("side", &done))
	now = now.Add(2 * time.Hour)
	files("with nothing left but a parked and an abandoned task", evaluation)
	task, _, err := operator.GetTask(evaluation)
	if err != nil || !task.Evaluation || !boardengine.IsEmptyStatus(task.Status) || task.Profile != runprofile.EvaluationProfile || task.Project != "game" {
		t.Fatalf("the evaluation filed = %+v, %v; want it released in game with the evaluation profile", task, err)
	}
	files("while the evaluation is open", "")
	// A run that starts after the filing is not in the branch the evaluation tries.
	now = now.Add(time.Minute)
	released("race")
	start("race")
	now = now.Add(time.Minute)
	start(evaluation)

	evaluator, orch := boardOf("ly:"+evaluation+":darn"), boardOf("ly:orch")
	note(evaluator, "wish", "bug", boardengine.GoalNeedCanWait)
	note(evaluator, "hole", "bug", boardengine.GoalNeedNeeded)
	note(evaluator, "device", boardengine.UserType, boardengine.GoalNeedNeeded)
	note(evaluator, "unmarked", "bug", "")
	passed := boardengine.GivenAnswer{Check: "M1", Answer: boardengine.AnswerPassed, Evidence: "exit code 0"}
	failed := boardengine.GivenAnswer{Check: "S1", Answer: boardengine.AnswerFailed, Evidence: "no screen"}
	record := func(b *boardengine.Board, given ...boardengine.GivenAnswer) error {
		_, _, err := b.RecordEvaluation(given)
		return err
	}
	refuses("an answer from the orch", record(orch, passed, failed), "ly:orch")
	refuses("an answer from another run", record(boardOf("ly:build:darn"), passed, failed), "ly:build:darn")
	refuses("a check left out", record(evaluator, passed), "S1")
	refuses("an answer with no evidence", record(evaluator, passed, boardengine.GivenAnswer{Check: "S1", Answer: boardengine.AnswerFailed}), "evidence")
	refuses("an answer over an unmarked note", record(evaluator, passed, failed), "unmarked")
	note(evaluator, "unmarked", "bug", boardengine.GoalNeedCanWait)
	do(record(evaluator, passed, failed))
	game, _, err := operator.GetTask("game")
	do(err)
	latest, _ := game.LatestEvaluation()
	if latest.Slug != evaluation || len(latest.Findings) != 4 || len(latest.Answers) != 2 {
		t.Errorf("the evaluation recorded = %+v; want both answers and every finding", latest)
	}

	promote := func(b *boardengine.Board, slug string) error {
		_, err := b.PromoteTo(slug, "", "", nil)
		return err
	}
	refuses("a task of a note that can wait", promote(orch, "wish"), "wish")
	_, _, err = orch.MergeTasks([]string{"wish"}, map[string]any{"slug": "hole", "kind": "task"}, nil)
	refuses("a merge of a note that can wait into a task", err, "wish")
	do(promote(orch, "hole"))
	_, err = orch.UpsertTask(map[string]any{"slug": "rig", "title": "rig", "labels": []string{"bug"}, "project": "game",
		"goal_need": boardengine.GoalNeedNeeded, "body": boardengine.SetupHeading + "\n\nInstall the runtime.\n"})
	do(err)
	refuses("a task of a setup step", promote(orch, "rig"), "rig")
	do(orch.SetStatus("rig", &done))

	do(operator.SetStatus(evaluation, &done))
	do(operator.SetStatus("hole", &done))
	do(operator.SetStatus("race", &done))
	now = now.Add(time.Hour)
	const again = "game-eval-2610011102"
	files("with the operator's step open", "")
	held, err := operator.ListTasksFull()
	do(err)
	pages, err := boardengine.Render(held, "", nil, viewOutputs, now)
	do(err)
	if page := pages["project-game.md"]; !strings.Contains(page, "GOAL: stopped by a step only the operator can take, device\n") {
		t.Errorf("project-game.md with the operator's step open = %q; want it to name the step device", page)
	}
	do(operator.SetStatus("device", &done))
	files("after a run that started before the evaluation did", again)
	second, _, err := operator.GetTask(again)
	if err != nil || !strings.Contains(second.Body, "- S1, a should: failed last time") || !strings.Contains(second.Body, "`wish`") {
		t.Errorf("the second evaluation's body = %q, %v; want the failed check and the finding wish", second.Body, err)
	}

	start(again)
	evaluator = boardOf("ly:" + again + ":darn")
	note(evaluator, "cable", boardengine.UserType, boardengine.GoalNeedNeeded)
	do(record(evaluator, passed, failed))
	do(operator.SetStatus(again, &done))
	now = now.Add(time.Hour)
	files("with the operator's step open again", "")
	do(operator.SetStatus("cable", &done))
	const third, polished, mended, last = "game-eval-2610011202", "game-eval-2610011302", "game-eval-2610011402", "game-eval-2610011502"
	files("once the step the goal needs is done", third)

	roundOf := func() boardengine.GoalRound {
		t.Helper()
		entries, err := operator.ListTasksFull()
		do(err)
		game, _, err := operator.GetTask("game")
		do(err)
		return boardengine.NewReading(entries, boardengine.ForeignRecord{}).Goals().RoundOf(game, now)
	}
	needs := func(when string, want map[string]string) {
		t.Helper()
		for slug, need := range want {
			if entry, _, err := operator.GetTask(slug); err != nil || entry.GoalNeed != need {
				t.Errorf("goal_need of %s %s = %q, %v; want %q", slug, when, entry.GoalNeed, err, need)
			}
		}
	}
	passedToo := boardengine.GivenAnswer{Check: "S1", Answer: boardengine.AnswerPassed, Evidence: "a screen"}

	// Every check is met, so the known bugs are settled before the parent is brought in.
	note(operator, "study", boardengine.LabelResearch, boardengine.GoalNeedCanWait)
	note(operator, "shelved", "bug", boardengine.GoalNeedCanWait)
	_, err = operator.UpsertTask(map[string]any{"slug": "shelved", "parked": "not now"})
	do(err)
	note(operator, "skipped", "bug", boardengine.GoalNeedCanWait)
	_, err = operator.UpsertTask(map[string]any{"slug": "skipped", "triage_skip": "needs a device"})
	do(err)
	// Neither study, left out of the round, nor a parked note becomes a task, so no bug that waits on one would.
	note(operator, "halted", "bug", boardengine.GoalNeedNeeded)
	_, err = operator.UpsertTask(map[string]any{"slug": "halted", "parked": "not now"})
	do(err)
	for slug, blocker := range map[string]string{"blocked": "study", "behind": "halted"} {
		note(operator, slug, "bug", boardengine.GoalNeedCanWait)
		_, err = operator.UpsertTask(map[string]any{"slug": slug, "depends_on": []string{blocker}})
		do(err)
	}
	start(third)
	do(record(boardOf("ly:"+third+":darn"), passed, passedToo))
	do(operator.SetStatus(third, &done))
	files("with the notes of the polish round open", "")
	needs("in the polish round", map[string]string{
		"wish": boardengine.GoalNeedNeeded, "unmarked": boardengine.GoalNeedNeeded, "study": boardengine.GoalNeedCanWait,
		"shelved": boardengine.GoalNeedCanWait, "skipped": boardengine.GoalNeedCanWait, "mailed": boardengine.GoalNeedCanWait,
		"blocked": boardengine.GoalNeedCanWait, "behind": boardengine.GoalNeedCanWait,
	})
	if round := roundOf(); round.Reached || round.ParentDue || strings.Contains(round.Result, "merge-parent") {
		t.Errorf("RoundOf() in the polish round = %+v; want the goal not reached and nothing asked of the parent", round)
	}
	note(operator, "late", "bug", boardengine.GoalNeedCanWait)
	// No run counts in the round, so the round alone makes the next evaluation due.
	do(promote(orch, "wish"))
	do(operator.SetStatus("wish", &done))
	do(operator.SetStatus("unmarked", &done))
	now = now.Add(time.Hour)
	files("once the notes of the polish round are done", polished)
	if task, _, err := operator.GetTask(polished); err != nil || !strings.Contains(task.Body, "- M1, a must") || !strings.Contains(task.Body, "- S1, a should") {
		t.Errorf("the evaluation after the polish round = %q, %v; want every check", task.Body, err)
	}

	// A check the polish broke is work the goal needs, and no second round starts once it is mended.
	start(polished)
	do(record(boardOf("ly:"+polished+":darn"), passed, failed))
	do(operator.SetStatus(polished, &done))
	files("with a check broken in the polish round", "")
	released("mend")
	start("mend")
	do(operator.SetStatus("mend", &done))
	now = now.Add(time.Hour)
	files("once the broken check is mended", mended)
	start(mended)
	do(record(boardOf("ly:"+mended+":darn"), passed, passedToo))
	do(operator.SetStatus(mended, &done))
	needs("after the polish round", map[string]string{"late": boardengine.GoalNeedCanWait})

	// The parent is then brought in once, and only the musts are tried again.
	files("with every check met", "")
	if round := roundOf(); round.Reached || !round.ParentDue {
		t.Errorf("RoundOf() with every check of a beam met = %+v; want the parent due and the goal not reached", round)
	}
	const merge = "game" + fabriclayout.MergeTaskSuffix
	released(merge)
	start(merge)
	do(operator.SetStatus(merge, &done))
	now = now.Add(time.Hour)
	files("once the parent is brought in", last)
	if task, _, err := operator.GetTask(last); err != nil || !strings.Contains(task.Body, "- M1, a must") || strings.Contains(task.Body, "S1") {
		t.Errorf("the evaluation after the merge = %q, %v; want the must alone", task.Body, err)
	}
	start(last)
	do(record(boardOf("ly:"+last+":darn"), passed))
	if round := roundOf(); !round.Reached {
		t.Errorf("RoundOf() after the musts passed on the merged result = %+v; want the goal reached", round)
	}

	// With nothing to take the goal is reached at once, and a check met anew starts no round over a later note.
	seedBoardJSON(t, boardPath,
		`{"id":0,"slug":"game","title":"Game","kind":"project","labels":["bug"],"body":`+string(body)+
			`,"budget":{"hours":100,"runs":100,"evaluations":9},"goal_approved":"2026-10-01T06:00:00Z"}`,
		`{"id":1,"slug":"trial","title":"Trial","kind":"task","labels":["bug"],"project":"game","evaluation":true}`,
		`{"id":2,"slug":"study","title":"Study","kind":"note","labels":["research"],"project":"game","goal_need":"can_wait"}`,
	)
	trial := boardOf("ly:trial:darn")
	do(record(trial, passed, passedToo))
	if round := roundOf(); !round.Reached {
		t.Errorf("RoundOf() with every check met and no bug open = %+v; want the goal reached", round)
	}
	note(operator, "late", "bug", boardengine.GoalNeedCanWait)
	do(record(trial, passed, failed))
	do(record(trial, passed, passedToo))
	needs("with the checks met anew", map[string]string{"late": boardengine.GoalNeedCanWait})

	// A pushed status lands a merge too.
	seedBoardJSON(t, boardPath,
		`{"id":0,"slug":"game","title":"Game","kind":"project","labels":["bug"],"goal_approved":"2026-10-01T06:00:00Z",`+
			`"goal_runs":[{"slug":"`+merge+`","at":"2026-10-01T07:00:00Z"}]}`,
		`{"id":1,"slug":"`+merge+`","title":"Merge","kind":"task","labels":["bug"],"project":"game"}`,
	)
	do(operator.SetStatusPushed(context.Background(), merge, &done))
	if task, _, err := operator.GetTask("game"); err != nil || len(task.GoalRuns) != 1 || !task.GoalRuns[0].Landed {
		t.Errorf("goal_runs after a pushed done status = %+v, %v; want the merge's start landed", task.GoalRuns, err)
	}

	// The hours end with a pushed done status, and at the last start for a project whose end the board did not record.
	hoursLater := func(when string, want int) {
		t.Helper()
		task, _, err := operator.GetTask("game")
		if use := boardengine.GoalUseAt(task, now.Add(72*time.Hour)); err != nil || use.Hours != want {
			t.Errorf("hours used %s = %d, %v; want %d", when, use.Hours, err, want)
		}
	}
	now = time.Date(2026, 10, 2, 9, 0, 0, 0, time.UTC)
	do(operator.SetStatusPushed(context.Background(), "game", &done))
	hoursLater("after a pushed done status", 27)
	seedBoardJSON(t, boardPath,
		`{"id":0,"slug":"game","title":"Game","kind":"project","labels":["bug"],"status":"done","goal_approved":"2026-10-01T06:00:00Z",`+
			`"goal_runs":[{"slug":"`+merge+`","at":"2026-10-01T07:00:00Z"}]}`,
	)
	hoursLater("by a project done with no end recorded", 1)
	do(operator.SetStatusPushed(context.Background(), "game", nil))
	hoursLater("after such a project is reopened", 73)

	// A start under a done project moves neither its end nor what it reports as reached.
	seedBoardJSON(t, boardPath,
		`{"id":0,"slug":"game","title":"Game","kind":"project","labels":["bug"],"status":"done","goal_approved":"2026-10-01T06:00:00Z",`+
			`"budget":{"hours":100,"runs":2,"evaluations":9},"goal_runs":[{"slug":"`+merge+`","at":"2026-10-01T07:00:00Z"}]}`,
		`{"id":1,"slug":"first","title":"First","kind":"task","labels":["bug"],"project":"game"}`,
		`{"id":2,"slug":"second","title":"Second","kind":"task","labels":["bug"],"project":"game"}`,
	)
	start("first")
	hoursLater("after a start under a project done with no end recorded", 1)
	ended, _, err := operator.GetTask("game")
	do(err)
	if reached := boardengine.LimitsReachedAtEnd(ended, now); len(reached) != 0 {
		t.Errorf("LimitsReachedAtEnd() after a start under a done project = %v; want none", reached)
	}
	_, err = operator.ClaimRunStart("second", starting)
	refuses("a start past the runs of a done project", err, "runs 2 of 2")
}

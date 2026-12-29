// goal_test.go covers a project's goal: the form its body states it in and who may change it once it is approved.
// It also covers the starts counted on its budget and how the board files show it.

package boardengine_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// goalBody is a project's body with a must that is a command and a should that is a step in the program.
const goalBody = `# Game

## Goal

Finish the first level.

## Checks

- M1 must
  - run: ` + "`go test ./game/...`" + `
  - expect: exit code 0
- S1 should
  - do: start the game and walk
    to the exit
  - see: the level-complete screen

## Notes

Free text.
`

func TestParseGoal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		body string
		want boardengine.Goal
		// refusal is a text the refusal holds, empty when the body parses.
		refusal string
	}{
		{name: "AGoalWithBothFormsOfCheck", body: goalBody, want: boardengine.Goal{
			Text: "Finish the first level.",
			Checks: []boardengine.Check{
				{ID: "M1", Must: true, Run: "`go test ./game/...`", Expect: "exit code 0"},
				{ID: "S1", Do: "start the game and walk to the exit", See: "the level-complete screen"},
			},
		}},
		{name: "AFencedCommentIsNoHeading", body: "## Goal\n\n```sh\n# build it\n```\n\nIt stays offline.\n\n## Checks\n\n- M1 must\n  - run: make\n  - expect: exit code 0\n",
			want: boardengine.Goal{
				Text:   "```sh\n# build it\n```\n\nIt stays offline.",
				Checks: []boardengine.Check{{ID: "M1", Must: true, Run: "make", Expect: "exit code 0"}},
			}},
		{name: "NoChecksHeading", body: "## Goal\n\nWin.\n", refusal: "## Checks"},
		{name: "NoMust", body: strings.Replace(goalBody, "M1 must", "M1 should", 1), refusal: "is a must"},
		{name: "TwoChecksWithOneID", body: strings.Replace(goalBody, "S1 should", "M1 should", 1), refusal: "id M1"},
		{name: "ACommandWithNoExpectedResult", body: strings.Replace(goalBody, "  - expect: exit code 0\n", "", 1), refusal: "check M1"},
		{name: "ACheckWithAnUnknownStrength", body: strings.Replace(goalBody, "S1 should", "S1 could", 1), refusal: "S1 could"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := boardengine.ParseGoal(tt.body)

			project := boardengine.Task{Handle: "P1", Slug: "game", Title: "Game", Kind: boardengine.KindProject, Body: tt.body}
			files, renderErr := boardengine.Render([]boardengine.Task{project}, "", nil, viewOutputs, renderTime)
			if renderErr != nil {
				t.Fatalf("Render() error = %v; want nil", renderErr)
			}
			mark, shown := " · GOAL: not approved yet\n", tt.want.Text
			if tt.refusal != "" {
				mark, shown = " · GOAL: its form cannot be read\n", tt.refusal
			}
			for name, heading := range map[string]string{"README.md": "## [P1 Game](project-game.md) (0)", "project-game.md": "# P1 Game"} {
				if content := files[name]; !strings.Contains(content, heading+mark+"\n**Goal**") || !strings.Contains(content, shown) ||
					(tt.refusal == "" && strings.Count(content, shown) != 1) {
					t.Errorf("%s = %q; want the heading %q and under it %q, a goal that reads shown once", name, content, heading+mark, shown)
				}
			}

			if tt.refusal != "" {
				if err == nil || !strings.Contains(err.Error(), tt.refusal) {
					t.Errorf("ParseGoal() error = %v; want one naming %q", err, tt.refusal)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ParseGoal() = %+v, %v; want %+v", got, err, tt.want)
			}
		})
	}
}

// newGoalBoard returns a board written by strandName, with its clock at 2026-10-01T08:00:00Z.
// The project game holds goalBody and a budget of 10 hours, 2 runs and 1 evaluation.
// It is approved at approvedAt, "" for never.
// While it is approved, its level is manual and its check S1 is accepted.
// The project levels lies under game, and holds the released task deep.
// The released tasks one, two and judge, an evaluation, and the front task fix belong to game.
// The released task loose belongs to no project.
// The project empty holds the same goal, budget and approval as game, and no member.
func newGoalBoard(t *testing.T, strandName, approvedAt string) *boardengine.Board {
	t.Helper()
	var boardPath string
	b := newProjectBoard(t, func(cfg *boardengine.Config) {
		boardPath = cfg.Path
		cfg.StrandName = strandName
	})
	body, err := json.Marshal(goalBody)
	if err != nil {
		t.Fatalf("marshal the body: %v", err)
	}
	approval := ""
	if approvedAt != "" {
		approval = `,"goal_approved":"` + approvedAt + `","goal_level":"manual","goal_accepted":[{"check":"S1","reason":"close","agreed_by":"judge","at":"` + approvedAt + `"}]`
	}
	seedBoardJSON(t, boardPath,
		`{"id":0,"slug":"game","title":"Game","kind":"project","labels":["bug"],"body":`+string(body)+
			`,"budget":{"hours":10,"runs":2,"evaluations":1}`+approval+`}`,
		`{"id":1,"slug":"levels","title":"Levels","kind":"project","labels":["bug"],"project":"game"}`,
		`{"id":2,"slug":"deep","title":"Deep","kind":"task","labels":["bug"],"project":"levels"}`,
		`{"id":3,"slug":"one","title":"One","kind":"task","labels":["bug"],"project":"game"}`,
		`{"id":4,"slug":"two","title":"Two","kind":"task","labels":["bug"],"project":"game"}`,
		`{"id":5,"slug":"judge","title":"Judge","kind":"task","labels":["bug"],"project":"game","evaluation":true}`,
		`{"id":6,"slug":"fix","title":"Fix","kind":"task","labels":["bug"],"project":"game","front":true,"on_land":"rebase"}`,
		`{"id":7,"slug":"loose","title":"Loose","kind":"task","labels":["bug"]}`,
		`{"id":8,"slug":"empty","title":"Empty","kind":"project","labels":["bug"],"body":`+string(body)+
			`,"budget":{"hours":10,"runs":2,"evaluations":1}`+approval+`}`,
	)
	return b
}

func TestGoalGuards(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		orch     = "ly:orch"
		runAgent = "ly:other:darn"
		earlier  = "2026-10-01T06:00:00Z"
	)
	upsert := func(fields map[string]any) func(b *boardengine.Board) error {
		return func(b *boardengine.Board) error {
			_, err := b.UpsertTask(fields)
			return err
		}
	}
	approve := func(b *boardengine.Board) error {
		_, _, err := b.ApproveGoal("game", stopclass.BeamFullAuto)
		return err
	}
	accept := func(check, agreedBy string) func(b *boardengine.Board) error {
		return func(b *boardengine.Board) error {
			_, _, err := b.AcceptCheck("game", check, "57 of 60 frames", agreedBy)
			return err
		}
	}
	newLimit := map[string]any{"slug": "game", "budget": map[string]any{"hours": 20, "runs": 2, "evaluations": 1}}
	looserCheck := strings.Replace(goalBody, "the level-complete screen", "any screen", 1)

	const (
		interviewedSections = "## Goal\n\nWin every level.\n\n## Checks\n\n- W1 must\n  - run: make win\n  - expect: exit code 0\n"
		interviewedRecord   = interviewedSections + "\n## Budget\n\n- hours: 24\n- runs: 30\n- evaluations: 5\n- evaluations_without_progress: 3\n\n## Level\n\n- level: auto\n\n## Scope\n\nThe levels.\n"
	)
	// interview approves record for the project slug and checks that the project's body is then wantBody.
	interview := func(slug, record, wantBody string) func(b *boardengine.Board) error {
		return func(b *boardengine.Board) error {
			project, _, err := b.ApproveInterviewedGoal(slug, record)
			if err != nil {
				return err
			}
			wantBudget := boardengine.GoalBudget{Hours: 24, Runs: 30, Evaluations: 5, EvaluationsWithoutProgress: 3}
			if project.Body != wantBody || project.Budget == nil || *project.Budget != wantBudget || project.GoalApproved.IsZero() {
				t.Errorf("ApproveInterviewedGoal(%q) = body %q, budget %+v, approved %s; want body %q, budget %+v and an approval",
					slug, project.Body, project.Budget, project.GoalApproved, wantBody, wantBudget)
			}
			return nil
		}
	}
	interviewGame := interview("game", interviewedRecord, "# Game\n\n"+interviewedSections+"\n## Notes\n\nFree text.\n")

	tests := []struct {
		name       string
		strandName string
		approvedAt string
		act        func(b *boardengine.Board) error
		// refusal lists the texts the refusal holds, nil when the write passes.
		refusal []string
		// wantApproved is the approval game holds after a write that passes, "" for none.
		wantApproved string
		// wantLevel is the level game holds after a write that passes, "" for the one the board was seeded with.
		wantLevel stopclass.BeamLevel
		// wantAccepted are the checks accepted after a write that passes.
		wantAccepted []string
	}{
		{name: "TheOperatorApproves", act: approve, wantApproved: "2026-10-01T08:00:00Z", wantLevel: stopclass.BeamFullAuto},
		{name: "TheOrchApproves", strandName: orch, act: approve, refusal: []string{orch, "ask the operator", "lym board approve-goal"}},
		{name: "ApprovalOfAProjectWithNoGoal", refusal: []string{"## Goal"},
			act: func(b *boardengine.Board) error {
				_, _, err := b.ApproveGoal("levels", stopclass.BeamFullAuto)
				return err
			}},
		{name: "ApprovalWithNoBudget", refusal: []string{"budget"},
			act: func(b *boardengine.Board) error {
				return errors.Join(upsert(map[string]any{"slug": "game", "budget": nil})(b), approve(b))
			}},
		{name: "AnInterviewReplacesTheGoalAndKeepsTheRest", strandName: runAgent, act: interviewGame, wantApproved: "2026-10-01T08:00:00Z", wantLevel: stopclass.BeamAuto},
		{name: "AnInterviewGivesAProjectItsFirstGoal", strandName: runAgent, act: interview("levels", interviewedRecord, interviewedSections)},
		{name: "AnInterviewRepeatsItsApproval", strandName: runAgent, wantApproved: "2026-10-01T08:00:00Z", wantLevel: stopclass.BeamAuto,
			act: func(b *boardengine.Board) error { return errors.Join(interviewGame(b), interviewGame(b)) }},
		{name: "AnInterviewOverAnotherApprovedGoal", strandName: runAgent, approvedAt: earlier, act: interviewGame, refusal: []string{"another approved goal", "--withdraw game"}},
		{name: "AnInterviewWithALimitMissing", strandName: runAgent, refusal: []string{"## Budget", "runs"},
			act: interview("game", strings.Replace(interviewedRecord, "- runs: 30\n", "", 1), "")},
		{name: "AnInterviewWithNoLevelOfThatName", strandName: runAgent, refusal: []string{"## Level", "half", "way forward"},
			act: interview("game", strings.Replace(interviewedRecord, "level: auto", "level: half", 1), "")},
		{name: "TheOrchWithdraws", strandName: orch, approvedAt: earlier, refusal: []string{orch},
			act: func(b *boardengine.Board) error { _, _, err := b.WithdrawGoal("game"); return err }},
		{name: "TheOrchWritesAGoalBeforeTheApproval", strandName: orch, act: upsert(map[string]any{"slug": "game", "body": looserCheck})},
		{name: "TheOrchChangesACheck", strandName: orch, approvedAt: earlier,
			act: upsert(map[string]any{"slug": "game", "body": looserCheck}), refusal: []string{orch, `"game"`, "ask the operator"}},
		{name: "TheOrchRaisesALimit", strandName: orch, approvedAt: earlier, act: upsert(newLimit), refusal: []string{orch, "budget"}},
		{name: "TheOrchChangesHowTheWorkEnds", strandName: orch, approvedAt: earlier,
			act: upsert(map[string]any{"slug": "game", "end_pull_request": true}), refusal: []string{orch, "end_pull_request"}},
		{name: "TheOperatorChangesHowTheWorkEnds", approvedAt: earlier, wantApproved: earlier, wantAccepted: []string{"S1"},
			act: upsert(map[string]any{"slug": "game", "end_pull_request": true})},
		{name: "TheOrchRemovesTheProject", strandName: orch, approvedAt: earlier, refusal: []string{orch, "ask the operator"},
			act: func(b *boardengine.Board) error { return b.RemoveTask("empty") }},
		{name: "TheOrchEditsTheRestOfTheBody", strandName: orch, approvedAt: earlier, wantApproved: earlier, wantAccepted: []string{"S1"},
			act: upsert(map[string]any{"slug": "game", "body": strings.Replace(goalBody, "Free text.", "More text.", 1)})},
		{name: "APayloadNamesTheApproval", strandName: orch, refusal: []string{"goal_approved"},
			act: upsert(map[string]any{"slug": "game", "goal_approved": earlier})},
		{name: "TheOperatorRaisesALimit", approvedAt: earlier, act: upsert(newLimit), wantApproved: earlier, wantAccepted: []string{"S1"}},
		{name: "TheOperatorChangesAnAcceptedCheck", approvedAt: earlier, wantApproved: earlier,
			act: upsert(map[string]any{"slug": "game", "body": looserCheck})},
		{name: "TheOperatorTakesTheGoalOut", approvedAt: earlier, act: upsert(map[string]any{"slug": "game", "body": "none"}), refusal: []string{"## Goal"}},
		{name: "TheOrchAcceptsAShouldAnAgentAgreedOn", strandName: orch, approvedAt: earlier, wantApproved: earlier, wantAccepted: []string{"S1"},
			act: accept("S1", "level-judge")},
		{name: "TheOrchAcceptsAMust", strandName: orch, approvedAt: earlier, act: accept("M1", "level-judge"), refusal: []string{"M1", "must"}},
		{name: "TheOrchAgreesWithItself", strandName: orch, approvedAt: earlier, act: accept("S1", orch), refusal: []string{"independent"}},
		{name: "ARunAgentAcceptsAShould", strandName: runAgent, approvedAt: earlier, act: accept("S1", "level-judge"), refusal: []string{runAgent}},
		{name: "AShouldOfAGoalNotApproved", strandName: orch, act: accept("S1", "level-judge"), refusal: []string{"no approved goal"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b := newGoalBoard(t, tt.strandName, tt.approvedAt)

			err := tt.act(b)

			if tt.refusal != nil {
				if err == nil {
					t.Fatal("write passed; want it refused")
				}
				for _, want := range tt.refusal {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("refusal %q lacks %q", err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("write refused: %v", err)
			}
			game, _, err := b.GetTask("game")
			if err != nil {
				t.Fatalf("GetTask(game) error = %v; want nil", err)
			}
			approved := ""
			if !game.GoalApproved.IsZero() {
				approved = game.GoalApproved.Format(time.RFC3339)
			}
			var accepted []string
			for _, check := range game.GoalAccepted {
				accepted = append(accepted, check.Check)
			}
			if approved != tt.wantApproved || !slices.Equal(accepted, tt.wantAccepted) {
				t.Errorf("approved %q, accepted %v; want %q, %v", approved, accepted, tt.wantApproved, tt.wantAccepted)
			}
			wantLevel := tt.wantLevel
			if wantLevel == "" && tt.approvedAt != "" {
				wantLevel = stopclass.BeamManual
			}
			if game.GoalLevel != wantLevel {
				t.Errorf("level %q; want %q", game.GoalLevel, wantLevel)
			}
		})
	}
}

func TestClaimRunStart_CountsOnTheBudgetOfTheApprovedGoal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const starting = "starting · Worktree-Create"
	// approveLevels gives the project under game an approved goal of its own, with room for more runs than game.
	approveLevels := func(b *boardengine.Board) error {
		_, upsertErr := b.UpsertTask(map[string]any{"slug": "levels", "body": goalBody, "budget": map[string]any{"hours": 10, "runs": 5, "evaluations": 1}})
		_, _, approveErr := b.ApproveGoal("levels", stopclass.BeamFullAuto)
		return errors.Join(upsertErr, approveErr)
	}
	finishGame := func(b *boardengine.Board) error {
		_, err := b.UpsertTask(map[string]any{"slug": "game", "status": boardengine.StatusDone})
		return err
	}
	reopenGame := func(b *boardengine.Board) error { return errors.Join(finishGame(b), b.SetStatus("game", nil)) }
	// steps files open notes for the operator under game: one that holds it, one that can wait and one task two comes before.
	steps := func(slugs ...string) func(b *boardengine.Board) error {
		return func(b *boardengine.Board) error {
			fields := map[string]map[string]any{
				"login": {"project": "levels"}, "polish": {"project": "game", "goal_need": boardengine.GoalNeedCanWait},
				"trial": {"project": "game", "depends_on": []string{"two"}},
			}
			var errs []error
			for _, slug := range slugs {
				note := fields[slug]
				note["slug"], note["title"], note["labels"] = slug, slug, []string{boardengine.UserType}
				_, err := b.UpsertTask(note)
				errs = append(errs, err)
			}
			return errors.Join(errs...)
		}
	}
	at := func(day, hour, minute int) time.Time { return time.Date(2026, 9, day, hour, minute, 0, 0, time.UTC) }
	sleep := func(start, end time.Time) pauserecord.Interval { return pauserecord.Interval{Start: start, End: end} }
	// idle leaves 4 hours and a half of the 10 since 22:00.
	// It records a sleep, a stretch joined with a second sleep, and one still open.
	idle := func(b *boardengine.Board) error {
		first, second := sleep(at(30, 23, 0), at(31, 1, 0)), sleep(at(31, 2, 30), at(31, 3, 30))
		return errors.Join(
			b.RecordGoalIdle("game", at(31, 3, 0), true, []pauserecord.Interval{first}),
			b.RecordGoalIdle("game", at(31, 5, 0), false, []pauserecord.Interval{first, second}),
			b.RecordGoalIdle("game", at(31, 7, 0), true, []pauserecord.Interval{first, second}),
		)
	}
	tests := []struct {
		name       string
		approvedAt string
		// arrange changes the board before the claims, nil for no change.
		arrange func(b *boardengine.Board) error
		claims  []string
		// wantRefused names the claim the goal refuses, "" for none.
		// wantReached is the limits the refusal names, and wantSteps the operator's steps.
		wantRefused, wantReached string
		wantSteps                []string
		// readAfter is how long after the claims the use is read.
		readAfter time.Duration
		wantUse   boardengine.GoalUse
	}{
		{name: "AnOperatorStepHoldsEveryTaskButAFrontOne", approvedAt: "2026-10-01T06:00:00Z", arrange: steps("login"), claims: []string{"fix", "loose", "one"},
			wantRefused: "one", wantSteps: []string{"login"}, wantUse: boardengine.GoalUse{Hours: 2}},
		{name: "AStepThatCanWaitOrIsNotNextHoldsNothing", approvedAt: "2026-10-01T06:00:00Z", arrange: steps("polish", "trial"), claims: []string{"one"},
			wantUse: boardengine.GoalUse{Hours: 2, Runs: 1}},
		{name: "HoursInWhichNothingCouldWorkDoNotCount", approvedAt: "2026-09-30T22:00:00Z", arrange: idle, claims: []string{"one"},
			wantUse: boardengine.GoalUse{Hours: 4, Runs: 1}},
		{name: "RunsUpToTheLimitAndNoFurther", approvedAt: "2026-10-01T06:00:00Z", claims: []string{"one", "deep", "two"},
			wantRefused: "two", wantReached: "runs 2 of 2", wantUse: boardengine.GoalUse{Hours: 2, Runs: 2}},
		{name: "AnEvaluationIsARunToo", approvedAt: "2026-10-01T06:00:00Z", claims: []string{"judge", "one"},
			wantRefused: "one", wantReached: "evaluations 1 of 1", wantUse: boardengine.GoalUse{Hours: 2, Runs: 1, Evaluations: 1}},
		{name: "HoursPastTheLimit", approvedAt: "2026-09-30T22:00:00Z", claims: []string{"fix", "loose", "one"},
			wantRefused: "one", wantReached: "hours 10 of 10", wantUse: boardengine.GoalUse{Hours: 10}},
		{name: "ARunStartedAlreadyCountsOnce", approvedAt: "2026-10-01T06:00:00Z", claims: []string{"one", "one"},
			wantUse: boardengine.GoalUse{Hours: 2, Runs: 1}},
		{name: "AGoalNotApprovedCountsNothing", claims: []string{"one", "two", "deep", "judge"}},
		{name: "ADoneProjectStillHoldsItsTasks", approvedAt: "2026-09-30T22:00:00Z", arrange: finishGame, claims: []string{"one"},
			wantRefused: "one", wantReached: "hours 10 of 10", readAfter: 24 * time.Hour, wantUse: boardengine.GoalUse{Hours: 10}},
		{name: "TheHoursEndWhenTheProjectIsDone", approvedAt: "2026-10-01T06:00:00Z", arrange: finishGame, claims: []string{"one"},
			readAfter: 24 * time.Hour, wantUse: boardengine.GoalUse{Hours: 2, Runs: 1}},
		{name: "TheHoursOfAReopenedProjectGoOn", approvedAt: "2026-10-01T06:00:00Z", arrange: reopenGame, claims: []string{"one"},
			readAfter: 3 * time.Hour, wantUse: boardengine.GoalUse{Hours: 5, Runs: 1}},
		{name: "AnOuterBudgetHoldsATaskUnderANestedGoal", approvedAt: "2026-10-01T06:00:00Z", arrange: approveLevels,
			claims: []string{"one", "two", "deep"}, wantRefused: "deep", wantReached: "runs 2 of 2", wantUse: boardengine.GoalUse{Hours: 2, Runs: 2}},
		{name: "AStartUnderANestedGoalCountsOnTheOuterBudget", approvedAt: "2026-10-01T06:00:00Z", arrange: approveLevels,
			claims: []string{"deep", "one", "two"}, wantRefused: "two", wantReached: "runs 2 of 2", wantUse: boardengine.GoalUse{Hours: 2, Runs: 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b := newGoalBoard(t, "", tt.approvedAt)
			if tt.arrange != nil {
				if err := tt.arrange(b); err != nil {
					t.Fatalf("arrange the board: %v", err)
				}
			}
			for i, slug := range tt.claims {
				status := starting
				if i > 0 && tt.claims[i-1] == slug {
					status = "running · Weave"
				}
				claimed, err := b.ClaimRunStart(slug, status)
				var hold *boardengine.GoalHoldError
				switch {
				case slug == tt.wantRefused:
					if claimed || !errors.As(err, &hold) || hold.Project != "game" || boardengine.ReachedText(hold.Reached) != tt.wantReached ||
						!slices.Equal(boardengine.StepSlugs(hold.Steps), tt.wantSteps) {
						t.Errorf("ClaimRunStart(%s) = %v, %v; want game refusing it at the limits %q and the steps %q", slug, claimed, err, tt.wantReached, tt.wantSteps)
					}
					if task, _, _ := b.GetTask(slug); task.Status != nil {
						t.Errorf("status of %s = %q; want none", slug, *task.Status)
					}
				case err != nil || !claimed:
					t.Errorf("ClaimRunStart(%s) = %v, %v; want it claimed", slug, claimed, err)
				}
			}
			tasks, err := b.ListTasksFull()
			if err != nil {
				t.Fatalf("ListTasksFull() error = %v; want nil", err)
			}
			goals := boardengine.NewReading(tasks, boardengine.ForeignRecord{}).Goals()
			for _, task := range tasks {
				refusal := goals.StartRefusal(task, time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC))
				if boardengine.IsRunStatus(task.Status) && refusal != nil {
					t.Errorf("StartRefusal(%s), whose run has started = %v; want nil", task.Slug, refusal)
				}
			}
			game, _, err := b.GetTask("game")
			if err != nil {
				t.Fatalf("GetTask(game) error = %v; want nil", err)
			}
			if tt.approvedAt == "" {
				if len(game.GoalRuns) != 0 {
					t.Errorf("goal_runs = %+v; want none", game.GoalRuns)
				}
				return
			}
			readAt := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC).Add(tt.readAfter)
			if got := boardengine.GoalUseAt(game, readAt); got != tt.wantUse {
				t.Errorf("GoalUseAt() = %+v; want %+v", got, tt.wantUse)
			}
			if reached := boardengine.ReachedText(boardengine.UsedUpLimits(game, readAt)); tt.readAfter > 0 && reached != tt.wantReached {
				t.Errorf("UsedUpLimits() = %q; want %q", reached, tt.wantReached)
			}
		})
	}
}

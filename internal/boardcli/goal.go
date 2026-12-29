// goal.go holds the verbs over a project's goal.
// `goal` prints it with its budget.
// `approve-goal` records the operator's approval or takes it back.
// `accept-check` accepts a should as good enough.
// `answer-goal` records the answers of an evaluation.

package boardcli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// levelKey is the optional key of an approval that names the level the project is worked at.
const levelKey = "level"

// approveGoalPayload accepts the optional keys level and why, and exactly one of the keys slug, id or handle.
var approveGoalPayload = payloadKeys{optional: []string{levelKey, whyKey}, exclusive: [][]string{entrySelector}}

// acceptCheckPayload requires the keys check, reason and agreed_by and accepts the optional why.
// It accepts exactly one of the keys slug, id or handle.
var acceptCheckPayload = payloadKeys{
	required:  []string{"check", "reason", "agreed_by"},
	optional:  []string{whyKey},
	exclusive: [][]string{entrySelector},
}

// answerGoalPayload requires the key answers and accepts the optional why.
var answerGoalPayload = payloadKeys{required: []string{"answers"}, optional: []string{whyKey}}

// answerGoalElementPayload requires the keys check, answer and evidence of one element of answers.
var answerGoalElementPayload = payloadKeys{required: []string{"check", "answer", "evidence"}}

// answerGoalRequest is what one answer-goal payload asks to record.
type answerGoalRequest struct {
	Answers []boardengine.GivenAnswer `json:"answers"`
	Why     string                    `json:"why"`
}

// decodeAnswerGoal returns the request that payload, a JSON object, holds.
// A key that the payload or one of its answers does not declare is an error.
func decodeAnswerGoal(payload string) (answerGoalRequest, error) {
	var request answerGoalRequest
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(payload), &fields); err != nil {
		return request, fmt.Errorf("invalid json: %w", err)
	}
	if err := refuseUnknownKey(answerGoalPayload, fields); err != nil {
		return request, err
	}
	if err := json.Unmarshal([]byte(payload), &request); err != nil {
		return request, fmt.Errorf("invalid json: %w", err)
	}
	var keyed struct {
		Answers []map[string]json.RawMessage `json:"answers"`
	}
	if err := json.Unmarshal([]byte(payload), &keyed); err != nil {
		return request, fmt.Errorf("invalid json: %w", err)
	}
	for _, answer := range keyed.Answers {
		if err := refuseUnknownKey(answerGoalElementPayload, answer); err != nil {
			return request, err
		}
	}
	return request, nil
}

// goalCommands returns the verbs over a project's goal, for the board that board returns.
func goalCommands(board func() *boardengine.Board) []*cobra.Command {
	return []*cobra.Command{goalCommand(board), approveGoalCommand(board), acceptCheckCommand(board), answerGoalCommand(board)}
}

// goalCommand returns the `goal` command.
func goalCommand(board func() *boardengine.Board) *cobra.Command {
	return &cobra.Command{
		Use:         "goal {slug|id|handle}",
		Short:       "print a project's goal, its checks and what is used of its budget",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to see how far a project is from its goal, or to check that a goal just written can be read.
Writes nothing. It is an error when the body states no goal in the form "lym board policy goal" gives.
For a task or a note it prints the approved goal the entry stands under, and is an error when there is none.

Prints {"project", "goal", "checks", "budget", "end_pull_request", "approved", "level", "used", "reached",
"on_hold_for", "accepted", "goal_reached", "standing", "polish_round", "can_wait"}.
"end_pull_request" is whether the project's beam lands through a pull request the operator approves.
"approved" is the time of the operator's approval and "level" the level they chose with it, "manual", "auto"
or "full auto", which "lym board policy levels" explains; both are null while no approval stands. "used" and "reached" count
from it: "used" holds the hours, runs and evaluations, and the hours stop counting when the project is done.
"reached" names each limit that is used up, for a done project leaving out the runs started after it was done,
with "evaluations_without_progress" once that many in a row showed none, 2 when the budget sets no number.
"on_hold_for" lists the user notes whose steps the work waits for.
"accepted" lists the shoulds accepted as good enough, each with its reason and the agent that agreed.
"goal_reached" is what the evaluations settle, "standing" lists each check with its latest answer and evidence,
those that failed after passing first, and "can_wait" the notes left for after the goal.
"polish_round" is null until a write first meets every check, and then holds when that was, "at", and the "notes"
taken. A goal whose checks were met before polish rounds were recorded gets none while they stay met.

Example:
  lym board goal my-project`,
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			if len(args) == 0 {
				return outputError(out, "json payload required")
			}
			selector, _, err := resolveLookup([]byte(args[0]), lookupPayload)
			if err != nil {
				return outputError(out, err.Error())
			}
			return printGoal(out, board(), selector)
		}),
	}
}

// printGoal prints the goal of the project selector names on board.
// For an entry of another kind it prints the approved goal the entry stands under.
func printGoal(out io.Writer, board *boardengine.Board, selector any) int {
	project, found, err := board.GetTask(selector)
	if err != nil {
		return outputError(out, err.Error())
	}
	if !found {
		return outputError(out, fmt.Sprintf("%v: %v", boardengine.ErrTaskNotFound, selector))
	}
	tasks, err := board.ListTasksFull()
	if err != nil {
		return outputError(out, err.Error())
	}
	goals := board.Goals(tasks)
	if project.Kind != boardengine.KindProject {
		entry := project.Slug
		if project, found = goals.Of(entry); !found {
			return outputError(out, fmt.Sprintf("entry %q stands under no approved goal; way forward: name a project to read a goal not approved yet", entry))
		}
	}
	goal, err := boardengine.ParseGoal(project.Body)
	if err != nil {
		return outputError(out, err.Error())
	}
	standing, err := boardengine.StandingOf(project)
	if err != nil {
		return outputError(out, err.Error())
	}
	envelope := map[string]any{
		"project": project.Slug, "goal": goal.Text, "checks": goal.Checks, "budget": project.Budget,
		"end_pull_request": project.EndPullRequest, "approved": nil, "level": nil, "used": boardengine.GoalUse{}, "reached": []string{}, "accepted": []boardengine.AcceptedCheck{},
		"on_hold_for": boardengine.StepSlugs(goals.OperatorSteps(project, time.Now())), "goal_reached": standing.Reached, "standing": standing.Checks, "can_wait": goals.WaitingNotes(project.Slug),
		"polish_round": project.GoalPolish,
	}
	if !project.GoalApproved.IsZero() {
		now := time.Now()
		reached := []string{}
		for _, limit := range boardengine.LimitsReachedAtEnd(project, now) {
			reached = append(reached, limit.Name)
		}
		envelope["approved"], envelope["level"] = project.GoalApproved, project.ApprovedLevel()
		envelope["used"], envelope["reached"] = boardengine.GoalUseAt(project, now), reached
	}
	if len(project.GoalAccepted) > 0 {
		envelope["accepted"] = project.GoalAccepted
	}
	return output.Ok(out, envelope)
}

// approvedLevel returns the level the payload fields name, and full auto when they name none.
func approvedLevel(fields map[string]any) (stopclass.BeamLevel, error) {
	value, given := fields[levelKey]
	if !given {
		return stopclass.BeamFullAuto, nil
	}
	return stopclass.ParseBeamLevel(fmt.Sprint(value))
}

// approveGoalCommand returns the `approve-goal` command.
func approveGoalCommand(board func() *boardengine.Board) *cobra.Command {
	var withdraw bool
	cmd := &cobra.Command{
		Use:         "approve-goal {slug|id|handle, level?, why?}",
		Short:       "record the operator's approval of a project's goal, checks, budget and level",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to let lym work toward a project's goal, within its budget, without a yes for each step.
Give it in a shell outside any lym session: every lym session is refused.

The project's body must state the goal in the form "lym board policy goal" gives, and its "budget" must be set.
From the approval on, the budget counts, and only the operator changes the goal, its checks, the budget
or "end_pull_request".
"level" is the level the project's beam is worked at, "manual", "auto" or "full auto", the default;
see "lym board policy levels".
While the approval stands, it is the operator's yes to each feature task and note in the project.
--withdraw takes the approval back, and its level with it. An approval after that counts the budget from zero.
Prints {"task"}, the project.

Examples:
  lym board approve-goal my-project
  lym board approve-goal '{"slug":"my-project","level":"auto"}'
  lym board approve-goal my-project --withdraw`,
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			if len(args) == 0 {
				return outputError(out, "json payload required")
			}
			selector, fields, err := resolveLookup([]byte(args[0]), approveGoalPayload)
			if err != nil {
				return outputError(out, err.Error())
			}
			why, err := takeWhy(fields)
			if err != nil {
				return outputError(out, err.Error())
			}
			writer := board().WithWhy(why)
			var project boardengine.Task
			var warning string
			_, levelGiven := fields[levelKey]
			switch {
			case withdraw && levelGiven:
				err = errors.New(`an approval taken back has no level; way forward: leave out "level", or approve the goal at it after the withdrawal`)
			case withdraw:
				project, warning, err = writer.WithdrawGoal(selector)
			default:
				var level stopclass.BeamLevel
				if level, err = approvedLevel(fields); err == nil {
					project, warning, err = writer.ApproveGoal(selector, level)
				}
			}
			if err != nil {
				return outputError(out, err.Error())
			}
			return outputOkWithNoticeAndWarning(out, map[string]any{"task": project}, "", warning)
		}),
	}
	cmd.Flags().BoolVar(&withdraw, "withdraw", false, "take the approval back")
	return cmd
}

// answerGoalCommand returns the `answer-goal` command.
func answerGoalCommand(board func() *boardengine.Board) *cobra.Command {
	return &cobra.Command{
		Use:         "answer-goal {answers, why?}",
		Short:       "record an evaluation's answer to each check of the approved goal",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceRole},
		Long: `Can be used to hand in what an evaluation found, which settles how far the goal is reached.
Only the run of a task with "evaluation" set may, and it answers every check "lym board goal" lists, once each.
A second call replaces the run's first answers.

"answers" is an array, each element with these keys:
  "check"    string — the check's id
  "answer"   string — "passed", "failed" or "not tried"
  "evidence" string — the command and its result, the reading or what the screenshot shows; for "not tried", why

Prints {"project", "goal_reached", "standing"}, as "lym board goal" does.

Example:
  lym board answer-goal '{"answers":[{"check":"M1","answer":"passed","evidence":"make check: exit code 0"}]}'`,
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			if len(args) == 0 {
				return outputError(out, "json payload required")
			}
			request, err := decodeAnswerGoal(args[0])
			if err != nil {
				return outputError(out, err.Error())
			}
			project, warning, err := board().WithWhy(request.Why).RecordEvaluation(request.Answers)
			if err != nil {
				return outputError(out, err.Error())
			}
			standing, err := boardengine.StandingOf(project)
			if err != nil {
				return outputError(out, err.Error())
			}
			return outputOkWithNoticeAndWarning(out,
				map[string]any{"project": project.Slug, "goal_reached": standing.Reached, "standing": standing.Checks}, "", warning)
		}),
	}
}

// acceptCheckCommand returns the `accept-check` command.
func acceptCheckCommand(board func() *boardengine.Board) *cobra.Command {
	return &cobra.Command{
		Use:         "accept-check {slug|id|handle, check, reason, agreed_by, why?}",
		Short:       "accept a should of a project's approved goal as good enough",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to let a goal be reached over a should that is met well enough, though not in full.
Only the operator or an orch may, and never on a must. "lym board goal" lists what is accepted.

Fields, beside the project's slug, id or handle:
  "check"     string — the check's id
  "reason"    string — how far the check is met, and why that is good enough
  "agreed_by" string — the independent agent that agreed, never an orch

Prints {"task"}, the project.

Example:
  lym board accept-check '{"slug":"my-project","check":"S2","reason":"<reason>","agreed_by":"<agent>"}'`,
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			if len(args) == 0 {
				return outputError(out, "json payload required")
			}
			selector, fields, err := resolveLookup([]byte(args[0]), acceptCheckPayload)
			if err != nil {
				return outputError(out, err.Error())
			}
			why, err := takeWhy(fields)
			if err != nil {
				return outputError(out, err.Error())
			}
			texts := map[string]string{}
			for _, key := range acceptCheckPayload.required {
				text, ok := fields[key].(string)
				if !ok {
					return outputError(out, key+" must be a string")
				}
				texts[key] = text
			}
			project, warning, err := board().WithWhy(why).AcceptCheck(selector, texts["check"], texts["reason"], texts["agreed_by"])
			if err != nil {
				return outputError(out, err.Error())
			}
			return outputOkWithNoticeAndWarning(out, map[string]any{"task": project}, "", warning)
		}),
	}
}

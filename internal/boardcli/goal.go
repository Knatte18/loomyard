// goal.go holds the verbs over a project's goal.
// `goal` prints it with its budget.
// `approve-goal` records the operator's approval or takes it back.
// `accept-check` accepts a should as good enough.

package boardcli

import (
	"fmt"
	"io"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/output"
)

// approveGoalPayload accepts the optional why and exactly one of the keys slug, id or handle.
var approveGoalPayload = withWhy(lookupPayload)

// acceptCheckPayload requires the keys check, reason and agreed_by and accepts the optional why.
// It accepts exactly one of the keys slug, id or handle.
var acceptCheckPayload = payloadKeys{
	required:  []string{"check", "reason", "agreed_by"},
	optional:  []string{whyKey},
	exclusive: [][]string{entrySelector},
}

// goalCommands returns the verbs over a project's goal, for the board that board returns.
func goalCommands(board func() *boardengine.Board) []*cobra.Command {
	return []*cobra.Command{goalCommand(board), approveGoalCommand(board), acceptCheckCommand(board)}
}

// goalCommand returns the `goal` command.
func goalCommand(board func() *boardengine.Board) *cobra.Command {
	return &cobra.Command{
		Use:         "goal {slug|id|handle}",
		Short:       "print a project's goal, its checks and what is used of its budget",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Print the goal and the checks a project's body states, with its budget and its approval. Writes nothing.
It is an error when the body states no goal in the form "lym board policy goal" gives, which makes it
the check to run after writing one.
For a task or a note it prints the approved goal the entry stands under, and is an error when there is none.

Prints {"project", "goal", "checks", "budget", "end_pull_request", "approved", "used", "reached", "accepted"}.
"end_pull_request" is whether the project's beam lands through a pull request the operator approves.
"approved" is the time of the operator's approval, null while none stands. "used" and "reached" count
from it: "used" holds the hours, runs and evaluations, and "reached" names each limit that is used up.
"accepted" lists the shoulds accepted as good enough, each with its reason and the agent that agreed.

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
	if project.Kind != boardengine.KindProject {
		tasks, err := board.ListTasksFull()
		if err != nil {
			return outputError(out, err.Error())
		}
		entry := project.Slug
		if project, found = boardengine.NewGoals(tasks).Of(entry); !found {
			return outputError(out, fmt.Sprintf("entry %q stands under no approved goal; way forward: name a project to read a goal not approved yet", entry))
		}
	}
	goal, err := boardengine.ParseGoal(project.Body)
	if err != nil {
		return outputError(out, err.Error())
	}
	envelope := map[string]any{
		"project": project.Slug, "goal": goal.Text, "checks": goal.Checks, "budget": project.Budget,
		"end_pull_request": project.EndPullRequest, "approved": nil, "used": boardengine.GoalUse{}, "reached": []string{}, "accepted": []boardengine.AcceptedCheck{},
	}
	if !project.GoalApproved.IsZero() {
		now := time.Now()
		reached := []string{}
		for _, limit := range boardengine.UsedUpLimits(project, now) {
			reached = append(reached, limit.Name)
		}
		envelope["approved"], envelope["used"], envelope["reached"] = project.GoalApproved, boardengine.GoalUseAt(project, now), reached
	}
	if len(project.GoalAccepted) > 0 {
		envelope["accepted"] = project.GoalAccepted
	}
	return output.Ok(out, envelope)
}

// approveGoalCommand returns the `approve-goal` command.
func approveGoalCommand(board func() *boardengine.Board) *cobra.Command {
	var withdraw bool
	cmd := &cobra.Command{
		Use:         "approve-goal {slug|id|handle, why?}",
		Short:       "record the operator's approval of a project's goal, checks and budget",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Record the operator's approval of the goal, the checks and the budget of a project.
Only the operator gives it, in a shell outside any lym session; every lym session is refused.

The project's body must state the goal in the form "lym board policy goal" gives, and its "budget" must be set.
From the approval on, the budget counts, and only the operator changes the goal, its checks, the budget
or "end_pull_request".
While it stands, it is the operator's yes to each feature task and note in the project.
--withdraw takes the approval back. An approval after that counts the budget from zero.
Prints {"task"}, the project.

Examples:
  lym board approve-goal my-project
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
			write := board().WithWhy(why).ApproveGoal
			if withdraw {
				write = board().WithWhy(why).WithdrawGoal
			}
			project, warning, err := write(selector)
			if err != nil {
				return outputError(out, err.Error())
			}
			return outputOkWithNoticeAndWarning(out, map[string]any{"task": project}, "", warning)
		}),
	}
	cmd.Flags().BoolVar(&withdraw, "withdraw", false, "take the approval back")
	return cmd
}

// acceptCheckCommand returns the `accept-check` command.
func acceptCheckCommand(board func() *boardengine.Board) *cobra.Command {
	return &cobra.Command{
		Use:         "accept-check {slug|id|handle, check, reason, agreed_by, why?}",
		Short:       "accept a should of a project's approved goal as good enough",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Record that a should of a project's approved goal is good enough as it stands, for the final report.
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

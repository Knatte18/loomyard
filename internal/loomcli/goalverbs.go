// goalverbs.go implements `goal-propose` and `goal-approve`, loom role verbs of the Goal-Approval row.
// The first notes the record that is put to the operator, and the second writes their approval of it to the project.

package loomcli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/spf13/cobra"
)

// goalApprovalEngine is the engine of the recipe row that takes the operator's approval of a goal.
const goalApprovalEngine = "GoalApproval"

// goalProposalNote is the note of the record last put to the operator.
type goalProposalNote struct {
	// Hash is the hash of the record.
	Hash string `json:"hash"`
	// Turn is the position of the session's turn that put the record to the operator.
	Turn int64 `json:"turn"`
}

// goalApprovalNote is the note of the record the operator approved.
type goalApprovalNote struct {
	// Hash is the hash of the record.
	Hash string `json:"hash"`
	// Project is the project whose goal the record states.
	Project string `json:"project"`
}

// goalVerbDeps carries the seams and paths that both goal verbs read and write through.
type goalVerbDeps struct {
	row verbRow
	// findings answers what the discussion check finds in the record.
	findings func() ([]discussionparser.Finding, error)
	// newestTurn answers the newest turn of the calling session, and false when the caller is no running session.
	newestTurn func() (shuttleengine.Turn, bool, error)
	// project answers the slug of the project whose goal the record states.
	project func() (string, error)
	// approve writes the goal record states to project with the operator's approval, and returns a warning, empty for none.
	approve func(project, record string) (warning string, err error)

	recordPath   string
	proposalPath string
	approvalPath string
}

// recordHash returns the hash the goal notes tell a decision record by.
func recordHash(record []byte) string {
	sum := sha256.Sum256(record)
	return hex.EncodeToString(sum[:])
}

// readGoalNote reads the goal note at path into note, and reports whether there is one.
func readGoalNote(path string, note any) (bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(data, note); err != nil {
		return false, fmt.Errorf("parse %s: %w", path, err)
	}
	return true, nil
}

// writeGoalNote writes note to path.
func writeGoalNote(path string, note any) error {
	data, err := json.MarshalIndent(note, "", "  ")
	if err != nil {
		return err
	}
	return fsx.AtomicWriteBytes(path, append(data, '\n'))
}

// refuseGoalCall refuses verb with reason and the way forward.
func refuseGoalCall(out io.Writer, verb, reason, wayForward string) int {
	return output.Err(out, fmt.Sprintf("loom: %s: %s; way forward: %s", verb, reason, wayForward))
}

// goalProposeVerb checks the record and notes that it is put to the operator in the calling session's turn.
// It reports a JSON envelope and returns the exit code.
// Findings come back in an error envelope, and note nothing.
func goalProposeVerb(out io.Writer, deps goalVerbDeps) int {
	const verb = "goal-propose"
	if code, refused := refuseAwayFrom(out, verb, deps.row); refused {
		return code
	}
	record, err := os.ReadFile(deps.recordPath)
	if err != nil {
		return rowVerbFailure(out, verb, "read the decision record", err)
	}
	findings, err := deps.findings()
	if err != nil {
		return rowVerbFailure(out, verb, "check the decision record", err)
	}
	if len(findings) > 0 {
		return output.ErrFields(out, "loom: goal-propose: the record is not yet valid; way forward: fix each finding in the record, then run lym loom goal-propose again", map[string]any{
			"findings": renderFindings(findings),
		})
	}
	turn, code := callingTurn(out, verb, deps)
	if code != 0 {
		return code
	}
	if err := writeGoalNote(deps.proposalPath, goalProposalNote{Hash: recordHash(record), Turn: turn.Position}); err != nil {
		return rowVerbFailure(out, verb, "note the proposed record", err)
	}
	return output.Ok(out, map[string]any{
		"valid": true,
		"note": fmt.Sprintf("the record passes its checks; show the operator its goal, checks, budget and level now, tell them that typing `%s` as a message of its own approves them, and end your turn",
			loomengine.GoalApprovalPhrase),
	})
}

// callingTurn returns the newest turn of the session that runs verb.
// It returns a non-zero exit code when it refused or could not read the turn.
func callingTurn(out io.Writer, verb string, deps goalVerbDeps) (shuttleengine.Turn, int) {
	turn, found, err := deps.newestTurn()
	if err != nil {
		return shuttleengine.Turn{}, rowVerbFailure(out, verb, "read the session's turns", err)
	}
	if !found {
		return shuttleengine.Turn{}, refuseGoalCall(out, verb, "the caller is no running session of this run",
			"the Goal-Approval session runs the verb itself, in the pane the operator answers in")
	}
	return turn, 0
}

// goalApproveVerb writes the goal, the checks and the budget of the record to the project.
// The operator's approval at the record's level goes with them.
// It reports a JSON envelope and returns the exit code.
// It takes only an approval the operator typed in the calling session after that same record was put to them.
func goalApproveVerb(out io.Writer, deps goalVerbDeps) int {
	const verb = "goal-approve"
	if code, refused := refuseAwayFrom(out, verb, deps.row); refused {
		return code
	}
	proposeAgain := fmt.Sprintf("run lym loom goal-propose, show the operator the record's goal, checks, budget and level, and have them type `%s`", loomengine.GoalApprovalPhrase)
	var proposal goalProposalNote
	proposed, err := readGoalNote(deps.proposalPath, &proposal)
	if err != nil {
		return rowVerbFailure(out, verb, "read the note of the proposed record", err)
	}
	if !proposed {
		return refuseGoalCall(out, verb, "this session has put no record to the operator", proposeAgain)
	}
	record, err := os.ReadFile(deps.recordPath)
	if err != nil {
		return rowVerbFailure(out, verb, "read the decision record", err)
	}
	hash := recordHash(record)
	if hash != proposal.Hash {
		return refuseGoalCall(out, verb, "the record has changed since it was put to the operator", proposeAgain)
	}
	turn, code := callingTurn(out, verb, deps)
	if code != 0 {
		return code
	}
	if turn.Position <= proposal.Turn || !strings.EqualFold(strings.TrimSpace(turn.OperatorText), loomengine.GoalApprovalPhrase) {
		return refuseGoalCall(out, verb, fmt.Sprintf("the newest message of this session is not `%s`, typed by the operator after the record was put to them", loomengine.GoalApprovalPhrase),
			"end your turn, and run lym loom goal-approve first thing in the turn that message starts")
	}

	project, err := deps.project()
	if err != nil {
		return rowVerbFailure(out, verb, "find the goal's project", err)
	}
	warning, err := deps.approve(project, string(record))
	if err != nil {
		return rowVerbFailure(out, verb, "write the approved goal to the project", err)
	}
	if err := writeGoalNote(deps.approvalPath, goalApprovalNote{Hash: hash, Project: project}); err != nil {
		return rowVerbFailure(out, verb, "note the approval", err)
	}
	fields := map[string]any{"approved": true, "project": project}
	if warning != "" {
		fields["warning"] = warning
	}
	return output.Ok(out, fields)
}

// goalVerbDeps assembles the seams of the goal verbs for the run that c has armed.
// It opens nothing itself: reading and writing happen when a seam is used.
func (c *loomCLI) goalVerbDeps() goalVerbDeps {
	return goalVerbDeps{
		row: verbRow{
			name:     loomshed.NameGoalApproval,
			without:  "it approves no goal; way forward: none is needed, since only the interview of a goal project does",
			inRecipe: func() (string, bool, error) { return loomrecipe.EngineRow(c.recipe, goalApprovalEngine) },
			current:  func() (string, error) { return currentRunRow(c.location) },
		},
		findings: func() ([]discussionparser.Finding, error) { return loomshed.ValidateDiscussion(c.discussionCheck()) },
		newestTurn: func() (shuttleengine.Turn, bool, error) {
			cfg, engines, err := sessionReaderOf(c.location)
			if err != nil {
				return shuttleengine.Turn{}, false, err
			}
			return shuttleengine.ReadNewestTurn(cfg, c.location.AnchorPath(), engines, os.Getenv(agentname.StrandNameEnv))
		},
		project: func() (string, error) {
			project, err := goalProject(c.location)
			return project.Slug, err
		},
		approve: func(project, record string) (string, error) {
			board, err := openHubBoard(c.location)
			if err != nil {
				return "", err
			}
			_, warning, err := board.ApproveInterviewedGoal(project, record)
			return warning, err
		},
		recordPath:   c.env.DecisionRecordPath,
		proposalPath: loomengine.GoalProposal(c.location),
		approvalPath: loomengine.GoalApproval(c.location),
	}
}

// goalVerbCmd builds the subcommand that runs verb over the deps of the armed run.
func (c *loomCLI) goalVerbCmd(use, short, long string, verb func(io.Writer, goalVerbDeps) int) *cobra.Command {
	return &cobra.Command{
		Use:         use,
		Short:       short,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceRole},
		Long:        long,
		Args:        cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), verb(cmd.OutOrStdout(), c.goalVerbDeps()))
			return nil
		},
	}
}

// goalProposeCmd builds the `goal-propose` subcommand.
func (c *loomCLI) goalProposeCmd() *cobra.Command {
	return c.goalVerbCmd("goal-propose", "check a goal interview's record and note that it is put to the operator", `goal-propose runs the discussion check over the decision record of a goal
interview, the form of its goal, checks, budget and level included, and notes the
record as the one put to the operator. The Goal-Approval session runs it
before it shows the operator the record, and again after each change.
Findings come back in the envelope. It takes no arguments, and is refused
while the run stands at another row.

Example:
  lym loom goal-propose`, goalProposeVerb)
}

// goalApproveCmd builds the `goal-approve` subcommand.
func (c *loomCLI) goalApproveCmd() *cobra.Command {
	return c.goalVerbCmd("goal-approve", "write the goal the operator approved to its project", `goal-approve writes the goal, the checks and the budget of the decision
record to the project of the run's task, with the operator's approval at the level
the record states. The Goal-Approval session runs it in the turn the operator starts by typing
`+"`"+loomengine.GoalApprovalPhrase+"`"+` as a message of its own. It reads who started that turn, so
it is refused on anyone else's word, on any other text, and when the record
has changed since lym loom goal-propose. It takes no arguments.

Example:
  lym loom goal-approve`, goalApproveVerb)
}

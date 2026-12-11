// raddletable.go implements RaddleTable, the table factory of the Raddle-Write row, and the raddle run's modes.
// RaddleTable is a pure composer: it resolves the raddle agent's model and names the file the agent ends on,
// and it returns the seatengine.Table that the row's seat producer runs.
// It does no spawning, polling or filesystem writing itself.

package loomengine

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// raddleRole is the agent-name role that the Raddle-Write spawn carries.
const raddleRole = "raddle"

// raddleStencil is the stencil that opens the raddle agent's seat.
const raddleStencil = "raddle-template-agent"

// RaddleMode is how a raddle run gets the approval that files its proposal.
// Raddle-Write records it in the run's raddle state at its first call, and every later reader takes it from there.
type RaddleMode string

// The modes of a raddle run.
const (
	// RaddleModeAuto files the proposal once its gate passes, with no operator present.
	RaddleModeAuto RaddleMode = "auto"
	// RaddleModeInteractive files the proposal only on the operator's approval, given in the agent's pane.
	RaddleModeInteractive RaddleMode = "interactive"
	// RaddleModeParent files the proposal only on the approval of the run's parent, given as a creel answer.
	RaddleModeParent RaddleMode = "parent"
)

// AwaitsApproval reports whether a proposal of the mode files only once `lym loom raddle-approve` records its approval.
func (m RaddleMode) AwaitsApproval() bool {
	return m == RaddleModeInteractive || m == RaddleModeParent
}

// RaddleModeAt returns the mode a raddle run records at its first call, at the run's autonomy level.
// Where the settlement table has the orch approve a raddle proposal, the mode is parent and autoApprove is not called.
// Elsewhere autoApprove, the loom.raddle.auto_approve setting, gives auto when true and interactive when false;
// its error is returned as is.
func RaddleModeAt(level stopclass.Level, autoApprove func() (bool, error)) (RaddleMode, error) {
	if stopclass.Decide(stopclass.ActionRaddleProposal, stopclass.Reading{Level: level, Read: true}) == stopclass.VerdictOrch {
		return RaddleModeParent, nil
	}
	auto, err := autoApprove()
	if err != nil {
		return "", err
	}
	if auto {
		return RaddleModeAuto, nil
	}
	return RaddleModeInteractive, nil
}

// raddlePresentRules says how to present the proposal to its approver.
// The interactive and parent modes share it.
const raddlePresentRules = "Show the parts as a table with a column of each part's recipe, such as `darn`, a column of its profile, such as `solid`, " +
	"and a column of its dependencies, by part slug, so what each part runs as and the order read from the table alone. " +
	"In the text around the table, give only the reasons for each recipe and profile and the alternatives you set aside, never the recipe or profile again. " +
	"Name each order departure the proposal lists, with its cost. " +
	"Say that every task lands on the board released and starts once the tasks it depends on have landed, " +
	"and that a beam's tasks are released once its project is made a beam. "

// raddleModeRules returns the {{.mode_rules}} block of the raddle agent.
// In auto mode the agent ends on the complete proposal file with no operator present.
// In interactive mode it checks the proposal and puts it to the operator in the pane;
// in parent mode it puts it to its parent in a creel post that expects a reply.
// Either way it shows a table of the parts with their recipes, profiles and dependencies.
// It names the order departures with their costs, and says that the tasks land released.
// The prose around the table keeps only the reasons for each recipe and profile and the alternatives set aside.
// It then records the approval.
func raddleModeRules(mode RaddleMode, proposalPath string) string {
	switch mode {
	case RaddleModeInteractive:
		return "This session is running interactively: an operator is present at the pane. " +
			"Once the proposal is complete, run `lym loom raddle-propose`, which checks the file and tells your parent that a proposal waits. " +
			"Then put the proposal to the operator in the pane as plain text. " +
			raddlePresentRules +
			"Revise the file while the operator questions or corrects the split, the order, the recipes or the profiles; run `lym loom raddle-propose` again after each revision. " +
			"Run `lym loom raddle-approve` only on the operator's explicit approval, never without it, and then end your turn."
	case RaddleModeParent:
		return "This session is running autonomously: no operator is present, and your parent approves the split. " +
			"Once the proposal is complete, run `lym loom raddle-propose`, which checks the file and tells your parent that a proposal waits. " +
			"Then put the proposal to your parent with `lym creel post --parent --expect-reply \"<text>\"`, naming the proposal file `" + proposalPath + "`, and end your turn to wait for the answer. " +
			raddlePresentRules +
			"Ask your parent to answer approve, or to name what to change. " +
			"When the answer names a change to the split, the order, the recipes or the profiles, revise the file, run `lym loom raddle-propose` again and put the revised proposal to your parent the same way. " +
			"Run `lym loom raddle-approve` only on your parent's explicit approval of the proposal as it stands, never without it, and then end your turn."
	default:
		return "This session is running in auto mode: no operator is present. " +
			"Settle every question yourself from the Sketch, the board and the code, and end your turn on the complete proposal file at `" + proposalPath + "`. " +
			"The proposal is checked when you end, and what it finds comes back to you."
	}
}

// raddleReturnNote returns the {{.return_note}} block.
// It is empty on a first session;
// after a return it gives the reason the filing returned the proposal, with the file to start from.
// Auto mode sets the returned proposal aside at returnedPath;
// the interactive and parent modes keep it at proposalPath with its approval cleared.
// The note then has the agent put it to the operator or the parent again.
func raddleReturnNote(mode RaddleMode, returnReason, proposalPath, returnedPath string) string {
	if returnReason == "" {
		return ""
	}
	if !mode.AwaitsApproval() {
		return fmt.Sprintf("The filing returned your last proposal: %s\nIt is set aside at `%s`. Start from it, fix what the reason names, and write the corrected proposal at `%s`.", returnReason, returnedPath, proposalPath)
	}
	approver := "the operator"
	if mode == RaddleModeParent {
		approver = "your parent"
	}
	return fmt.Sprintf("The filing returned your last proposal and cleared its approval: %s\nThe proposal is still at `%s`. Start from it, fix what the reason names, run `lym loom raddle-propose`, and put the corrected proposal to %s again.", returnReason, proposalPath, approver)
}

// RaddleTable builds the seatengine.Table of one Raddle-Write run: one lead that writes the raddle proposal.
// The lead's model is cfg.Raddle.Model resolved through reg, and the seat is interactive in interactive mode.
// Its one output is the approval record in the interactive and parent modes, written by `lym loom raddle-approve`.
// In auto mode the output is the proposal file,
// so the session ends on the approval or on the finished proposal.
// mode also selects the prompt's mode text.
// returnReason is the reason a Raddle-File return gave, empty on a first session;
// it fills the prompt's return note with the set-aside proposal's path.
// The opening stencil is read at call time from stencilsDir.
// The prompt points at the proposal format spec under specsDir.
// The seat engine renders the seat's parent directive from its geometry.
// The table carries no gate; the producer entry sets it.
func RaddleTable(layout *lymcwd.Location, stencilsDir, specsDir string, cfg Config, reg modelspec.Registry, slug string, mode RaddleMode, returnReason string) (seatengine.Table, error) {
	if slug == "" {
		return seatengine.Table{}, fmt.Errorf("loom: RaddleTable: slug must not be empty")
	}
	choice, err := resolveModelChoice(cfg.Raddle.Model, reg)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("loom: RaddleTable: raddle role model-spec: %w", err)
	}

	interactive := mode == RaddleModeInteractive
	output := RaddleProposal(layout)
	if mode.AwaitsApproval() {
		output = RaddleApproval(layout)
	}
	return seatengine.Table{
		RolePrefix:  raddleRole,
		Segment:     segmentcolor.Discussion,
		Timeout:     time.Duration(cfg.Discussion.TimeoutMin) * time.Minute,
		Interactive: interactive,
		Values: map[string]string{
			"slug":                 slug,
			"specs_dir":            specsDir,
			"decision_record_path": DiscussionDecisionRecord(layout),
			"proposal_path":        RaddleProposal(layout),
			subagentModelKey:       cfg.SubagentModel,
			"mode_rules":           raddleModeRules(mode, RaddleProposal(layout)),
			"return_note":          raddleReturnNote(mode, returnReason, RaddleProposal(layout), RaddleReturnedProposal(layout)),
		},
		Optional: []string{"return_note"},
		Seats: []seatengine.Seat{{
			Stencil:     raddleStencil,
			ModelChoice: choice,
			Outputs:     []string{output},
			ConfigRole:  agentconfig.RoleRaddle,
			ModelKey:    RaddleModel,
		}},
	}, nil
}

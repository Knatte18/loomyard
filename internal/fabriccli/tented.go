// tented.go holds what `lym fabric` does inside a tent with a verb that would write the code store:
// it refuses the verb, or has a merge step run on the host.

package fabriccli

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/spf13/cobra"
)

// tentedRefusalReason is the clause every refusal of a code-store write inside a tent carries.
const tentedRefusalReason = "inside a tent, where it would write the code store"

// tentedCodeStoreRefusal returns the refusal text for an invocation of cmd that would write the code store from a tent.
// The code store is that of the session's worktree.
// It returns "" when the invocation may go on.
// That is so outside a tent and in any other repository.
// It is also so for a verb that writes no code store, and for the merge steps, which the host runs.
func tentedCodeStoreRefusal(cmd *cobra.Command) string {
	dir, err := verbTargetDir(cmd)
	if err != nil {
		return ""
	}
	// A clone makes its repository at the destination, so no checkout around it is judged.
	if cmd.Name() != "clone" {
		if root, _, err := dotgit.FindRoot(dir); err == nil {
			dir = worktreeOwningRecordsDir(root)
		}
	}
	// `commit` writes the records store alone.
	if !tenting.InCodeStore(dir) || mergeTaskVerb(cmd) || cmd.Name() == "commit" {
		return ""
	}
	// A --remote sweep fetches into the code store even when it applies nothing.
	remote, _ := cmd.Flags().GetBool("remote")
	if readerVerb(cmd) && !remote {
		return ""
	}
	return fmt.Sprintf("lym fabric %s is refused %s; way forward: the operator runs it from a host shell, "+
		"and a session that needs it stops and reports status: FAILED", cmd.Name(), tentedRefusalReason)
}

// hostMergeRunner runs a merge step on the host, nil until installed.
var hostMergeRunner func(location *lymcwd.Location, step string, paths []string) (answer []byte, refusal string, err error)

// InstallHostMergeRunner installs, for the whole process, how a tented merge step runs on the host.
// run runs the step in the worktree at location, and paths are those of a stage step.
// It returns the host's JSON answer and the refusal text of a step that failed, and err when the step did not run.
// A process that runs a merge verb inside a tent needs it before the verb.
func InstallHostMergeRunner(run func(location *lymcwd.Location, step string, paths []string) (answer []byte, refusal string, err error)) {
	hostMergeRunner = run
}

// hostMergeAnswer is the answer of a merge step the host ran: the fields of the merge envelope.
type hostMergeAnswer struct {
	Conflicts       []string `json:"conflicts"`
	Committed       bool     `json:"committed"`
	AlreadyUpToDate bool     `json:"already_up_to_date"`
	Staged          []string `json:"staged"`
	// Unresolved are the paths a failed step still lists as conflicted.
	Unresolved []string `json:"unresolved"`
}

// runMergeStepTented runs the merge step in the worktree at loc on the host.
// It prints the host's answer in the envelope the step prints in process.
// paths are those of a stage step.
// It reports every failure on cmd's output and returns nil.
func runMergeStepTented(cmd *cobra.Command, loc *lymcwd.Location, step string, paths []string) error {
	out := cmd.OutOrStdout()
	// The host run reports no mutation record.
	var none fabriclayout.Mutations
	fail := func(err error) error {
		clihelp.SetExit(cmd.Context(), errWithRecord(out, none, err))
		return nil
	}

	if hostMergeRunner == nil {
		return fail(errors.New("fabric: this process has no way to run a merge step on the host; way forward: run the step with the lym binary"))
	}
	raw, refusal, err := hostMergeRunner(loc, step, paths)
	if err != nil {
		return fail(err)
	}
	var answer hostMergeAnswer
	var unreadable error
	if len(raw) > 0 {
		unreadable = json.Unmarshal(raw, &answer)
	}
	if refusal != "" {
		clihelp.SetExit(cmd.Context(), writeMergeEnvelope(out, fabriclayout.MergeResult{Conflicts: answer.Unresolved}, errors.New(refusal), nil))
		return nil
	}
	if len(raw) == 0 {
		unreadable = errors.New("it recorded none")
	}
	if unreadable != nil {
		return fail(fmt.Errorf("fabric: read the host runner's answer: %w; way forward: read the merge's state with `lym fabric status`", unreadable))
	}
	if step == fabriclayout.MergeStepStage {
		clihelp.SetExit(cmd.Context(), okWithRecord(out, none, map[string]any{"staged": uniquePreservingOrder(answer.Staged)}))
		return nil
	}
	merged := fabriclayout.MergeResult{Conflicts: answer.Conflicts, Committed: answer.Committed, AlreadyUpToDate: answer.AlreadyUpToDate}
	var warnings []string
	if step == fabriclayout.MergeStepIn && mergeInChecksInFlight(merged, nil) {
		warnings = websterInFlightWarnings(loc)
	}
	clihelp.SetExit(cmd.Context(), writeMergeEnvelope(out, merged, nil, warnings))
	return nil
}

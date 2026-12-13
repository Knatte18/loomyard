// tentedrun.go implements the run verb inside a tent, where the broker's webster kind runs Master on the host.

package webstercli

import (
	"encoding/json"
	"fmt"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/strandbroker"
	"github.com/spf13/cobra"
)

// tentedRunAnswer holds the four keys of the answer the host runner records for a webster run.
type tentedRunAnswer struct {
	Outcome      string `json:"outcome"`
	StuckReason  string `json:"stuck_reason"`
	BatchesDone  int    `json:"batches_done"`
	SummaryTitle string `json:"summary_title"`
}

// runTented asks the broker for the webster kind of this worktree, joins it and prints the recorded answer.
// It refuses --fresh, which the kind carries no option for.
// A join past its keep-warm cap prints the run id and exits 1; calling the verb again joins the same run.
func (c *websterCLI) runTented(cmd *cobra.Command, fresh bool) error {
	out := cmd.OutOrStdout()
	if fresh {
		err := shuttleengine.NoBrokerRequest("lym webster run --fresh carries no option to the broker's webster kind")
		clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
		return nil
	}
	result, err := c.runner.RunKind(string(strandbroker.KindWebster), c.worktreeName, 0)
	if err != nil {
		clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
		return nil
	}
	if result.Error != "" {
		clihelp.SetExit(cmd.Context(), output.Err(out, result.Error))
		return nil
	}
	var answer tentedRunAnswer
	if err := json.Unmarshal(result.Answer, &answer); err != nil {
		clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("webster: the recorded answer of the run is unreadable: %v", err)))
		return nil
	}
	clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{
		"outcome":       answer.Outcome,
		"stuck_reason":  answer.StuckReason,
		"batches_done":  answer.BatchesDone,
		"summary_title": answer.SummaryTitle,
	}))
	return nil
}

// join.go implements the `join` shuttle verb.
// It waits on a brokered run by its id and prints the result its host runner recorded.

package shuttlecli

import (
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/spf13/cobra"
)

// joinCmd builds the `join` subcommand, which joins the brokered run of one id until its result is recorded.
// A run whose join passed its keep-warm cap is joined again by its id.
func (c *shuttleCLI) joinCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "join <run-id>",
		Short:       "wait on a brokered run by its id and print its recorded result",
		Args:        cobra.ExactArgs(1),
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `join waits on the run of the given id, running or finished, until its
host runner has recorded its result, and prints that result as one JSON
envelope: the outcome, the gate verdict when the run had one, the shuttle
run directory, the kind's answer and the recorded error with its way forward.
It exits 0 for a done outcome with no error and 1 otherwise.
A join that passes its keep-warm cap prints the id and exits 1;
calling it again keeps joining.

Only a caller inside a tent has brokered runs with an id.
A host shell waits on a run with lym shuttle run itself.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			id := args[0]
			if !c.runner.Brokered() {
				clihelp.SetExit(cmd.Context(), output.Err(out, "join: only a tented caller's brokered runs carry an id; a host shell waits on a run with lym shuttle run itself; the input is lym shuttle join from a host shell"))
				return nil
			}
			result, err := c.runner.JoinRun(id)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.ErrFields(out, err.Error(), map[string]any{"runId": id}))
				return nil
			}
			fields := map[string]any{
				"runId":   id,
				"outcome": string(result.Outcome),
				"runDir":  result.RunDir,
			}
			if result.Gate != nil {
				fields["gatePassed"] = result.Gate.Passed
			}
			if len(result.Answer) > 0 {
				fields["answer"] = result.Answer
			}
			if result.Error != "" {
				clihelp.SetExit(cmd.Context(), output.ErrFields(out, result.Error, fields))
				return nil
			}
			if result.Outcome != shuttleengine.OutcomeDone {
				clihelp.SetExit(cmd.Context(), output.ErrFields(out, "the run ended with outcome "+string(result.Outcome), fields))
				return nil
			}
			clihelp.SetExit(cmd.Context(), output.Ok(out, fields))
			return nil
		},
	}
}

// hookbatching.go implements the hidden hook-batching verb for a session's after-tool-call hook:
// it nudges the session back to batching its calls.

package shuttlecli

import (
	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// hookBatchingCmd builds the hidden hook-batching verb for a session's after-tool-call hook.
// Its standard output is the engine's hook output carrying a nudge, or nothing.
func hookBatchingCmd() *cobra.Command {
	return hookCommand(&cobra.Command{
		Use:   shuttleengine.BatchingHookVerb + " <engine> <state-file>",
		Short: "print the engine's batching nudge for the tool call on standard input (run by the hook)",
		Long: `hook-batching reads the engine's after-tool-call hook input from standard
input, judges the call and the calling chain's recent messages against the
run's batching nudge state file, and prints the engine's hook output that adds one
line naming the breach and the rule to the session's context. With no breach,
below the state file's context threshold or past its nudge cap it prints
nothing. It needs no hub and reads no config: the state file carries the
settings the run started with. A failure goes to standard error, and the exit
code is always 0.`,
		Args: cobra.ExactArgs(2),
	}, func(cmd *cobra.Command, args []string) error {
		nudger, payload, err := hookInput(cmd, args[0], shuttleengines.BatchingNudger, "batching nudge")
		if err != nil {
			return err
		}
		output, err := nudger.BatchingNudge(args[1], payload)
		if err != nil || len(output) == 0 {
			return err
		}
		_, err = cmd.OutOrStdout().Write(append(output, '\n'))
		return err
	})
}

// hookaskend.go implements the hidden hook-ask-end verb for a session's after-tool-call hooks:
// it records in the run's events file that a call which waited on an answer has ended.

package shuttlecli

import (
	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// hookAskEndCmd builds the hidden hook-ask-end verb for a session's after-tool-call hooks.
// It prints nothing on success.
func hookAskEndCmd() *cobra.Command {
	return hookCommand(&cobra.Command{
		Use:   shuttleengine.AskEndHookVerb + " <engine> <events-file>",
		Short: "record the end of a call that waited on an answer in a run's events file (run by the hook)",
		Long: `Can be used to stop a session reading as asking once its question is settled.

When the ended call in the after-tool-call hook input on standard input had a
permission dialog or question open, it records that end in the run's events
file. It needs no hub or config. A failure goes to standard error; the exit code
is always 0.`,
		Args: cobra.ExactArgs(2),
	}, func(cmd *cobra.Command, args []string) error {
		recorder, payload, err := hookInput(cmd, args[0], shuttleengines.AskEndRecorder, "ask-end hook")
		if err != nil {
			return err
		}
		return recorder.RecordAskEnd(args[1], payload)
	})
}

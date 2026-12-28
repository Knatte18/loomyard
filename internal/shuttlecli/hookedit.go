// hookedit.go implements the hidden hook-edit verb for a session's after-edit hook:
// it records the edited file in the run's edit records file.

package shuttlecli

import (
	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// hookEditCmd builds the hidden hook-edit verb for a session's after-edit hook.
// It prints nothing on success.
func hookEditCmd() *cobra.Command {
	return hookCommand(&cobra.Command{
		Use:   shuttleengine.EditHookVerb + " <engine> <edit-records-file>",
		Short: "record the file edit on standard input in a run's edit records file (run by the hook)",
		Long: `hook-edit reads the engine's after-edit hook input from standard input and
appends a record of each edited file and a hash of its content to the run's edit
records file. The run's wait counts the edits that return a file to content it held
earlier, to tell its parent about an agent that undoes or repeats its own edits.
It needs no hub and reads no config. A failure goes to standard error, and the
exit code is always 0.`,
		Args: cobra.ExactArgs(2),
	}, func(cmd *cobra.Command, args []string) error {
		recorder, payload, err := hookInput(cmd, args[0], shuttleengines.EditRecorder, "edit hook")
		if err != nil {
			return err
		}
		return recorder.RecordEdit(args[1], payload)
	})
}

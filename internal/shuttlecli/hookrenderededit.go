// hookrenderededit.go implements the hidden hook-rendered-edit verb for a session's before-tool hook on a file edit:
// it refuses an edit that the next heddle render would overwrite.

package shuttlecli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/shellguard"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// hookRenderedEditCmd builds the hidden hook-rendered-edit verb for a session's before-tool hook on a file edit.
// Its standard output is the hook output that denies the call, or nothing.
func hookRenderedEditCmd() *cobra.Command {
	return hookCommand(&cobra.Command{
		Use:   shuttleengine.RenderedEditHookVerb + " <engine>",
		Short: "deny the file edit on standard input when heddle rendered the file (run by the hook)",
		Long: `Can be used to stop an agent's edit that the next heddle render would overwrite.

It reads the before-tool hook input on standard input and prints hook output
denying the call when a file the call edits is one heddle rendered. Any other
call prints nothing. It needs no hub or config. A failure goes to standard
error and denies nothing, and the exit code is always 0.`,
		Args: cobra.ExactArgs(1),
	}, func(cmd *cobra.Command, args []string) error {
		reader, payload, err := hookInput(cmd, args[0], shuttleengines.EditedFilesReader, "rendered-edit hook")
		if err != nil {
			return err
		}
		files, err := reader.EditedFiles(payload)
		if err != nil {
			return err
		}
		for _, file := range files {
			rendered, err := heddleengine.RenderedFile(file)
			if err != nil {
				return err
			}
			if rendered {
				_, err := fmt.Fprintln(cmd.OutOrStdout(), shellguard.DenyOutput(shuttleengine.RenderedEditSteer))
				return err
			}
		}
		return nil
	})
}

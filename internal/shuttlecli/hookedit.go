// hookedit.go implements the hidden hook-edit verb, which does nothing:
// a session that an older build started still runs it after each file edit.

package shuttlecli

import (
	"io"

	"github.com/spf13/cobra"
)

// hookEditCmd builds the hidden hook-edit verb, which takes an after-edit hook's input and records nothing.
// It prints nothing on success.
func hookEditCmd() *cobra.Command {
	return hookCommand(&cobra.Command{
		Use:   "hook-edit <engine> <edit-records-file>",
		Short: "do nothing (run by the after-edit hook of a session an older build started)",
		Long: `Can be used by a session an older build started, whose hooks still name this verb.

It reads the hook input on standard input to its end, writes no file and prints
nothing. It needs no hub or config, and the exit code is always 0.`,
		Args: cobra.ExactArgs(2),
	}, func(cmd *cobra.Command, _ []string) error {
		// A hook that exits with its input unread can give the provider a broken pipe.
		_, err := io.Copy(io.Discard, cmd.InOrStdin())
		return err
	})
}

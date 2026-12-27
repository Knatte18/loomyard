// copy.go implements the `copy` reed verb, which puts its standard input into the copying client's clipboard.
// tmux runs it for each copy, so it prints nothing on success and skips the stencil-seed pass.

package reedcli

import (
	"errors"
	"fmt"
	"io"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/spf13/cobra"
)

// validateCopyFlags refuses a copy call whose socket or tmux value is empty, naming the flag.
func validateCopyFlags(socketPath, tmuxPath string) error {
	if socketPath == "" {
		return errors.New("--socket must be a non-empty tmux socket path")
	}
	if tmuxPath == "" {
		return errors.New("--tmux must be a non-empty path to the tmux binary")
	}
	return nil
}

// copyCmd returns the `copy` command.
func (c *reedCLI) copyCmd() *cobra.Command {
	var socketPath, tmuxPath, clientName string

	cmd := &cobra.Command{
		Use:   "copy",
		Short: "put standard input into the copying tmux client's clipboard",
		Long: `copy puts its standard input into the clipboard of the tmux client that
--client names, or of the server's most recently active client without it.
It sends the text to that client's terminal as a clipboard sequence (OSC 52),
and writes the clipboard of a local desktop through wl-copy, xclip or xsel.
A client attached over SSH, or with none of these tools, gets the sequence
only, with no error. It reads no config and no state, and prints nothing on
success: tmux runs it for text copied in a pane.

Example:
  lym reed copy --socket /tmp/tmux-1000/default --tmux /usr/bin/tmux`,
		Annotations: map[string]string{
			clihelp.AudienceAnnotation:        clihelp.AudienceRole,
			clihelp.SkipStencilSeedAnnotation: clihelp.AnnotationEnabled,
		},
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			out := cmd.OutOrStdout()

			if err := validateCopyFlags(socketPath, tmuxPath); err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			text, err := io.ReadAll(cmd.InOrStdin())
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("read standard input: %v", err)))
				return nil
			}
			if err := reedengine.CopyToClipboard(tmuxPath, socketPath, clientName, text); err != nil {
				// tmux drops the output of a copy command, so only the log shows the failure.
				logger.Warn("reedcli: the copied text did not reach the clipboard", "socket", socketPath, "client", clientName, "err", err)
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&socketPath, "socket", "", "path of the tmux server's socket (required)")
	cmd.Flags().StringVar(&tmuxPath, "tmux", "", "path to the tmux binary (required)")
	cmd.Flags().StringVar(&clientName, "client", "", "name of the tmux client that copied")

	return cmd
}

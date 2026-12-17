// cli.go builds the hidden gitshim verb, which wires one git call to the shim and the strand broker.

package gitshimcli

import (
	"os"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/gitshim"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// Command returns the hidden gitshim verb, which runs its arguments as one git call of a session that has the git shim.
// Every argument reaches the shim unparsed, and the process takes the call's exit status.
func Command() *cobra.Command {
	return &cobra.Command{
		Use:    "gitshim [<arg>...]",
		Short:  "run one git call of a session that has the git shim",
		Hidden: true,
		Annotations: map[string]string{
			clihelp.AudienceAnnotation:        clihelp.AudienceInternal,
			clihelp.SkipStencilSeedAnnotation: clihelp.AnnotationEnabled,
		},
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			streams := gitshim.Streams{Stdin: cmd.InOrStdin(), Stdout: cmd.OutOrStdout(), Stderr: cmd.ErrOrStderr()}
			clihelp.SetExit(cmd.Context(), gitshim.Run(args, streams, dialBroker))
			return nil
		},
	}
}

// dialBroker builds the strand broker's client for the hub of the session's worktree.
func dialBroker() (gitshim.Broker, error) {
	location, err := lymcwd.ResolveWorktree(os.Getenv(tenting.WorktreeEnv))
	if err != nil {
		return nil, err
	}
	client, err := creelcli.BrokerClient(location)
	if err != nil {
		return nil, err
	}
	return client, nil
}

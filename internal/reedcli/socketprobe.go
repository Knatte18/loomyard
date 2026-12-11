// socketprobe.go implements the hidden reed verb a tent's socket check runs inside tenter.

package reedcli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/spf13/cobra"
)

// socketProbeCmd builds the hidden socket probe verb.
// It writes no envelope: its stdout carries one line per socket it connects to and per directory it binds a socket in.
// The check that started it reads those lines.
func (c *reedCLI) socketProbeCmd() *cobra.Command {
	var connect, bind []string
	cmd := &cobra.Command{
		Use:         tenting.SocketProbeVerb,
		Short:       "probe which unix sockets this process can connect to and which directories it can bind in",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `tent-socket-probe connects to each --connect socket and binds a socket in each --bind directory,
removing each socket it binds at once, and prints one line for each that succeeded: "connect <path>" or "bind <dir>".
lym's check of a tenter start runs it inside the tent before a session, a revival or a worktree's code starts there;
it is not a verb to run by hand.
It fails when a bind fails for a reason other than a closed, read-only or missing directory.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			report, err := tenting.SocketProbeReport(connect, bind)
			if err != nil {
				return err
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), report)
			return err
		},
	}
	cmd.Flags().StringArrayVar(&connect, tenting.SocketProbeConnectFlag, nil, "a unix socket to connect to; repeatable")
	cmd.Flags().StringArrayVar(&bind, tenting.SocketProbeBindFlag, nil, "a directory to bind a unix socket in; repeatable")
	return cmd
}

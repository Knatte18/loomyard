// cli.go builds the cobra command tree for the shed subtree.

package shedcli

import (
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/spf13/cobra"
)

// Command returns the cobra command tree for the shed subtree.
func Command() *cobra.Command {
	parent := &cobra.Command{
		Use:   "shed",
		Short: "write the seed of a run that lym loom or lym batten drives",
		Long: `shed holds "seed", which writes the first seed of a run without starting it.
The run is then driven by the verbs of its recipe: "lym batten" for the
batten recipe and "lym loom" for every other one.

Example:
  lym shed seed self --recipe tapestry --param parent=main`,
		// RunE lists the subcommands for a bare "lym shed" and emits a JSON error envelope for "lym shed bogus";
		// without it, cobra prints plain-text help instead.
		RunE: clihelp.GroupRunE,
	}
	parent.AddCommand(newSeedCommand())
	return parent
}

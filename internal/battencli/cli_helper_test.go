// cli_helper_test.go holds the builder of a batten verb command for tests.

package battencli

import (
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/spf13/cobra"
)

// battenVerbCommand returns the shared verb named verb, which accepts exactly one positional argument,
// and sets c.spec to the spec built for that verb.
// The spec is filled with no resolution and no git spawn, so a test can run the command without either.
func battenVerbCommand(c *battenCLI, verb string) *cobra.Command {
	spec := c.specFor(verb)
	c.spec = &spec
	for _, cmd := range shedverbs.Verbs(battenVerbTexts, c.spec) {
		if cmd.Name() == verb {
			cmd.Args = cobra.ExactArgs(1)
			return cmd
		}
	}
	panic("battenVerbCommand: no shedverbs command named " + verb)
}

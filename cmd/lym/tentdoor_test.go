// tentdoor_test.go guards that the list of commands that leave a tent fits lym's command tree.

package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/Knatte18/loomyard/internal/tentdoor"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestEachCommandThatLeavesATentIsListedWithAllItsFlags(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	root := newRoot()
	for _, row := range tentdoor.Rows() {
		command, rest, err := root.Find(strings.Fields(row.Command))
		if err != nil || len(rest) > 0 || !command.Runnable() {
			t.Errorf("%q is no command of lym: %v", row.Command, err)
			continue
		}
		listed := make([]string, 0, len(row.Flags))
		for _, flag := range row.Flags {
			takesNoValue := flag.Kind == tentdoor.Switch || flag.Kind == tentdoor.InputSwitch
			listed = append(listed, flagLine(flag.Name, flag.Short, takesNoValue))
			if (flag.Access != tentdoor.Open) != (flag.Instead != "") {
				t.Errorf("%q: --%s says what to give instead only when some caller is refused it, and always then", row.Command, flag.Name)
			}
		}
		slices.Sort(listed)
		if held := flagLines(command); !slices.Equal(listed, held) {
			t.Errorf("%q is listed with the flags %q; the command has %q, so list each with what its value may be", row.Command, listed, held)
		}
	}
}

// flagLines returns a line for each flag that command alone has, sorted.
func flagLines(command *cobra.Command) []string {
	lines := []string{}
	command.LocalNonPersistentFlags().VisitAll(func(flag *pflag.Flag) {
		if flag.Name != "help" {
			lines = append(lines, flagLine(flag.Name, flag.Shorthand, flag.NoOptDefVal != ""))
		}
	})
	slices.Sort(lines)
	return lines
}

// flagLine words a flag by its names and by whether it stands alone.
func flagLine(name, short string, takesNoValue bool) string {
	line := name + "/" + short
	if takesNoValue {
		line += " alone"
	}
	return line
}

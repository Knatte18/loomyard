// call.go reads the words of a call by its row, and writes them out again in one fixed form.

package tentdoor

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/pflag"
)

// inputPath is the value of a flag or an argument that stands for the call's input.
const inputPath = "-"

// givenFlag is one flag as a call gives it.
type givenFlag struct {
	Flag
	value string
}

// call is a call of a row, read into its parts.
type call struct {
	row Row
	// flags are the flags given, in order.
	flags []givenFlag
	// arguments are the words that are no flag, and dash how many of them stand before a `--`, -1 without one.
	arguments []string
	dash      int
}

// flagReader collects the values of one flag into the call that is being read.
type flagReader struct {
	into *call
	flag Flag
}

// Set implements pflag.Value.
func (r flagReader) Set(value string) error {
	r.into.flags = append(r.into.flags, givenFlag{Flag: r.flag, value: value})
	return nil
}

// String implements pflag.Value.
func (r flagReader) String() string { return "" }

// Type implements pflag.Value.
func (r flagReader) Type() string { return "string" }

// findRow returns the row that words call and the words that are not its command.
// A flag of every command may stand before the command's words or between them, and is then one of the words returned.
func findRow(words []string) (row Row, rest []string, found bool) {
	for _, listed := range table {
		command := strings.Fields(listed.Command)
		if len(command) <= len(strings.Fields(row.Command)) {
			continue
		}
		if after, matches := cutCommand(words, command); matches {
			row, rest, found = listed, after, true
		}
	}
	return row, rest, found
}

// cutCommand returns words without those of command, and whether words call command.
func cutCommand(words, command []string) (rest []string, matches bool) {
	var flags []string
	matched, next := 0, 0
	for ; next < len(words) && matched < len(command); next++ {
		switch {
		case isRootFlag(words[next]):
			flags = append(flags, words[next])
		case words[next] == command[matched]:
			matched++
		default:
			return nil, false
		}
	}
	return slices.Concat(flags, words[next:]), matched == len(command)
}

// isRootFlag reports whether word is a flag of every command that takes no further word.
func isRootFlag(word string) bool {
	name, _, _ := strings.Cut(word, "=")
	return name == "--verbose" || name == "--envelope" || (len(word) > 1 && word[0] == '-' && strings.Trim(word[1:], "v") == "")
}

// readCall reads rest, the words after the command of row.
// Its error is that of a flag the row does not have.
func readCall(row Row, rest []string) (call, error) {
	read := call{row: row}
	set := pflag.NewFlagSet(row.Command, pflag.ContinueOnError)
	set.SetOutput(io.Discard)
	set.Usage = func() {}
	for _, flag := range slices.Concat(row.Flags, rootFlags) {
		added := set.VarPF(flagReader{into: &read, flag: flag}, flag.Name, flag.Short, "")
		switch flag.Kind {
		case Switch, InputSwitch:
			added.NoOptDefVal = "true"
		case Count:
			added.NoOptDefVal = "+1"
		}
	}
	if err := set.Parse(rest); err != nil {
		return call{}, err
	}
	read.arguments, read.dash = set.Args(), set.ArgsLenAtDash()
	return read, nil
}

// refusedFlag returns the refusal of the first flag whose access is above most.
func (c call) refusedFlag(most Access) error {
	for _, flag := range c.flags {
		if flag.Access > most {
			return fmt.Errorf("tent: `lym %s` takes no --%s from inside a tent; way forward: %s", c.row.Command, flag.Name, flag.Instead)
		}
	}
	return nil
}

// words returns the words after `lym` that make the call.
func (c call) words() []string {
	words := strings.Fields(c.row.Command)
	for _, flag := range c.flags {
		words = append(words, "--"+flag.Name+"="+flag.value)
	}
	if c.dash < 0 {
		return append(words, c.arguments...)
	}
	return slices.Concat(words, c.arguments[:c.dash], []string{"--"}, c.arguments[c.dash:])
}

// farmcommand.go renders the command line a farm is sent for a tier or build command.
// It holds the option the farm block of the run's language adds to its toolchain's calls.

package gatecli

import (
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// farmCommandLine returns line, a shell command, as a farm of the language block farm is sent it.
// Each call of the toolchain's first program with a subcommand that takes the block's option gets the option.
// A nil farm changes nothing.
func farmCommandLine(farm *langtable.Farm, line string) string {
	if farm == nil || farm.CommandOption.Option == "" {
		return line
	}
	option := farm.CommandOption
	// A quoted path to the program closes its quote right after the name.
	program := regexp.QuoteMeta(farm.Programs[0])
	calls := regexp.MustCompile(`(?:(?:^|[\s;&|(/'"])` + program + `|/` + program + `["'])\s+([\w-]+)`)
	var rendered strings.Builder
	written := 0
	for _, match := range calls.FindAllStringSubmatchIndex(line, -1) {
		subcommand, end := line[match[2]:match[3]], match[3]
		if !slices.Contains(option.Subcommands, subcommand) || namesFileEnding(shellCommandRest(line[end:]), option.ExceptFiles) {
			continue
		}
		rendered.WriteString(line[written:end] + " " + option.Option)
		written = end
	}
	return rendered.String() + line[written:]
}

// shellCommandRest returns the part of rest that still belongs to the shell command it opens in the middle of.
func shellCommandRest(rest string) string {
	var quote rune
	for i, char := range rest {
		switch {
		case quote != 0:
			if char == quote {
				quote = 0
			}
		case char == '\'' || char == '"':
			quote = char
		case strings.ContainsRune(";&|)\n", char):
			return rest[:i]
		}
	}
	return rest
}

// namesFileEnding reports whether a word of words, the arguments of a command, ends in one of suffixes.
// The words after a lone `--` go to another program and do not count.
func namesFileEnding(words string, suffixes []string) bool {
	for word := range strings.FieldsSeq(words) {
		if word == "--" {
			return false
		}
		name := strings.ToLower(strings.Trim(word, `'"`))
		if slices.ContainsFunc(suffixes, func(suffix string) bool { return strings.HasSuffix(name, suffix) }) {
			return true
		}
	}
	return false
}

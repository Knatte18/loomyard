// reinterpret.go carries a hub's drift.yaml across the retirement of the {skip_file} placeholder.

package driftengine

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
)

// SkipFileRetiredReinterpretationID names the change that stopped drift rendering the {skip_file} placeholder.
const SkipFileRetiredReinterpretationID = "drift-skip-file-retired"

// skipFileValue is the pattern of the placeholder as an argument's whole value.
var skipFileValue = regexp.QuoteMeta(skipFilePlaceholder)

// skipFileArgument matches one argument that hands the placeholder to the command, with the whitespace before it.
// It matches a variable assignment, `-e NAME={skip_file}`, `--env NAME={skip_file}` or `--env=NAME={skip_file}`,
// and a long option whose value is the placeholder:
// any option written `--name={skip_file}`, and `--name {skip_file}` only where the name says it takes a skip file.
// Any other `--name` before the placeholder may be a switch that takes no value, so it is no match.
// The assignment or value may be quoted, and a quote is part of the match only when both quotes are there.
// The quote closing an enclosing `sh -c '...'` string is therefore never taken,
// and an argument that ends such a string stays.
// Its first group holds the whitespace before the argument and its second what ends the argument.
var skipFileArgument = regexp.MustCompile(`(^|\s+)(?:` +
	`(?:-e|--env)(?:\s+|=)` + eitherQuoted(`\w+=`+skipFileValue) +
	`|--[A-Za-z0-9][\w-]*=` + eitherQuoted(skipFileValue) +
	`|--[\w-]*skip[-_]?file[\w-]*\s+` + eitherQuoted(skipFileValue) +
	`)(\s|$)`)

// eitherQuoted returns a pattern matching pattern bare, in double quotes or in single quotes.
func eitherQuoted(pattern string) string {
	return `(?:"` + pattern + `"|'` + pattern + `'|` + pattern + `)`
}

// DropSkipFileArguments carries a hub drift.yaml across the retirement of the {skip_file} placeholder.
// Drift no longer writes a skip file, so a run refuses to execute a capture or compare command holding the placeholder.
// It removes each whole argument of either command that hands the placeholder over.
// One kind assigns it to a variable, as `-e NAME={skip_file}` does.
// The other is a long option's value, written `--name={skip_file}`,
// or `--skip-file {skip_file}` where the option's name says it takes a skip file.
// The command then runs as it ran with an empty skip file.
// Any other use of the placeholder is flagged, since what the command means by it is unknown;
// that includes an argument that ends a quoted shell string, as in `sh -c 'run -e A={skip_file}'`.
// A command with any such use is left whole, its removable arguments included.
// It returns one line per command rewritten and one per command flagged.
// A file with no placeholder in either command is returned unchanged.
// The worktrees argument is unused, as the rewrite judges the file alone.
func DropSkipFileArguments(existing []byte, _ []configengine.HubWorktree) (rewritten []byte, rewrote, flagged []string, err error) {
	var document yaml.Node
	if err := yaml.Unmarshal(existing, &document); err != nil {
		return nil, nil, nil, fmt.Errorf("parse the drift config: %w", err)
	}
	if document.Kind != yaml.DocumentNode || len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return existing, nil, nil, nil
	}
	for _, step := range []string{stepCapture, stepCompare} {
		command := stepCommand(document.Content[0], step)
		if command == nil || !strings.Contains(command.Value, skipFilePlaceholder) {
			continue
		}
		kept := withoutSkipFileArguments(command.Value)
		if strings.Contains(kept, skipFilePlaceholder) {
			flagged = append(flagged, fmt.Sprintf(
				"%s holds %s in a use the reconcile cannot remove safely, so a drift run that executes it is refused; "+
					"way forward: remove it by hand with `lym config drift --set '%s.command=<the command without the placeholder>'` from the prime",
				keyName(step+".command"), skipFilePlaceholder, step))
			continue
		}
		command.Value = kept
		rewrote = append(rewrote, fmt.Sprintf("removed from %s each argument handing over %s, which drift no longer renders",
			keyName(step+".command"), skipFilePlaceholder))
	}
	if len(rewrote) == 0 {
		return existing, nil, flagged, nil
	}
	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(&document); err != nil {
		return nil, nil, nil, fmt.Errorf("write the drift config: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return nil, nil, nil, fmt.Errorf("write the drift config: %w", err)
	}
	return out.Bytes(), rewrote, flagged, nil
}

// stepCommand returns the scalar command node of the step named step under root, or nil when the step declares none.
func stepCommand(root *yaml.Node, step string) *yaml.Node {
	stepNode := mappingValue(root, step)
	if stepNode == nil || stepNode.Kind != yaml.MappingNode {
		return nil
	}
	command := mappingValue(stepNode, "command")
	if command == nil || command.Kind != yaml.ScalarNode {
		return nil
	}
	return command
}

// mappingValue returns the value node of key in the mapping node, or nil when the mapping lacks the key.
func mappingValue(mapping *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

// withoutSkipFileArguments returns command with every argument skipFileArgument matches removed.
// One pass consumes the whitespace between two adjacent arguments, so it repeats until nothing matches.
func withoutSkipFileArguments(command string) string {
	for {
		kept := skipFileArgument.ReplaceAllStringFunc(command, argumentRemainder)
		if kept == command {
			return command
		}
		command = kept
	}
}

// argumentRemainder returns what stays of one matched argument.
// An argument on its own line of a backslash-continued command keeps the line break before it and drops what follows,
// so the continuation before it stays whole.
// Any other argument keeps what ended it, which is the single space between its neighbours.
func argumentRemainder(match string) string {
	parts := skipFileArgument.FindStringSubmatch(match)
	lead, end := parts[1], parts[2]
	if !strings.Contains(lead, "\n") {
		return end
	}
	if end == "\n" {
		return lead + end
	}
	return lead
}

// quietrun.go names what a tier run still runs once its command has printed nothing for a while,
// so a hung test is known by name long before the tier's timeout.

package gatecli

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/logger"
)

// defaultQuietAfter is how long a tier's command prints nothing before the verb first names what it still runs.
const defaultQuietAfter = 2 * time.Minute

// quietWatch returns the watch that names on request.stderr what the tier labelled tier runs while its command is quiet.
// The tests that counter saw start and not end are named when there are any, and the running command lines otherwise.
// With no such test, the line ends in what stillRunning makes of the running command lines.
// repeats is nil, or reports whether an output line leaves the command as quiet as before.
// keep gets each line printed, and "" once no printed line holds any longer.
// The line that holds is also part of the phase request records, when it records one.
func quietWatch(request testRequest, tier string, counter counter, repeats func(line []byte) bool,
	stillRunning func(commands []string) string, keep func(line string)) gaterun.QuietWatch {
	phased := false
	return gaterun.QuietWatch{
		After:   cmp.Or(request.quietAfter, defaultQuietAfter),
		Repeats: repeats,
		Report: func(quiet time.Duration, commands []string) {
			line := quietLine(tier, quiet, counter.result().unfinished, stillRunning(commands))
			logger.Warn("gate test: a tier command prints nothing", "tier", tier, "quiet", quiet, "line", line)
			printLine(request.stderr, line)
			keep(line)
			if request.phase != nil {
				request.phase(runPhase{State: phaseRunning, Tier: tier, Quiet: line})
				phased = true
			}
		},
		Resumed: func() {
			keep("")
			if phased {
				request.phase(runPhase{State: phaseRunning, Tier: tier})
				phased = false
			}
		},
	}
}

// quietLine returns the line saying that tier has printed nothing for quiet, and what it still runs:
// the tests of unfinished, or else the clause otherwise.
func quietLine(tier string, quiet time.Duration, unfinished map[string][]string, otherwise string) string {
	opening := fmt.Sprintf("%s has printed nothing for %s", tier, quiet.Round(time.Second))
	if line := unfinishedTestsLine(unfinished, opening+"; the tests still running"); line != "" {
		return line
	}
	return "gate test: " + opening + otherwise
}

// localCommandsClause returns the words that end a quiet line with the commands still running on this machine.
func localCommandsClause(commands []string) string {
	if len(commands) == 0 {
		return ", and what it still runs cannot be read"
	}
	return "; the commands still running, the innermost first: " + strings.Join(commands, " | ")
}

// farmTestsClause returns the words that end a quiet line of a farm run with the tests named as slow.
// It names at most the first unfinishedTestsShown of them.
func farmTestsClause(slow []string) string {
	if len(slow) == 0 {
		return ", and what still runs on the farm cannot be read"
	}
	shown := slow[:min(len(slow), unfinishedTestsShown)]
	clause := "; the tests last reported as slow on the farm: " + strings.Join(shown, ", ")
	if more := len(slow) - len(shown); more > 0 {
		clause += fmt.Sprintf(" and %d more", more)
	}
	return clause
}

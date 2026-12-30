// farmtrx.go reads why tests skipped in a farm run of a vstest tier that sets no results file.
// The run's command writes TRX files on the farm and joins them into the one results file a farm sends back.

package gatecli

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/lymnet/farmwire"
)

const (
	// farmResultsWord is the shell word that names a run's results file on the farm.
	farmResultsWord = `"$` + farmwire.JUnitFileEnv + `"`
	// farmTRXDirWord is the shell word that names the directory beside that file which the TRX files are written into.
	farmTRXDirWord = `"$` + farmwire.JUnitFileEnv + `.d"`
	// farmTRXWords are the shell words that make a `dotnet test` on the farm write its TRX files there.
	farmTRXWords = "--results-directory " + farmTRXDirWord + " --logger 'trx;LogFilePrefix=" + trxLogFilePrefix + "'"
)

// namedSkipsLimit is how many skipped tests a line names before it counts the rest.
const namedSkipsLimit = 10

// farmTRXTier returns the tier of run with a command that takes further words in its {args}.
// It also reports whether a farm run of that command can write TRX files for the gate.
// root is the worktree.
// It is false for a run with a results file of its own and for a command that runs no `dotnet test`.
// It is false too where the testing platform runs the tests, which refuses or ignores those words.
// It is false for a command whose {args} stands inside quotes.
// It is false for one whose {args} stands in another shell command than `dotnet test`.
// It is false for a run with `--collect` or a `--blame` option, since their files would leave the tree.
func farmTRXTier(run tierRun, root string) (gateslot.Tier, bool) {
	if run.tier.ResultsFormat() != langtable.ResultsNone || len(run.invocations) != 1 || vstestOwnedResultsWord(run.args) != "" {
		return run.tier, false
	}
	tier := writingTRX(run.tier)
	before, _, takesArgs := strings.Cut(tier.Command, "{args}")
	command, unquoted := lastShellCommand(before)
	words := strings.Fields(command)
	if tier.ResultsFormat() != langtable.ResultsTRX || !takesArgs || !unquoted || !callsDotnetTest(words) || slices.Contains(words, "--") {
		return run.tier, false
	}
	if slices.ContainsFunc(slices.Concat(strings.Fields(tier.Command), run.args), writesResultsFiles) {
		return run.tier, false
	}
	return tier, !usesTestingPlatform(resolveRunDir(root, run.invocations[0].dir))
}

// lastShellCommand returns the part of text, a POSIX shell line, that follows its last unquoted command separator.
// It reports false when text ends inside quotes.
func lastShellCommand(text string) (string, bool) {
	start, quote, escaped, substitutions := 0, rune(0), false, 0
	var previous rune
	for i, r := range text {
		switch {
		case escaped:
			escaped = false
		case r == '\\' && quote != '\'':
			escaped = true
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '\'' || r == '"':
			quote = r
		case r == '(' && previous == '$':
			substitutions++
		case r == ')' && substitutions > 0:
			substitutions--
		case substitutions > 0:
		case r == '&' && (previous == '>' || previous == '<' || strings.HasPrefix(text[i+1:], ">")):
			// Part of a redirect, such as 2>&1.
		case strings.ContainsRune(";&|()\n", r):
			start = i + 1
		}
		previous = r
	}
	return text[start:], quote == 0 && substitutions == 0
}

// writesResultsFiles reports whether word makes `dotnet test` write files of its own into the results directory.
// word is a word of a shell command.
func writesResultsFiles(word string) bool {
	name, _, _ := splitOptionWord(strings.Trim(word, `"'`))
	return name == "--collect" || strings.HasPrefix(name, "--blame")
}

// callsDotnetTest reports whether words hold a call of `dotnet test`.
func callsDotnetTest(words []string) bool {
	for i := 1; i < len(words); i++ {
		if words[i] == "test" && path.Base(slashWord(words[i-1])) == "dotnet" {
			return true
		}
	}
	return false
}

// joiningTRX returns line, a shell command that holds farmTRXWords, followed by the join of its TRX files.
// The joined text is the run's results file, and the exit code is that of line.
func joiningTRX(line string) string {
	return line + "\ngate_exit=$?\ncat " + farmTRXDirWord + "/*.trx > " + farmResultsWord + " 2>/dev/null\nexit $gate_exit"
}

// readJoinedTRX sums the TRX documents that stand one after another in the file at path.
// It reports whether it read all of them, and at least one.
func readJoinedTRX(path string) (trxResults, bool) {
	file, err := os.Open(path)
	if err != nil {
		logger.Warn("gate test: could not open the farm's vstest results", "path", path, "cause", err)
		return trxResults{}, false
	}
	defer file.Close()
	var results trxResults
	decoder := xml.NewDecoder(file)
	for read := false; ; read = true {
		var document trxFile
		err := decoder.Decode(&document)
		if errors.Is(err, io.EOF) {
			return results, read
		}
		if err != nil {
			logger.Warn("gate test: could not read the farm's vstest results", "path", path, "cause", err)
			return trxResults{}, false
		}
		results.add(document)
	}
}

// addToolSkips adds skips to the tool skips the counter reports.
func (c *vstestCounter) addToolSkips(skips []toolSkip) {
	c.lines.mu.Lock()
	defer c.lines.mu.Unlock()
	c.toolSkips = append(c.toolSkips, skips...)
}

// readFarmSkipReasons adds to c the tool skips in joined, the results file of a farm run of run.
// c must be a vstest counter.
// joined is nil for a run that was not asked for one.
// It returns a line on the skipped tests whose reasons cannot be read, and "" when there are none.
// output is what the run printed on the farm machine named machine.
func readFarmSkipReasons(c counter, run tierRun, joined *farmResultsFile, machine string, output []byte) string {
	vstest := c.(*vstestCounter)
	explained := 0
	if joined != nil && joined.complete() {
		if results, read := readJoinedTRX(joined.path); read {
			vstest.addToolSkips(results.toolSkips)
			explained = results.counts.skipped
		}
	}
	count := vstest.Counts().skipped
	if count <= explained {
		return ""
	}
	names := skippedTestNames(string(output))
	named := strings.Join(names[:min(len(names), namedSkipsLimit)], ", ")
	switch {
	case len(names) == 0:
		named = "the output names none of them"
	case len(names) > namedSkipsLimit:
		named += fmt.Sprintf(" and %d more", len(names)-namedSkipsLimit)
	}
	unread := fmt.Sprintf("%d in all, for reasons the gate cannot read, so none of them runs again on this machine", count)
	if explained > 0 {
		unread = fmt.Sprintf("%d of them for reasons the gate cannot read, so those do not run again on this machine", count-explained)
		if len(names) > 0 {
			// Which of the named tests have a reason that was read cannot be told from the output.
			named = "the output names these skipped tests: " + named
		}
	}
	return fmt.Sprintf("gate test: %s skipped tests on the farm machine %s, %s: %s; "+
		"way forward: when one of them needs a program the farm lacks, run the same command with --%s %s",
		tierName(run.number), machine, unread, named, hostFlag, beamsetting.GateHostLocal)
}

// skippedTestNames returns the display names of the tests that output, the console output of `dotnet test`, says skipped.
func skippedTestNames(output string) []string {
	var names []string
	for line := range strings.Lines(output) {
		line = strings.TrimRight(line, "\r\n")
		match := vstestResult.FindStringSubmatch(line)
		if match == nil {
			match = platformResult.FindStringSubmatch(line)
		}
		if match != nil && strings.EqualFold(match[1], "skipped") {
			names = append(names, match[2])
		}
	}
	return names
}

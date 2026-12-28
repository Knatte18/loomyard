// missingtoolchain.go tells a build or tier command that failed for want of a program from one that failed on the code.

package gatecli

import (
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
)

// commandNotFoundExit is the exit code a POSIX shell gives a command it could not find.
const commandNotFoundExit = 127

var (
	// notFoundLine matches a shell's report of a program it could not find.
	// The program is the first group, or the second in the form zsh prints.
	notFoundLine = regexp.MustCompile(`(?m)(?:(?:^|\s)([^\s:]+): (?:command )?not found|command not found: (\S+))\r?$`)
	// quotedText matches a quoted part of a shell line.
	quotedText = regexp.MustCompile(`'[^']*'|"[^"]*"`)
	// commandBreak matches what ends one command of a shell line and starts the next.
	commandBreak = regexp.MustCompile(`[;&|()\n]+`)
	// assignmentWord matches a word that sets a variable for the command after it.
	assignmentWord = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
)

// commandPrefixes are the shell words that precede a command: those that run it, and those of a group or a clause.
var commandPrefixes = []string{"exec", "command", "time", "{", "}", "!", "if", "then", "elif", "else", "while", "until", "do"}

// missingToolchain says which program the shell line command could not start, such as "cc not found".
// exit and log are the line's exit code and output, and row is the language row the line serves.
// It returns "" unless the line exited with the shell's own code for a program it could not find.
// The output must also name a program that the line itself starts,
// or that the row says a machine needs or a farm run finds.
// The repository may hold a missing file named by a path, so that returns "" too.
// So does a missing program that only a script of the repository knows of.
// A program the line starts through `env` or `timeout` is not recognized, since those report it in other words.
func missingToolchain(command string, row langtable.Row, exit int, log []byte) string {
	if exit != commandNotFoundExit {
		return ""
	}
	needed := startedPrograms(command)
	if row.Machine != nil {
		for _, program := range row.Machine.Programs {
			needed = append(needed, program.Name)
		}
	}
	if row.Farm != nil {
		needed = append(needed, row.Farm.Programs...)
	}
	for _, match := range notFoundLine.FindAllSubmatch(log, -1) {
		program := string(match[1]) + string(match[2])
		if !strings.Contains(program, "/") && slices.Contains(needed, program) {
			return program + " not found"
		}
	}
	return ""
}

// startedPrograms returns the first word of each command in the shell line command.
// It passes over variable assignments and the words of commandPrefixes, and leaves out a quoted program.
func startedPrograms(command string) []string {
	var programs []string
	for _, part := range commandBreak.Split(quotedText.ReplaceAllString(command, `""`), -1) {
		for _, word := range strings.Fields(part) {
			if assignmentWord.MatchString(word) || slices.Contains(commandPrefixes, word) {
				continue
			}
			programs = append(programs, word)
			break
		}
	}
	return programs
}

// missingToolchainOf says which program the tier run or build of record lacked.
// It names the farm machine too when the run left this one.
// log is the run's output.
// It returns "" for a run that failed for another cause, a run with a failed test included.
func (e *execution) missingToolchainOf(run tierRun, record gateslot.RunRecord, log []byte) string {
	if record.TimedOut || record.Failed > 0 || len(record.Failures) > 0 {
		return ""
	}
	missing := missingToolchain(record.Command, e.cfg.LanguageOf(run.tier), record.ExitCode, log)
	if missing != "" && record.Host != "" {
		missing += " on " + record.Host
	}
	return missing
}

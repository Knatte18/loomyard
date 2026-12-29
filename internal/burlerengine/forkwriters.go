// forkwriters.go names the fork, and the command where its text shows one, behind each change of the forks' target.
// It reads which files a fork's shell commands write, and matches them with the changes the comparison found.

package burlerengine

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitmark"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// fileWrite is a shell command that writes files outside every scratch directory.
type fileWrite struct {
	// command is the Bash command as the transcript holds it.
	command string
	// names holds the last path element of each file or directory the command writes or removes.
	names []string
}

// checkoutWrite is a shell command with a git call that writes HEAD, the index or the working tree of the target.
type checkoutWrite struct {
	// command is the Bash command as the transcript holds it.
	command    string
	subcommand string
}

// gitCheckoutWriters holds the git subcommands that write HEAD, the index or the working tree they run in.
var gitCheckoutWriters = map[string]bool{
	"add": true, "am": true, "apply": true, "checkout": true, "checkout-index": true, "cherry-pick": true, "clean": true,
	"commit": true, "merge": true, "mv": true, "pull": true, "read-tree": true, "rebase": true, "reset": true,
	"restore": true, "revert": true, "rm": true, "stash": true, "switch": true, "update-index": true,
}

// stashBranch stands for git stash branch, the one stash call that moves HEAD.
const stashBranch = "stash branch"

// gitHeadMovers holds the git calls that can move HEAD.
var gitHeadMovers = map[string]bool{
	"am": true, "checkout": true, "cherry-pick": true, "commit": true, "merge": true, "pull": true, "rebase": true,
	"reset": true, "revert": true, stashBranch: true, "switch": true,
}

// gitFileKeepers holds the subcommands of gitCheckoutWriters that change no file of the working tree without an option.
var gitFileKeepers = map[string]bool{"add": true, "commit": true, "read-tree": true, "update-index": true}

// checkoutWriteOf returns what call, a part of command that writes the checkout, is to the audit.
func checkoutWriteOf(call gitCall, command string) checkoutWrite {
	subcommand := call.subcommand
	if subcommand == "stash" && len(call.args) > 0 && call.args[0] == "branch" {
		subcommand = stashBranch
	}
	return checkoutWrite{command: command, subcommand: subcommand}
}

// fileWriterValuedOptions maps a file writer to its options whose value is the following word.
// That word is never read as a path.
var fileWriterValuedOptions = map[string]map[string]bool{
	"install":  {"-m": true, "-o": true, "-g": true},
	"mkdir":    {"-m": true},
	"sed":      {"-e": true, "-f": true, "--expression": true, "--file": true},
	"touch":    {"-d": true, "-t": true, "-r": true},
	"truncate": {"-s": true, "--size": true, "-r": true, "--reference": true},
}

// writesCheckout reports whether call writes HEAD, the index or the working tree it runs in.
func writesCheckout(call gitCall) bool {
	lists := call.subcommand == "stash" && len(call.args) > 0 && (call.args[0] == "list" || call.args[0] == "show")
	return gitCheckoutWriters[call.subcommand] && !lists
}

// writtenNames returns the last path element of each file that a command run from dir writes or removes.
// words is the command from its name on, and targets are the words its output redirections name.
// It leaves out a path under a scratch directory, and one whose value the shell alone knows.
func writtenNames(words, targets []string, dir string) []string {
	var names []string
	// A redirect that closes a group or a substitution has the closing characters glued to its target.
	closed := make([]string, 0, len(targets))
	for _, target := range targets {
		if target = trimUnopenedClosers(target); target != "" {
			closed = append(closed, target)
		}
	}
	for _, file := range slices.Concat(closed, writtenOperands(words)) {
		resolved, known := resolveShellPath(dir, file)
		if known && !slices.Contains(strings.Split(resolved, "/"), shuttleengine.ScratchDirName) {
			names = append(names, path.Base(resolved))
		}
	}
	return names
}

// trimUnopenedClosers cuts from the end of target each parenthesis and backquote that target does not open.
func trimUnopenedClosers(target string) string {
	for strings.HasSuffix(target, ")") && strings.Count(target, ")") > strings.Count(target, "(") ||
		strings.HasSuffix(target, "`") && strings.Count(target, "`")%2 == 1 {
		target = target[:len(target)-1]
	}
	return target
}

// writtenOperands returns the paths a command names as what it writes or removes.
// words is the command from its name on, and a command that is no common file writer gives none.
func writtenOperands(words []string) []string {
	if len(words) < 2 {
		return nil
	}
	name := path.Base(words[0])
	args := words[1:]
	if name == "sed" {
		args = cutBackupSuffixes(args)
	}
	operands := gitOperands(args, fileWriterValuedOptions[name])
	switch name {
	case "tee", "touch", "mkdir", "rmdir", "rm", "unlink", "truncate":
		return operands
	case "chmod":
		if slices.ContainsFunc(args, leavesNoModeOperand) {
			return operands
		}
		return operands[min(1, len(operands)):]
	case "sed":
		return sedEditedFiles(args, operands)
	case "dd":
		for _, word := range operands {
			if file, found := strings.CutPrefix(word, "of="); found {
				return []string{file}
			}
		}
	case "cp", "ln", "install", "rsync":
		return copiedPaths(operands)
	case "mv":
		return append(copiedPaths(operands), operands[:max(0, len(operands)-1)]...)
	}
	return nil
}

// leavesNoModeOperand reports whether word, an argument of chmod, makes every operand a file.
// That is a reference file, or a mode that takes permissions away, such as -x, which reads as an option.
func leavesNoModeOperand(word string) bool {
	if strings.HasPrefix(word, "--reference=") {
		return true
	}
	mode, dashed := strings.CutPrefix(word, "-")
	return dashed && mode != "" && strings.Trim(mode, "rwxXstugo,+=-") == ""
}

// cutBackupSuffixes returns args, the arguments of sed, with the backup suffix of each in-place option cut off.
// A suffix is free text, which reads as further options.
func cutBackupSuffixes(args []string) []string {
	cut := slices.Clone(args)
	for i, word := range cut {
		if at := strings.IndexByte(word, 'i'); at >= 0 && isShortCluster(word) {
			cut[i] = word[:at+1]
		}
	}
	return cut
}

// sedEditedFiles returns the files a sed with args and operands edits in place, none when it edits none.
func sedEditedFiles(args, operands []string) []string {
	inPlace := slices.ContainsFunc(args, func(word string) bool {
		return strings.HasPrefix(word, "-i") || strings.HasPrefix(word, "--in-place")
	})
	if !inPlace {
		return nil
	}
	// Without an option that gives the script, the first operand is the script.
	scriptGiven := hasOption(args, "", "-e", "-f", "--expression", "--file") || slices.ContainsFunc(args, func(word string) bool {
		return strings.HasPrefix(word, "--expression=") || strings.HasPrefix(word, "--file=")
	})
	if scriptGiven {
		return operands
	}
	return operands[min(1, len(operands)):]
}

// copiedPaths returns the paths a copy with operands can write:
// the destination, which is the last operand, and each source's name inside it.
// A destination that ends on a slash or is a lone dot names a directory and is left out.
// Its name would account for every change below it.
func copiedPaths(operands []string) []string {
	if len(operands) < 2 {
		return nil
	}
	destination := operands[len(operands)-1]
	var paths []string
	if destination != "." && !strings.HasSuffix(destination, "/") {
		paths = append(paths, destination)
	}
	for _, source := range operands[:len(operands)-1] {
		paths = append(paths, path.Join(destination, path.Base(source)))
	}
	return paths
}

// writers returns the commands of the fork that account for change, as far as their text tells.
// change covers at most one path.
// A changed path is matched by name, since the directory a command starts in is unknown.
// For a ref or a branch on origin only the first such command is returned.
func (c forkCommands) writers(change gitmark.Change) []string {
	if change.Ref != "" {
		if command, found := c.refWriter(change.Ref, change.CheckedOut); found {
			return []string{command}
		}
		return nil
	}
	if change.Origin {
		for _, write := range c.refWrites {
			if write.subcommand == "push" && write.outside {
				return []string{write.command}
			}
		}
		return nil
	}
	var commands []string
	for _, changed := range change.Paths {
		elements := strings.Split(changed, "/")
		for _, write := range c.fileWrites {
			if slices.ContainsFunc(write.names, func(name string) bool { return slices.Contains(elements, name) }) {
				commands = append(commands, write.command)
			}
		}
	}
	if len(commands) > 0 {
		return commands
	}
	for _, write := range c.checkoutWrites {
		if write.canMake(change) {
			commands = append(commands, write.command)
		}
	}
	return commands
}

// canMake reports whether the git call can make change, a change of HEAD, of the index or of the working tree.
func (w checkoutWrite) canMake(change gitmark.Change) bool {
	switch {
	case change.Head:
		return gitHeadMovers[w.subcommand]
	case len(change.Paths) > 0:
		return !gitFileKeepers[w.subcommand]
	}
	// Neither changes an entry of the index.
	return w.subcommand != "clean" && w.subcommand != "checkout-index"
}

// describeWriters words which fork ran which command behind changes.
// read holds what was read from the commands of each of forks, in the same order.
// For changes and changed paths no command accounts for, it names the transcripts of all the forks.
func describeWriters(changes []gitmark.Change, forks []shuttleengine.ForkReport, read []forkCommands) string {
	var writers, unexplained []string
	// name adds the writers of change and reports whether there is one.
	name := func(change gitmark.Change) (explained bool) {
		for i, fork := range forks {
			for _, command := range read[i].writers(change) {
				explained = true
				if writer := fmt.Sprintf("fork %q ran %q", fork.TranscriptPath, command); !slices.Contains(writers, writer) {
					writers = append(writers, writer)
				}
			}
		}
		return explained
	}
	for _, change := range changes {
		if len(change.Paths) == 0 {
			if !name(change) {
				unexplained = append(unexplained, change.What)
			}
			continue
		}
		var missed []string
		for _, changed := range change.Paths {
			onePath := change
			onePath.Paths = []string{changed}
			if !name(onePath) {
				missed = append(missed, changed)
			}
		}
		if len(missed) > 0 {
			unexplained = append(unexplained, "the change of "+gitmark.NameSome(missed))
		}
	}
	if len(unexplained) > 0 {
		transcripts := make([]string, len(forks))
		for i, fork := range forks {
			transcripts[i] = fmt.Sprintf("%q", fork.TranscriptPath)
		}
		writers = append(writers, fmt.Sprintf("no fork command is seen to account for this: %s; read the transcripts of the forks: %s",
			strings.Join(unexplained, "; "), strings.Join(transcripts, ", ")))
	}
	return strings.Join(writers, "; ")
}

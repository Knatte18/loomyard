// forkwriters.go names who made each change of the forks' target, and the command where its text shows one.
// It reads which files the shell commands of the forks and of the session itself write.
// It matches those files with the changes the comparison found.

package burlerengine

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitmark"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// commandRunner is a fork, a subagent or the session itself, with what was read from its commands.
type commandRunner struct {
	// name is what a message calls the runner.
	name     string
	commands forkCommands
	// session reports that the runner is the session itself.
	session bool
}

// fileWrite is what a shell command does to files outside every scratch directory:
// either what it removes or what it can make.
type fileWrite struct {
	// command is the Bash command as the transcript holds it.
	command string
	// names holds what a changed path is matched with for each of those files or directories:
	// its last path element, or its last two for one a move places inside a directory written with a slash.
	names []string
	// onlyRemoves reports that the command removes names or moves them away.
	onlyRemoves bool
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

// fileWritesOf returns what command does to files when run from dir:
// what it removes apart from what it can make, each only when there is any.
// words is the command from its name on.
// targets are the files its output redirections name.
// root is the absolute path of the target's root, empty when unknown.
func fileWritesOf(command string, words, targets []string, dir, root string) []fileWrite {
	removed, made, madeInside := removedAndMadeFiles(words)
	// A redirect that closes a group or a substitution has the closing characters glued to its target.
	for _, target := range targets {
		if target = trimUnopenedClosers(target); target != "" {
			made = append(made, target)
		}
	}
	var writes []fileWrite
	if names := writtenNames(removed, dir, root, 1); len(names) > 0 {
		writes = append(writes, fileWrite{command: command, names: names, onlyRemoves: true})
	}
	if names := append(writtenNames(made, dir, root, 1), writtenNames(madeInside, dir, root, 2)...); len(names) > 0 {
		writes = append(writes, fileWrite{command: command, names: names})
	}
	return writes
}

// quotedRedirectPattern matches an output redirection in the text of a word.
// Its groups are the bare & after the operator, and then one of the target's three forms:
// a double-quoted one, a single-quoted one, or a bare run with its escaped characters.
// A quoted target opens with no blank and has its closing quote,
// so a quote that only closes the text before it opens no target.
// A match right after -, = or > is no redirection, so the arrows -> and => name no file.
var quotedRedirectPattern = regexp.MustCompile(`>[>|]?(&?)[ \t]*(?:\\*"([^\s"\\][^"\n]*?)\\*"|\\*'([^\s'][^'\n]*)'|((?:\\[^\n"']|[^\s\\"'` + "`" + `;|<>()&])+))`)

// escapedCharacterPattern matches a backslash and the character it escapes, which is its group.
var escapedCharacterPattern = regexp.MustCompile(`\\(.)`)

// quotedRedirectTargets returns the files that output redirections inside words name, words being those of a segment.
// Another program may run such text: it can be the code of a shell -c, a quoted substitution or an awk program.
// A duplicated file descriptor, as in >&2, is no file, but a quoted or escaped one, as in >"&2" and >\&2, is.
func quotedRedirectTargets(words []string) []string {
	var files []string
	for _, word := range words {
		for _, match := range quotedRedirectPattern.FindAllStringSubmatchIndex(word, -1) {
			if start := match[0]; start > 0 && strings.IndexByte("-=>", word[start-1]) >= 0 {
				continue
			}
			group := func(number int) string {
				if match[2*number] < 0 {
					return ""
				}
				return word[match[2*number]:match[2*number+1]]
			}
			// Only one of the three target groups takes part in a match.
			file := group(2) + group(3) + escapedCharacterPattern.ReplaceAllString(group(4), "$1")
			if group(1) == "" || !strings.ContainsRune("0123456789-", rune(file[0])) {
				files = append(files, file)
			}
		}
	}
	return files
}

// writtenNames returns the last count path elements of each of files, named by a command run from dir.
// A path under root, the absolute path of the target's root or empty, is read relative to it.
// It leaves out a path under a scratch directory, and one whose value the shell alone knows.
func writtenNames(files []string, dir, root string, count int) []string {
	var names []string
	for _, file := range files {
		resolved, known := resolveShellPath(dir, file)
		if !known {
			continue
		}
		if root != "" {
			resolved = strings.TrimPrefix(resolved, path.Clean(root)+"/")
		}
		elements := strings.Split(resolved, "/")
		if !slices.Contains(elements, shuttleengine.ScratchDirName) {
			names = append(names, strings.Join(elements[max(0, len(elements)-count):], "/"))
		}
	}
	return names
}

// withoutRemovals returns c without what only removes files.
func (c forkCommands) withoutRemovals() forkCommands {
	c.fileWrites = slices.DeleteFunc(slices.Clone(c.fileWrites), func(write fileWrite) bool { return write.onlyRemoves })
	c.checkoutWrites = slices.DeleteFunc(slices.Clone(c.checkoutWrites), func(write checkoutWrite) bool {
		return write.subcommand == "clean" || write.subcommand == "rm"
	})
	return c
}

// trimUnopenedClosers cuts from the end of target each parenthesis and backquote that target does not open.
func trimUnopenedClosers(target string) string {
	for strings.HasSuffix(target, ")") && strings.Count(target, ")") > strings.Count(target, "(") ||
		strings.HasSuffix(target, "`") && strings.Count(target, "`")%2 == 1 {
		target = target[:len(target)-1]
	}
	return target
}

// removedAndMadeFiles returns three lists of paths a command names:
// what it removes or moves away, what it can make, and what it can make inside a directory written with a slash.
// words is the command from its name on, and a command that is no common file writer gives none.
func removedAndMadeFiles(words []string) (removed, made, madeInside []string) {
	if len(words) < 2 {
		return nil, nil, nil
	}
	name := path.Base(words[0])
	args := words[1:]
	if name == "sed" {
		args = cutBackupSuffixes(args)
	}
	operands := gitOperands(args, fileWriterValuedOptions[name])
	switch name {
	case "rmdir", "rm", "unlink":
		return operands, nil, nil
	case "tee", "touch", "mkdir", "truncate":
		return nil, operands, nil
	case "chmod":
		if slices.ContainsFunc(args, leavesNoModeOperand) {
			return nil, operands, nil
		}
		return nil, operands[min(1, len(operands)):], nil
	case "sed":
		return nil, sedEditedFiles(args, operands), nil
	case "dd":
		for _, word := range operands {
			if file, found := strings.CutPrefix(word, "of="); found {
				return nil, []string{file}, nil
			}
		}
	case "cp", "ln", "install", "rsync":
		return nil, copiedPaths(operands), nil
	case "mv":
		return movedAndMadeFiles(operands)
	}
	return nil, nil, nil
}

// movedAndMadeFiles returns the sources a move with operands takes away, the paths it can make,
// and the paths it can make inside a destination written with a slash.
func movedAndMadeFiles(operands []string) (moved, made, madeInside []string) {
	if len(operands) < 2 {
		return nil, nil, nil
	}
	moved = operands[:len(operands)-1]
	destination := operands[len(operands)-1]
	if base := path.Base(destination); base == "." || base == ".." {
		return moved, copiedPaths(operands), nil
	}
	// A source's name alone would also match the file the move took away.
	// A slash says that the destination is a directory, whose name alone would match every change below it,
	// so the two names are matched together.
	if strings.HasSuffix(destination, "/") {
		return moved, nil, copiedPaths(operands)
	}
	// Without a slash the destination may be the file itself, so its name stands for what the move makes.
	return moved, []string{destination}, nil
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

// writers returns those of the commands that account for change, as far as their text tells.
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
		for _, write := range c.fileWrites {
			if write.matches(changed) {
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

// matches reports whether one of the names is a run of whole elements of changed, a slash-separated path.
func (w fileWrite) matches(changed string) bool {
	return slices.ContainsFunc(w.names, func(name string) bool { return strings.Contains("/"+changed+"/", "/"+name+"/") })
}

// writesNamedFile reports whether a command can make, by its name, a file that change covers.
func (c forkCommands) writesNamedFile(change gitmark.Change) bool {
	return slices.ContainsFunc(change.Paths, func(changed string) bool {
		return slices.ContainsFunc(c.fileWrites, func(write fileWrite) bool { return !write.onlyRemoves && write.matches(changed) })
	})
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

// describeWriters words which of runners ran which command behind changes.
// A command of the session accounts only for a file it can make by name:
// any other may have undone or followed what a fork did.
// For changes and changed paths nothing accounts for, it names every one of runners.
func describeWriters(changes []gitmark.Change, runners []commandRunner) string {
	var writers, unexplained []string
	// name adds the writers of change and reports whether one accounts for it.
	name := func(change gitmark.Change) (explained bool) {
		for _, runner := range runners {
			commands := runner.commands.writers(change)
			for _, command := range commands {
				if writer := fmt.Sprintf("%s ran %q", runner.name, command); !slices.Contains(writers, writer) {
					writers = append(writers, writer)
				}
			}
			if runner.session {
				explained = explained || runner.commands.writesNamedFile(change)
			} else {
				explained = explained || len(commands) > 0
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
		names := make([]string, len(runners))
		for i, runner := range runners {
			names[i] = runner.name
		}
		writers = append(writers, fmt.Sprintf("no fork command and no file write of the session is seen to account for this: %s; read the transcripts of: %s",
			strings.Join(unexplained, "; "), strings.Join(names, ", ")))
	}
	return strings.Join(writers, "; ")
}

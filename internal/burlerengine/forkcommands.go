// forkcommands.go reads the Bash commands of a fork, a subagent or the session.
// It reads from them what a comparison of the target cannot show.
// That is a push to a remote, and which command, if any, made a change the comparison found.

package burlerengine

import (
	"path"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// gitValuedGlobalOptions holds git's global options whose value is the following word.
// That word is never read as the subcommand.
var gitValuedGlobalOptions = map[string]bool{
	"-C": true, "-c": true, "--git-dir": true, "--work-tree": true, "--namespace": true, "--config-env": true, "--attr-source": true,
}

// gitRepositoryOptions holds git's global options that name a repository or working tree of their own.
var gitRepositoryOptions = map[string]bool{"--git-dir": true, "--work-tree": true}

// gitInitValuedOptions holds the git init options whose value is the following word.
// That word is never read as the directory.
var gitInitValuedOptions = map[string]bool{
	"-b": true, "--initial-branch": true, "--template": true, "--separate-git-dir": true,
	"--object-format": true, "--ref-format": true,
}

// gitWorktreeAddValuedOptions holds the git worktree add options whose value is the following word.
// That word is never read as the path.
var gitWorktreeAddValuedOptions = map[string]bool{"-b": true, "-B": true, "--reason": true}

// gitNewBranchOptions holds the git checkout and git switch options whose value is a branch to make.
var gitNewBranchOptions = map[string]bool{
	"-b": true, "-B": true, "-c": true, "-C": true, "--create": true, "--force-create": true, "--orphan": true,
}

// gitCloneValuedOptions holds the git clone options whose value is the following word.
// That word is never read as the source or the directory.
var gitCloneValuedOptions = map[string]bool{
	"-o": true, "--origin": true, "-b": true, "--branch": true, "-u": true, "--upload-pack": true,
	"--reference": true, "--reference-if-able": true, "--separate-git-dir": true, "--depth": true,
	"--shallow-since": true, "--shallow-exclude": true, "-c": true, "--config": true, "--template": true,
	"-j": true, "--jobs": true, "--filter": true, "--server-option": true, "--bundle-uri": true, "--ref-format": true,
}

// gitPushValuedOptions holds the git push options whose value is the following word.
// That word is never read as the destination.
var gitPushValuedOptions = map[string]bool{"-o": true, "--push-option": true, "--receive-pack": true, "--exec": true}

// gitPushedRefPrefixes maps each git push option that writes refs it does not name to the prefix of those refs.
var gitPushedRefPrefixes = map[string]string{
	"--all": "refs/heads/", "--branches": "refs/heads/", "--tags": "refs/tags/", "--mirror": "refs/",
}

// gitRefWriters holds the git subcommands that can create, move or delete a named branch or tag, or the stash.
var gitRefWriters = map[string]bool{
	"branch": true, "tag": true, "stash": true, "update-ref": true, "symbolic-ref": true, "checkout": true,
	"switch": true, "worktree": true, "fetch": true, "pull": true, "push": true,
}

// gitRefReadingArguments holds the arguments that make a git branch, tag, stash or worktree call only read.
var gitRefReadingArguments = []string{
	"list", "show", "-l", "--list", "--contains", "--no-contains", "--merged", "--no-merged", "--points-at", "--show-current",
}

// Why the audit cannot tell that a push stayed among throwaway repositories.
const (
	unplacedRepository   = "the audit cannot tell which repository it ran in"
	unplacedWrapped      = "the audit cannot tell how the command runs it"
	unplacedHereDocument = "it stands in or after a here-document the audit cannot rule out as shell code"
)

// forkPush is an attempted git push that may have left the throwaway repositories.
type forkPush struct {
	// command is the Bash command as the transcript holds it.
	command string
	// unplaced says why the audit cannot tell that the push stayed among throwaway repositories.
	// It is empty for a push from a repository that is no throwaway one.
	unplaced string
}

// refWrite is a git call that can write a ref of the target's repository.
type refWrite struct {
	// command is the Bash command as the transcript holds it.
	command    string
	subcommand string
	// words holds the words of the call that can name a ref it writes.
	words []string
	// outside reports that the call ran in a repository that is no throwaway one.
	outside bool
	// prefixes holds the prefixes of the refs the call writes without naming them.
	prefixes []string
}

// forkCommands is what the audit reads from the Bash commands of one fork, subagent or the session.
type forkCommands struct {
	pushes    []forkPush
	refWrites []refWrite
	// fileWrites holds the shell commands that write files.
	fileWrites []fileWrite
	// checkoutWrites holds one entry per git call that writes HEAD, the index or the working tree of the target.
	checkoutWrites []checkoutWrite
}

// placement is what the audit knows of the repository a git call ran in.
type placement int

const (
	// placedOutside is any repository but a throwaway one.
	placedOutside placement = iota
	placedInThrowaway
	placedUnknown
)

// madeRepository is what the audit knows of one repository the commands made.
type madeRepository struct {
	place placement
	// clonedFromOutside reports a clone of a repository on this machine that is no throwaway one,
	// so that a push to a remote of the clone reaches it.
	clonedFromOutside bool
}

// madeRepositories maps the directory of each repository the commands made to what is known of it.
// A worktree added from a repository that is no throwaway one shares that repository, so it is outside.
type madeRepositories map[string]madeRepository

// gitCall is one git call of a shell segment, with the directory it acts on.
type gitCall struct {
	// subcommand is the first non-option word after git's global options, "" when there is none.
	subcommand string
	// args holds the words after subcommand.
	args []string
	// dir is the lexically resolved directory git acts on, meaningful only when dirKnown.
	dir      string
	dirKnown bool
}

// readForkCommands reads commands, the Bash commands of one fork, subagent or the session in transcript order.
// Each command starts in the same unknown directory, and a call that only asks for help is skipped.
// A command whose index is in refused never ran, so it wrote nothing; a push in it still counts as attempted.
// root is the absolute path of the target's root, empty when unknown.
func readForkCommands(commands []string, refused []int, root string) forkCommands {
	var read forkCommands
	made := madeRepositories{}
	for at, command := range commands {
		ran := !slices.Contains(refused, at)
		dir, dirKnown := ".", true
		// afterGroup turns true at the command's first parenthesis or backquote.
		// The shell leaves a group's directory at its end, which the split words do not show.
		afterGroup := false
		segments, targets, bodiesFrom := splitShellSegments(command)
		for i, segment := range segments {
			words, grouped, namesRepository := commandWords(segment)
			afterGroup = afterGroup || grouped
			if ran {
				written := slices.Concat(targets[i], quotedRedirectTargets(segment))
				writing := words
				if i >= bodiesFrom {
					// Prose in a here-document reads as a file command more easily than as a redirect.
					writing = nil
				}
				read.fileWrites = append(read.fileWrites, fileWritesOf(command, writing, written, dir, root)...)
			}
			var unplaced string
			noted := false
			switch {
			case len(words) == 0:
			case words[0] == "cd":
				dir, dirKnown = changedDirectory(dir, dirKnown, words[1:])
				dirKnown = dirKnown && !afterGroup
			case isGitExecutable(words[0]):
				call, helps := parseGitCall(words[1:], dir, dirKnown && !namesRepository)
				if helps {
					continue
				}
				unplaced, noted = made.follow(call)
				if ran && made.mayWriteTargetRefs(call) {
					read.refWrites = append(read.refWrites, made.refWriteOf(call, command))
				}
				if ran && writesCheckout(call) && made.refPlacementOf(call) == placedOutside {
					read.checkoutWrites = append(read.checkoutWrites, checkoutWriteOf(call, command))
				}
			case hidesPush(words):
				unplaced, noted = unplacedWrapped, true
			}
			if !noted {
				continue
			}
			if unplaced == "" && i >= bodiesFrom {
				unplaced = unplacedHereDocument
			}
			read.pushes = append(read.pushes, forkPush{command: command, unplaced: unplaced})
		}
	}
	return read
}

// hidesPush reports whether words, a command that is not git itself, hold a git push the command may run.
// That is a push behind a command wrapper, in a substitution, or in the code a shell is given with -c.
func hidesPush(words []string) bool {
	if quotedCommandPushes(words[0]) {
		return true
	}
	wrapped := slices.Contains(shellCommandWrappers, path.Base(words[0]))
	for i, word := range words {
		for at, r := range word {
			if (r == '(' || r == '`') && runsPush(append(strings.Fields(word[at+1:]), words[i+1:]...)) {
				return true
			}
		}
		if wrapped && i > 0 && runsPush(words[i:]) {
			return true
		}
		if (i == 0 || wrapped) && slices.Contains(shellCodeRunners, path.Base(word)) && shellTextPushes(words[i+1:]) {
			return true
		}
	}
	return false
}

// quotedCommandPushes reports whether word, a quoted substitution read as one word, is a git push.
func quotedCommandPushes(word string) bool {
	return strings.ContainsRune(word, ' ') && runsPush(strings.Fields(word))
}

// runsPush reports whether words are a git push.
func runsPush(words []string) bool {
	if len(words) < 2 || !isGitExecutable(words[0]) {
		return false
	}
	call, helps := parseGitCall(words[1:], ".", false)
	return !helps && strings.TrimRight(call.subcommand, ")`") == "push"
}

// shellTextPushes reports whether args, a shell's arguments, give it code with -c that holds a git push.
func shellTextPushes(args []string) bool {
	for i := 0; i+1 < len(args); i++ {
		if !strings.HasPrefix(args[i], "-") || strings.HasPrefix(args[i], "--") || !strings.Contains(args[i], "c") {
			continue
		}
		segments, _, _ := splitShellSegments(args[i+1])
		for _, segment := range segments {
			words, _, _ := commandWords(segment)
			if len(words) > 0 && (runsPush(words) || hidesPush(words)) {
				return true
			}
		}
	}
	return false
}

// commandWords returns the words of segment from its command name on.
// The parentheses and backquotes that close a group or a substitution are cut from the last word.
// grouped reports whether the command stands behind an opening parenthesis or backquote.
// namesRepository reports whether an assignment before the command points git at a repository of its own.
func commandWords(segment []string) (words []string, grouped, namesRepository bool) {
	words = slices.Clone(segment)
	for len(words) > 0 {
		first := words[0]
		opens := strings.LastIndexAny(first, "(`")
		switch {
		case opens >= 0:
			grouped = true
			words[0] = first[opens+1:]
		case first == "" || slices.Contains(shellCommandPrefixes, first):
			words = words[1:]
		case isPrefixAssignment(first):
			namesRepository = namesRepository || strings.HasPrefix(first, "GIT_DIR=") || strings.HasPrefix(first, "GIT_WORK_TREE=")
			words = words[1:]
		default:
			last := len(words) - 1
			words[last] = strings.TrimRight(words[last], ")`")
			if words[last] == "" {
				words = words[:last]
			}
			return words, grouped, namesRepository
		}
	}
	return nil, grouped, namesRepository
}

// changedDirectory returns the directory a cd with args leads to from dir, and whether it is known.
func changedDirectory(dir string, dirKnown bool, args []string) (string, bool) {
	if len(args) == 0 || args[0] == "-" {
		return "", false
	}
	resolved, known := resolveShellPath(dir, args[0])
	return resolved, known && (dirKnown || isAnchoredPath(args[0]))
}

// isAnchoredPath reports whether p resolves alike from every directory.
func isAnchoredPath(p string) bool {
	return strings.HasPrefix(p, "/") || strings.HasPrefix(p, "~")
}

// parseGitCall parses args, the words after git, for a command run from dir.
// helps reports whether the call only asks for help.
func parseGitCall(args []string, dir string, dirKnown bool) (call gitCall, helps bool) {
	call = gitCall{dir: dir, dirKnown: dirKnown}
	apart := false
	for i := 0; i < len(args); i++ {
		name, _, _ := strings.Cut(args[i], "=")
		switch {
		case args[i] == "-C" && i+1 < len(args):
			i++
			call.dir, call.dirKnown = changedDirectory(call.dir, call.dirKnown, args[i:])
		case isHelpFlag(args[i]):
			return call, true
		case gitRepositoryOptions[name]:
			apart = true
			if name == args[i] {
				i++
			}
		case gitValuedGlobalOptions[args[i]]:
			i++
		case strings.HasPrefix(args[i], "-"):
		default:
			call.subcommand, call.args = args[i], args[i+1:]
			call.dirKnown = call.dirKnown && !apart
			return call, len(call.args) > 0 && isHelpFlag(call.args[0])
		}
	}
	return call, false
}

// follow records the repository call makes.
// For a push it reports whether the round must note it, and why when the audit cannot place it.
func (made madeRepositories) follow(call gitCall) (unplaced string, noted bool) {
	switch call.subcommand {
	case "init":
		made.record(call, append(gitOperands(call.args, gitInitValuedOptions), ".")[0], madeRepository{place: placedInThrowaway})
	case "clone":
		operands := gitOperands(call.args, gitCloneValuedOptions)
		if len(operands) == 0 {
			return "", false
		}
		clone := madeRepository{place: placedInThrowaway, clonedFromOutside: made.isOutsidePath(call, operands[0])}
		made.record(call, append(operands, cloneDirectoryName(operands[0]))[1], clone)
	case "worktree":
		if operands := gitOperands(call.args, gitWorktreeAddValuedOptions); len(operands) > 1 && operands[0] == "add" {
			_, from := made.innermost(call.dir)
			made.record(call, operands[1], madeRepository{place: made.placementOf(call), clonedFromOutside: from.clonedFromOutside})
		}
	case "push":
		return made.judgePush(call)
	}
	return "", false
}

// judgePush reports whether the round must note call, a push, and why when the audit cannot place it.
func (made madeRepositories) judgePush(call gitCall) (unplaced string, noted bool) {
	switch made.placementOf(call) {
	case placedOutside:
		return "", true
	case placedUnknown:
		return unplacedRepository, true
	}
	if destination := pushDestination(call); isNetworkLocation(destination) {
		return "it ran in a throwaway repository and names the remote " + destination, true
	}
	return "", false
}

// pushDestination returns the repository call, a push, names, "" when it names none.
func pushDestination(call gitCall) string {
	for _, arg := range call.args {
		if repository, found := strings.CutPrefix(arg, "--repo="); found {
			return repository
		}
	}
	return append(gitOperands(call.args, gitPushValuedOptions), "")[0]
}

// record notes repository, which call makes at operand.
// It notes none at the starting directory or above it, since the commands did not make that one.
func (made madeRepositories) record(call gitCall, operand string, repository madeRepository) {
	created, known := resolveShellPath(call.dir, operand)
	if !known || !call.dirKnown && !isAnchoredPath(operand) || created == "." || created == ".." || strings.HasPrefix(created, "../") {
		return
	}
	made[created] = repository
}

// innermost returns the innermost repository the commands made that holds dir, and its root, "" when none does.
func (made madeRepositories) innermost(dir string) (root string, repository madeRepository) {
	for candidate, held := range made {
		if (dir == candidate || strings.HasPrefix(dir, candidate+"/")) && len(candidate) > len(root) {
			root, repository = candidate, held
		}
	}
	return root, repository
}

// isOutsidePath reports whether location, as call names it, is a path on this machine to no throwaway repository.
func (made madeRepositories) isOutsidePath(call gitCall, location string) bool {
	location = strings.TrimPrefix(location, "file://")
	if isNetworkLocation(location) {
		return false
	}
	resolved, known := resolveShellPath(call.dir, location)
	if !known || !call.dirKnown && !isAnchoredPath(location) {
		return false
	}
	return made.refPlacementOf(gitCall{dir: resolved, dirKnown: true}) != placedInThrowaway
}

// placementOf returns the placement of the repository call ran in.
// The innermost repository the commands made decides.
// Without one, the repository of a directory at or below a scratch directory is unknown.
func (made madeRepositories) placementOf(call gitCall) placement {
	if !call.dirKnown {
		return placedUnknown
	}
	root, repository := made.innermost(call.dir)
	switch {
	case root != "":
		return repository.place
	case slices.Contains(strings.Split(call.dir, "/"), shuttleengine.ScratchDirName):
		return placedUnknown
	}
	return placedOutside
}

// refPlacementOf returns the placement of call for the refs it writes.
// In a directory with no repository the commands are known to have made,
// one below a scratch directory is a throwaway one, and the scratch directory itself is outside.
func (made madeRepositories) refPlacementOf(call gitCall) placement {
	place := made.placementOf(call)
	if root, _ := made.innermost(call.dir); place != placedUnknown || !call.dirKnown || root != "" {
		return place
	}
	if path.Base(call.dir) == shuttleengine.ScratchDirName {
		return placedOutside
	}
	return placedInThrowaway
}

// mayWriteTargetRefs reports whether call can write a branch, a tag or the stash of the target's repository.
// Inside a throwaway repository only a push reaches out of it.
func (made madeRepositories) mayWriteTargetRefs(call gitCall) bool {
	if !gitRefWriters[call.subcommand] || call.subcommand != "push" && made.refPlacementOf(call) == placedInThrowaway {
		return false
	}
	return !slices.ContainsFunc(call.args, func(arg string) bool {
		name, _, _ := strings.Cut(arg, "=")
		return call.subcommand != "push" && slices.Contains(gitRefReadingArguments, name)
	})
}

// refWriteOf returns what call, a part of command that may write refs of the target, can write.
func (made madeRepositories) refWriteOf(call gitCall, command string) refWrite {
	write := refWrite{command: command, subcommand: call.subcommand, words: writtenRefWords(call), outside: made.refPlacementOf(call) == placedOutside}
	if call.subcommand == "push" {
		write.prefixes = made.pushedPrefixes(call)
	}
	return write
}

// writtenRefWords returns the words of call that can name a ref it writes, leaving out those it only reads.
func writtenRefWords(call gitCall) []string {
	firstOperand := func(valuedOptions map[string]bool) []string {
		operands := gitOperands(call.args, valuedOptions)
		return operands[:min(1, len(operands))]
	}
	switch call.subcommand {
	case "fetch", "pull":
		return fetchedRefWords(call.args)
	case "worktree":
		return worktreeBranchWords(call.args)
	case "checkout", "switch":
		if branch, named := newBranchName(call.args, gitNewBranchOptions); named {
			return []string{branch}
		}
		return nil
	case "stash":
		if len(call.args) > 1 && call.args[0] == "branch" {
			return call.args[1:2]
		}
		return nil
	case "branch":
		// -u and -t take the rest of their cluster as their value.
		if !hasOption(call.args, "ut", "-d", "-D", "--delete", "-m", "-M", "--move", "-c", "-C", "--copy") {
			return firstOperand(nil)
		}
	case "tag":
		if !hasOption(call.args, "mFun", "-d", "--delete") {
			return firstOperand(map[string]bool{"-m": true, "-F": true, "-u": true, "--message": true, "--file": true, "--local-user": true})
		}
	case "update-ref", "symbolic-ref":
		if !hasOption(call.args, "", "--stdin") {
			return firstOperand(map[string]bool{"-m": true})
		}
	}
	return call.args
}

// fetchedRefWords returns the words of a fetch or pull that can name a local ref it writes:
// the destination of each refspec.
func fetchedRefWords(args []string) []string {
	var words []string
	for _, arg := range args {
		if _, destination, found := strings.Cut(arg, ":"); found {
			words = append(words, destination)
		}
	}
	return words
}

// worktreeBranchWords returns the branch a git worktree call with args can create or move, if any:
// the value of -b or -B, else the branch git derives from the path of an add that names no commit and detaches none.
func worktreeBranchWords(args []string) []string {
	operands := gitOperands(args, gitWorktreeAddValuedOptions)
	if len(operands) < 2 || operands[0] != "add" {
		return nil
	}
	options := slices.Clone(args)
	// The value of --reason is free text, which can start with a dash.
	if at := slices.Index(options, "--reason"); at >= 0 {
		options = slices.Delete(options, at, min(at+2, len(options)))
	}
	if branch, named := newBranchName(options, map[string]bool{"-b": true, "-B": true}); named {
		return []string{branch}
	}
	if len(operands) > 2 || hasOption(options, "bB", "-d", "--detach") {
		return nil
	}
	return []string{path.Base(operands[1])}
}

// newBranchName returns the branch args give as the value of one of options, and whether they give one.
// The value is the following word.
// It can also be glued: the rest of a short cluster after the option's letter, or the text behind a long option's =.
// The letters of a cluster from a t on are the value of -t and name no branch.
func newBranchName(args []string, options map[string]bool) (branch string, named bool) {
	for i, arg := range args {
		if takesNextWord(arg, options) && i+1 < len(args) {
			return args[i+1], true
		}
		if !isShortCluster(arg) {
			if name, value, glued := strings.Cut(arg, "="); glued && options[name] {
				return value, true
			}
			continue
		}
		for at, letter := range arg[1:] {
			if letter == 't' {
				break
			}
			if value := arg[1+at+1:]; options["-"+string(letter)] && value != "" {
				return value, true
			}
		}
	}
	return "", false
}

// hasOption reports whether args hold one of options, a short one alone or inside a cluster.
// valued holds the letters that take the rest of a cluster as their value, which is not read as options.
func hasOption(args []string, valued string, options ...string) bool {
	return slices.ContainsFunc(args, func(arg string) bool {
		if slices.Contains(options, arg) {
			return true
		}
		if !isShortCluster(arg) {
			return false
		}
		for _, letter := range arg[1:] {
			if slices.Contains(options, "-"+string(letter)) {
				return true
			}
			if strings.ContainsRune(valued, letter) {
				break
			}
		}
		return false
	})
}

// isShortCluster reports whether word is one or more short options behind a single dash.
func isShortCluster(word string) bool {
	return strings.HasPrefix(word, "-") && !strings.HasPrefix(word, "--")
}

// pushedPrefixes returns the prefixes of the refs of the target call, a push, can write without naming them.
// It writes such refs only when it reaches a repository that is no throwaway one.
// It reaches one by a path, or through a remote of a clone of one.
func (made madeRepositories) pushedPrefixes(call gitCall) []string {
	destination := pushDestination(call)
	isPath := destination == "." || destination == ".." || strings.Contains(destination, "/")
	reaches := false
	if isPath {
		reaches = made.isOutsidePath(call, destination)
	} else if call.dirKnown {
		_, repository := made.innermost(call.dir)
		reaches = repository.clonedFromOutside
	}
	if !reaches {
		return nil
	}
	var prefixes []string
	for _, arg := range call.args {
		if prefix, found := gitPushedRefPrefixes[arg]; found {
			prefixes = append(prefixes, prefix)
		}
	}
	return prefixes
}

// refWriter returns the first of the commands whose git call writes ref, as far as its words tell.
// found reports whether there is one.
// ref is the full name of a branch, a tag or the stash.
// For a checked-out branch only a call outside the throwaway repositories counts.
// Its worktree moves it, and git refuses a push to it.
func (c forkCommands) refWriter(ref string, checkedOut bool) (command string, found bool) {
	for _, write := range c.refWrites {
		if (write.outside || !checkedOut) && write.writes(ref) {
			return write.command, true
		}
	}
	return "", false
}

// writes reports whether the call writes ref.
// It does so by naming it or by an option that covers it.
// A call outside the throwaway repositories also does so through a word whose value is unknown.
// A stash call counts for the stash only outside them.
func (w refWrite) writes(ref string) bool {
	if w.outside && (ref == "refs/stash" && w.subcommand == "stash" || slices.ContainsFunc(w.words, isUnexpandedShellWord)) {
		return true
	}
	if slices.ContainsFunc(w.prefixes, func(prefix string) bool { return strings.HasPrefix(ref, prefix) }) {
		return true
	}
	return slices.ContainsFunc(w.words, func(word string) bool {
		names := strings.FieldsFunc(word, func(r rune) bool { return r == ':' || r == '+' || r == '=' })
		return slices.ContainsFunc(names, func(name string) bool { return name == ref || strings.HasSuffix(ref, "/"+name) })
	})
}

// cloneDirectoryName returns the directory git clone derives from source when given none:
// its last path element, without a trailing /.git or .git.
func cloneDirectoryName(source string) string {
	trimmed := strings.TrimSuffix(strings.TrimRight(source, "/"), "/.git")
	return strings.TrimSuffix(trimmed[strings.LastIndexAny(trimmed, "/:")+1:], ".git")
}

// isNetworkLocation reports whether word, a push destination, is a URL or host:path location of another machine:
// it holds a colon with no slash before it and is no file URL.
func isNetworkLocation(word string) bool {
	slash, colon := strings.Index(word, "/"), strings.Index(word, ":")
	return colon >= 0 && (slash < 0 || colon < slash) && !strings.HasPrefix(word, "file:")
}

// gitOperands returns the non-option words of args in order.
// It skips the value of each option that valuedOptions holds, and every word after a -- is an operand.
func gitOperands(args []string, valuedOptions map[string]bool) []string {
	var operands []string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--":
			return append(operands, args[i+1:]...)
		case takesNextWord(args[i], valuedOptions):
			i++
		case strings.HasPrefix(args[i], "-"):
		default:
			operands = append(operands, args[i])
		}
	}
	return operands
}

// takesNextWord reports whether word is an option whose value is the following word, given the options that take one.
// The first option of a short cluster that takes a value has the rest of the cluster as that value.
// It takes the following word only when it is the cluster's last letter.
func takesNextWord(word string, valuedOptions map[string]bool) bool {
	if !isShortCluster(word) {
		return valuedOptions[word]
	}
	valued := strings.IndexFunc(word[1:], func(letter rune) bool { return valuedOptions["-"+string(letter)] })
	return valued >= 0 && valued == len(word)-2
}

// isHelpFlag reports whether word asks git for usage output.
func isHelpFlag(word string) bool {
	return word == "-h" || word == "--help"
}

// isGitExecutable reports whether word names the git binary, bare or behind a directory path.
func isGitExecutable(word string) bool {
	return word == "git" || strings.HasSuffix(word, "/git") || strings.HasSuffix(word, `\git`)
}

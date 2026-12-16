// read.go reads one git call, its arguments and environment, into a decision to pass, forward or refuse it.
// It does no I/O of its own: what it needs of the repository arrives through Lookups.

package gitshim

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabricengine"
)

// DecisionKind says what the shim does with a call.
type DecisionKind string

const (
	// Pass runs the real git with the call unchanged.
	Pass DecisionKind = "pass"
	// Forward runs the call's operations outside the tent.
	Forward DecisionKind = "forward"
	// Refuse runs nothing and reports why.
	Refuse DecisionKind = "refuse"
)

// Decision is what the shim does with one call.
type Decision struct {
	Kind DecisionKind
	// Operations are the operations of a forwarded call, run in order.
	Operations []Operation
	// Refusal names the refused form, the reason and the way forward.
	Refusal string
}

// Operation is one git operation a forwarded call asks for.
type Operation struct {
	// Op is stage, commit or reset.
	Op string
	// Pathspecs are a stage's pathspecs, relative to the worktree root.
	Pathspecs []string
	// All stages the whole worktree, and Update the changes of tracked files alone.
	All    bool
	Update bool
	// AllowEmpty admits a commit that changes no file.
	AllowEmpty bool
	// Mode is a reset's soft, mixed or hard.
	Mode string
	// Messages are a commit's -m values in order.
	Messages []string
	// MessageFile is a commit's -F file, "-" for standard input.
	MessageFile string
	// NoVerify skips the commit hooks that --no-verify skips.
	NoVerify bool
	// Rev names the commit a reset goes to, as the call wrote it.
	Rev string
	// Quiet drops the standard output of a commit or a reset.
	Quiet bool
}

// Env is the environment of one call.
type Env struct {
	// Cwd is the directory the call runs in, before any -C.
	Cwd string
	// Location maps each set location variable to its value, a set empty value included.
	// The location variables are GIT_DIR, GIT_WORK_TREE, GIT_INDEX_FILE, GIT_OBJECT_DIRECTORY and GIT_COMMON_DIR.
	Location map[string]string
	// PathspecVariables maps each set variable that changes how git reads pathspecs to its value.
	// The variables are GIT_LITERAL_PATHSPECS, GIT_GLOB_PATHSPECS, GIT_NOGLOB_PATHSPECS and GIT_ICASE_PATHSPECS.
	PathspecVariables map[string]string
	// CodeStore is the git common dir of the session's repository; empty routes no call.
	CodeStore string
	// Worktree is the root of the session's worktree.
	Worktree string
	// AdminDir is the git admin dir of the session's worktree.
	AdminDir string
}

// Repo is where a call's repository lies, each field empty where git gives none.
type Repo struct {
	// CommonDir is the repository's common dir, as a real path.
	CommonDir string
	// Toplevel is the worktree's root, as a real path.
	Toplevel string
	// Prefix is the effective directory relative to Toplevel.
	Prefix string
}

// RepoAt names the repository a call acts on, as the call itself does.
type RepoAt struct {
	// Dir is the effective directory after -C.
	Dir string
	// GitDir and WorkTree are the values of --git-dir and --work-tree, empty when not given.
	GitDir   string
	WorkTree string
	// Config holds the call's -c and --config-env options as git arguments, in order.
	Config []string
}

// Lookups are what Read asks of the repository and the filesystem.
type Lookups struct {
	// Alias reads the expansion of alias.<name> under every option of at.
	Alias func(at RepoAt, name string) (expansion string, found bool, err error)
	// Repo locates the repository at names by its Dir, GitDir and WorkTree.
	Repo func(at RepoAt) (Repo, error)
	// IsCommit reports whether rev names a commit in the repository at names.
	IsCommit func(at RepoAt, rev string) bool
	// RealPath resolves the symlinks of path.
	RealPath func(path string) string
}

// The variables that move the repository, index or object store a git command acts on.
const (
	varGitDir    = "GIT_DIR"
	varIndexFile = "GIT_INDEX_FILE"
)

// locationVariables are every such variable, in the order a refusal looks for them.
var locationVariables = []string{varGitDir, "GIT_WORK_TREE", varIndexFile, "GIT_OBJECT_DIRECTORY", "GIT_COMMON_DIR"}

// pathspecVariables are the variables that change how git reads pathspecs, in the order a refusal looks for them.
var pathspecVariables = []string{
	"GIT_LITERAL_PATHSPECS", "GIT_GLOB_PATHSPECS", "GIT_NOGLOB_PATHSPECS", "GIT_ICASE_PATHSPECS",
}

// isTrueVariable reports whether git reads value, that of a boolean variable, as true.
func isTrueVariable(value string) bool {
	switch strings.ToLower(value) {
	case "", "0", "false", "no", "off":
		return false
	}
	return true
}

// builtins are the builtin subcommand names of git 2.53.0, which no alias can override.
var builtins = func() map[string]bool {
	names := strings.Fields(`add am annotate apply archive backfill bisect blame branch bugreport bundle cat-file
		check-attr check-ignore check-mailmap check-ref-format checkout checkout--worker checkout-index cherry
		cherry-pick clean clone column commit commit-graph commit-tree config count-objects credential
		credential-cache credential-cache--daemon credential-store describe diagnose diff diff-files diff-index
		diff-pairs diff-tree difftool fast-export fast-import fetch fetch-pack fmt-merge-msg for-each-ref
		for-each-repo format-patch fsck fsck-objects fsmonitor--daemon gc get-tar-commit-id grep hash-object help
		hook index-pack init init-db interpret-trailers last-modified log ls-files ls-remote ls-tree mailinfo
		mailsplit maintenance merge merge-base merge-file merge-index merge-ours merge-recursive
		merge-recursive-ours merge-recursive-theirs merge-subtree merge-tree mktag mktree multi-pack-index mv
		name-rev notes pack-objects pack-redundant pack-refs patch-id pickaxe prune prune-packed pull push
		range-diff read-tree rebase receive-pack reflog refs remote remote-ext remote-fd repack replace replay
		repo rerere reset restore rev-list rev-parse revert rm send-pack shortlog show show-branch show-index
		show-ref sparse-checkout stage stash status stripspace submodule--helper switch symbolic-ref tag
		unpack-file unpack-objects update-index update-ref update-server-info upload-archive
		upload-archive--writer upload-pack var verify-commit verify-pack verify-tag version whatchanged worktree
		write-tree`)
	set := make(map[string]bool, len(names))
	for _, name := range names {
		set[name] = true
	}
	return set
}()

// subcommandReader reads the arguments of one subcommand of the table.
type subcommandReader func(call *gitCall, args []string) Decision

// table holds the subcommands the shim forwards or refuses in the code store.
var table = map[string]subcommandReader{
	"add":           readAdd,
	"commit":        readCommit,
	"reset":         readReset,
	"branch":        readBranch,
	"tag":           readTag,
	"stash":         readStash,
	"worktree":      readWorktree,
	"notes":         readNotes,
	"reflog":        readReflog,
	"symbolic-ref":  readSymbolicRef,
	"checkout":      readCheckout,
	"switch":        readSwitch,
	"hash-object":   readHashObject,
	"apply":         readApply,
	"update-ref":    refuseAlways("update-ref", wayHostShell),
	"merge":         refuseAlways("merge", wayMerge),
	"rebase":        refuseAlways("rebase", wayHostShell),
	"cherry-pick":   refuseAlways("cherry-pick", wayHostShell),
	"revert":        refuseAlways("revert", wayRevert),
	"am":            refuseAlways("am", wayHostShell),
	"fetch":         refuseAlways("fetch", wayRemote),
	"pull":          refuseAlways("pull", wayRemote),
	"push":          refuseAlways("push", wayRemote),
	"gc":            refuseAlways("gc", wayHostShell),
	"repack":        refuseAlways("repack", wayHostShell),
	"prune":         refuseAlways("prune", wayHostShell),
	"pack-refs":     refuseAlways("pack-refs", wayHostShell),
	"maintenance":   refuseAlways("maintenance", wayHostShell),
	"replace":       refuseAlways("replace", wayHostShell),
	"filter-branch": refuseAlways("filter-branch", wayHostShell),
	"commit-tree":   refuseAlways("commit-tree", wayHostShell),
	"write-tree":    refuseAlways("write-tree", wayHostShell),
	"mktree":        refuseAlways("mktree", wayHostShell),
	"mktag":         refuseAlways("mktag", wayHostShell),
}

// The ways forward the refusals name.
const (
	wayHostShell = "run it from a host shell"
	wayMerge     = "merge with lym fabric merge-in in a merge task; lym's run makes other merges"
	wayRemote    = "lym's run fetches, pulls and pushes"
	wayForms     = "use add with paths, -A or -u, commit with -m or -F, or reset with --soft, --mixed or --hard"
	wayStash     = "commit the changes in place of a stash; for a stash a commit hook runs, " +
		"run the commit again with --no-verify, which skips that hook"
	wayRevert = "put the files back as they were before the commit with git restore --source=<commit>~ -- <paths>, " +
		"which also removes a file the commit added, then add and commit them; edit by hand a file a later commit changed"
	wayPlainPath = "name the path plainly, relative to the current directory"
)

// reasonNotForwarded is why the shim refuses a write it has no operation for.
const reasonNotForwarded = "it writes the code store, and the session cannot"

// gitCall is what the global options and the environment of one call say about it.
type gitCall struct {
	at   RepoAt
	env  Env
	look Lookups
	// redirect is the first global option that moves or reconfigures what a forwarded subcommand acts on.
	redirect string
	// pathspecOption is the first global option that changes how git reads pathspecs.
	pathspecOption string
}

// Read decides what the shim does with the git call of argv, the arguments after the program name.
// It answers an error only when a lookup fails, and then nothing is to run.
func Read(argv []string, env Env, look Lookups) (Decision, error) {
	if env.CodeStore == "" {
		return Decision{Kind: Pass}, nil
	}
	call := &gitCall{at: RepoAt{Dir: env.Cwd}, env: env, look: look}
	words, runsNoSubcommand := call.readGlobalOptions(argv)
	expanded := map[string]bool{}
	for {
		if runsNoSubcommand || len(words) == 0 {
			return Decision{Kind: Pass}, nil
		}
		name := words[0]
		if builtins[name] || table[name] != nil {
			break
		}
		// git reports an alias loop itself.
		if expanded[name] {
			return Decision{Kind: Pass}, nil
		}
		expanded[name] = true
		expansion, found, err := look.Alias(call.at, name)
		if err != nil {
			return Decision{}, fmt.Errorf("read alias.%s: %w", name, err)
		}
		// A shell alias runs its git commands through the shim again.
		if !found || strings.HasPrefix(expansion, "!") {
			return Decision{Kind: Pass}, nil
		}
		aliased, ok := splitAlias(expansion)
		if !ok {
			return Decision{Kind: Pass}, nil
		}
		args := words[1:]
		words, runsNoSubcommand = call.readGlobalOptions(aliased)
		words = append(slices.Clip(words), args...)
	}
	name := words[0]
	// git stage is the builtin synonym of add.
	if name == "stage" {
		name = "add"
	}
	read := table[name]
	if read == nil {
		return Decision{Kind: Pass}, nil
	}
	if name == "add" && call.isHookAdd() {
		return call.decideHookAdd(read(call, words[1:])), nil
	}
	return call.decideInRepo(name, read, words[1:])
}

// readGlobalOptions records the options git takes ahead of the subcommand and answers the words from the subcommand on.
// It reports whether the call runs no subcommand, being one git answers by printing or rejects.
func (c *gitCall) readGlobalOptions(words []string) (rest []string, runsNoSubcommand bool) {
	for len(words) > 0 && strings.HasPrefix(words[0], "-") {
		option, value, hasValue := strings.Cut(words[0], "=")
		words = words[1:]
		takeValue := func() bool {
			if len(words) == 0 {
				return false
			}
			value, words = words[0], words[1:]
			return true
		}
		switch option {
		case "-C":
			if hasValue || !takeValue() {
				return nil, true
			}
			c.at.Dir = joinDir(c.at.Dir, value)
		case "-c":
			if hasValue || !takeValue() {
				return nil, true
			}
			c.at.Config = append(c.at.Config, option, value)
			c.noteRedirect(option)
		case "--config-env", "--git-dir", "--work-tree", "--namespace", "--attr-source":
			if !hasValue && !takeValue() {
				return nil, true
			}
			switch option {
			case "--config-env":
				c.at.Config = append(c.at.Config, option+"="+value)
			case "--git-dir":
				c.at.GitDir = value
			case "--work-tree":
				c.at.WorkTree = value
			}
			c.noteRedirect(option)
		case "--shallow-file":
			if hasValue || !takeValue() {
				return nil, true
			}
			c.noteRedirect(option)
		case "--bare":
			c.noteRedirect(option)
		case "--exec-path":
			if !hasValue {
				return nil, true
			}
			c.noteRedirect(option)
		case "--literal-pathspecs", "--glob-pathspecs", "--noglob-pathspecs", "--icase-pathspecs":
			if c.pathspecOption == "" {
				c.pathspecOption = option
			}
		case "-p", "--paginate", "-P", "--no-pager", "--no-replace-objects", "--no-lazy-fetch",
			"--no-optional-locks", "--no-advice", "--no-literal-pathspecs":
		default:
			return nil, true
		}
	}
	return words, false
}

// noteRedirect keeps the first option a forwarded subcommand is refused for.
func (c *gitCall) noteRedirect(option string) {
	if c.redirect == "" {
		c.redirect = option
	}
}

// joinDir resolves dir against base without cleaning it, so a ".." after a symlink resolves as it does for git.
func joinDir(base, dir string) string {
	switch {
	case dir == "":
		return base
	case filepath.IsAbs(dir):
		return dir
	default:
		return base + string(filepath.Separator) + dir
	}
}

// splitAlias splits an alias expansion into words with git's quoting, and reports whether git would take it.
func splitAlias(expansion string) (words []string, ok bool) {
	var word strings.Builder
	var quote rune
	inWord, escaped := false, false
	for _, r := range expansion {
		switch {
		case escaped:
			word.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'':
			escaped, inWord = true, true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	if inWord {
		words = append(words, word.String())
	}
	return words, quote == 0 && !escaped && len(words) > 0
}

// decideInRepo routes a subcommand of the table by the repository the call names.
func (c *gitCall) decideInRepo(name string, read subcommandReader, args []string) (Decision, error) {
	repo, err := c.look.Repo(c.at)
	if err != nil {
		return Decision{}, fmt.Errorf("locate the repository of %s: %w", c.at.Dir, err)
	}
	if repo.CommonDir == "" || c.look.RealPath(repo.CommonDir) != c.look.RealPath(c.env.CodeStore) {
		return Decision{Kind: Pass}, nil
	}
	decision := read(c, args)
	// Only a forwarded form is held to the session's own worktree.
	if !isForwardedSubcommand(name) || decision.Kind == Pass {
		return decision, nil
	}
	if refused, ok := c.refuseRedirected(name); ok {
		return refused, nil
	}
	for _, variable := range locationVariables {
		if _, set := c.env.Location[variable]; set {
			return refuse(name+" with "+variable+" set", "it moves what git writes", "unset "+variable+" and run it again"), nil
		}
	}
	if worktree := c.look.RealPath(c.env.Worktree); repo.Toplevel != worktree {
		checkout := repo.Toplevel
		if checkout == "" {
			checkout = c.at.Dir
		}
		return refuse(name+" in "+checkout, "it is outside the session's worktree", "run it inside "+worktree), nil
	}
	return c.rewritePathspecs(decision, repo.Toplevel, repo.Prefix), nil
}

// isForwardedSubcommand reports whether name is a subcommand the shim forwards forms of.
func isForwardedSubcommand(name string) bool {
	return name == "add" || name == "commit" || name == "reset"
}

// refuseRedirected refuses a forwarded subcommand given a global option that changes what it acts on or how.
func (c *gitCall) refuseRedirected(name string) (Decision, bool) {
	if c.redirect != "" {
		return refuse(name+" with "+c.redirect, "the operation runs in the session's worktree with its own configuration",
			"run it again without "+c.redirect), true
	}
	if c.pathspecOption != "" {
		return refuse(name+" with "+c.pathspecOption, "it changes how git reads a path", wayPlainPath), true
	}
	// Only an add carries pathspecs to the host, which reads them without the call's variables.
	if name == "add" {
		for _, variable := range pathspecVariables {
			if isTrueVariable(c.env.PathspecVariables[variable]) {
				return refuse(name+" with "+variable+" set", "it changes how git reads a path",
					"unset "+variable+" and run it again"), true
			}
		}
	}
	return Decision{}, false
}

// isHookAdd reports whether the environment is that of a git add a commit hook of the session's worktree runs.
func (c *gitCall) isHookAdd() bool {
	gitDir, hasGitDir := c.env.Location[varGitDir]
	index, hasIndex := c.env.Location[varIndexFile]
	if !hasGitDir || !hasIndex || len(c.env.Location) != 2 || c.env.AdminDir == "" {
		return false
	}
	return c.look.RealPath(gitDir) == c.look.RealPath(c.env.AdminDir) &&
		c.look.RealPath(index) == c.look.RealPath(filepath.Join(c.env.AdminDir, "index"))
}

// decideHookAdd holds a commit hook's add to the session's worktree.
// git takes the current directory as the worktree root under a hook's variables, so the root comes from the environment.
func (c *gitCall) decideHookAdd(decision Decision) Decision {
	if decision.Kind == Pass {
		return decision
	}
	if refused, ok := c.refuseRedirected("add"); ok {
		return refused
	}
	root := c.look.RealPath(c.env.Worktree)
	prefix, err := filepath.Rel(root, c.look.RealPath(c.at.Dir))
	if err != nil || !filepath.IsLocal(prefix) {
		return refuse("add in "+c.at.Dir, "it is outside the session's worktree", "run it inside "+root)
	}
	return c.rewritePathspecs(decision, root, filepath.ToSlash(prefix))
}

// rewritePathspecs makes every pathspec of a forwarded decision relative to the worktree root.
// One that leaves the root keeps a leading "..".
func (c *gitCall) rewritePathspecs(decision Decision, root, prefix string) Decision {
	for _, operation := range decision.Operations {
		for i, pathspec := range operation.Pathspecs {
			if !filepath.IsAbs(pathspec) {
				operation.Pathspecs[i] = path.Join(prefix, filepath.ToSlash(pathspec))
				continue
			}
			// The last element stays unresolved, since git stages a symlink itself.
			resolved := filepath.Join(c.look.RealPath(filepath.Dir(pathspec)), filepath.Base(pathspec))
			if relative, err := filepath.Rel(root, resolved); err == nil {
				operation.Pathspecs[i] = filepath.ToSlash(relative)
			}
		}
	}
	return decision
}

// refuse builds the refusal of one form of git.
func refuse(form, reason, wayForward string) Decision {
	return Decision{Kind: Refuse, Refusal: fmt.Sprintf("git %s is refused: %s; %s", form, reason, wayForward)}
}

// forward answers the operations of a forwarded call.
func forward(operations ...Operation) Decision {
	return Decision{Kind: Forward, Operations: operations}
}

// optionWalk splits the arguments of a subcommand into its options and positionals.
type optionWalk struct {
	args []string
}

// next answers the following argument, and reports whether there is one.
func (w *optionWalk) next() (string, bool) {
	if len(w.args) == 0 {
		return "", false
	}
	arg := w.args[0]
	w.args = w.args[1:]
	return arg, true
}

// isShortCluster reports whether arg is one or more single-letter options.
func isShortCluster(arg string) bool {
	return len(arg) > 1 && arg[0] == '-' && arg[1] != '-'
}

// readAdd reads the arguments of git add.
func readAdd(_ *gitCall, args []string) Decision {
	const form = "add"
	operation := Operation{Op: string(fabricengine.HostGitStage)}
	refused := Decision{}
	walk := optionWalk{args: args}
	take := func(option string) {
		switch option {
		case "-A", "--all":
			operation.All = true
		case "-u", "--update":
			operation.Update = true
		case "-q", "--quiet":
		case "-f", "--force":
			refused = refuse(form+" "+option, "lym never force-adds", "keep the file out of .gitignore or leave it untracked")
		case "-p", "--patch", "-i", "--interactive", "-e", "--edit", "-N", "--intent-to-add":
			refused = refuse(form+" "+option, "the shim stages no part of a file", "stage whole files by path")
		default:
			refused = refuse(form+" "+option, "the shim takes no such option", wayForms)
		}
	}
	for arg, ok := walk.next(); ok && refused.Kind == ""; arg, ok = walk.next() {
		switch {
		case arg == "--":
			operation.Pathspecs = append(operation.Pathspecs, walk.args...)
			walk.args = nil
		case isShortCluster(arg):
			for _, letter := range arg[1:] {
				if refused.Kind == "" {
					take("-" + string(letter))
				}
			}
		case strings.HasPrefix(arg, "--"):
			take(arg)
		default:
			operation.Pathspecs = append(operation.Pathspecs, arg)
		}
	}
	if refused.Kind != "" {
		return refused
	}
	for _, pathspec := range operation.Pathspecs {
		if pathspec == "" || strings.HasPrefix(pathspec, ":") {
			return refuse(form+" "+fmt.Sprintf("%q", pathspec), "it is no plain path", wayPlainPath)
		}
	}
	if operation.All && operation.Update {
		return refuse(form+" -A -u", "git takes one of the two", "give -A or -u alone")
	}
	if len(operation.Pathspecs) == 0 && !operation.All && !operation.Update {
		return Decision{Kind: Pass}
	}
	// Given paths, -A stages what a plain add of them does, and an All operation would take the whole worktree.
	if len(operation.Pathspecs) > 0 {
		operation.All = false
	}
	return forward(operation)
}

// readCommit reads the arguments of git commit.
func readCommit(_ *gitCall, args []string) Decision {
	const form = "commit"
	commit := Operation{Op: string(fabricengine.HostGitCommit)}
	all, hasFile, hasPaths := false, false, false
	refused := Decision{}
	walk := optionWalk{args: args}
	// A valueless -m or -F is left to git, which rejects the call before it writes.
	valueMissing := false
	takeValue := func(option, value string, attached bool) {
		if !attached {
			value, attached = walk.next()
		}
		switch {
		case !attached:
			valueMissing = true
		case option == "-F":
			commit.MessageFile, hasFile = value, true
		default:
			commit.Messages = append(commit.Messages, value)
		}
	}
	take := func(option string) {
		switch option {
		case "-a", "--all":
			all = true
		case "-q", "--quiet":
			commit.Quiet = true
		case "-n", "--no-verify":
			commit.NoVerify = true
		case "--allow-empty":
			commit.AllowEmpty = true
		case "--amend":
			refused = refuse(form+" "+option, "a pushed commit that is amended stops the run's push", "make a new commit instead")
		default:
			refused = refuse(form+" "+option, "the shim takes no such option", wayForms)
		}
	}
	for arg, ok := walk.next(); ok && refused.Kind == ""; arg, ok = walk.next() {
		long, value, attached := strings.Cut(arg, "=")
		switch {
		case arg == "--":
			hasPaths = hasPaths || len(walk.args) > 0
			walk.args = nil
		case long == "--message":
			takeValue("-m", value, attached)
		case long == "--file":
			takeValue("-F", value, attached)
		case isShortCluster(arg):
			for i := 1; i < len(arg) && refused.Kind == ""; i++ {
				option := "-" + arg[i:i+1]
				if option == "-m" || option == "-F" {
					takeValue(option, arg[i+1:], i+1 < len(arg))
					break
				}
				take(option)
			}
		case strings.HasPrefix(arg, "--"):
			take(arg)
		default:
			hasPaths = true
		}
	}
	switch {
	case refused.Kind != "":
		return refused
	case valueMissing:
		return Decision{Kind: Pass}
	case hasPaths:
		return refuse(form+" with paths", "the shim commits the index alone", "git add the paths, then commit")
	case hasFile == (len(commit.Messages) > 0):
		return refuse(form+" without exactly one of -m and -F", "the shim opens no editor", "give the message with -m or -F alone")
	}
	if all {
		return forward(Operation{Op: string(fabricengine.HostGitStage), Update: true}, commit)
	}
	return forward(commit)
}

// readReset reads the arguments of git reset.
// A reset that names a path writes the worktree's own index alone, so it passes.
func readReset(c *gitCall, args []string) Decision {
	const form = "reset"
	operation := Operation{Op: string(fabricengine.HostGitReset), Rev: "HEAD"}
	mode := ""
	var positionals []string
	refused := Decision{}
	dashed, pathsAfterDash := false, false
	walk := optionWalk{args: args}
	for arg, ok := walk.next(); ok; arg, ok = walk.next() {
		switch {
		case arg == "--":
			dashed, pathsAfterDash = true, len(walk.args) > 0
			walk.args = nil
		case arg == "--soft":
			mode = string(fabricengine.ResetModeSoft)
		case arg == "--mixed":
			mode = string(fabricengine.ResetModeMixed)
		case arg == "--hard":
			mode = string(fabricengine.ResetModeHard)
		case arg == "-q" || arg == "--quiet":
			operation.Quiet = true
		case strings.HasPrefix(arg, "-") && len(arg) > 1:
			refused = refuse(form+" "+arg, "the shim takes no such option", wayForms)
		default:
			positionals = append(positionals, arg)
		}
	}
	mixed := mode == "" || mode == string(fabricengine.ResetModeMixed)
	if pathsAfterDash || len(positionals) > 1 {
		return Decision{Kind: Pass}
	}
	if len(positionals) == 1 {
		if mixed && !dashed && !c.look.IsCommit(c.at, positionals[0]) {
			return Decision{Kind: Pass}
		}
		operation.Rev = positionals[0]
	}
	if refused.Kind != "" {
		return refused
	}
	if mode == "" {
		mode = string(fabricengine.ResetModeMixed)
	}
	operation.Mode = mode
	return forward(operation)
}

// refuseAlways reads a subcommand whose every form writes the code store.
func refuseAlways(name, wayForward string) subcommandReader {
	return func(*gitCall, []string) Decision {
		return refuse(name, reasonNotForwarded, wayForward)
	}
}

// refListing describes how branch or tag tells a listing from a write.
type refListing struct {
	name string
	// writeLetters and writeOptions make the call a write whatever else it holds.
	writeLetters string
	writeOptions []string
	// listLetters and listOptions make every positional a pattern of a listing.
	listLetters string
	listOptions []string
}

var branchListing = refListing{
	name:         "branch",
	writeLetters: "dDmMcCfu",
	writeOptions: []string{
		"--delete", "--move", "--copy", "--force", "--set-upstream-to", "--set-upstream", "--unset-upstream",
		"--edit-description",
	},
	listLetters: "lar",
	listOptions: []string{
		"--list", "--contains", "--no-contains", "--merged", "--no-merged", "--points-at", "--all", "--remotes",
		"--show-current",
	},
}

var tagListing = refListing{
	name:         "tag",
	writeLetters: "dasfmFu",
	writeOptions: []string{"--delete", "--annotate", "--sign", "--force", "--message", "--file", "--local-user"},
	listLetters:  "lnv",
	listOptions: []string{
		"--list", "--contains", "--no-contains", "--merged", "--no-merged", "--points-at", "--verify",
	},
}

func readBranch(_ *gitCall, args []string) Decision { return branchListing.read(args) }

func readTag(_ *gitCall, args []string) Decision { return tagListing.read(args) }

// read passes a listing and refuses a write.
func (l refListing) read(args []string) Decision {
	lists, names := false, false
	walk := optionWalk{args: args}
	for arg, ok := walk.next(); ok; arg, ok = walk.next() {
		long, _, attached := strings.Cut(arg, "=")
		switch {
		case arg == "--":
			names = names || len(walk.args) > 0
			walk.args = nil
		case slices.Contains(l.writeOptions, long):
			return refuse(l.name+" "+long, reasonNotForwarded, wayHostShell)
		case slices.Contains(l.listOptions, long):
			lists = true
		case (long == "--sort" || long == "--format") && !attached:
			walk.next()
		case isShortCluster(arg):
			for _, letter := range arg[1:] {
				if strings.ContainsRune(l.writeLetters, letter) {
					return refuse(l.name+" -"+string(letter), reasonNotForwarded, wayHostShell)
				}
				if strings.ContainsRune(l.listLetters, letter) {
					lists = true
				}
			}
		case !strings.HasPrefix(arg, "-"):
			names = true
		}
	}
	if names && !lists {
		return refuse(l.name+" <name>", reasonNotForwarded, wayHostShell)
	}
	return Decision{Kind: Pass}
}

func readStash(_ *gitCall, args []string) Decision {
	if len(args) > 0 && (args[0] == "list" || args[0] == "show") {
		return Decision{Kind: Pass}
	}
	return refuse("stash", reasonNotForwarded, wayStash)
}

func readWorktree(_ *gitCall, args []string) Decision {
	if len(args) > 0 && args[0] == "list" {
		return Decision{Kind: Pass}
	}
	return refuse("worktree", reasonNotForwarded, wayHostShell)
}

func readNotes(_ *gitCall, args []string) Decision {
	walk := optionWalk{args: args}
	for arg, ok := walk.next(); ok; arg, ok = walk.next() {
		if arg == "--ref" {
			walk.next()
			continue
		}
		if strings.HasPrefix(arg, "-") {
			continue
		}
		if arg == "list" || arg == "show" {
			break
		}
		return refuse("notes "+arg, reasonNotForwarded, wayHostShell)
	}
	return Decision{Kind: Pass}
}

func readReflog(_ *gitCall, args []string) Decision {
	if len(args) > 0 && (args[0] == "expire" || args[0] == "delete") {
		return refuse("reflog "+args[0], reasonNotForwarded, wayHostShell)
	}
	return Decision{Kind: Pass}
}

func readSymbolicRef(_ *gitCall, args []string) Decision {
	positionals := 0
	walk := optionWalk{args: args}
	for arg, ok := walk.next(); ok; arg, ok = walk.next() {
		switch {
		case arg == "-d" || arg == "--delete":
			return refuse("symbolic-ref "+arg, reasonNotForwarded, wayHostShell)
		case arg == "-m":
			walk.next()
		case !strings.HasPrefix(arg, "-"):
			positionals++
		}
	}
	if positionals >= 2 {
		return refuse("symbolic-ref <name> <ref>", reasonNotForwarded, wayHostShell)
	}
	return Decision{Kind: Pass}
}

func readCheckout(_ *gitCall, args []string) Decision { return readBranchSwitch("checkout", args) }

func readSwitch(_ *gitCall, args []string) Decision { return readBranchSwitch("switch", args) }

// readBranchSwitch refuses a checkout or switch whose options create a branch, a tracking one included.
func readBranchSwitch(name string, args []string) Decision {
	for _, arg := range args {
		if arg == "--" {
			break
		}
		long, _, _ := strings.Cut(arg, "=")
		if long == "--orphan" || long == "--create" || long == "--force-create" || long == "--track" ||
			isShortCluster(arg) && strings.ContainsAny(arg, "bBcCt") {
			return refuse(name+" "+long, "it creates a branch in the code store", wayHostShell)
		}
	}
	return Decision{Kind: Pass}
}

func readHashObject(_ *gitCall, args []string) Decision {
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if isShortCluster(arg) && strings.ContainsRune(arg, 'w') {
			return refuse("hash-object -w", reasonNotForwarded, wayHostShell)
		}
	}
	return Decision{Kind: Pass}
}

func readApply(_ *gitCall, args []string) Decision {
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if arg == "--index" || arg == "--cached" {
			return refuse("apply "+arg, reasonNotForwarded, "apply to the worktree alone, then git add the paths")
		}
	}
	return Decision{Kind: Pass}
}

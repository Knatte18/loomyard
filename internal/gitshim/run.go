// run.go carries out one git call: it reads what the call needs of its repository, then passes, forwards or refuses it.
// It also builds a forwarded commit's message and runs the repository's commit hooks.

package gitshim

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/strandbroker"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// Streams are the standard streams of one call.
type Streams struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// Broker runs one git operation in the session's worktree, outside the tent.
// A git command that fails answers its exit status with a nil error.
type Broker interface {
	Git(req strandbroker.GitRequest) (strandbroker.GitAnswer, error)
}

// execGit replaces the process with the real git.
// It is a variable so that an in-process test can fail a call that would replace the test binary.
var execGit = syscall.Exec

// The exit statuses of a call that ends without git's own.
const (
	exitFailed = 1
	// exitNoGit is the status of a call whose real git cannot be run.
	exitNoGit = 127
)

// abortEmptyMessage is git's line for a commit whose message is empty.
const abortEmptyMessage = "Aborting commit due to empty commit message."

// Run runs the git call of args, the arguments after the program name, and answers its exit status.
// A passed call replaces the process with the real git, so Run returns from it only when that fails.
// dial is called once, and only for a forwarded call.
// A forwarded call never falls back to the real git.
func Run(args []string, streams Streams, dial func() (Broker, error)) int {
	realGit, err := gitexec.RealGit()
	if err != nil {
		return fail(streams, exitNoGit, err)
	}
	env, err := processEnv()
	if err != nil {
		return fail(streams, exitFailed, err)
	}
	decision, err := Read(args, env, realLookups(env))
	if err != nil {
		return fail(streams, exitFailed, err)
	}
	switch decision.Kind {
	case Pass:
		err := execGit(realGit, append([]string{"git"}, args...), os.Environ())
		return fail(streams, exitNoGit, fmt.Errorf("run %s: %w", realGit, err))
	case Refuse:
		fmt.Fprintln(streams.Stderr, decision.Refusal)
		return exitFailed
	}

	// The -F file of a commit is relative to the directory the call's -C options lead to.
	call := &gitCall{at: RepoAt{Dir: env.Cwd}}
	call.readGlobalOptions(args)
	message, status := readCommitAhead(env, call.at.Dir, decision.Operations, streams)
	if status != 0 {
		return status
	}
	return forwardOperations(env, decision.Operations, message, streams, dial)
}

// fail reports err on the call's standard error and answers status.
func fail(streams Streams, status int, err error) int {
	fmt.Fprintf(streams.Stderr, "git: %v\n", err)
	return status
}

// processEnv reads the call's environment from the process.
func processEnv() (Env, error) {
	cwd, err := lymcwd.Getwd()
	if err != nil {
		return Env{}, fmt.Errorf("read the working directory: %w", err)
	}
	env := Env{
		Cwd:               cwd,
		Location:          map[string]string{},
		PathspecVariables: map[string]string{},
		CodeStore:         os.Getenv(tenting.CodeStoreEnv),
		Worktree:          os.Getenv(tenting.WorktreeEnv),
	}
	for _, variable := range locationVariables {
		if value, set := os.LookupEnv(variable); set {
			env.Location[variable] = value
		}
	}
	for _, variable := range pathspecVariables {
		if value, set := os.LookupEnv(variable); set {
			env.PathspecVariables[variable] = value
		}
	}
	if env.Worktree != "" {
		// A worktree with no readable git data has no admin dir, and then no call counts as a hook's add.
		if geometry, err := dotgit.Read(env.Worktree); err == nil {
			env.AdminDir = geometry.GitDir
		}
	}
	return env, nil
}

// realLookups answers the lookups of a call in env from the real git and the filesystem.
func realLookups(env Env) Lookups {
	return Lookups{
		Alias: func(at RepoAt, name string) (string, bool, error) {
			args := append(append([]string{}, at.Config...), repositoryOptions(at)...)
			out, err := gitexec.RunWithEnv(append(args, "config", "--get", "alias."+name), at.Dir, targetEnv(env))
			if exitedWith(err, 1) {
				return "", false, nil
			}
			if err != nil {
				return "", false, err
			}
			return strings.TrimSuffix(out, "\n"), true, nil
		},
		Repo: func(at RepoAt) (Repo, error) {
			args := append(repositoryOptions(at),
				"rev-parse", "--path-format=absolute", "--git-common-dir", "--show-toplevel", "--show-prefix")
			out, err := gitexec.RunWithEnv(args, at.Dir, targetEnv(env))
			var gitErr *gitexec.GitError
			if err != nil && !errors.As(err, &gitErr) {
				return Repo{}, err
			}
			lines := strings.Split(out, "\n")
			repo := Repo{CommonDir: lines[0]}
			// A call that fails here, as inside a git directory, may still have printed the common dir.
			if err == nil {
				repo.Toplevel, repo.Prefix = lines[1], lines[2]
			}
			if repo.CommonDir != "" {
				repo.CommonDir = realPath(repo.CommonDir)
			}
			if repo.Toplevel != "" {
				repo.Toplevel = realPath(repo.Toplevel)
			}
			return repo, nil
		},
		IsCommit: func(at RepoAt, rev string) bool {
			_, err := resolveCommit(env, at, rev)
			return err == nil
		},
		RealPath: realPath,
	}
}

// repositoryOptions are the global options of at that name its repository, in the form that keeps each one word.
func repositoryOptions(at RepoAt) []string {
	var options []string
	if at.GitDir != "" {
		options = append(options, "--git-dir="+at.GitDir)
	}
	if at.WorkTree != "" {
		options = append(options, "--work-tree="+at.WorkTree)
	}
	return options
}

// targetEnv are the call's own variables that name its repository, which a git child otherwise does not inherit.
func targetEnv(env Env) []string {
	var extra []string
	for _, variable := range []string{varGitDir, "GIT_WORK_TREE"} {
		if value, set := env.Location[variable]; set {
			extra = append(extra, variable+"="+value)
		}
	}
	return extra
}

// exitedWith reports whether err is git's exit with status.
func exitedWith(err error, status int) bool {
	var gitErr *gitexec.GitError
	return errors.As(err, &gitErr) && gitErr.ExitCode == status
}

// realPath resolves the symlinks of path, and keeps a path that does not resolve as it is.
func realPath(path string) string {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return path
	}
	return resolved
}

// resolveCommit answers the full id of the commit rev names in the repository of at.
// It takes two steps because a ":/<text>" rev searches for all that follows it, an appended "^{commit}" included.
func resolveCommit(env Env, at RepoAt, rev string) (string, error) {
	verify := func(rev string) (string, error) {
		args := append(repositoryOptions(at), "rev-parse", "--verify", "--quiet", rev)
		out, err := gitexec.RunWithEnv(args, at.Dir, targetEnv(env))
		return strings.TrimSpace(out), err
	}
	id, err := verify(rev)
	if err != nil {
		return "", err
	}
	return verify(id + "^{commit}")
}

// readCommitAhead answers the message of the call's commit before any operation runs, and empty for a call with none.
// So a message that cannot be read stages nothing.
// Nor does a commit -a with an empty message, an unfinished git operation or a detached HEAD.
// dir is the call's effective directory, and a status other than 0 ends the call.
func readCommitAhead(env Env, dir string, operations []Operation, streams Streams) (string, int) {
	for _, op := range operations {
		if fabricengine.HostGitOpKind(op.Op) != fabricengine.HostGitCommit {
			continue
		}
		// A commit that follows another operation is the one of commit -a, which stages first.
		stagesFirst := len(operations) > 1
		if stagesFirst {
			if status := checkCommitState(env, streams); status != 0 {
				return "", status
			}
		}
		message, err := commitMessage(op, dir, streams.Stdin)
		if err != nil {
			return "", fail(streams, exitFailed, err)
		}
		// git leaves the index as it was when it aborts such a commit -a, so the stage is not sent either.
		if stagesFirst && cleanupMessage(message) == "" {
			fmt.Fprintln(streams.Stderr, abortEmptyMessage)
			return "", exitFailed
		}
		return message, 0
	}
	return "", 0
}

// checkCommitState refuses a worktree with an unfinished git operation or a detached HEAD, and answers 0 for any other.
// A HEAD on another branch than the worktree's own is left to the broker, which alone knows that branch.
func checkCommitState(env Env, streams Streams) int {
	unfinished, err := fabricengine.ReadUnfinishedOperations(env.AdminDir)
	if err == nil {
		err = strandbroker.RefuseUnfinishedOperation(unfinished)
	}
	if err != nil {
		return fail(streams, exitFailed, err)
	}
	head, err := os.ReadFile(filepath.Join(env.AdminDir, "HEAD"))
	if err != nil {
		return fail(streams, exitFailed, fmt.Errorf("read HEAD: %w", err))
	}
	if _, detached := dotgit.ParseHead(head); detached {
		fmt.Fprintln(streams.Stderr, refuse("commit -a", "HEAD is detached, so the commit would be refused",
			"git switch to the worktree's own branch").Refusal)
		return exitFailed
	}
	return 0
}

// forwardOperations sends the operations of a forwarded call to the broker in order, up to the first that fails.
// message is the message of the call's commit.
func forwardOperations(env Env, operations []Operation, message string, streams Streams, dial func() (Broker, error)) int {
	broker, err := dial()
	if err != nil {
		return fail(streams, exitFailed, err)
	}
	for _, op := range operations {
		request, status := requestFor(env, op, message, streams)
		if status != 0 {
			return status
		}
		answer, err := broker.Git(request)
		if err != nil {
			return fail(streams, exitFailed, err)
		}
		if !op.Quiet {
			io.WriteString(streams.Stdout, answer.Stdout)
		}
		io.WriteString(streams.Stderr, answer.Stderr)
		if answer.ExitCode != 0 {
			return answer.ExitCode
		}
	}
	return 0
}

// requestFor answers the broker's request for op.
// A commit of message runs the repository's commit hooks here, and sends the message as they leave it.
// A status other than 0 ends the call, with the reason on the call's standard error.
func requestFor(env Env, op Operation, message string, streams Streams) (strandbroker.GitRequest, int) {
	request := strandbroker.GitRequest{
		Op: op.Op, Pathspecs: op.Pathspecs, All: op.All, Update: op.Update, AllowEmpty: op.AllowEmpty, Mode: op.Mode,
	}
	switch fabricengine.HostGitOpKind(op.Op) {
	case fabricengine.HostGitReset:
		// A forwarded reset acts on the session's worktree, so its rev resolves there.
		target, err := resolveCommit(env, RepoAt{Dir: env.Worktree}, op.Rev)
		if err != nil {
			return request, fail(streams, exitFailed, fmt.Errorf("resolve the reset target %q: %w", op.Rev, err))
		}
		request.Target = target
	case fabricengine.HostGitCommit:
		hooked, err := runCommitHooks(env, op, message)
		if err != nil {
			// A hook that exits non-zero has printed its own reason, and the call takes its status.
			var exit *exec.ExitError
			if errors.As(err, &exit) && exit.ExitCode() > 0 {
				return request, exit.ExitCode()
			}
			return request, fail(streams, exitFailed, err)
		}
		request.Message = cleanupMessage(hooked)
		if request.Message == "" {
			fmt.Fprintln(streams.Stderr, abortEmptyMessage)
			return request, exitFailed
		}
	}
	return request, 0
}

// commitMessage answers the message a commit was given:
// its -m values as paragraphs, or the -F file read from dir, "-" being stdin.
func commitMessage(op Operation, dir string, stdin io.Reader) (string, error) {
	var content []byte
	var err error
	switch op.MessageFile {
	case "":
		return strings.Join(op.Messages, "\n\n") + "\n", nil
	case "-":
		content, err = io.ReadAll(stdin)
	default:
		content, err = os.ReadFile(joinDir(dir, op.MessageFile))
	}
	if err != nil {
		return "", fmt.Errorf("read the commit message: %w", err)
	}
	return string(content), nil
}

// runCommitHooks runs the repository's hooks that can stop a commit of message, and answers the message as they left it.
// The hooks read and rewrite the message in the COMMIT_EDITMSG file of the session's worktree.
// A hook that exits non-zero ends the run with an error wrapping its exec.ExitError.
func runCommitHooks(env Env, op Operation, message string) (string, error) {
	messageFile := filepath.Join(env.AdminDir, "COMMIT_EDITMSG")
	if err := os.WriteFile(messageFile, []byte(message), 0o644); err != nil {
		return "", fmt.Errorf("write the commit message: %w", err)
	}
	dir, err := hooksDir(env)
	if err != nil {
		return "", err
	}
	hooks := []struct {
		name    string
		args    []string
		skipped bool
	}{
		{name: "pre-commit", skipped: op.NoVerify},
		{name: "prepare-commit-msg", args: []string{messageFile, "message"}},
		{name: "commit-msg", args: []string{messageFile}, skipped: op.NoVerify},
	}
	for _, hook := range hooks {
		path := filepath.Join(dir, hook.name)
		info, err := os.Stat(path)
		// git reads a hooks path below a file, such as core.hooksPath=/dev/null, as holding no hook.
		if hook.skipped || errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("read the %s hook: %w", hook.name, err)
		}
		if info.IsDir() || info.Mode()&0o111 == 0 {
			continue
		}
		cmd := exec.Command(path, hook.args...)
		cmd.Dir = env.Worktree
		cmd.Env = append(os.Environ(), varGitDir+"="+env.AdminDir, varIndexFile+"="+filepath.Join(env.AdminDir, "index"))
		// git sends a commit hook's standard output to its standard error.
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		logger.Info("git shim: running a commit hook", "hook", hook.name, "path", path)
		err = cmd.Run()
		logger.Info("git shim: the commit hook ended", "hook", hook.name, "error", err)
		if err != nil {
			return "", fmt.Errorf("run the %s hook: %w", hook.name, err)
		}
	}
	rewritten, err := os.ReadFile(messageFile)
	if err != nil {
		return "", fmt.Errorf("read the commit message the hooks left: %w", err)
	}
	return string(rewritten), nil
}

// hooksDir answers the directory the repository's hooks are in.
func hooksDir(env Env) (string, error) {
	// git config alone among gitexec's calls does not override core.hooksPath, so it alone reads the repository's value.
	out, err := gitexec.RunWithEnv([]string{"config", "--type=path", "--get", "core.hooksPath"}, env.Worktree, nil)
	if exitedWith(err, 1) {
		return filepath.Join(env.CodeStore, "hooks"), nil
	}
	if err != nil {
		return "", fmt.Errorf("read core.hooksPath: %w", err)
	}
	dir := strings.TrimSuffix(out, "\n")
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(env.Worktree, dir)
	}
	return dir, nil
}

// cleanupMessage applies git's whitespace cleanup to a commit message:
// it drops trailing whitespace, leading and trailing blank lines and repeated blank lines.
func cleanupMessage(message string) string {
	var cleaned strings.Builder
	blank := false
	for line := range strings.SplitSeq(message, "\n") {
		line = strings.TrimRight(line, " \t\r")
		if line == "" {
			blank = true
			continue
		}
		if blank && cleaned.Len() > 0 {
			cleaned.WriteByte('\n')
		}
		blank = false
		cleaned.WriteString(line)
		cleaned.WriteByte('\n')
	}
	return cleaned.String()
}

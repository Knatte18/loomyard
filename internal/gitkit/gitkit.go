// gitkit.go holds the helpers that start git for a test, and the config keys of a fixture repository.

package gitkit

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// FixtureGitEnv is the environment variable that marks a git process as fixture setup, not code under test.
// A marked child carries the value "1".
const FixtureGitEnv = "LYM_FIXTURE_GIT"

// fixtureGitEnviron returns the process environment with the fixture marker appended.
func fixtureGitEnviron() []string {
	return append(os.Environ(), FixtureGitEnv+"=1")
}

// GitStatusPorcelain returns `git status --porcelain`'s raw output for repoPath and calls tb.Fatalf on failure.
// Non-empty output means the worktree has uncommitted changes: staged, unstaged, or untracked.
func GitStatusPorcelain(tb testing.TB, repoPath string) string {
	tb.Helper()

	cmd := exec.Command("git", "status", "--porcelain")
	cmd.Dir = repoPath
	cmd.Env = fixtureGitEnviron()
	out, err := cmd.Output()
	if err != nil {
		tb.Fatalf("git status --porcelain in %s: %v", repoPath, err)
	}
	return string(out)
}

// MustRun runs a command in dir, calling tb.Fatalf on failure.
func MustRun(tb testing.TB, dir string, args ...string) {
	tb.Helper()

	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = fixtureGitEnviron()

	if output, err := cmd.CombinedOutput(); err != nil {
		tb.Fatalf("command failed: %v; output: %s", err, output)
	}
}

// Git runs `git <args>` in dir and returns its trimmed stdout, calling tb.Fatalf on a spawn error or non-zero exit.
// The query helpers spawn git only through Git and gitExit.
func Git(tb testing.TB, dir string, args ...string) string {
	tb.Helper()

	out, code, err := gitExit(dir, args...)
	if err != nil {
		tb.Fatalf("git %s in %s: %v", strings.Join(args, " "), dir, err)
	}
	if code != 0 {
		tb.Fatalf("git %s in %s: exit %d; output: %s", strings.Join(args, " "), dir, code, out)
	}
	return strings.TrimSpace(out)
}

// AllowHTTPTransport lets every git command in the repository holding dir use the http transport.
// With it, an origin of that repository at a refused loopback http port
// makes git report the refused connection rather than the refused transport.
// The key lands in the repository's shared config, so it reaches every worktree of that repository.
func AllowHTTPTransport(tb testing.TB, dir string) {
	tb.Helper()
	Git(tb, dir, "config", "protocol.http.allow", "always")
}

// gitExit runs `git <args>` in dir and returns its stdout and exit code.
// A non-zero exit is reported through the code, not err; err is set only when git could not be run.
func gitExit(dir string, args ...string) (stdout string, code int, err error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = fixtureGitEnviron()
	out, runErr := cmd.Output()
	if runErr == nil {
		return string(out), 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		return string(out) + string(exitErr.Stderr), exitErr.ExitCode(), nil
	}
	return "", -1, runErr
}

// GitWithEnv runs `git <args>` in dir with env laid over the process environment, and returns its stdout and exit code.
// An env entry NAME=value sets the variable, and a bare NAME removes it.
// A non-zero exit is reported through the code; it calls tb.Fatalf only when git could not be run.
func GitWithEnv(tb testing.TB, dir string, env []string, args ...string) (stdout string, code int) {
	tb.Helper()

	environ := fixtureGitEnviron()
	for _, entry := range env {
		name, _, set := strings.Cut(entry, "=")
		environ = slices.DeleteFunc(environ, func(existing string) bool { return strings.HasPrefix(existing, name+"=") })
		if set {
			environ = append(environ, entry)
		}
	}
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = environ
	out, err := cmd.Output()
	var exitErr *exec.ExitError
	switch {
	case errors.As(err, &exitErr):
		return string(out), exitErr.ExitCode()
	case err != nil:
		tb.Fatalf("git %s in %s: %v", strings.Join(args, " "), dir, err)
	}
	return string(out), 0
}

// CommitOnBare commits content at rel on the existing branch of the bare repository bare.
// It stands for another machine that pushed to the same remote.
// No hook of bare runs.
// It returns the branch's new tip and calls tb.Fatalf on failure.
func CommitOnBare(tb testing.TB, bare, branch, rel, content, message string) string {
	tb.Helper()

	message += "\n"
	stream := fmt.Sprintf("commit refs/heads/%s\nmark :1\ncommitter Test <test@test.com> now\ndata %d\n%s"+
		"from refs/heads/%s^0\nM 100644 inline %s\ndata %d\n%s\nget-mark :1\n",
		branch, len(message), message, branch, filepath.ToSlash(rel), len(content), content)
	// An unpack limit of zero keeps the new objects packed, so fast-import starts no second git process.
	cmd := exec.Command("git", "-c", "fastimport.unpackLimit=0", "fast-import", "--quiet", "--date-format=now")
	cmd.Dir = bare
	cmd.Env = fixtureGitEnviron()
	cmd.Stdin = strings.NewReader(stream)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		tb.Fatalf("git fast-import on %s of %s: %v; output: %s", branch, bare, err, stderr.String())
	}
	return strings.TrimSpace(string(out))
}

// gitConfigFileName is the name of a repository's config file inside its git directory.
const gitConfigFileName = "config"

// fixtureQuietConfig keeps git from starting fsmonitor, auto-maintenance or auto-gc in a fixture repository.
const fixtureQuietConfig = "[core]\n" +
	"\tfsmonitor = false\n" +
	"[maintenance]\n" +
	"\tauto = false\n" +
	"[gc]\n" +
	"\tauto = 0\n"

// fixtureIdentityConfig gives a fixture repository with a work tree a commit identity of its own.
const fixtureIdentityConfig = "[user]\n" +
	"\tname = Test\n" +
	"\temail = test@test.com\n"

// WriteFixtureGitConfig appends the fixture keys to the config file in gitDir, the git directory of a new repository.
// Every repository gets core.fsmonitor=false, maintenance.auto=false and gc.auto=0.
// Those keys keep git from starting background work in it.
// A non-bare repository also gets user.name and user.email.
// A commit there therefore needs no identity from another config layer.
// It starts no git process.
func WriteFixtureGitConfig(gitDir string, bare bool) error {
	content := fixtureQuietConfig
	if !bare {
		content = fixtureIdentityConfig + content
	}

	path := filepath.Join(gitDir, gitConfigFileName)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return fmt.Errorf("open git config: %w", err)
	}
	if _, err := f.WriteString(content); err != nil {
		f.Close()
		return fmt.Errorf("append fixture keys to %s: %w", path, err)
	}
	return f.Close()
}

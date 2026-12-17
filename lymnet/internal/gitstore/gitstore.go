// Package gitstore is the module's one way to run git, on the farm's store of tree objects.
// It reaches no remote: the store takes its objects from the farm's own connection.
package gitstore

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/Knatte18/lymnet/spawn"
)

// Run runs git with args in the store at dir, feeding it stdin when that is not nil, and returns its stdout.
// The first of args is the subcommand.
// No inherited git variable, operator config, hook or prompt reaches the run.
// A failure returns an error that names the subcommand and carries git's stderr.
func Run(ctx context.Context, dir string, stdin io.Reader, args ...string) (string, error) {
	return run(ctx, dir, stdin, nil, args...)
}

// run is Run with the entries of extraEnv added to git's environment.
func run(ctx context.Context, dir string, stdin io.Reader, extraEnv []string, args ...string) (string, error) {
	gitArgs := append([]string{"-C", dir, "-c", "core.hooksPath=" + os.DevNull}, args...)
	cmd := spawn.Command(ctx, "git", gitArgs...)
	cmd.Env = environ(os.Environ(), extraEnv...)
	cmd.Stdin = stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := spawn.Run(cmd, "git "+args[0]); err != nil {
		return "", fmt.Errorf("gitstore: git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// environ returns the environment of a git run.
// It holds inherited without its git variables, then the variables that keep config and prompts out, then extra.
// A kept GIT_DIR or GIT_INDEX_FILE would move the run to another repository.
func environ(inherited []string, extra ...string) []string {
	kept := slices.DeleteFunc(slices.Clone(inherited), func(entry string) bool { return strings.HasPrefix(entry, "GIT_") })
	kept = append(kept, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_TERMINAL_PROMPT=0")
	return append(kept, extra...)
}

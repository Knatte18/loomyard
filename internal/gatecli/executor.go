// `executor.go` declares the `executor` interface and its local implementation, `localExecutor`.

package gatecli

import (
	"context"
	"io"
)

// executor runs one attempt of one tier run inside slots already held.
type executor interface {
	// attempt runs run in ctx with env, and the `tierResult` it returns reports a stray file as a failure.
	// before is the worktree's untracked, non-ignored files from before the tier's first attempt.
	// listed says that listing could be taken.
	attempt(ctx context.Context, out io.Writer, run tierRun, env []string, request testRequest, before map[string]bool, listed bool) tierResult
}

// localExecutor runs an attempt on this machine, in the call's own process tree.
type localExecutor struct{}

func (localExecutor) attempt(ctx context.Context, out io.Writer, run tierRun, env []string, request testRequest, before map[string]bool, listed bool) tierResult {
	return runTierChecked(ctx, out, run, env, request, before, listed)
}

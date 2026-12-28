// token.go resolves the GitHub token from the environment, the on-disk cache or `gh auth token`, without blocking.
// Resolution quickly yields a token or a typed error, never a prompt and never `gh auth login`.

package githubclient

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/proc"
)

// tokenSource identifies which resolution step produced a token.
type tokenSource int

const (
	// sourceUnknown is the zero value, never the source of a successful resolution.
	sourceUnknown tokenSource = iota
	// sourceGHTokenEnv means the token came from the GH_TOKEN environment variable.
	sourceGHTokenEnv
	// sourceGitHubTokenEnv means the token came from the GITHUB_TOKEN environment variable.
	sourceGitHubTokenEnv
	// sourceCache means the token was read from the on-disk credential cache.
	sourceCache
	// sourceGHCLI means the token was freshly resolved via the `gh auth token` shell-out.
	sourceGHCLI
)

// isEnvSource reports whether s is environment-sourced.
func (s tokenSource) isEnvSource() bool {
	return s == sourceGHTokenEnv || s == sourceGitHubTokenEnv
}

// envName returns the name of the environment variable an environment-sourced s came from.
func (s tokenSource) envName() string {
	switch s {
	case sourceGHTokenEnv:
		return "GH_TOKEN"
	case sourceGitHubTokenEnv:
		return "GITHUB_TOKEN"
	default:
		panic(fmt.Sprintf("githubclient: envName called on non-env tokenSource %d", s))
	}
}

// ghAuthTokenTimeout bounds the run of `gh auth token`.
// The read of its output may go on for a fifth of that time after the program ends.
var ghAuthTokenTimeout = 5 * time.Second

// runGHAuthToken is the seam through which `gh auth token` runs.
var runGHAuthToken = realRunGHAuthToken

// realRunGHAuthToken runs `gh auth token` and returns the trimmed token.
// It never invokes `gh auth login`.
func realRunGHAuthToken(ctx context.Context) (string, error) {
	cmd := exec.CommandContext(ctx, "gh", "auth", "token")

	proc.HideWindow(cmd)
	// The kill at the deadline reaches gh alone, and a program gh started may go on holding the output.
	cmd.WaitDelay = ghAuthTokenTimeout / 5

	out, err := cmd.Output()
	// ErrWaitDelay means gh exited 0 and only a program it left behind still held the output.
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return "", fmt.Errorf("gh auth token: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// ErrTokenRejected is wrapped into the error returned when GitHub answers 401 to a GH_TOKEN or GITHUB_TOKEN value.
// Replaying the request cannot change that outcome.
// The error reaches the caller inside a *url.Error, so a caller that classifies transient failures checks for it first.
var ErrTokenRejected = errors.New("githubclient: GitHub rejected the token")

// ErrTokenUnresolvable is returned when no credential source produced a usable token.
var ErrTokenUnresolvable = errors.New("githubclient: no GitHub token available (set GH_TOKEN or GITHUB_TOKEN, or run `gh auth login`)")

// CheckToken reports whether a GitHub token resolves for this process from the sources a client's requests use.
// It may run `gh auth token` for a bounded time and write the token cache.
// It returns ErrTokenUnresolvable when no source yields a token.
func CheckToken() error {
	_, _, err := resolveToken()
	return err
}

// resolveToken returns a token and its source.
// The first of these to hold a token wins: GH_TOKEN, GITHUB_TOKEN, the on-disk cache and `gh auth token`.
// It blocks for a bounded time at most and never invokes `gh auth login`.
func resolveToken() (string, tokenSource, error) {
	if tok := strings.TrimSpace(os.Getenv("GH_TOKEN")); tok != "" {
		return tok, sourceGHTokenEnv, nil
	}
	if tok := strings.TrimSpace(os.Getenv("GITHUB_TOKEN")); tok != "" {
		return tok, sourceGitHubTokenEnv, nil
	}

	if tok, ok := readCachedToken(); ok {
		return tok, sourceCache, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), ghAuthTokenTimeout)
	defer cancel()

	tok, err := runGHAuthToken(ctx)
	if err != nil || tok == "" {
		return "", sourceUnknown, ErrTokenUnresolvable
	}

	writeCachedToken(tok)

	return tok, sourceGHCLI, nil
}

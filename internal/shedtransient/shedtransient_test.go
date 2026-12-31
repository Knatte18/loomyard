// shedtransient_test.go tests the transient class and mark an error gets, and the spawn-refusal window.

package shedtransient

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/google/go-github/v75/github"
)

// ghError returns a GitHub API error response with the HTTP status code status.
func ghError(status int) error {
	return &github.ErrorResponse{Response: &http.Response{StatusCode: status}}
}

func TestClassAndMark(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	noRefusal := func() (time.Time, bool) { return time.Time{}, false }
	refusedAgo := func(age time.Duration) func() (time.Time, bool) {
		return func() (time.Time, bool) { return now.Add(-age), true }
	}
	notStarted := fmt.Errorf("outer: %w", fmt.Errorf("inner: %w", shuttleengine.ErrNotStarted))
	transport := fmt.Errorf("publish: %w", &gitexec.GitError{
		Args:     []string{"-c", "push.autoSetupRemote=true", "push"},
		ExitCode: 128,
		Stderr:   "fatal: unable to access: Could not resolve host: github.com",
	})
	rejected := &gitexec.GitError{
		Args:     []string{"push"},
		ExitCode: 1,
		Stderr:   "! [rejected] main -> main (non-fast-forward)",
	}
	marked := shedengine.MarkTransient(shedengine.TransientGitHubAPI, fmt.Errorf("x: %w", shuttleengine.ErrNotStarted))
	plain := errors.New("boom")
	refused := fmt.Errorf("read task patch: %w", &os.PathError{Op: "fork/exec", Path: "/usr/bin/git", Err: syscall.EAGAIN})
	died := fmt.Errorf("seats: shuttle run outcome died: %w", shuttleengine.ErrAgentDied)
	diedOnAPIError := fmt.Errorf("seats: shuttle run outcome died: %w", fmt.Errorf("%w (%w: overloaded)", shuttleengine.ErrAgentDied, shuttleengine.ErrAgentDiedOnAPIError))
	strandLost := fmt.Errorf("gate re-prompt: %w", shuttleengine.ErrStrandGone)
	claimRefused := fmt.Errorf("battencli: claim the board entry: %w", boardengine.ErrClaimPushRefused)
	claimUnreachable := fmt.Errorf("battencli: claim the board entry: %w", boardengine.ErrOwnerOriginUnreachable)
	pushDeferred := fmt.Errorf("loomshed: Dependency-Await: clear the plan-ahead mark: %w", fmt.Errorf("%w: run `lym board sync`, then re-run the verb", boardengine.ErrPushDeferred))

	tests := []struct {
		name string
		err  error
		want shedengine.TransientClass
		// lastRefusal gives the last refused spawn; nil means none was refused.
		lastRefusal func() (time.Time, bool)
	}{
		{name: "not started wrapped twice", err: notStarted, want: shedengine.TransientAgentStart},
		{name: "not started on the setup screen is no transient", err: errors.Join(shuttleengine.ErrNotStarted, shuttleengine.ErrSetupScreen)},
		{name: "strand lost", err: strandLost, want: shedengine.TransientStrandLost},
		{name: "board claim push refused", err: claimRefused, want: shedengine.TransientBoardClaim},
		{name: "board claim with origin unreachable is no claim refusal", err: claimUnreachable},
		{name: "board push a held lock deferred", err: pushDeferred, want: shedengine.TransientBoardPush},
		{name: "git transport", err: transport, want: shedengine.TransientGitTransport},
		{name: "rejected push", err: rejected},
		{name: "github 503", err: ghError(http.StatusServiceUnavailable), want: shedengine.TransientGitHubAPI},
		{name: "github 404", err: ghError(http.StatusNotFound)},
		{name: "rate limit", err: &github.RateLimitError{}},
		{name: "existing mark wins", err: marked, want: shedengine.TransientGitHubAPI},
		{name: "plain", err: plain},
		{name: "nil", err: nil},
		{name: "spawn refused for EAGAIN", err: refused, want: shedengine.TransientHostResources},
		{name: "agent died in an API-error stall", err: diedOnAPIError, want: shedengine.TransientAgentAPIError},
		{name: "agent died with no spawn refusal noted", err: died},
		{name: "agent died just after a spawn refusal", err: died, want: shedengine.TransientHostResources, lastRefusal: refusedAgo(0)},
		{name: "agent died just inside the refusal window", err: died, want: shedengine.TransientHostResources, lastRefusal: refusedAgo(2*time.Minute - time.Nanosecond)},
		{name: "agent died at the end of the refusal window", err: died, want: shedengine.TransientHostResources, lastRefusal: refusedAgo(2 * time.Minute)},
		{name: "agent died just past the refusal window", err: died, lastRefusal: refusedAgo(2*time.Minute + time.Nanosecond)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			lastRefusal := tt.lastRefusal
			if lastRefusal == nil {
				lastRefusal = noRefusal
			}
			class := classAt(tt.err, now, lastRefusal)
			if class != tt.want {
				t.Errorf("classAt = %q, want %q", class, tt.want)
			}
			got := markAs(tt.err, class)
			if carried := shedengine.TransientOf(got); carried != tt.want {
				t.Errorf("TransientOf(markAs) = %q, want %q", carried, tt.want)
			}
			if (tt.want == "" || tt.err == marked) && got != tt.err {
				t.Errorf("markAs of a non-transient or already marked error must return it unchanged, got %v", got)
			}
			// The class of a dead agent's error depends on the refusals the whole process has noted.
			if !errors.Is(tt.err, shuttleengine.ErrAgentDied) {
				if exported := Class(tt.err); exported != tt.want {
					t.Errorf("Class = %q, want %q", exported, tt.want)
				}
				remarked := Mark(tt.err)
				if carried := shedengine.TransientOf(remarked); carried != tt.want {
					t.Errorf("TransientOf(Mark) = %q, want %q", carried, tt.want)
				}
				if (tt.want == "" || tt.err == marked) && remarked != tt.err {
					t.Errorf("Mark of a non-transient or already marked error must return it unchanged, got %v", remarked)
				}
			}
		})
	}
}

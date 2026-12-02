// windowtarget_test.go covers the strand-window seam's one answer that needs no multiplexer round trip.
// The answers that read recorded state against a real session's listings are proven by windowtarget_integration_test.go.

package reedengine

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStrandWindowTarget_NilStateIsTheCurrentWindowWithoutARoundTrip(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const session = "worktree"
	e := newTestEngine(t)
	fake := installFakeTmux(t, e)

	got, err := e.tmux.strandWindowTarget(session, nil)

	if err != nil {
		t.Fatalf("strandWindowTarget() error = %v, want nil", err)
	}
	if want := exactSessionWindowTarget(session); got != want {
		t.Errorf("strandWindowTarget() = %q, want %q", got, want)
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Errorf("tmux calls = %v, want none", calls)
	}
}

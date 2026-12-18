// prepush_skip_integration_test.go drives the pusher verb's guard against a real hub pair that is paused.

package loomcli

import (
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestPusherVerbDeps_GuardPushesUncheckedOnAPausedPairWithOriginUnreachable checks a paused pair.
// With the origin unreachable the check logs that it pushes unchecked, and the guard still passes.
// The test runs on the pair hub's template pair, with a pause record written for it.
// It is serial because it sets environment variables.
func TestPusherVerbDeps_GuardPushesUncheckedOnAPausedPairWithOriginUnreachable(t *testing.T) {
	tiergate.Require(t, 1)
	hub := copyHubTemplate(t, pairHubRegistration)
	prime, err := lymcwd.ResolveWorktree(hub.PrimeWorktree())
	if err != nil {
		t.Fatalf("ResolveWorktree(prime) error = %v; want nil", err)
	}
	paused, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree(hubforge.TemplatePairSlug))
	if err != nil {
		t.Fatalf("ResolveWorktree(paused) error = %v; want nil", err)
	}
	geometry, err := hubgeom.PauseGeometry(paused)
	if err != nil {
		t.Fatalf("PauseGeometry(paused) error = %v; want nil", err)
	}
	if _, err := pauserecord.Update(geometry.RecordPath, time.Now(), func(record *pauserecord.Record) error {
		record.Live = append(record.Live, pauserecord.Entry{Scope: "paused", Caller: "EXTERNAL", PausedAt: time.Now()})
		return nil
	}); err != nil {
		t.Fatalf("pause the pair: %v", err)
	}
	t.Setenv("FABRIC_SKIP_GIT", "")
	t.Setenv("FABRIC_SKIP_PUSH", "")
	gitkit.Git(t, paused.WorktreePath(), "remote", "set-url", "origin", "http://127.0.0.1:1/x.git")
	logs := logcapture.Capture(t)
	deps := pusherVerbDeps(prime, runpusher.Target{Location: paused, Slug: hubforge.TemplatePairSlug, Pair: true}, nil)

	if err := deps.Guard(); err != nil {
		t.Fatalf("Guard() = %v; want nil with origin unreachable", err)
	}

	if got := logs.String(); !strings.Contains(got, "pushing unchecked") {
		t.Errorf("log = %q; want the check to have run and pushed unchecked", got)
	}
}

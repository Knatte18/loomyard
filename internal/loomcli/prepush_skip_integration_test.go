// prepush_skip_integration_test.go drives the skip closure newPrePushCheck builds against real hub pairs.

package loomcli

import (
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// pusherPrePushRegistration is the hub of the "." anchor holding the pairs the skip closure's rows read:
// the template pair, a pair at Finalize and a pair that is paused.
// The test writes each pair's status or pause record after its copy.
var pusherPrePushRegistration = &hubforge.Registration{
	Key:  "loomcli-pusher-prepush",
	Base: hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug, "finalizing", "paused"}},
}

// TestNewPrePushCheckSkip asserts the skip closure newPrePushCheck builds reads its inputs as skipsCheck expects.
// Pushes off skip the check, the hub's prime skips it, a paused pair skips it, and a pair at Finalize skips it;
// a pair with no pause and no status does not skip it.
// The pusher's check, from newPusherPrePushCheck, runs on a paused pair,
// and it is the check the pusher verb's guard runs.
//
// It is serial because it sets environment variables.
func TestNewPrePushCheckSkip(t *testing.T) {
	tiergate.Require(t, 1)
	hub := hubforge.CopyRegistered(t, pusherPrePushRegistration)
	prime, err := lymcwd.ResolveWorktree(hub.PrimeWorktree())
	if err != nil {
		t.Fatalf("ResolveWorktree(prime) error = %v; want nil", err)
	}
	pair, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree(hubforge.TemplatePairSlug))
	if err != nil {
		t.Fatalf("ResolveWorktree(pair) error = %v; want nil", err)
	}
	finalizing, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree("finalizing"))
	if err != nil {
		t.Fatalf("ResolveWorktree(finalizing) error = %v; want nil", err)
	}
	writeStatusFile(t, finalizing, `{"current_producer":"`+loomshed.NameFinalize+`","state":"running"}`)
	paused, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree("paused"))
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
	tests := []struct {
		name     string
		skipPush string
		location *lymcwd.Location
		// check builds the check under test; nil is newPrePushCheck.
		check func(*lymcwd.Location, string) prePushCheck
		want  bool
	}{
		{name: "PushesOff", skipPush: "1", location: pair, want: true},
		{name: "Prime", location: prime, want: true},
		{name: "PairWithNoPauseAndNoStatus", location: pair},
		{name: "PairAtFinalize", location: finalizing, want: true},
		{name: "PausedPair", location: paused, want: true},
		{name: "PausedPairOfThePusher", location: paused, check: newPusherPrePushCheck},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("FABRIC_SKIP_GIT", "")
			t.Setenv("FABRIC_SKIP_PUSH", tt.skipPush)
			check := tt.check
			if check == nil {
				check = newPrePushCheck
			}

			got, err := check(tt.location, shedrun.SelfRunID).skip()

			if err != nil || got != tt.want {
				t.Errorf("skip() = %t, %v; want %t, nil", got, err, tt.want)
			}
		})
	}

	// An unreachable origin makes a check that runs log that it pushes unchecked, and a skipped check logs nothing.
	// This row comes last, since the remote it repoints is shared by every pair of the hub.
	t.Run("TheVerbsGuardRunsOnAPausedPair", func(t *testing.T) {
		t.Setenv("FABRIC_SKIP_GIT", "")
		t.Setenv("FABRIC_SKIP_PUSH", "")
		gitkit.Git(t, paused.WorktreePath(), "remote", "set-url", "origin", "http://127.0.0.1:1/x.git")
		logs := logcapture.Capture(t)
		deps := pusherVerbDeps(prime, runpusher.Target{Location: paused, Slug: "paused", Pair: true}, nil)

		if err := deps.Guard(); err != nil {
			t.Fatalf("Guard() = %v; want nil with origin unreachable", err)
		}

		if got := logs.String(); !strings.Contains(got, "pushing unchecked") {
			t.Errorf("log = %q; want the check to have run and pushed unchecked", got)
		}
	})
}

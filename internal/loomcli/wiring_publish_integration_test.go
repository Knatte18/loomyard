// wiring_publish_integration_test.go drives wireLanding over a real hub and pair.
// The landing deps carry what wire loaded from the hub.
// It also drives the other seams wire fills, over one shared hub copy:
// the pusher start, the Describe table, the drift verdict and the Go driver deps.

package loomcli

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/darnengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/samplerengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// TestWireLanding_FillsTheLandingSeamsPerRecipe asserts wireLanding fills the landing deps from what wire loaded.
// The test runs over a real hub and pair.
// Each row hands the landing deps the language skills that wire loaded.
// It also fills the PR-Review session's liveness and registration seams.
// A sampler seed fills the Sampler-Session row's seams: the session, liveness, registration and record watch ones.
// A darn seed leaves them nil.
// Over a task worktree on a detached HEAD, with its detach marker and without, wireLanding still reads the task branch.
// Those rows share one hub copy and run in order, since wire and wireLanding only read the hub;
// each detached row detaches a copy of its own.
func TestWireLanding_FillsTheLandingSeamsPerRecipe(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub := hubforge.CopyHub(t, pairHubShape)
	location, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree(hubforge.TemplatePairSlug))
	if err != nil {
		t.Fatalf("ResolveWorktree error = %v; want nil", err)
	}
	boardDir := fabriclayout.BoardDir(location.HubPath)
	if err := os.MkdirAll(configengine.ConfigDir(boardDir), 0o755); err != nil {
		t.Fatalf("MkdirAll error = %v; want nil", err)
	}
	for module, contents := range map[string]string{
		"language": "skills:\n  - scribe:golang-testing\n",
		"darn":     darnengine.ConfigTemplate(),
		"sampler":  samplerengine.ConfigTemplate(),
	} {
		if err := os.WriteFile(configengine.ConfigFile(boardDir, module), []byte(contents), 0o644); err != nil {
			t.Fatalf("WriteFile(%s.yaml) error = %v; want nil", module, err)
		}
	}

	tests := []struct {
		name    string
		recipe  string
		wantSet bool
	}{
		{name: "a sampler seed fills the session seams", recipe: shedrun.RecipeSampler, wantSet: true},
		{name: "a darn seed leaves them nil", recipe: shedrun.RecipeDarn, wantSet: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &loomCLI{runID: shedrun.SelfRunID, recipe: tt.recipe}
			if err := c.wire(location, location.AnchorPath()); err != nil {
				t.Fatalf("wire() = %v; want nil", err)
			}
			if err := c.wireLanding(); err != nil {
				t.Fatalf("wireLanding() = %v; want nil", err)
			}

			if want := []string{"scribe:golang-testing"}; !slices.Equal(c.env.Landing.LanguageSkills, want) {
				t.Errorf("env.Landing.LanguageSkills = %v; want %v", c.env.Landing.LanguageSkills, want)
			}
			if pr := c.env.Landing.PullRequest; pr.SessionLive == nil || pr.RegisterSession == nil {
				t.Errorf("after wireLanding: PullRequest.SessionLive nil = %v, RegisterSession nil = %v; want both filled", pr.SessionLive == nil, pr.RegisterSession == nil)
			}
			sampler := c.env.Sampler
			set := sampler.Sessions != nil && sampler.SessionLive != nil && sampler.RegisterSession != nil && sampler.Watch != nil
			unset := sampler.Sessions == nil && sampler.SessionLive == nil && sampler.RegisterSession == nil && sampler.Watch == nil
			if tt.wantSet && !set || !tt.wantSet && !unset {
				t.Errorf("after wireLanding of a %s seed: Sessions nil = %v, SessionLive nil = %v, RegisterSession nil = %v, Watch nil = %v; want them set = %v", tt.recipe, sampler.Sessions == nil, sampler.SessionLive == nil, sampler.RegisterSession == nil, sampler.Watch == nil, tt.wantSet)
			}
		})
	}

	for name, marked := range map[string]bool{"a detached pair with its marker": true, "a detached pair with no marker": false} {
		t.Run(name, func(t *testing.T) {
			detached := hubforge.CopyHub(t, pairHubShape)
			pair, err := lymcwd.ResolveWorktree(detached.PairCodeWorktree(hubforge.TemplatePairSlug))
			if err != nil {
				t.Fatalf("ResolveWorktree error = %v; want nil", err)
			}
			branch := gitkit.CurrentBranch(t, pair.WorktreePath())
			gitkit.Git(t, pair.WorktreePath(), "checkout", "-q", "--detach")
			if marked {
				if err := fabricengine.WriteDetachMarker(pair, branch); err != nil {
					t.Fatalf("WriteDetachMarker: %v", err)
				}
			}

			c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeTapestry}
			if err := c.wire(pair, pair.AnchorPath()); err != nil {
				t.Fatalf("wire() = %v; want nil", err)
			}
			if err := c.wireLanding(); err != nil {
				t.Fatalf("wireLanding() = %v; want nil", err)
			}

			if got := c.env.Landing.TaskBranch; got != branch {
				t.Errorf("env.Landing.TaskBranch = %q; want %q", got, branch)
			}
		})
	}
}

// TestWire_SeamsReadTheHubsConfigAndRecords asserts the seams wire fills carry what the hub's config and records hold.
// The steps share one hub copy and run in order, each after the ones whose writes it must not see:
// the pusher start asks for the pair's target, before any step writes;
// the DriftVerdict seam answers no section while no scope record exists, then renders the newest records commit's;
// the Describe table holds the drift_verdict that wire renders from the run's scope record;
// and the Go driver deps carry the configured network wait, the no-history-entry halt flag and the gate.yaml scoper.
// The Describe step writes the same full scope the records commit holds, and the config files are written last.
func TestWire_SeamsReadTheHubsConfigAndRecords(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub := hubforge.CopyHub(t, pairHubShape)
	location, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree(hubforge.TemplatePairSlug))
	if err != nil {
		t.Fatalf("ResolveWorktree error = %v; want nil", err)
	}

	t.Run("StartPusherAsksForThePairsPusher", func(t *testing.T) {
		var started []string
		c := &loomCLI{runID: shedrun.SelfRunID, pusherStart: func(target runpusher.Target) (bool, error) {
			if !target.Pair {
				t.Errorf("target.Pair = false; want a pair's target")
			}
			started = append(started, target.Location.WorktreeName+"/"+target.Slug)
			return false, nil
		}}
		if err := c.wire(location, location.AnchorPath()); err != nil {
			t.Fatalf("wire() = %v; want nil", err)
		}

		c.startPusher()

		if want := []string{"pair/pair"}; !slices.Equal(started, want) {
			t.Errorf("pushers asked for = %q; want %q", started, want)
		}
	})

	t.Run("DriftVerdictRendersTheScopeRecord", func(t *testing.T) {
		deps := landingDeps(location, shedrun.RecipeTapestry, websterengine.Geometry{}, "task", "main",
			true, modelspec.Registry{}, &shuttleengine.Runner{}, landingshed.Config{}, "", nil, nil, nil, planVerifySource(location), parentLockDeps(location, shedrun.SelfRunID, "", ""))

		if got, err := deps.DriftVerdict(); err != nil || got != "" {
			t.Fatalf("DriftVerdict() with no scope record = %q, %v; want an empty section and nil", got, err)
		}

		records := driftRecordsDeps(location)
		records.CommitWithTrailers = func(relPaths []string, trailers []fabriclayout.Trailer) error {
			_, _, err := fabricengine.CommitAnchoredPathsWithTrailers(fabricengine.NewMutations(location.HubPath), location, relPaths, "seed the drift records", trailers, fabricengine.SyncOptions{})
			return err
		}
		err := driftengine.WriteRecords(records, func(scope *driftengine.ScopeRecord, _ *driftengine.JudgedRecord) error {
			scope.Scope = driftengine.ScopeFull
			return nil
		})
		if err != nil {
			t.Fatalf("WriteRecords() error = %v; want nil", err)
		}
		const want = "## Regression check\n\n- Scope: full.\n- Check: not run."
		if got, err := deps.DriftVerdict(); err != nil || got != want {
			t.Errorf("DriftVerdict() with a records commit = %q, %v; want %q, nil", got, err, want)
		}
	})

	t.Run("DescribeTableCarriesTheDriftVerdict", func(t *testing.T) {
		stencilkit.SeedInto(t, fabriclayout.StencilsDir(location.HubPath))
		err := driftengine.UpdateScope(driftengine.NewPaths(location.AnchorPath()), func(driftengine.ScopeRecord, bool) (driftengine.ScopeRecord, error) {
			return driftengine.ScopeRecord{Scope: driftengine.ScopeFull}, nil
		})
		if err != nil {
			t.Fatalf("UpdateScope() error = %v; want nil", err)
		}

		c := &loomCLI{runID: shedrun.SelfRunID}
		if err := c.wire(location, location.AnchorPath()); err != nil {
			t.Fatalf("wire() = %v; want nil", err)
		}
		table, err := c.env.DescribeTable()
		if err != nil {
			t.Fatalf("DescribeTable() error = %v; want nil", err)
		}

		const want = "## Regression check\n\n- Scope: full.\n- Check: not run."
		if got := table.Values["drift_verdict"]; got != want {
			t.Errorf("DescribeTable() drift_verdict = %q; want %q", got, want)
		}
	})

	t.Run("GoDriverDepsCarryTheConfiguredNetworkWait", func(t *testing.T) {
		writeConfigFile(t, configengine.ConfigFile(hub.BoardDir(), "fabric"),
			strings.Replace(fabricengine.ConfigTemplate(), "push_ceiling_s: 300", "push_ceiling_s: 77", 1))
		writeHubGateConfig(t, hub.Path, strings.Replace(gateConfigWithTwoTiers(), "scoper: none", "scoper: python", 1))
		c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeTapestry}
		if err := c.wire(location, location.AnchorPath()); err != nil {
			t.Fatalf("wire() = %v; want nil", err)
		}
		if c.env.HubLanguage != "python" {
			t.Errorf("wire() Env.HubLanguage = %q; want %q, the hub's gate.yaml scoper", c.env.HubLanguage, "python")
		}

		deps, err := c.goDriverDepsFor(func() error { return nil })

		if err != nil {
			t.Fatalf("goDriverDepsFor() = %v; want nil", err)
		}
		if want := shedrun.DriveWaitRecord(location, shedrun.SelfRunID); deps.NetworkWaitCeiling != 77*time.Second || deps.WaitRecordPath != want {
			t.Errorf("ceiling = %s, wait record = %q; want 1m17s and %q", deps.NetworkWaitCeiling, deps.WaitRecordPath, want)
		}
		if !deps.PreconditionHaltsLeaveNoEntry {
			t.Error("PreconditionHaltsLeaveNoEntry = false; want true, since loom's shed restores before any row")
		}
	})
}

// wiring_test.go drives wire directly against a hand-built *lymcwd.Location over a temporary directory.
// The directory is seeded with loom.yaml, the one config load that does not tolerate absence.
// Every other config load wire performs falls back to its embedded template on the same _lym/ directory.
// Seeding loom.yaml alone therefore drives the whole hub-only wire without touching a real hub.

package loomcli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/samplerengine"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/testkit/envkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// TestWire_MissingHubLandingConfigNamesWayForward asserts that wire fails on a hub without the hub-wide landing config,
// and that the error ends in the way forward.
func TestWire_MissingHubLandingConfigNamesWayForward(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	loc := hubLocation(t, "pair", ".")
	landingPath := filepath.Join(fabriclayout.BoardDir(loc.HubPath), "_lym", "config", "landing.yaml")
	if err := os.Remove(landingPath); err != nil {
		t.Fatalf("Remove(%q) = %v; want nil", landingPath, err)
	}

	err := (&loomCLI{runID: shedrun.SelfRunID}).wire(loc, loc.AnchorPath())
	if err == nil {
		t.Fatal("wire() over a hub with no landing.yaml = nil; want a refusal")
	}
	if !strings.HasSuffix(err.Error(), hubConfigWayForward) {
		t.Errorf("wire() error = %q; want it to end with %q", err.Error(), hubConfigWayForward)
	}
}

// TestWire_BatchProfileFaults pins where a bad batch profile choice is refused, and what the refusal names.
// A fault in what wire resolves refuses wire, and any other fails the batcher check wire tells Preflight.
func TestWire_BatchProfileFaults(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	weaverNaming := func(profile string) string {
		return strings.Replace(weaverengine.ConfigTemplate(), "batch_profile: dag", "batch_profile: "+profile, 1)
	}
	tests := []struct {
		name string
		// configs holds the hub's config files by module, written to the Bolt checkout before wire.
		// The fixture's worktree is the hub's prime, which reads no worktree file of its own.
		configs map[string]string
		// afterWire holds the config files rewritten between wire and the Preflight check.
		afterWire        map[string]string
		wantWireErr      []string
		wantPreflightErr []string
	}{
		{
			name:             "RetiredActiveKeyFailsPreflightWithItsOwnWayForward",
			configs:          map[string]string{"batcher": "active: wide\n"},
			wantPreflightErr: []string{"batcher.active", `"lym config reconcile --layer default --apply" from the hub's prime worktree, which removes a key the template lacks`},
		},
		{
			name:        "UnloadableWeaverConfigRefusesWire",
			configs:     map[string]string{"weaver": "ladder: [\n"},
			wantWireErr: []string{"; way forward: fix weaver.yaml with `lym config weaver`"},
		},
		{
			name:             "UnknownWeaverProfileFailsPreflight",
			configs:          map[string]string{"weaver": weaverNaming("nope")},
			wantPreflightErr: []string{`weaver.batch_profile "nope"`},
		},
		{
			name: "WeaverProfileRemovedAfterWireFailsPreflight",
			configs: map[string]string{
				"batcher": "profiles:\n  mine:\n    batchifier: identity\n",
				"weaver":  weaverNaming("mine"),
			},
			afterWire:        map[string]string{"batcher": "profiles: {}\n"},
			wantPreflightErr: []string{`weaver.batch_profile "mine"`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			loc := hubLocation(t, "pair", ".")
			write := func(configs map[string]string) {
				for module, content := range configs {
					path := configengine.ConfigFile(fabriclayout.BoardDir(loc.HubPath), module)
					if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
						t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
					}
				}
			}
			write(tt.configs)

			c := &loomCLI{runID: shedrun.SelfRunID}
			err := c.wire(loc, loc.AnchorPath())
			if len(tt.wantWireErr) > 0 {
				if err == nil {
					t.Fatal("wire() = nil; want a refusal")
				}
				for _, want := range tt.wantWireErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("wire() error = %q; want it to contain %q", err.Error(), want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("wire() = %v; want nil", err)
			}
			write(tt.afterWire)
			preflightErr := c.env.PreflightBatcher()
			for _, want := range tt.wantPreflightErr {
				if preflightErr == nil || !strings.Contains(preflightErr.Error(), want) {
					t.Errorf("c.env.PreflightBatcher() = %v; want an error containing %q", preflightErr, want)
				}
			}
		})
	}
}

// TestWire_DefaultConfig drives wire once over the default config and asserts the assembled receiver.
// The steps read the one wired receiver and run in order.
// The late steps write a status file and a gate.yaml, and the last one rewrites fabric.yaml;
// no earlier step reads what they write.
func TestWire_DefaultConfig(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	loc := hubLocation(t, "pair", ".")
	cwd := loc.AnchorPath()

	c := &loomCLI{runID: shedrun.SelfRunID}
	if err := c.wire(loc, cwd); err != nil {
		t.Fatalf("wire() = %v; want nil", err)
	}

	// Each path field of shedrecipe.Env and shedbuild.ShedPaths equals its accessor's output for the same location.
	// StatusPath and StatusLockPath appear on both c.env and c.shedPaths, and shedengine.Shed reads the latter.
	// Both copies are checked against the same accessor, so a drift between them fails the test.
	// c.env.Cwd is the Preflight row's cwd.
	t.Run("path fields match the accessors", func(t *testing.T) {
		for _, path := range []struct{ field, got, want string }{
			{"shedPaths.StatusPath", c.shedPaths.StatusPath, shedrun.StatusFile(loc, shedrun.SelfRunID)},
			{"shedPaths.LockPath", c.shedPaths.LockPath, shedrun.RunLock(loc, shedrun.SelfRunID)},
			{"shedPaths.StatusLockPath", c.shedPaths.StatusLockPath, shedrun.StatusLock(loc, shedrun.SelfRunID)},
			{"env.AnchorPath", c.env.AnchorPath, loc.AnchorPath()},
			{"env.WorktreeRoot", c.env.WorktreeRoot, loc.WorktreePath()},
			{"env.DecisionRecordPath", c.env.DecisionRecordPath, loomengine.DiscussionDecisionRecord(loc)},
			{"env.SupportLogPath", c.env.SupportLogPath, loomengine.DiscussionSupportLog(loc)},
			{"env.RelevantPath", c.env.RelevantPath, loomengine.DiscussionRelevant(loc)},
			{"env.StatusPath", c.env.StatusPath, shedrun.StatusFile(loc, shedrun.SelfRunID)},
			{"env.StatusLockPath", c.env.StatusLockPath, shedrun.StatusLock(loc, shedrun.SelfRunID)},
			{"env.Cwd", c.env.Cwd, cwd},
			{"env.DescriptionPath", c.env.DescriptionPath, summaryparser.Path(loomengine.LandingDir(loc))},
			{"env.StencilsDir", c.env.StencilsDir, fabriclayout.StencilsDir(loc.HubPath)},
			{"env.RunRoot", c.env.RunRoot, loomengine.LoomReviewsDir(loc)},
		} {
			if path.got != path.want {
				t.Errorf("c.%s = %q; want %q", path.field, path.got, path.want)
			}
		}
	})

	// These seams sit outside the env, or may legally stay nil in it, so the env's nil-seam walk misses them.
	t.Run("seams beside the env are filled", func(t *testing.T) {
		if c.shedPaths.CommitStatus == nil {
			t.Error("c.shedPaths.CommitStatus = nil; want a non-nil seam")
		}
		if c.env.Now == nil {
			t.Error("c.env.Now = nil; want a non-nil clock")
		}
		// The parent branch reader's result needs a git repository, so only its presence is checked here.
		if c.runDeps.ParentBranch == nil || c.env.WeaverDeps.ParentBranch == nil {
			t.Errorf("runDeps.ParentBranch nil = %v, env.WeaverDeps.ParentBranch nil = %v; want the origin-record reader in both", c.runDeps.ParentBranch == nil, c.env.WeaverDeps.ParentBranch == nil)
		}
		if c.env.Shuttle != c.runner {
			t.Errorf("c.env.Shuttle = %v; want the same *shuttleengine.Runner value as c.runner = %v", c.env.Shuttle, c.runner)
		}
	})

	t.Run("a tapestry seed tells Preflight the batcher load and no stencils check", func(t *testing.T) {
		if c.env.PreflightStencils != nil {
			t.Error("c.env.PreflightStencils is set; want nil for a recipe with no Darn-Write row")
		}
		if c.env.PreflightBatcher == nil {
			t.Fatal("c.env.PreflightBatcher = nil; want the batcher.yaml load for a recipe with an Implementer row")
		}
		if err := c.env.PreflightBatcher(); err != nil {
			t.Errorf("c.env.PreflightBatcher() = %v; want nil over the default config", err)
		}
	})

	t.Run("a tapestry seed tells Preflight the drift check", func(t *testing.T) {
		if c.env.PreflightDrift == nil {
			t.Fatal("c.env.PreflightDrift = nil; want the drift config check for a recipe with a Drift-Baseline row")
		}
		// drift.yaml is hub-wide and has no embedded fallback on load, so the default config is seeded from the template.
		configDir := filepath.Join(fabriclayout.BoardDir(loc.HubPath), "_lym", "config")
		if err := os.MkdirAll(configDir, 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v; want nil", configDir, err)
		}
		if err := os.WriteFile(filepath.Join(configDir, "drift.yaml"), []byte(driftengine.ConfigTemplate()), 0o644); err != nil {
			t.Fatalf("WriteFile drift.yaml = %v; want nil", err)
		}
		if err := c.env.PreflightDrift(); err != nil {
			t.Errorf("c.env.PreflightDrift() = %v; want nil over the default config", err)
		}
	})

	t.Run("weaver deps are fully populated", func(t *testing.T) {
		deps := c.runDeps
		if deps.Runner != c.runner {
			t.Errorf("runDeps.Runner = %v; want the constructed shuttle runner %v", deps.Runner, c.runner)
		}
		if deps.Fixer == nil {
			t.Error("runDeps.Fixer = nil; want the verify fixer over the runner")
		}
		if deps.Reed == nil {
			t.Error("runDeps.Reed = nil; want the constructed reed engine")
		}
		if deps.Geom.RunDir == "" {
			t.Error("runDeps.Geom.RunDir = \"\"; want the told weaver geometry")
		}
		if deps.CommitRecords == nil || deps.RecordsHead == nil {
			t.Errorf("runDeps.CommitRecords nil = %v, RecordsHead nil = %v; want both set", deps.CommitRecords == nil, deps.RecordsHead == nil)
		}
		if deps.Deliver == nil || deps.DriftAmendments == nil {
			t.Errorf("runDeps.Deliver nil = %v, DriftAmendments nil = %v; want both set", deps.Deliver == nil, deps.DriftAmendments == nil)
		}

		// The same value must also sit verbatim in c.env.WeaverDeps.
		// A func field cannot be compared, so the reader is checked for presence, then cleared from the copies compared.
		envGeom, runGeom := c.env.WeaverDeps.Geom, deps.Geom
		if envGeom.GateConfig == nil || runGeom.GateConfig == nil {
			t.Error("a weaver geometry carries no GateConfig reader; want hubgeom.WeaverGeometry's")
		}
		envGeom.GateConfig, runGeom.GateConfig = nil, nil
		if !reflect.DeepEqual(envGeom, runGeom) {
			t.Error("c.env.WeaverDeps is not the same value stored in c.runDeps")
		}
	})

	// c.registry, c.runner and c.landingCfg are the three fields run.go passes to landingDeps.
	// c.landingCfg is compared with reflect.DeepEqual.
	// landingshed.Config holds a DeployBranches []string field, which makes it non-comparable with !=.
	t.Run("landing seam fields are populated", func(t *testing.T) {
		if c.registry == nil {
			t.Error("c.registry = nil; want the resolved model-spec registry")
		}
		if c.runner == nil {
			t.Error("c.runner = nil; want the constructed shuttle runner")
		}

		dirs := fabricengine.ConfigDirs(loc)
		want, err := landingshed.LoadConfig(dirs, "landing")
		if err != nil {
			t.Fatalf("landingshed.LoadConfig(%+v, \"landing\") = %v; want nil", dirs, err)
		}
		if !reflect.DeepEqual(c.landingCfg, want) {
			t.Errorf("c.landingCfg = %+v; want %+v", c.landingCfg, want)
		}
		terms, err := c.env.DescriptionTerms()
		if err != nil || len(terms) == 0 || len(terms) != len(want.ForbiddenTerms()) {
			t.Errorf("c.env.DescriptionTerms() = %d patterns, %v; want the %d of landing.yaml", len(terms), err, len(want.ForbiddenTerms()))
		}
	})

	// landing is hub-wide: the pair's own landing.yaml, which blanks deploy, never reaches the wired config.
	t.Run("a pair landing.yaml does not reach the wired config", func(t *testing.T) {
		if c.landingCfg.Deploy != hubDeploy {
			t.Errorf("c.landingCfg.Deploy = %q; want the hub file's %q", c.landingCfg.Deploy, hubDeploy)
		}
	})

	t.Run("the runner is told the location's pause geometry", func(t *testing.T) {
		want, err := hubgeom.PauseGeometry(loc)
		if err != nil {
			t.Fatalf("hubgeom.PauseGeometry(loc) = %v; want nil", err)
		}
		if got := c.runner.PauseGeometry(); got != want {
			t.Errorf("c.runner.PauseGeometry() = %+v; want %+v", got, want)
		}
	})

	// The review and fix model lists and the timeout are what loomengine.ResolveReview returns.
	// They are resolved from the loaded config and registry, not copied from the template's literal spec,
	// so a template edit leaves this assertion's meaning intact.
	t.Run("review models match the loaded config", func(t *testing.T) {
		registry, err := modelspec.LoadRegistry(fabricengine.ConfigDirs(loc))
		if err != nil {
			t.Fatalf("modelspec.LoadRegistry(%q) = %v; want nil", loc.AnchorPath(), err)
		}
		want, err := loomengine.ResolveReview(c.cfg, registry)
		if err != nil {
			t.Fatalf("loomengine.ResolveReview(c.cfg, registry) = %v; want nil", err)
		}

		for segment, wantModels := range map[string]burlerengine.RoundModels{
			"Discussion-Review": want.Discussion,
			"Plan-Review":       want.Plan,
			"Code-Review":       want.Code,
		} {
			if got := c.env.Segments[segment].Models; !reflect.DeepEqual(got, wantModels) {
				t.Errorf("c.env.Segments[%q].Models = %+v; want %+v", segment, got, wantModels)
			}
		}
		if c.env.ReviewTimeout != want.Timeout {
			t.Errorf("c.env.ReviewTimeout = %s; want %s", c.env.ReviewTimeout, want.Timeout)
		}
	})

	// A tapestry seed's Plan-Review segment is told the file that holds its keys, arras.yaml;
	// its Discussion-Review segment is told motif.yaml and the other segments loom.yaml.
	t.Run("segment settings name the config file of their keys", func(t *testing.T) {
		for segment, wantFile := range map[string]string{
			"Discussion-Review": "motif.yaml",
			"Plan-Review":       "arras.yaml",
			"Code-Review":       "loom.yaml",
		} {
			if got := c.env.Segments[segment].ConfigFile; got != wantFile {
				t.Errorf("c.env.Segments[%q].ConfigFile = %q; want %q", segment, got, wantFile)
			}
		}
	})

	t.Run("plan table evaluates to the expected shape", func(t *testing.T) {
		table, err := c.env.PlanTable()
		if err != nil {
			t.Fatalf("c.env.PlanTable() = %v; want nil", err)
		}

		if table.Interactive {
			t.Error("table.Interactive = true; want false (autonomous by design)")
		}
		lead := table.Chair()
		if role := seatengine.SeatRole(table.RolePrefix, lead.Name); role != "plan" {
			t.Errorf("lead role = %q; want %q", role, "plan")
		}
		if len(table.Seats) != 1 {
			t.Errorf("table has %d seats; want the lead alone", len(table.Seats))
		}
		if lead.ConfigRole != agentconfig.RolePlan || len(lead.Skills) != 0 {
			t.Errorf("lead config role/skills = %q/%v; want %q and no further skills", lead.ConfigRole, lead.Skills, agentconfig.RolePlan)
		}
		wantTimeout := time.Duration(c.cfg.Plan.TimeoutMin) * time.Minute
		if table.Timeout != wantTimeout {
			t.Errorf("table.Timeout = %s; want %s", table.Timeout, wantTimeout)
		}
		if lead.Model == "" {
			t.Error("lead.Model = \"\"; want non-empty")
		}

		wantOutputs := []string{planparser.PlanOverview(loc.AnchorPath())}
		if !reflect.DeepEqual(lead.Outputs, wantOutputs) {
			t.Errorf("lead.Outputs = %v; want %v", lead.Outputs, wantOutputs)
		}

		prompts, err := seatengine.Prompts(leadPromptGeometry(loc), table)
		if err != nil {
			t.Fatalf("seatengine.Prompts() = %v; want nil", err)
		}
		prompt := prompts[""]
		if !strings.Contains(prompt, "## Your parent") {
			t.Error("lead prompt carries no parent directive; want one")
		}
		if strings.Contains(prompt, "{{") {
			t.Errorf("lead prompt contains an unrendered {{ marker: %q", prompt)
		}
	})

	// The run's plan-ahead record stands unmerged, so the wired Plan-Write lead prompt names the snapshot directory.
	t.Run("plan table names the ahead snapshots", func(t *testing.T) {
		snapshotDir := loomengine.AheadSnapshotDir(loomengine.AheadSnapshotsDir(loc), "dependency")
		if err := os.MkdirAll(snapshotDir, 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v; want nil", snapshotDir, err)
		}
		err := loomshed.UpdatePlanAhead(loomengine.PlanAheadRecordPath(loc), loomengine.PlanAheadRecordLockPath(loc), func(loomshed.PlanAheadRecord, bool) (loomshed.PlanAheadRecord, error) {
			return loomshed.PlanAheadRecord{Verdict: loomshed.AheadVerdictAhead}, nil
		})
		if err != nil {
			t.Fatalf("UpdatePlanAhead() = %v; want nil", err)
		}

		table, err := c.env.PlanTable()
		if err != nil {
			t.Fatalf("c.env.PlanTable() = %v; want nil", err)
		}
		prompts, err := seatengine.Prompts(leadPromptGeometry(loc), table)
		if err != nil {
			t.Fatalf("seatengine.Prompts() = %v; want nil", err)
		}
		if want := "- `" + snapshotDir + "`"; !strings.Contains(prompts[""], want) {
			t.Errorf("lead prompt lacks the snapshot directory bullet %q", want)
		}
	})

	// The wired Env carries the worktree's slug, and its SegmentBounces reads the status file on each call:
	// A status fixture whose history holds Bouncer Stucks reports the count and budget that loomrecipe.Routing computes.
	// An absent status file reports not-in-segment.
	t.Run("bouncer slug and segment bounces", func(t *testing.T) {
		if want := seedSlug(loc.WorktreeName); c.env.Slug != want {
			t.Errorf("c.env.Slug = %q; want %q", c.env.Slug, want)
		}
		if c.env.SegmentBounces == nil {
			t.Fatal("c.env.SegmentBounces = nil; want a wired seam")
		}

		const row = "Plan-Bouncer"
		if _, _, inSegment, err := c.env.SegmentBounces(row); err != nil || inSegment {
			t.Errorf("SegmentBounces(%q) over an absent status file = (inSegment %v, err %v); want not in segment and no error", row, inSegment, err)
		}

		for _, p := range []string{c.env.StatusPath, c.env.StatusLockPath} {
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(p), err)
			}
		}
		if _, _, inSegment, err := c.env.SegmentBounces(row); err != nil || inSegment {
			t.Errorf("SegmentBounces(%q) over a run directory with no status file = (inSegment %v, err %v); want not in segment and no error", row, inSegment, err)
		}

		history := []shedengine.HistoryEntry{
			{Producer: row, Outcome: shedengine.Stuck},
			{Producer: row, Outcome: shedengine.Stuck},
		}
		status := shedengine.Status{CurrentProducer: row, State: shedengine.StateRunning, History: history}
		if err := state.WriteJSON(c.env.StatusPath, c.env.StatusLockPath, status); err != nil {
			t.Fatalf("WriteJSON(status) = %v; want nil", err)
		}

		routing, err := loomrecipe.Routing(c.recipe, loomSegmentBudgets(c.cfg))
		if err != nil {
			t.Fatalf("loomrecipe.Routing(c.recipe, loomSegmentBudgets) = %v; want nil", err)
		}
		projected, err := c.recipeRouting()
		if err != nil {
			t.Fatalf("recipeRouting() = %v; want nil", err)
		}
		wantCount, wantBudget, wantIn := routing.Bounces(row, history)
		if !wantIn || wantCount == 0 {
			t.Fatalf("Routing.Bounces(%q, history) = (%d, %d, %v); want a segment row with a non-zero count", row, wantCount, wantBudget, wantIn)
		}
		if wantBudget != c.cfg.Review.MaxBounces {
			t.Errorf("Routing.Bounces(%q, history) budget = %d; want the configured %d", row, wantBudget, c.cfg.Review.MaxBounces)
		}

		// The landing deps are filled at arm time, after wire(); the Finalize row refuses to build without them.
		c.env.Landing = envkit.LandingDeps(t, t.TempDir())
		shed, err := loomrecipe.New(c.recipe, c.env, c.shedPaths)
		if err != nil {
			t.Fatalf("loomrecipe.New(wired env) = %v; want nil", err)
		}
		projectedBudgets := map[string]int{}
		for _, def := range projected.Producers {
			projectedBudgets[def.Name] = def.MaxBounces
		}
		reviewRows := 0
		for _, def := range shed.Producers {
			if _, isReview := loomSegmentPerches[def.Segment]; !isReview {
				continue
			}
			reviewRows++
			if want := projectedBudgets[def.Name]; def.MaxBounces != want {
				t.Errorf("built Shed row %q MaxBounces = %d; the status path's recipeRouting projects %d; want equal", def.Name, def.MaxBounces, want)
			}
			if def.Name == row && def.MaxBounces != wantBudget {
				t.Errorf("built Shed row %q MaxBounces = %d; SegmentBounces reports budget %d; want equal", row, def.MaxBounces, wantBudget)
			}
		}
		if reviewRows == 0 {
			t.Error("built Shed holds no review-segment row; want every Bouncer segment's rows compared")
		}

		count, budget, inSegment, err := c.env.SegmentBounces(row)
		if err != nil {
			t.Fatalf("SegmentBounces(%q) error = %v; want nil", row, err)
		}
		if count != wantCount || budget != wantBudget || !inSegment {
			t.Errorf("SegmentBounces(%q) = (%d, %d, %v); want (%d, %d, true)", row, count, budget, inSegment, wantCount, wantBudget)
		}
	})

	// A hub that declares tiers but no tier0 refuses every agent's lym gate test call.
	// Preflight therefore stops a run on it first.
	// A hub that declares no tier keeps starting runs.
	t.Run("Preflight is told the gate check, which refuses tiers without tier0", func(t *testing.T) {
		if c.env.PreflightGate == nil {
			t.Fatal("c.env.PreflightGate = nil; want the gate config check")
		}
		writeConfigFile(t, boardConfigFile(loc.HubPath, "gate"), gateslot.ConfigTemplate())
		if err := c.env.PreflightGate(); err != nil {
			t.Errorf("c.env.PreflightGate() = %v; want nil over a hub that declares no tier", err)
		}
		writeConfigFile(t, boardConfigFile(loc.HubPath, "gate"), strings.Replace(gateslot.ConfigTemplate(), "tiers: {}", `tiers:
  tier1: {command: "go test -json {targets} {args}", all_targets: ./..., timeout_min: 60, counter: go-json}`, 1))

		const want = "the hub declares tiers but no tier0"
		if err := c.env.PreflightGate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("c.env.PreflightGate() = %v; want an error containing %q", err, want)
		}
	})

	// The loader reads fabric.yaml on each call, so rewriting it after wire reaches it.
	// Neither this step nor its rows are parallel: they rewrite one file.
	t.Run("the secret patterns of fabric.yaml reach the weaver deps", func(t *testing.T) {
		rows := []struct {
			name        string
			secretPaths string
			wantPattern string
			wantInvalid bool
		}{
			{"AddedPattern", "secret_paths: \"*.key\"\n", "*.key", false},
			{"MalformedPattern", "secret_paths: \"[unclosed\"\n", "", true},
		}
		for _, row := range rows {
			t.Run(row.name, func(t *testing.T) {
				writeConfigFile(t, boardConfigFile(loc.HubPath, "fabric"), "branch_prefix: \"\"\npathspec: _lym\n"+row.secretPaths)
				if c.env.WeaverDeps.SecretPaths == nil {
					t.Fatal("env.WeaverDeps.SecretPaths = nil; want the fabric.yaml loader")
				}

				matcher, err := c.env.WeaverDeps.SecretPaths()

				if row.wantInvalid {
					if !errors.Is(err, configengine.ErrInvalid) {
						t.Fatalf("SecretPaths() error = %v; want errors.Is(err, configengine.ErrInvalid)", err)
					}
					return
				}
				if err != nil {
					t.Fatalf("SecretPaths() error = %v; want nil", err)
				}
				if pattern, matched := matcher.Match("tls/server.key"); !matched || pattern != row.wantPattern {
					t.Errorf("Match(tls/server.key) = (%q, %v); want (%q, true)", pattern, matched, row.wantPattern)
				}
			})
		}
	})
}

// leadPromptGeometry returns the geometry the wired lead prompts render against.
// The fixture hub records no shortname, so the wired parent is empty and the geometry supplies the parent and shortname.
// Every seat's edit directive is its engine's copy, so a seat naming no engine needs a default.
func leadPromptGeometry(loc *lymcwd.Location) seatengine.Geometry {
	return seatengine.Geometry{
		WorktreeRoot:  loc.WorktreePath(),
		AnchorPath:    loc.AnchorPath(),
		StencilsDir:   fabriclayout.StencilsDir(loc.HubPath),
		DefaultEngine: "claude",
		ParentName:    "hub:orch",
		Shortname:     "hub",
		Slug:          "pair",
	}
}

// TestWire_DiscussionTableEvaluatesToExpectedShape evaluates c.env.DiscussionTable() over one wire per row.
// A row pinning the shape asserts the table's settings, the lead's seat,
// and that the lead prompt names the parent and carries no unrendered marker.
// The motif.discussion.interactive value and the motif.discussion.advisors and motif.discussion.lenses keys vary by row.
// The advisors and lenses keys decide the table's seats and whether its lead may fork.
// The template's lens fan authorizes the lead's forks and no advisor's;
// each configured advisor adds a seat named by its entry, and an empty lens key keeps the lead from forking.
func TestWire_DiscussionTableEvaluatesToExpectedShape(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const advisorEntries = `[{name: critic, model: "sonnet[low]"}, {name: skeptic, model: "opus[high]"}]`
	tests := []struct {
		name        string
		interactive bool
		values      map[string]string
		// pinShape asserts the table's settings, lead seat and rendered lead prompt.
		pinShape bool
		// wantSeats is the table's seat names; nil leaves the seats and forks unasserted.
		wantSeats []string
		wantForks bool
	}{
		{name: "AutonomousTemplateLensFanAuthorizesTheLeadsForks", pinShape: true, wantSeats: []string{""}, wantForks: true},
		{name: "Interactive", interactive: true, pinShape: true},
		{name: "AdvisorsAddASeatEachAndTheLeadAloneForks", values: map[string]string{"discussion.advisors": advisorEntries}, wantSeats: []string{"", "critic", "skeptic"}, wantForks: true},
		{name: "EmptyLensKeyKeepsTheLeadFromForking", values: map[string]string{"discussion.lenses": `""`}, wantSeats: []string{""}},
		{name: "AdvisorsWithoutLensesNeverFork", values: map[string]string{"discussion.advisors": advisorEntries, "discussion.lenses": `""`}, wantSeats: []string{"", "critic", "skeptic"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			loc := hubLocation(t, "pair", ".")
			if tt.interactive {
				seedLoomConfig(t, fabriclayout.BoardDir(loc.HubPath), map[string]string{"discussion.interactive": "true"})
			}
			if tt.values != nil {
				seedLoomConfig(t, fabriclayout.BoardDir(loc.HubPath), tt.values)
			}

			c := &loomCLI{runID: shedrun.SelfRunID}
			if err := c.wire(loc, loc.AnchorPath()); err != nil {
				t.Fatalf("wire() = %v; want nil", err)
			}
			table, err := c.env.DiscussionTable()
			if err != nil {
				t.Fatalf("c.env.DiscussionTable() = %v; want nil", err)
			}

			if tt.wantSeats != nil {
				var seatNames []string
				for index, seat := range table.Seats {
					seatNames = append(seatNames, seat.Name)
					if wantFork := index == 0 && tt.wantForks; seat.ForkSubagents != wantFork {
						t.Errorf("seat %q ForkSubagents = %v; want %v", seat.Name, seat.ForkSubagents, wantFork)
					}
				}
				if !slices.Equal(seatNames, tt.wantSeats) {
					t.Errorf("table seats = %q; want %q", seatNames, tt.wantSeats)
				}
			}
			if !tt.pinShape {
				return
			}

			if table.Interactive != tt.interactive {
				t.Errorf("table.Interactive = %v; want %v", table.Interactive, tt.interactive)
			}
			if table.RolePrefix != "discussion" {
				t.Errorf("table.RolePrefix = %q; want %q", table.RolePrefix, "discussion")
			}
			if table.Segment != segmentcolor.Discussion {
				t.Errorf("table.Segment = %q; want %q", table.Segment, segmentcolor.Discussion)
			}
			wantTimeout := time.Duration(c.cfg.Discussion.TimeoutMin) * time.Minute
			if table.Timeout != wantTimeout {
				t.Errorf("table.Timeout = %s; want %s", table.Timeout, wantTimeout)
			}

			chair := table.Chair()
			if chair.ConfigRole != agentconfig.RoleDiscussion || len(chair.Skills) != 0 {
				t.Errorf("chair config role/skills = %q/%v; want %q and no further skills", chair.ConfigRole, chair.Skills, agentconfig.RoleDiscussion)
			}
			wantOutputs := []string{loomengine.DiscussionDecisionRecord(loc), loomengine.DiscussionSupportLog(loc), loomengine.DiscussionRelevant(loc)}
			if !reflect.DeepEqual(chair.Outputs, wantOutputs) {
				t.Errorf("chair.Outputs = %v; want %v", chair.Outputs, wantOutputs)
			}
			if chair.Model == "" {
				t.Error("chair.Model = \"\"; want non-empty")
			}
			if len(table.Seats) != 1 {
				t.Errorf("table has %d seats; want the lead alone under the template's empty advisors", len(table.Seats))
			}

			geometry := leadPromptGeometry(loc)
			prompts, err := seatengine.Prompts(geometry, table)
			if err != nil {
				t.Fatalf("seatengine.Prompts() = %v; want nil", err)
			}
			chairPrompt := prompts[""]
			if !strings.Contains(chairPrompt, "## Your parent") || !strings.Contains(chairPrompt, geometry.ParentName) {
				t.Errorf("chair prompt does not name the parent %q under its parent directive", geometry.ParentName)
			}
			if strings.Contains(chairPrompt, "{{") {
				t.Errorf("chair prompt contains an unrendered {{ marker: %q", chairPrompt)
			}
		})
	}
}

// TestVerbUsesLightweightWiring pins the set of verbs that skip the full engine-stack construction.
// A verb that builds or drives producers needs wire()'s early config refusal,
// or the failure moves from the operator's terminal into a detached driver log.
func TestVerbUsesLightweightWiring(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		verb string
		want bool
	}{
		{"Status", "status", true},
		{"Pause", "pause", true},
		{"ValidateDiscussion", "validate-discussion", true},
		{"ValidatePlan", "validate-plan", true},
		{"LintComments", "lint-comments", true},
		{"LintPattern", "lint-pattern", true},
		{"LintTiers", "lint-tiers", true},
		{"StripNotebooks", "strip-notebooks", true},
		{"InsertCard", "insert-card", true},
		{"RemoveCard", "remove-card", true},
		{"RestoreRenumber", "restore-renumber", true},
		{"RaddlePropose", "raddle-propose", true},
		{"RaddleApprove", "raddle-approve", true},
		{"Run", "run", false},
		{"Start", "start", false},
		{"Step", "step", false},
		{"UnknownVerb", "something-else", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := verbUsesLightweightWiring(tt.verb); got != tt.want {
				t.Errorf("verbUsesLightweightWiring(%q) = %v; want %v", tt.verb, got, tt.want)
			}
		})
	}
}

// TestWireLightweight_FillsThePathsWithoutLoadingAnyConfig guards the lightweight wiring used by pause and status.
// Running the whole of wire() for them let a fault in any module config refuse both.
// That took away the operator's read-out and the emergency brake for a run still in progress.
// The test also proves the four c.env path fields that validate-discussion and validate-plan read are filled.
// They are filled on this same path, so those verbs need not stay on wire()'s full stack.
// The location fixture has no _lym/config directory at all, which is the strongest form of "no config is loaded".
//
//testtiming:keep pins the lightweight wiring filling the status, lock and plan-validation paths and the commit-status seam with no config loaded and no engine built; the covering test runs the wiring without asserting its fields
func TestWireLightweight_FillsThePathsWithoutLoadingAnyConfig(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// This location's anchor has no _lym/config directory at all, so
	// a path that loaded any module config could not succeed here.
	location := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "pair", AnchorRel: "."}

	c := &loomCLI{runID: shedrun.SelfRunID}
	if err := c.wireLightweight(location, location.AnchorPath()); err != nil {
		t.Fatalf("wireLightweight() = %v; want nil", err)
	}

	if c.location != location {
		t.Errorf("location = %v; want the told location", c.location)
	}
	if c.shedPaths.StatusPath != shedrun.StatusFile(location, shedrun.SelfRunID) {
		t.Errorf("StatusPath = %q; want %q", c.shedPaths.StatusPath, shedrun.StatusFile(location, shedrun.SelfRunID))
	}
	if c.shedPaths.StatusLockPath != shedrun.StatusLock(location, shedrun.SelfRunID) {
		t.Errorf("StatusLockPath = %q; want %q", c.shedPaths.StatusLockPath, shedrun.StatusLock(location, shedrun.SelfRunID))
	}
	if c.shedPaths.LockPath != shedrun.RunLock(location, shedrun.SelfRunID) {
		t.Errorf("LockPath = %q; want %q", c.shedPaths.LockPath, shedrun.RunLock(location, shedrun.SelfRunID))
	}
	if c.shedPaths.LockPath == c.shedPaths.StatusLockPath {
		t.Error("LockPath and StatusLockPath name the same file; shedengine.validate rejects that outright")
	}
	// The four fields that validate-discussion and validate-plan read must be filled.
	// They come from the location's own cheap accessors, with no I/O.
	if c.env.AnchorPath != location.AnchorPath() {
		t.Errorf("env.AnchorPath = %q; want %q", c.env.AnchorPath, location.AnchorPath())
	}
	if c.env.WorktreeRoot != location.WorktreePath() {
		t.Errorf("env.WorktreeRoot = %q; want %q", c.env.WorktreeRoot, location.WorktreePath())
	}
	if c.env.DecisionRecordPath != loomengine.DiscussionDecisionRecord(location) {
		t.Errorf("env.DecisionRecordPath = %q; want %q", c.env.DecisionRecordPath, loomengine.DiscussionDecisionRecord(location))
	}
	if c.env.PatternRecordPath != loomengine.DiscussionDecisionRecord(location) {
		t.Errorf("env.PatternRecordPath = %q; want %q", c.env.PatternRecordPath, loomengine.DiscussionDecisionRecord(location))
	}
	if c.env.SupportLogPath != loomengine.DiscussionSupportLog(location) {
		t.Errorf("env.SupportLogPath = %q; want %q", c.env.SupportLogPath, loomengine.DiscussionSupportLog(location))
	}
	if c.env.RelevantPath != loomengine.DiscussionRelevant(location) {
		t.Errorf("env.RelevantPath = %q; want %q", c.env.RelevantPath, loomengine.DiscussionRelevant(location))
	}
	// Every verb on this path is read-only and never invokes the commit-status seam; it is filled anyway,
	// keeping the two ShedPaths literals structurally identical, per wiring.go's own comment at that site.
	if c.shedPaths.CommitStatus == nil {
		t.Error("c.shedPaths.CommitStatus = nil; want a non-nil seam")
	}
	// validate-plan names its stages through this reporter, on the production quiet period and repeat interval.
	if c.progress == nil || c.progress.quiet != progressQuiet || c.progress.repeat != progressRepeat {
		t.Errorf("progress = %+v; want a reporter with quiet %s and repeat %s", c.progress, progressQuiet, progressRepeat)
	}
	// validate-plan --rework reads the plan committed at HEAD through this seam.
	if c.env.Rework.ReadCommitted == nil {
		t.Error("env.Rework.ReadCommitted = nil; want the committed-file seam validate-plan --rework reads")
	}
	// validate-discussion reads the history seam and the record row's engine on every recipe, still with no config load.
	if c.env.DiscussionHistory == nil || c.env.RecordEngine != "DiscussionWrite" {
		t.Errorf("tapestry wireLightweight: DiscussionHistory nil = %v, RecordEngine = %q; want the history seam and DiscussionWrite", c.env.DiscussionHistory == nil, c.env.RecordEngine)
	}
	darn := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeDarn}
	if err := darn.wireLightweight(location, location.AnchorPath()); err != nil {
		t.Fatalf("darn wireLightweight() = %v; want nil", err)
	}
	if darn.env.DiscussionHistory == nil || darn.env.RecordEngine != "RecordWrite" {
		t.Errorf("darn wireLightweight: DiscussionHistory nil = %v, RecordEngine = %q; want the history seam and RecordWrite", darn.env.DiscussionHistory == nil, darn.env.RecordEngine)
	}
	// A darn run is told the record as its PATTERN declaration path, as every loom recipe is.
	if darn.env.PatternRecordPath != loomengine.DiscussionDecisionRecord(location) {
		t.Errorf("darn env.PatternRecordPath = %q; want %q", darn.env.PatternRecordPath, loomengine.DiscussionDecisionRecord(location))
	}
	// The forbidden terms are read from the hub's landing.yaml at call time, once one is there.
	seedLandingConfig(t, fabriclayout.BoardDir(location.HubPath), "")
	if terms, err := c.env.DescriptionTerms(); err != nil || len(terms) == 0 {
		t.Errorf("env.DescriptionTerms() = %d patterns, %v; want the patterns of landing.yaml", len(terms), err)
	}
	// Nothing that a module config would have filled may be populated.
	// That proves no load happened, rather than that none failed.
	if c.reed != nil {
		t.Error("reed engine was constructed; want the lightweight path to build no engine")
	}
	if c.runner != nil {
		t.Error("shuttle runner was constructed; want the lightweight path to build no engine")
	}
}

// TestWire_FrictionDirFillsBurlerAndWeaver asserts wire fills the resolved friction directory into
// both told engines: the burlerEngine constructor's fifth argument and c.runDeps.FrictionDir.
// The directory is filled when loom.friction.model is non-empty;
// when the key is present but empty, the empty string goes into both and into c.frictionDir.
// Non-empty assertions compare against loomengine.LoomFrictionDir(loc)'s result, not a hand-built path literal.
//
//testtiming:keep pins the resolved friction directory filled into c.frictionDir, the weaver run deps and its env copy when loom.friction.model is set, and the empty string in all three when it is present but empty; the covering test wires with the default config only
func TestWire_FrictionDirFillsBurlerAndWeaver(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		friction string
	}{
		{"On", "opus[effort=high]"},
		{"Off", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			loc := hubLocation(t, "pair", ".")
			seedLoomConfig(t, fabriclayout.BoardDir(loc.HubPath), map[string]string{"friction.model": tt.friction})

			c := &loomCLI{runID: shedrun.SelfRunID}
			if err := c.wire(loc, loc.AnchorPath()); err != nil {
				t.Fatalf("wire() = %v; want nil", err)
			}

			want := ""
			if tt.friction != "" {
				want = loomengine.LoomFrictionDir(loc)
			}

			if c.frictionDir != want {
				t.Errorf("c.frictionDir = %q; want %q", c.frictionDir, want)
			}
			if c.runDeps.FrictionDir != want {
				t.Errorf("c.runDeps.FrictionDir = %q; want %q", c.runDeps.FrictionDir, want)
			}
			if c.env.WeaverDeps.FrictionDir != want {
				t.Errorf("c.env.WeaverDeps.FrictionDir = %q; want %q", c.env.WeaverDeps.FrictionDir, want)
			}
		})
	}
}

// TestWire_ReviewKeysReachTheEnv verifies the keys tuning a review round reach the Env.
// The keys come from loom.yaml, motif.yaml and arras.yaml.
// arras.plan.reviewer_model lands in the Plan-Review segment's models alone.
// Discussion-Review takes the template's per-round motif.discussion.reviewer_model with the run-wide fix models.
// Code-Review takes the template's own reviewer and fixer models, one sonnet entry of effort medium each.
// arras.plan.judge, loom.review.seed and loom.code.seed land in each segment's Bouncer pair.
// The per-perch budget and hard cap keys land in each segment's MaxBounces and HardMaxBounces,
// and every segment's entry is pinned whole.
func TestWire_ReviewKeysReachTheEnv(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	loc := hubLocation(t, "pair", ".")
	seedLoomConfig(t, fabriclayout.BoardDir(loc.HubPath), map[string]string{
		"plan.reviewer_model": "opus[effort=low]", "plan.judge": "opus[effort=high]", "review.seed": "haiku[effort=low]", "code.seed": "opus[effort=low]",
		"plan.max_bounces": "2", "code.max_bounces": "1", "code.auto_accept": "true",
		"plan.hard_max_bounces": "5",
	})

	c := &loomCLI{runID: shedrun.SelfRunID}
	if err := c.wire(loc, loc.AnchorPath()); err != nil {
		t.Fatalf("wire() = %v; want nil", err)
	}

	// Each Bouncer pair is its segment's resolved one: the template's judge is sonnet of effort medium.
	wantBouncerModels := map[string]shedadapters.BouncerModels{
		"Discussion-Review": {
			Seed:  shuttleengine.ModelChoice{Engine: "claude", Model: "haiku", Effort: "low"},
			Judge: shuttleengine.ModelChoice{Engine: "claude", Model: "sonnet", Effort: "medium"},
		},
		"Plan-Review": {
			Seed:  shuttleengine.ModelChoice{Engine: "claude", Model: "haiku", Effort: "low"},
			Judge: shuttleengine.ModelChoice{Engine: "claude", Model: "opus", Effort: "high"},
		},
		"Code-Review": {
			Seed:  shuttleengine.ModelChoice{Engine: "claude", Model: "opus", Effort: "low"},
			Judge: shuttleengine.ModelChoice{Engine: "claude", Model: "sonnet", Effort: "medium"},
		},
	}

	// Discussion-Review keeps the run-wide models, which the other segments' fixers fall back to.
	shared := c.env.Segments["Discussion-Review"].Models
	plan := c.env.Segments["Plan-Review"].Models
	if len(plan.Review) != 1 || plan.Review[0].Effort != "low" {
		t.Errorf("Segments[Plan-Review].Models.Review = %+v; want one opus entry of effort low", plan.Review)
	}
	if !reflect.DeepEqual(plan.Fix, shared.Fix) {
		t.Errorf("Segments[Plan-Review].Models.Fix = %+v; want the run-wide %+v", plan.Fix, shared.Fix)
	}
	code := c.env.Segments["Code-Review"].Models
	if len(code.Review) != 1 || code.Review[0].Model != "sonnet" || code.Review[0].Effort != "medium" {
		t.Errorf("Segments[Code-Review].Models.Review = %+v; want one sonnet entry of effort medium", code.Review)
	}
	if len(code.Fix) != 1 || code.Fix[0].Model != "sonnet" || code.Fix[0].Effort != "medium" {
		t.Errorf("Segments[Code-Review].Models.Fix = %+v; want one sonnet entry of effort medium", code.Fix)
	}
	if c.env.RunRecord == nil {
		t.Error("c.env.RunRecord = nil; want the closure over loomshed.RunRecordNote")
	} else if got := c.env.RunRecord(); got != "none" {
		t.Errorf("c.env.RunRecord() = %q; want none for an anchor with no weaver run record", got)
	}

	// Each loom segment's entry joins the models, keys and Bouncer pair with its resolved budget and hard cap:
	// arras.plan.max_bounces, loom.code.max_bounces and arras.plan.hard_max_bounces name their own keys;
	// the rest fall back to the run-wide ones.
	loomKey := func(key string) shuttleengine.ModelKey { return shuttleengine.ModelKey{Module: "loom", Key: key} }
	motifKey := func(key string) shuttleengine.ModelKey { return shuttleengine.ModelKey{Module: "motif", Key: key} }
	arrasKey := func(key string) shuttleengine.ModelKey { return shuttleengine.ModelKey{Module: "arras", Key: key} }
	// With the template's empty assistant keys, every segment's assistant holds one zero choice and one solo fan entry.
	// Its bound is the default 60-minute one, which fits inside loom.review.timeout_min.
	defaultAssist := func(module, segment string) shedadapters.AssistSettings {
		return shedadapters.AssistSettings{
			Models:   []shuttleengine.ModelChoice{{}},
			Fans:     []string{""},
			ModelKey: shuttleengine.ModelKey{Module: module, Key: segment + ".assist_reviewer_model"},
			FanKey:   module + "." + segment + ".assist_reviewer_fan",
			Timeout:  60 * time.Minute,
		}
	}
	wantSegments := map[string]shedrecipe.SegmentSettings{
		"Discussion-Review": {
			Models: c.env.Segments["Discussion-Review"].Models, ReviewKey: motifKey("discussion.reviewer_model"), FixKey: loomKey("review.fixer_model"),
			Bouncer:    wantBouncerModels["Discussion-Review"],
			Assist:     defaultAssist("motif", "discussion"),
			MaxBounces: 2, MaxBouncesKey: "motif.discussion.max_bounces",
			HardMaxBounces: 4, HardMaxBouncesKey: "loom.review.hard_max_bounces", AmendMaxBounces: 1, ConfigFile: "motif.yaml",
		},
		"Plan-Review": {
			Models: plan, ReviewKey: arrasKey("plan.reviewer_model"), FixKey: loomKey("review.fixer_model"),
			Bouncer:    wantBouncerModels["Plan-Review"],
			Assist:     defaultAssist("arras", "plan"),
			MaxBounces: 2, MaxBouncesKey: "arras.plan.max_bounces",
			HardMaxBounces: 5, HardMaxBouncesKey: "arras.plan.hard_max_bounces", AmendMaxBounces: 1, ConfigFile: "arras.yaml",
		},
		"Code-Review": {
			Models: c.env.Segments["Code-Review"].Models, ReviewKey: loomKey("code.reviewer_model"), FixKey: loomKey("code.fixer_model"),
			Bouncer:    wantBouncerModels["Code-Review"],
			Assist:     defaultAssist("loom", "code"),
			MaxBounces: 1, MaxBouncesKey: "loom.code.max_bounces",
			HardMaxBounces: 4, HardMaxBouncesKey: "loom.review.hard_max_bounces", AmendMaxBounces: 1, ConfigFile: "loom.yaml",
		},
	}
	// Only the Discussion-Review and Code-Review segments carry a parent seat, whose closures DeepEqual cannot compare.
	// The seat is checked present, and the comparison below runs over the segments with it cleared.
	gotSegments := make(map[string]shedrecipe.SegmentSettings, len(c.env.Segments))
	for name, segment := range c.env.Segments {
		wantParent := name == "Discussion-Review" || name == "Code-Review"
		if segment.Parent != nil != wantParent {
			t.Errorf("Segments[%s].Parent non-nil = %t; want %t", name, segment.Parent != nil, wantParent)
		}
		segment.Parent = nil
		gotSegments[name] = segment
	}
	if !reflect.DeepEqual(gotSegments, wantSegments) {
		t.Errorf("Segments = %+v; want %+v", gotSegments, wantSegments)
	}

	// Per-round fan lists reach each segment's Bouncer and review row, and the fixer fan lists the review rows alone.
	// A fanned reviewer runs on its segment's own reviewer list, motif.discussion.reviewer_model here.
	fannedLoc := hubLocation(t, "pair", ".")
	seedLoomConfig(t, fabriclayout.BoardDir(fannedLoc.HubPath), map[string]string{
		"discussion.reviewer_fan":   `["", review-discussion]`,
		"plan.reviewer_fan":         "full",
		"discussion.fixer_fan":      "fix-discussion",
		"plan.fixer_fan":            `[fix-plan, ""]`,
		"code.reviewer_fan":         "review-code",
		"code.fixer_fan":            "fix-code",
		"discussion.reviewer_model": "opus[effort=low]",
		"code.fixer_model":          "sonnet[low]",

		"discussion.assist_reviewer_model":   `["sonnet[low]", ""]`,
		"plan.assist_reviewer_model":         "sonnet[low]",
		"plan.assist_reviewer_fan":           "full",
		"review.assist_reviewer_timeout_min": "30",
	})

	fanned := &loomCLI{runID: shedrun.SelfRunID}
	if err := fanned.wire(fannedLoc, fannedLoc.AnchorPath()); err != nil {
		t.Fatalf("wire() with fans = %v; want nil", err)
	}
	discussion := fanned.env.Segments["Discussion-Review"]
	// Setting answers an arras key from the pair's resolved config.
	if fanned.env.Setting == nil {
		t.Fatal("env.Setting = nil; want the told setting lookup")
	}
	if got, err := fanned.env.Setting("arras", "plan.reviewer_fan"); err != nil || got != "full" {
		t.Errorf("env.Setting(arras, plan.reviewer_fan) = %v, %v; want full, nil", got, err)
	}
	if got := discussion.Models.Review; len(got) != 1 || got[0].Model != "opus" || got[0].Effort != "low" {
		t.Errorf("Segments[Discussion-Review].Models.Review = %+v; want the discussion.reviewer_model entry, opus of effort low", got)
	}

	// The assistant lists and the capped bound reach each segment's entry.
	sonnetLow := shuttleengine.ModelChoice{Engine: "claude", Model: "sonnet", Effort: "low"}
	wantDiscussionAssist := shedadapters.AssistSettings{
		Models:   []shuttleengine.ModelChoice{sonnetLow, {}},
		Fans:     []string{""},
		ModelKey: motifKey("discussion.assist_reviewer_model"),
		FanKey:   "motif.discussion.assist_reviewer_fan",
		Timeout:  30 * time.Minute,
	}
	if !reflect.DeepEqual(discussion.Assist, wantDiscussionAssist) {
		t.Errorf("Segments[Discussion-Review].Assist = %+v; want %+v", discussion.Assist, wantDiscussionAssist)
	}
	wantPlanAssist := shedadapters.AssistSettings{
		Models:   []shuttleengine.ModelChoice{sonnetLow},
		Fans:     []string{"full"},
		ModelKey: arrasKey("plan.assist_reviewer_model"),
		FanKey:   "arras.plan.assist_reviewer_fan",
		Timeout:  30 * time.Minute,
	}
	if got := fanned.env.Segments["Plan-Review"].Assist; !reflect.DeepEqual(got, wantPlanAssist) {
		t.Errorf("Segments[Plan-Review].Assist = %+v; want %+v", got, wantPlanAssist)
	}

	// A keep-warm cap below the default await cap changes the room the assistant's bound is capped to,
	// so the bound proves the resolver's cap reaches it.
	// The bound is loom.review.timeout_min less shuttle's start allowance less that cap.
	// A chair runs as its segment's prefixed role,
	// so a claude.keep_warm_cap_roles entry for code-burler-review caps Code-Review's assistant alone,
	// and the bare burler-review entry caps none.
	// The role cap sits below the global one, so the role entry wins whether the resolver overrides or takes the lower.
	// The cap is looked up under the chair's strand name, which needs the hub's shortname record.
	// The same hub holds an origin record, so its run is a pair run for the drift rows below.
	pairLoc := hubLocation(t, "pair", ".")
	if err := fabricengine.WriteShortname(fabriclayout.BoardDir(pairLoc.HubPath), "tst"); err != nil {
		t.Fatalf("WriteShortname() = %v; want nil", err)
	}
	seedLoomConfig(t, fabriclayout.BoardDir(pairLoc.HubPath), map[string]string{"review.timeout_min": "10", "review.assist_reviewer_timeout_min": "60"})
	keepWarmCap := 2 * time.Minute
	codeRoleCap := 90 * time.Second
	bareRoleCap := time.Minute
	claudeConfig := strings.Replace(claudeengine.ConfigTemplate(), "keep_warm_cap: 250s", "keep_warm_cap: "+keepWarmCap.String(), 1)
	claudeConfig = strings.Replace(claudeConfig, "keep_warm_cap_roles: {}", "keep_warm_cap_roles: {code-burler-review: "+codeRoleCap.String()+", burler-review: "+bareRoleCap.String()+"}", 1)
	if !strings.Contains(claudeConfig, "keep_warm_cap: "+keepWarmCap.String()) || !strings.Contains(claudeConfig, "code-burler-review") {
		t.Fatalf("claude config template no longer holds the keep_warm_cap: 250s and keep_warm_cap_roles: {} lines the fixture rewrites")
	}
	claudePath := configengine.ConfigFile(fabriclayout.BoardDir(pairLoc.HubPath), "claude")
	if err := os.WriteFile(claudePath, []byte(claudeConfig), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", claudePath, err)
	}

	// The drift rows list the range from the review base the Code-Review rubric reads.
	// A standalone run records no parent branch, so both are nil; a pair run's origin record tells both.
	if c.env.ReviewBase != nil || c.env.Drift.ReviewBase != nil {
		t.Errorf("a standalone run: Env.ReviewBase nil = %v, Drift.ReviewBase nil = %v; want both nil", c.env.ReviewBase == nil, c.env.Drift.ReviewBase == nil)
	}
	recordPath := fabricengine.OriginRecordPath(pairLoc)
	if err := os.MkdirAll(filepath.Dir(recordPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(recordPath), err)
	}
	if err := os.WriteFile(recordPath, []byte("{}"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", recordPath, err)
	}
	paired := &loomCLI{runID: shedrun.SelfRunID}
	if err := paired.wire(pairLoc, pairLoc.AnchorPath()); err != nil {
		t.Fatalf("wire() over an origin record = %v; want nil", err)
	}
	shuttleCfg, err := shuttleengine.LoadConfig(fabricengine.ConfigDirs(pairLoc), "shuttle")
	if err != nil {
		t.Fatalf("shuttleengine.LoadConfig() = _, %v; want nil", err)
	}
	wantAssistTimeouts := map[string]time.Duration{
		"Discussion-Review": 10*time.Minute - shuttleCfg.StartAllowance() - keepWarmCap,
		"Plan-Review":       10*time.Minute - shuttleCfg.StartAllowance() - keepWarmCap,
		"Code-Review":       10*time.Minute - shuttleCfg.StartAllowance() - codeRoleCap,
	}
	for segment, want := range wantAssistTimeouts {
		if got := paired.env.Segments[segment].Assist; got.Timeout != want || got.SkipReason != "" {
			t.Errorf("Segments[%s].Assist timeout %v skip reason %q; want %v and none", segment, got.Timeout, got.SkipReason, want)
		}
	}
	if paired.env.ReviewBase == nil || paired.env.Drift.ReviewBase == nil {
		t.Fatalf("a pair run: Env.ReviewBase nil = %v, Drift.ReviewBase nil = %v; want both set", paired.env.ReviewBase == nil, paired.env.Drift.ReviewBase == nil)
	}
	wantBase, wantErr := paired.env.ReviewBase()
	gotBase, gotErr := paired.env.Drift.ReviewBase()
	if gotBase != wantBase || fmt.Sprint(gotErr) != fmt.Sprint(wantErr) {
		t.Errorf("Drift.ReviewBase() = %q, %v; want the answer of Env.ReviewBase(), %q, %v", gotBase, gotErr, wantBase, wantErr)
	}
}

// TestWire_LanguageSkills asserts wire loads the hub's language.yaml once.
// It tells the list to the Weaver deps and the darn writer's table,
// and the sampler session over the same hub carries the darn writer's skills.
// An unusable file halts wire with the module's way forward.
func TestWire_LanguageSkills(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		content string
		// gate is the hub's gate.yaml: empty for none, "two" for two declared tiers, "unloadable" for an unusable one.
		gate string
		// wantErr is text the wire error must contain beside wantKey; empty means wire succeeds.
		wantErr    string
		wantKey    string
		wantSkills []string
		// wantGateTiers is the text the gate_tiers value must start with, and the whole value when it is none.
		wantGateTiers string
		wantTools     []string
	}{
		{
			name:          "a listed language reaches the Weaver deps and the darn writer after its own, and a retired verify_tiers still loads",
			content:       "skills:\n  - scribe:golang-code\n  - scribe:golang-testing\nverify_tiers:\n  - build first\n  - vet second\nrename_tools:\n  - gopls rename\n",
			gate:          "two",
			wantSkills:    []string{"scribe:golang-code", "scribe:golang-testing"},
			wantGateTiers: "- language: none, which a plan of the hub's none row writes in its overview\n- tier0:",
			wantTools:     []string{"gopls rename"},
		},
		{
			name:          "no gate.yaml wires and renders the gate tiers as none, and an ungated darn table still builds",
			content:       "skills: []\n",
			wantSkills:    []string{},
			wantGateTiers: "none",
		},
		{
			name:    "an unloadable gate.yaml halts wire naming lym config gate",
			content: "skills: []\n",
			gate:    "unloadable",
			wantErr: "lym config gate",
		},
		{
			name:    "an empty skills entry halts wire naming skills and the way forward",
			content: "skills: [\"\"]\n",
			wantErr: "lym config language",
			wantKey: "skills",
		},
		{
			name:    "an empty rename_tools entry halts wire naming rename_tools and the way forward",
			content: "skills:\n  - scribe:golang-code\nrename_tools: [\"\"]\n",
			wantErr: "lym config language",
			wantKey: "rename_tools",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			loc := hubLocation(t, "pair", ".")
			writeConfigFile(t, boardConfigFile(loc.HubPath, "darn"), darnConfig("5"))
			languagePath := configengine.ConfigFile(fabriclayout.BoardDir(loc.HubPath), "language")
			if err := os.WriteFile(languagePath, []byte(tt.content), 0o644); err != nil {
				t.Fatalf("WriteFile(%q) = %v; want nil", languagePath, err)
			}
			switch tt.gate {
			case "two":
				writeConfigFile(t, boardConfigFile(loc.HubPath, "gate"), gateConfigWithTwoTiers())
			case "unloadable":
				writeConfigFile(t, boardConfigFile(loc.HubPath, "gate"), "tiers: [\n")
			}
			c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeDarn}

			err := c.wire(loc, loc.AnchorPath())

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || !strings.Contains(err.Error(), tt.wantKey) {
					t.Fatalf("wire() = %v; want an error naming %s and %q", err, tt.wantKey, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("wire() = %v; want nil", err)
			}
			if !strings.HasPrefix(c.env.GateTiers, tt.wantGateTiers) || (tt.wantGateTiers == "none" && c.env.GateTiers != "none") {
				t.Errorf("env.GateTiers = %q; want it to start with %q", c.env.GateTiers, tt.wantGateTiers)
			}
			if !slices.Equal(c.env.RenameTools, tt.wantTools) {
				t.Errorf("env.RenameTools = %q; want %q", c.env.RenameTools, tt.wantTools)
			}
			if !slices.Equal(c.languageSkills, tt.wantSkills) || !slices.Equal(c.runDeps.LanguageSkills, tt.wantSkills) {
				t.Errorf("languageSkills = %v, runDeps.LanguageSkills = %v; want %v", c.languageSkills, c.runDeps.LanguageSkills, tt.wantSkills)
			}
			table, err := c.env.DarnTable(loomshed.DarnTold{})
			if err != nil {
				t.Fatalf("DarnTable() = %v; want nil", err)
			}
			chair := table.Chair()
			if chair.ConfigRole != agentconfig.RoleDarn || !slices.Equal(chair.Skills, tt.wantSkills) {
				t.Errorf("darn writer config role/skills = %q/%v; want %q/%v", chair.ConfigRole, chair.Skills, agentconfig.RoleDarn, tt.wantSkills)
			}
			writeConfigFile(t, boardConfigFile(loc.HubPath, "sampler"), samplerengine.ConfigTemplate())
			sampler := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeSampler}
			if err := sampler.wire(loc, loc.AnchorPath()); err != nil {
				t.Fatalf("wire() of a sampler seed = %v; want nil", err)
			}
			samplerSpec, err := sampler.env.Sampler.Spec()
			if err != nil {
				t.Fatalf("Sampler.Spec() = _, %v; want nil error", err)
			}
			if !slices.Equal(samplerSpec.Skills, chair.Skills) {
				t.Errorf("sampler session skills = %v; want the darn writer's %v", samplerSpec.Skills, chair.Skills)
			}
			// The plan table reads the plan perch's values, and only a recipe with a Plan-Review row applies them,
			// so the tapestry wiring over the same hub builds it.
			tapestry := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeTapestry}
			if err := tapestry.wire(loc, loc.AnchorPath()); err != nil {
				t.Fatalf("wire() of a tapestry seed = %v; want nil", err)
			}
			planTable, err := tapestry.env.PlanTable()
			if err != nil {
				t.Fatalf("PlanTable() = %v; want nil", err)
			}
			if got := planTable.Values["gate_tiers"]; got != tapestry.env.GateTiers {
				t.Errorf("plan table gate_tiers = %q; want %q", got, tapestry.env.GateTiers)
			}
		})
	}
}

// TestRecordSeedDeps_ReadsTheRunsSeed pins the values Record-Seed's way forward is filled in with.
func TestRecordSeedDeps_ReadsTheRunsSeed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	loc := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "pair", AnchorRel: "."}
	seed := shedrun.Seed{Recipe: shedrun.RecipeArras, Driver: shedrun.DriverLLM, Params: map[string]string{"parent": "feature-x"}}
	if err := shedrun.WriteSeed(loc, shedrun.SelfRunID, seed); err != nil {
		t.Fatalf("WriteSeed() = %v; want nil", err)
	}

	deps := recordSeedDeps(loc, runRecord{}, shedrun.SelfRunID, "")

	got, err := deps.ReadSeed()
	want := loomshed.ReseedValues{Recipe: "motif", Driver: "llm", Parent: "feature-x"}
	if err != nil || got != want {
		t.Errorf("ReadSeed() = %+v, %v; want %+v, nil", got, err, want)
	}
	if deps.Slug != "pair" {
		t.Errorf("Slug = %q; want %q", deps.Slug, "pair")
	}
	if _, err := os.Stat(deps.SeedPath); err != nil {
		t.Errorf("stat SeedPath %q = %v; want the seed file the run wrote", deps.SeedPath, err)
	}
}

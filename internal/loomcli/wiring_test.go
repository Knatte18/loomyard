// wiring_test.go drives wire directly against a hand-built *lymcwd.Location over a temporary directory.
// The directory is seeded with loom.yaml, the one config load that does not tolerate absence.
// Every other config load wire performs falls back to its embedded template on the same _lym/ directory.
// Seeding loom.yaml alone therefore drives the whole hub-only wire without touching a real hub.

package loomcli

import (
	"context"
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
	"github.com/Knatte18/loomyard/internal/websterengine"
	"gopkg.in/yaml.v3"
)

// seedLoomConfigWithInteractive overwrites <anchorPath>/_lym/config/loom.yaml and motif.yaml with full literals.
// They match the embedded templates' own values except motif.discussion.interactive, which takes the caller-chosen value.
// Every key is written explicitly, not substituted into the template.
// The literals therefore pin every value rather than relying on template fills.
func seedLoomConfigWithInteractive(t *testing.T, anchorPath string, discussionInteractive bool) {
	t.Helper()
	configDir := filepath.Join(anchorPath, "_lym", "config")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", configDir, err)
	}
	loomPath := filepath.Join(configDir, "loom.yaml")
	loomContents := `review:
  timeout_min: 240
friction:
  model: opus[effort=high]
  timeout_min: 30
driver: ""
`
	if err := os.WriteFile(loomPath, []byte(loomContents), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", loomPath, err)
	}
	motifPath := filepath.Join(configDir, "motif.yaml")
	motifContents := fmt.Sprintf(`discussion:
  model: opus[effort=high]
  timeout_min: 480
  interactive: %v
`, discussionInteractive)
	if err := os.WriteFile(motifPath, []byte(motifContents), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", motifPath, err)
	}
}

// seedLoomConfigWithFriction overwrites <anchorPath>/_lym/config/loom.yaml and motif.yaml with full literals.
// They match the embedded templates' own values except loom.friction.model, which takes the caller-chosen value.
// An empty value means Tier 2 is off.
// Every key is written explicitly, so the literals pin every value.
func seedLoomConfigWithFriction(t *testing.T, anchorPath, friction string) {
	t.Helper()
	configDir := filepath.Join(anchorPath, "_lym", "config")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", configDir, err)
	}
	loomPath := filepath.Join(configDir, "loom.yaml")
	loomContents := fmt.Sprintf(`review:
  timeout_min: 240
friction:
  model: %s
  timeout_min: 30
driver: ""
`, friction)
	if err := os.WriteFile(loomPath, []byte(loomContents), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", loomPath, err)
	}
	motifPath := filepath.Join(configDir, "motif.yaml")
	motifContents := `discussion:
  model: opus[effort=high]
  timeout_min: 480
  interactive: false
`
	if err := os.WriteFile(motifPath, []byte(motifContents), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", motifPath, err)
	}
}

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

	websterNaming := func(profile string) string {
		return strings.Replace(websterengine.ConfigTemplate(), "batch_profile: wide", "batch_profile: "+profile, 1)
	}
	tests := []struct {
		name string
		// configs holds the pair's config files by module, written before wire.
		configs map[string]string
		// afterWire holds the config files rewritten between wire and the Preflight check.
		afterWire        map[string]string
		wantWireErr      []string
		wantPreflightErr string
	}{
		{
			name:    "UnknownWebsterProfileRefusesWire",
			configs: map[string]string{"webster": websterNaming("nope")},
			wantWireErr: []string{
				`webster.batch_profile "nope"`,
				"; way forward: fix batcher.yaml, or webster.batch_profile where it names no profile, then re-run the verb",
			},
		},
		{
			name:        "RetiredActiveKeyRefusesWireWithItsOwnWayForward",
			configs:     map[string]string{"batcher": "active: wide\n"},
			wantWireErr: []string{"batcher.active", "which removes a key the template lacks, then re-run the verb"},
		},
		{
			name:        "UnloadableWeaverConfigRefusesWire",
			configs:     map[string]string{"weaver": "ladder: [\n"},
			wantWireErr: []string{"; way forward: fix weaver.yaml with `lym config weaver`"},
		},
		{
			name:             "UnknownWeaverProfileFailsPreflight",
			configs:          map[string]string{"weaver": strings.Replace(weaverengine.ConfigTemplate(), "batch_profile: dag", "batch_profile: nope", 1)},
			wantPreflightErr: `weaver.batch_profile "nope"`,
		},
		{
			name: "WebsterProfileRemovedAfterWireFailsPreflight",
			configs: map[string]string{
				"batcher": "profiles:\n  mine:\n    batchifier: identity\n",
				"webster": websterNaming("mine"),
			},
			afterWire:        map[string]string{"batcher": "profiles: {}\n"},
			wantPreflightErr: `webster.batch_profile "mine"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			loc := hubLocation(t, "pair", ".")
			write := func(configs map[string]string) {
				for module, content := range configs {
					path := configengine.ConfigFile(loc.AnchorPath(), module)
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
			if err := c.env.PreflightBatcher(); err == nil || !strings.Contains(err.Error(), tt.wantPreflightErr) {
				t.Errorf("c.env.PreflightBatcher() = %v; want an error containing %q", err, tt.wantPreflightErr)
			}
		})
	}
}

// TestWire_DefaultConfig drives wire once over the default config and asserts the assembled receiver.
// The steps read the one wired receiver and run in order.
// The last step writes a status file into the run directory the wired paths name, which no earlier step reads.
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
	t.Run("path fields match the accessors", func(t *testing.T) {
		if want := shedrun.StatusFile(loc, shedrun.SelfRunID); c.shedPaths.StatusPath != want {
			t.Errorf("c.shedPaths.StatusPath = %q; want %q", c.shedPaths.StatusPath, want)
		}
		if want := shedrun.RunLock(loc, shedrun.SelfRunID); c.shedPaths.LockPath != want {
			t.Errorf("c.shedPaths.LockPath = %q; want %q", c.shedPaths.LockPath, want)
		}
		if want := shedrun.StatusLock(loc, shedrun.SelfRunID); c.shedPaths.StatusLockPath != want {
			t.Errorf("c.shedPaths.StatusLockPath = %q; want %q", c.shedPaths.StatusLockPath, want)
		}
		if want := loc.AnchorPath(); c.env.AnchorPath != want {
			t.Errorf("c.env.AnchorPath = %q; want %q", c.env.AnchorPath, want)
		}
		// The fixture's hub is no git repository, so the level does not read and the bound fails closed.
		if !c.env.FullAutonomy() {
			t.Error("c.env.FullAutonomy() = false over a level that does not read; want true")
		}
		if want := loc.WorktreePath(); c.env.WorktreeRoot != want {
			t.Errorf("c.env.WorktreeRoot = %q; want %q", c.env.WorktreeRoot, want)
		}
		if want := loomengine.DiscussionDecisionRecord(loc); c.env.DecisionRecordPath != want {
			t.Errorf("c.env.DecisionRecordPath = %q; want %q", c.env.DecisionRecordPath, want)
		}
		if want := loomengine.DiscussionSupportLog(loc); c.env.SupportLogPath != want {
			t.Errorf("c.env.SupportLogPath = %q; want %q", c.env.SupportLogPath, want)
		}
		if want := loomengine.DiscussionRelevant(loc); c.env.RelevantPath != want {
			t.Errorf("c.env.RelevantPath = %q; want %q", c.env.RelevantPath, want)
		}
		if want := shedrun.StatusFile(loc, shedrun.SelfRunID); c.env.StatusPath != want {
			t.Errorf("c.env.StatusPath = %q; want %q", c.env.StatusPath, want)
		}
		if want := shedrun.StatusLock(loc, shedrun.SelfRunID); c.env.StatusLockPath != want {
			t.Errorf("c.env.StatusLockPath = %q; want %q", c.env.StatusLockPath, want)
		}
	})

	// The run-lock path differs from the status-lock path, which shedengine.Shed rejects when they are equal.
	t.Run("run lock differs from the status lock", func(t *testing.T) {
		if c.shedPaths.LockPath == c.shedPaths.StatusLockPath {
			t.Errorf("c.shedPaths.LockPath == c.shedPaths.StatusLockPath == %q; want them distinct", c.shedPaths.LockPath)
		}
	})

	// c.env.Cwd is the Preflight row's cwd, which preflightEntry builds from Env.Cwd.
	// The row's engine name is pinned by the coverage guard in internal/loomrecipe.
	t.Run("cwd is told to the env", func(t *testing.T) {
		if c.env.Cwd != cwd {
			t.Errorf("c.env.Cwd = %q; want %q", c.env.Cwd, cwd)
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

	t.Run("webster deps are fully populated", func(t *testing.T) {
		deps := c.runDeps
		if deps.Starter == nil {
			t.Error("runDeps.Starter = nil; want the runnerMasterStarter adapter")
		}
		if deps.Stopper == nil {
			t.Error("runDeps.Stopper = nil; want the constructed shuttle runner")
		}
		if deps.Engines == nil {
			t.Error("runDeps.Engines = nil; want the constructed engine set")
		}
		if deps.Roles == nil {
			t.Error("runDeps.Roles = nil; want the resolved role map")
		}
		if deps.Batcher == nil || deps.Batcher.Name() != "wide" {
			t.Errorf("runDeps.Batcher = %v; want the %q batchifier webster.yaml names", deps.Batcher, "wide")
		}
		if deps.Geom.WebsterDir == "" {
			t.Error("runDeps.Geom.WebsterDir = \"\"; want the told webster geometry")
		}
		if deps.RefMatcher == nil {
			t.Error("runDeps.RefMatcher = nil; want the real fabric reference matcher")
		}
		if deps.ReadOnly == nil {
			t.Error("runDeps.ReadOnly = nil; want the read-only classifier beside the reference matcher")
		}
		// wire only stores the lister and looks up no engine for it:
		// status and pause, which run wire, are never refused by the webster.master key.
		if deps.InstructionFiles == nil {
			t.Error("runDeps.InstructionFiles = nil; want Master's instruction file lister")
		}

		// The same value must also sit verbatim in c.env.WebsterDeps.
		// A func field cannot be compared, so the gate config readers are checked for presence.
		// They are then cleared from the copies compared.
		envGeom, runGeom := c.env.WebsterDeps.Geom, deps.Geom
		if envGeom.GateConfig == nil || runGeom.GateConfig == nil {
			t.Error("a webster geometry carries no GateConfig reader; want hubgeom.WebsterGeometry's")
		}
		envGeom.GateConfig, runGeom.GateConfig = nil, nil
		if !reflect.DeepEqual(envGeom, runGeom) {
			t.Error("c.env.WebsterDeps is not the same value stored in c.runDeps")
		}
	})

	// The wired RunDeps.ParentBranch is non-nil and is the same value the env's WebsterDeps carries.
	// Its result is covered by TestWire_WebsterParentBranchReadsPairOrigin, which needs a git repository.
	t.Run("webster parent branch is non-nil", func(t *testing.T) {
		if c.runDeps.ParentBranch == nil {
			t.Error("runDeps.ParentBranch = nil; want the origin-record reader")
		}
		if c.env.WebsterDeps.ParentBranch == nil {
			t.Error("c.env.WebsterDeps.ParentBranch = nil; want the origin-record reader")
		}
	})

	// The reference matcher is a *fabricengine.RefScanner.
	// loom is hub-only, so it never uses websterengine.NeverMatches, the standalone stand-in.
	t.Run("ref matcher is the real scanner", func(t *testing.T) {
		if _, ok := c.runDeps.RefMatcher.(*fabricengine.RefScanner); !ok {
			t.Errorf("runDeps.RefMatcher = %T; want *fabricengine.RefScanner", c.runDeps.RefMatcher)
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

	t.Run("env shuttle is the runner", func(t *testing.T) {
		if c.env.Shuttle != c.runner {
			t.Errorf("c.env.Shuttle = %v; want the same *shuttleengine.Runner value as c.runner = %v", c.env.Shuttle, c.runner)
		}
	})

	t.Run("description path matches the landing dir", func(t *testing.T) {
		if want := summaryparser.Path(loomengine.LandingDir(loc)); c.env.DescriptionPath != want {
			t.Errorf("c.env.DescriptionPath = %q; want %q", c.env.DescriptionPath, want)
		}
	})

	// The Env fields that the Discussion and Plan review segments both read are checked here.
	// StencilsDir and RunRoot are checked against their own accessor, not a re-derived literal.
	// Now is checked non-nil, because envkit.NilSeams skips it as a documented default.
	t.Run("review segment paths and clock", func(t *testing.T) {
		if want := fabriclayout.StencilsDir(loc.HubPath); c.env.StencilsDir != want {
			t.Errorf("c.env.StencilsDir = %q; want %q", c.env.StencilsDir, want)
		}
		if want := loomengine.LoomReviewsDir(loc); c.env.RunRoot != want {
			t.Errorf("c.env.RunRoot = %q; want %q", c.env.RunRoot, want)
		}
		if c.env.Now == nil {
			t.Error("c.env.Now = nil; want a non-nil clock")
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
			"Raddle-Review":     want.Split,
		} {
			if got := c.env.Segments[segment].Models; !reflect.DeepEqual(got, wantModels) {
				t.Errorf("c.env.Segments[%q].Models = %+v; want %+v", segment, got, wantModels)
			}
		}
		if c.env.ReviewTimeout != want.Timeout {
			t.Errorf("c.env.ReviewTimeout = %s; want %s", c.env.ReviewTimeout, want.Timeout)
		}
	})

	// A tapestry seed's Plan-Review segment is told the file that holds its keys, jacquard.yaml;
	// its Discussion-Review segment is told motif.yaml and the other segments loom.yaml.
	t.Run("segment settings name the config file of their keys", func(t *testing.T) {
		for segment, wantFile := range map[string]string{
			"Discussion-Review": "motif.yaml",
			"Plan-Review":       "jacquard.yaml",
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

		// The fixture hub records no shortname, so the wired parent is empty;
		// the geometry supplies the parent and shortname instead.
		prompts, err := seatengine.Prompts(seatengine.Geometry{
			WorktreeRoot: loc.WorktreePath(),
			AnchorPath:   loc.AnchorPath(),
			StencilsDir:  fabriclayout.StencilsDir(loc.HubPath),
			// Every seat's edit directive is its engine's copy, so a seat naming no engine needs a default.
			DefaultEngine: "claude",
			ParentName:    "hub:orch",
			Shortname:     "hub",
			Slug:          "pair",
		}, table)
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

	t.Run("commit status seam is filled", func(t *testing.T) {
		if c.shedPaths.CommitStatus == nil {
			t.Error("c.shedPaths.CommitStatus = nil; want a non-nil seam")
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

		// The landing deps are filled at arm time, after wire(); the ParentAlign and Finalize rows refuse to build without them.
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
		writeHubGateConfig(t, loc.HubPath, gateslot.ConfigTemplate())
		if err := c.env.PreflightGate(); err != nil {
			t.Errorf("c.env.PreflightGate() = %v; want nil over a hub that declares no tier", err)
		}
		writeHubGateConfig(t, loc.HubPath, strings.Replace(gateslot.ConfigTemplate(), "tiers: {}", `tiers:
  tier1: {command: "go test -json {targets} {args}", all_targets: ./..., timeout_min: 60, counter: go-json}`, 1))
		const want = "the hub declares tiers but no tier0"
		if err := c.env.PreflightGate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("c.env.PreflightGate() = %v; want an error containing %q", err, want)
		}
	})

	// The fix rows' verify gate reads the command of the key its row names.
	t.Run("the verify gate's told command is read per key", func(t *testing.T) {
		writeHubGateConfig(t, loc.HubPath, gateConfigWithTwoTiers())
		const want = "lym gate test --wait --gate code-burler-fix"
		if got, err := c.env.VerifyCommand("code-burler-fix"); err != nil || got != want {
			t.Errorf("c.env.VerifyCommand(code-burler-fix) = %q, %v; want %q, nil", got, err, want)
		}
	})
}

// TestWire_PlanTableNamesTheAheadSnapshots asserts the wired Plan-Write lead prompt names the snapshot directory.
// The run's plan-ahead record stands unmerged.
func TestWire_PlanTableNamesTheAheadSnapshots(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	loc := hubLocation(t, "pair", ".")
	c := &loomCLI{runID: shedrun.SelfRunID}
	if err := c.wire(loc, loc.AnchorPath()); err != nil {
		t.Fatalf("wire() = %v; want nil", err)
	}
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
	prompts, err := seatengine.Prompts(seatengine.Geometry{
		WorktreeRoot:  loc.WorktreePath(),
		AnchorPath:    loc.AnchorPath(),
		StencilsDir:   fabriclayout.StencilsDir(loc.HubPath),
		DefaultEngine: "claude",
		ParentName:    "hub:orch",
		Shortname:     "hub",
		Slug:          "pair",
	}, table)
	if err != nil {
		t.Fatalf("seatengine.Prompts() = %v; want nil", err)
	}
	if want := "- `" + snapshotDir + "`"; !strings.Contains(prompts[""], want) {
		t.Errorf("lead prompt lacks the snapshot directory bullet %q", want)
	}
}

// TestWire_DiscussionTableEvaluatesToExpectedShape evaluates c.env.DiscussionTable().
// It runs for both motif.discussion.interactive values.
// It asserts the table's settings and the lead's seat.
// It asserts that the lead prompt names the parent and carries no unrendered marker.
// It then asserts the table's seats and fork authorization.
// It does so under the motif.discussion.advisors and motif.discussion.lenses keys.
func TestWire_DiscussionTableEvaluatesToExpectedShape(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name                  string
		discussionInteractive bool
	}{
		{"Autonomous", false},
		{"Interactive", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			loc := hubLocation(t, "pair", ".")
			if tt.discussionInteractive {
				seedLoomConfigWithInteractive(t, loc.AnchorPath(), true)
			}

			c := &loomCLI{runID: shedrun.SelfRunID}
			if err := c.wire(loc, loc.AnchorPath()); err != nil {
				t.Fatalf("wire() = %v; want nil", err)
			}

			table, err := c.env.DiscussionTable()
			if err != nil {
				t.Fatalf("c.env.DiscussionTable() = %v; want nil", err)
			}

			if table.Interactive != tt.discussionInteractive {
				t.Errorf("table.Interactive = %v; want %v", table.Interactive, tt.discussionInteractive)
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

			// The fixture hub records no shortname, so the wired parent is empty;
			// the geometry supplies the parent and shortname instead.
			const parentName = "hub:orch"
			prompts, err := seatengine.Prompts(seatengine.Geometry{
				WorktreeRoot: loc.WorktreePath(),
				AnchorPath:   loc.AnchorPath(),
				StencilsDir:  fabriclayout.StencilsDir(loc.HubPath),
				// Every seat's edit directive is its engine's copy, so a seat naming no engine needs a default.
				DefaultEngine: "claude",
				ParentName:    parentName,
				Shortname:     "hub",
				Slug:          "pair",
			}, table)
			if err != nil {
				t.Fatalf("seatengine.Prompts() = %v; want nil", err)
			}
			chairPrompt := prompts[""]
			if !strings.Contains(chairPrompt, "## Your parent") || !strings.Contains(chairPrompt, parentName) {
				t.Errorf("chair prompt does not name the parent %q under its parent directive", parentName)
			}
			if strings.Contains(chairPrompt, "{{") {
				t.Errorf("chair prompt contains an unrendered {{ marker: %q", chairPrompt)
			}
		})
	}

	// The motif.discussion.advisors and motif.discussion.lenses keys decide the wired table's seats.
	// They also decide whether its lead may fork.
	// The template's lens fan authorizes the lead's forks and no advisor's;
	// each configured advisor adds a seat named by its entry, and an empty lens key keeps the lead from forking.
	const advisorEntries = `[{name: critic, model: "sonnet[low]"}, {name: skeptic, model: "opus[high]"}]`
	keyTests := []struct {
		name      string
		values    map[string]string
		wantSeats []string
		wantForks bool
	}{
		{"TemplateLensFanAuthorizesTheLeadsForks", nil, []string{""}, true},
		{"AdvisorsAddASeatEachAndTheLeadAloneForks", map[string]string{"discussion.advisors": advisorEntries}, []string{"", "critic", "skeptic"}, true},
		{"EmptyLensKeyKeepsTheLeadFromForking", map[string]string{"discussion.lenses": `""`}, []string{""}, false},
		{"AdvisorsWithoutLensesNeverFork", map[string]string{"discussion.advisors": advisorEntries, "discussion.lenses": `""`}, []string{"", "critic", "skeptic"}, false},
	}
	for _, tt := range keyTests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			loc := hubLocation(t, "pair", ".")
			if tt.values != nil {
				seedLoomConfigWithKeys(t, loc.AnchorPath(), tt.values)
			}

			c := &loomCLI{runID: shedrun.SelfRunID}
			if err := c.wire(loc, loc.AnchorPath()); err != nil {
				t.Fatalf("wire() = %v; want nil", err)
			}
			table, err := c.env.DiscussionTable()
			if err != nil {
				t.Fatalf("c.env.DiscussionTable() = %v; want nil", err)
			}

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
		})
	}
}

// TestVerbUsesLightweightWiring pins the exact set of verbs that skip the full engine-stack
// construction. Adding a verb here silently would be a real regression: a verb that builds or
// drives producers needs wire()'s early config refusal, and getting that wrong moves the failure
// from the operator's terminal into a detached driver log.
//
// validate-discussion and validate-plan want true.
// Both are standalone format self-checks that the writer agents' stencils run mid-task.
// So, like status and pause, they must not depend on an unrelated module's config health.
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
		{"Fmt", "fmt", true},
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

// TestWire_FrictionDirFillsBurlerAndWebster asserts wire fills the resolved friction directory into
// both told engines: the burlerEngine constructor's fifth argument and c.runDeps.FrictionDir.
// The directory is filled when loom.friction.model is non-empty;
// when the key is present but empty, the empty string goes into both and into c.frictionDir.
// Non-empty assertions compare against loomengine.LoomFrictionDir(loc)'s result, not a hand-built path literal.
//
//testtiming:keep pins the resolved friction directory filled into c.frictionDir, the webster run deps and its env copy when loom.friction.model is set, and the empty string in all three when it is present but empty; the covering test wires with the default config only
func TestWire_FrictionDirFillsBurlerAndWebster(t *testing.T) {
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
			loc := hubLocation(t, "pair", ".")
			seedLoomConfigWithFriction(t, loc.AnchorPath(), tt.friction)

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
			if c.env.WebsterDeps.FrictionDir != want {
				t.Errorf("c.env.WebsterDeps.FrictionDir = %q; want %q", c.env.WebsterDeps.FrictionDir, want)
			}
		})
	}
}

// seedLoomConfigWithKeys overwrites the loom.yaml, motif.yaml and jacquard.yaml of <anchorPath>/_lym/config/.
// Each is replaced with its embedded template.
// The value at each dotted path is replaced by the YAML text its entry in values gives;
// a path no template holds fails the test.
func seedLoomConfigWithKeys(t *testing.T, anchorPath string, values map[string]string) {
	t.Helper()
	replaced := map[string]bool{}
	for _, file := range []struct{ name, template string }{
		{"loom.yaml", loomengine.ConfigTemplate()},
		{"motif.yaml", loomengine.MotifConfigTemplate()},
		{"jacquard.yaml", loomengine.TapestryConfigTemplate()},
	} {
		var document yaml.Node
		if err := yaml.Unmarshal([]byte(file.template), &document); err != nil {
			t.Fatalf("parse the %s template: %v", file.name, err)
		}
		for path, value := range values {
			node := document.Content[0]
			for _, step := range strings.Split(path, ".") {
				var next *yaml.Node
				for i := 0; i+1 < len(node.Content); i += 2 {
					if node.Content[i].Value == step {
						next = node.Content[i+1]
					}
				}
				if node = next; node == nil {
					break
				}
			}
			if node == nil {
				continue
			}
			var replacement yaml.Node
			if err := yaml.Unmarshal([]byte("key: "+value), &replacement); err != nil {
				t.Fatalf("parse the value %q of %q: %v", value, path, err)
			}
			*node = *replacement.Content[0].Content[1]
			replaced[path] = true
		}
		contents, err := yaml.Marshal(&document)
		if err != nil {
			t.Fatalf("marshal the %s template: %v", file.name, err)
		}
		cfgPath := filepath.Join(anchorPath, "_lym", "config", file.name)
		if err := os.WriteFile(cfgPath, contents, 0o644); err != nil {
			t.Fatalf("WriteFile(%q) = %v; want nil", cfgPath, err)
		}
	}
	for path := range values {
		if !replaced[path] {
			t.Fatalf("path %q not present in the loom, motif or jacquard template; the fixture would silently test nothing", path)
		}
	}
}

// TestWire_ReviewKeysReachTheEnv verifies the keys tuning a review round reach the Env.
// The keys come from loom.yaml, motif.yaml and jacquard.yaml.
// jacquard.plan.reviewer_model lands in the Plan-Review segment's models alone.
// Discussion-Review takes the template's per-round motif.discussion.reviewer_model with the run-wide fix models.
// Code-Review takes the template's own reviewer and fixer models, one sonnet entry of effort medium each.
// jacquard.plan.judge, loom.review.seed and loom.code.seed land in each segment's Bouncer pair.
// The per-perch budget and hard cap keys land in each segment's MaxBounces and HardMaxBounces,
// and every segment's entry is pinned whole.
func TestWire_ReviewKeysReachTheEnv(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	loc := hubLocation(t, "pair", ".")
	seedLoomConfigWithKeys(t, loc.AnchorPath(), map[string]string{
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
	if c.env.WebsterRecord == nil {
		t.Error("c.env.WebsterRecord = nil; want the closure over loomshed.WebsterRecordNote")
	} else if got := c.env.WebsterRecord(); got != "none" {
		t.Errorf("c.env.WebsterRecord() = %q; want none for an anchor with no webster run record", got)
	}

	// Each loom segment's entry joins the models, keys and Bouncer pair with its resolved budget and hard cap:
	// jacquard.plan.max_bounces, loom.code.max_bounces and jacquard.plan.hard_max_bounces name their own keys;
	// the rest fall back to the run-wide ones.
	loomKey := func(key string) shuttleengine.ModelKey { return shuttleengine.ModelKey{Module: "loom", Key: key} }
	motifKey := func(key string) shuttleengine.ModelKey { return shuttleengine.ModelKey{Module: "motif", Key: key} }
	jacquardKey := func(key string) shuttleengine.ModelKey { return shuttleengine.ModelKey{Module: "jacquard", Key: key} }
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
			Models: plan, ReviewKey: jacquardKey("plan.reviewer_model"), FixKey: loomKey("review.fixer_model"),
			Bouncer:    wantBouncerModels["Plan-Review"],
			Assist:     defaultAssist("jacquard", "plan"),
			MaxBounces: 2, MaxBouncesKey: "jacquard.plan.max_bounces",
			HardMaxBounces: 5, HardMaxBouncesKey: "jacquard.plan.hard_max_bounces", AmendMaxBounces: 1, ConfigFile: "jacquard.yaml",
		},
		"Code-Review": {
			Models: c.env.Segments["Code-Review"].Models, ReviewKey: loomKey("code.reviewer_model"), FixKey: loomKey("code.fixer_model"),
			Bouncer:    wantBouncerModels["Code-Review"],
			Assist:     defaultAssist("loom", "code"),
			MaxBounces: 1, MaxBouncesKey: "loom.code.max_bounces",
			HardMaxBounces: 4, HardMaxBouncesKey: "loom.review.hard_max_bounces", AmendMaxBounces: 1, ConfigFile: "loom.yaml",
		},
		// The split perch has no assistant: its lists and keys are empty, its bound the default one.
		// Its empty reviewer key takes loom.review.reviewer_model, and its empty fixer key takes loom.raddle.model's model.
		"Raddle-Review": {
			Models: c.env.Segments["Raddle-Review"].Models, ReviewKey: loomKey("review.reviewer_model"), FixKey: loomKey("raddle.model"),
			Bouncer:    shedadapters.BouncerModels{Seed: wantBouncerModels["Discussion-Review"].Seed, Judge: wantBouncerModels["Discussion-Review"].Judge},
			Assist:     shedadapters.AssistSettings{Timeout: 60 * time.Minute},
			MaxBounces: 2, MaxBouncesKey: "loom.split.max_bounces",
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
	// envkit.NilSeams skips ReviewInputs through nilLegal, so a direct check pins that wire tells it.
	if c.env.ReviewInputs == nil {
		t.Error("c.env.ReviewInputs = nil; want the review input reader")
	}

	// Per-round fan lists reach each segment's Bouncer and review row, and the fixer fan lists the review rows alone.
	// A fanned reviewer runs on its segment's own reviewer list, motif.discussion.reviewer_model here.
	fannedLoc := hubLocation(t, "pair", ".")
	seedLoomConfigWithKeys(t, fannedLoc.AnchorPath(), map[string]string{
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
	// A segment's own model keys reach its entry, and a fanned reviewer runs on its segment's own reviewer list.
	discussion, webster := fanned.env.Segments["Discussion-Review"], fanned.env.Segments["Code-Review"]
	if discussion.ReviewKey != motifKey("discussion.reviewer_model") {
		t.Errorf("Segments[Discussion-Review].ReviewKey = %+v; want discussion.reviewer_model", discussion.ReviewKey)
	}
	if webster.FixKey != loomKey("code.fixer_model") {
		t.Errorf("Segments[Code-Review].FixKey = %+v; want code.fixer_model", webster.FixKey)
	}
	// Setting answers a jacquard key from the pair's resolved config.
	if fanned.env.Setting == nil {
		t.Fatal("env.Setting = nil; want the told setting lookup")
	}
	if got, err := fanned.env.Setting("jacquard", "plan.reviewer_fan"); err != nil || got != "full" {
		t.Errorf("env.Setting(jacquard, plan.reviewer_fan) = %v, %v; want full, nil", got, err)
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
		ModelKey: jacquardKey("plan.assist_reviewer_model"),
		FanKey:   "jacquard.plan.assist_reviewer_fan",
		Timeout:  30 * time.Minute,
	}
	if got := fanned.env.Segments["Plan-Review"].Assist; !reflect.DeepEqual(got, wantPlanAssist) {
		t.Errorf("Segments[Plan-Review].Assist = %+v; want %+v", got, wantPlanAssist)
	}

	// A keep-warm cap below the default await cap changes the room the assistant's bound is capped to,
	// so the bound proves the resolver's cap reaches it.
	// The bound is loom.review.timeout_min less shuttle's start allowance less that cap.
	// The cap is looked up under the chair's strand name, which needs the hub's shortname record.
	cappedLoc := hubLocation(t, "pair", ".")
	if err := fabricengine.WriteShortname(fabriclayout.BoardDir(cappedLoc.HubPath), "tst"); err != nil {
		t.Fatalf("WriteShortname() = %v; want nil", err)
	}
	seedLoomConfigWithKeys(t, cappedLoc.AnchorPath(), map[string]string{"review.timeout_min": "10", "review.assist_reviewer_timeout_min": "60"})
	keepWarmCap := 2 * time.Minute
	claudeConfig := strings.Replace(claudeengine.ConfigTemplate(), "keep_warm_cap: 250s", "keep_warm_cap: "+keepWarmCap.String(), 1)
	if !strings.Contains(claudeConfig, "keep_warm_cap: "+keepWarmCap.String()) {
		t.Fatalf("claude config template no longer holds the keep_warm_cap: 250s line the fixture rewrites")
	}
	claudePath := configengine.ConfigFile(fabriclayout.BoardDir(cappedLoc.HubPath), "claude")
	if err := os.WriteFile(claudePath, []byte(claudeConfig), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", claudePath, err)
	}
	capped := &loomCLI{runID: shedrun.SelfRunID}
	if err := capped.wire(cappedLoc, cappedLoc.AnchorPath()); err != nil {
		t.Fatalf("wire() with a keep-warm cap = %v; want nil", err)
	}
	shuttleCfg, err := shuttleengine.LoadConfig(fabricengine.ConfigDirs(cappedLoc), "shuttle")
	if err != nil {
		t.Fatalf("shuttleengine.LoadConfig() = _, %v; want nil", err)
	}
	wantCappedTimeout := 10*time.Minute - shuttleCfg.StartAllowance() - keepWarmCap
	if got := capped.env.Segments["Code-Review"].Assist; got.Timeout != wantCappedTimeout || got.SkipReason != "" {
		t.Errorf("Segments[Code-Review].Assist timeout %v skip reason %q; want %v and none", got.Timeout, got.SkipReason, wantCappedTimeout)
	}

	// A chair runs as its segment's prefixed role.
	// So a claude.keep_warm_cap_roles entry for code-burler-review caps Code-Review's assistant alone,
	// and the bare burler-review entry caps none.
	roleLoc := hubLocation(t, "pair", ".")
	if err := fabricengine.WriteShortname(fabriclayout.BoardDir(roleLoc.HubPath), "tst"); err != nil {
		t.Fatalf("WriteShortname() = %v; want nil", err)
	}
	seedLoomConfigWithKeys(t, roleLoc.AnchorPath(), map[string]string{"review.timeout_min": "10", "review.assist_reviewer_timeout_min": "60"})
	codeRoleCap := 3 * time.Minute
	roleClaudeConfig := strings.Replace(claudeengine.ConfigTemplate(), "keep_warm_cap_roles: {}", "keep_warm_cap_roles: {code-burler-review: "+codeRoleCap.String()+", burler-review: "+keepWarmCap.String()+"}", 1)
	if !strings.Contains(roleClaudeConfig, "code-burler-review") {
		t.Fatalf("claude config template no longer holds the keep_warm_cap_roles: {} text the fixture rewrites")
	}
	roleClaudePath := configengine.ConfigFile(fabriclayout.BoardDir(roleLoc.HubPath), "claude")
	if err := os.WriteFile(roleClaudePath, []byte(roleClaudeConfig), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", roleClaudePath, err)
	}
	roled := &loomCLI{runID: shedrun.SelfRunID}
	if err := roled.wire(roleLoc, roleLoc.AnchorPath()); err != nil {
		t.Fatalf("wire() with a per-role keep-warm cap = %v; want nil", err)
	}
	defaultKeepWarmCap := 250 * time.Second
	wantRoleTimeouts := map[string]time.Duration{
		"Discussion-Review": 10*time.Minute - shuttleCfg.StartAllowance() - defaultKeepWarmCap,
		"Plan-Review":       10*time.Minute - shuttleCfg.StartAllowance() - defaultKeepWarmCap,
		"Code-Review":       10*time.Minute - shuttleCfg.StartAllowance() - codeRoleCap,
	}
	for segment, want := range wantRoleTimeouts {
		if got := roled.env.Segments[segment].Assist; got.Timeout != want || got.SkipReason != "" {
			t.Errorf("Segments[%s].Assist timeout %v skip reason %q; want %v and none", segment, got.Timeout, got.SkipReason, want)
		}
	}

	// The drift rows list the range from the review base the Code-Review rubric reads.
	// A standalone run records no parent branch, so both are nil; a pair run's origin record tells both.
	if c.env.ReviewBase != nil || c.env.Drift.ReviewBase != nil {
		t.Errorf("a standalone run: Env.ReviewBase nil = %v, Drift.ReviewBase nil = %v; want both nil", c.env.ReviewBase == nil, c.env.Drift.ReviewBase == nil)
	}
	pairLoc := hubLocation(t, "pair", ".")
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
// It tells the list to the Webster deps and the darn writer's table,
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
			name:          "a listed language reaches the Webster deps and the darn writer after its own, and a retired verify_tiers still loads",
			content:       "skills:\n  - scribe:golang-comments\n  - scribe:golang-testing\nverify_tiers:\n  - build first\n  - vet second\nrename_tools:\n  - gopls rename\n",
			gate:          "two",
			wantSkills:    []string{"scribe:golang-comments", "scribe:golang-testing"},
			wantGateTiers: "- tier0:",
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
			content: "skills:\n  - scribe:golang-comments\nrename_tools: [\"\"]\n",
			wantErr: "lym config language",
			wantKey: "rename_tools",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			loc := hubLocation(t, "pair", ".")
			seedDarnHubConfig(t, loc.HubPath, "5")
			languagePath := configengine.ConfigFile(fabriclayout.BoardDir(loc.HubPath), "language")
			if err := os.WriteFile(languagePath, []byte(tt.content), 0o644); err != nil {
				t.Fatalf("WriteFile(%q) = %v; want nil", languagePath, err)
			}
			switch tt.gate {
			case "two":
				writeHubGateConfig(t, loc.HubPath, gateConfigWithTwoTiers())
			case "unloadable":
				writeHubGateConfig(t, loc.HubPath, "tiers: [\n")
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
			writeSamplerConfig(t, loc.HubPath, samplerengine.ConfigTemplate())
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

// TestLoomRerouteCapWayForward_IsRowNeutral proves the reroute-cap clause serves every row's cap halt.
// It names the resume verb and the plan amendment route of a Webster plan conflict.
func TestLoomRerouteCapWayForward_IsRowNeutral(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, want := range []string{`lym loom resume`, "--amends-plan", "lym loom goto --to Plan-Burler-Review", "kind note", "lym loom goto --to Plan-Write"} {
		if !strings.Contains(loomRerouteCapWayForward, want) {
			t.Errorf("loomRerouteCapWayForward = %q; want it to contain %q", loomRerouteCapWayForward, want)
		}
	}
}

// TestLoomRerouteCapWayForward proves that a loom shed rerouting Weave past the cap halts blocked at Weave.
// The told clause names the plan amendment route and the resume.
func TestLoomRerouteCapWayForward(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	dir := t.TempDir()
	statusPath := filepath.Join(dir, "status.json")
	statusLockPath := filepath.Join(dir, "status.lock")
	err := state.UpdateJSON(statusPath, statusLockPath, func(cur shedengine.Status, found bool) (shedengine.Status, error) {
		cur.CurrentProducer = loomshed.NameWeave
		cur.State = shedengine.StateRunning
		return cur, nil
	})
	if err != nil {
		t.Fatalf("seed status: %v", err)
	}
	reroute := funcProducer(func(context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
		return shedengine.Stuck, shedengine.OutputPointer{Reroute: true, Reason: "begin-batch left a new plan-conflict record"}, nil
	})
	shed := &shedengine.Shed{
		Producers: []shedengine.ProducerDef{
			{Name: loomshed.NamePlanBurlerReview, Producer: doneProducer, OnDone: loomshed.NameWeave},
			{Name: loomshed.NameWeave, Producer: reroute, OnReroute: loomshed.NamePlanBurlerReview},
		},
		StatusPath:           statusPath,
		LockPath:             filepath.Join(dir, "run.lock"),
		StatusLockPath:       statusLockPath,
		RerouteCapWayForward: loomRerouteCapWayForward,
	}

	res, err := shed.Run(t.Context())
	if err != nil {
		t.Fatalf("Run() error = %v; want nil", err)
	}
	if res.Outcome != shedengine.RunBlocked || res.HaltedProducer != loomshed.NameWeave {
		t.Fatalf("Run() = %q at %q; want blocked at %q", res.Outcome, res.HaltedProducer, loomshed.NameWeave)
	}
	if !strings.HasPrefix(res.Reason, shedengine.ReasonRerouteCapReached) {
		t.Errorf("Run() reason = %q; want it to start with %q", res.Reason, shedengine.ReasonRerouteCapReached)
	}
	for _, want := range []string{
		"for a Webster plan conflict",
		"--amends-plan",
		`run "lym loom resume"`,
	} {
		if !strings.Contains(res.Reason, want) {
			t.Errorf("Run() reason = %q; want it to contain %q", res.Reason, want)
		}
	}
}

// TestRecordSeedDeps_ReadsTheRunsSeed pins the values Record-Seed's way forward is filled in with.
func TestRecordSeedDeps_ReadsTheRunsSeed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	loc := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "pair", AnchorRel: "."}
	seed := shedrun.Seed{Recipe: shedrun.RecipeJacquard, Driver: shedrun.DriverLLM, Params: map[string]string{"parent": "feature-x"}}
	if err := shedrun.WriteSeed(loc, shedrun.SelfRunID, seed); err != nil {
		t.Fatalf("WriteSeed() = %v; want nil", err)
	}

	deps := recordSeedDeps(loc, runRecord{}, shedrun.SelfRunID, "")

	got, err := deps.ReadSeed()
	want := loomshed.ReseedValues{Recipe: "tapestry", Driver: "llm", Parent: "feature-x"}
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

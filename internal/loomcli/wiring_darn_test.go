// wiring_darn_test.go pins the seams wire fills per recipe seed, and the darn run's routing and Darn-Write status reads.
// A darn, sampler or pawl seed adds its own seams to a tapestry seed's, with the config it reads and its refusals.
// wire resolves no cwd and spawns no process over a hand-built hub.

package loomcli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/samplerengine"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/envkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weaverengine"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// wantDarnLandingCall is the landing call the two-tier gate config renders for the `finalize` key.
const wantDarnLandingCall = "lym gate test --wait --gate finalize"

// wantDarnWriteCall is the call of the `darn-write` key, which alone carries `--stop-on-fail`.
const wantDarnWriteCall = "lym gate test --wait --gate darn-write --stop-on-fail"

// TestWire_RecipeSeams pins the seams wire fills for each recipe seed, and the config each seed reads and refuses.
// A tapestry seed fills every shedrecipe.Env seam but those intentionallyNil lists with a reason.
//
//lym:seam internal/agentconfig#Config
//lym:seam internal/battenshed#FrictionHandOff
//lym:seam internal/battenshed#InnerRunDeps
//lym:seam internal/battenshed#LandDeps
//lym:seam internal/battenshed#PrimeLock
//lym:seam internal/battenshed#RowNoticeDeps
//lym:seam internal/battenshed#SeedChildDeps
//lym:seam internal/battenshed#TeardownDeps
//lym:seam internal/configengine#Dirs
//lym:seam internal/driftengine#Deps
//lym:seam internal/driftengine#Paths
//lym:seam internal/landingshed#Config
//lym:seam internal/landingqueue#BackstopSeams
//lym:seam internal/landingshed#Deps
//lym:seam internal/landingshed#DetachDeps
//lym:seam internal/landingshed#GatherDeps
//lym:seam internal/landingshed#HoldDeps
//lym:seam internal/landingshed#ParentLockDeps
//lym:seam internal/landingshed#PullRequestDeps
//lym:seam internal/loomshed#AheadCheckDeps
//lym:seam internal/loomshed#DependencyAwaitDeps
//lym:seam internal/loomshed#DarnDeps
//lym:seam internal/loomshed#DossierFileDeps
//lym:seam internal/loomshed#GoalApprovalDeps
//lym:seam internal/loomshed#RaddleCheck
//lym:seam internal/loomshed#RaddleFileDeps
//lym:seam internal/loomshed#RaddleWriteDeps
//lym:seam internal/loomshed#RecordWriteDeps
//lym:seam internal/loomshed#RecordSeedDeps
//lym:seam internal/loomshed#PRReworkDeps
//lym:seam internal/loomshed#SamplerDeps
//lym:seam internal/loomshed#VerifyBudget
//lym:seam internal/pawlengine#Deps
//lym:seam internal/pawlengine#Paths
//lym:seam internal/shedadapters#CommandDeps
//lym:seam internal/shedrecipe#Env
//lym:seam internal/shedrecipe#RaddleWriteEnv
//lym:seam internal/shedrecipe#GoalApprovalEnv
//lym:seam internal/shellguard#StrayLymDirs
//lym:seam internal/shuttleengine#Config
//lym:seam internal/weaverengine#Config
//lym:seam internal/weaverengine#Geometry
//lym:seam internal/weaverengine#RenameTooling
//lym:seam internal/weaverengine#RunDeps
//lym:seam internal/weaverengine#StateDeps
func TestWire_RecipeSeams(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("a tapestry seed fills every seam but the listed ones", func(t *testing.T) {
		t.Parallel()
		loc := hubLocation(t, "pair", ".")
		c := &loomCLI{runID: shedrun.SelfRunID}
		if err := c.wire(loc, loc.AnchorPath()); err != nil {
			t.Fatalf("wire() = %v; want nil", err)
		}

		// GateFixer may legally stay nil, but wire must fill it here.
		if c.env.GateFixer == nil {
			t.Error("GateFixer is nil; want it set after wire()")
		}
		if !c.runner.HasReplyProbe() {
			t.Error("runner.HasReplyProbe() = false; want the reply probe wired by wire()")
		}
		if !c.runner.HasGateWaits() {
			t.Error("runner.HasGateWaits() = false; want the gate-wait reader wired by wire()")
		}
		if !c.runner.HasSkillFilter() {
			t.Error("runner.HasSkillFilter() = false; want the task's skill filter wired by wire()")
		}
		nils := envkit.NilSeams(c.env)
		for _, path := range nils {
			if _, ok := intentionallyNil[path]; !ok {
				t.Errorf("c.env.%s is nil after wire(); fill it or list it in intentionallyNil with a reason", path)
			}
		}
		for path := range intentionallyNil {
			if !slices.Contains(nils, path) {
				t.Errorf("intentionallyNil lists c.env.%s but wire() now fills it; remove the entry", path)
			}
		}
	})

	darnSeams := []string{"DarnTable", "Darn.Commit", "Darn.LatestOutcome", "Darn.CommittedRecord", "Darn.BranchCommits", "Darn.ForgetWriterCommit", "Darn.RecordWriterCommit", "Darn.SwitchProfile", "Darn.EarlierSwitch", "TaskChangedPaths", "RecordWrite.ReadEntry", "RecordWrite.ReadStored", "RecordWrite.Commit"}

	t.Run("a darn seed fills the darn seams, the verify source and the attempts", func(t *testing.T) {
		t.Parallel()
		loc := hubLocation(t, "pair", ".")
		// A darn seed has no Plan-Review row, so wire reads no arras.yaml and wires a hub that holds none.
		for _, dir := range []string{loc.AnchorPath(), fabriclayout.BoardDir(loc.HubPath)} {
			if err := os.Remove(configengine.ConfigFile(dir, "arras")); err != nil {
				t.Fatalf("Remove(arras.yaml in %q) = %v; want nil", dir, err)
			}
		}
		writeConfigFile(t, boardConfigFile(loc.HubPath, "darn"), darnConfig("5", "verify_budget_min: 30", "verify_budget_min: 45"))
		writeConfigFile(t, boardConfigFile(loc.HubPath, "gate"), gateConfigWithTwoTiers())
		driftConfig := filepath.Join(fabriclayout.BoardDir(loc.HubPath), "_lym", "config", "drift.yaml")
		if err := os.WriteFile(driftConfig, []byte(driftengine.ConfigTemplate()), 0o644); err != nil {
			t.Fatalf("WriteFile drift.yaml = %v; want nil", err)
		}
		c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeDarn}
		if err := c.wire(loc, loc.AnchorPath()); err != nil {
			t.Fatalf("wire() = %v; want nil", err)
		}

		nils := envkit.NilSeams(c.env)
		for _, seam := range darnSeams {
			for _, nilSeam := range nils {
				if nilSeam == seam {
					t.Errorf("c.env.%s is nil after wire() of a darn seed", seam)
				}
			}
		}
		if c.env.VerifyMergeBase == nil {
			t.Error("c.env.VerifyMergeBase is nil after wire() of a darn seed; want the merge base reader")
		}
		if c.env.DiscussionHistory == nil {
			t.Error("c.env.DiscussionHistory is nil after wire() of a darn seed; want the history seam")
		}
		if c.env.RecordEngine != "RecordWrite" {
			t.Errorf("c.env.RecordEngine = %q after wire() of a darn seed; want RecordWrite", c.env.RecordEngine)
		}
		if got, want := c.env.PatternRecordPath, loomengine.DiscussionDecisionRecord(loc); got != want {
			t.Errorf("c.env.PatternRecordPath = %q after wire() of a darn seed; want %q, so its review rows check the record's PATTERN declarations", got, want)
		}
		if c.env.VerifyTreeScope == nil {
			t.Error("c.env.VerifyTreeScope is nil after wire() of a darn seed; want the tree scope reader")
		}
		if c.env.PreflightBatcher != nil {
			t.Error("c.env.PreflightBatcher is set after wire() of a darn seed; want nil, so a broken batcher.yaml fails no darn Preflight")
		}
		if c.env.PreflightStencils == nil {
			t.Error("c.env.PreflightStencils is nil after wire() of a darn seed; want the writer's stencils check")
		} else if err := c.env.PreflightStencils(); err != nil {
			t.Errorf("c.env.PreflightStencils() = %v; want nil, since a value fills every marker of the shipped writer stencils", err)
		}
		if got, want := c.env.RecordWrite.RecordPath, loomengine.DiscussionDecisionRecord(loc); got != want {
			t.Errorf("c.env.RecordWrite.RecordPath = %q; want %q", got, want)
		}
		if got, want := c.env.RecordWrite.SupportLogPath, loomengine.DiscussionSupportLog(loc); got != want {
			t.Errorf("c.env.RecordWrite.SupportLogPath = %q; want %q", got, want)
		}
		if got, want := c.env.RecordWrite.DiscussionDir, loomengine.DiscussionDir(loc); got != want {
			t.Errorf("c.env.RecordWrite.DiscussionDir = %q; want %q", got, want)
		}
		for _, path := range []struct{ field, got, want string }{
			{"RecordPath", c.env.Darn.RecordPath, loomengine.DiscussionDecisionRecord(loc)},
			{"SupportLogPath", c.env.Darn.SupportLogPath, loomengine.DiscussionSupportLog(loc)},
			{"StopMarkerPath", c.env.Darn.StopMarkerPath, shedrun.StopMarker(loc, c.runID)},
			{"ConditionStopMarkerPath", c.env.Darn.ConditionStopMarkerPath, shedrun.ConditionStopMarker(loc, c.runID)},
			{"ProfileSwitchMarkerPath", c.env.Darn.ProfileSwitchMarkerPath, shedrun.ProfileSwitchMarker(loc, c.runID)},
		} {
			if path.got != path.want {
				t.Errorf("c.env.Darn.%s = %q; want %q", path.field, path.got, path.want)
			}
		}
		// The Drift agents read the task from the decision record, never the board entry, in a darn run.
		expect, err := c.env.Drift.ExpectTable(filepath.Join(t.TempDir(), "listing.yaml"))
		if err != nil {
			t.Fatalf("c.env.Drift.ExpectTable() = _, %v; want nil", err)
		}
		if reading := expect.Values["subject_reading"]; !strings.Contains(reading, loomengine.DiscussionDecisionRecord(loc)) || strings.Contains(reading, "lym board get") {
			t.Errorf("Drift expect subject reading = %q; want the decision record and no board entry read", reading)
		}
		if c.env.DarnVerifyAttempts != 5 {
			t.Errorf("c.env.DarnVerifyAttempts = %d; want 5", c.env.DarnVerifyAttempts)
		}
		if got, want := c.env.GateFindingsFile("Darn-Write"), shedrun.GateFindingsFile(loc, c.runID, "Darn-Write"); got != want {
			t.Errorf("c.env.GateFindingsFile(\"Darn-Write\") = %q; want %q", got, want)
		}
		if segment := c.env.Segments["Code-Review"]; segment.MaxBounces != 1 || segment.ConfigFile != "loom.yaml" {
			t.Errorf("Segments[Code-Review] = %+v; want loom.yaml's template budget 1", segment)
		}
		if _, ok := c.env.Segments["Darn-Review"]; ok {
			t.Error("a darn seed filled a Darn-Review segment; want the perch to be loom's Code-Review")
		}
		if command, err := c.env.VerifyCommand("finalize"); err != nil || command != wantDarnLandingCall {
			t.Errorf("c.env.VerifyCommand(finalize) = %q, %v; want the landing call %q, nil", command, err, wantDarnLandingCall)
		}
		for key, want := range map[string]string{"darn-write": wantDarnWriteCall, "code-burler-fix": "lym gate test --wait --gate code-burler-fix"} {
			if command, err := c.env.VerifyCommand(key); err != nil || command != want {
				t.Errorf("c.env.VerifyCommand(%s) = %q, %v; want %q, nil", key, command, err, want)
			}
		}
		if budget := c.env.VerifyBudget; budget.Limit != 45*time.Minute || budget.Notify == nil {
			t.Errorf("c.env.VerifyBudget = limit %v, Notify nil %v; want darn.yaml's 45 minutes and a Notify", budget.Limit, budget.Notify == nil)
		}
		// A switch that went on past an interrupted writer run would have the next writer resume that session.
		retireErr := errors.New("run root unreadable")
		c.retireRuns = func() (int, error) { return 0, retireErr }
		if err := c.env.Darn.SwitchProfile("two designs"); !errors.Is(err, retireErr) {
			t.Errorf("c.env.Darn.SwitchProfile() = %v; want it to set aside the interrupted runs first and return %v", err, retireErr)
		}
	})

	wireDarnHub := func(t *testing.T) *loomCLI {
		t.Helper()
		loc := hubLocation(t, "pair", ".")
		writeConfigFile(t, boardConfigFile(loc.HubPath, "darn"), darnConfig("3"))
		writeConfigFile(t, boardConfigFile(loc.HubPath, "gate"), gateConfigWithTwoTiers())
		c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeDarn}
		if err := c.wire(loc, loc.AnchorPath()); err != nil {
			t.Fatalf("wire() = %v; want nil", err)
		}
		return c
	}

	t.Run("the wired stencils check refuses a marker of the writer stencil no value fills", func(t *testing.T) {
		t.Parallel()
		c := wireDarnHub(t)
		stencilsDir := c.runDeps.Geom.StencilsDir
		body, err := stencilstore.Read(stencilsDir, "darn-template-write")
		if err != nil {
			t.Fatalf("stencilstore.Read() = %v; want nil", err)
		}
		path := stencilstore.Path(stencilsDir, "darn-template-write")
		if err := os.WriteFile(path, append(body, []byte("\n{{.unfilled_marker}}\n")...), 0o644); err != nil {
			t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
		}

		err = c.env.PreflightStencils()
		if err == nil {
			t.Fatal("c.env.PreflightStencils() = nil; want a refusal of the unfilled marker")
		}
		for _, want := range []string{`seat "darn"`, `"darn-template-write"`, "unfilled_marker"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("c.env.PreflightStencils() = %q; want it to contain %q", err.Error(), want)
			}
		}
	})

	t.Run("the wired stencils check names the table build when the table cannot be built", func(t *testing.T) {
		t.Parallel()
		loc := hubLocation(t, "pair", ".")
		writeConfigFile(t, boardConfigFile(loc.HubPath, "darn"), darnConfig("3", "writer: opus[medium]", "writer: nosuchalias[medium]"))
		writeConfigFile(t, boardConfigFile(loc.HubPath, "gate"), gateConfigWithTwoTiers())
		c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeDarn}
		if err := c.wire(loc, loc.AnchorPath()); err != nil {
			t.Fatalf("wire() = %v; want nil", err)
		}

		err := c.env.PreflightStencils()
		if err == nil {
			t.Fatal("c.env.PreflightStencils() = nil; want a refusal of the unresolvable writer model-spec")
		}
		for _, want := range []string{"build the darn writer table", "way forward"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("c.env.PreflightStencils() = %q; want it to contain %q", err.Error(), want)
			}
		}
	})

	t.Run("the wired stencils check keeps a newer stencil's own way forward and adds the config clause to any other build error", func(t *testing.T) {
		t.Parallel()
		const configClause = "fix the config or model spec it names"
		newer := &stencilstore.NewerBoardCopyError{Stencil: "darn-fragment-make-change-gated", WrittenBy: "newer-build", Running: "running-build"}
		tests := []struct {
			name             string
			err              error
			wantConfigClause bool
		}{
			{name: "a stencil a newer build wrote keeps its own way forward alone", err: fmt.Errorf("darn: DarnTable: Step 4 list: %w", newer)},
			{name: "a failed read of the entry's labels keeps its own way forward alone", err: entryLabelsError{errors.New("the entry's labels: read failed; way forward: check the board, then re-step")}},
			{name: "any other build error gains the config or model-spec way forward", err: errors.New("darn: DarnTable: writer model-spec: unknown alias"), wantConfigClause: true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				c := wireDarnHub(t)
				c.env.DarnTable = func(loomshed.DarnTold) (seatengine.Table, error) { return seatengine.Table{}, tt.err }

				got := c.env.PreflightStencils()

				if !errors.Is(got, tt.err) {
					t.Fatalf("c.env.PreflightStencils() = %v; want it to wrap %v", got, tt.err)
				}
				if has := strings.Contains(got.Error(), configClause); has != tt.wantConfigClause {
					t.Errorf("c.env.PreflightStencils() = %q; want the config clause %v", got.Error(), tt.wantConfigClause)
				}
				if n := strings.Count(got.Error(), "way forward:"); n != 1 {
					t.Errorf("c.env.PreflightStencils() = %q names %d ways forward; want 1", got.Error(), n)
				}
			})
		}
	})

	t.Run("the wired stencils check refuses a conditional fragment that is missing though no run reads it yet", func(t *testing.T) {
		t.Parallel()
		c := wireDarnHub(t)
		path := stencilstore.Path(c.runDeps.Geom.StencilsDir, "darn-fragment-bug-entry")
		if err := os.Remove(path); err != nil {
			t.Fatalf("Remove(%q) = %v; want nil", path, err)
		}

		err := c.env.PreflightStencils()
		if err == nil || !strings.Contains(err.Error(), "darn-fragment-bug-entry") {
			t.Errorf("c.env.PreflightStencils() = %v; want a refusal naming darn-fragment-bug-entry", err)
		}
	})

	t.Run("with a tree listed the verify gate's told command stays the row key's whole call", func(t *testing.T) {
		t.Parallel()
		loc := hubLocation(t, "pair", ".")
		writeConfigFile(t, boardConfigFile(loc.HubPath, "darn"), darnConfig("3", "tree_scope: {}", `tree_scope: {"docs": ""}`))
		writeConfigFile(t, boardConfigFile(loc.HubPath, "gate"), gateConfigWithTwoTiers())
		c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeDarn}
		if err := c.wire(loc, loc.AnchorPath()); err != nil {
			t.Fatalf("wire() = %v; want nil", err)
		}
		if command, err := c.env.VerifyCommand("finalize"); err != nil || command != wantDarnLandingCall {
			t.Errorf("c.env.VerifyCommand(finalize) = %q, %v; want the landing call %q, nil", command, err, wantDarnLandingCall)
		}
	})

	t.Run("the writer's Step 4 list follows the hub's gate config, its fixer and its pair slug", func(t *testing.T) {
		t.Parallel()

		// The writer's prompt drops its gate runs only for a pair run whose gate_fixer holds a model-spec.
		const (
			gatedNoGateStep = "3. Run no `lym gate test` yourself"
			ungatedTestStep = "3. Test with `lym gate test` after the last edit of each commit"
		)
		tests := []struct {
			name       string
			gateConfig string
			// fixerOff turns darn.gate_fixer off, so the writer is ungated and names no measuring call.
			fixerOff bool
			// omitGateConfig leaves the hub with no gate.yaml.
			omitGateConfig bool
			// omitOriginRecord leaves the run with no pair slug.
			omitOriginRecord bool
			// wantInStep and wantNotInStep are texts the Step 4 list holds and lacks.
			wantInStep    []string
			wantNotInStep []string
			// wantErr is a part of the error the table build fails with, empty for a table that builds.
			wantErr string
		}{
			{
				name:          "a darn-write tier that takes no {args} still builds the table of an ungated writer",
				gateConfig:    strings.Replace(gateConfigWithTwoTiers(), `  tier0: {command: "go test -json {targets} {args}"`, `  tier0: {command: "go test -json {targets}"`, 1),
				fixerOff:      true,
				wantInStep:    []string{ungatedTestStep},
				wantNotInStep: []string{gatedNoGateStep},
			},
			{
				name:             "a run with no pair slug and a fixer stays ungated",
				gateConfig:       gateConfigWithTwoTiers(),
				omitOriginRecord: true,
				wantInStep:       []string{ungatedTestStep},
				wantNotInStep:    []string{gatedNoGateStep},
			},
			{
				name:           "an absent gate.yaml fails the table of a gated writer",
				omitGateConfig: true,
				wantErr:        "gate config absent",
			},
			{
				name:       "a darn-write tier that takes no {args} fails the table of a gated writer",
				gateConfig: strings.Replace(gateConfigWithTwoTiers(), `  tier0: {command: "go test -json {targets} {args}"`, `  tier0: {command: "go test -json {targets}"`, 1),
				wantErr:    "gates.darn-write lists tier0, whose command holds no {args}",
			},
			{
				name:          "a darn-write tier that takes targets names the target, and a pair run with a fixer drops its own gate runs",
				gateConfig:    gateConfigWithTwoTiers(),
				wantInStep:    []string{"`lym gate test --gate darn-write <its package or test project> -- <args>`", gatedNoGateStep},
				wantNotInStep: []string{ungatedTestStep, "IsTestProject"},
			},
			{
				name: "a darn-write tier that takes no targets names none, and a vstest tier brings the lines on a project that ran no test",
				gateConfig: strings.Replace(gateConfigWithTwoTiers(),
					`  tier0: {command: "go test -json {targets} {args}", all_targets: ./..., timeout_min: 60, counter: go-json}`,
					`  tier0: {command: "dotnet test All.sln {args}", all_targets: ./..., timeout_min: 60, counter: vstest}`, 1),
				wantInStep: []string{"`lym gate test --gate darn-write -- <args>`", "IsTestProject"},
			},
			{
				name: "a tier3 that is not billed has the writer run one named test of it with no leave asked",
				gateConfig: strings.Replace(gateConfigWithTwoTiers(), "tiers:\n  tier0:",
					"tiers:\n  tier3: {command: \"dotnet test All.sln {filter} {args}\", timeout_min: 60, counter: vstest, billed: false}\n  tier0:", 1),
				wantInStep:    []string{"`lym gate test --tier 3 --all -- --filter 'FullyQualifiedName=<Namespace.Class.Method>'`"},
				wantNotInStep: []string{"operator's leave"},
			},
			{
				name: "a tier3 the config says nothing of has the writer ask for leave",
				gateConfig: strings.Replace(gateConfigWithTwoTiers(), "tiers:\n  tier0:",
					"tiers:\n  tier3: {command: \"dotnet test All.sln {filter} {args}\", timeout_min: 60, counter: vstest}\n  tier0:", 1),
				wantInStep:    []string{"operator's leave"},
				wantNotInStep: []string{"lym gate test --tier 3"},
			},
			{
				name:       "a darn-write key that lists an undeclared tier fails the table",
				gateConfig: strings.Replace(gateConfigWithTwoTiers(), "  darn-write: {tiers: [0], scope: own}", "  darn-write: {tiers: [0, 7], scope: own}", 1),
				wantErr:    "gates.darn-write lists tier7, which the hub does not declare",
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				loc := hubLocation(t, "pair", ".")
				var replacements []string
				if tt.fixerOff {
					replacements = []string{"gate_fixer: sonnet[medium]", `gate_fixer: ""`}
				}
				writeConfigFile(t, boardConfigFile(loc.HubPath, "darn"), darnConfig("3", replacements...))
				if !tt.omitGateConfig {
					writeConfigFile(t, boardConfigFile(loc.HubPath, "gate"), tt.gateConfig)
				}
				if !tt.omitOriginRecord {
					recordPath := fabricengine.OriginRecordPath(loc)
					if err := os.MkdirAll(filepath.Dir(recordPath), 0o755); err != nil {
						t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(recordPath), err)
					}
					if err := os.WriteFile(recordPath, []byte("{}"), 0o644); err != nil {
						t.Fatalf("WriteFile(%q) = %v; want nil", recordPath, err)
					}
				}
				c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeDarn}
				if err := c.wire(loc, loc.AnchorPath()); err != nil {
					t.Fatalf("wire() = %v; want nil", err)
				}

				table, err := c.env.DarnTable(loomshed.DarnTold{})

				if tt.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
						t.Errorf("c.env.DarnTable() = _, %v; want an error holding %q", err, tt.wantErr)
					}
					return
				}
				if err != nil {
					t.Fatalf("c.env.DarnTable() = _, %v; want nil", err)
				}
				step := table.Values["make_change"]
				for _, want := range tt.wantInStep {
					if !strings.Contains(step, want) {
						t.Errorf("Step 4 list = %q; want it to hold %q", step, want)
					}
				}
				for _, absent := range tt.wantNotInStep {
					if strings.Contains(step, absent) {
						t.Errorf("Step 4 list = %q; want it not to hold %q", step, absent)
					}
				}
			})
		}
	})

	t.Run("a local loom override sets a darn run's perch budget and hard cap", func(t *testing.T) {
		t.Parallel()
		loc := hubLocation(t, "pair", ".")
		writeConfigFile(t, boardConfigFile(loc.HubPath, "darn"), darnConfig("3"))
		localPath := configengine.LocalFile(loc.AnchorPath(), "loom")
		if err := os.MkdirAll(filepath.Dir(localPath), 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(localPath), err)
		}
		if err := os.WriteFile(localPath, []byte("code: {max_bounces: 2, hard_max_bounces: 3}\n"), 0o644); err != nil {
			t.Fatalf("WriteFile(%q) = %v; want nil", localPath, err)
		}
		c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeDarn}
		if err := c.wire(loc, loc.AnchorPath()); err != nil {
			t.Fatalf("wire() = %v; want nil", err)
		}
		segment := c.env.Segments["Code-Review"]
		if segment.MaxBounces != 2 || segment.MaxBouncesKey != "loom.code.max_bounces" || segment.HardMaxBounces != 3 || segment.HardMaxBouncesKey != "loom.code.hard_max_bounces" || segment.ConfigFile != "loom.yaml" {
			t.Errorf("Segments[Code-Review] = %+v; want the local budget 2 and hard cap 3 under their code keys in loom.yaml", segment)
		}
	})

	t.Run("a loom seed fills the record seams, leaves the darn seams nil and reads the merge base only over a recorded parent branch", func(t *testing.T) {
		t.Parallel()
		loc := hubLocation(t, "pair", ".")
		c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeTapestry}
		if err := c.wire(loc, loc.AnchorPath()); err != nil {
			t.Fatalf("wire() = %v; want nil", err)
		}
		if c.env.DiscussionHistory == nil || c.env.RecordEngine != "DiscussionWrite" {
			t.Errorf("a loom seed left DiscussionHistory nil = %v, RecordEngine = %q; want the history seam and DiscussionWrite", c.env.DiscussionHistory == nil, c.env.RecordEngine)
		}
		if c.env.DarnTable != nil || c.env.Darn.Commit != nil || c.env.VerifyMergeBase != nil || c.env.VerifyTreeScope != nil || c.env.DarnVerifyAttempts != 0 {
			t.Errorf("a loom seed filled a darn seam: DarnTable nil = %v, Darn.Commit nil = %v, VerifyMergeBase nil = %v, VerifyTreeScope nil = %v, DarnVerifyAttempts = %d", c.env.DarnTable == nil, c.env.Darn.Commit == nil, c.env.VerifyMergeBase == nil, c.env.VerifyTreeScope == nil, c.env.DarnVerifyAttempts)
		}

		// Over an origin record the merge base reader is told, in the round form.
		recordPath := fabricengine.OriginRecordPath(loc)
		if err := os.MkdirAll(filepath.Dir(recordPath), 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(recordPath), err)
		}
		if err := os.WriteFile(recordPath, []byte("{}"), 0o644); err != nil {
			t.Fatalf("WriteFile(%q) = %v; want nil", recordPath, err)
		}
		recorded := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeTapestry}
		if err := recorded.wire(loc, loc.AnchorPath()); err != nil {
			t.Fatalf("wire() over an origin record = %v; want nil", err)
		}
		if recorded.env.VerifyMergeBase == nil || recorded.env.VerifyTreeScope != nil {
			t.Errorf("a loom seed over an origin record: VerifyMergeBase nil = %v, VerifyTreeScope nil = %v; want the reader set and the round form", recorded.env.VerifyMergeBase == nil, recorded.env.VerifyTreeScope == nil)
		}
	})

	t.Run("a darn.yaml refusal names the hub config way forward, or the editor one for a malformed tree key", func(t *testing.T) {
		t.Parallel()
		loc := hubLocation(t, "pair", ".")
		c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeDarn}
		err := c.wire(loc, loc.AnchorPath())
		if err == nil || !strings.HasSuffix(err.Error(), hubConfigWayForward) {
			t.Errorf("wire() with no darn.yaml error = %v; want it to end with %q", err, hubConfigWayForward)
		}

		writeConfigFile(t, boardConfigFile(loc.HubPath, "darn"), darnConfig("3", "tree_scope: {}", `tree_scope: {"./tools": ""}`))
		malformed := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeDarn}
		err = malformed.wire(loc, loc.AnchorPath())
		if err == nil {
			t.Fatal("wire() of a darn seed with a malformed tree key = nil; want a refusal")
		}
		for _, want := range []string{"./tools", "lym config darn's editor", "then re-run the lym command that refused"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("wire() error = %q; want it to contain %q", err.Error(), want)
			}
		}
		if strings.Contains(err.Error(), hubConfigWayForward) {
			t.Errorf("wire() error = %q; want no hub config way forward, which cannot clear the key", err.Error())
		}
	})

	// The sampler seams that need reed's strand table are left to wireLanding.
	t.Run("a sampler seed fills the sampler seams, the tree scope and the attempts", func(t *testing.T) {
		t.Parallel()
		loc := hubLocation(t, "pair", ".")
		writeConfigFile(t, boardConfigFile(loc.HubPath, "darn"), darnConfig("5"))
		writeConfigFile(t, boardConfigFile(loc.HubPath, "gate"), gateConfigWithTwoTiers())
		writeConfigFile(t, boardConfigFile(loc.HubPath, "sampler"), samplerengine.ConfigTemplate())
		if err := configengine.Set(configengine.Dirs{Board: fabriclayout.BoardDir(loc.HubPath)}, samplerengine.ConfigSpec(), configengine.LayerDefault, []yamlengine.KV{{Key: "land", Value: "false"}}); err != nil {
			t.Fatalf("configengine.Set(sampler.land) = %v; want nil", err)
		}
		c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeSampler}
		if err := c.wire(loc, loc.AnchorPath()); err != nil {
			t.Fatalf("wire() = %v; want nil", err)
		}
		// lym alone decides sampler.land, so the written value is not read outside a review pair.
		if land, err := c.env.Setting("sampler", "land"); err != nil || land != true {
			t.Errorf("Setting(sampler, land) with a written false = %v, %v; want true, nil", land, err)
		}

		sampler := c.env.Sampler
		for _, seam := range []struct {
			name string
			set  bool
		}{
			{"Spec", sampler.Spec != nil},
			{"Stamp", sampler.Stamp != nil},
			{"DirtyPaths", sampler.DirtyPaths != nil},
			{"CheckRecord", sampler.CheckRecord != nil},
			{"MailAgent", sampler.MailAgent != nil},
			{"PauseCovered", sampler.PauseCovered != nil},
			{"Now", sampler.Now != nil},
			{"Sleep", sampler.Sleep != nil},
		} {
			if !seam.set {
				t.Errorf("c.env.Sampler.%s is nil after wire() of a sampler seed", seam.name)
			}
		}
		if got, want := sampler.RecordPath, shedrun.SamplerRecord(loc, c.runID); got != want {
			t.Errorf("c.env.Sampler.RecordPath = %q; want %q", got, want)
		}
		if got, want := sampler.RecordLockPath, shedrun.SamplerRecordLock(loc, c.runID); got != want {
			t.Errorf("c.env.Sampler.RecordLockPath = %q; want %q", got, want)
		}
		if sampler.Sessions != nil || sampler.SessionLive != nil || sampler.RegisterSession != nil || sampler.Watch != nil {
			t.Errorf("wire() of a sampler seed filled a wireLanding seam: Sessions nil = %v, SessionLive nil = %v, RegisterSession nil = %v, Watch nil = %v", sampler.Sessions == nil, sampler.SessionLive == nil, sampler.RegisterSession == nil, sampler.Watch == nil)
		}
		if c.env.VerifyTreeScope == nil || c.env.VerifyMergeBase == nil {
			t.Errorf("a sampler seed: VerifyTreeScope nil = %v, VerifyMergeBase nil = %v; want both set, the tree scope darn's", c.env.VerifyTreeScope == nil, c.env.VerifyMergeBase == nil)
		}
		if c.env.DarnVerifyAttempts != 5 {
			t.Errorf("c.env.DarnVerifyAttempts = %d; want darn.yaml's 5", c.env.DarnVerifyAttempts)
		}
		if c.env.DarnTable != nil {
			t.Error("c.env.DarnTable is set after wire() of a sampler seed; want nil, since the recipe has no Darn-Write row")
		}

		if stamp, err := sampler.Stamp(); err != nil || stamp != 0 {
			t.Errorf("Sampler.Stamp() with no status file = %d, %v; want 0, nil", stamp, err)
		}
		statusPath, statusLock := shedrun.StatusFile(loc, c.runID), shedrun.StatusLock(loc, c.runID)
		if err := os.MkdirAll(filepath.Dir(statusLock), 0o755); err != nil {
			t.Fatal(err)
		}
		status := shedengine.Status{
			CurrentProducer: loomshed.NameSamplerSession,
			State:           shedengine.StateRunning,
			History: []shedengine.HistoryEntry{
				{Producer: loomshed.NameRecordWrite, Outcome: shedengine.Done},
				{Producer: loomshed.NameDriftExpect, Outcome: shedengine.OutcomeSkipped},
			},
		}
		if err := state.WriteJSON(statusPath, statusLock, status); err != nil {
			t.Fatalf("state.WriteJSON() = %v; want nil", err)
		}
		if stamp, err := sampler.Stamp(); err != nil || stamp != 1 {
			t.Errorf("Sampler.Stamp() after Drift-Expect is Skipped = %d, %v; want 1, nil", stamp, err)
		}
	})

	t.Run("a malformed sampler.yaml is refused naming the key and the editor", func(t *testing.T) {
		t.Parallel()
		loc := hubLocation(t, "pair", ".")
		writeConfigFile(t, boardConfigFile(loc.HubPath, "darn"), darnConfig("5"))
		writeConfigFile(t, boardConfigFile(loc.HubPath, "sampler"), strings.Replace(samplerengine.ConfigTemplate(), "agent: opus[high]", `agent: "opus[[bad"`, 1))
		c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeSampler}
		err := c.wire(loc, loc.AnchorPath())
		if err == nil {
			t.Fatal("wire() of a sampler seed with a malformed agent = nil; want a refusal")
		}
		for _, want := range []string{"agent", "lym config sampler", "lym loom resume"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("wire() error = %q; want it to contain %q", err.Error(), want)
			}
		}
	})

	t.Run("only a recipe with a Plan-Write row tells the Drift expect agent a plan directory", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name       string
			recipe     string
			wantHasDir bool
		}{
			{name: "sampler", recipe: shedrun.RecipeSampler},
			{name: "darn", recipe: shedrun.RecipeDarn},
			{name: "tapestry", recipe: shedrun.RecipeTapestry, wantHasDir: true},
		}
		// One hub serves every recipe, which wire reads without writing, so the rows run in turn.
		loc := hubLocation(t, "pair", ".")
		writeConfigFile(t, boardConfigFile(loc.HubPath, "darn"), darnConfig("3"))
		writeConfigFile(t, boardConfigFile(loc.HubPath, "gate"), gateConfigWithTwoTiers())
		writeConfigFile(t, boardConfigFile(loc.HubPath, "drift"), driftengine.ConfigTemplate())
		writeConfigFile(t, boardConfigFile(loc.HubPath, "sampler"), samplerengine.ConfigTemplate())
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				c := &loomCLI{runID: shedrun.SelfRunID, recipe: tt.recipe}
				if err := c.wire(loc, loc.AnchorPath()); err != nil {
					t.Fatalf("wire() = %v; want nil", err)
				}
				expect, err := c.env.Drift.ExpectTable(filepath.Join(t.TempDir(), "listing.yaml"))
				if err != nil {
					t.Fatalf("c.env.Drift.ExpectTable() = _, %v; want nil", err)
				}
				reading := expect.Values["plan_reading"]
				planDir := planparser.PlanDir(loc.AnchorPath())
				if got := strings.Contains(reading, planDir); got != tt.wantHasDir {
					t.Errorf("plan_reading of a %s run = %q; want the plan directory %q present = %v", tt.name, reading, planDir, tt.wantHasDir)
				}
				if !tt.wantHasDir && !strings.HasPrefix(reading, "none:") {
					t.Errorf("plan_reading of a %s run = %q; want it to say the run has no plan", tt.name, reading)
				}
			})
		}
	})

	t.Run("a pawl seed fills the Pawl seams and routes its six rows with no reroute edge", func(t *testing.T) {
		t.Parallel()
		loc := hubLocation(t, "pair", ".")
		c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipePawl}
		if err := c.wire(loc, loc.AnchorPath()); err != nil {
			t.Fatalf("wire() = %v; want nil", err)
		}

		for _, nilSeam := range envkit.NilSeams(c.env) {
			if strings.HasPrefix(nilSeam, "Pawl") {
				t.Errorf("c.env.%s is nil after wire() of a pawl seed", nilSeam)
			}
		}
		if got, want := c.env.Pawl.Slug, "pair"; got != want {
			t.Errorf("c.env.Pawl.Slug = %q; want %q", got, want)
		}

		wantRecord := loomengine.ProjectDecisionRecord(loc, "pair")
		if c.env.DecisionRecordPath != wantRecord || c.env.SupportLogPath != loomengine.ProjectSupportLog(loc, "pair") {
			t.Errorf("c.env record = %q, support log = %q; want the project record %q and its support log", c.env.DecisionRecordPath, c.env.SupportLogPath, wantRecord)
		}
		if c.env.PatternRecordPath != "" {
			t.Errorf("c.env.PatternRecordPath = %q; want none for a beam's project record", c.env.PatternRecordPath)
		}
		if got := c.env.RecordWrite; got.RecordPath != wantRecord || got.SupportLogPath != loomengine.ProjectSupportLog(loc, "pair") || got.DiscussionDir != loomengine.ProjectDir(loc, "pair") {
			t.Errorf("c.env.RecordWrite = %q, %q, %q; want the project record, its support log and the project directory", got.RecordPath, got.SupportLogPath, got.DiscussionDir)
		}
		c.parentName = "tst:b:orch"
		arbiter, err := c.arbiterDepsFor()
		if err != nil {
			t.Fatalf("arbiterDepsFor() = %v; want nil", err)
		}
		if got, tackler := arbiter.Prompt.ParentName, c.tacklerPrompt().ParentName; got != "tst:b:orch" || tackler != "tst:b:orch" {
			t.Errorf("arbiter and tackler prompt ParentName = %q, %q; want the run's parent orch tst:b:orch", got, tackler)
		}
		if arbiter.Prompt.DecisionRecordPath != wantRecord || arbiter.Prompt.SupportLogPath != loomengine.ProjectSupportLog(loc, "pair") {
			t.Errorf("arbiter prompt record = %q, support log = %q; want the project record %q and its support log", arbiter.Prompt.DecisionRecordPath, arbiter.Prompt.SupportLogPath, wantRecord)
		}
		if want := hubgeom.PawlPaths(loc); c.env.Pawl.Paths != want {
			t.Errorf("c.env.Pawl.Paths = %+v; want %+v", c.env.Pawl.Paths, want)
		}
		if len(c.env.Pawl.Steps) != 1 {
			t.Errorf("c.env.Pawl.Steps = %d steps; want the one beam-up step", len(c.env.Pawl.Steps))
		}
		routing, err := c.recipeRouting()
		if err != nil {
			t.Fatalf("recipeRouting() = %v; want nil", err)
		}
		var rows []string
		for _, producer := range routing.Producers {
			rows = append(rows, producer.Name)
			if producer.OnReroute != "" {
				t.Errorf("row %q OnReroute = %q; want none", producer.Name, producer.OnReroute)
			}
		}
		if want := []string{"Preflight", "Record-Write", "Beam-Up", "Beam-Await", "Finalize", "Beam-Down"}; strings.Join(rows, ",") != strings.Join(want, ",") {
			t.Errorf("recipeRouting() rows = %v; want %v", rows, want)
		}
	})

	t.Run("the landing deps of a pawl run halt a spent fixer, and every loom run judges an escalate first", func(t *testing.T) {
		t.Parallel()
		loc := hubLocation(t, "pair", ".")
		runner := &shuttleengine.Runner{}
		runner.SetPause(pauserecord.Geometry{RecordPath: filepath.Join(t.TempDir(), "pause.json"), Slug: loc.WorktreeName})
		lock := parentLockDeps(loc, shedrun.SelfRunID, "", "")

		tests := []struct {
			recipe                  string
			wantLandBlockers        bool
			wantEscalateJudgedFirst bool
		}{
			{shedrun.RecipeTapestry, false, true},
			{shedrun.RecipeDarn, false, true},
			{shedrun.RecipePawl, true, true},
		}
		for _, tt := range tests {
			deps := landingDeps(
				loc,
				tt.recipe,
				weaverengine.Geometry{RunDir: "/weaver", StencilsDir: "/stencils"},
				"task/foo",
				"main",
				true,
				modelspec.Registry{},
				runner,
				landingshed.Config{Squash: true},
				"parent-session",
				nil,
				func() (string, error) { return "", nil },
				planVerifySource(loc),
				lock,
			)
			if (deps.LandBlockers != nil) != tt.wantLandBlockers {
				t.Errorf("%s: LandBlockers set = %v; want %v", tt.recipe, deps.LandBlockers != nil, tt.wantLandBlockers)
			}
			if deps.EscalateJudgedFirst != tt.wantEscalateJudgedFirst {
				t.Errorf("%s: EscalateJudgedFirst = %v; want %v", tt.recipe, deps.EscalateJudgedFirst, tt.wantEscalateJudgedFirst)
			}
			wantRecord := loomengine.DiscussionDecisionRecord(loc)
			if tt.recipe == shedrun.RecipePawl {
				wantRecord = loomengine.ProjectDecisionRecord(loc, "pair")
			}
			if deps.DecisionRecordPath != wantRecord {
				t.Errorf("%s: DecisionRecordPath = %q; want %q", tt.recipe, deps.DecisionRecordPath, wantRecord)
			}
			if tt.recipe == shedrun.RecipePawl {
				if deps.TraceFailure != nil {
					t.Error("pawl: TraceFailure is set; want nil")
				}
				if deps.PlanDir != "" {
					t.Errorf("pawl: PlanDir = %q; want none", deps.PlanDir)
				}
				if !deps.IsTestFile("pkg/widget_test.go") {
					t.Error("pawl: IsTestFile(pkg/widget_test.go) = false; want a test file of any language")
				}
			}
		}
	})
}

func TestRecipeRouting(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		recipe  string
		wantRow string
		absent  string
	}{
		{shedrun.RecipeTapestry, loomshed.NameWeave, loomshed.NameDarnWrite},
		{"", loomshed.NameWeave, loomshed.NameDarnWrite},
		{shedrun.RecipeDarn, loomshed.NameDarnWrite, loomshed.NameWeave},
		{shedrun.RecipePawl, loomshed.NameFinalize, loomshed.NameCodeBouncer},
	}
	for _, tt := range tests {
		t.Run("recipe "+tt.recipe, func(t *testing.T) {
			t.Parallel()
			c := &loomCLI{recipe: tt.recipe}
			c.cfg.Review.MaxBounces, c.cfg.Review.HardMaxBounces = 3, 4
			routing, err := c.recipeRouting()
			if err != nil {
				t.Fatalf("recipeRouting() = %v; want nil", err)
			}
			rows := map[string]bool{}
			for _, p := range routing.Producers {
				rows[p.Name] = true
			}
			if !rows[tt.wantRow] || rows[tt.absent] {
				t.Errorf("recipeRouting() rows = %v; want %q and not %q", rows, tt.wantRow, tt.absent)
			}
		})
	}
}

func TestLatestDarnOutcome(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name   string
		status *shedengine.Status
		// findingsKept writes the row's gate findings file before the read.
		findingsKept bool
		// findingsWritten, when set, is the RFC 3339 time the kept findings file was last written.
		findingsWritten string
		wantFound       bool
		want            loomshed.DarnOutcome
		// wantFindings expects the outcome to name the kept findings file.
		wantFindings bool
		// invalidPath gives the findings path a NUL byte, so stat fails with an invalid-argument error on every platform.
		invalidPath bool
		wantErr     bool
	}{
		{name: "absent status file"},
		{name: "no Darn-Write entry", status: &shedengine.Status{History: []shedengine.HistoryEntry{{Producer: loomshed.NamePreflight, Outcome: shedengine.Done}}}},
		{
			name:      "latest Darn-Write entry of a run that moved on, with no findings kept",
			status:    &shedengine.Status{CurrentProducer: loomshed.NameFinalize, State: shedengine.StateRunning, Error: "stale", History: []shedengine.HistoryEntry{{Producer: loomshed.NameDarnWrite, Outcome: shedengine.Stuck}, {Producer: loomshed.NameDarnWrite, Outcome: shedengine.Done}}},
			wantFound: true,
			want:      loomshed.DarnOutcome{Outcome: shedengine.Done},
		},
		{
			name:         "a Done latest entry names no findings file an earlier halt kept",
			status:       &shedengine.Status{CurrentProducer: loomshed.NameFinalize, State: shedengine.StateRunning, History: []shedengine.HistoryEntry{{Producer: loomshed.NameDarnWrite, Outcome: shedengine.Stuck}, {Producer: loomshed.NameDarnWrite, Outcome: shedengine.Done}}},
			findingsKept: true,
			wantFound:    true,
			want:         loomshed.DarnOutcome{Outcome: shedengine.Done},
		},
		{
			name:         "a resumed run, its error cleared, names the kept findings",
			status:       &shedengine.Status{CurrentProducer: loomshed.NameDarnWrite, State: shedengine.StateRunning, History: []shedengine.HistoryEntry{{Producer: loomshed.NameDarnWrite, Outcome: shedengine.Stuck}}},
			findingsKept: true,
			wantFound:    true,
			want:         loomshed.DarnOutcome{Outcome: shedengine.Stuck},
			wantFindings: true,
		},
		{
			name: "a later Stuck whose own gate wrote no findings names no file an earlier halt kept",
			status: &shedengine.Status{CurrentProducer: loomshed.NameDarnWrite, State: shedengine.StateRunning, History: []shedengine.HistoryEntry{
				{Producer: loomshed.NameDarnWrite, Outcome: shedengine.Stuck, StartedAt: "2026-11-20T10:00:00Z"},
				{Producer: loomshed.NameDarnWrite, Outcome: shedengine.Done, StartedAt: "2026-11-20T11:00:00Z"},
				{Producer: loomshed.NameDarnWrite, Outcome: shedengine.Stuck, StartedAt: "2026-11-20T12:00:00Z"},
			}},
			findingsKept:    true,
			findingsWritten: "2026-11-20T10:30:00Z",
			wantFound:       true,
			want:            loomshed.DarnOutcome{Outcome: shedengine.Stuck},
		},
		{
			name: "a Stuck whose own gate wrote the findings names the file",
			status: &shedengine.Status{CurrentProducer: loomshed.NameDarnWrite, State: shedengine.StateRunning, History: []shedengine.HistoryEntry{
				{Producer: loomshed.NameDarnWrite, Outcome: shedengine.Stuck, StartedAt: "2026-11-20T12:00:00Z"},
			}},
			findingsKept:    true,
			findingsWritten: "2026-11-20T12:30:00Z",
			wantFound:       true,
			want:            loomshed.DarnOutcome{Outcome: shedengine.Stuck},
			wantFindings:    true,
		},
		{
			name:         "an entry before a Darn-Write reroute is not found, since its work was set aside",
			status:       &shedengine.Status{CurrentProducer: loomshed.NameDarnWrite, State: shedengine.StateRunning, History: []shedengine.HistoryEntry{{Producer: loomshed.NameDarnWrite, Outcome: shedengine.Stuck}, {Producer: loomshed.NameDarnWrite, Outcome: shedengine.OutcomeReroute}}},
			findingsKept: true,
		},
		{
			name:        "a findings path that cannot be statted is returned as the error",
			status:      &shedengine.Status{CurrentProducer: loomshed.NameDarnWrite, State: shedengine.StateRunning, History: []shedengine.HistoryEntry{{Producer: loomshed.NameDarnWrite, Outcome: shedengine.Stuck}}},
			invalidPath: true,
			wantErr:     true,
		},
		{
			name:   "a lone Darn-Write goto entry reports not found",
			status: &shedengine.Status{CurrentProducer: loomshed.NameDarnWrite, State: shedengine.StateRunning, History: []shedengine.HistoryEntry{{Producer: loomshed.NameDarnWrite, Outcome: shedengine.OutcomeGoto}}},
		},
		{
			name:   "a lone Darn-Write skipped entry reports not found",
			status: &shedengine.Status{CurrentProducer: loomshed.NameFinalize, State: shedengine.StateRunning, History: []shedengine.HistoryEntry{{Producer: loomshed.NameDarnWrite, Outcome: shedengine.OutcomeSkipped}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			statusPath, lockPath := filepath.Join(dir, "status.json"), filepath.Join(dir, "status.json.lock")
			if tt.status != nil {
				tt.status.State = firstNonEmptyState(tt.status.State)
				if err := state.WriteJSON(statusPath, lockPath, *tt.status); err != nil {
					t.Fatalf("WriteJSON() = %v; want nil", err)
				}
			}
			findingsPath := filepath.Join(dir, "Darn-Write.findings.md")
			if tt.findingsKept {
				if err := os.WriteFile(findingsPath, []byte("verify failed"), 0o644); err != nil {
					t.Fatalf("write the findings file: %v", err)
				}
			}
			if tt.findingsWritten != "" {
				written, err := time.Parse(time.RFC3339, tt.findingsWritten)
				if err != nil {
					t.Fatalf("parse findingsWritten: %v", err)
				}
				if err := os.Chtimes(findingsPath, written, written); err != nil {
					t.Fatalf("Chtimes(%q) = %v; want nil", findingsPath, err)
				}
			}
			if tt.invalidPath {
				findingsPath = filepath.Join(dir, "Darn-Write\x00.findings.md")
			}
			want := tt.want
			if tt.wantFindings {
				want.FindingsPath = findingsPath
			}
			got, found, err := latestDarnOutcome(statusPath, lockPath, findingsPath)
			if tt.wantErr {
				if err == nil || found || got != (loomshed.DarnOutcome{}) {
					t.Errorf("latestDarnOutcome() = %+v, %v, %v; want the stat error and not found", got, found, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("latestDarnOutcome() error = %v; want nil", err)
			}
			if found != tt.wantFound || got != want {
				t.Errorf("latestDarnOutcome() = %+v, %v; want %+v, %v", got, found, want, tt.wantFound)
			}
		})
	}
}

func TestDarnDeps_LatestOutcomeNamesTheRowsFindingsFile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	loc := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "pair", AnchorRel: "."}
	statusPath, statusLock := shedrun.StatusFile(loc, shedrun.SelfRunID), shedrun.StatusLock(loc, shedrun.SelfRunID)
	if err := os.MkdirAll(filepath.Dir(statusLock), 0o755); err != nil {
		t.Fatal(err)
	}
	seed := shedengine.Status{CurrentProducer: loomshed.NameDarnWrite, State: shedengine.StateRunning, History: []shedengine.HistoryEntry{{Producer: loomshed.NameDarnWrite, Outcome: shedengine.Stuck}}}
	if err := state.WriteJSON(statusPath, statusLock, seed); err != nil {
		t.Fatalf("state.WriteJSON() = %v; want nil", err)
	}
	// Env.GateFindingsFile gives the Darn-Write row this path.
	findingsPath := shedrun.GateFindingsFile(loc, shedrun.SelfRunID, loomshed.NameDarnWrite)
	if err := os.MkdirAll(filepath.Dir(findingsPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(findingsPath, []byte("verify failed"), 0o644); err != nil {
		t.Fatalf("write the findings file: %v", err)
	}

	got, found, err := darnDeps(loc, shedrun.SelfRunID, shedrun.RecipeDarn, "").LatestOutcome()
	want := loomshed.DarnOutcome{Outcome: shedengine.Stuck, FindingsPath: findingsPath}
	if err != nil || !found || got != want {
		t.Errorf("LatestOutcome() = %+v, %v, %v; want %+v, true, nil", got, found, err, want)
	}
}

// firstNonEmptyState returns st, or the running state when st is empty, since a status file needs a state.
func firstNonEmptyState(st shedengine.State) shedengine.State {
	if st == "" {
		return shedengine.StateRunning
	}
	return st
}

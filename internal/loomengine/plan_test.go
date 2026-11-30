// plan_test.go — untagged Tier-1 unit tests for PlanTable.
// Pure Go over an in-memory Config, a temp-dir modelspec registry and a seeded stencils directory;
// the lead's prompt is composed through seatengine.Prompts, which starts nothing.

package loomengine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/friction"
	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/lensreport"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// planTableLayout returns a location under a temp hub, anchored under anchorRel, whose anchor directory exists.
func planTableLayout(t *testing.T, anchorRel string) *lymcwd.Location {
	t.Helper()
	layout := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "repo", AnchorRel: anchorRel}
	if err := os.MkdirAll(layout.AnchorPath(), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", layout.AnchorPath(), err)
	}
	return layout
}

// planTableConfig returns a config whose tapestry.plan.lenses key is lenses.
func planTableConfig(lenses string) Config {
	return Config{Plan: PlanConfig{Model: "opus[effort=high]", TimeoutMin: 120, Lenses: lenses}, SubagentModel: "haiku"}
}

// templatePlanFan is the fan the embedded lenses template defines for the Plan-Write lead's lens forks.
const templatePlanFan = "twill-plan"

// TestPlanTable verifies PlanTable builds the lead the Plan-Write row needs:
// at an unanchored location and at a subpath-anchored one, with and without the tapestry.plan.lenses key.
// Its lead carries the plan role and the fields it needs:
// model, effort, version, outputs, skills, segment, timeout, interactivity and fork flag.
// Its prompt, composed by seatengine.Prompts, names the told paths.
// The anchored row has a non-"." AnchorRel so the anchor path and the worktree path are distinguishable strings:
// the plan paths must be rooted at layout.AnchorPath() and never layout.WorktreePath().
//
//testtiming:keep pins every lead field and the anchor-rooted plan paths, which TestProducerSpecs_SkillsAndParentDirective does not assert
func TestPlanTable(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	reg := discussionTableRegistry(t)
	wantOverview := func(layout *lymcwd.Location) string {
		return filepath.Join(layout.AnchorPath(), lymdirs.LymDirName, planparser.PlanDirName, "00-overview.md")
	}

	tests := []struct {
		name      string
		anchorRel string
		lenses    string
		wantForks bool
	}{
		{"no lens key unanchored", "", "", false},
		{"no lens key anchored under backend", "backend", "", false},
		{"lens key unanchored", "", templatePlanFan, true},
		{"lens key anchored under backend", "backend", templatePlanFan, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			layout := planTableLayout(t, tt.anchorRel)
			stencilsDir := newTestStencilsDir(t)
			specsDir := newTestSpecsDir(t)
			if !filepath.IsAbs(specsDir) {
				t.Fatalf("newTestSpecsDir(t) = %q; want an absolute path -- a deployed spec sits outside the agent's own worktree, so only an absolute spelling is reachable", specsDir)
			}
			cfg := planTableConfig(tt.lenses)
			dirs := configengine.Dirs{Anchor: layout.AnchorPath()}

			table, err := PlanTable(layout, dirs, stencilsDir, specsDir, cfg, reg, "none", false, nil)
			if err != nil {
				t.Fatalf("PlanTable(...) = _, %v; want nil error", err)
			}
			if err := table.Validate(stencilsDir, ""); err != nil {
				t.Fatalf("table.Validate() = %v; want nil", err)
			}
			if got, want := table.Values["relevant_path"], DiscussionRelevant(layout); got != want {
				t.Errorf("table.Values[\"relevant_path\"] = %q; want %q", got, want)
			}
			if len(table.Seats) != 1 {
				t.Fatalf("table has %d seats; want the lead alone", len(table.Seats))
			}

			lead := table.Chair()
			if role := seatengine.SeatRole(table.RolePrefix, lead.Name); lead.Name != "" || role != "plan" {
				t.Errorf("lead name %q and role %q; want no name and the role %q", lead.Name, role, "plan")
			}
			if lead.Engine != "claude" || lead.Model != "opus" || lead.Effort != "high" || lead.Version != "" {
				t.Errorf("lead engine/model/effort/version = %q/%q/%q/%q; want claude/opus/high/none", lead.Engine, lead.Model, lead.Effort, lead.Version)
			}
			if want := []string{wantOverview(layout)}; !slices.Equal(lead.Outputs, want) {
				t.Errorf("lead outputs = %v; want the overview %v", lead.Outputs, want)
			}
			if lead.ConfigRole != agentconfig.RolePlan || len(lead.Skills) != 0 {
				t.Errorf("lead config role/skills = %q/%v; want %q and no skills", lead.ConfigRole, lead.Skills, agentconfig.RolePlan)
			}
			if table.Segment != segmentcolor.Plan {
				t.Errorf("table segment = %q; want %q", table.Segment, segmentcolor.Plan)
			}
			if table.Timeout != 120*time.Minute {
				t.Errorf("table timeout = %s; want 2h0m0s", table.Timeout)
			}
			if table.Interactive {
				t.Error("table interactive = true; want false")
			}
			if lead.ForkSubagents != tt.wantForks {
				t.Errorf("lead ForkSubagents = %v; want %v", lead.ForkSubagents, tt.wantForks)
			}
			if want := (shuttleengine.ModelKey{Module: "loom", Key: "plan.model"}); lead.ModelKey != want {
				t.Errorf("lead ModelKey = %+v; want %+v", lead.ModelKey, want)
			}
			if gotWake := slices.Contains(lead.Requires, shuttleengine.RequirementBackgroundWake); gotWake != (tt.lenses != "") {
				t.Errorf("lead requires background-wake = %v (Requires %v); want exactly when lenses are set (%q)", gotWake, lead.Requires, tt.lenses)
			}

			prompts, err := seatengine.Prompts(discussionTableGeometry(layout, stencilsDir), table)
			if err != nil {
				t.Fatalf("seatengine.Prompts() = _, %v; want nil error", err)
			}
			prompt := prompts[""]

			wantPlanDir := filepath.Join(layout.AnchorPath(), lymdirs.LymDirName, planparser.PlanDirName)
			for _, want := range []string{"`ly:orch`", DiscussionDecisionRecord(layout), planparser.PlanDir(layout.AnchorPath()), planparser.PlanOverview(layout.AnchorPath()), wantPlanDir, specsDir, `model: "haiku"`} {
				if !strings.Contains(prompt, want) {
					t.Errorf("lead prompt does not contain %q", want)
				}
			}
			if tt.anchorRel != "" {
				wrongPlanDir := filepath.Join(layout.WorktreePath(), lymdirs.LymDirName, planparser.PlanDirName)
				if strings.Contains(prompt, wrongPlanDir) {
					t.Errorf("lead prompt contains the WorktreePath()-rooted plan dir %q; want only the AnchorPath()-rooted one", wrongPlanDir)
				}
			}
			if strings.Contains(prompt, "{{") {
				t.Error("lead prompt contains a leftover \"{{\" marker; want every marker filled")
			}
			if strings.Contains(prompt, "support-log.md") || strings.Contains(prompt, DiscussionSupportLog(layout)) {
				t.Error("lead prompt names the support log; the Plan producer must never read it")
			}
			if has := strings.Contains(prompt, "## Lens review by forks"); has != tt.wantForks {
				t.Errorf("lead prompt carries the twill block = %v; want %v", has, tt.wantForks)
			}
		})
	}

	t.Run("PATTERN.md is read from the worktree root", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name      string
			anchorRel string
			// patternAt is "worktree", "anchor" or "" for no PATTERN.md.
			patternAt     string
			wantDirective bool
		}{
			{"PATTERN.md at the worktree root", "", "worktree", true},
			{"PATTERN.md at the worktree root of an anchored location", "backend", "worktree", true},
			{"PATTERN.md under the anchor path alone is not read", "backend", "anchor", false},
			{"no PATTERN.md renders cleanly", "", "", false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				layout := planTableLayout(t, tt.anchorRel)
				switch tt.patternAt {
				case "worktree":
					writeTestPattern(t, layout.WorktreePath())
				case "anchor":
					writeTestPattern(t, layout.AnchorPath())
				}
				stencilsDir := newTestStencilsDir(t)

				table, err := PlanTable(layout, configengine.Dirs{Anchor: layout.AnchorPath()}, stencilsDir, newTestSpecsDir(t), planTableConfig(""), reg, "none", false, nil)
				if err != nil {
					t.Fatalf("PlanTable(...) = _, %v; want nil error", err)
				}
				prompts, err := seatengine.Prompts(discussionTableGeometry(layout, stencilsDir), table)
				if err != nil {
					t.Fatalf("seatengine.Prompts() = _, %v; want nil error", err)
				}
				prompt := prompts[""]

				if !strings.Contains(prompt, "Edit or Write") {
					t.Errorf("lead prompt lacks the edit directive's \"Edit or Write\" sentence: %q", prompt)
				}
				directiveIdx := strings.Index(prompt, "## Constraints")
				if tt.wantDirective {
					if stepIdx := strings.Index(prompt, "## Step 1"); directiveIdx == -1 || stepIdx == -1 || directiveIdx >= stepIdx {
						t.Errorf("pattern_directive (idx %d) does not precede ## Step 1 (idx %d) in prompt: %q", directiveIdx, stepIdx, prompt)
					}
					return
				}
				if directiveIdx != -1 {
					t.Errorf("lead prompt contains a ## Constraints heading with no PATTERN.md at the worktree root: %q", prompt)
				}
				// Two adjacent empty optional markers (pattern_directive, friction_directive) leave one more blank line.
				if strings.Contains(prompt, "\n\n\n\n\n") {
					t.Errorf("lead prompt contains a stray blank-line block: %q", prompt)
				}
			})
		}
	})

	t.Run("a declared PATTERN change reaches the lead's pattern_directive, and a malformed section fails the table", func(t *testing.T) {
		t.Parallel()
		for _, malformed := range []bool{false, true} {
			layout := planTableLayout(t, "")
			body := declaredBullet
			if malformed {
				body = malformedDeclaredBullet
			}
			writeDeclaredPatternRecord(t, layout, body)

			table, err := PlanTable(layout, configengine.Dirs{Anchor: layout.AnchorPath()}, newTestStencilsDir(t), newTestSpecsDir(t), planTableConfig(""), reg, "none", false, nil)
			if malformed {
				if err == nil || !strings.Contains(err.Error(), "lym loom validate-discussion") {
					t.Errorf("PlanTable(malformed section) = _, %v; want an error naming lym loom validate-discussion", err)
				}
				continue
			}
			if err != nil {
				t.Fatalf("PlanTable(declared section) = _, %v; want nil error", err)
			}
			if !strings.Contains(table.Values["pattern_directive"], declaredBullet) {
				t.Errorf("pattern_directive = %q; want it to carry %q", table.Values["pattern_directive"], declaredBullet)
			}
		}
	})

	t.Run("the friction note path reaches the lead prompt, and an off friction renders nothing", func(t *testing.T) {
		t.Parallel()
		layout := planTableLayout(t, "")
		stencilsDir := newTestStencilsDir(t)
		notePath := friction.NotePath(LoomFrictionDir(layout), "Plan-Write")
		if notePath == "" {
			t.Fatal("friction.NotePath(LoomFrictionDir(layout), \"Plan-Write\") = \"\"; want a resolved path")
		}
		for _, enabled := range []bool{true, false} {
			cfg := planTableConfig("")
			if enabled {
				cfg.Friction.Model = "sonnet[medium]"
			}
			table, err := PlanTable(layout, configengine.Dirs{Anchor: layout.AnchorPath()}, stencilsDir, newTestSpecsDir(t), cfg, reg, "none", false, nil)
			if err != nil {
				t.Fatalf("PlanTable(friction=%v) = _, %v; want nil error", enabled, err)
			}
			prompts, err := seatengine.Prompts(discussionTableGeometry(layout, stencilsDir), table)
			if err != nil {
				t.Fatalf("seatengine.Prompts(friction=%v) = _, %v; want nil error", enabled, err)
			}
			if has := strings.Contains(prompts[""], notePath); has != enabled {
				t.Errorf("lead prompt carries the friction note path = %v; want %v", has, enabled)
			}
			if !enabled && strings.Contains(prompts[""], "Friction note") {
				t.Error("lead prompt contains friction directive content with friction off; want none")
			}
		}
	})

	t.Run("a friction directive stencil that cannot be read does not fail the table", func(t *testing.T) {
		t.Parallel()
		layout := planTableLayout(t, "")
		stencilsDir := newMinimalStencilsDir(t)
		cfg := planTableConfig("")
		cfg.Friction.Model = "sonnet[medium]"

		table, err := PlanTable(layout, configengine.Dirs{Anchor: layout.AnchorPath()}, stencilsDir, newTestSpecsDir(t), cfg, reg, "none", false, nil)
		if err != nil {
			t.Fatalf("PlanTable(...) = _, %v; want nil error", err)
		}
		if _, err := seatengine.Prompts(discussionTableGeometry(layout, stencilsDir), table); err != nil {
			t.Fatalf("seatengine.Prompts() = _, %v; want every prompt composed", err)
		}
	})

	// A fixer clearing the plan gate drops the validator loop from the prompt:
	// the self-check step's command block, the spawn point's validator clause and the closing step.
	// The dispute-evidence phrase naming the validator's output stays in both.
	t.Run("fixer on", func(t *testing.T) {
		t.Parallel()
		loopLines := []string{"```bash\nlym loom validate-plan\n```", "`lym loom validate-plan` passes per", "again until it passes"}
		for _, fixerOn := range []bool{false, true} {
			t.Run(fmt.Sprintf("fixerOn=%v", fixerOn), func(t *testing.T) {
				t.Parallel()
				layout := planTableLayout(t, "")
				stencilsDir := newTestStencilsDir(t)

				table, err := PlanTable(layout, configengine.Dirs{Anchor: layout.AnchorPath()}, stencilsDir, newTestSpecsDir(t), planTableConfig(templatePlanFan), reg, "none", fixerOn, nil)
				if err != nil {
					t.Fatalf("PlanTable(fixerOn=%v) = _, %v; want nil error", fixerOn, err)
				}
				prompts, err := seatengine.Prompts(discussionTableGeometry(layout, stencilsDir), table)
				if err != nil {
					t.Fatalf("seatengine.Prompts() = _, %v; want nil error", err)
				}
				prompt := prompts[""]

				for _, line := range loopLines {
					if has := strings.Contains(prompt, line); has == fixerOn {
						t.Errorf("prompt carries %q = %v; want it exactly when the fixer is off", line, has)
					}
				}
				if has := strings.Contains(prompt, "Run no validator yourself"); has != fixerOn {
					t.Errorf("prompt carries the gated self-check step = %v; want %v", has, fixerOn)
				}
				if want := "or the `lym loom validate-plan` output"; !strings.Contains(prompt, want) {
					t.Errorf("prompt lacks the dispute-evidence phrase %q", want)
				}
			})
		}
	})

	t.Run("the snapshot directories reach the lead prompt as design context, and none render nothing", func(t *testing.T) {
		t.Parallel()
		layout := planTableLayout(t, "")
		stencilsDir := newTestStencilsDir(t)
		snapshotDir := AheadSnapshotDir(AheadSnapshotsDir(layout), "dependency")
		for _, snapshots := range [][]string{{snapshotDir}, nil} {
			table, err := PlanTable(layout, configengine.Dirs{Anchor: layout.AnchorPath()}, stencilsDir, newTestSpecsDir(t), planTableConfig(""), reg, "none", false, snapshots)
			if err != nil {
				t.Fatalf("PlanTable(snapshots %v) = _, %v; want nil error", snapshots, err)
			}
			prompts, err := seatengine.Prompts(discussionTableGeometry(layout, stencilsDir), table)
			if err != nil {
				t.Fatalf("seatengine.Prompts(snapshots %v) = _, %v; want nil error", snapshots, err)
			}
			prompt := prompts[""]
			for _, phrase := range []string{"- `" + snapshotDir + "`", "design context your plan builds on, never as scope", "never by the dependency's `plan:` handle"} {
				if has := strings.Contains(prompt, phrase); has != (snapshots != nil) {
					t.Errorf("lead prompt with snapshots %v carries %q = %v; want %v", snapshots, phrase, has, snapshots != nil)
				}
			}
			if strings.Contains(prompt, "{{") {
				t.Errorf("lead prompt with snapshots %v holds a leftover \"{{\" marker; want every marker filled", snapshots)
			}
		}
	})

	t.Run("lens review", func(t *testing.T) {
		t.Parallel()
		lensesConfig, err := lenses.Load(configengine.Dirs{Anchor: t.TempDir()})
		if err != nil {
			t.Fatalf("lenses.Load(dir without _lym) = _, %v; want nil error", err)
		}
		templateFan, err := lenses.ResolveFan(lensesConfig, templatePlanFan)
		if err != nil {
			t.Fatalf("ResolveFan(template config, %q) = _, %v; want nil error", templatePlanFan, err)
		}
		tests := []struct {
			name       string
			lensesYAML string
			wantLenses []string
		}{
			{name: "template fan without lenses.yaml", wantLenses: lensNames(templateFan)},
			{name: "lenses.yaml redefines the fan", lensesYAML: "fans:\n  twill-plan: [generic]\n", wantLenses: []string{"generic"}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				layout := planTableLayout(t, "")
				if tt.lensesYAML != "" {
					writeLensesYAML(t, layout, tt.lensesYAML)
				}
				stencilsDir := newTestStencilsDir(t)
				specsDir := newTestSpecsDir(t)

				table, err := PlanTable(layout, configengine.Dirs{Anchor: layout.AnchorPath()}, stencilsDir, specsDir, planTableConfig(templatePlanFan), reg, "none", false, nil)
				if err != nil {
					t.Fatalf("PlanTable(twill) = _, %v; want nil error", err)
				}
				prompts, err := seatengine.Prompts(discussionTableGeometry(layout, stencilsDir), table)
				if err != nil {
					t.Fatalf("seatengine.Prompts() = _, %v; want nil error", err)
				}
				prompt := prompts[""]
				if !table.Chair().ForkSubagents {
					t.Error("PlanTable(twill) lead ForkSubagents = false; want true")
				}

				at := 0
				for _, lens := range tt.wantLenses {
					next := strings.Index(prompt[at:], "- "+lens+": ")
					if next < 0 {
						t.Fatalf("twill lead prompt lacks lens %q after offset %d; want the lenses %v in order", lens, at, tt.wantLenses)
					}
					at += next
				}
				if tt.lensesYAML != "" {
					for _, dropped := range templateFan {
						if strings.Contains(prompt, "- "+dropped.Name+": ") {
							t.Errorf("twill lead prompt carries lens %q; want only the lenses.yaml fan %v", dropped.Name, tt.wantLenses)
						}
					}
				}

				for _, want := range []string{
					stencilstore.Path(stencilsDir, "loom-rubric-plan-review"),
					filepath.Join(planparser.PlanDir(layout.AnchorPath()), planparser.LensReviewFileName),
					"`lym loom validate-plan --lens-review`",
					"`Step 2`",
					"`lym loom validate-plan` per `Step 5`",
					"`" + planparser.PlanOverview(layout.AnchorPath()) + "` last",
					"every file in `" + planparser.PlanDir(layout.AnchorPath()) + "`",
					"Report defects only, never a passed check.",
					"opened in this session, a `path:line` or glyph, a `PATTERN` entry, a test or caller the change would break, or the `lym loom validate-plan` output, and what it shows",
					planTwillSeverityRule,
					"verbatim to `" + lensreport.PathPattern(filepath.Join(planparser.PlanDir(layout.AnchorPath()), planparser.LensReviewFileName)) + "`",
					"`" + stencilstore.Path(specsDir, lensreport.SpecName) + "` defines",
				} {
					if !strings.Contains(prompt, want) {
						t.Errorf("twill lead prompt lacks %q", want)
					}
				}
				for _, line := range strings.Split(planTwillSpawnPoint, "\n") {
					if !strings.Contains(prompt, line) {
						t.Errorf("twill lead prompt lacks the spawn point line %q", line)
					}
				}
				if strings.Contains(prompt, "died before its lens spawn call") {
					t.Error("twill lead prompt carries \"died before its lens spawn call\"; want the fork0 part instead of the relaunch part")
				}

				markerAt := 0
				for _, marker := range []string{"## Step 2", "## Lens review by forks", "Spawn one fork, fork0", "## Step 3"} {
					next := strings.Index(prompt[markerAt:], marker)
					if next < 0 {
						t.Fatalf("twill lead prompt lacks %q after offset %d; want Step 2, the lens review, fork0's spawn and Step 3 in order", marker, markerAt)
					}
					markerAt += next
				}
			})
		}
	})

	t.Run("a codex lead gets the twill directive worded for codex", func(t *testing.T) {
		t.Parallel()
		layout := planTableLayout(t, "")
		stencilsDir := newTestStencilsDir(t)
		cfg := planTableConfig(templatePlanFan)
		cfg.Plan.Model = "sol"

		table, err := PlanTable(layout, configengine.Dirs{Anchor: layout.AnchorPath()}, stencilsDir, newTestSpecsDir(t), cfg, reg, "none", false, nil)
		if err != nil {
			t.Fatalf("PlanTable(Plan.Model=%q) = _, %v; want nil error", cfg.Plan.Model, err)
		}
		prompts, err := seatengine.Prompts(discussionTableGeometry(layout, stencilsDir), table)
		if err != nil {
			t.Fatalf("seatengine.Prompts() = _, %v; want nil error", err)
		}
		requireCodexForkWording(t, prompts[""])
	})

	t.Run("the gate tiers reach the lead prompt", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			tiers string
			// want is the text the prompt must hold; wantNone says the tier sentence is followed directly by none.
			want     string
			wantNone bool
		}{
			{name: "tier lines render verbatim", tiers: "- tier1: unit tests of {{.x}}\n- gate card: [1]", want: "- tier1: unit tests of {{.x}}\n- gate card: [1]"},
			{name: "no tiers render none", tiers: "none", wantNone: true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				layout := planTableLayout(t, "")
				stencilsDir := newTestStencilsDir(t)

				table, err := PlanTable(layout, configengine.Dirs{Anchor: layout.AnchorPath()}, stencilsDir, newTestSpecsDir(t), planTableConfig(""), reg, tt.tiers, false, nil)
				if err != nil {
					t.Fatalf("PlanTable(...) = _, %v; want nil error", err)
				}
				prompts, err := seatengine.Prompts(discussionTableGeometry(layout, stencilsDir), table)
				if err != nil {
					t.Fatalf("seatengine.Prompts() = _, %v; want nil error", err)
				}
				prompt := prompts[""]

				if tt.wantNone {
					if !strings.Contains(prompt, "gate lists follow:\nnone\n") {
						t.Error("lead prompt lacks none directly after the tier sentence; want a hub without tiers rendered as none")
					}
					if strings.Contains(prompt, "\n- \n") {
						t.Error("lead prompt holds a \"- \" line with empty content; want none instead")
					}
					return
				}
				if !strings.Contains(prompt, tt.want) {
					t.Errorf("lead prompt lacks %q; want the tier lines verbatim", tt.want)
				}
			})
		}
	})

	t.Run("refusals", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			plan string
			// lenses is the tapestry.plan.lenses value.
			lenses        string
			removeStencil bool
			// lensesYAML, when non-empty, is planted as the anchor's lenses.yaml.
			lensesYAML   string
			wantErrNames []string
		}{
			{name: "unparsable plan model-spec", plan: "opus[effort", wantErrNames: []string{"plan role model-spec"}},
			{name: "missing stencil", plan: "opus[effort=high]", removeStencil: true, wantErrNames: []string{"loom-template-plan"}},
			{name: "lens fan with a lenses.yaml that does not parse", plan: "opus[effort=high]", lenses: templatePlanFan, lensesYAML: "fans: [unterminated\n", wantErrNames: []string{"plan.lenses", "twill-plan", "lenses.yaml", `set the key to ""`}},
			{name: "lens fan naming an undefined lens", plan: "opus[effort=high]", lenses: templatePlanFan, lensesYAML: "fans:\n  twill-plan:\n    - no-such-lens\n", wantErrNames: []string{"plan.lenses", "twill-plan", "no-such-lens", "lenses.yaml", `set the key to ""`}},
			{name: "lens fan missing from lenses.yaml and the template", plan: "opus[effort=high]", lenses: "no-such-fan", wantErrNames: []string{"plan.lenses", "no-such-fan", "lenses.yaml", "define the fan and its lenses in lenses.yaml", `set the key to ""`}},
			{name: "lens fan with no lenses", plan: "opus[effort=high]", lenses: templatePlanFan, lensesYAML: "fans:\n  twill-plan: []\n", wantErrNames: []string{"plan.lenses", "twill-plan", "lenses.yaml", `set the key to ""`}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				layout := planTableLayout(t, "")
				if tt.lensesYAML != "" {
					writeLensesYAML(t, layout, tt.lensesYAML)
				}
				stencilsDir := newTestStencilsDir(t)
				if tt.removeStencil {
					stencilkit.Remove(t, stencilsDir, planStencil)
				}
				cfg := planTableConfig(tt.lenses)
				cfg.Plan.Model = tt.plan

				// A missing stencil is the seat engine's refusal: the table builder reads none, and Validate reads every seat's.
				table, err := PlanTable(layout, configengine.Dirs{Anchor: layout.AnchorPath()}, stencilsDir, newTestSpecsDir(t), cfg, reg, "none", false, nil)
				if err == nil {
					err = table.Validate(stencilsDir, "")
				}
				if err == nil {
					t.Fatalf("PlanTable(Plan=%q) and its Validate = nil; want a refusal", tt.plan)
				}
				for _, want := range tt.wantErrNames {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("PlanTable(Plan=%q) error = %q; want it to name %q", tt.plan, err.Error(), want)
					}
				}
			})
		}
	})
}

// writeTestPattern writes a minimal PATTERN.md into dir.
func writeTestPattern(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "PATTERN.md"), []byte("# PATTERN\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(PATTERN.md) = %v; want nil", err)
	}
}

// declaredBullet is the one declared PATTERN change the record planted by writeDeclaredPatternRecord holds.
const declaredBullet = "- `PATTERN-example-entry` — adds: the new rule text"

// writeDeclaredPatternRecord writes an active PATTERN.md at layout's worktree root.
// It also writes a decision record whose `## PATTERN changes` section holds body.
func writeDeclaredPatternRecord(t *testing.T, layout *lymcwd.Location, body string) {
	t.Helper()
	writeTestPattern(t, layout.WorktreePath())
	record := DiscussionDecisionRecord(layout)
	if err := os.MkdirAll(filepath.Dir(record), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(record), err)
	}
	if err := os.WriteFile(record, []byte("# Record\n\n## PATTERN changes\n\n"+body+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(decision record) = %v; want nil", err)
	}
}

// malformedDeclaredBullet is a PATTERN changes bullet with an unknown action.
const malformedDeclaredBullet = "- `PATTERN-example-entry` — frobnicates: nothing"

// newTestSpecsDir returns a real, empty directory to pass as the specsDir argument of `PlanTable`.
// It must be a real directory, not an empty string:
// specs_dir is a required marker, so an empty value fails the table's validation.
func newTestSpecsDir(t *testing.T) string {
	t.Helper()
	return t.TempDir()
}

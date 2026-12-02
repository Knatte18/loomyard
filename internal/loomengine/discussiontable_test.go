// discussiontable_test.go — untagged Tier-1 unit tests for DiscussionTable.
// Pure Go over an in-memory Config, a temp-dir modelspec registry and a seeded stencils directory;
// the seat prompts are composed through seatengine.Prompts, which starts nothing.

package loomengine

import (
	"cmp"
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
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/lensreport"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/twilldirective"
)

const (
	discussionTableSlug = "add-json-flag"

	// discussionTableSpecsDir is the specs directory the table tests tell DiscussionTable.
	discussionTableSpecsDir = "/hub/_lym/specs"
)

// discussionTableLayout returns an anchored location under a temp hub whose worktree directory exists.
func discussionTableLayout(t *testing.T) *lymcwd.Location {
	t.Helper()
	layout := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "repo", AnchorRel: "backend"}
	if err := os.MkdirAll(layout.AnchorPath(), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", layout.AnchorPath(), err)
	}
	return layout
}

// discussionTableGeometry returns the seat geometry for layout, naming a parent.
func discussionTableGeometry(layout *lymcwd.Location, stencilsDir string) seatengine.Geometry {
	return seatengine.Geometry{
		WorktreeRoot: layout.WorktreePath(),
		AnchorPath:   layout.AnchorPath(),
		StencilsDir:  stencilsDir,
		// Every seat's edit directive is its engine's copy, so a seat naming no engine needs a default.
		DefaultEngine: "claude",
		ParentName:    "ly:orch",
		Shortname:     "ly",
		Slug:          discussionTableSlug,
	}
}

// discussionTableDirs returns the config geometry the twill fan's lenses.yaml is read through for layout.
func discussionTableDirs(layout *lymcwd.Location) configengine.Dirs {
	return configengine.Dirs{Anchor: layout.AnchorPath()}
}

// discussionTableAdvisors are the two named advisors discussionTableConfig takes its first entries from.
var discussionTableAdvisors = DiscussionAdvisorList{{Name: "critic", Model: "sonnet[low]"}, {Name: "skeptic", Model: "opus[high]"}}

// discussionTableConfig returns a config with the first advisors entries of discussionTableAdvisors and no lens forks.
func discussionTableConfig(advisors int, interactive bool) Config {
	return Config{
		Discussion: DiscussionConfig{
			Model:       "opus[effort=high]",
			TimeoutMin:  480,
			Interactive: interactive,
			Advisors:    discussionTableAdvisors[:advisors],
		},
		SubagentModel: "haiku",
	}
}

// discussionTableRegistry returns the built-in model registry.
func discussionTableRegistry(t *testing.T) modelspec.Registry {
	t.Helper()
	reg, err := modelspec.LoadRegistry(configengine.Dirs{Anchor: t.TempDir()})
	if err != nil {
		t.Fatalf("modelspec.LoadRegistry(t.TempDir()) = _, %v; want nil error", err)
	}
	return reg
}

// unboundedAskOperator reports whether any sentence of prompt tells the agent to ask the operator without a prohibition word.
func unboundedAskOperator(prompt string) bool {
	for _, sentence := range strings.FieldsFunc(strings.ToLower(prompt), func(r rune) bool { return r == '.' || r == '\n' }) {
		asks := strings.Contains(sentence, "ask the operator") || strings.Contains(sentence, "ask the user")
		bound := slices.ContainsFunc([]string{"do not", "don't", "never", "must not", "may not", "before"}, func(word string) bool {
			return strings.Contains(sentence, word)
		})
		if asks && !bound {
			return true
		}
	}
	return false
}

// requireCodexForkWording fails the test unless the lens-fork wording of prompt is Codex's:
// it spawns and waits through spawn_agent and wait_agent, and names no Claude fork spawn or fork wait.
func requireCodexForkWording(t *testing.T, prompt string) {
	t.Helper()
	for _, want := range []string{"spawn_agent", "wait_agent"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("codex lead prompt lacks %q; want the twill directive worded for the lead's engine", want)
		}
	}
	for _, unwanted := range []string{`subagent_type: "fork"`, "lym shuttle await-forks"} {
		if strings.Contains(prompt, unwanted) {
			t.Errorf("codex lead prompt carries %q; want the Claude fork wording left out", unwanted)
		}
	}
}

// TestDiscussionTable verifies the table DiscussionTable builds for zero, one and two advisors in both modes.
// It checks the settings, seats and optional list, and that it validates against a seeded stencils directory.
// It also checks that the seats' composed prompts carry the paths, strand names and mode text they must.
func TestDiscussionTable(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	reg := discussionTableRegistry(t)

	for _, advisors := range []int{0, 1, 2} {
		for _, interactive := range []bool{false, true} {
			name := map[bool]string{false: "autonomous", true: "interactive"}[interactive] + "/" + strings.Repeat("advisor,", advisors) + "chair"
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				layout := discussionTableLayout(t)
				stencilsDir := newTestStencilsDir(t)
				cfg := discussionTableConfig(advisors, interactive)

				table, err := DiscussionTable(layout, discussionTableDirs(layout), stencilsDir, discussionTableSpecsDir, cfg, reg, discussionTableSlug, false)
				if err != nil {
					t.Fatalf("DiscussionTable(...) = _, %v; want nil error", err)
				}

				if table.RolePrefix != discussionRole || table.Segment != segmentcolor.Discussion || table.Timeout != 480*time.Minute || table.Interactive != interactive {
					t.Errorf("table prefix/segment/timeout/interactive = %q/%q/%s/%v; want %q/%q/480m0s/%v", table.RolePrefix, table.Segment, table.Timeout, table.Interactive, discussionRole, segmentcolor.Discussion, interactive)
				}
				if want := []string{"pattern_directive", "project_directive", "friction_directive", "twill_directive"}; !slices.Equal(table.Optional, want) {
					t.Errorf("table.Optional = %v; want %v", table.Optional, want)
				}
				if len(table.Seats) != 1+advisors {
					t.Fatalf("table has %d seats; want the chair and %d advisors", len(table.Seats), advisors)
				}

				chair := table.Chair()
				var wantNotes []string
				for _, advisor := range discussionTableAdvisors[:advisors] {
					wantNotes = append(wantNotes, DiscussionAdvisorNotes(layout, advisor.Name))
				}
				if want := []string{DiscussionDecisionRecord(layout), DiscussionSupportLog(layout), DiscussionRelevant(layout)}; !slices.Equal(chair.Outputs, want) {
					t.Errorf("chair outputs = %v; want %v", chair.Outputs, want)
				}
				if !slices.Equal(chair.Inputs, wantNotes) {
					t.Errorf("chair inputs = %v; want every advisor's notes file %v", chair.Inputs, wantNotes)
				}
				if chair.ForkSubagents {
					t.Errorf("chair ForkSubagents = true; want no forks without a lens key")
				}
				if chair.ConfigRole != agentconfig.RoleDiscussion || len(chair.Skills) != 0 || chair.Engine != "claude" || chair.Model == "" || chair.Effort != "high" || chair.Stencil != discussionChairStencil {
					t.Errorf("chair config role/skills/engine/model/effort/stencil = %q/%v/%q/%q/%q/%q; want %q, no skills, claude, a model, high and %q", chair.ConfigRole, chair.Skills, chair.Engine, chair.Model, chair.Effort, chair.Stencil, agentconfig.RoleDiscussion, discussionChairStencil)
				}
				if role := seatengine.SeatRole(table.RolePrefix, chair.Name); chair.Name != "" || role != "discussion" {
					t.Errorf("lead name %q and role %q; want no name and the role discussion", chair.Name, role)
				}
				if want := (shuttleengine.ModelKey{Module: "motif", Key: "discussion.model"}); chair.ModelKey != want {
					t.Errorf("chair ModelKey = %+v; want %+v", chair.ModelKey, want)
				}
				for n, want := range discussionTableAdvisors[:advisors] {
					advisor := table.Seats[n+1]
					if wantKey := (shuttleengine.ModelKey{Module: "motif", Key: "discussion.advisors", Entry: want.Name}); advisor.ModelKey != wantKey {
						t.Errorf("advisor %q ModelKey = %+v; want %+v", want.Name, advisor.ModelKey, wantKey)
					}
					if advisor.Name != want.Name || advisor.Stencil != discussionAdvisorStencil || !slices.Equal(advisor.Outputs, []string{DiscussionAdvisorNotes(layout, want.Name)}) || advisor.ConfigRole != agentconfig.RoleDiscussionAdvisor || len(advisor.Skills) != 0 || advisor.Engine != "claude" || advisor.Model == "" || advisor.ForkSubagents {
						t.Errorf("advisor %q = %+v; want its stencil, its notes file as the only output, the discussion-advisor config role and no skills, the claude engine, a model and no forks", want.Name, advisor)
					}
					if role := seatengine.SeatRole(table.RolePrefix, advisor.Name); role != "discussion-"+want.Name {
						t.Errorf("advisor %q role = %q; want %q", want.Name, role, "discussion-"+want.Name)
					}
					if notesName := filepath.Base(DiscussionAdvisorNotes(layout, want.Name)); notesName != "advisor-"+want.Name+".md" {
						t.Errorf("advisor %q notes file = %q; want %q", want.Name, notesName, "advisor-"+want.Name+".md")
					}
				}
				if advisors == 2 && table.Seats[1].Effort == table.Seats[2].Effort {
					t.Errorf("advisor efforts = %q and %q; want each advisor's own resolved effort", table.Seats[1].Effort, table.Seats[2].Effort)
				}

				if got := table.Values["specs_dir"]; got != discussionTableSpecsDir {
					t.Errorf("table.Values[\"specs_dir\"] = %q; want %q", got, discussionTableSpecsDir)
				}
				if got, want := table.Values["relevant_path"], DiscussionRelevant(layout); got != want {
					t.Errorf("table.Values[\"relevant_path\"] = %q; want %q", got, want)
				}
				if err := table.Validate(stencilsDir, ""); err != nil {
					t.Fatalf("table.Validate() = %v; want nil", err)
				}
				prompts, err := seatengine.Prompts(discussionTableGeometry(layout, stencilsDir), table)
				if err != nil {
					t.Fatalf("seatengine.Prompts() = _, %v; want nil error", err)
				}

				chairWants := []string{strings.TrimSpace(heddleengine.Glossary()), "`ly:orch`", discussionTableSlug, DiscussionDecisionRecord(layout), DiscussionSupportLog(layout), discussionTableSpecsDir, modeRules(!interactive), `model: "haiku"`}
				for n, notes := range wantNotes {
					chairWants = append(chairWants, "ly:"+discussionTableSlug+":discussion-"+discussionTableAdvisors[n].Name, notes)
				}
				for _, want := range chairWants {
					if !strings.Contains(prompts[""], want) {
						t.Errorf("chair prompt does not contain %q", want)
					}
				}
				if strings.Contains(prompts[""], modeRules(interactive)) {
					t.Errorf("chair prompt carries the %v-mode text; want only the %v-mode text", interactive, !interactive)
				}
				advisorSentence := strings.TrimPrefix(discussionModeRules(true, true), modeRules(true))
				if has, want := strings.Contains(prompts[""], advisorSentence), !interactive && advisors > 0; has != want {
					t.Errorf("chair prompt carries the advisor sentence = %v; want %v", has, want)
				}
				for _, advisor := range discussionTableAdvisors[:advisors] {
					advisorPrompt := prompts[advisor.Name]
					for _, want := range []string{"`ly:" + discussionTableSlug + ":discussion`", DiscussionAdvisorNotes(layout, advisor.Name), discussionTableSlug} {
						if !strings.Contains(advisorPrompt, want) {
							t.Errorf("advisor %q prompt does not contain %q", advisor.Name, want)
						}
					}
				}
				for seat, prompt := range prompts {
					if strings.Contains(prompt, "{{") || strings.Contains(prompt, "scribe:") || strings.Contains(prompt, "--auto") || unboundedAskOperator(prompt) {
						t.Errorf("%s prompt carries an unrendered marker, a skill name, --auto or an ask-the-operator sentence:\n%s", seat, prompt)
					}
				}
				chairPrompt := prompts[""]
				if strings.Contains(strings.ToLower(chairPrompt), "twill") {
					t.Errorf("chair prompt carries twill text; want none")
				}
				if !strings.Contains(chairPrompt, "\n\n## Step 5") || strings.Contains(chairPrompt, "\n\n\n## Step 5") {
					t.Errorf("chair prompt does not hold exactly one blank line before Step 5")
				}
			})
		}
	}

	t.Run("without PATTERN.md or friction directive stencils", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			friction string
		}{
			{"friction off", ""},
			{"friction on but its directive stencil unreadable", "sonnet[medium]"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				layout := discussionTableLayout(t)
				stencilsDir := newMinimalStencilsDir(t)
				cfg := discussionTableConfig(1, false)
				cfg.Friction.Model = tt.friction

				table, err := DiscussionTable(layout, discussionTableDirs(layout), stencilsDir, discussionTableSpecsDir, cfg, reg, discussionTableSlug, false)
				if err != nil {
					t.Fatalf("DiscussionTable(...) = _, %v; want nil error", err)
				}
				if err := table.Validate(stencilsDir, ""); err != nil {
					t.Fatalf("table.Validate() = %v; want nil", err)
				}
				if _, err := seatengine.Prompts(discussionTableGeometry(layout, stencilsDir), table); err != nil {
					t.Fatalf("seatengine.Prompts() = _, %v; want every prompt composed", err)
				}
			})
		}
	})

	t.Run("a planted PATTERN.md reaches the chair prompt before Step 1", func(t *testing.T) {
		t.Parallel()
		layout := discussionTableLayout(t)
		stencilsDir := newTestStencilsDir(t)
		if err := os.WriteFile(filepath.Join(layout.WorktreePath(), "PATTERN.md"), []byte("- PATTERN-sample: a rule\n"), 0o644); err != nil {
			t.Fatalf("WriteFile(PATTERN.md) = %v; want nil", err)
		}

		table, err := DiscussionTable(layout, discussionTableDirs(layout), stencilsDir, discussionTableSpecsDir, discussionTableConfig(1, false), reg, discussionTableSlug, false)
		if err != nil {
			t.Fatalf("DiscussionTable(...) = _, %v; want nil error", err)
		}
		prompts, err := seatengine.Prompts(discussionTableGeometry(layout, stencilsDir), table)
		if err != nil {
			t.Fatalf("seatengine.Prompts() = _, %v; want nil error", err)
		}

		chairPrompt := prompts[""]
		directiveAt, stepOneAt := strings.Index(chairPrompt, "- PATTERN-sample: a rule"), strings.Index(chairPrompt, "## Step 1")
		if !strings.Contains(chairPrompt, "check every design decision against these") || directiveAt < 0 || stepOneAt < 0 || directiveAt > stepOneAt {
			t.Errorf("chair prompt directive at %d, Step 1 at %d; want the designer directive before Step 1", directiveAt, stepOneAt)
		}
	})

	t.Run("a declared PATTERN change reaches the chair's pattern_directive", func(t *testing.T) {
		t.Parallel()
		layout := discussionTableLayout(t)
		writeDeclaredPatternRecord(t, layout, declaredBullet)

		table, err := DiscussionTable(layout, discussionTableDirs(layout), newTestStencilsDir(t), discussionTableSpecsDir, discussionTableConfig(1, false), reg, discussionTableSlug, false)
		if err != nil {
			t.Fatalf("DiscussionTable(...) = _, %v; want nil error", err)
		}
		if !strings.Contains(table.Values["pattern_directive"], declaredBullet) {
			t.Errorf("pattern_directive = %q; want it to carry %q", table.Values["pattern_directive"], declaredBullet)
		}
	})

	t.Run("an on-disk edit of the chair stencil reaches the chair prompt", func(t *testing.T) {
		t.Parallel()
		layout := discussionTableLayout(t)
		stencilsDir := newTestStencilsDir(t)
		const marker = "THE-CHAIR-STENCIL-WAS-EDITED-ON-DISK"
		edited := "<!-- banner -->\n\n" + marker + "\n{{template \"seat-directive-chair\"}}\n"
		if err := os.WriteFile(filepath.Join(stencilsDir, "loom", discussionChairStencil+".md"), []byte(edited), 0o644); err != nil {
			t.Fatalf("WriteFile(chair stencil) = %v; want nil", err)
		}

		table, err := DiscussionTable(layout, discussionTableDirs(layout), stencilsDir, discussionTableSpecsDir, discussionTableConfig(1, false), reg, discussionTableSlug, false)
		if err != nil {
			t.Fatalf("DiscussionTable(...) = _, %v; want nil error", err)
		}
		prompts, err := seatengine.Prompts(discussionTableGeometry(layout, stencilsDir), table)
		if err != nil {
			t.Fatalf("seatengine.Prompts() = _, %v; want nil error", err)
		}
		if !strings.Contains(prompts[""], marker) {
			t.Errorf("chair prompt does not contain the on-disk-edited marker %q; want the edited stencil, not the embedded default", marker)
		}
	})

	t.Run("the friction note path reaches the lead prompt", func(t *testing.T) {
		t.Parallel()
		layout := discussionTableLayout(t)
		stencilsDir := newTestStencilsDir(t)
		cfg := discussionTableConfig(0, false)
		cfg.Friction.Model = "sonnet[medium]"

		table, err := DiscussionTable(layout, discussionTableDirs(layout), stencilsDir, discussionTableSpecsDir, cfg, reg, discussionTableSlug, false)
		if err != nil {
			t.Fatalf("DiscussionTable(...) = _, %v; want nil error", err)
		}
		prompts, err := seatengine.Prompts(discussionTableGeometry(layout, stencilsDir), table)
		if err != nil {
			t.Fatalf("seatengine.Prompts() = _, %v; want nil error", err)
		}
		notePath := friction.NotePath(LoomFrictionDir(layout), "Discussion-Write")
		if notePath == "" || !strings.Contains(prompts[""], notePath) {
			t.Errorf("lead prompt does not contain the friction note path %q", notePath)
		}
	})

	// Two advisors are configured throughout, so the lens key is told apart from the advisors:
	// the lead alone forks, and the advisors never do.
	lensKeys := []struct {
		name          string
		lenses        string
		wantForks     bool
		wantDirective bool
	}{
		{"no lens key runs the lead and its advisors without forks", "", false, false},
		{"a lens key forks from the lead alone, beside its advisors", "twill-discussion", true, true},
	}
	for _, tt := range lensKeys {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			layout := discussionTableLayout(t)
			stencilsDir := newTestStencilsDir(t)
			cfg := discussionTableConfig(2, false)
			cfg.Discussion.Lenses = tt.lenses

			table, err := DiscussionTable(layout, discussionTableDirs(layout), stencilsDir, discussionTableSpecsDir, cfg, reg, discussionTableSlug, false)
			if err != nil {
				t.Fatalf("DiscussionTable(lenses=%q) = _, %v; want nil error", tt.lenses, err)
			}
			if len(table.Seats) != 3 {
				t.Fatalf("DiscussionTable(lenses=%q) has %d seats; want the lead and its two advisors", tt.lenses, len(table.Seats))
			}
			for index, seat := range table.Seats {
				wantFork, wantDirective := index == 0 && tt.wantForks, index == 0 && tt.wantDirective
				if seat.ForkSubagents != wantFork {
					t.Errorf("seat %d ForkSubagents = %v; want %v", index, seat.ForkSubagents, wantFork)
				}
				if gotWake := slices.Contains(seat.Requires, shuttleengine.RequirementBackgroundWake); gotWake != wantFork {
					t.Errorf("seat %d requires background-wake = %v (Requires %v); want exactly when the lead is lensed (%v)", index, gotWake, seat.Requires, wantFork)
				}
				if _, has := seat.Values[twilldirective.MarkerName]; has != wantDirective {
					t.Errorf("seat %d carries the twill directive = %v; want %v", index, has, wantDirective)
				}
			}
			prompts, err := seatengine.Prompts(discussionTableGeometry(layout, stencilsDir), table)
			if err != nil {
				t.Fatalf("seatengine.Prompts() = _, %v; want nil error", err)
			}
			if has := strings.Contains(prompts[""], "## Lens review by forks"); has != tt.wantDirective {
				t.Errorf("lead prompt carries the twill block = %v; want %v", has, tt.wantDirective)
			}
			for _, advisor := range discussionTableAdvisors {
				if strings.Contains(prompts[advisor.Name], "## Lens review by forks") {
					t.Errorf("advisor %q prompt carries the twill block; want the advisors never to fork", advisor.Name)
				}
			}
		})
	}

	t.Run("a codex chair gets the twill directive worded for codex", func(t *testing.T) {
		t.Parallel()
		layout := discussionTableLayout(t)
		stencilsDir := newTestStencilsDir(t)
		// The advisors stay on Claude, so a producer that passed an advisor's engine would fail the row.
		cfg := discussionTableConfig(2, false)
		cfg.Discussion.Model = "sol"
		cfg.Discussion.Lenses = "twill-discussion"

		table, err := DiscussionTable(layout, discussionTableDirs(layout), stencilsDir, discussionTableSpecsDir, cfg, reg, discussionTableSlug, false)
		if err != nil {
			t.Fatalf("DiscussionTable(Discussion.Model=%q) = _, %v; want nil error", cfg.Discussion.Model, err)
		}
		prompts, err := seatengine.Prompts(discussionTableGeometry(layout, stencilsDir), table)
		if err != nil {
			t.Fatalf("seatengine.Prompts() = _, %v; want nil error", err)
		}
		requireCodexForkWording(t, prompts[""])
	})

	// A fixer clearing the discussion gate drops the validator loop from the lead's prompt.
	// That covers the chair's prompt too, since the chair template wraps the discussion template:
	// the self-check step's command block, the spawn point's validator clause and the closing step.
	t.Run("fixer on", func(t *testing.T) {
		t.Parallel()
		loopLines := []string{"```bash\nlym loom validate-discussion\n```", "`lym loom validate-discussion` passes per Step 6", "again until it passes"}
		for _, fixerOn := range []bool{false, true} {
			t.Run(fmt.Sprintf("fixerOn=%v", fixerOn), func(t *testing.T) {
				t.Parallel()
				layout := discussionTableLayout(t)
				stencilsDir := newTestStencilsDir(t)
				cfg := discussionTableConfig(2, false)
				cfg.Discussion.Lenses = "twill-discussion"

				table, err := DiscussionTable(layout, discussionTableDirs(layout), stencilsDir, discussionTableSpecsDir, cfg, reg, discussionTableSlug, fixerOn)
				if err != nil {
					t.Fatalf("DiscussionTable(fixerOn=%v) = _, %v; want nil error", fixerOn, err)
				}
				prompts, err := seatengine.Prompts(discussionTableGeometry(layout, stencilsDir), table)
				if err != nil {
					t.Fatalf("seatengine.Prompts() = _, %v; want nil error", err)
				}
				prompt := prompts[""]

				for _, line := range loopLines {
					if has := strings.Contains(prompt, line); has == fixerOn {
						t.Errorf("chair prompt carries %q = %v; want it exactly when the fixer is off", line, has)
					}
				}
				if has := strings.Contains(prompt, "Run no validator yourself"); has != fixerOn {
					t.Errorf("chair prompt carries the gated self-check step = %v; want %v", has, fixerOn)
				}
			})
		}
	})

	t.Run("lens review", func(t *testing.T) {
		t.Parallel()
		const templateFanName = "twill-discussion"
		lensesConfig, err := lenses.Load(configengine.Dirs{Anchor: t.TempDir()})
		if err != nil {
			t.Fatalf("lenses.Load(dir without _lym) = _, %v; want nil error", err)
		}
		templateFan, err := lenses.ResolveFan(lensesConfig, templateFanName)
		if err != nil {
			t.Fatalf("ResolveFan(template config, %q) = _, %v; want nil error", templateFanName, err)
		}
		tests := []struct {
			name string
			// fan is the motif.discussion.lenses value; empty takes the template's fan.
			fan        string
			lensesYAML string
			// defaultYAML, when non-empty, is planted as the lenses.yaml of a temp board dir,
			// so the fan lives only in the repo default.
			defaultYAML string
			wantLenses  []string
		}{
			{name: "template fan without lenses.yaml", wantLenses: lensNames(templateFan)},
			{name: "lenses.yaml redefines the fan", lensesYAML: "fans:\n  twill-discussion: [board-scope]\n", wantLenses: []string{"board-scope"}},
			{name: "the fan lives only in the repo default", defaultYAML: "fans:\n  twill-discussion: [board-scope]\n", wantLenses: []string{"board-scope"}},
			{name: "the key names a fan of lenses.yaml's own", fan: "writer-lenses", lensesYAML: "fans:\n  writer-lenses: [board-scope]\n", wantLenses: []string{"board-scope"}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				layout := discussionTableLayout(t)
				if tt.lensesYAML != "" {
					writeLensesYAML(t, layout, tt.lensesYAML)
				}
				dirs := discussionTableDirs(layout)
				if tt.defaultYAML != "" {
					dirs.Board = t.TempDir()
					defaultPath := configengine.ConfigFile(dirs.Board, "lenses")
					if err := os.MkdirAll(filepath.Dir(defaultPath), 0o755); err != nil {
						t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(defaultPath), err)
					}
					if err := os.WriteFile(defaultPath, []byte(tt.defaultYAML), 0o644); err != nil {
						t.Fatalf("WriteFile(%q) = %v; want nil", defaultPath, err)
					}
				}
				stencilsDir := newTestStencilsDir(t)
				cfg := discussionTableConfig(0, false)
				cfg.Discussion.Lenses = cmp.Or(tt.fan, templateFanName)

				table, err := DiscussionTable(layout, dirs, stencilsDir, discussionTableSpecsDir, cfg, reg, discussionTableSlug, false)
				if err != nil {
					t.Fatalf("DiscussionTable(lenses=%q) = _, %v; want nil error", cfg.Discussion.Lenses, err)
				}
				prompts, err := seatengine.Prompts(discussionTableGeometry(layout, stencilsDir), table)
				if err != nil {
					t.Fatalf("seatengine.Prompts() = _, %v; want nil error", err)
				}
				prompt := prompts[""]

				at := 0
				for _, lens := range tt.wantLenses {
					next := strings.Index(prompt[at:], "- "+lens+": ")
					if next < 0 {
						t.Fatalf("twill lead prompt lacks lens %q after offset %d; want the lenses %v in order", lens, at, tt.wantLenses)
					}
					at += next
				}
				if tt.lensesYAML != "" || tt.defaultYAML != "" {
					for _, dropped := range templateFan {
						if dropped.Name != "board-scope" && strings.Contains(prompt, "- "+dropped.Name+": ") {
							t.Errorf("twill lead prompt carries lens %q; want only the lenses.yaml fan %v", dropped.Name, tt.wantLenses)
						}
					}
				}

				for _, want := range []string{
					stencilstore.Path(stencilsDir, "loom-rubric-discussion-review"),
					"`lym loom validate-discussion` per `Step 6`",
					"per `Step 5`",
					"`" + DiscussionDecisionRecord(layout) + "`",
					"`" + DiscussionSupportLog(layout) + "`",
					"finishes writing `" + DiscussionDecisionRecord(layout) + "`, `" + DiscussionSupportLog(layout) + "` and `" + DiscussionRelevant(layout) + "` per",
					"Fix the record, or reject the finding with a one-line reason.",
					"a severity (`BLOCKING`, `MEDIUM` or `LOW`)",
					"verbatim to `" + lensreport.PathPattern(DiscussionSupportLog(layout)) + "`",
					"`" + stencilstore.Path(discussionTableSpecsDir, lensreport.SpecName) + "` defines",
				} {
					if !strings.Contains(prompt, want) {
						t.Errorf("twill lead prompt lacks %q", want)
					}
				}
				if strings.Contains(prompt, "fork0") {
					t.Error("twill lead prompt carries \"fork0\"; want the relaunch paragraphs instead")
				}

				modeRulesAt := strings.Index(prompt, modeRules(true))
				directiveAt := strings.Index(prompt, "## Lens review by forks")
				stepFiveAt := strings.Index(prompt, "## Step 5")
				if modeRulesAt < 0 || directiveAt < modeRulesAt || stepFiveAt < directiveAt {
					t.Errorf("mode rules at %d, directive at %d, Step 5 at %d; want the directive between the mode rules and Step 5", modeRulesAt, directiveAt, stepFiveAt)
				}
				if want := modeRules(true) + "\n\n## Lens review by forks"; !strings.Contains(prompt, want) {
					t.Errorf("twill lead prompt does not set the directive off as a paragraph after the mode rules")
				}
			})
		}
	})
}

// TestDiscussionTable_Refuses verifies DiscussionTable returns an error for each bad input in its table.
// Each error names the offending key, index or fan and the way forward.
func TestDiscussionTable_Refuses(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	reg := discussionTableRegistry(t)
	tests := []struct {
		name       string
		slug       string
		missingDir bool
		// malformedRecord plants a decision record with a malformed PATTERN changes section.
		malformedRecord bool
		mutate          func(*Config)
		// lensesYAML, when non-empty, is planted as the anchor's lenses.yaml.
		lensesYAML  string
		wantErrHold []string
	}{
		{name: "empty slug", slug: "", wantErrHold: []string{"slug must not be empty"}},
		{name: "missing stencils directory", slug: discussionTableSlug, missingDir: true, wantErrHold: []string{"pattern-directive-designer"}},
		{name: "malformed PATTERN changes section", slug: discussionTableSlug, malformedRecord: true, wantErrHold: []string{"lym loom validate-discussion", "lym loom start"}},
		{name: "unparsable chair model", slug: discussionTableSlug, mutate: func(c *Config) { c.Discussion.Model = "opus[effort" }, wantErrHold: []string{"discussion role model-spec"}},
		{name: "advisor the registry does not define", slug: discussionTableSlug, mutate: func(c *Config) {
			c.Discussion.Advisors = DiscussionAdvisorList{{Name: "critic", Model: "sonnet[low]"}, {Name: "skeptic", Model: "ghost"}}
		}, wantErrHold: []string{"discussion.advisors", "entry 2", "ghost", "set the entry's model to a model-spec the registry defines"}},
		{name: "lens fan with a lenses.yaml that does not parse", slug: discussionTableSlug, mutate: func(c *Config) { c.Discussion.Lenses = "twill-discussion" }, lensesYAML: "fans: [unterminated\n", wantErrHold: []string{"discussion.lenses", "twill-discussion", "lenses.yaml", `set the key to ""`}},
		{name: "lens fan naming an undefined lens", slug: discussionTableSlug, mutate: func(c *Config) { c.Discussion.Lenses = "twill-discussion" }, lensesYAML: "fans:\n  twill-discussion:\n    - no-such-lens\n", wantErrHold: []string{"discussion.lenses", "twill-discussion", "no-such-lens", "lenses.yaml", `set the key to ""`}},
		{name: "lens fan missing from lenses.yaml and the template", slug: discussionTableSlug, mutate: func(c *Config) { c.Discussion.Lenses = "no-such-fan" }, wantErrHold: []string{"discussion.lenses", "no-such-fan", "lenses.yaml", "define the fan and its lenses in lenses.yaml", `set the key to ""`}},
		{name: "lens fan with no lenses", slug: discussionTableSlug, mutate: func(c *Config) { c.Discussion.Lenses = "twill-discussion" }, lensesYAML: "fans:\n  twill-discussion: []\n", wantErrHold: []string{"discussion.lenses", "twill-discussion", "lenses.yaml", `set the key to ""`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			layout := discussionTableLayout(t)
			stencilsDir := newTestStencilsDir(t)
			if tt.missingDir {
				stencilsDir = filepath.Join(t.TempDir(), "does-not-exist")
				if err := os.WriteFile(filepath.Join(layout.WorktreePath(), "PATTERN.md"), []byte("- PATTERN-sample: a rule\n"), 0o644); err != nil {
					t.Fatalf("WriteFile(PATTERN.md) = %v; want nil", err)
				}
			}
			if tt.malformedRecord {
				writeDeclaredPatternRecord(t, layout, malformedDeclaredBullet)
			}
			if tt.lensesYAML != "" {
				writeLensesYAML(t, layout, tt.lensesYAML)
			}
			cfg := discussionTableConfig(1, false)
			if tt.mutate != nil {
				tt.mutate(&cfg)
			}

			_, err := DiscussionTable(layout, discussionTableDirs(layout), stencilsDir, discussionTableSpecsDir, cfg, reg, tt.slug, false)
			if err == nil {
				t.Fatalf("DiscussionTable(slug=%q) = _, nil; want a refusal", tt.slug)
			}
			for _, want := range tt.wantErrHold {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("DiscussionTable(slug=%q) error = %q; want it to contain %q", tt.slug, err.Error(), want)
				}
			}
		})
	}
}

package frictionengine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// reflectionStencilFixture is a minimal, valid reflection stencil that carries every marker the reflection spec fills.
const reflectionStencilFixture = "# Reflection\n\n{{.parent_directive}}\n{{.edit_directive}}\n\nDir: {{.friction_dir}}\n\nReport: {{.report_path}}\n\nTask: {{.task_slug}}\n\nNotes:\n{{.note_list}}\n"

// newTestDeps returns a Deps over a fake shuttle and stencils holding the seeded reflection fixture under t.TempDir().
func newTestDeps(t *testing.T) Deps {
	t.Helper()

	root := t.TempDir()
	stencilsDir := filepath.Join(root, "stencils")
	stencilkit.SeedInto(t, stencilsDir)
	if err := os.WriteFile(filepath.Join(stencilsDir, "friction", "friction-template-reflection.md"), []byte(reflectionStencilFixture), 0o644); err != nil {
		t.Fatalf("WriteFile(reflection stencil): %v", err)
	}

	return Deps{
		Shuttle:      &shedfake.Shuttle{},
		FrictionDir:  filepath.Join(root, "friction"),
		StencilsDir:  stencilsDir,
		FrictionSpec: "claude:sonnet[effort=high]",
		Registry:     modelspec.Registry{},
		TaskSlug:     "test-task",
		Timeout:      time.Minute,
	}
}

// TestBuildReflectionSpec_SkillsAndParentDirective covers the composed Spec's reflection skill and its parent directive.
// It also covers the Spec's model, run settings, output file and the prompt's friction directory and note list.
// It runs with and without a recorded parent.
func TestBuildReflectionSpec_SkillsAndParentDirective(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name       string
		parentName string
		want       string
		// frictionSpec replaces the deps' friction model when set.
		frictionSpec string
		engine       string
		otherEngine  string
	}{
		{"with parent", "ab:cd:webster", "ab:cd:webster", "", "claude", "codex"},
		{"no parent", "", "No parent is recorded", "", "claude", "codex"},
		{"on codex", "", "No parent is recorded", "codex:sonnet[effort=high]", "codex", "claude"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			deps := newTestDeps(t)
			deps.ParentName = tt.parentName
			if tt.frictionSpec != "" {
				deps.FrictionSpec = tt.frictionSpec
			}

			spec, err := buildReflectionSpec(deps, []string{"note-1.md"}, "/x/report.md")
			if err != nil {
				t.Fatalf("buildReflectionSpec error = %v; want nil", err)
			}
			if !strings.Contains(spec.Prompt, tt.want) {
				t.Errorf("Prompt = %q; want it to contain %q", spec.Prompt, tt.want)
			}
			stencilkit.RequireEditDirectiveOf(t, deps.StencilsDir, spec.Prompt, tt.engine, tt.otherEngine)
			if spec.PromptEngine != tt.engine {
				t.Errorf("PromptEngine = %q; want %q, the engine the friction choice resolves to", spec.PromptEngine, tt.engine)
			}
			if tt.parentName == "" && strings.Contains(spec.Prompt, "Your parent is") {
				t.Errorf("Prompt = %q; want the no-parent variant", spec.Prompt)
			}
			if spec.ConfigRole != agentconfig.RoleFriction || len(spec.Skills) != 0 {
				t.Errorf("ConfigRole, Skills = %q, %v; want %q and no skills", spec.ConfigRole, spec.Skills, agentconfig.RoleFriction)
			}
			if spec.Engine != tt.engine || spec.Model != "sonnet" || spec.Effort != "high" {
				t.Errorf("Engine, Model, Effort = %q, %q, %q; want %q, %q, %q", spec.Engine, spec.Model, spec.Effort, tt.engine, "sonnet", "high")
			}
			if spec.Timeout != time.Minute {
				t.Errorf("Timeout = %s; want %s", spec.Timeout, time.Minute)
			}
			if spec.Interactive || spec.ForkSubagents {
				t.Errorf("Interactive, ForkSubagents = %t, %t; want false, false", spec.Interactive, spec.ForkSubagents)
			}
			if spec.Role != "friction" {
				t.Errorf("Role = %q; want %q", spec.Role, "friction")
			}
			if spec.Segment != segmentcolor.Landing {
				t.Errorf("Segment = %q; want %q", spec.Segment, segmentcolor.Landing)
			}
			if want := []string{"/x/report.md"}; !slices.Equal(spec.OutputFiles, want) {
				t.Errorf("OutputFiles = %v; want %v", spec.OutputFiles, want)
			}
			if len(spec.Requires) != 0 {
				t.Errorf("Requires = %v; want none", spec.Requires)
			}
			if !strings.Contains(spec.Prompt, deps.FrictionDir) || !strings.Contains(spec.Prompt, "- note-1.md") {
				t.Errorf("Prompt = %q; want it to name %q and list %q", spec.Prompt, deps.FrictionDir, "- note-1.md")
			}
		})
	}
}

// spec_test.go pins the reflection agent's prompt and spec over the seeded stencils, and the scan of a runs directory.

package frictionengine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestReflectionPromptAndSpec covers the prompt's directives, runs directory and grouped note list.
// It also covers the Spec's role, segment, output file, model and timeout.
// It runs with and without a parent, and on both engines.
func TestReflectionPromptAndSpec(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	stencils := filepath.Join(t.TempDir(), "stencils")
	stencilkit.SeedInto(t, stencils)
	tests := []struct {
		name        string
		parent      string
		want        string
		engine      string
		otherEngine string
	}{
		{"WithParent", "ab:cd:orch", "ab:cd:orch", "claude", "codex"},
		{"NoParent", "", "No parent is recorded", "claude", "codex"},
		{"OnCodex", "", "No parent is recorded", "codex", "claude"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			in := PromptInput{
				RunsDir:    "/hub/prime/.lym/beam/friction-reflect/20261211T120000Z/runs",
				Notes:      []Note{{"alpha", "a-1.md"}, {"alpha", "a-2.md"}, {"beta", "b-1.md"}},
				ReportPath: "/hub/prime/.lym/beam/friction-reflect/20261211T120000Z/reflection-report.md",
				Parent:     tt.parent,
			}
			prompt, err := ReflectionPrompt(stencils, tt.engine, in)
			if err != nil {
				t.Fatalf("ReflectionPrompt() = _, %v; want nil", err)
			}
			if !strings.Contains(prompt, tt.want) {
				t.Errorf("ReflectionPrompt() lacks %q", tt.want)
			}
			stencilkit.RequireEditDirectiveOf(t, stencils, prompt, tt.engine, tt.otherEngine)
			wantList := "### `alpha`\n\n- a-1.md\n- a-2.md\n\n### `beta`\n\n- b-1.md"
			for _, want := range []string{in.RunsDir, in.ReportPath, wantList} {
				if !strings.Contains(prompt, want) {
					t.Errorf("ReflectionPrompt() lacks %q", want)
				}
			}
			if strings.Contains(prompt, "{{") {
				t.Errorf("ReflectionPrompt() holds an unfilled marker")
			}

			model := shuttleengine.ModelChoice{Engine: tt.engine, Model: "sonnet"}
			spec := ReflectionSpec(prompt, in.ReportPath, tt.engine, model, 30*time.Minute)
			if spec.PromptEngine != tt.engine || spec.ModelChoice != model || spec.Timeout != 30*time.Minute {
				t.Errorf("ReflectionSpec() engine, model, timeout = %q, %+v, %v; want %q, %+v, 30m", spec.PromptEngine, spec.ModelChoice, spec.Timeout, tt.engine, model)
			}
			if spec.ConfigRole != agentconfig.RoleFriction || spec.Role != ReflectionRole || spec.Segment != segmentcolor.Coordinator {
				t.Errorf("ReflectionSpec() config role, role, segment = %q, %q, %v; want %q, %q, %v",
					spec.ConfigRole, spec.Role, spec.Segment, agentconfig.RoleFriction, ReflectionRole, segmentcolor.Coordinator)
			}
			if len(spec.Skills) != 0 || len(spec.Requires) != 0 {
				t.Errorf("ReflectionSpec() skills, requires = %v, %v; want none", spec.Skills, spec.Requires)
			}
			if tt.parent == "" && strings.Contains(prompt, "Your parent is") {
				t.Errorf("ReflectionPrompt() with no parent names a parent")
			}
			if !slices.Equal(spec.OutputFiles, []string{in.ReportPath}) || spec.Interactive || spec.ForkSubagents || spec.RowName != "" {
				t.Errorf("ReflectionSpec() outputs, interactive, forks, row = %v, %t, %t, %q; want the report alone, false, false and none",
					spec.OutputFiles, spec.Interactive, spec.ForkSubagents, spec.RowName)
			}
		})
	}
}

// TestScanRuns covers the scan's slugs and order, and the temp names and stray files it passes over.
func TestScanRuns(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("AbsentDirectory", func(t *testing.T) {
		t.Parallel()
		notes, err := ScanRuns(filepath.Join(t.TempDir(), "runs"))
		if err != nil || len(notes) != 0 {
			t.Errorf("ScanRuns(absent) = %v, %v; want none, nil", notes, err)
		}
	})

	t.Run("NotesBySlugThenName", func(t *testing.T) {
		t.Parallel()
		runs := filepath.Join(t.TempDir(), "runs")
		for _, rel := range []string{"beta/z.md", "beta/a.md", "alpha/n.md", "alpha/n.md.copying", "gamma/.keep"} {
			path := filepath.Join(runs, rel)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("note\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(runs, "stray.md"), []byte("note\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(runs, "delta"), 0o755); err != nil {
			t.Fatal(err)
		}
		notes, err := ScanRuns(runs)
		if err != nil {
			t.Fatalf("ScanRuns() = _, %v; want nil", err)
		}
		want := []Note{{"alpha", "n.md"}, {"beta", "a.md"}, {"beta", "z.md"}}
		if !slices.Equal(notes, want) {
			t.Errorf("ScanRuns() = %v; want %v", notes, want)
		}
	})
}

// spec_test.go — tier 0 unit tests for samplerengine.SessionSpec.

package samplerengine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/parentdirective"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// fixedEngineNamer is an EngineNamer double that names the choice's engine.
type fixedEngineNamer struct{}

func (fixedEngineNamer) EngineName(choice shuttleengine.ModelChoice) string { return choice.Engine }

// TestSessionSpec covers the spec a valid call builds, with and without a PATTERN overview in the worktree;
// the required inputs it refuses by name; and an agent the registry cannot resolve.
func TestSessionSpec(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	stencilsDir := stencilkit.Seed(t)
	registry := modelspec.Registry{"opus": {Engine: "claude", Model: "opus"}}
	valid := SessionInputs{
		StencilsDir:        stencilsDir,
		ParentName:         "hub:orch",
		Slug:               "try-the-thing",
		WorktreeRoot:       "/work/try-the-thing",
		DecisionRecordPath: "/work/try-the-thing/decision.md",
		LanguageSkills:     []string{"scribe:golang-comments", "scribe:golang-testing"},
		Engines:            fixedEngineNamer{},
	}
	cfg := Config{Agent: "opus[high]"}

	t.Run("a valid call builds the interactive session spec", func(t *testing.T) {
		t.Parallel()
		spec, err := SessionSpec(valid, cfg, registry)
		if err != nil {
			t.Fatalf("SessionSpec() = _, %v; want nil error", err)
		}
		if !spec.Interactive || !spec.Unawaited || !spec.DenyPublish || !spec.AllowRawTmux {
			t.Errorf("SessionSpec() Interactive, Unawaited, DenyPublish, AllowRawTmux = %v, %v, %v, %v; want all true", spec.Interactive, spec.Unawaited, spec.DenyPublish, spec.AllowRawTmux)
		}
		if spec.Role != Role || spec.Segment != segmentcolor.Darn {
			t.Errorf("SessionSpec() Role, Segment = %q, %q; want %q, %q", spec.Role, spec.Segment, Role, segmentcolor.Darn)
		}
		if spec.PromptEngine != "claude" {
			t.Errorf("SessionSpec() PromptEngine = %q; want %q", spec.PromptEngine, "claude")
		}
		stencilkit.RequireEditDirectiveOf(t, stencilsDir, spec.Prompt, "claude", "codex")
		if spec.ConfigRole != agentconfig.RoleSampler || !slices.Equal(spec.Skills, valid.LanguageSkills) {
			t.Errorf("SessionSpec() ConfigRole, Skills = %q, %v; want %q, %v", spec.ConfigRole, spec.Skills, agentconfig.RoleSampler, valid.LanguageSkills)
		}
		directive, err := parentdirective.Directive(stencilsDir, "hub:orch", true)
		if err != nil {
			t.Fatalf("parentdirective.Directive() = _, %v; want nil error", err)
		}
		for _, want := range []string{directive, valid.DecisionRecordPath, valid.Slug, valid.WorktreeRoot} {
			if !strings.Contains(spec.Prompt, want) {
				t.Errorf("SessionSpec() prompt lacks %q", want)
			}
		}
	})

	t.Run("an agent on codex renders its prompt with the codex edit directive", func(t *testing.T) {
		t.Parallel()
		codexRegistry := modelspec.Registry{"gpt": {Engine: "codex", Model: "gpt"}}
		spec, err := SessionSpec(valid, Config{Agent: "gpt[high]"}, codexRegistry)
		if err != nil {
			t.Fatalf("SessionSpec() = _, %v; want nil error", err)
		}
		if spec.PromptEngine != "codex" {
			t.Errorf("SessionSpec() PromptEngine = %q; want %q", spec.PromptEngine, "codex")
		}
		stencilkit.RequireEditDirectiveOf(t, stencilsDir, spec.Prompt, "codex", "claude")
	})

	t.Run("a worktree with a PATTERN overview carries the implementer directive", func(t *testing.T) {
		t.Parallel()
		in := valid
		in.WorktreeRoot = t.TempDir()
		in.AnchorPath = filepath.Join(in.WorktreeRoot, "sub")
		if err := os.MkdirAll(in.AnchorPath, 0o755); err != nil {
			t.Fatal(err)
		}
		const overview = "# PATTERN\n\n- `PATTERN-example` — an entry the sampler agent must follow.\n"
		if err := os.WriteFile(pattern.File(in.AnchorPath), []byte(overview), 0o644); err != nil {
			t.Fatal(err)
		}
		spec, err := SessionSpec(in, cfg, registry)
		if err != nil {
			t.Fatalf("SessionSpec() = _, %v; want nil error", err)
		}
		directive, err := pattern.Directive(in.AnchorPath, in.WorktreeRoot, stencilsDir, pattern.RoleImplementer, nil)
		if err != nil {
			t.Fatalf("pattern.Directive() = _, %v; want nil error", err)
		}
		if !strings.Contains(directive, "PATTERN-example") {
			t.Fatalf("pattern.Directive() = %q; want the overview's entry", directive)
		}
		if !strings.Contains(spec.Prompt, directive) {
			t.Errorf("SessionSpec() prompt lacks the implementer PATTERN directive %q", directive)
		}
	})

	refusals := []struct {
		name    string
		mutate  func(*SessionInputs, *Config)
		wantErr string
	}{
		{"empty StencilsDir", func(in *SessionInputs, _ *Config) { in.StencilsDir = "" }, "StencilsDir"},
		{"empty Slug", func(in *SessionInputs, _ *Config) { in.Slug = "" }, "Slug"},
		{"empty WorktreeRoot", func(in *SessionInputs, _ *Config) { in.WorktreeRoot = "" }, "WorktreeRoot"},
		{"empty DecisionRecordPath", func(in *SessionInputs, _ *Config) { in.DecisionRecordPath = "" }, "DecisionRecordPath"},
		{"nil Engines", func(in *SessionInputs, _ *Config) { in.Engines = nil }, "Engines"},
		{"an agent the registry cannot resolve", func(_ *SessionInputs, c *Config) { c.Agent = "nosuchmodel" }, "agent"},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			in, c := valid, cfg
			tt.mutate(&in, &c)
			if _, err := SessionSpec(in, c, registry); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("SessionSpec() = _, %v; want an error containing %q", err, tt.wantErr)
			}
		})
	}
}

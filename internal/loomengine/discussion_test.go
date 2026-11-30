// discussion_test.go — untagged Tier-1 unit tests for the loom producers' prompts and the shared twill fixtures.
// Pure Go over an in-memory Config and a temp-dir modelspec registry;
// no live hub, reed, or network involved.

package loomengine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeLensesYAML plants content as the lenses.yaml of layout's anchor, creating its _lym/config/ directory.
func writeLensesYAML(t *testing.T, layout *lymcwd.Location, content string) {
	t.Helper()
	path := configengine.ConfigFile(layout.AnchorPath(), "lenses")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}

// lensNames returns the names of lenses, in order.
func lensNames(resolved []lenses.Lens) []string {
	names := make([]string, len(resolved))
	for i, lens := range resolved {
		names[i] = lens.Name
	}
	return names
}

// TestProducerSpecs_SkillsAndParentDirective verifies each loom producer carries its config role.
// It also checks that no producer carries skills of its own.
// It checks that the prompt names the told parent, and that an empty parent renders the no-parent variant.
// Every row reads the lead and its prompt through seatengine.Prompts, under a geometry that names the parent.
// The operator-ban line is absent only for the interactive Discussion.
//
//testtiming:keep pins the told parent, the no-parent variant and the operator-ban line, which TestDiscussionTable and TestPlanTable do not assert
func TestProducerSpecs_SkillsAndParentDirective(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	worktreeRoot := filepath.Join("home", "user", "repo")
	layout := &lymcwd.Location{HubPath: filepath.Dir(worktreeRoot), WorktreeName: filepath.Base(worktreeRoot)}
	cfg := Config{Discussion: DiscussionConfig{Model: "opus[effort=high]"}, Plan: PlanConfig{Model: "opus[effort=high]"}, SubagentModel: "sonnet"}
	reg, err := modelspec.LoadRegistry(configengine.Dirs{Anchor: t.TempDir()})
	if err != nil {
		t.Fatalf("modelspec.LoadRegistry(t.TempDir()) = _, %v; want nil error", err)
	}

	// leadOfTable builds a table over a seeded stencils directory and returns the lead and its prompt.
	// The prompt is composed under a geometry that names parent.
	leadOfTable := func(build func(stencilsDir string) (seatengine.Table, error), parent string) (seatengine.Seat, string, error) {
		stencilsDir := newTestStencilsDir(t)
		table, err := build(stencilsDir)
		if err != nil {
			return seatengine.Seat{}, "", err
		}
		prompts, err := seatengine.Prompts(seatengine.Geometry{
			WorktreeRoot: layout.WorktreePath(),
			AnchorPath:   layout.AnchorPath(),
			StencilsDir:  stencilsDir,
			// Every seat's edit directive is its engine's copy, so a seat naming no engine needs a default.
			DefaultEngine: "claude",
			ParentName:    parent,
			Shortname:     "ly",
			Slug:          "add-json-flag",
		}, table)
		if err != nil {
			return seatengine.Seat{}, "", err
		}
		return table.Chair(), prompts[""], nil
	}
	// leadOf returns the discussion lead and its prompt for a run that is interactive or not.
	leadOf := func(interactive bool, parent string) (seatengine.Seat, string, error) {
		discussionCfg := cfg
		discussionCfg.Discussion.Interactive = interactive
		return leadOfTable(func(stencilsDir string) (seatengine.Table, error) {
			return DiscussionTable(layout, configengine.Dirs{Anchor: layout.AnchorPath()}, stencilsDir, newTestSpecsDir(t), discussionCfg, reg, "add-json-flag", false)
		}, parent)
	}

	const operatorBan = "never the way forward"
	build := map[string]func(parent string) (seatengine.Seat, string, error){
		"discussion-interactive": func(parent string) (seatengine.Seat, string, error) { return leadOf(true, parent) },
		"discussion-autonomous":  func(parent string) (seatengine.Seat, string, error) { return leadOf(false, parent) },
		"plan": func(parent string) (seatengine.Seat, string, error) {
			return leadOfTable(func(stencilsDir string) (seatengine.Table, error) {
				return PlanTable(layout, configengine.Dirs{Anchor: layout.AnchorPath()}, stencilsDir, newTestSpecsDir(t), cfg, reg, "none", false, nil)
			}, parent)
		},
	}
	wantRole := map[string]agentconfig.Role{
		"discussion-interactive": agentconfig.RoleDiscussion,
		"discussion-autonomous":  agentconfig.RoleDiscussion,
		"plan":                   agentconfig.RolePlan,
	}

	for name, mk := range build {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			lead, prompt, err := mk("shortname:orch")
			if err != nil {
				t.Fatalf("prompt with parent = _, %v; want nil error", err)
			}
			if lead.ConfigRole != wantRole[name] || len(lead.Skills) != 0 {
				t.Errorf("ConfigRole/Skills = %q/%v; want %q and no skills", lead.ConfigRole, lead.Skills, wantRole[name])
			}
			if !strings.Contains(prompt, "`shortname:orch`") {
				t.Errorf("Prompt does not name the told parent %q", "shortname:orch")
			}
			wantBan := name != "discussion-interactive"
			if got := strings.Contains(prompt, operatorBan); got != wantBan {
				t.Errorf("Prompt carries the operator-ban line = %v; want %v", got, wantBan)
			}

			_, noParent, err := mk("")
			if err != nil {
				t.Fatalf("prompt without parent = _, %v; want nil error", err)
			}
			if !strings.Contains(noParent, "No parent is recorded for this run.") {
				t.Error("Prompt does not carry the no-parent variant for an empty parent name")
			}
			if strings.Contains(noParent, "{{") {
				t.Error("Prompt contains an unrendered marker")
			}
		})
	}
}

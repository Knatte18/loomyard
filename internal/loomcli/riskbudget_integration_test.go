// riskbudget_integration_test.go drives the risk-level budget against a real fabric pair.
// The risk level it reads follows the commits the pair's real git history holds.

package loomcli

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// riskTestGate ranks core/ high and Markdown low.
// The profiles are the template's: speed's darn block sets 0 and 1 rounds, wide's 3 and 4.
var riskTestGate = gateslot.Config{Risk: gateslot.RiskConfig{HighPaths: []string{"core/*"}, LowPaths: []string{"*.md"}, HighProfile: "wide", LowProfile: "speed"}}

// layeredCodeBudget returns a config whose Code-Review budget, 2 rounds under a hard cap of 3, no profile above holds.
func layeredCodeBudget() loomengine.Config {
	soft := 2
	return loomengine.Config{Code: loomengine.CodeConfig{MaxBounces: &soft, HardMaxBounces: 3}}
}

// wantRiskBudget fails t unless withRiskBudget lays the soft and hard caps over layeredCodeBudget.
func wantRiskBudget(t *testing.T, step string, location *lymcwd.Location, recipe string, wantSoft, wantHard int) {
	t.Helper()
	got, _, err := withRiskBudget(location, recipe, riskTestGate, layeredCodeBudget())
	if err != nil {
		t.Fatalf("withRiskBudget() with %s error = %v; want nil", step, err)
	}
	if got.Code.MaxBounces == nil || *got.Code.MaxBounces != wantSoft || got.Code.HardMaxBounces != wantHard {
		t.Errorf("withRiskBudget() with %s = code budget %v, %d; want %d, %d", step, got.Code.MaxBounces, got.Code.HardMaxBounces, wantSoft, wantHard)
	}
}

// riskPair returns a fresh hub and the location of its template pair.
func riskPair(t *testing.T) (*hubforge.Hub, *lymcwd.Location) {
	t.Helper()
	hub := hubforge.CopyHub(t, pairHubShape)
	location, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree(hubforge.TemplatePairSlug))
	if err != nil {
		t.Fatalf("ResolveWorktree error = %v; want nil", err)
	}
	return hub, location
}

// TestWithRiskBudget_FollowsTheTaskChange pins the Code-Review budget a run takes as its committed change grows.
// The steps run in order over one pair, so each builds on the commits the steps before made.
func TestWithRiskBudget_FollowsTheTaskChange(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub, location := riskPair(t)

	steps := []struct {
		name     string
		commit   string
		recipe   string
		wantSoft int
		wantHard int
	}{
		{"an empty change keeps the layered budget", "", shedrun.RecipeDarn, 2, 3},
		{"a Markdown-only change takes the low-risk profile's budget", "notes.md", shedrun.RecipeDarn, 0, 1},
		{"a change touching a high-risk path takes the high-risk profile's budget", "core/c.go", shedrun.RecipeDarn, 3, 4},
		{"a profile with no block for the recipe keeps the layered budget", "", shedrun.RecipePawl, 2, 3},
	}
	for _, step := range steps {
		if step.commit != "" {
			gitkit.CommitFile(t, location.WorktreePath(), step.commit, "content\n", "add "+step.commit)
		}
		wantRiskBudget(t, step.name, location, step.recipe, step.wantSoft, step.wantHard)
	}

	wantRiskBudget(t, "a standalone run, which records no parent branch", hubLocation(t, "pair", "."), shedrun.RecipeDarn, 2, 3)

	unknown := riskTestGate
	unknown.Risk.HighProfile = "nosuch"
	if _, _, err := withRiskBudget(location, shedrun.RecipeDarn, unknown, layeredCodeBudget()); err == nil || !strings.Contains(err.Error(), "gate.risk.high_profile") || !strings.Contains(err.Error(), "lym config gate") {
		t.Errorf("withRiskBudget() with an unknown high-risk profile error = %v; want one naming gate.risk.high_profile and lym config gate", err)
	}

	writeConfigFile(t, configengine.ConfigFile(hub.BoardDir(), "profiles"), "odd:\n  darn:\n    loom: {code: {max_bounces: 5}}\n")
	odd := riskTestGate
	odd.Risk.HighProfile = "odd"
	if _, _, err := withRiskBudget(location, shedrun.RecipeDarn, odd, layeredCodeBudget()); err == nil || !strings.Contains(err.Error(), "profiles.odd.darn") || !strings.Contains(err.Error(), "hard cap 3 below its budget 5") {
		t.Errorf("withRiskBudget() with a block leaving the hard cap below the budget error = %v; want one naming profiles.odd.darn and both caps", err)
	}

	writeConfigFile(t, configengine.ConfigFile(hub.BoardDir(), "profiles"), "bad:\n  darn:\n    loom: {code: {max_bounces: -1}}\n")
	bad := riskTestGate
	bad.Risk.HighProfile = "bad"
	if _, _, err := withRiskBudget(location, shedrun.RecipeDarn, bad, layeredCodeBudget()); err == nil || !strings.Contains(err.Error(), "profiles.bad.darn.loom.code.max_bounces") || !strings.Contains(err.Error(), "lym config profiles") {
		t.Errorf("withRiskBudget() with a negative budget error = %v; want one naming profiles.bad.darn.loom.code.max_bounces and lym config profiles", err)
	}

	writeConfigFile(t, configengine.ConfigFile(hub.BoardDir(), "profiles"), "old:\n  loom:\n    loom: {code: {max_bounces: 1}}\n")
	former := riskTestGate
	former.Risk.HighProfile = "old"
	if _, _, err := withRiskBudget(location, shedrun.RecipeTapestry, former, layeredCodeBudget()); err == nil || !strings.Contains(err.Error(), "gate.risk.high_profile") || !strings.Contains(err.Error(), "rename the block") {
		t.Errorf("withRiskBudget() with a block under the recipe's former name error = %v; want one naming gate.risk.high_profile and rename the block", err)
	}

	origin, found, err := fabricengine.ReadOriginFor(hub.Location, hubforge.TemplatePairSlug)
	if err != nil || !found {
		t.Fatalf("ReadOriginFor() = _, %v, %v; want the pair's origin record", found, err)
	}
	origin.ParentBranch = "vanished-parent-branch"
	if err := fabricengine.WriteOrigin(new(fabricengine.Mutations), hub.Location, hubforge.TemplatePairSlug, origin); err != nil {
		t.Fatalf("WriteOrigin() = %v; want nil", err)
	}
	wantRiskBudget(t, "a change that cannot be read", location, shedrun.RecipeDarn, 2, 3)
}

// TestWithRiskBudget_RanksAMovedFileByBothPaths pins that a file moved out of a high-risk path ranks high.
func TestWithRiskBudget_RanksAMovedFileByBothPaths(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub, location := riskPair(t)
	pair := location.WorktreePath()
	gitkit.CommitFile(t, hub.PrimeWorktree(), "core/c.go", "content\n", "add core/c.go")
	gitkit.Git(t, pair, "merge", "--ff-only", "-q", "main")
	gitkit.Git(t, pair, "mv", "core/c.go", "moved.md")
	gitkit.Git(t, pair, "commit", "-q", "-m", "move core/c.go")

	wantRiskBudget(t, "a file moved out of a high-risk path", location, shedrun.RecipeDarn, 3, 4)
}

// TestRiskBudget_ReachesEveryReaderOfTheCodeReviewBudget pins that the run reads one budget under gate.risk.
// The off check, the wired segment and the circling hard cap each take it from the hub's gate.yaml.
// A process that wired the perch off keeps the landing's check reading it off after a later high-risk commit.
// The steps run in order over one pair.
func TestRiskBudget_ReachesEveryReaderOfTheCodeReviewBudget(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub, location := riskPair(t)
	seedDarnHubConfig(t, hub.Path, "3")
	writeHubGateConfig(t, hub.Path, strings.NewReplacer(
		"high_paths: []", `high_paths: ["core/*"]`,
		"low_paths: []", `low_paths: ["*.md"]`,
		`high_profile: ""`, `high_profile: "wide"`,
		`low_profile: ""`, `low_profile: "speed"`,
	).Replace(gateConfigWithTwoTiers()))
	// A layered hard cap no profile holds, so a reader that skips the profile shows it.
	writeConfigFile(t, configengine.LocalFile(location.AnchorPath(), "loom"), "code: {max_bounces: 2, hard_max_bounces: 9}\n")
	off := codeBudgetZero(location, shedrun.RecipeDarn)

	if zero, err := off(); err != nil || zero {
		t.Fatalf("codeBudgetZero() over an empty change = %v, %v; want false, nil, since the layered budget is above 0", zero, err)
	}
	gitkit.CommitFile(t, location.WorktreePath(), "notes.md", "content\n", "add notes.md")
	if zero, err := off(); err != nil || !zero {
		t.Errorf("codeBudgetZero() over a low-risk change = %v, %v; want true, nil", zero, err)
	}

	wiredOff := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeDarn}
	if err := wiredOff.wire(location, location.AnchorPath()); err != nil {
		t.Fatalf("wire() = %v; want nil", err)
	}
	gitkit.CommitFile(t, location.WorktreePath(), "core/c.go", "content\n", "add core/c.go")
	if err := wiredOff.wireLanding(); err != nil {
		t.Fatalf("wireLanding() = %v; want nil", err)
	}
	if zero, err := wiredOff.env.Landing.CodeReviewOff(); err != nil || !zero {
		t.Errorf("CodeReviewOff() of a process that wired the perch off = %v, %v; want true, nil", zero, err)
	}

	c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeDarn}
	if err := c.wire(location, location.AnchorPath()); err != nil {
		t.Fatalf("wire() = %v; want nil", err)
	}
	if segment := c.env.Segments["Code-Review"]; segment.MaxBounces != 3 || segment.HardMaxBounces != 4 {
		t.Errorf("Segments[Code-Review] over a high-risk change = %+v; want budget 3 and hard cap 4", segment)
	}
	hard, raise, err := perchHardCap(location, shedrun.RecipeDarn, loomshed.NameCodeBouncer)
	if want := "lym config profiles --set wide.darn.loom.code.hard_max_bounces=<n>"; err != nil || hard != 4 || !strings.Contains(raise, want) {
		t.Errorf("perchHardCap() over a high-risk change = %d, %q, %v; want 4, a route holding %q, nil", hard, raise, err, want)
	}
}

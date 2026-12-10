// wiringfamily_pairbudget_test.go holds the steps of the wiring family's pair-hub test.
// They read a task's committed change.
// The steps cover the hardener recipe's settings and tree scope.
// They also cover the plan-review skip over rework rounds and the risk-level budget.
// Each step runs over a pair hub copy of its own, since it commits or rewrites the config the others read.

package loomcli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
)

// writeReworkPlan writes a plan generation whose cards are numbered from first, keyed by slug in index order.
func writeReworkPlan(t *testing.T, planDir string, first int, cards [][2]string) {
	t.Helper()
	plan := plankit.Plan{Approved: true, Language: "none", FirstCard: first, Framing: "Framing."}
	for i, c := range cards {
		plan.Cards = append(plan.Cards, plankit.Card{
			Number:  first + i,
			Slug:    c[0],
			Summary: fmt.Sprintf("card %d", first+i),
			Groups:  []plankit.Group{{Label: "Create", Targets: []string{fmt.Sprintf("internal/%s/new.go", strings.ReplaceAll(c[0], "-", ""))}}},
			Intent:  c[1],
		})
	}
	plankit.Write(t, planDir, plan)
}

// writeTestFile writes body at path, creating parent directories.
func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// atoiOrFail parses s, a git count's output, as an integer.
func atoiOrFail(t *testing.T, s string) int {
	t.Helper()
	var n int
	if _, err := fmt.Sscanf(strings.TrimSpace(s), "%d", &n); err != nil {
		t.Fatalf("parse count %q: %v", s, err)
	}
	return n
}

// commitReworkRound leaves what an earlier rework round left at the records HEAD.
// It runs writePlan and commits the plan generation it writes.
// It then writes round n's record.json, carrying first and class, and commits it under the rework directory.
func commitReworkRound(t *testing.T, c *loomCLI, location *lymcwd.Location, n, first int, class string, writePlan func()) {
	t.Helper()
	writePlan()
	if err := c.env.CommitPlan(); err != nil {
		t.Fatalf("CommitPlan() = %v; want nil", err)
	}
	record := fmt.Sprintf(`{"pr_number":3,"head_sha":"abc123","rejected_at":"2026-09-30T10:00:00Z","first_card":%d,"class":%q}`+"\n", first, class)
	writeTestFile(t, filepath.Join(loomengine.LoomReworkDir(location), fmt.Sprintf("round-%d", n), "record.json"), record)
	if _, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), location, []string{loomengine.LoomReworkDirRel()}, fmt.Sprintf("rework round %d", n), fabricengine.EnvSyncOptions()); err != nil {
		t.Fatalf("commit rework round %d: %v", n, err)
	}
}

// wiringHardenerRecipe drives the wiring of a hardener run over a pair hub copy:
// the Harden-Review segment's settings, the campaign seams and the hardener tree scope, which reads a committed diff.
func wiringHardenerRecipe(t *testing.T) {
	const slug = hubforge.TemplatePairSlug
	hub, loc := wiringPairHub(t)
	writeHubGateConfig(t, hub.Path, gateConfigWithTwoTiers())
	reviewers := []string{"opus[medium]", "opus[high]", "sonnet[medium]"}
	seedHardenerConfig(t, hub.Path, `reviewer:
  - opus[medium]
  - opus[high]
  - sonnet[medium]
fixer:
  - sonnet[high]
  - opus[low]
judge: opus[low]
seed: sonnet[high]
max_bounces: 3
hard_max_bounces: 10
verify_attempts: 4
tree_scope: {"docs": "", "tools": "./tools/..."}
`)
	c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeHardener}
	if err := c.wire(loc, loc.AnchorPath()); err != nil {
		t.Fatalf("wire() = %v; want nil", err)
	}

	segment := c.env.Segments[hardenReviewSegment]
	if segment.MaxBounces != 3 || segment.HardMaxBounces != 10 || segment.ConfigFile != "hardener.yaml" {
		t.Errorf("Segments[%s] = %+v; want hardener.yaml's budget 3 and hard cap 10", hardenReviewSegment, segment)
	}
	fixers := []string{"sonnet[high]", "opus[low]"}
	choice := func(spec string) shuttleengine.ModelChoice {
		t.Helper()
		parsed, err := modelspec.Parse(spec)
		if err != nil {
			t.Fatalf("Parse(%q) = %v; want nil", spec, err)
		}
		resolved, err := c.registry.Resolve(parsed)
		if err != nil {
			t.Fatalf("Resolve(%q) = %v; want nil", spec, err)
		}
		return shuttleengine.NewModelChoice(resolved)
	}
	for round := 1; round <= 9; round++ {
		gotReview, gotFix := segment.Models.Pick(round)
		if want := choice(reviewers[(round-1)%len(reviewers)]); gotReview != want {
			t.Errorf("Models.Pick(%d) reviewer = %+v; want entry %d of the list, %+v", round, gotReview, (round-1)%len(reviewers)+1, want)
		}
		if want := choice(fixers[(round-1)%len(fixers)]); gotFix != want {
			t.Errorf("Models.Pick(%d) fixer = %+v; want entry %d of the list, %+v", round, gotFix, (round-1)%len(fixers)+1, want)
		}
	}
	if want := choice("opus[low]"); segment.Bouncer.Judge != want {
		t.Errorf("Segments[%s].Bouncer.Judge = %+v; want hardener.yaml's judge %+v", hardenReviewSegment, segment.Bouncer.Judge, want)
	}
	if want := choice("sonnet[high]"); segment.Bouncer.Seed != want {
		t.Errorf("Segments[%s].Bouncer.Seed = %+v; want hardener.yaml's seed %+v", hardenReviewSegment, segment.Bouncer.Seed, want)
	}
	if c.env.Harden == nil || c.env.PreflightHarden == nil {
		t.Errorf("Env.Harden nil = %v, Env.PreflightHarden nil = %v; want both set for a hardener run", c.env.Harden == nil, c.env.PreflightHarden == nil)
	}

	gitkit.CommitFile(t, hub.PairCodeWorktree(slug), "tools/a.go", "package tools\n", "tools change")
	const wantCall = "lym gate test --wait --gate harden-burler-fix ./tools/..."
	assertTreeScope := func(when string) {
		t.Helper()
		if command, scoped, err := c.env.VerifyTreeScope("harden-burler-fix"); err != nil || !scoped || command != wantCall {
			t.Errorf("VerifyTreeScope(harden-burler-fix) %s = %q, %v, %v; want %q, true, nil", when, command, scoped, err, wantCall)
		}
	}
	assertTreeScope("over hardener.yaml's trees")
	seedDarnHubConfig(t, hub.Path, "9", "tree_scope: {}", `tree_scope: {"elsewhere": ""}`)
	assertTreeScope("after darn.yaml's tree_scope changed")
	if c.env.DarnVerifyAttempts != 4 {
		t.Errorf("Env.DarnVerifyAttempts = %d; want hardener.yaml's 4, whatever darn.yaml says", c.env.DarnVerifyAttempts)
	}

	landing := landingDeps(loc, shedrun.RecipeHardener, c.runDeps.Geom, "task/"+slug, "main", true, c.registry, c.runner, c.landingCfg, c.parentName, c.languageSkills,
		func(string, time.Time) error { return nil }, func() (string, error) { return "", nil }, c.verifySource(), parentLockDeps(loc, shedrun.SelfRunID, "", ""))
	if landing.Reap == nil {
		t.Error("landingDeps(...).Reap is nil for the hardener wiring; want the sandbox reap")
	}
}

// wiringPlanReviewSkip asserts Env.SkipPlanReview over a real fabric pair, a pair hub copy of its own.
// It answers true after a recorded round whose generation is all-Prosa on .md files.
// It answers false after a round whose generation carries a source card.
func wiringPlanReviewSkip(t *testing.T) {
	_, location := wiringPairHub(t)

	c := &loomCLI{runID: shedrun.SelfRunID}
	if err := c.wire(location, location.AnchorPath()); err != nil {
		t.Fatalf("wire() = %v; want nil", err)
	}
	if c.env.SkipPlanReview == nil {
		t.Fatal("c.env.SkipPlanReview = nil; want PlanReviewSkippable over the rework deps")
	}
	planDir := planparser.PlanDir(location.AnchorPath())
	writeReworkPlan(t, planDir, 1, [][2]string{{"first-card", "as planned."}})
	if err := c.env.CommitPlan(); err != nil {
		t.Fatalf("CommitPlan() = %v; want nil", err)
	}

	commitReworkRound(t, c, location, 1, 2, "exempt", func() {
		writeReworkPlan(t, planDir, 2, [][2]string{{"docs-card", "words only."}})
		card := "# Card 2 — docs-card\n\n**Prosa:**\n- `docs/note.md`\n\n**Intent:** words only.\n"
		writeTestFile(t, filepath.Join(planDir, "02-docs-card.md"), card)
	})
	if skip, err := c.env.SkipPlanReview(); err != nil || !skip {
		t.Errorf("SkipPlanReview after an all-Prosa generation = %v, %v; want true, nil", skip, err)
	}

	commitReworkRound(t, c, location, 2, 3, "required", func() {
		writeReworkPlan(t, planDir, 3, [][2]string{{"third-card", "changes source."}})
	})
	if skip, err := c.env.SkipPlanReview(); err != nil || skip {
		t.Errorf("SkipPlanReview after a generation with a source card = %v, %v; want false, nil", skip, err)
	}
}

// wiringRiskGate ranks core/ high and Markdown low.
// The profiles are the template's: speed's darn block sets 0 and 1 rounds, wide's 1 and 2.
var wiringRiskGate = gateslot.Config{Risk: gateslot.RiskConfig{HighPaths: []string{"core/*"}, LowPaths: []string{"*.md"}, HighProfile: "wide", LowProfile: "speed"}}

// wiringLayeredCodeBudget returns a config whose Code-Review budget no profile above holds.
// The budget is 2 rounds under a hard cap of 3.
func wiringLayeredCodeBudget() loomengine.Config {
	soft := 2
	return loomengine.Config{Code: loomengine.CodeConfig{MaxBounces: &soft, HardMaxBounces: 3}}
}

// wiringWantRiskBudget fails t unless withRiskBudget lays the soft and hard caps over wiringLayeredCodeBudget.
func wiringWantRiskBudget(t *testing.T, step string, location *lymcwd.Location, recipe string, wantSoft, wantHard int) {
	t.Helper()
	got, _, err := withRiskBudget(location, recipe, wiringRiskGate, wiringLayeredCodeBudget())
	if err != nil {
		t.Fatalf("withRiskBudget() with %s error = %v; want nil", step, err)
	}
	if got.Code.MaxBounces == nil || *got.Code.MaxBounces != wantSoft || got.Code.HardMaxBounces != wantHard {
		t.Errorf("withRiskBudget() with %s = code budget %v, %d; want %d, %d", step, got.Code.MaxBounces, got.Code.HardMaxBounces, wantSoft, wantHard)
	}
}

// wiringRiskBudgetFollowsTheChange pins the Code-Review budget a run takes as its committed change grows.
// The steps run in order over one pair hub copy, so each builds on the commits the steps before made.
func wiringRiskBudgetFollowsTheChange(t *testing.T) {
	hub, location := wiringPairHub(t)

	steps := []struct {
		name     string
		commit   string
		recipe   string
		wantSoft int
		wantHard int
	}{
		{"an empty change keeps the layered budget", "", shedrun.RecipeDarn, 2, 3},
		{"a Markdown-only change takes the low-risk profile's budget", "notes.md", shedrun.RecipeDarn, 0, 1},
		{"a change touching a high-risk path takes the high-risk profile's budget", "core/c.go", shedrun.RecipeDarn, 1, 2},
		{"a profile with no block for the recipe keeps the layered budget", "", shedrun.RecipePawl, 2, 3},
	}
	for _, step := range steps {
		if step.commit != "" {
			gitkit.CommitFile(t, location.WorktreePath(), step.commit, "content\n", "add "+step.commit)
		}
		wiringWantRiskBudget(t, step.name, location, step.recipe, step.wantSoft, step.wantHard)
	}

	wiringWantRiskBudget(t, "a standalone run, which records no parent branch", hubLocation(t, "pair", "."), shedrun.RecipeDarn, 2, 3)

	writeConfigFile(t, configengine.ConfigFile(hub.BoardDir(), "profiles"), "bad:\n  darn:\n    loom: {code: {max_bounces: -1}}\n")
	bad := wiringRiskGate
	bad.Risk.HighProfile = "bad"
	if _, _, err := withRiskBudget(location, shedrun.RecipeDarn, bad, wiringLayeredCodeBudget()); err == nil || !strings.Contains(err.Error(), "profiles.bad.darn.loom.code.max_bounces") || !strings.Contains(err.Error(), "lym config profiles") {
		t.Errorf("withRiskBudget() with a negative budget error = %v; want one naming profiles.bad.darn.loom.code.max_bounces and lym config profiles", err)
	}

	writeConfigFile(t, configengine.ConfigFile(hub.BoardDir(), "profiles"), "old:\n  loom:\n    loom: {code: {max_bounces: 1}}\n")
	former := wiringRiskGate
	former.Risk.HighProfile = "old"
	if _, _, err := withRiskBudget(location, shedrun.RecipeTapestry, former, wiringLayeredCodeBudget()); err == nil || !strings.Contains(err.Error(), "gate.risk.high_profile") || !strings.Contains(err.Error(), "rename the block") {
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
	wiringWantRiskBudget(t, "a change that cannot be read", location, shedrun.RecipeDarn, 2, 3)
}

// wiringRiskBudgetRanksAMovedFile pins that a file moved out of a high-risk path ranks high.
// It runs over a pair hub copy of its own, whose pair merges a commit of the prime.
func wiringRiskBudgetRanksAMovedFile(t *testing.T) {
	hub, location := wiringPairHub(t)
	pair := location.WorktreePath()
	gitkit.CommitFile(t, hub.PrimeWorktree(), "core/c.go", "content\n", "add core/c.go")
	gitkit.Git(t, pair, "merge", "--ff-only", "-q", "main")
	gitkit.Git(t, pair, "mv", "core/c.go", "moved.md")
	gitkit.Git(t, pair, "commit", "-q", "-m", "move core/c.go")

	wiringWantRiskBudget(t, "a file moved out of a high-risk path", location, shedrun.RecipeDarn, 1, 2)
}

// wiringRiskBudgetReachesEveryReader pins that the run reads one budget under gate.risk.
// The off check, the wired segment and the circling hard cap each take it from the hub's gate.yaml.
// A process that wired the perch off keeps the landing's check reading it off after a later high-risk commit.
// The steps run in order over one pair hub copy.
func wiringRiskBudgetReachesEveryReader(t *testing.T) {
	hub, location := wiringPairHub(t)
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
	if segment := c.env.Segments["Code-Review"]; segment.MaxBounces != 1 || segment.HardMaxBounces != 2 {
		t.Errorf("Segments[Code-Review] over a high-risk change = %+v; want budget 1 and hard cap 2", segment)
	}
	hard, raise, err := perchHardCap(location, shedrun.RecipeDarn, loomshed.NameCodeBouncer)
	if want := "lym config profiles --set wide.darn.loom.code.hard_max_bounces=<n>"; err != nil || hard != 2 || !strings.Contains(raise, want) {
		t.Errorf("perchHardCap() over a high-risk change = %d, %q, %v; want 2, a route holding %q, nil", hard, raise, err, want)
	}
}

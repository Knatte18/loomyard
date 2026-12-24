// wiringfamily_pairbudget_test.go holds the steps of the wiring family's pair-hub test that read config and commits.
// The steps cover the hardener recipe's settings, the plan-review skip over rework rounds and the risk-level budget.
// They run in order on the pair hub copy the test hands them.
// The step that follows the budget as the change grows takes a copy of its own.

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
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hardenshed"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
)

// writeReworkPlan writes a plan generation whose cards are numbered from first, in index order.
// Each entry of cards is a card's slug and intent.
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

// atoiOrFail parses s, a printed count, as an integer.
func atoiOrFail(t *testing.T, s string) int {
	t.Helper()
	var n int
	if _, err := fmt.Sscanf(strings.TrimSpace(s), "%d", &n); err != nil {
		t.Fatalf("parse count %q: %v", s, err)
	}
	return n
}

// commitReworkRound leaves at the records HEAD what an earlier rework round n left:
// the plan generation that writePlan writes,
// and round n's record.json under the rework directory, carrying first and class.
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

// wiringHardenerRecipe drives the wiring of a hardener run over the pair hub copy:
// the Harden-Review segment's settings and the campaign seams, which hardener.yaml decides whatever darn.yaml says.
func wiringHardenerRecipe(t *testing.T, hub *hubforge.Hub, loc *lymcwd.Location) {
	const slug = hubforge.TemplatePairSlug
	writeConfigFile(t, boardConfigFile(hub.Path, "gate"), gateConfigWithTwoTiers())
	writeConfigFile(t, boardConfigFile(hub.Path, "darn"), darnConfig("9"))
	reviewers := []string{"opus[medium]", "opus[high]", "sonnet[medium]"}
	writeConfigFile(t, boardConfigFile(hub.Path, hardenshed.ConfigModule), `reviewer:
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
	if c.env.DarnVerifyAttempts != 4 {
		t.Errorf("Env.DarnVerifyAttempts = %d; want hardener.yaml's 4, whatever darn.yaml says", c.env.DarnVerifyAttempts)
	}
	// darn.yaml lists no tree here, so only hardener.yaml's trees can scope the call.
	gitkit.CommitFile(t, hub.PairCodeWorktree(slug), "tools/h.go", "package tools\n", "tools change")
	const wantCall = "lym gate test --wait --gate harden-burler-fix ./tools/..."
	if command, scoped, err := c.env.VerifyTreeScope("harden-burler-fix"); err != nil || !scoped || command != wantCall {
		t.Errorf("VerifyTreeScope(harden-burler-fix) = %q, %v, %v; want %q, true, nil", command, scoped, err, wantCall)
	}

	landing := landingDeps(loc, shedrun.RecipeHardener, c.runDeps.Geom, "task/"+slug, "main", true, c.registry, c.runner, c.landingCfg, c.parentName, c.languageSkills,
		func(string, time.Time) error { return nil }, func() (string, error) { return "", nil }, c.verifySource(), parentLockDeps(loc, shedrun.SelfRunID, "", ""))
	if landing.Reap == nil {
		t.Error("landingDeps(...).Reap is nil for the hardener wiring; want the sandbox reap")
	}
}

// wiringPlanReviewSkip asserts Env.SkipPlanReview over the real fabric pair of the pair hub copy.
// It answers true after a recorded round whose generation is all-Prosa on .md files.
func wiringPlanReviewSkip(t *testing.T, location *lymcwd.Location) {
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
}

// wiringRiskBudgetFollowsTheChange pins the Code-Review budget a run takes as its committed change grows,
// and the refusals of a profile block the loom config would not take.
// The hub's gate.yaml ranks core/ high and Markdown low,
// and the profiles are the template's: speed's darn block sets 0 and 1 rounds, wide's 3 and 4.
// It runs over a pair hub copy of its own, whose steps build on each other's commits.
func wiringRiskBudgetFollowsTheChange(t *testing.T) {
	hub, location := wiringPairHub(t)
	seedGate := func(highProfile string) {
		t.Helper()
		writeConfigFile(t, boardConfigFile(hub.Path, "gate"), strings.NewReplacer(
			"high_paths: []", `high_paths: ["core/*"]`,
			"low_paths: []", `low_paths: ["*.md"]`,
			`high_profile: ""`, fmt.Sprintf("high_profile: %q", highProfile),
			`low_profile: ""`, `low_profile: "speed"`,
		).Replace(gateConfigWithTwoTiers()))

	}
	// The layered budget is 2 rounds under a hard cap of 3, which neither speed nor wide holds.
	// It shows a wiring that kept the run's own budget.
	writeConfigFile(t, boardConfigFile(hub.Path, "darn"), darnConfig("3"))
	for _, at := range []*lymcwd.Location{location, hub.Location} {
		writeConfigFile(t, configengine.LocalFile(at.AnchorPath(), "loom"), "code: {max_bounces: 2, hard_max_bounces: 3}\n")
	}
	// budget returns the Code-Review budget and hard cap the wiring of a run of recipe at the location carries.
	budget := func(at *lymcwd.Location, recipe string) (int, int, error) {
		c := &loomCLI{runID: shedrun.SelfRunID, recipe: recipe}
		if err := c.wire(at, at.AnchorPath()); err != nil {
			return 0, 0, err
		}
		segment := c.env.Segments["Code-Review"]
		return segment.MaxBounces, segment.HardMaxBounces, nil
	}
	want := func(step string, at *lymcwd.Location, recipe string, wantSoft, wantHard int) {
		t.Helper()
		if soft, hard, err := budget(at, recipe); err != nil || soft != wantSoft || hard != wantHard {
			t.Errorf("wire() with %s = a code budget of %d, %d, %v; want %d, %d and nil", step, soft, hard, err, wantSoft, wantHard)
		}
	}
	pair := location.WorktreePath()

	seedGate("wide")
	gitkit.CommitFile(t, pair, "notes.md", "content\n", "add notes.md")
	want("a Markdown-only change", location, shedrun.RecipeDarn, 0, 1)

	gitkit.CommitFile(t, hub.PrimeWorktree(), "core/c.go", "content\n", "add core/c.go")
	gitkit.Git(t, pair, "merge", "-q", "--no-edit", gitkit.CurrentBranch(t, hub.PrimeWorktree()))
	gitkit.Git(t, pair, "mv", "core/c.go", "moved.md")
	gitkit.Git(t, pair, "commit", "-q", "-m", "move core/c.go")
	want("a file moved out of a high-risk path", location, shedrun.RecipeDarn, 3, 4)
	want("a profile with no block for the recipe", location, shedrun.RecipePawl, 2, 3)
	want("a run that records no parent branch", hub.Location, shedrun.RecipeDarn, 2, 3)

	writeConfigFile(t, configengine.ConfigFile(hub.BoardDir(), "profiles"), "bad:\n  darn:\n    loom: {code: {max_bounces: -1}}\nold:\n  loom:\n    loom: {code: {max_bounces: 1}}\n")
	for _, tt := range []struct {
		profile, recipe string
		wantNames       []string
	}{
		{"bad", shedrun.RecipeDarn, []string{"profiles.bad.darn.loom.code.max_bounces", "lym config profiles"}},
		{"old", shedrun.RecipeTapestry, []string{"gate.risk.high_profile", "rename the block"}},
	} {
		seedGate(tt.profile)
		if _, _, err := budget(location, tt.recipe); err == nil || !strings.Contains(err.Error(), tt.wantNames[0]) || !strings.Contains(err.Error(), tt.wantNames[1]) {
			t.Errorf("wire() under profile %q error = %v; want one naming %q", tt.profile, err, tt.wantNames)
		}
	}

	seedGate("wide")
	origin, found, err := fabricengine.ReadOriginFor(hub.Location, hubforge.TemplatePairSlug)
	if err != nil || !found {
		t.Fatalf("ReadOriginFor() = _, %v, %v; want the pair's origin record", found, err)
	}
	origin.ParentBranch = "vanished-parent-branch"
	if err := fabricengine.WriteOrigin(new(fabricengine.Mutations), hub.Location, hubforge.TemplatePairSlug, origin); err != nil {
		t.Fatalf("WriteOrigin() = %v; want nil", err)
	}
	want("a change that cannot be read", location, shedrun.RecipeDarn, 2, 3)
}

// wiringRiskBudgetReachesEveryReader pins that the run reads one budget under gate.risk:
// the wired Code-Review segment and the circling hard cap each take it.
// The hub's gate.yaml ranks core/ high and Markdown low,
// and the profiles are the template's: wide's darn block sets 3 and 4 rounds.
// A layered hard cap no profile holds shows a reader that skips the profile.
func wiringRiskBudgetReachesEveryReader(t *testing.T, hub *hubforge.Hub, location *lymcwd.Location) {
	writeConfigFile(t, boardConfigFile(hub.Path, "darn"), darnConfig("3"))
	writeConfigFile(t, boardConfigFile(hub.Path, "gate"), strings.NewReplacer(
		"high_paths: []", `high_paths: ["core/*"]`,
		"low_paths: []", `low_paths: ["*.md"]`,
		`high_profile: ""`, `high_profile: "wide"`,
		`low_profile: ""`, `low_profile: "speed"`,
	).Replace(gateConfigWithTwoTiers()))

	writeConfigFile(t, configengine.LocalFile(location.AnchorPath(), "loom"), "code: {max_bounces: 2, hard_max_bounces: 9}\n")
	gitkit.CommitFile(t, location.WorktreePath(), "core/c.go", "content\n", "add core/c.go")

	c := &loomCLI{runID: shedrun.SelfRunID, recipe: shedrun.RecipeDarn}
	if err := c.wire(location, location.AnchorPath()); err != nil {
		t.Fatalf("wire() = %v; want nil", err)
	}
	if segment := c.env.Segments["Code-Review"]; segment.MaxBounces != 3 || segment.HardMaxBounces != 4 {
		t.Errorf("Segments[Code-Review] over a high-risk change = %+v; want budget 3 and hard cap 4", segment)
	}

	// Circling continue refuses a round escalated at the profile's hard cap and names the way forward that raises it.
	if err := shedrun.WriteSeed(location, shedrun.SelfRunID, shedrun.Seed{Recipe: shedrun.RecipeDarn, Driver: shedrun.DriverGo}); err != nil {
		t.Fatalf("WriteSeed() = %v; want nil", err)
	}
	t.Cleanup(func() { _ = os.Remove(shedrun.SeedFile(location, shedrun.SelfRunID)) })
	awaiting := shedengine.Status{State: shedengine.StateAwaiting, CurrentProducer: loomshed.NameCodeBouncer}
	if err := state.WriteJSON(shedrun.StatusFile(location, shedrun.SelfRunID), shedrun.StatusLock(location, shedrun.SelfRunID), awaiting); err != nil {
		t.Fatalf("seed the run status: %v", err)
	}
	runDir := filepath.Join(loomengine.LoomReviewsDir(location), "code")
	for round := 1; round <= 4; round++ {
		writeTestFile(t, filepath.Join(runDir, fmt.Sprintf("round-%d-review.md", round)), "review\n")
	}
	writeTestFile(t, filepath.Join(runDir, "round-4-escalation.md"), "---\nround: 4\ncause: budget\nunreadable: false\nlive_red: true\n---\n")

	code, out := wiringRunCLI(t, location.WorktreePath(), "circling", "continue")

	for _, want := range []string{"hard cap 4", "lym config profiles --set wide.darn.loom.code.hard_max_bounces=<n>"} {
		if code != 1 || !strings.Contains(envelope.Decode(t, out).Error, want) {
			t.Errorf("circling continue over a high-risk change = %d, %s; want 1 and an error holding %q", code, out, want)
		}
	}
}

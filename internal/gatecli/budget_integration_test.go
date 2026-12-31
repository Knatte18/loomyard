// budget_integration_test.go checks the package time budget of `lym gate test`, its findings, notices and re-runs,
// the cost findings that name a landing the branch lacks, over a hub with a task pair,
// and the test count finding of a branch that adds a test, which a stated rise lifts.
// A card gate call with later cards to come leaves that finding to the call over the committed cards.
// It also checks which folders of the worktree a stated rise takes as an import path.

package gatecli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testcost"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmwire"
)

func TestBudgetFindings_OverAHubsBranches(t *testing.T) {
	tiergate.Require(t, 1)
	// The rows share the one hub, whose pair the last step merges.
	t.Parallel()

	const pkg = "example.com/m/a"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}})
	prime, pair := h.PrimeWorktree(), h.PairCodeWorktree(hubforge.TemplatePairSlug)
	location, err := lymcwd.ResolveWorktree(pair)
	if err != nil {
		t.Fatal(err)
	}
	parent := gitkit.CurrentBranch(t, prime)
	held := gitkit.RevParse(t, pair, "HEAD")
	landed := gitkit.CommitFile(t, prime, "landed.txt", "landed\n", "a landing on the parent branch")
	gitkit.Git(t, prime, "checkout", "-q", "-b", "beam", held)
	elsewhere := gitkit.CommitFile(t, prime, "elsewhere.txt", "elsewhere\n", "a landing on another branch")
	gitkit.Git(t, prime, "checkout", "-q", parent)
	unknown := strings.Repeat("c0ffee12", 5)

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/m\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := gateslot.Config{PackageBudgetSec: 1, PackageCountMargin: 0.2, PackageCPUFactor: 1.5, Tiers: map[string]gateslot.Tier{"tier0": {}}}
	run := tierRun{
		number: 0, tier: gateslot.Tier{Command: "go test -json {targets} {args}", Counter: counterGoJSON, TestCache: true},
		invocations: []invocation{{dir: root, targets: []string{"./..."}}},
	}
	// costOf returns a cost with gitCalls git calls and cpu user seconds.
	costOf := func(gitCalls int, cpu float64) testcost.Cost {
		return testcost.Cost{Counts: testcost.Counts{GitCalls: gitCalls}, UserSeconds: cpu}
	}

	// landing is one landing's commit and what it measured of the package.
	type landing struct {
		commit   string
		gitCalls int
		cpu      float64
		// host is the machine that measured it, empty for neve; heldFarm was held to fewer CPUs than it has.
		host string
	}
	const heldFarm = "heldfarm"
	// judge runs the package at gitCalls, cpu and sleep seconds asleep.
	// It returns the run's cost findings, the packages whose baseline is behind and the run's causes.
	// The baseline is 30 git calls, 4 CPU seconds and no sleep.
	// countsBy is a landing that lowers the baseline's git calls,
	// and cpuBy one that lowers its CPU time.
	// The landings of later follow them, each landing a second after the one before.
	judge := func(t *testing.T, countsBy, cpuBy string, gitCalls int, cpu, sleep float64, later ...landing) (findings []gateslot.CostOverrun, behind, causes []string) {
		t.Helper()
		gateDir, now := t.TempDir(), time.Now()
		path := gateslot.BaselinesPath(gateDir)
		const tree = "tree"
		for i, landing := range append([]landing{{"", 31, 5, ""}, {countsBy, 30, 5, ""}, {cpuBy, 30, 4, ""}}, later...) {
			host := "neve"
			if landing.host != "" {
				host = landing.host
			}
			measured := []gateslot.Measurement{{Tier: 0, Host: host, Costs: map[string]testcost.Cost{pkg: costOf(landing.gitCalls, landing.cpu)}}}
			if host == heldFarm {
				measured[0].CPUs = farmwire.CPUs{Allowed: 4, Online: 8}
			}
			if err := gateslot.KeepMeasurement(path, "seed", gateslot.MeasuredTree{ID: tree}, measured, now); err != nil {
				t.Fatal(err)
			}
			landedAt := now.Add(time.Duration(i) * time.Second)
			if err := gateslot.SettleMeasurement(path, "seed", gateslot.Landing{Commit: landing.commit, Tree: tree}, nil, landedAt); err != nil {
				t.Fatal(err)
			}
		}
		line := fmt.Sprintf(`lym test cost: {"processes":0,"git_calls":%d,"tmux_servers":0,"sleep_seconds":%g,"user_seconds":%g,"system_seconds":0}`+"\n", gitCalls, sleep, cpu)
		times := measuredTimes(t, goPackageEvent(pkg, "start", "", 0, 0), goPackageEvent(pkg, "output", line, 0, 0), goPackageEvent(pkg, "pass", "", 0, 0.5))
		request := testRequest{root: root, stderr: io.Discard, hostLoad: func(context.Context) float64 { return 0 }}
		e := &execution{
			ctx: t.Context(), request: request, budget: newBudgetPolicy(cfg, request), ratchet: newRatchetPolicy(cfg, request, gateDir, now),
			touched: map[string]bool{filepath.Join(root, "a"): true}, host: "neve", runLogDir: t.TempDir(), location: location,
		}
		got := e.checkBudget(run, tierResult{packageTimes: times}, func(tierRun) (tierResult, string) {
			return tierResult{packageTimes: times}, ""
		})
		return got.record.CostFindings, e.report(run, got, slotWait{}).baselinesBehind, got.causes
	}

	tests := []struct {
		name            string
		countsBy, cpuBy string
		gitCalls        int
		cpu             float64
		want            string
		// later are the landings after the baseline's, oldest first.
		later []landing
		// passes says the run has no finding, since its branch already had all of the rise but what a change may add.
		passes bool
		// wantCause are texts the finding's line holds.
		wantCause []string
		sleep     float64
	}{
		{name: "CountsLandingOnTheParent", countsBy: landed, cpuBy: held, gitCalls: 40, cpu: 4, want: landed},
		{name: "LandingTheBranchHolds", countsBy: held, cpuBy: held, gitCalls: 40, cpu: 4},
		{name: "LandingOnAnotherBranch", countsBy: elsewhere, cpuBy: held, gitCalls: 40, cpu: 4},
		{name: "CommitTheRepositoryLacks", countsBy: unknown, cpuBy: held, gitCalls: 40, cpu: 4},
		{name: "CPULandingDoesNotNameACountsRise", countsBy: held, cpuBy: landed, gitCalls: 40, cpu: 4},
		{name: "CountsLandingDoesNotNameACPURise", countsBy: landed, cpuBy: held, gitCalls: 30, cpu: 20},
		{name: "CPULandingOnTheParent", countsBy: held, cpuBy: landed, gitCalls: 30, cpu: 20, want: landed},
		{name: "RisesTheNewestLandingTheBranchHoldsHad", countsBy: held, cpuBy: held, gitCalls: 40, cpu: 20, later: []landing{{held, 39, 19.5, ""}}, passes: true},
		{name: "RiseALittlePastTheNewestLandingTheBranchHolds", countsBy: held, cpuBy: held, gitCalls: 40, cpu: 8, later: []landing{{held, 36, 6.5, ""}}, passes: true},
		{name: "SleepBesideGitCallsTheBranchAlreadyHad", countsBy: held, cpuBy: held, gitCalls: 40, cpu: 4, sleep: 36, later: []landing{{held, 39, 4, ""}}, passes: true},
		{
			name: "RiseFarPastTheNewestLandingTheBranchHolds", countsBy: held, cpuBy: held, gitCalls: 50, cpu: 12,
			later: []landing{{held, 37, 6.5, ""}, {landed, 39, 5, "septim"}},
			wantCause: []string{
				"the git calls baseline was measured in tier0 on septim at landing " + landed + " on ",
				"the newest landing's run measured 39 on septim at landing " + landed + " on ",
				"this change added 13 git calls to the 37 ", "the CPU seconds baseline was measured in tier0 on neve at landing " + held + " on ",
				"the newest landing's run on that machine measured 6.5 on neve at landing " + held + " on ", "this change added 5.5 CPU seconds to the 6.5 ",
			},
		},
		{name: "CPURiseALandingTheBranchHoldsHad", countsBy: held, cpuBy: held, gitCalls: 30, cpu: 44, later: []landing{{held, 30, 40, ""}}, passes: true},
		{
			name: "RisePastALandingMeasuredOnAHeldFarm", countsBy: held, cpuBy: held, gitCalls: 80, cpu: 4,
			later:     []landing{{held, 39, 4, ""}, {held, 60, 4, heldFarm}},
			wantCause: []string{"the newest landing's run measured 60 on " + heldFarm + " at landing " + held + " on ", "this change added 20 git calls to the 60 "},
		},
		{name: "RiseWithinTheMarginOfALandingFarPastTheOnesBefore", countsBy: held, cpuBy: held, gitCalls: 70, cpu: 4, later: []landing{{held, 60, 4, ""}}, passes: true},
		{name: "RiseOnlyALandingTheBranchLacksHad", countsBy: held, cpuBy: held, gitCalls: 30, cpu: 20, later: []landing{{landed, 30, 20, ""}}, want: landed},
		{name: "RiseWithinTheAllowanceOverALandingTheBranchLacks", countsBy: held, cpuBy: held, gitCalls: 30, cpu: 10, later: []landing{{landed, 30, 8, ""}}, want: landed},
		{name: "CheaperParentLandingAfterTheHeldOne", countsBy: held, cpuBy: held, gitCalls: 40, cpu: 4, later: []landing{{held, 40, 4, ""}, {landed, 30, 4, ""}}, passes: true},
		{name: "CheaperLandingElsewhereAfterTheHeldOne", countsBy: held, cpuBy: held, gitCalls: 40, cpu: 4, later: []landing{{held, 40, 4, ""}, {elsewhere, 30, 4, ""}}, passes: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			findings, behind, causes := judge(t, tt.countsBy, tt.cpuBy, tt.gitCalls, tt.cpu, tt.sleep, tt.later...)
			if passes := len(findings) == 0; passes != tt.passes {
				t.Fatalf("CostFindings = %+v; want none: %v", findings, tt.passes)
			}
			if len(findings) > 0 && findings[0].LackedCommit != tt.want {
				t.Errorf("LackedCommit = %q; want %q", findings[0].LackedCommit, tt.want)
			}
			for _, want := range tt.wantCause {
				if !strings.Contains(strings.Join(causes, "\n"), want) {
					t.Errorf("causes = %q; want one holding %q", causes, want)
				}
			}
			var wantBehind []string
			if tt.want != "" {
				wantBehind = []string{pkg}
			}
			if diff := cmp.Diff(wantBehind, behind); diff != "" {
				t.Errorf("baselinesBehind mismatch (-want +got):\n%s", diff)
			}
		})
	}

	// TestOne counts as two tests: the function and its one subtest call, however many rows its table holds.
	const oneTest = "package a\n\nimport \"testing\"\n\nfunc TestOne(t *testing.T) {\n" +
		"\tfor _, row := range []string{\"x\", \"y\"} {\n\t\tt.Run(row, func(t *testing.T) {})\n\t}\n}\n"
	gitkit.CommitFile(t, prime, "go.mod", "module example.com/m\n", "a Go module")
	gitkit.CommitFile(t, prime, "a/a_test.go", oneTest, "a package with one table test")
	gitkit.Git(t, pair, "merge", "-q", "--no-edit", parent)
	if findings, _, _ := judge(t, landed, held, 40, 4, 0); len(findings) != 1 || findings[0].LackedCommit != "" {
		t.Errorf("CostFindings after the merge of the parent branch = %+v; want one that lacks no commit", findings)
	}

	gateDir := t.TempDir()
	// countFindings returns the test count findings and the exit code of a check of pkg on the pair,
	// after each shape changes the execution.
	countFindings := func(t *testing.T, pkg string, shape ...func(*execution)) ([]gateslot.TestCountRise, int) {
		t.Helper()
		request := testRequest{root: pair, stderr: io.Discard, hostLoad: func(context.Context) float64 { return 0 }}
		e := &execution{
			ctx: t.Context(), request: request, cfg: cfg, budget: newBudgetPolicy(cfg, request),
			ratchet: newRatchetPolicy(cfg, request, gateDir, time.Now()), inHub: true, touched: map[string]bool{},
			host: "neve", runLogDir: t.TempDir(), location: location, slug: hubforge.TemplatePairSlug,
		}
		for _, set := range shape {
			set(e)
		}
		times := measuredTimes(t, goPackageEvent(pkg, "start", "", 0, 0), goPackageEvent(pkg, "pass", "", 0, 0.5))
		got := e.checkBudget(run, tierResult{packageTimes: times}, func(tierRun) (tierResult, string) {
			return tierResult{packageTimes: times}, ""
		})
		// A card gate call may leave its count to a later call, so only a call of no key answers as the check without a run.
		if e.request.gate == "" {
			rises, err := testCountRises(t.Context(), location, cfg, gateDir, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(got.record.TestCountFindings, rises); diff != "" {
				t.Errorf("the check without a run differs from the run's findings (-run +check):\n%s", diff)
			}
		}
		return got.record.TestCountFindings, got.record.ExitCode
	}
	if err := os.Mkdir(filepath.Join(pair, "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitkit.Git(t, pair, "mv", "a/a_test.go", "b/a_test.go")
	if findings, code := countFindings(t, "example.com/m/b"); len(findings) != 0 || code != 0 {
		t.Errorf("a branch moving a package's tests: exit %d, TestCountFindings %+v; want exit 0 and none", code, findings)
	}
	gitkit.Git(t, pair, "mv", "b/a_test.go", "a/a_test.go")

	if err := os.WriteFile(filepath.Join(pair, "a", "a_test.go"), []byte(oneTest+"\nfunc TestTwo(t *testing.T) {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wantRise := []gateslot.TestCountRise{{Package: pkg, Baseline: 2, Counted: 3}}
	findings, code := countFindings(t, pkg)
	if diff := cmp.Diff(wantRise, findings); diff != "" || code != 1 {
		t.Errorf("a branch adding a test: exit %d; want 1; TestCountFindings mismatch (-want +got):\n%s", code, diff)
	}
	plankit.Write(t, planparser.PlanDir(location.AnchorPath()), plankit.Plan{Approved: true, Cards: []plankit.Card{
		{Number: 1, Slug: "adds", Groups: []plankit.Group{{Label: "Edit", Targets: []string{"a/a_test.go"}}}},
		{Number: 2, Slug: "deletes", Groups: []plankit.Group{{Label: "Edit", Targets: []string{"a/a_test.go"}}}},
	}})
	for _, call := range []struct {
		name        string
		cards       []string
		uncommitted bool
		wantFinding bool
	}{
		{"an uncommitted card with a later card to come", []string{"1"}, true, false},
		{"the plan's last card, uncommitted", []string{"2"}, true, true},
		{"a committed card with a later card to come", []string{"1"}, false, true},
		{"every card of the plan, committed", []string{"1", "2"}, false, true},
	} {
		var stderr bytes.Buffer
		findings, code := countFindings(t, pkg, func(e *execution) {
			e.request.gate, e.request.cards, e.request.stderr, e.uncommitted = gateslot.CardGateKey, call.cards, &stderr, call.uncommitted
		})
		if found := len(findings) == 1 && code == 1; found != call.wantFinding || (!found && (len(findings) != 0 || code != 0)) {
			t.Errorf("a card gate call over %s: exit %d, TestCountFindings %+v; want a finding: %v", call.name, code, findings, call.wantFinding)
		}
		if noticed := strings.Contains(stderr.String(), pkg+" declares 3 tests, past the 2"); noticed == call.wantFinding {
			t.Errorf("a card gate call over %s: stderr = %q; want a notice of the count: %v", call.name, stderr.String(), !call.wantFinding)
		}
	}
	// raise records a stated rise of pkg's test count baseline for the task slug.
	raise := func(slug string) {
		t.Helper()
		if err := gateslot.RaiseBaselines(gateslot.BaselinesPath(gateDir), []string{pkg}, slug, "a broad test of a new area", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	raise("another-task")
	findings, code = countFindings(t, pkg)
	if diff := cmp.Diff(wantRise, findings); diff != "" || code != 1 {
		t.Errorf("a branch adding a test after another task's rise: exit %d; want 1; TestCountFindings mismatch (-want +got):\n%s", code, diff)
	}
	branch := gitkit.CurrentBranch(t, pair)
	gitkit.Git(t, pair, "checkout", "-q", "--detach")
	if err := fabricengine.WriteDetachMarker(location, branch); err != nil {
		t.Fatal(err)
	}
	if findings, code := countFindings(t, pkg); len(findings) != 0 || code != 0 {
		t.Errorf("a batch's chain commit after another task's rise: exit %d, TestCountFindings %+v; want exit 0 and none", code, findings)
	}
	gitkit.Git(t, pair, "checkout", "-q", branch)
	if err := fabricengine.RemoveDetachMarker(location); err != nil {
		t.Fatal(err)
	}
	raise(hubforge.TemplatePairSlug)
	if findings, code := countFindings(t, pkg); len(findings) != 0 || code != 0 {
		t.Errorf("a branch adding a test after its stated rise: exit %d, TestCountFindings %+v; want exit 0 and none", code, findings)
	}

	// The module in backend is named as its folder, so its packages' import paths are folders of the pair too.
	plankit.WriteTree(t, pair, map[string]string{
		"backend/go.mod":              "module backend\n",
		"backend/store/store_test.go": "package store\n",
	})
	for _, call := range []struct {
		name     string
		pkg      string
		wantCode int
	}{
		{"the import path of a package that is also a folder", "backend/store", 0},
		{"the folder of a package with another import path", "a", 1},
	} {
		var out bytes.Buffer
		if code := clihelp.ExecuteIn(Command(), pair, &out, []string{"baseline", "raise", call.pkg, "--reason", "a broad test"}); code != call.wantCode {
			t.Errorf("baseline raise of %s = %d, output %q; want %d", call.name, code, out.String(), call.wantCode)
		}
		baselines, err := gateslot.ReadBaselines(gateslot.BaselinesPath(hubgeom.GateDir(location)))
		if err != nil {
			t.Fatal(err)
		}
		if raised := baselines.RaisedBy(call.pkg, hubforge.TemplatePairSlug, time.Now()); raised != (call.wantCode == 0) {
			t.Errorf("a rise of %s recorded = %v; want %v", call.name, raised, call.wantCode == 0)
		}
	}
}

func TestGateTest_PackageBudget(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const (
		module    = "example.com/scopes/"
		touched   = module + "slowtouched"
		untouched = module + "slowuntouched"
		exempt    = module + "exempt"
	)
	// The budget is 1 s,
	// and the sleeps sit just past it:
	// load only moves a time further past the bound it is judged against.
	// The exempt test stays well under its 600 s ceiling.
	// The finding and notice corners are rows of TestBudgetJudgment;
	// this flow proves what a real go test run records.
	// slowTest returns the source of package name, with one test, TestSlow, that sleeps 1.1 s.
	slowTest := func(name string) string {
		return "package " + name + "\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestSlow(t *testing.T) { time.Sleep(1100 * time.Millisecond) }\n"
	}
	f := newScopesHub(t)
	config := scopesConfigWith(t, "go", func(cfg map[string]any) {
		cfg["package_budget_sec"] = 1
		cfg["package_budget_exempt"] = []map[string]any{{"package": exempt, "budget_sec": 600}}
		cfg["gates"] = map[string]any{
			"probe":  map[string]any{"tiers": []int{5}, "scope": "all"},
			"upkeep": map[string]any{"tiers": []int{0}, "scope": "marked"},
		}
	})
	if err := os.WriteFile(f.configPath, config, 0o644); err != nil {
		t.Fatal(err)
	}
	// The packages sit at the merge base, so only the edit below touches one of them.
	plankit.WriteTree(t, f.prime, map[string]string{
		"slowtouched/s.go":        "package slowtouched\n",
		"slowtouched/s_test.go":   slowTest("slowtouched"),
		"slowuntouched/s.go":      "package slowuntouched\n",
		"slowuntouched/s_test.go": slowTest("slowuntouched"),
		"exempt/e.go":             "package exempt\n",
		// TestHeld runs only under the upkeep gate, so the probe call leaves it out and the run stays whole.
		"exempt/e_test.go": "package exempt\n\nimport \"testing\"\n\nfunc TestFast(t *testing.T) {}\n\n//lym:only upkeep\nfunc TestHeld(t *testing.T) {}\n",
	})
	gitkit.Git(t, f.prime, "add", "slowtouched", "slowuntouched", "exempt")
	gitkit.Git(t, f.prime, "commit", "-q", "-m", "add the budget packages")
	gitkit.Git(t, f.pair, "merge", "--ff-only", "-q", "main")
	f.edit(t, "slowtouched/s_test.go", slowTest("slowtouched")+"\n// touched by the change under test\n")

	g := startGate(t, gateRun{cwd: f.pair, realGo: true, args: []string{"test", "--gate", "probe", "./slowtouched", "./slowuntouched", "./exempt", "--", "-count=1"}})
	g.exit = g.wait(t)
	output := g.stdout.String() + g.stderr.String()

	if g.exit != 1 {
		t.Errorf("exit code = %d, output %q; want 1, the touched package over its budget", g.exit, output)
	}
	lines := strings.Split(output, "\n")
	// linesWith returns the lines of output that contain every one of parts.
	linesWith := func(parts ...string) []string {
		var found []string
	next:
		for _, line := range lines {
			for _, part := range parts {
				if !strings.Contains(line, part) {
					continue next
				}
			}
			found = append(found, line)
		}
		return found
	}
	if want := "budget findings: " + touched + "; other failures: none"; !strings.Contains(output, want) {
		t.Errorf("output = %q; want the budget line %q", output, want)
	}

	records := linesWith("gate test: tier5 ", " log ")
	if len(records) != 1 {
		t.Fatalf("tier5 summary lines = %q; want one run record for the tier run", records)
	}
	record, _ := runRecordOf(t, output, 5)
	if len(record.BudgetFindings) != 1 || record.BudgetFindings[0].Package != touched {
		t.Errorf("budget findings = %+v; want one, for %s", record.BudgetFindings, touched)
	}
	if len(record.BudgetNotices) != 1 || record.BudgetNotices[0].Package != untouched {
		t.Errorf("budget notices = %+v; want one, for %s", record.BudgetNotices, untouched)
	}
	if len(record.BudgetRerun) == 0 {
		t.Error("budget re-run launches = none; want the touched package's")
	}
	for _, launch := range record.BudgetRerun {
		if launch.Package != touched {
			t.Errorf("budget re-run launch = %+v; want %s alone", launch, touched)
		}
	}
	// The re-run's launches stay out of Launches, which holds the first run alone.
	launched := map[string]int{}
	for _, launch := range record.Launches {
		launched[launch.Package]++
	}
	for _, pkg := range []string{touched, untouched, exempt} {
		if launched[pkg] != 1 {
			t.Errorf("launches of %s = %d in %+v; want 1, the first run's", pkg, launched[pkg], record.Launches)
		}
	}
	// The record keeps each package's slowest tests from the first run, sorted by package.
	slowest := map[string][]gateslot.TestTime{}
	var order []string
	for _, pkg := range record.SlowestTests {
		slowest[pkg.Package] = pkg.Tests
		order = append(order, pkg.Package)
	}
	if want := []string{exempt, touched, untouched}; !slices.Equal(order, want) {
		t.Errorf("slowest tests packages = %v; want %v", order, want)
	}
	for _, pkg := range []string{touched, untouched} {
		if tests := slowest[pkg]; len(tests) != 1 || tests[0].Test != "TestSlow" || tests[0].Seconds <= 1 {
			t.Errorf("slowest tests of %s = %+v; want TestSlow alone, over 1 s", pkg, tests)
		}
	}
	if tests := slowest[exempt]; len(tests) != 1 || tests[0].Test != "TestFast" {
		t.Errorf("slowest tests of %s = %+v; want TestFast alone", exempt, tests)
	}
}

// budget_integration_test.go drives `lym gate test` with a real go test tier over a hubforge hub with a task pair.
// It covers the package time budget:
// the re-run of a touched package over its budget, its finding and the notice of an untouched one.
// It spawns git, `go list` and `go test`.

package gatecli

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestGateTest_PackageBudget(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const (
		module    = "example.com/scopes/"
		touched   = module + "slowtouched"
		untouched = module + "slowuntouched"
		exempt    = module + "exempt"
	)
	// The budget is the smallest the config allows, 1 s, and the sleeps sit just past it:
	// load only moves a time further past the bound it is judged against.
	// The exempt test stays well under its 600 s ceiling.
	// The finding and notice corners are rows of TestBudgetJudgment; this flow proves them over a real go test run.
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
		// The call's key holds TestHeld back, so the gate adds a -skip of its own, which keeps the run a whole one.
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
	if len(record.BudgetFindings) != 1 {
		t.Fatalf("budget findings = %+v; want one, for %s", record.BudgetFindings, touched)
	}
	finding := record.BudgetFindings[0]
	if finding.Package != touched || finding.BudgetSec != 1 || finding.Exempt || finding.FirstSeconds <= 1 || finding.RerunSeconds <= 1 ||
		len(finding.SlowestTests) == 0 || finding.SlowestTests[0].Test != "TestSlow" {
		t.Errorf("budget finding = %+v; want %s over the default 1 s in both runs, its slowest test TestSlow", finding, touched)
	}
	if len(record.BudgetNotices) != 1 {
		t.Fatalf("budget notices = %+v; want one, for %s", record.BudgetNotices, untouched)
	}
	if notice := record.BudgetNotices[0]; notice.Package != untouched || notice.Kind != gateslot.BudgetNoticeUntouched || notice.Seconds <= 1 {
		t.Errorf("budget notice = %+v; want an untouched notice of %s over 1 s", notice, untouched)
	}
	if len(record.BudgetRerun) == 0 {
		t.Error("budget re-run launches = none; want the touched package's")
	}
	for _, launch := range record.BudgetRerun {
		if launch.Package != touched {
			t.Errorf("budget re-run launch = %+v; want %s alone", launch, touched)
		}
	}
	// The re-run's launches stay out of Launches, so a report sums the first run alone.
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

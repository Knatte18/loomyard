// budget_test.go covers the package time budget and the cost ratchet of a tier run.
// It covers the measured times, their judgment against the budget and the re-run of a touched package over it,
// and the measured costs, their judgment against the cost baselines and what a finalize run keeps for them.

package gatecli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testcost"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmwire"
)

// budgetTestEvent renders one test-level `go test -json` event line of test in pkg, without its newline.
func budgetTestEvent(pkg, test, action string, elapsed float64) string {
	line, err := json.Marshal(map[string]any{"Action": action, "Package": pkg, "Test": test, "Elapsed": elapsed})
	if err != nil {
		panic(err)
	}
	return string(line)
}

// measuredTimes returns the package times measured over lines of `go test -json` output.
func measuredTimes(t *testing.T, lines ...string) map[string]packageTime {
	t.Helper()
	counter, err := newCounter(counterGoJSON, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(counter, strings.Join(lines, "\n")+"\n"); err != nil {
		t.Fatal(err)
	}
	if err := counter.Flush(); err != nil {
		t.Fatal(err)
	}
	return counter.result().packageTimes
}

func TestBudgetJudgment(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		pkgA   = "example.com/m/a"
		pkgB   = "example.com/m/b"
		exempt = "example.com/m/x"
	)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/m\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := gateslot.Config{
		PackageBudgetSec: 1, PackageBudgetExempt: []gateslot.BudgetExemption{{Package: exempt, BudgetSec: 600}},
		PackageCountMargin: 0.2, PackageCPUFactor: 1.5,
		Tiers: map[string]gateslot.Tier{"tier0": {}, "tier2": {Covers: []int{0}}},
	}
	run := tierRun{
		number: 0, tier: gateslot.Tier{Command: "go test -json {targets} {args}", Counter: counterGoJSON, TestCache: true},
		invocations: []invocation{{dir: root, targets: []string{"./..."}}},
	}
	// Package a is the one the change touches.
	touched := map[string]bool{filepath.Join(root, "a"): true}
	// slowA returns the lines of a passing run of package a that took seconds,
	// with TestSlow and its subtest taking test seconds each and TestFast 0.01.
	slowA := func(seconds, test float64) []string {
		return []string{
			goPackageEvent(pkgA, "start", "", 0, 0),
			budgetTestEvent(pkgA, "TestFast", "pass", 0.01),
			budgetTestEvent(pkgA, "TestSlow/case", "pass", test),
			budgetTestEvent(pkgA, "TestSlow", "pass", test),
			goPackageEvent(pkgA, "pass", "", 0, seconds),
		}
	}
	// slowestA returns the slowest tests of package a in a run whose TestSlow took test seconds.
	slowestA := func(test float64) []gateslot.TestTime {
		return []gateslot.TestTime{{Test: "TestSlow", Seconds: test}, {Test: "TestFast", Seconds: 0.01}}
	}
	// slept returns the lines of a passing run of pkg within its time budget whose test binary printed a cost line:
	// 40 processes, gitCalls git calls, sleep seconds asleep and cpu CPU seconds.
	slept := func(pkg string, gitCalls int, sleep, cpu float64) []string {
		line := fmt.Sprintf(`lym test cost: {"processes":40,"git_calls":%d,"tmux_servers":0,"sleep_seconds":%g,"user_seconds":%g,"system_seconds":0}`+"\n", gitCalls, sleep, cpu)
		return []string{goPackageEvent(pkg, "start", "", 0, 0), goPackageEvent(pkg, "output", line, 0, 0), goPackageEvent(pkg, "pass", "", 0, 0.5)}
	}
	// costed returns the lines slept returns for a run that never slept.
	costed := func(pkg string, gitCalls int, cpu float64) []string { return slept(pkg, gitCalls, 0, cpu) }
	// sleptCost returns the cost of 40 processes, gitCalls git calls, sleep seconds asleep and 4 CPU seconds.
	sleptCost := func(gitCalls int, sleep float64) testcost.Cost {
		return testcost.Cost{Counts: testcost.Counts{Processes: 40, GitCalls: gitCalls, SleepSeconds: sleep}, UserSeconds: 4}
	}
	// costOf returns the cost of 40 processes, gitCalls git calls and cpu CPU seconds.
	costOf := func(gitCalls int, cpu float64) testcost.Cost {
		return testcost.Cost{Counts: testcost.Counts{Processes: 40, GitCalls: gitCalls}, UserSeconds: cpu}
	}
	// rerunCosted returns a re-run whose output is lines.
	rerunCosted := func(lines []string) func(*testing.T) (tierResult, string) {
		return func(t *testing.T) (tierResult, string) {
			return tierResult{packageTimes: measuredTimes(t, lines...)}, ""
		}
	}
	// costSeed is one baseline the record holds before the run: of pkg in tier on host.
	type costSeed struct {
		tier     int
		host     string
		pkg      string
		gitCalls int
		cpu      float64
		// cpus are the CPUs a farm named for the measuring run.
		cpus farmwire.CPUs
		// skipped are the tests of pkg the measuring run skipped.
		skipped []string
	}
	// Septim is a farm of 32 CPUs, in WSL or on Linux alone, and in the last case held to half of them.
	inWSL, native, held := farmwire.CPUs{Allowed: 32, Online: 32, InWSL: true}, farmwire.CPUs{Allowed: 32, Online: 32},
		farmwire.CPUs{Allowed: 16, Online: 32, InWSL: true}
	// septimA is package a's baseline on septim, measured with cpus.
	septimA := func(cpus farmwire.CPUs) []costSeed {
		return []costSeed{{host: "septim", pkg: pkgA, gitCalls: 30, cpu: 6, cpus: cpus}}
	}
	// rerunOnSeptim returns a re-run on septim with cpus whose output is lines.
	rerunOnSeptim := func(cpus farmwire.CPUs, lines []string) func(*testing.T) (tierResult, string) {
		return func(t *testing.T) (tierResult, string) {
			return tierResult{record: gateslot.RunRecord{Host: "septim", FarmCPUs: cpus}, packageTimes: measuredTimes(t, lines...)}, ""
		}
	}
	// septimCPU is the rise of package a's CPU time on septim to 20 seconds.
	septimCPU := gateslot.CostRise{Measure: "CPU seconds", Baseline: 6, Measured: 20, Allowed: 10}
	// sleepRise is the rise of package a's sleep seconds to 36 over a baseline of none.
	sleepRise := gateslot.CostRise{Measure: "sleep seconds", Baseline: 0, Measured: 36, Allowed: 6}
	seedsA := []costSeed{{host: "neve", pkg: pkgA, gitCalls: 30, cpu: 4}, {host: "septim", pkg: pkgA, gitCalls: 30, cpu: 6}}
	seedB := []costSeed{{host: "neve", pkg: pkgB, gitCalls: 30, cpu: 4}}
	// seedSkippingA is package a's baseline from a landing that skipped its watched test.
	seedSkippingA := []costSeed{{host: "neve", pkg: pkgA, gitCalls: 30, cpu: 4, skipped: []string{"TestWatched"}}}

	tests := []struct {
		name string
		gate string
		diff bool
		// first is the tier run's output, and rerun the budget re-run's; a nil rerun fails the test when one runs.
		first []string
		rerun func(t *testing.T) (tierResult, string)
		// hostBusy are the loads the probe reads on this machine, in order; it reads 0 past them.
		hostBusy []float64
		// wantRerunTargets are the targets the re-run is narrowed to; nil when none runs.
		wantRerunTargets []string
		wantFindings     []gateslot.BudgetFinding
		wantNotices      []gateslot.BudgetNotice
		wantExit         int
		wantBudgetOnly   bool
		wantFailures     int
		// wantOthersStand is whether the call's budget line says another failure stands.
		wantOthersStand bool
		// wantUnconfirmed is whether the run's pass goes uncarried, since its budget re-run confirmed nothing.
		wantUnconfirmed bool
		// firstExit is the tier run's exit code before the budget check.
		firstExit int
		// firstEdited is the tier run's line naming the edited files it kept.
		firstEdited string
		// wantEdited is the line naming the edited files the checked run holds.
		wantEdited string
		// wantLost is whether the run reads as one that lost its prebuilt binary.
		wantLost bool
		// firstHost is the machine the tier run ran on, empty for this machine.
		firstHost string
		// firstCPUs are the CPUs the farm firstHost named for the tier run.
		firstCPUs farmwire.CPUs
		// seeds are the measurements the cost baseline record holds before the run.
		seeds []costSeed
		// toolSkips are the tier run's skips for a missing program.
		toolSkips []toolSkip
		// watchSkipIn is the package the tier run skipped a watched test of, empty for a run that skipped none.
		watchSkipIn string
		// watchTier is the tier of that watched test.
		watchTier        int
		wantPackageCosts []gateslot.PackageCost
		wantCostFindings []gateslot.CostOverrun
		wantCostNotices  []gateslot.CostOverrun
		// wantCostUnconfirmed are the CPU rises the re-run repeated on a loaded host.
		wantCostUnconfirmed []gateslot.CostOverrun
		// testsTouched says the change touches a test file of package a; wantTestsChanged are the finding packages so named.
		testsTouched     bool
		wantTestsChanged []string
		// wantBaselineA is the baseline in tier0 that bounds the same run of package a afterwards, its update time aside.
		// A nil one is not checked.
		wantBaselineA *gateslot.TierBaseline
		// wantWholeGitCalls are the git calls of package a's baseline over all its tests afterwards.
		// It is read only beside wantBaselineA, and 0 is not checked.
		wantWholeGitCalls int
	}{
		{
			name: "a touched package over its budget whose re-run comes in within it passes with a notice", first: slowA(2, 1.5),
			rerun: func(t *testing.T) (tierResult, string) {
				return tierResult{packageTimes: measuredTimes(t, slowA(0.8, 0.7)...)}, ""
			},
			wantRerunTargets: []string{"./a"},
			wantNotices:      []gateslot.BudgetNotice{{Package: pkgA, Kind: gateslot.BudgetNoticeRerunUnder, Seconds: 2, Host: "neve", RerunSeconds: 0.8, RerunHost: "neve", BudgetSec: 1}},
		},
		{
			name:  "a touched package over in both runs on a host other work kept under half busy fails on the lower time, naming that run's slowest tests",
			first: slowA(3, 2.9),
			rerun: func(t *testing.T) (tierResult, string) {
				return tierResult{packageTimes: measuredTimes(t, slowA(2.5, 2.4)...)}, ""
			},
			hostBusy:         []float64{0.3, 0.45},
			wantRerunTargets: []string{"./a"},
			wantFindings: []gateslot.BudgetFinding{{
				Package: pkgA, BudgetSec: 1, FirstSeconds: 3, FirstHost: "neve", RerunSeconds: 2.5, RerunHost: "neve", SlowestTests: slowestA(2.4),
			}},
			wantExit: 1, wantBudgetOnly: true,
		},
		{
			name: "a touched package over in both runs passes unconfirmed when other work kept this host busy around its re-run", first: slowA(3, 2.9),
			rerun: func(t *testing.T) (tierResult, string) {
				return tierResult{packageTimes: measuredTimes(t, slowA(2.5, 2.4)...)}, ""
			},
			hostBusy:         []float64{0.2, 0.8},
			wantRerunTargets: []string{"./a"},
			wantNotices: []gateslot.BudgetNotice{{
				Package: pkgA, Kind: gateslot.BudgetNoticeRerunLoaded, Seconds: 3, Host: "neve", RerunSeconds: 2.5, RerunHost: "neve", HostBusyShare: 0.8, BudgetSec: 1,
			}},
			wantUnconfirmed: true,
		},
		{
			name: "a touched package over in both runs fails when its re-run ran on the farm, whatever load this machine carried", first: slowA(3, 2.9),
			rerun: func(t *testing.T) (tierResult, string) {
				return tierResult{record: gateslot.RunRecord{Host: "kiln"}, packageTimes: measuredTimes(t, slowA(2.5, 2.4)...)}, ""
			},
			hostBusy:         []float64{0.9, 0.9},
			wantRerunTargets: []string{"./a"},
			wantFindings: []gateslot.BudgetFinding{{
				Package: pkgA, BudgetSec: 1, FirstSeconds: 3, FirstHost: "neve", RerunSeconds: 2.5, RerunHost: "kiln", SlowestTests: slowestA(2.4),
			}},
			wantExit: 1, wantBudgetOnly: true,
		},
		{
			name: "a touched package over in both runs passes unconfirmed when other work kept the farm busy around its re-run", first: slowA(3, 2.9),
			firstHost: "septim",
			rerun: func(t *testing.T) (tierResult, string) {
				return tierResult{record: gateslot.RunRecord{Host: "septim"}, farmBusyShare: 0.8, packageTimes: measuredTimes(t, slowA(2.5, 2.4)...)}, ""
			},
			wantRerunTargets: []string{"./a"},
			wantNotices: []gateslot.BudgetNotice{{
				Package: pkgA, Kind: gateslot.BudgetNoticeRerunLoaded, Seconds: 3, Host: "septim", RerunSeconds: 2.5, RerunHost: "septim", HostBusyShare: 0.8, BudgetSec: 1,
			}},
			wantUnconfirmed: true,
		},
		{
			name: "a re-run killed by the tier timeout on a loaded farm passes unconfirmed", first: slowA(3, 2.9),
			firstHost: "septim",
			rerun: func(t *testing.T) (tierResult, string) {
				record := gateslot.RunRecord{ExitCode: 1, TimedOut: true, Host: "septim"}
				return tierResult{record: record, farmBusyShare: 0.75, packageTimes: measuredTimes(t, goPackageEvent(pkgA, "start", "", 0, 0))}, ""
			},
			wantRerunTargets: []string{"./a"},
			wantNotices: []gateslot.BudgetNotice{{
				Package: pkgA, Kind: gateslot.BudgetNoticeRerunVoid, Seconds: 3, Host: "septim", RerunVoid: "it outlived the tier's timeout", BudgetSec: 1,
			}},
			wantUnconfirmed: true,
		},
		{
			name: "a re-run killed by the tier timeout leaves the first time standing", first: slowA(3, 2.9),
			rerun: func(t *testing.T) (tierResult, string) {
				return tierResult{record: gateslot.RunRecord{ExitCode: 1, TimedOut: true}, packageTimes: measuredTimes(t, goPackageEvent(pkgA, "start", "", 0, 0))}, ""
			},
			wantRerunTargets: []string{"./a"},
			wantFindings: []gateslot.BudgetFinding{{
				Package: pkgA, BudgetSec: 1, FirstSeconds: 3, FirstHost: "neve", RerunVoid: "it outlived the tier's timeout", SlowestTests: slowestA(2.9),
			}},
			wantExit: 1, wantBudgetOnly: true,
		},
		{
			name: "a failing test in the re-run fails the call beside the first time's finding", first: slowA(3, 2.9),
			rerun: func(t *testing.T) (tierResult, string) {
				times := measuredTimes(t, goPackageEvent(pkgA, "start", "", 0, 0), budgetTestEvent(pkgA, "TestSlow", "fail", 1), goPackageEvent(pkgA, "fail", "", 0, 1))
				record := gateslot.RunRecord{ExitCode: 1, Failed: 1, Failures: []gateslot.TestFailure{{Package: pkgA, Test: "TestSlow"}}}
				return tierResult{record: record, packageTimes: times, failures: []runFailure{{pkg: pkgA, test: "TestSlow"}}}, ""
			},
			wantRerunTargets: []string{"./a"},
			wantFindings: []gateslot.BudgetFinding{{
				Package: pkgA, BudgetSec: 1, FirstSeconds: 3, FirstHost: "neve", RerunVoid: "it failed in the re-run", SlowestTests: slowestA(2.9),
			}},
			wantExit: 1, wantFailures: 1, wantOthersStand: true,
		},
		{
			name: "a re-run that fails at package level with no failed test fails the call beside the first time's finding", first: slowA(3, 2.9),
			rerun: func(t *testing.T) (tierResult, string) {
				times := measuredTimes(t, goPackageEvent(pkgA, "start", "", 0, 0), goPackageEvent(pkgA, "fail", "", 0, 1))
				return tierResult{record: gateslot.RunRecord{ExitCode: 1}, packageTimes: times, failures: []runFailure{{pkg: pkgA}}}, ""
			},
			wantRerunTargets: []string{"./a"},
			wantFindings: []gateslot.BudgetFinding{{
				Package: pkgA, BudgetSec: 1, FirstSeconds: 3, FirstHost: "neve", RerunVoid: "it failed in the re-run", SlowestTests: slowestA(2.9),
			}},
			wantExit: 1, wantFailures: 1, wantOthersStand: true,
		},
		{
			name: "a stopped re-run that left a stray file fails the call beside the first time's finding", first: slowA(3, 2.9),
			rerun: func(t *testing.T) (tierResult, string) {
				record := gateslot.RunRecord{ExitCode: 1, TimedOut: true}
				times := measuredTimes(t, goPackageEvent(pkgA, "start", "", 0, 0))
				return tierResult{record: record, packageTimes: times, strayLine: "gate test: tier0 left a stray file"}, ""
			},
			wantRerunTargets: []string{"./a"},
			wantFindings: []gateslot.BudgetFinding{{
				Package: pkgA, BudgetSec: 1, FirstSeconds: 3, FirstHost: "neve", RerunVoid: "it outlived the tier's timeout", SlowestTests: slowestA(2.9),
			}},
			wantExit: 1, wantOthersStand: true,
		},
		{
			name: "a stopped re-run that kept an edited file fails the call beside the first time's finding", first: slowA(3, 2.9),
			rerun: func(t *testing.T) (tierResult, string) {
				record := gateslot.RunRecord{ExitCode: 1, TimedOut: true}
				times := measuredTimes(t, goPackageEvent(pkgA, "start", "", 0, 0))
				return tierResult{record: record, packageTimes: times, editedLine: "gate test: tier0 kept an edited file"}, ""
			},
			wantRerunTargets: []string{"./a"},
			wantFindings: []gateslot.BudgetFinding{{
				Package: pkgA, BudgetSec: 1, FirstSeconds: 3, FirstHost: "neve", RerunVoid: "it outlived the tier's timeout", SlowestTests: slowestA(2.9),
			}},
			wantExit: 1, wantOthersStand: true, wantEdited: "gate test: tier0 kept an edited file",
		},
		{
			name: "a slow first run that kept an edited file gets no re-run", first: slowA(3, 2.9), firstExit: 1, firstEdited: "kept",
			wantExit: 1, wantOthersStand: true, wantEdited: "kept",
		},
		{
			name: "a re-run that lost its binary leaves a first run that failed judged", first: slowA(3, 2.9), firstExit: 1,
			rerun: func(t *testing.T) (tierResult, string) {
				times := measuredTimes(t, goPackageEvent(pkgA, "start", "", 0, 0), goPackageEvent(pkgA, "fail", "", 0, 1))
				log := []byte(gateslot.PrebuiltLostNoticeLine("tier0", "/store/lym-0123456789abcdef") + "\n")
				return tierResult{record: gateslot.RunRecord{ExitCode: 1}, packageTimes: times, log: log, prebuiltLost: true}, ""
			},
			wantRerunTargets: []string{"./a"},
			wantFindings: []gateslot.BudgetFinding{{
				Package: pkgA, BudgetSec: 1, FirstSeconds: 3, FirstHost: "neve", RerunVoid: "it failed in the re-run", SlowestTests: slowestA(2.9),
			}},
			wantExit: 1, wantOthersStand: true,
		},
		{
			name: "a passing run whose re-run lost its binary and failed it lost its binary", first: slowA(3, 2.9),
			rerun: func(t *testing.T) (tierResult, string) {
				times := measuredTimes(t, goPackageEvent(pkgA, "start", "", 0, 0), goPackageEvent(pkgA, "fail", "", 0, 1))
				return tierResult{record: gateslot.RunRecord{ExitCode: 1}, packageTimes: times, prebuiltLost: true}, ""
			},
			wantRerunTargets: []string{"./a"},
			wantFindings: []gateslot.BudgetFinding{{
				Package: pkgA, BudgetSec: 1, FirstSeconds: 3, FirstHost: "neve", RerunVoid: "it failed in the re-run", SlowestTests: slowestA(2.9),
			}},
			wantExit: 1, wantOthersStand: true, wantLost: true,
		},
		{
			name: "an untouched package's time sums over two commands and gets a notice with no re-run",
			first: []string{
				goPackageEvent(pkgB, "start", "", 0, 0), goPackageEvent(pkgB, "pass", "", 0, 0.6),
				goPackageEvent(pkgB, "start", "", 1, 0), goPackageEvent(pkgB, "pass", "", 1, 0.6),
			},
			wantNotices: []gateslot.BudgetNotice{{Package: pkgB, Kind: gateslot.BudgetNoticeUntouched, Seconds: 1.2, Host: "neve", BudgetSec: 1}},
		},
		{
			name: "a cached result is unmeasured",
			first: []string{
				goPackageEvent(pkgA, "start", "", 0, 0), goPackageEvent(pkgA, "output", "ok  \texample.com/m/a\t(cached)\n", 0, 0), goPackageEvent(pkgA, "pass", "", 0, 5),
			},
		},
		{
			name:  "a failed package gets no finding",
			first: []string{goPackageEvent(pkgA, "start", "", 0, 0), goPackageEvent(pkgA, "fail", "", 0, 5)},
		},
		{
			name: "an exempt package within the default in a finalize call over the whole tree can drop its exemption", gate: gateslot.FinalizeGateKey,
			first:       []string{goPackageEvent(exempt, "start", "", 0, 0), goPackageEvent(exempt, "pass", "", 0, 0.5)},
			wantNotices: []gateslot.BudgetNotice{{Package: exempt, Kind: gateslot.BudgetNoticeDroppable, Seconds: 0.5, Host: "neve", BudgetSec: 600, Exempt: true}},
		},
		{
			name: "a finalize call that skipped a watched test of an exempt package notices no droppable exemption of it", gate: gateslot.FinalizeGateKey, watchSkipIn: exempt,
			first: []string{goPackageEvent(exempt, "start", "", 0, 0), goPackageEvent(exempt, "pass", "", 0, 0.5)},
		},
		{
			name: "a narrowed finalize call notices no droppable exemption", gate: gateslot.FinalizeGateKey, diff: true,
			first: []string{goPackageEvent(exempt, "start", "", 0, 0), goPackageEvent(exempt, "pass", "", 0, 0.5)},
		},
		{
			name: "another key's call notices no droppable exemption", gate: "card",
			first: []string{goPackageEvent(exempt, "start", "", 0, 0), goPackageEvent(exempt, "pass", "", 0, 0.5)},
		},
		{
			name: "a touched package whose git calls rise past their margin over the baseline fails with a cost finding naming its changed tests, and no other call records it",
			gate: "card", first: costed(pkgA, 40, 4), seeds: seedsA, testsTouched: true, wantTestsChanged: []string{pkgA},
			rerun: rerunCosted(costed(pkgA, 40, 4)), wantRerunTargets: []string{"./a"},
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(40, 4)}},
			wantCostFindings: []gateslot.CostOverrun{{Package: pkgA, Host: "neve", Rises: []gateslot.CostRise{{Measure: "git calls", Baseline: 30, Measured: 40, Allowed: 36}}, Repeated: true}},
			wantExit:         1, wantBudgetOnly: true,
			wantBaselineA: &gateslot.TierBaseline{Counts: testcost.Counts{Processes: 40, GitCalls: 30}, CPUSeconds: map[string]float64{"neve": 4, "septim": 6}},
		},
		{
			name: "an untouched package past its cost baseline passes with a notice", first: costed(pkgB, 40, 4), seeds: seedB,
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgB, Cost: costOf(40, 4)}},
			wantCostNotices:  []gateslot.CostOverrun{{Package: pkgB, Host: "neve", Rises: []gateslot.CostRise{{Measure: "git calls", Baseline: 30, Measured: 40, Allowed: 36}}}},
		},
		{
			name: "a touched package's CPU time past its factor and slack over this machine's baseline fails", first: costed(pkgA, 30, 8), seeds: seedsA,
			rerun: rerunCosted(costed(pkgA, 30, 8)), wantRerunTargets: []string{"./a"},
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(30, 8)}},
			wantCostFindings: []gateslot.CostOverrun{{Package: pkgA, Host: "neve", Rises: []gateslot.CostRise{{Measure: "CPU seconds", Baseline: 4, Measured: 8, Allowed: 7}}, Repeated: true}},
			wantExit:         1, wantBudgetOnly: true,
		},
		{
			name: "the same CPU time on a machine whose own baseline allows it passes", first: costed(pkgA, 30, 8), firstHost: "septim", seeds: seedsA,
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(30, 8)}},
		},
		{
			// The factor alone allows 6 CPU seconds over the baseline of 4; the second of slack takes 6.1 in.
			name:  "a touched package's CPU time a fraction of a second past its factor passes within the slack, with no re-run",
			first: costed(pkgA, 30, 6.1), seeds: seedsA,
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(30, 6.1)}},
		},
		{
			name:  "a touched package that slept for a few samples over a baseline of none passes, with no re-run",
			first: slept(pkgA, 30, 4, 4), seeds: seedsA,
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: sleptCost(30, 4)}},
		},
		{
			name:  "a touched package's rise in sleep seconds alone passes with a notice and no re-run",
			first: slept(pkgA, 30, 36, 4), seeds: seedsA,
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: sleptCost(30, 36)}},
			wantCostNotices:  []gateslot.CostOverrun{{Package: pkgA, Host: "neve", Rises: []gateslot.CostRise{sleepRise}}},
		},
		{
			name:  "a rise in sleep seconds beside a rise of the git calls fails",
			first: slept(pkgA, 40, 36, 4), seeds: seedsA, rerun: rerunCosted(slept(pkgA, 40, 36, 4)), wantRerunTargets: []string{"./a"},
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: sleptCost(40, 36)}},
			wantCostFindings: []gateslot.CostOverrun{{Package: pkgA, Host: "neve", Repeated: true, Rises: []gateslot.CostRise{
				{Measure: "git calls", Baseline: 30, Measured: 40, Allowed: 36}, sleepRise,
			}}},
			wantExit: 1, wantBudgetOnly: true,
		},
		{
			name:  "a rise in sleep seconds passes with a notice once the re-run clears the git calls beside it",
			first: slept(pkgA, 40, 36, 4), seeds: seedsA, rerun: rerunCosted(slept(pkgA, 30, 36, 4)), wantRerunTargets: []string{"./a"},
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: sleptCost(40, 36)}},
			wantCostNotices:  []gateslot.CostOverrun{{Package: pkgA, Host: "neve", Rises: []gateslot.CostRise{sleepRise}}},
		},
		{
			name: "a package with no baseline is judged by its time budget alone", first: costed(pkgA, 400, 70),
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(400, 70)}},
		},
		{
			name: "a passing finalize run's costs lower the baselines at landing, a lower count and CPU time following down",
			gate: gateslot.FinalizeGateKey, first: costed(pkgA, 20, 3), seeds: seedsA,
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(20, 3)}},
			wantBaselineA:    &gateslot.TierBaseline{Counts: testcost.Counts{Processes: 40, GitCalls: 20}, CPUSeconds: map[string]float64{"neve": 3, "septim": 6}},
		},
		{
			name: "a finalize run another package failed still gives the landing the costs of the package that passed",
			gate: gateslot.FinalizeGateKey, firstExit: 1, seeds: seedsA,
			first:            append(costed(pkgA, 20, 3), goPackageEvent(pkgB, "start", "", 0, 0), goPackageEvent(pkgB, "fail", "", 0, 0.5)),
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(20, 3)}},
			wantBaselineA:    &gateslot.TierBaseline{Counts: testcost.Counts{Processes: 40, GitCalls: 20}, CPUSeconds: map[string]float64{"neve": 3, "septim": 6}},
			wantExit:         1, wantOthersStand: true,
		},
		{
			name: "a tier with no baseline is judged against a covering tier's", first: costed(pkgB, 40, 4),
			seeds:            []costSeed{{tier: 2, host: "neve", pkg: pkgB, gitCalls: 30, cpu: 4}},
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgB, Cost: costOf(40, 4)}},
			wantCostNotices:  []gateslot.CostOverrun{{Package: pkgB, Host: "neve", Rises: []gateslot.CostRise{{Measure: "git calls", Baseline: 30, Measured: 40, Allowed: 36}}}},
		},
		{
			name: "a touched package past its baseline whose re-run comes in within it passes", first: costed(pkgA, 40, 4), seeds: seedsA,
			rerun: rerunCosted(costed(pkgA, 30, 4)), wantRerunTargets: []string{"./a"},
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(40, 4)}},
		},
		{
			name: "a CPU rise stands unrepeated when the re-run lands on a machine with no baseline of the package", first: costed(pkgA, 30, 8), seeds: seedsA,
			rerun: func(t *testing.T) (tierResult, string) {
				return tierResult{record: gateslot.RunRecord{Host: "kiln"}, packageTimes: measuredTimes(t, costed(pkgA, 30, 1)...)}, ""
			},
			wantRerunTargets: []string{"./a"},
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(30, 8)}},
			wantCostFindings: []gateslot.CostOverrun{{Package: pkgA, Host: "neve", Rises: []gateslot.CostRise{{Measure: "CPU seconds", Baseline: 4, Measured: 8, Allowed: 7}}}},
			wantExit:         1, wantBudgetOnly: true,
		},
		{
			name: "a CPU rise passes when the re-run lands on another machine whose own baseline it comes in within", first: costed(pkgA, 30, 8), seeds: seedsA,
			rerun: func(t *testing.T) (tierResult, string) {
				return tierResult{record: gateslot.RunRecord{Host: "septim"}, packageTimes: measuredTimes(t, costed(pkgA, 30, 5)...)}, ""
			},
			wantRerunTargets: []string{"./a"},
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(30, 8)}},
		},
		{
			name:  "a CPU rise repeated on another machine keeps the first run's CPU time",
			first: costed(pkgA, 30, 20), firstHost: "septim", firstCPUs: native,
			seeds:            append(septimA(native), costSeed{host: "neve", pkg: pkgA, gitCalls: 30, cpu: 4}),
			rerun:            rerunCosted(costed(pkgA, 30, 8)),
			wantRerunTargets: []string{"./a"},
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(30, 20)}},
			wantCostFindings: []gateslot.CostOverrun{{Package: pkgA, Host: "septim", Repeated: true, Rises: []gateslot.CostRise{septimCPU}}},
			wantExit:         1, wantBudgetOnly: true,
		},
		{
			name:  "a touched package's CPU rise that its re-run repeats while other work kept this host busy passes unconfirmed",
			first: costed(pkgA, 30, 8), seeds: seedsA, rerun: rerunCosted(costed(pkgA, 30, 7.5)), hostBusy: []float64{0.2, 0.8},
			wantRerunTargets: []string{"./a"},
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(30, 8)}},
			wantCostUnconfirmed: []gateslot.CostOverrun{
				{Package: pkgA, Host: "neve", Rises: []gateslot.CostRise{{Measure: "CPU seconds", Baseline: 4, Measured: 7.5, Allowed: 7}}},
			},
			wantUnconfirmed: true,
		},
		{
			name:  "a CPU rise alone on a WSL farm, whose Windows host may hold it unseen, passes with a notice and no re-run",
			first: costed(pkgA, 30, 20), firstHost: "septim", firstCPUs: inWSL, seeds: septimA(inWSL),
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(30, 20)}},
			wantCostNotices:  []gateslot.CostOverrun{{Package: pkgA, Host: "septim", Rises: []gateslot.CostRise{septimCPU}}},
		},
		{
			name:  "a CPU rise alone against a baseline that names no CPUs passes with a notice",
			first: costed(pkgA, 30, 20), firstHost: "septim", firstCPUs: native, seeds: septimA(farmwire.CPUs{}),
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(30, 20)}},
			wantCostNotices:  []gateslot.CostOverrun{{Package: pkgA, Host: "septim", Rises: []gateslot.CostRise{septimCPU}}},
		},
		{
			name:  "a CPU rise beside a rise of the git calls fails on a WSL farm",
			first: costed(pkgA, 40, 20), firstHost: "septim", firstCPUs: inWSL, seeds: septimA(inWSL),
			rerun: rerunOnSeptim(inWSL, costed(pkgA, 40, 20)), wantRerunTargets: []string{"./a"},
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(40, 20)}},
			wantCostFindings: []gateslot.CostOverrun{{Package: pkgA, Host: "septim", Repeated: true, Rises: []gateslot.CostRise{
				{Measure: "git calls", Baseline: 30, Measured: 40, Allowed: 36}, septimCPU,
			}}},
			wantExit: 1, wantBudgetOnly: true,
		},
		{
			name:  "a CPU rise on a WSL farm passes with a notice once the re-run clears the git calls beside it",
			first: costed(pkgA, 40, 20), firstHost: "septim", firstCPUs: inWSL, seeds: septimA(inWSL),
			rerun: rerunOnSeptim(inWSL, costed(pkgA, 30, 20)), wantRerunTargets: []string{"./a"},
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(40, 20)}},
			wantCostNotices:  []gateslot.CostOverrun{{Package: pkgA, Host: "septim", Rises: []gateslot.CostRise{septimCPU}}},
		},
		{
			name:  "a CPU rise alone fails on a farm that had the CPUs of its baseline and sees every limit",
			first: costed(pkgA, 30, 20), firstHost: "septim", firstCPUs: native, seeds: septimA(native),
			rerun: rerunOnSeptim(native, costed(pkgA, 30, 20)), wantRerunTargets: []string{"./a"},
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(30, 20)}},
			wantCostFindings: []gateslot.CostOverrun{{Package: pkgA, Host: "septim", Repeated: true, Rises: []gateslot.CostRise{septimCPU}}},
			wantExit:         1, wantBudgetOnly: true,
		},
		{
			name:  "a finalize run on a farm held to fewer CPUs has no CPU time judged and lowers the counts alone",
			gate:  gateslot.FinalizeGateKey,
			first: costed(pkgA, 20, 20), firstHost: "septim", firstCPUs: held, seeds: septimA(inWSL),
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(20, 20)}},
			wantBaselineA: &gateslot.TierBaseline{
				Counts: testcost.Counts{Processes: 40, GitCalls: 20}, CPUSeconds: map[string]float64{"septim": 6}, CPUCounts: map[string]int{"septim": 32},
			},
		},
		{
			name: "a finalize run with a test skipped for a missing program moves no baseline of its package",
			gate: gateslot.FinalizeGateKey, first: costed(pkgA, 20, 3), seeds: seedsA, toolSkips: []toolSkip{{pkg: pkgA, test: "TestGit"}},
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(20, 3)}},
			wantBaselineA:    &gateslot.TierBaseline{Counts: testcost.Counts{Processes: 40, GitCalls: 30}, CPUSeconds: map[string]float64{"neve": 4, "septim": 6}},
		},
		{
			name: "a finalize run that skipped a watched test sets the baseline of the runs of its package that skip it too",
			gate: gateslot.FinalizeGateKey, first: costed(pkgA, 20, 3), seeds: seedsA, watchSkipIn: pkgA,
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(20, 3)}},
			wantBaselineA:    &gateslot.TierBaseline{Counts: testcost.Counts{Processes: 40, GitCalls: 20}, CPUSeconds: map[string]float64{"neve": 3, "septim": 6}},
			// The baseline over all the package's tests keeps its figure.
			wantWholeGitCalls: 30,
		},
		{
			name: "a finalize run of tier0 that skipped a watched test of tier1 measured its package whole",
			gate: gateslot.FinalizeGateKey, first: costed(pkgA, 20, 3), seeds: seedsA, watchSkipIn: pkgA, watchTier: 1,
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(20, 3)}},
			wantBaselineA:    &gateslot.TierBaseline{Counts: testcost.Counts{Processes: 40, GitCalls: 20}, CPUSeconds: map[string]float64{"neve": 3, "septim": 6}},
		},
		{
			name:  "a run that skips the watched test a landing skipped is judged against what that landing measured",
			first: costed(pkgA, 40, 4), seeds: seedSkippingA, watchSkipIn: pkgA,
			rerun: rerunCosted(costed(pkgA, 40, 4)), wantRerunTargets: []string{"./a"},
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(40, 4)}},
			wantCostFindings: []gateslot.CostOverrun{{Package: pkgA, Host: "neve", Rises: []gateslot.CostRise{{Measure: "git calls", Baseline: 30, Measured: 40, Allowed: 36}}, Repeated: true}},
			wantExit:         1, wantBudgetOnly: true,
		},
		{
			name:  "a run of the watched test a landing skipped is not judged against what that landing measured",
			first: costed(pkgA, 40, 4), seeds: seedSkippingA,
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(40, 4)}},
		},
		{
			name: "a finalize run that skipped a watched test of another package moves the baseline of this one",
			gate: gateslot.FinalizeGateKey, first: costed(pkgA, 20, 3), seeds: seedsA, watchSkipIn: pkgB,
			wantPackageCosts: []gateslot.PackageCost{{Package: pkgA, Cost: costOf(20, 3)}},
			wantBaselineA:    &gateslot.TierBaseline{Counts: testcost.Counts{Processes: 40, GitCalls: 20}, CPUSeconds: map[string]float64{"neve": 3, "septim": 6}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			probes := 0
			var stderr bytes.Buffer
			request := testRequest{gate: tt.gate, diff: tt.diff, root: root, stderr: &stderr, hostLoad: func(context.Context) float64 {
				probes++
				if probes > len(tt.hostBusy) {
					return 0
				}
				return tt.hostBusy[probes-1]
			}}
			gateDir := t.TempDir()
			now := time.Now()
			const tree = "tree"
			for _, seed := range tt.seeds {
				path := gateslot.BaselinesPath(gateDir)
				costs := map[string]testcost.Cost{seed.pkg: costOf(seed.gitCalls, seed.cpu)}
				measured := []gateslot.Measurement{{Tier: seed.tier, Host: seed.host, CPUs: seed.cpus, Costs: costs}}
				if len(seed.skipped) > 0 {
					measured[0].Costs = nil
					measured[0].Partial = map[string]gateslot.PartialCost{seed.pkg: {Skipped: seed.skipped, Cost: costs[seed.pkg]}}
				}
				if err := gateslot.KeepMeasurement(path, "seed", gateslot.MeasuredTree{ID: tree}, measured, now); err != nil {
					t.Fatal(err)
				}
				if err := gateslot.SettleMeasurement(path, "seed", gateslot.Landing{Tree: tree}, nil, now); err != nil {
					t.Fatal(err)
				}
			}
			e := &execution{
				ctx: t.Context(), request: request, budget: newBudgetPolicy(cfg, request), ratchet: newRatchetPolicy(cfg, request, gateDir, now),
				touched: touched, host: "neve", runLogDir: t.TempDir(), green: &greenRun{tree: tree},
			}
			if tt.testsTouched {
				e.touchedTests = touched
			}
			run := run
			if tt.watchSkipIn != "" {
				run.skip = []string{"TestWatched"}
				run.skipIn = map[string][]impactset.WatchedTest{tt.watchSkipIn: {{Name: "TestWatched", Tier: tt.watchTier}}}
			}
			var rerunTargets []string
			rerunner := func(narrowed tierRun) (tierResult, string) {
				if tt.rerun == nil {
					t.Fatalf("a budget re-run of %+v ran; want none", narrowed.invocations)
				}
				if narrowed.tier.TestCache {
					t.Errorf("the re-run keeps the test cache; want it off")
				}
				rerunTargets = narrowed.invocations[0].targets
				return tt.rerun(t)
			}

			first := tierResult{
				record:       gateslot.RunRecord{ExitCode: tt.firstExit, Host: tt.firstHost, FarmCPUs: tt.firstCPUs},
				packageTimes: measuredTimes(t, tt.first...), toolSkips: tt.toolSkips, editedLine: tt.firstEdited,
			}
			got := e.checkBudget(run, first, rerunner)
			// What the call keeps becomes the baseline once its tree lands.
			e.keepMeasurements()
			if err := gateslot.SettleMeasurement(gateslot.BaselinesPath(gateDir), "", gateslot.Landing{Tree: tree}, nil, now); err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tt.wantRerunTargets, rerunTargets); diff != "" {
				t.Errorf("re-run targets mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantFindings, got.record.BudgetFindings); diff != "" {
				t.Errorf("BudgetFindings mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantNotices, got.record.BudgetNotices); diff != "" {
				t.Errorf("BudgetNotices mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantPackageCosts, got.record.PackageCosts); diff != "" {
				t.Errorf("PackageCosts mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantCostFindings, got.record.CostFindings, cmpopts.IgnoreFields(gateslot.CostOverrun{}, "Origins")); diff != "" {
				t.Errorf("CostFindings mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantCostNotices, got.record.CostNotices); diff != "" {
				t.Errorf("CostNotices mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantCostUnconfirmed, got.record.CostUnconfirmed); diff != "" {
				t.Errorf("CostUnconfirmed mismatch (-want +got):\n%s", diff)
			}
			if tt.wantBaselineA != nil {
				baselines, err := gateslot.ReadBaselines(gateslot.BaselinesPath(gateDir))
				if err != nil {
					t.Fatal(err)
				}
				baseline, _ := baselines.Bounding(pkgA, 0, run.skip, now)
				if diff := cmp.Diff(*tt.wantBaselineA, baseline, cmpopts.IgnoreFields(gateslot.TierBaseline{}, "Updated", "CountsSource", "CPUSource", "Landed")); diff != "" {
					t.Errorf("package a's baseline after the run mismatch (-want +got):\n%s", diff)
				}
				if whole, _ := baselines.Of(pkgA, 0, now); tt.wantWholeGitCalls != 0 && whole.Counts.GitCalls != tt.wantWholeGitCalls {
					t.Errorf("package a's git calls over all its tests = %d; want %d", whole.Counts.GitCalls, tt.wantWholeGitCalls)
				}
			}
			if got.record.ExitCode != tt.wantExit || got.budgetOnly != tt.wantBudgetOnly || len(got.failures) != tt.wantFailures {
				t.Errorf("checkBudget() exit %d, budget-only %v, %d failures; want %d, %v, %d",
					got.record.ExitCode, got.budgetOnly, len(got.failures), tt.wantExit, tt.wantBudgetOnly, tt.wantFailures)
			}

			if got.editedLine != tt.wantEdited {
				t.Errorf("checkBudget() editedLine = %q; want %q", got.editedLine, tt.wantEdited)
			}

			var runs budgetRuns
			end := e.report(run, got, slotWait{})
			runs.add(end)
			if runs.othersStand != tt.wantOthersStand {
				t.Errorf("budgetRuns.othersStand after report = %v; want %v", runs.othersStand, tt.wantOthersStand)
			}
			if _, lost := end.unjudgedBy(gateslot.CausePrebuiltLost); lost != tt.wantLost {
				t.Errorf("report() lost its prebuilt binary = %v; want %v", lost, tt.wantLost)
			}
			if end.budgetUnconfirmed != tt.wantUnconfirmed {
				t.Errorf("report() budgetUnconfirmed = %v; want %v", end.budgetUnconfirmed, tt.wantUnconfirmed)
			}
			wantUncarried := tt.wantExit == 0 && (tt.wantUnconfirmed || len(tt.toolSkips) > 0)
			if got := strings.Contains(stderr.String(), "so its pass is not carried"); got != wantUncarried {
				t.Errorf("stderr says the pass is not carried = %v; want %v; stderr:\n%s", got, wantUncarried, stderr.String())
			}
			if diff := cmp.Diff(tt.wantTestsChanged, end.testsChanged); diff != "" {
				t.Errorf("report() testsChanged mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestBudgetRerunOnLocalSlots_ARefusedBuildLeavesTheBuildToTheNextSharedBuildTier(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the tier command is a POSIX shell command")
	}
	root := t.TempDir()
	var out, stderr bytes.Buffer
	e := &execution{
		ctx: t.Context(),
		out: &out,
		request: testRequest{
			root: root, stderr: &stderr, timeoutUnit: 30 * time.Second, pipeWaitDelay: defaultPipeWaitDelay,
		},
		// The build's dir does not exist, so the shell that would run the build cannot start.
		cfg:      gateslot.Config{Build: gateslot.BuildStep{Command: "exit 0", Dir: "missing", TimeoutMin: 1}},
		location: &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "work"},
		pool: &gateslot.Pool{
			Dir:    t.TempDir(),
			Limits: func() (gateslot.Limits, error) { return gateslot.Limits{Slots: 1}, nil },
			Poll:   time.Millisecond,
		},
		env:       []string{"PATH=" + os.Getenv("PATH")},
		runLogDir: t.TempDir(),
		callID:    "refused-build",
	}
	// sharedBuildRun returns a run of shared-build tier number whose command exits 0.
	sharedBuildRun := func(number int) tierRun {
		return tierRun{
			number:      number,
			tier:        gateslot.Tier{Command: "exit 0", Counter: counterGoJSON, TimeoutMin: 1, Slots: 1, SharedBuild: true},
			invocations: []invocation{{dir: root}},
		}
	}

	if _, cause := e.rerunOnLocalSlots(sharedBuildRun(1)); !strings.HasPrefix(cause, "the build on this machine could not run: ") {
		t.Fatalf("rerunOnLocalSlots() cause = %q; want the build's refusal", cause)
	}
	end := e.runListed(sharedBuildRun(2))

	const refusal = "could not start the shell for the build"
	if !end.halt || end.code != 1 || !strings.Contains(out.String(), refusal) {
		t.Errorf("runListed() of the next shared-build tier = %+v, out %q; want a halt with exit 1 on the build's refusal %q",
			end, out.String(), refusal)
	}
}

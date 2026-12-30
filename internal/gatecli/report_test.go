// report_test.go covers `lym gate report`.
// It tests the grouping and totals of run records and the package costs beside their baselines.
// It also tests the filters, the date refusal and the tolerant record reader.

package gatecli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/reportengine"
	"github.com/Knatte18/loomyard/internal/testcost"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestGateReport(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	at := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	newerCostA := testcost.Cost{Counts: testcost.Counts{Processes: 12, GitCalls: 10}, UserSeconds: 2}
	olderCostA := testcost.Cost{Counts: testcost.Counts{Processes: 60, GitCalls: 50}, UserSeconds: 5}
	costB := testcost.Cost{Counts: testcost.Counts{Processes: 3, GitCalls: 3}, UserSeconds: 1}
	baselineA := gateslot.TierBaseline{Counts: testcost.Counts{Processes: 12, GitCalls: 10}, CPUSeconds: map[string]float64{"neve": 2}, Updated: at}
	raiseZ := gateslot.BaselineRaise{Slug: "s9", Reason: "a new broad test", At: at}
	baselines := gateslot.PackageBaselines{Packages: map[string]gateslot.PackageBaseline{
		"m/a": {Tiers: map[int]gateslot.TierBaseline{0: baselineA}},
		"m/z": {Raise: []gateslot.BaselineRaise{raiseZ}},
	}}
	records := []gateslot.RunRecord{
		// A run over less than the whole tree names no slowest test, however slow.
		// Its peak of m/a is the newest, and is shown nowhere since the run's peaks are partial.
		{Slug: "s1", GateKey: "code-burler-fix", TierList: []int{0}, ScopeForm: "computed", WaitStart: at, Start: at.Add(2 * time.Second), WallSec: 10,
			PeaksPartial: true, PackagePeaks: []gateslot.PackagePeak{{Package: "m/a", PeakMB: 5}},
			Launches: []gateslot.PackageLaunch{{Package: "a", LaunchSeconds: 0.5, ElapsedSeconds: 2}, {Package: "b", LaunchSeconds: 0.5, ElapsedSeconds: 2}},
			CallID:   "c1", Discovered: 12, Passed: 10, Failed: 1, Skipped: 1, SkippedRerun: &gateslot.SkippedRerun{Tests: 4, Binaries: 2},
			SlowestTests: []gateslot.PackageTests{{Package: "m/c", Tests: []gateslot.TestTime{{Test: "TestC", Seconds: 50}}}}},
		{Slug: "s1", GateKey: "code-burler-fix", TierList: []int{0}, ScopeForm: "computed", WaitStart: at, Start: at, Carried: true},
		// A call's start is its earliest record's,
		// and its counts add up over its tier runs.
		{Slug: "s1", GateKey: "code-burler-fix", TierList: []int{0}, ScopeForm: "computed", WaitStart: at, Start: at, WallSec: 1, ReusedFrom: []string{"/runs/pass.log"},
			CallID: "c1", Discovered: 3, Passed: 3},
		{Slug: "s1", TierList: []int{0, 1}, ScopeForm: "all", Start: at, WallSec: 3},
		{Slug: "s2", GateKey: "finalize", TierList: []int{0}, ScopeForm: "all", WaitStart: at.Add(-time.Second), Start: at, WallSec: 5,
			BudgetNotices: []gateslot.BudgetNotice{{Package: "m/a", Kind: gateslot.BudgetNoticeDroppable, Seconds: 5, Host: "neve", BudgetSec: 300, Exempt: true}},
			PackageCosts:  []gateslot.PackageCost{{Package: "m/a", Cost: newerCostA}},
			PackagePeaks:  []gateslot.PackagePeak{{Package: "m/a", PeakMB: 700}},
			SlowestTests:  []gateslot.PackageTests{{Package: "m/a", Tests: []gateslot.TestTime{{Test: "TestA1", Seconds: 3}, {Test: "TestA2", Seconds: 1}}}},
			CallID:        "c4", Discovered: 5, Passed: 5},
		// The older record's time, cost, memory peak and slowest tests of m/a give way to the newer ones,
		// and m/b's are the only ones of it.
		{Slug: "s2", GateKey: "finalize", TierList: []int{0}, ScopeForm: "all", Start: at.Add(-72 * time.Hour), WallSec: 7, CallID: "c0", Discovered: 7, Passed: 6, Skipped: 1,
			BudgetNotices: []gateslot.BudgetNotice{
				{Package: "m/a", Kind: gateslot.BudgetNoticeDroppable, Seconds: 9, Host: "neve", BudgetSec: 300, Exempt: true},
				{Package: "m/b", Kind: gateslot.BudgetNoticeDroppable, Seconds: 2, Host: "septim", BudgetSec: 120, Exempt: true},
				{Package: "m/c", Kind: gateslot.BudgetNoticeUntouched, Seconds: 90, Host: "neve", BudgetSec: 60},
			},
			PackageCosts: []gateslot.PackageCost{{Package: "m/a", Cost: olderCostA}, {Package: "m/b", Cost: costB}},
			PackagePeaks: []gateslot.PackagePeak{{Package: "m/a", PeakMB: 900}},
			SlowestTests: []gateslot.PackageTests{
				{Package: "m/a", Tests: []gateslot.TestTime{{Test: "TestOld", Seconds: 9}}},
				{Package: "m/b", Tests: []gateslot.TestTime{{Test: "TestB", Seconds: 2}}},
			}},
		{Slug: "s3", GateKey: "batch", TierList: []int{0}, ScopeForm: "build", Build: true, WaitStart: at.Add(-time.Second), Start: at, WallSec: 4},
		// Abandoned records count only in their row's abandoned totals, and in no call.
		{Slug: "s1", GateKey: "code-burler-fix", TierList: []int{0}, ScopeForm: "computed", WaitStart: at, Start: at.Add(3 * time.Second), WallSec: 6, Abandoned: true,
			CallID: "c2", Discovered: 2, Passed: 2},
		{Slug: "s3", GateKey: "batch", TierList: []int{0}, ScopeForm: "build", Build: true, WaitStart: at.Add(-time.Second), Start: at, WallSec: 2, Abandoned: true, CallID: "c3"},
		// One slug and key on two hosts, and a farm attempt with no verdict, which is in no call either.
		// Only the farm run that farm-first placed counts in farm_first_runs, not the weighed local one.
		{Slug: "s4", GateKey: "card", TierList: []int{0}, ScopeForm: "all", Start: at, WallSec: 2,
			Placement: &gateslot.PlacementRecord{Machine: "local", Choice: &gateslot.ChoiceRecord{Machine: "local"}}},
		{Slug: "s4", GateKey: "card", TierList: []int{0}, ScopeForm: "all", Start: at, WallSec: 3, Host: "septim",
			TransferSec: 1.5, SentDependencies: []string{"example.com/x@v1.0.0", "example.com/y@v2.0.0"}, SentData: []string{"~/recordings/a"},
			Placement:    &gateslot.PlacementRecord{Machine: "farm", Choice: &gateslot.ChoiceRecord{Machine: "farm", FarmFirst: true}},
			SlowestTests: []gateslot.PackageTests{{Package: "m/d", Tests: []gateslot.TestTime{{Test: "TestD", Seconds: 4}}}}},
		{Slug: "s4", GateKey: "card", TierList: []int{0}, ScopeForm: "all", WaitStart: at.Add(-time.Second), Start: at, WallSec: 9, Host: "septim", Outcome: gateslot.OutcomeNoVerdict, TransferSec: 2.5,
			Launches: []gateslot.PackageLaunch{{Package: "a", LaunchSeconds: 1, ElapsedSeconds: 1}}, CallID: "c5", Discovered: 4, Passed: 4},
		{Slug: "s4", GateKey: "card", TierList: []int{0}, ScopeForm: "all", Start: at, WallSec: 4, Host: "septim", ExitCode: 1, Outcome: gateslot.OutcomeNoVerdict, ToolchainCrash: true},
		// A tier's rerun replaces its first attempt in the call,
		// and the guard step of the same tier still counts.
		// So does the local run of its farm-skipped tests: only the rerun's and the guard step's add to the call.
		{Slug: "s4", GateKey: "card", Tier: 1, ScopeForm: "all", Start: at.Add(-time.Minute), ExitCode: 139, RunnerCrash: "SIGSEGV", CallID: "c6", Discovered: 9, Passed: 7, Failed: 2,
			SkippedRerun: &gateslot.SkippedRerun{Tests: 5, Binaries: 3}},
		{Slug: "s4", GateKey: "card", Tier: 1, ScopeForm: "all", Start: at, Rerun: true, CallID: "c6", Discovered: 9, Passed: 9,
			SkippedRerun: &gateslot.SkippedRerun{Tests: 2, Binaries: 1, Start: at.Add(2 * time.Second)},
			SlowestTests: []gateslot.PackageTests{{Package: "m/e", Tests: []gateslot.TestTime{{Test: "TestE", Seconds: 7}}}}},
		// A guard step names no slowest test: it runs only the tests it names.
		{Slug: "s4", GateKey: "card", Tier: 1, ScopeForm: "guard", GuardStep: true, Start: at, CallID: "c6", Discovered: 2, Passed: 2,
			SkippedRerun: &gateslot.SkippedRerun{Tests: 1, Binaries: 1},
			SlowestTests: []gateslot.PackageTests{{Package: "m/e", Tests: []gateslot.TestTime{{Test: "TestGuard", Seconds: 30}}}}},
	}
	ptr := func(value float64) *float64 { return &value }
	type row struct {
		Slug          string `json:"slug"`
		GateKey       string `json:"gate_key"`
		Host          string `json:"host"`
		NoVerdictRuns int    `json:"no_verdict_runs"`
		// ToolchainCrashes counts the no-verdict runs in which a Go toolchain program crashed.
		ToolchainCrashes int      `json:"toolchain_crashes"`
		TierRuns         int      `json:"tier_runs"`
		Carried          int      `json:"carried"`
		PartlyCarried    int      `json:"partly_carried"`
		FarmFirstRuns    int      `json:"farm_first_runs"`
		WaitSeconds      float64  `json:"wait_seconds"`
		WallSeconds      float64  `json:"wall_seconds"`
		LaunchSeconds    *float64 `json:"launch_seconds"`
		LaunchShare      *float64 `json:"launch_share"`
		BuildRuns        int      `json:"build_runs"`
		BuildSeconds     float64  `json:"build_seconds"`
		AbandonedRuns    int      `json:"abandoned_runs"`
		AbandonedWait    float64  `json:"abandoned_wait_seconds"`
		AbandonedWall    float64  `json:"abandoned_wall_seconds"`
	}
	keyed := row{Slug: "s1", GateKey: "code-burler-fix", Host: "neve", TierRuns: 1, Carried: 1, PartlyCarried: 1, WaitSeconds: 2, WallSeconds: 11, LaunchSeconds: ptr(1), LaunchShare: ptr(0.25), AbandonedRuns: 1, AbandonedWait: 3, AbandonedWall: 6}
	unkeyed := row{Slug: "s1", GateKey: "tiers 0,1 all", Host: "neve", TierRuns: 1, WallSeconds: 3}
	finalize := row{Slug: "s2", GateKey: "finalize", Host: "neve", TierRuns: 2, WaitSeconds: 1, WallSeconds: 12}
	// An abandoned tier or build record counts in the abandoned totals alone, beside the finished records of its key.
	// A build record counts in build_runs and build_seconds alone.
	build := row{Slug: "s3", GateKey: "batch", Host: "neve", BuildRuns: 1, BuildSeconds: 4, AbandonedRuns: 1, AbandonedWait: 1, AbandonedWall: 2}
	// A record naming no host is the caller's,
	// and a no-verdict record counts in no_verdict_runs alone.
	// One in which a Go toolchain program crashed counts in toolchain_crashes too, on the host that faulted.
	local := row{Slug: "s4", GateKey: "card", Host: "neve", TierRuns: 4, WallSeconds: 2}
	farm := row{Slug: "s4", GateKey: "card", Host: "septim", TierRuns: 1, FarmFirstRuns: 1, WallSeconds: 3, NoVerdictRuns: 2, ToolchainCrashes: 1}

	type droppable struct {
		Package   string  `json:"package"`
		BudgetSec int     `json:"budget_sec"`
		Seconds   float64 `json:"seconds"`
		Host      string  `json:"host"`
		Measured  string  `json:"measured"`
	}
	newestA := droppable{Package: "m/a", BudgetSec: 300, Seconds: 5, Host: "neve", Measured: "2026-10-20T12:00:00Z"}
	onlyB := droppable{Package: "m/b", BudgetSec: 120, Seconds: 2, Host: "septim", Measured: "2026-10-17T12:00:00Z"}

	type call struct {
		CallID     string `json:"call_id"`
		Slug       string `json:"slug"`
		GateKey    string `json:"gate_key"`
		Start      string `json:"start"`
		Discovered int    `json:"discovered"`
		Passed     int    `json:"passed"`
		Failed     int    `json:"failed"`
		Skipped    int    `json:"skipped"`
		// SkippedRerunTests and SkippedRerunBinaries are what the call's local runs of farm-skipped tests started.
		SkippedRerunTests    int `json:"skipped_rerun_tests"`
		SkippedRerunBinaries int `json:"skipped_rerun_binaries"`
	}
	olderFinalize := call{CallID: "c0", Slug: "s2", GateKey: "finalize", Start: "2026-10-17T12:00:00Z", Discovered: 7, Passed: 6, Skipped: 1}
	fix := call{CallID: "c1", Slug: "s1", GateKey: "code-burler-fix", Start: "2026-10-20T12:00:00Z", Discovered: 15, Passed: 13, Failed: 1, Skipped: 1,
		SkippedRerunTests: 4, SkippedRerunBinaries: 2}
	newerFinalize := call{CallID: "c4", Slug: "s2", GateKey: "finalize", Start: "2026-10-20T12:00:00Z", Discovered: 5, Passed: 5}
	rerunCard := call{CallID: "c6", Slug: "s4", GateKey: "card", Start: "2026-10-20T11:59:00Z", Discovered: 11, Passed: 11,
		SkippedRerunTests: 3, SkippedRerunBinaries: 2}

	// The fixer tallies and findings reach the envelope as they are.
	fixers := fixerSection{
		tallies:  []reportengine.SlugFixers{{Slug: "s1", Row: "Darn-Write", FixerTally: reportengine.FixerTally{Episodes: 2, Done: 1, Dead: 1, Timeouts: 1, HandedBack: 1, Seconds: 600, Timed: 2}}},
		findings: []reportengine.Finding{{Tag: "s1-records", File: "records.json", Error: "does not decode"}},
	}
	type fixerRow struct {
		Slug       string `json:"slug"`
		Row        string `json:"row"`
		Episodes   int    `json:"episodes"`
		Timeouts   int    `json:"timeouts"`
		HandedBack int    `json:"handed_back"`
		Seconds    int64  `json:"seconds"`
	}
	wantFixers := []fixerRow{{Slug: "s1", Row: "Darn-Write", Episodes: 2, Timeouts: 1, HandedBack: 1, Seconds: 600}}
	wantFixerFindings := []reportengine.Finding{{Tag: "s1-records", File: "records.json", Error: "does not decode"}}

	type latest struct {
		testcost.Cost
		Host     string `json:"host"`
		Measured string `json:"measured"`
	}
	type peak struct {
		PeakMB   int64  `json:"peak_mb"`
		Host     string `json:"host"`
		Measured string `json:"measured"`
	}
	type costRow struct {
		Package  string                   `json:"package"`
		Tier     *int                     `json:"tier"`
		Baseline *gateslot.TierBaseline   `json:"baseline"`
		Raise    []gateslot.BaselineRaise `json:"raise"`
		Latest   *latest                  `json:"latest"`
		Peak     *peak                    `json:"latest_peak"`
	}
	// Each run a row's tier runs or partly carried tiers count gives its own figures, in record order;
	// a carried tier, a build and an abandoned run give none,
	// and a run with no verdict gives one, marked no_verdict, only when it sent something.
	// cpu_seconds sums the user and system time of the record's package costs,
	// and a record with none has none.
	// skipped_rerun_start is when the run's local run of the tests a farm skips started.
	type tierRunRow struct {
		Slug              string   `json:"slug"`
		GateKey           string   `json:"gate_key"`
		CallID            string   `json:"call_id"`
		Tier              int      `json:"tier"`
		ScopeForm         string   `json:"scope_form"`
		GuardStep         bool     `json:"guard_step"`
		PartlyCarried     bool     `json:"partly_carried"`
		NoVerdict         bool     `json:"no_verdict"`
		Host              string   `json:"host"`
		Start             string   `json:"start"`
		WallSeconds       float64  `json:"wall_seconds"`
		CPUSeconds        *float64 `json:"cpu_seconds"`
		SkippedRerunStart string   `json:"skipped_rerun_start"`
		TransferSeconds   float64  `json:"transfer_seconds"`
		SentDependencies  []string `json:"sent_dependencies"`
		SentData          []string `json:"sent_data"`
	}
	const atText, atNewerText = "2026-10-20T12:00:00Z", "2026-10-20T12:00:02Z"
	fixRun := tierRunRow{Slug: "s1", GateKey: "code-burler-fix", CallID: "c1", ScopeForm: "computed", Host: "neve", Start: atNewerText, WallSeconds: 10}
	fixRest := tierRunRow{Slug: "s1", GateKey: "code-burler-fix", CallID: "c1", ScopeForm: "computed", PartlyCarried: true, Host: "neve", Start: atText, WallSeconds: 1}
	unkeyedRun := tierRunRow{Slug: "s1", GateKey: "tiers 0,1 all", ScopeForm: "all", Host: "neve", Start: atText, WallSeconds: 3}
	newerFinalizeRun := tierRunRow{Slug: "s2", GateKey: "finalize", CallID: "c4", ScopeForm: "all", Host: "neve", Start: atText, WallSeconds: 5, CPUSeconds: ptr(2)}
	olderFinalizeRun := tierRunRow{Slug: "s2", GateKey: "finalize", CallID: "c0", ScopeForm: "all", Host: "neve", Start: "2026-10-17T12:00:00Z", WallSeconds: 7, CPUSeconds: ptr(6)}
	localCardRun := tierRunRow{Slug: "s4", GateKey: "card", ScopeForm: "all", Host: "neve", Start: atText, WallSeconds: 2}
	farmCardRun := tierRunRow{Slug: "s4", GateKey: "card", ScopeForm: "all", Host: "septim", Start: atText, WallSeconds: 3,
		TransferSeconds: 1.5, SentDependencies: []string{"example.com/x@v1.0.0", "example.com/y@v2.0.0"}, SentData: []string{"~/recordings/a"}}
	unjudgedCardRun := tierRunRow{Slug: "s4", GateKey: "card", CallID: "c5", ScopeForm: "all", NoVerdict: true, Host: "septim", Start: atText, WallSeconds: 9, TransferSeconds: 2.5}
	crashedCardRun := tierRunRow{Slug: "s4", GateKey: "card", CallID: "c6", Tier: 1, ScopeForm: "all", Host: "neve", Start: "2026-10-20T11:59:00Z"}
	rerunCardRun := tierRunRow{Slug: "s4", GateKey: "card", CallID: "c6", Tier: 1, ScopeForm: "all", Host: "neve", Start: atText, SkippedRerunStart: atNewerText}
	guardCardRun := tierRunRow{Slug: "s4", GateKey: "card", CallID: "c6", Tier: 1, ScopeForm: "guard", GuardStep: true, Host: "neve", Start: atText}

	// The slowest tests come per tier, slowest first, each package's from the newest run of scope all that measured it.
	type slowRow struct {
		Tier     int     `json:"tier"`
		Package  string  `json:"package"`
		Test     string  `json:"test"`
		Seconds  float64 `json:"seconds"`
		Host     string  `json:"host"`
		Measured string  `json:"measured"`
	}
	slowD := slowRow{Package: "m/d", Test: "TestD", Seconds: 4, Host: "septim", Measured: atText}
	slowA1 := slowRow{Package: "m/a", Test: "TestA1", Seconds: 3, Host: "neve", Measured: atText}
	slowB := slowRow{Package: "m/b", Test: "TestB", Seconds: 2, Host: "neve", Measured: "2026-10-17T12:00:00Z"}
	slowA2 := slowRow{Package: "m/a", Test: "TestA2", Seconds: 1, Host: "neve", Measured: atText}
	slowE := slowRow{Tier: 1, Package: "m/e", Test: "TestE", Seconds: 7, Host: "neve", Measured: atText}

	tierZero := 0
	// m/a's row joins its baseline with the newer record's cost, m/b's holds a cost alone and m/z's a stated rise alone.
	costsA := costRow{Package: "m/a", Tier: &tierZero, Baseline: &baselineA, Latest: &latest{Cost: newerCostA, Host: "neve", Measured: "2026-10-20T12:00:00Z"},
		Peak: &peak{PeakMB: 700, Host: "neve", Measured: "2026-10-20T12:00:00Z"}}
	costsB := costRow{Package: "m/b", Tier: &tierZero, Latest: &latest{Cost: costB, Host: "neve", Measured: "2026-10-17T12:00:00Z"}}
	raisedZ := costRow{Package: "m/z", Raise: []gateslot.BaselineRaise{raiseZ}}

	tests := []struct {
		name          string
		slug          string
		since         time.Time
		want          []row
		wantCalls     []call
		wantDroppable []droppable
		wantCosts     []costRow
		wantTierRuns  []tierRunRow
		wantSlowest   []slowRow
	}{
		{"every group in slug, key then host order, and every call by start then id", "", time.Time{},
			[]row{keyed, unkeyed, finalize, build, local, farm}, []call{olderFinalize, rerunCard, fix, newerFinalize}, []droppable{newestA, onlyB},
			[]costRow{costsA, costsB, raisedZ},
			[]tierRunRow{fixRun, fixRest, unkeyedRun, newerFinalizeRun, olderFinalizeRun, localCardRun, farmCardRun, unjudgedCardRun, crashedCardRun, rerunCardRun, guardCardRun},
			[]slowRow{slowD, slowA1, slowB, slowA2, slowE}},
		{"a slug keeps only that slug's groups and calls", "s2", time.Time{}, []row{finalize}, []call{olderFinalize, newerFinalize}, []droppable{newestA, onlyB},
			[]costRow{costsA, costsB, raisedZ}, []tierRunRow{newerFinalizeRun, olderFinalizeRun}, []slowRow{slowA1, slowB, slowA2}},
		{"a since drops a record started before it", "", at.Add(-24 * time.Hour),
			[]row{keyed, unkeyed, {Slug: "s2", GateKey: "finalize", Host: "neve", TierRuns: 1, WaitSeconds: 1, WallSeconds: 5}, build, local, farm},
			[]call{rerunCard, fix, newerFinalize}, []droppable{newestA}, []costRow{costsA, raisedZ},
			[]tierRunRow{fixRun, fixRest, unkeyedRun, newerFinalizeRun, localCardRun, farmCardRun, unjudgedCardRun, crashedCardRun, rerunCardRun, guardCardRun},
			[]slowRow{slowD, slowA1, slowA2, slowE}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			if code := runReport(&out, records, tt.slug, tt.since, "neve", fixers, baselines); code != 0 {
				t.Fatalf("runReport() = %d, stdout %q; want 0", code, out.String())
			}
			var envelope struct {
				OK            bool                   `json:"ok"`
				Rows          []row                  `json:"rows"`
				Calls         []call                 `json:"calls"`
				Droppable     []droppable            `json:"droppable_exemptions"`
				Costs         []costRow              `json:"package_costs"`
				TierRuns      []tierRunRow           `json:"tier_runs"`
				Slowest       []slowRow              `json:"slowest_tests"`
				Fixers        []fixerRow             `json:"fixers"`
				FixerFindings []reportengine.Finding `json:"fixer_findings"`
			}
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
				t.Fatalf("stdout %q is not a JSON envelope: %v", out.String(), err)
			}
			if !envelope.OK || !reflect.DeepEqual(envelope.Rows, tt.want) {
				t.Errorf("runReport() rows = %+v, ok %v; want %+v", envelope.Rows, envelope.OK, tt.want)
			}
			if !reflect.DeepEqual(envelope.Calls, tt.wantCalls) {
				t.Errorf("runReport() calls = %+v; want %+v", envelope.Calls, tt.wantCalls)
			}
			if !reflect.DeepEqual(envelope.Droppable, tt.wantDroppable) {
				t.Errorf("runReport() droppable_exemptions = %+v; want %+v", envelope.Droppable, tt.wantDroppable)
			}
			if diff := cmp.Diff(tt.wantCosts, envelope.Costs); diff != "" {
				t.Errorf("runReport() package_costs mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantTierRuns, envelope.TierRuns); diff != "" {
				t.Errorf("runReport() tier_runs mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantSlowest, envelope.Slowest); diff != "" {
				t.Errorf("runReport() slowest_tests mismatch (-want +got):\n%s", diff)
			}
			if !reflect.DeepEqual(envelope.Fixers, wantFixers) || !reflect.DeepEqual(envelope.FixerFindings, wantFixerFindings) {
				t.Errorf("runReport() fixers = %+v, fixer_findings = %+v; want %+v, %+v", envelope.Fixers, envelope.FixerFindings, wantFixers, wantFixerFindings)
			}
		})
	}

	t.Run("the fixer slugs are the kept records' named slugs, each once", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			slug  string
			since time.Time
			want  []string
		}{
			{"every slug", "", time.Time{}, []string{"s1", "s2", "s3", "s4"}},
			{"one slug", "s2", time.Time{}, []string{"s2"}},
			{"a since drops a slug whose records all started before it", "", at.Add(time.Second), []string{"s1"}},
		}
		unnamed := append(slices.Clone(records), gateslot.RunRecord{GateKey: "finalize", Start: at})
		for _, tt := range tests {
			if got := reportedSlugs(unnamed, tt.slug, tt.since); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("%s: reportedSlugs(%q, %v) = %v; want %v", tt.name, tt.slug, tt.since, got, tt.want)
			}
		}
	})

	t.Run("a malformed --since is refused naming the expected form", func(t *testing.T) {
		t.Parallel()
		var out bytes.Buffer
		if code := clihelp.Execute(Command(), &out, []string{"report", "--since", "24-10-2026"}); code != 1 || !strings.Contains(out.String(), "YYYY-MM-DD") || !strings.Contains(out.String(), "way forward") {
			t.Errorf("Execute(report --since 24-10-2026) = %d, stdout %q; want exit 1 naming YYYY-MM-DD and a way forward", code, out.String())
		}
	})

	t.Run("the reader returns no records for a missing directory and skips a file that does not decode", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if got, err := gateslot.ReadRunRecords(filepath.Join(dir, "absent")); got != nil || err != nil {
			t.Errorf("ReadRunRecords(absent) = %v, %v; want no records and no error", got, err)
		}
		if err := os.WriteFile(filepath.Join(dir, "a.json"), []byte(`{"slug":"s1","tier":0}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "b.json"), []byte(`{not json`), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := gateslot.ReadRunRecords(dir)
		if err != nil || len(got) != 1 || got[0].Slug != "s1" {
			t.Errorf("ReadRunRecords(dir) = %+v, %v; want the one decodable record", got, err)
		}
	})
}

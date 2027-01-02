// baseline_test.go covers the cost baseline record: how a settled measurement sets and moves a package's baselines.
// It also covers how a stated rise keeps them open for the task that stated it until it lapses.

package gateslot_test

import (
	"cmp"
	"os"
	"path/filepath"
	"testing"
	"time"

	gocmp "github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testcost"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmwire"
)

func TestPackageBaselines(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const pkg = "example.com/m/a"
	// tree is the tree measured and landed where a case names none.
	const tree = "tree"
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	cost := func(git, processes int, cpu float64) testcost.Cost {
		return testcost.Cost{Counts: testcost.Counts{Processes: processes, GitCalls: git, SleepSeconds: 1.5}, UserSeconds: cpu}
	}
	baseline := func(git, processes int, cpu map[string]float64, updated time.Time) gateslot.TierBaseline {
		return gateslot.TierBaseline{Counts: testcost.Counts{Processes: processes, GitCalls: git, SleepSeconds: 1.5}, CPUSeconds: cpu, Updated: updated}
	}
	raisedBy := func(slug string, raisedAt time.Time, b gateslot.TierBaseline) gateslot.TierBaseline {
		b.RaisedBy = &gateslot.BaselineRaise{Slug: slug, Reason: "a new broad test", At: raisedAt}
		return b
	}
	// onSeptim returns b with septim's CPU time as measured with count CPUs.
	onSeptim := func(count int, b gateslot.TierBaseline) gateslot.TierBaseline {
		b.CPUCounts = map[string]int{"septim": count}
		return b
	}
	// lifted returns b with git calls that a landing skipping more tests raised at liftedAt.
	lifted := func(liftedAt time.Time, b gateslot.TierBaseline) gateslot.TierBaseline {
		b.Lifted.GitCalls = liftedAt
		return b
	}
	path := gateslot.BaselinesPath(t.TempDir())
	lapsed := at.Add(10*time.Hour + gateslot.BaselineRaiseHold)
	// raisedByS10 is the baseline of git git calls that stands since s10's landing.
	raisedByS10 := func(git int) gateslot.TierBaseline {
		return raisedBy("s10", lapsed, baseline(git, 65, map[string]float64{"neve": 12}, lapsed))
	}

	steps := []struct {
		name string
		// keep, settle and raise are the step's writes.
		// They keep a measurement of tier 1 on host for slug, land slug, and raise pkg by slug.
		// A step that keeps with no host is a call that measured nothing.
		keep   bool
		settle bool
		raise  bool
		host   string
		slug   string
		cost   testcost.Cost
		// measuredOn is the tree the call ran on, and sameTests are the trees its passes were carried from.
		// lands is the tree that lands, measuredOn when empty.
		measuredOn string
		sameTests  []string
		lands      string
		// cpus are the CPUs the farm host named for the measuring run.
		cpus farmwire.CPUs
		// skipped are the tests of pkg the measuring run skipped.
		skipped []string
		now     time.Time
		// judged are the tests that a run judged after the step skips.
		judged []string
		// want is the baseline in tier 1 that bounds the judged run after the step, and wantFound whether there is one.
		want      gateslot.TierBaseline
		wantFound bool
	}{
		{name: "a pending measurement changes no baseline", keep: true, host: "neve", slug: "s1", cost: cost(30, 40, 9), now: at},
		{
			name: "its landing sets the baseline", settle: true, slug: "s1", now: at,
			want: baseline(30, 40, map[string]float64{"neve": 9}, at), wantFound: true,
		},
		{
			name: "a costlier landing takes the counts up and leaves the CPU time where it was", keep: true, settle: true, host: "neve", slug: "s2",
			cost: cost(50, 60, 12), now: at.Add(time.Hour),
			want: baseline(50, 60, map[string]float64{"neve": 9}, at.Add(time.Hour)), wantFound: true,
		},
		{
			name: "a cheaper landing takes them down while the CPU time of another machine joins beside", keep: true, settle: true, host: "septim", slug: "s2",
			cost: cost(20, 45, 3), now: at.Add(2 * time.Hour),
			want: baseline(20, 45, map[string]float64{"neve": 9, "septim": 3}, at.Add(2*time.Hour)), wantFound: true,
		},
		{name: "a stated rise drops the baseline", raise: true, slug: "s3", now: at.Add(3 * time.Hour)},
		{name: "a second task's rise stands beside it", raise: true, slug: "s4", now: at.Add(3 * time.Hour)},
		{name: "a third task's landing leaves the package open", keep: true, settle: true, host: "neve", slug: "s5", cost: cost(10, 10, 1), now: at.Add(4 * time.Hour)},
		{name: "one raising task's landing leaves it open for the other", keep: true, settle: true, host: "neve", slug: "s4", cost: cost(60, 70, 18), now: at.Add(4 * time.Hour)},
		{
			name: "the last raising task's landing sets the baseline afresh", keep: true, settle: true, host: "neve", slug: "s3",
			cost: cost(80, 90, 20), now: at.Add(5 * time.Hour),
			want: raisedBy("s3", at.Add(3*time.Hour), baseline(80, 90, map[string]float64{"neve": 20}, at.Add(5*time.Hour))), wantFound: true,
		},
		{
			name: "a later lower measurement keeps the rise that set the baseline", keep: true, settle: true, host: "neve", slug: "s5",
			cost: cost(75, 90, 20), now: at.Add(6 * time.Hour),
			want: raisedBy("s3", at.Add(3*time.Hour), baseline(75, 90, map[string]float64{"neve": 20}, at.Add(6*time.Hour))), wantFound: true,
		},
		{name: "another rise drops it again", raise: true, slug: "s6", now: at.Add(10 * time.Hour)},
		{
			name: "a rise past its hold has lapsed, so any task's landing sets the baseline", keep: true, settle: true, host: "neve", slug: "s7",
			cost: cost(70, 70, 15), now: lapsed,
			// The lapsed rise leaves the record holding no baseline to lower, and no rise to name.
			want: baseline(70, 70, map[string]float64{"neve": 15}, lapsed), wantFound: true,
		},
		{name: "one more rise drops it", raise: true, slug: "s8", now: lapsed},
		{name: "its task's landing with no measurement of the package ends the rise", settle: true, slug: "s8", now: lapsed},
		{
			name: "the next landing of any task sets the baseline", keep: true, settle: true, host: "neve", slug: "s9",
			cost: cost(72, 72, 16), now: lapsed,
			want: baseline(72, 72, map[string]float64{"neve": 16}, lapsed), wantFound: true,
		},
		{
			name: "a farm held to fewer CPUs lowers a count and sets no CPU time", keep: true, settle: true, host: "septim", slug: "s9",
			cost: cost(70, 72, 40), cpus: farmwire.CPUs{Allowed: 16, Online: 32}, now: lapsed,
			want: baseline(70, 72, map[string]float64{"neve": 16}, lapsed), wantFound: true,
		},
		{
			name: "the farm with every CPU sets its CPU time and their number", keep: true, settle: true, host: "septim", slug: "s9",
			cost: cost(70, 72, 9), cpus: farmwire.CPUs{Allowed: 32, Online: 32}, now: lapsed,
			want: onSeptim(32, baseline(70, 72, map[string]float64{"neve": 16, "septim": 9}, lapsed)), wantFound: true,
		},
		{
			name: "the farm with fewer CPUs for good sets its CPU time afresh", keep: true, settle: true, host: "septim", slug: "s9",
			cost: cost(70, 72, 12), cpus: farmwire.CPUs{Allowed: 24, Online: 24}, now: lapsed,
			want: onSeptim(24, baseline(70, 72, map[string]float64{"neve": 16, "septim": 12}, lapsed)), wantFound: true,
		},
		{
			name: "a lower CPU time of unknown CPUs keeps no number of them", keep: true, settle: true, host: "septim", slug: "s9",
			cost: cost(70, 72, 10), now: lapsed,
			want: baseline(70, 72, map[string]float64{"neve": 16, "septim": 10}, lapsed), wantFound: true,
		},
		{
			name: "a costlier measurement gives a kept CPU time no number of CPUs", keep: true, settle: true, host: "septim", slug: "s9",
			cost: cost(70, 72, 20), cpus: farmwire.CPUs{Allowed: 24, Online: 24}, now: lapsed,
			want: baseline(70, 72, map[string]float64{"neve": 16, "septim": 10}, lapsed), wantFound: true,
		},
		{name: "a rise drops it before a landing whose gate runs on two trees", raise: true, slug: "s10", now: lapsed},
		{name: "the first runs on a tree without the parent's newest commit", keep: true, host: "neve", slug: "s10", cost: cost(30, 40, 9), measuredOn: "before the merge", now: lapsed},
		{
			name: "the landing takes the figures of the second, whose tree lands", keep: true, settle: true, host: "neve", slug: "s10",
			cost: cost(60, 65, 12), measuredOn: "after the merge", now: lapsed,
			want: raisedByS10(60), wantFound: true,
		},
		{
			name: "a gate over the part of a batch that passes", keep: true, host: "neve", slug: "s11", cost: cost(55, 65, 12), measuredOn: "passing part", now: lapsed,
			want: raisedByS10(60), wantFound: true,
		},
		{
			name: "the landing of that part takes its figures, not those of a later gate over more of the batch", keep: true, settle: true, host: "neve", slug: "s11",
			cost: cost(10, 10, 1), measuredOn: "failing part", lands: "passing part", now: lapsed,
			want: raisedByS10(55), wantFound: true,
		},
		{
			name: "a gate before a merge that brings docs alone", keep: true, host: "neve", slug: "s12", cost: cost(50, 65, 12), measuredOn: "before the docs", now: lapsed,
			want: raisedByS10(55), wantFound: true,
		},
		{
			name: "a landing whose gate was carried from that tree takes its figures", keep: true, settle: true, slug: "s12",
			measuredOn: "with the docs", sameTests: []string{"before the docs"}, now: lapsed,
			want: raisedByS10(50), wantFound: true,
		},
		{name: "a rise drops it before landings that skip tests", raise: true, slug: "s13", now: lapsed},
		{
			name: "the raising task's landing that skips two tests sets a baseline for a run that skips them too", keep: true, settle: true, host: "neve", slug: "s13",
			cost: cost(60, 60, 10), skipped: []string{"TestA", "TestB"}, now: lapsed.Add(time.Hour), judged: []string{"TestA", "TestB", "TestC"},
			want: raisedBy("s13", lapsed, baseline(60, 60, map[string]float64{"neve": 10}, lapsed.Add(time.Hour))), wantFound: true,
		},
		{name: "a run of one of them has no baseline", now: lapsed.Add(time.Hour), judged: []string{"TestA"}},
		{
			name: "a later landing that skips one of them bounds that run", keep: true, settle: true, host: "neve", slug: "s14",
			cost: cost(65, 62, 11), skipped: []string{"TestA"}, now: lapsed.Add(2 * time.Hour), judged: []string{"TestA"},
			want: baseline(65, 62, map[string]float64{"neve": 11}, lapsed.Add(2*time.Hour)), wantFound: true,
		},
		{
			name: "a landing that runs every test is the newest bound of a run that skips some", keep: true, settle: true, host: "neve", slug: "s15",
			cost: cost(70, 70, 12), now: lapsed.Add(3 * time.Hour), judged: []string{"TestA", "TestB"},
			want: baseline(70, 70, map[string]float64{"neve": 12}, lapsed.Add(3*time.Hour)), wantFound: true,
		},
		{
			name: "a cheaper landing that skips tests leaves the baseline of a run of them all", keep: true, settle: true, host: "neve", slug: "s16",
			cost: cost(50, 50, 8), skipped: []string{"TestA", "TestB"}, now: lapsed.Add(4 * time.Hour),
			want: baseline(70, 70, map[string]float64{"neve": 12}, lapsed.Add(3*time.Hour)), wantFound: true,
		},
		{
			name: "and lowers the one of a run that skips them", now: lapsed.Add(4 * time.Hour), judged: []string{"TestA", "TestB"},
			want: raisedBy("s13", lapsed, baseline(50, 50, map[string]float64{"neve": 8}, lapsed.Add(4*time.Hour))), wantFound: true,
		},
		{
			name: "a landing that skips another test sets the baseline of the runs that skip it", keep: true, settle: true, host: "neve", slug: "s16",
			cost: cost(55, 55, 8), skipped: []string{"TestC"}, now: lapsed.Add(4*time.Hour + 30*time.Minute), judged: []string{"TestC"},
			want: baseline(55, 55, map[string]float64{"neve": 8}, lapsed.Add(4*time.Hour+30*time.Minute)), wantFound: true,
		},
		{
			name: "a landing that skips tests and still costs more lifts the counts of a run of more tests", keep: true, settle: true, host: "neve", slug: "s17",
			cost: cost(90, 60, 9), skipped: []string{"TestA", "TestB"}, now: lapsed.Add(5 * time.Hour), judged: []string{"TestA"},
			want: lifted(lapsed.Add(5*time.Hour), baseline(90, 70, map[string]float64{"neve": 12}, lapsed.Add(3*time.Hour))), wantFound: true,
		},
		{
			name: "and that later lift raises the counts of a newer baseline that bounds the run", now: lapsed.Add(5 * time.Hour), judged: []string{"TestC"},
			// The other baseline's processes, which no landing raised, stay out.
			want: lifted(lapsed.Add(5*time.Hour), baseline(90, 55, map[string]float64{"neve": 8}, lapsed.Add(4*time.Hour+30*time.Minute))), wantFound: true,
		},
		{name: "a rise drops the baselines over skipped tests too", raise: true, slug: "s18", now: lapsed.Add(6 * time.Hour), judged: []string{"TestA", "TestB"}},
		{
			name: "and its task's landing sets them afresh", keep: true, settle: true, host: "neve", slug: "s18",
			cost: cost(95, 95, 15), skipped: []string{"TestB"}, now: lapsed.Add(7 * time.Hour), judged: []string{"TestA", "TestB"},
			want: raisedBy("s18", lapsed.Add(6*time.Hour), baseline(95, 95, map[string]float64{"neve": 15}, lapsed.Add(7*time.Hour))), wantFound: true,
		},
	}
	for _, step := range steps {
		if step.raise {
			if err := gateslot.RaiseBaselines(path, []string{pkg}, step.slug, "a new broad test", step.now); err != nil {
				t.Fatalf("%s: RaiseBaselines() = %v; want nil", step.name, err)
			}
		}
		measuredOn := cmp.Or(step.measuredOn, tree)
		if step.keep {
			var measured []gateslot.Measurement
			if step.host != "" {
				measurement := gateslot.Measurement{Tier: 1, Host: step.host, CPUs: step.cpus}
				if len(step.skipped) > 0 {
					measurement.Partial = map[string]gateslot.PartialCost{pkg: {Skipped: step.skipped, Cost: step.cost}}
				} else {
					measurement.Costs = map[string]testcost.Cost{pkg: step.cost}
				}
				measured = append(measured, measurement)
			}
			if err := gateslot.KeepMeasurement(path, step.slug, gateslot.MeasuredTree{ID: measuredOn, SameTests: step.sameTests}, measured, step.now); err != nil {
				t.Fatalf("%s: KeepMeasurement() = %v; want nil", step.name, err)
			}
		}
		if step.settle {
			if err := gateslot.SettleMeasurement(path, step.slug, gateslot.Landing{Tree: cmp.Or(step.lands, measuredOn)}, nil, step.now); err != nil {
				t.Fatalf("%s: SettleMeasurement() = %v; want nil", step.name, err)
			}
		}
		baselines, err := gateslot.ReadBaselines(path)
		if err != nil {
			t.Fatalf("%s: ReadBaselines() = %v; want nil", step.name, err)
		}
		got, found := baselines.Bounding(pkg, 1, step.judged, step.now)
		if found != step.wantFound {
			t.Fatalf("%s: Bounding() found = %v; want %v", step.name, found, step.wantFound)
		}
		if diff := gocmp.Diff(step.want, got, cmpopts.IgnoreFields(gateslot.TierBaseline{}, "CountsSource", "CPUSource", "Landed")); diff != "" {
			t.Errorf("%s: Bounding() mismatch (-want +got):\n%s", step.name, diff)
		}
	}

	t.Run("a sleep time follows down only past its sampling error", func(t *testing.T) {
		t.Parallel()
		sleeping := gateslot.BaselinesPath(t.TempDir())
		for _, tt := range []struct{ measured, want float64 }{{100, 100}, {90, 100}, {50, 50}} {
			costs := map[string]testcost.Cost{pkg: {Counts: testcost.Counts{SleepSeconds: tt.measured}}}
			if err := gateslot.KeepMeasurement(sleeping, "s1", gateslot.MeasuredTree{ID: tree}, []gateslot.Measurement{{Tier: 0, Host: "neve", Costs: costs}}, at); err != nil {
				t.Fatalf("KeepMeasurement() = %v; want nil", err)
			}
			if err := gateslot.SettleMeasurement(sleeping, "s1", gateslot.Landing{Tree: tree}, nil, at); err != nil {
				t.Fatalf("SettleMeasurement() = %v; want nil", err)
			}
			baselines, err := gateslot.ReadBaselines(sleeping)
			if err != nil {
				t.Fatalf("ReadBaselines() = %v; want nil", err)
			}
			if got, _ := baselines.Of(pkg, 0, at); got.Counts.SleepSeconds != tt.want {
				t.Errorf("sleep baseline after measuring %v = %v; want %v", tt.measured, got.Counts.SleepSeconds, tt.want)
			}
		}
	})

	t.Run("kernel counts follow down each on its own, and a measurement without them keeps the baseline's", func(t *testing.T) {
		t.Parallel()
		kernel := gateslot.BaselinesPath(t.TempDir())
		for _, tt := range []struct{ measured, want *testcost.KernelCounts }{
			{nil, nil},
			{&testcost.KernelCounts{ReadBytes: 900, MinorFaults: 40}, &testcost.KernelCounts{ReadBytes: 900, MinorFaults: 40}},
			{&testcost.KernelCounts{ReadBytes: 700, MinorFaults: 50}, &testcost.KernelCounts{ReadBytes: 700, MinorFaults: 40}},
			{nil, &testcost.KernelCounts{ReadBytes: 700, MinorFaults: 40}},
		} {
			costs := map[string]testcost.Cost{pkg: {Counts: testcost.Counts{Kernel: tt.measured}}}
			if err := gateslot.KeepMeasurement(kernel, "s1", gateslot.MeasuredTree{ID: tree}, []gateslot.Measurement{{Tier: 0, Host: "neve", Costs: costs}}, at); err != nil {
				t.Fatalf("KeepMeasurement() = %v; want nil", err)
			}
			if err := gateslot.SettleMeasurement(kernel, "s1", gateslot.Landing{Tree: tree}, nil, at); err != nil {
				t.Fatalf("SettleMeasurement() = %v; want nil", err)
			}
			baselines, err := gateslot.ReadBaselines(kernel)
			if err != nil {
				t.Fatalf("ReadBaselines() = %v; want nil", err)
			}
			got, _ := baselines.Of(pkg, 0, at)
			if diff := gocmp.Diff(tt.want, got.Counts.Kernel); diff != "" {
				t.Errorf("kernel baseline after measuring %+v mismatch (-want +got):\n%s", tt.measured, diff)
			}
		}
	})

	t.Run("a malformed record is replaced by the measurement", func(t *testing.T) {
		t.Parallel()
		malformed := filepath.Join(t.TempDir(), "baselines.json")
		if err := os.WriteFile(malformed, []byte("{not json"), 0o644); err != nil {
			t.Fatal(err)
		}
		measured := []gateslot.Measurement{{Tier: 0, Host: "neve", Costs: map[string]testcost.Cost{pkg: cost(1, 1, 1)}}}
		if err := gateslot.KeepMeasurement(malformed, "s1", gateslot.MeasuredTree{ID: tree}, measured, at); err != nil {
			t.Fatalf("KeepMeasurement() = %v; want nil", err)
		}
		if err := gateslot.SettleMeasurement(malformed, "s1", gateslot.Landing{Tree: tree}, nil, at); err != nil {
			t.Fatalf("SettleMeasurement() = %v; want nil", err)
		}
		baselines, err := gateslot.ReadBaselines(malformed)
		if _, found := baselines.Of(pkg, 0, at); err != nil || !found {
			t.Errorf("ReadBaselines() = %+v, %v; want the measured package's baseline", baselines, err)
		}
	})

	t.Run("a landing names its commit on each figure it sets, as lowered only on one it lowers", func(t *testing.T) {
		t.Parallel()
		landings := gateslot.BaselinesPath(t.TempDir())
		// The record starts with figures that name no measurement, as an earlier build left them.
		unnamed := `{"packages":{"` + pkg + `":{"tiers":{"0":{"counts":{"processes":10,"git_calls":10,"tmux_servers":0,"sleep_seconds":1},` +
			`"cpu_seconds":{"neve":2},"updated":"2026-11-01T12:00:00Z"}}}}}`
		if err := os.WriteFile(landings, []byte(unnamed), 0o644); err != nil {
			t.Fatal(err)
		}
		from := func(host, commit string) gateslot.FigureSource {
			return gateslot.FigureSource{Host: host, Commit: commit, At: at}
		}
		// counts names the measurement of the sleep time and, before it, the one of every other count.
		counts := func(others, sleep gateslot.FigureSource) gateslot.CountsSource {
			return gateslot.CountsSource{Processes: &others, GitCalls: &others, TmuxServers: &others, SleepSeconds: &sleep}
		}
		for _, tt := range []struct {
			commit     string
			host       string
			raise      bool
			cost       testcost.Cost
			wantCounts string
			wantCPU    map[string]string
			// wantCountsFrom and wantCPUFrom are the measurements the counts and each CPU time are from.
			wantCountsFrom gateslot.CountsSource
			wantCPUFrom    map[string]gateslot.FigureSource
		}{
			{commit: "c1", host: "neve", cost: cost(30, 40, 9),
				wantCountsFrom: counts(from("neve", "c1"), from("neve", "c1")), wantCPUFrom: map[string]gateslot.FigureSource{"neve": from("neve", "c1")}},
			{commit: "c2", host: "neve", cost: cost(50, 60, 12),
				wantCountsFrom: counts(from("neve", "c2"), from("neve", "c1")), wantCPUFrom: map[string]gateslot.FigureSource{"neve": from("neve", "c1")}},
			{commit: "c3", host: "septim", cost: cost(50, 60, 12),
				wantCountsFrom: counts(from("septim", "c3"), from("neve", "c1")),
				wantCPUFrom:    map[string]gateslot.FigureSource{"neve": from("neve", "c1"), "septim": from("septim", "c3")}},
			{commit: "c4", host: "neve", cost: cost(20, 60, 12), wantCounts: "c4",
				wantCountsFrom: counts(from("neve", "c4"), from("neve", "c1")),
				wantCPUFrom:    map[string]gateslot.FigureSource{"neve": from("neve", "c1"), "septim": from("septim", "c3")}},
			{commit: "c5", host: "neve", cost: cost(20, 60, 5), wantCounts: "c4", wantCPU: map[string]string{"neve": "c5"},
				wantCountsFrom: counts(from("neve", "c5"), from("neve", "c1")),
				wantCPUFrom:    map[string]gateslot.FigureSource{"neve": from("neve", "c5"), "septim": from("septim", "c3")}},
			{commit: "c5-noise", host: "neve", cost: cost(21, 60, 5), wantCounts: "c4", wantCPU: map[string]string{"neve": "c5"},
				wantCountsFrom: counts(from("neve", "c5-noise"), from("neve", "c1")),
				wantCPUFrom:    map[string]gateslot.FigureSource{"neve": from("neve", "c5"), "septim": from("septim", "c3")}},
			{commit: "c5-raises", host: "neve", cost: cost(40, 60, 5), wantCPU: map[string]string{"neve": "c5"},
				wantCountsFrom: counts(from("neve", "c5-raises"), from("neve", "c1")),
				wantCPUFrom:    map[string]gateslot.FigureSource{"neve": from("neve", "c5"), "septim": from("septim", "c3")}},
			{commit: "c6", host: "neve", raise: true, cost: cost(90, 90, 20),
				wantCountsFrom: counts(from("neve", "c6"), from("neve", "c6")), wantCPUFrom: map[string]gateslot.FigureSource{"neve": from("neve", "c6")}},
		} {
			if tt.raise {
				if err := gateslot.RaiseBaselines(landings, []string{pkg}, "s1", "a new broad test", at); err != nil {
					t.Fatalf("RaiseBaselines() = %v; want nil", err)
				}
			}
			measured := []gateslot.Measurement{{Tier: 0, Host: tt.host, Costs: map[string]testcost.Cost{pkg: tt.cost}}}
			if err := gateslot.KeepMeasurement(landings, "s1", gateslot.MeasuredTree{ID: tree}, measured, at); err != nil {
				t.Fatalf("KeepMeasurement() = %v; want nil", err)
			}
			if err := gateslot.SettleMeasurement(landings, "s1", gateslot.Landing{Commit: tt.commit, Tree: tree}, nil, at); err != nil {
				t.Fatalf("SettleMeasurement() = %v; want nil", err)
			}
			baselines, err := gateslot.ReadBaselines(landings)
			if err != nil {
				t.Fatalf("ReadBaselines() = %v; want nil", err)
			}
			got, _ := baselines.Of(pkg, 0, at)
			if got.CountsLoweredBy != tt.wantCounts {
				t.Errorf("CountsLoweredBy after landing %s = %q; want %q", tt.commit, got.CountsLoweredBy, tt.wantCounts)
			}
			if diff := gocmp.Diff(tt.wantCPU, got.CPULoweredBy); diff != "" {
				t.Errorf("CPULoweredBy after landing %s mismatch (-want +got):\n%s", tt.commit, diff)
			}
			if diff := gocmp.Diff(tt.wantCountsFrom, got.CountsSource); diff != "" {
				t.Errorf("CountsSource after landing %s mismatch (-want +got):\n%s", tt.commit, diff)
			}
			if diff := gocmp.Diff(tt.wantCPUFrom, got.CPUSource); diff != "" {
				t.Errorf("CPUSource after landing %s mismatch (-want +got):\n%s", tt.commit, diff)
			}
			if diff := gocmp.Diff(gateslot.LandedCost{FigureSource: from(tt.host, tt.commit), LandedAt: at, Cost: tt.cost}, got.Landed[tt.host]); diff != "" {
				t.Errorf("Landed after landing %s mismatch (-want +got):\n%s", tt.commit, diff)
			}
		}
	})
}

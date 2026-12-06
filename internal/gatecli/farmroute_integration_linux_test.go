// farmroute_integration_linux_test.go covers which way a tier run goes between a real farm and this machine:
// the fallbacks before a farm run starts and the one local rerun after one.
// Its rows run in turn on the one live farm the shared farm flows start.

package gatecli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/langtable"
)

// recordingLeaser passes every call to the real leaser, and records what was asked and what the lease did.
type recordingLeaser struct {
	farmLeaser
	// waiting is called as a request is made.
	waiting func()
	// refuseFollowUp, when set, is the reason every run under a lease after its first is refused for.
	// A listener that starts to drain between them refuses them so.
	refuseFollowUp string
	// followUpNoVerdict, when set, is the refusal every run under a lease after its first ends with as its result,
	// so it has no verdict.
	followUpNoVerdict string
	requested         farmwire.LeaseRequest
	ran, released     bool
	// runs counts the runs under the lease, and ranAfterRelease says one started once the lease was released.
	runs            int
	ranAfterRelease bool
}

// Request implements farmLeaser.
func (l *recordingLeaser) Request(ctx context.Context, request farmwire.LeaseRequest) (farmLease, error) {
	l.requested = request
	l.waiting()
	lease, err := l.farmLeaser.Request(ctx, request)
	if err != nil {
		return nil, err
	}
	return recordingLease{lease, l}, nil
}

// recordingLease passes every call to the real lease and records the run and the release.
type recordingLease struct {
	farmLease
	leaser *recordingLeaser
}

// Run implements farmLease.
func (l recordingLease) Run(ctx context.Context, request farmwire.RunRequest, tree func(io.Writer) error, output io.Writer) (farmwire.RunResult, bool, error) {
	l.leaser.ran = true
	l.leaser.runs++
	l.leaser.ranAfterRelease = l.leaser.ranAfterRelease || l.leaser.released
	if l.leaser.refuseFollowUp != "" && l.leaser.runs > 1 {
		return farmwire.RunResult{}, false, &gateslot.FarmRefusal{Reason: l.leaser.refuseFollowUp}
	}
	if l.leaser.followUpNoVerdict != "" && l.leaser.runs > 1 {
		return farmwire.RunResult{Refusal: l.leaser.followUpNoVerdict}, true, nil
	}
	return l.farmLease.Run(ctx, request, tree, output)
}

// Release implements farmLease.
func (l recordingLease) Release() error {
	l.leaser.released = true
	return l.farmLease.Release()
}

// observingExecutor passes every local attempt to the real executor, counting it and calling observe as it starts.
type observingExecutor struct {
	attempts int
	observe  func()
	// refusal, when set, refuses every attempt for it, so none reaches the real executor.
	refusal string
}

func (o *observingExecutor) attempt(ctx context.Context, out io.Writer, run tierRun, env []string, request testRequest, before map[string]bool, listed bool) tierResult {
	o.attempts++
	o.observe()
	if o.refusal != "" {
		return tierResult{refusal: o.refusal}
	}
	return localExecutor{}.attempt(ctx, out, run, env, request, before, listed)
}

// wantPlacement is the placement a run record keeps: the machine the run took its slots on, and its cause.
// A cause that is not empty is a part of the recorded one.
type wantPlacement struct{ machine, cause string }

// fallbackCase is one tier run placed between the listener's farm and this machine, and what its placement must give.
type fallbackCase struct {
	name string
	// noFarm runs the case while the listener has no farm connected.
	noFarm bool
	// piece returns the shell piece the tier's command runs, farm and local runs alike; nil runs `true`.
	piece func(t *testing.T, rig *farmRig) string
	// slots is the slot count of the tier; 0 stands for 1.
	slots int
	// wantLine is a part of a line stderr must hold.
	wantLine  string
	wantLocal int
	// wantRecords holds the outcome of each record written, in order.
	wantRecords []string
	// wantPlacements holds the placement of each record written, in order.
	wantPlacements []wantPlacement
	wantCrash      string
	wantShortage   string
	// overBudget gives the call a package budget of 1 s and counts the fixture package as touched.
	overBudget bool
	// refusedRerun refuses the budget re-run's farm run, as a listener that drains after the attempt does.
	refusedRerun bool
	// noVerdictRerun ends the budget re-run's farm run with no verdict.
	noVerdictRerun bool
	// rerunBuildFails says the build the local budget re-run needs fails.
	rerunBuildFails bool
	// noLocalSlots fails every acquire of local slots once the farm lease is released.
	noLocalSlots bool
	// localRefusal, when set, refuses the local attempt for it.
	localRefusal string
	// wantRerunVoid, when set, is a part of the cause the notice of a budget re-run neither machine could run must hold.
	wantRerunVoid string
	// placeOn is where the call's beam.gate_host places its tier runs.
	placeOn string
	// noFarmTier sets the tier's farm key to false, which keeps its run off the farm.
	noFarmTier bool
	// hostFlag is the call's --host value.
	hostFlag string
	// farmDisabled sets gate.farm.enabled to false.
	farmDisabled bool
	// silent says stderr holds no line on why the run stays off the farm.
	silent bool
	// build returns the hub's build command for the prime worktree, and makes the tier opt into the build; nil sets none.
	build func(prime string) string
	// wantBuildBlock says the local rerun's build fails and blocks the tier's rerun.
	wantBuildBlock bool
}

// fallbackCases returns the placements the fallbacks and the local rerun are checked on.
func fallbackCases() []fallbackCase {
	farmed := wantPlacement{machine: "farm"}
	const shortage = `echo 'fork: Resource temporarily unavailable'; exit 1`
	// The package takes 5 s on the farm and 0.5 s in the prime, so only a re-run on this machine comes in within the budget.
	slowOnTheFarm := func(_ *testing.T, rig *farmRig) string {
		return `elapsed=5; if [ "$(pwd -P)" = "$(cd '` + rig.prime + `' && pwd -P)" ]; then elapsed=0.5; fi; ` +
			`echo '{"Action":"start","Package":"` + farmFixturePackage + `"}'; ` +
			// A passing run in which the package ran no test fails, so the fixture reports its test.
			`echo '{"Action":"run","Package":"` + farmFixturePackage + `","Test":"TestPasses"}'; ` +
			`echo '{"Action":"pass","Package":"` + farmFixturePackage + `","Test":"TestPasses"}'; ` +
			`echo '{"Action":"pass","Package":"` + farmFixturePackage + `","Elapsed":'"$elapsed"'}'`
	}
	return []fallbackCase{
		{
			name: "a rerun of a shared-build tier builds locally before it runs", piece: func(*testing.T, *farmRig) string { return "exit 134" },
			build: func(prime string) string {
				return `if [ "$(pwd -P)" = "$(cd '` + prime + `' && pwd -P)" ]; then touch build-marker; fi`
			},
			wantLine: "crashed its test runner on the farm", wantLocal: 1, wantRecords: []string{"failed", "passed", "failed"}, wantCrash: "SIGABRT",
			wantPlacements: []wantPlacement{farmed, {"local", "crashed its test runner on the farm"}, {"local", "crashed its test runner on the farm"}},
		},
		{
			name: "a rerun of a shared-build tier whose local build fails runs no command", piece: func(*testing.T, *farmRig) string { return "exit 134" },
			build: func(prime string) string {
				return `[ "$(pwd -P)" != "$(cd '` + prime + `' && pwd -P)" ]`
			},
			wantLine: "the local rerun of tier6 did not run, since the build failed", wantLocal: 0, wantRecords: []string{"failed", "failed", "failed"}, wantBuildBlock: true,
			wantPlacements: []wantPlacement{farmed, {"local", "crashed its test runner on the farm"}, {"local", "crashed its test runner on the farm"}},
		},
		{
			name: "a tier kept off the farm under a farm host says why", noFarm: true, noFarmTier: true, placeOn: beamsetting.GateHostFarm,
			wantLine: "runs on this machine, not the farm: gate.tiers.tier6.farm is false", wantLocal: 1, wantRecords: []string{"passed"},
			wantPlacements: []wantPlacement{{"local", "gate.tiers.tier6.farm is false"}},
		},
		{
			name: "a --host farm call with the farm disabled says why", noFarm: true, farmDisabled: true, hostFlag: beamsetting.GateHostFarm,
			wantLine: "runs on this machine, not the farm: gate.farm.enabled is false", wantLocal: 1, wantRecords: []string{"passed"},
			wantPlacements: []wantPlacement{{"local", "gate.farm.enabled is false"}},
		},
		{
			name: "a tier kept off the farm under an auto host stays silent", noFarm: true, noFarmTier: true, placeOn: beamsetting.GateHostAuto,
			silent: true, wantLocal: 1, wantRecords: []string{"passed"},
			wantPlacements: []wantPlacement{{"local", "gate.tiers.tier6.farm is false"}},
		},
		{
			name: "no farm up", noFarm: true,
			wantLine: "not the farm: no farm is connected", wantLocal: 1, wantRecords: []string{"passed"},
			wantPlacements: []wantPlacement{{"local", "no farm is connected"}},
		},
		{
			name: "low free space", piece: func(t *testing.T, rig *farmRig) string { return rig.shrinkRAMRoot(t) },
			wantLine: "had no verdict on the farm; running it once more", wantLocal: 1, wantRecords: []string{gateslot.OutcomeNoVerdict, "passed"},
			wantPlacements: []wantPlacement{farmed, {"local", "had no verdict on the farm"}},
		},
		{
			name: "a runner crash, and a second one locally", piece: func(*testing.T, *farmRig) string { return "exit 134" },
			wantLine: "crashed its test runner on the farm", wantLocal: 1, wantRecords: []string{"failed", "failed"}, wantCrash: "SIGABRT",
			wantPlacements: []wantPlacement{farmed, {"local", "crashed its test runner on the farm"}},
		},
		{
			name: "a resource shortage, and a second one locally", piece: func(*testing.T, *farmRig) string { return shortage },
			wantLine: "resource shortage", wantLocal: 1, wantRecords: []string{"failed", "failed"}, wantShortage: "resource temporarily unavailable",
			wantPlacements: []wantPlacement{farmed, {"local", "resource shortage"}},
		},
		{name: "a passing farm run", slots: 3, wantRecords: []string{"passed"}, wantPlacements: []wantPlacement{farmed}},
		{
			name: "a passing farm run over the package budget, re-run on the farm under its lease", overBudget: true,
			wantPlacements: []wantPlacement{farmed},
			piece: func(*testing.T, *farmRig) string {
				return `echo '{"Action":"start","Package":"` + farmFixturePackage + `"}'; ` +
					`echo '{"Action":"pass","Package":"` + farmFixturePackage + `","Elapsed":5}'`
			},
			wantLine: "running it once more alone with the test cache off", wantRecords: []string{"failed"},
		},
		{
			name: "a farm run over the package budget whose re-run the farm refuses, re-run on this machine within it", overBudget: true, refusedRerun: true,
			wantPlacements: []wantPlacement{farmed}, piece: slowOnTheFarm,
			wantLine: "budget re-run could not run on the farm", wantLocal: 1, wantRecords: []string{"passed"},
		},
		{
			name: "a refused budget re-run that gets no local slots files no finding", overBudget: true, refusedRerun: true, noLocalSlots: true,
			wantPlacements: []wantPlacement{farmed}, piece: slowOnTheFarm,
			wantLine: "so that time is unconfirmed and is no finding", wantRecords: []string{"passed"},
			wantRerunVoid: "it took no slots on this machine",
		},
		{
			name: "a refused budget re-run that cannot start locally files no finding", overBudget: true, refusedRerun: true,
			localRefusal: "the shell did not start", wantPlacements: []wantPlacement{farmed}, piece: slowOnTheFarm,
			wantLine: "so that time is unconfirmed and is no finding", wantLocal: 1, wantRecords: []string{"passed"},
			wantRerunVoid: "the run on this machine could not start: the shell did not start",
		},
		{
			name: "a refused budget re-run whose local build fails fails the run and files no finding", overBudget: true, refusedRerun: true,
			rerunBuildFails: true, wantPlacements: []wantPlacement{farmed, farmed}, piece: slowOnTheFarm,
			build: func(prime string) string {
				return `[ "$(pwd -P)" != "$(cd '` + prime + `' && pwd -P)" ]`
			},
			wantLine: "so that time is unconfirmed and is no finding", wantRecords: []string{"failed", "failed"},
			wantRerunVoid: "the build on this machine failed",
		},
		{
			name: "a farm run over the package budget whose re-run has no verdict on the farm, re-run on this machine", overBudget: true,
			noVerdictRerun: true, wantPlacements: []wantPlacement{farmed}, piece: slowOnTheFarm,
			wantLine: "budget re-run could not run on the farm: tier6 on the farm has no verdict", wantLocal: 1, wantRecords: []string{"passed"},
		},
	}
}

// runFallbackCase places the case's tier run through the rig's listener and checks where it went and what it recorded.
// The rig's listener has a farm connected unless the case runs with none.
// Its run records go to a directory of the case's own.
func (r *farmRig) runFallbackCase(t *testing.T, tt fallbackCase) {
	t.Helper()
	piece := "true"
	if tt.piece != nil {
		piece = tt.piece(t, r)
	}
	location := r.hub.Location
	var leaser *recordingLeaser
	pool := &gateslot.Pool{Dir: t.TempDir(), Limits: func() (gateslot.Limits, error) {
		if tt.noLocalSlots && leaser.released {
			return gateslot.Limits{}, errors.New("the slot limits do not read")
		}
		return gateslot.Limits{Slots: 1}, nil
	}}
	requireHeldSlot := func(when string) {
		if holders, err := pool.Holders(); err != nil || len(holders) != 1 {
			t.Errorf("Holders() during %s = %+v, %v; want one", when, holders, err)
		}
	}
	var waitHost string
	leaser = &recordingLeaser{farmLeaser: listenerLeaser{location: location, now: time.Now}, waiting: func() {
		waits, err := gateslot.ReadWaits(gateslot.WaitDir(location.AnchorPath()))
		if err != nil || len(waits) != 1 {
			t.Errorf("ReadWaits() while the lease waits = %+v, %v; want one record", waits, err)
			return
		}
		waitHost = waits[0].Host
	}}
	if tt.refusedRerun {
		leaser.refuseFollowUp = "the farm listener is draining: the lym binary was replaced"
	}
	if tt.noVerdictRerun {
		leaser.followUpNoVerdict = "the farm's store is gone"
	}
	executor := &observingExecutor{refusal: tt.localRefusal}
	executor.observe = func() {
		requireHeldSlot("the local attempt")
		if !tt.noFarm && !leaser.released {
			t.Error("the farm lease is still held during the local attempt")
		}
	}
	listedAfterFarm := false
	var phases []string
	var starts int
	var ended []string
	clock := time.Unix(1000, 0)
	var out, stderr bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), farmCallBound)
	defer cancel()
	exe := &execution{
		ctx: ctx,
		out: &out,
		env: os.Environ(),
		request: testRequest{
			root: r.prime, stderr: &stderr, host: tt.hostFlag,
			timeoutUnit: time.Minute, farmGrace: time.Minute, farmSetup: time.Minute,
			samplePeriod: 50 * time.Millisecond, pipeWaitDelay: 200 * time.Millisecond,
			phase: func(p runPhase) { phases = append(phases, strings.TrimSpace(p.String()+" "+p.Farm)) },
			observer: TierObserver{
				Started: func(int) { starts++ },
				Ended:   func(record gateslot.RunRecord) { ended = append(ended, record.Outcome) },
			},
		},
		cfg: gateslot.Config{
			Scoper: "go", Languages: langtable.Shipped(), Farm: gateslot.FarmConfig{Enabled: !tt.farmDisabled, Listen: "127.0.0.1:1"},
		},
		location:   location,
		pool:       pool,
		priority:   gateslot.Priority(2),
		runLogDir:  t.TempDir(),
		callID:     "farm",
		placeOn:    tt.placeOn,
		executor:   executor,
		farmLeaser: leaser,
		// Each reading is a second after the one before, so every wait lasts a whole number of seconds.
		slotClock: func() time.Time {
			clock = clock.Add(time.Second)
			return clock
		},
		listUntracked: func(root string) (map[string]bool, bool) {
			listedAfterFarm = leaser.ran
			requireHeldSlot("the untracked listing")
			return gaterun.UntrackedFiles(root)
		},
	}
	if tt.overBudget {
		exe.budget = newBudgetPolicy(gateslot.Config{PackageBudgetSec: 1}, exe.request)
		exe.touched = map[string]bool{filepath.Join(r.prime, "pkg"): true}
	}
	greenDir := t.TempDir()
	if tt.overBudget {
		// The prime's fixture files are uncommitted, and a dirty tree keeps no green record.
		// The record therefore stands on a clean repository.
		clean := t.TempDir()
		gitkit.Git(t, clean, "init", "-q")
		gitkit.CommitFile(t, clean, "a.txt", "one\n", "first")
		start, read := readStartTree(clean, nil)
		if !read {
			t.Fatal("readStartTree(clean repository) = not read; want the clean tree read")
		}
		exe.green = openGreen(greenDir, "", start, "go", exe.cfg, "")
	}
	if tt.build != nil {
		exe.cfg.Build = gateslot.BuildStep{Command: tt.build(r.prime), TimeoutMin: 1}
		// The rows share the prime worktree, so the marker a passing build leaves must not reach the next row.
		t.Cleanup(func() {
			if err := os.Remove(filepath.Join(r.prime, "build-marker")); err != nil && !os.IsNotExist(err) {
				t.Errorf("removing the build marker: %v", err)
			}
		})
	}
	slots := max(tt.slots, 1)
	run := tierRun{
		number:      6,
		tier:        gateslot.Tier{Command: piece + "; : {targets}", AllTargets: "./pkg", TimeoutMin: 1, Counter: counterGoJSON, Slots: slots, NoFarm: tt.noFarmTier, SharedBuild: tt.build != nil},
		invocations: []invocation{{targets: []string{"./pkg"}}},
	}

	end := exe.runGreenAware(run)

	if !tt.noFarm {
		if waitHost != r.machine {
			t.Errorf("wait record host = %q; want %s", waitHost, r.machine)
		}
		want := farmwire.LeaseRequest{Slots: slots, Priority: 2, Worktree: r.prime, Tier: "tier6", Language: farmwire.LanguageGo}
		if !reflect.DeepEqual(leaser.requested, want) {
			t.Errorf("lease request = %+v; want %+v", leaser.requested, want)
		}
	}
	if !strings.Contains(stderr.String(), tt.wantLine) {
		t.Errorf("stderr = %q; want a line holding %q", stderr.String(), tt.wantLine)
	}
	if tt.silent && strings.Contains(stderr.String(), "not the farm") {
		t.Errorf("stderr = %q; want no line on why the run stays off the farm", stderr.String())
	}
	if executor.attempts != tt.wantLocal {
		t.Errorf("local attempts = %d; want %d", executor.attempts, tt.wantLocal)
	}
	if !tt.noFarm && !leaser.released {
		t.Error("the farm lease was never released")
	}
	// Two records are the farm attempt's and the rerun's.
	if len(tt.wantRecords) == 2 && !tt.rerunBuildFails && !listedAfterFarm {
		t.Error("the rerun's untracked listing was not taken after the farm attempt")
	}
	if end.crash != tt.wantCrash || end.shortage != tt.wantShortage || end.pressureStop || end.halt || !end.ran {
		t.Errorf("runGreenAware() = %+v; want a run that ran with crash %q, shortage %q, no pressure stop and no halt",
			end, tt.wantCrash, tt.wantShortage)
	}
	if starts != 1 || !slices.Equal(ended, []string{tt.wantRecords[len(tt.wantRecords)-1]}) {
		t.Errorf("observer heard %d starts and the ends %q; want one start and the last record's end", starts, ended)
	}
	// A budget re-run that reaches for local slots reports its wait for them, whether or not it then runs.
	if tt.wantLocal == 0 && !tt.wantBuildBlock && !tt.noLocalSlots && !tt.rerunBuildFails {
		if want := []string{"slots tier6 " + r.machine, "running tier6"}; !slices.Equal(phases, want) {
			t.Errorf("phases = %q; want %q; stderr %s", phases, want, stderr.String())
		}
	}
	records, err := gateslot.ReadRunRecords(exe.runLogDir)
	if err != nil || len(records) != len(tt.wantRecords) {
		t.Fatalf("ReadRunRecords() = %+v, %v; want %d records, stderr %s", records, err, len(tt.wantRecords), stderr.String())
	}
	if tt.overBudget {
		if leaser.runs != 2 || leaser.ranAfterRelease {
			t.Errorf("farm runs = %d, one after the release %v; want the attempt and its budget re-run under the held lease",
				leaser.runs, leaser.ranAfterRelease)
		}
		// The tier run's record is the last; a local build for its re-run writes one before it.
		findings, notices := records[len(records)-1].BudgetFindings, records[len(records)-1].BudgetNotices
		_, greenErr := os.Stat(filepath.Join(greenDir, greenFileName))
		if recorded, want := greenErr == nil, end.code == 0 && tt.wantRerunVoid == ""; recorded != want {
			t.Errorf("green record written = %v (%v); want %v", recorded, greenErr, want)
		}
		if tt.rerunBuildFails && (end.code == 0 || !records[0].Build) {
			t.Errorf("runGreenAware() code = %d, record 0 = %+v; want a failed run after the local build's record", end.code, records[0])
		}
		switch {
		case tt.wantRerunVoid != "":
			if len(findings) != 0 || len(notices) != 1 || notices[0].Kind != gateslot.BudgetNoticeRerunVoid || notices[0].Seconds != 5 ||
				!strings.Contains(notices[0].RerunVoid, leaser.refuseFollowUp) || !strings.Contains(notices[0].RerunVoid, tt.wantRerunVoid) {
				t.Errorf("BudgetFindings = %+v, BudgetNotices = %+v; want no finding and a notice of %s, 5 s on the farm, whose void holds %q and %q",
					findings, notices, gateslot.BudgetNoticeRerunVoid, leaser.refuseFollowUp, tt.wantRerunVoid)
			}
		case tt.refusedRerun, tt.noVerdictRerun:
			if len(findings) != 0 || len(notices) != 1 || notices[0].Kind != gateslot.BudgetNoticeRerunUnder ||
				notices[0].Seconds != 5 || notices[0].RerunSeconds != 0.5 {
				t.Errorf("BudgetFindings = %+v, BudgetNotices = %+v; want no finding and a notice of %s, 5 s on the farm and 0.5 s in the local re-run",
					findings, notices, farmFixturePackage)
			}
		case len(findings) != 1 || findings[0].Package != farmFixturePackage || findings[0].FirstHost != r.machine ||
			findings[0].FirstSeconds != 5 || findings[0].RerunSeconds != 5 || findings[0].RerunHost != r.machine ||
			findings[0].RerunVoid != "":
			t.Errorf("BudgetFindings = %+v; want one for %s, 5 s on %s first and in the re-run", findings, farmFixturePackage, r.machine)
		}
	}
	for i, record := range records {
		if record.Outcome != tt.wantRecords[i] || record.Failed != 0 {
			t.Errorf("record %d = %+v; want outcome %s with no failed test", i, record, tt.wantRecords[i])
		}
		want, got := tt.wantPlacements[i], record.Placement
		if got == nil || got.Machine != want.machine || !(got.Cause == want.cause || want.cause != "" && strings.Contains(got.Cause, want.cause)) {
			t.Errorf("record %d placement = %+v; want machine %s and cause %q", i, got, want.machine, want.cause)
		}
	}
	if tt.build != nil && !tt.rerunBuildFails {
		// The farm attempt's own build ran in the farm's tree, so the build record is the rerun's, before its record.
		if !records[1].Build || records[1].Host != "" {
			t.Errorf("record 1 = %+v; want the local build's record, written before the rerun", records[1])
		}
		_, markerErr := os.Stat(filepath.Join(r.prime, "build-marker"))
		if tt.wantBuildBlock {
			if records[2].BlockedBy == "" || records[2].BlockedBy != exe.buildFailure {
				t.Errorf("record 2 = %+v; want it blocked by the build's log %q", records[2], exe.buildFailure)
			}
		} else if markerErr != nil || records[2].BlockedBy != "" || !records[2].Rerun {
			t.Errorf("marker error %v, record 2 = %+v; want the build to have run in %s before the rerun", markerErr, records[2], r.prime)
		}
	}
	if len(records) == 2 && !tt.rerunBuildFails {
		if records[0].Host != r.machine || records[0].RunnerCrash != tt.wantCrash || !records[1].Rerun || records[1].RunnerCrash != tt.wantCrash {
			t.Errorf("records = %+v; want the farm's on %s and a rerun, with runner crash %q; stderr %s", records, r.machine, tt.wantCrash, stderr.String())
		}
		if got := records[1].SlotWaitSeconds(); got != 1 {
			t.Errorf("rerun's slot wait = %v s; want the 1 s it waited for its local slots", got)
		}
		// The farm's wait was a second too.
		if !strings.Contains(stderr.String(), " wait 2.0s ") {
			t.Errorf("stderr = %q; want the rerun's summary line to show both waits", stderr.String())
		}
	}
}

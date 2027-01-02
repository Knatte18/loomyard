// farmroute_integration_linux_test.go covers which way a tier run goes between a farm and this machine:
// the fallbacks before a farm run starts and the one local rerun after one.
// Rows with a scripted farm run need no farm started;
// the others run in turn on one listener, with or without a farm connected.
// It also covers which clones of a hub are named as sharing its farm connection.

package gatecli

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
)

// scriptedLease is a scripted run's lease on the farm named machine.
type scriptedLease struct {
	endedLease
	machine string
}

// Answer implements farmLease.
func (l scriptedLease) Answer() farmwire.LeaseAnswer {
	return farmwire.LeaseAnswer{Machine: l.machine, Tree: "/farm/tree"}
}

// Release implements farmLease.
func (scriptedLease) Release() error { return nil }

// recordingLeaser passes every call to the leaser it wraps, and records what was asked and what the lease did.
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
	// localMarker, when set, is the file the first local attempt's command makes.
	// The first run under the lease ends only once it exists.
	localMarker string
	// onRelease, when set, is called as the lease is released.
	onRelease func()
	requested farmwire.LeaseRequest
	ran       bool
	released  atomic.Bool
	// measuredLoad says, per run under the lease, whether its request asks for the farm's load.
	measuredLoad []bool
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

// recordingLease passes every call to the lease it wraps and records the run and the release.
type recordingLease struct {
	farmLease
	leaser *recordingLeaser
}

// Run implements farmLease.
func (l recordingLease) Run(ctx context.Context, request farmwire.RunRequest, tree func(io.Writer) error, output io.Writer) (farmwire.RunResult, bool, error) {
	l.leaser.ran = true
	l.leaser.runs++
	l.leaser.measuredLoad = append(l.leaser.measuredLoad, request.MeasuresLoad)
	l.leaser.ranAfterRelease = l.leaser.ranAfterRelease || l.leaser.released.Load()
	if marker := l.leaser.localMarker; marker != "" && l.leaser.runs == 1 {
		send := tree
		tree = func(w io.Writer) error {
			if err := send(w); err != nil {
				return err
			}
			started := func() bool {
				_, err := os.Stat(marker)
				return err == nil
			}
			if !awaitChange(filepath.Dir(marker), []string{filepath.Base(marker)}, eventualBound, started) {
				return errors.New("no local run started beside the farm run")
			}
			return nil
		}
	}
	if l.leaser.refuseFollowUp != "" && l.leaser.runs > 1 {
		return farmwire.RunResult{}, false, &farmlisten.FarmRefusal{Reason: l.leaser.refuseFollowUp}
	}
	if l.leaser.followUpNoVerdict != "" && l.leaser.runs > 1 {
		return farmwire.RunResult{Refusal: l.leaser.followUpNoVerdict}, true, nil
	}
	return l.farmLease.Run(ctx, request, tree, output)
}

// Release implements farmLease.
func (l recordingLease) Release() error {
	l.leaser.released.Store(true)
	if l.leaser.onRelease != nil {
		l.leaser.onRelease()
	}
	return l.farmLease.Release()
}

// observingExecutor passes every local attempt to the real executor, counting it and calling observe as it starts.
type observingExecutor struct {
	attempts int
	observe  func()
	// refusal, when set, refuses every attempt for it, so none reaches the real executor.
	refusal string
	// runs holds the run of each attempt, in order.
	runs []tierRun
}

// attempt returns the real executor's result, or one refused for refusal when that is set.
// It counts the attempt, keeps its run and calls observe.
func (o *observingExecutor) attempt(ctx context.Context, out io.Writer, run tierRun, env []string, request testRequest, before map[string]bool, listed bool) tierResult {
	o.attempts++
	o.runs = append(o.runs, run)
	o.observe()
	if o.refusal != "" {
		return tierResult{refusal: o.refusal}
	}
	return localExecutor{}.attempt(ctx, out, run, env, request, before, listed)
}

// wantPlacement is the placement a run record keeps: the machine the run took its slots on, and its cause.
// A cause that is not empty is a part of the recorded one.
type wantPlacement struct{ machine, cause string }

// fallbackCase is one tier run placed between a farm and this machine, and what its placement must give.
type fallbackCase struct {
	name string
	// noFarm runs the case while the listener has no farm connected.
	noFarm bool
	// keptOff keeps the run's row off this machine, so a rerun after a farm attempt goes to the farm again.
	keptOff bool
	// finalize makes the call a finalize call placed by auto, so a rerun after a farm attempt goes to the farm first.
	finalize bool
	// farmLost says the scripted farm is gone once its first run has ended.
	farmLost bool
	// piece returns the shell piece the tier's command runs, on this machine and on a live farm; nil runs `true`.
	piece func(t *testing.T, rig *farmRig) string
	// farm, when set, scripts the farm's runs, so the case runs with no farm started.
	farm *endedLease
	// slots is the slot count of the tier; 0 stands for 1.
	slots int
	// wantLine is a part of a line stderr must hold.
	wantLine string
	// wantLocal is the count of local attempts.
	wantLocal int
	// wantRecords holds the outcome of each record written, in order.
	wantRecords []string
	// wantPlacements holds the placement of each record written, in order.
	wantPlacements []wantPlacement
	wantCrash      string
	// overBudget gives the call a package budget of 1 s and counts the fixture package as touched.
	overBudget bool
	// refusedRerun refuses the budget re-run's farm run, as a listener that drains after the attempt does.
	refusedRerun bool
	// noVerdictRerun ends the budget re-run's farm run with no verdict.
	noVerdictRerun bool
	// wantLoaded says the farm reports a load around the budget re-run that leaves its time unconfirmed.
	wantLoaded bool
	// rerunBuildFails says the build the local budget re-run needs fails.
	rerunBuildFails bool
	// noLocalSlots fails every acquire of local slots once the farm lease is released.
	noLocalSlots bool
	// localRefusal, when set, refuses the local attempt for it.
	localRefusal string
	// wantRerunVoid, when set, is a part of the cause the notice of a budget re-run neither machine could run must hold.
	wantRerunVoid string
	// build returns the hub's build command for the prime worktree, and makes the tier opt into the build; nil sets none.
	build func(prime string) string
	// wantBuildBlock says the local rerun's build fails and blocks the tier's rerun.
	wantBuildBlock bool
	// takesArgs gives the tier's command an {args} placeholder.
	takesArgs bool
	// junit counts the tier's tests from the JUnit XML file its command writes.
	junit bool
	// expected holds the tests an earlier passing run of the tier on the farm skipped.
	expected []gateslot.SkippedTest
	// skip names the watched tests the run itself skips.
	skip []string
	// expectedAge is how much more than a minute ago that earlier run was recorded.
	expectedAge time.Duration
	// besideFarm says the first local attempt starts while the farm attempt runs, which ends only after that start.
	besideFarm bool
	// fullPool keeps this machine's one slot held until the farm lease is released.
	fullPool bool
	// wantLocalRuns, when set, is the targets and args of each local attempt, in order.
	wantLocalRuns []invocationArgs
	// wantFailed is the failed test count of the last record.
	wantFailed int
	// wantCounts, when set, is the test counts of the last record.
	wantCounts tierCounts
	// wantToolSkipped says the run ends with a test skipped for what its host lacks, so its pass is not carried.
	wantToolSkipped bool
	// wantSkippedRerun is what the last record says the local runs of the farm-skipped tests started, nil for no such run.
	// Its times are left out.
	wantSkippedRerun *gateslot.SkippedRerun
	// wantFarmSkips is the count of tests the farm skipped that the run's end gives the call's closing line.
	wantFarmSkips farmSkipTally
	// shortOfSpace says this machine's temporary space is short all along, so the run ends with the temp space reason.
	shortOfSpace bool
}

// invocationArgs is the targets and the {args} words of a run of one invocation.
type invocationArgs struct {
	targets, args []string
}

// fallbackCases returns the placements the fallbacks and the local rerun are checked on.
func fallbackCases() []fallbackCase {
	farmed := wantPlacement{machine: "farm"}
	crashed := &endedLease{result: farmwire.RunResult{ExitCode: 134}}
	// A passing run in which the package ran no test fails, so the output reports its test.
	passedIn := func(elapsed string) []string {
		return []string{
			`{"Action":"start","Package":"` + farmFixturePackage + `"}`,
			`{"Action":"run","Package":"` + farmFixturePackage + `","Test":"TestPasses"}`,
			`{"Action":"pass","Package":"` + farmFixturePackage + `","Test":"TestPasses"}`,
			`{"Action":"pass","Package":"` + farmFixturePackage + `","Elapsed":` + elapsed + `}`,
		}
	}
	// The package takes 5 s on the farm and 0.5 s here, so only a re-run on this machine comes in within the budget.
	slowOnTheFarm := &endedLease{output: strings.Join(passedIn("5"), "\n") + "\n"}
	quickHere := func(*testing.T, *farmRig) string { return "echo '" + strings.Join(passedIn("0.5"), "'; echo '") + "'" }
	// TestNeedsUV skips on the farm for want of uv, and passes here.
	// The farm's events are no shell text, so its skip reason's escaped newline stays as JSON writes it.
	// The local run's start event and the run event after it carry the times go test prints,
	// so the counter reads a test binary launch out of them.
	startedHere := `{"Action":"start","Package":"` + farmFixturePackage + `","Time":"2026-01-01T00:00:00Z"}`
	needsUV := func(action string) []string {
		return []string{
			`{"Action":"run","Package":"` + farmFixturePackage + `","Test":"TestNeedsUV","Time":"2026-01-01T00:00:01Z"}`,
			`{"Action":"` + action + `","Package":"` + farmFixturePackage + `","Test":"TestNeedsUV"}`,
		}
	}
	uvMissing := `{"Action":"output","Package":"` + farmFixturePackage + `","Test":"TestNeedsUV","Output":"    p_test.go:9: uv is not on PATH\n"}`
	skipsUV := slices.Insert(needsUV("skip"), 1, uvMissing)
	skipsUVOnTheFarm := &endedLease{output: strings.Join(slices.Concat(passedIn("0.5")[:3], skipsUV, passedIn("0.5")[3:]), "\n") + "\n"}
	passesUVHere := func(*testing.T, *farmRig) string {
		return "echo '" + strings.Join(slices.Concat([]string{startedHere}, needsUV("pass"), passedIn("0.5")[3:]), "'; echo '") + "'"
	}
	failsUVHere := func(*testing.T, *farmRig) string {
		failed := `{"Action":"fail","Package":"` + farmFixturePackage + `","Elapsed":0.5}`
		return "echo '" + strings.Join(slices.Concat([]string{startedHere}, needsUV("fail"), []string{failed}), "'; echo '") + "'; exit 1"
	}
	// printf leaves the escaped newline of the skip reason as it is, where echo may expand it.
	skipsUVHere := func(*testing.T, *farmRig) string {
		return `printf '%s\n' '` + strings.Join(slices.Concat([]string{startedHere}, skipsUV, passedIn("0.5")[3:]), "' '") + "'"
	}
	crashedSkipping := &endedLease{output: strings.Join(skipsUV, "\n") + "\n", result: farmwire.RunResult{ExitCode: 134}}
	needsUVSkipped := []gateslot.SkippedTest{{Package: farmFixturePackage, Test: "TestNeedsUV"}}
	selectsNeedsUV := invocationArgs{targets: []string{"./pkg"}, args: []string{"-run", "^(TestNeedsUV)$"}}
	// TestFlow passes on the farm while its subtest needs_uv skips there.
	flowEvent := func(action, test string) string {
		return `{"Action":"` + action + `","Package":"` + farmFixturePackage + `","Test":"` + test + `"}`
	}
	flowRuns := []string{flowEvent("run", "TestFlow"), flowEvent("run", "TestFlow/needs_uv")}
	skipsFlowToo := &endedLease{output: strings.Join(slices.Concat(passedIn("0.5")[:3], skipsUV, flowRuns, []string{
		strings.ReplaceAll(uvMissing, "TestNeedsUV", "TestFlow/needs_uv"),
		flowEvent("skip", "TestFlow/needs_uv"), flowEvent("pass", "TestFlow"),
	}, passedIn("0.5")[3:]), "\n") + "\n"}
	// The local run answers for the tests its own -run selects.
	passesWhatIsSelected := func(*testing.T, *farmRig) string {
		flow := slices.Concat([]string{startedHere}, flowRuns, []string{flowEvent("pass", "TestFlow/needs_uv"), flowEvent("pass", "TestFlow")}, passedIn("0.5")[3:])
		return `set -- {args}; case "$*" in *TestFlow*) echo '` + strings.Join(flow, "'; echo '") + `';; *) ` + passesUVHere(nil, nil) + `;; esac`
	}
	// TestPasses fails on the farm, where TestNeedsUV skips.
	failsSkippingUV := &endedLease{
		output: strings.Join(slices.Concat(passedIn("0.5")[:2], []string{flowEvent("fail", "TestPasses")}, skipsUV, []string{
			`{"Action":"fail","Package":"` + farmFixturePackage + `","Elapsed":0.5}`,
		}), "\n") + "\n",
		result: farmwire.RunResult{ExitCode: 1},
	}
	// TestFlow has the subtest needs_uv on the farm alone, and here the subtest with_uv in its place.
	skipsFlowAlone := &endedLease{output: strings.Join(slices.Concat(passedIn("0.5")[:3], flowRuns, []string{
		strings.ReplaceAll(uvMissing, "TestNeedsUV", "TestFlow/needs_uv"),
		flowEvent("skip", "TestFlow/needs_uv"), flowEvent("pass", "TestFlow"),
	}, passedIn("0.5")[3:]), "\n") + "\n"}
	// Only a -run that selects TestFlow whole reaches with_uv, which ends as action says.
	flowWithUV := func(action, flowAction, exit string) func(*testing.T, *farmRig) string {
		return func(*testing.T, *farmRig) string {
			printing := func(events ...string) string { return `printf '%s\n' '` + strings.Join(events, "' '") + "'" }
			alone := printing(startedHere, flowEvent("run", "TestFlow"), flowEvent("pass", "TestFlow"), passedIn("0.5")[3])
			whole := printing(startedHere, flowEvent("run", "TestFlow"), flowEvent("run", "TestFlow/with_uv"),
				strings.ReplaceAll(uvMissing, "TestNeedsUV", "TestFlow/with_uv"),
				flowEvent(action, "TestFlow/with_uv"), flowEvent(flowAction, "TestFlow"),
				`{"Action":"`+flowAction+`","Package":"`+farmFixturePackage+`","Elapsed":0.5}`)
			return `set -- {args}; case "$*" in */*) ` + alone + `;; *) ` + whole + `; ` + exit + `;; esac`
		}
	}
	selectsFlow := []invocationArgs{
		{targets: []string{"./pkg"}, args: []string{"-run", "^TestFlow$/^needs_uv$"}},
		{targets: []string{"./pkg"}, args: []string{"-run", "^(TestFlow)$"}},
	}
	return []fallbackCase{
		{
			name: "a failing farm run with a skipped test runs that test here too", takesArgs: true,
			farm: failsSkippingUV, piece: failsUVHere, wantPlacements: []wantPlacement{farmed},
			wantLine: "running only those tests on this machine: " + farmFixturePackage + " TestNeedsUV", wantLocal: 1, wantRecords: []string{"failed"},
			wantLocalRuns: []invocationArgs{selectsNeedsUV}, wantFailed: 2, wantCounts: tierCounts{discovered: 2, failed: 2},
			wantSkippedRerun: &gateslot.SkippedRerun{Tests: 1, Binaries: 1}, wantFarmSkips: farmSkipTally{skipped: 1},
		},
		{
			name: "a failing farm run keeps the local run beside it", takesArgs: true, expected: needsUVSkipped, besideFarm: true,
			farm: failsSkippingUV, piece: passesUVHere, wantPlacements: []wantPlacement{farmed},
			wantLine: "beside the farm run", wantLocal: 1, wantRecords: []string{"failed"},
			wantFailed: 1, wantCounts: tierCounts{discovered: 2, passed: 1, failed: 1},
			wantSkippedRerun: &gateslot.SkippedRerun{Tests: 1, Binaries: 1}, wantFarmSkips: farmSkipTally{skipped: 1},
		},
		{
			name: "a failing farm run with a skipped test it cannot select names the local host",
			farm: failsSkippingUV, wantPlacements: []wantPlacement{farmed},
			wantLine: "--host local", wantRecords: []string{"failed"}, wantFailed: 1, wantToolSkipped: true,
			wantFarmSkips: farmSkipTally{skipped: 1, unrun: 1},
		},
		{
			name: "a skipped subtest only the farm has is settled by its parent run whole here", takesArgs: true,
			farm: skipsFlowAlone, piece: flowWithUV("pass", "pass", ":"), wantPlacements: []wantPlacement{farmed},
			wantLine: "whose results stand for them: " + farmFixturePackage + " TestFlow", wantLocal: 2, wantRecords: []string{"passed"},
			wantLocalRuns: selectsFlow, wantCounts: tierCounts{discovered: 4, passed: 3, skipped: 1},
			wantSkippedRerun: &gateslot.SkippedRerun{Tests: 3, Binaries: 2}, wantFarmSkips: farmSkipTally{skipped: 1},
		},
		{
			name: "a parent run whole here that fails fails the run", takesArgs: true,
			farm: skipsFlowAlone, piece: flowWithUV("fail", "fail", "exit 1"), wantPlacements: []wantPlacement{farmed},
			wantLocal: 2, wantRecords: []string{"failed"}, wantLocalRuns: selectsFlow, wantFailed: 2,
			wantSkippedRerun: &gateslot.SkippedRerun{Tests: 3, Binaries: 2}, wantFarmSkips: farmSkipTally{skipped: 1},
		},
		{
			name: "a parent run whole here whose own subtest skips keeps the pass from being carried", takesArgs: true,
			farm: skipsFlowAlone, piece: flowWithUV("skip", "pass", ":"), wantPlacements: []wantPlacement{farmed},
			wantLine: "on this machine, so its pass is not carried", wantLocal: 2, wantRecords: []string{"passed"}, wantToolSkipped: true,
			wantLocalRuns: selectsFlow, wantSkippedRerun: &gateslot.SkippedRerun{Tests: 3, Binaries: 2}, wantFarmSkips: farmSkipTally{skipped: 1},
		},
		{
			name: "a skipped test with no test of its name here fails the run", takesArgs: true,
			farm: skipsUVOnTheFarm, wantPlacements: []wantPlacement{farmed},
			piece: func(*testing.T, *farmRig) string {
				return "echo '" + strings.Join(slices.Concat([]string{startedHere}, passedIn("0.5")[1:]), "'; echo '") + "'"
			},
			wantLine: "no test of that name ran on this machine, so it fails", wantLocal: 1, wantRecords: []string{"failed"}, wantToolSkipped: true,
			wantSkippedRerun: &gateslot.SkippedRerun{Tests: 1, Binaries: 1}, wantFarmSkips: farmSkipTally{skipped: 1, unrun: 1},
		},
		{
			name: "a test the farm is expected to skip runs here beside the farm run", takesArgs: true, expected: needsUVSkipped, besideFarm: true,
			farm: skipsUVOnTheFarm, piece: passesUVHere, wantPlacements: []wantPlacement{farmed},
			wantLine: "runs on this machine, beside the farm run, the tests the farm machine", wantLocal: 1, wantRecords: []string{"passed"},
			wantLocalRuns: []invocationArgs{selectsNeedsUV}, wantCounts: tierCounts{discovered: 2, passed: 2},
			wantSkippedRerun: &gateslot.SkippedRerun{Tests: 1, Binaries: 1}, wantFarmSkips: farmSkipTally{skipped: 1},
		},
		{
			name: "an expected test the run itself skips starts nothing here", takesArgs: true, expected: needsUVSkipped, skip: []string{"TestNeedsUV"},
			farm: &endedLease{output: strings.Join(passedIn("0.5"), "\n") + "\n"}, piece: failsUVHere, wantPlacements: []wantPlacement{farmed},
			wantRecords: []string{"passed"}, wantCounts: tierCounts{discovered: 1, passed: 1},
		},
		{
			name: "a skipped subtest no earlier run skipped runs alone here after the farm run", takesArgs: true, expected: needsUVSkipped, besideFarm: true,
			farm: skipsFlowToo, piece: passesWhatIsSelected, wantPlacements: []wantPlacement{farmed},
			wantLine: "running only those tests on this machine: " + farmFixturePackage + " TestFlow/needs_uv", wantLocal: 2, wantRecords: []string{"passed"},
			wantLocalRuns: []invocationArgs{selectsNeedsUV, {targets: []string{"./pkg"}, args: []string{"-run", "^TestFlow$/^needs_uv$"}}},
			wantCounts:    tierCounts{discovered: 4, passed: 4}, wantSkippedRerun: &gateslot.SkippedRerun{Tests: 3, Binaries: 2},
			wantFarmSkips: farmSkipTally{skipped: 2},
		},
		{
			name: "an expected test that passes on the farm and fails here fails the run", takesArgs: true, expected: needsUVSkipped, besideFarm: true,
			farm: &endedLease{output: strings.Join(slices.Concat(passedIn("0.5")[:3], needsUV("pass"), passedIn("0.5")[3:]), "\n") + "\n"}, piece: failsUVHere,
			wantPlacements: []wantPlacement{farmed}, wantLine: "beside the farm run", wantLocal: 1, wantRecords: []string{"failed"},
			wantFailed: 1, wantCounts: tierCounts{discovered: 2, passed: 1, failed: 1}, wantSkippedRerun: &gateslot.SkippedRerun{Tests: 1, Binaries: 1},
		},
		{
			name: "an expected test that passes on the farm and skips here stands on the farm's verdict", takesArgs: true, expected: needsUVSkipped, besideFarm: true,
			farm: &endedLease{output: strings.Join(slices.Concat(passedIn("0.5")[:3], needsUV("pass"), passedIn("0.5")[3:]), "\n") + "\n"}, piece: skipsUVHere,
			wantPlacements: []wantPlacement{farmed}, wantLocal: 1, wantRecords: []string{"passed"},
			wantCounts: tierCounts{discovered: 2, passed: 2}, wantSkippedRerun: &gateslot.SkippedRerun{Tests: 1, Binaries: 1},
		},
		{
			name: "a farm run that crashes ends the local run beside it before the rerun", takesArgs: true, expected: needsUVSkipped, besideFarm: true,
			farm: crashed,
			piece: func(*testing.T, *farmRig) string {
				return `set -- {args}; case "$*" in *-run*) sleep 3600;; esac; exit 134`
			},
			wantLine: "crashed its test runner on the farm", wantLocal: 2, wantRecords: []string{"failed", "failed"}, wantCrash: "SIGABRT",
			wantPlacements: []wantPlacement{farmed, {"local", "crashed its test runner on the farm"}},
		},
		{
			name: "a full pool here holds up the expected tests and not the farm run", takesArgs: true, expected: needsUVSkipped, fullPool: true,
			farm: skipsUVOnTheFarm, piece: passesUVHere, wantPlacements: []wantPlacement{farmed},
			wantLine: "beside the farm run", wantLocal: 1, wantRecords: []string{"passed"}, wantCounts: tierCounts{discovered: 2, passed: 2},
			wantSkippedRerun: &gateslot.SkippedRerun{Tests: 1, Binaries: 1}, wantFarmSkips: farmSkipTally{skipped: 1},
		},
		{
			name: "a test the farm last skipped over a day ago runs here after the farm run", takesArgs: true, expected: needsUVSkipped, expectedAge: 24 * time.Hour,
			farm: skipsUVOnTheFarm, piece: passesUVHere, wantPlacements: []wantPlacement{farmed},
			wantLine: "running only those tests on this machine: " + farmFixturePackage + " TestNeedsUV", wantLocal: 1, wantRecords: []string{"passed"},
			wantLocalRuns: []invocationArgs{selectsNeedsUV}, wantCounts: tierCounts{discovered: 2, passed: 2},
			wantSkippedRerun: &gateslot.SkippedRerun{Tests: 1, Binaries: 1}, wantFarmSkips: farmSkipTally{skipped: 1},
		},
		{
			name: "an expected test whose package is gone starts nothing here", takesArgs: true,
			expected: []gateslot.SkippedTest{{Package: farmFixturePackage + "/gone", Test: "TestNeedsUV"}},
			farm:     &endedLease{output: strings.Join(passedIn("0.5"), "\n") + "\n"}, wantPlacements: []wantPlacement{farmed}, wantRecords: []string{"passed"},
		},
		{
			name: "a rerun of a shared-build tier builds locally before it runs", farm: crashed, piece: func(*testing.T, *farmRig) string { return "exit 134" },
			build: func(prime string) string {
				return `if [ "$(pwd -P)" = "$(cd '` + prime + `' && pwd -P)" ]; then touch build-marker; fi`
			},
			wantLine: "crashed its test runner on the farm", wantLocal: 1, wantRecords: []string{"failed", "passed", "failed"}, wantCrash: "SIGABRT",
			wantPlacements: []wantPlacement{farmed, {"local", "crashed its test runner on the farm"}, {"local", "crashed its test runner on the farm"}},
		},
		{
			name: "a rerun of a shared-build tier whose local build fails runs no command", farm: crashedSkipping, piece: func(*testing.T, *farmRig) string { return "exit 134" },
			build: func(prime string) string {
				return `[ "$(pwd -P)" != "$(cd '` + prime + `' && pwd -P)" ]`
			},
			wantLine: "the local rerun of tier6 did not run, since the build failed", wantLocal: 0, wantRecords: []string{"failed", "failed", "failed"}, wantBuildBlock: true,
			wantFarmSkips:  farmSkipTally{skipped: 1, unrun: 1},
			wantPlacements: []wantPlacement{farmed, {"local", "crashed its test runner on the farm"}, {"local", "crashed its test runner on the farm"}},
		},
		{
			name: "no farm up", noFarm: true,
			wantLine: "not the farm: no farm is connected", wantLocal: 1, wantRecords: []string{"passed"},
			wantPlacements: []wantPlacement{{"local", "no farm is connected"}},
		},
		{
			name: "a runner crash, and a second one locally", piece: func(*testing.T, *farmRig) string { return "exit 134" },
			wantLine: "crashed its test runner on the farm", wantLocal: 1, wantRecords: []string{"failed", "failed"}, wantCrash: "SIGABRT",
			wantPlacements: []wantPlacement{farmed, {"local", "crashed its test runner on the farm"}},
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
			name: "a farm run over the package budget in its re-run on a loaded farm too passes unconfirmed", overBudget: true, wantLoaded: true,
			wantPlacements: []wantPlacement{farmed}, farm: &endedLease{output: slowOnTheFarm.output, result: farmwire.RunResult{BusyShare: 0.8}},
			wantLine: "so that time is unconfirmed and is no finding", wantRecords: []string{"passed"},
		},
		{
			name: "a farm run over the package budget whose re-run the farm refuses, re-run on this machine within it", overBudget: true, refusedRerun: true,
			wantPlacements: []wantPlacement{farmed}, farm: slowOnTheFarm, piece: quickHere,
			wantLine: "budget re-run could not run on the farm", wantLocal: 1, wantRecords: []string{"passed"},
		},
		{
			name: "a refused budget re-run that gets no local slots files no finding", overBudget: true, refusedRerun: true, noLocalSlots: true,
			wantPlacements: []wantPlacement{farmed}, farm: slowOnTheFarm, piece: quickHere,
			wantLine: "so that time is unconfirmed and is no finding", wantRecords: []string{"passed"},
			wantRerunVoid: "it took no slots on this machine",
		},
		{
			name: "a refused budget re-run that cannot start locally files no finding", overBudget: true, refusedRerun: true,
			localRefusal: "the shell did not start", wantPlacements: []wantPlacement{farmed}, farm: slowOnTheFarm, piece: quickHere,
			wantLine: "so that time is unconfirmed and is no finding", wantLocal: 1, wantRecords: []string{"passed"},
			wantRerunVoid: "the run on this machine could not start: the shell did not start",
		},
		{
			name: "a refused budget re-run whose local build fails fails the run and files no finding", overBudget: true, refusedRerun: true,
			rerunBuildFails: true, shortOfSpace: true, wantPlacements: []wantPlacement{farmed, farmed}, farm: slowOnTheFarm, piece: quickHere,
			build: func(prime string) string {
				return `[ "$(pwd -P)" != "$(cd '` + prime + `' && pwd -P)" ]`
			},
			wantLine: "so that time is unconfirmed and is no finding", wantRecords: []string{"failed", "failed"},
			wantRerunVoid: "the build on this machine failed",
		},
		{
			name: "a farm run over the package budget whose re-run has no verdict on the farm, re-run on this machine", overBudget: true,
			noVerdictRerun: true, wantPlacements: []wantPlacement{farmed}, farm: slowOnTheFarm, piece: quickHere,
			wantLine: "budget re-run could not run on the farm: tier6 on the farm has no verdict", wantLocal: 1, wantRecords: []string{"passed"},
		},
		{
			name: "a passing farm run with a test skipped for a missing program runs only that test here", takesArgs: true,
			farm: skipsUVOnTheFarm, piece: passesUVHere, wantPlacements: []wantPlacement{farmed},
			wantLine: "running only those tests on this machine: " + farmFixturePackage + " TestNeedsUV", wantLocal: 1, wantRecords: []string{"passed"},
			wantLocalRuns: []invocationArgs{selectsNeedsUV}, wantCounts: tierCounts{discovered: 2, passed: 2},
			wantSkippedRerun: &gateslot.SkippedRerun{Tests: 1, Binaries: 1}, wantFarmSkips: farmSkipTally{skipped: 1},
		},
		{
			name: "a test moved here that fails here fails the run", takesArgs: true, shortOfSpace: true,
			farm: skipsUVOnTheFarm, piece: failsUVHere, wantPlacements: []wantPlacement{farmed},
			wantLine: "running only those tests on this machine", wantLocal: 1, wantRecords: []string{"failed"}, wantFailed: 1,
			wantSkippedRerun: &gateslot.SkippedRerun{Tests: 1, Binaries: 1}, wantFarmSkips: farmSkipTally{skipped: 1},
		},
		{
			name: "a test moved here that skips here too keeps the pass from being carried", takesArgs: true,
			farm: skipsUVOnTheFarm, piece: skipsUVHere, wantPlacements: []wantPlacement{farmed},
			wantLine: "on this machine, so its pass is not carried", wantLocal: 1, wantRecords: []string{"passed"}, wantToolSkipped: true,
			wantSkippedRerun: &gateslot.SkippedRerun{Tests: 1, Binaries: 1}, wantFarmSkips: farmSkipTally{skipped: 1, unrun: 1},
		},
		{
			name: "a test moved here that gets no local slots fails the run", takesArgs: true, noLocalSlots: true,
			farm: skipsUVOnTheFarm, piece: passesUVHere, wantPlacements: []wantPlacement{farmed},
			wantLine: "did not run on this machine: it took no slots", wantRecords: []string{"failed"}, wantToolSkipped: true,
			wantFarmSkips: farmSkipTally{skipped: 1, unrun: 1},
		},
		{
			name: "a run whose own source file has a secret's name and is not committed runs here",
			farm: &endedLease{output: strings.Join(passedIn("0.5"), "\n") + "\n"},
			piece: func(t *testing.T, rig *farmRig) string {
				rig.write(t, "pkg/.env.go", "package pkg\n")
				t.Cleanup(func() {
					if err := os.Remove(filepath.Join(rig.prime, "pkg", ".env.go")); err != nil {
						t.Error(err)
					}
				})
				return "true"
			},
			wantLine: `is not committed: "pkg/.env.go"`, wantLocal: 1, wantRecords: []string{"passed"},
			wantPlacements: []wantPlacement{{"local", `"pkg/.env.go"`}},
		},
		{
			name: "a finalize run the farm gives no verdict, in its rerun there too, runs here", finalize: true,
			farm:     &endedLease{result: farmwire.RunResult{Refusal: "the farm's store is gone"}},
			wantLine: "had no verdict on the farm in its rerun too, after a wait of 0s for a peer; running it once more on this machine", wantLocal: 1,
			wantRecords:    []string{gateslot.OutcomeNoVerdict, gateslot.OutcomeNoVerdict, "passed"},
			wantPlacements: []wantPlacement{farmed, {"farm", "running it once more on a connected peer"}, {"local", "in its rerun too"}},
		},
		{
			name: "a finalize run whose command fails on the farm with no results file, in its rerun there too, runs here", finalize: true, junit: true,
			farm: &endedLease{output: "error: Failed to download `pygments==2.21.1`\n", result: farmwire.RunResult{Started: true, ExitCode: 101}},
			piece: func(t *testing.T, _ *farmRig) string {
				passed, err := filepath.Abs(filepath.Join("testdata", "junit", "passed.xml"))
				if err != nil {
					t.Fatal(err)
				}
				return "cp '" + passed + "' {results_file}"
			},
			wantLine: "had no verdict on the farm in its rerun too, after a wait of 0s for a peer; running it once more on this machine", wantLocal: 1,
			wantRecords:    []string{gateslot.OutcomeNoVerdict, gateslot.OutcomeNoVerdict, "passed"},
			wantPlacements: []wantPlacement{farmed, {"farm", "running it once more on a connected peer"}, {"local", "in its rerun too"}},
			wantCounts:     tierCounts{discovered: 3, passed: 2, skipped: 1},
		},
		{
			name: "a finalize run whose farm is lost during its run runs here", finalize: true, farmLost: true,
			farm:     &endedLease{result: farmwire.RunResult{Refusal: "the farm's store is gone"}},
			wantLine: "is rerun on this machine, not the farm: the farm is gone or takes no run, after a wait of 0s for a peer", wantLocal: 1,
			wantRecords:    []string{gateslot.OutcomeNoVerdict, "passed"},
			wantPlacements: []wantPlacement{farmed, {"local", "the farm is gone or takes no run"}},
		},
		{
			name: "a kept-off row whose rerun on the farm still skips a test it cannot select fails", keptOff: true,
			farm: skipsUVOnTheFarm, wantPlacements: []wantPlacement{farmed, {"farm", "running it once more on a connected peer"}},
			wantLine: "those tests did not run, so it fails", wantRecords: []string{"passed", "failed"}, wantToolSkipped: true,
			wantFarmSkips: farmSkipTally{skipped: 1, unrun: 1},
		},
	}
}

// cleanRepo is a clean git repository the fallback rows of this test binary share, made on first use.
// The rows only read it.
// It lies in the binary's run directory, which is removed after the run.
type cleanRepo struct {
	once  sync.Once
	start startTree
	read  bool
}

// fallbackCleanRepo is the repository the green records of the rows over the package budget stand on.
var fallbackCleanRepo cleanRepo

// startTree returns the tree of the repository, which the first call makes.
func (r *cleanRepo) startTree(t *testing.T) startTree {
	t.Helper()
	r.once.Do(func() {
		dir, err := lymtemp.MkdirTemp("clean-")
		if err != nil {
			t.Fatal(err)
		}
		gitkit.Git(t, dir, "init", "-q")
		gitkit.CommitFile(t, dir, "a.txt", "one\n", "first")
		r.start, r.read = readStartTree(dir, nil)
	})
	if !r.read {
		t.Fatal("readStartTree(clean repository) = not read; want the clean tree read")
	}
	return r.start
}

func TestFallbacksOverAScriptedFarm(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	holdHeavyTree(t, lightTreeUnits)
	machine, err := machinename.Name()
	if err != nil {
		t.Fatal(err)
	}
	// What the scripted rows check happens on the caller's side,
	// so they need a hub and its prime but no listener or farm server.
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	rig := &farmRig{hub: h, prime: h.PrimeWorktree(), machine: machine}
	rig.write(t, "go.mod", farmFixtureModule)
	rig.write(t, "pkg/p_test.go", farmPassingTest)

	// The rows run in turn, since they share the prime worktree.
	for _, tt := range fallbackCases() {
		if tt.farm != nil {
			t.Run(tt.name, func(t *testing.T) { rig.runFallbackCase(t, tt) })
		}
	}
	checkLanesTakeTurnsOnThisMachine(t)
	checkSharedShortnameCause(t, h)
	checkOwnSourcesStayLocal(t, rig)
	checkCheckedOutSubmoduleStaysLocal(t, rig)
}

// checkLanesTakeTurnsOnThisMachine checks that a run of one lane waits for the other's to release this machine,
// though the pool has a free slot for it.
func checkLanesTakeTurnsOnThisMachine(t *testing.T) {
	t.Helper()
	pool := &gateslot.Pool{Dir: t.TempDir(), Poll: time.Millisecond, Limits: func() (gateslot.Limits, error) { return gateslot.Limits{Slots: 2}, nil }}
	lane := &execution{request: testRequest{turn: newMachineTurn()}}
	first, err := acquireInTurn(t.Context(), pool, lane.request.turn, gateslot.Holder{Site: "one lane"}, 1)
	if err != nil {
		t.Fatal(err)
	}

	// The turn is never given up while this wait lasts, so its length decides nothing.
	waiting, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if early, err := acquireInTurn(waiting, pool, lane.request.turn, gateslot.Holder{Site: "the other lane"}, 1); err == nil {
		releaseSlot(early, "")
		t.Error("a second run took slots of this machine while the first held its own")
	}

	lane.releaseSlots(first)
	second, err := acquireInTurn(t.Context(), pool, lane.request.turn, gateslot.Holder{Site: "the other lane"}, 1)
	if err != nil {
		t.Fatalf("acquireInTurn() after the release error = %v; want the slots", err)
	}
	lane.releaseSlots(second)
}

// checkCheckedOutSubmoduleStaysLocal checks that a submodule keeps a run local once it is checked out, and not before.
func checkCheckedOutSubmoduleStaysLocal(t *testing.T, rig *farmRig) {
	t.Helper()
	const submodule = "vendored"
	revision, err := gitrepo.New(rig.prime).CurrentSHA()
	if err != nil {
		t.Fatal(err)
	}
	gitkit.Git(t, rig.prime, "update-index", "--add", "--cacheinfo", "160000,"+revision+","+submodule)
	t.Cleanup(func() {
		gitkit.Git(t, rig.prime, "update-index", "--force-remove", submodule)
		if err := os.RemoveAll(filepath.Join(rig.prime, submodule)); err != nil {
			t.Error(err)
		}
	})
	if err := os.Mkdir(filepath.Join(rig.prime, submodule), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := (worktreeTree{root: rig.prime}).KeptHome(); err != nil {
		t.Errorf("KeptHome() with an empty submodule error = %v; want none", err)
	}

	rig.write(t, submodule+"/lib.go", "package vendored\n")

	_, err = worktreeTree{root: rig.prime}.KeptHome()
	var stays worktreeStaysLocal
	if !errors.As(err, &stays) || !strings.Contains(string(stays), `"`+submodule+`"`) {
		t.Errorf("KeptHome() with a checked-out submodule error = %v; want a worktreeStaysLocal naming %s", err, submodule)
	}
}

// checkOwnSourcesStayLocal checks which uncommitted source files with a secret's name keep a run local:
// for each language row, that row's own and no other row's.
func checkOwnSourcesStayLocal(t *testing.T, rig *farmRig) {
	t.Helper()
	const dir = "kept-home"
	sources := map[string][]string{
		"go":         {".env.go"},
		"dotnet":     {".env.cs", ".env.fs"},
		"python":     {".env.py"},
		"typescript": {".env.ts", ".env.js", ".env.vue"},
		"rust":       {".env.rs"},
	}
	var all []string
	t.Cleanup(func() {
		if err := os.RemoveAll(filepath.Join(rig.prime, dir)); err != nil {
			t.Error(err)
		}
	})
	for _, files := range sources {
		for _, file := range files {
			rig.write(t, dir+"/"+file, "\n")
			all = append(all, dir+"/"+file)
		}
	}
	slices.Sort(all)

	for name, files := range sources {
		row, found := langtable.Shipped().Lookup(name)
		if !found {
			t.Errorf("Lookup(%q) = not found", name)
			continue
		}
		_, err := worktreeTree{root: rig.prime, row: row}.KeptHome()
		var stays worktreeStaysLocal
		if !errors.As(err, &stays) {
			t.Errorf("KeptHome() of row %s error = %v; want a worktreeStaysLocal", name, err)
			continue
		}
		for _, file := range all {
			own := slices.Contains(files, strings.TrimPrefix(file, dir+"/"))
			if named := strings.Contains(string(stays), `"`+file+`"`); named != own {
				t.Errorf("KeptHome() of row %s names %s = %v; want %v, in %q", name, file, named, own, stays)
			}
		}
	}

	kept, err := worktreeTree{root: rig.prime}.KeptHome()
	if err != nil || !slices.Equal(kept, all) {
		t.Errorf("KeptHome() of no row = %q, %v; want %q", kept, err, all)
	}
}

// checkSharedShortnameCause checks which clones of h are named as sharing its farm connection.
// Only a clone of the same origin that the peer service would serve is one.
func checkSharedShortnameCause(t *testing.T, h *hubforge.Hub) {
	t.Helper()
	clone := hubforge.CloneSecond(t, h)
	setOrigin := func(hub *hubforge.Hub, url string) {
		gitkit.Git(t, hub.PrimeWorktree(), "remote", "set-url", "origin", url)
	}
	setOrigin(h, "https://example.invalid/one.git")
	setOrigin(clone, "https://user:secret@example.invalid/one.git")
	records, err := hubregistry.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, hub := range []*hubforge.Hub{h, clone} {
		if err := records.Record(hubregistry.Entry{HubPath: hub.Location.HubPath, Shortname: hubforge.TestShortname}); err != nil {
			t.Fatal(err)
		}
	}
	live, err := records.Live()
	if err != nil || len(live) != 2 {
		t.Fatalf("Live() = %+v, %v; want both hubs", live, err)
	}
	at := slices.IndexFunc(live, func(entry hubregistry.Entry) bool { return entry.HubPath == h.Location.HubPath })

	if _, err := ensureFarmToken(farmTokenPath(clone.Location), rand.Reader); err != nil {
		t.Fatal(err)
	}
	if cause := sharedShortnameCause(live, live[at]); cause != "" {
		t.Errorf("sharedShortnameCause() with the clone's farm off = %q; want none", cause)
	}
	on := []yamlengine.KV{{Key: gateslot.FarmEnabledKey, Value: "true"}}
	if err := configengine.Set(fabricengine.ConfigDirs(clone.Location), gateslot.ConfigSpec(), configengine.LayerDefault, on); err != nil {
		t.Fatal(err)
	}
	cause := sharedShortnameCause(live, live[at])
	want := `the shortname "` + hubforge.TestShortname + `": ` + live[0].HubPath + ", " + live[1].HubPath + "; way forward: "
	if !strings.Contains(cause, want) {
		t.Errorf("sharedShortnameCause() with a clone = %q; want it to hold %q", cause, want)
	}
	setOrigin(clone, "https://example.invalid/two.git")
	if cause := sharedShortnameCause(live, live[at]); cause != "" {
		t.Errorf("sharedShortnameCause() with a hub of another origin = %q; want none", cause)
	}

	setOrigin(clone, "https://example.invalid/one.git")
	if err := fabricengine.WriteShortname(fabriclayout.BoltDir(clone.Location.HubPath), "yy"); err != nil {
		t.Fatal(err)
	}
	if err := records.Record(hubregistry.Entry{HubPath: clone.Location.HubPath, Shortname: "yy"}); err != nil {
		t.Fatal(err)
	}
	live, err = records.Live()
	if err != nil || len(live) != 2 {
		t.Fatalf("Live() after the clone's rename = %+v, %v; want both hubs", live, err)
	}
	at = slices.IndexFunc(live, func(entry hubregistry.Entry) bool { return entry.HubPath == h.Location.HubPath })
	if cause := sharedShortnameCause(live, live[at]); cause != "" {
		t.Errorf("sharedShortnameCause() with a clone of another shortname = %q; want none", cause)
	}
}

// runFallbackCase places the case's tier run and checks where it went and what it recorded.
// The farm is the case's script, or else the rig's listener.
// That listener has a farm connected unless the case runs with none.
// Its run records go to a directory of the case's own.
func (r *farmRig) runFallbackCase(t *testing.T, tt fallbackCase) {
	t.Helper()
	piece := "true"
	if tt.piece != nil {
		piece = tt.piece(t, r)
	}
	location := r.hub.Location
	var leaser *recordingLeaser
	pool := &gateslot.Pool{Dir: t.TempDir(), Poll: 50 * time.Millisecond, Limits: func() (gateslot.Limits, error) {
		if tt.noLocalSlots && leaser.released.Load() {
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
	var farm farmLeaser = listenerLeaser{location: location, peer: rigPeerName, now: time.Now}
	if tt.farm != nil {
		farm = scriptedLeaser{
			farm: func() (farmView, error) {
				if tt.farmLost && leaser.ran {
					return farmView{}, errors.New("no farm is connected to the farm listener")
				}
				return farmView{machine: r.machine, queue: farmwire.QueueReport{Slots: 2}}, nil
			},
			request: func() (farmLease, error) { return scriptedLease{*tt.farm, r.machine}, nil },
		}
	}
	leaser = &recordingLeaser{farmLeaser: farm, waiting: func() {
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
	if tt.besideFarm {
		// The command makes the marker, so the local run's recorded start always comes before the farm run's end.
		leaser.localMarker = filepath.Join(t.TempDir(), "local-started")
		piece = ": > '" + leaser.localMarker + "'; " + piece
	}
	if tt.fullPool {
		other, err := pool.AcquireSlots(t.Context(), gateslot.Holder{Site: "another call"}, 1)
		if err != nil {
			t.Fatal(err)
		}
		leaser.onRelease = sync.OnceFunc(func() {
			if err := other.Release(); err != nil {
				t.Errorf("releasing the other call's slot: %v", err)
			}
		})
	}
	executor := &observingExecutor{refusal: tt.localRefusal}
	executor.observe = func() {
		requireHeldSlot("the local attempt")
		if tt.besideFarm && executor.attempts == 1 {
			return
		}
		if !tt.noFarm && !leaser.released.Load() {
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
			root: r.prime, stderr: &stderr,
			timeoutUnit: time.Minute, farmGrace: time.Minute, farmSetup: time.Minute,
			samplePeriod: 50 * time.Millisecond, pipeWaitDelay: 200 * time.Millisecond,
			phase: func(p runPhase) { phases = append(phases, strings.TrimSpace(p.String()+" "+p.Farm)) },
			observer: TierObserver{
				Started: func(int) { starts++ },
				Ended:   func(record gateslot.RunRecord) { ended = append(ended, record.Outcome) },
			},
		},
		cfg: gateslot.Config{
			Scoper: "go", Languages: langtable.Shipped(), Farm: gateslot.FarmConfig{Enabled: true},
		},
		paired:     true,
		location:   location,
		pool:       pool,
		priority:   gateslot.Priority(2),
		runLogDir:  t.TempDir(),
		callID:     "farm",
		executor:   executor,
		farmLeaser: leaser,
		// Each reading is a second after the one before, so every wait lasts a whole number of seconds.
		slotClock: func() time.Time {
			clock = clock.Add(time.Second)
			return clock
		},
		listUntracked: func(root string) (map[string]bool, error) {
			listedAfterFarm = leaser.ran
			requireHeldSlot("the untracked listing")
			return gaterun.UntrackedFiles(root)
		},
	}
	farmAttempts := 1
	if tt.shortOfSpace {
		exe.tempSpace = watchTempSpace("/tmp", time.Hour, func(string) (tempSpace, error) {
			return tempSpace{freeMB: 900, sizeMB: 16384}, nil
		})
		t.Cleanup(exe.tempSpace.stop)
	}
	if tt.keptOff {
		exe.keptOff = []string{"go"}
		farmAttempts = 2
	}
	if tt.finalize {
		exe.request.gate, exe.placeOn = gateslot.FinalizeGateKey, beamsetting.GateHostAuto
		if !tt.farmLost {
			farmAttempts = 2
		}
	}
	if tt.overBudget {
		exe.budget = newBudgetPolicy(gateslot.Config{PackageBudgetSec: 1}, exe.request)
		exe.touched = map[string]bool{filepath.Join(r.prime, "pkg"): true}
	}
	greenDir := t.TempDir()
	if tt.overBudget {
		// The prime's fixture files are uncommitted, and a dirty tree keeps no green record.
		// The record therefore stands on a clean repository.
		exe.green = openGreen(greenDir, "", fallbackCleanRepo.startTree(t), "go", exe.cfg, "")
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
	command := piece + "; : {targets}"
	if tt.takesArgs {
		command += " {args}"
	}
	run := tierRun{
		number:      6,
		tier:        gateslot.Tier{Command: command, AllTargets: "./pkg", TimeoutMin: 1, Counter: counterGoJSON, Slots: slots, SharedBuild: tt.build != nil},
		invocations: []invocation{{targets: []string{"./pkg"}}},
		skip:        tt.skip,
	}
	if tt.junit {
		run.tier.Counter, run.tier.Results = counterJUnit, resultsJUnit
	}

	earlier := 0
	if tt.expected != nil {
		earlier = 1
		record := gateslot.RunRecord{Tier: run.number, Host: r.machine, Outcome: "passed", FarmSkips: tt.expected}
		if _, err := gateslot.WriteRunRecord(exe.runLogDir, record, nil, time.Now().Add(-time.Minute-tt.expectedAge)); err != nil {
			t.Fatal(err)
		}
	}

	callStart := time.Now()
	end := exe.runGreenAware(run)
	callWall := time.Since(callStart).Seconds()

	if !tt.noFarm {
		if waitHost != r.machine {
			t.Errorf("wait record host = %q; want %s", waitHost, r.machine)
		}
	}
	if !strings.Contains(stderr.String(), tt.wantLine) {
		t.Errorf("stderr = %q; want a line holding %q", stderr.String(), tt.wantLine)
	}
	if executor.attempts != tt.wantLocal {
		t.Errorf("local attempts = %d; want %d", executor.attempts, tt.wantLocal)
	}
	for i, want := range tt.wantLocalRuns[:min(len(tt.wantLocalRuns), len(executor.runs))] {
		got := executor.runs[i]
		if len(got.invocations) != 1 || !slices.Equal(got.invocations[0].targets, want.targets) || !slices.Equal(got.args, want.args) {
			t.Errorf("local attempt %d's invocations = %+v, args %q; want one of targets %q and args %q", i, got.invocations, got.args, want.targets, want.args)
		}
	}
	if holders, err := pool.Holders(); !tt.noLocalSlots && (err != nil || len(holders) != 0) {
		t.Errorf("Holders() after the run = %+v, %v; want none", holders, err)
	}
	if !tt.noFarm && !leaser.released.Load() {
		t.Error("the farm lease was never released")
	}
	// Two records are the farm attempt's and the rerun's.
	if len(tt.wantRecords) == 2 && !tt.keptOff && !tt.rerunBuildFails && !listedAfterFarm {
		t.Error("the rerun's untracked listing was not taken after the farm attempt")
	}
	crash, _ := end.unjudgedBy(gateslot.CauseRunnerCrash)
	_, pressured := end.unjudgedBy(gateslot.CauseMemoryPressure)
	if crash.Named != tt.wantCrash || end.shortage != "" || pressured || end.halt || !end.ran {
		t.Errorf("runGreenAware() = %+v; want a run that ran with crash %q, no shortage, no pressure stop and no halt",
			end, tt.wantCrash)
	}
	if _, short := end.unjudgedBy(gateslot.CauseTempSpace); short != tt.shortOfSpace {
		t.Errorf("runGreenAware() unjudged = %+v; want the temp space reason %v", end.unjudged, tt.shortOfSpace)
	}
	if failed := tt.wantRecords[len(tt.wantRecords)-1] == "failed"; (end.code != 0) != failed || end.toolSkipped != tt.wantToolSkipped {
		t.Errorf("runGreenAware() code = %d, toolSkipped = %v; want a nonzero code %v and toolSkipped %v",
			end.code, end.toolSkipped, failed, tt.wantToolSkipped)
	}
	if end.farmSkips != tt.wantFarmSkips {
		t.Errorf("runGreenAware() farm skips = %+v; want %+v", end.farmSkips, tt.wantFarmSkips)
	}
	if starts != farmAttempts || !slices.Equal(ended, []string{tt.wantRecords[len(tt.wantRecords)-1]}) {
		t.Errorf("observer heard %d starts and the ends %q; want %d starts and the last record's end", starts, ended, farmAttempts)
	}
	// A budget re-run that reaches for local slots reports its wait for them, whether or not it then runs.
	if tt.wantLocal == 0 && !tt.wantBuildBlock && !tt.noLocalSlots && !tt.rerunBuildFails {
		if want := slices.Repeat([]string{"slots tier6 " + r.machine, "running tier6"}, farmAttempts); !slices.Equal(phases, want) {
			t.Errorf("phases = %q; want %q; stderr %s", phases, want, stderr.String())
		}
	}
	records, err := gateslot.ReadRunRecords(exe.runLogDir)
	if err != nil || len(records) != earlier+len(tt.wantRecords) {
		t.Fatalf("ReadRunRecords() = %+v, %v; want %d records after %d earlier ones, stderr %s", records, err, len(tt.wantRecords), earlier, stderr.String())
	}
	records = records[earlier:]
	if !tt.noFarm {
		want := farmwire.LeaseRequest{Slots: slots, Priority: 2, Worktree: r.prime, Tier: "tier6", Language: farmwire.LanguageGo, Row: "go"}
		// The second request expects the time the first attempt's record says it ran, in whole seconds rounded up.
		// The attempt runs in real time, so a loaded machine can take it past one second.
		if tt.keptOff {
			if wall := records[0].WallSec; wall <= 0 || wall > callWall {
				t.Errorf("first attempt's wall time = %v s; want it above 0 and within the call's %v s", wall, callWall)
			}
			want.ExpectedSeconds = int(math.Ceil(records[0].WallSec))
		}
		if !reflect.DeepEqual(leaser.requested, want) {
			t.Errorf("lease request = %+v; want %+v", leaser.requested, want)
		}
	}
	last := records[len(records)-1]
	if got := (tierCounts{last.Discovered, last.Passed, last.Failed, last.Skipped}); tt.wantCounts != (tierCounts{}) && got != tt.wantCounts {
		t.Errorf("last record's counts = %+v; want %+v", got, tt.wantCounts)
	}
	var gotRerun *gateslot.SkippedRerun
	if rerun := last.SkippedRerun; rerun != nil {
		gotRerun = &gateslot.SkippedRerun{Tests: rerun.Tests, Binaries: rerun.Binaries}
		if beside := rerun.Start.Before(last.End); beside != tt.besideFarm {
			t.Errorf("local run started at %v and the farm attempt ended at %v; want a start before that end %v", rerun.Start, last.End, tt.besideFarm)
		}
		// A record lists the farm skips of a passing farm attempt alone.
		wantListed := tt.wantFarmSkips.skipped
		if tt.farm.result.ExitCode != 0 {
			wantListed = 0
		}
		if len(last.FarmSkips) != wantListed {
			t.Errorf("record's farm skips = %+v; want %d", last.FarmSkips, wantListed)
		}
	}
	if !reflect.DeepEqual(gotRerun, tt.wantSkippedRerun) {
		t.Errorf("last record's SkippedRerun = %+v; want %+v", gotRerun, tt.wantSkippedRerun)
	}
	if tt.overBudget {
		if leaser.runs != 2 || leaser.ranAfterRelease {
			t.Errorf("farm runs = %d, one after the release %v; want the attempt and its budget re-run under the held lease",
				leaser.runs, leaser.ranAfterRelease)
		}
		if want := []bool{false, true}; !slices.Equal(leaser.measuredLoad, want) {
			t.Errorf("farm runs that ask for the load = %v; want the budget re-run alone, %v", leaser.measuredLoad, want)
		}
		// The tier run's record is the last; a local build for its re-run writes one before it.
		findings, notices := records[len(records)-1].BudgetFindings, records[len(records)-1].BudgetNotices
		_, greenErr := os.Stat(filepath.Join(greenDir, greenFileName))
		if recorded, want := greenErr == nil, end.code == 0 && tt.wantRerunVoid == "" && !tt.wantLoaded; recorded != want {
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
		case tt.wantLoaded:
			if len(findings) != 0 || len(notices) != 1 || notices[0].Kind != gateslot.BudgetNoticeRerunLoaded || notices[0].HostBusyShare != 0.8 {
				t.Errorf("BudgetFindings = %+v, BudgetNotices = %+v; want no finding and a notice of %s with the farm's busy share of 0.8",
					findings, notices, gateslot.BudgetNoticeRerunLoaded)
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
		wantFailed := 0
		if i == len(records)-1 {
			wantFailed = tt.wantFailed
		}
		if record.Outcome != tt.wantRecords[i] || record.Failed != wantFailed {
			t.Errorf("record %d = %+v; want outcome %s with %d failed tests", i, record, tt.wantRecords[i], wantFailed)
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
			if failure := exe.builds[exe.cfg.Build.ID()].failureLog; records[2].BlockedBy == "" || records[2].BlockedBy != failure {
				t.Errorf("record 2 = %+v; want it blocked by the build's log %q", records[2], failure)
			}
		} else if markerErr != nil || records[2].BlockedBy != "" || !records[2].Rerun {
			t.Errorf("marker error %v, record 2 = %+v; want the build to have run in %s before the rerun", markerErr, records[2], r.prime)
		}
	}
	if len(records) == 2 && !tt.keptOff && !tt.rerunBuildFails {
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

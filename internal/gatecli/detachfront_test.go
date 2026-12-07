// detachfront_test.go covers the join decision, the start, the lock and the replay of a capped call's front.
// It needs no process and no hub.

package gatecli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestJoinable(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Unix(1_700_000_000, 0)
	tree := treeRecord{Tree: "tree-one", Dirty: []string{"a.go", "b.go"}}
	running := joinState{
		lease:       now.Add(time.Minute),
		current:     tree,
		recorded:    tree,
		hasRecorded: true,
		process:     processRecord{PID: 42, Start: "start-a"},
		hasProcess:  true,
	}
	unrecorded := running
	unrecorded.recorded, unrecorded.hasRecorded = treeRecord{}, false
	live := func(pid int) bool { return pid == 42 }
	readsStart := func(start string) func(int) (string, bool) {
		return func(int) (string, bool) { return start, true }
	}

	created := time.Unix(1_600_000_000, 123)
	windowsReading := func(creationTime func(int) (time.Time, bool)) func(int) (string, bool) {
		return func(pid int) (string, bool) { return startReading("windows", pid, nil, creationTime) }
	}
	windowsRunning := running
	windowsRunning.process.Start = strconv.FormatInt(created.UnixNano(), 10)

	tests := []struct {
		name    string
		state   joinState
		live    func(int) bool
		reading func(int) (string, bool)
		want    bool
		// wantNoProbe is set when the decision must read neither liveness nor start reading.
		wantNoProbe bool
		// wantTreeChanged is whether the state reports a tree that changed since the run started.
		wantTreeChanged bool
	}{
		{name: "LiveRunnerWithTheRecordedStart", state: running, reading: readsStart("start-a"), want: true},
		{name: "ReusedPidWithAnotherStart", state: running, reading: func(int) (string, bool) { return "start-b", true }},
		{name: "StartReadingUnavailable", state: running, reading: func(int) (string, bool) { return "", false }},
		{name: "DeadPid", state: running, live: func(int) bool { return false }, reading: readsStart("start-a")},
		{name: "NoRunnerClaimedYet", state: joinState{lease: running.lease, current: tree, recorded: tree}, reading: readsStart("start-a")},
		{
			name:    "WindowsPidWithTheRecordedCreationTime",
			state:   windowsRunning,
			reading: windowsReading(func(int) (time.Time, bool) { return created, true }),
			want:    true,
		},
		{
			name:    "WindowsPidWithAnotherCreationTime",
			state:   windowsRunning,
			reading: windowsReading(func(int) (time.Time, bool) { return created.Add(time.Second), true }),
		},
		{
			name:    "WindowsCreationTimeUnreadable",
			state:   windowsRunning,
			reading: windowsReading(func(int) (time.Time, bool) { return time.Time{}, false }),
		},
		{name: "EndedRunWithoutTheMark", state: withExit(running, detachExit{Code: 7}, false), want: true, wantNoProbe: true},
		{name: "EndedRunWithTheMark", state: withExit(running, detachExit{Code: 1, Abandoned: true}, false), wantNoProbe: true},
		{name: "PassedLease", state: withLease(running, now.Add(-time.Second)), reading: readsStart("start-a")},
		{name: "LeaseEndingNow", state: withLease(running, now), reading: readsStart("start-a")},
		{name: "DeliveredRun", state: withExit(running, detachExit{}, true), wantNoProbe: true},
		{
			name: "ChangedTreeWithTheSameDirtyPaths", state: withCurrent(running, treeRecord{Tree: "tree-two", Dirty: tree.Dirty}), reading: readsStart("start-a"),
			want: true, wantTreeChanged: true,
		},
		{
			name: "ChangedDirtyPathsOnTheSameTree", state: withCurrent(running, treeRecord{Tree: tree.Tree, Dirty: []string{"a.go"}}), reading: readsStart("start-a"),
			want: true, wantTreeChanged: true,
		},
		{
			name: "EndedRunUnderChangedDirtyPaths", state: withExit(withCurrent(running, treeRecord{Tree: tree.Tree, Dirty: []string{"a.go"}}), detachExit{Code: 7}, false),
			wantNoProbe: true, wantTreeChanged: true,
		},
		{name: "RunningRunWithNoRecordedTree", state: unrecorded, reading: readsStart("start-a"), want: true},
		{name: "EndedRunWithNoRecordedTree", state: withExit(unrecorded, detachExit{Code: 7}, false), wantNoProbe: true},
		{name: "FixingRunUnderChangedDirtyPaths", state: withFixing(withCurrent(running, treeRecord{Tree: tree.Tree, Dirty: []string{"a.go"}})), reading: readsStart("start-a"), want: true},
		{
			name:        "EndedFixingRunUnderChangedDirtyPaths",
			state:       withExit(withFixing(withCurrent(running, treeRecord{Tree: tree.Tree, Dirty: []string{"a.go"}})), detachExit{Code: 7}, false),
			wantNoProbe: true, wantTreeChanged: true,
		},
		{name: "UnreadableTree", state: withCurrent(joinState{lease: running.lease, process: running.process, hasProcess: true}, treeRecord{}), reading: readsStart("start-a")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			probes := 0
			liveFn := tt.live
			if liveFn == nil {
				liveFn = live
			}
			readingFn := tt.reading
			if readingFn == nil {
				readingFn = func(int) (string, bool) { return "", false }
			}
			got := joinable(tt.state, now,
				func(pid int) bool { probes++; return liveFn(pid) },
				func(pid int) (string, bool) { probes++; return readingFn(pid) })
			if got != tt.want {
				t.Errorf("joinable() = %v; want %v", got, tt.want)
			}
			if tt.wantNoProbe && probes != 0 {
				t.Errorf("joinable() probed the runner %d times; want none", probes)
			}
			if got := tt.state.treeChanged(); got != tt.wantTreeChanged {
				t.Errorf("treeChanged() = %v; want %v", got, tt.wantTreeChanged)
			}
		})
	}
}

// withFixing returns state with its run in the fixing phase.
func withFixing(state joinState) joinState {
	state.fixing = true
	return state
}

// withExit returns state with an exit file holding exit, and delivered as given.
func withExit(state joinState, exit detachExit, delivered bool) joinState {
	state.exit, state.hasExit, state.delivered = exit, true, delivered
	return state
}

// withLease returns state with its lease ending at deadline.
func withLease(state joinState, deadline time.Time) joinState {
	state.lease = deadline
	return state
}

// withCurrent returns state with the tree identity the front sees now set to current.
func withCurrent(state joinState, current treeRecord) joinState {
	state.current = current
	return state
}

// callRecords returns the records of one finished call of the gate key over the listed tiers.
// One record per tier, each with a command and an equal share of wall; the call starts at begin.
func callRecords(key, id string, begin time.Time, wall time.Duration, tiers ...int) []gateslot.RunRecord {
	share := wall / time.Duration(len(tiers))
	var records []gateslot.RunRecord
	for i, tier := range tiers {
		start := begin.Add(time.Duration(i) * share)
		records = append(records, gateslot.RunRecord{
			GateKey: key, CallID: id, TierList: tiers, Tier: tier, Command: "run",
			WaitStart: start, Start: start, End: start.Add(share),
		})
	}
	return records
}

// mutateTier returns records after mutate changed every non-build record of the tier.
func mutateTier(records []gateslot.RunRecord, tier int, mutate func(*gateslot.RunRecord)) []gateslot.RunRecord {
	out := slices.Clone(records)
	for i := range out {
		if !out[i].Build && out[i].Tier == tier {
			mutate(&out[i])
		}
	}
	return out
}

// mutateBuild returns records after mutate changed every build record.
func mutateBuild(records []gateslot.RunRecord, mutate func(*gateslot.RunRecord)) []gateslot.RunRecord {
	out := slices.Clone(records)
	for i := range out {
		if out[i].Build {
			mutate(&out[i])
		}
	}
	return out
}

func TestLongWait(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const key = "finalize"
	begin := time.Unix(1_700_000_000, 0)
	// calls returns count full calls of wall time, the first starting offset after begin.
	// Each call starts a minute after the one before.
	calls := func(prefix string, offset time.Duration, count int, wall time.Duration) []gateslot.RunRecord {
		var records []gateslot.RunRecord
		for i := range count {
			records = append(records, callRecords(key, prefix+strconv.Itoa(i), begin.Add(offset+time.Duration(i)*time.Minute), wall, 0, 1)...)
		}
		return records
	}
	const later = time.Hour
	fast := calls("fast", 0, 3, 5*time.Second)
	// slow holds slow calls that start after the fast ones, so a slow call that counted would decide the median.
	slow := calls("slow", later, 3, time.Minute)
	slowWithBuild := slices.Clone(slow)
	for i := range 3 {
		start := begin.Add(later + time.Duration(i)*time.Minute)
		slowWithBuild = append(slowWithBuild, gateslot.RunRecord{GateKey: key, CallID: "slow" + strconv.Itoa(i), TierList: []int{0, 1}, Tier: 0, Build: true, Command: "build", Start: start, End: start.Add(time.Second)})
	}

	tests := []struct {
		name      string
		records   []gateslot.RunRecord
		maxReruns int
		want      bool
	}{
		{name: "ThreeFullCallsOutlastingTheBreakEven", records: calls("c", 0, 3, 15*time.Second), maxReruns: 10, want: true},
		{name: "ThreeFullCallsWithinALargerBreakEven", records: calls("c", 0, 3, 15*time.Second), maxReruns: 20},
		{name: "TwoFullCalls", records: calls("c", 0, 2, time.Hour), maxReruns: 10},
		{name: "NoCalls", maxReruns: 10},
		{name: "CarriedTierLeavesTheCallOut", records: slices.Concat(fast, mutateTier(slow, 0, func(r *gateslot.RunRecord) { r.Carried = true })), maxReruns: 10},
		{name: "EmptyScopeTierLeavesTheCallOut", records: slices.Concat(fast, mutateTier(slow, 1, func(r *gateslot.RunRecord) { r.Command = "" })), maxReruns: 10},
		{name: "AbandonedLastTierLeavesTheCallOut", records: slices.Concat(fast, mutateTier(slow, 1, func(r *gateslot.RunRecord) { r.Abandoned = true })), maxReruns: 10},
		{
			name:      "AbandonedBuildLeavesTheCallOut",
			records:   slices.Concat(fast, mutateBuild(slowWithBuild, func(r *gateslot.RunRecord) { r.Abandoned = true })),
			maxReruns: 10,
		},
		{name: "MissingSecondListedTierLeavesTheCallOut", records: slices.Concat(fast, slices.DeleteFunc(slices.Clone(slow), func(r gateslot.RunRecord) bool { return r.Tier == 1 })), maxReruns: 10},
		{name: "WallRunsFromTheBuildStartWhereThereIsNoWaitStart", records: buildFirstCalls(key, begin, 3, 15*time.Second), maxReruns: 14, want: true},
		{name: "FailedBuildWithBlockedTiersIsAFullCall", records: blockedCalls(key, begin, 3, 15*time.Second), maxReruns: 10, want: true},
		{
			name:      "OtherKeysAndRecordsWithoutACallIDAreIgnored",
			records:   slices.Concat(fast, relabeled(slow, "other-key", true), relabeled(slow, key, false)),
			maxReruns: 10,
		},
		{name: "OnlyTheLatestFiveCallsCount", records: slices.Concat(calls("old", 0, 6, time.Second), calls("new", time.Hour, 5, time.Minute)), maxReruns: 10, want: true},
		{
			name:      "FourCallsTakeTheAverageOfTheMiddleTwo",
			records:   slices.Concat(calls("a", 0, 2, 4*time.Second), calls("b", time.Hour, 2, 16*time.Second)),
			maxReruns: 10,
		},
		{
			name:      "CallWhoseTiersRanOnTwoHostsCountsNowhere",
			records:   slices.Concat(fast, mutateTier(slow, 0, func(r *gateslot.RunRecord) { r.Host = farmHost })),
			maxReruns: 10,
		},
		{
			name:      "LongerOfTheHostsMediansDecides",
			records:   slices.Concat(slow, onHost(calls("farm", 2*later, 5, 5*time.Second), farmHost)),
			maxReruns: 10,
			want:      true,
		},
		{
			name:      "HostWithFewerThanThreeCallsHasNoFigure",
			records:   slices.Concat(calls("local", 0, 5, 5*time.Second), onHost(calls("farm", later, 2, time.Hour), farmHost)),
			maxReruns: 10,
		},
		{
			name:      "AttemptsWithNoVerdictAreLeftOut",
			records:   slices.Concat(fast, slow, noVerdictAttempts(slow, 0)),
			maxReruns: 10,
			want:      true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := longWait(tt.records, key, time.Second, tt.maxReruns); got != tt.want {
				t.Errorf("longWait() = %v; want %v", got, tt.want)
			}
		})
	}
}

// buildFirstCalls returns count calls of wall time, each with a build record that has no wait start.
// Each call's tier record waited for its slot after the build.
func buildFirstCalls(key string, begin time.Time, count int, wall time.Duration) []gateslot.RunRecord {
	var records []gateslot.RunRecord
	for i := range count {
		start := begin.Add(time.Duration(i) * time.Minute)
		id := "build" + strconv.Itoa(i)
		records = append(records,
			gateslot.RunRecord{GateKey: key, CallID: id, TierList: []int{0}, Tier: 0, Build: true, Command: "build", Start: start, End: start.Add(2 * time.Second)},
			gateslot.RunRecord{GateKey: key, CallID: id, TierList: []int{0}, Tier: 0, Command: "run", WaitStart: start.Add(2 * time.Second), Start: start.Add(2 * time.Second), End: start.Add(wall)},
		)
	}
	return records
}

// blockedCalls returns count calls of wall time whose build failed and whose tier records carry the failed build as their blocker.
func blockedCalls(key string, begin time.Time, count int, wall time.Duration) []gateslot.RunRecord {
	var records []gateslot.RunRecord
	for i := range count {
		start := begin.Add(time.Duration(i) * time.Minute)
		id := "blocked" + strconv.Itoa(i)
		records = append(records,
			gateslot.RunRecord{GateKey: key, CallID: id, TierList: []int{0}, Tier: 0, Build: true, Command: "build", ExitCode: 1, Start: start, End: start.Add(wall)},
			gateslot.RunRecord{GateKey: key, CallID: id, TierList: []int{0}, Tier: 0, BlockedBy: "build.log", WaitStart: start, Start: start.Add(wall), End: start.Add(wall)},
		)
	}
	return records
}

// farmHost is the machine name the farm's records in the cap's tests name.
const farmHost = "septim"

// onHost returns records that name host as the machine they ran on.
func onHost(records []gateslot.RunRecord, host string) []gateslot.RunRecord {
	out := slices.Clone(records)
	for i := range out {
		out[i].Host = host
	}
	return out
}

// noVerdictAttempts returns, for each call of records, a farm attempt of tier with no verdict.
// Each starts an hour before the call's run of the tier.
func noVerdictAttempts(records []gateslot.RunRecord, tier int) []gateslot.RunRecord {
	var attempts []gateslot.RunRecord
	for _, record := range records {
		if record.Build || record.Tier != tier {
			continue
		}
		record.Outcome, record.Host = gateslot.OutcomeNoVerdict, farmHost
		record.WaitStart, record.Start = record.Start.Add(-time.Hour), record.Start.Add(-time.Hour)
		attempts = append(attempts, record)
	}
	return attempts
}

// relabeled returns records under another gate key, or with their call ids cleared when keepIDs is false.
func relabeled(records []gateslot.RunRecord, key string, keepIDs bool) []gateslot.RunRecord {
	out := slices.Clone(records)
	for i := range out {
		out[i].GateKey = key
		if !keepIDs {
			out[i].CallID = ""
		}
	}
	return out
}

func TestChooseCap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		short = time.Second
		long  = 9 * time.Second
	)
	begin := time.Unix(1_700_000_000, 0)
	callsOf := func(wall time.Duration) []gateslot.RunRecord {
		var records []gateslot.RunRecord
		for i := range 3 {
			records = append(records, callRecords("finalize", "call"+strconv.Itoa(i), begin.Add(time.Duration(i)*time.Minute), wall, 0)...)
		}
		return records
	}
	base := frontCall{cap: short, longCap: long, maxReruns: 10, gateKey: "finalize", recordsDir: "records"}

	tests := []struct {
		name      string
		call      frontCall
		records   []gateslot.RunRecord
		readErr   error
		want      time.Duration
		wantReads int
	}{
		{name: "SlowFullCallsTakeTheLongCap", call: base, records: callsOf(time.Minute), want: long, wantReads: 1},
		{name: "FastFullCallsKeepTheShortCap", call: base, records: callsOf(2 * time.Second), want: short, wantReads: 1},
		{name: "NoGateKeyKeepsTheShortCapWithoutARead", call: withoutKey(base), records: callsOf(time.Minute), want: short},
		{name: "NoBreakEvenKeepsTheShortCapWithoutARead", call: withoutReruns(base), records: callsOf(time.Minute), want: short},
		{name: "ReadErrorKeepsTheShortCap", call: base, readErr: errors.New("unreadable"), want: short, wantReads: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var reads []string
			got := chooseCap(tt.call, func(dir string) ([]gateslot.RunRecord, error) {
				reads = append(reads, dir)
				return tt.records, tt.readErr
			})
			if got != tt.want {
				t.Errorf("chooseCap() = %s; want %s", got, tt.want)
			}
			if len(reads) != tt.wantReads || (len(reads) > 0 && reads[0] != "records") {
				t.Errorf("chooseCap() read %q; want %d reads of the call's records directory", reads, tt.wantReads)
			}
		})
	}
}

// withoutKey returns call without a gate key.
func withoutKey(call frontCall) frontCall {
	call.gateKey = ""
	return call
}

// withoutReruns returns call without a break-even.
func withoutReruns(call frontCall) frontCall {
	call.maxReruns = 0
	return call
}

// failingWriter is a writer whose every write fails.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("closed pipe") }

func TestFrontReplay_DeliveredMark(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		out  io.Writer
		code int
		// treeChanged is whether the front joined a run whose tree changed since it started.
		treeChanged   bool
		wantCode      int
		wantStderr    string
		wantDelivered bool
	}{
		{"OutputCopied", io.Discard, 3, false, 3, "", true},
		{"StdoutWriterFails", failingWriter{}, 3, false, 3, "", false},
		{"RunsOwn75ExitsOneWithTheBusyLine", io.Discard, SlotBusyExit, false, 1, "gate test: the run exited 75, a test's own code here and no busy hub", true},
		{"ARunUnderAChangedTreeSaysTheResultIsForItsTree", io.Discard, 3, true, 3, "gate test: the tree changed since this run started, so this result is for the tree it started over", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			run := detachRun{dir: t.TempDir()}
			if err := os.WriteFile(run.path(stdoutFile), []byte("result\n"), 0o644); err != nil {
				t.Fatal(err)
			}

			var stderr bytes.Buffer
			f := &front{call: frontCall{verb: verbTest}, out: tt.out, stderr: &stderr, treeChanged: tt.treeChanged}
			if code := f.replay(run, detachExit{Code: tt.code}); code != tt.wantCode {
				t.Errorf("replay = %d; want %d", code, tt.wantCode)
			}
			if !strings.Contains(stderr.String(), tt.wantStderr) || (tt.wantStderr == "" && stderr.Len() != 0) {
				t.Errorf("replay stderr = %q; want %q", stderr.String(), tt.wantStderr)
			}
			_, err := os.Stat(run.path(deliveredFile))
			if delivered := err == nil; delivered != tt.wantDelivered {
				t.Errorf("delivered mark present = %v; want %v", delivered, tt.wantDelivered)
			}
		})
	}
}

func TestFrontReplay_NamesALongStdoutOnStderrInsteadOfPrintingIt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	run := detachRun{dir: t.TempDir()}
	body := strings.Repeat("=== RUN   TestA\n", replayStdoutBytes/8)
	if err := os.WriteFile(run.path(stdoutFile), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, stderr bytes.Buffer
	f := &front{out: &out, stderr: &stderr}
	if code := f.replay(run, detachExit{Code: 3}); code != 3 {
		t.Errorf("replay = %d; want the run's code 3", code)
	}
	if out.Len() != 0 {
		t.Errorf("replay printed %q to stdout; want the long stdout kept out of it", out.String())
	}
	if want := "is too long to print and stays in " + run.path(stdoutFile); !strings.Contains(stderr.String(), want) {
		t.Errorf("replay stderr = %q; want it to hold %q", stderr.String(), want)
	}
	if _, err := os.Stat(run.path(deliveredFile)); err != nil {
		t.Errorf("delivered mark: %v; want the run marked delivered", err)
	}
}

func TestCallKeyDir(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	location := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "work"}
	call := func(strand string) frontCall {
		return frontCall{
			verb: verbTest, words: []string{"--gate=card", "--card=1"}, dir: location.WorktreePath(),
			location: location, strand: strand, role: strandRole(strand),
		}
	}
	plain := detachKeyDir(location.AnchorPath(), verbTest, location.WorktreePath(), []string{"--gate=card", "--card=1"})

	if got := callKeyDir(call("lym:work:implementer")); got != plain {
		t.Errorf("callKeyDir(implementer) = %q; want %q", got, plain)
	}
	fixers := []string{"lym:work:gate-fixer", "lym:work:gate-fixer-2", "lym:work:verify-fixer"}
	seen := map[string]string{plain: "implementer"}
	for _, strand := range fixers {
		got := callKeyDir(call(strand))
		if other, dup := seen[got]; dup {
			t.Errorf("callKeyDir(%s) = %q, the key of %s", strand, got, other)
		}
		seen[got] = strand
	}

	keyDirOf := func(request testRequest) string {
		return detachKeyDir(location.AnchorPath(), verbTest, location.WorktreePath(), request.words())
	}
	if whole := keyDirOf(testRequest{gate: "finalize"}); keyDirOf(testRequest{gate: "finalize", diff: true}) == whole {
		t.Errorf("the --diff call's key directory = %q, the whole call's", whole)
	}

	roles := []struct {
		strand string
		want   string
	}{
		{"lym:work:gate-fixer", "gate-fixer"},
		{"lym:orch", "orch"},
		{"not a name", ""},
		{"", ""},
	}
	for _, tt := range roles {
		if got := strandRole(tt.strand); got != tt.want {
			t.Errorf("strandRole(%q) = %q; want %q", tt.strand, got, tt.want)
		}
	}
}

func TestTestRequestWords_MainPackages(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		request testRequest
		want    []string
	}{
		{"Set", testRequest{cards: []string{"1"}, mainPackages: true}, []string{"--card=1", "--main-packages"}},
		{"Unset", testRequest{cards: []string{"1"}}, []string{"--card=1"}},
		{"TargetsOnly", testRequest{targets: []string{"./pkg"}}, []string{"./pkg"}},
		{"Copies", testRequest{gate: "live", targets: []string{"./pkg"}, copies: 2}, []string{"--gate=live", "--copies=2", "./pkg"}},
		{"CopiesUnset", testRequest{gate: "live", targets: []string{"./pkg"}}, []string{"--gate=live", "./pkg"}},
		{"Diff", testRequest{gate: "finalize", diff: true}, []string{"--gate=finalize", "--diff"}},
		{"Tier0Base", testRequest{gate: "finalize", tier0Base: "abc"}, []string{"--gate=finalize", "--tier0-base=abc"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.request.words(); !slices.Equal(got, tt.want) {
				t.Errorf("words() = %q; want %q", got, tt.want)
			}
		})
	}
}

func TestWriteNewRun_RecordsTheCallersRole(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, tt := range []struct {
		strand string
		want   string
	}{
		{"lym:work:gate-fixer-2", "gate-fixer-2"},
		{"lym:work:implementer", "implementer"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			t.Parallel()
			front := &front{
				call:     frontCall{verb: verbTest, words: []string{"--gate=card", "--card=1"}, cwd: "/work", strand: tt.strand, role: strandRole(tt.strand)},
				keyDir:   t.TempDir(),
				deadline: time.Now().Add(time.Minute),
			}

			run, err := front.writeNewRun(treeRecord{})
			if err != nil {
				t.Fatalf("writeNewRun() error = %v; want none", err)
			}

			request, found := readRunFile[detachRequest](run.path(requestFile))
			if !found || request.Role != tt.want {
				t.Errorf("request role = %q (found %v); want %q", request.Role, found, tt.want)
			}
		})
	}
}

// newFrontOver returns a front of a call outside every hub over a fresh key directory.
// Its deadline is a minute away, its polls a millisecond apart, and its stdout and stderr are the returned buffers.
func newFrontOver(t *testing.T, seams detachSeams) (f *front, stdout, stderr *bytes.Buffer) {
	t.Helper()

	seams.pollPeriod, seams.grace = time.Millisecond, time.Minute
	stdout, stderr = &bytes.Buffer{}, &bytes.Buffer{}
	now := time.Now()
	return &front{
		call:   frontCall{verb: verbTest, words: []string{"./pkg"}, cwd: "/work", location: &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "work"}},
		seams:  seams,
		out:    stdout,
		stderr: stderr,
		keyDir: t.TempDir(), start: now, deadline: now.Add(time.Minute),
	}, stdout, stderr
}

func TestFrontStartRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// deadPID is a pid no process holds.
	const deadPID = 2_000_000_000
	tests := []struct {
		name       string
		claimBound time.Duration
		// launch is the launcher's body; it may claim the run as a runner would.
		launch func(spawn runnerSpawn) (int, error)
		// wantDone is whether startRun ends the front, which then answers wantCode.
		wantDone bool
		// wantFrontClaimed is whether the front claimed the run itself because its runner never did.
		wantFrontClaimed bool
		wantStderr       string
	}{
		{
			name: "ALaunchThatFailsEndsTheCallAtOnceInsideTheClaimBound", claimBound: time.Hour,
			launch:   func(runnerSpawn) (int, error) { return 0, errors.New("the launch failed") },
			wantDone: true, wantFrontClaimed: true, wantStderr: "the launch failed",
		},
		{
			name: "ARunnerThatEndedWithoutClaimingEndsTheCallWithItsLog", claimBound: time.Hour,
			launch: func(spawn runnerSpawn) (int, error) {
				return deadPID, os.WriteFile(filepath.Join(spawn.runDir, runnerLogFile), []byte("the runner crashed\n"), 0o644)
			},
			wantDone: true, wantFrontClaimed: true, wantStderr: "the runner crashed",
		},
		{
			name: "ALiveRunnerThatDoesNotClaimWithinTheBoundEndsTheCall", claimBound: 0,
			launch:   func(runnerSpawn) (int, error) { return os.Getpid(), nil },
			wantDone: true, wantFrontClaimed: true,
		},
		{
			name: "ARunnerThatClaimsTheRunIsWaitedFor", claimBound: time.Hour,
			launch: func(spawn runnerSpawn) (int, error) {
				go func() { _ = detachRun{dir: spawn.runDir}.claim(os.Getpid(), "runner-start") }()
				return os.Getpid(), nil
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f, stdout, stderr := newFrontOver(t, detachSeams{claimBound: tt.claimBound, launch: tt.launch})

			run, code, done := f.startRun(context.Background(), treeRecord{})
			if done != tt.wantDone {
				t.Fatalf("startRun done = %v; want %v", done, tt.wantDone)
			}
			current, found := f.currentRun()
			if !found {
				t.Fatal("the key directory names no current run; want the run startRun made")
			}
			process, claimed := current.readProcessRecord()
			if !claimed {
				t.Fatal("the run holds no process file; want a claim")
			}
			if frontClaimed := process.PID == os.Getpid() && process.Start != "runner-start"; frontClaimed != tt.wantFrontClaimed {
				t.Errorf("process file = %+v; want a claim by the front = %v", process, tt.wantFrontClaimed)
			}
			if !done {
				if code != 0 || !current.leaseHolds(time.Now()) || run.dir != current.dir {
					t.Errorf("startRun = (%q, %d); want the claimed run %q, code 0 and a lease that holds", run.dir, code, current.dir)
				}
				return
			}
			if code != 1 || current.leaseHolds(time.Now()) {
				t.Errorf("startRun code = %d, lease holds = %v; want 1 and a lease that passed", code, current.leaseHolds(time.Now()))
			}
			for _, want := range []string{"did not start", "--wait", "run the same command again"} {
				if !strings.Contains(stdout.String(), want) {
					t.Errorf("stdout = %q; want it to hold %q", stdout.String(), want)
				}
			}
			if !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("stderr = %q; want it to hold %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}

func TestFrontLockKey(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// heldByAnother is whether another holder has the key directory's lock.
		heldByAnother bool
		wantDone      bool
	}{
		{"AFreeLockIsTaken", false, false},
		{"ALockHeldPastTheMarginAnswersGoingInThePhaseStartingAndCreatesNoRun", true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// The margin outlasts the deadline, so a held lock is answered on the first attempt.
			f, stdout, _ := newFrontOver(t, detachSeams{lockMargin: time.Hour})
			if tt.heldByAnother {
				other, err := lock.AcquireWriteLock(filepath.Join(f.keyDir, keyLockFile))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = other.Release() })
			}

			held, code, done := f.lockKey(context.Background())

			if done != tt.wantDone {
				t.Fatalf("lockKey done = %v; want %v", done, tt.wantDone)
			}
			if !done {
				if err := held.Release(); err != nil {
					t.Error(err)
				}
				return
			}
			var answer struct {
				Done  *bool  `json:"done"`
				Phase string `json:"phase"`
			}
			if err := json.Unmarshal(stdout.Bytes(), &answer); err != nil || answer.Done == nil || *answer.Done || answer.Phase != "starting" {
				t.Errorf("stdout = %q (%v); want a going answer in the phase starting", stdout.String(), err)
			}
			if code != SlotBusyExit {
				t.Errorf("lockKey code = %d; want %d", code, SlotBusyExit)
			}
			entries, err := os.ReadDir(f.keyDir)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if entry.Name() != keyLockFile {
					t.Errorf("key directory holds %s; want only the lock, since the call made no run", entry.Name())
				}
			}
		})
	}
}

func TestAnswerRunGoing_Envelope(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name        string
		phase       runPhase
		treeChanged bool
		want        map[string]any
	}{
		{"APhaseWithATier", runPhase{State: phaseRunning, Tier: "tier0"}, false, map[string]any{"ok": true, "done": false, "phase": "running tier0"}},
		{
			"AFarmWaitNamesTheFarm", runPhase{State: phaseSlots, Tier: "tier0", Farm: "septim"}, false,
			map[string]any{"ok": true, "done": false, "phase": "slots tier0", "slot_free": false, "farm": "septim"},
		},
		{
			"ARunUnderAChangedTreeSaysSo", runPhase{State: phaseRunning, Tier: "tier0"}, true,
			map[string]any{"ok": true, "done": false, "phase": "running tier0", "tree_changed": true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			if code := answerRunGoing(&out, verbTest, nil, tt.phase, tt.treeChanged, time.Second); code != SlotBusyExit {
				t.Errorf("answerRunGoing = %d; want %d", code, SlotBusyExit)
			}
			var got map[string]any
			if err := json.Unmarshal(out.Bytes(), &got); err != nil {
				t.Fatalf("stdout %q is not a JSON envelope: %v", out.String(), err)
			}
			if message, _ := got["message"].(string); !strings.Contains(message, "run the same command again") {
				t.Errorf("message = %q; want the re-run advice", message)
			}
			delete(got, "message")
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("answer = %v; want %v", got, tt.want)
			}
		})
	}
}

func TestFrontPruneOldRuns(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	keyDir := t.TempDir()
	old := time.Now().Add(-detachRunMaxAge - time.Hour)
	makeRun := func(name string, modTime time.Time) detachRun {
		run := detachRun{dir: filepath.Join(keyDir, name)}
		if err := os.Mkdir(run.dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(run.dir, modTime, modTime); err != nil {
			t.Fatal(err)
		}
		return run
	}
	current := makeRun("current", old)
	makeRun("stale", old)
	makeRun("recent", time.Now())
	liveRunner := makeRun("live", old)
	start, ok := processReading(os.Getpid())
	if !ok {
		t.Fatal("cannot read this process's start")
	}
	if err := liveRunner.claim(os.Getpid(), start); err != nil {
		t.Fatal(err)
	}
	// claim added a file, which moved the directory's modification time.
	if err := os.Chtimes(liveRunner.dir, old, old); err != nil {
		t.Fatal(err)
	}

	(&front{keyDir: keyDir}).pruneOldRuns(current)

	for name, wantKept := range map[string]bool{"current": true, "stale": false, "recent": true, "live": true} {
		_, err := os.Stat(filepath.Join(keyDir, name))
		if kept := err == nil; kept != wantKept {
			t.Errorf("run %q kept = %v; want %v", name, kept, wantKept)
		}
	}
}

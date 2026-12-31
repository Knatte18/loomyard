// runlog_test.go covers the run record and log a tier run leaves behind.
// It also covers the summary line as read back from a log.

package gateslot

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmwire"
)

func TestWriteRunRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)

	t.Run("RecordAndLogWrittenBesideEachOther", func(t *testing.T) {
		t.Parallel()

		dir := RunLogDir(t.TempDir())
		want := RunRecord{
			Worktree: "/hub/slug", Slug: "slug", TierList: []int{0, 1}, GateKey: "finalize", Tier: 1,
			Command: "go test ./...", RunDir: "/hub/slug/internal/x", ScopeForm: "--all", Slots: 2,
			WaitStart: now.Add(-time.Minute), SlotsHeld: now.Add(-40 * time.Second), Start: now.Add(-30 * time.Second), End: now, WallSec: 30,
			ExitCode: 1, TimedOut: false, Outcome: "failed", GuardStep: true, Carried: true,
			Discovered: 9, Passed: 7, Failed: 1, Skipped: 1,
			Launches:     []PackageLaunch{{Package: "example.com/p", LaunchSeconds: 0.25, ElapsedSeconds: 1.5}},
			PackagePeaks: []PackagePeak{{Package: "example.com/p", PeakMB: 700}},
			MissingPeaks: []MissingPeaks{{Reason: "ended too soon", Packages: []string{"example.com/q"}}},
			Failures:     []TestFailure{{Package: "example.com/p", Test: "TestA/sub", FirstLine: "a_test.go:12: got 1; want 2"}, {Package: "example.com/q", Test: "TestB"}},
			CallID:       "1700000000000000000-4242", Abandoned: true,
			Host: "septim", TransferSec: 1.5,
			BudgetFindings: []BudgetFinding{{
				Package: "example.com/p", BudgetSec: 60, FirstSeconds: 75, FirstHost: "septim", RerunSeconds: 70, RerunHost: "neve",
				SlowestTests: []TestTime{{Test: "TestSlow", Seconds: 68}},
			}},
			BudgetNotices: []BudgetNotice{{Package: "example.com/q", Kind: BudgetNoticeDroppable, Seconds: 5, Host: "septim", BudgetSec: 300, Exempt: true}},
			BudgetRerun:   []PackageLaunch{{Package: "example.com/p", LaunchSeconds: 0.2, ElapsedSeconds: 70}},
		}
		path, err := WriteRunRecord(dir, want, []byte("FAIL\n"), now)
		if err != nil {
			t.Fatalf("WriteRunRecord() error = %v", err)
		}
		if filepath.Dir(path) != dir || !strings.HasSuffix(path, ".json") || !strings.Contains(filepath.Base(path), "-tier1-") {
			t.Errorf("WriteRunRecord() path = %q; want a .json named for tier1 in %q", path, dir)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read record: %v", err)
		}
		var got RunRecord
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatalf("decode record: %v", err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("record read back = %+v; want %+v", got, want)
		}
		read, err := ReadRunRecords(dir)
		if err != nil || !reflect.DeepEqual(read, []RunRecord{want}) {
			t.Errorf("ReadRunRecords() = %+v, %v; want the written record, call id and abandoned mark included", read, err)
		}
		for since, want := range map[time.Time]int{now: 1, now.Add(time.Second): 0} {
			if read, err := ReadRunRecordsSince(dir, since); err != nil || len(read) != want {
				t.Errorf("ReadRunRecordsSince(%v) = %d records, %v; want %d of the one written at %v", since, len(read), err, want, now)
			}
		}
		logData, err := os.ReadFile(strings.TrimSuffix(path, ".json") + ".log")
		if err != nil {
			t.Fatalf("read log: %v", err)
		}
		if string(logData) != "FAIL\n" {
			t.Errorf("log = %q; want %q", logData, "FAIL\n")
		}

		var reader RunRecordReader
		if read, err := reader.ReadSince(dir, now); err != nil || !reflect.DeepEqual(read, []RunRecord{want}) {
			t.Errorf("first ReadSince() = %+v, %v; want the written record", read, err)
		}
		// A file that no longer decodes shows whether the reader opens it again.
		if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
			t.Fatal(err)
		}
		later := RunRecord{Tier: 2, Outcome: "passed"}
		if _, err := WriteRunRecord(dir, later, nil, now.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if read, err := reader.ReadSince(dir, now); err != nil || !reflect.DeepEqual(read, []RunRecord{want, later}) {
			t.Errorf("second ReadSince() = %+v, %v; want the first record as decoded before and the later one", read, err)
		}
		if read, err := reader.ReadSince(dir, now.Add(time.Second)); err != nil || !reflect.DeepEqual(read, []RunRecord{later}) {
			t.Errorf("ReadSince() from a second later = %+v, %v; want the later record alone", read, err)
		}
	})

	for _, tc := range []struct {
		name     string
		record   RunRecord
		wantStem string
	}{
		{"BuildRecordIsNamedForTheBuild", RunRecord{Tier: 1, Build: true, ScopeForm: "build", ExitCode: 1, Outcome: "failed"}, "-build-"},
		{"BlockedTierRecordKeepsTheFailedBuildLog", RunRecord{Tier: 2, BlockedBy: "/runs/b.log", Outcome: "failed"}, "-tier2-"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			path, err := WriteRunRecord(RunLogDir(t.TempDir()), tc.record, []byte("x\n"), now)
			if err != nil {
				t.Fatalf("WriteRunRecord() error = %v", err)
			}
			if !strings.Contains(filepath.Base(path), tc.wantStem) {
				t.Errorf("WriteRunRecord() path = %q; want the stem %q", path, tc.wantStem)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read record: %v", err)
			}
			var got RunRecord
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatalf("decode record: %v", err)
			}
			if !reflect.DeepEqual(got, tc.record) {
				t.Errorf("record read back = %+v; want %+v", got, tc.record)
			}
		})
	}

	t.Run("RecordWithoutLaunchesOrFailuresReadsWithNone", func(t *testing.T) {
		t.Parallel()

		var got RunRecord
		if err := json.Unmarshal([]byte(`{"tier":0,"outcome":"passed","discovered":3}`), &got); err != nil {
			t.Fatalf("decode record: %v", err)
		}
		if got.Launches != nil || got.Failures != nil || got.Discovered != 3 || got.CallID != "" || got.Abandoned {
			t.Errorf("record read back = %+v; want no launches, no failures, no call id, no abandoned mark and the other fields kept", got)
		}
		data, err := json.Marshal(RunRecord{})
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"launches", "failures", "host", "transfer_seconds"} {
			if strings.Contains(string(data), key) {
				t.Errorf("record without %s encodes as %s; want the key omitted", key, data)
			}
		}
		if host := got.HostOr("neve"); host != "neve" {
			t.Errorf("HostOr(neve) of a record naming no host = %q; want %q", host, "neve")
		}
	})

	t.Run("PrunesRecordsPastTwoWeeksAndLogsPastThreeDays", func(t *testing.T) {
		t.Parallel()

		dir := RunLogDir(t.TempDir())
		day := 24 * time.Hour
		files := map[string]time.Duration{
			"old.json": 15 * day, "recent.json": 13 * day,
			"old.log": 4 * day, "recent.log": 2 * day,
		}
		seedRunLog(t, dir, now, files, 1)
		if _, err := WriteRunRecord(dir, RunRecord{Tier: 0}, nil, now); err != nil {
			t.Fatalf("WriteRunRecord() error = %v", err)
		}
		for name := range files {
			_, err := os.Stat(filepath.Join(dir, name))
			wantGone := strings.HasPrefix(name, "old.")
			if gone := os.IsNotExist(err); gone != wantGone {
				t.Errorf("%s removed = %v; want %v", name, gone, wantGone)
			}
		}
	})

	t.Run("SummaryLineRoundTripsThroughFailedTier", func(t *testing.T) {
		t.Parallel()

		testFailedTier(t)
	})
}

// seedRunLog writes each named file in dir with size bytes, last modified its age before now.
func seedRunLog(t *testing.T, dir string, now time.Time, files map[string]time.Duration, size int) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, age := range files {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(strings.Repeat("x", size)), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSweepRunLog(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	// The cap holds exactly the two newest 10-byte logs.
	bounds := runLogBounds{recordMaxAge: 10 * time.Hour, outputMaxAge: 5 * time.Hour, outputMaxBytes: 20}
	files := map[string]time.Duration{
		"newest.log": time.Hour, "middle.log": 2 * time.Hour, "oldest.log": 3 * time.Hour,
		"aged.log": 6 * time.Hour, "aged.json": 11 * time.Hour, "young.json": 9 * time.Hour,
		"notes.txt": 20 * time.Hour,
	}
	wantRemoved := []string{"aged.json", "aged.log", "oldest.log"}

	for _, apply := range []bool{false, true} {
		dir := t.TempDir()
		seedRunLog(t, dir, now, files, 10)
		removed, err := sweepRunLog(dir, bounds, now, apply)
		var names []string
		for _, path := range removed {
			names = append(names, filepath.Base(path))
		}
		if err != nil || !reflect.DeepEqual(names, wantRemoved) {
			t.Errorf("sweepRunLog(apply %v) = %v, %v; want %v, nil", apply, names, err, wantRemoved)
		}
		for name := range files {
			_, statErr := os.Stat(filepath.Join(dir, name))
			wantGone := apply && slices.Contains(wantRemoved, name)
			if gone := os.IsNotExist(statErr); gone != wantGone {
				t.Errorf("apply %v: %s removed = %v; want %v", apply, name, gone, wantGone)
			}
		}
	}

	if removed, err := SweepRunLog(filepath.Join(t.TempDir(), "absent"), now, true); err != nil || len(removed) != 0 {
		t.Errorf("SweepRunLog(absent dir) = %v, %v; want nothing and no error", removed, err)
	}

	notADir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notADir, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if removed, err := SweepRunLog(notADir, now, true); err == nil || len(removed) != 0 {
		t.Errorf("SweepRunLog(a file) = %v, %v; want nothing and the listing error", removed, err)
	}

	t.Run("AnApplyLeavesOutAFileItCouldNotRemove", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("a read-only directory does not block writes on Windows or for root")
		}

		readOnly := t.TempDir()
		seedRunLog(t, readOnly, now, map[string]time.Duration{"aged.log": 6 * time.Hour}, 10)
		permkit.Chmod(t, readOnly, 0o555)
		kept := filepath.Join(readOnly, "aged.log")
		if removed, err := sweepRunLog(readOnly, bounds, now, true); err == nil || slices.Contains(removed, kept) {
			t.Errorf("sweepRunLog(read-only dir) = %v, %v; want an error and the file left out", removed, err)
		}
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("the log of the read-only directory is gone: %v", err)
		}
	})
}

// testFailedTier checks which failing tier or build is read from a log of summary lines.
func testFailedTier(t *testing.T) {
	t.Helper()

	line := func(tier, exit int) string {
		return TierSummaryLine(RunRecord{Tier: tier, ScopeForm: "--base main", Discovered: 4, Passed: 4, WallSec: 1.5, ExitCode: exit}, "/runs/x.log")
	}
	build := func(tier, exit int) string {
		return BuildSummaryLine(RunRecord{Tier: tier, Build: true, ScopeForm: "build", WallSec: 2.5, ExitCode: exit}, "/runs/b.log")
	}
	carried := func(tier int) string {
		return TierSummaryLine(RunRecord{Tier: tier, ScopeForm: "all", Carried: true}, "/runs/y.log")
	}
	tests := []struct {
		name      string
		log       string
		wantTier  int
		wantBuild bool
		wantOK    bool
	}{
		{"failing line after a passing one", line(0, 0) + "\n" + line(2, 1) + "\n", 2, false, true},
		{"first of two failing lines", line(0, 3) + "\n" + line(6, 1) + "\n", 0, false, true},
		{"failing line followed by a passing one", line(1, 2) + "\n" + line(2, 0) + "\n", 1, false, true},
		{"a carried line beside a failing one is read as exit 0", carried(0) + "\n" + line(1, 3) + "\n" + carried(2) + "\n", 1, false, true},
		{"a carried line alone is no failure", carried(0) + "\n", 0, false, false},
		{"no failing summary line", line(0, 0) + "\nok example.com/x\n", 0, false, false},
		{"no summary line", "FAIL\n", 0, false, false},
		{"a failing build line first", build(1, 1) + "\n", 1, true, true},
		{"a passing build line then a failing tier line", build(0, 0) + "\n" + line(2, 1) + "\n", 2, false, true},
		{"a failing build line after a failing tier line", line(1, 1) + "\n" + build(2, 1) + "\n", 1, false, true},
		{"a failing line with no wait field", "gate test: tier1 diff discovered 3 passed 2 failed 1 skipped 0 wall 1.5s exit 1 log x\n", 1, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tier, isBuild, ok := FailedTier(tt.log)
			if tier != tt.wantTier || isBuild != tt.wantBuild || ok != tt.wantOK {
				t.Errorf("FailedTier() = %d, %v, %v; want %d, %v, %v", tier, isBuild, ok, tt.wantTier, tt.wantBuild, tt.wantOK)
			}
		})
	}
}

func TestTierDiscovered(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	line := func(tier, discovered, exit int) string {
		return TierSummaryLine(RunRecord{Tier: tier, ScopeForm: "--base main", Discovered: discovered, WallSec: 1.5, ExitCode: exit}, "/runs/x.log")
	}
	build := BuildSummaryLine(RunRecord{Tier: 0, Build: true, ScopeForm: "build", WallSec: 2.5}, "/runs/b.log")
	tests := []struct {
		name      string
		log       string
		want      int
		wantFound bool
	}{
		{"one tier line", line(0, 4, 0) + "\n", 4, true},
		{"a tier line that discovered none is found", line(0, 0, 0) + "\n", 0, true},
		{"tier lines add up", line(0, 2, 0) + "\n" + line(1, 3, 1) + "\n", 5, true},
		{"a line with no wait field is read", "gate test: tier1 diff discovered 3 passed 2 failed 1 skipped 0 wall 1.5s exit 1 log x\n", 3, true},
		{"a build line and other text are no tier line", build + "\nPassed!\n", 0, false},
		{"no summary line", "FAIL\n", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, found := TierDiscovered(tt.log)
			if got != tt.want || found != tt.wantFound {
				t.Errorf("TierDiscovered() = %d, %v; want %d, %v", got, found, tt.want, tt.wantFound)
			}
		})
	}
}

func TestTierSummaryLine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	start := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		record RunRecord
		want   string
	}{
		{
			"WaitAndWallApart",
			RunRecord{Tier: 1, ScopeForm: "diff", Discovered: 3, Passed: 2, Failed: 1, WaitStart: start.Add(-300 * time.Second), Start: start, WallSec: 12.5, ExitCode: 1},
			"gate test: tier1 diff host local wait 300.0s discovered 3 passed 2 failed 1 skipped 0 wall 12.5s exit 1 log /runs/x.log",
		},
		{
			"WaitEndsWhereTheSlotsWereHeld",
			RunRecord{Tier: 1, ScopeForm: "diff", WaitStart: start.Add(-300 * time.Second), SlotsHeld: start.Add(-100 * time.Second), Start: start},
			"gate test: tier1 diff host local wait 200.0s discovered 0 passed 0 failed 0 skipped 0 wall 0.0s exit 0 log /runs/x.log",
		},
		{
			"AFarmRunNamesTheFarmMachine",
			RunRecord{Tier: 1, ScopeForm: "diff", Host: "septim", Discovered: 2, Passed: 1, Skipped: 1, Start: start, WallSec: 3},
			"gate test: tier1 diff host farm:septim wait 0.0s discovered 2 passed 1 failed 0 skipped 1 wall 3.0s exit 0 log /runs/x.log",
		},
		{
			"ARunPlacedUnderAThrottleSaysSo",
			RunRecord{Tier: 2, ScopeForm: "all", Host: "septim", Start: start, Placement: &PlacementRecord{Machine: "farm", ThrottledUntil: &start}},
			"gate test: tier2 all host farm:septim farm-throttled wait 0.0s discovered 0 passed 0 failed 0 skipped 0 wall 0.0s exit 0 log /runs/x.log",
		},
		{
			"ARunThatHadTheFarmAloneNamesItsThreads",
			RunRecord{Tier: 2, ScopeForm: "all", Host: "septim", Start: start, FarmAlone: true, FarmCPUs: farmwire.CPUs{Allowed: 24, Online: 32}},
			"gate test: tier2 all host farm:septim farm-alone threads 24 wait 0.0s discovered 0 passed 0 failed 0 skipped 0 wall 0.0s exit 0 log /runs/x.log",
		},
		{
			"AnUncountedRunSaysNoTestsWereCounted",
			RunRecord{Tier: 0, ScopeForm: "all", Uncounted: true, Start: start},
			"gate test: tier0 all host local no tests counted wait 0.0s discovered 0 passed 0 failed 0 skipped 0 wall 0.0s exit 0 log /runs/x.log",
		},
		{
			"NoWaitStartWaitedNone",
			RunRecord{Tier: 0, ScopeForm: "all", Carried: true, Start: start},
			"gate test: tier0 all carried wait 0.0s discovered 0 passed 0 failed 0 skipped 0 wall 0.0s exit 0 log /runs/x.log",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := TierSummaryLine(tt.record, "/runs/x.log"); got != tt.want {
				t.Errorf("TierSummaryLine() = %q; want %q", got, tt.want)
			}
		})
	}
}

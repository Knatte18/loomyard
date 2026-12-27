// sessionledger_test.go tests what a status line call records in the session ledger and the account's sample log.

package claudeengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// ledgerRig is an engine on the registered accounts 1 and 2 whose clock the test moves.
type ledgerRig struct {
	engine *Claude
	clock  time.Time
	reset  int64
}

// newLedgerRig returns a rig whose clock starts at start, told the task worktree t of a hub.
func newLedgerRig(t *testing.T, start time.Time) *ledgerRig {
	t.Helper()
	rig := &ledgerRig{clock: start, reset: start.Add(3 * time.Hour).Unix()}
	rig.engine, _ = verbsEngine(t, "", shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask}, start, registeredOneTwo...)
	rig.engine.now = func() time.Time { return rig.clock }
	return rig
}

// payload returns a status line payload whose five-hour window is percentage used, naming transcript when it is set.
func (rig *ledgerRig) payload(percentage float64, transcript string) []byte {
	return fmt.Appendf(nil, `{"transcript_path":%q,"rate_limits":{"five_hour":{"used_percentage":%g,"resets_at":%d}}}`, transcript, percentage, rig.reset)
}

// record records call and fails the test on an error.
func (rig *ledgerRig) record(t *testing.T, call shuttleengine.StatusLineCall) {
	t.Helper()
	if _, err := rig.engine.RecordStatusLine(call); err != nil {
		t.Fatalf("RecordStatusLine(%+v) error: %v", call, err)
	}
}

// ledger reads the session ledger, reporting whether it exists.
func (rig *ledgerRig) ledger(t *testing.T) (sessionLedger, bool) {
	t.Helper()
	ledger, found, err := readJSONFile[sessionLedger](ledgerPath(machineDirOf(t, rig.engine)))
	if err != nil {
		t.Fatalf("read the session ledger: %v", err)
	}
	return ledger, found
}

// samples reads the sample log of account id, reporting whether it exists.
func (rig *ledgerRig) samples(t *testing.T, id string) ([]usageSample, bool) {
	t.Helper()
	log, found, err := readJSONFile[sampleLog](samplePath(machineDirOf(t, rig.engine), id))
	if err != nil {
		t.Fatalf("read the sample log of account %s: %v", id, err)
	}
	return log.Samples, found
}

// readJSONFile decodes the JSON record at path, reporting whether the file exists.
func readJSONFile[T any](path string) (T, bool, error) {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		var zero T
		return zero, false, nil
	}
	record, err := readCacheRecord[T](path)
	return record, err == nil, err
}

// touch writes the file at path and sets its modification time to at.
func touch(t *testing.T, path string, at time.Time) {
	t.Helper()
	writeClaudeLayer(t, path, "{}\n")
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatalf("set the modification time of %s: %v", path, err)
	}
}

func TestClaude_RecordStatusLineStampsTheLedger(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	start := time.Unix(4_000_000, 0)

	t.Run("ALaunchCallStampsTheLedgerAndSamplesOnlyOnAChangeOrAfterTheSpacing", func(t *testing.T) {
		t.Parallel()

		rig := newLedgerRig(t, start)
		stamp := filepath.Join(t.TempDir(), shuttleengine.ActivityStampFileName)
		stampedAt := start.Add(-time.Minute)
		touch(t, stamp, stampedAt)
		call := shuttleengine.StatusLineCall{Account: "1", Launch: "L1", Kind: "Darn-Write", Model: "opus", Activity: stamp, Hub: "/hubs/a"}
		steps := []struct {
			after       time.Duration
			percentage  float64
			wantSamples int
		}{
			{0, 10, 1},
			{30 * time.Second, 10, 1},
			{10 * time.Second, 12, 2},
			{30 * time.Second, 12, 2},
			{31 * time.Second, 12, 3},
		}
		for i, step := range steps {
			rig.clock = rig.clock.Add(step.after)
			call.Input = rig.payload(step.percentage, "")
			rig.record(t, call)
			if samples, _ := rig.samples(t, "1"); len(samples) != step.wantSamples {
				t.Errorf("step %d: %d samples; want %d", i, len(samples), step.wantSamples)
			}
		}
		ledger, _ := rig.ledger(t)
		wantEntry := ledgerEntry{Account: "1", Hub: "/hubs/a", Kind: "Darn-Write", Model: "opus", LastActivity: stampedAt}
		if got := ledger.Launches["L1"]; len(ledger.Launches) != 1 || !got.LastActivity.Equal(stampedAt) || got.Account != wantEntry.Account ||
			got.Hub != wantEntry.Hub || got.Kind != wantEntry.Kind || got.Model != wantEntry.Model {
			t.Errorf("ledger = %+v; want L1 alone as %+v", ledger.Launches, wantEntry)
		}
		samples, _ := rig.samples(t, "1")
		wantFirst := usageSample{
			At:      start,
			Windows: map[string]sampleWindow{"five_hour": {UsedPercentage: 10, ResetsAt: rig.reset}},
			Active:  []activeLaunch{{Kind: "Darn-Write", Model: "opus"}},
		}
		if len(samples) == 0 || !samples[0].At.Equal(wantFirst.At) || !reflect.DeepEqual(samples[0].Windows, wantFirst.Windows) || !reflect.DeepEqual(samples[0].Active, wantFirst.Active) {
			t.Errorf("first sample = %+v; want %+v", samples, wantFirst)
		}
		cachePath := filepath.Join(machineDirOf(t, rig.engine), "statusline", "L1")
		wantCache := fmt.Sprintf("%d\nAccount A [1]: [5h: 12%%]\n", rig.clock.Add(30*time.Second).Unix())
		if cache, err := os.ReadFile(cachePath); err != nil || string(cache) != wantCache {
			t.Errorf("status line cache = %q, %v; want %q, the last line standing half a minute", cache, err, wantCache)
		}
	})

	t.Run("AReservationHoldsUntilItsLaunchsFirstStamp", func(t *testing.T) {
		t.Parallel()

		rig := newLedgerRig(t, start)
		want := reservation{Account: "1", Kind: "Darn-Write", Model: "opus", At: start}
		if err := updateCacheRecord(ledgerPath(machineDirOf(t, rig.engine)), func(ledger sessionLedger) (sessionLedger, error) {
			ledger.Reservations = map[string]reservation{"L1": want}
			return ledger, nil
		}); err != nil {
			t.Fatalf("seed the reservation: %v", err)
		}

		rig.record(t, shuttleengine.StatusLineCall{Account: "1", Launch: "L1", Kind: "Darn-Write", Model: "opus", Input: rig.payload(10, "")})
		if ledger, _ := rig.ledger(t); len(ledger.Reservations) != 1 {
			t.Errorf("reservations after a stamp with no activity = %+v; want L1 alone, still held", ledger.Reservations)
		}

		stamp := filepath.Join(t.TempDir(), shuttleengine.ActivityStampFileName)
		touch(t, stamp, start)
		rig.record(t, shuttleengine.StatusLineCall{Account: "1", Launch: "L1", Kind: "Darn-Write", Model: "opus", Activity: stamp, Input: rig.payload(10, "")})
		if ledger, _ := rig.ledger(t); len(ledger.Reservations) != 0 {
			t.Errorf("reservations after the first stamp with activity = %+v; want none", ledger.Reservations)
		}
	})

	t.Run("ACallOlderThanTheLogsLastSampleAppendsNothing", func(t *testing.T) {
		t.Parallel()

		rig := newLedgerRig(t, start)
		dir := machineDirOf(t, rig.engine)
		newer := usageSample{At: start.Add(time.Hour), Windows: map[string]sampleWindow{"five_hour": {UsedPercentage: 50, ResetsAt: rig.reset}}}
		if err := updateCacheRecord(samplePath(dir, "1"), func(sampleLog) (sampleLog, error) {
			return sampleLog{Samples: []usageSample{newer}}, nil
		}); err != nil {
			t.Fatalf("seed the sample log: %v", err)
		}

		rig.record(t, shuttleengine.StatusLineCall{Account: "1", Launch: "L1", Kind: "orch", Model: "opus", Input: rig.payload(12, "")})

		if samples, _ := rig.samples(t, "1"); len(samples) != 1 || !samples[0].At.Equal(newer.At) {
			t.Errorf("samples = %+v; want the newer sample alone, with the older call's sample left out", samples)
		}
	})

	t.Run("ACallOutsideAnyHubRecordsMachineWideAndStampsItsLaunchWithNoHub", func(t *testing.T) {
		t.Parallel()

		engine := New()
		engine.home, engine.stateDir = t.TempDir(), t.TempDir()
		engine.now = func() time.Time { return start }
		registerNumbers(t, engine, 1)
		transcript := filepath.Join(t.TempDir(), "session.jsonl")
		touch(t, transcript, start.Add(-time.Minute))
		rig := &ledgerRig{engine: engine, clock: start, reset: start.Add(time.Hour).Unix()}
		rig.record(t, shuttleengine.StatusLineCall{Account: "1", Launch: "L1", Kind: "operator", Model: "default", Input: rig.payload(10, transcript)})

		if record, err := readCacheRecord[usageRecord](usageFilePath(machineDirOf(t, engine), "1")); err != nil || len(record.Windows) != 1 {
			t.Errorf("usage record = %+v, %v; want the reading merged", record, err)
		}
		ledger, _ := rig.ledger(t)
		if entry, held := ledger.Launches["L1"]; !held || entry.Hub != "" || entry.Kind != "operator" {
			t.Errorf("ledger = %+v; want L1 as an operator session with no hub", ledger.Launches)
		}
	})

	t.Run("ALaunchWhoseStampOrSubagentTranscriptIsRecentCountsAsActive", func(t *testing.T) {
		t.Parallel()

		rig := newLedgerRig(t, start)
		dir := t.TempDir()
		freshStamp, staleStamp := filepath.Join(dir, "fresh-stamp"), filepath.Join(dir, "stale-stamp")
		touch(t, freshStamp, start.Add(-5*time.Minute))
		touch(t, staleStamp, start.Add(-20*time.Minute))
		transcript := filepath.Join(dir, "project", "session.jsonl")
		touch(t, transcript, start.Add(-30*time.Minute))
		touch(t, filepath.Join(dir, "project", "session", subagentsDirName, "agent-fork.jsonl"), start.Add(-2*time.Minute))

		rig.record(t, shuttleengine.StatusLineCall{Account: "1", Launch: "stale", Kind: "Plan-Write", Model: "opus", Activity: staleStamp, Input: rig.payload(10, "")})
		rig.record(t, shuttleengine.StatusLineCall{Account: "2", Launch: "elsewhere", Kind: "Darn-Write", Model: "sonnet", Activity: freshStamp, Input: rig.payload(10, "")})
		rig.record(t, shuttleengine.StatusLineCall{Account: "1", Launch: "forked", Kind: "orch", Model: "opus", Input: rig.payload(10, transcript)})
		rig.record(t, shuttleengine.StatusLineCall{Account: "1", Launch: "fresh", Kind: "Darn-Write", Model: "opus", Activity: freshStamp, Input: rig.payload(11, "")})

		samples, _ := rig.samples(t, "1")
		want := []activeLaunch{{Kind: "Darn-Write", Model: "opus"}, {Kind: "orch", Model: "opus"}}
		if len(samples) != 2 || !reflect.DeepEqual(samples[1].Active, want) {
			t.Errorf("samples = %+v; want two, the last with the active launches %+v", samples, want)
		}
	})

	t.Run("EntriesAndSamplesPastTheirAgeArePruned", func(t *testing.T) {
		t.Parallel()

		rig := newLedgerRig(t, start)
		dir := machineDirOf(t, rig.engine)
		old := start.Add(-25 * time.Hour)
		if err := updateCacheRecord(ledgerPath(dir), func(sessionLedger) (sessionLedger, error) {
			return sessionLedger{Launches: map[string]ledgerEntry{
				"old": {Account: "1", Kind: "orch", Model: "opus", LastActivity: old},
				// A launch whose activity was never read, called a minute ago, stays.
				"unread": {Account: "1", Kind: "orch", Model: "opus", StampedAt: start.Add(-time.Minute)},
			}}, nil
		}); err != nil {
			t.Fatalf("seed the ledger: %v", err)
		}
		if err := updateCacheRecord(samplePath(dir, "1"), func(sampleLog) (sampleLog, error) {
			return sampleLog{Samples: []usageSample{{At: old, Windows: map[string]sampleWindow{"five_hour": {UsedPercentage: 1, ResetsAt: rig.reset}}}}}, nil
		}); err != nil {
			t.Fatalf("seed the sample log: %v", err)
		}
		stamp := filepath.Join(t.TempDir(), shuttleengine.ActivityStampFileName)
		touch(t, stamp, start)
		if err := writeStatusLineCache(dir, "old", "account1", old); err != nil {
			t.Fatalf("seed the old launch's status line cache: %v", err)
		}
		// Each directory holds an old temporary file, as a killed write leaves, and the fresh one of a write still going on.
		recordDirs := []string{dir, filepath.Join(dir, "samples"), filepath.Join(dir, "usage"), filepath.Join(dir, "statusline")}
		for _, recordDir := range recordDirs {
			touch(t, filepath.Join(recordDir, ".tmp-orphan"), old)
			touch(t, filepath.Join(recordDir, ".tmp-fresh"), start.Add(-time.Minute))
		}
		registry := filepath.Join(dir, "registry.json")
		if err := os.Chtimes(registry, old, old); err != nil {
			t.Fatalf("age the account registry: %v", err)
		}

		rig.record(t, shuttleengine.StatusLineCall{Account: "1", Launch: "new", Kind: "orch", Model: "opus", Activity: stamp, Input: rig.payload(10, "")})

		ledger, _ := rig.ledger(t)
		_, oldHeld := ledger.Launches["old"]
		_, unreadHeld := ledger.Launches["unread"]
		if oldHeld || !unreadHeld || len(ledger.Launches) != 2 {
			t.Errorf("ledger = %+v; want the new launch and the unread one, and the old one pruned", ledger.Launches)
		}
		for _, recordDir := range recordDirs {
			if _, err := os.Stat(filepath.Join(recordDir, ".tmp-orphan")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("Stat(old temporary file in %s) error = %v; want it removed", recordDir, err)
			}
			if _, err := os.Stat(filepath.Join(recordDir, ".tmp-fresh")); err != nil {
				t.Errorf("Stat(fresh temporary file in %s) error = %v; want it kept", recordDir, err)
			}
		}
		if _, err := os.Stat(registry); err != nil {
			t.Errorf("Stat(old account registry) error = %v; want it kept", err)
		}
		for launch, wantHeld := range map[string]bool{"old": false, "new": true} {
			if _, err := os.Stat(filepath.Join(dir, "statusline", launch)); (err == nil) != wantHeld {
				t.Errorf("Stat(status line cache of %s) error = %v; want held %v", launch, err, wantHeld)
			}
		}
		if samples, _ := rig.samples(t, "1"); len(samples) != 1 || !samples[0].At.Equal(start) {
			t.Errorf("samples = %+v; want the new sample alone", samples)
		}
	})
}

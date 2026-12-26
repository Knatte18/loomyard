// accountstore_test.go tests the account file and the usage records: their merge, their reads and their rewrites.

package claudeengine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMergeUsage(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	window := func(percentage float64, resetsAt int64) usageWindow {
		return usageWindow{UsedPercentage: percentage, ResetsAt: resetsAt}
	}
	record := func(windows map[string]usageWindow) usageRecord { return usageRecord{Windows: windows} }
	blockedUntil := time.Unix(5_000, 0).UTC()

	merges := []struct {
		name         string
		stored, read usageRecord
		want         usageRecord
	}{
		{"ALaterResetReplaces", record(map[string]usageWindow{"five_hour": window(90, 100)}), record(map[string]usageWindow{"five_hour": window(10, 200)}), record(map[string]usageWindow{"five_hour": window(10, 200)})},
		{"TheSameResetKeepsTheHigherPercentage", record(map[string]usageWindow{"five_hour": window(40, 100)}), record(map[string]usageWindow{"five_hour": window(60, 100)}), record(map[string]usageWindow{"five_hour": window(60, 100)})},
		{"TheSameResetWithALowerPercentageKeepsTheStoredWindow", record(map[string]usageWindow{"five_hour": window(60, 100)}), record(map[string]usageWindow{"five_hour": window(40, 100)}), record(map[string]usageWindow{"five_hour": window(60, 100)})},
		{
			"TheSameResetWithALowerPercentageStillMovesReadAtForward",
			record(map[string]usageWindow{"five_hour": {UsedPercentage: 60, ResetsAt: 100, ReadAt: 10}}),
			record(map[string]usageWindow{"five_hour": {UsedPercentage: 40, ResetsAt: 100, ReadAt: 20}}),
			record(map[string]usageWindow{"five_hour": {UsedPercentage: 60, ResetsAt: 100, ReadAt: 20}}),
		},
		{
			"AnEndpointReadingReplacesTheSameResetWithALowerPercentage",
			usageRecord{Windows: map[string]usageWindow{"seven_day": {UsedPercentage: 26, ResetsAt: 900, ReadAt: 15}}, EndpointReadAt: 10},
			usageRecord{Windows: map[string]usageWindow{"seven_day": {UsedPercentage: 5, ResetsAt: 900, ReadAt: 20}}, EndpointReadAt: 20},
			usageRecord{Windows: map[string]usageWindow{"seven_day": {UsedPercentage: 5, ResetsAt: 900, ReadAt: 20}}, EndpointReadAt: 20},
		},
		{"AnEarlierResetIsDropped", record(map[string]usageWindow{"five_hour": window(10, 200)}), record(map[string]usageWindow{"five_hour": window(90, 100)}), record(map[string]usageWindow{"five_hour": window(10, 200)})},
		{
			"AWindowOnlyOneSideHoldsIsKeptWhileItsResetIsAhead",
			record(map[string]usageWindow{"five_hour": window(10, 100)}),
			record(map[string]usageWindow{"seven_day": {UsedPercentage: 20, ResetsAt: 900, ReadAt: 50}}),
			record(map[string]usageWindow{"five_hour": window(10, 100), "seven_day": {UsedPercentage: 20, ResetsAt: 900, ReadAt: 50}}),
		},
		{
			"AStoredWindowTheReadingLacksIsDroppedOnceItsResetPassed",
			record(map[string]usageWindow{"five_hour": window(10, 100), "seven_day": window(20, 900)}),
			record(map[string]usageWindow{"seven_day": {UsedPercentage: 30, ResetsAt: 900, ReadAt: 150}}),
			record(map[string]usageWindow{"seven_day": {UsedPercentage: 30, ResetsAt: 900, ReadAt: 150}}),
		},
		{
			"AStoredWindowWhoseResetIsTheReadTimeIsDropped",
			record(map[string]usageWindow{"five_hour": window(10, 150), "seven_day": window(20, 900)}),
			record(map[string]usageWindow{"seven_day": {UsedPercentage: 30, ResetsAt: 900, ReadAt: 150}}),
			record(map[string]usageWindow{"seven_day": {UsedPercentage: 30, ResetsAt: 900, ReadAt: 150}}),
		},
		{"BlockedUntilSurvivesAMerge", usageRecord{BlockedUntil: blockedUntil}, record(map[string]usageWindow{"five_hour": window(10, 100)}), usageRecord{Windows: map[string]usageWindow{"five_hour": window(10, 100)}, BlockedUntil: blockedUntil}},
	}
	for _, tt := range merges {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := mergeUsage(tt.stored, tt.read); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("mergeUsage(%+v, %+v) = %+v; want %+v", tt.stored, tt.read, got, tt.want)
			}
		})
	}

	t.Run("AMissingUsageFileReadsAsTheZeroRecord", func(t *testing.T) {
		t.Parallel()

		got, err := readCacheRecord[usageRecord](usageFilePath(t.TempDir(), "1"))
		if err != nil || !reflect.DeepEqual(got, usageRecord{}) {
			t.Errorf("readCacheRecord() = %+v, %v; want the zero record, nil", got, err)
		}
	})

	t.Run("AnUndecodableAccountFileAndUsageFileReadAsZeroRecords", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		for _, path := range []string{accountFilePath(dir), usageFilePath(dir, "1")} {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatalf("create the directory of %s: %v", path, err)
			}
			if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
				t.Fatalf("write %s: %v", path, err)
			}
		}
		if file, err := readAccountFile(dir); err != nil || !reflect.DeepEqual(file, accountFile{}) {
			t.Errorf("readAccountFile() = %+v, %v; want the zero file, nil", file, err)
		}
		if usage, err := readCacheRecord[usageRecord](usageFilePath(dir, "1")); err != nil || !reflect.DeepEqual(usage, usageRecord{}) {
			t.Errorf("readCacheRecord() = %+v, %v; want the zero record, nil", usage, err)
		}
	})

	t.Run("RecordBlockedKeepsTheLaterTimeAndTheWindowsAndWriteUsageKeepsTheBlock", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		later, earlier := time.Unix(9_000, 0).UTC(), time.Unix(8_000, 0).UTC()
		steps := []func() error{
			func() error {
				return writeUsage(dir, "1", record(map[string]usageWindow{"five_hour": window(30, 100)}))
			},
			func() error { return recordBlocked(dir, "1", later) },
			func() error { return recordBlocked(dir, "1", earlier) },
			func() error {
				return writeUsage(dir, "1", record(map[string]usageWindow{"five_hour": window(50, 100)}))
			},
		}
		for i, step := range steps {
			if err := step(); err != nil {
				t.Fatalf("step %d: %v", i, err)
			}
		}
		got, err := readCacheRecord[usageRecord](usageFilePath(dir, "1"))
		want := usageRecord{Windows: map[string]usageWindow{"five_hour": window(50, 100)}, BlockedUntil: later}
		if err != nil || !got.BlockedUntil.Equal(later) || !reflect.DeepEqual(got.Windows, want.Windows) {
			t.Errorf("readCacheRecord() = %+v, %v; want %+v", got, err, want)
		}
	})

	t.Run("UpdateAccountFileKeepsTheOldWorktreesKeyAndAnUnknownKeyAndReplacesAnUndecodableFile", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		path := accountFilePath(dir)
		if err := os.WriteFile(path, []byte(`{"worktrees":{"t":"1"},"picked":{"t":"2026-01-01T00:00:00Z"},"future_key":7}`), 0o644); err != nil {
			t.Fatalf("write the account file: %v", err)
		}
		wantRow := accountRow{Value: "B", Letter: "B", Account: "2"}
		setRow := func(file accountFile) (accountFile, error) {
			file.Rows = map[string]accountRow{"t": wantRow}
			return file, nil
		}
		if err := updateAccountFile(dir, setRow); err != nil {
			t.Fatalf("updateAccountFile() = %v; want nil", err)
		}
		data, err := os.ReadFile(path)
		var raw map[string]any
		if err != nil || json.Unmarshal(data, &raw) != nil || raw["future_key"] != float64(7) ||
			!reflect.DeepEqual(raw["worktrees"], map[string]any{"t": "1"}) ||
			!reflect.DeepEqual(raw["picked"], map[string]any{"t": "2026-01-01T00:00:00Z"}) {
			t.Fatalf("account file after the update = %s, %v; want the unknown and old keys kept", data, err)
		}
		if file, err := readAccountFile(dir); err != nil || !reflect.DeepEqual(file.Rows, map[string]accountRow{"t": wantRow}) {
			t.Errorf("readAccountFile() = %+v, %v; want t's row on account 2", file, err)
		}

		if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
			t.Fatalf("write the undecodable account file: %v", err)
		}
		if err := updateAccountFile(dir, setRow); err != nil {
			t.Fatalf("updateAccountFile() over an undecodable file = %v; want nil", err)
		}
		if file, err := readAccountFile(dir); err != nil || !reflect.DeepEqual(file.Rows, map[string]accountRow{"t": wantRow}) {
			t.Errorf("readAccountFile() = %+v, %v; want t's row alone over the zero file", file, err)
		}
	})
}

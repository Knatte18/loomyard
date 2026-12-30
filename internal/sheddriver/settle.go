// settle.go declares the appender and readers of the settle-records file.
// The file holds one JSON line per action a driver takes at a stop.
// The repair cap, the one verify retry, the one hand-over per build and an attempt's hand-back to the parent are read from them.

package sheddriver

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
)

// SettleRecord is one line of the settle-records file.
type SettleRecord = shedrun.SettleRecord

// AppendSettleRecord appends r as one JSON line to the file at path, creating the file and its directory.
// The record gets a line of its own, also after a last line that was cut off.
func AppendSettleRecord(path string, r SettleRecord) error {
	line, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("sheddriver:encode settle record: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("sheddriver:create settle record directory: %w", err)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("sheddriver:open settle records %q: %w", path, err)
	}
	if _, err := file.WriteString(shedverbs.NewlineIfUnterminated(path) + string(line) + "\n"); err != nil {
		_ = file.Close()
		return fmt.Errorf("sheddriver:append settle record %q: %w", path, err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("sheddriver:close settle records %q: %w", path, err)
	}
	return nil
}

// recordSettle stamps record with the identity of the open stop it names and appends it to the run's settle records.
// Once the append succeeded it passes the stamped record to the RecordSettlement seam, when wired.
func (d *goDriver) recordSettle(record SettleRecord) error {
	record = d.stamped(record)
	if err := AppendSettleRecord(d.deps.SettlePath, record); err != nil {
		return err
	}
	if d.deps.RecordSettlement != nil {
		d.deps.RecordSettlement(record)
	}
	return nil
}

// appendSettle stamps record, appends it to the run's settle records and passes it to the RecordSettlement seam,
// when wired.
// A failed append is logged and never stops the driver.
func (d *goDriver) appendSettle(record SettleRecord) {
	if err := d.recordSettle(record); err != nil {
		logger.Warn("sheddriver: drive: appending a settle record failed", "run", d.deps.RunID, "action", record.Action, "error", err)
	}
}

// SettlementText words a settle record as one sentence.
// The sentence names the action, the row and state of the settled stop, the outcome and any target.
func SettlementText(r SettleRecord) string {
	text := fmt.Sprintf("driver %s at %s of %s: %s", r.Action, r.StopKey.State, r.StopKey.CurrentProducer, r.Outcome)
	if r.Target != "" {
		text += ", to " + r.Target
	}
	return text
}

// ReadSettleRecords reads every record of the file at path, in order.
// An absent file reads nil, and an unknown key stays readable.
// A line that does not decode is skipped with one Warn, so a torn append never blocks a cap.
func ReadSettleRecords(path string) ([]SettleRecord, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("sheddriver:read settle records %q: %w", path, err)
	}
	records, skipped := shedrun.ParseSettleRecords(data)
	for _, skip := range skipped {
		logger.Warn("settle records: skipped a line that does not decode", "path", path, "error", skip)
	}
	return records, nil
}

// HandedBackSince reports whether the settle records at path hold a hand-back for key later than spawned.
// An attempt spawned at that time was then handed to the run's parent, so a later stop at the same key is a new one.
func HandedBackSince(path string, key StopKey, spawned time.Time) (bool, error) {
	records, err := ReadSettleRecords(path)
	if err != nil {
		return false, err
	}
	return handedBackAfter(records, key, spawned), nil
}

// handedBackAfter reports whether records hold a hand-back for key later than at.
func handedBackAfter(records []SettleRecord, key StopKey, at time.Time) bool {
	for _, record := range records {
		if record.StopKey == key && record.Action == shedrun.SettleHandBack && record.At.After(at) {
			return true
		}
	}
	return false
}

// RestepRecorded reports whether a settle record re-stepped the stop that status names.
func RestepRecorded(records []shedrun.SettleRecord, status shedengine.Status) bool {
	key := StopKeyOf(status)
	for _, record := range records {
		if record.Action == shedrun.SettleRestep && record.StopKey == key {
			return true
		}
	}
	return false
}

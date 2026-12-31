// rowstore.go implements the record store of one row gate entry's fixers.
// The store is a JSON list of records in the row visit's directory, with the report and reply paths of each fixer.
// It also names a row visit's directory and decodes a records file read from a git tree.

package gatefixer

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentdirs"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/state"
)

const (
	// RecordsFileName is the file in a row entry's directory that holds its fixer records.
	RecordsFileName = "records.json"
	// rowLockSuffix is appended to the records path to name the lock that guards it.
	rowLockSuffix = ".lock"
	// visitCounters is how many dash-separated counters follow the row in a visit directory's name.
	visitCounters = 2
)

// VisitDirName returns the name of the directory that holds the fixer records of one visit to row:
// `<row>-<history>-<repeats>`, from the run's history length and its newest history entry's repeats.
func VisitDirName(row string, history, repeats int) string {
	return fmt.Sprintf("%s-%d-%d", row, history, repeats)
}

// VisitRow returns the row a visit directory's name names,
// and false for a name that is not `<row>-<history>-<repeats>` with a row and two numbers.
func VisitRow(name string) (string, bool) {
	parts := strings.Split(name, "-")
	if len(parts) <= visitCounters {
		return "", false
	}
	for _, counter := range parts[len(parts)-visitCounters:] {
		if counter == "" || strings.Trim(counter, "0123456789") != "" {
			return "", false
		}
	}
	row := strings.Join(parts[:len(parts)-visitCounters], "-")
	return row, row != ""
}

// ParseRecords decodes a row entry's records file from its bytes.
// A key the records do not declare is accepted.
func ParseRecords(data []byte) ([]Record, error) {
	var records []Record
	if err := json.Unmarshal(data, &records); err != nil {
		return nil, fmt.Errorf("gatefixer: fixer records do not decode: %w", err)
	}
	return records, nil
}

// rowStore is a Store over `<visit dir>/<entry name>/records.json`.
// The file holds a list of records in the order the fixers were spawned.
// A rewrite keeps the keys a newer binary wrote.
// The lock sits outside a tracked `_lym` tree, so a kept records file commits without it.
type rowStore struct {
	dir string
}

// newRowStore returns the store of the entry named entry under the row visit's directory visitDir.
func newRowStore(visitDir, entry string) rowStore {
	return rowStore{dir: filepath.Join(visitDir, entry)}
}

// recordsPath returns the path of the store's records file.
func (s rowStore) recordsPath() string {
	return filepath.Join(s.dir, RecordsFileName)
}

// lockPath returns the path of the lock that guards the records file.
func (s rowStore) lockPath() string {
	return lock.TrackedFileLockPath(s.recordsPath(), rowLockSuffix)
}

// load returns the store's records in the order the fixers were spawned.
func (s rowStore) load() ([]Record, error) {
	records, _, err := state.ReadJSON[[]Record](s.recordsPath(), s.lockPath())
	if err != nil {
		return nil, fmt.Errorf("gatefixer: read the fixer records %s: %w", s.recordsPath(), err)
	}
	return records, nil
}

// Live returns the newest record with no terminal status, and nil when there is none.
func (s rowStore) Live() (*Record, error) {
	records, err := s.load()
	if err != nil {
		return nil, err
	}
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].Status == "" {
			live := records[i]
			return &live, nil
		}
	}
	return nil, nil
}

// Save appends rec, or rewrites the record of rec.StrandGUID.
func (s rowStore) Save(rec *Record) error {
	return s.update(func(records []Record) ([]Record, error) {
		for i := range records {
			if records[i].StrandGUID == rec.StrandGUID {
				records[i] = *rec
				return records, nil
			}
		}
		return append(records, *rec), nil
	})
}

// Discard removes the record of guid, so it spends none of the visit's fixer budget.
func (s rowStore) Discard(guid string) error {
	return s.update(func(records []Record) ([]Record, error) {
		return slices.DeleteFunc(records, func(rec Record) bool { return rec.StrandGUID == guid }), nil
	})
}

// budget returns two counts over the set's records, live and terminal ones alike.
// spent counts the records that spend the visit's fixer budget.
// interrupted counts the records of an interrupted fixer.
// An interrupted fixer spends none, so a machine stop never uses up the visit's fixers.
func (s rowStore) budget() (spent, interrupted int, err error) {
	records, err := s.load()
	if err != nil {
		return 0, 0, err
	}
	for _, rec := range records {
		if rec.Status == StatusDead && rec.DeadReason == DeadReasonInterrupted {
			interrupted++
			continue
		}
		spent++
	}
	return spent, interrupted, nil
}

// markTerminal gives the record of guid outcome's status, dead reason and end time, and verdict.
// Every other record stays unchanged.
// A record keeps an end time it already holds, so a later mark of a gone strand does not overstate the fixer's time.
func (s rowStore) markTerminal(guid string, outcome fixerOutcome, verdict string) error {
	return s.update(func(records []Record) ([]Record, error) {
		for i := range records {
			if records[i].StrandGUID == guid {
				records[i].Status = outcome.status
				records[i].DeadReason = outcome.deadReason
				if records[i].EndedAt == "" && !outcome.endedAt.IsZero() {
					records[i].EndedAt = outcome.endedAt.UTC().Format(time.RFC3339)
				}
				records[i].Verdict = verdict
				return records, nil
			}
		}
		return nil, fmt.Errorf("gatefixer: no fixer record of strand %s in %s", guid, s.recordsPath())
	})
}

// markEnded stores endedAt as the end time of the record of guid, leaving its status as it is.
// A zero endedAt, and a record that already holds an end time, stay unchanged.
func (s rowStore) markEnded(guid string, endedAt time.Time) error {
	return s.update(func(records []Record) ([]Record, error) {
		for i := range records {
			if records[i].StrandGUID == guid {
				if !endedAt.IsZero() && records[i].EndedAt == "" {
					records[i].EndedAt = endedAt.UTC().Format(time.RFC3339)
				}
				return records, nil
			}
		}
		return nil, fmt.Errorf("gatefixer: no fixer record of strand %s in %s", guid, s.recordsPath())
	})
}

// update replaces the store's records with what mutate returns for the current ones.
func (s rowStore) update(mutate func([]Record) ([]Record, error)) error {
	err := state.UpdateJSON(s.recordsPath(), s.lockPath(), func(cur []Record, _ bool) ([]Record, error) {
		return mutate(cur)
	})
	if err != nil {
		return fmt.Errorf("gatefixer: write the fixer records %s: %w", s.recordsPath(), err)
	}
	return nil
}

// reportPath returns the path of the report file of the fixer at position n in the set, counted from 1.
func (s rowStore) reportPath(n int) string {
	return filepath.Join(s.dir, fmt.Sprintf("report-%d.md", n))
}

// replyPath returns the path of the reply file of the fixer at position n in the set, counted from 1.
func (s rowStore) replyPath(n int) string {
	return filepath.Join(agentdirs.FixerReply(s.dir), fmt.Sprintf("reply-%d.md", n))
}

// accountstore.go reads and rewrites the machine-local Claude account file and the per-account usage records.
// Both are caches under the hub's `.lym`, so an absent or undecodable file reads as the zero record.

package claudeengine

import (
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
)

// accountFile is the account file: the row of each worktree, naming the account its sessions run under.
// The file's older `worktrees` and `picked` maps are kept as they are and never read.
type accountFile struct {
	// Rows maps a worktree name to its row.
	Rows map[string]accountRow `json:"rows"`
}

// usageWindow is one usage window of an account as the status line reported it.
type usageWindow struct {
	// UsedPercentage is the share of the window's allowance already used.
	UsedPercentage float64 `json:"used_percentage"`
	// ResetsAt is the Unix time in seconds at which the window resets.
	ResetsAt int64 `json:"resets_at"`
	// ReadAt is the Unix time in seconds at which the reading was taken, 0 when that is not known.
	ReadAt int64 `json:"read_at,omitempty"`
}

// usageRecord is the usage record of one account.
type usageRecord struct {
	// Windows maps a window name, `five_hour` or `seven_day`, to its latest reading.
	Windows map[string]usageWindow `json:"windows"`
	// BlockedUntil is the time before which a usage limit blocks the account; the zero time means no block.
	BlockedUntil time.Time `json:"blocked_until,omitzero"`
}

// accountFilePath returns the path of the account file in dir.
func accountFilePath(dir string) string {
	return filepath.Join(dir, lymdirs.ClaudeAccountsFileName)
}

// usageFilePath returns the path of the usage record in dir of the account id names: a number or `default`.
func usageFilePath(dir, id string) string {
	return filepath.Join(dir, lymdirs.ClaudeUsageDirName, id+".json")
}

// lockPathOf returns the lock path beside the cache file at path.
func lockPathOf(path string) string {
	return path + ".lock"
}

// readCacheRecord reads the JSON record at path under its shared lock.
// A missing file, an empty file and an undecodable one read as the zero record,
// and the undecodable one is logged at Warn, since a cache file is safe to remove.
// Any other read error is returned.
func readCacheRecord[T any](path string) (T, error) {
	record, _, err := state.ReadJSON[T](path, lockPathOf(path))
	if err == nil {
		return record, nil
	}
	var zero T
	if errors.Is(err, state.ErrDecode) {
		logger.Warn("claudeengine: a Claude account cache file does not decode, so it reads as empty; removing it is safe", "file", path, "err", err)
		return zero, nil
	}
	return zero, err
}

// updateCacheRecord replaces the JSON record at path by what mutate returns for it, under one hold of the file's lock.
// A missing, empty or undecodable file hands mutate the zero record, and the undecodable one is logged at Warn.
func updateCacheRecord[T any](path string, mutate func(current T) (T, error)) error {
	err := state.UpdateJSON(path, lockPathOf(path), func(current T, _ bool) (T, error) {
		return mutate(current)
	})
	if !errors.Is(err, state.ErrDecode) {
		return err
	}
	logger.Warn("claudeengine: a Claude account cache file does not decode, so it is replaced; removing it is safe", "file", path, "err", err)
	var zero T
	next, err := mutate(zero)
	if err != nil {
		return err
	}
	return state.WriteJSON(path, lockPathOf(path), next)
}

// readAccountFile reads the account file in dir.
// A missing or undecodable file reads as the zero accountFile.
func readAccountFile(dir string) (accountFile, error) {
	return readCacheRecord[accountFile](accountFilePath(dir))
}

// updateAccountFile rewrites the account file in dir with what mutate returns, under one hold of its lock.
// A key the file holds that accountFile does not declare survives the rewrite.
func updateAccountFile(dir string, mutate func(accountFile) (accountFile, error)) error {
	return updateCacheRecord(accountFilePath(dir), mutate)
}

// readUsage reads from dir the usage record of each account accounts holds, keyed by the account's id.
// An account with no record, or an undecodable one, maps to the zero usageRecord.
func readUsage(dir string, accounts []numberedAccount) (map[string]usageRecord, error) {
	usage := make(map[string]usageRecord, len(accounts))
	for _, account := range accounts {
		record, err := readCacheRecord[usageRecord](usageFilePath(dir, account.id()))
		if err != nil {
			return nil, fmt.Errorf("read the usage record of account %s: %w", account.id(), err)
		}
		usage[account.id()] = record
	}
	return usage, nil
}

// mergeUsage merges the reading read into the stored record and returns the result.
// Per window a later reset replaces the stored window, the same reset replaces it only with a higher percentage,
// and an earlier reset is dropped.
// A same-reset reading that does not replace the stored window still moves its ReadAt to the later of the two.
// A window only one side holds is kept, and the stored BlockedUntil is always kept.
func mergeUsage(stored, read usageRecord) usageRecord {
	merged := usageRecord{Windows: make(map[string]usageWindow, len(stored.Windows)+len(read.Windows)), BlockedUntil: stored.BlockedUntil}
	for name, window := range stored.Windows {
		merged.Windows[name] = window
	}
	for name, window := range read.Windows {
		held, ok := merged.Windows[name]
		switch {
		case !ok, window.ResetsAt > held.ResetsAt:
			merged.Windows[name] = window
		case window.ResetsAt == held.ResetsAt && window.UsedPercentage > held.UsedPercentage:
			merged.Windows[name] = window
		case window.ResetsAt == held.ResetsAt && window.ReadAt > held.ReadAt:
			held.ReadAt = window.ReadAt
			merged.Windows[name] = held
		}
	}
	return merged
}

// writeUsage merges the reading read into the usage record that dir holds for the account id names, under its lock.
func writeUsage(dir, id string, read usageRecord) error {
	return updateCacheRecord(usageFilePath(dir, id), func(stored usageRecord) (usageRecord, error) {
		return mergeUsage(stored, read), nil
	})
}

// recordBlocked sets the BlockedUntil in dir of the account id names to the later of until and the stored value.
// It keeps the record's windows.
func recordBlocked(dir, id string, until time.Time) error {
	return updateCacheRecord(usageFilePath(dir, id), func(stored usageRecord) (usageRecord, error) {
		if until.After(stored.BlockedUntil) {
			stored.BlockedUntil = until
		}
		return stored, nil
	})
}

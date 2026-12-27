// accountstore.go reads and rewrites these caches: the machine-local Claude account file under the hub's `.lym`,
// and the per-account usage records in the machine-wide Claude account directory.
// An absent or undecodable file reads as the zero record.
// It also sweeps the old files out of the machine-wide directory.

package claudeengine

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fsx"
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

// usageWindow is one usage window of an account as a status line or the account usage endpoint reported it.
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
	// BlockedUntil is the time before which a usage limit blocks the account;
	// the zero time means no block.
	BlockedUntil time.Time `json:"blocked_until,omitzero"`
	// HubReadingTaken marks a machine-wide record that has taken the newest reading of the per-hub records.
	// A record holding it never takes one again.
	HubReadingTaken bool `json:"hub_reading_taken,omitempty"`
	// SelfReadAt is the Unix time in seconds at which a hub last tried its own reading from the usage endpoint.
	// It is 0 for never.
	SelfReadAt int64 `json:"self_read_at,omitempty"`
	// EndpointReadAt is the Unix time in seconds of the last reading the usage endpoint gave, 0 for none.
	// A record that is itself a reading holds it only when the endpoint gave that reading.
	EndpointReadAt int64 `json:"endpoint_read_at,omitempty"`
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

// sweepMachineDir removes the files a killed or ended session left in the machine-wide Claude account directory dir.
// Such a file is a temporary file of an atomic write beside the records, or any file among the cached status lines.
// Only a file older at now than the ledger's prune age goes, so a write still going on keeps its temporary file.
func sweepMachineDir(dir string, now time.Time) {
	for _, recordDir := range []string{
		dir,
		filepath.Join(dir, lymdirs.ClaudeSamplesDirName),
		filepath.Join(dir, lymdirs.ClaudeUsageDirName),
	} {
		sweepOldFiles(recordDir, fsx.TempPrefix, now)
	}
	sweepOldFiles(filepath.Join(dir, lymdirs.ClaudeStatusLineDirName), "", now)
}

// sweepOldFiles removes each file in dir older at now than the ledger's prune age, when its name opens with prefix.
// An empty prefix takes every name.
// A listing or removal that fails is logged.
func sweepOldFiles(dir, prefix string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		logger.Warn("claudeengine: a Claude account directory was not listed for its old files", "dir", dir, "error", err)
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		info, err := entry.Info()
		// A file another call removed or replaced since the listing has nothing left to sweep.
		if err != nil || now.Sub(info.ModTime()) <= ledgerPruneAge {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			logger.Warn("claudeengine: an old file of the Claude account directory was not removed", "file", path, "error", err)
		}
	}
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

// mergeUsage merges the reading read into the stored record and returns the result.
// Per window a later reset replaces the stored window, and an earlier reset is dropped.
// At the same reset a reading from the usage endpoint replaces the stored window, lower or higher.
// The provider can reset an account's usage early and leave the window's reset time as it was.
// Any other reading replaces it at the same reset only with a higher percentage.
// Such a reading can be old, since a session goes on reporting the figure of its last answer.
// A same-reset reading that does not replace the stored window still moves its ReadAt to the later of the two.
// A window only the reading holds is kept.
// A window only stored holds is kept only while its reset lies after the reading's latest ReadAt:
// a reading taken after that reset that lacks the window shows the account's plan no longer has it,
// or that its next window has not started, and either way the stored figure no longer counts.
// The result's EndpointReadAt is the later of the two.
// Every other field of stored, its BlockedUntil among them, is always kept.
func mergeUsage(stored, read usageRecord) usageRecord {
	fromEndpoint := read.EndpointReadAt != 0
	var readAt int64
	for _, window := range read.Windows {
		readAt = max(readAt, window.ReadAt)
	}
	merged := stored
	merged.EndpointReadAt = max(stored.EndpointReadAt, read.EndpointReadAt)
	merged.Windows = make(map[string]usageWindow, len(stored.Windows)+len(read.Windows))
	for name, window := range stored.Windows {
		if _, reread := read.Windows[name]; reread || window.ResetsAt > readAt {
			merged.Windows[name] = window
		}
	}
	for name, window := range read.Windows {
		held, ok := merged.Windows[name]
		switch {
		case !ok, window.ResetsAt > held.ResetsAt:
			merged.Windows[name] = window
		case window.ResetsAt == held.ResetsAt && (fromEndpoint || window.UsedPercentage > held.UsedPercentage):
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

// writeSessionUsage merges read into the usage record that dir holds for the account id names, under its lock.
// read is what a session's status line reported.
// transcript is the path of the session's transcript, empty when it is not known.
// A session with no known answer since the record's last usage endpoint reading leaves the record as it is.
func writeSessionUsage(dir, id string, read usageRecord, transcript string) error {
	return updateCacheRecord(usageFilePath(dir, id), func(stored usageRecord) (usageRecord, error) {
		if stored.EndpointReadAt != 0 && !answeredSince(transcript, time.Unix(stored.EndpointReadAt, 0)) {
			return stored, nil
		}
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

// machineusage.go reads the machine-wide usage records the account picks judge.
// A record with no reading takes the newest reading of the per-hub records an older build wrote, once,
// and every hub's per-hub block still counts beside the machine-wide one, inside an area only the own hub's.

package claudeengine

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubregistry"
)

// accountUsage returns the machine-wide usage record of each account accounts holds, keyed by the account's id.
// An account whose machine-wide record holds no reading and has never taken one first takes the newest per-hub reading.
// It is judged by its read time, across every hub the machine's hub record names;
// inside an area, only the told worktree's own hub counts.
// After that the per-hub readings stay unread.
// Each record's block reads as the latest of its own and every such hub's per-hub block.
// An account with no record maps to the zero usageRecord.
func (c *Claude) accountUsage(accounts []numberedAccount) (map[string]usageRecord, error) {
	dir, err := c.machineDir()
	if err != nil {
		return nil, err
	}
	hubDirs, err := c.knownHubAccountDirs()
	if err != nil {
		return nil, err
	}
	usage := make(map[string]usageRecord, len(accounts))
	for _, account := range accounts {
		id := account.id()
		path := usageFilePath(dir, id)
		record, err := readCacheRecord[usageRecord](path)
		if err != nil {
			return nil, fmt.Errorf("claudeengine: read the usage record of account %s: %w", id, err)
		}
		if len(record.Windows) == 0 && !record.HubReadingTaken {
			if record, err = takeHubReading(path, id, hubDirs); err != nil {
				return nil, fmt.Errorf("claudeengine: take the hubs' usage reading of account %s: %w", id, err)
			}
		}
		for _, hubDir := range hubDirs {
			hubRecord, err := readCacheRecord[usageRecord](usageFilePath(hubDir, id))
			if err != nil {
				return nil, fmt.Errorf("claudeengine: read the usage record of account %s in %s: %w", id, hubDir, err)
			}
			if hubRecord.BlockedUntil.After(record.BlockedUntil) {
				record.BlockedUntil = hubRecord.BlockedUntil
			}
		}
		usage[id] = record
	}
	return usage, nil
}

// takeHubReading merges the newest per-hub reading of account id in hubDirs into the machine-wide record at path.
// It also marks the record as having taken it, under one hold of the record's lock.
// A record that holds a reading or the mark by then is returned as it stands.
func takeHubReading(path, id string, hubDirs []string) (usageRecord, error) {
	var taken usageRecord
	err := updateCacheRecord(path, func(stored usageRecord) (usageRecord, error) {
		if len(stored.Windows) == 0 && !stored.HubReadingTaken {
			newest, err := newestHubReading(id, hubDirs)
			if err != nil {
				return usageRecord{}, err
			}
			stored = mergeUsage(stored, usageRecord{Windows: newest})
			stored.HubReadingTaken = true
		}
		taken = stored
		return stored, nil
	})
	return taken, err
}

// newestHubReading returns the windows of the per-hub record of account id whose reading is newest across hubDirs.
// A record's read time is the latest of its windows' read times, and a tie goes to the earlier directory.
// It returns no windows when no hub holds a reading.
func newestHubReading(id string, hubDirs []string) (map[string]usageWindow, error) {
	var newest map[string]usageWindow
	newestAt := int64(-1)
	for _, hubDir := range hubDirs {
		record, err := readCacheRecord[usageRecord](usageFilePath(hubDir, id))
		if err != nil {
			return nil, fmt.Errorf("read the usage record in %s: %w", hubDir, err)
		}
		if len(record.Windows) == 0 {
			continue
		}
		readAt := int64(0)
		for _, window := range record.Windows {
			readAt = max(readAt, window.ReadAt)
		}
		if readAt > newestAt {
			newest, newestAt = record.Windows, readAt
		}
	}
	return newest, nil
}

// knownHubAccountDirs returns the Claude account directory of every hub the machine's hub record names,
// and the told worktree's own account directory, each once.
// Inside an area it returns only the told worktree's own.
func (c *Claude) knownHubAccountDirs() ([]string, error) {
	dirs, err := c.recordedHubAccountDirs()
	if err != nil {
		return nil, err
	}
	if own := c.worktree.AccountDir; own != "" && !slices.Contains(dirs, own) {
		dirs = append(dirs, own)
	}
	return dirs, nil
}

// recordedHubAccountDirs returns the Claude account directory of every hub that the machine's hub record names.
// That record sits under the per-user lym state directory.
// It leaves out every area hub, whose files its agents write.
// Inside an area it returns none:
// the area grants no write on another hub's files, and reading a usage record takes a lock file beside it.
func (c *Claude) recordedHubAccountDirs() ([]string, error) {
	_, inside, err := c.areaConfigDir(defaultAreaAccount)
	if err != nil || inside {
		return nil, err
	}
	stateDir, err := c.userStateDir()
	if err != nil {
		return nil, err
	}
	records, err := hubregistry.Open(stateDir)
	if err != nil {
		return nil, fmt.Errorf("claudeengine: open the machine's hub record: %w", err)
	}
	hubs, err := records.Live()
	if err != nil {
		return nil, fmt.Errorf("claudeengine: read the machine's hub record: %w", err)
	}
	dirs := make([]string, 0, len(hubs))
	for _, hub := range hubs {
		area, err := records.IsAreaHub(hub.HubPath)
		if err != nil {
			return nil, fmt.Errorf("claudeengine: tell whether %s is an area hub: %w", hub.HubPath, err)
		}
		if area {
			continue
		}
		dirs = append(dirs, fabriclayout.ClaudeAccountsDir(hub.HubPath))
	}
	return dirs, nil
}

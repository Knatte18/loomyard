// sessionledger.go keeps the machine-wide session ledger and each account's sample log.
// A status line call that names its launch stamps the launch's entry in the ledger.
// It also appends a sample of its account's windows and active launches to the account's sample log.
// The sample log is written only while the ledger's lock is held.
// A reader of both under the ledger's lock sees them agree.

package claudeengine

import (
	"cmp"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/lymdirs"
)

const (
	// activeSpan is how recent a launch's last activity must be for the launch to count as active.
	activeSpan = 10 * time.Minute
	// sampleSpacing is the longest a sample log goes without a sample while its account's reading holds still.
	// A launch's status line also runs on a timer of this spacing.
	// That timer paces the session beat too,
	// so the spacing must stay shorter than the age at which a reader takes the beat as stale.
	sampleSpacing = time.Minute
	// ledgerPruneAge is the age past which a ledger entry's last activity and newest call are pruned on write.
	// A sample's time, a reservation's and a pick record's are pruned past the same age.
	ledgerPruneAge = 24 * time.Hour
)

// sessionLedger is the machine-wide record of the launches whose status line has run.
// It also holds the sessions reserved on an account ahead of their launch, the account picks,
// and the fresh launches that wait for account room.
type sessionLedger struct {
	// Launches maps a launch's id to its entry.
	Launches map[string]ledgerEntry `json:"launches"`
	// Reservations maps a reservation's id to it.
	Reservations map[string]reservation `json:"reservations,omitempty"`
	// Picks holds each account pick's record, oldest first.
	Picks []pickRecord `json:"picks,omitempty"`
	// LaunchWaits holds each fresh launch that waits for account room, one per worktree of a hub.
	LaunchWaits []launchWait `json:"launch_waits,omitempty"`
}

// pruneRecords drops the reservations and pick records written more than ledgerPruneAge before now.
// It also drops each launch wait whose launch stopped asking.
func (l *sessionLedger) pruneRecords(now time.Time) {
	maps.DeleteFunc(l.Reservations, func(_ string, held reservation) bool { return now.Sub(held.At) > ledgerPruneAge })
	l.Picks = slices.DeleteFunc(l.Picks, func(held pickRecord) bool { return now.Sub(held.At) > ledgerPruneAge })
	l.LaunchWaits = slices.DeleteFunc(l.LaunchWaits, func(held launchWait) bool { return held.lapsed(now) })
}

// ledgerEntry is one launch of the session ledger.
type ledgerEntry struct {
	// Account is the account number the launch runs under, in decimal.
	Account string `json:"account"`
	// Hub is the path of the hub the launch runs in; empty for a launch outside any hub.
	Hub string `json:"hub,omitempty"`
	// Kind is the kind of session: a run's row name, `orch`, `operator`, or the role name.
	Kind string `json:"kind"`
	// Model is the model key the launch resolved.
	Model string `json:"model"`
	// LastActivity is the time of the launch's newest activity, the zero time when none was ever read.
	LastActivity time.Time `json:"last_activity,omitzero"`
	// StampedAt is the time of the launch's newest status line call.
	// It keeps an entry whose activity was never read from being pruned at once.
	StampedAt time.Time `json:"stamped_at,omitzero"`
}

// lastSeen returns the later of the entry's last activity and its newest status line call.
func (entry ledgerEntry) lastSeen() time.Time {
	if entry.StampedAt.After(entry.LastActivity) {
		return entry.StampedAt
	}
	return entry.LastActivity
}

// sampleLog is one account's record of its usage over time.
type sampleLog struct {
	// Samples holds the samples oldest first.
	Samples []usageSample `json:"samples"`
}

// usageSample is one account's usage at one time and the launches burning it then.
type usageSample struct {
	// At is the time the sample was taken.
	At time.Time `json:"at"`
	// Windows maps a window name, `five_hour` or `seven_day`, to its reading.
	Windows map[string]sampleWindow `json:"windows"`
	// Active holds the kind and model of each launch on the account that was active at the time, one per launch.
	Active []activeLaunch `json:"active"`
}

// sampleWindow is one usage window of a sample.
type sampleWindow struct {
	// UsedPercentage is the share of the window's allowance used.
	UsedPercentage float64 `json:"used_percentage"`
	// ResetsAt is the Unix time in seconds at which the window resets.
	ResetsAt int64 `json:"resets_at"`
}

// activeLaunch is the kind and model of a launch active at a sample's time.
type activeLaunch struct {
	Kind  string `json:"kind"`
	Model string `json:"model"`
}

// ledgerPath returns the path of the session ledger in the machine-wide Claude account directory dir.
func ledgerPath(dir string) string {
	return filepath.Join(dir, lymdirs.ClaudeLedgerFileName)
}

// samplePath returns the path of the sample log in dir of the account id names.
func samplePath(dir, id string) string {
	return filepath.Join(dir, lymdirs.ClaudeSamplesDirName, id+".json")
}

// recordLaunch stamps launch with entry in the session ledger in dir, and samples the account's windows.
// Both happen under one hold of the ledger's lock.
// The launch's last activity and call time never move back.
// Every other entry whose last activity and newest call both lie more than ledgerPruneAge before now is pruned,
// and its launch's cached status line in dir is removed.
// So is every file of dir's status line cache directory last written that long ago.
// So are the reservations and pick records older than that.
// The first stamp that carries activity drops the launch's reservation, since only then does the launch count as active.
// With sampling set and a reading in the account's usage record in dir, it appends a sample of that record's windows.
// The record is read under the ledger's lock, so samples of one account appear in the order the lock admits them.
// It appends none when the log's last sample holds the same windows and lies less than sampleSpacing before now.
// It also appends none when the log's last sample lies after now.
// The sample's active launches are the ledger's entries on the account whose last activity lies within activeSpan of now.
// Samples older than ledgerPruneAge are pruned.
func recordLaunch(dir, launch string, entry ledgerEntry, sampling bool, now time.Time) error {
	return updateCacheRecord(ledgerPath(dir), func(ledger sessionLedger) (sessionLedger, error) {
		if ledger.Launches == nil {
			ledger.Launches = map[string]ledgerEntry{}
		}
		entry.StampedAt = now
		if held, ok := ledger.Launches[launch]; ok {
			if held.LastActivity.After(entry.LastActivity) {
				entry.LastActivity = held.LastActivity
			}
			if held.StampedAt.After(entry.StampedAt) {
				entry.StampedAt = held.StampedAt
			}
		}
		for id, held := range ledger.Launches {
			if id != launch && now.Sub(held.lastSeen()) > ledgerPruneAge {
				delete(ledger.Launches, id)
				removeStatusLineCache(dir, id)
			}
		}
		sweepStatusLineCaches(dir, now)
		ledger.Launches[launch] = entry
		if !entry.LastActivity.IsZero() {
			delete(ledger.Reservations, launch)
		}
		ledger.pruneRecords(now)
		if !sampling {
			return ledger, nil
		}
		stored, err := readCacheRecord[usageRecord](usageFilePath(dir, entry.Account))
		if err != nil {
			return ledger, fmt.Errorf("read the usage record of account %s: %w", entry.Account, err)
		}
		windows := stored.Windows
		if len(windows) == 0 {
			return ledger, nil
		}
		sample := usageSample{At: now, Windows: make(map[string]sampleWindow, len(windows)), Active: activeLaunches(ledger, entry.Account, now)}
		for name, window := range windows {
			sample.Windows[name] = sampleWindow{UsedPercentage: window.UsedPercentage, ResetsAt: window.ResetsAt}
		}
		return ledger, appendSample(samplePath(dir, entry.Account), sample)
	})
}

// activeOn reports whether the launch runs under account and is active at now: its last activity lies within activeSpan.
func (entry ledgerEntry) activeOn(account string, now time.Time) bool {
	return entry.Account == account && !entry.LastActivity.IsZero() && now.Sub(entry.LastActivity) <= activeSpan
}

// activeLaunches returns the kind and model of each active launch in ledger on account.
// A launch is active when its last activity lies within activeSpan of now.
// They are ordered by kind, then model.
func activeLaunches(ledger sessionLedger, account string, now time.Time) []activeLaunch {
	active := []activeLaunch{}
	for _, entry := range ledger.Launches {
		if entry.activeOn(account, now) {
			active = append(active, activeLaunch{Kind: entry.Kind, Model: entry.Model})
		}
	}
	slices.SortFunc(active, func(a, b activeLaunch) int {
		return cmp.Or(strings.Compare(a.Kind, b.Kind), strings.Compare(a.Model, b.Model))
	})
	return active
}

// appendSample appends sample to the sample log at path under the log's own lock.
// It prunes the samples older than ledgerPruneAge.
// It appends nothing when the log's last sample lies after sample, which keeps the log oldest first.
// It appends nothing when the log's last sample holds the same windows and lies less than sampleSpacing before sample.
func appendSample(path string, sample usageSample) error {
	return updateCacheRecord(path, func(log sampleLog) (sampleLog, error) {
		log.Samples = slices.DeleteFunc(log.Samples, func(held usageSample) bool { return sample.At.Sub(held.At) > ledgerPruneAge })
		if count := len(log.Samples); count > 0 {
			last := log.Samples[count-1]
			if last.At.After(sample.At) {
				return log, nil
			}
			if maps.Equal(last.Windows, sample.Windows) && sample.At.Sub(last.At) < sampleSpacing {
				return log, nil
			}
		}
		log.Samples = append(log.Samples, sample)
		return log, nil
	})
}

// launchActivity returns the time of a launch's last activity.
// With a stamp path it is the modification time of that activity stamp.
// Without one it is the newest modification time of the transcript at transcriptPath and of its subagents' transcripts.
// Those sit in the `subagents` directory under the directory named as the transcript without its `.jsonl`.
// A file that does not stat adds nothing, so a launch with none reads as the zero time.
func launchActivity(stampPath, transcriptPath string) time.Time {
	if stampPath != "" {
		return modTime(stampPath)
	}
	if transcriptPath == "" {
		return time.Time{}
	}
	newest := modTime(transcriptPath)
	subagents := filepath.Join(strings.TrimSuffix(transcriptPath, ".jsonl"), subagentsDirName)
	entries, err := os.ReadDir(subagents)
	if err != nil {
		return newest
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		if at := modTime(filepath.Join(subagents, entry.Name())); at.After(newest) {
			newest = at
		}
	}
	return newest
}

// modTime returns the modification time of the file at path, the zero time when it does not stat.
func modTime(path string) time.Time {
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

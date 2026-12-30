// ledger.go reads and writes the ledger's entries and the hub's last milestone.

package pushledger

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
)

const (
	ledgerLockName    = "ledger.lock"
	milestoneFileName = "milestone.json"
	entrySuffix       = ".json"
	lockSuffix        = ".lock"
	// retiredClearFileName is a hub-wide time file that ledgers on existing machines may still hold.
	// No code writes or reads it, and it is no entry.
	retiredClearFileName = "clear.json"
)

// Key names one push target of a hub.
type Key string

const (
	// BoardKey is the target of the board's branch.
	BoardKey Key = "board"
	// LandingKey is the landing target of the prime's code branch.
	LandingKey Key = "landing"
)

// RecordsKey returns the key of the prime's or a pair's target: the base name of its records worktree.
func RecordsKey(recordsWorktree string) Key {
	return Key(filepath.Base(recordsWorktree))
}

// Entry is what the ledger holds of one target.
type Entry struct {
	// Worktree is the target's code worktree path, empty for the board.
	Worktree string `json:"worktree,omitempty"`
	// Slug names the run the target belongs to.
	Slug string `json:"slug,omitempty"`
	// FirstOwed is when the oldest work the target's push still owes became owed, or earlier; zero while no push is owed.
	// A landed push that leaves work behind moves it to the time that attempt fell due.
	// Every commit made before then went with the push.
	FirstOwed time.Time `json:"first_owed,omitzero"`
	// LastAttempt is when the push was last tried.
	LastAttempt time.Time `json:"last_attempt,omitzero"`
	// IntervalS is the push interval in force, in seconds.
	IntervalS int `json:"interval_s,omitempty"`
	// PushNow asks the target's pusher to push without waiting out the interval.
	PushNow bool `json:"push_now,omitempty"`
	// TakeoverFailedAt is when a pusher last found the target's lock holder stalled and could not end it.
	TakeoverFailedAt time.Time `json:"takeover_failed_at,omitzero"`
	// Declined says why no pusher pushes the target while its push stays owed, empty while a pusher serves it.
	// A stop of the pre-push check stays until an attempt passes the check.
	Declined string `json:"declined,omitempty"`
	// CheckStop marks a Declined that is the stop of the pre-push check.
	// Such a stop holds the target's pusher while a pause of its run stands.
	CheckStop bool `json:"check_stop,omitempty"`
	// LastFailure is the failure of the last push attempt or of the pusher that ended on it, empty once a push lands.
	LastFailure string `json:"last_failure,omitempty"`
	// Rescues are the rescue branches on origin that carry the target's tips while origin cannot take one of its branches.
	// It holds one per repository side, and each is pushed again on every attempt of the target.
	Rescues []fabriclayout.Rescue `json:"rescues,omitempty"`
	// Landings are the landings on the target's branch that are not yet pushed, in landing order.
	Landings []Landing `json:"landings,omitempty"`
	// HeldRecords is the records commit a dropped landing leaves held on the run's own pair target until the pair goes.
	HeldRecords string `json:"held_records,omitempty"`
	// Dropped maps each run whose landing was dropped from a parent target to its landing commit.
	// A run stays listed while that commit stands on the parent past origin, so no read turns it back into a landing.
	Dropped map[string]string `json:"dropped,omitempty"`
	// HandOvers maps each run still to be handed over, its landing gone from a parent target, to its owner machine.
	HandOvers map[string]string `json:"hand_overs,omitempty"`
}

// Owed reports whether the entry has a push still to make: it holds landings or a first-owed time.
func (e Entry) Owed() bool {
	return len(e.Landings) > 0 || !e.FirstOwed.IsZero()
}

// OwedSince returns when the oldest work the entry's push still owes became owed.
// It is the earlier of the first-owed time and the oldest landing, zero when the entry records neither.
func (e Entry) OwedSince() time.Time {
	since := e.FirstOwed
	for _, landing := range e.Landings {
		since = earliest(since, landing.At)
	}
	return since
}

// Landing is one run's landing on a parent branch whose push is still owed.
type Landing struct {
	// Run is the landed run's slug.
	Run string `json:"run"`
	// Tip is the parent tip the landing made.
	Tip string `json:"tip"`
	// RecordsCommit is the run's records commit that its pair target holds back while the landing stands.
	RecordsCommit string `json:"records_commit,omitempty"`
	// ParentBranch is the branch landed on.
	ParentBranch string `json:"parent_branch"`
	// At is when the run landed.
	At time.Time `json:"at"`
}

// timeRecord is the hub file holding its last milestone.
type timeRecord struct {
	At time.Time `json:"at"`
}

// ledgerDir returns the directory of the hub's ledger.
func ledgerDir(hubPath string) string {
	return filepath.Join(fabriclayout.HubScratchDir(hubPath), lymdirs.PushLedgerDirName)
}

// EntryPath returns the file of the target key in the hub's ledger.
func EntryPath(hubPath string, key Key) string {
	return filepath.Join(ledgerDir(hubPath), url.PathEscape(string(key))+entrySuffix)
}

// Read returns the entry of key, reporting false when the ledger holds none.
func Read(hubPath string, key Key) (Entry, bool, error) {
	path := EntryPath(hubPath, key)
	entry, found, err := state.ReadJSON[Entry](path, path+lockSuffix)
	if err != nil {
		return Entry{}, false, fmt.Errorf("read the push ledger entry %s: %w", key, err)
	}
	return entry, found, nil
}

// Update replaces the entry of key with what mutate makes of it, or removes it when mutate answers keep false.
// The ledger lock is held across the read, mutate and the write, so mutate must not write the ledger itself.
// An error from mutate writes nothing.
func Update(hubPath string, key Key, mutate func(cur Entry, found bool) (next Entry, keep bool, err error)) error {
	dir := ledgerDir(hubPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create the push ledger: %w", err)
	}
	held, err := lock.AcquireWriteLock(filepath.Join(dir, ledgerLockName))
	if err != nil {
		return fmt.Errorf("lock the push ledger: %w", err)
	}
	defer held.Release()

	cur, found, err := Read(hubPath, key)
	if err != nil {
		return err
	}
	next, keep, err := mutate(cur, found)
	if err != nil {
		return err
	}

	path := EntryPath(hubPath, key)
	if keep {
		if err := state.WriteJSON(path, path+lockSuffix, next); err != nil {
			return fmt.Errorf("write the push ledger entry %s: %w", key, err)
		}
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the push ledger entry %s: %w", key, err)
	}
	return nil
}

// List returns every entry of the hub's ledger by key, read as one snapshot.
func List(hubPath string) (map[Key]Entry, error) {
	dir := ledgerDir(hubPath)
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return map[Key]Entry{}, nil
	}
	held, err := lock.AcquireReadLock(filepath.Join(dir, ledgerLockName))
	if err != nil {
		return nil, fmt.Errorf("lock the push ledger: %w", err)
	}
	defer held.Release()
	return readEntries(hubPath)
}

// readEntries reads every entry file of an existing ledger directory.
// The caller holds the ledger lock.
func readEntries(hubPath string) (map[Key]Entry, error) {
	keys, err := entryKeys(hubPath)
	if err != nil {
		return nil, err
	}
	entries := map[Key]Entry{}
	for _, key := range keys {
		entry, found, err := Read(hubPath, key)
		if err != nil {
			return nil, err
		}
		if found {
			entries[key] = entry
		}
	}
	return entries, nil
}

// entryKeys returns the key of every entry file of an existing ledger directory, decoding none.
// The caller holds the ledger lock.
func entryKeys(hubPath string) ([]Key, error) {
	files, err := os.ReadDir(ledgerDir(hubPath))
	if err != nil {
		return nil, fmt.Errorf("list the push ledger: %w", err)
	}
	var keys []Key
	for _, file := range files {
		name, isEntry := strings.CutSuffix(file.Name(), entrySuffix)
		if !isEntry || file.Name() == retiredClearFileName || file.Name() == milestoneFileName {
			continue
		}
		unescaped, err := url.PathUnescape(name)
		if err != nil {
			return nil, fmt.Errorf("read the push ledger file name %s: %w", file.Name(), err)
		}
		keys = append(keys, Key(unescaped))
	}
	return keys, nil
}

// MilestonePath returns the file holding the hub's last milestone.
func MilestonePath(hubPath string) string {
	return filepath.Join(ledgerDir(hubPath), milestoneFileName)
}

// MarkMilestone records at as the hub's last milestone, a point at which every owed target of the hub pushes.
// A time at or before the recorded one leaves the record as it is, so the milestone only moves forward.
func MarkMilestone(hubPath string, at time.Time) error {
	dir := ledgerDir(hubPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create the push ledger: %w", err)
	}
	held, err := lock.AcquireWriteLock(filepath.Join(dir, ledgerLockName))
	if err != nil {
		return fmt.Errorf("lock the push ledger: %w", err)
	}
	defer held.Release()

	last, err := LastMilestone(hubPath)
	if err != nil || !at.After(last) {
		return err
	}
	path := MilestonePath(hubPath)
	if err := state.WriteJSON(path, path+lockSuffix, timeRecord{At: at}); err != nil {
		return fmt.Errorf("write the push ledger's milestone: %w", err)
	}
	return nil
}

// LastMilestone returns the hub's last milestone, zero when none was marked.
func LastMilestone(hubPath string) (time.Time, error) {
	path := MilestonePath(hubPath)
	record, _, err := state.ReadJSON[timeRecord](path, path+lockSuffix)
	if err != nil {
		return time.Time{}, fmt.Errorf("read the push ledger's milestone: %w", err)
	}
	return record.At, nil
}

// OwedTips returns the parent tip of each landing standing on key, in landing order.
func OwedTips(hubPath string, key Key) ([]string, error) {
	entry, _, err := Read(hubPath, key)
	if err != nil {
		return nil, err
	}
	var tips []string
	for _, landing := range entry.Landings {
		tips = append(tips, landing.Tip)
	}
	return tips, nil
}

// HeldRecordsCommit returns the records commit of the run slug that no push may yet carry.
// It is the commit of the run's oldest standing landing on any target.
// With no standing landing, it is the one a dropped landing left held on the run's own entry.
// held is false when the run has none.
func HeldRecordsCommit(hubPath, slug string) (commit string, held bool, err error) {
	entries, err := List(hubPath)
	if err != nil {
		return "", false, err
	}
	var oldest *Landing
	for _, entry := range entries {
		for _, landing := range entry.Landings {
			if landing.Run == slug && (oldest == nil || landing.At.Before(oldest.At)) {
				oldest = &landing
			}
		}
	}
	if oldest != nil {
		return oldest.RecordsCommit, oldest.RecordsCommit != "", nil
	}
	for _, entry := range entries {
		if entry.Slug == slug && entry.HeldRecords != "" {
			return entry.HeldRecords, true, nil
		}
	}
	return "", false, nil
}

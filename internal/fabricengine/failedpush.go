// failedpush.go holds the failed-push record, one machine-local file per repository side and branch.
// It also holds the once-per-episode notice to the orch.

package fabricengine

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"sync/atomic"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
)

// PushNotifier posts notice to the orch of the hub at hubPath and reports whether the mail was posted.
// A notifier reporting false, because no orch is recorded, leaves the failure to be mailed by a later one.
type PushNotifier func(hubPath string, notice fabriclayout.PushNotice) (posted bool, err error)

var installedPushNotifier atomic.Pointer[PushNotifier]

// InstallPushNotifier stores n as the process's push notifier and returns a function that reinstates the previous one.
func InstallPushNotifier(n PushNotifier) (restore func()) {
	previous := installedPushNotifier.Swap(&n)
	return func() { installedPushNotifier.Store(previous) }
}

// installedNotifier returns the process's installed push notifier, nil when none is installed.
func installedNotifier() PushNotifier {
	if n := installedPushNotifier.Load(); n != nil {
		return *n
	}
	return nil
}

// notifier returns o.Notifier, or the process's installed push notifier when o.Notifier is nil.
func (o SyncOptions) notifier() PushNotifier {
	if o.Notifier != nil {
		return o.Notifier
	}
	return installedNotifier()
}

// failedPushDir returns the directory of the failed-push records of the hub at hubPath.
func failedPushDir(hubPath string) string {
	return filepath.Join(fabriclayout.HubScratchDir(hubPath), lymdirs.FailedPushDirName)
}

// failedPushPath returns the record file for a repository side and branch, path-escaping the branch.
func failedPushPath(hubPath, repo, branch string) string {
	return filepath.Join(failedPushDir(hubPath), repo+"__"+url.PathEscape(branch)+".json")
}

// failedPushLockPath returns the lock file of the record file at path.
func failedPushLockPath(path string) string {
	return path + ".lock"
}

// RecordPushFailure writes f as the failed-push record of its repository side and branch under the record's lock.
// The record is marked notified only when the installed notifier reports the mail posted;
// a notifier error is logged and leaves it unnotified, so the next failure mails again.
func RecordPushFailure(hubPath string, f fabriclayout.FailedPush, now time.Time) error {
	return recordPushFailure(hubPath, f, now, installedNotifier())
}

// recordPushFailure is RecordPushFailure with an explicit notifier; a nil notify mails nothing.
func recordPushFailure(hubPath string, f fabriclayout.FailedPush, now time.Time, notify PushNotifier) error {
	path := failedPushPath(hubPath, f.Repo, f.Branch)
	return state.UpdateJSON(path, failedPushLockPath(path), func(cur fabriclayout.FailedPush, found bool) (fabriclayout.FailedPush, error) {
		merged, due := fabriccore.MergeFailedPush(cur, found, f, now)
		if !due || notify == nil {
			return merged, nil
		}
		notice := fabriccore.FailedPushNotice(merged, verbDirsOf(merged.RepoPath, merged.CodeWorktree))
		posted, err := notify(hubPath, notice)
		if err != nil {
			logger.Warn("fabricengine: failed-push notice not posted", "repo", merged.Repo, "branch", merged.Branch, "error", err)
			return merged, nil
		}
		merged.Notified = posted
		return merged, nil
	})
}

// readFailedPush returns the failed-push record of a repository side and branch, and reports whether one exists.
func readFailedPush(hubPath, repo, branch string) (fabriclayout.FailedPush, bool, error) {
	path := failedPushPath(hubPath, repo, branch)
	record, found, err := state.ReadJSON[fabriclayout.FailedPush](path, failedPushLockPath(path))
	if err != nil {
		return fabriclayout.FailedPush{}, false, fmt.Errorf("read failed-push record %s: %w", filepath.Base(path), err)
	}
	return record, found, nil
}

// ClearPushFailure removes the failed-push record of a repository side and branch, and does nothing when none exists.
// It waits while that record is being written.
func ClearPushFailure(hubPath, repo, branch string) error {
	path := failedPushPath(hubPath, repo, branch)
	// A record is written under its lock, whose file stays, so with no lock file no write is under way.
	if lockPath := failedPushLockPath(path); pathPresent(lockPath) {
		held, err := acquireHookedLock(context.Background(), lockPath)
		if err != nil {
			return fmt.Errorf("lock the failed-push record to clear it: %w", err)
		}
		defer func() { _ = held.Release() }()
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("clear failed-push record: %w", err)
	}
	return nil
}

// ListFailedPushes returns every failed-push record of the hub sorted by repository side and branch.
// A hub with no records returns none.
func ListFailedPushes(hubPath string) ([]fabriclayout.FailedPush, error) {
	dir := failedPushDir(hubPath)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("list failed-push records: %w", err)
	}
	var records []fabriclayout.FailedPush
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		record, found, err := state.ReadJSON[fabriclayout.FailedPush](path, failedPushLockPath(path))
		if err != nil {
			return nil, fmt.Errorf("read failed-push record %s: %w", entry.Name(), err)
		}
		if found {
			records = append(records, record)
		}
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].Repo != records[j].Repo {
			return records[i].Repo < records[j].Repo
		}
		return records[i].Branch < records[j].Branch
	})
	return records, nil
}

// FailedPushesOwedBy returns the failed-push records that hold the run slug's push owed, newest last-seen first.
func FailedPushesOwedBy(hubPath, slug string) ([]fabriclayout.FailedPush, error) {
	records, err := ListFailedPushes(hubPath)
	if err != nil {
		return nil, err
	}
	return fabriccore.OwedBy(records, slug), nil
}

// FailedPushFields renders the hub's failed-push records as envelope rows.
// A hub with no records returns an empty list, never nil, so the field prints as [].
func FailedPushFields(hubPath string) ([]map[string]any, error) {
	records, err := ListFailedPushes(hubPath)
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]any, 0, len(records))
	for _, record := range records {
		rows = append(rows, map[string]any{
			"repo":        record.Repo,
			"branch":      record.Branch,
			"class":       string(record.Class),
			"error":       record.Error,
			"first_seen":  record.FirstSeen.Format(time.RFC3339),
			"last_seen":   record.LastSeen.Format(time.RFC3339),
			"count":       record.Count,
			"notified":    record.Notified,
			"way_forward": FailedPushWayForward(record),
		})
	}
	return rows, nil
}

// lymVerbDir returns the anchored directory a lym verb of the code worktree at worktreeRoot must run in.
// The directory follows the current anchor, also for a record written before an anchor change.
// A worktree with no readable marker runs its verbs at the root; an empty worktreeRoot stays empty.
func lymVerbDir(worktreeRoot string) string {
	if worktreeRoot == "" {
		return ""
	}
	l, err := lymcwd.NamedWorktree(filepath.Dir(worktreeRoot), filepath.Base(worktreeRoot))
	if err != nil {
		logger.Warn("fabricengine: anchor of a way forward's worktree not read, the way forward names its root", "worktree", worktreeRoot, "error", err)
		return worktreeRoot
	}
	return l.AnchorPath()
}

// verbDirsOf returns, for each non-empty path in worktrees, the directory a lym verb of that worktree must run in.
func verbDirsOf(worktrees ...string) fabriccore.VerbDirs {
	dirs := fabriccore.VerbDirs{}
	for _, worktree := range worktrees {
		if worktree != "" {
			dirs[worktree] = lymVerbDir(worktree)
		}
	}
	return dirs
}

// FailedPushWayForward returns the runnable way forward for a failed push, by repository side and class.
func FailedPushWayForward(f fabriclayout.FailedPush) string {
	return fabriccore.FailedPushWayForward(f, verbDirsOf(f.RepoPath, f.CodeWorktree))
}

// codeDivergedWayForward returns the way forward for a diverged code branch.
// unmade names the commits on origin's branch that this machine did not make.
func codeDivergedWayForward(worktree, branch string, prime bool, unmade ...string) string {
	return fabriccore.CodeDivergedWayForward(worktree, branch, prime, verbDirsOf(worktree), unmade...)
}

// CodeDivergedWayForward returns the merge and the push that settle branch, the pair's code branch.
// Origin's branch of that name must hold commits it lacks.
func (f *Fabric) CodeDivergedWayForward(branch string) (string, error) {
	prime, err := f.isPrime()
	if err != nil {
		return "", err
	}
	return codeDivergedWayForward(f.warpPath, branch, prime), nil
}

// CodePushStep returns the push that sends the pair's code branch to origin, with the directory it runs in.
func (f *Fabric) CodePushStep() (string, error) {
	prime, err := f.isPrime()
	if err != nil {
		return "", err
	}
	push := fabriclayout.FailedPush{Repo: fabriclayout.RepoCode, RepoPath: f.warpPath, Prime: prime}
	return fabriccore.PushStep(push, verbDirsOf(f.warpPath)), nil
}

// isPrime reports whether the pair is the hub's prime.
func (f *Fabric) isPrime() (bool, error) {
	location, err := f.hubLocation()
	if err != nil {
		return false, err
	}
	return IsPrimeWorktree(location)
}

// rewoundWayForward returns the way forward for a code branch that origin rewound to originHead.
// dropped holds the commits the rewind removed from origin.
func rewoundWayForward(worktree, branch, originHead string, dropped []string) string {
	return fabriccore.RewoundWayForward(worktree, branch, originHead, dropped, verbDirsOf(worktree))
}

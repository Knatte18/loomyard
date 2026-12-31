// removallog.go keeps an anchor's removal log, which says who removed each strand and why.
// The log lies beside the strand identity records, outside every worktree, and outlives them.

package reedengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
)

// maxRecordedRemovals is how many removals a log keeps; the oldest go first.
const maxRecordedRemovals = 200

// strandRemoval records the removal of one strand.
type strandRemoval struct {
	GUID string `json:"guid"`
	// RemovedAt is the time of the removal in RFC 3339, in UTC.
	RemovedAt string `json:"removedAt"`
	// By is the full name of the strand whose process removed this one; empty when that process ran in no strand.
	By string `json:"by,omitempty"`
	// PID is the process id of the removing process.
	PID int `json:"pid"`
	// Command is the removing process's program name and the words that follow it.
	// It ends at the first flag or the first word holding anything but lowercase letters and hyphens.
	Command string `json:"command"`
	// Reason says why the strand was removed.
	Reason string `json:"reason"`
}

// String returns the removal as a clause for an error.
func (r strandRemoval) String() string {
	by := "a process outside every strand"
	if r.By != "" {
		by = "strand " + r.By
	}
	return fmt.Sprintf("it was removed at %s by %s (pid %d, command %q): %s", r.RemovedAt, by, r.PID, r.Command, r.Reason)
}

// removalLog is the removals recorded for one anchor, oldest first.
type removalLog struct {
	Removals []strandRemoval `json:"removals"`
}

// removalLogPaths returns this engine's removal log and the lock beside it.
func (e *Engine) removalLogPaths() (string, string, error) {
	dir, err := e.identityDir()
	if err != nil {
		return "", "", err
	}
	path := filepath.Join(dir, lymdirs.ReedRemovalLogFileName)
	return path, path + identityLockSuffix, nil
}

// settleRemovalLocked records that this process removed the strands guids for reason, and deletes their identity records.
// The caller must first have saved a strand table without them.
func (e *Engine) settleRemovalLocked(guids []string, reason string) {
	e.logRemovalLocked(guids, reason)
	e.deleteStrandIdentitiesLocked(guids)
}

// logRemovalLocked records that this process removed the strands guids for reason.
// A failure is only logged, at Warn.
func (e *Engine) logRemovalLocked(guids []string, reason string) {
	if len(guids) == 0 {
		return
	}
	path, lockPath, err := e.removalLogPaths()
	if err == nil {
		err = state.UpdateJSON(path, lockPath, func(log removalLog, _ bool) (removalLog, error) {
			for _, guid := range guids {
				log.Removals = append(log.Removals, strandRemoval{
					GUID:      guid,
					RemovedAt: time.Now().UTC().Format(time.RFC3339),
					By:        os.Getenv(agentname.StrandNameEnv),
					PID:       os.Getpid(),
					Command:   commandVerb(os.Args),
					Reason:    reason,
				})
			}
			log.Removals = log.Removals[max(0, len(log.Removals)-maxRecordedRemovals):]
			return log, nil
		})
	}
	if err != nil {
		logger.Warn("reed: the removal of strands could not be recorded", "strands", guids, "reason", reason, "err", err)
	}
}

// recordedRemoval returns the recorded removal of the strand guid, and reports whether there is one.
func (e *Engine) recordedRemoval(guid string) (strandRemoval, bool, error) {
	path, lockPath, err := e.removalLogPaths()
	if err != nil {
		return strandRemoval{}, false, err
	}
	log, _, err := state.ReadJSON[removalLog](path, lockPath)
	if err != nil {
		return strandRemoval{}, false, err
	}
	for _, removal := range log.Removals {
		if removal.GUID == guid {
			return removal, true, nil
		}
	}
	return strandRemoval{}, false, nil
}

// deleteIdentityRecordsLocked deletes every identity record of this engine's anchor and keeps its removal log.
func (e *Engine) deleteIdentityRecordsLocked() error {
	dir, err := e.identityDir()
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("list the strand identity directory %s: %w", dir, err)
	}
	var failures []error
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), lymdirs.ReedRemovalLogFileName) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// commandVerb returns the program name of the command line args and the words that follow it.
// It ends at the first flag or the first word holding anything but lowercase letters and hyphens,
// so a one-word argument of that form is kept.
func commandVerb(args []string) string {
	words := []string{filepath.Base(args[0])}
	for _, arg := range args[1:] {
		if arg == "" || strings.HasPrefix(arg, "-") || strings.Trim(arg, "abcdefghijklmnopqrstuvwxyz-") != "" {
			break
		}
		words = append(words, arg)
	}
	return strings.Join(words, " ")
}

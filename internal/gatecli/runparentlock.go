// runparentlock.go finds the task slug of a pair,
// and whether a run of that slug holds a live parent lock.

package gatecli

import (
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/parentlock"
)

// originSlug returns the task slug that the pair's fabric origin record names for location.
// It returns "" for the prime and for a pair with no record.
func originSlug(location *lymcwd.Location) string {
	_, found, err := fabricengine.ReadOrigin(location)
	if err != nil {
		logger.Warn("could not read the fabric origin record, so the task has no known slug", "cause", err)
		return ""
	}
	if !found {
		return ""
	}
	return location.WorktreeName
}

// holdsParentLock reports whether the run of slug holds a live parent lock of location's hub.
// A slug of "" holds none;
// a lock store that cannot be read is only logged and reads as held by none.
func holdsParentLock(location *lymcwd.Location, slug string) bool {
	if slug == "" {
		return false
	}
	store := &parentlock.Store{Dir: parentlock.Dir(fabriclayout.BoltDir(location.HubPath))}
	held, err := store.HeldBy(slug)
	if err != nil {
		logger.Warn("gate test: could not read the parent locks; the call takes its slots as a run holding none", "cause", err)
		return false
	}
	return held
}

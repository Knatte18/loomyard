// landfriction.go implements the Land row's hand-off of the run's friction notes to the hub friction directory.
// It also owns the per-run mark listing the notes already handed on.

package battenshed

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// frictionLockWaitBound is how long the hand-off waits for the hub friction lock before it gives up with a warning.
const frictionLockWaitBound = 10 * time.Minute

// frictionHandedFileSuffix is the fixed suffix of the mark listing the friction notes the row has handed on.
// The mark's file name is the row's name followed by this suffix, and it holds one note name per line.
const frictionHandedFileSuffix = "-friction-handed"

// FrictionHandOff carries the seams with which the Land row hands the run's friction notes on.
type FrictionHandOff struct {
	// Enabled reports whether the run's friction reflection is on; the hand-off runs only when it is.
	// It must be set whenever Copy is.
	Enabled func() (bool, error)
	// Copy copies the run's live friction notes into the run's subdirectory of the hub friction directory.
	// It copies neither the reflection report nor a note named in skip.
	// It calls handed with each note's name once the note is in place.
	Copy func(skip []string, handed func(name string)) error
	// Lock is the hub friction directory's lock, acquired without blocking and held for the copy.
	Lock PrimeLock
}

// handOffFriction copies the run's live friction notes the mark lacks to the hub friction directory.
// It runs only when the seam is wired and the run's reflection is on.
// It waits for the hub friction lock as for the land lock, for at most frictionLockWaitBound.
// Every name the copy puts in place is added to the mark at once, so a resume repeats no copy.
// A failed read, a wait given up and a failed copy only warn: the reflection never changes a run's outcome.
// A non-empty pauseReason is a pause honoured during the wait.
// A non-nil err is the cancelled-during-run diagnosis.
func (p *landProducer) handOffFriction(ctx context.Context) (pauseReason string, err error) {
	handOff := p.deps.FrictionHandOff
	if handOff.Copy == nil {
		return "", nil
	}
	enabled, err := handOff.Enabled()
	if err != nil {
		logger.Warn("battenshed: the run's friction notes were not handed on; cannot tell whether the reflection is on", "producer", p.name, "slug", p.slug, "error", err)
		return "", nil
	}
	if !enabled {
		return "", nil
	}
	release, reason, paused, err := p.acquirePolled(ctx, handOff.Lock, "friction lock", frictionLockWaitBound)
	if err != nil {
		return "", err
	}
	if release == nil {
		if paused {
			return reason, nil
		}
		logger.Warn("battenshed: the run's friction notes were not handed on", "producer", p.name, "slug", p.slug, "reason", reason)
		return "", nil
	}
	defer func() {
		if rerr := release(); rerr != nil {
			logger.Warn("battenshed: release friction lock failed", "producer", p.name, "slug", p.slug, "path", handOff.Lock.Path, "error", rerr)
		}
	}()
	if err := handOff.Copy(p.readFrictionHanded(), p.addFrictionHanded); err != nil {
		logger.Warn("battenshed: the run's friction notes were not all handed on", "producer", p.name, "slug", p.slug, "error", err)
	}
	return "", nil
}

// frictionHandedPath returns the path of the row's mark of the notes handed on.
func (p *landProducer) frictionHandedPath() string {
	return filepath.Join(p.scratchDir, p.name+frictionHandedFileSuffix)
}

// readFrictionHanded returns the note names the mark lists, none when it is absent or unreadable.
func (p *landProducer) readFrictionHanded() []string {
	data, err := os.ReadFile(p.frictionHandedPath())
	if err != nil {
		if !os.IsNotExist(err) {
			logger.Warn("battenshed: read the mark of the friction notes handed on failed", "producer", p.name, "slug", p.slug, "error", err)
		}
		return nil
	}
	var names []string
	for _, line := range strings.Split(string(data), "\n") {
		if line != "" {
			names = append(names, line)
		}
	}
	return names
}

// addFrictionHanded appends name to the mark of the notes handed on.
// A write failure is a Warn: a lost mark costs at most one note handed on twice.
func (p *landProducer) addFrictionHanded(name string) {
	if err := os.MkdirAll(p.scratchDir, 0o755); err != nil {
		logger.Warn("battenshed: create scratch directory for the mark of the friction notes handed on failed", "producer", p.name, "slug", p.slug, "error", err)
		return
	}
	file, err := os.OpenFile(p.frictionHandedPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		logger.Warn("battenshed: open the mark of the friction notes handed on failed", "producer", p.name, "slug", p.slug, "error", err)
		return
	}
	_, writeErr := file.WriteString(name + "\n")
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		logger.Warn("battenshed: write the mark of the friction notes handed on failed", "producer", p.name, "slug", p.slug, "note", name, "writeError", writeErr, "closeError", closeErr)
	}
}

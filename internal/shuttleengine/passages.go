// passages.go holds the process-wide seam through which standing instruction passages reach an engine's launch.

package shuttleengine

import (
	"sync/atomic"

	"github.com/Knatte18/loomyard/internal/logger"
)

// Passage is one standing instruction entry that reaches a session, identified by its slug.
// Engine is empty for an entry meant for every engine and names the engine of an entry aimed at that one alone.
type Passage struct {
	Slug   string
	Text   string
	Engine string
}

// Standing holds the standing instructions of a session.
// Passages are appended to its system prompt, in order.
// FileEntries reach it through its engine's instruction file.
type Standing struct {
	Passages    []Passage
	FileEntries []Passage
}

// PassageReader returns the standing instructions heddle's layers hold for a session of an engine in a strand role.
type PassageReader func(boltDir, engine, role string) (Standing, error)

var installedPassageReader atomic.Pointer[PassageReader]

// InstallPassageReader stores r as the process's passage reader and returns a function that reinstates the previous one.
func InstallPassageReader(r PassageReader) (restore func()) {
	previous := installedPassageReader.Swap(&r)
	return func() { installedPassageReader.Store(previous) }
}

// StandingPassages returns what the installed reader finds for a session of engine in a strand role.
// The hub is the one whose Bolt checkout is boltDir.
// It returns the zero Standing for an empty boltDir (a session outside a hub) or with no reader installed.
// A reader error also returns the zero Standing and is logged at Warn, so an unreadable store never blocks a launch.
func StandingPassages(boltDir, engine, role string) Standing {
	if boltDir == "" {
		return Standing{}
	}
	reader := installedPassageReader.Load()
	if reader == nil {
		return Standing{}
	}
	standing, err := (*reader)(boltDir, engine, role)
	if err != nil {
		logger.Warn("shuttleengine: the standing passages are unreadable, so the launch carries lym's own sentences only; run `lym heddle list` to inspect the store", "engine", engine, "error", err)
		return Standing{}
	}
	return standing
}

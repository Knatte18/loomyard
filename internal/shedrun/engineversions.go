// engineversions.go declares a hub's engine versions: the version of each engine's program its sessions last moved onto.
// It holds the record's one writer and its one reader.

package shedrun

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/state"
)

// EngineVersionsFileName is the name of a hub's engine versions file.
const EngineVersionsFileName = "engine-versions.json"

// HubUsageFiles holds the paths of the files a hub keeps on the sessions its runs finished.
// SessionHistory is the session history, and EngineVersions the engine versions.
type HubUsageFiles struct {
	SessionHistory string
	EngineVersions string
}

// EngineVersion is a version of an engine's program, and the time a session was first seen on it.
type EngineVersion struct {
	Version string    `json:"version"`
	Since   time.Time `json:"since"`
}

// NoteEngineVersion records in the engine versions at path that a session of engine ran on seen.
// The engine's held version gives way only to one a session moved onto later,
// so a long session that ends on an old version never brings that version back.
// The file is a cache a fresh machine starts without, and one that does not decode is started anew.
func NoteEngineVersion(path, engine string, seen EngineVersion) error {
	err := updateHubCache(path, func(held map[string]EngineVersion) map[string]EngineVersion {
		if held == nil {
			held = map[string]EngineVersion{}
		}
		if current, found := held[engine]; !found || seen.Since.After(current.Since) {
			held[engine] = seen
		}
		return held
	})
	if err != nil {
		return fmt.Errorf("shedrun: note the version of %s in the engine versions %s: %w", engine, path, err)
	}
	return nil
}

// ReadEngineVersions returns the held version of each engine in the engine versions at path, keyed by engine.
// An absent file holds none.
func ReadEngineVersions(path string) (map[string]EngineVersion, error) {
	versions, _, err := state.ReadJSON[map[string]EngineVersion](path, path+hubCacheLockSuffix)
	if err != nil {
		return nil, fmt.Errorf("shedrun: read the engine versions %s: %w", path, err)
	}
	return versions, nil
}

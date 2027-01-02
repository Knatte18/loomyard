// engineversions.go implements the prime dobby's watch over the versions of the engines' programs.
// It posts the orch once when the hub's sessions move onto another version of one.

package dobbyengine

import (
	"context"
	"fmt"
	"maps"
	"time"
)

// engineVersionInterval is the shortest time the dobby lets pass between two reads of the engine versions.
const engineVersionInterval = time.Minute

// watchEngineVersions posts the orch each engine whose program the hub's sessions moved onto another version of.
// It runs at most once a minute, and only on the dobby wired with Deps.EngineVersions.
// An engine seen for the first time is remembered and posts nothing.
// A line whose post failed is posted again at the next read.
func (d *daemon) watchEngineVersions(ctx context.Context, now time.Time) error {
	if d.deps.EngineVersions == nil || (!d.lastVersionRead.IsZero() && now.Sub(d.lastVersionRead) < engineVersionInterval) {
		return nil
	}
	d.lastVersionRead = now
	versions, err := d.deps.EngineVersions()
	if err != nil {
		return err
	}
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return err
	}
	told := maps.Clone(current.EngineVersions)
	if told == nil {
		told = map[string]string{}
	}
	for engine, version := range versions {
		if before, seen := told[engine]; !seen || (before != version && d.post(ctx, engineVersionLine(engine, before, version))) {
			told[engine] = version
		}
	}
	if maps.Equal(told, current.EngineVersions) {
		return nil
	}
	return UpdateState(d.geom.StatePath, func(s *State) error {
		s.EngineVersions = told
		return nil
	})
}

// engineVersionLine returns the orch's line for engine, whose sessions moved from version before onto version.
func engineVersionLine(engine, before, version string) string {
	return fmt.Sprintf("[version] the sessions of %s now run on version %s, before on %s; "+
		"to see whether runs got worse since, run `lym report cost --by engine-version` and `lym report convergence --by engine-version`",
		engine, version, before)
}

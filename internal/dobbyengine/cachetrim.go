// cachetrim.go implements the prime dobby's trim of the machine's build cache.
// It decides when a trim is due, runs it off the tick and logs its outcome.

package dobbyengine

import (
	"context"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	// cacheTrimInterval is the longest the dobby lets pass between the starts of two build cache trims.
	cacheTrimInterval = 24 * time.Hour
	// cacheTrimAfterLanding is how long after the last trim's start a landing makes the next trim due.
	cacheTrimAfterLanding = 6 * time.Hour
)

// CacheTrimState is the memory of the build cache trims, which a restarted dobby reads so it trims no sooner than due.
type CacheTrimState struct {
	// LastStart is when the last trim started, zero before the first.
	LastStart time.Time `json:"last_start,omitzero"`
	// LandedSince reports whether a landing on this machine, into any beam, appeared since the last trim started.
	LandedSince bool `json:"landed_since,omitempty"`
	// SeenLandings holds the slugs of the machine's landings the mark has already weighed.
	SeenLandings map[string]bool `json:"seen_landings,omitempty"`
}

// markMachineLandings weighs the machine's landed slugs against trim.SeenLandings.
// A slug not seen before marks a landing since the last trim, unless baseline is set, which only records them.
// The seen set then holds exactly landed, so it never outgrows the runs that exist.
func markMachineLandings(trim *CacheTrimState, landed []string, baseline bool) {
	seen := make(map[string]bool, len(landed))
	for _, slug := range landed {
		seen[slug] = true
		if !baseline && !trim.SeenLandings[slug] {
			trim.LandedSince = true
		}
	}
	trim.SeenLandings = seen
}

// cacheTrimOutcome is what one trim returned.
type cacheTrimOutcome struct {
	line string
	err  error
}

// cacheTrimDue reports whether a trim is due at now.
// It is due when none has started yet, or cacheTrimInterval has passed since the last one started.
// It is also due when cacheTrimAfterLanding has passed and a landing was counted since.
func cacheTrimDue(trim CacheTrimState, now time.Time) bool {
	since := now.Sub(trim.LastStart)
	return trim.LastStart.IsZero() || since >= cacheTrimInterval || trim.LandedSince && since >= cacheTrimAfterLanding
}

// trimBuildCache logs the outcome of the trim in flight once it ended, and starts the next trim once one is due.
// It runs only on the dobby wired with Deps.TrimBuildCache, and never while a trim is in flight.
// The trim runs on its own goroutine, so a long walk of the cache holds no tick.
// Its start is recorded before it runs.
// So a trim that fails, or one a dobby's end cut short, waits for the next due time.
// The loop's binary check waits for a trim in flight, so a re-exec onto a changed binary never cuts one short.
// An error reading or writing the state record starts no trim.
func (d *daemon) trimBuildCache(ctx context.Context, now time.Time) error {
	if d.deps.TrimBuildCache == nil {
		return nil
	}
	if d.cacheTrim != nil {
		select {
		case outcome := <-d.cacheTrim:
			d.cacheTrim = nil
			d.logCacheTrim(now, outcome)
		default:
			return nil
		}
	}
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil || !cacheTrimDue(current.CacheTrim, now) {
		return err
	}
	if err := UpdateState(d.geom.StatePath, func(s *State) error {
		s.CacheTrim = CacheTrimState{LastStart: now, SeenLandings: s.CacheTrim.SeenLandings}
		return nil
	}); err != nil {
		return err
	}
	done := make(chan cacheTrimOutcome, 1)
	d.cacheTrim = done
	trim := d.deps.TrimBuildCache
	go func() {
		line, err := trim(ctx, now)
		done <- cacheTrimOutcome{line: line, err: err}
	}()
	return nil
}

// logCacheTrim writes the outcome of one trim to the dobby's log, a failure also at Warn.
func (d *daemon) logCacheTrim(now time.Time, outcome cacheTrimOutcome) {
	if outcome.err != nil {
		logger.Warn("dobbyengine: the build cache trim failed; the next one waits for its due time", "worktree", d.geom.WorktreeName, "error", outcome.err)
		d.logLine(now, "build cache trim failed: "+oneLine(outcome.err.Error()))
		return
	}
	d.logLine(now, "build cache trim: "+outcome.line)
}

// Package rowsession keeps the one interactive agent session of a run's row.
// A Keeper finds the recorded session live, resumes it or starts a first one, and has the caller save its identity.
// It also ends the sessions no record names, and stops a session that is live.
// The caller owns the record, the session's spec and what a failure means for the row.
package rowsession

import (
	"fmt"
	"os"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Sessions starts and stops interactive sessions.
type Sessions interface {
	// StartSession starts one unawaited session and returns once its provider is past startup.
	StartSession(spec shuttleengine.Spec) (shuttleengine.OpenResult, error)
	// StopStrand ends the strand guid names and records the stop.
	StopStrand(guid string) error
	// CutOffStarts lists the open sessions of roles whose start was cut off.
	// The sessions returned beside an error are cut off too.
	CutOffStarts(roles []string) ([]shuttleengine.CutOffStart, error)
}

var _ Sessions = (*shuttleengine.Runner)(nil)

// Identity names a session so that a later call finds it live or resumes it.
// The zero value names none.
type Identity struct {
	StrandGUID string
	StrandName string
	SessionID  string
	Engine     string
	// RunDir is the run directory of the session's last launch, which another machine may not hold.
	RunDir string
}

// StartError is the failure of a session's start, and of nothing else.
type StartError struct {
	Cause error
}

// Error implements error.
func (e *StartError) Error() string { return fmt.Sprintf("start the session: %v", e.Cause) }

// Unwrap returns the cause of the failed start, for errors.Is and errors.As.
func (e *StartError) Unwrap() error { return e.Cause }

// Keeper keeps the session of one row; every field is required.
type Keeper struct {
	// Row is the row's name.
	Row string
	// Title names the session in messages, such as "sampler session".
	Title string
	// Role is the role the session's strand runs under.
	Role string
	// Sessions starts and stops the session.
	Sessions Sessions
	// Live reports whether the strand guid names is running.
	Live func(guid string) (bool, error)
	// Register registers the process of the session's pane with the run, so a teardown can end it.
	Register func(guid string) error
}

// Ensure makes sure the row has a live session and returns its identity.
// It returns recorded unchanged when that session is live.
// Otherwise it starts a session under spec that resumes the recorded one, and hands the new identity to save.
// Before the start it ends the row's sessions whose own start was cut off.
// spec runs only when a session must start.
// An error of spec or save is returned as it is, and a failed start as a *StartError.
// After a failed save the started session is stopped, and its identity is returned beside the error.
func (k Keeper) Ensure(recorded Identity, spec func() (shuttleengine.Spec, error), save func(Identity) error) (Identity, error) {
	live, err := k.live(recorded.StrandGUID)
	if err != nil || live {
		return recorded, err
	}
	started, err := spec()
	if err != nil {
		return recorded, err
	}
	started.RowName = k.Row
	started.ResumeSessionID = recorded.SessionID
	// The record travels with the pair's push, so its run directory may belong to another machine or be swept.
	if _, statErr := os.Stat(recorded.RunDir); statErr == nil {
		started.ResumeRunDir = recorded.RunDir
	}
	k.endCutOffStarts()
	result, err := k.Sessions.StartSession(started)
	if err != nil {
		return recorded, &StartError{Cause: err}
	}
	if err := k.Register(result.StrandGUID); err != nil {
		logger.Warn("rowsession: could not register the session's process, so a teardown will not end it", "session", k.Title, "row", k.Row, "strand", result.StrandGUID, "cause", err)
	}
	current := Identity{StrandGUID: result.StrandGUID, StrandName: result.StrandName, SessionID: result.SessionID, Engine: result.Engine, RunDir: result.RunDir}
	if err := save(current); err != nil {
		// A session the record does not name could never be found again, and the re-entry would start a second one.
		if stopErr := k.Sessions.StopStrand(current.StrandGUID); stopErr != nil {
			logger.Warn("rowsession: could not stop the session whose record write failed", "session", k.Title, "row", k.Row, "strand", current.StrandGUID, "cause", stopErr)
		}
		return current, err
	}
	return current, nil
}

// StopLive stops the strand guid names when it is live, and reports whether it stopped one.
// An empty guid names none.
func (k Keeper) StopLive(guid string) (bool, error) {
	live, err := k.live(guid)
	if err != nil || !live {
		return false, err
	}
	if err := k.Sessions.StopStrand(guid); err != nil {
		return false, fmt.Errorf("rowsession: %s: stop the %s: %w", k.Row, k.Title, err)
	}
	return true, nil
}

// live reports whether guid names a strand and that strand is running.
func (k Keeper) live(guid string) (bool, error) {
	if guid == "" {
		return false, nil
	}
	live, err := k.Live(guid)
	if err != nil {
		return false, fmt.Errorf("rowsession: %s: read whether the %s is live: %w", k.Row, k.Title, err)
	}
	return live, nil
}

// endCutOffStarts ends each session of the role whose start was cut off, which no record names.
// A failure is logged and holds no start back.
func (k Keeper) endCutOffStarts() {
	cut, err := k.Sessions.CutOffStarts([]string{k.Role})
	if err != nil {
		logger.Warn("rowsession: could not list every session whose start was cut off", "session", k.Title, "row", k.Row, "cause", err)
	}
	for _, start := range cut {
		logger.Warn("rowsession: ending a session whose start was cut off", "session", k.Title, "row", k.Row, "strand", start.StrandName, "strandGUID", start.StrandGUID)
		if err := k.Sessions.StopStrand(start.StrandGUID); err != nil {
			logger.Warn("rowsession: could not stop the session whose start was cut off", "session", k.Title, "row", k.Row, "strandGUID", start.StrandGUID, "cause", err)
		}
	}
}

// record.go holds the triage record, which names the triage agent's strand and the line it works.
// It reads, writes, updates and removes the record, and gives the board's reading of it.
// It also recognises a session of the agent's role by its strand name.

package triageagent

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// lockSuffix is appended to the triage record's path to name the lock that guards it.
const lockSuffix = ".lock"

// Record is the triage agent's record, standing from the agent's start until the agent's conclusion removes it.
type Record struct {
	// StrandGUID is the shuttle strand the agent runs in.
	StrandGUID string `json:"strand_guid"`
	// Strand is the strand's full agent name, by which a writing session is recognised as the agent's.
	Strand string `json:"strand"`
	// Starter is who started the agent: the agent name of the start's caller, or the operator.
	Starter string `json:"starter,omitempty"`
	// Level is the autonomy level of the line the agent took, at which its settle is delivered and its hand-on mailed.
	Level stopclass.Level `json:"level"`
	// Listing holds the slugs of the notes the agent works, New those the line marked new and Due those it marked due.
	Listing []string `json:"listing"`
	New     []string `json:"new,omitempty"`
	Due     []string `json:"due,omitempty"`
	// Sweep reports that the agent took a sweep line, whose notes triage did not take, rather than a triage line.
	Sweep bool `json:"sweep,omitempty"`
	// Dir is the agent's attempt directory, which holds its report.
	Dir string `json:"dir"`
	// Started is when the agent started.
	Started time.Time `json:"started,omitzero"`
	// Deadline is when the agent is due to have written its report, before its waits at a usage limit move it.
	Deadline time.Time `json:"deadline"`
	// Releases opens the release write: the agent sets the depends_on of a task it made and releases it.
	Releases bool `json:"releases,omitempty"`
	// Waits words, for each listed note's slug, what its task waits on before that release, as read at the agent's start.
	// A hand-on names them to the orch, since a note the agent made into a task no longer reads as a note.
	Waits map[string]string `json:"waits,omitempty"`
	// HandOn is why the line goes on to the orch once the agent ended without settling it; empty while none is owed.
	HandOn string `json:"hand_on,omitempty"`
	// Mailed reports that the hand-on reached the orch, so no retry or restart mails it twice.
	Mailed bool `json:"mailed,omitempty"`
	// Ended reports that the agent has been ended, so its strand's writes are refused.
	Ended bool `json:"ended,omitempty"`
}

// ReportPath returns the one file the agent of r writes.
func (r Record) ReportPath() string {
	return filepath.Join(r.Dir, ReportFile)
}

// Complete reports whether r names the deadline and the attempt directory a conclusion needs.
// A crash of an older build can leave a record that names neither.
func (r Record) Complete() bool {
	return !r.Deadline.IsZero() && r.Dir != ""
}

// errOtherStrand aborts an update of a record that does not name the strand the update is for, so it writes nothing.
var errOtherStrand = errors.New("triageagent: the triage record does not name the strand")

// lockPath returns the lock that guards the record at path.
func lockPath(path string) string {
	return lock.TrackedFileLockPath(path, lockSuffix)
}

// adoptStampedLevel gives r's level the current name of the level it was stored as, and leaves an unknown value.
func (r *Record) adoptStampedLevel() {
	if level, named := stopclass.ReadStampedLevel(string(r.Level)); named {
		r.Level = level
	}
}

// ReadRecord reads the record at path under its lock, reporting false when none stands.
// The record's level reads as the current name of the level it was stored as, and an unknown value stays.
// A record that does not decode returns an error wrapping state.ErrDecode.
func ReadRecord(path string) (Record, bool, error) {
	record, found, err := state.ReadJSON[Record](path, lockPath(path))
	record.adoptStampedLevel()
	return record, found, err
}

// Write writes record at path under its lock, in place of whatever stands there.
func Write(path string, record Record) error {
	return state.WriteJSON(path, lockPath(path), record)
}

// Update applies mutate to the record at path under its lock while the record names the strand guid.
// It writes nothing when no record stands or the record names another strand.
// mutate sees the level under its current name, and that name is written; an unknown value stays.
func Update(path, guid string, mutate func(*Record)) error {
	err := state.UpdateJSON(path, lockPath(path), func(current Record, found bool) (Record, error) {
		if !found || current.StrandGUID != guid {
			return current, errOtherStrand
		}
		current.adoptStampedLevel()
		mutate(&current)
		return current, nil
	})
	if errors.Is(err, errOtherStrand) {
		return nil
	}
	return err
}

// Remove removes the record at path under its lock; a record that does not stand is no error.
func Remove(path string) error {
	held, err := lock.AcquireWriteLock(lockPath(path))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lock the triage record: %w", err)
	}
	defer held.Release()
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the triage record: %w", err)
	}
	return nil
}

// StrandSlug reports whether strandName is a session of the triage agent's role.
// It returns the worktree slug that strandName carries, empty for the prime's.
func StrandSlug(strandName string) (string, bool) {
	name, err := agentname.Parse(strandName)
	if err != nil || !agentname.MatchesRole(name.Role, Role) {
		return "", false
	}
	return name.Slug, true
}

// BoardListing returns a reader of the strand, listing, release and ended state of the record at path,
// by which a triage strand's writes are judged.
// Each call reads the record at path, reporting false when none stands.
func BoardListing(path string) func() (boardengine.TriageRecord, bool, error) {
	return func() (boardengine.TriageRecord, bool, error) {
		record, found, err := ReadRecord(path)
		if err != nil || !found {
			return boardengine.TriageRecord{}, found, err
		}
		return boardengine.TriageRecord{Strand: record.Strand, Listing: record.Listing, Releases: record.Releases, Ended: record.Ended}, true, nil
	}
}

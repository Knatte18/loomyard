// record.go appends events under the board's write lock and prunes the record by age.
// It renders digest.md and commits the two files alone.

package hubevents

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/reportconfig"
)

// defaultLockWait bounds how long an append that does not hold the board's write lock waits for it.
const defaultLockWait = 5 * time.Second

// pruneSlack is how far past the retention bound a line must be before an append prunes,
// so a busy record is not rewritten on every append.
const pruneSlack = 24 * time.Hour

// commitMessage is the message of the Bolt commit an append makes.
const commitMessage = "hub events: append"

// idBytes is the number of random bytes in an event id.
const idBytes = 8

// Recorder appends events to one hub's event record.
// The zero value of each optional field reads its production default.
type Recorder struct {
	// BoltDir is the absolute path of the hub's Bolt checkout.
	BoltDir string
	// SkipGit writes the lines and commits nothing, as BOARD_SKIP_GIT does for the board.
	SkipGit bool
	// StartPusher starts the Bolt's background pusher after a commit; nil starts none.
	StartPusher func()
	// Machine names this machine on each line; empty reads the machine's name.
	Machine string
	// RetentionDays is how many days a line is kept; 0 reads report.event_retention_days from the hub's config.
	RetentionDays int
	// LockWait bounds Append's wait for the board's write lock; 0 waits five seconds.
	LockWait time.Duration
	// Now is the clock the lines are stamped by; nil is the wall clock.
	Now func() time.Time
}

// Draft is an event before an append stamps its time, id and machine.
// Class, Beam and Delivery are set on a run event alone, as an Event's are.
type Draft struct {
	Actor    string
	Entry    Entry
	Kind     string
	What     string
	Why      string
	Class    string
	Beam     string
	Delivery string
}

// Append takes the board's write lock, waiting at most the recorder's bound, and appends one line per draft.
// It renders digest.md and commits it and the record file alone before it releases the lock.
// It then starts the Bolt's pusher.
// A missing Bolt checkout, a lock still held when the wait runs out and a failed write are logged and returned,
// so a caller that acts on a failed append can; a caller that does not drops the error, and nothing else fails.
// A failed commit returns nil, since the line stands and the pusher commits it.
func (r Recorder) Append(drafts ...Draft) error {
	if len(drafts) == 0 {
		return nil
	}
	err := r.appendLocking(drafts)
	if err != nil {
		logger.Warn("hubevents: the events were not recorded", "bolt", r.BoltDir, "events", len(drafts), "error", err)
	}
	return err
}

// AppendHeld appends one line per draft, renders digest.md and commits the two files alone.
// It serves a caller that holds the board's write lock.
// It then starts the Bolt's pusher.
// It never fails its caller: a failed write is logged.
func (r Recorder) AppendHeld(drafts ...Draft) {
	if len(drafts) == 0 {
		return
	}
	if err := r.write(drafts); err != nil {
		logger.Warn("hubevents: the events were not recorded", "bolt", r.BoltDir, "events", len(drafts), "error", err)
	}
}

// appendLocking takes the board's write lock with the recorder's bounded wait and writes drafts under it.
func (r Recorder) appendLocking(drafts []Draft) error {
	// The lock path's directory is made on demand, so a missing checkout is refused before the lock is located.
	if _, err := os.Stat(r.BoltDir); err != nil {
		return fmt.Errorf("the Bolt checkout does not stand: %w", err)
	}
	lockPath, err := fabricengine.BoltLockPath(r.BoltDir, fabriclayout.BoardWriteLockFile)
	if err != nil {
		return err
	}
	wait := r.LockWait
	if wait == 0 {
		wait = defaultLockWait
	}
	held, acquired, err := lock.AcquireWriteLockWithin(lockPath, wait)
	if err != nil {
		return err
	}
	if !acquired {
		return fmt.Errorf("the board write lock was still held after %s", wait)
	}
	defer func() { _ = held.Release() }()
	return r.write(drafts)
}

// write stamps drafts and appends them to the record, which the caller's lock guards.
// It then renders digest.md from the record and commits the two files.
// Each draft is stamped a nanosecond after the one before it, so a batch keeps its order in a record sorted by time.
// When a line stands a day past the retention bound, the record is rewritten without every line past the bound.
func (r Recorder) write(drafts []Draft) error {
	now := time.Now
	if r.Now != nil {
		now = r.Now
	}
	stamped := now().UTC()
	machine := r.machine()
	added := make([]line, 0, len(drafts))
	for i, draft := range drafts {
		id, err := newID()
		if err != nil {
			return err
		}
		event := Event{
			Time: stamped.Add(time.Duration(i)), ID: id, Machine: machine, Actor: draft.Actor, Entry: draft.Entry,
			Kind: draft.Kind, What: draft.What, Why: oneLine(draft.Why), Class: draft.Class, Beam: draft.Beam, Delivery: draft.Delivery,
		}
		l, err := newLine(event)
		if err != nil {
			return err
		}
		added = append(added, l)
	}

	path := FilePath(r.BoltDir)
	data, lines, err := readLines(path)
	if err != nil {
		return err
	}
	var written []line
	if kept, pruned := r.prune(lines, stamped); pruned {
		written = append(kept, added...)
		if err := fsx.AtomicWriteBytes(path, encodeLines(written)); err != nil {
			return err
		}
	} else {
		if err := appendToFile(path, data, added); err != nil {
			return err
		}
		written = append(lines, added...)
	}
	// The lines stand, so a digest that does not write fails nothing; the next append or replay renders it again.
	if err := writeDigestFile(r.BoltDir, written); err != nil {
		logger.Warn("hubevents: digest.md was not rendered", "bolt", r.BoltDir, "error", err)
	}
	r.commit()
	return nil
}

// prune returns the lines a record stamped at now keeps, and reports whether any line was dropped.
// Nothing is dropped until a line stands a day past the retention bound, and then every line past the bound goes.
// A line that does not decode is kept.
// A retention bound the hub's config cannot give is logged, and nothing is dropped.
func (r Recorder) prune(lines []line, now time.Time) ([]line, bool) {
	days := r.RetentionDays
	if days == 0 {
		cfg, err := reportconfig.LoadConfig(configengine.Dirs{Board: r.BoltDir})
		if err != nil {
			logger.Warn("hubevents: the retention bound did not load, so no line is pruned", "bolt", r.BoltDir, "error", err)
			return lines, false
		}
		days = cfg.EventRetentionDays
	}
	bound := now.Add(-time.Duration(days) * 24 * time.Hour)
	due := false
	for _, l := range lines {
		if l.decoded && l.event.Time.Before(bound.Add(-pruneSlack)) {
			due = true
			break
		}
	}
	if !due {
		return lines, false
	}
	var kept []line
	for _, l := range lines {
		if !l.decoded || !l.event.Time.Before(bound) {
			kept = append(kept, l)
		}
	}
	return kept, true
}

// appendToFile appends added to the record file at path, whose current bytes are data.
func appendToFile(path string, data []byte, added []line) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	text := encodeLines(added)
	if len(data) > 0 && data[len(data)-1] != '\n' {
		text = append([]byte("\n"), text...)
	}
	if _, err := file.Write(text); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

// commit commits the record file and digest.md alone and starts the Bolt's pusher.
// A failed commit is logged and leaves the line for the pusher's sync, which commits the Bolt's whole tree.
func (r Recorder) commit() {
	if r.SkipGit {
		return
	}
	if _, _, err := fabricengine.NewBolt(r.BoltDir).CommitPathsHeld(commitMessage, []string{FileRel, DigestFileRel}); err != nil {
		logger.Warn("hubevents: the event record was written but not committed; the Bolt's pusher commits it", "bolt", r.BoltDir, "error", err)
	}
	if r.StartPusher != nil {
		r.StartPusher()
	}
}

// machine returns the machine name the lines carry: the recorder's own, or this machine's.
// It is empty when this machine's name does not read.
func (r Recorder) machine() string {
	if r.Machine != "" {
		return r.Machine
	}
	name, err := machinename.Name()
	if err != nil {
		logger.Warn("hubevents: this machine's name did not read, so the event names no machine", "error", err)
		return ""
	}
	return name
}

// oneLine returns text with every run of whitespace, line breaks included, as one space, so a why stays one line.
func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// newID returns a random event id, unique across the hub's machines for every practical record.
func newID() (string, error) {
	buf := make([]byte, idBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("hubevents: make an event id: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

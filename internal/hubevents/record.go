// record.go appends lines to the event record or the web log under the board's write lock, and prunes either by age.
// It renders digest.md from the event record and commits the files it wrote alone.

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
	// SkipGit writes the lines and commits nothing.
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
// Class, Beam and Delivery are set on a run event alone, and Session on a web log line alone.
type Draft struct {
	Actor    string
	Entry    Entry
	Kind     string
	What     string
	Why      string
	Class    string
	Beam     string
	Delivery string
	Session  string
}

// recordFile is one JSON-lines file an append writes, named by its Bolt-root-relative slash path.
// digest is set for the file digest.md is rendered from and committed beside.
type recordFile struct {
	rel    string
	digest bool
}

var (
	// eventRecordFile is the hub's event record, which digest.md is rendered from.
	eventRecordFile = recordFile{rel: FileRel, digest: true}
	// webLogFile is the web log beside the event record, which no digest reads.
	webLogFile = recordFile{rel: WebLogFileRel}
)

// Append appends one line per draft to the event record and renders digest.md from it.
// It waits at most the recorder's LockWait for the board's write lock,
// and commits both files alone and starts the Bolt's pusher, unless SkipGit is set.
// Unless SkipGit is set, it fails over an uncommitted record while files of an unfinished branch move are uncommitted.
// A failure is logged.
// A failed commit does not fail the call, since the lines stand.
func (r Recorder) Append(drafts ...Draft) error {
	return r.appendLogged(eventRecordFile, drafts)
}

// AppendWeb appends one line per draft to the web log, the record of the web searches and page fetches agents asked for.
// It waits at most the recorder's LockWait for the board's write lock, renders no digest,
// and commits the web log alone and starts the Bolt's pusher, unless SkipGit is set.
// Unless SkipGit is set, it fails over an uncommitted web log while files of an unfinished branch move are uncommitted.
// A failure is logged.
// A failed commit does not fail the call, since the lines stand.
func (r Recorder) AppendWeb(drafts ...Draft) error {
	return r.appendLogged(webLogFile, drafts)
}

// appendLogged appends drafts to file under the board's write lock, logging and returning a failure.
func (r Recorder) appendLogged(file recordFile, drafts []Draft) error {
	if len(drafts) == 0 {
		return nil
	}
	err := r.appendLocking(file, drafts)
	if err != nil {
		logger.Warn("hubevents: the events were not recorded", "bolt", r.BoltDir, "file", file.rel, "events", len(drafts), "error", err)
	}
	return err
}

// AppendHeld appends one line per draft to the event record and renders digest.md from it.
// The caller must hold the board's write lock.
// It commits both files alone and starts the Bolt's pusher, unless SkipGit is set.
// Unless SkipGit is set, it writes nothing over an uncommitted record while a branch move's files are uncommitted.
// A failure is only logged.
func (r Recorder) AppendHeld(drafts ...Draft) {
	if len(drafts) == 0 {
		return
	}
	if err := r.write(eventRecordFile, drafts); err != nil {
		logger.Warn("hubevents: the events were not recorded", "bolt", r.BoltDir, "events", len(drafts), "error", err)
	}
}

// appendLocking takes the board's write lock with the recorder's bounded wait and writes drafts to file under it.
func (r Recorder) appendLocking(file recordFile, drafts []Draft) error {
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
		return fmt.Errorf("the board write lock was still held after %s (%s)", wait, lock.HolderNote(lockPath))
	}
	defer func() { _ = held.Release() }()
	return r.write(file, drafts)
}

// write stamps drafts and appends them to file.
// The caller must hold the board's write lock.
// For the event record it also renders digest.md from the record;
// it commits the files it wrote, unless SkipGit is set.
// The drafts of one call keep their order in a record sorted by time.
// Once a line stands a day past the retention bound, every line past the bound is dropped.
func (r Recorder) write(file recordFile, drafts []Draft) error {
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
			Session: draft.Session,
		}
		l, err := newLine(event)
		if err != nil {
			return err
		}
		added = append(added, l)
	}

	if err := r.refuseHalfWritten(file); err != nil {
		return err
	}
	path := filepath.Join(r.BoltDir, filepath.FromSlash(file.rel))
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
	committed := []string{file.rel}
	if file.digest {
		// The lines stand, so a digest that does not write fails nothing; the next append or replay renders it again.
		if err := writeDigestFile(r.BoltDir, written); err != nil {
			logger.Warn("hubevents: digest.md was not rendered", "bolt", r.BoltDir, "error", err)
		}
		committed = append(committed, DigestFileRel)
	}
	r.commit(committed)
	return nil
}

// refuseHalfWritten returns an error when file is uncommitted and a branch move may have left files half written.
// An append would then commit a cut-off file as a write of its own.
// With SkipGit set it refuses nothing.
func (r Recorder) refuseHalfWritten(file recordFile) error {
	if r.SkipGit {
		return nil
	}
	bolt := fabricengine.NewBolt(r.BoltDir)
	// A clean file is whole, so it takes the lines even while another file is half written.
	uncommitted, err := bolt.FileUncommitted(file.rel)
	if err != nil || !uncommitted {
		return err
	}
	return bolt.RefuseHalfMove()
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

// commit commits the Bolt-root-relative paths alone and starts the Bolt's pusher, unless SkipGit is set.
// A failed commit is logged and leaves the lines for the pusher to commit.
func (r Recorder) commit(paths []string) {
	if r.SkipGit {
		return
	}
	if _, _, err := fabricengine.NewBolt(r.BoltDir).CommitPathsHeld(commitMessage, paths); err != nil {
		logger.Warn("hubevents: the record was written but not committed; the Bolt's pusher commits it", "bolt", r.BoltDir, "paths", paths, "error", err)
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

// sessionname.go gives Claude the three reedengine.SessionNamer methods.
// The per-hub watchdog uses them to repair a session's own name.
// All Claude shape knowledge stays here, per the Shuttle Provider-Seam Invariant.
//
// The session name is read from the transcript's latest `custom-title` line.
// Claude Code writes that line on `--name` and on `/rename`.
// `custom-title` is a Claude Code internal, not a documented interface.
// If its shape changes, every read finds no entry,
// so the watchdog retypes `/rename` on each idle tick and logs each one.
//
// A transcript grows without bound and the watchdog asks again every few seconds,
// so each check decodes only what follows the whole lines already read.

package claudeengine

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/reedengine"
)

var _ reedengine.SessionNamer = (*Claude)(nil)

// customTitleType is the transcript line type that records a session's name.
const customTitleType = "custom-title"

// SessionNameDrift reports whether the session's latest recorded name differs from want.
// A transcript with no name line at all counts as drift, since Claude never got the name or a compact dropped it.
// A missing transcript reports no drift and logs at Debug,
// so a session whose transcript is not yet written is never retyped.
// Any other read failure also reports no drift.
// It logs at Warn once per session id, for as long as c lives, and at Debug after that.
func (c *Claude) SessionNameDrift(sessionID, workdir, want string) bool {
	projectDir, err := c.sessionProjectDir(sessionID, workdir)
	if err != nil {
		c.logNameReadFailure(sessionID, "session_id", sessionID, "err", err)
		return false
	}
	path := filepath.Join(projectDir, sessionID+".jsonl")

	latest, found, err := c.nameScans.latestTitle(path)
	if errors.Is(err, fs.ErrNotExist) {
		logger.Debug("claudeengine: could not read the session name", "path", path, "err", err)
		return false
	}
	if err != nil {
		c.logNameReadFailure(sessionID, "path", path, "err", err)
		return false
	}
	return !found || latest != want
}

// logNameReadFailure logs a session-name read failure at Warn the first time sessionID fails and at Debug after that.
func (c *Claude) logNameReadFailure(sessionID string, fields ...any) {
	const message = "claudeengine: could not read the session name"
	if c.nameReads.first(sessionID) {
		logger.Warn(message, fields...)
		return
	}
	logger.Debug(message, fields...)
}

// nameReadWarnings is the set of session ids whose name-read failure has already been warned about.
// The zero value is ready and safe for concurrent use.
type nameReadWarnings struct {
	mu   sync.Mutex
	seen map[string]bool
}

// first records sessionID and reports whether this is the first time it was seen.
// A nil receiver reports true every time, so a Claude built without a constructor warns on each failure.
func (s *nameReadWarnings) first(sessionID string) bool {
	if s == nil {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen[sessionID] {
		return false
	}
	if s.seen == nil {
		s.seen = map[string]bool{}
	}
	s.seen[sessionID] = true
	return true
}

// transcriptHeadBytes is how many leading bytes of a transcript a name scan keeps.
// The scan compares them to tell a rewritten file from a grown one.
// A transcript's first lines carry its session's ids and times, so a rewrite under the same path changes them.
const transcriptHeadBytes = 256

// transcriptNameScan is how far one transcript has been read for its session name, and what that part holds.
type transcriptNameScan struct {
	// file and head identify the transcript the scan read: its file, and up to transcriptHeadBytes of its read part.
	// A file at the same path that differs in either is read from its start.
	file os.FileInfo
	head []byte
	// offset is the byte just past the last newline-terminated line read.
	offset int64
	// title is the latest name the read lines record, and found whether any of them records one.
	title string
	found bool
}

// transcriptNameScans keeps a scan per transcript path, so a later name check reads only what was appended since.
// The zero value is ready and safe for concurrent use.
type transcriptNameScans struct {
	mu     sync.Mutex
	byPath map[string]transcriptNameScan
}

// latestTitle returns the latest session name the transcript at path records, and whether it records one.
// It reads from where the previous call for path stopped.
// It reads from the start instead when the file at path was replaced or rewritten, or is shorter than what was read.
// A last line with no newline yet counts toward this answer and is read again by the next call.
// A nil receiver keeps no scans and reads the whole transcript every time.
func (s *transcriptNameScans) latestTitle(path string) (string, bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", false, err
	}

	scan := s.load(path)
	if !scan.continuesIn(file, info) {
		scan = transcriptNameScan{}
	}
	scan.file = info
	// The head is read before the lines, so a rewrite while they are read leaves a head the next check rejects.
	var head []byte
	if len(scan.head) < transcriptHeadBytes {
		buffer := make([]byte, transcriptHeadBytes)
		length, err := file.ReadAt(buffer, 0)
		if err != nil && !errors.Is(err, io.EOF) {
			return "", false, err
		}
		head = buffer[:length]
		// The file was rewritten after it was compared with the scan.
		if !bytes.HasPrefix(head, scan.head) {
			scan = transcriptNameScan{file: info}
		}
	}
	if _, err := file.Seek(scan.offset, io.SeekStart); err != nil {
		return "", false, err
	}

	title, found := scan.title, scan.found
	consumed, err := decodeTranscriptLines(file, func(line transcriptLine, terminated bool) {
		if line.Type != customTitleType {
			return
		}
		title, found = line.CustomTitle, true
		if terminated {
			scan.title, scan.found = line.CustomTitle, true
		}
	})
	if err != nil {
		return "", false, err
	}
	scan.offset += consumed
	if headLength := min(int64(len(head)), scan.offset); int64(len(scan.head)) < headLength {
		scan.head = head[:headLength]
	}
	// A file that grew between the two reads leaves a head too short to show a later rewrite,
	// so that scan is dropped and the next check reads those lines again.
	if int64(len(scan.head)) >= min(transcriptHeadBytes, scan.offset) {
		s.store(path, scan)
	}
	return title, found, nil
}

// continuesIn reports whether file, whose stat is info, is the transcript scan read, grown or unchanged since.
func (scan transcriptNameScan) continuesIn(file *os.File, info os.FileInfo) bool {
	if scan.file == nil || !os.SameFile(scan.file, info) || info.Size() < scan.offset {
		return false
	}
	head := make([]byte, len(scan.head))
	if _, err := file.ReadAt(head, 0); err != nil {
		return false
	}
	return bytes.Equal(head, scan.head)
}

// load returns the scan kept for path, or the zero scan when none is kept.
func (s *transcriptNameScans) load(path string) transcriptNameScan {
	if s == nil {
		return transcriptNameScan{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byPath[path]
}

// store keeps scan for path.
func (s *transcriptNameScans) store(path string, scan transcriptNameScan) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byPath == nil {
		s.byPath = map[string]transcriptNameScan{}
	}
	s.byPath[path] = scan
}

// SessionIdle reports whether capture, a pane's screen contents, shows a session ready to take a typed rename.
func (c *Claude) SessionIdle(capture string) bool {
	return c.IdleSession(capture)
}

// RenameText returns the text typed, before Enter, to rename the session to want.
func (c *Claude) RenameText(want string) string {
	return "/rename " + want
}

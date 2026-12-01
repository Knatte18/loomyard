// trailer.go holds the rules of the commit trailers: validating, appending, reading and selecting them.
// The Warp-SHA trailer of a weft commit is the sole source of truth for warp<->weft correspondence.
// It lives inside weft's own versioned commit history, so it cannot drift from the commit it describes.

package fabriccore

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// snapshotTagPattern is the single-line charset a snapshot tag must match: letters, digits, dot, underscore, hyphen.
// It excludes newline, carriage return and colon.
// Those characters would let a tag inject a fake or unrelated trailer line into the commit message.
var snapshotTagPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// trailerKeyPattern is the charset of a trailer key a caller may write: a letter, then letters, digits and hyphens.
var trailerKeyPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*$`)

// trailerLinePattern matches one git-trailer-shaped line, a key, a colon and a value.
// It follows git's loose trailer-line recognition.
var trailerLinePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*:\s+\S.*$`)

// trailerScanFieldSeparator delimits the fields of one record of the trailer scan's git-log output.
const trailerScanFieldSeparator = "\x1f"

// ErrInvalidSnapshotTag is the error for a snapshot tag outside the allowed charset.
// It names the rejected tag so the caller can report it.
type ErrInvalidSnapshotTag struct {
	Tag string
}

// Error implements the error interface, naming the offending tag.
// The text names fabricengine, the package whose verbs return the error.
func (e *ErrInvalidSnapshotTag) Error() string {
	return fmt.Sprintf("fabricengine: invalid snapshot tag %q: must match %s", e.Tag, snapshotTagPattern.String())
}

// ValidateTrailer returns an error naming trailer when its key is outside the trailer key charset.
// It does the same when its value is blank or spans lines.
func ValidateTrailer(trailer fabriclayout.Trailer) error {
	if !trailerKeyPattern.MatchString(trailer.Key) {
		return fmt.Errorf("fabricengine: invalid trailer key %q: must match %s", trailer.Key, trailerKeyPattern.String())
	}
	if strings.TrimSpace(trailer.Value) == "" || strings.ContainsAny(trailer.Value, "\r\n") {
		return fmt.Errorf("fabricengine: invalid value %q for trailer %q: must be non-empty and hold no line break", trailer.Value, trailer.Key)
	}
	return nil
}

// AppendSnapshotTrailers returns message with one "Snapshot: <tag>" trailer line appended per tag, in order.
// A valid tag is non-empty and made only of letters, digits, dot, underscore and hyphen.
// It validates every tag before it appends any line, and an invalid tag returns "" and an *ErrInvalidSnapshotTag.
// A message therefore never carries only some of its snapshot trailers.
// Appended lines join an existing trailer block directly, rather than starting a new paragraph.
// An empty tags slice returns message unchanged with a nil error.
func AppendSnapshotTrailers(message string, tags []string) (string, error) {
	for _, tag := range tags {
		if !snapshotTagPattern.MatchString(tag) {
			return "", &ErrInvalidSnapshotTag{Tag: tag}
		}
	}
	for _, tag := range tags {
		message = AppendTrailerLine(message, fabriclayout.SnapshotTrailerKey, tag)
	}
	return message, nil
}

// AppendWarpSHATrailer returns message with a "Warp-SHA: <warpSHA>" trailer line appended.
// It joins an existing trailer block directly or starts one after a blank line.
func AppendWarpSHATrailer(message, warpSHA string) string {
	return AppendTrailerLine(message, fabriclayout.WarpSHATrailerKey, warpSHA)
}

// AppendTrailerLine returns message with a "<key>: <value>" trailer line appended.
// It joins an existing trailer block directly or starts one after a blank line, as git's trailer conventions do.
func AppendTrailerLine(message, key, value string) string {
	trimmed := strings.TrimRight(message, "\n")
	line := fmt.Sprintf("%s: %s", key, value)
	if endsInTrailerBlock(trimmed) {
		return trimmed + "\n" + line
	}
	return trimmed + "\n\n" + line
}

// endsInTrailerBlock reports whether message's final paragraph consists entirely of trailer-shaped lines.
// That paragraph starts after the last blank line.
// A message with no blank line has no such paragraph, so it is never a trailer block:
// a subject shaped like a trailer stays a subject.
func endsInTrailerBlock(message string) bool {
	if message == "" {
		return false
	}

	lines := strings.Split(message, "\n")

	lastParagraphStart := 0
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			lastParagraphStart = i + 1
		}
	}

	if lastParagraphStart == 0 {
		return false
	}
	lastParagraph := lines[lastParagraphStart:]
	if len(lastParagraph) == 0 {
		return false
	}

	for _, line := range lastParagraph {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if !trailerLinePattern.MatchString(line) {
			return false
		}
	}
	return true
}

// TrailerValue returns the last non-empty value of the trailer key in a full commit message.
// The last value wins, as in git's trailer semantics.
// ok is false when no line carries the key with a value.
func TrailerValue(message, key string) (value string, ok bool) {
	prefix := key + ":"
	for _, line := range strings.Split(message, "\n") {
		rest, carries := strings.CutPrefix(strings.TrimSpace(line), prefix)
		if !carries {
			continue
		}
		if found := strings.TrimSpace(rest); found != "" {
			value, ok = found, true
		}
	}
	return value, ok
}

// ParseTrailerScanRecord parses one record of the trailer scan's git-log output.
// The record holds the commit's own SHA, its Warp-SHA trailer value and its Snapshot trailer values.
// The unit separator "\x1f" separates them.
// A record with fewer fields parses the ones it has.
// The record is trimmed of surrounding newlines first:
// git inserts one per entry, and more when a trailer value spans lines.
// A commit with several Snapshot trailers renders them one per line;
// each is trimmed, and empty lines are dropped.
//
// ok reports false, with every other result zero, for an empty record or one with no warp SHA.
// History predating fabric and manual commits carry no Warp-SHA trailer,
// and a record without a warp SHA is unusable to every reader of the scan.
func ParseTrailerScanRecord(record string) (weftSHA, warpSHA string, snapshotTags []string, ok bool) {
	parts := strings.SplitN(strings.Trim(record, "\n"), trailerScanFieldSeparator, 3)
	if len(parts) < 2 {
		return "", "", nil, false
	}
	weftSHA, warpSHA = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	if weftSHA == "" || warpSHA == "" {
		return "", "", nil, false
	}

	if len(parts) > 2 {
		for _, line := range strings.Split(parts[2], "\n") {
			if tag := strings.TrimSpace(line); tag != "" {
				snapshotTags = append(snapshotTags, tag)
			}
		}
	}

	return weftSHA, warpSHA, snapshotTags, true
}

// LoggedCommit is one commit of a history walk: its SHA and its full message.
type LoggedCommit struct {
	SHA     string
	Message string
}

// TrailerCommitsOf returns each of commits whose message carries key with a non-empty value.
// commits are a branch's whole first-parent history, newest first, and the result keeps that order.
// Each result holds the commit's SHA, the key's last value, its Warp-SHA value and its first-parent position.
// The position counts from the root commit's 0.
// It returns nil when no commit carries the key.
func TrailerCommitsOf(commits []LoggedCommit, key string) []fabriclayout.TrailerCommit {
	var found []fabriclayout.TrailerCommit
	for i, commit := range commits {
		value, ok := TrailerValue(commit.Message, key)
		if !ok {
			continue
		}
		warpSHA, _ := TrailerValue(commit.Message, fabriclayout.WarpSHATrailerKey)
		found = append(found, fabriclayout.TrailerCommit{SHA: commit.SHA, Value: value, CodeHead: warpSHA, Position: len(commits) - 1 - i})
	}
	return found
}

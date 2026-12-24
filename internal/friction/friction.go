// friction.go implements Role and Directive, which turns a note path into a role's friction directive text.
// It also holds WarnIfMarkerAbsent, which warns about a stencil that lacks the directive marker, and EnsureDir.

package friction

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// freeNameScanCeiling is the highest suffix number tried when looking for a free note name.
// Reaching it is not reported as an error.
const freeNameScanCeiling = 1000

// notePathToken is the literal template token that stands for a note path.
const notePathToken = "{{.note_path}}"

// Role identifies one agent-facing friction directive variant.
type Role int

// The directive variants, one per agent shape.
const (
	// RoleImplementer selects the directive for any agent that edits code.
	RoleImplementer Role = iota + 1
	// RoleReviewFix selects the directive for the review fixer, the round's only note writer.
	RoleReviewFix
	// RoleInterview selects the directive for the interview agent, which neither edits code nor reviews it.
	RoleInterview
)

// The stencil names holding each role's directive text.
const (
	implementerDirectiveStencil = "friction-directive-implementer"
	reviewFixDirectiveStencil   = "friction-directive-review-fix"
	interviewDirectiveStencil   = "friction-directive-interview"
)

// MarkerName is the name of the stencil marker that holds the friction directive.
const MarkerName = "friction_directive"

// markerLiteral is the literal template token that spells MarkerName in a stencil.
const markerLiteral = "{{." + MarkerName + "}}"

// ReportFileName is the reflection agent's mandatory output file name.
const ReportFileName = "reflection-report.md"

// Directive returns the role's friction directive text for injection into an agent's prompt.
// The text is the role's stencil from stencilsDir, without its leading banner,
// with notePath in place of the note path token.
// For an empty notePath, or an unknown or zero Role, it returns an empty text and no error.
func Directive(notePath, stencilsDir string, role Role) (string, error) {
	if notePath == "" {
		return "", nil
	}

	var name string
	switch role {
	case RoleImplementer:
		name = implementerDirectiveStencil
	case RoleReviewFix:
		name = reviewFixDirectiveStencil
	case RoleInterview:
		name = interviewDirectiveStencil
	default:
		return "", nil
	}

	content, err := stencilstore.Read(stencilsDir, name)
	if err != nil {
		return "", fmt.Errorf("friction: directive stencil: %w", err)
	}

	stripped := stencil.StripLeadingComment(string(content))
	// The result must never go through stencil.Fill, since a second fill would expand any template token it holds.
	return strings.ReplaceAll(stripped, notePathToken, notePath), nil
}

// WarnIfMarkerAbsent warns when template does not carry the literal "{{.friction_directive}}"
// marker but a non-empty directive was computed for it.
// The third parameter is the composed directive text, not a note path.
// An empty directive means nothing would have been rendered anyway: the feature is off,
// or the read failed and the composer dropped the error.
// Neither case should warn about a missing marker.
// It does nothing when directive is empty.
// Otherwise, when template lacks the marker literal, it logs a warning naming the stencil and the marker,
// and it points the operator at "lym stencil diff" and "lym stencil sync".
func WarnIfMarkerAbsent(template []byte, stencilName, directive string) {
	if directive == "" {
		return
	}
	if bytes.Contains(template, []byte(markerLiteral)) {
		return
	}
	logger.Warn("friction: stencil is missing the friction directive marker; a computed directive will render as nothing -- see \"lym stencil diff\" and \"lym stencil sync\"", "stencil", stencilName, "marker", markerLiteral)
}

// NotePath composes a non-clobbering path for a note named by the stem id inside frictionDir.
// It returns "" when frictionDir is empty.
// It also returns "" for an id that fails sanitization.
// An id fails when it is empty, contains a path separator, is "." or "..", or has a ".." path element.
// An id whose id+".md" is ReportFileName fails too, so a caller cannot name a note over the reflection agent's output.
//
// id is a stem, not a final name.
// When frictionDir/id.md is not taken, NotePath returns that path.
// Otherwise it returns the first free path in the sequence id-2.md, id-3.md and so on.
// It takes the first free number, not the highest plus one: with id.md and id-3.md present, it returns id-2.md.
// The scan is bounded: past a fixed ceiling it returns the last candidate rather than looping forever.
// Exhausting the ceiling is not reported as an error.
// A stat error other than "not exist" counts as taken, so an unreadable entry is never overwritten.
//
// The scan is best-effort under concurrency.
// Two spawns racing in one directory can resolve to the same suffix, and one note is lost.
// That loss is accepted, since a note is optional bookkeeping.
// Sequential calls for the same site do not overwrite an earlier note.
func NotePath(frictionDir, id string) string {
	if frictionDir == "" {
		return ""
	}
	if !validNoteID(id) {
		return ""
	}

	candidate := filepath.Join(frictionDir, id+".md")
	if !pathTaken(candidate) {
		return candidate
	}

	for n := 2; n <= freeNameScanCeiling; n++ {
		candidate = filepath.Join(frictionDir, fmt.Sprintf("%s-%d.md", id, n))
		if !pathTaken(candidate) {
			return candidate
		}
	}
	return candidate
}

// validNoteID reports whether id is safe to use as a note file stem.
// The stem must not be empty, ".", or "..", and must have no path separator or ".." element.
// Appending ".md" to it must also not give ReportFileName.
func validNoteID(id string) bool {
	if id == "" {
		return false
	}
	if strings.ContainsAny(id, "/\\") {
		return false
	}
	if id == "." || id == ".." {
		return false
	}
	for _, elem := range strings.Split(filepath.ToSlash(id), "/") {
		if elem == ".." {
			return false
		}
	}
	if id+".md" == ReportFileName {
		return false
	}
	return true
}

// pathTaken reports whether path cannot be used as a new note name.
// It is true unless path is known to be absent, so an unreadable entry is never overwritten.
func pathTaken(path string) bool {
	_, err := os.Stat(path)
	if err == nil {
		return true
	}
	return !os.IsNotExist(err)
}

// EnsureDir creates dir, including any missing parents, and does nothing for an empty dir.
// A failure is only logged.
func EnsureDir(dir string) {
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		logger.Warn("friction: failed to create friction directory", "dir", dir, "error", err)
	}
}

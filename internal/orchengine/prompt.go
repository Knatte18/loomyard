// prompt.go renders the orch role and the orch stencils.
// The role and its on-demand files are filled from their embedded bytes, since no hub may edit them.
// Every other stencil is read at call time from the caller's stencils directory, per the Stencil Ownership Invariant.
// Each text is filled with stencil.Fill, which drops the leading comment of the stencil.
// The role, its on-demand files and the note template render to files a session reads;
// the two note requests render to the mail body creel posts.
// Every other render is one creel text line or a shuttle launch pointer, so it must render to one line;
// an operator override that breaks that fails here, naming the stencil to fix.
// WithPresence appends the presence line to a pointer while the machine's presence is slack.
// WithLaunchFacts adds the orch's autonomy line to it.

package orchengine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/contracts/orchrole"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// presenceLine is appended to a pointer's own line while the machine's presence is slack.
const presenceLine = " Presence is slack: also post every message meant for the operator to the hub's SLACK program, as the orch role's Slack rules say."

// WithPresence returns pointer with the presence line appended while the machine's presence is slack.
// The presence is read from p.SlackPresencePath, through p.PresenceReader when that is set.
// The line joins the pointer's own line, since a typed pointer is one creel text line.
// An empty path, a hub with no presence record and a record that cannot be read all leave the pointer as it is;
// a failed read is logged at Debug.
func WithPresence(p Paths, pointer string) string {
	if p.SlackPresencePath == "" {
		return pointer
	}
	read := p.PresenceReader
	if read == nil {
		read = slackengine.ReadPresence
	}
	presence, err := read(p.SlackPresencePath)
	if err != nil {
		logger.Debug("orch: the presence could not be read; the pointer carries no presence line", "path", p.SlackPresencePath, "error", err)
		return pointer
	}
	if presence != slackengine.PresenceSlack {
		return pointer
	}
	return pointer + presenceLine
}

// autonomyLines holds, for each autonomy level, the line appended to a pointer, naming that level.
var autonomyLines = map[stopclass.Level]string{
	stopclass.LevelOff:   " Autonomy is off.",
	stopclass.LevelHalts: " Autonomy is halts: settle every halt yourself and reach the operator only for a severe halt, a merge-ready beam or a raddle split's approval, as role-autonomy.md beside your role says.",
	stopclass.LevelFull:  " Autonomy is full: settle every halt yourself and never ask the operator; only a severe halt reaches them, as role-autonomy.md beside your role says.",
}

// WithLaunchFacts returns WithPresence(p, pointer) with the orch's autonomy line appended to the same line.
// The autonomy level is read from p.Autonomy each time, and a nil seam reads off.
// The line informs only.
// It stands beside the presence step, never inside it, and appears under any presence.
func WithLaunchFacts(p Paths, pointer string) string {
	level := stopclass.LevelOff
	if p.Autonomy != nil {
		level = p.Autonomy()
	}
	return WithPresence(p, pointer) + autonomyLines[level]
}

const (
	// roleName names the orch role in a render error.
	roleName        = "orch role"
	noteStencilName = "orch-template-note"

	startStencilName   = "orch-template-start"
	handoffStencilName = "orch-template-handoff"
	resumeStencilName  = "orch-template-resume"

	softHandoffStencilName = "orch-template-handoff-soft"
	compactStencilName     = "orch-template-compact"
	reloadStencilName      = "orch-template-reload"
	usageLimitWakeStencil  = "orch-template-usage-limit-wake"
	exitRelaunchStencil    = "orch-template-exit-relaunch"
)

// exitRelaunchBeamMarker is the exit-relaunch note's marker for the beam's slug, empty for the prime.
const exitRelaunchBeamMarker = "beam"

// autonomyRoleFile names the on-demand file that carries the settlement table.
const autonomyRoleFile = "role-autonomy.md"

// decisionNoteTitleMarker is the role's marker that the decision-note title form fills.
const decisionNoteTitleMarker = "decision_note_title"

// RenderRoleFile renders the orch role to path and each of its on-demand files beside it, creating the directory.
// The role is the same for every orch in every repository.
// The texts come from the bytes built into the binary, never from a board copy, so no hub can change them.
// The decision-note title marker is filled with the title form for the placeholder slug "<slug>".
// The autonomy file's one marker is filled with AutonomyTable; every other on-demand file renders with no values.
// The on-demand files are written first, so a role a session reads never names a file not yet there.
// Each write is a temporary file and a rename, so a reader never sees a partial file when two renders overlap.
func RenderRoleFile(path string) error {
	for name, text := range orchrole.OnDemand {
		var values map[string]string
		if name == autonomyRoleFile {
			values = map[string]string{autonomyTableMarker: AutonomyTable()}
		}
		if err := writeFilled(name, text, filepath.Join(filepath.Dir(path), name), values); err != nil {
			return err
		}
	}
	return writeFilled(roleName, orchrole.Role, path, map[string]string{decisionNoteTitleMarker: DecisionNoteTitle("<slug>")})
}

// DecisionNoteTitle returns the title prefix a decision note for the held task slug starts with: "Decision for <slug>:".
// It is the one declaration of the form: the orch role render and the no-record way forward of "lym loom decision add" both call it.
// The colon keeps a slug from matching a longer slug that starts with it, and the match is case-sensitive.
func DecisionNoteTitle(slug string) string {
	return "Decision for " + slug + ":"
}

// RenderNoteTemplateFile renders the note template stencil to path, creating its directory.
func RenderNoteTemplateFile(stencilsDir, path string) error {
	return renderFile(stencilsDir, noteStencilName, path, nil)
}

// RenderStartPrompt renders the one-line fresh-launch pointer, with rolePath filled in.
func RenderStartPrompt(stencilsDir, rolePath string) (string, error) {
	return render(stencilsDir, startStencilName, map[string]string{"role_path": rolePath}, true)
}

// RenderHandoffInstruction renders the note request mail body, with handoffPath and noteTemplatePath filled in.
// The body may span several lines and its first line stays the same for the same paths.
func RenderHandoffInstruction(stencilsDir, handoffPath, noteTemplatePath string) (string, error) {
	return renderMailBody(stencilsDir, handoffStencilName, map[string]string{"handoff_path": handoffPath, "note_template_path": noteTemplatePath})
}

// RenderResumePrompt renders the one-line resume pointer, with rolePath and handoffPath filled in.
func RenderResumePrompt(stencilsDir, rolePath, handoffPath string) (string, error) {
	return render(stencilsDir, resumeStencilName, map[string]string{"role_path": rolePath, "handoff_path": handoffPath}, true)
}

// RenderSoftHandoffInstruction renders the soft-trigger note request mail body, with handoffPath and noteTemplatePath filled in.
func RenderSoftHandoffInstruction(stencilsDir, handoffPath, noteTemplatePath string) (string, error) {
	return renderMailBody(stencilsDir, softHandoffStencilName, map[string]string{"handoff_path": handoffPath, "note_template_path": noteTemplatePath})
}

// renderMailBody renders one stencil with values to a mail body:
// surrounding whitespace is trimmed and any number of lines is kept.
func renderMailBody(stencilsDir, name string, values map[string]string) (string, error) {
	out, err := render(stencilsDir, name, values, false)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// RenderReloadPrompt renders the one-line reload pointer typed after an auto-compaction, with rolePath filled in.
func RenderReloadPrompt(stencilsDir, rolePath string) (string, error) {
	return render(stencilsDir, reloadStencilName, map[string]string{"role_path": rolePath}, true)
}

// RenderUsageLimitWake renders the one-line wake line typed once a usage limit that stopped the orch should have reset.
// A zero resetsAt renders that the reset time could not be read; any other renders it in its own zone.
func RenderUsageLimitWake(stencilsDir string, resetsAt time.Time) (string, error) {
	reset := "has a reset time that could not be read, so this is a retry"
	if !resetsAt.IsZero() {
		reset = "reset at " + resetsAt.Format("2006-01-02 15:04 -07:00")
	}
	return render(stencilsDir, usageLimitWakeStencil, map[string]string{"reset": reset}, true)
}

// RenderCompactFocus renders the one-line focus text typed after `/compact`.
func RenderCompactFocus(stencilsDir string) (string, error) {
	return render(stencilsDir, compactStencilName, nil, true)
}

// RenderExitRelaunchNote renders the one-line note an orch relaunched after its session was ended from its pane gets.
// The note has the orch tell the operator how to end the beam and the whole hub.
// beamSlug is the slug of the beam the orch serves, empty for the prime's orch, whose note names no beam.
func RenderExitRelaunchNote(stencilsDir, beamSlug string) (string, error) {
	template, err := stencilstore.Read(stencilsDir, exitRelaunchStencil)
	if err != nil {
		return "", fmt.Errorf("orch: read %s: %w", exitRelaunchStencil, err)
	}
	return fill(exitRelaunchStencil, template, map[string]string{exitRelaunchBeamMarker: beamSlug}, []string{exitRelaunchBeamMarker}, true)
}

// renderFile reads one stencil, fills it with values and writes it to path.
func renderFile(stencilsDir, name, path string, values map[string]string) error {
	template, err := stencilstore.Read(stencilsDir, name)
	if err != nil {
		return fmt.Errorf("orch: read %s: %w", name, err)
	}
	return writeFilled(name, template, path, values)
}

// writeFilled fills template, named name in errors, with values and writes it to path, creating the directory.
func writeFilled(name string, template []byte, path string, values map[string]string) error {
	out, err := fill(name, template, values, nil, false)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("orch: create dir for %s: %w", name, err)
	}
	if err := fsx.AtomicWriteBytes(path, []byte(out)); err != nil {
		return fmt.Errorf("orch: write %s: %w", name, err)
	}
	return nil
}

// render reads and fills one stencil.
// singleLine trims surrounding whitespace and errors when a newline remains.
func render(stencilsDir, name string, values map[string]string, singleLine bool) (string, error) {
	template, err := stencilstore.Read(stencilsDir, name)
	if err != nil {
		return "", fmt.Errorf("orch: read %s: %w", name, err)
	}
	return fill(name, template, values, nil, singleLine)
}

// fill fills template, named name in errors, with values.
// A marker named in optional may be blank; every other marker must be filled.
// singleLine trims surrounding whitespace and errors when a newline remains.
func fill(name string, template []byte, values map[string]string, optional []string, singleLine bool) (string, error) {
	filled, err := stencil.FillOptional(template, values, optional)
	if err != nil {
		return "", fmt.Errorf("orch: fill %s: %w", name, err)
	}
	out := string(filled)
	if !singleLine {
		return out, nil
	}
	out = strings.TrimSpace(out)
	if strings.ContainsAny(out, "\r\n") {
		return "", fmt.Errorf("orch: %s renders to more than one line; a creel text inject is one line, so fix the stencil", name)
	}
	return out, nil
}

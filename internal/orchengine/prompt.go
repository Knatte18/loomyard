// prompt.go renders the orch role and the orch stencils.
// The role and its on-demand files are filled from their embedded bytes, since no hub may edit them.
// Every other stencil is read at call time from the caller's stencils directory, per the Stencil Ownership Invariant.
// Each text is filled with stencil.Fill, which drops the leading comment of the stencil.
// The role, its on-demand files and the note template render to files a session reads;
// the note requests and the refusal of a `defer` render to the mail body creel posts.
// Every other render is one creel text line or a shuttle launch pointer, so it must render to one line;
// an operator override that breaks that fails here, naming the stencil to fix.
// WithPresence appends the presence line to a pointer while the machine's presence is slack.

package orchengine

import (
	"errors"
	"fmt"
	"io/fs"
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
)

// presenceLine is appended to a pointer's own line while the machine's presence is slack.
const presenceLine = " Presence is slack: also post every message meant for the operator to the hub's SLACK program, as the orch role's Slack rules say."

// WithPresence returns pointer with the presence line appended while the machine's presence is slack.
// The presence is read from p.SlackPresencePath.
// The line joins the pointer's own line, since a typed pointer is one creel text line.
// An empty path, a hub with no presence record and a record that cannot be read all leave the pointer as it is;
// a failed read is logged at Debug.
func WithPresence(p Paths, pointer string) string {
	if p.SlackPresencePath == "" {
		return pointer
	}
	presence, err := slackengine.ReadPresence(p.SlackPresencePath)
	if err != nil {
		logger.Debug("orch: the presence could not be read; the pointer carries no presence line", "path", p.SlackPresencePath, "error", err)
		return pointer
	}
	if presence != slackengine.PresenceSlack {
		return pointer
	}
	return pointer + presenceLine
}

// RoleRequest names a request mail lym sends the orch only while a config key turns its feature on.
// Its value is the role's marker that renders the pointer to the on-demand file handling that mail.
type RoleRequest string

// The request mails, each with an on-demand file the role points to.
const (
	// RequestDiscussionReview is the `[discussion-review request]` mail, on under motif.discussion.review_ask_parent.
	RequestDiscussionReview RoleRequest = "discussion_review"
	// RequestCodeReview is the `[code-review request]` mail, on under loom.code.review_ask_parent.
	RequestCodeReview RoleRequest = "code_review"
	// RequestDriftJudge is the `[drift-judge request]` mail, on under drift.judge_ask_parent.
	RequestDriftJudge RoleRequest = "drift_judge"
	// RequestRowReached is the `[row reached]` mail, on while loom.notify_parent_on names a row.
	RequestRowReached RoleRequest = "row_reached"
)

// RoleRequests returns every request mail, in a fixed order.
func RoleRequests() []RoleRequest {
	return []RoleRequest{RequestDiscussionReview, RequestCodeReview, RequestDriftJudge, RequestRowReached}
}

// requestsOf returns, per request mail, whether it can reach the orch, read from p.Requests;
// a nil seam reads every request as one that can.
func requestsOf(p Paths) map[RoleRequest]bool {
	if p.Requests != nil {
		return p.Requests()
	}
	return everyRequest()
}

// everyRequest reads every request mail as one that can reach the orch.
func everyRequest() map[RoleRequest]bool {
	all := make(map[RoleRequest]bool, len(RoleRequests()))
	for _, request := range RoleRequests() {
		all[request] = true
	}
	return all
}

const (
	// roleName names the orch role in a render error.
	roleName        = "orch role"
	noteStencilName = "orch-template-note"

	startStencilName   = "orch-template-start"
	handoffStencilName = "orch-template-handoff"
	resumeStencilName  = "orch-template-resume"

	softHandoffStencilName = "orch-template-handoff-soft"
	deferRefusedStencil    = "orch-template-defer-refused"
	compactStencilName     = "orch-template-compact"
	reloadStencilName      = "orch-template-reload"
	restartStencilName     = "orch-template-restart"
	usageLimitWakeStencil  = "orch-template-usage-limit-wake"
	exitRelaunchStencil    = "orch-template-exit-relaunch"
)

// exitRelaunchBeamMarker is the exit-relaunch note's marker for the beam's slug, empty for the prime.
const exitRelaunchBeamMarker = "beam"

// removedRoleFiles names the on-demand files an earlier release rendered beside the role and no release renders now.
// RenderRoleFile deletes a copy of each, so a role directory never keeps a file the role no longer points to.
var removedRoleFiles = []string{
	"role-autonomy.md", "role-autonomy-levels.md", "role-cold-agents.md",
	"role-record-review.md", "role-code-review.md", "role-drift-judge.md",
}

// decisionNoteTitleMarker is the role's marker that the decision-note title form fills.
const decisionNoteTitleMarker = "decision_note_title"

// requestUnpointedMarker is the role's condition that is set while a request mail has no pointer.
// It renders the line that sends the session to the on-demand files for a mail from a run released after the render.
const requestUnpointedMarker = "request_unpointed"

// RenderRoleFile renders the orch role to p.RolePath and each of its on-demand files beside it, creating the directory.
// The texts come from the bytes built into the binary, never from a board copy, so no hub can change them.
// What the orch's worktree has active is read through p's seams at each render.
// So a config change reaches the next render.
// The role points to a request mail's on-demand file only for a request p.Requests reports as able to reach the orch.
// While any request has no pointer, the role also says what to read for a mail from a run released after the render.
// The decision-note title marker is filled with the title form for the placeholder slug "<slug>".
// The render is the same at every autonomy level, and every on-demand file renders with no values.
// A copy of a file in removedRoleFiles that an earlier render left beside the role is deleted.
// The on-demand files are written first, so a role a session reads never names a file not yet there.
// Each write is a temporary file and a rename, so a reader never sees a partial file when two renders overlap.
// A file that already holds its text is left untouched, so a file's modification time moves only when its text changes.
func RenderRoleFile(p Paths) error {
	dir := filepath.Dir(p.RolePath)
	for name, text := range orchrole.OnDemand {
		if _, err := writeFilled(name, text, filepath.Join(dir, name), nil); err != nil {
			return err
		}
	}
	for _, name := range removedRoleFiles {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("orch: remove the stale role file %s: %w", name, err)
		}
	}
	_, err := writeFilled(roleName, orchrole.Role, p.RolePath, roleValues(requestsOf(p)))
	return err
}

// roleValues returns the values the role renders with.
// The decision-note title marker holds the title form for the placeholder slug "<slug>".
// Each request mail's condition is set when requests reports the mail as able to reach the orch.
// The unpointed condition is set while any request cannot.
func roleValues(requests map[RoleRequest]bool) map[string]string {
	values := map[string]string{decisionNoteTitleMarker: DecisionNoteTitle("<slug>"), requestUnpointedMarker: ""}
	for _, request := range RoleRequests() {
		values[string(request)] = ""
		if requests[request] {
			values[string(request)] = "on"
		} else {
			values[requestUnpointedMarker] = "on"
		}
	}
	return values
}

// SideFile is one on-demand file the role lists, with the event the role names for reading it.
type SideFile struct {
	Name  string
	Event string
}

// HubRole returns the orch role's text as it renders for an orch that every request mail can reach.
// Its leading comment is dropped, and it serves a reader of the whole hub rather than one orch's session.
// One orch's own copy points to a request mail's on-demand file only while that mail can reach it.
// It also returns the on-demand files the role lists, in the role's order.
// Each comes with the event that sends the orch to it.
func HubRole() (role string, sideFiles []SideFile, err error) {
	role, err = fill(roleName, orchrole.Role, roleValues(everyRequest()), nil, false)
	if err != nil {
		return "", nil, err
	}
	return role, listedSideFiles(role), nil
}

// sideFileBulletPrefix opens a role line that lists an on-demand file by name.
const sideFileBulletPrefix = "- `"

// listedSideFiles returns the on-demand files the rendered role lists, in the role's order.
// A file is listed by a bullet that opens with its name in a code span and a colon;
// the bullet's text after the colon, its indented continuation lines joined, is the file's event.
// A bullet naming a file that is no on-demand file is passed over.
func listedSideFiles(role string) []SideFile {
	var files []SideFile
	continuing := false
	for line := range strings.Lines(role) {
		line = strings.TrimRight(line, "\r\n")
		if continuing && strings.HasPrefix(line, "  ") && strings.TrimSpace(line) != "" {
			files[len(files)-1].Event += " " + strings.TrimSpace(line)
			continue
		}
		continuing = false
		rest, isBullet := strings.CutPrefix(line, sideFileBulletPrefix)
		if !isBullet {
			continue
		}
		name, event, named := strings.Cut(rest, "`:")
		if _, onDemand := orchrole.OnDemand[name]; !named || !onDemand {
			continue
		}
		files = append(files, SideFile{Name: name, Event: strings.TrimSpace(event)})
		continuing = true
	}
	return files
}

// roleFilesChangedSince reports whether the role at path or any on-demand file beside it was modified after since.
// A zero since reports true, since no launch is known to have read the files.
// It answers for a session launched at since, which read the files as they stood then.
func roleFilesChangedSince(path string, since time.Time) (bool, error) {
	if since.IsZero() {
		return true, nil
	}
	files := []string{path}
	for name := range orchrole.OnDemand {
		files = append(files, filepath.Join(filepath.Dir(path), name))
	}
	for _, file := range files {
		info, err := os.Stat(file)
		if err != nil {
			return false, fmt.Errorf("orch: stat %s: %w", file, err)
		}
		if info.ModTime().After(since) {
			return true, nil
		}
	}
	return false, nil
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

// RenderDeferRefusal renders the mail body telling the orch that its `defer` was refused and the note is still due.
// It fills in handoffPath and noteTemplatePath, so the mail is enough to write the note from.
func RenderDeferRefusal(stencilsDir, handoffPath, noteTemplatePath string) (string, error) {
	return renderMailBody(stencilsDir, deferRefusedStencil, map[string]string{"handoff_path": handoffPath, "note_template_path": noteTemplatePath})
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

// restartRoleRereadMarker is the restart pointer's marker that is set when the session must read the role again.
const restartRoleRereadMarker = "role_reread"

// RenderRestartPrompt renders the one-line pointer typed into an orch session resumed after a restart.
// The resumed session keeps its context, so the pointer asks for no reread of the role;
// with reread set it names rolePath and asks the session to read the role again.
// Reread is for a role changed after the session's launch, one the session may no longer hold,
// or a reread an earlier pointer asked for that the session has not yet read.
func RenderRestartPrompt(stencilsDir, rolePath string, reread bool) (string, error) {
	template, err := stencilstore.Read(stencilsDir, restartStencilName)
	if err != nil {
		return "", fmt.Errorf("orch: read %s: %w", restartStencilName, err)
	}
	marker := ""
	if reread {
		marker = "true"
	}
	values := map[string]string{"role_path": rolePath, restartRoleRereadMarker: marker}
	return fill(restartStencilName, template, values, []string{restartRoleRereadMarker}, true)
}

// RenderRestartPromptFor renders the restart pointer for resuming the orch session st records, with rolePath filled in.
// It reports whether the pointer asks for a reread of the role.
// It asks for one while st records the reread as owed, when a role file was modified after the session's launch,
// or when the recorded phase lies inside a clear, resume or compaction cycle, where the session may have lost the role.
// A handoff request comes before the clear, so the role is still in the context during that phase.
func RenderRestartPromptFor(stencilsDir, rolePath string, st State) (pointer string, reread bool, err error) {
	changed, err := roleFilesChangedSince(rolePath, st.LaunchedAt)
	if err != nil {
		return "", false, err
	}
	inCycle := st.Phase == PhaseClearing || st.Phase == PhaseResuming || st.Phase == PhaseCompacting
	reread = st.RoleRereadOwed || changed || inCycle
	pointer, err = RenderRestartPrompt(stencilsDir, rolePath, reread)
	return pointer, reread, err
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
	_, err = writeFilled(name, template, path, values)
	return err
}

// writeFilled fills template, named name in errors, with values and writes it to path, creating the directory.
// A file that already holds the filled text is left as it is, and written reports whether the file was written.
func writeFilled(name string, template []byte, path string, values map[string]string) (written bool, err error) {
	out, err := fill(name, template, values, nil, false)
	if err != nil {
		return false, err
	}
	if current, err := os.ReadFile(path); err == nil && string(current) == out {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, fmt.Errorf("orch: create dir for %s: %w", name, err)
	}
	if err := fsx.AtomicWriteBytes(path, []byte(out)); err != nil {
		return false, fmt.Errorf("orch: write %s: %w", name, err)
	}
	return true, nil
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

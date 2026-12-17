// open.go implements Runner.Open: it opens a named interactive provider session with no prompt in a window of its own.
// An open writes no run directory, run record or output file.
// The file also holds the pane line that ends a session's own strand, and the start refusal under a pause.

package shuttleengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/state"
)

// openMarkerDirName is the directory under the anchor's ephemeral lym directory that holds the exit markers of opened sessions.
// It sits beside, never inside, the run-directory root, so no run sweep or step stop reads it.
const openMarkerDirName = "shuttle-open"

// OpenResult identifies the strand and session of an interactive session opened with no prompt.
type OpenResult struct {
	StrandGUID string
	StrandName string
	SessionID  string
	// Engine is the resolved name of the engine the session opened under.
	// No run record is written, so this field is where the engine is recorded.
	Engine string
	// RunDir is the run directory of the session's launch, which holds the account the session runs under.
	// A session opened with no prompt has no run directory, and it is empty.
	RunDir string
}

// openMarkerPath returns the exit marker an opened session touches when its provider ends.
// The marker lies under anchorPath's shuttle-open directory and is named by token.
func openMarkerPath(anchorPath, token string) string {
	return filepath.Join(anchorPath, lymdirs.DotLymDirName, openMarkerDirName, token+".exited")
}

// openSessionDir returns the directory an opened session's engine may write its launch files into.
// It sits beside the exit marker and is named by the same token.
func openSessionDir(anchorPath, token string) string {
	return filepath.Join(anchorPath, lymdirs.DotLymDirName, openMarkerDirName, token)
}

// openRecordFileName is the record of an opened session's strand inside the session's directory.
const openRecordFileName = "strand.json"

// openRecord names the strand of an opened session, so a later start finds the session's directory by it.
// It also holds what the removal of that strand needs to put the session's account links back.
type openRecord struct {
	StrandGUID string `json:"strandGuid"`
	StrandName string `json:"strandName,omitempty"`
	SessionID  string `json:"sessionId,omitempty"`
	// Tented reports whether the session ran inside tenter.
	Tented bool `json:"tented,omitempty"`
	// GuardedLinks names the shared links of the provider account's directory that the session's launch named.
	GuardedLinks []GuardedLink `json:"guardedLinks,omitempty"`
}

// saveOpenRecord writes record into sessionDir atomically, creating the directory when it is absent.
func saveOpenRecord(sessionDir string, record openRecord) error {
	path := filepath.Join(sessionDir, openRecordFileName)
	return state.WriteJSON(path, path+".lock", record)
}

// findOpenSession returns the directory of the opened session under anchorPath whose record names the strand strandGUID.
// A directory with no record is skipped.
// It returns an error wrapping ErrNoRunRecord when no record names the strand.
// When none does and a record could not be read, the error instead names how many, since the session may be among them.
func findOpenSession(anchorPath, strandGUID string) (string, error) {
	root := filepath.Join(anchorPath, lymdirs.DotLymDirName, openMarkerDirName)
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return "", ErrNoRunRecord
		}
		return "", fmt.Errorf("read the opened sessions' directory: %w", err)
	}
	unreadable := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		sessionDir := openSessionDir(anchorPath, entry.Name())
		path := filepath.Join(sessionDir, openRecordFileName)
		record, ok, err := state.ReadJSON[openRecord](path, path+".lock")
		if err != nil {
			unreadable++
			continue
		}
		if ok && record.StrandGUID == strandGUID {
			return sessionDir, nil
		}
	}
	if unreadable > 0 {
		return "", fmt.Errorf("shuttle: no opened session found, but %d session director%s under %s could not be read; way forward: inspect those directories, and repair or remove each damaged %s",
			unreadable, pluralDirectorySuffix(unreadable), root, openRecordFileName)
	}
	return "", ErrNoRunRecord
}

// sessionExitMarkerPath returns the exit marker a run whose spec sets EndsWithSession touches when its provider ends.
func sessionExitMarkerPath(runDir string) string {
	return filepath.Join(runDir, "session.exited")
}

// endSessionLine returns the pane line that runs cmd and then ends the session's strand.
// After cmd, the line writes the exit marker, asks reed to remove the strand and exits the shell.
// A cmd that only exits the shell, a resume line that revives no session, is left out so the rest still runs.
func endSessionLine(cmd, marker string) string {
	sh := shell.ForGOOS()
	if cmd == sh.Exit() {
		cmd = ""
	}
	selfRemove := sh.Invoke("lym") + " reed remove --name " + sh.EnvRef(agentname.StrandNameEnv) + " --detach"
	return sh.Chain(cmd, sh.Touch(marker), selfRemove, sh.Exit())
}

// withSessionEnd returns launch as the strand of a run of spec in runDir is given it.
// For a spec that sets EndsWithSession, both pane lines end the strand when the provider exits.
func withSessionEnd(spec Spec, runDir string, launch Launch) Launch {
	if !spec.EndsWithSession {
		return launch
	}
	marker := sessionExitMarkerPath(runDir)
	launch.Cmd = endSessionLine(launch.Cmd, marker)
	launch.ResumeCmd = endSessionLine(launch.ResumeCmd, marker)
	return launch
}

// RefuseCovered returns an error when a live pause covers the runner's worktree, naming wayForward as what to do next.
// It is the check of a session start that refuses under a pause instead of waiting it out.
// A runner told no pause geometry is never covered, and an unreadable pause record is warned about and reads uncovered.
func (r *Runner) RefuseCovered(wayForward string) error {
	if r.toldErr != nil {
		return r.toldErr
	}
	if r.pause.RecordPath == "" {
		return nil
	}
	coverage, err := pauserecord.ReadCoverage(r.pause.RecordPath, r.pause.Slug, r.clock.Now())
	if err != nil {
		logger.Warn("shuttle: opening despite an unreadable pause record", "path", r.pause.RecordPath, "cause", err)
		return nil
	}
	if coverage.Covered {
		return pauserecord.CoveredError(coverage.Entry, r.pause.Slug, wayForward)
	}
	return nil
}

// Open opens a named interactive session with no prompt in its own window and returns without waiting.
// The strand takes its name from spec.Role, numbered by reed when the role is held.
// It carries the launch's CreelHooks mark.
// Its pane line runs the provider, inside tenter while tenting is on.
// It then writes the exit marker and asks reed to remove the strand, then exits the shell.
// Ending the session therefore closes its window.
// When the self-removal fails, the strand stays as a dead pane until `lym reed remove`;
// a resume drops it through the marker instead of relaunching it.
// It writes no run directory, run record or output file;
// the engine may write its launch files into the session's own directory beside the marker.
// Once the strand is added, its guid, name and shared account links are recorded in that directory;
// a record that cannot be written is logged, and the session stays open.
// spec.Engine names the engine; empty selects the set's default.
// An open refuses before creating anything if the engine name is unregistered or the pause geometry is covered.
// It also refuses an engine without SessionOpener, and a non-empty spec.Skills for an engine without SkillLoader.
// Each call opens one interactive session in the caller's own worktree under its settings.
// The session takes no turn but the load of spec.Skills, and nothing caps how many calls open.
func (r *Runner) Open(spec OpenSpec) (OpenResult, error) {
	if r.toldErr != nil {
		return OpenResult{}, r.toldErr
	}
	if spec.Role == "" {
		return OpenResult{}, errors.New("shuttle: open: the role must not be empty")
	}
	if r.broker != nil {
		return r.openBrokered(spec)
	}
	engine, engineName, err := r.engineFor(RunState{Engine: spec.Engine})
	if err != nil {
		return OpenResult{}, err
	}
	if err := r.RefuseCovered("re-run lym shuttle open"); err != nil {
		return OpenResult{}, err
	}
	opener, ok := engine.(SessionOpener)
	if !ok {
		return OpenResult{}, fmt.Errorf("shuttle: open: the engine %q cannot open a session with no prompt", engineName)
	}
	if len(spec.Skills) > 0 {
		if _, err := r.skillLoader(engine); err != nil {
			return OpenResult{}, fmt.Errorf("shuttle: open: the spec names skills %v: %w", spec.Skills, err)
		}
	}
	token, err := newRunID()
	if err != nil {
		return OpenResult{}, fmt.Errorf("shuttle: open: mint the exit marker token: %w", err)
	}
	sessionDir := openSessionDir(r.anchorPath, token)
	r.createGoCachesAhead()
	spec.Confined = r.launchConfined()
	launch, err := opener.OpenLaunch(sessionDir, spec, r.cfg)
	if err != nil {
		return OpenResult{}, err
	}
	// The tenter start takes this directory as the owner of the session's temp directory,
	// so it must exist before the start, or a sweep would remove that temp directory.
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		return OpenResult{}, fmt.Errorf("shuttle: open: create the session directory: %w", err)
	}
	launch, err = r.launchWithTenter(spec.Role, launch, engine, sessionDir, spec.Confined, false)
	if err != nil {
		_ = os.RemoveAll(sessionDir)
		return OpenResult{}, err
	}

	marker := openMarkerPath(r.anchorPath, token)
	if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
		return OpenResult{}, fmt.Errorf("shuttle: open: create the exit marker directory: %w", err)
	}

	strand, err := r.reed.AddStrand(reedengine.AddSpec{
		Role:          spec.Role,
		Segment:       string(spec.Segment),
		Provider:      engineName,
		CreelHooks:    launch.CreelHooks,
		Warning:       launch.Warning,
		ScopeRequired: launch.ScopeRequired,
		Cmd:           endSessionLine(launch.Cmd, marker),
		ResumeCmd:     endSessionLine(launch.ResumeCmd, marker),
		SessionID:     launch.SessionID,
		Display:       render.Display{Anchor: render.AnchorOwnWindow},
		DoneWhen:      []string{marker},
	})
	if err != nil {
		_ = os.RemoveAll(sessionDir)
		return OpenResult{}, fmt.Errorf("shuttle: open: add the strand: %w", err)
	}
	record := openRecord{StrandGUID: strand.GUID, StrandName: strand.Name, SessionID: launch.SessionID, Tented: launch.Tented, GuardedLinks: launch.GuardedLinks}
	if err := saveOpenRecord(sessionDir, record); err != nil {
		logger.Warn("shuttle: the opened session's strand was not recorded, so its revival and code runs take the account a fresh launch takes, and its account links are not put back", "strandGUID", strand.GUID, "dir", sessionDir, "error", err)
	}

	logger.Info("shuttle: opened session", "strandGUID", strand.GUID, "strandName", strand.Name, "role", spec.Role, "sessionID", launch.SessionID, "marker", marker, "engine", engineName, "permissionMode", spec.PermissionMode, "skills", spec.Skills, "creelHooks", launch.CreelHooks)
	return OpenResult{StrandGUID: strand.GUID, StrandName: strand.Name, SessionID: launch.SessionID, Engine: engineName}, nil
}

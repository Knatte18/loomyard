// tent.go holds everything the engine takes for granted about a Claude session in a tent.
//
// None of it has been tried with a real session yet, so a trial that fails is mended here and in the hub's policy:
//   - Claude needs the variables of tentEnvNames from its launch line, and no other.
//   - It reads its config directory, its settings file, its env file and its prompt files at their paths outside.
//   - It writes its transcript to the project directory under that config directory, as outside a tent.
//   - Its entry in the session registry is missing, or names a process of the tent's own PID namespace.
//   - The process that starts the tent lives exactly as long as the session.

package claudeengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

var _ shuttleengine.TentSessions = (*Claude)(nil)

// tentEnvNames are the variables of a launch line that a session in a tent needs.
// The temp directory and the state home of an account are not among them, since a tent has its own.
var tentEnvNames = []string{
	claudeConfigDirEnv, envFileKey, forkSubagentEnvKey, promptCacheTTLEnvKey, subagentPromptCacheTTLEnvKey,
	bashMaxTimeoutEnvKey, noScribeReminderEnvKey,
}

// TentEnv returns the names of the environment variables a session needs handed into its tent.
func TentEnv() []string { return tentEnvNames }

// tentProgram returns the shell text that starts bin as agent in a tent, for the session sessionID of the run in runDir.
// The arguments of bin follow the text.
func tentProgram(sh shell.Shell, lymPath, bin string, agent shuttleengine.TentAgent, sessionID, runDir string) string {
	line := sh.Invoke(lymPath)
	for _, word := range agent.Words(bin) {
		line += " " + sh.Quote(word)
	}
	return sh.WithEnv(shuttleengine.TentRunEnv, shuttleengine.TentMarker{SessionID: sessionID, RunDir: runDir}.String(), line)
}

// program returns the shell text that starts Claude for spec's session sessionID, whose arguments follow it.
// A session that starts in a tent is recorded first, so that no launch forgets it.
func (c *Claude) program(sh shell.Shell, lymPath, bin string, spec shuttleengine.Spec, sessionID, runDir string) (string, error) {
	if !spec.InTent {
		return sh.Invoke(bin), nil
	}
	absolute, err := filepath.Abs(runDir)
	if err != nil {
		return "", fmt.Errorf("resolve the run directory: %w", err)
	}
	if err := c.recordTentSession(sessionID); err != nil {
		return "", fmt.Errorf("record that the session starts in a tent: %w", err)
	}
	agent := shuttleengine.TentAgentOf(spec, engineName)
	agent.Writable = append(agent.Writable, shuttleengine.HookDir(absolute))
	return tentProgram(sh, lymPath, bin, agent, sessionID, absolute), nil
}

// tentSessionsDir returns the folder with one file per session ever launched in a tent of the hub, named by its id.
// No tent can write there.
func (c *Claude) tentSessionsDir() string {
	return filepath.Join(c.dirs.Board, lymdirs.DotLymDirName, lymdirs.TentDirName, lymdirs.TentSessionsDirName)
}

// tentsUsed reports whether the engine's hub ever launched a session in a tent.
func (c *Claude) tentsUsed() (bool, error) {
	if c.dirs.Board == "" {
		return false, nil
	}
	_, err := os.Stat(c.tentSessionsDir())
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// recordTentSession records that the session was launched in a tent.
func (c *Claude) recordTentSession(sessionID string) error {
	if c.dirs.Board == "" {
		return errors.New("claudeengine: a session starts in a tent only in a hub")
	}
	if err := os.MkdirAll(c.tentSessionsDir(), 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(c.tentSessionsDir(), sessionID), nil, 0o644)
}

// StartedInTent implements shuttleengine.TentSessions.
func (c *Claude) StartedInTent(sessionID string) (bool, error) {
	used, err := c.tentsUsed()
	if err != nil || !used || validateSessionID(sessionID) != nil {
		return false, err
	}
	_, err = os.Stat(filepath.Join(c.tentSessionsDir(), sessionID))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// liveTents returns the process around each live tent of this machine, by every id its session has had.
// An id a session took on in its tent is recorded as one of a tent.
// An id that the run's events alone name counts only when takenOn holds for it.
// One the session has just taken on therefore reads as unproven until it has a transcript.
func (c *Claude) liveTents() (map[string]int, error) {
	if used, err := c.tentsUsed(); err != nil || !used {
		return nil, err
	}
	if os.Getenv(agentname.TentEnv) != "" {
		return nil, errors.New("claudeengine: a process in a tent cannot see which other tents live")
	}
	marked, err := proc.PIDsByEnv(shuttleengine.TentRunEnv)
	if err != nil {
		return nil, fmt.Errorf("claudeengine: look for live tents: %w", err)
	}
	tents := map[string]int{}
	for pid, text := range marked {
		marker, err := shuttleengine.ParseTentMarker(text)
		if err != nil || !marker.Marks(pid) {
			continue
		}
		ids, named, workdir := shuttleengine.RunSessionIDs(c, marker.RunDir)
		for _, id := range named {
			if c.takenOn(id, workdir) {
				ids = append(ids, id)
			}
		}
		for _, id := range append(ids, marker.SessionID) {
			if validateSessionID(id) != nil {
				continue
			}
			if first, held := tents[id]; !held || pid < first {
				tents[id] = pid
			}
			if known, err := c.StartedInTent(id); err == nil && known {
				continue
			}
			if err := c.recordTentSession(id); err != nil {
				logger.Warn("claudeengine: could not record a session as one of a tent", "sessionID", id, "err", err)
			}
		}
	}
	return tents, nil
}

// takenOn reports whether sessionID can be a session that a run whose sessions start in workdir took on.
// Such a session is held by no process outside a tent.
// A known config directory has its transcript in the project directory of workdir;
// none has it in another project directory.
// What cannot be read reads as no.
func (c *Claude) takenOn(sessionID, workdir string) bool {
	if workdir == "" || validateSessionID(sessionID) != nil {
		return false
	}
	if _, held, err := sessionHolder(sessionID, c.registryDirs(), proc.IsAlive, proc.StartTime); held || err != nil {
		return false
	}
	own := projectDirName(workdir)
	found := false
	for _, configDir := range c.knownConfigDirs() {
		projects := filepath.Join(configDir, projectsDirName)
		entries, err := os.ReadDir(projects)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return false
		}
		for _, entry := range entries {
			if _, err := os.Stat(filepath.Join(projects, entry.Name(), sessionID+".jsonl")); err != nil {
				continue
			}
			if entry.Name() != own {
				return false
			}
			found = true
		}
	}
	return found
}

// tentLiveness reports the liveness of the session from the tents of this machine.
// A session never launched in a tent, or one whose tent cannot be looked for, reads as unproven.
func (c *Claude) tentLiveness(sessionID string) shuttleengine.Liveness {
	tents, err := c.liveTents()
	if err != nil {
		return shuttleengine.LivenessUnproven
	}
	if _, live := tents[sessionID]; live {
		return shuttleengine.LivenessAlive
	}
	if inTent, err := c.StartedInTent(sessionID); err != nil || !inTent {
		return shuttleengine.LivenessUnproven
	}
	return shuttleengine.LivenessDead
}

// checkNoTentHolds refuses a resume of the session while a live tent runs it, or when none can be ruled out.
func (c *Claude) checkNoTentHolds(sessionID string) error {
	tents, err := c.liveTents()
	if err != nil {
		return err
	}
	pid, live := tents[sessionID]
	if !live {
		return nil
	}
	return &shuttleengine.SessionHeldError{
		SessionID: sessionID,
		PID:       pid,
		Err:       fmt.Errorf("claudeengine: session %s runs in the tent of live process %d; exit that session first, then resume", sessionID, pid),
	}
}

// transcriptNamedBy returns the transcript_path of a hook payload, empty when the payload names none.
// Once the hub starts sessions in tents, an agent can write the payload itself.
// A path outside the project directories of the known config directories then reads as none.
func (c *Claude) transcriptNamedBy(payload []byte) string {
	path := transcriptPathOf(payload)
	// A hub whose tent sessions cannot be read is taken to have some.
	if used, err := c.tentsUsed(); path == "" || !used && err == nil {
		return path
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	for _, configDir := range c.knownConfigDirs() {
		projects, err := filepath.EvalSymlinks(filepath.Join(configDir, projectsDirName))
		if err != nil {
			continue
		}
		if below, err := filepath.Rel(projects, resolved); err == nil && filepath.IsLocal(below) {
			return path
		}
	}
	logger.Debug("claudeengine: a hook payload names a transcript outside every known config directory", "path", path)
	return ""
}

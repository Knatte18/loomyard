// resume.go implements Claude's resume capabilities.
// It carries a session's transcript into the account a resume runs under.
// It checks that a new run may take over a session.
// It reads the live process that holds one, and the session a pane runs.
// The transcript is read under the project directory of the resolved account's config directory.
// The session registries of every known config directory are read as one set.
// Every fact about either layout stays in this file, per the Shuttle Provider-Seam Invariant.

package claudeengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

var (
	_ shuttleengine.TranscriptCarrier   = (*Claude)(nil)
	_ shuttleengine.SessionResumer      = (*Claude)(nil)
	_ shuttleengine.SessionHolderFinder = (*Claude)(nil)
)

// registryEntry is the subset of one Claude session-registry file that tells which process holds a session.
type registryEntry struct {
	PID       int    `json:"pid"`
	SessionID string `json:"sessionId"`
	ProcStart string `json:"procStart"`
	// PIDDomain names where PID counts, as `linux:<machine id>:pid:[<inode>]`.
	// Its tail is the link text of the PID namespace; empty in an entry of a Claude Code that does not write it.
	PIDDomain string `json:"pidDomain"`
}

// resumeConfigDir returns the config directory a resume of the session that ran in runDir runs under.
// A record in runDir that names a registered number decides: the resume stays on that account.
// Otherwise an engine told a hub board directory and a worktree resolves the account afresh, as a launch would.
// It writes the account to runDir, so the launch that follows reads the same record.
// That covers a record that names `default` or a number the registry no longer holds, and a runDir with none.
// An empty runDir decides nothing.
// The directory is the one the worktree's next launch settles its row to, without writing.
// A launch that would refuse reads as the row as it stands.
// An engine told no hub board directory takes the first known directory.
func (c *Claude) resumeConfigDir(runDir string) (string, error) {
	if runDir != "" {
		_, recorded, found, err := c.recordedAccountLaunch(runDir)
		if err != nil {
			return "", err
		}
		if found {
			return recorded.ConfigDir, nil
		}
	}
	if c.dirs.Board == "" {
		known := c.knownConfigDirs()
		if len(known) == 0 {
			return "", errors.New("claudeengine: no Claude config directory to resume a session under; way forward: set HOME")
		}
		return known[0], nil
	}
	if runDir != "" && c.worktree.Name != "" && c.worktree.AccountDir != "" {
		_, fresh, _, err := c.resolveLaunchAccount(launchRequest{})
		if err != nil {
			return "", fmt.Errorf("claudeengine: resolve the account the resumed session runs under: %w", err)
		}
		if err := writeLaunchedAccount(runDir, fresh); err != nil {
			return "", fmt.Errorf("claudeengine: record the account the resumed session runs under: %w", err)
		}
		return fresh.ConfigDir, nil
	}
	dir, err := c.launchConfigDir()
	if err != nil {
		return "", fmt.Errorf("claudeengine: resolve the account the resumed session runs under: %w", err)
	}
	return dir, nil
}

// CarryTranscript implements shuttleengine.TranscriptCarrier.
// It carries the newest transcript of sessionID for workdir in every known config directory
// into the directory a resume of runDir's session runs under.
// runDir is the run directory of the session.
// When that directory already holds the transcript, nothing is copied and it reports false.
// Otherwise it copies the transcript there with its session directory, leaves the source in place, and reports true.
// A session no known directory holds is copied nowhere and reports false.
// It may record in runDir the account the resume runs under.
func (c *Claude) CarryTranscript(sessionID, workdir, runDir string) (bool, error) {
	if err := validateSessionID(sessionID); err != nil {
		return false, fmt.Errorf("%w; Claude's /status shows the session id", err)
	}
	resolved, err := c.resumeConfigDir(runDir)
	if err != nil {
		return false, err
	}
	// The resolved directory leads, so a copy written as late as the newest one stays where it is.
	source, found := newestTranscript(append([]string{resolved}, c.knownConfigDirs()...), workdir, sessionID)
	if !found {
		return false, nil
	}
	target := projectDirUnder(filepath.Join(resolved, projectsDirName), workdir)
	if filepath.Dir(source) == target {
		return false, nil
	}
	if err := copyTranscript(filepath.Dir(source), target, sessionID); err != nil {
		return false, err
	}
	return true, nil
}

// copyTranscript copies sessionID's transcript and its session directory from fromProject into toProject.
// It creates toProject when it is absent.
// A file already in toProject is replaced whole.
// A copy that failed part way leaves no newer transcript than the source's.
func copyTranscript(fromProject, toProject, sessionID string) error {
	sessionDir := filepath.Join(fromProject, sessionID)
	if info, err := os.Stat(sessionDir); err == nil && info.IsDir() {
		walk := func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			relative, err := filepath.Rel(fromProject, path)
			if err != nil {
				return err
			}
			target := filepath.Join(toProject, relative)
			if entry.IsDir() {
				return os.MkdirAll(target, 0o755)
			}
			if !entry.Type().IsRegular() {
				return nil
			}
			return copyFile(path, target)
		}
		if err := filepath.WalkDir(sessionDir, walk); err != nil {
			return fmt.Errorf("claudeengine: copy the session directory %s into %s: %w", sessionDir, toProject, err)
		}
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("claudeengine: stat the session directory %s: %w", sessionDir, err)
	}

	name := sessionID + ".jsonl"
	if err := copyFile(filepath.Join(fromProject, name), filepath.Join(toProject, name)); err != nil {
		return fmt.Errorf("claudeengine: copy the transcript of session %s into %s: %w", sessionID, toProject, err)
	}
	return nil
}

// copyFile writes the content of source to target atomically, creating target's directory.
func copyFile(source, target string) error {
	data, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	return fsx.AtomicWriteBytes(target, data)
}

// CheckResume implements shuttleengine.SessionResumer.
// It checks that the session has a transcript for workdir under the directory a resume of runDir's session runs under.
// It also checks that no live process holds the session according to the registries of every known config directory.
// So it does that no live tent runs the session, which no registry outside the tent shows.
// The string it returns is a warning that a live holder could not be ruled out.
// It may record in runDir the account the resume runs under.
func (c *Claude) CheckResume(sessionID, workdir, runDir string) (string, error) {
	resolved, err := c.resumeConfigDir(runDir)
	if err != nil {
		return "", err
	}
	projectDir := projectDirUnder(filepath.Join(resolved, projectsDirName), workdir)
	warning, err := checkResumable(sessionID, projectDir, c.registryDirs(), proc.IsAlive, proc.StartTime)
	if err != nil {
		return "", err
	}
	return warning, c.checkNoTentHolds(sessionID)
}

// SessionHolder implements shuttleengine.SessionHolderFinder.
// It reads the session registries of every known config directory as one set.
// The holder of a session in a tent is the process around the tent.
func (c *Claude) SessionHolder(sessionID string) (int, bool, error) {
	pid, held, err := sessionHolder(sessionID, c.registryDirs(), proc.IsAlive, proc.StartTime)
	if held {
		return pid, true, nil
	}
	tents, tentErr := c.liveTents()
	if pid, held := tents[sessionID]; held {
		return pid, true, nil
	}
	if tentErr != nil {
		return 0, false, tentErr
	}
	return 0, false, err
}

// PaneSession returns the id of the live session that the process panePID or a descendant of it runs.
// It also reports whether the session registries of the known config directories name one.
// Of several, as when a session's own shell runs another, it returns the outermost.
func (c *Claude) PaneSession(panePID int) (string, bool) {
	sessionID, holder := "", 0
	for _, registryDir := range c.registryDirs() {
		records, err := readRegistry(registryDir)
		if err != nil {
			c.logPaneSessionReadFailure(registryDir, err)
			continue
		}
		for _, record := range records {
			// A session that ends between the listing and the read removes its file.
			if errors.Is(record.ReadErr, fs.ErrNotExist) {
				continue
			}
			if record.ReadErr != nil {
				c.logPaneSessionReadFailure(record.Path, record.ReadErr)
				continue
			}
			if record.DecodeErr != nil {
				c.logPaneSessionReadFailure(record.Path, record.DecodeErr)
				continue
			}
			if record.Entry.SessionID == "" {
				continue
			}
			pid, held, _, err := liveHolder(record.Entry, proc.IsAlive, proc.StartTime)
			if err != nil {
				c.logPaneSessionReadFailure(record.Path, err)
				continue
			}
			if !held || (pid != panePID && !proc.IsAncestorOf(panePID, pid)) {
				continue
			}
			if holder == 0 || proc.IsAncestorOf(pid, holder) {
				sessionID, holder = record.Entry.SessionID, pid
			}
		}
	}
	return sessionID, holder != 0
}

// logPaneSessionReadFailure logs a failure to read the registry or entry at path.
// The level is Warn the first time path fails and Debug after that.
func (c *Claude) logPaneSessionReadFailure(path string, err error) {
	const message = "claudeengine: could not read a session registry for a pane's session"
	if c.nameReads.first(path) {
		logger.Warn(message, "path", path, "err", err)
		return
	}
	logger.Debug(message, "path", path, "err", err)
}

// sessionsDirName is the directory of a Claude config directory that holds the session registry.
const sessionsDirName = "sessions"

// registryDirs returns the session registry directory of every known config directory.
func (c *Claude) registryDirs() []string {
	known := c.knownConfigDirs()
	registries := make([]string, len(known))
	for i, dir := range known {
		registries[i] = filepath.Join(dir, sessionsDirName)
	}
	return registries
}

// checkResumable refuses a resume unless sessionID is well-formed and has a transcript under projectDir.
// A missing transcript refuses with an error wrapping shuttleengine.ErrNoTranscript.
// It also refuses while a live process in any of registryDirs holds the session, with a *shuttleengine.SessionHeldError.
// A live pid refuses unless its start time differs from the entry's procStart, which proves the pid was reused.
// When either start time cannot be read, the pid still refuses, so two processes never drive one session.
// An unreadable registry or entry, or a process that could not be looked up, returns a warning and the check proceeds.
// It kills, signals and edits nothing.
func checkResumable(sessionID, projectDir string, registryDirs []string, alive func(pid int) bool, startTime func(pid int) (string, bool)) (warning string, err error) {
	if err := validateSessionID(sessionID); err != nil {
		return "", fmt.Errorf("%w; Claude's /status shows the session id", err)
	}

	transcript := filepath.Join(projectDir, sessionID+".jsonl")
	if _, err := os.Stat(transcript); errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("claudeengine: no transcript for session %s in %s; only a session run from this directory can be resumed: %w: %w", sessionID, projectDir, shuttleengine.ErrNoTranscript, err)
	} else if err != nil {
		return "", fmt.Errorf("claudeengine: cannot stat the transcript of session %s: %w", sessionID, err)
	}

	for _, registryDir := range registryDirs {
		records, err := readRegistry(registryDir)
		if err != nil {
			warning = fmt.Sprintf("claudeengine: could not read session registry %s (%v); a live holder of session %s could not be ruled out", registryDir, err, sessionID)
			continue
		}

		for _, record := range records {
			if record.ReadErr != nil {
				warning = fmt.Sprintf("claudeengine: could not read session registry entry %s (%v); a live holder of session %s could not be ruled out", record.Path, record.ReadErr, sessionID)
				continue
			}
			if record.DecodeErr != nil {
				warning = fmt.Sprintf("claudeengine: could not decode session registry entry %s (%v); a live holder of session %s could not be ruled out", record.Path, record.DecodeErr, sessionID)
				continue
			}
			entry := record.Entry
			if entry.SessionID != sessionID {
				continue
			}
			pid, held, proven, err := liveHolder(entry, alive, startTime)
			if err != nil {
				warning = fmt.Sprintf("claudeengine: could not look up the process of session registry entry %s (%v); a live holder of session %s could not be ruled out", record.Path, err, sessionID)
				continue
			}
			if !held {
				continue
			}
			unproven := ""
			if !proven {
				unproven = ", and the pid could not be proven reused"
			}
			return "", &shuttleengine.SessionHeldError{
				SessionID: sessionID,
				PID:       pid,
				Err:       fmt.Errorf("claudeengine: session %s is held by live process %d (%s)%s; exit that session first, then resume", sessionID, pid, record.Path, unproven),
			}
		}
	}
	return warning, nil
}

// sessionHolder returns the pid of the live process a registry entry in registryDirs names as holding sessionID.
// It also reports whether there is such a process.
// A live pid holds the session unless its start time differs from the entry's procStart.
// A live holder found in one entry or registry is returned even when another cannot be read or looked up.
// An error means no live holder was found and one could not be ruled out.
func sessionHolder(sessionID string, registryDirs []string, alive func(pid int) bool, startTime func(pid int) (string, bool)) (int, bool, error) {
	var unreadable error
	// An entry that vanished is one of an ended session, so it never replaces an error that leaves a holder possible.
	note := func(err error) {
		if unreadable == nil || !errors.Is(err, fs.ErrNotExist) {
			unreadable = err
		}
	}
	for _, registryDir := range registryDirs {
		records, err := readRegistry(registryDir)
		if err != nil {
			note(fmt.Errorf("claudeengine: read session registry %s: %w", registryDir, err))
			continue
		}
		for _, record := range records {
			if record.ReadErr != nil {
				note(fmt.Errorf("claudeengine: read session registry entry %s: %w", record.Path, record.ReadErr))
				continue
			}
			if record.DecodeErr != nil {
				note(fmt.Errorf("claudeengine: decode session registry entry %s: %w", record.Path, record.DecodeErr))
				continue
			}
			if record.Entry.SessionID != sessionID {
				continue
			}
			pid, held, _, err := liveHolder(record.Entry, alive, startTime)
			if err != nil {
				note(fmt.Errorf("claudeengine: look up the process of session registry entry %s: %w", record.Path, err))
				continue
			}
			if held {
				return pid, true, nil
			}
		}
	}
	return 0, false, unreadable
}

// liveHolder reports whether entry's process is alive and may still be the one that registered.
// It also reports whether the start time proved it.
// pid is that process's pid in the caller's PID namespace.
// It differs from the entry's for a session in another PID namespace.
// An entry of another PID namespace whose process the caller does not find there holds nothing.
// A start time that differs from the entry's procStart proves the pid reused, which holds nothing.
// An unreadable start time, or an entry with no procStart, holds unproven, so two processes never drive one session.
func liveHolder(entry registryEntry, alive func(pid int) bool, startTime func(pid int) (string, bool)) (pid int, held, proven bool, err error) {
	pid = entry.PID
	ownNamespace, _ := proc.PIDNamespace()
	namespaceStart := strings.Index(entry.PIDDomain, ":pid:[") + 1
	if namespaceStart > 0 && writtenInOtherPIDNamespace(entry, ownNamespace) {
		var found bool
		pid, found, err = proc.PIDInNamespace(entry.PIDDomain[namespaceStart:], entry.PID)
		if err != nil || !found {
			return 0, false, false, err
		}
	}
	if !alive(pid) {
		return 0, false, false, nil
	}
	live, readable := startTime(pid)
	if readable && entry.ProcStart != "" {
		return pid, live == entry.ProcStart, true, nil
	}
	return pid, true, false, nil
}

// registryRecord is one session-registry file as read.
// It holds the decoded entry, or the error that stopped it being read or decoded.
type registryRecord struct {
	Path      string
	Entry     registryEntry
	ReadErr   error
	DecodeErr error
}

// readRegistry reads every .json file in registryDir, in directory order.
// A directory that does not exist is an empty registry, since a known config directory may never have run a session.
func readRegistry(registryDir string) ([]registryRecord, error) {
	dirEntries, err := os.ReadDir(registryDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var records []registryRecord
	for _, e := range dirEntries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		record := registryRecord{Path: filepath.Join(registryDir, e.Name())}
		data, err := os.ReadFile(record.Path)
		if err != nil {
			record.ReadErr = err
		} else {
			record.DecodeErr = json.Unmarshal(data, &record.Entry)
		}
		records = append(records, record)
	}
	return records, nil
}

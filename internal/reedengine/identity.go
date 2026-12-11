// identity.go keeps reed's strand identity records, which place each strand outside every worktree.
// The add that creates a strand writes its record, and each launch of its pane binds the record to that pane.
// The paths that lose the pane clear the binding.
// The removal of the strand deletes its record.

package reedengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/state"
)

// StrandIdentity is reed's record of one strand, kept under the per-user lym state directory where no tent can write it.
// Reed writes it at the strand's add alone, never at a resume, replay or relaunch, and deletes it with the strand.
// The strand's own fields outlive a cleared binding, so a held or unbound strand stays placed.
// The binding counts only on the server Socket names: pane ids restart with a reborn server and repeat across servers.
type StrandIdentity struct {
	// GUID is the strand's GUID, which also names the record's file.
	GUID string `json:"guid"`
	// Name is the strand's full agent name.
	Name string `json:"name"`
	// Worktree is the anchor of the worktree whose reed engine added the strand.
	Worktree string `json:"worktree"`
	// Starter is the full name of the strand whose process asked for the add;
	// empty when that process ran in no strand.
	Starter string `json:"starter,omitempty"`
	// Socket is the path of the socket of the reed tmux server the strand's pane runs on.
	Socket string `json:"socket"`
	// Binding is the pane the strand runs in; nil while it runs in none, as when held or after a server rebirth.
	Binding *PaneBinding `json:"binding,omitempty"`
}

// PaneBinding names the pane a strand runs in, by its tmux pane id and the pid of the pane's process.
type PaneBinding struct {
	PaneID  string `json:"paneId"`
	PanePID int    `json:"panePid"`
}

// identityLockSuffix ends the name of a record's lock file, which sits beside the record.
const identityLockSuffix = ".lock"

// errLeaveIdentity stops a record's rewrite with nothing written.
var errLeaveIdentity = errors.New("leave the strand identity record as it is")

// identityDir returns the directory that holds the identity records of the strands this engine adds.
func (e *Engine) identityDir() (string, error) {
	return StrandIdentityDir(e.geom.AnchorPath)
}

// StrandIdentityDir returns the directory that holds the identity records of the strands added from anchorPath.
// It sits under the per-user lym state directory, in a directory of its own per anchor, named by the anchor's hash.
// It fails when the state directory or the anchor's hash cannot be resolved.
func StrandIdentityDir(anchorPath string) (string, error) {
	userStateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return "", fmt.Errorf("resolve the strand identity directory: %w", err)
	}
	anchorHash, err := standalonestate.Hash8(anchorPath)
	if err != nil {
		return "", fmt.Errorf("resolve the strand identity directory of %s: %w", anchorPath, err)
	}
	return filepath.Join(userStateDir, lymdirs.ReedIdentityDirName, anchorHash), nil
}

// RemoveStrandIdentityDir deletes every identity record of the anchor at anchorPath, which may no longer exist.
// An anchor with no records is no error.
// A gone anchor is found only when anchorPath is spelled with its symlinks already resolved.
func RemoveStrandIdentityDir(anchorPath string) error {
	dir, err := StrandIdentityDir(anchorPath)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("delete the strand identity directory %s: %w", dir, err)
	}
	return nil
}

// identityPaths returns the record of guid under this engine's anchor and the lock beside it.
// A guid read back from a session-writable state file is checked before it names a file:
// one that is no plain file name, or a directory that does not resolve, is logged at Warn and answers false.
func (e *Engine) identityPaths(guid string) (string, string, bool) {
	if !isPlainFileName(guid) || strings.HasSuffix(guid, identityLockSuffix) {
		logger.Warn("reed: strand GUID is no plain file name, so it names no identity record", "strand", guid)
		return "", "", false
	}
	dir, err := e.identityDir()
	if err != nil {
		logger.Warn("reed: the strand identity record is left as it is", "strand", guid, "err", err)
		return "", "", false
	}
	path := filepath.Join(dir, guid)
	return path, path + identityLockSuffix, true
}

// ownsIdentity reports whether record is this engine's own: its worktree is this engine's anchor,
// and its socket this engine's server.
// A GUID a tent writes into its reed state therefore reaches no record of another worktree or server.
func (e *Engine) ownsIdentity(record StrandIdentity) bool {
	return record.Worktree == e.geom.AnchorPath && record.Socket == ServerSocketPath(e.Socket())
}

// writeStrandIdentityLocked writes the identity record of s, a strand this engine's add just created, with no binding.
// Its starter is the strand the adding process runs in, as that process's agentname.StrandNameEnv names it.
// A record that cannot be written is logged at Warn and the add goes on:
// the strand then has no record, as a strand added before records were kept has none.
func (e *Engine) writeStrandIdentityLocked(s Strand) {
	path, lockPath, ok := e.identityPaths(s.GUID)
	if !ok {
		return
	}
	record := StrandIdentity{
		GUID:     s.GUID,
		Name:     s.Name,
		Worktree: e.geom.AnchorPath,
		Starter:  os.Getenv(agentname.StrandNameEnv),
		Socket:   ServerSocketPath(e.Socket()),
	}
	if err := state.WriteJSON(path, lockPath, record); err != nil {
		logger.Warn("reed: the strand's identity record could not be written, so the strand has none", "strand", s.GUID, "path", path, "err", err)
	}
}

// updateOwnIdentityLocked rewrites the identity record of guid through change, when the record is this engine's own.
// change answers whether it changed the record; a record it leaves as it is is not written.
// A strand with no record, and another engine's record, are left as they are.
// A failure is logged at Warn: a binding left set names a pane that is gone, which no live pane then matches.
func (e *Engine) updateOwnIdentityLocked(guid string, change func(*StrandIdentity) bool) {
	path, lockPath, ok := e.identityPaths(guid)
	if !ok {
		return
	}
	// A strand added before records were kept has none, and the update creates none for it.
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return
	}
	err := state.UpdateJSON(path, lockPath, func(record StrandIdentity, found bool) (StrandIdentity, error) {
		if !found || !e.ownsIdentity(record) || !change(&record) {
			return record, errLeaveIdentity
		}
		return record, nil
	})
	if err != nil && !errors.Is(err, errLeaveIdentity) {
		logger.Warn("reed: the strand's identity record could not be rewritten", "strand", guid, "path", path, "err", err)
	}
}

// bindStrandIdentityLocked binds the identity record of guid to the pane paneID, whose process is panePID.
// A pane whose process pid is unknown, zero or less, clears the binding instead, since no live pane would match it.
func (e *Engine) bindStrandIdentityLocked(guid, paneID string, panePID int) {
	if panePID <= 0 {
		e.clearIdentityBindingsLocked([]string{guid})
		return
	}
	binding := PaneBinding{PaneID: paneID, PanePID: panePID}
	e.updateOwnIdentityLocked(guid, func(record *StrandIdentity) bool {
		if record.Binding != nil && *record.Binding == binding {
			return false
		}
		record.Binding = &binding
		return true
	})
}

// clearIdentityBindingsLocked clears the binding of the identity record of each strand in guids.
func (e *Engine) clearIdentityBindingsLocked(guids []string) {
	for _, guid := range guids {
		e.updateOwnIdentityLocked(guid, clearIdentityBinding)
	}
}

// clearIdentityBinding clears record's binding and reports whether it held one.
func clearIdentityBinding(record *StrandIdentity) bool {
	if record.Binding == nil {
		return false
	}
	record.Binding = nil
	return true
}

// clearAllPaneBindingsLocked clears every pane binding of st's strands after a server rebirth,
// and the binding of every identity record this engine owns.
// The records are found by a listing of the anchor's record directory, never through st,
// so a strand the state file no longer names keeps no binding to a pane id the reborn server reuses.
func (e *Engine) clearAllPaneBindingsLocked(st *ReedState) {
	clearAllPaneBindings(st)
	e.clearIdentityBindingsLocked(e.identityGUIDsLocked())
}

// deleteStrandIdentitiesLocked deletes the identity record, and its lock, of each strand in guids that this engine owns.
// A record of another engine, or one that does not parse, is left: a GUID in the state file cannot delete it.
// A failure is logged at Warn and never fails the removal that triggered it.
func (e *Engine) deleteStrandIdentitiesLocked(guids []string) {
	for _, guid := range guids {
		path, lockPath, ok := e.identityPaths(guid)
		if !ok {
			continue
		}
		record, found, err := state.ReadJSON[StrandIdentity](path, lockPath)
		if err != nil {
			logger.Warn("reed: the strand's identity record could not be read, so it is not deleted", "strand", guid, "path", path, "err", err)
			continue
		}
		if !found || !e.ownsIdentity(record) {
			continue
		}
		for _, file := range []string{path, lockPath} {
			if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
				logger.Warn("reed: the strand's identity record could not be deleted", "strand", guid, "path", file, "err", err)
			}
		}
	}
}

// identityGUIDsLocked lists the GUIDs of the identity records in this engine's anchor directory.
// Lock files and the temporary files of a rewrite are skipped, and a directory that does not exist lists none.
// A listing that fails is logged at Warn and lists none.
func (e *Engine) identityGUIDsLocked() []string {
	dir, err := e.identityDir()
	if err != nil {
		logger.Warn("reed: the strand identity records could not be listed", "err", err)
		return nil
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		logger.Warn("reed: the strand identity records could not be listed", "dir", dir, "err", err)
		return nil
	}
	var guids []string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || strings.HasSuffix(name, identityLockSuffix) || strings.HasPrefix(name, ".") {
			continue
		}
		guids = append(guids, name)
	}
	return guids
}

// strandGUIDsBoundTo returns the GUIDs of the strands in strands whose pane binding is one of paneIDs.
func strandGUIDsBoundTo(strands []Strand, paneIDs []string) []string {
	bound := make(map[string]bool, len(paneIDs))
	for _, id := range paneIDs {
		bound[id] = true
	}
	var guids []string
	for _, s := range strands {
		if s.PaneID != "" && bound[s.PaneID] {
			guids = append(guids, s.GUID)
		}
	}
	return guids
}

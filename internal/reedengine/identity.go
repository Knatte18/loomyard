// identity.go keeps reed's strand identity records, which place each strand outside every worktree.
// A strand's record is written when the strand is added and deleted when it is removed;
// each launch of its pane binds the record to that pane, and losing the pane clears the binding.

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

// StrandIdentity is reed's record of one strand, kept under the per-user lym state directory.
// Reed writes it at the strand's add alone, never at a resume or relaunch, and deletes it with the strand.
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

// RemoveStrandIdentityDir deletes every identity record and the removal log of the anchor at anchorPath.
// The anchor may no longer exist, and one with no records is no error.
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
// A GUID written into a worktree's reed state therefore reaches no record of another worktree or server.
func (e *Engine) ownsIdentity(record StrandIdentity) bool {
	return record.Worktree == e.geom.AnchorPath && record.Socket == ServerSocketPath(e.Socket())
}

// writeStrandIdentityLocked writes the identity record of s, a strand this engine's add just created, with no binding.
// Its starter is the strand the adding process runs in, as that process's environment names it.
// A failure is only logged, at Warn, and leaves the strand with no record.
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
	// A strand may have no record, and the update creates none for it.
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
// The records must never be found through st:
// a strand the state file no longer names would then keep a binding to a pane id the reborn server reuses.
func (e *Engine) clearAllPaneBindingsLocked(st *ReedState) {
	clearAllPaneBindings(st)
	e.clearIdentityBindingsLocked(e.identityGUIDsLocked())
}

// deleteStrandIdentitiesLocked deletes the identity record, and its lock, of each strand in guids that this engine owns.
// A record of another engine, or one that does not parse, is left: a GUID in the state file cannot delete it.
// A failure is only logged, at Warn.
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

// StrandLossCause returns, for an error, why the strand table no longer holds the strand guid.
// It quotes the recorded removal of the strand when there is one, and otherwise names the likeliest reason.
// The strand must once have been in the table.
// No phrase proves that the strand's agent has ended.
func (e *Engine) StrandLossCause(guid string) string {
	const agentUnknown = `which says nothing about the agent: its process may still be working in its pane. Check "lym reed status"`
	removal, recorded, logErr := e.recordedRemoval(guid)
	if logErr != nil {
		logger.Warn("reed: the removal log could not be read", "strand", guid, "err", logErr)
	}
	if recorded {
		return removal.String() + `. A removal normally ends the pane; check "lym reed status" and the pane before starting another agent`
	}
	path, lockPath, ok := e.identityPaths(guid)
	if !ok {
		return "the strand's identity record could not be located, so the cause is unknown, " + agentUnknown
	}
	found := false
	var err error
	// A locked read creates the lock file, which would put back the one a removal deleted.
	if _, statErr := os.Lstat(path); !errors.Is(statErr, os.ErrNotExist) {
		_, found, err = state.ReadJSON[StrandIdentity](path, lockPath)
	}
	switch {
	case err != nil:
		return fmt.Sprintf("the strand's identity record could not be read (%v), so the cause is unknown, %s", err, agentUnknown)
	case found:
		return reedStateFileName + " was lost or rebuilt without the strand, " + agentUnknown
	case logErr != nil:
		return fmt.Sprintf("the removal log could not be read (%v), so who removed the strand is unknown, %s", logErr, agentUnknown)
	default:
		return "neither an identity record of the strand nor a record of its removal is left, so who removed it is unknown " +
			"(the worktree's teardown deletes both, and an older lym records no removal). " +
			`Check "lym reed status" and the pane before starting another agent`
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
		if isIdentityRecord(entry) {
			guids = append(guids, entry.Name())
		}
	}
	return guids
}

// isIdentityRecord reports whether entry, of an anchor's directory of identity records, is a record.
// A lock file and the temporary file of a rewrite are none.
func isIdentityRecord(entry os.DirEntry) bool {
	name := entry.Name()
	return entry.Type().IsRegular() && !strings.HasSuffix(name, identityLockSuffix) && !strings.HasPrefix(name, ".")
}

// ScanStrandIdentities lists the identity records under the per-user state directory whose Socket equals socketPath.
// Those are the records of the strands on that reed server, across every anchor.
// Lock files, the dot files of a rewrite and a record that does not decode are skipped.
// A missing records directory lists none.
func ScanStrandIdentities(socketPath string) ([]StrandIdentity, error) {
	userStateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return nil, fmt.Errorf("resolve the strand identity directory: %w", err)
	}
	root := filepath.Join(userStateDir, lymdirs.ReedIdentityDirName)
	anchors, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list the strand identity directory %s: %w", root, err)
	}
	var records []StrandIdentity
	for _, anchor := range anchors {
		if !anchor.IsDir() {
			continue
		}
		anchorDir := filepath.Join(root, anchor.Name())
		entries, err := os.ReadDir(anchorDir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("list the strand identity directory %s: %w", anchorDir, err)
		}
		for _, entry := range entries {
			if !isIdentityRecord(entry) {
				continue
			}
			path := filepath.Join(anchorDir, entry.Name())
			record, found, err := state.ReadJSON[StrandIdentity](path, path+identityLockSuffix)
			if err != nil || !found || record.Socket != socketPath {
				continue
			}
			records = append(records, record)
		}
	}
	return records, nil
}

// serverRecordsLocked lists the identity records of the strands on this engine's own server.
// A failed scan is logged at Warn and lists none.
func (e *Engine) serverRecordsLocked() []StrandIdentity {
	records, err := ScanStrandIdentities(ServerSocketPath(e.Socket()))
	if err != nil {
		logger.Warn("reed: the strand identity records could not be scanned", "err", err)
		return nil
	}
	return records
}

// sessionPanes returns live plus every pane of windows that live does not hold.
// That is every pane of the session, own windows included.
func sessionPanes(live []LivePane, windows []windowPane) []LivePane {
	held := make(map[string]bool, len(live))
	for _, p := range live {
		held[p.ID] = true
	}
	all := append([]LivePane(nil), live...)
	for _, w := range windows {
		if !held[w.PaneID] {
			all = append(all, w.livePane())
			held[w.PaneID] = true
		}
	}
	return all
}

// liveRecordBindings returns the ids of the panes in live that a record's binding names.
// A pane counts only when it is not dead and carries the binding's own pid.
func liveRecordBindings(records []StrandIdentity, live []LivePane) map[string]bool {
	bound := make(map[string]bool)
	for _, record := range records {
		if record.Binding == nil {
			continue
		}
		for _, p := range live {
			if !p.Dead && p.ID == record.Binding.PaneID && p.PID == record.Binding.PanePID {
				bound[p.ID] = true
			}
		}
	}
	return bound
}

// restoreRecordBindings sets the PaneID of each strand in strands whose record of the worktree anchor binds a live pane.
// The pane must be in live, not dead, with the binding's pid.
// No other strand keeps a claim on that pane.
// It answers the GUIDs it restored.
func restoreRecordBindings(strands []Strand, records []StrandIdentity, anchor string, live []LivePane) []string {
	livePanes := liveRecordBindings(records, live)
	var restored []string
	for _, record := range records {
		if record.Worktree != anchor || record.Binding == nil || !livePanes[record.Binding.PaneID] {
			continue
		}
		idx := strandIndex(strands, record.GUID)
		if idx == -1 || strands[idx].PaneID == record.Binding.PaneID {
			continue
		}
		for i := range strands {
			if strands[i].PaneID == record.Binding.PaneID {
				strands[i].PaneID = ""
			}
		}
		strands[idx].PaneID = record.Binding.PaneID
		restored = append(restored, record.GUID)
	}
	return restored
}

// restoreRecordBindingsLocked restores into st the pane binding of every strand whose identity record binds a live pane.
// live is the session's panes, own windows included.
// reed.json is the confined session's to write, so a binding it lost or rewrote is read back from the record.
// The restored GUIDs are logged at Info, and the state is saved when any changed.
func (e *Engine) restoreRecordBindingsLocked(st *ReedState, live []LivePane) {
	restored := restoreRecordBindings(st.Strands, e.serverRecordsLocked(), e.geom.AnchorPath, live)
	if len(restored) == 0 {
		return
	}
	logger.Info("reed: restored strand pane bindings from the identity records", "socket", e.Socket(), "guids", restored)
	if err := SaveState(e.stateDir(), st); err != nil {
		logger.Warn("reed: the restored strand pane bindings could not be saved", "err", err)
	}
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

// movedhub.go makes a worktree's strand table and strand identity records name the place its hub was moved to.

package reedengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/movedpath"
	"github.com/Knatte18/loomyard/internal/state"
)

// MendedAnchor is what mending one worktree's records changed.
type MendedAnchor struct {
	// StrandTable reports whether the strand table was rewritten.
	StrandTable bool
	// Identities counts the strand identity records that were moved or rewritten.
	Identities int
}

// MendMovedAnchor rewrites the records of the worktree anchored at anchorPath in the moved hub of move.
// dotLymDir holds the worktree's strand table, whose launch and resume lines then name the present place.
// Its strand identity records follow to the directory of anchorPath, bound to no pane, on the server of the moved hub.
// No reed server of the hub may run.
// A second call changes nothing.
func MendMovedAnchor(dotLymDir, anchorPath string, move movedpath.Move) (MendedAnchor, error) {
	var mended MendedAnchor
	table := filepath.Join(dotLymDir, reedStateFileName)
	rewritten, tableErr := state.RewriteFile(table, table+".lock", move.InJSON)
	mended.StrandTable = rewritten

	var failures []error
	for _, former := range move.Former(anchorPath) {
		if err := takeIdentityRecords(former, anchorPath); err != nil {
			failures = append(failures, err)
		}
	}
	identities, err := rewriteIdentities(anchorPath, ServerSocketPath(ServerName(move.Path())))
	mended.Identities = identities
	return mended, errors.Join(append(failures, tableErr, err)...)
}

// takeIdentityRecords moves the identity records of the anchor former to the directory of the anchor present.
// A strand that already has a record there keeps that one.
// The former anchor's directory is then deleted, its removal log with it.
func takeIdentityRecords(former, present string) error {
	from, err := StrandIdentityDir(former)
	if err != nil {
		return err
	}
	to, err := StrandIdentityDir(present)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(from)
	if errors.Is(err, os.ErrNotExist) || from == to {
		return nil
	}
	if err != nil {
		return fmt.Errorf("list the strand identity directory %s: %w", from, err)
	}
	if err := os.MkdirAll(to, 0o755); err != nil {
		return fmt.Errorf("create the strand identity directory %s: %w", to, err)
	}
	for _, entry := range entries {
		record := filepath.Join(to, entry.Name())
		if _, err := os.Lstat(record); err == nil || !isIdentityRecord(entry) {
			continue
		}
		if err := os.Rename(filepath.Join(from, entry.Name()), record); err != nil {
			return fmt.Errorf("move a strand identity record: %w", err)
		}
	}
	return RemoveStrandIdentityDir(former)
}

// rewriteIdentities makes every identity record in the directory of the anchor anchorPath name that anchor and socket.
// It clears the binding of each record it rewrites, and returns how many those are.
func rewriteIdentities(anchorPath, socket string) (int, error) {
	dir, err := StrandIdentityDir(anchorPath)
	if err != nil {
		return 0, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("list the strand identity directory %s: %w", dir, err)
	}
	rewritten := 0
	var failures []error
	for _, entry := range entries {
		if !isIdentityRecord(entry) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		err := state.UpdateJSON(path, path+identityLockSuffix, func(record StrandIdentity, found bool) (StrandIdentity, error) {
			if !found || record.Worktree == anchorPath && record.Socket == socket {
				return record, errLeaveIdentity
			}
			record.Worktree, record.Socket, record.Binding = anchorPath, socket, nil
			return record, nil
		})
		switch {
		case err == nil:
			rewritten++
		case !errors.Is(err, errLeaveIdentity):
			failures = append(failures, fmt.Errorf("rewrite the strand identity record %s: %w", path, err))
		}
	}
	return rewritten, errors.Join(failures...)
}

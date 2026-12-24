// origin.go reads and writes fabric's provenance record for one worktree pair.
// The record, _lym/fabric/origin.json, is a tracked file on the weft branch.

package fabricengine

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/state"
)

const originRecordLockFileName = "origin.json.lock"

// OriginRecordPath returns the origin record's path for reading, through l's own anchored worktree.
func OriginRecordPath(l *lymcwd.Location) string {
	return filepath.Join(l.AnchorPath(), fabriclayout.OriginRecordRel())
}

// OriginRecordPathFor returns the origin record's path for writing, in the weft worktree for slug, under l's anchor.
func OriginRecordPathFor(l *lymcwd.Location, slug string) string {
	return filepath.Join(RecordsWorktreePath(l, slug), l.AnchorRel, fabriclayout.OriginRecordRel())
}

// originLockPath returns the origin record's lock file path within weftPath's .weft lock directory.
// The lock must not be path+".lock", which would leave a never-tracked ".lock" file beside a tracked record.
func originLockPath(weft *gitrepo.Repo, weftPath string) (string, error) {
	lockDir, err := ensureWeftLockDirAt(weft, weftPath)
	if err != nil {
		return "", err
	}
	return filepath.Join(lockDir, originRecordLockFileName), nil
}

// ReadOrigin reads the origin record for l's worktree pair.
// A false second return means no record exists for this worktree and is not an error.
// It creates no directory and seeds no exclude, so reading a pair still being built leaves nothing behind.
func ReadOrigin(l *lymcwd.Location) (fabriclayout.Origin, bool, error) {
	lockPath := filepath.Join(fabriclayout.RecordsLockDirPath(RecordsWorktree(l)), originRecordLockFileName)
	return state.ReadJSON[fabriclayout.Origin](OriginRecordPath(l), lockPath)
}

// ReadOriginFor reads the origin record of slug's worktree pair, for a caller that runs outside that pair.
// A false second return means an absent weft worktree or record, and is not an error.
// It creates no directory and seeds no exclude, so reading a half-present pair never recreates a path it has lost.
func ReadOriginFor(l *lymcwd.Location, slug string) (fabriclayout.Origin, bool, error) {
	pair, err := lymcwd.NamedWorktree(l.HubPath, slug)
	if err != nil {
		return fabriclayout.Origin{}, false, err
	}
	weftPath := RecordsWorktreePath(pair, slug)
	path := OriginRecordPathFor(pair, slug)
	recordPresent := true
	if _, err := os.Stat(path); err != nil {
		if !os.IsNotExist(err) {
			return fabriclayout.Origin{}, false, err
		}
		recordPresent = false
	}
	lockDir := filepath.Join(weftPath, fabriclayout.RecordsLockDirName)
	lockDirPresent := false
	if recordPresent {
		lockDirPresent = true
		if _, err := os.Stat(lockDir); err != nil {
			if !os.IsNotExist(err) {
				return fabriclayout.Origin{}, false, err
			}
			lockDirPresent = false
		}
	}
	read, missingLockDir := fabriccore.ReadOriginForVerdict(recordPresent, lockDirPresent)
	if missingLockDir {
		return fabriclayout.Origin{}, false, fmt.Errorf("weft worktree %s has an origin record but its %s lock directory is missing; run `lym fabric reconcile` to restore it; a session lym refuses the verb from reports status: FAILED and the orch runs it", weftPath, fabriclayout.RecordsLockDirName)
	}
	if !read {
		return fabriclayout.Origin{}, false, nil
	}
	return state.ReadJSON[fabriclayout.Origin](path, filepath.Join(lockDir, originRecordLockFileName))
}

// WriteOrigin writes the origin record o for slug's worktree pair, then records KindFileWritten in rec.
// To repair a worktree's own record, pass that worktree's name as slug.
func WriteOrigin(rec *Mutations, l *lymcwd.Location, slug string, o fabriclayout.Origin) error {
	return writeOrigin(rec, newSnapshotReader(l.HubPath, nil), l, slug, o)
}

// writeOrigin writes the origin record o for slug's worktree pair, reading git through reader,
// then records KindFileWritten in rec.
func writeOrigin(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, slug string, o fabriclayout.Origin) error {
	pair, err := lymcwd.NamedWorktree(l.HubPath, slug)
	if err != nil {
		return err
	}
	weftPath := RecordsWorktreePath(pair, slug)
	lockPath, err := originLockPath(reader.repo(weftPath), weftPath)
	if err != nil {
		return err
	}
	path := OriginRecordPathFor(pair, slug)
	if err := state.WriteJSON(path, lockPath, o); err != nil {
		return err
	}
	rec.Append(fabriclayout.KindFileWritten, path, "")
	return nil
}

const beamMarkSubjectPrefix = "fabric: mark beam "

// MarkBeam writes the beam mark into the origin record of slug's pair, keeping the record's parent fields.
// It then commits that one path on the pair's records branch, and pushes nothing.
// It reports false and writes nothing when the record already carries the mark.
func MarkBeam(rec *Mutations, l *lymcwd.Location, slug string) (bool, error) {
	pair, err := lymcwd.NamedWorktree(l.HubPath, slug)
	if err != nil {
		return false, err
	}
	weftPath := RecordsWorktreePath(pair, slug)
	origin, found, err := ReadOriginFor(l, slug)
	if err != nil {
		return false, err
	}
	worktreePresent := true
	if !found {
		_, statErr := os.Stat(weftPath)
		worktreePresent = statErr == nil
	}
	mark, missingWorktree, missingRecord := fabriccore.MarkBeamVerdict(found, origin.Beam, worktreePresent)
	if missingWorktree || missingRecord {
		return false, missingOriginRecordError(pair, slug, weftPath)
	}
	if !mark {
		return false, nil
	}
	origin.Beam = true
	if err := WriteOrigin(rec, l, slug, origin); err != nil {
		return false, err
	}
	if _, _, err := CommitRecordsPaths(rec, weftPath, pair.AnchorRel, []string{fabriclayout.OriginRecordRel()}, beamMarkSubjectPrefix+slug, SyncOptions{}); err != nil {
		return false, fmt.Errorf("commit the beam mark of %s: %w", slug, err)
	}
	return true, nil
}

// missingOriginRecordError returns the error for a mark on slug's pair
// when its records worktree at weftPath, or the origin record in it, is missing.
// The message gives the way forward.
func missingOriginRecordError(l *lymcwd.Location, slug, weftPath string) error {
	if _, err := os.Stat(weftPath); err != nil {
		return fmt.Errorf("pair %q has no records worktree at %s, so its origin record cannot be marked; way forward: run `lym fabric reconcile`, which recreates the records worktree, then re-run the verb", slug, weftPath)
	}
	recordPath := filepath.ToSlash(filepath.Join(l.AnchorRel, fabriclayout.OriginRecordRel()))
	return fmt.Errorf("pair %q has no origin record at %s in its records worktree %s, and a mark on a missing record would invent its parents; way forward: restore the record from the records history in that worktree, with `git checkout HEAD -- %s` while the deletion is uncommitted, else from the commit before the one that deleted it (`git log -1 --format=%%H -- %s` names that commit, and `git checkout <commit>^ -- %s` restores it), then re-run the verb; `lym fabric reconcile` never rewrites a deleted record", slug, recordPath, weftPath, recordPath, recordPath, recordPath)
}

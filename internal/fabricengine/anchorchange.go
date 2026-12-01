// anchorchange.go changes one worktree's anchor: it moves the weft to a new directory or integrates an upstream change.
// It also recovers a change a kill left half done.
// A change is three calls that interleave with its session, run and dobby steps: BeginAnchorChange, Apply, then Finish.

package fabricengine

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/state"
)

// AnchorChange is one change of a worktree's anchor from one directory of its warp checkout to another.
// It holds the weft's move lock from the moment the change is begun until it is closed,
// and the move record names the change on disk for as long as it stands.
// A change with nothing to do takes no lock and writes no record.
// It has nothing to do when the worktree already sits at the requested anchor.
type AnchorChange struct {
	pair     lymcwd.Location
	weftPath string
	names    []string
	// from and to are the anchors the change moves between.
	from, to string
	// kind is the record's kind, empty for a change with nothing to do.
	kind string
	// upstream is the weft's upstream tip an integration rebuilds on, empty until it is known.
	upstream string
	// landed reports that the weft already carries the change, so a re-run goes straight to the wiring.
	landed bool
	// freshRecord reports that the change wrote the record, with no record standing before it.
	freshRecord bool
	applied     bool
	closed      bool
	moveLock    *lock.FileLock
	// recovered holds what the recovery of a killed change did while the change was begun;
	// the recorder Apply is given receives it.
	recovered *Mutations
	// seams stands in for the failures of the weft move; its zero value is production.
	seams anchorSeams
	// facts are what the change read and what its actions made, as the core's rules take them.
	facts fabriccore.AnchorChangeFacts
	// applySnapshot is the snapshot the run of the records steps ended on.
	applySnapshot fabriccore.Snapshot
}

// NoOp reports whether the worktree already sits at the requested anchor, so applying or finishing it does nothing.
func (c *AnchorChange) NoOp() bool { return c.kind == "" }

// From returns the anchor the change moves the worktree from.
func (c *AnchorChange) From() string { return c.from }

// To returns the anchor the change moves the worktree to.
func (c *AnchorChange) To() string { return c.to }

// locationAt returns the pair's Location at anchor.
func (c *AnchorChange) locationAt(anchor string) *lymcwd.Location {
	at := c.pair
	at.AnchorRel = anchor
	return &at
}

// rerun returns the verb that finishes this change after a stop, for a way forward.
func (c *AnchorChange) rerun() string {
	return fmt.Sprintf("`lym fabric anchor %s --set %s`", c.pair.WorktreeName, c.to)
}

// movesLymDir reports whether the change relocates the weft's `.lym` directory.
func (c *AnchorChange) movesLymDir() bool {
	return filepath.Clean(c.from) != filepath.Clean(c.to)
}

// BeginAnchorChange validates the change of the worktree pair to the directory target.
// It refuses what cannot be settled, and it holds the move lock for it.
//
// Nothing is moved before every refusal has been judged:
// an empty own marker; a target the warp checkout cannot hold; a held move lock;
// with a standing record from a killed run, a target other than the record's;
// and with no record, a weft with no committed marker or with uncommitted changes under its anchor.
// Each refusal names its next step.
//
// The kind is integrate when the fetched upstream has commits the tip lacks and the two tips carry different anchors.
// Otherwise the kind is move when target differs from the pair's anchor, and none when it does not.
// A change of kind none takes no lock.
// A change of any other kind writes the move record with this process's pid and start time.
// It keeps the standing record's other fields.
// A standing record whose change did not land is recovered here, before the clean tree is judged:
// the weft's paths go back to HEAD and `.lym` back to the old anchor.
// The caller ends the change with Close.
func (t *Topology) BeginAnchorChange(pair *lymcwd.Location, target string) (*AnchorChange, error) {
	slug := pair.WorktreeName
	weftPath := RecordsWorktreePath(pair, slug)
	if _, err := os.Stat(weftPath); err != nil {
		return nil, fmt.Errorf("the records worktree of %s is not readable at %s: %w; run `lym fabric reconcile`", slug, weftPath, err)
	}
	if err := refuseEmptyOwnMarker(weftPath); err != nil {
		return nil, err
	}
	record, standing, err := ReadMoveRecord(weftPath)
	if err != nil {
		return nil, err
	}
	basis := *pair
	if standing {
		basis.AnchorRel = record.A
	}
	names, err := RepoWiredNames(&basis)
	if err != nil {
		return nil, fmt.Errorf("load the wired names to change the anchor of %s: %w", slug, err)
	}
	if err := validateAnchorTarget(&basis, target, names); err != nil {
		return nil, err
	}
	to, err := lymcwd.ValidateAnchorRel(target)
	if err != nil {
		return nil, err
	}

	if _, err := ensureWeftLockDirAt(weftPath); err != nil {
		return nil, err
	}
	moveLock, acquired, err := lock.TryAcquireWriteLock(moveLockPath(weftPath))
	if err != nil {
		return nil, fmt.Errorf("take the move lock of %s: %w", weftPath, err)
	}
	if !acquired {
		return nil, heldMoveRefusal(slug, weftPath, to)
	}

	c := &AnchorChange{pair: basis, weftPath: weftPath, names: names, from: basis.AnchorRel, to: to, moveLock: moveLock, recovered: NewMutations(pair.HubPath), seams: t.anchor}
	c.facts = fabriccore.AnchorChangeFacts{
		Slug: slug, WeftPath: weftPath, MarkerName: lymcwd.AnchorFileName, LymDirName: lymdirs.DotLymDirName,
		Target: to, From: c.from, To: c.to,
	}
	if standing {
		err = c.resume(record)
	} else {
		err = c.start()
	}
	if err == nil && !c.NoOp() {
		err = c.writeRecord(record, standing)
	}
	if err != nil || c.NoOp() {
		c.Close()
		if err != nil {
			return nil, err
		}
		return c, nil
	}
	c.freshRecord = !standing
	return c, nil
}

// heldMoveRefusal returns the refusal for a move lock another process holds.
// A holder whose record names a live process is a change in progress;
// any other holder is a change still starting, before its record exists or beside the record of a killed run.
func heldMoveRefusal(slug, weftPath, target string) error {
	if record, found, err := ReadMoveRecord(weftPath); err == nil && found && recordNamesLiveHolder(record) {
		if wayForward, standing, err := MoveInProgress(slug, weftPath); err == nil && standing {
			return errors.New(wayForward)
		}
	}
	return fmt.Errorf("%s, then run `lym fabric anchor %s --set %s`", fabriccore.StartingMoveStop(slug), slug, target)
}

// start judges a change with no record standing: it needs a committed marker and a clean tree, and settles the kind.
func (c *AnchorChange) start() error {
	slug := c.pair.WorktreeName
	marker, found, err := committedMarker(c.weftPath, "HEAD")
	if err != nil {
		return err
	}
	c.facts.Marker, c.facts.MarkerFound = marker, found
	if err := c.refusal(); err != nil {
		return err
	}
	if err := refuseUnsettledMoveSource(c.weftPath, slug, c.from, c.names); err != nil {
		return err
	}

	integrate, upstream, err := c.upstreamCarriesAnotherAnchor()
	if err != nil {
		return err
	}
	c.kind = fabriccore.AnchorChangeKind(c.facts)
	if integrate {
		c.upstream, c.facts.Upstream = upstream, upstream
	}
	if c.NoOp() || !c.movesLymDir() {
		return nil
	}
	if c.facts.NewLym, err = lymDirPresent(c.weftPath, c.to); err != nil {
		return err
	}
	return c.refusal()
}

// refusal returns the core's refusal of the change for the facts read so far, and nil when there is none.
func (c *AnchorChange) refusal() error {
	if refusal := fabriccore.AnchorChangeRefusal(c.facts); refusal != "" {
		return errors.New(refusal)
	}
	return nil
}

// upstreamCarriesAnotherAnchor reports whether the fetched upstream has commits the tip lacks and a different anchor.
// It returns that upstream tip.
func (c *AnchorChange) upstreamCarriesAnotherAnchor() (bool, string, error) {
	upstream, hasUpstream, err := upstreamSHAAt(c.weftPath)
	if err != nil || !hasUpstream {
		return false, "", err
	}
	repo := gitrepo.New(c.weftPath)
	head, err := repo.CurrentSHA()
	if err != nil {
		return false, "", err
	}
	taken, err := repo.CommitsNotIn(upstream, head)
	if err != nil || len(taken) == 0 {
		return false, "", err
	}
	headAnchor, err := treeAnchor(c.weftPath, head, c.names, c.from)
	if err != nil {
		return false, "", err
	}
	upstreamAnchor, err := treeAnchor(c.weftPath, upstream, c.names, c.from)
	if err != nil {
		return false, "", err
	}
	c.facts.UpstreamAdds, c.facts.HeadAnchor, c.facts.UpstreamAnchor = true, headAnchor, upstreamAnchor
	return fabriccore.AnchorChangeKind(c.facts) == fabriclayout.MoveKindIntegrate, upstream, nil
}

// resume takes up the change a standing record names, which a killed run left, and recovers it when it did not land.
// The record's anchors, kind and upstream tip govern; a target other than the record's is refused.
func (c *AnchorChange) resume(record fabriclayout.MoveRecord) error {
	slug := c.pair.WorktreeName
	c.facts.RecordStanding, c.facts.Record = true, record
	if err := c.refusal(); err != nil {
		return err
	}
	c.from, c.to, c.kind, c.upstream = record.A, record.B, record.Kind, record.U
	c.facts.From, c.facts.To, c.facts.Upstream = c.from, c.to, c.upstream

	landed, err := c.changeLanded()
	if err != nil {
		return err
	}
	if landed {
		c.landed = true
		return nil
	}
	if err := c.recoverUnlanded(); err != nil {
		return err
	}
	return refuseUnsettledMoveSource(c.weftPath, slug, c.from, c.names)
}

// changeLanded reports whether the weft's HEAD already carries the change:
// its committed marker is the new anchor, and an integration also holds the upstream tip it was rebuilt on.
func (c *AnchorChange) changeLanded() (bool, error) {
	marker, found, err := committedMarker(c.weftPath, "HEAD")
	if err != nil {
		return false, err
	}
	c.facts.Marker, c.facts.MarkerFound = marker, found
	// The ancestry is read only for an integration whose marker already is the new anchor.
	if found && filepath.Clean(marker) == filepath.Clean(c.to) && c.kind == fabriclayout.MoveKindIntegrate && c.upstream != "" {
		if c.facts.UpstreamInHead, err = gitrepo.New(c.weftPath).IsAncestor(c.upstream, "HEAD"); err != nil {
			return false, err
		}
	}
	return fabriccore.AnchorChangeLanded(c.facts), nil
}

// recoverUnlanded undoes what a killed change left before its commit:
// the weft's paths go back to HEAD and `.lym` back under the old anchor.
// It refuses a weft holding a `.lym` directory under both anchors before touching anything;
// only the operator can merge them.
func (c *AnchorChange) recoverUnlanded() error {
	if !c.movesLymDir() {
		return restoreMovePathsToHead(c.recovered, c.weftPath, c.movePathspecs())
	}
	c.recordLymDirs()
	if c.facts.LymErr != nil {
		return c.facts.LymErr
	}
	if refusal := fabriccore.AnchorRecoveryRefusal(c.facts); refusal != "" {
		return errors.New(refusal)
	}
	if err := restoreMovePathsToHead(c.recovered, c.weftPath, c.movePathspecs()); err != nil {
		return err
	}
	if c.facts.NewLym {
		return c.moveLymDir(c.recovered, c.to, c.from)
	}
	return nil
}

// recordLymDirs records in the facts whether a `.lym` directory stands under the old and the new anchor.
// The failure of the look under the new anchor is also kept on its own, since an undo asks only about that one.
func (c *AnchorChange) recordLymDirs() {
	oldLym, oldErr := lymDirPresent(c.weftPath, c.from)
	newLym, newErr := lymDirPresent(c.weftPath, c.to)
	c.facts.OldLym, c.facts.NewLym = oldLym, newLym
	c.facts.LymErr, c.facts.NewLymErr = cmp.Or(oldErr, newErr), newErr
}

// movePathspecs returns the weft paths a move rewrites: the wired names under both anchors, and the marker.
func (c *AnchorChange) movePathspecs() []string {
	specs := append(anchorNamePathspecs(c.from, c.names), anchorNamePathspecs(c.to, c.names)...)
	return append(specs, lymcwd.AnchorFileName)
}

// lymDirPresent reports whether the weft at weftPath holds a `.lym` directory under anchor.
func lymDirPresent(weftPath, anchor string) (bool, error) {
	path := filepath.Join(weftPath, anchor, lymdirs.DotLymDirName)
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("inspect %s: %w", path, err)
	}
	return true, nil
}

// moveLymDir renames the weft's `.lym` directory from under the anchor src to under the anchor dst.
// It goes through an os.Root at the weft.
// The destination anchor's directory is created first, since it may have left the tree with its last tracked file.
func (c *AnchorChange) moveLymDir(rec *Mutations, src, dst string) error {
	root, err := os.OpenRoot(c.weftPath)
	if err != nil {
		return fmt.Errorf("open the weft root %s: %w", c.weftPath, err)
	}
	defer func() { _ = root.Close() }()
	if dst != "." {
		if err := root.MkdirAll(filepath.ToSlash(dst), 0o755); err != nil {
			return fmt.Errorf("create %s in %s: %w", dst, c.weftPath, err)
		}
	}
	oldPath, newPath := anchorJoin(filepath.ToSlash(src), lymdirs.DotLymDirName), anchorJoin(filepath.ToSlash(dst), lymdirs.DotLymDirName)
	if err := root.Rename(oldPath, newPath); err != nil {
		return fmt.Errorf("move %s to %s in %s: %w", oldPath, newPath, c.weftPath, err)
	}
	rec.Append(fabriclayout.KindPathRenamed, filepath.Join(c.weftPath, filepath.FromSlash(newPath)), renamedFrom(c.weftPath, oldPath))
	return nil
}

// renamedFrom returns the hub-relative form of the weft-relative slash path rel, as a path_renamed entry names its source.
func renamedFrom(weftPath, rel string) string {
	return hubRelativeTarget(filepath.Dir(weftPath), filepath.Join(weftPath, filepath.FromSlash(rel)))
}

// writeRecord writes the move record for this change with this process's pid and start time.
// A standing record's anchors, kind and upstream tip are kept;
// a new record takes the change's own anchors and kind, with no upstream tip;
// the upstream tip is written when the weft integrates.
func (c *AnchorChange) writeRecord(standing fabriclayout.MoveRecord, hadRecord bool) error {
	record := fabriclayout.MoveRecord{A: c.from, B: c.to, Kind: c.kind}
	if hadRecord {
		record = standing
	}
	record.PID = os.Getpid()
	record.StartTime = ownStartTime()
	return writeMoveRecordFile(c.weftPath, record)
}

// ownStartTime returns this process's start time as the move record writes it.
func ownStartTime() string {
	startTime, _ := proc.StartTime(os.Getpid())
	return startTime
}

// writeMoveRecordFile writes record as the move record of the weft worktree at weftPath.
func writeMoveRecordFile(weftPath string, record fabriclayout.MoveRecord) error {
	if err := state.WriteJSON(fabriclayout.MoveRecordPath(weftPath), moveRecordStateLockPath(weftPath), record); err != nil {
		return fmt.Errorf("fabricengine: write the move record in %s: %w", weftPath, err)
	}
	return nil
}

// Apply carries the change out.
// It unwires the pair at the old anchor, moves or integrates the weft, then wires it at the new anchor.
// The wiring regenerates the workspace files at the new anchor.
// landed reports whether the weft's commit or branch move happened, which decides what a re-run does.
//
// A failure before the weft is committed or its branch moved returns landed false.
// It restores the working tree, the index and `.lym`, rewires the old anchor and removes the record;
// when that restore itself fails the record stays, landed is false, and the error names the re-run.
// A failure after it leaves the record and returns landed true;
// the error names the re-run that skips the move and finishes the wiring.
// Apply does nothing for a change with nothing to do.
func (c *AnchorChange) Apply(rec *Mutations) (landed bool, err error) {
	if c.NoOp() {
		return false, nil
	}
	c.applied = true
	rec.Extend(c.recovered.Snapshot())

	if c.landed {
		if err := c.settleLymDirAfterLanding(rec); err != nil {
			return true, c.afterLanding(err)
		}
	} else {
		committed, err := c.moveWeft(rec)
		if err != nil {
			if !committed {
				return false, err
			}
			return true, c.afterLanding(err)
		}
	}
	if err := c.wireAtTarget(rec); err != nil {
		return true, c.afterLanding(err)
	}
	return true, nil
}

// afterLanding wraps err with the re-run that finishes a change whose weft already carries it.
func (c *AnchorChange) afterLanding(err error) error {
	return fmt.Errorf("%w; the weft already carries the change, so the record stands: run %s to finish it", err, c.rerun())
}

// settleLymDirAfterLanding moves `.lym` to the new anchor for a re-run of a change that landed, when only the old anchor still holds it.
func (c *AnchorChange) settleLymDirAfterLanding(rec *Mutations) error {
	if !c.movesLymDir() {
		return nil
	}
	c.recordLymDirs()
	if c.facts.LymErr != nil {
		return c.facts.LymErr
	}
	var last error
	start := fabriccore.AnchorApplyRule(fabriccore.Snapshot{AnchorChange: c.facts})
	snapshot, err := runRule(fabriccore.AnchorApplyRule, start, c.read, nil, keepingLastError(&last, c.runners(rec)), nil)
	c.applySnapshot = snapshot
	return cmp.Or(err, last)
}

// moveWeft runs the records steps of the change under the weft write lock.
// committed reports that the weft's commit or branch move happened, and then err is a failure after it.
// A failure before it is rolled back and returned with committed false.
func (c *AnchorChange) moveWeft(rec *Mutations) (committed bool, err error) {
	lockFailed := false
	takeLock := func(fabriccore.Phase) (func(), error) {
		release, err := c.lockWeft()
		lockFailed = err != nil
		return release, err
	}
	var cause error
	// The undo list begins with the restore, and no error from there on is the change's cause.
	undoing := false
	runners := c.runners(rec)
	for kind, run := range runners {
		runners[kind] = func(action fabriccore.Action) error {
			undoing = undoing || kind == fabriccore.ActionMovePathsRestore
			err := run(action)
			if !undoing && cause == nil {
				cause = err
			}
			return err
		}
	}

	start := fabriccore.AnchorApplyRule(fabriccore.Snapshot{AnchorChange: c.facts})
	snapshot, err := runRule(fabriccore.AnchorApplyRule, start, c.read, takeLock, runners, nil)
	c.applySnapshot = snapshot
	if lockFailed {
		return false, c.rollback(rec, err)
	}
	if err != nil {
		return c.facts.Committed, err
	}

	undo := undoOutcomes(snapshot)
	if cause == nil && len(undo) > 0 {
		// No action before the undo failed, so the cause is the upstream read's:
		// its error, or the missing upstream the rule words.
		cause = c.facts.FetchedUpstreamErr
		if cause == nil {
			cause = errors.New(undo[0].Action.Message)
		}
	}
	if c.facts.Committed {
		return true, cause
	}
	return false, c.undoError(cause, undo)
}

// lockWeft takes the weft write lock and returns its release.
func (c *AnchorChange) lockWeft() (func(), error) {
	if c.seams.weftLockFail != nil {
		return func() {}, c.seams.weftLockFail()
	}
	lockDir, err := ensureWeftLockDirAt(c.weftPath)
	if err != nil {
		return nil, err
	}
	writeLock, err := lock.AcquireWriteLock(filepath.Join(lockDir, weftWriteLockFile))
	if err != nil {
		return nil, fmt.Errorf("acquire the weft write lock: %w", err)
	}
	return func() { _ = writeLock.Release() }, nil
}

// read fills the snapshot of the change from its facts.
// A read under the lock also looks for the `.lym` directories again, since the actions before it may have moved them.
func (c *AnchorChange) read(phase fabriccore.Phase, fields []fabriccore.Field, snapshot *fabriccore.Snapshot) error {
	if phase == fabriccore.PhaseUnderLock {
		c.recordLymDirs()
	}
	for _, field := range fields {
		if field != fabriccore.FieldAnchorUpstream {
			return fmt.Errorf("fabricengine: an anchor change read has no field %q", field)
		}
		// The failure is a fact, so that the rule lists the undo for it.
		upstream, hasUpstream, err := upstreamSHAAt(c.weftPath)
		if !hasUpstream {
			upstream = ""
		}
		c.facts.UpstreamFetchRead, c.facts.FetchedUpstream, c.facts.FetchedUpstreamErr = true, upstream, err
	}
	snapshot.AnchorChange = c.facts
	return nil
}

// runners returns the runner of every action kind an anchor change lists.
func (c *AnchorChange) runners(rec *Mutations) map[fabriccore.ActionKind]actionRunner {
	return map[fabriccore.ActionKind]actionRunner{
		fabriccore.ActionAnchorUnwire: func(fabriccore.Action) error { return c.unwireAtSource(rec) },
		fabriccore.ActionWeftContentMove: func(fabriccore.Action) error {
			committed, err := moveWeftContent(rec, c.weftPath, c.from, c.to, c.names, c.seams)
			c.facts.Committed = committed
			return err
		},
		fabriccore.ActionMoveRecordWrite: func(action fabriccore.Action) error {
			c.upstream, c.facts.Upstream = action.SHA, action.SHA
			return c.writeIntegrationRecord()
		},
		fabriccore.ActionWeftIntegrate: func(action fabriccore.Action) error { return c.integrate(rec, action.SHA) },
		fabriccore.ActionLymDirMove: func(action fabriccore.Action) error {
			// A move whose source is the new anchor is the undo's, which a failed look under the old anchor does not stop.
			lookErr := c.facts.LymErr
			if action.Paths[0] == c.to {
				lookErr = c.facts.NewLymErr
			}
			if lookErr != nil {
				return lookErr
			}
			return c.moveLymDir(rec, action.Paths[0], action.Paths[1])
		},
		fabriccore.ActionMovePathsRestore: func(fabriccore.Action) error {
			return restoreMovePathsToHead(rec, c.weftPath, c.movePathspecs())
		},
		fabriccore.ActionJunctionWire: func(action fabriccore.Action) error {
			return WireJunctionsWith(rec, c.locationAt(action.Path), c.pair.WorktreeName, c.names)
		},
		fabriccore.ActionMoveRecordRemove: func(action fabriccore.Action) error { return RemoveMoveRecord(action.Path) },
		fabriccore.ActionWorkspaceRegenerate: func(fabriccore.Action) error {
			_, err := RegenerateHubWorkspace(rec, c.locationAt(c.to))
			return err
		},
	}
}

// writeIntegrationRecord writes the upstream tip into the record before the branch moves,
// so a killed run's re-run can tell whether the integration landed.
func (c *AnchorChange) writeIntegrationRecord() error {
	record := fabriclayout.MoveRecord{A: c.from, B: c.to, Kind: c.kind, U: c.upstream, PID: os.Getpid(), StartTime: ownStartTime()}
	return writeMoveRecordFile(c.weftPath, record)
}

// integrate rebuilds the weft on the commit upstream, anchored at the new anchor.
func (c *AnchorChange) integrate(rec *Mutations, upstream string) error {
	if err := c.seams.runFail(false); err != nil {
		return err
	}
	if _, err := integrateWeft(rec, c.weftPath, upstream, c.to, c.names, c.from); err != nil {
		return err
	}
	c.facts.Committed = true
	return c.seams.runFail(true)
}

// unwireAtSource removes the pair's junctions, their exclude entries, the scratch link and its exclude line at the old anchor.
func (c *AnchorChange) unwireAtSource(rec *Mutations) error {
	source, slug := c.locationAt(c.from), c.pair.WorktreeName
	if _, err := unseedLymJunction(rec, source, slug, c.names); err != nil {
		return err
	}
	if _, err := unseedGitExclude(rec, source, slug, c.names, false); err != nil {
		return err
	}
	if err := unlinkScratchLink(rec, source, slug); err != nil {
		return err
	}
	return unseedScratchExclude(rec, source, slug, source.AnchorRel)
}

// rollback runs the core's undo list with no lock, for a failure to take the weft write lock.
// It returns cause, with the failed undo step when one fails.
func (c *AnchorChange) rollback(rec *Mutations, cause error) error {
	c.recordLymDirs()
	undo := fabriccore.AnchorRollback(fabriccore.Snapshot{AnchorChange: c.facts})
	done := func(fabriccore.Snapshot) fabriccore.Answer { return fabriccore.Answer{} }
	snapshot, err := runRule(done, fabriccore.Answer{Actions: undo}, c.read, nil, c.runners(rec), nil)
	if err != nil {
		return errors.Join(cause, err)
	}
	return c.undoError(cause, undoOutcomes(snapshot))
}

// undoOutcomes returns the outcomes of the undo steps run, which begin with the restore of the moved paths.
func undoOutcomes(snapshot fabriccore.Snapshot) []fabriccore.Outcome {
	start := slices.IndexFunc(snapshot.Outcomes, func(outcome fabriccore.Outcome) bool {
		return outcome.Action.Kind == fabriccore.ActionMovePathsRestore
	})
	if start < 0 {
		return nil
	}
	return snapshot.Outcomes[start:]
}

// undoError returns cause when every undo step in undo succeeded.
// A failed step ends the undo and keeps the record, and the error then names that failure and the re-run.
func (c *AnchorChange) undoError(cause error, undo []fabriccore.Outcome) error {
	for _, outcome := range undo {
		if outcome.Class != fabriccore.OutcomeDone {
			return fmt.Errorf("%w; undoing the change failed: %s; the record stands, run %s to recover it", cause, outcome.Detail, c.rerun())
		}
	}
	return cause
}

// wireAtTarget wires the pair at the new anchor:
// its junctions and scratch link, and the hub and beam workspace files.
func (c *AnchorChange) wireAtTarget(rec *Mutations) error {
	var last error
	start := fabriccore.AnchorWireRule(fabriccore.Snapshot{AnchorChange: c.facts})
	_, err := runRule(fabriccore.AnchorWireRule, start, c.read, nil, keepingLastError(&last, c.runners(rec)), nil)
	return cmp.Or(err, last)
}

// Finish ends the change: it removes the record and spawns the detached push of the pair's commit.
// A failed spawn is returned after the record is gone, and the next push of the pair carries the commit.
// Finish does nothing for a change with nothing to do.
func (c *AnchorChange) Finish(rec *Mutations) error {
	if c.NoOp() {
		return nil
	}
	if err := RemoveMoveRecord(c.weftPath); err != nil {
		return err
	}
	pair, err := lymcwd.NamedWorktree(c.pair.HubPath, c.pair.WorktreeName)
	if err != nil {
		return err
	}
	spawn, err := SpawnStatusPush(pair, "")
	if err != nil {
		return fmt.Errorf("the change finished, but the push of %s is not spawned, so the next push of the pair carries the commit: %w", c.pair.WorktreeName, err)
	}
	if spawn.Spawned {
		for _, side := range []string{spawn.Request.WarpPath, spawn.Request.WeftPath} {
			if side != "" {
				rec.Append(fabriclayout.KindPushSpawned, side, "detached")
			}
		}
	}
	return nil
}

// Close releases the move lock.
// When Apply never ran, Close removes the move record the change created,
// so a failure before Apply leaves nothing behind; a record that was already standing is kept.
// Close may be called more than once.
func (c *AnchorChange) Close() {
	if c == nil || c.closed {
		return
	}
	c.closed = true
	if c.moveLock == nil {
		return
	}
	if c.freshRecord && !c.applied {
		if err := RemoveMoveRecord(c.weftPath); err != nil {
			logger.Warn("fabricengine: the move record of an unapplied anchor change is not removed", "weft", c.weftPath, "error", err)
		}
	}
	if err := c.moveLock.Release(); err != nil {
		logger.Warn("fabricengine: the move lock is not released", "weft", c.weftPath, "error", err)
	}
}

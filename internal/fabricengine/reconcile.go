// reconcile.go implements the fabric repair-and-adopt sweep over paired warp and weft worktrees.

package fabricengine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// Reconcile walks the warp worktrees reachable from layout l and restores a valid paired topology.
// Per-worktree errors are recorded in the Error field of that pair's result.
func (t *Topology) Reconcile(l *lymcwd.Location) (res fabriclayout.ReconcileResult, err error) {
	rec := NewMutations(l.HubPath)
	defer func() { res.Mutations = rec.Snapshot() }()

	_, result, err := t.runReconcile(rec, l, "")
	if err != nil {
		return fabriclayout.ReconcileResult{}, err
	}

	regenerateAfterVerb(rec, l, "reconcile")

	return result, nil
}

// ReconcilePair restores slug's pair alone in the hub of l, as after an add that was cut short.
// The result lists that pair, with a failed repair in its Error field, or no pair when slug names no code worktree.
// A pair whose records branch stands neither here nor on origin gets no new one and is reported as failed.
// It holds the slug's teardown lock exclusively until it returns.
func (t *Topology) ReconcilePair(l *lymcwd.Location, slug string) (res fabriclayout.ReconcileResult, err error) {
	rec := NewMutations(l.HubPath)
	defer func() { res.Mutations = rec.Snapshot() }()

	release, err := t.lockPairTeardown(rec, l, slug, false, "re-run the command that completes the pair")
	if err != nil {
		return fabriclayout.ReconcileResult{}, err
	}
	defer release()

	_, result, err := t.runReconcile(rec, l, slug)
	if err != nil {
		return fabriclayout.ReconcileResult{}, err
	}

	regenerateAfterVerb(rec, l, "reconcile")

	return result, nil
}

// reconcileRun is the reads of one sweep: what they gathered, and the two layouts of the pair being walked.
type reconcileRun struct {
	l     *lymcwd.Location
	facts fabriccore.ReconcileSweepFacts

	// layout is the pair's layout as the walk reached it.
	layout *lymcwd.Location
	// wired is the pair's wiring layout, taken from its own anchor marker.
	wired *lymcwd.Location
}

// runReconcile runs the reconcile sweep's flow and returns the snapshot it ended on beside the result.
// A non-empty only is the slug of the one pair it walks.
// The result holds no mutations; they are on rec.
func (t *Topology) runReconcile(rec *Mutations, l *lymcwd.Location, only string) (fabriccore.Snapshot, fabriclayout.ReconcileResult, error) {
	run := &reconcileRun{l: l, facts: fabriccore.ReconcileSweepFacts{
		Only:         only,
		OriginRemote: originRemoteName,
		AnchorFile:   lymcwd.AnchorFileName,
	}}
	reader := run.reader()
	start := fabriccore.ReconcileSweepRule(fabriccore.Snapshot{Sweep: run.facts})
	snapshot, err := runRule(fabriccore.ReconcileSweepRule, start, reader, nil, newRunEnv(t, l, rec, reader), nil)
	if err != nil {
		return snapshot, fabriclayout.ReconcileResult{}, err
	}
	return snapshot, fabriccore.ReconcileSweepVerdict(snapshot), nil
}

// pair returns the facts of the pair being walked.
func (run *reconcileRun) pair() *fabriccore.ReconcilePairFacts {
	return &run.facts.Pairs[run.facts.Index]
}

// reader returns the reader of the sweep's fields, which copies the run's facts into the snapshot after every read.
// Only the worktree list fails the sweep; every other failed read is a fact of its pair.
// The fields of a pair are cursors: the sweep asks each of them once per pair, all before any lock.
func (run *reconcileRun) reader() *snapshotReader {
	reader := newSnapshotReader()
	reader.field(fabriccore.FieldSweepWorktrees, func(*fabriccore.Snapshot) error {
		entries, err := List(run.l.WorktreePath())
		if err != nil {
			return fmt.Errorf("list worktrees: %w", err)
		}
		if run.facts.Only != "" {
			entries = slices.DeleteFunc(entries, func(entry fabriclayout.WorktreeEntry) bool {
				return filepath.Clean(filepath.FromSlash(entry.Path)) != WorktreePath(run.l, run.facts.Only)
			})
		}
		run.facts.WorktreesRead, run.facts.Worktrees = true, entries
		return nil
	})
	reader.cursorField(fabriccore.FieldSweepPair, func(snapshot *fabriccore.Snapshot) error {
		run.readNextPair(reader, len(snapshot.Outcomes))
		return nil
	})
	pairReads := map[fabriccore.Field]func(){
		fabriccore.FieldSweepVanished: func() {
			pair := run.pair()
			pair.VanishedRead, pair.Vanished = true, markVanishedMidWalk(run.l.WorktreePath(), pair.CodeWorktree)
		},
		fabriccore.FieldSweepRaw: func() {
			pair := run.pair()
			pair.RawRead, pair.Raw = true, isRawWarpWorktree(run.layout)
		},
		fabriccore.FieldSweepMarker:     func() { run.readMarker(reader) },
		fabriccore.FieldSweepMigrated:   run.readMigrated,
		fabriccore.FieldSweepTreeAnchor: func() { run.readTreeAnchor(reader) },
		fabriccore.FieldSweepJunctions:  run.readJunctions,
	}
	for field, read := range pairReads {
		reader.cursorField(field, func(*fabriccore.Snapshot) error {
			read()
			return nil
		})
	}
	reader.field(fabriccore.FieldWarpBinding, func(*fabriccore.Snapshot) error {
		run.facts.BindingRead, run.facts.Binding = true, reconcileWarpBinding(reader, run.l)
		return nil
	})
	reader.publishing(func(snapshot *fabriccore.Snapshot) { snapshot.Sweep = run.facts })
	return reader
}

// readNextPair reads the next worktree of the list as a new pair, whose outcomes start at firstOutcome.
func (run *reconcileRun) readNextPair(reader *snapshotReader, firstOutcome int) {
	warpPath := filepath.Clean(filepath.FromSlash(run.facts.Worktrees[len(run.facts.Pairs)].Path))
	slug := filepath.Base(warpPath)
	run.facts.Pairs = append(run.facts.Pairs, fabriccore.ReconcilePairFacts{
		CodeWorktree:    warpPath,
		RecordsWorktree: RecordsWorktreePath(run.l, slug),
		Slug:            slug,
		FirstOutcome:    firstOutcome,
	})
	run.facts.Index = len(run.facts.Pairs) - 1
	run.layout, run.wired = nil, nil
	pair := run.pair()

	// The worktree list is read before the walk, so a concurrent remove or prune can delete a pair's directory.
	// Checking here keeps that race from surfacing as a layout or branch-read failure.
	if _, err := os.Stat(warpPath); os.IsNotExist(err) {
		pair.Gone = true
		return
	}
	layout, err := warpLayoutFor(run.l, warpPath)
	if err != nil {
		pair.LayoutError = err.Error()
		return
	}
	run.layout = layout

	info, err := os.Stat(pair.RecordsWorktree)
	pair.RecordsExists = err == nil && info.IsDir()

	if pair.Branch, err = readBranchFrom(reader, warpPath); err != nil {
		pair.BranchError = err.Error()
		return
	}

	if !pair.RecordsExists {
		if !weftRepoExists(reader, layout) {
			pair.RepoMissing = true
			if pair.RepoRoot, err = RecordsRepoRoot(layout); err != nil {
				pair.RepoRootError = err.Error()
			}
		}
		return
	}
	if pair.MoveWayForward, pair.MoveStanding, err = MoveInProgress(slug, pair.RecordsWorktree); err != nil {
		pair.MoveError = err.Error()
	}
}

// readTreeAnchor reads the anchor that the pair's records tree implies.
func (run *reconcileRun) readTreeAnchor(reader *snapshotReader) {
	pair := run.pair()
	pair.TreeAnchorRead = true
	names, err := RepoWiredNames(run.wired)
	if err != nil {
		pair.NamesError = err.Error()
		return
	}
	if pair.Anchor, err = treeAnchor(reader.repo(pair.RecordsWorktree), pair.RecordsWorktree, "HEAD", names, run.wired.AnchorRel); err != nil {
		pair.TreeAnchorError = err.Error()
	}
}

// readJunctions reads the junctions' health on its first call for a pair, and the stale-removal sets on its second.
func (run *reconcileRun) readJunctions() {
	pair := run.pair()
	if !pair.JunctionsRead {
		pair.JunctionsRead = true
		pair.Healthy, pair.UnhealthyReason = checkJunctionHealth(run.wired)
		names, err := RepoWiredNames(run.wired)
		if err != nil {
			pair.WiredNamesError = err.Error()
		}
		pair.WiredNames = names
		return
	}

	pair.StaleRead = true
	desired, err := RepoWiredNames(run.wired)
	if err != nil {
		pair.DesiredError = err.Error()
		return
	}
	onDisk, err := scanOnDiskJunctionNames(run.wired, pair.Slug)
	if err != nil {
		pair.ScanError = err.Error()
		return
	}
	// The scratch link is never a stale junction, so the sweep leaves it and its exclude line alone.
	pair.Desired, pair.OnDisk = desired, withoutScratchLink(onDisk)
}

// readMarker reads the pair's layout from its own anchor marker and the refusal of a blank marker.
// It also reads whether the pair's records branch commits a marker.
func (run *reconcileRun) readMarker(reader *snapshotReader) {
	pair := run.pair()
	pair.MarkerRead = true
	wired, err := lymcwd.NamedWorktree(run.l.HubPath, pair.Slug)
	if err != nil {
		pair.MarkerLayoutError = err.Error()
	}
	run.wired = wired
	records := reader.repo(pair.RecordsWorktree)
	if err := refuseEmptyOwnMarker(records, pair.RecordsWorktree); err != nil {
		pair.MarkerError = err.Error()
	}
	if _, pair.MarkerFound, err = committedMarker(records, pair.RecordsWorktree, "HEAD"); err != nil {
		pair.CommittedMarkerError = err.Error()
	}
}

// readMigrated reads the pair's wiring layout again, once the sweep recorded its marker.
func (run *reconcileRun) readMigrated() {
	pair := run.pair()
	pair.MigratedRead = true
	migrated, err := lymcwd.NamedWorktree(run.l.HubPath, pair.Slug)
	if err != nil {
		pair.MigratedError = err.Error()
		return
	}
	run.wired = migrated
}

// reconcileWarpBinding returns the code origin's URL and the warp binding recorded in the hub of l.
func reconcileWarpBinding(reader *snapshotReader, l *lymcwd.Location) fabriccore.WarpBindingFacts {
	var facts fabriccore.WarpBindingFacts
	origin, err := reader.repo(l.WorktreePath()).RemoteURL(originRemoteName)
	if err != nil {
		facts.OriginError = err.Error()
	}
	facts.Origin = origin
	facts.Recorded, facts.RecordedFound = readWarpBinding(fabriclayout.BoltDir(l.HubPath))
	return facts
}

// runDormantWeftCreate creates the records branch Ref and its worktree for the raw code worktree at the action's Path.
// The branch is forked from the records repository's current branch, and the worktree is left unwired.
func runDormantWeftCreate(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	layout, err := env.codeLayout(action.Path)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	weftRoot, err := RecordsRepoRoot(layout)
	if err != nil {
		return fabriccore.Produced{}, fmt.Errorf("resolve weft repo root: %w", err)
	}
	parentWeftBranch, err := readBranch(weftRoot)
	if err != nil {
		return fabriccore.Produced{}, fmt.Errorf("capture parent weft branch: %w", err)
	}
	if err := createWeftWorktree(env.rec, env.reader, layout, action.Slug, action.Ref, parentWeftBranch); err != nil {
		return fabriccore.Produced{}, fmt.Errorf("create dormant weft worktree: %w", err)
	}
	return fabriccore.Produced{}, nil
}

// runPairPushSpawn starts the pusher of the pair Slug.
func runPairPushSpawn(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	pair, err := env.namedPair(action.Slug)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	return fabriccore.Produced{}, SpawnPairPush(pair)
}

// runScratchLink links the scratch directory of the pair Slug and produces the note it left.
// A link it cannot make is a note, never a failure, since the link is agent convenience.
func runScratchLink(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	pair, err := env.namedPair(action.Slug)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	return fabriccore.Produced{ScratchDetail: wireScratchLink(env.rec, env.reader, pair, action.Slug).detail()}, nil
}

// isRawWarpWorktree reports whether warpLayout's worktree lacks any lym management markers in its anchored directory.
// Fabric wires its marker only there, not at the worktree root.
func isRawWarpWorktree(warpLayout *lymcwd.Location) bool {
	lymPath := filepath.Join(warpLayout.AnchorPath(), lymdirs.LymDirName)
	_, err := os.Lstat(lymPath)
	return os.IsNotExist(err)
}

// markVanishedMidWalk reports whether the pair at warpPath stopped existing during this pass.
// A pair exists only while its directory is there and git registers it as a worktree,
// since wiring a junction can recreate the directory on this pass's way past.
// A failed repair leaves the worktree both on disk and registered, so it is never reported as vanished.
func markVanishedMidWalk(repoDir, warpPath string) bool {
	if _, statErr := os.Stat(warpPath); os.IsNotExist(statErr) {
		return true
	}
	return !isAnyWorktreeOf(repoDir, warpPath)
}

// readBranch returns the current branch name for the worktree at dir.
// A detached HEAD reports fabriclayout.DetachedBranch.
// An unborn branch reports its name, since it is the ordinary state right after a clone of an empty remote.
// An error there would make a fresh hub look out of sync.
func readBranch(dir string) (string, error) {
	return readBranchFrom(newSnapshotReader(), dir)
}

// readBranchFrom returns the current branch name for the worktree at dir as reader reads it,
// reporting fabriclayout.DetachedBranch for a detached HEAD.
func readBranchFrom(reader *snapshotReader, dir string) (string, error) {
	branch, detached, err := reader.headRef(dir)
	if err != nil {
		return "", fmt.Errorf("read current branch: %w", err)
	}
	if detached {
		return fabriclayout.DetachedBranch, nil
	}
	return branch, nil
}

// checkJunctionHealth reports whether the junctions the warp worktree wires are healthy, and why when they are not.
func checkJunctionHealth(warpLayout *lymcwd.Location) (bool, string) {
	names, configErr := RepoWiredNames(warpLayout)
	return fabriccore.JudgeWarpJunctions(configErr, names, readWarpJunctionFacts(WarpJunctionsHere(warpLayout, names)))
}

// junctionRepointedDetail returns the result detail for re-pointed junctions, naming each link and its target.
func junctionRepointedDetail(warpLayout *lymcwd.Location) string {
	names, err := RepoWiredNames(warpLayout)
	if err != nil {
		return "junction re-pointed: cannot load fabric.yaml: " + err.Error()
	}

	junctions := WarpJunctionsHere(warpLayout, names)
	parts := make([]string, len(junctions))
	for i, j := range junctions {
		parts[i] = fmt.Sprintf("%s → %s", j.Link, j.Target)
	}
	return "junction re-pointed: " + strings.Join(parts, "; ")
}

// scanOnDiskJunctionNames lists the names of the fabric-owned link entries directly under the slug
// worktree's anchored directory, excluding the hub's reserved names.
// Treat a scan error as "skip removal", not as an empty on-disk set.
//
// Ownership, not link-ness, is the membership test:
// the anchored directory is warp-repo content that may hold a hand-authored symlink.
// Stale-junction removal must never delete what might be user content.
func scanOnDiskJunctionNames(l *lymcwd.Location, slug string) ([]string, error) {
	dir := filepath.Join(WorktreePath(l, slug), l.AnchorRel)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	reserved := make(map[string]bool)
	for _, r := range fabriclayout.HubReservedNames() {
		reserved[r] = true
	}

	var names []string
	for _, entry := range entries {
		if reserved[entry.Name()] {
			continue
		}
		link := filepath.Join(dir, entry.Name())
		isLink, err := fslink.IsLink(link)
		if err != nil {
			return nil, err
		}
		if !isLink {
			continue
		}
		owned, err := linkIsFabricOwned(l, slug, link)
		if err != nil {
			return nil, err
		}
		if owned {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

// linkIsFabricOwned reports whether the link at linkPath resolves inside the slug's paired weft worktree,
// the only root any fabric junction is created with.
// A link whose target does not resolve, such as an unreadable or dangling one, gives (false, nil) and is left alone.
// A link onto the hub's Bolt directory is never owned, so an operator's own link to Bolt is never removed.
func linkIsFabricOwned(l *lymcwd.Location, slug, linkPath string) (bool, error) {
	resolved, err := fslink.PointsTo(linkPath)
	if err != nil {
		return false, nil
	}
	resolved = filepath.Clean(resolved)

	root := RecordsWorktreePath(l, slug)
	normalizedRoot, rootErr := filepath.EvalSymlinks(root)
	if rootErr != nil {
		return false, nil
	}
	normalizedRoot = filepath.Clean(normalizedRoot)
	if resolved == normalizedRoot || strings.HasPrefix(resolved, normalizedRoot+string(filepath.Separator)) {
		return true, nil
	}
	return false, nil
}

// reconcile.go implements the fabric repair-and-adopt sweep over paired warp and weft worktrees.
// It also holds readBranch and checkJunctionHealth, which the Status verb shares.
//
// The junction name set comes from the repo-wide fabric.yaml, so every worktree converges to one pathspec.

package fabricengine

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// Reconcile walks the warp worktrees reachable from layout l and restores a valid paired topology.
// For each warp worktree it applies these rules:
// recreate a missing weft, re-point broken junctions, adopt raw (non-lym) worktrees, or report unmanaged pairs.
// Per-worktree errors are recorded in the Error field of that pair's result.
// It judges each present weft's anchor marker before wiring that pair, with the prime weft first.
// A blank marker fails that pair alone and leaves its wiring untouched.
// A weft that carries a move record fails its pair the same way, with the record's way forward as the error.
// A weft with no committed marker gets the one its content implies, committed and handed to a detached push.
// After the pair loop it compares the recorded warp binding with the warp origin and reports the outcome.
func (t *Topology) Reconcile(l *lymcwd.Location) (res fabriclayout.ReconcileResult, err error) {
	rec := NewMutations(l.HubPath)
	defer func() { res.Mutations = rec.Snapshot() }()

	_, result, err := t.runReconcile(rec, l)
	if err != nil {
		return fabriclayout.ReconcileResult{}, err
	}

	regenerateAfterVerb(rec, l, "reconcile")

	return result, nil
}

// reconcileRun is one sweep: what its reads gathered, and the two layouts of the pair being walked.
type reconcileRun struct {
	t     *Topology
	rec   *Mutations
	l     *lymcwd.Location
	facts fabriccore.ReconcileSweepFacts

	// layout is the pair's layout as the walk reached it.
	layout *lymcwd.Location
	// wired is the pair's layout from its own anchor marker, which the wiring uses.
	wired *lymcwd.Location
}

// runReconcile runs the reconcile sweep's flow and returns the snapshot it ended on beside the result.
// The result holds no mutations; they are on rec.
func (t *Topology) runReconcile(rec *Mutations, l *lymcwd.Location) (fabriccore.Snapshot, fabriclayout.ReconcileResult, error) {
	run := &reconcileRun{t: t, rec: rec, l: l, facts: fabriccore.ReconcileSweepFacts{
		OriginRemote: originRemoteName,
		AnchorFile:   lymcwd.AnchorFileName,
	}}
	runners := t.reconcileMissingWeft(run)
	maps.Copy(runners, t.repairPairWiring(run))

	start := fabriccore.ReconcileSweepRule(fabriccore.Snapshot{Sweep: run.facts})
	snapshot, err := runRule(fabriccore.ReconcileSweepRule, start, run.read, nil, runners, nil)
	if err != nil {
		return snapshot, fabriclayout.ReconcileResult{}, err
	}
	return snapshot, fabriccore.ReconcileSweepVerdict(snapshot), nil
}

// pair returns the facts of the pair being walked.
func (run *reconcileRun) pair() *fabriccore.ReconcilePairFacts {
	return &run.facts.Pairs[run.facts.Index]
}

// read reads fields into the run's facts and hands them to the snapshot.
// Only the worktree list fails the sweep; every other failed read is a fact of its pair.
func (run *reconcileRun) read(_ fabriccore.Phase, fields []fabriccore.Field, snapshot *fabriccore.Snapshot) error {
	for _, field := range fields {
		switch field {
		case fabriccore.FieldSweepWorktrees:
			entries, err := List(run.l.WorktreePath())
			if err != nil {
				return fmt.Errorf("list worktrees: %w", err)
			}
			run.facts.WorktreesRead, run.facts.Worktrees = true, entries
		case fabriccore.FieldSweepPair:
			run.readNextPair(len(snapshot.Outcomes))
		case fabriccore.FieldSweepVanished:
			pair := run.pair()
			pair.VanishedRead, pair.Vanished = true, markVanishedMidWalk(run.l.WorktreePath(), pair.CodeWorktree)
		case fabriccore.FieldSweepRaw:
			pair := run.pair()
			pair.RawRead, pair.Raw = true, isRawWarpWorktree(run.layout)
		case fabriccore.FieldSweepMarker:
			run.wired = settleWeftMarker(run.l.HubPath, run.pair(), run.wired)
		case fabriccore.FieldSweepTreeAnchor:
			run.readTreeAnchor()
		case fabriccore.FieldSweepJunctions:
			run.readJunctions()
		case fabriccore.FieldWarpBinding:
			run.facts.BindingRead, run.facts.Binding = true, reconcileWarpBinding(run.l)
		}
	}
	snapshot.Sweep = run.facts
	return nil
}

// readNextPair reads the next worktree of the list as a new pair, whose outcomes start at firstOutcome.
func (run *reconcileRun) readNextPair(firstOutcome int) {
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
	// Checking here keeps that race from surfacing as a layout or branch-read failure:
	// those report the unmanaged_reported Action and a raw os/exec chdir error.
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

	if pair.Branch, err = readBranch(warpPath); err != nil {
		pair.BranchError = err.Error()
		return
	}

	if !pair.RecordsExists {
		// Every corrective step for a missing weft needs the weft repo, so its absence is diagnosed first.
		if !weftRepoExists(layout) {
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
func (run *reconcileRun) readTreeAnchor() {
	pair := run.pair()
	pair.TreeAnchorRead = true
	names, err := RepoWiredNames(run.wired)
	if err != nil {
		pair.NamesError = err.Error()
		return
	}
	if pair.Anchor, err = treeAnchor(pair.RecordsWorktree, "HEAD", names, run.wired.AnchorRel); err != nil {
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

// settleWeftMarker reads what judging pair's anchor marker needs, and returns the layout the wiring uses.
// Its first call reads the layout from the pair's own marker, the empty marker's refusal and the committed marker.
// Its second call, made once a marker was recorded, reads the layout again and keeps wired when that fails.
//
// A marker that is blank in the working tree is refused, since lymcwd reads a blank marker as absent.
// Wiring against that fallback would lay a second junction set at the repo root beside the live one.
func settleWeftMarker(hubPath string, pair *fabriccore.ReconcilePairFacts, wired *lymcwd.Location) *lymcwd.Location {
	if pair.MarkerRead {
		pair.MigratedRead = true
		migrated, err := lymcwd.NamedWorktree(hubPath, pair.Slug)
		if err != nil {
			pair.MigratedError = err.Error()
			return wired
		}
		return migrated
	}

	pair.MarkerRead = true
	current, err := lymcwd.NamedWorktree(hubPath, pair.Slug)
	if err != nil {
		pair.MarkerLayoutError = err.Error()
		return nil
	}
	if err := refuseEmptyOwnMarker(pair.RecordsWorktree); err != nil {
		pair.MarkerError = err.Error()
		return current
	}
	_, found, err := committedMarker(pair.RecordsWorktree, "HEAD")
	if err != nil {
		pair.MarkerError = err.Error()
		return current
	}
	pair.MarkerFound = found
	return current
}

// reconcileWarpBinding reads the .lym-warp record and the warp origin remote.
// It writes nothing and never fails:
// the comparison is a convenience that must not fail or downgrade a reconcile verdict.
func reconcileWarpBinding(l *lymcwd.Location) fabriccore.WarpBindingFacts {
	// The read-only `git remote get-url` falls outside the Fabric Git Invariant's mutating-warp-git rule.
	// It still targets the warp worktree.
	originOut, err := gitexec.Run([]string{"remote", "get-url", "origin"}, l.WorktreePath())
	origin := strings.TrimSpace(originOut)
	if err != nil || origin == "" {
		// An absent origin remote is a legitimate state, not an error condition.
		// It is normal for a synthetic test hub or a locally initialised warp.
		return fabriccore.WarpBindingFacts{}
	}

	recorded, found := readWarpBinding(fabriclayout.BoltDir(l.HubPath))
	return fabriccore.WarpBindingFacts{
		Origin:             origin,
		Recorded:           recorded,
		RecordedFound:      found,
		NormalizedOrigin:   normalizeWarpURL(origin),
		NormalizedRecorded: normalizeWarpURL(recorded),
		OriginTransport:    warpURLTransportIdentity(origin),
		RecordedTransport:  warpURLTransportIdentity(recorded),
	}
}

// restoreWeftLockDir recreates an existing weft worktree's missing .weft lock directory.
// It records the creation in rec and returns the directory it created, empty when one stood.
func restoreWeftLockDir(rec *Mutations, weftPath string) (string, error) {
	lockDir := filepath.Join(weftPath, fabriclayout.RecordsLockDirName)
	if _, err := os.Stat(lockDir); err == nil || !os.IsNotExist(err) {
		return "", nil
	}
	if _, err := ensureWeftLockDirAt(weftPath); err != nil {
		return "", err
	}
	rec.Append(fabriclayout.KindDirCreated, lockDir, "")
	return lockDir, nil
}

// repairPairWiring returns the runners that repair the pair being walked once its records worktree stands:
// its lock directory, its anchor marker, its junctions and its scratch link.
func (t *Topology) repairPairWiring(run *reconcileRun) map[fabriccore.ActionKind]actionRunner {
	rec := run.rec
	return map[fabriccore.ActionKind]actionRunner{
		fabriccore.ActionLockDirRestore: func(action fabriccore.Action) (err error) {
			run.pair().RestoredLockDir, err = restoreWeftLockDir(rec, action.Path)
			return err
		},
		fabriccore.ActionAnchorMarkerCommit: func(action fabriccore.Action) error {
			_, err := commitAnchorMarker(rec, action.Path, run.pair().Anchor, action.Message)
			return err
		},
		fabriccore.ActionPairPushSpawn: func(fabriccore.Action) error {
			return SpawnPairPush(run.wired)
		},
		fabriccore.ActionJunctionWire: func(fabriccore.Action) error {
			pair := run.pair()
			if err := wireJunctionSet(rec, run.wired, pair.Slug, pair.WiredNames); err != nil {
				return err
			}
			pair.RepointedDetail = junctionRepointedDetail(run.wired)
			return nil
		},
		fabriccore.ActionScratchLink: func(fabriccore.Action) error {
			pair := run.pair()
			pair.ScratchDetail = wireScratchLink(rec, run.wired, pair.Slug).detail()
			return nil
		},
		fabriccore.ActionJunctionRemove: func(action fabriccore.Action) error {
			return applyStaleRemoval(rec, run.wired, run.pair().Slug, action.Ref)
		},
	}
}

// reconcileMissingWeft returns the runners that give the pair being walked its missing weft worktree.
// They find or adopt its branch, or create a dormant one for a raw warp worktree.
func (t *Topology) reconcileMissingWeft(run *reconcileRun) map[fabriccore.ActionKind]actionRunner {
	rec := run.rec
	// repoRoot is the weft repo root that the prune resolved, for the delete of an adopted branch.
	var repoRoot string
	return map[fabriccore.ActionKind]actionRunner{
		fabriccore.ActionWeftBranchResolve: func(action fabriccore.Action) (err error) {
			pair := run.pair()
			pair.BranchExists, pair.BranchFromOrigin, err = resolveWeftBranch(rec, run.layout, action.Ref, true, readOriginOnce)
			return err
		},
		fabriccore.ActionWorktreePrune: func(fabriccore.Action) error {
			root, err := RecordsRepoRoot(run.layout)
			if err == nil {
				// Bookkeeping only: a failed prune leaves a stale registration, which the adopt re-reports.
				// A failed prune must not abort the repair.
				_, _ = gitexec.Run([]string{"worktree", "prune"}, root)
				repoRoot, run.pair().RecordsRootResolved = root, true
			}
			return nil
		},
		fabriccore.ActionWorktreeAdd: func(action fabriccore.Action) error {
			return adoptWeftWorktree(run.layout, action.Path, action.Ref)
		},
		fabriccore.ActionRefDelete: func(action fabriccore.Action) error {
			t.deleteAdoptedWeftBranch(rec, run.layout, repoRoot, action.Ref)
			return nil
		},
		fabriccore.ActionDormantWeftCreate: func(action fabriccore.Action) error {
			return createDormantWeftForRawWarp(rec, run.layout, run.pair().Slug, action.Ref)
		},
	}
}

// deleteAdoptedWeftBranch deletes a local weft branch created from origin after adopting its worktree failed.
// The deletion keeps a surviving local weft branch an honest proof of a live pair.
// It never touches origin.
// A refused or failed deletion is a logged warning; the adopt error already on the pair stays.
func (t *Topology) deleteAdoptedWeftBranch(rec *Mutations, warpLayout *lymcwd.Location, weftRepoRoot, weftBranch string) {
	req := branchRequest{
		what:      "delete weft branch adopted from origin",
		repoDir:   weftRepoRoot,
		branch:    weftBranch,
		ownership: ownedManagedBranch(warpLayout),
		dirtiness: dirtyCheckedOutBranch(),
		force:     false,
	}
	err := deleteBranch(rec, req)
	if err == nil {
		return
	}
	var refusal *destructiveRefusal
	if errors.As(err, &refusal) {
		logger.Warn("fabricengine: reconcile's adopted-branch deletion was refused by the destructive gate", "branch", weftBranch, "check", string(refusal.Check))
		return
	}
	logger.Warn("fabricengine: reconcile could not delete the adopted weft branch", "branch", weftBranch, "error", err.Error())
}

// adoptWeftWorktree creates a git worktree at weftPath for the existing branch in the weft repo.
// The branch already exists, so no -b flag is used.
func adoptWeftWorktree(warpLayout *lymcwd.Location, weftPath, branch string) error {
	weftRepoRoot, weftRepoRootErr := RecordsRepoRoot(warpLayout)
	if weftRepoRootErr != nil {
		return fmt.Errorf("resolve weft repo root: %w", weftRepoRootErr)
	}
	// The worktree is added through containedWorktreeAdd, which keeps it inside the hub.
	// A symlink toggled at weftPath during reconcile's enumerate-then-adopt window cannot carry it out.
	if err := containedWorktreeAdd(weftRepoRoot, warpLayout.HubPath, weftPath, func(worktreePath string) []string {
		return []string{"worktree", "add", worktreePath, branch}
	}); err != nil {
		return fmt.Errorf("adopt weft worktree %q for branch %q: %w", weftPath, branch, err)
	}
	if _, err := ensureWeftLockDirAt(weftPath); err != nil {
		return fmt.Errorf("create weft lock dir in %q: %w", weftPath, err)
	}
	return nil
}

// isRawWarpWorktree reports whether warpLayout's worktree lacks any lym management markers.
// A worktree is raw when it has no _lym junction or directory at its anchored directory.
// Fabric wires that marker only there.
// The probe reads the anchored directory, not the worktree root.
func isRawWarpWorktree(warpLayout *lymcwd.Location) bool {
	lymPath := filepath.Join(warpLayout.AnchorPath(), lymdirs.LymDirName)
	_, err := os.Lstat(lymPath)
	return os.IsNotExist(err)
}

// createDormantWeftForRawWarp creates a weft branch and worktree for a raw warp worktree.
// The worktree is left dormant, with no junction wiring.
// The weft branch forks from the current weft HEAD.
// rec is the caller's recorder, passed on to the weft worktree creation.
func createDormantWeftForRawWarp(rec *Mutations, warpLayout *lymcwd.Location, slug, weftBranch string) error {
	weftRoot, err := RecordsRepoRoot(warpLayout)
	if err != nil {
		return fmt.Errorf("resolve weft repo root: %w", err)
	}

	parentWeftBranch, err := readBranch(weftRoot)
	if err != nil {
		return fmt.Errorf("capture parent weft branch: %w", err)
	}

	if err := createWeftWorktree(rec, warpLayout, slug, weftBranch, parentWeftBranch); err != nil {
		return fmt.Errorf("create dormant weft worktree: %w", err)
	}

	return nil
}

// markVanishedMidWalk reports whether the pair at warpPath stopped existing during this pass.
//
// Existence is decided by git's worktree registration, not by the directory alone.
// This pass may itself recreate the directory on its way past, because wiring a junction creates the link's parent.
// A path git no longer lists is gone whether or not a directory stands there.
// The stat runs first only as a cheap short-circuit: an absent directory needs no git spawn,
// and the registration read happens only for a pair already reporting a problem.
// Neither check can mask a genuine defect:
// a repair that failed leaves the worktree both on disk and registered.
func markVanishedMidWalk(repoDir, warpPath string) bool {
	if _, statErr := os.Stat(warpPath); os.IsNotExist(statErr) {
		return true
	}
	return !isAnyWorktreeOf(repoDir, warpPath)
}

// readBranch returns the current branch name for the worktree at dir, reporting "HEAD" for a
// detached HEAD.
//
// An unborn branch (a branch with zero commits) reports its name.
// It is the ordinary state of the weft primary right after a clone of an empty remote.
// Reporting it as an error would make a freshly cloned hub look out of sync.
// Healthy would then fail at loom preflight until the first sync lands a commit.
func readBranch(dir string) (string, error) {
	branch, detached, err := gitrepo.New(dir).HeadRef()
	if err != nil {
		return "", fmt.Errorf("read current branch: %w", err)
	}
	if detached {
		return "HEAD", nil
	}
	return branch, nil
}

// checkJunctionHealth reports whether every junction the warp worktree wires is a link resolving to its target.
// When it is not, reason names the first unhealthy junction found.
func checkJunctionHealth(warpLayout *lymcwd.Location) (bool, string) {
	names, err := RepoWiredNames(warpLayout)
	if err != nil {
		return false, fmt.Sprintf("warp junction check unavailable: cannot load fabric.yaml: %v", err)
	}

	for _, j := range WarpJunctionsHere(warpLayout, names) {
		_, err := os.Lstat(j.Link)
		if err != nil {
			if os.IsNotExist(err) {
				return false, fmt.Sprintf("warp %s junction missing", j.Name)
			}
			return false, fmt.Sprintf("lstat error: %v", err)
		}

		isLink, err := fslink.IsLink(j.Link)
		if err != nil || !isLink {
			return false, fmt.Sprintf("warp %s is not a junction", j.Name)
		}

		warpResolved, err := fslink.PointsTo(j.Link)
		if err != nil {
			return false, fmt.Sprintf("resolve warp link: %v", err)
		}

		weftResolved, err := filepath.EvalSymlinks(filepath.Clean(j.Target))
		if err != nil {
			return false, fmt.Sprintf("resolve weft target: %v", err)
		}

		if filepath.Clean(warpResolved) != filepath.Clean(weftResolved) {
			return false, fmt.Sprintf("warp %s junction points elsewhere", j.Name)
		}
	}

	return true, ""
}

// junctionRepointedDetail formats the Detail string of `ReconcileActionJunctionRepointed`.
// It names every warp junction as "Link → Target".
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
// worktree's anchored directory, excluding `HubReservedNames`.
// It returns a nil slice and the error when the directory cannot be read;
// callers must treat a scan error as "skip removal", not as an empty on-disk set.
//
// Ownership, not link-ness, is the membership test, because the anchored directory is ordinary warp-repo content:
// a hand-authored symlink checked into the user's repo, such as `latest -> v2`, sits beside fabric's junctions.
// Treating every link as fabric's would let `applyStaleRemoval` delete such a symlink.
// That breaks the rule that fabric never deletes what might be user content.
// A link is fabric-owned only when it resolves inside the paired weft worktree:
// the only root any fabric junction is created with.
// A link that cannot be resolved is not claimed, because it cannot be proven fabric's.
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

// linkIsFabricOwned reports whether the link at linkPath resolves to a location fabric itself
// would have pointed a junction at: somewhere inside the slug's paired weft worktree.
// It returns (false, nil), never an error, for a link whose target does not resolve,
// so an unreadable or dangling link is left alone rather than swept.
//
// The Hub Containment Invariant is why the weft worktree is the only root considered.
// Claiming a link onto `BoltDir(l.HubPath)` would let the sweep remove an operator's own link to the Bolt checkout:
// the invariant says such a link is never fabric's to claim.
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

// applyStaleRemoval removes the stale junction name from warpLayout's worktree, and then its exclude entry.
// A refused or failed removal is logged and returned, and the exclude entry stays:
// stripping it would show the junction, still on disk, as untracked dirt in git status.
// rec is the calling verb's recorder, passed on to `removeWarpJunction`.
func applyStaleRemoval(rec *Mutations, warpLayout *lymcwd.Location, slug, name string) error {
	if err := removeWarpJunction(rec, warpLayout, slug, []string{name}); err != nil {
		// A gate refusal and an operational failure are logged distinctly.
		var refusal *destructiveRefusal
		if errors.As(err, &refusal) {
			logger.Warn("fabricengine: reconcile stale-junction removal refused", "worktree", slug, "junction", name, "error", refusal.Error())
		} else {
			logger.Warn("fabricengine: reconcile stale-junction removal failed", "worktree", slug, "junction", name, "error", err.Error())
		}
		return err
	}
	_, _ = unseedGitExclude(rec, warpLayout, slug, []string{name}, false)
	return nil
}

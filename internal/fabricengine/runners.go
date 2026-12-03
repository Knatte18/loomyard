// runners.go holds the runner registry, one runner per fabriccore action kind, and what one rule run's runners share.
// A runner reads every input from its action's fields and returns the facts it produced in the fields its kind sets.
// The runners that remove a worktree, a branch or operator content live in destroy.go, behind its gate;
// the others shared by several verbs live here, and those of one verb's kinds beside that verb.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// registeredRunner runs one action of its kind with what the rule run shares.
type registeredRunner func(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error)

// runnerRegistry holds the one runner of each action kind that a verb's rule lists.
// It is filled at init, since some runners run a rule of their own through it.
var runnerRegistry map[fabriccore.ActionKind]registeredRunner

func init() {
	runnerRegistry = map[fabriccore.ActionKind]registeredRunner{
		fabriccore.ActionWorktreeRemove: runWorktreeRemove,
		fabriccore.ActionWorktreePrune:  runWorktreePrune,
		fabriccore.ActionRefDelete:      runRefDelete,
		fabriccore.ActionTag:            runTag,
		fabriccore.ActionTagPush:        runTagPush,
		fabriccore.ActionPush:           runPush,
		fabriccore.ActionSeamCall:       runSeamCall,
		fabriccore.ActionPendingClear:   runPendingClear,
		fabriccore.ActionJunctionWire:   runJunctionWire,
		fabriccore.ActionCommit:         runCommit,
		fabriccore.ActionLeftoverRemove: runLeftoverRemove,

		fabriccore.ActionWeftBranchResolve:  runWeftBranchResolve,
		fabriccore.ActionWorktreeAdd:        runWorktreeAdd,
		fabriccore.ActionLockDirRestore:     runLockDirRestore,
		fabriccore.ActionAnchorMarkerCommit: runAnchorMarkerCommit,

		fabriccore.ActionCodeSwitch:            runCodeSwitch,
		fabriccore.ActionRecordsSwitch:         runRecordsSwitch,
		fabriccore.ActionCorrespondenceRefresh: runCorrespondenceRefresh,

		fabriccore.ActionDormantWeftCreate: runDormantWeftCreate,
		fabriccore.ActionPairPushSpawn:     runPairPushSpawn,
		fabriccore.ActionScratchLink:       runScratchLink,
		fabriccore.ActionJunctionRemove:    runJunctionRemove,

		fabriccore.ActionOwnerArchive:        runOwnerArchive,
		fabriccore.ActionDropLocal:           runDropLocal,
		fabriccore.ActionUpstreamFastForward: runUpstreamFastForward,
		fabriccore.ActionHandOverMarkDrop:    runHandOverMarkDrop,
		fabriccore.ActionTakeoverLand:        runTakeoverLand,
		fabriccore.ActionTakeoverEntryCommit: runTakeoverEntryCommit,
		fabriccore.ActionTakeoverPush:        runTakeoverPush,
		fabriccore.ActionTakeoverReplay:      runTakeoverReplay,
		fabriccore.ActionTakeoverEntryDrop:   runTakeoverEntryDrop,

		fabriccore.ActionStoreGCOff:          runStoreGCOff,
		fabriccore.ActionTrackingDrop:        runTrackingDrop,
		fabriccore.ActionBranchFetch:         runBranchFetch,
		fabriccore.ActionStrayPathRemove:     runStrayPathRemove,
		fabriccore.ActionHookInstall:         runHookInstall,
		fabriccore.ActionRecordsFastForward:  runRecordsFastForward,
		fabriccore.ActionAnchorRecord:        runAnchorRecord,
		fabriccore.ActionRecordsFork:         runRecordsFork,
		fabriccore.ActionAnchorMove:          runAnchorMove,
		fabriccore.ActionOriginRecordWrite:   runOriginRecordWrite,
		fabriccore.ActionMoveRecordRemove:    runMoveRecordRemove,
		fabriccore.ActionRecordsWorktreeUndo: runRecordsWorktreeUndo,
		fabriccore.ActionJunctionsUnwire:     runJunctionsUnwire,
		fabriccore.ActionWorkspaceRegenerate: runWorkspaceRegenerate,

		fabriccore.ActionHubReset:         runHubReset,
		fabriccore.ActionHubCreate:        runHubCreate,
		fabriccore.ActionRepoClone:        runRepoClone,
		fabriccore.ActionRecordsStoreInit: runRecordsStoreInit,
		fabriccore.ActionRecordsPrimary:   runRecordsPrimary,
		fabriccore.ActionBoardWorktree:    runBoardWorktree,
		fabriccore.ActionExcludeWrite:     runExcludeWrite,
		fabriccore.ActionScratchDir:       runScratchDir,
		fabriccore.ActionBindingWrite:     runBindingWrite,
		fabriccore.ActionShortnameWrite:   runShortnameWrite,
		fabriccore.ActionHubTeardown:      runHubTeardown,

		fabriccore.ActionBoardPull:      runBoardPull,
		fabriccore.ActionPairPull:       runPairPull,
		fabriccore.ActionWeftPull:       runWeftPull,
		fabriccore.ActionRecordsReplay:  runRecordsReplay,
		fabriccore.ActionResetHard:      runResetHard,
		fabriccore.ActionIndexRebuild:   runIndexRebuild,
		fabriccore.ActionReanchorCommit: runReanchorCommit,

		fabriccore.ActionWeftCommit:          runWeftCommit,
		fabriccore.ActionCorrespondenceWrite: runCorrespondenceWrite,

		fabriccore.ActionRefCreate:         runRefCreate,
		fabriccore.ActionRefMove:           runRefMove,
		fabriccore.ActionOwnerTag:          runOwnerTag,
		fabriccore.ActionParentReset:       runParentReset,
		fabriccore.ActionNoticePost:        runNoticePost,
		fabriccore.ActionHandOverMarkWrite: runHandOverMarkWrite,

		fabriccore.ActionReplayPick:    runReplayPick,
		fabriccore.ActionByEntryApply:  runByEntryApply,
		fabriccore.ActionByEntryCommit: runByEntryCommit,
		fabriccore.ActionReplayRestore: runReplayRestore,

		fabriccore.ActionMergeRecordWrite:  runMergeRecordWrite,
		fabriccore.ActionMergeStart:        runMergeStart,
		fabriccore.ActionMergeConclude:     runMergeConclude,
		fabriccore.ActionMergeReset:        runMergeReset,
		fabriccore.ActionMergeRecordDelete: runMergeRecordDelete,
		fabriccore.ActionStageResolved:     runStageResolved,
		fabriccore.ActionStageTracked:      runStageTracked,

		fabriccore.ActionAnchorUnwire:     runAnchorUnwire,
		fabriccore.ActionWeftContentMove:  runWeftContentMove,
		fabriccore.ActionMoveRecordWrite:  runMoveRecordWrite,
		fabriccore.ActionWeftIntegrate:    runWeftIntegrate,
		fabriccore.ActionLymDirMove:       runLymDirMove,
		fabriccore.ActionMovePathsRestore: runMovePathsRestore,
	}
}

// runEnv is what the registry's runners of one rule run share:
// the reader whose repository handles they use, the mutation record, the ownership token store and the hub.
// The verb sets the handles of the seams its rule calls.
// It is not safe for concurrent use.
type runEnv struct {
	topology *Topology
	// location is the worktree the verb runs from, whose hub every path of an action lies in.
	location *lymcwd.Location
	reader   *snapshotReader
	rec      *Mutations
	tokens   *createdTokens
	// hold is the teardown lock the teardown child seam hands its job to, nil once handed or when none was taken.
	hold teardownHold
	// teardown is the seam that removes an ended run's local pair.
	teardown func(fabriclayout.EndedTeardown) (fabriclayout.TeardownReport, error)
	// sleep is called between a tag push's attempts; nil sleeps for real.
	sleep func(time.Duration)
	// backoff is the waits between a rejected takeover entry push and its retry; nil is gitrepo.PushBackoffDelays.
	backoff []time.Duration
	// pushes counts the takeover entry pushes started, the attempt number the push hook is told.
	pushes int
	// readOrigin runs one origin read and decides whether a failed one runs again; nil runs it once.
	readOrigin func(side string, read func() error) error
	// fabric is the pair whose two sides a pull or a fast-forward moves.
	fabric *Fabric
	// sync is the sync options of the verb that runs the rule.
	sync SyncOptions
	// lockPair takes the parent lock of a pair the hub pull pulls.
	lockPair PairLock
	// notifier posts a notice; nil posts through the process's installed push notifier.
	notifier PushNotifier
	// refPushed is told of each commit a ref create or move pushed to origin; nil tells nobody.
	refPushed func(sha string)
	// anchorSeams stands in for the failures of an anchor change's records steps; its zero value is production.
	anchorSeams anchorSeams
	// retryPush is the rejection retry seam, which retries the rejected push of the checkout at path.
	// It reports a retry that left the commits to the branch's next push.
	retryPush func(path string) (deferred bool, err error)
	// pushSide is the push side seam: it pushes the side side of the checkout at path once.
	pushSide func(side, path string) error
}

// originRead returns how the run reads origin.
func (env *runEnv) originRead() func(side string, read func() error) error {
	if env.readOrigin == nil {
		return readOriginOnce
	}
	return env.readOrigin
}

// newRunEnv returns what the runners of a rule run of t from l share, recording on rec and reading through reader.
// A nil t is a run outside any topology, whose tag pushes sleep for real.
func newRunEnv(t *Topology, l *lymcwd.Location, rec *Mutations, reader *snapshotReader) *runEnv {
	env := &runEnv{topology: t, location: l, reader: reader, rec: rec, tokens: newCreatedTokens()}
	if t != nil {
		env.sleep = t.archiveSleep
	}
	return env
}

// runner returns the registry's runner of kind bound to env, and whether the registry holds one.
func (env *runEnv) runner(kind fabriccore.ActionKind) (producingRunner, bool) {
	run, held := runnerRegistry[kind]
	if !held {
		return nil, false
	}
	return func(action fabriccore.Action) (fabriccore.Produced, error) { return run(env, action) }, true
}

// storeDir returns the directory of store's repository: the acting worktree for the code store,
// and the records repository's root for the records store.
func (env *runEnv) storeDir(store fabriccore.Store) (string, error) {
	if store == fabriccore.StoreCode {
		return env.location.WorktreePath(), nil
	}
	root, err := RecordsRepoRoot(env.location)
	if err != nil {
		return "", fmt.Errorf("resolve weft repo root: %w", err)
	}
	return root, nil
}

// codeLayout returns the layout of the code worktree at path, at that worktree's own anchor;
// an empty path is the worktree the verb runs from.
func (env *runEnv) codeLayout(path string) (*lymcwd.Location, error) {
	if path == "" {
		return env.location, nil
	}
	layout, err := warpLayoutFor(env.location, path)
	if err != nil {
		return nil, fmt.Errorf("resolve layout: %w", err)
	}
	return layout, nil
}

// locationAt returns the layout of the worktree the verb runs from, at anchor.
func (env *runEnv) locationAt(anchor string) *lymcwd.Location {
	at := *env.location
	at.AnchorRel = anchor
	return &at
}

// namedPair returns the layout of the pair slug in the verb's hub, at the anchor its own marker records.
func (env *runEnv) namedPair(slug string) (*lymcwd.Location, error) {
	pair, err := lymcwd.NamedWorktree(env.location.HubPath, slug)
	if err != nil {
		return nil, fmt.Errorf("read the anchor of %q: %w", slug, err)
	}
	return pair, nil
}

// pairAt returns the layout a step building or undoing the action's new pair runs at:
// the worktree Fork, at the anchor Anchor when it is set and at its own otherwise.
func (env *runEnv) pairAt(action fabriccore.Action) (*lymcwd.Location, error) {
	at, err := env.namedPair(action.Fork)
	if err != nil {
		return nil, err
	}
	if action.Anchor != "" {
		at.AnchorRel = action.Anchor
	}
	return at, nil
}

// runWeftBranchResolve finds the records branch Ref locally, else adopts origin's as a local tracking branch.
// The lookup goes through the layout of the code worktree at a set Path, and a Local one consults no origin.
// It produces whether the branch exists and whether it came from origin.
func runWeftBranchResolve(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	layout, err := env.codeLayout(action.Path)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	exists, fromOrigin, err := resolveWeftBranch(env.rec, env.reader, layout, action.Ref, !action.Local, env.originRead())
	return fabriccore.Produced{BranchExists: exists, BranchFromOrigin: fromOrigin}, err
}

// runWorktreeAdd adds a worktree at the action's Path to its store's repository.
// A records worktree goes over the existing records branch Ref and gets its lock directory.
// A code worktree goes over the branch Ref, and NewBranch creates that branch:
// tracking origin's copy with Origin, at SHA when it is set, and else at the checkout's HEAD.
// The code worktree, and a branch its add created, are kept in the run's tokens for an inverse action to present.
// Every add goes through containedWorktreeAdd, so a symlink toggled at Path cannot carry the worktree outside the hub.
func runWorktreeAdd(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if action.Store == fabriccore.StoreCode {
		return fabriccore.Produced{}, addCodeWorktree(env, action)
	}
	root, err := env.storeDir(action.Store)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	if err := containedWorktreeAdd(env.reader.repo(root), root, env.location.HubPath, action.Path, gitrepo.WorktreeAdd{Start: action.Ref}); err != nil {
		return fabriccore.Produced{}, fmt.Errorf("adopt weft worktree %q for branch %q: %w", action.Path, action.Ref, err)
	}
	if _, err := ensureWeftLockDirAt(env.reader.repo(action.Path), action.Path); err != nil {
		return fabriccore.Produced{}, fmt.Errorf("create weft lock dir in %q: %w", action.Path, err)
	}
	return fabriccore.Produced{}, nil
}

// addCodeWorktree adds the code worktree of the action's worktree add and keeps the proof of what it created.
func addCodeWorktree(env *runEnv, action fabriccore.Action) error {
	repoDir, branch, remote := env.location.WorktreePath(), action.Ref, ""
	if action.NewBranch && action.Origin {
		remote = originRemoteName
	}
	add := gitrepo.WorktreeAdd{NewBranch: branch, Start: action.SHA}
	switch {
	case !action.NewBranch:
		add = gitrepo.WorktreeAdd{Start: branch}
	case remote != "":
		add = gitrepo.WorktreeAdd{NewBranch: branch, Start: remote + "/" + branch, Track: true}
	}
	worktreeTok, branchTok, err := createGitWorktree(env.rec, env.reader.repo(repoDir), repoDir, env.location.HubPath, action.Path, branch, add)
	if err != nil {
		return fmt.Errorf("create worktree %q for branch %q failed: %w", action.Path, branch, err)
	}
	env.tokens.keepPath(action.Path, worktreeTok)
	// A branch that predates the add keeps no proof of creation, so no inverse action deletes it.
	if action.NewBranch {
		// A branch is a ref, so its creation is recorded with AppendRef.
		env.rec.AppendRef(fabriclayout.KindBranchCreated, branch, refDetail("code", repoDir, remote))
		env.tokens.keepBranch(branch, branchTok)
	}
	return nil
}

// runHookInstall installs the post-checkout hook in the repository of the code worktree at the action's Path.
// The hook serves usability, not correctness, so a failure is logged and fails nothing.
func runHookInstall(_ *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	location, err := lymcwd.NamedWorktree(filepath.Dir(action.Path), filepath.Base(action.Path))
	if err == nil {
		err = InstallPostCheckoutHook(location)
	}
	if err != nil {
		logger.Warn("fabricengine: post-checkout hook install failed (non-fatal)", "path", action.Path, "error", err)
	}
	return fabriccore.Produced{}, nil
}

// runWorkspaceRegenerate rewrites the hub workspace file after the verb Message; a failure is logged and fails nothing.
// With Anchor it rewrites the file for the verb's worktree at that anchor instead, and a failure fails the action.
func runWorkspaceRegenerate(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if action.Anchor != "" {
		_, err := RegenerateHubWorkspace(env.rec, env.locationAt(action.Anchor))
		return fabriccore.Produced{}, err
	}
	regenerateAfterVerb(env.rec, env.location, action.Message)
	return fabriccore.Produced{}, nil
}

// runLockDirRestore creates the missing lock directory of the records worktree at the action's Path.
// It records the creation unless the action is Unrecorded.
// It produces the directory it created, empty when one stood.
func runLockDirRestore(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	lockDir := filepath.Join(action.Path, fabriclayout.RecordsLockDirName)
	if _, err := os.Stat(lockDir); err == nil || !os.IsNotExist(err) {
		return fabriccore.Produced{}, nil
	}
	if _, err := ensureWeftLockDirAt(env.reader.repo(action.Path), action.Path); err != nil {
		return fabriccore.Produced{}, err
	}
	if !action.Unrecorded {
		env.rec.Append(fabriclayout.KindDirCreated, lockDir, "")
	}
	return fabriccore.Produced{RestoredLockDir: lockDir}, nil
}

// runAnchorMarkerCommit commits the anchor marker of the anchor Paths[0] in the records worktree at the action's Path.
// The commit's subject is Message.
func runAnchorMarkerCommit(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	_, err := commitAnchorMarker(env.rec, env.reader.repo(action.Path), action.Path, action.Paths[0], action.Message)
	return fabriccore.Produced{}, err
}

// runOwnerArchive archives the local tip of the checkout at the action's Path under an owner archive tag.
// The tip is the side Message of the pair Ref, and the tag is pushed to origin.
// CommitUncommitted also archives the checkout's uncommitted files.
// It produces the tag, empty when there was nothing to archive.
func runOwnerArchive(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	tag, err := archiveOwnerTip(env.rec, env.reader, action.Path, action.Ref, action.Message, action.CommitUncommitted)
	if err != nil {
		return fabriccore.Produced{}, fmt.Errorf("archive the %s tip: %w", action.Message, err)
	}
	return fabriccore.Produced{Tag: tag}, nil
}

// runUpstreamFastForward fast-forwards the checkout at the action's Path to its SHA.
// An empty SHA means its upstream's tip, and a checkout with no upstream then stays where it is.
// It records the advance unless the action is Unrecorded.
func runUpstreamFastForward(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	target := action.SHA
	if target == "" {
		upstream, hasUpstream, err := upstreamSHAAt(env.reader.repo(action.Path), action.Path)
		if err != nil || !hasUpstream {
			return fabriccore.Produced{}, err
		}
		target = upstream
	}
	if err := env.reader.repo(action.Path).MergeFFOnly(target); err != nil {
		return fabriccore.Produced{}, err
	}
	if !action.Unrecorded {
		env.rec.Append(fabriclayout.KindRepoAdvanced, action.Path, target)
	}
	return fabriccore.Produced{}, nil
}

// runWeftPull fast-forwards the records worktree of the run's pair from its upstream with the run's sync options.
// It records the advance when the records head moved.
// A Guarded pull first checks the stops a pull checks before it moves, and logs a failure instead of failing.
func runWeftPull(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	f := env.fabric
	if action.Guarded {
		f.fastForwardWeft(env.rec, env.sync)
		return fabriccore.Produced{}, nil
	}
	// PullWeft also returns nil when the weft is already up to date,
	// so an unconditional entry would record a mutation on that no-op path.
	// The entry matters when the warp side then fails: nothing else records that the weft advanced.
	// An unborn weft HEAD reads as "", a legitimate before-sample.
	before, beforeErr := weftSHAOrEmpty(f)
	if err := f.PullWeft(env.sync); err != nil {
		return fabriccore.Produced{}, err
	}
	if beforeErr == nil {
		if after, err := weftSHAOrEmpty(f); err == nil && after != before {
			env.rec.Append(fabriclayout.KindRepoAdvanced, f.weftPath, after)
		}
	}
	return fabriccore.Produced{}, nil
}

// runRecordsReplay replays the local commits of the checkout at the action's Path onto its Ref.
// It keeps the commits of the runs of Ended under a local tag.
// It logs what a done replay did, and produces the conflicting paths it stopped on.
// A board replay runs under its verb's locks.
// A records replay takes the push lock and the write lock of the records worktree of the run's pair.
// After a refusal over uncommitted paths it reads those paths before it releases the locks,
// so no writer changes them in between, and produces them instead.
func runRecordsReplay(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if action.Store == fabriccore.StoreBolt {
		return replayBoardCheckout(env.rec, action)
	}
	f := env.fabric
	location, err := f.hubLocation()
	if err != nil {
		return fabriccore.Produced{}, err
	}
	release, err := f.lockWeftForReplay()
	if err != nil {
		return fabriccore.Produced{}, err
	}
	defer release()

	outcome, err := replayWeft(env.rec, location, f.weftPath, action.Ref, EndedSet(action.Ended))
	switch {
	case err == nil:
		logWeftReplay(f.weftPath, outcome)
	case errors.Is(err, ErrReplayDirty):
		paths, readErr := dirtyTrackedPaths(f.records, f.weftPath)
		return fabriccore.Produced{Paths: paths, PathsErr: readErr}, err
	}
	return fabriccore.Produced{Paths: outcome.Conflicts}, err
}

// replayBoardCheckout replays the local commits of the board checkout at the action's Path onto its Ref.
// It resolves the hub only when a run ended, and keeps no commit aside when it cannot.
func replayBoardCheckout(rec *Mutations, action fabriccore.Action) (fabriccore.Produced, error) {
	var location *lymcwd.Location
	ended := EndedSet(action.Ended)
	if len(ended) > 0 {
		var err error
		if location, err = hubLocationOfBolt(action.Path); err != nil {
			logger.Warn("fabricengine: the hub of the Bolt checkout could not be resolved, so no run origin ended is set aside", "path", action.Path, "error", err)
			ended = nil
		}
	}
	outcome, err := replayBolt(rec, location, action.Path, action.Ref, ended)
	if err == nil {
		NewBolt(action.Path).logReplay(outcome)
	}
	return fabriccore.Produced{Paths: outcome.Conflicts}, err
}

// runWorktreePrune prunes the stale worktree registrations of the action's store.
// The prune itself is bookkeeping: a failed one leaves a stale registration a later prune or reconcile reports.
// So only a repository that cannot be resolved fails the action.
// A set Path records the worktree removed when its registration was there before the prune and is gone after it.
func runWorktreePrune(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	dir, err := env.storeDir(action.Store)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	var adminPath string
	registered := false
	if action.Path != "" {
		adminPath = filepath.Join(dir, ".git", "worktrees", filepath.Base(action.Path))
		_, statErr := os.Lstat(adminPath)
		registered = statErr == nil
	}
	_ = pruneWorktreeRegistrations(dir)
	if registered {
		if _, statErr := os.Lstat(adminPath); os.IsNotExist(statErr) {
			env.rec.Append(fabriclayout.KindWorktreeRemoved, action.Path, "git worktree prune")
		}
	}
	return fabriccore.Produced{}, nil
}

// runJunctionWire wires the junctions of the code worktree at the action's Path, in the hub the verb runs in.
// With Fork it wires the junctions and scratch link of the new pair Slug at the pair's layout instead.
// With Slug alone it re-points the junction set Paths of that pair at the pair's own anchor instead.
// It then produces the junctions it re-pointed.
// With Anchor and no Fork it wires the junction set Paths of the verb's worktree at that anchor instead.
func runJunctionWire(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if action.Fork != "" {
		return fabriccore.Produced{}, wireNewPair(env, action)
	}
	if action.Anchor != "" {
		at := env.locationAt(action.Anchor)
		return fabriccore.Produced{}, wireJunctionsWith(env.rec, env.reader, at, at.WorktreeName, action.Paths)
	}
	if action.Slug != "" {
		pair, err := env.namedPair(action.Slug)
		if err != nil {
			return fabriccore.Produced{}, err
		}
		if err := wireJunctionSet(env.rec, env.reader, pair, action.Slug, action.Paths); err != nil {
			return fabriccore.Produced{}, err
		}
		return fabriccore.Produced{RepointedDetail: junctionRepointedDetail(pair)}, nil
	}
	names, err := RepoWiredNames(env.location)
	if err != nil {
		return fabriccore.Produced{}, fmt.Errorf("wire junctions: load fabric config: %w", err)
	}
	at := *env.location
	at.WorktreeName = filepath.Base(action.Path)
	if err := wireJunctionsWith(env.rec, env.reader, &at, at.WorktreeName, names); err != nil {
		return fabriccore.Produced{}, fmt.Errorf("wire junctions: %w", err)
	}
	return fabriccore.Produced{}, nil
}

// wireNewPair wires the junctions and scratch link of the action's new pair at the pair's layout.
// It runs as soon as the pair's records worktree exists,
// so a hub reader polling the half-built pair meets a code worktree without its junctions for as little time as possible.
// The wired names come from the repo-wide config, so every worktree converges to the same set.
func wireNewPair(env *runEnv, action fabriccore.Action) error {
	if env.topology != nil && env.topology.beforeWire != nil {
		env.topology.beforeWire()
	}
	names, err := RepoWiredNames(env.location)
	if err != nil {
		return fmt.Errorf("wire junctions: load fabric config: %w", err)
	}
	at, err := env.pairAt(action)
	if err != nil {
		return fmt.Errorf("wire junctions: %w", err)
	}
	if err := wireJunctionsWith(env.rec, env.reader, at, action.Slug, names); err != nil {
		return fmt.Errorf("wire junctions: %w", err)
	}
	return nil
}

// runCommit commits the pending records of the action's pair Slug in its records worktree, pushing nothing.
// The commit's Warp-SHA trailer names the pair's code tip, taken from the first of these that exists:
// the task worktree's HEAD, the tip of the task branch Ref, or the last such trailer on the records branch.
// A Local commit makes one attempt at the records write lock, and a held lock fails it with ErrPairBusy.
// It produces whether a commit landed.
// With Fork it commits Paths, scoped to the anchor of the new pair's layout, in the records worktree at Path instead;
// a path that names an untracked, absent root would be a pathspec error, so the rule names only paths there are.
// With neither it commits Paths, scoped to the anchor of the verb's pair, in that pair's records worktree.
// It then produces whether a commit landed.
// Of the code store it stages and commits Paths in the code worktree of the run's pair, and produces the commit too.
func runCommit(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	switch {
	case action.Slug != "":
		committed, err := commitPendingRecords(env.rec, env.reader, env.location, action.Slug, action.Ref, action.Local)
		return fabriccore.Produced{Committed: committed}, err
	case action.Store == fabriccore.StoreCode:
		sha, committed, err := env.fabric.code.StageAndCommit(action.Message, action.Paths)
		return fabriccore.Produced{Commit: sha, Committed: committed}, err
	case action.Fork != "":
		at, err := env.pairAt(action)
		if err == nil {
			_, _, err = commitRecordsPaths(env.rec, env.reader.repo(action.Path), action.Path, at.AnchorRel, action.Paths, action.Message, SyncOptions{})
		}
		if err != nil {
			return fabriccore.Produced{}, fmt.Errorf("commit %q in %s: %w", action.Message, action.Path, err)
		}
		return fabriccore.Produced{}, nil
	}
	weftPath := RecordsWorktree(env.location)
	_, committed, err := commitRecordsPaths(env.rec, env.reader.repo(weftPath), weftPath, env.location.AnchorRel, action.Paths, action.Message, SyncOptions{})
	if err != nil {
		return fabriccore.Produced{}, fmt.Errorf("commit %s in the records worktree of %s: %w", strings.Join(action.Paths, ", "), env.location.WorktreePath(), err)
	}
	return fabriccore.Produced{Committed: committed}, nil
}

// runTag tags the action's commit as its archive tag in its store's repository, touching no remote.
// A tag already at the commit is reused, and one of that name at another commit fails.
// Every failure wraps ErrArchiveFailed.
// A Local tag is the run's set-aside tag of the commit instead, whose name it produces and whose failure is plain;
// it is made in the repository at Path when that is set.
func runTag(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if action.Local {
		dir := action.Path
		if dir == "" {
			var err error
			if dir, err = env.storeDir(action.Store); err != nil {
				return fabriccore.Produced{}, err
			}
		}
		tag, err := setAsideTag(env.rec, env.reader, env.reader.repo(dir), action.Slug, action.SHA)
		return fabriccore.Produced{Tag: tag}, err
	}
	dir, err := env.storeDir(action.Store)
	if err == nil {
		err = createTagAt(env.reader.repo(dir), action.Ref, action.SHA, sideName(action.Store))
	}
	if err != nil {
		return fabriccore.Produced{}, fmt.Errorf("%w: %w", ErrArchiveFailed, err)
	}
	return fabriccore.Produced{}, nil
}

// runTagPush pushes the action's archive tag to its store's origin, retrying with the run's sleep between attempts.
// A tag with no SHA is one an earlier teardown left on this machine alone.
// Every failure wraps ErrArchiveFailed.
func runTagPush(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	dir, err := env.storeDir(action.Store)
	if err == nil {
		err = pushArchiveTag(env.rec, env.reader, dir, action.Ref, env.sleep)
	}
	switch {
	case err == nil:
		return fabriccore.Produced{}, nil
	case action.SHA == "":
		return fabriccore.Produced{}, fmt.Errorf("%w: push the archive tag %q that only %s holds: %w", ErrArchiveFailed, action.Ref, dir, err)
	}
	return fabriccore.Produced{}, fmt.Errorf("%w: %w", ErrArchiveFailed, err)
}

// runPush pushes the commit of the action's Refspec to the Refspec's branch on its store's origin.
// The Refspec reads "<commit>:refs/heads/<branch>".
// It rebases nothing, and a refused push is logged beside its failure.
// With Path it runs the rebase-free push of the checkout there instead, of the branch Ref and nothing past a set SHA.
func runPush(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if action.Path != "" {
		return fabriccore.Produced{}, pushCheckout(env.reader.repo(action.Path), action.Path, action.Ref, action.SHA)
	}
	root, err := env.storeDir(action.Store)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	tip, branch, _ := strings.Cut(action.Refspec, ":refs/heads/")
	repo := env.reader.repo(root)
	ns, err := originNamespaceAt(repo, root)
	if err != nil {
		return fabriccore.Produced{}, fmt.Errorf("read the layout of the repo holding branch %q: %w", branch, err)
	}
	if err := repo.PushCommit(originRemoteName, tip, branch, ns); err != nil {
		logger.Warn("fabricengine: pushing a branch before its archive tag failed; the tag still holds the local tip", "branch", branch, "error", err)
		return fabriccore.Produced{}, err
	}
	return fabriccore.Produced{}, nil
}

// runSeamCall calls the seam the action names.
// The owed tag pushes push the job's archive tags origin lacks, and every failure wraps ErrArchiveFailed.
// The teardown seam removes an ended run's local pair and produces its report, failing with the report's error.
// The teardown child seam runs or hands over the job under the held teardown lock, which it releases;
// what the remote steps did is produced, and their failure fails no action.
// The pair hand-over seam first drops what the hub records of the removed pair and tidies both stores.
// It does both under the lock so none of it races the child, and then calls the teardown child seam.
// The discard origin seam runs a discard's half on origin and produces the snapshot it ended on.
// The worktree made seam is told of the code worktree at Path; a worktree that cannot be located is logged.
// The status rewind seam writes the action's Content back as the status record of the run Slug.
// The rejection retry seam retries the push of the checkout at Path,
// and a retry that left the commits to the branch's next push fails with errRetryDeferred.
// The push side seam pushes the side Store of the checkout at Path once.
func runSeamCall(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	switch action.Seam {
	case fabriccore.SeamRejectionRetry:
		deferred, err := env.retryPush(action.Path)
		if deferred {
			err = errRetryDeferred
		}
		return fabriccore.Produced{}, err
	case fabriccore.SeamPushSide:
		return fabriccore.Produced{}, env.pushSide(string(action.Store), action.Path)
	case fabriccore.SeamStatusRewind:
		return fabriccore.Produced{}, rewindStatus(env, action)
	case fabriccore.SeamOwedTagPushes:
		return fabriccore.Produced{}, pushOwedTagsByRule(env.rec, env.location, *action.Job, env.sleep)
	case fabriccore.SeamDiscardOrigin:
		snapshot, err := discardTaskBranchOnOrigin(env.rec, env.location, *action.Job, env.sleep)
		return fabriccore.Produced{Discard: &snapshot}, err
	case fabriccore.SeamTeardown:
		report, err := env.teardown(*action.Teardown)
		if err != nil {
			report.Error = err
		}
		return fabriccore.Produced{Report: &report}, report.Error
	case fabriccore.SeamPairHandOver:
		job := *action.Job
		dropPairRecords(env.location, job)
		// Both worktrees are gone: reclaim the stores' unreferenced objects while the removal is already slow.
		if housekeepHook != nil {
			housekeepHook(job.Slug)
		}
		housekeepStores(env.location, job.Slug, env.topology.inFlight, env.topology.gcAutoThreshold)
		return finishTeardownHold(env, action.Job), nil
	case fabriccore.SeamTeardownChild:
		return finishTeardownHold(env, action.Job), nil
	case fabriccore.SeamWorktreeMade:
		made, err := lymcwd.ResolveWorktree(action.Path)
		if err != nil {
			logger.Warn("fabricengine: locating the new worktree for the worktree seam failed (non-fatal)", "path", action.Path, "error", err)
			return fabriccore.Produced{}, nil
		}
		NotifyWorktreeMade(made)
		return fabriccore.Produced{}, nil
	}
	return fabriccore.Produced{}, fmt.Errorf("no seam named %q", action.Seam)
}

// finishTeardownHold runs or hands over job under the run's held teardown lock, which it releases.
// It returns what the job's remote steps did.
func finishTeardownHold(env *runEnv, job *fabriccore.TeardownJob) fabriccore.Produced {
	out := env.hold.finish(job)
	env.hold = nil
	return fabriccore.Produced{RemoteRan: out.ran, RemoteHandedOff: out.handedOff, Remote: out.teardown, RemoteErr: out.err}
}

// runners.go holds the runner registry, one runner per fabriccore action kind, and what one rule run's runners share.
// A runner reads every input from its action's fields and returns the facts it produced in the fields its kind sets.
// The runners that remove a worktree, a branch or operator content live in destroy.go, behind its gate;
// the others shared by several verbs live here, and those of one verb's kinds beside that verb.

package fabricengine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// registeredRunner runs one action of its kind with what the rule run shares.
type registeredRunner func(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error)

// runnerRegistry holds the one runner of each action kind that the registry's verbs list.
var runnerRegistry = map[fabriccore.ActionKind]registeredRunner{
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
	exists, fromOrigin, err := resolveWeftBranch(env.rec, layout, action.Ref, !action.Local, env.originRead())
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
	if err := containedWorktreeAdd(root, env.location.HubPath, action.Path, func(worktreePath string) []string {
		return []string{"worktree", "add", worktreePath, action.Ref}
	}); err != nil {
		return fabriccore.Produced{}, fmt.Errorf("adopt weft worktree %q for branch %q: %w", action.Path, action.Ref, err)
	}
	if _, err := ensureWeftLockDirAt(action.Path); err != nil {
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
	worktreeTok, branchTok, err := createGitWorktree(env.rec, repoDir, env.location.HubPath, action.Path, branch, func(worktreePath string) []string {
		switch {
		case !action.NewBranch:
			return []string{"worktree", "add", worktreePath, branch}
		case remote != "":
			return []string{"worktree", "add", "--track", "-b", branch, worktreePath, remote + "/" + branch}
		case action.SHA != "":
			return []string{"worktree", "add", "-b", branch, worktreePath, action.SHA}
		}
		return []string{"worktree", "add", "-b", branch, worktreePath}
	})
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
func runWorkspaceRegenerate(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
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
	if _, err := ensureWeftLockDirAt(action.Path); err != nil {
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
	_, err := commitAnchorMarker(env.rec, action.Path, action.Paths[0], action.Message)
	return fabriccore.Produced{}, err
}

// runOwnerArchive archives the local tip of the checkout at the action's Path under an owner archive tag.
// The tip is the side Message of the pair Ref, and the tag is pushed to origin.
// CommitUncommitted also archives the checkout's uncommitted files.
// It produces the tag, empty when there was nothing to archive.
func runOwnerArchive(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	tag, err := archiveOwnerTip(env.rec, action.Path, action.Ref, action.Message, action.CommitUncommitted)
	if err != nil {
		return fabriccore.Produced{}, fmt.Errorf("archive the %s tip: %w", action.Message, err)
	}
	return fabriccore.Produced{Tag: tag}, nil
}

// runUpstreamFastForward fast-forwards the checkout at the action's Path to its upstream's tip;
// a checkout with no upstream stays where it is.
func runUpstreamFastForward(_ *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	upstream, hasUpstream, err := upstreamSHAAt(action.Path)
	if err != nil || !hasUpstream {
		return fabriccore.Produced{}, err
	}
	return fabriccore.Produced{}, gitrepo.New(action.Path).MergeFFOnly(upstream)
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
	_, _ = gitexec.Run([]string{"worktree", "prune"}, dir)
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
func runJunctionWire(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if action.Fork != "" {
		return fabriccore.Produced{}, wireNewPair(env, action)
	}
	if action.Slug != "" {
		pair, err := env.namedPair(action.Slug)
		if err != nil {
			return fabriccore.Produced{}, err
		}
		if err := wireJunctionSet(env.rec, pair, action.Slug, action.Paths); err != nil {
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
	if err := WireJunctionsWith(env.rec, &at, at.WorktreeName, names); err != nil {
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
	if err := WireJunctionsWith(env.rec, at, action.Slug, names); err != nil {
		return fmt.Errorf("wire junctions: %w", err)
	}
	return nil
}

// runCommit commits the pending records of the action's pair Slug in its records worktree, pushing nothing.
// The commit's Warp-SHA trailer names the pair's code tip, taken from the first of these that exists:
// the task worktree's HEAD, the tip of the task branch Ref, or the last such trailer on the records branch.
// A Local commit makes one attempt at the records write lock, and a held lock fails it with ErrPairBusy.
// It produces whether a commit landed.
// With no Slug it commits Paths, scoped to the anchor of the new pair's layout, in the records worktree at Path instead;
// a path that names an untracked, absent root would be a pathspec error, so the rule names only paths there are.
func runCommit(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if action.Slug == "" {
		at, err := env.pairAt(action)
		if err == nil {
			_, _, err = CommitRecordsPaths(env.rec, action.Path, at.AnchorRel, action.Paths, action.Message, SyncOptions{})
		}
		if err != nil {
			return fabriccore.Produced{}, fmt.Errorf("commit %q in %s: %w", action.Message, action.Path, err)
		}
		return fabriccore.Produced{}, nil
	}
	committed, err := commitPendingRecords(env.rec, env.location, action.Slug, action.Ref, action.Local)
	return fabriccore.Produced{Committed: committed}, err
}

// runTag tags the action's commit as its archive tag in its store's repository, touching no remote.
// A tag already at the commit is reused, and one of that name at another commit fails.
// Every failure wraps ErrArchiveFailed.
// A Local tag is the pair's set-aside tag of the commit instead, whose name it produces and whose failure is plain.
func runTag(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	dir, err := env.storeDir(action.Store)
	if action.Local {
		if err != nil {
			return fabriccore.Produced{}, err
		}
		tag, err := setAsideTag(env.rec, gitrepo.New(dir), action.Slug, action.SHA)
		return fabriccore.Produced{Tag: tag}, err
	}
	if err == nil {
		err = createTagAt(dir, action.Ref, action.SHA, sideName(action.Store))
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
		err = pushArchiveTag(env.rec, dir, action.Ref, env.sleep)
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
func runPush(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	root, err := env.storeDir(action.Store)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	tip, branch, _ := strings.Cut(action.Refspec, ":refs/heads/")
	ns, err := originNamespaceAt(root)
	if err != nil {
		return fabriccore.Produced{}, fmt.Errorf("read the layout of the repo holding branch %q: %w", branch, err)
	}
	if err := gitrepo.New(root).PushCommit(originRemoteName, tip, branch, ns); err != nil {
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
func runSeamCall(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	switch action.Seam {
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

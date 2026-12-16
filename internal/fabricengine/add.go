// add.go implements Add, which creates a paired warp and weft worktree and wires its junctions.
// It also holds the facts reader and the runners of the action kinds only an add lists.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// AddOptions holds the optional settings that change how a worktree pair is created.
// Tests set the fields directly, not through environment variables, which keeps them safe under t.Parallel().
type AddOptions struct {
	// SkipGit skips all git operations of the records helpers if true.
	SkipGit bool
	// SkipPush skips push operations if true.
	SkipPush bool
	// BackoffSleep sleeps for one delay of the backoff a push or an origin read waits out; nil sleeps for the delay.
	BackoffSleep func(time.Duration)
	// Parent is the slug of the hub pair the new pair forks from.
	// Empty forks from the acting worktree's HEAD and refuses its tracked dirt.
	Parent string
	// Beam writes the beam mark into the new pair's origin record.
	Beam bool
	// AdoptLocal makes the pair over a local warp branch that already exists, instead of refusing with ErrBranchExists.
	// A rollback never deletes the adopted branch.
	AdoptLocal bool
	// AdoptOnly makes Add re-make a live pair and never fork one.
	// It is set only together with AdoptLocal.
	AdoptOnly bool
	// OriginBranch names a branch origin holds that the pair is made over, in place of the slug's own branch.
	// Origin not holding the branch is refused, and so is a local branch of that name unless AdoptLocal is set.
	// With AdoptOnly the pair is re-made over it, from the records branch this machine holds alone,
	// and a local branch of that name serves even once origin has deleted its own.
	// The records branch is forked from the hub's own, since origin's branch of that name is the author's.
	// The pair's origin record carries the review mark, so nothing of the pair is ever pushed.
	OriginBranch string
	// Anchor is the directory of the warp checkout the new pair takes as its anchor, relative to the warp root.
	// Empty keeps the fork point's own.
	Anchor string
	// Hold, when set, takes a lock the caller serializes the hub's worktree writes under and returns its release.
	// Add calls it while it holds the pair's teardown lock, once its origin probes have started.
	// That is safe only because a pair is never created and removed at once.
	// An error from Hold is returned as is, before any mutation.
	Hold func() (release func(), err error)
}

func (o AddOptions) probesOrigins() bool {
	return !o.SkipGit && !o.SkipPush
}

var originReadBackoffDelays = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}

// RetryOriginReadInTransit runs read, and while it fails in transit runs it again after each delay of a short backoff.
// read must be safe to run again.
// It returns the first error that is no transport failure, nil included,
// or the last transport failure once the delays are spent.
// side names what is read in the retry's log line.
func (o AddOptions) RetryOriginReadInTransit(side string, read func() error) error {
	sleep := o.BackoffSleep
	if sleep == nil {
		sleep = time.Sleep
	}
	err := read()
	for attempt, delay := range originReadBackoffDelays {
		if !gitexec.IsTransportFailure(err) {
			return err
		}
		logger.Warn("fabricengine: origin read failed in transit, retrying", "verb", "add", "side", side, "attempt", attempt+1, "error", err)
		sleep(delay)
		err = read()
	}
	return err
}

// ErrBranchExists reports that the warp branch a slug would create already exists.
// It is a typed error so a caller can recognise the refusal and word its own remedy.
type ErrBranchExists struct {
	// Branch is the existing warp branch, prefix included.
	Branch string
}

// Error implements the error interface, naming the ways out for a caller inside a pair.
func (e *ErrBranchExists) Error() string {
	return fmt.Sprintf(
		"branch %q already exists; switch a pair onto it with \"lym fabric checkout %s\", or delete it first with \"git branch -D %s\" if it is a leftover from a removed pair; or make a pair over it with \"lym fabric add <slug> --adopt-local\"",
		e.Branch, e.Branch, e.Branch,
	)
}

// ErrOriginBranchMissing reports that origin does not hold the branch an add was told to make the pair over.
type ErrOriginBranchMissing struct {
	// Branch is the branch origin lacks.
	Branch string
}

// Error implements the error interface, naming the branch and the way forward.
func (e *ErrOriginBranchMissing) Error() string {
	return fmt.Sprintf("origin holds no branch %q to make the pair over; push the branch to origin or name one origin holds, then run the command again", e.Branch)
}

// ErrSourceDirty reports that the source worktree has tracked uncommitted changes.
type ErrSourceDirty struct {
	// Paths are the tracked uncommitted paths of the source worktree, relative to it.
	Paths []string
}

// Error implements the error interface, listing the dirty paths.
func (e *ErrSourceDirty) Error() string {
	return "source worktree has uncommitted changes: " + strings.Join(e.Paths, ", ")
}

// SourceDirtyPaths returns the tracked uncommitted paths of the source worktree l names, relative to it.
// Untracked files never count.
func SourceDirtyPaths(l *lymcwd.Location) ([]string, error) {
	return sourceDirtyPaths(newSnapshotReader(l.HubPath, nil), l)
}

func sourceDirtyPaths(reader *snapshotReader, l *lymcwd.Location) ([]string, error) {
	absolute, err := trackedDirtyPaths(reader.repo(l.WorktreePath()), l.WorktreePath())
	if err != nil {
		return nil, err
	}
	relative := make([]string, 0, len(absolute))
	for _, path := range absolute {
		rel, err := filepath.Rel(l.WorktreePath(), path)
		if err != nil {
			return nil, fmt.Errorf("make %s relative to %s: %w", path, l.WorktreePath(), err)
		}
		relative = append(relative, rel)
	}
	return relative, nil
}

// Add creates a paired warp and weft git worktree for the given slug.
// It rolls back all changes on any failure and pushes neither branch.
// Add takes the slug's teardown lock exclusively until it returns, rollback included.
// When the topology's teardown wait runs out, it returns an error wrapping ErrPairPushRunning before any mutation.
// The origin probes run in the background, and every return waits for them.
// A probe that fails in transit is retried, and only its last failure fails the Add.
// A newly forked weft branch does not inherit the parent's shed run records.
// A live pair is adopted rather than forked.
// Add drops the remote-tracking ref and upstream setting of each branch the probes read as absent on origin,
// so a reconcile before the pair's first push cannot read it as gone; a rollback does not restore them.
// A task worktree path that already exists is refused.
// The exception is a directory that only git-ignored files fill: Add deletes it once its pre-flight refusals have passed.
// Under opts.AdoptOnly a weft branch or task branch that is not live is refused before any mutation.
// A records worktree that is registered, not prunable, and on the weft branch is reused and left in place by a rollback.
// Under opts.Anchor naming another directory, the forked weft's content and marker move there in one commit.
// That commit is made under a move record.
func (t *Topology) Add(l *lymcwd.Location, slug string, opts AddOptions) (res fabriclayout.AddResult, err error) {
	rec := NewMutations(l.HubPath)
	defer func() { res.Mutations = rec.Snapshot() }()

	snapshot, err := t.runAdd(rec, l, slug, opts)
	if err != nil {
		return fabriclayout.AddResult{}, err
	}
	return fabriccore.AddVerdict(snapshot).Result, nil
}

// runAdd runs the add of slug and returns the snapshot the flow ended on, recording its mutations in rec.
// A failed add returns the error of the first step that failed, whatever the rollback after it met.
func (t *Topology) runAdd(rec *Mutations, l *lymcwd.Location, slug string, opts AddOptions) (fabriccore.Snapshot, error) {
	if err := validateWorktreeSlug(slug, t.cfg.Dirs()); err != nil {
		return fabriccore.Snapshot{}, err
	}
	// Refused ahead of the teardown lock, whose file the lock creates and records.
	if err := refuseUnsuppliedSeams(fabriccore.SeamRunRecordPaths); err != nil {
		return fabriccore.Snapshot{}, err
	}
	releaseTeardown, err := t.lockPairTeardown(rec, l, slug, false, "re-run the command that made the pair")
	if err != nil {
		return fabriccore.Snapshot{}, err
	}
	defer releaseTeardown()

	read := &addRead{t: t, l: l, opts: opts, facts: fabriccore.AddFacts{
		Slug:           slug,
		AdoptOnly:      opts.AdoptOnly,
		AdoptLocal:     opts.AdoptLocal,
		Parent:         opts.Parent,
		Anchor:         opts.Anchor,
		Beam:           opts.Beam,
		SkipGit:        opts.SkipGit,
		SkipPush:       opts.SkipPush,
		FromOrigin:     opts.OriginBranch != "",
		RunsRootRel:    installedRunRecordPaths.Load().RunsRootRel(),
		ActingWorktree: l.WorktreeName,
		CodePath:       WorktreePath(l, slug),
		RecordsPath:    RecordsWorktreePath(l, slug),
		Read:           map[fabriccore.Field]bool{},
	}}
	// No git call a probe started outlives the add.
	defer read.probes.Wait()

	lockPhase := func(phase fabriccore.Phase) (func(), error) {
		if phase == fabriccore.PhaseUnderLock && opts.Hold != nil {
			return opts.Hold()
		}
		return func() {}, nil
	}
	reader := read.reader()
	env := newRunEnv(t, l, rec, reader)
	env.readOrigin = opts.RetryOriginReadInTransit
	start := fabriccore.AddRule(fabriccore.Snapshot{Add: read.facts})
	snapshot, err := runRule(fabriccore.AddRule, start, reader, lockPhase, env, nil)
	if err != nil {
		return snapshot, err
	}
	return snapshot, addError(snapshot)
}

// addRead reads what the add flow asks for.
type addRead struct {
	t    *Topology
	l    *lymcwd.Location
	opts AddOptions
	// facts are copied into the snapshot after every read and action list.
	facts fabriccore.AddFacts

	probes       sync.WaitGroup
	probeCode    bool
	weftProbe    weftLeftover
	weftProbeErr error
	codeTip      string
	codeTipErr   error
}

// addError maps how the add ended to the error it returns, nil for a pair that was made.
func addError(snapshot fabriccore.Snapshot) error {
	outcome := fabriccore.AddVerdict(snapshot)
	facts := snapshot.Add
	switch outcome.Stop {
	case fabriccore.AddRefusalBranchExists:
		return &ErrBranchExists{Branch: facts.CodeBranch}
	case fabriccore.AddRefusalSourceDirty:
		return &ErrSourceDirty{Paths: facts.SourceDirty}
	case fabriccore.AddRefusalTaskPathTaken:
		return &ErrTaskPathTaken{Path: facts.CodePath}
	case fabriccore.AddRefusalRecordsWorktreeNotPair:
		return &ErrRecordsWorktreeNotPair{Path: facts.RecordsPath}
	case fabriccore.AddRefusalAdoptCheckedOut:
		return &ErrAdoptLocalCheckedOut{Branch: facts.Held.Branch, Path: facts.Held.Path, Records: facts.Held.Records, slug: facts.Slug}
	case fabriccore.AddRefusalRecordsNotLive:
		return &ErrNotLive{Branch: facts.RecordsBranch, Records: true}
	case fabriccore.AddRefusalTaskNotLive:
		return &ErrNotLive{Branch: facts.CodeBranch}
	case fabriccore.AddRefusalOriginBranchMissing:
		return &ErrOriginBranchMissing{Branch: facts.CodeBranch}
	}
	if outcome.Text != "" {
		return errors.New(outcome.Text)
	}
	if outcome.Failed {
		if facts.OriginRecordErr != nil {
			return fmt.Errorf("read adopted origin record: %w", facts.OriginRecordErr)
		}
		failed, _ := fabriccore.FirstFailure(snapshot)
		return failed.Err
	}
	return outcome.Err
}

// reader returns the reader of the add's fields; each read keeps its error in the facts.
func (s *addRead) reader() *snapshotReader {
	reader := newSnapshotReader(s.l.HubPath, nil)
	reads := map[fabriccore.Field]func(){
		fabriccore.FieldAddBranches: func() { s.facts.BranchesErr = s.readBranches(reader) },
		fabriccore.FieldAddSource:   func() { s.facts.SourceErr = s.readSource(reader) },
		fabriccore.FieldAddTarget:   func() { s.readTarget(reader) },
		fabriccore.FieldAddStores:   func() { s.facts.StoresErr = s.readStores(reader) },
		fabriccore.FieldAddHead:     func() { s.facts.HeadErr = s.readHead(reader) },
		fabriccore.FieldAddProbes:   func() { s.readProbes(reader) },
		fabriccore.FieldAddOriginRecord: func() {
			s.facts.OriginRecord, s.facts.OriginFound, s.facts.OriginRecordErr = ReadOriginFor(s.l, s.facts.Slug)
		},
	}
	for field, read := range reads {
		reader.field(field, func(*fabriccore.Snapshot) error {
			read()
			s.facts.Read[field] = true
			return nil
		})
	}
	reader.publishing(func(snapshot *fabriccore.Snapshot) { snapshot.Add = s.facts })
	return reader
}

// readBranches names the pair's branches, reads through reader whether they exist and starts the origin probes.
func (s *addRead) readBranches(reader *snapshotReader) error {
	l, slug, opts := s.l, s.facts.Slug, s.opts
	codeBranch := s.t.cfg.BranchPrefix + slug
	if opts.OriginBranch != "" {
		codeBranch = opts.OriginBranch
	}
	if opts.AdoptOnly && opts.OriginBranch == "" {
		// A re-made pair keeps the branch it was made under, which another machine's prefix may have named.
		adopted, err := s.t.PairTaskBranchOrOrigin(l, slug)
		if err != nil {
			return fmt.Errorf("read the warp branch of pair %q: %w", slug, err)
		}
		codeBranch = adopted
	}
	weftBranch := fabriclayout.RecordsBranchName(codeBranch)

	codeExists, err := reader.branchExists(l.WorktreePath(), codeBranch)
	if err != nil {
		return fmt.Errorf("check whether warp branch %q exists: %w", codeBranch, err)
	}
	weftExists := weftBranchExists(reader, l, weftBranch)
	s.facts.CodeBranch, s.facts.RecordsBranch = codeBranch, weftBranch
	s.facts.CodeBranchExists, s.facts.RecordsBranchExists = codeExists, weftExists

	// Both probes run beside each other and beside the hold's wait and the pre-flight reads.
	// Their answers are read only once the pre-flight refusals have passed, so a refusal outranks a probe's error.
	// An adopted local warp branch is the pair's own, so origin's copy is not consulted.
	// The exception is AdoptOnly, whose probe only learns whether origin holds the branch.
	s.probeCode = opts.probesOrigins() && (!codeExists || opts.AdoptOnly)
	if s.probeCode {
		code := reader.repo(l.WorktreePath())
		s.probes.Add(1)
		go func() {
			defer s.probes.Done()
			s.codeTipErr = opts.RetryOriginReadInTransit("warp", func() error {
				var err error
				s.codeTip, err = remoteHeadTip(code, l.WorktreePath(), codeBranch)
				return err
			})
		}()
	}
	if opts.OriginBranch != "" {
		// Reading the branch as absent on origin also drops a tracking ref a fetch of the author's records left.
		s.weftProbe = weftLeftover{live: weftExists, originAbsent: true}
		return nil
	}
	// The add's reader is not safe for concurrent use, so the weft probe reads through its own.
	weftProbeReader := newSnapshotReader(l.HubPath, nil)
	s.probes.Add(1)
	go func() {
		defer s.probes.Done()
		s.weftProbeErr = opts.RetryOriginReadInTransit("weft", func() error {
			var err error
			s.weftProbe, err = weftLiveness(weftProbeReader, l, slug, weftBranch, weftExists, opts)
			return err
		})
	}()
	return nil
}

// readSource reads the fork point and the anchor the new pair takes.
// A named parent replaces the acting worktree as the fork point, and a dirty parent is logged, not refused.
// An adopt-only add forks nothing, so it checks no source dirt, resolves no parent and checks no fork point.
func (s *addRead) readSource(reader *snapshotReader) error {
	l, opts := s.l, s.opts
	fork := l
	if !opts.AdoptOnly && opts.Parent != "" {
		parent, err := resolveAddParent(l, s.t.cfg, opts.Parent)
		if err != nil {
			return err
		}
		dirty, err := sourceDirtyPaths(reader, parent.location)
		if err != nil {
			return fmt.Errorf("read the status of parent %q: %w", opts.Parent, err)
		}
		if len(dirty) > 0 {
			logger.Info("fabricengine: forking from a parent with uncommitted changes, which the new pair does not carry", "verb", "add", "slug", s.facts.Slug, "parent", opts.Parent, "dirty", dirty)
		}
		fork = parent.location
		s.facts.ParentBranch, s.facts.ParentRecordsBranch, s.facts.ParentHeadSHA = parent.branch, parent.recordsBranch, parent.headSHA
	} else if !opts.AdoptOnly {
		dirty, err := sourceDirtyPaths(reader, l)
		if err != nil {
			return fmt.Errorf("read warp worktree status: %w", err)
		}
		if len(dirty) > 0 {
			s.facts.SourceDirty = dirty
			return nil
		}
	}

	if !opts.AdoptOnly {
		forkWeft := RecordsWorktreePath(fork, fork.WorktreeName)
		if err := refuseEmptyOwnMarker(reader.repo(forkWeft), forkWeft); err != nil {
			return err
		}
		moveStop, err := moveRecordStop(forkWeft)
		if err != nil {
			return err
		}
		if moveStop != nil {
			return fmt.Errorf("%w: %s", moveStop, moveStop.WayForward)
		}
	}
	anchorTo, err := newPairAnchor(reader, fork, opts.Anchor)
	if err != nil {
		return err
	}
	s.facts.AnchorTo = anchorTo
	return nil
}

// readTarget reads what stands at the task worktree path and whether it is only git-ignored output.
func (s *addRead) readTarget(reader *snapshotReader) {
	if _, err := os.Stat(s.facts.CodePath); !os.IsNotExist(err) {
		s.facts.TargetStands = true
		s.facts.TargetDeletable = ignoredTaskPathDeletable(reader, s.l, s.facts.CodePath)
	}
}

// readStores reads the code remotes, the records repository, the records worktree path and a held branch.
// It makes each read only once the one before it raises no stop.
func (s *addRead) readStores(reader *snapshotReader) error {
	l, opts := s.l, s.opts
	remotes, err := reader.repo(l.WorktreePath()).RemoteNames()
	if err != nil {
		return fmt.Errorf("list warp remotes: %w", err)
	}
	if s.facts.HasRemote = len(remotes) > 0; !s.facts.HasRemote {
		return nil
	}

	if s.facts.RecordsRepo = weftRepoExists(reader, l); !s.facts.RecordsRepo {
		s.facts.RecordsRoot, err = RecordsRepoRoot(l)
		if err != nil {
			return fmt.Errorf("resolve weft repo root: %w", err)
		}
		return nil
	}

	weftPath := s.facts.RecordsPath
	if _, statErr := os.Stat(weftPath); !os.IsNotExist(statErr) {
		s.facts.RecordsPathStands = true
		if opts.AdoptOnly {
			recordsRoot, err := RecordsRepoRoot(l)
			if err != nil {
				return fmt.Errorf("resolve weft repo root: %w", err)
			}
			s.facts.RecordsReused, err = reusableRecordsWorktree(recordsRoot, weftPath, s.facts.RecordsBranch)
			if err != nil {
				return err
			}
		}
		if !s.facts.RecordsReused {
			return nil
		}
	}

	// An adopt-only add also guards a records branch another records worktree holds when the task branch comes from origin.
	if opts.AdoptLocal && (s.facts.CodeBranchExists || (opts.AdoptOnly && s.facts.RecordsBranchExists)) {
		reused := ""
		if s.facts.RecordsReused {
			reused = weftPath
		}
		var err error
		s.facts.Held, err = findAdoptLocalCheckedOut(l, s.facts.CodeBranch, s.facts.RecordsBranch, s.facts.RecordsBranchExists, reused)
		return err
	}
	return nil
}

// readHead reads the acting worktree's HEAD, unless a parent was named or nothing is forked,
// and the default branch when a code branch is adopted.
// A detached HEAD and an unborn branch are refusals, not read errors.
func (s *addRead) readHead(reader *snapshotReader) error {
	opts := s.opts
	if opts.Parent == "" && !opts.AdoptOnly {
		branch, detached, err := reader.headRef(s.l.WorktreePath())
		if err != nil {
			return fmt.Errorf("read warp HEAD: %w", err)
		}
		_, shaErr := reader.headCommit(s.l.WorktreePath())
		s.facts.HeadBranch = branch
		if s.facts.HeadDetachedUnborn = detached || errors.Is(shaErr, gitrepo.ErrNoCommits); s.facts.HeadDetachedUnborn {
			return nil
		}
	}
	if opts.AdoptLocal && s.facts.CodeBranchExists && !opts.AdoptOnly {
		defaultBranch, err := warpDefaultBranch(reader.repo(s.l.WorktreePath()), opts)
		if err != nil {
			return err
		}
		s.facts.DefaultBranch = defaultBranch
	}
	return nil
}

// readProbes waits for the origin probes and judges the code branch's origin tip.
func (s *addRead) readProbes(reader *snapshotReader) {
	s.probes.Wait()
	if s.facts.RecordsProbeErr = s.weftProbeErr; s.weftProbeErr != nil {
		return
	}
	weft := s.weftProbe
	s.facts.RecordsLive, s.facts.RecordsFastForwardTo = weft.live, weft.fastForwardTo
	s.facts.RecordsLeftoverTip, s.facts.RecordsLeftoverTag, s.facts.RecordsAbsentOnOrigin = weft.tip, weft.tag, weft.originAbsent
	if (s.opts.AdoptOnly && !weft.live) || !s.probeCode {
		return
	}
	if s.facts.CodeProbeErr = s.codeTipErr; s.codeTipErr != nil {
		return
	}
	adoptTip, onOrigin, err := judgeWarpLeftover(reader.repo(s.l.WorktreePath()), s.facts.Slug, s.facts.CodeBranch, s.codeTip, weft.live, s.facts.FromOrigin)
	if err != nil {
		s.facts.JudgeErr = err
		return
	}
	s.facts.CodeAdoptTip, s.facts.CodeAbsentOnOrigin = adoptTip, !onOrigin
}

// runStoreGCOff switches both stores' automatic gc off; a failure is logged and fails nothing.
func runStoreGCOff(env *runEnv, _ fabriccore.Action) (fabriccore.Produced, error) {
	if err := disableStoreAutoGC(env.location); err != nil {
		logger.Warn("fabricengine: disabling store auto gc failed (non-fatal)", "hub", env.location.HubPath, "error", err)
	}
	return fabriccore.Produced{}, nil
}

// runTrackingDrop drops the remote-tracking ref and upstream setting of the branch Ref in its store's repository.
func runTrackingDrop(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	dir, err := env.storeDir(action.Store)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	if err := env.reader.repo(dir).DropRemoteTracking(originRemoteName, action.Ref); err != nil {
		return fabriccore.Produced{}, fmt.Errorf("drop the stale remote-tracking ref of %s branch %q: %w", sideName(action.Store), action.Ref, err)
	}
	return fabriccore.Produced{}, nil
}

// runBranchFetch fetches the branch Ref from origin into its remote-tracking ref in its store's repository.
func runBranchFetch(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	dir, err := env.storeDir(action.Store)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	side := sideName(action.Store)
	repo := env.reader.repo(dir)
	err = env.originRead()(side, func() error {
		_, err := repo.FetchWithArgs("--no-tags", originRemoteName, "refs/heads/"+action.Ref+":refs/remotes/"+originRemoteName+"/"+action.Ref)
		return err
	})
	if err != nil {
		return fabriccore.Produced{}, fmt.Errorf("fetch %s branch %q from %q: %w", side, action.Ref, originRemoteName, err)
	}
	return fabriccore.Produced{}, nil
}

// runRecordsFastForward advances the local records branch Ref, behind origin, to origin's tip SHA.
// A branch that moved since the pre-flight is never rewound, since git refuses a non-fast-forward fetch.
// A branch checked out in the records worktree at a set Path is fetched by SHA and merged inside that worktree.
func runRecordsFastForward(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	root, err := env.storeDir(fabriccore.StoreRecords)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	records := env.reader.repo(root)
	fetch := func(refspec string) error {
		return env.originRead()("weft", func() error {
			_, err := records.FetchWithArgs("--no-tags", originRemoteName, refspec)
			return err
		})
	}
	if action.Path != "" {
		if err = fetch(action.SHA); err == nil {
			err = env.reader.repo(action.Path).MergeFFOnly(action.SHA)
		}
	} else if ns, nsErr := originNamespaceAt(env.reader.repo(root), root); nsErr != nil {
		err = nsErr
	} else {
		err = fetch(ns.Branch(action.Ref) + ":refs/heads/" + action.Ref)
	}
	if err != nil {
		return fabriccore.Produced{}, fmt.Errorf("fast-forward weft branch %q to its tip on %q failed: %w", action.Ref, originRemoteName, err)
	}
	env.rec.Append(fabriclayout.KindRepoAdvanced, root, action.Ref+" "+action.SHA)
	return fabriccore.Produced{}, nil
}

// runAnchorRecord gives the adopted records branch Ref the anchor its tree implies when it records none.
// The branch is checked out at Path for the pair Slug.
// It produces the anchor the branch then records.
func runAnchorRecord(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	names, err := RepoWiredNames(env.location)
	if err != nil {
		return fabriccore.Produced{}, fmt.Errorf("adopt weft worktree for branch %q failed: load fabric config: %w", action.Ref, err)
	}
	own, err := recordAdoptedWeftAnchor(env.rec, env.reader.repo(action.Path), env.location.HubPath, action.Slug, action.Path, names)
	if err != nil {
		return fabriccore.Produced{}, fmt.Errorf("adopt weft worktree for branch %q failed: record its anchor: %w", action.Ref, err)
	}
	return fabriccore.Produced{Anchor: own.AnchorRel}, nil
}

// runRecordsFork forks the records branch Ref of the new pair Slug from the start point Refspec, at the pair's layout.
// The run-records root Paths[0] is never checked out.
// It produces whether the start point tracks run records.
func runRecordsFork(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	at, err := env.pairAt(action)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	tracked, err := createWeftWorktreeDroppingRuns(env.rec, env.reader, at, action.Slug, action.Ref, action.Refspec, action.Paths[0])
	return fabriccore.Produced{Tracked: tracked}, err
}

// runAnchorMove moves the forked records content of the new pair Slug from the anchor of Fork to the anchor Paths[0].
// A second path is the run-records root, which the fork point tracks, and whose deletion the move commits.
func runAnchorMove(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	fork, err := env.pairAt(action)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	to, runsRoot, tracked := action.Paths[0], "", len(action.Paths) > 1
	if tracked {
		runsRoot = action.Paths[1]
	}
	if err := moveForkedWeftToAnchor(env.rec, env.reader, fork, action.Slug, to, runsRoot, tracked); err != nil {
		return fabriccore.Produced{}, fmt.Errorf("move the weft of %q to the anchor %s: %w", action.Slug, to, err)
	}
	return fabriccore.Produced{}, nil
}

// runOriginRecordWrite writes the origin record OriginRecord of the pair Slug.
func runOriginRecordWrite(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if err := writeOrigin(env.rec, env.reader, env.location, action.Slug, *action.OriginRecord); err != nil {
		return fabriccore.Produced{}, fmt.Errorf("record parent branch: %w", err)
	}
	return fabriccore.Produced{}, nil
}

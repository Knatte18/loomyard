// add.go implements Add, which creates a paired warp and weft worktree and wires its junctions.
// The core's add flow decides what is read and run.
// This file reads it and holds the runners of the kinds only an add lists.
// A failure after the first worktree is made rolls the whole pair back, best-effort, and never touches origin.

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
// Setting SkipGit or SkipPush skips the origin probes and the archived-leftover replacement.
// A pair is then live only by a local weft branch.
// Tests set these fields directly, not through environment variables, which keeps them safe under t.Parallel().
type AddOptions struct {
	// SkipGit skips all git operations of the records helpers if true.
	SkipGit bool
	// SkipPush skips push operations if true.
	SkipPush bool
	// BackoffSleep sleeps for one delay of the backoff that a push or an origin read waits out.
	// A push waits it out before it records a branch gone from origin or an unreachable origin;
	// a retried origin read waits it out before it runs again after a failure in transit.
	// Nil sleeps for the delay.
	BackoffSleep func(time.Duration)
	// Parent is the slug of the hub pair the new pair forks from, its last commit and its records branch.
	// Empty forks from the acting worktree's HEAD and refuses its tracked dirt.
	Parent string
	// Beam writes the beam mark into the new pair's origin record.
	Beam bool
	// AdoptLocal makes the pair over a local warp branch that already exists, instead of refusing with ErrBranchExists.
	// The adopted branch is checked out into the new worktree and is never deleted by a rollback.
	// The `--adopt-local` flag sets it, and so does a resume of a pair, together with AdoptOnly, to re-make a live pair.
	// An unattended run never adopts a stale branch left under a reused slug.
	AdoptLocal bool
	// AdoptOnly makes Add re-make a live pair and never fork one.
	// It is set only together with AdoptLocal.
	AdoptOnly bool
	// OriginBranch names a branch origin holds that the pair is made over, in place of the slug's own branch.
	// The pair's code branch is then a local branch tracking origin's at its tip.
	// Nothing is forked for it, whatever that tip's relation to the acting worktree's HEAD.
	// Origin not holding the branch is refused with *ErrOriginBranchMissing, and so is an add that skips origin.
	// A local branch of that name is refused with ErrBranchExists.
	OriginBranch string
	// Anchor is the directory of the warp checkout the new pair takes as its anchor, relative to the warp root.
	// Empty, or equal to the fork point's anchor, keeps the fork point's own.
	// It is set only by a command naming the flag, and a pair over an existing weft branch refuses it.
	Anchor string
	// Hold, when set, takes a lock the caller serializes the hub's worktree writes under and returns its release.
	// Add takes it once its origin probes have started and before it reads the fork point,
	// and it releases it when Add returns.
	// The hold therefore covers only the probe time left when Add waits for the probes under it.
	// An error from Hold is returned as is, before any mutation.
	// Add calls Hold while it holds the pair's teardown lock.
	// If Hold waits on a lock whose holder waits for this pair's teardown lock, both stall until the wait runs out.
	// Calling Hold under that lock is safe only because a pair is never created and removed at once.
	Hold func() (release func(), err error)
}

// probesOrigins reports whether an add under these options consults origin: neither SkipGit nor SkipPush is set.
func (o AddOptions) probesOrigins() bool {
	return !o.SkipGit && !o.SkipPush
}

// originReadBackoffDelays are the delays an origin read waits out before each re-run after a failure in transit.
var originReadBackoffDelays = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}

// RetryOriginReadInTransit runs read, and while it fails in transit runs it again after each delay of a short backoff.
// A dropped connection to origin is often gone seconds later, so one such failure is no answer about a pair.
// read must be safe to run again, as a lookup or a fetch is.
// It returns the first error that is no transport failure, nil included.
// Once the delays are spent, it returns the last transport failure.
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
// The message's remedy is wrong for a caller on the hub's prime, where `lym fabric checkout` switches prime itself.
// Removing a pair leaves its warp branch behind, since the branch may carry unmerged work.
// So re-adding a removed slug reaches this refusal.
// The message names the way forward rather than a bare "already exists".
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
// It is a typed error so a caller that checks the same condition before an add can read the paths it would refuse on.
type ErrSourceDirty struct {
	// Paths are the tracked uncommitted paths of the source worktree, relative to it.
	Paths []string
}

// Error implements the error interface, listing the dirty paths.
func (e *ErrSourceDirty) Error() string {
	return "source worktree has uncommitted changes: " + strings.Join(e.Paths, ", ")
}

// SourceDirtyPaths returns the tracked uncommitted paths of the source worktree l names, relative to it.
// Untracked files never count, so an empty result means the source has no tracked changes.
func SourceDirtyPaths(l *lymcwd.Location) ([]string, error) {
	return sourceDirtyPaths(newSnapshotReader(l.HubPath, nil), l)
}

// sourceDirtyPaths returns the tracked uncommitted paths of the source worktree l names, relative to it.
// Untracked files never count.
// The worktree is read through reader.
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
// It validates the slug, creates both worktrees and wires junctions.
// It records and commits the pair's parent-branch and parent-worktree provenance (the acting worktree's name).
// It rolls back all changes on any failure.
// It pushes neither branch; both stay committed locally for the caller to push.
// A process that has not supplied the run-records paths is refused before anything.
// Once the slug is validated, Add takes the slug's teardown lock exclusively, before any origin probe or mutation.
// It holds the lock until it returns, rollback included, and it waits at most the topology's teardown wait.
// When the wait runs out, it returns an error wrapping ErrPairPushRunning, before any mutation.
// That error names re-running the command that made the pair.
// The caller's push of the new pair runs after Add has released the lock, and it takes the lock shared.
// The origin probes start in the background, and every return waits for them, a refusal before them included.
// A probe that fails in transit runs again after each delay of a short backoff.
// So do the fetches of an adopted warp branch and of a live weft branch, and the lookup of a weft branch only on origin.
// Only the last failure of each fails the Add.
// The lookup of the pair's branch name under opts.AdoptOnly runs once.
// So does the lookup of the warp's default branch under opts.AdoptLocal.
// A newly forked weft branch does not inherit the parent's shed run records.
// The fork is no-checkout, so the run-records root never reaches the new worktree's disk,
// and the pair's first weft commit, the origin record's, also records the root's deletion.
// An adopted, already-existing weft branch keeps its own run records.
// A pair is live when its weft branch exists locally, or on origin with no `archive/<slug>/*` tag covering its tip.
// Tags are consulted only when there is no local branch.
// A live pair is adopted rather than forked.
// The weft branch comes from the local copy, which is fast-forwarded to origin's tip when it is behind.
// Without a local copy, it comes from origin as a local tracking branch.
// The warp branch comes from origin when it is there, whatever its relation to HEAD.
// A weft worktree that already carries the origin record keeps it,
// so a task moved between machines keeps its recorded parent.
// Under SkipGit or SkipPush no origin is consulted:
// the pair is live only by a local weft branch, and the warp branch forks from HEAD.
// Add sets gc.auto=0 and maintenance.auto=false in both hub stores.
// It does so once its pre-flight refusals have passed and before its first mutation.
// A failure there is logged and never fails the Add.
// Add then drops the remote-tracking ref and the upstream setting of each branch the probes read as absent on origin.
// Such a branch is a removed pair's weft or warp branch deleted there.
// The drop keeps a reconcile before the new pair's first push from reading the branch as gone.
// A drop that fails fails the Add before any worktree is made, and the error names the branch.
// The dropped ref names a branch origin does not hold, so no origin head is lost.
// A rollback restores neither the ref nor the setting.
// An existing local warp branch is refused with ErrBranchExists, unless opts.AdoptLocal adopts it.
// With opts.AdoptLocal, Add refuses before any mutation a warp branch checked out in another worktree.
// It also refuses a records branch checked out in another records worktree.
// Both refusals are *ErrAdoptLocalCheckedOut, which names the worktree and the way forward.
// A records worktree directory that is not a registered worktree is refused with *ErrRecordsWorktreeNotPair.
// A task worktree path that already exists is refused with *ErrTaskPathTaken.
// One exception: a directory that no worktree registers, holds no `.git` entry and holds only files git ignores.
// Add deletes such a directory, the output a build left at a removed pair's path, and goes on.
// It deletes it only once its pre-flight refusals have passed, so a refused Add leaves the directory.
// A delete that fails returns an error wrapping ErrStrayPathKept and leaves the path on disk.
// With opts.OriginBranch, the code branch is that origin branch, fetched and tracked at its tip;
// the records branch is paired with it and forked from the acting worktree's as for any other pair.
// With opts.AdoptOnly, Add re-makes a live pair and forks nothing.
// It takes the pair's warp branch from the pair itself, so a pair made under another machine's prefix keeps its name;
// a pair nothing names gets the current prefix's name.
// A weft branch that is not live is refused with *ErrNotLive (Records true).
// A task branch that is neither local nor on origin is refused with *ErrNotLive too.
// Both match ErrPairNotLive, and both are refused before any mutation.
// An adopted weft with no origin record is written none.
// The adopted local task branch is never fetched or replaced from origin.
// A records branch checked out in another records worktree is refused even when the task branch comes from origin.
// A records worktree that is registered, not prunable, and on the weft branch is reused.
// Add then makes only the task worktree and wires the pair to it.
// For a behind weft branch, Add fast-forwards the branch inside the reused worktree.
// A rollback leaves the reused worktree and its branch in place.
// With opts.Parent naming a pair of the hub, the warp branch forks from that pair's last commit.
// The weft branch forks from that pair's records branch, and the origin record names the parent's branch and slug.
// Add does not check the tracked dirt of either worktree,
// and a parent that cannot be forked from is refused before any mutation.
// With opts.Anchor naming another directory, the forked weft's content and marker move there.
// They move in one commit under a move record.
// Add removes that record once the pair is wired at the anchor.
// A failure anywhere rolls the whole pair back, the record with it.
// An adopted weft branch that already has an origin record keeps its parent fields.
// With opts.Beam, the record gains the beam mark in an origin commit.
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
	// Validate the slug before any mutation.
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

	// probes counts the origin reads running in the background.
	probes       sync.WaitGroup
	probeCode    bool
	weftProbe    weftLeftover
	weftProbeErr error
	codeTip      string
	codeTipErr   error
}

// addError maps how the add ended to the error it returns, nil for a pair that was made.
// A failed add returns the error of the first action that failed, whatever the rollback after it met.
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

// reader returns the reader of the add's fields.
// Each read keeps its error in the facts, and the facts are copied into the snapshot after every read.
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
	if opts.AdoptOnly {
		// A re-made pair keeps the branch it was made under, which another machine's prefix may have named.
		adopted, err := s.t.PairTaskBranchOrOrigin(l, slug)
		if err != nil {
			return fmt.Errorf("read the warp branch of pair %q: %w", slug, err)
		}
		codeBranch = adopted
	}
	weftBranch := fabriclayout.RecordsBranchName(codeBranch)

	// A missing branch is not an error; a failed read is.
	codeExists, err := reader.branchExists(l.WorktreePath(), codeBranch)
	if err != nil {
		return fmt.Errorf("check whether warp branch %q exists: %w", codeBranch, err)
	}
	weftExists := weftBranchExists(reader, l, weftBranch)
	s.facts.CodeBranch, s.facts.RecordsBranch = codeBranch, weftBranch
	s.facts.CodeBranchExists, s.facts.RecordsBranchExists = codeExists, weftExists

	// Probe both origins before the first mutation to decide whether the pair is live.
	// A leftover that cannot be replaced is refused here, rather than at the caller's later push.
	// Both probes run beside each other and beside the hold's wait and the pre-flight reads,
	// so the add waits on one round of network, and the hold covers only what is left of it when the probes are waited for.
	// The answers are read only once the pre-flight refusals have passed,
	// so a refusal keeps its precedence over a probe's error.
	// A local warp branch being adopted is the pair's own, so origin's copy of it is not consulted.
	// AdoptOnly is the exception: its probe only learns whether origin holds the branch,
	// and the adopted branch is never fetched or replaced from origin.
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
	// The add's reader is not safe for concurrent use, so the weft probe, which runs beside it, reads through its own.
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
// A named parent replaces the acting worktree as the fork point, and the fork takes its last commit only.
// The acting worktree's tracked dirt is then not checked, and a dirty parent is logged, not refused.
// An adopt-only add forks nothing, so it checks no source dirt, resolves no parent and checks no fork point.
// Every worktree it reads is opened through reader.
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

	// The fork point supplies the anchor a forked pair takes, through the marker its weft branch inherits.
	// An empty marker there would leave the pair with no readable anchor, so it is refused before anything is created.
	if !opts.AdoptOnly {
		forkWeft := RecordsWorktreePath(fork, fork.WorktreeName)
		if err := refuseEmptyOwnMarker(reader.repo(forkWeft), forkWeft); err != nil {
			return err
		}
		// A weft whose anchor is mid-change has no settled content for the new pair to fork from.
		moveStop, err := moveRecordStop(forkWeft)
		if err != nil {
			return err
		}
		if moveStop != nil {
			return fmt.Errorf("%w: %s", moveStop, moveStop.WayForward)
		}
	}
	// A requested anchor other than the fork point's is judged against the fork point's warp checkout,
	// so a refusal leaves nothing created.
	anchorTo, err := newPairAnchor(reader, fork, opts.Anchor)
	if err != nil {
		return err
	}
	s.facts.AnchorTo = anchorTo
	return nil
}

// readTarget reads what stands at the task worktree path.
// A directory of only git-ignored output is judged here and deleted once the pre-flight refusals have passed.
// The acting worktree's repository is read through reader.
func (s *addRead) readTarget(reader *snapshotReader) {
	if _, err := os.Stat(s.facts.CodePath); !os.IsNotExist(err) {
		s.facts.TargetStands = true
		s.facts.TargetDeletable = ignoredTaskPathDeletable(reader, s.l, s.facts.CodePath)
	}
}

// readStores reads the code remotes, the records repository, the records worktree path and a held branch.
// It reads each only once the one before it raises no stop.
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
	// Otherwise the add would fail later with a plain worktree-add error.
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
// A detached HEAD and an unborn branch are both refusals, and neither is a read error.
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

// readProbes waits for the origin probes and judges the code branch's origin tip, reading the worktree through reader.
// The tip is judged only for an add that neither of the stops ahead of the judgement ends.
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
// A removed pair can leave such a ref behind for a branch that origin lacks.
// Kept, it would make a later reconcile read the new pair's unpushed branch as gone from origin.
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
// A local tracking branch is then created from that ref.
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
// git refuses a fetch into a branch that is not a fast-forward,
// so a branch that moved since the pre-flight is never rewound or overwritten.
// A branch the records worktree at a set Path has checked out cannot be fetched into,
// so its tip is fetched by SHA and merged inside that worktree.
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
// The branch is checked out at the action's Path for the pair Slug.
// It produces the anchor the branch then records, which every later step of the pair takes.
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
// The run-records root Paths[0] is never checked out, so the pair never inherits another run's seed or status.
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
// It runs before anything is wired or written there.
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

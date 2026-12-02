// taskbranchdiscard.go implements DiscardTaskBranch, which archives and deletes a task branch locally and on origin.
// It holds the reads and runners of both halves of the discard flow.
// It also holds deleteArchivedTaskBranch, which deletes the branch only under an archive tag covering each tip.
// Destruction itself stays in destroy.go's executors.

package fabricengine

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// DiscardTaskBranch archives and deletes slug's task branch locally and on the task repository's origin.
// It does so whether or not the pair's work is landed.
// The task branch is the one the pair stands on, read from the pair itself.
// With no local branch of the pair's names, the first name origin holds is taken,
// so a pair made before the branch prefix changed is discarded by its own branch.
// It tags the local tip archive/<slug>/<first 12 hex>, and deletes the local branch under that tag.
// It then hands the remote half to the holder of the slug's teardown lock, and returns without waiting on it.
// The remote half reads origin's tip and pushes the tags covering the tips.
// When one tip holds the other, it archives only the containing tip.
// It then deletes the branch on origin with a lease on the tip it read.
// A failure there is logged and mailed to the hub's orch with its way forward.
// rerun is the command that runs the discard again, such as `lym batten cancel <slug> --remove`;
// that way forward, the pending-teardown record and the refusal of a held lock name it.
// An empty rerun names that command by description.
// A failed local tag deletes nothing and wraps ErrArchiveFailed,
// and a refused gate is returned as an error naming the branch.
// ArchiveTags names the local tip's tag, or, when the remote half ran in process, the tags it pushed.
// Before its first tip read, it takes the slug's teardown lock exclusive, waiting at most the topology's teardown wait.
// The lock is held until the remote half ends.
// When the wait runs out, it returns an error wrapping ErrPairPushRunning.
// The error names re-running the discard, with nothing archived or deleted.
func (t *Topology) DiscardTaskBranch(l *lymcwd.Location, slug, rerun string) (res fabriclayout.DiscardResult, err error) {
	_, _, res, err = t.discardTaskBranch(l, slug, rerun)
	return res, err
}

// discardTaskBranch is DiscardTaskBranch, also returning the snapshot each half ended on.
// The half on origin's snapshot is empty when that half did not run in process.
func (t *Topology) discardTaskBranch(l *lymcwd.Location, slug, rerun string) (local, origin fabriccore.Snapshot, res fabriclayout.DiscardResult, err error) {
	rec := NewMutations(l.HubPath)
	defer func() { res.Mutations = rec.Snapshot() }()

	lockRerun := "re-run the command that discarded the task branch"
	if rerun != "" {
		lockRerun = "re-run `" + rerun + "`"
	}
	// The lock file is hub scratch and outlives the call, not a change to the pair,
	// so it goes to a record of its own, and a slug with no branch keeps a zero result.
	hold, err := t.holdTeardown(NewMutations(l.HubPath), rec, l, slug, false, lockRerun, true)
	if err != nil {
		return local, origin, fabriclayout.DiscardResult{}, err
	}
	var job *fabriccore.TeardownJob
	defer func() {
		if job == nil {
			hold.finish(nil)
		}
	}()

	steps := &discardSteps{
		topology: t,
		location: l,
		rec:      rec,
		facts:    fabriccore.DiscardFacts{Slug: slug, Rerun: rerun, Worktree: l.WorktreePath()},
	}
	local, verdict, err := steps.run(fabriccore.DiscardRule)
	if err != nil {
		return local, origin, fabriclayout.DiscardResult{}, err
	}
	res.LocalDeleted, res.ArchiveTags = verdict.LocalDeleted, verdict.ArchiveTags

	built := fabriccore.DiscardJob(local)
	job = &built
	out := hold.finish(job)
	if out.ran {
		res.ArchiveTags, res.OriginDeleted = out.discard.ArchiveTags, out.discard.OriginDeleted
		return local, out.discardSnapshot, res, out.err
	}
	return local, origin, res, nil
}

// discardSteps is one run of one half of the discard flow.
type discardSteps struct {
	// topology reads the pair's branch names, and is nil in the half on origin, which is handed its branch.
	topology *Topology
	location *lymcwd.Location
	rec      *Mutations
	sleep    func(time.Duration)
	facts    fabriccore.DiscardFacts
	// originInLocal is whether origin's tip is held by the local one, read together with whether origin holds the local tip.
	originInLocal bool
	// tag is the last archive tag made, which covers the tip a delete removes.
	tag  string
	last error
}

// run drives rule and returns the snapshot it ended on, what it did and the error that ended it.
func (s *discardSteps) run(rule fabriccore.Rule) (fabriccore.Snapshot, fabriccore.DiscardOutcome, error) {
	snapshot, err := runRule(rule, rule(fabriccore.Snapshot{}), s.reader(), nil, keepingLastError(&s.last, s.runners()), nil)
	verdict := fabriccore.DiscardVerdict(snapshot)
	if n := len(snapshot.Outcomes); err == nil && n > 0 && snapshot.Outcomes[n-1].Class != fabriccore.OutcomeDone {
		err = s.last
		if verdict.ArchiveFailed {
			err = fmt.Errorf("%w: %w", ErrArchiveFailed, err)
		}
	}
	return snapshot, verdict, err
}

// reader returns the reader of the discard's fields, which copies the facts into the snapshot after every read.
// The ancestry is a cursor, since its second ask answers the reverse direction of the first.
func (s *discardSteps) reader() *snapshotReader {
	reader := newSnapshotReader(s.location.HubPath, nil)
	facts := &s.facts
	reader.field(fabriccore.FieldDiscardBranch, func(*fabriccore.Snapshot) (err error) {
		if facts.Branch, err = s.topology.PairTaskBranch(s.location, facts.Slug); err != nil {
			return err
		}
		facts.LocalTip, err = reader.branchTip(s.location.WorktreePath(), facts.Branch)
		return err
	})
	reader.field(fabriccore.FieldDiscardOriginBranch, func(*fabriccore.Snapshot) (err error) {
		facts.OriginBranchRead = true
		facts.OriginBranch, err = s.topology.originTaskBranch(s.location, facts.Slug)
		return err
	})
	reader.field(fabriccore.FieldDiscardOrigin, func(*fabriccore.Snapshot) error { return s.readOrigin(reader) })
	reader.cursorField(fabriccore.FieldDiscardAncestry, func(*fabriccore.Snapshot) error { return s.readAncestry() })
	reader.publishing(func(snapshot *fabriccore.Snapshot) { snapshot.Discard = s.facts })
	return reader
}

// readOrigin reads origin's tip of the branch through reader and fetches it, in a store that has an origin.
func (s *discardSteps) readOrigin(reader *snapshotReader) error {
	repoDir, branch := s.location.WorktreePath(), s.facts.Branch
	repo := reader.repo(repoDir)
	if _, urlErr := repo.RemoteURL(originRemoteName); urlErr != nil {
		return nil
	}
	s.facts.HasOrigin = true
	tip, err := remoteHeadTip(repoDir, branch)
	if err != nil || tip == "" {
		return err
	}
	if _, err := repo.FetchWithArgs(originRemoteName, "refs/heads/"+branch); err != nil {
		return fmt.Errorf("fetch task branch %q from %q: %w", branch, originRemoteName, err)
	}
	s.facts.OriginTip = tip
	return nil
}

// readAncestry reads first whether origin's tip holds the local one, and on the next call the reverse.
// Both answers come from the first call's one comparison.
func (s *discardSteps) readAncestry() error {
	facts := &s.facts
	if facts.LocalInOriginRead {
		facts.OriginInLocalRead = true
		facts.OriginInLocal = s.originInLocal
		return nil
	}
	facts.LocalInOriginRead = true
	var err error
	facts.LocalInOrigin, s.originInLocal, err = ancestryBothWays(s.location.WorktreePath(), facts.LocalTip, facts.OriginTip)
	if err != nil {
		return fmt.Errorf("compare the local and origin tips of the task branch: %w", err)
	}
	return nil
}

// runners returns the runners of the discard's actions.
func (s *discardSteps) runners() map[fabriccore.ActionKind]actionRunner {
	repoDir := s.location.WorktreePath()
	return map[fabriccore.ActionKind]actionRunner{
		fabriccore.ActionTag: func(action fabriccore.Action) error {
			tag, err := createArchiveTag(repoDir, s.facts.Slug, action.SHA, "task")
			s.tag = tag
			return err
		},
		fabriccore.ActionTagPush: func(action fabriccore.Action) error {
			return pushArchiveTag(s.rec, repoDir, action.Ref, s.sleep)
		},
		fabriccore.ActionRefDelete: func(action fabriccore.Action) error {
			localTag, originTag := s.tag, ""
			if action.Origin {
				localTag, originTag = "", s.tag
			}
			_, _, err := deleteArchivedTaskBranch(s.rec, repoDir, action.Ref, localTag, originTag, action.Expect)
			return err
		},
	}
}

// deleteArchivedTaskBranch deletes warpBranch from origin under originTag, leased to leaseTip.
// It then deletes it from the repo at repoDir under localTag.
// An empty tag skips that side.
// A refused gate or a lost lease is returned as an error naming the branch,
// and a side not yet deleted is left in place.
func deleteArchivedTaskBranch(rec *Mutations, repoDir, warpBranch, localTag, originTag, leaseTip string) (localDeleted, originDeleted bool, err error) {
	if originTag != "" {
		originDeleted, err = deleteRemoteBranch(rec, remoteBranchRequest{
			what:      "delete archived task branch on origin",
			repoDir:   repoDir,
			remote:    originRemoteName,
			branch:    warpBranch,
			ownership: ownedPairWarpBranch(warpBranch, ""),
			dirtiness: dirtyArchivedOnRemote(originTag),
			leaseSHA:  leaseTip,
		})
		if err != nil {
			return false, false, fmt.Errorf("delete task branch %q on %q: %w", warpBranch, originRemoteName, err)
		}
	}
	if localTag != "" {
		err = deleteBranch(rec, branchRequest{
			what:      "delete archived task branch",
			repoDir:   repoDir,
			branch:    warpBranch,
			ownership: ownedPairWarpBranch(warpBranch, ""),
			dirtiness: dirtyArchivedTip(localTag),
		})
		if err != nil {
			return false, originDeleted, fmt.Errorf("delete local task branch %q: %w", warpBranch, err)
		}
		localDeleted = true
	}
	return localDeleted, originDeleted, nil
}

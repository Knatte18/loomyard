// taskbranchdiscard.go implements DiscardTaskBranch, which archives and deletes a task branch locally and on origin.
// It holds the reads of both halves of the discard flow.

package fabricengine

import (
	"cmp"
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// DiscardTaskBranch archives and deletes slug's task branch locally and on the task repository's origin.
// It does so whether or not the pair's work is landed.
// The task branch is the one the pair stands on.
// With no local branch of the pair's names, the first name origin holds is taken.
// A pair made before the branch prefix changed is therefore discarded by its own branch.
// It tags the local tip archive/<slug>/<first 12 hex> and deletes the local branch under that tag.
// The deletion on origin may still be running when it returns.
// A remote failure is logged and mailed to the hub's orch with its way forward.
// rerun is the command that runs the discard again, such as `lym batten cancel <slug> --remove`;
// an empty rerun names that command by description.
// ArchiveTags names the local tip's tag, or, when the deletion on origin ran before the return, the tags pushed to origin.
// It takes the slug's teardown lock exclusive and holds it until the deletion on origin ends.
// It waits at most the topology's teardown wait for that lock.
func (t *Topology) DiscardTaskBranch(l *lymcwd.Location, slug, rerun string) (res fabriclayout.DiscardResult, err error) {
	_, _, res, err = t.discardTaskBranch(l, slug, rerun)
	return res, err
}

// discardTaskBranch also returns the snapshot each half ended on;
// origin's is empty when that half did not run here.
func (t *Topology) discardTaskBranch(l *lymcwd.Location, slug, rerun string) (local, origin fabriccore.Snapshot, res fabriclayout.DiscardResult, err error) {
	rec := NewMutations(l.HubPath)
	defer func() { res.Mutations = rec.Snapshot() }()

	lockRerun := "re-run the command that discarded the task branch"
	if rerun != "" {
		lockRerun = "re-run `" + rerun + "`"
	}
	// The lock file is hub scratch, not a change to the pair, so it goes to a record of its own.
	hold, err := t.holdTeardown(NewMutations(l.HubPath), rec, l, slug, false, lockRerun, true)
	if err != nil {
		return local, origin, fabriclayout.DiscardResult{}, err
	}
	return t.discardUnderHold(rec, l, slug, "", rerun, hold)
}

// handedBranch is the name of a task branch a discard's caller already knows, empty when it knows none.
type handedBranch string

// discardUnderHold runs both halves of the discard of slug's task branch under hold, recording on rec.
// It discards handed when that has a local branch, and otherwise the task branch it finds for slug.
// When there is no local branch and it finds none on origin, it takes handed there.
// It finishes hold on every return: with the remote half's job once the local half ran, else with none.
func (t *Topology) discardUnderHold(rec *Mutations, l *lymcwd.Location, slug string, handed handedBranch, rerun string, hold teardownHold) (local, origin fabriccore.Snapshot, res fabriclayout.DiscardResult, err error) {
	var job *fabriccore.TeardownJob
	defer func() {
		if job == nil {
			hold.finish(nil)
		}
	}()

	read := &discardRead{
		topology: t,
		location: l,
		handed:   handed,
		facts:    fabriccore.DiscardFacts{Slug: slug, Rerun: rerun, Worktree: l.WorktreePath()},
	}
	local, verdict, err := read.run(rec, nil, fabriccore.DiscardRule)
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

// discardRead reads what one run of one half of the discard flow asks for.
type discardRead struct {
	// topology is nil in the half on origin, which is handed its branch.
	topology *Topology
	location *lymcwd.Location
	handed   handedBranch
	facts    fabriccore.DiscardFacts
	// originInLocal is whether origin's tip is held by the local one.
	originInLocal bool
}

// run drives rule, recording on rec;
// sleep is called between a tag push's attempts, nil sleeps for real.
// A failed archive wraps ErrArchiveFailed.
func (s *discardRead) run(rec *Mutations, sleep func(time.Duration), rule fabriccore.Rule) (fabriccore.Snapshot, fabriccore.DiscardOutcome, error) {
	reader := s.reader()
	env := newRunEnv(s.topology, s.location, rec, reader)
	env.sleep = sleep
	snapshot, err := runRule(rule, rule(fabriccore.Snapshot{}), reader, nil, env, nil)
	verdict := fabriccore.DiscardVerdict(snapshot)
	if n := len(snapshot.Outcomes); err == nil && n > 0 && snapshot.Outcomes[n-1].Class != fabriccore.OutcomeDone {
		last := snapshot.Outcomes[n-1]
		err = last.Err
		if last.Action.Kind == fabriccore.ActionRefDelete && last.Action.Origin {
			err = fmt.Errorf("delete task branch %q on %q: %w", last.Action.Ref, originRemoteName, err)
		}
		if verdict.ArchiveFailed && !errors.Is(err, ErrArchiveFailed) {
			err = fmt.Errorf("%w: %w", ErrArchiveFailed, err)
		}
	}
	return snapshot, verdict, err
}

// reader returns the reader of the discard's fields.
func (s *discardRead) reader() *snapshotReader {
	reader := newSnapshotReader(s.location.HubPath, nil)
	facts := &s.facts
	reader.field(fabriccore.FieldDiscardBranch, func(*fabriccore.Snapshot) (err error) {
		if s.handed != "" {
			facts.Branch = string(s.handed)
			facts.LocalTip, err = reader.branchTip(s.location.WorktreePath(), facts.Branch)
			if err != nil || facts.LocalTip != "" {
				return err
			}
		}
		if facts.Branch, err = s.topology.PairTaskBranch(s.location, facts.Slug); err != nil {
			return err
		}
		facts.LocalTip, err = reader.branchTip(s.location.WorktreePath(), facts.Branch)
		return err
	})
	reader.field(fabriccore.FieldDiscardOriginBranch, func(*fabriccore.Snapshot) (err error) {
		facts.OriginBranchRead = true
		facts.OriginBranch, err = s.topology.originTaskBranch(s.location, facts.Slug)
		facts.OriginBranch = cmp.Or(facts.OriginBranch, string(s.handed))
		return err
	})
	reader.field(fabriccore.FieldDiscardOrigin, func(*fabriccore.Snapshot) error { return s.readOrigin(reader) })
	reader.cursorField(fabriccore.FieldDiscardAncestry, func(*fabriccore.Snapshot) error { return s.readAncestry(reader) })
	reader.publishing(func(snapshot *fabriccore.Snapshot) { snapshot.Discard = s.facts })
	return reader
}

// readOrigin reads whether there is an origin, fetches the task branch's tip from it,
// and reads whether the local tip holds a publishable commit.
func (s *discardRead) readOrigin(reader *snapshotReader) error {
	repoDir, branch := s.location.WorktreePath(), s.facts.Branch
	repo := reader.repo(repoDir)
	if _, urlErr := repo.RemoteURL(originRemoteName); urlErr != nil {
		return nil
	}
	s.facts.HasOrigin = true
	tip, err := remoteHeadTip(repo, repoDir, branch)
	if err != nil {
		return err
	}
	if tip != "" {
		if _, err := repo.FetchWithArgs(originRemoteName, "refs/heads/"+branch); err != nil {
			return fmt.Errorf("fetch task branch %q from %q: %w", branch, originRemoteName, err)
		}
		s.facts.OriginTip = tip
	}
	if s.facts.LocalTip == "" {
		return nil
	}
	publishable, err := holdsPublishableCommit(repo, repoDir, s.facts.LocalTip)
	s.facts.LocalTipWithheld = !publishable
	return err
}

// readAncestry reads first whether origin's tip holds the local one, and on the next call the reverse.
// Both answers come from the first call's one comparison.
func (s *discardRead) readAncestry(reader *snapshotReader) error {
	facts := &s.facts
	if facts.LocalInOriginRead {
		facts.OriginInLocalRead = true
		facts.OriginInLocal = s.originInLocal
		return nil
	}
	facts.LocalInOriginRead = true
	var err error
	facts.LocalInOrigin, s.originInLocal, err = ancestryBothWays(reader.repo(s.location.WorktreePath()), facts.LocalTip, facts.OriginTip)
	if err != nil {
		return fmt.Errorf("compare the local and origin tips of the task branch: %w", err)
	}
	return nil
}

// originjudge.go reads what judging this machine's branches against origin needs, and runs the rule over it.

package fabricengine

import (
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// reconcileReader reads the fields of a reconcile's snapshot and keeps the targets it read.
type reconcileReader struct {
	l     *lymcwd.Location
	scope fabriclayout.ReconcileScope
	opts  ReconcileOptions
	// targets matches the snapshot's reconcile facts index for index.
	targets []fabriccore.OriginTarget
	reads   *snapshotReader
}

// reader returns the snapshot reader of the reconcile's fields.
// Only a transport failure of the read of origin is retried.
func (r *reconcileReader) reader() *snapshotReader {
	reader := newSnapshotReader(r.l.HubPath, nil)
	reader.network = r.opts.Context
	r.reads = reader
	reader.field(fabriccore.FieldReconcileTargets, func(snapshot *fabriccore.Snapshot) error {
		return r.readTargets(reader, &snapshot.Reconcile)
	})
	reader.field(fabriccore.FieldOriginRefs, r.readOriginHeads)
	reader.field(fabriccore.FieldMovedHeads, func(snapshot *fabriccore.Snapshot) error {
		return r.fetchMoved(&snapshot.Reconcile)
	})
	reader.field(fabriccore.FieldBranchFacts, func(snapshot *fabriccore.Snapshot) error {
		return r.readBranches(reader, &snapshot.Reconcile)
	})
	return reader
}

// readTargets fills facts with the reconcile's scope, retry settings and targets, and keeps the targets on r.
func (r *reconcileReader) readTargets(reader *snapshotReader, facts *fabriccore.ReconcileFacts) error {
	targets, pairs, warpDir, recordsDir, pairAbsent, err := originTargets(reader, r.l, r.scope)
	if err != nil {
		return err
	}
	r.targets = targets
	*facts = fabriccore.ReconcileFacts{
		Scope:         r.scope,
		Pairs:         pairs,
		CodeDir:       warpDir,
		RecordsDir:    recordsDir,
		PairAbsent:    pairAbsent,
		Attempts:      r.opts.attempts(),
		RetryInterval: r.opts.RetryInterval,
	}
	for _, target := range targets {
		facts.Targets = append(facts.Targets, fabriccore.BranchFacts{
			Repo:         target.Repo,
			Branch:       target.Branch,
			Worktree:     target.Worktree,
			CodeWorktree: target.CodeWorktree,
			Slug:         target.Slug,
			Prime:        target.Prime,
			Tracking:     target.Tracking,
		})
	}
	return nil
}

// readOriginHeads fills snapshot with the branch heads on origin for both repositories and for each target.
// The targets must have been read first.
func (r *reconcileReader) readOriginHeads(snapshot *fabriccore.Snapshot) error {
	codeDir, recordsDir := snapshot.Reconcile.CodeDir, snapshot.Reconcile.RecordsDir
	warpHeads, recordsHeads, err := lsRemoteOnce(r.reads.repo(codeDir), r.reads.repo(recordsDir), codeDir, recordsDir, r.opts)
	if gitexec.IsTransportFailure(err) {
		return &fieldReadError{Field: fabriccore.FieldOriginRefs, Err: err}
	}
	if err != nil {
		return err
	}
	snapshot.Stores = map[fabriccore.Store]fabriccore.StoreRefs{}
	for store, heads := range map[fabriccore.Store]map[string]string{fabriccore.StoreCode: warpHeads, fabriccore.StoreRecords: recordsHeads} {
		refs := fabriccore.Refs{}
		for branch, commit := range heads {
			refs["refs/heads/"+branch] = commit
		}
		snapshot.Stores[store] = fabriccore.StoreRefs{Origin: refs, OriginRead: true}
	}
	for i, target := range r.targets {
		heads := recordsHeads
		if target.Repo == fabriclayout.RepoCode {
			heads = warpHeads
		}
		snapshot.Reconcile.Targets[i].OriginHead = heads[target.Branch]
	}
	return nil
}

// fetchMoved fetches the heads origin moved past their tracking refs, in one fetch per repository.
func (r *reconcileReader) fetchMoved(facts *fabriccore.ReconcileFacts) error {
	moved := map[string]map[string]string{facts.CodeDir: {}, facts.RecordsDir: {}}
	for i, target := range r.targets {
		if head := facts.Targets[i].OriginHead; head != "" && head != target.Tracking {
			moved[target.RepoDir][target.Branch] = head
		}
	}
	for _, dir := range []string{facts.CodeDir, facts.RecordsDir} {
		if err := fetchMovedHeads(r.reads.repo(dir), dir, moved[dir], r.scope.JudgeOnly, r.opts); err != nil {
			return err
		}
	}
	facts.Fetched = true
	return nil
}

// readBranches fills each target in facts with what its branch is judged on, and marks facts as judged.
// The targets must have been read first.
func (r *reconcileReader) readBranches(reader *snapshotReader, facts *fabriccore.ReconcileFacts) error {
	for i, target := range r.targets {
		r.opts.verdictHook()
		if err := judgeBranch(reader, target.RepoDir, &facts.Targets[i]); err != nil {
			return err
		}
	}
	facts.Judged = true
	return nil
}

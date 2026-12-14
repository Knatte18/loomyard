// boltrealign.go realigns the board checkout onto an origin tip that does not descend from the tip it last held.
// That happens once origin's board history was squashed.
// It reads what the realign verdict needs.
// It holds the mover that the Bolt pull, the origin reconcile and the push retry share.

package fabricengine

import (
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// readBoltRealign reads what the realign verdict on the board checkout at boardDir needs.
// head is the checkout's tip and originTip origin's board tip.
// Every value of trackingRef's reflog is read, its push entries included,
// so a machine that pushed the squash still finds the tip it read before that push.
func readBoltRealign(repo *gitrepo.Repo, boardDir, trackingRef, head, originTip string) (fabriccore.RealignFacts, error) {
	reflog, err := repo.Reflog(trackingRef)
	if err != nil {
		return fabriccore.RealignFacts{}, fmt.Errorf("read the reflog of %s in %s: %w", trackingRef, boardDir, err)
	}
	values := make([]string, 0, len(reflog))
	for _, entry := range reflog {
		values = append(values, entry.Value)
	}
	reads := fabriccore.RealignReads{
		Ancestors: func(tip string) (map[string]bool, error) {
			shas, err := repo.AncestorSHAs(tip)
			if err != nil {
				return nil, err
			}
			held := make(map[string]bool, len(shas))
			for _, sha := range shas {
				held[sha] = true
			}
			return held, nil
		},
		IsAncestor:   repo.IsAncestor,
		Chain:        func(tip string) ([]fabriccore.ChainCommit, error) { return firstParentChain(repo, tip) },
		CommitsNotIn: repo.CommitsNotIn,
	}
	facts, err := fabriccore.GatherRealignFacts(head, originTip, values, reads, time.Now())
	if err != nil {
		return fabriccore.RealignFacts{}, fmt.Errorf("judge the realign of the board at %s: %w", boardDir, err)
	}
	return facts, nil
}

// firstParentChain returns tip's first-parent chain in repo, the root first, as the realign verdict reads it.
func firstParentChain(repo *gitrepo.Repo, tip string) ([]fabriccore.ChainCommit, error) {
	read, err := repo.FirstParentChain(tip)
	if err != nil {
		return nil, err
	}
	chain := make([]fabriccore.ChainCommit, len(read))
	for i, commit := range read {
		chain[i] = fabriccore.ChainCommit(commit)
	}
	return chain, nil
}

// judgeBoltRealign reads what the realign verdict on the board checkout at boardDir needs, on the branch HEAD names.
// A detached HEAD reads nothing, which keeps the ordinary replay.
func judgeBoltRealign(repo *gitrepo.Repo, boardDir, head, originTip string) (fabriccore.RealignFacts, error) {
	branch, detached, err := repo.HeadRef()
	if err != nil {
		return fabriccore.RealignFacts{}, fmt.Errorf("read the branch of the board at %s: %w", boardDir, err)
	}
	if detached {
		return fabriccore.RealignFacts{}, nil
	}
	return readBoltRealign(repo, boardDir, originRefPrefix+branch, head, originTip)
}

// realignBolt brings the board checkout at boltDir onto upstream from base, its last-held tip.
// Its caller holds the board write lock and the push lock.
// The commits past base are replayed onto upstream with base as the base of their by-entry merges,
// and a checkout standing at base moves onto upstream.
// A conflict returns ErrReplayConflict with the starting tip restored.
// An uncommitted change in the way returns ErrReplayDirty.
// After a realign, the reflog entries that name the old history are expired.
func realignBolt(rec *Mutations, l *lymcwd.Location, boltDir, upstream, base string, ended EndedSet) (ReplayOutcome, error) {
	_, outcome, err := runReplay(rec, l, boltDir, upstream, base, ended, fabriccore.StoreBolt)
	if err == nil {
		expireRealignedReflogs(newSnapshotReader("", nil).repo(boltDir), boltDir)
	}
	return outcome, err
}

// replayOrRealignBolt brings the board checkout at boardDir, standing at head, level with originHead.
// Its caller holds the board write lock and the push lock, and the realign verdict is judged again under them.
// A board the verdict places is realigned from its last-held tip, which is returned;
// any other is replayed onto originHead and returns no tip.
func replayOrRealignBolt(rec *Mutations, repo *gitrepo.Repo, l *lymcwd.Location, boardDir, head, originHead string, ended EndedSet) (ReplayOutcome, string, error) {
	facts, err := judgeBoltRealign(repo, boardDir, head, originHead)
	if err != nil {
		return ReplayOutcome{}, "", err
	}
	base := fabriccore.RealignBase(facts)
	if base == "" {
		outcome, err := replayBolt(rec, l, boardDir, originHead, ended)
		return outcome, "", err
	}
	outcome, err := realignBolt(rec, l, boardDir, originHead, base, ended)
	return outcome, base, err
}

// realignOrReplayBoltOntoUpstream brings the board's local commits onto its fetched upstream after a rejected push.
// Its caller holds the board write lock and the push lock, so the realign verdict is judged under them.
// A board the verdict places is realigned from its last-held tip; any other is replayed onto its upstream.
// An uncommitted change on a replayed path reports a deferral, with nothing changed.
func realignOrReplayBoltOntoUpstream(rec *Mutations, repo *gitrepo.Repo, boardDir string) (deferred bool, err error) {
	upstream, err := repo.UpstreamSHA()
	if err != nil {
		return false, err
	}
	head, err := repo.CurrentSHA()
	if err != nil {
		return false, err
	}
	facts, err := judgeBoltRealign(repo, boardDir, head, upstream)
	if err != nil {
		return false, err
	}
	base := fabriccore.RealignBase(facts)
	if base == "" {
		return replayBoltOntoUpstream(rec, repo, boardDir)
	}

	bolt := NewBolt(boardDir)
	location, ended, err := bolt.endedByOrigin(repo, head, upstream, facts.Local, facts.TwinCommit)
	if err != nil {
		return false, err
	}
	outcome, err := realignBolt(rec, location, boardDir, upstream, base, ended)
	if errors.Is(err, ErrReplayDirty) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	bolt.reportReplay(rec, outcome)
	return false, nil
}

// recordsteps.go mends the paths in records of the dobby, its helper agents, pushes and teardowns.

package hubmove

import (
	"errors"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/movedpath"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/relayengine"
	"github.com/Knatte18/loomyard/internal/triageagent"
)

// mendWorktreeRecords mends the records that the dobby and its helper agents keep in worktree, and counts what changed.
func (c *worktreeCounts) mendWorktreeRecords(prime, worktree *lymcwd.Location, move movedpath.Move) error {
	geometry, err := hubgeom.DobbyGeometry(prime, worktree.WorktreeName)
	if err != nil {
		return err
	}
	stateMended, stateErr := dobbyengine.MendMovedRecord(geometry.StatePath, move)
	c.dobbyStates += countOf(stateMended)

	triageMended, triageErr := triageagent.MendMovedRecord(geometry.TriageRecord, move)
	c.agentRecords += countOf(triageMended)

	relayMended, relayErr := relayengine.MendMovedRecord(relayengine.PathsAt(worktree.AnchorPath()), move)
	c.agentRecords += countOf(relayMended)
	return errors.Join(stateErr, triageErr, relayErr)
}

// mendHubRecords mends the records that the hub keeps once, and counts what changed.
func (c *worktreeCounts) mendHubRecords(prime *lymcwd.Location, move movedpath.Move) error {
	geometry, err := hubgeom.DobbyGeometry(prime, prime.WorktreeName)
	if err != nil {
		return err
	}
	intakeMended, intakeErr := intakeagent.MendMovedRecord(geometry.IntakeRecord, move)
	c.agentRecords += countOf(intakeMended)

	reflectionMended, reflectionErr := dobbyengine.MendMovedRecord(geometry.FrictionReflectRecord, move)
	c.agentRecords += countOf(reflectionMended)

	entries, ledgerErr := pushledger.MendMovedLedger(prime.HubPath, move)
	c.ledgerEntries += entries

	teardowns, teardownErr := fabricengine.MendMovedPendingTeardowns(prime.HubPath, move)
	c.teardowns += teardowns
	return errors.Join(intakeErr, reflectionErr, ledgerErr, teardownErr)
}

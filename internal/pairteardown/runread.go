// runread.go reads the tracked records and the machine-local inputs of a run.

package pairteardown

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
)

// runReader holds one function per substrate a run's FSM inputs are read from, each replaceable by a fake.
type runReader struct {
	// board reads the status of the slug's board entry.
	board func(slug string) (status *string, found bool, err error)
	// batten reads batten's run record of the slug.
	batten func(slug string) (shedengine.Status, bool, error)
	// taskBranchOnOrigin reports whether the slug's task branch has a remote-tracking ref.
	taskBranchOnOrigin func(slug string) (bool, error)
	// pairHere reports whether the slug's task worktree stands on this machine.
	pairHere func(slug string) (bool, error)
	// childHere reads the child run record from the task worktree.
	childHere func(slug string) (shedengine.Status, bool, error)
	// childOnOrigin reads the child run record from origin's records branch.
	childOnOrigin func(slug string) (shedengine.Status, bool, error)
	// parkedHere reads the park mark at the committed HEAD of the task worktree's records checkout, empty when none.
	parkedHere func(slug string) (string, error)
	// parkedOnOrigin reads the park mark from origin's records branch, empty when none.
	parkedOnOrigin func(slug string) (string, error)
	// owners reads the owners and the machine registry the local Bolt records.
	owners func() (boardengine.Owners, error)
	// identity reads this machine's identity, which the registry compares a recorded owner against.
	identity func() (machinename.Identity, error)
	// parentOf names the slug of the pair slug was forked from, "" for the prime.
	parentOf func(slug string) (string, error)
	// removedWait says which removed projects the slug's board entry waits on, with the way forward, empty for none.
	removedWait func(slug string) (string, error)
	// pauseCoverage reads what this machine's pause record says about the slug.
	pauseCoverage func(slug string) (pauserecord.Coverage, error)
	// owedPush lists the failed-push records that hold a push of the slug's run owed, newest first.
	owedPush func(slug string) ([]fabriclayout.FailedPush, error)
	// codeTip reads the code tip the slug's last transition on origin names, and whether origin lacks it.
	codeTip func(slug string) (fabriclayout.CodeTipReading, error)
	// localHoldsTip reports whether the local code branch of the slug's pair holds the code tip,
	// for a pair standing here only.
	// For a worktree a landing has detached, the branch its detach marker names counts as that branch too.
	localHoldsTip func(slug, tip string) (bool, error)
	// skipPush is true when the environment skips every push, so origin never holds the parent merge.
	skipPush bool
	// originParentHolds reports whether origin's fetched parent branch holds the task's work.
	originParentHolds func(slug string) (bool, error)
	// localParentHolds reports whether the local parent branch holds the task's work.
	localParentHolds func(slug string) (bool, error)
	// restepped reports whether the task worktree's settle records re-step the stop that status names.
	restepped func(slug string, status shedengine.Status) (bool, error)
}

// ReadRun reads the tracked records of the run of slug, over the hub of prime.
// It reads the machine-local inputs of the act rule too.
// The inputs carry no State, which runfsm.Judge fills from the records.
// A park mark whose record does not decode is read as none, with a warning,
// so the run reads unparked.
func ReadRun(prime *lymcwd.Location, slug string) (runfsm.Records, runfsm.Inputs, error) {
	return hubRunReader(prime, fabricengine.NewRepoHandles()).read(slug)
}

// ReadRunPulled brings the hub's Bolt level with origin, then reads the run of slug as ReadRun does.
// A hold, an owner or a registry entry another machine pushed is therefore read.
// An unreachable origin reads the local Bolt and goes on, and so does a hub with no Bolt checkout.
func ReadRunPulled(prime *lymcwd.Location, slug string) (runfsm.Records, runfsm.Inputs, error) {
	boltDir := fabriclayout.BoltDir(prime.HubPath)
	if _, err := os.Stat(boltDir); err == nil {
		if err := boardengine.PullBolt(context.Background(), boltDir); err != nil && !errors.Is(err, boardengine.ErrOwnerOriginUnreachable) {
			return runfsm.Records{}, runfsm.Inputs{}, fmt.Errorf(
				"read the run of %s: the board could not be pulled: %w; way forward: bring the board level as it names, then run the verb again",
				slug, err)
		}
	}
	return ReadRun(prime, slug)
}

// RunListing reads many runs of one hub at one moment, as ReadRun does, all against one reading:
// the board's entries it was given, one reading of the owners taken at its first read, and one of this machine's name.
// It is safe for concurrent use.
type RunListing struct {
	reader runReader
}

// NewRunListing returns a listing over the hub of prime.
// entries holds the hub's board entries by slug, and the listing never writes to it;
// a slug it lacks reads as no board entry.
// parentOf names the slug each pair was forked from, "" for the prime.
// It may answer from a cache, since a pair's parent never changes.
func NewRunListing(prime *lymcwd.Location, parentOf func(slug string) (string, error), entries map[string]boardengine.Task) *RunListing {
	reader := hubRunReader(prime, fabricengine.NewRepoHandles())
	reader.board = func(slug string) (*string, bool, error) {
		task, found := entries[slug]
		return task.Status, found, nil
	}
	reader.removedWait = func(slug string) (string, error) {
		return removedWaitIn(slices.Collect(maps.Values(entries)), slug), nil
	}
	reader.owners = sync.OnceValues(reader.owners)
	reader.identity = sync.OnceValues(reader.identity)
	reader.parentOf = parentOf
	return &RunListing{reader: reader}
}

// Read reads the tracked records and the act rule's inputs of the run of slug, as ReadRun does.
func (l *RunListing) Read(slug string) (runfsm.Records, runfsm.Inputs, error) {
	return l.reader.read(slug)
}

// ReadPushed reads as Read does with no task worktree standing on this machine.
// The child run record and the park mark therefore come from the fetched tip of the run's records branch.
// It gives a run another machine owns as its owner last pushed it.
func (l *RunListing) ReadPushed(slug string) (runfsm.Records, runfsm.Inputs, error) {
	reader := l.reader
	reader.pairHere = func(string) (bool, error) { return false, nil }
	return reader.read(slug)
}

// removedWaitIn returns the text of slug's wait on projects removed from entries before they landed.
// It is empty when slug waits on none or has no entry.
func removedWaitIn(entries []boardengine.Task, slug string) string {
	at := slices.IndexFunc(entries, func(entry boardengine.Task) bool { return entry.Slug == slug })
	if at < 0 {
		return ""
	}
	if removed := boardengine.NewReading(entries, boardengine.ForeignRecord{}).Waits().RemovedWait(entries[at]); removed != nil {
		return removed.Error()
	}
	return ""
}

// hubRunReader wires a runReader over the hub of prime, whose git reads open their repositories through handles.
func hubRunReader(prime *lymcwd.Location, handles *fabricengine.RepoHandles) runReader {
	boardDir := fabriclayout.BoardDir(prime.HubPath)
	taskLocation := func(slug string) (*lymcwd.Location, error) {
		return lymcwd.ResolveForCleanup(fabricengine.WorktreePath(prime, slug))
	}
	return runReader{
		board: func(slug string) (*string, bool, error) {
			board, err := boardengine.OpenHub(prime.HubPath)
			if err != nil {
				return nil, false, err
			}
			task, found, err := board.GetTask(slug)
			if err != nil || !found {
				return nil, false, err
			}
			return task.Status, true, nil
		},
		batten: func(slug string) (shedengine.Status, bool, error) { return ReadBattenRecord(prime, slug) },
		taskBranchOnOrigin: func(slug string) (bool, error) {
			// A standing review pair is over another branch than the slug's own, and is no leftover of a crashed cancel.
			if review, err := fabricengine.IsReviewPair(prime.HubPath, slug); err != nil || review {
				return review, err
			}
			return fabricengine.FetchedTaskBranchOnOrigin(handles, prime, slug)
		},
		pairHere: func(slug string) (bool, error) {
			if _, err := os.Stat(fabricengine.WorktreePath(prime, slug)); err != nil {
				if os.IsNotExist(err) {
					return false, nil
				}
				return false, err
			}
			_, err := taskLocation(slug)
			return err == nil, nil
		},
		childHere: func(slug string) (shedengine.Status, bool, error) {
			task, err := taskLocation(slug)
			if err != nil {
				return shedengine.Status{}, false, err
			}
			return readStatus(shedrun.StatusFile(task, shedrun.SelfRunID), shedrun.StatusLock(task, shedrun.SelfRunID))
		},
		childOnOrigin: func(slug string) (shedengine.Status, bool, error) {
			data, found, err := fabricengine.OriginRunStatus(handles, prime, slug)
			if err != nil || !found {
				return shedengine.Status{}, false, err
			}
			status, err := shedengine.ParseStatusTolerant(data)
			if err != nil {
				// The read above accepted the slug as a run id, so building the path does not fail.
				// The path lacks the anchor of origin's records branch, which only the read knows.
				_, statusRel, _ := shedrun.TreeRunFileRels(slug)
				return shedengine.Status{}, false, fmt.Errorf("parse the child run record of %s on origin, %s under the records branch's anchor: %w", slug, statusRel, err)
			}
			return status, true, nil
		},
		parkedHere: func(slug string) (string, error) {
			task, err := taskLocation(slug)
			if err != nil {
				return "", err
			}
			return CommittedParkMark(task)
		},
		parkedOnOrigin: func(slug string) (string, error) { return originParkMark(handles, prime, slug) },
		owners:         func() (boardengine.Owners, error) { return boardengine.ReadOwners(boardDir) },
		identity: func() (machinename.Identity, error) {
			identity, err := machinename.ReadIdentity()
			if err != nil {
				return machinename.Identity{}, fmt.Errorf("read this machine's name: %w", err)
			}
			return identity, nil
		},
		parentOf: func(slug string) (string, error) { return hubgeom.ParentOf(prime, slug) },
		removedWait: func(slug string) (string, error) {
			board, err := boardengine.Read(boardDir)
			if err != nil {
				return "", err
			}
			return removedWaitIn(board.Tasks, slug), nil
		},
		pauseCoverage: func(slug string) (pauserecord.Coverage, error) {
			geometry, err := hubgeom.PauseGeometry(prime)
			if err != nil {
				return pauserecord.Coverage{}, err
			}
			return pauserecord.ReadCoverage(geometry.RecordPath, slug, time.Now())
		},
		owedPush: func(slug string) ([]fabriclayout.FailedPush, error) {
			return fabricengine.FailedPushesOwedBy(prime.HubPath, slug)
		},
		codeTip: func(slug string) (fabriclayout.CodeTipReading, error) {
			return fabricengine.OriginCodeTip(handles, prime, slug)
		},
		localHoldsTip: func(slug, tip string) (bool, error) {
			// HEAD is asked first, since a transition made while detached names the detached commit.
			if held, err := fabricengine.HeadContains(fabricengine.WorktreePath(prime, slug), tip); err != nil || held {
				return held, err
			}
			task, err := taskLocation(slug)
			if err != nil {
				return false, err
			}
			return fabricengine.MarkedBranchContains(task, tip)
		},
		skipPush: fabricengine.EnvSyncOptions().SkipPush,
		originParentHolds: func(slug string) (bool, error) {
			task, err := taskLocation(slug)
			if err != nil {
				return false, err
			}
			return fabricengine.OriginParentHoldsTaskWork(handles, prime, task, slug)
		},
		localParentHolds: func(slug string) (bool, error) {
			task, err := taskLocation(slug)
			if err != nil {
				return false, err
			}
			return fabricengine.ParentHoldsTaskWork(handles, prime, task, slug)
		},
		restepped: func(slug string, status shedengine.Status) (bool, error) {
			task, err := taskLocation(slug)
			if err != nil {
				return false, err
			}
			records, err := sheddriver.ReadSettleRecords(shedrun.SettleRecords(task, shedrun.SelfRunID))
			if err != nil {
				return false, err
			}
			return sheddriver.RestepRecorded(records, status), nil
		},
	}
}

// read reads the records and inputs of the run of slug; see ReadRun.
func (r runReader) read(slug string) (runfsm.Records, runfsm.Inputs, error) {
	var records runfsm.Records
	var inputs runfsm.Inputs
	fail := func(what string, err error) (runfsm.Records, runfsm.Inputs, error) {
		return runfsm.Records{}, runfsm.Inputs{}, fmt.Errorf("read %s of %s: %w", what, slug, err)
	}

	boardStatus, boardFound, err := r.board(slug)
	if err != nil {
		return fail("the board entry", err)
	}
	if boardFound {
		records.Released = boardengine.IsEmptyStatus(boardStatus)
		records.BoardDone = boardStatus != nil && *boardStatus == boardengine.StatusDone
	}

	records.Batten, records.BattenFound, err = r.batten(slug)
	if err != nil {
		return fail("batten's run record", err)
	}
	battenAtLanding := false
	if records.BattenFound {
		row := records.Batten.CurrentProducer
		battenAtLanding = row == landRow || row == worktreeTeardownRow
		records.BattenStarted = row == runShedRow || row == closeWindowRow || battenAtLanding
		if records.Batten.State == shedengine.StateCancelled {
			if records.TaskBranchOnOrigin, err = r.taskBranchOnOrigin(slug); err != nil {
				return fail("the task branch on origin", err)
			}
		}
	}

	pairHere, err := r.pairHere(slug)
	if err != nil {
		return fail("whether the task worktree stands here", err)
	}
	if pairHere {
		records.Child, records.ChildFound, err = r.childHere(slug)
	} else {
		records.Child, records.ChildFound, err = r.childOnOrigin(slug)
	}
	if err != nil {
		return fail("the child run record", err)
	}
	records.ChildLanding = battenAtLanding ||
		(records.ChildFound && (records.Child.CurrentProducer == loomshed.NameFinalize || records.Child.State == shedengine.StateDone))

	// A park leaves the child running, so only a running child's park mark is read.
	if records.ChildFound && records.Child.State == shedengine.StateRunning {
		parked := r.parkedOnOrigin
		if pairHere {
			parked = r.parkedHere
		}
		records.ParkedAt, err = parked(slug)
		// A run whose record is broken must still read, so that a cancel can end it.
		if errors.Is(err, state.ErrDecode) {
			logger.Warn("pairteardown: the plan-ahead record does not decode, so the run is read with no park mark", "slug", slug, "error", err)
			err = nil
		}
		if err != nil {
			return fail("the park mark", err)
		}
	}
	if records.ParkedAt != "" {
		if inputs.RemovedWait, err = r.removedWait(slug); err != nil {
			return fail("the waits of the board entry", err)
		}
	}

	if err := r.readOwner(slug, &inputs); err != nil {
		return fail("the owner", err)
	}
	pause, err := r.pauseCoverage(slug)
	if err != nil {
		return fail("the pause record", err)
	}
	inputs.PauseCovers = pause.Covered
	inputs.PauseOfHub = pause.Covered && pause.Entry.Scope == pauserecord.ScopeHub

	owed, err := r.owedPush(slug)
	if err != nil {
		return fail("the owed push", err)
	}
	if len(owed) > 0 {
		inputs.PushOwed = true
		inputs.PushOwedError = owed[0].Error
		inputs.PushOwedWorktree = owed[0].RepoPath
		inputs.PushOwedWayForward = fabricengine.FailedPushWayForward(owed[0])
	}
	tip, err := r.codeTip(slug)
	if err != nil {
		return fail("the code tip", err)
	}
	if tip.Missing {
		// A pair here whose code branch holds the tip owes it to origin.
		// The code side of a pair is pushed after its records side.
		heldHere := false
		if pairHere {
			if heldHere, err = r.localHoldsTip(slug, tip.Tip); err != nil {
				return fail("whether the local code branch holds the code tip", err)
			}
		}
		if !heldHere {
			inputs.CodeTipMissing = true
			inputs.CodeTip = tip.Tip
			inputs.CodeTipMachine = tip.Machine
			inputs.CodeTipPairAbsent = !pairHere
		}
	}

	// A local landing reaches the local parent first, and origin's only once the parent's push is made.
	// Either one holding the work puts the run past its merge, so a resume never drives the merge again.
	parentHolds := func() (bool, error) {
		if !r.skipPush {
			if held, err := r.originParentHolds(slug); err != nil || held {
				return held, err
			}
		}
		return r.localParentHolds(slug)
	}
	switch {
	case battenAtLanding && !pairHere:
		// A pair is removed only once origin holds the work, so there is no parent read left to make.
		inputs.PastParentMerge = true
	case battenAtLanding:
		inputs.PastParentMerge, err = parentHolds()
	case records.ChildFound && pairHere:
		inputs.PastParentMerge, err = battenshed.FinalizePastMerge(
			records.Child,
			func(status shedengine.Status) (bool, error) { return r.restepped(slug, status) },
			parentHolds,
		)
	}
	if err != nil {
		return fail("whether the work reached its parent", err)
	}
	return records, inputs, nil
}

// readOwner fills inputs with the slug's effective owner and whether the registry reads that owner as another machine.
// For such an owner it also fills the subject adopt takes to move the slug.
// It fills whether a Bolt hold holds the slug, with the hold's machine.
func (r runReader) readOwner(slug string, inputs *runfsm.Inputs) error {
	here, err := r.identity()
	if err != nil {
		return err
	}
	owners, err := r.owners()
	if err != nil {
		return err
	}
	ownership, err := owners.OwnershipOf(slug, here, r.parentOf)
	if err != nil {
		return err
	}
	inputs.Owner, inputs.AdoptSubject, inputs.OwnedElsewhere = ownership.Owner, ownership.Subject, ownership.Elsewhere
	if hold, held := owners.HoldOf(slug); held {
		inputs.Held = true
		inputs.HoldMachine = hold.Machine
	}
	return nil
}

// parentseams.go fills the parent step's seams that fabric, the board, the ledger and the failed-push records answer.
// It also picks the target a landing's parent push belongs to.

package runpusher

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
)

// ParentTarget returns the target that pushes a landing on the parent pair at parent:
// the landing target for the prime, and the beam pair's own target otherwise.
func ParentTarget(prime, parent *lymcwd.Location) (Target, error) {
	isPrime, err := fabricengine.IsPrimeWorktree(parent)
	if err != nil {
		return Target{}, fmt.Errorf("runpusher: tell whether %s is the prime: %w", parent.WorktreePath(), err)
	}
	if isPrime {
		return LandingTarget(prime), nil
	}
	return Target{Location: parent, Slug: parent.WorktreeName, Pair: true}, nil
}

// beamPair reports whether t is the pair of a beam, which its members land on.
// A board that cannot be read is logged and reads as none.
func beamPair(t Target) bool {
	if !t.Pair {
		return false
	}
	tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(t.Location.HubPath))
	if err != nil {
		logger.Warn("runpusher: the board is not read, so the target is served as no beam", "slug", t.Slug, "error", err)
		return false
	}
	for _, task := range tasks {
		if task.Slug == t.Slug {
			return task.Beam
		}
	}
	return false
}

// landingSettled reports whether the run's board entry is done or gone and origin's parent of t already holds tip.
// Such a landing needs no push and no done write.
func landingSettled(t Target, run, tip string) (bool, error) {
	tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(t.Location.HubPath))
	if err != nil {
		return false, err
	}
	at := slices.IndexFunc(tasks, func(task boardengine.Task) bool { return task.Slug == run })
	if at >= 0 && (tasks[at].Status == nil || *tasks[at].Status != boardengine.StatusDone) {
		return false, nil
	}
	return parentSeams(context.Background(), t).OriginHolds(tip)
}

// pairOf returns the location of the run's pair.
// standing reports whether the pair stands, which it does while its code worktree holds its `.git` entry.
func pairOf(hubPath, run string) (pair *lymcwd.Location, standing bool, err error) {
	pair, err = lymcwd.NamedWorktree(hubPath, run)
	if err != nil {
		return nil, false, err
	}
	gone, err := worktreeGone(pair.WorktreePath())
	return pair, err == nil && !gone, err
}

// lockHeld reports whether a process holds the lock at path; a lock whose directory is absent reads as free.
func lockHeld(path string) (bool, error) {
	if _, err := os.Stat(filepath.Dir(path)); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	probe, acquired, err := lock.TryAcquireWriteLock(path)
	if err != nil || !acquired {
		return err == nil, err
	}
	return false, probe.Release()
}

// resetUnderParentLock resets branch, checked out at parent, to its tracking ref while holding that branch's parent lock,
// so no landing moves the branch between the check that its head is still head and the reset.
// It waits for no one: a lock it is not granted at the first attempt is an error, and the caller tries again later.
func resetUnderParentLock(parent *lymcwd.Location, branch, head string) error {
	locks := &parentlock.Store{Dir: parentlock.Dir(fabriclayout.BoltDir(parent.HubPath))}
	process := proc.SelfRecord()
	// The owner names no pair path, so a lookup of the lock a run in that pair holds never takes this record for it.
	owner := parentlock.Owner{
		Slug: parent.WorktreeName,
		// The process id is part of the run id, so two processes resetting one parent exclude each other.
		RunID:     fmt.Sprintf("parent-reset-%d", process.PID),
		PID:       process.PID,
		StartTime: process.StartTime,
	}
	var holder string
	once := parentlock.Waiter{
		OnWait: func(record parentlock.Record) { holder = record.Owner.Slug },
		// A pause read before the first sleep ends the wait there and removes the ticket.
		Paused: func() bool { return true },
	}
	_, err := locks.Acquire(context.Background(), branch, owner, once)
	if errors.Is(err, parentlock.ErrPaused) {
		return fmt.Errorf("the parent lock of %s is not free (holder %q)", branch, holder)
	}
	if err != nil {
		return fmt.Errorf("take the parent lock of %s: %w", branch, err)
	}
	defer func() {
		if _, err := locks.Release(branch, owner); err != nil {
			logger.Warn("runpusher: the parent lock of a reset is not released", "branch", branch, "error", err)
		}
	}()
	return fabricengine.ResetParentToOrigin(parent, head)
}

// BoardDoneWrite returns the done write of the board of the hub at hubPath:
// it marks a run's board entry done and pushes the board, and an entry the board no longer holds counts as done.
// backoffSleep sleeps one delay of the backoff between the retries of the board's push; nil sleeps for real.
// Its network calls go through the gate network carries, ahead of the process's installed gate, and end with network.
func BoardDoneWrite(network context.Context, hubPath string, backoffSleep func(time.Duration)) func(run string) error {
	return func(run string) error {
		cfg, err := boardengine.HubConfig(hubPath)
		if err != nil {
			return err
		}
		cfg.BackoffSleep = backoffSleep
		done := boardengine.StatusDone
		// A board sync prunes only a done entry, so an entry gone from the board was settled already.
		if err := boardengine.New(cfg).SetStatusPushed(network, run, &done); err != nil && !errors.Is(err, boardengine.ErrTaskNotFound) {
			return err
		}
		return nil
	}
}

// parentSeams fills every parent seam of t but PushTip and HandOver, which the caller adds.
// A beam parent also leaves Refresh to the caller. Every read happens at call time.
// The network calls go through the gate network carries, ahead of the process's installed gate, and end with network.
func parentSeams(network context.Context, t Target) ParentDeps {
	hubPath := t.Location.HubPath
	parentPath := t.Location.WorktreePath()
	key := ledgerKey(t)
	repo := func() *gitrepo.Repo { return gitrepo.NewContext(network, parentPath) }
	boardDir := fabriclayout.BoardDir(hubPath)

	prime := func() (*lymcwd.Location, error) {
		if t.Kind == KindLanding {
			return t.Location, nil
		}
		name, err := fabricengine.PrimeName(t.Location)
		if err != nil {
			return nil, err
		}
		return lymcwd.NamedWorktree(hubPath, name)
	}
	// ownerOf names the machine that owns the entry slug when it is another than this one, "" otherwise.
	// The empty slug is the root, whose owner is the prime owner.
	ownerOf := func(slug string) (owner, subject string, err error) {
		at, err := prime()
		if err != nil {
			return "", "", err
		}
		parentOf := func(entry string) (string, error) { return hubgeom.ParentOf(at, entry) }
		owners, err := boardengine.ReadOwners(boardDir)
		if err != nil {
			return "", "", err
		}
		here, err := machinename.ReadIdentity()
		if err != nil {
			return "", "", err
		}
		owner, subject = owners.Prime, boardengine.RootSubject
		if slug != "" {
			if owner, err = owners.Effective(slug, parentOf); err != nil {
				return "", "", err
			}
			if subject, err = owners.AdoptSubject(slug, parentOf); err != nil {
				return "", "", err
			}
		}
		if !boardengine.OwnedElsewhere(owner, owners.Registry, here) {
			return "", subject, nil
		}
		return owner, subject, nil
	}
	isPrimeParent := t.Kind == KindLanding
	branch := func() (string, error) { return repo().CurrentBranch() }
	pushStep := fmt.Sprintf("`lym fabric push` in %s", t.Location.AnchorPath())
	var refresh func() error
	if isPrimeParent {
		pushStep = fabriccore.PushStep(fabriclayout.FailedPush{Repo: fabriclayout.RepoCode, RepoPath: parentPath, Prime: true}, nil)
		refresh = func() error { return boardengine.PullBolt(network, boardDir) }
	}

	return ParentDeps{
		PushStep: pushStep,
		Branch:   branch,
		Refresh:  refresh,
		Fetch:    func() error { return repo().Fetch() },
		OriginHolds: func(tip string) (bool, error) {
			name, err := branch()
			if err != nil {
				return false, err
			}
			upstream, ok, err := repo().Upstream(name)
			if err != nil || !ok {
				return false, err
			}
			return repo().IsAncestor(tip, upstream)
		},
		ParentOwner: func() (string, error) {
			subject := t.Slug
			if isPrimeParent {
				subject = ""
			}
			owner, _, err := ownerOf(subject)
			return owner, err
		},
		RunOwner: ownerOf,
		WorkUnderOtherCommit: func(run string) (bool, error) {
			pair, standing, err := pairOf(hubPath, run)
			if err != nil || !standing {
				return false, err
			}
			at, err := prime()
			if err != nil {
				return false, err
			}
			return fabricengine.OriginParentHoldsTaskWork(fabricengine.NewRepoHandles(), at, pair, run)
		},
		LandingCommits: func() (map[string]string, error) { return fabricengine.LandingCommits(t.Location) },
		RunDone: func(run string) (bool, error) {
			unsettled, err := fabricengine.UnsettledLandings(t.Location)
			if err != nil {
				return false, err
			}
			_, open := unsettled[run]
			return !open, nil
		},
		RunPastFinalize: func(run string) (bool, error) {
			pair, standing, err := pairOf(hubPath, run)
			if err != nil || !standing {
				return err == nil, err
			}
			status, found, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(pair, run), shedrun.StatusLock(pair, run))
			return found && status.State == shedengine.StateDone, err
		},
		RunLanding: func(run string) (bool, error) {
			pair, standing, err := pairOf(hubPath, run)
			if err != nil || !standing {
				return false, err
			}
			status, found, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(pair, run), shedrun.StatusLock(pair, run))
			if err != nil || !found || status.State != shedengine.StateRunning {
				return false, err
			}
			for _, path := range []string{shedrun.DriverLock(pair, run), shedrun.RunLock(pair, run)} {
				held, err := lockHeld(path)
				if err != nil || held {
					return held, err
				}
			}
			return false, nil
		},
		Carries: func(tip, commit string) (bool, error) {
			if tip == "" {
				head, err := repo().CurrentSHA()
				if err != nil {
					return false, err
				}
				tip = head
			}
			return repo().IsAncestor(commit, tip)
		},
		AheadByOnly: func(tips []string) (string, bool, error) {
			// The head is read first, so a commit made during the judgement moves the parent off it.
			head, err := repo().CurrentSHA()
			if err != nil {
				return "", false, err
			}
			alone, err := fabricengine.AheadByOnly(t.Location, tips)
			return head, alone, err
		},
		UnpushedRecords: func(run string) (string, error) {
			pair, standing, err := pairOf(hubPath, run)
			if err != nil || !standing {
				return "", err
			}
			return fabricengine.OldestUnpushedRecords(pair)
		},
		ResetToOrigin: func(head string) error {
			name, err := branch()
			if err != nil {
				return err
			}
			return resetUnderParentLock(t.Location, name, head)
		},
		HoldPair: func(run, records string) error {
			pair, standing, err := pairOf(hubPath, run)
			if err != nil || !standing {
				return err
			}
			if records != "" {
				if err := fabricengine.KeepHeldRecords(pair, run, records); err != nil {
					return err
				}
			}
			pairKey := pushledger.RecordsKey(fabricengine.RecordsWorktree(pair))
			return pushledger.Update(hubPath, pairKey, func(entry pushledger.Entry, _ bool) (pushledger.Entry, bool, error) {
				entry.Worktree, entry.Slug = pair.WorktreePath(), run
				if records != "" {
					entry.HeldRecords = records
				}
				return entry, true, nil
			})
		},
		DoneWrite: BoardDoneWrite(network, hubPath, nil),
		WakePair: func(run string) error {
			pair, standing, err := pairOf(hubPath, run)
			if err != nil || !standing {
				return err
			}
			target := Target{Location: pair, Slug: run, Pair: true}
			err = pushledger.Update(hubPath, ledgerKey(target), func(entry pushledger.Entry, _ bool) (pushledger.Entry, bool, error) {
				entry.Worktree, entry.Slug, entry.PushNow = pair.WorktreePath(), run, true
				return entry, true, nil
			})
			if err != nil {
				return err
			}
			RestartPusher(func() (bool, error) { return Start(target) }, pair.WorktreePath())
			return nil
		},
		RecordRefusal: func(reason, wayForward string) error {
			name, err := branch()
			if err != nil {
				return err
			}
			return fabricengine.RecordPushFailure(hubPath, fabriclayout.FailedPush{
				Repo:       fabriclayout.RepoCode,
				RepoPath:   parentPath,
				Branch:     name,
				Prime:      isPrimeParent,
				Class:      fabriclayout.PushFailureHeldBack,
				Error:      reason,
				WayForward: wayForward,
			}, time.Now())
		},
		ClearRefusal: func() error {
			if isPrimeParent {
				return fabricengine.ClearPrimeCodeRefusal(t.Location)
			}
			name, err := branch()
			if err != nil {
				return err
			}
			return fabricengine.ClearPushFailure(hubPath, fabriclayout.RepoCode, name)
		},
		RefusalReason: func() (string, error) {
			records, err := fabricengine.ListFailedPushes(hubPath)
			if err != nil {
				return "", err
			}
			for _, record := range records {
				if record.Repo != fabriclayout.RepoCode || record.Class != fabriclayout.PushFailureHeldBack {
					continue
				}
				name, err := branch()
				if err != nil {
					return "", fmt.Errorf("runpusher: read the parent branch of %s: %w", key, err)
				}
				if record.Branch == name {
					return record.Error, nil
				}
			}
			return "", nil
		},
	}
}

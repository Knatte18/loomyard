// anchordeps.go fills the anchorDeps of the fabric anchor verb over a hub.
// Each dependency reads the hub's state, takes a lock, or starts or ends a process.
// The dobby, reed and run readers go through the same internal packages the rest of lym reads that state with.

package fabriccli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/slackengine"
)

// hibernateRequestFileName is the hibernate request file in the hub's hibernate directory.
// This package cannot import the hibernate packages:
// their import chain leads back to this package through a test fixture.
const hibernateRequestFileName = "request.json"

// hibernateEndedPhases are the phases of a hibernate request that has ended.
// The prime's dobby may still be running for such a request, but it no longer carries the request.
// A test pins the list to the hibernate engine's terminal phases, since this package cannot import them.
var hibernateEndedPhases = []string{"done", "failed", "cancelled"}

// hibernateDaemonLive reports whether the hub's hibernate request is carried by a daemon that is still running.
// The daemon is the prime's dobby.
// A hub with no request file, or with an ended request, reports false.
func hibernateDaemonLive(hub string) (bool, error) {
	path := filepath.Join(fabriclayout.HubScratchDir(hub), lymdirs.HibernateDirName, hibernateRequestFileName)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the hibernate request: %w", err)
	}
	var request struct {
		DaemonPID   int    `json:"daemon_pid"`
		DaemonStart string `json:"daemon_start"`
		Phase       string `json:"phase"`
	}
	if err := json.Unmarshal(data, &request); err != nil {
		return false, fmt.Errorf("decode the hibernate request: %w", err)
	}
	if slices.Contains(hibernateEndedPhases, request.Phase) {
		return false, nil
	}
	return request.DaemonPID != 0 && parentlock.ProcessAlive(request.DaemonPID, request.DaemonStart), nil
}

// hubAnchorDeps fills anchorDeps over the hub of acting.
// The prime is resolved again at each call that needs it.
// A move of the prime changes the anchor its geometry is told, so a prime resolved earlier may be stale.
func hubAnchorDeps(acting *lymcwd.Location) (anchorDeps, error) {
	primeName, err := fabricengine.PrimeName(acting)
	if err != nil {
		return anchorDeps{}, err
	}
	hub := acting.HubPath
	boardDir := fabriclayout.BoardDir(hub)
	boltDir := fabriclayout.BoltDir(hub)
	runProcDir := fabriclayout.RunProcDir(hub)
	prime := func() (*lymcwd.Location, error) { return lymcwd.NamedWorktree(hub, primeName) }
	// dobbyOwner names the owner a worktree's dobby registers its process under, which is the hub owner for the prime.
	dobbyOwner := func(worktree string) string {
		if worktree == primeName {
			return runproc.HubOwner
		}
		return worktree
	}
	// ownedProcesses describes each live process of role registered under the owner of one of worktrees' dobbies.
	ownedProcesses := func(worktrees []string, role string) ([]string, error) {
		var described []string
		for _, worktree := range worktrees {
			owner := dobbyOwner(worktree)
			records, err := runproc.List(runProcDir, owner)
			if err != nil {
				return nil, err
			}
			for _, record := range records {
				if record.Role == role {
					described = append(described, fmt.Sprintf("%s of %s (pid %d)", strings.Join(record.Argv[1:], " "), owner, record.PID))
				}
			}
		}
		return described, nil
	}

	return anchorDeps{
		GOOS:   runtime.GOOS,
		Acting: acting.WorktreeName,
		Prime:  primeName,
		Worktree: func(slug string) (*lymcwd.Location, bool, error) {
			if slug != primeName {
				present, err := pairPresent(acting, slug)
				if err != nil || !present {
					return nil, false, err
				}
			}
			location, err := lymcwd.NamedWorktree(hub, slug)
			return location, err == nil, err
		},
		IsBeam: func(slug string) (bool, error) {
			origin, found, err := fabricengine.ReadOriginFor(acting, slug)
			return found && origin.Beam, err
		},
		LocalBeams: func() ([]string, error) {
			primeLocation, err := prime()
			if err != nil {
				return nil, err
			}
			beams, err := hubgeom.DobbyStart(primeLocation).Beams()
			slugs := make([]string, len(beams))
			for i, beam := range beams {
				slugs[i] = beam.Slug
			}
			return slugs, err
		},
		ForeignOwner: func(slug string) (string, error) {
			primeLocation, err := prime()
			if err != nil {
				return "", err
			}
			return foreignOwner(primeLocation, boardDir, slug)
		},
		AdoptSubject: func(slug string) (string, error) {
			primeLocation, err := prime()
			if err != nil {
				return "", err
			}
			owners, err := boardengine.ReadOwners(boardDir)
			if err != nil {
				return "", err
			}
			return owners.AdoptSubject(slug, func(entry string) (string, error) { return hubgeom.ParentOf(primeLocation, entry) })
		},
		UpstreamAnchor: func(location *lymcwd.Location) (string, bool, error) {
			names, err := fabricengine.RepoWiredNames(location)
			if err != nil {
				return "", false, err
			}
			return fabricengine.UpstreamAnchor(location, names)
		},
		MoveRecord: func(location *lymcwd.Location) (fabriclayout.MoveRecord, bool, error) {
			return fabricengine.ReadMoveRecord(fabricengine.RecordsWorktreePath(location, location.WorktreeName))
		},
		ReedHeld: reedHeld,
		DriverLockHeld: func(location *lymcwd.Location) (bool, error) {
			return lockHeld(shedrun.DriverLock(location, shedrun.SelfRunID))
		},
		BattenLive: func(location *lymcwd.Location) (bool, error) {
			records, err := runproc.List(runProcDir, location.WorktreeName)
			return hasProcessRole(records, runproc.RoleBatten), err
		},
		RunUnfinished: func(location *lymcwd.Location) (bool, error) {
			return runStatusUnfinished(shedrun.StatusFile(location, shedrun.SelfRunID))
		},
		UpstreamRunUnfinished: func(location *lymcwd.Location) (bool, error) {
			names, err := fabricengine.RepoWiredNames(location)
			if err != nil {
				return false, err
			}
			return fabricengine.UpstreamRunUnfinished(location, names)
		},
		PrimeRunUnfinished: func(slug string) (bool, error) {
			primeLocation, err := prime()
			if err != nil {
				return false, err
			}
			return runStatusUnfinished(shedrun.StatusFile(primeLocation, slug))
		},
		DobbyPID: func(worktree string) (int, bool, error) {
			records, err := runproc.List(runProcDir, dobbyOwner(worktree))
			if err != nil {
				return 0, false, err
			}
			for _, record := range records {
				if record.Role == runproc.RoleDobby {
					return record.PID, true, nil
				}
			}
			return 0, false, nil
		},
		HubReedHeld: func() ([]string, error) {
			worktrees, err := hubWorktrees(acting)
			if err != nil {
				return nil, err
			}
			var held []string
			for _, worktree := range worktrees {
				location, err := lymcwd.NamedWorktree(hub, worktree)
				if err != nil {
					return nil, err
				}
				if reed, err := reedHeld(location); err != nil {
					return nil, err
				} else if reed {
					held = append(held, worktree)
				}
			}
			return held, nil
		},
		HubBattenLive: func() ([]string, error) {
			owners, err := runproc.Owners(runProcDir)
			if err != nil {
				return nil, err
			}
			var runs []string
			for owner, records := range owners {
				if hasProcessRole(records, runproc.RoleBatten) {
					runs = append(runs, owner)
				}
			}
			sort.Strings(runs)
			return runs, nil
		},
		GateHolders: func() ([]string, error) {
			primeLocation, err := prime()
			if err != nil {
				return nil, err
			}
			holders, err := hubgeom.GateSlots(primeLocation).Holders()
			described := make([]string, len(holders))
			for i, holder := range holders {
				described[i] = fmt.Sprintf("slot %d (%s, %s, process %d)", holder.Slot, holder.Worktree, holder.Site, holder.PID)
			}
			return described, err
		},
		HibernateLive: func() (bool, error) { return hibernateDaemonLive(hub) },
		PassInFlight: func(worktree string) (string, error) {
			return dobbyPassInFlight(acting, primeName, runProcDir, dobbyOwner(worktree), worktree)
		},
		ViewActions: func(worktrees []string) ([]string, error) {
			return ownedProcesses(worktrees, runproc.RoleViewAction)
		},
		ActionRunners: func(worktrees []string) ([]string, error) {
			return ownedProcesses(worktrees, runproc.RoleActionRunner)
		},
		Sleep: func(ctx context.Context, d time.Duration) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(d):
				return nil
			}
		},
		Note: func(line string) { fmt.Fprintln(os.Stderr, "lym fabric anchor: "+line) },
		AcquireParentLock: func(ctx context.Context, location *lymcwd.Location) (func(), error) {
			return acquireBranchLock(ctx, location, boltDir, "anchor")
		},
		EndDobbies: func(worktrees []string, spare ...string) ([]string, error) {
			var ended []string
			for _, worktree := range worktrees {
				processes, err := runproc.EndSparing(runProcDir, dobbyOwner(worktree), os.Getpid(), spare...)
				for _, process := range processes {
					if process.Role == runproc.RoleDobby {
						ended = append(ended, worktree)
						break
					}
				}
				if err != nil {
					return ended, fmt.Errorf("end the processes of the dobby of %s: %w", worktree, err)
				}
			}
			return ended, nil
		},
		EnsureDobbies: func(worktrees []string) error {
			primeLocation, err := prime()
			if err != nil {
				return err
			}
			return startDobbiesThroughBeamStart(primeLocation.WorktreeName, worktrees, beamStartChild(primeLocation))
		},
		StartRelay: func() error {
			geometry, err := hubgeom.SlackGeometry(acting.HubPath)
			if err != nil {
				return err
			}
			_, err = slackengine.EnsureRelay(geometry, primeName)
			return err
		},
		Begin: func(location *lymcwd.Location, target string) (anchorChange, error) {
			cfg, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(location))
			if err != nil {
				return nil, err
			}
			change, err := fabricengine.NewTopology(cfg).BeginAnchorChange(location, target)
			if err != nil {
				return nil, err
			}
			return change, nil
		},
		ReopenLog: func(dir string) error {
			logger.SetDurableSinkDirWithWorktreeRoot(dir, acting.WorktreePath())
			return nil
		},
	}, nil
}

// startDobbiesThroughBeamStart starts each of worktrees by running `lym beam start` through run,
// so each dobby comes up with its orch.
// run takes the verb's argument, `root` for the prime named primeName and the worktree's name otherwise.
// It returns the verb's output with its failure.
// A worktree whose start fails does not stop the others;
// the returned error joins every failure, each naming its argument and carrying the verb's output.
func startDobbiesThroughBeamStart(primeName string, worktrees []string, run func(label string) ([]byte, error)) error {
	var failures []error
	for _, worktree := range worktrees {
		label := worktree
		if worktree == primeName {
			label = "root"
		}
		output, err := run(label)
		if err != nil {
			failures = append(failures, fmt.Errorf("`lym beam start %s` failed: %w: %s", label, err, strings.TrimSpace(string(output))))
		}
	}
	return errors.Join(failures...)
}

// beamStartChild returns the run function that executes `lym beam start <label>` as a child process.
// The process starts in the prime's anchor, and the function waits for it.
// The verb runs as a child process because this package cannot import the orch bring-up:
// a test fixture imports this package from the orch packages' own tests.
// Under a test binary, the returned function fails without starting anything, since the executable is the test binary.
func beamStartChild(prime *lymcwd.Location) func(label string) ([]byte, error) {
	return func(label string) ([]byte, error) {
		if testing.Testing() {
			return nil, errors.New("fabriccli: `lym beam start` not run under test")
		}
		executable, err := selfexec.LymBinary()
		if err != nil {
			return nil, fmt.Errorf("locate the lym executable: %w", err)
		}
		args := []string{"beam", "start", label}
		cmd := exec.Command(executable, args...)
		cmd.Dir = prime.AnchorPath()
		logger.Info("fabriccli: running beam start", "exe", executable, "args", args, "dir", cmd.Dir)
		return cmd.Output()
	}
}

// pairPresent reports whether the hub holds a pair called slug on this machine.
// A pair counts as present when it is a registered, unpruned worktree whose directory exists.
func pairPresent(acting *lymcwd.Location, slug string) (bool, error) {
	worktrees, err := hubWorktrees(acting)
	if err != nil {
		return false, err
	}
	return slices.Contains(worktrees, slug), nil
}

// hubWorktrees lists the names of the hub's warp worktrees, the prime included.
// It lists only the worktrees that are registered, unpruned and present on disk.
func hubWorktrees(acting *lymcwd.Location) ([]string, error) {
	entries, err := fabricengine.List(acting.AnchorPath())
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if entry.Prunable {
			continue
		}
		path := filepath.Clean(filepath.FromSlash(entry.Path))
		if _, err := os.Stat(path); err != nil {
			continue
		}
		names = append(names, filepath.Base(path))
	}
	return names, nil
}

// foreignOwner returns the machine other than this one that the board at boardDir names as the effective owner of slug.
// It returns empty when no such machine is the effective owner.
// The prime reads as the board's prime owner.
func foreignOwner(prime *lymcwd.Location, boardDir, slug string) (string, error) {
	machine, err := machinename.ReadIdentity()
	if err != nil {
		return "", fmt.Errorf("this machine's name is unknown: %w", err)
	}
	owners, err := boardengine.ReadOwners(boardDir)
	if err != nil {
		return "", err
	}
	owner := owners.Prime
	if slug != prime.WorktreeName {
		owner, err = owners.Effective(slug, func(entry string) (string, error) { return hubgeom.ParentOf(prime, entry) })
		if err != nil {
			return "", err
		}
	}
	if !boardengine.OwnedElsewhere(owner, owners.Registry, machine) {
		return "", nil
	}
	return owner, nil
}

// reedHeld reports whether the reed state under location's anchored `.lym` holds a session or a strand, live or stored.
// A worktree with no `.lym` directory holds none, and the read creates no `.lym` directory.
func reedHeld(location *lymcwd.Location) (bool, error) {
	dotLym := filepath.Join(fabricengine.WorktreePath(location, location.WorktreeName), location.AnchorRel, lymdirs.DotLymDirName)
	if _, err := os.Stat(dotLym); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	state, err := reedengine.LoadState(dotLym)
	if err != nil || state == nil {
		return false, err
	}
	return state.Session != "" || len(state.Strands) > 0, nil
}

// lockHeld reports whether the lock file at path is held, taking it once and releasing it at once when it is free.
// A lock whose directory does not exist is not held, and the probe creates no directory.
func lockHeld(path string) (bool, error) {
	if _, err := os.Stat(filepath.Dir(path)); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	held, acquired, err := lock.TryAcquireWriteLock(path)
	if err != nil {
		return false, err
	}
	if !acquired {
		return true, nil
	}
	return false, held.Release()
}

// hasProcessRole reports whether any of records plays role.
func hasProcessRole(records []runproc.Record, role string) bool {
	return slices.ContainsFunc(records, func(record runproc.Record) bool { return record.Role == role })
}

// runStatusUnfinished reports whether the run status file at path names a state other than done.
// An absent file names no state.
func runStatusUnfinished(path string) (bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var status shedengine.Status
	if err := json.Unmarshal(data, &status); err != nil {
		return false, fmt.Errorf("read the run status %s: %w", path, err)
	}
	return status.State != shedengine.StateDone, nil
}

// liveUnsparedChild returns the pid of a live child of one of parents, and reports whether there is one.
// A child registered in the run-process registry at runProcDir as a push or board sync does not count.
// A zombie child does not count either.
func liveUnsparedChild(runProcDir string, parents []int) (int, bool, error) {
	owners, err := runproc.Owners(runProcDir)
	if err != nil {
		return 0, false, err
	}
	spared := map[int]bool{}
	for _, registered := range owners {
		for _, record := range registered {
			if record.Role == runproc.RolePush || record.Role == runproc.RoleSync {
				spared[record.PID] = true
			}
		}
	}
	stats, err := proc.ListStats()
	if err != nil {
		return 0, false, err
	}
	for _, stat := range stats {
		if !stat.Zombie && !spared[stat.PID] && slices.Contains(parents, stat.PPID) {
			return stat.PID, true, nil
		}
	}
	return 0, false, nil
}

// inProcessPassOf returns the run of a batten pass that a process of parents runs inside itself.
// It reports whether there is one.
// Such a pass is a batten record marked in-process, filed under its run's owner, whose pid is one of parents.
func inProcessPassOf(runProcDir string, parents []int) (run string, found bool, err error) {
	owners, err := runproc.Owners(runProcDir)
	if err != nil {
		return "", false, err
	}
	for owner, records := range owners {
		for _, record := range records {
			if record.Role == runproc.RoleBatten && record.InProcess && slices.Contains(parents, record.PID) {
				return owner, true, nil
			}
		}
	}
	return "", false, nil
}

// dobbyPassInFlight describes the pass of the dobby of worktree that is in flight, or returns empty when none is.
// A pass is in flight while a run the dobby drives holds its driver lock.
// It is also in flight while the dobby has a live child process other than a registered push or board sync,
// or while a pass the dobby runs in its own process has registered its in-process record.
// A pass that is started but holds no lock and has no record yet reads as no pass in flight.
func dobbyPassInFlight(acting *lymcwd.Location, primeName, runProcDir, owner, worktree string) (string, error) {
	records, err := runproc.List(runProcDir, owner)
	if err != nil {
		return "", err
	}
	var dobbyPIDs []int
	for _, record := range records {
		if record.Role == runproc.RoleDobby {
			dobbyPIDs = append(dobbyPIDs, record.PID)
		}
	}
	if len(dobbyPIDs) == 0 {
		return "", nil
	}

	run, inProcess, err := inProcessPassOf(runProcDir, dobbyPIDs)
	if err != nil {
		return "", err
	}
	if inProcess {
		return fmt.Sprintf("a pass of the dobby of %s (run %s)", worktree, run), nil
	}

	childPID, found, err := liveUnsparedChild(runProcDir, dobbyPIDs)
	if err != nil {
		return "", err
	}
	if found {
		return fmt.Sprintf("a pass of the dobby of %s (process %d)", worktree, childPID), nil
	}

	prime, err := lymcwd.NamedWorktree(acting.HubPath, primeName)
	if err != nil {
		return "", err
	}
	pairs, err := hubWorktrees(acting)
	if err != nil {
		return "", err
	}
	for _, pair := range pairs {
		if pair == primeName {
			continue
		}
		parent, err := hubgeom.ParentOf(prime, pair)
		if err != nil {
			return "", err
		}
		if parent == "" {
			parent = primeName
		}
		if parent != worktree {
			continue
		}
		location, err := lymcwd.NamedWorktree(acting.HubPath, pair)
		if err != nil {
			return "", err
		}
		if held, err := lockHeld(shedrun.DriverLock(location, shedrun.SelfRunID)); err != nil {
			return "", err
		} else if held {
			return fmt.Sprintf("the run of %s, which the dobby of %s drives", pair, worktree), nil
		}
	}
	return "", nil
}

// acquireBranchLock takes the parent lock of the branch checked out in location's code worktree as the calling process.
// It queues behind a current holder and returns the release.
// The lock owner's run id is "fabric-" followed by verb,
// and the wait notice on stderr names `lym fabric <verb>` and the holder.
// Under the lock it first writes the landings a standing landing-queue move mark of the branch owes,
// and a failure there releases the lock.
func acquireBranchLock(ctx context.Context, location *lymcwd.Location, boltDir, verb string) (func(), error) {
	branch, err := gitrepo.New(fabricengine.WorktreePath(location, location.WorktreeName)).CurrentBranch()
	if err != nil {
		return nil, fmt.Errorf("read the branch of %s to lock it: %w", location.WorktreeName, err)
	}
	store := &parentlock.Store{Dir: parentlock.Dir(boltDir)}
	startTime, _ := proc.StartTime(os.Getpid())
	owner := parentlock.Owner{
		Slug:      location.WorktreeName,
		Pair:      location.WorktreePath(),
		RunID:     "fabric-" + verb,
		PID:       os.Getpid(),
		StartTime: startTime,
	}
	waiter := parentlock.Waiter{OnWait: func(holder parentlock.Record) {
		fmt.Fprintf(os.Stderr, "lym fabric %s: waiting for the parent lock of %s, held by %s\n", verb, branch, holder.Owner.Slug)
	}}
	if _, err := store.Acquire(ctx, branch, owner, waiter); err != nil {
		return nil, fmt.Errorf("take the parent lock of %s: %w", branch, err)
	}
	release := func() {
		if _, err := store.Release(branch, owner); err != nil {
			logger.Warn("fabriccli: a verb's parent lock is not released", "verb", verb, "branch", branch, "error", err)
		}
	}
	if err := queueBackstop(location, boltDir, branch); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

// queueBackstop writes the push-ledger landings that a standing landing-queue move mark of branch owes.
// It removes the mark afterwards.
// location is the pair that has branch checked out.
// A queue with no mark reads nothing more.
// It takes no queue entry and prunes none.
// A hub with pushes skipped records no landing, and the mark is removed all the same.
// An error keeps the mark.
func queueBackstop(location *lymcwd.Location, boltDir, branch string) error {
	queue := &landingqueue.Store{Dir: landingqueue.Dir(boltDir), Branch: branch}
	repo := gitrepo.New(fabricengine.WorktreePath(location, location.WorktreeName))
	_, err := queue.Backstop(landingqueue.BackstopSeams{
		ParentHolds: func(commit string) (bool, error) {
			holds, err := repo.IsAncestor(commit, "refs/heads/"+branch)
			// A mover that died before the move leaves chain commits no ref names, which git prunes.
			if err != nil && !repo.SHAExists(commit) {
				return false, nil
			}
			return holds, err
		},
		// A branch with no upstream lacks every commit, and one whose tracking ref a fetch pruned lacks none.
		UpstreamLacks: func(commit string) (bool, error) {
			upstream, err := repo.UpstreamSHA()
			switch {
			case errors.Is(err, gitrepo.ErrNoUpstream):
				return true, nil
			case errors.Is(err, gitrepo.ErrRefNotFound):
				return false, nil
			case err != nil:
				return false, err
			}
			onUpstream, err := repo.IsAncestor(commit, upstream)
			return !onUpstream, err
		},
		WriteLanding: func(slug, tip, records string) error {
			if fabricengine.EnvSyncOptions().SkipPush {
				return nil
			}
			primeName, err := fabricengine.PrimeName(location)
			if err != nil {
				return err
			}
			prime, err := lymcwd.NamedWorktree(location.HubPath, primeName)
			if err != nil {
				return err
			}
			parent, err := runpusher.ParentTarget(prime, location)
			if err != nil {
				return err
			}
			landing := pushledger.Landing{Run: slug, Tip: tip, RecordsCommit: records, ParentBranch: branch, At: time.Now()}
			return runpusher.RecordLanding(parent, landing)
		},
	})
	if err != nil {
		return fmt.Errorf("write the landings owed by the move mark of branch %s in the landing queue under %s: %w; "+
			"way forward: clear the cause the error names, then run the verb again, which writes the mark's landings before it acts",
			branch, queue.Dir, err)
	}
	return nil
}

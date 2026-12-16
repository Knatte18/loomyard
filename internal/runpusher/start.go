// start.go starts a worktree's pusher as a detached process when the start conditions hold.

package runpusher

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// restartEpisodes keeps one failure episode per key, so a start that fails on every tick warns once.
var restartEpisodes logger.EpisodeSet

// spawnRequest is one detached pusher process to start.
type spawnRequest struct {
	// Args is the command line after the lym binary.
	Args []string
	// Dir is the directory the process starts in.
	Dir string
	// RunProcDir is the directory of the owner records the process is registered in.
	RunProcDir string
	// Owner is the owner the process is registered under.
	Owner string
	// Role is the role the process is registered as.
	Role string
	// Stderr is the file the process appends its standard error to.
	Stderr string
}

// starter carries the reads and the spawn a start decides over, so a test drives it with fakes.
type starter struct {
	// skipped reports whether git or pushes are off for this process.
	skipped func() bool
	// tented reports whether this process runs inside a tent.
	tented func() bool
	// pairGone reports whether the pair t names no longer stands.
	pairGone func(t Target) (bool, error)
	// neverPushed reports whether the pair t names stands over another author's branch, so no push may carry it.
	neverPushed func(t Target) (bool, error)
	// lockFree reports whether nobody holds the pusher lock at path.
	lockFree func(path string) (bool, error)
	// refusedPushStands reports whether a refused-push record stands for the target's branches.
	refusedPushStands func(t Target) (bool, error)
	// pause reads what the pause record says of the push of the pair t.
	pause func(t Target) (pauseState, error)
	// handedOver reports whether a hand-over mark names the target's run.
	handedOver func(t Target) (bool, error)
	// ahead reports whether the target holds commits origin lacks.
	ahead func(t Target) (bool, error)
	// spawn starts the pusher process.
	spawn func(req spawnRequest) error
}

// Start starts the pusher of t when its start conditions hold, and reports whether it spawned one.
// The conditions are a free pusher lock and no refused push of the target's branch.
// A lock held by a stalled pusher counts as free: the new pusher ends that holder and takes the lock over.
// A holder is stalled once it has had the lock, and its owed attempt has been due, for over an hour.
// The start reads that due time on the default timing, so a longer configured timing may spawn a pusher that defers.
// For an hour after a takeover that could not end the holder, the start counts that lock as held.
// A pair's refusal of a branch origin moved past, rewound or no longer has holds no start.
// The pair's pusher pushes the pair's tips to rescue branches instead.
// A pair also needs no hand-over mark naming it, and no Bolt hold of its run.
// A pause of the hub or of its run holds no start, unless the pre-push check stopped the target's last pusher:
// then a pause of its run holds the start until it lifts.
// A refused push, a hand-over mark and a holding pause are written into an owed target's entry as why it is not pushed.
// Each is logged when that reason changes.
// A process with FABRIC_SKIP_GIT or FABRIC_SKIP_PUSH set starts none.
// A process inside a tent starts none and reads no condition.
// A pusher it started would end with the tent's session, so the push waits for a start outside the tent.
// A pair whose worktree no longer stands starts none and reads no other condition.
// A worktree stands while it holds its `.git` entry.
// A review pair starts none either, and its ledger entry is dropped, since nothing of it is owed to origin.
// Two racing starts may both spawn: the loser exits at the lock.
// A failed read returns its error and starts none.
func Start(t Target) (bool, error) {
	return newStarter().start(t, false)
}

// StartIfAhead is Start for a target that also holds something origin lacks.
// It writes the target's ledger entry when it is ahead and not refused, and drops it when it is level and holds nothing.
func StartIfAhead(t Target) (bool, error) {
	return newStarter().start(t, true)
}

// MarkMilestone records a milestone of the hub of t at now and asks the pusher of t to push at once.
// A milestone is a point other machines need the hub's work at, as a row's end, a run's stop or a takeover:
// every records target of the hub owed by then pushes with t, the pushes of one repository in one round.
func MarkMilestone(t Target, now time.Time) error {
	key := ledgerKey(t)
	err := pushledger.Update(t.Location.HubPath, key, func(entry pushledger.Entry, _ bool) (pushledger.Entry, bool, error) {
		nameTarget(&entry, t, key)
		entry.PushNow = true
		return entry, true, nil
	})
	if err != nil {
		return fmt.Errorf("runpusher: ask the pusher of %s to push now: %w", key, err)
	}
	if err := pushledger.MarkMilestone(t.Location.HubPath, now); err != nil {
		return fmt.Errorf("runpusher: mark a milestone of the hub: %w", err)
	}
	return nil
}

// StartMilestone marks a milestone for t, as MarkMilestone does, and then starts its pusher, as Start does.
// A process with FABRIC_SKIP_GIT or FABRIC_SKIP_PUSH set marks nothing and starts none.
// A failed mark is logged and the pusher is started all the same; a failed start's error carries the mark's error too.
func StartMilestone(t Target) (bool, error) {
	s := newStarter()
	if s.skipped() {
		return false, nil
	}
	markErr := MarkMilestone(t, time.Now())
	if markErr != nil {
		logger.Warn("runpusher: the milestone is not marked, so the pusher starts without one", "target", ledgerKey(t), "error", markErr)
	}
	started, startErr := s.start(t, false)
	if startErr != nil {
		return started, errors.Join(markErr, startErr)
	}
	return started, nil
}

// RestartPusher runs start once, as the dobby's tick and a resume do.
// A failed start logs one warning per episode under key, and a later successful start logs the recovery.
// It never fails or drops anything of its caller's.
func RestartPusher(start func() (bool, error), key string) {
	if _, err := start(); err != nil {
		restartEpisodes.Fail(key, "runpusher: the pusher did not start", "worktree", key, "error", err)
		return
	}
	restartEpisodes.Recover(key, "runpusher: the pusher starts again", "worktree", key)
}

// newStarter fills a starter from the hub.
func newStarter() starter {
	return starter{
		skipped: func() bool {
			options := fabricengine.EnvSyncOptions()
			return options.SkipGit || options.SkipPush
		},
		tented:   tenting.Inside,
		pairGone: func(t Target) (bool, error) { return worktreeGone(t.Location.WorktreePath()) },
		neverPushed: func(t Target) (bool, error) {
			return fabricengine.IsReviewPair(t.Location.HubPath, t.Location.WorktreeName)
		},
		lockFree: func(path string) (bool, error) {
			release, acquired, err := tryLock(path)
			if acquired {
				release()
			}
			return acquired, err
		},
		refusedPushStands: TargetRefused,
		pause:             readPause,
		handedOver:        handedOver,
		ahead:             targetAhead,
		spawn:             spawnPusher,
	}
}

// start spawns the pusher of t when the conditions hold, and reports whether it did.
// With ifAhead it also requires something origin lacks, and keeps the target's ledger entry in step.
func (s starter) start(t Target, ifAhead bool) (bool, error) {
	if s.skipped() {
		return false, nil
	}
	if s.tented() {
		logger.Info("runpusher: no pusher starts inside a tent, so the push waits for a start outside it", "target", ledgerKey(t))
		return false, nil
	}
	if t.Pair {
		gone, err := s.pairGone(t)
		if err != nil || gone {
			return false, err
		}
	}
	ledger := Deps{
		HubPath: t.Location.HubPath,
		Key:     ledgerKey(t),
		Now:     time.Now,
		Holder:  func() (HolderState, error) { return readHolderState(t) },
	}
	if t.Pair {
		never, err := s.neverPushed(t)
		if err != nil {
			return false, err
		}
		if never {
			return false, settleLevelEntry(t, ledger)
		}
	}
	if ifAhead {
		ahead, err := s.ahead(t)
		if err != nil {
			return false, err
		}
		if !ahead {
			return false, settleLevelEntry(t, ledger)
		}
	}
	stands, err := s.refusedPushStands(t)
	if err != nil {
		return false, err
	}
	if stands {
		return false, declineStart(ledger, reasonRefused)
	}
	if ifAhead {
		err := updateEntry(t, ledger, func(entry *pushledger.Entry) {
			if entry.FirstOwed.IsZero() {
				entry.FirstOwed = ledger.Now()
			}
		})
		if err != nil {
			return false, err
		}
	}
	free, err := s.lockFree(LockPath(t))
	if err != nil {
		return false, err
	}
	if !free {
		stalled, err := holderStalled(ledger)
		if err != nil || !stalled {
			return false, err
		}
		entry, _, err := pushledger.Read(ledger.HubPath, ledger.Key)
		if err != nil || ledger.Now().Before(entry.TakeoverFailedAt.Add(stalledHolderGrace)) {
			return false, err
		}
		logger.Info("runpusher: the pusher holding the lock has stalled, so a new pusher starts to take over", "target", ledger.Key)
	}
	if t.Pair {
		reason, err := s.pairHeld(t, ledger)
		if err != nil {
			return false, err
		}
		if reason != "" {
			return false, declineStart(ledger, reason)
		}
	}
	if err := s.spawn(pusherRequest(t)); err != nil {
		return false, err
	}
	return true, nil
}

// pairHeld returns why the pause record or a hand-over mark holds the pusher of the pair t, empty when nothing does.
// A pause of the run, its own or the hub's, holds it only while the entry records a stop of the pre-push check.
// It then answers that stop's own reason.
func (s starter) pairHeld(t Target, ledger Deps) (string, error) {
	pause, err := s.pause(t)
	if err != nil {
		return "", err
	}
	if pause.holds {
		return reasonPaused, nil
	}
	if pause.runPaused {
		entry, _, err := pushledger.Read(ledger.HubPath, ledger.Key)
		if err != nil {
			return "", err
		}
		if entry.CheckStop {
			return entry.Declined, nil
		}
	}
	marked, err := s.handedOver(t)
	if err != nil || !marked {
		return "", err
	}
	return reasonHandedOver, nil
}

// declineStart writes reason into the target's owed entry as why no pusher pushes it, and logs it when it changes.
func declineStart(ledger Deps, reason string) error {
	changed, err := recordDeclined(ledger.HubPath, ledger.Key, decline{reason: reason})
	if changed {
		logger.Info("runpusher: no pusher starts for an owed push", "target", ledger.Key, "reason", reason)
	}
	return err
}

// pusherRequest returns the detached process that serves t.
// It starts in the hub's Bolt directory, outside the pair, so a removal of the pair leaves it standing.
// It is registered under the hub's owner, so no run's teardown, cancel or hand-over reaches it.
// Its standard error goes to the target's stderr file, so a takeover finds the stacks it prints on SIGQUIT there.
func pusherRequest(t Target) spawnRequest {
	args := fabriclayout.PusherCommand(fabriclayout.PusherFlags{
		Worktree:    t.Location.WorktreePath(),
		Slug:        t.Slug,
		Board:       t.Kind == KindBoard,
		Landing:     t.Kind == KindLanding,
		RoundWindow: true,
	})
	return spawnRequest{
		Args:       args,
		Dir:        fabriclayout.BoltDir(t.Location.HubPath),
		RunProcDir: fabriclayout.RunProcDir(t.Location.HubPath),
		Owner:      runproc.HubOwner,
		Role:       runproc.RolePush,
		Stderr:     stderrPath(t),
	}
}

// spawnPusher starts the detached process req describes and registers it.
// It returns an error under go test, where the lym binary is the test binary, and starts nothing.
// A failed registration is logged and never fails the spawn, since the pusher is already running.
// A stderr file that cannot be opened is logged too, and the process starts with its standard error discarded.
func spawnPusher(req spawnRequest) error {
	exe, err := selfexec.LymBinary()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, req.Args...)
	cmd.Dir = req.Dir
	if stderr, err := openStderrFile(req.Stderr); err != nil {
		logger.Warn("runpusher: the pusher's standard error is discarded, so a takeover captures no goroutine stacks of it",
			"path", req.Stderr, "error", err)
	} else {
		defer stderr.Close()
		cmd.Stderr = stderr
	}
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		logger.Warn("runpusher: spawn the pusher failed", "exe", exe, "args", req.Args, "dir", req.Dir, "error", err)
		return fmt.Errorf("runpusher: spawn the pusher: %w", err)
	}
	proc.Reap(cmd)
	pid := cmd.Process.Pid
	logger.Info("runpusher: spawned the pusher", "exe", exe, "args", req.Args, "dir", req.Dir, "pid", pid)
	if err := runproc.Register(req.RunProcDir, req.Owner, runproc.ChildRecord(pid, req.Role, req.Args)); err != nil {
		logger.Warn("runpusher: the pusher is not registered", "owner", req.Owner, "pid", pid, "error", err)
	}
	return nil
}

// tryLock takes the pusher lock at path without waiting.
// It reports acquired false when another process holds it.
func tryLock(path string) (release func(), acquired bool, err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, false, fmt.Errorf("runpusher: create the pusher lock directory: %w", err)
	}
	held, acquired, err := lock.TryAcquireWriteLock(path)
	if err != nil || !acquired {
		return nil, false, err
	}
	return func() { _ = held.Release() }, true, nil
}

// pauseState is what the pause record says of the push of one pair.
type pauseState struct {
	// holds reports a live Bolt hold of the run, which holds every push of the pair.
	// The hold's hand-over pushes the run's tips to origin, or the hold lifts and the pusher starts again.
	holds bool
	// runPaused reports a live pause of the run, its own or the hub's.
	// It stops the run's agents and leaves its push going, so its commits still reach origin.
	runPaused bool
}

// readPause reads what the pause record says of the push of the pair t.
func readPause(t Target) (pauseState, error) {
	geometry, err := hubgeom.PauseGeometry(t.Location)
	if err != nil {
		return pauseState{}, fmt.Errorf("runpusher: read the pause geometry of %s: %w", t.Location.WorktreePath(), err)
	}
	record, err := pauserecord.Read(geometry.RecordPath)
	if err != nil {
		return pauseState{}, fmt.Errorf("runpusher: read the pause record: %w", err)
	}
	coverage := record.CoverageOf(geometry.Slug, time.Now())
	return pauseState{holds: coverage.Held, runPaused: coverage.Covered}, nil
}

// handedOver reports whether this machine's hand-over mark names the run of the pair t.
func handedOver(t Target) (bool, error) {
	_, found, err := fabricengine.ReadHandOverMark(t.Location.HubPath, t.Slug)
	return found, err
}

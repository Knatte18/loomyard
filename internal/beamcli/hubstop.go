// hubstop.go implements `lym beam stop --all`: the detached re-start of the caller's process,
// and the sequence the detached process runs to take the hub down on this machine.

package beamcli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/actioncli"
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gatecli"
	"github.com/Knatte18/loomyard/internal/hibernatecli"
	"github.com/Knatte18/loomyard/internal/hibernateengine"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedcli"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/tendercli"
	"github.com/Knatte18/loomyard/internal/tenderengine"
	"github.com/spf13/cobra"
)

const (
	// stopPauseCaller is the caller label of the hub pause entry the hub stop adds.
	stopPauseCaller = "beam-stop"
	// stopDetachedFlag is the hidden flag the hub stop's detached process runs under.
	stopDetachedFlag = "detached"
	// farmIdleWait is how long the hub stop waits for the gate calls that use the farm listener to end.
	farmIdleWait = 30 * time.Second
	// endedRelayReleaseWait bounds the wait for an ended relay's lock to come free.
	endedRelayReleaseWait = 5 * time.Second
)

// detachedStop is the envelope of a `beam stop --all` that runs no stop itself.
type detachedStop struct {
	// PID is the detached process that was started to run the stop, zero when none was.
	PID int `json:"detached_pid,omitempty"`
	// AlreadyUnderWay names the process of the stop that was under way already, empty when there was none.
	AlreadyUnderWay string `json:"already_under_way,omitempty"`
}

// hubStopReport is the envelope of the detached `beam stop --all`: what each step of the sequence did.
type hubStopReport struct {
	// PauseOwned reports whether the stop owns a hub pause entry, added by it or left by a killed stop;
	// false when another's standing hub entry covered it.
	PauseOwned bool `json:"pause_owned"`
	// Unconfirmed names what still withheld the pause's confirmation when the stop went on without it.
	Unconfirmed string `json:"unconfirmed,omitempty"`
	// Pairs holds the down of each task pair's processes and reed session.
	Pairs []reedcli.DownReport `json:"pairs"`
	// Orchs holds the bring-down of the prime's and each beam's orch and dobby.
	Orchs []orchcli.BeamDownReport `json:"orchs"`
	// Sessions holds the down of each beam's reed session, then the prime's.
	Sessions []reedcli.DownReport `json:"sessions"`
	// Reaped holds each run process no run owned that the stop ended.
	Reaped []tenderengine.ReapedProcess `json:"reaped"`
	// PauseLifted reports whether the stop lifted the pause entry it owns;
	// false when that entry was gone, or had passed to someone who asked for a hub pause meanwhile.
	PauseLifted bool `json:"pause_lifted"`
	// Services holds each ended process that served the whole hub.
	Services []runproc.Ended `json:"services"`
	// Failures names each step that failed; the sequence goes on past every one.
	Failures []string `json:"failures"`
}

// hubStopSteps are the effects of the hub stop's sequence, one per kind of step, so its order can run over fakes.
type hubStopSteps struct {
	pause       func() (hibernateengine.HubPause, error)
	worktrees   func() (beams, tasks []*lymcwd.Location, err error)
	downSession func(location *lymcwd.Location) (reedcli.DownReport, error)
	beamDown    func(location *lymcwd.Location) (orchcli.BeamDownReport, error)
	reap        func() (tenderengine.ReapReport, error)
	lift        func(ref tenderengine.EntryRef) (tenderengine.ResumeReport, error)
	// services are the processes that serve the whole hub, in the order the stop ends or reports them.
	services []hubService
}

// hubService is a kind of process that the hub stop ends or reports once every session is down.
type hubService struct {
	// name is what a failed end names the process by, such as "the Slack relay".
	name string
	// end ends the processes and returns them, none when none runs.
	// Its error also names a process it leaves running on purpose.
	end func() ([]runproc.Ended, error)
}

// stopAll runs `beam stop --all` and prints its envelope.
// The caller's process re-starts the verb detached in the prime and prints the detached process's pid;
// the detached process runs the hub stop's sequence and prints its report.
// Either starts nothing while another hub stop is under way, and says so on the hub's terminals.
func stopAll(cmd *cobra.Command, slug string, detached bool) error {
	if slug != "" {
		return finishVerb[detachedStop](cmd, nil, fmt.Errorf("lym beam stop: a slug and --all are exclusive; way forward: drop the slug to stop the whole hub on this machine, or drop --all to stop %s alone", slug))
	}
	location, err := actingLocation(cmd, "stop")
	if err != nil {
		return finishVerb[detachedStop](cmd, nil, err)
	}
	target, err := resolveBeamTarget(location, rootSlug)
	if err != nil {
		return finishVerb[detachedStop](cmd, nil, err)
	}
	prime := target.Location
	show := showOnHubTerminals(prime)
	alreadyUnderWay := func(holder string) error {
		show("a stop of the hub is already under way")
		return finishVerb(cmd, &detachedStop{AlreadyUnderWay: holder}, nil)
	}
	if !detached {
		holder, underWay, err := orchcli.HubStopUnderWay(prime.HubPath)
		if err != nil {
			return finishVerb[detachedStop](cmd, nil, fmt.Errorf("lym beam stop --all: read whether a stop is under way: %w; way forward: fix the cause it names, then run `lym beam stop --all` again", err))
		}
		if underWay {
			return alreadyUnderWay(holder)
		}
		pid, err := spawnDetachedStop(prime)
		if err != nil {
			return finishVerb[detachedStop](cmd, nil, fmt.Errorf("lym beam stop --all: start the detached stop: %w; way forward: fix the cause it names, then run `lym beam stop --all` again", err))
		}
		return finishVerb(cmd, &detachedStop{PID: pid}, nil)
	}
	// Held until this process ends, so nothing starts an orch or a dobby meanwhile and a stop that dies holds back nothing.
	stopLock, acquired, err := acquireHubStopLock(prime.HubPath)
	if err != nil {
		show("the stop of the hub did not start: " + err.Error())
		return finishVerb[hubStopReport](cmd, nil, fmt.Errorf("lym beam stop --all: take the hub stop's lock: %w; way forward: fix the cause it names, then run `lym beam stop --all` again", err))
	}
	if !acquired {
		return alreadyUnderWay(lock.HolderNote(fabriclayout.HubStopLockPath(prime.HubPath)))
	}
	defer func() { _ = stopLock.Release() }()

	show("stopping the hub: every agent is asked to pause, then everything ends")
	report := runHubStop(prime, hubStopStepsFor(cmd.Context(), prime, os.Getenv(agentname.StrandNameEnv), &stopProgress{show: show}))
	logger.Info("beam: the hub stop ended", "pause_owned", report.PauseOwned, "unconfirmed", report.Unconfirmed,
		"pause_lifted", report.PauseLifted, "services", report.Services, "failures", report.Failures)
	if len(report.Failures) > 0 {
		return finishVerb(cmd, &report, fmt.Errorf("lym beam stop --all: steps failed: %s; way forward: fix the cause each names, then run `lym beam stop --all` again", strings.Join(report.Failures, "; ")))
	}
	return finishVerb(cmd, &report, nil)
}

// acquireHubStopLock takes the lock a stop of the hub at hub holds while it runs.
// It reports false when another stop holds it.
func acquireHubStopLock(hub string) (*lock.FileLock, bool, error) {
	path := fabriclayout.HubStopLockPath(hub)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, false, err
	}
	return lock.AcquireWriteLockWithin(path, lock.ProbeGrace)
}

// detachedStopCommand builds the command that runs `lym beam stop --all --detached` from exe, working in prime's anchor.
// The detached process resolves its location strictly from its working directory, so it starts at the anchor.
func detachedStopCommand(exe string, prime *lymcwd.Location) *exec.Cmd {
	cmd := exec.Command(exe, "beam", "stop", "--all", "--"+stopDetachedFlag)
	cmd.Dir = prime.AnchorPath()
	return cmd
}

// spawnDetachedStop starts `lym beam stop --all` detached in a session of its own, working in prime's anchor.
// It returns the process's pid.
// The process outlives its caller and every reed session, the caller's own included.
func spawnDetachedStop(prime *lymcwd.Location) (int, error) {
	exe, err := selfexec.LymBinary()
	if err != nil {
		return 0, err
	}
	cmd := detachedStopCommand(exe, prime)
	proc.Detach(cmd)
	// Leave stdin/stdout/stderr nil so no handles are inherited from the parent.
	if err := cmd.Start(); err != nil {
		logger.Warn("beam: the detached hub stop did not start", "exe", exe, "args", cmd.Args[1:], "dir", cmd.Dir, "error", err)
		return 0, err
	}
	proc.Reap(cmd)
	logger.Info("beam: spawned the detached hub stop", "exe", exe, "args", cmd.Args[1:], "dir", cmd.Dir, "pid", cmd.Process.Pid)
	return cmd.Process.Pid, nil
}

// hubStopStepsFor wires the hub stop's steps over the hub of prime.
// requester is the strand the stop was asked from; the pause's confirmation leaves its session out when it is an orch's.
// progress shows what the pause waits for.
func hubStopStepsFor(ctx context.Context, prime *lymcwd.Location, requester string, progress *stopProgress) hubStopSteps {
	tender := func() (tenderengine.Deps, error) {
		deps, _, err := tendercli.HubDeps(prime, stopPauseCaller)
		return deps, err
	}
	return hubStopSteps{
		pause: func() (hibernateengine.HubPause, error) {
			paused, err := hibernatecli.PauseHub(prime, stopPauseCaller, requester, progress.waitsFor)
			progress.show("stopping the hub: ending every session now")
			return paused, err
		},
		worktrees: func() ([]*lymcwd.Location, []*lymcwd.Location, error) { return hubStopWorktrees(prime) },
		downSession: func(location *lymcwd.Location) (reedcli.DownReport, error) {
			return reedcli.DownWorktree(ctx, location)
		},
		beamDown: orchcli.BeamDown,
		reap: func() (tenderengine.ReapReport, error) {
			deps, err := tender()
			if err != nil {
				return tenderengine.ReapReport{}, err
			}
			return tenderengine.Reap(deps)
		},
		lift: func(ref tenderengine.EntryRef) (tenderengine.ResumeReport, error) {
			deps, err := tender()
			if err != nil {
				return tenderengine.ResumeReport{}, err
			}
			return tenderengine.Lift(deps, ref)
		},
		services: hubServicesOf(prime),
	}
}

// hubServicesOf returns the processes that serve the whole hub of prime, in the order the hub stop ends them.
// The last entry ends nothing: its error names the actions that still run.
func hubServicesOf(prime *lymcwd.Location) []hubService {
	return []hubService{
		{"the Slack relay", func() ([]runproc.Ended, error) { return stopRelayAndAwaitLock(prime.HubPath) }},
		{"the pushers", func() ([]runproc.Ended, error) { return runpusher.EndSpawned(prime.HubPath) }},
		// The relay's creel calls would start the daemon again, so the daemon ends after the relay.
		{"the creel daemon", func() ([]runproc.Ended, error) { return creelcli.StopHubDaemon(prime) }},
		// The events the daemon records start the board's pusher, so the pushers are ended again after it.
		{"the pushers started meanwhile", func() ([]runproc.Ended, error) { return endPushersAndAwaitLocks(prime.HubPath) }},
		{"the gate farm's listener", func() ([]runproc.Ended, error) { return gatecli.StopFarmListener(prime, farmIdleWait) }},
		{"the scripts of running actions", func() ([]runproc.Ended, error) { return nil, reportRunningActions(prime) }},
	}
}

// reportRunningActions returns an error that names each action of the hub of prime that still runs, nil when none does.
// It ends none of them.
func reportRunningActions(prime *lymcwd.Location) error {
	slugs, err := actioncli.RunningActions(prime)
	if err != nil {
		return err
	}
	var running []error
	for _, slug := range slugs {
		running = append(running, fmt.Errorf("the action %s still runs and is left running, since a script cut short leaves its work half done; way forward: let it end, or end it with `lym action stop %s`", slug, slug))
	}
	return errors.Join(running...)
}

// stopRelayAndAwaitLock ends the relay of the hub at hub and returns what it ended, once the relay's lock is free.
// A lock still held some seconds later is an error.
func stopRelayAndAwaitLock(hub string) ([]runproc.Ended, error) {
	ended, err := slackengine.StopRelay(slackengine.Geometry{RunProcDir: fabriclayout.RunProcDir(hub)}, os.Getpid())
	if err != nil {
		return ended, err
	}
	lockPath := filepath.Join(fabriclayout.HubScratchDir(hub), lymdirs.SlackDirName, slackengine.RelayLockFileName)
	if held, err := lock.Held(lockPath); err != nil || !held {
		return ended, err
	}
	// A process reads as gone once its main thread has exited, while its other threads may still hold the lock.
	freed, free, err := lock.AcquireWriteLockWithin(lockPath, endedRelayReleaseWait)
	if err != nil {
		return ended, err
	}
	if !free {
		return ended, fmt.Errorf("%s is still held after the relay's end (%s)", lockPath, lock.HolderNote(lockPath))
	}
	return ended, freed.Release()
}

// endPushersAndAwaitLocks ends the pushers of the hub at hub and returns what it ended.
// It waits for every pusher lock of the hub to come free, and a lock that stays held is an error.
func endPushersAndAwaitLocks(hub string) ([]runproc.Ended, error) {
	ended, err := runpusher.EndSpawned(hub)
	return ended, errors.Join(err, runpusher.AwaitPusherLocks(hub))
}

// hubStopWorktrees lists the hub's beams and task pairs on this machine, whoever owns each.
// The prime, a prunable worktree and one still being created are in neither list.
// A pair that cannot be read is in neither list either:
// the returned error names it, and the beams and tasks that read are returned beside it.
func hubStopWorktrees(prime *lymcwd.Location) (beams, tasks []*lymcwd.Location, err error) {
	pairs, err := orchcli.ListHubPairs(prime)
	if err != nil {
		return nil, nil, err
	}
	return pairs.Beams, pairs.Tasks, errors.Join(pairs.Unreadable...)
}

// runHubStop takes the hub of prime down on this machine, whoever owns each worktree, and returns what it did.
// It pauses the hub and confirms the pause.
// It takes down the prime's and each beam's orch and dobby.
// It downs each task pair's processes and reed session, and the beams' reed sessions.
// It then ends the run processes no run owns, lifts the pause entry it owns, and downs the prime's reed session.
// It ends the processes that serve the whole hub last.
// The script of a running action is left running and named as a failed step.
// Another's hub entry that stood before it covers the stop and stays.
// It goes on past an unconfirmed pause, naming what withheld it, and past every failed step, naming each.
func runHubStop(prime *lymcwd.Location, steps hubStopSteps) hubStopReport {
	report := hubStopReport{
		Pairs: []reedcli.DownReport{}, Orchs: []orchcli.BeamDownReport{}, Sessions: []reedcli.DownReport{},
		Reaped: []tenderengine.ReapedProcess{}, Services: []runproc.Ended{}, Failures: []string{},
	}
	failed := func(step string, err error) {
		logger.Warn("beam: a step of the hub stop failed; the stop goes on", "step", step, "error", err)
		report.Failures = append(report.Failures, step+": "+err.Error())
	}
	downSession := func(location *lymcwd.Location, into *[]reedcli.DownReport) {
		down, err := steps.downSession(location)
		if err != nil {
			failed("down the reed session of "+location.WorktreeName, err)
			return
		}
		*into = append(*into, down)
	}

	paused, err := steps.pause()
	if err != nil {
		failed("pause the hub", err)
	}
	report.PauseOwned = paused.Owned != nil
	switch paused.Outcome {
	case hibernateengine.ConfirmationTimedOut:
		report.Unconfirmed = paused.Withheld
	case hibernateengine.ConfirmationLifted:
		report.Unconfirmed = "the hub pause was lifted before it was confirmed"
	}

	beams, tasks, err := steps.worktrees()
	if err != nil {
		failed("list the hub's worktrees", err)
	}
	// The dobbies go first: one that outlives a task pair's batten step loop records that batten run as failed.
	for _, worktree := range append([]*lymcwd.Location{prime}, beams...) {
		down, err := steps.beamDown(worktree)
		report.Orchs = append(report.Orchs, down)
		if err != nil {
			failed("take down the orch and dobby of "+worktree.WorktreeName, err)
		}
	}
	for _, task := range tasks {
		downSession(task, &report.Pairs)
	}
	for _, beam := range beams {
		downSession(beam, &report.Sessions)
	}
	reaped, err := steps.reap()
	report.Reaped = append(report.Reaped, reaped.Ended...)
	if err != nil {
		failed("end the run processes no run owns", err)
	}
	// A pause lifted before its confirmation was lifted by the operator; there is no entry left for the stop to lift.
	if paused.Owned != nil && paused.Outcome != hibernateengine.ConfirmationLifted {
		lifted, err := steps.lift(*paused.Owned)
		if err != nil {
			failed("lift the stop's own pause entry", err)
		}
		report.PauseLifted = err == nil && len(lifted.Resumed) > 0
	}
	downSession(prime, &report.Sessions)
	// The sessions and the lift start some of these, so none is ended before them.
	for _, service := range steps.services {
		ended, err := service.end()
		report.Services = append(report.Services, ended...)
		if err != nil {
			failed("end "+service.name, err)
		}
	}
	return report
}

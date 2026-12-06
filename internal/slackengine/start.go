// start.go starts and stops the relay.
// It holds the double-fork spawn and the restart-capped starts the hub's records call for.
// It also holds the wait for a started relay's first read.

package slackengine

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
)

// StartOutcome is how a start of the relay ended.
type StartOutcome string

const (
	// OutcomeStarted means the relay was down and a start spawned it.
	OutcomeStarted StartOutcome = "started"
	// OutcomeLive means the relay was already running.
	OutcomeLive StartOutcome = "live"
	// OutcomeNotConfigured means the machine has no token or the hub no setup, so no relay was started.
	OutcomeNotConfigured StartOutcome = "not-configured"
	// OutcomeForwardingOff means no orch of the hub has its slack button on, so no relay was started.
	OutcomeForwardingOff StartOutcome = "forwarding-off"
	// OutcomeTerminal means the presence is terminal, so a start made while the operator is away started nothing.
	OutcomeTerminal StartOutcome = "terminal"
	// OutcomeWaiting means a start made while the operator is away came before the next restart is due.
	OutcomeWaiting StartOutcome = "waiting"
	// OutcomeGaveUp means the relay died young too many starts in a row, so starts made while away spawn no more.
	OutcomeGaveUp StartOutcome = "gave-up"
)

const (
	// relayHealthyLifetime is how long a spawned relay must have lived for its spawn to count as healthy.
	relayHealthyLifetime = 10 * time.Minute
	// maxStartFailures is how many starts in a row may end in a relay that lived under relayHealthyLifetime.
	// Once that many have, starts made while the operator is away stop.
	maxStartFailures = 5
	// startBackoffBase is the wait before the next restart after a spawn, doubled for each counted failure.
	startBackoffBase = time.Minute
	// ReparentBound is how long a relay started with `--after` waits for its start process to exit.
	ReparentBound = 30 * time.Second
	// FirstReadBound is how long a start waits for the relay's first creel read.
	FirstReadBound = 30 * time.Second
)

// ErrSpawnUnderTest is what the spawn returns in a test binary, where starting the running binary would run the test suite again.
var ErrSpawnUnderTest = errors.New("slackengine: no relay spawned under test")

// starter starts the relay through its seams: how a process is spawned, the clock and the process's own id.
type starter struct {
	// spawn runs the lym binary with args from the hub's directory, detached in a new session;
	// with wait set it waits for the process to exit.
	spawn func(geom Geometry, args []string, wait bool) error
	clock Clock
	pid   func() int
	// inside reports whether the process runs inside a closed area; nil reads as outside.
	inside func() (bool, error)
	// relay asks the area's supervisor to carry out action on the relay.
	relay func(action string) error
	// status asks the area's supervisor for the relay's status; a nil seam leaves every judgement to the supervisor.
	status func() (AreaStatus, error)
	// startCreel starts the hub's creel daemon when none runs; only a start inside a closed area calls it.
	startCreel func() error
}

// productionStarter returns the starter that spawns real processes, and inside an area asks its supervisor instead.
// primeName is the prime worktree's name, which a start through the supervisor carries.
func productionStarter(primeName string) starter {
	return starter{
		spawn: spawnDetached, clock: SystemClock{}, pid: os.Getpid,
		inside: insideArea,
		relay: func(action string) error {
			argument := ""
			if action == areaengine.RelayActionStart {
				argument = primeName
			}
			_, err := askAreaSupervisor(action, argument)
			return err
		},
		status: func() (AreaStatus, error) {
			status, _, err := StatusFromArea()
			return status, err
		},
	}
}

// insideArea reports whether the process runs inside a closed area.
func (s starter) insideArea() (bool, error) {
	if s.inside == nil {
		return false, nil
	}
	return s.inside()
}

// relayArgs returns the arguments of a relay process for the hub and prime, followed by extra.
func relayArgs(geom Geometry, primeName string, extra ...string) []string {
	return append([]string{"slack", "relay", "--hub-path", geom.HubPath, "--prime", primeName}, extra...)
}

// spawnDetached starts the lym binary with args in a new session, with its output appended to the relay log.
// With wait set it waits for the process, the intermediate of a double fork, which exits at once;
// without it the process is released to run on as the relay.
// It logs the spawn and returns ErrSpawnUnderTest, starting nothing, in a test binary.
func spawnDetached(geom Geometry, args []string, wait bool) error {
	if testing.Testing() {
		return ErrSpawnUnderTest
	}
	if err := os.MkdirAll(filepath.Dir(geom.LogPath), privateDirMode); err != nil {
		return fmt.Errorf("slack: create the relay log directory: %w", err)
	}
	logFile, err := os.OpenFile(geom.LogPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("slack: open the relay log %s: %w", geom.LogPath, err)
	}
	defer logFile.Close()
	cmd := exec.Command(geom.LymExecutable, args...)
	cmd.Dir = geom.HubPath
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		logger.Warn("slackengine: spawn failed", "exe", geom.LymExecutable, "args", args, "dir", geom.HubPath, "error", err)
		return err
	}
	logger.Info("slackengine: spawned relay process", "exe", geom.LymExecutable, "args", args, "dir", geom.HubPath, "pid", cmd.Process.Pid, "wait", wait)
	if wait {
		return cmd.Wait()
	}
	return cmd.Process.Release()
}

// EnsureRelay starts the hub's relay when it is not running, and answers how that went.
// It starts nothing for a machine with no token or a hub with no setup file.
// It also starts nothing while no orch of the hub has its slack button on, so the relay runs only for a pressed button.
// It ignores the restart cap and resets it, so the operator's start and a prime's bring-up always start the relay.
// primeName is the prime worktree's name, which rides the relay's arguments.
// Inside a closed area the area's supervisor starts the relay.
// There startCreel first starts the hub's creel daemon while some orch's button is on, unless the hub is not configured.
func EnsureRelay(geom Geometry, primeName string, startCreel func() error) (StartOutcome, error) {
	s := productionStarter(primeName)
	s.startCreel = startCreel
	return s.ensure(geom, primeName, false)
}

// EnsureRelayWhileAway starts the hub's relay on the prime dobby's tick, and only while the presence is slack.
// A relay that is down before its next restart is due answers OutcomeWaiting.
// A relay that died young too many starts in a row answers OutcomeGaveUp.
// It stays down until a start without the away gate resets the restart cap.
// Inside a closed area startCreel starts the hub's creel daemon as it does for EnsureRelay.
// It starts none under a presence other than slack.
func EnsureRelayWhileAway(geom Geometry, primeName string, startCreel func() error) (StartOutcome, error) {
	s := productionStarter(primeName)
	s.startCreel = startCreel
	return s.ensure(geom, primeName, true)
}

// RelayLive reports whether a relay runs for the hub: its lock is held.
// A free lock is released again at once.
func RelayLive(geom Geometry) (bool, error) {
	if _, err := os.Stat(filepath.Dir(geom.LockPath)); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	held, acquired, err := lock.TryAcquireWriteLock(geom.LockPath)
	if err != nil {
		return false, err
	}
	if !acquired {
		return true, nil
	}
	return false, held.Release()
}

// StopRelay ends the hub's relay and the processes below it through the run-process records.
// It spares callerPID and its ancestors.
// Inside a closed area it asks the area's supervisor to end the relay, signals nothing and names no ended process.
func StopRelay(geom Geometry, callerPID int) ([]runproc.Ended, error) {
	s := productionStarter("")
	inside, err := s.insideArea()
	if err != nil {
		return nil, err
	}
	if inside {
		return nil, s.relay(areaengine.RelayActionStop)
	}
	return runproc.EndRole(geom.RunProcDir, runproc.HubOwner, runproc.RoleSlackRelay, callerPID)
}

// SpawnRelayFromIntermediate is the intermediate process's step of a double fork:
// it starts the relay detached in a new session and returns without waiting on it.
// The relay is then reparented out of the starter's tree, and out of any pane's, whoever started it.
func SpawnRelayFromIntermediate(geom Geometry, primeName string) error {
	return productionStarter(primeName).spawnRelay(geom, primeName)
}

// spawnRelay starts the relay, told its intermediate's pid, and does not wait on it.
func (s starter) spawnRelay(geom Geometry, primeName string) error {
	return s.spawn(geom, relayArgs(geom, primeName, "--after", strconv.Itoa(s.pid())), false)
}

// ensure starts the relay when it is down.
// A machine missing either token or a hub with no setup file answers OutcomeNotConfigured.
// A hub with no orch whose slack button is on answers OutcomeForwardingOff, and a live relay OutcomeLive.
// With whileAway, any presence but slack answers OutcomeTerminal and starts nothing;
// a relay down before its next restart is due answers OutcomeWaiting.
// Each due start judges the relay its previous start spawned by how long it lived:
// its last-healthy time minus the spawn time.
// A relay under relayHealthyLifetime counts one failure, and one at or over it resets the count;
// reaching maxStartFailures in a row answers OutcomeGaveUp and spawns nothing.
// Before it spawns, it records the spawn time and the next restart time.
// The restart comes one minute after the spawn, doubled for each counted failure.
// A spawn that fails to start still leaves both behind.
// A start without whileAway resets the count first.
// Inside a closed area the start goes through ensureThroughArea instead.
func (s starter) ensure(geom Geometry, primeName string, whileAway bool) (StartOutcome, error) {
	inside, err := s.insideArea()
	if err != nil {
		return "", err
	}
	if inside {
		return s.ensureThroughArea(geom, whileAway)
	}
	credentials, err := ReadCredentials(geom.TokenPath)
	if err != nil {
		return "", err
	}
	_, setupFound, err := ReadSetup(geom.SetupPath)
	if err != nil {
		return "", err
	}
	if len(credentials.Missing()) > 0 || !setupFound {
		return OutcomeNotConfigured, nil
	}
	forwarding, err := ReadForwarding(geom.ForwardingPath)
	if err != nil {
		return "", err
	}
	if len(forwarding) == 0 {
		return OutcomeForwardingOff, nil
	}
	if whileAway {
		presence, err := ReadPresence(geom.PresencePath)
		if err != nil {
			return "", err
		}
		if presence != PresenceSlack {
			return OutcomeTerminal, nil
		}
	}
	live, err := RelayLive(geom)
	if err != nil {
		return "", err
	}
	if live {
		return OutcomeLive, nil
	}

	now := s.clock.Now()
	failures := 0
	if whileAway {
		current, _, err := ReadRelayState(geom)
		if err != nil {
			return "", err
		}
		if current.StartFailures >= maxStartFailures {
			return OutcomeGaveUp, nil
		}
		if now.Before(current.NextStartAt) {
			return OutcomeWaiting, nil
		}
		failures = current.StartFailures
		if !current.LastSpawnAt.IsZero() {
			if lifetime(current) < relayHealthyLifetime {
				failures++
			} else {
				failures = 0
			}
		}
		if failures >= maxStartFailures {
			return OutcomeGaveUp, updateRelayState(geom, func(relayState *RelayState) { relayState.StartFailures = failures })
		}
	}
	if err := updateRelayState(geom, func(relayState *RelayState) {
		relayState.StartFailures = failures
		relayState.LastSpawnAt = now
		relayState.NextStartAt = now.Add(startBackoffBase << failures)
	}); err != nil {
		return "", err
	}
	if err := s.spawn(geom, relayArgs(geom, primeName, "--fork"), true); err != nil {
		return "", fmt.Errorf("slack: start the relay: %w", err)
	}
	return OutcomeStarted, nil
}

// ensureThroughArea has the area's supervisor start the relay, and spawns nothing.
// It asks for no start while no orch of the hub has its button on.
// By the supervisor's status it asks for none for a hub that is not configured, or for a live relay.
// With whileAway it asks for none under any presence but slack.
// It applies no restart cap.
// While some orch's button is on it first starts the hub's creel daemon, even for a live relay.
// It starts none for a hub that is not configured, nor with whileAway under any presence but slack.
// The relay runs outside the area, where no process may start an area hub's daemon,
// so its creel reads wait on a daemon a process inside the area started.
func (s starter) ensureThroughArea(geom Geometry, whileAway bool) (StartOutcome, error) {
	forwarding, err := ReadForwarding(geom.ForwardingPath)
	if err != nil {
		return "", err
	}
	var status AreaStatus
	if s.status != nil {
		status, err = s.status()
		if err != nil {
			return "", err
		}
		switch {
		case !status.Configured:
			return OutcomeNotConfigured, nil
		case whileAway && status.Presence != PresenceSlack:
			return OutcomeTerminal, nil
		}
	}
	if len(forwarding) > 0 {
		if err := s.startCreel(); err != nil {
			return "", fmt.Errorf("slack: start the hub's creel daemon for the relay outside the area: %w", err)
		}
	}
	if status.Live {
		return OutcomeLive, nil
	}
	if len(forwarding) == 0 {
		return OutcomeForwardingOff, nil
	}
	if err := s.relay(areaengine.RelayActionStart); err != nil {
		return "", fmt.Errorf("slack: start the relay: %w", err)
	}
	return OutcomeStarted, nil
}

// lifetime returns how long the relay of the last spawn lived: its last-healthy time minus the spawn time.
// A last-healthy time that is missing or not after the spawn reads as zero.
func lifetime(relayState RelayState) time.Duration {
	if !relayState.LastSlackOK.After(relayState.LastSpawnAt) {
		return 0
	}
	return relayState.LastSlackOK.Sub(relayState.LastSpawnAt)
}

// relayRunning reports whether the process the relay state names is running:
// its pid is alive and, when a start time is recorded, still has it.
func relayRunning(relayState RelayState) bool {
	if relayState.PID <= 0 || !proc.IsRunning(relayState.PID) {
		return false
	}
	if relayState.StartTime == "" {
		return true
	}
	startTime, ok := proc.StartTime(relayState.PID)
	return ok && startTime == relayState.StartTime
}

// AwaitFirstRead waits until the relay the state names is running and has made its first creel read.
// It reads the state once a second and returns an error once bound has passed.
// The refusal names the running relay's recorded first-read refusal, or the relay log when it recorded none.
// A state whose relay is gone counts as not yet written, whatever refusal it records, since it belongs to an earlier relay.
func AwaitFirstRead(geom Geometry, clock Clock, bound time.Duration) error {
	return AwaitFirstReadOf(func() (AreaStatus, error) {
		relayState, found, err := ReadRelayState(geom)
		if err != nil {
			return AreaStatus{}, err
		}
		return firstReadStatus(relayState, found), nil
	}, geom.LogPath, clock, bound)
}

// AwaitFirstReadOf waits until status reports the running relay's first creel read.
// It asks once a second and returns an error once bound has passed.
// The error names the refusal status reports, or the relay log at logPath when it reports none.
func AwaitFirstReadOf(status func() (AreaStatus, error), logPath string, clock Clock, bound time.Duration) error {
	const wayForward = "way forward: fix what it names, then run `lym slack away` again; the relay keeps its lock and retries"
	started := clock.Now()
	for {
		current, err := status()
		if err != nil {
			return err
		}
		if current.FirstRead {
			return nil
		}
		if clock.Now().Sub(started) >= bound {
			if current.FirstReadRefusal != "" {
				return fmt.Errorf("slack: the relay's first creel read was refused: %s; %s", current.FirstReadRefusal, wayForward)
			}
			return fmt.Errorf("slack: the relay made no first creel read within %s; its log %s says why; %s", bound, logPath, wayForward)
		}
		<-clock.After(time.Second)
	}
}

// firstReadStatus returns the first-read fields of the status of the relay the state describes.
// A state whose relay is gone counts as not yet written, since it belongs to an earlier relay.
func firstReadStatus(relayState RelayState, found bool) AreaStatus {
	if !found || !relayRunning(relayState) {
		return AreaStatus{}
	}
	return AreaStatus{FirstRead: !relayState.FirstReadAt.IsZero(), FirstReadRefusal: relayState.FirstReadRefusal}
}

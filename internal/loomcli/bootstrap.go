// bootstrap.go holds the session bootstrap's pure decisions about spawning a driver and waiting for it.
// It also holds the strand lookups and actions, the status strand's command and spec, and the envelope fields.

package loomcli

import (
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/statuspane"
)

// statusStrandDisplayName is the status strand's stable identity, an explicit role.
// Every add and every lookup must use this exact constant:
// only one strand may hold the role, and a repeated bootstrap must find the pane an earlier one created.
const statusStrandDisplayName = loomengine.LoomStatusStrandName

// statusStrandOrder is the status strand's overview order key, one place after the runs strand's,
// so the checklist window sits right after the beam overview.
const statusStrandOrder = orchcli.RunsStrandOrder + 1

// statusStrandAddSpec returns the add spec for the status strand's pane, which runs cmd.
// The pane goes in an overview window titled title, ordered after the runs strand's window when the session has one.
// The window button takes the plain style.
// The spec leaves `IfAbsent` false: the choice to keep, replace or add the strand is made before the add.
func statusStrandAddSpec(cmd, title string) reedengine.AddSpec {
	return reedengine.AddSpec{
		NameOverride: statusStrandDisplayName,
		Cmd:          cmd,
		Display:      render.Display{Anchor: render.AnchorOverview, Order: statusStrandOrder, Title: title},
	}
}

// driverStrandDisplayName is the stable identity of the loom driver session's own strand.
// Its value must never vary.
const driverStrandDisplayName = loomengine.LoomDriverStrandName

// mustSpawnDriver reports whether the bootstrap must spawn a new driver.
// It needs all three signals, or a second driver can start beside a live one.
// `lym loom step` typed by hand against an `llm`-seeded run holds the run lock but has no driver strand.
// A live loom driver session holds no run lock between two `lym shed step` commands.
// A Go driver holds the driver lock for its whole life but the run lock only inside a step,
// so the driver lock alone tells a settling Go driver from a dead one.
// Probe both locks without blocking and release them at once:
// a lock held here cannot be told from the driver it checks for.
func mustSpawnDriver(runLockHeld, driverLockHeld, driverStrandLive bool) bool {
	return !runLockHeld && !driverLockHeld && !driverStrandLive
}

// startEnvelopeFields builds the success envelope `lym loom start` prints:
// the run's driver, slug, resolved run id, and status file.
func startEnvelopeFields(driver, slug, runID, statusFile string) map[string]any {
	return map[string]any{
		"driver":      driver,
		"slug":        slug,
		"run_id":      runID,
		"status_file": statusFile,
	}
}

// awaitRunLockResult is the four-way outcome of waiting for a just-spawned driver to take its lock.
type awaitRunLockResult int

const (
	// awaitRunLockReady means the lock the handshake waits on was observed held: a driver has taken it and is running.
	awaitRunLockReady awaitRunLockResult = iota
	// awaitRunLockChildDied means the spawned child process exited:
	// it did so before the lock was ever observed held.
	awaitRunLockChildDied
	// awaitRunLockHalted means the child is still alive and has never been observed holding the lock,
	// but the machine's own persisted state has already left running: the driver's phase-machine pass is over,
	// and the process is alive only for post-run bookkeeping.
	awaitRunLockHalted
	// awaitRunLockDeadline means none of the above happened within the attempt budget.
	awaitRunLockDeadline
)

// awaitRunLock waits for the just-spawned driver to take the lock lockHeld reads, and returns how the wait ended.
// alive reports whether the driver process still runs, and halted whether the run's persisted state has left running.
// It checks at most attempts times, and wait pauses between two checks.
// A held lock wins over an exited driver, so a driver that takes the lock and exits at once is still ready.
// halted ranks last, since it is also true of a status file a wedged driver never touched.
func awaitRunLock(lockHeld func() (bool, error), alive func() bool, halted func() bool, wait func(), attempts int) (awaitRunLockResult, error) {
	for i := 0; i < attempts; i++ {
		held, err := lockHeld()
		if err != nil {
			return awaitRunLockDeadline, err
		}
		if held {
			return awaitRunLockReady, nil
		}
		if !alive() {
			return awaitRunLockChildDied, nil
		}
		if halted() {
			return awaitRunLockHalted, nil
		}
		wait()
	}
	return awaitRunLockDeadline, nil
}

// handshakeDisposition is whether the session bootstrap proceeds or refuses after the handshake.
type handshakeDisposition int

const (
	// handshakeProceed means the bootstrap proceeds to its success envelope.
	handshakeProceed handshakeDisposition = iota
	// handshakeRefuse means the bootstrap reports a failure on the envelope.
	handshakeRefuse
)

// dispositionForHandshake returns whether the bootstrap proceeds or refuses for the outcome of its wait
// for the spawned `lym loom drive` to take its driver lock.
// A driver that exited, or whose run halted, before it was seen holding the lock proceeds:
// a fast halt, as on a blocked Preflight or an exhausted bounce budget, is a halted task, not a failed bootstrap.
// awaitRunLockHalted also comes on the first check of every resume of a halted run,
// whose status file reads halted until the new driver rewrites it.
// Only awaitRunLockDeadline refuses: the driver is wedged or slow to start, and may still take the lock,
// so the refusal is retryable and leaves it running.
func dispositionForHandshake(result awaitRunLockResult) handshakeDisposition {
	switch result {
	case awaitRunLockReady, awaitRunLockChildDied, awaitRunLockHalted:
		return handshakeProceed
	default:
		return handshakeRefuse
	}
}

// driverStartingRefusal returns the message and envelope fields of a refused handshake:
// the spawned driver is still alive without its driver lock.
// The fields mark the refusal as retryable by kind, and the message names the driver log at driverLogPath.
func driverStartingRefusal(driverLogPath string) (string, map[string]any) {
	message := "loom: the driver is alive but has not taken its driver lock yet; way forward: transient, " +
		"`lym loom status` shows the run once the driver holds it; if the driver exits without it, " +
		driverLogPath + " says why and `lym loom start` starts it again"
	return message, map[string]any{"kind": shedrun.StartDriverStartingKind}
}

// findStatusStrand returns the first strand in strands that the given name addresses:
// the strand's full name or its role segment.
func findStatusStrand(strands []reedengine.StrandStatus, name string) (reedengine.StrandStatus, bool) {
	for _, s := range strands {
		if agentname.Matches(s.Name, name) {
			return s, true
		}
	}
	return reedengine.StrandStatus{}, false
}

// findDriverStrand returns the first loom driver strand.
func findDriverStrand(strands []reedengine.StrandStatus) (reedengine.StrandStatus, bool) {
	for _, s := range strands {
		if loomengine.IsDriverStrand(s.Name) {
			return s, true
		}
	}
	return reedengine.StrandStatus{}, false
}

// statusStrandAction is what the bootstrap must do about the status strand.
type statusStrandAction int

const (
	// statusStrandKeep means a live status strand is already present; add nothing.
	statusStrandKeep statusStrandAction = iota
	// statusStrandAdd means no strand carries the status strand's name; add one.
	statusStrandAdd
	// statusStrandReplace means a strand carries the name but is not live;
	// remove that stale entry first, then add.
	statusStrandReplace
)

// resolveStatusStrandAction decides what the bootstrap owes the status strand, from the tracked strands.
// It returns the action and the matched strand's GUID, empty for statusStrandAdd.
// A live strand is kept only when sidecar names its GUID and equals current;
// with a missing, unreadable or otherwise mismatched sidecar it may run a different lym build, so it is replaced.
// A strand stays tracked after its pane is gone, as after a reboot, a crash or `tmux kill-server`.
// Such a dead entry is replaced, since an add under the role it still holds is refused.
func resolveStatusStrandAction(strands []reedengine.StrandStatus, sidecar *statuspane.Sidecar, current statuspane.BuildIdentity) (statusStrandAction, string) {
	strand, found := findStatusStrand(strands, statusStrandDisplayName)
	switch {
	case !found:
		return statusStrandAdd, ""
	case statuspane.StrandCurrent(strand.Live, strand.GUID, sidecar, current):
		return statusStrandKeep, strand.GUID
	default:
		return statusStrandReplace, strand.GUID
	}
}

// driverStrandAction is what the bootstrap must do about the loom driver session's own strand.
type driverStrandAction int

const (
	// driverStrandNone means no strand carries the driver strand's name: nothing to remove.
	driverStrandNone driverStrandAction = iota
	// driverStrandLive means a strand carries the name and is live: a driver is already running,
	// so a second one must not be launched.
	driverStrandLive
	// driverStrandDead means a strand carries the name but is not live:
	// the corpse must be removed before a relaunch, since it still holds the role the relaunch's add needs.
	driverStrandDead
	// driverStrandRetiring means a strand carries the name, is live and is marked retiring:
	// `reed remove --detach` already asked to remove it, so it is to be replaced, not adopted.
	driverStrandRetiring
)

// resolveDriverStrandAction decides what the bootstrap owes the driver strand, from reed's tracked strands.
// It returns the action and the matched strand's GUID, empty for driverStrandNone.
// It removes nothing.
func resolveDriverStrandAction(strands []reedengine.StrandStatus) (driverStrandAction, string) {
	strand, found := findDriverStrand(strands)
	switch {
	case !found:
		return driverStrandNone, ""
	case strand.Live && strand.Retiring:
		return driverStrandRetiring, strand.GUID
	case strand.Live:
		return driverStrandLive, strand.GUID
	default:
		return driverStrandDead, strand.GUID
	}
}

// statusStrandCmd returns the command line the status strand's pane runs:
// `exe` invoked with the quoted words `loom` and `checklist`, in the syntax of sh.
func statusStrandCmd(sh shell.Shell, exe string) string {
	return sh.Invoke(exe) + " " + sh.Quote("loom") + " " + sh.Quote("checklist")
}

// probe.go checks the multiplexer binary's surface:
// its `list-commands` output against the required subcommands, and on Windows its `-V` version against psmux's floor.

package reedengine

import (
	"fmt"
	"math/rand/v2"
	"os"
	"runtime"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
)

// CapabilityError reports that the multiplexer binary lacks the minimum surface reed needs:
// a version below the floor, or a missing required subcommand.
type CapabilityError struct {
	Reason string
}

// Error implements error and returns Reason.
func (e *CapabilityError) Error() string {
	return e.Reason
}

// requiredSubcommands lists the tmux subcommands the engine issues.
// A multiplexer whose list-commands output omits any of them is unusable.
var requiredSubcommands = []string{
	"new-session",
	"has-session",
	"split-window",
	"new-window",
	"select-layout",
	"select-pane",
	"send-keys",
	"capture-pane",
	"list-panes",
	"list-sessions",
	"display-message",
	"set-option",
	"kill-pane",
	"kill-session",
	"kill-server",
}

// optionalSubcommands names the tmux subcommands the key bindings and the detach verb depend on.
// A multiplexer lacking one still boots, since a required subcommand that psmux lacks would take every reed verb down;
// the probe logs a warning for each missing one.
var optionalSubcommands = []string{
	"bind-key",
	"run-shell",
	"if-shell",
	"switch-client",
	"detach-client",
}

// checkPsmuxVersion checks psmux's `-V` version against its floor.
// run is the multiplexer invocation.
func checkPsmuxVersion(run func(args ...string) (string, error)) error {
	versionOut, err := run("-V")
	if err != nil {
		return fmt.Errorf("run -V: %w", err)
	}
	got, err := parseTmuxVersionWindows(versionOut)
	if err != nil {
		return fmt.Errorf("parse -V output: %w", err)
	}
	if !versionAtLeast(got, minTmuxVersionWindows) {
		return &CapabilityError{
			Reason: fmt.Sprintf("multiplexer version %v is below the required minimum %v", got, minTmuxVersionWindows),
		}
	}
	return nil
}

// probeCapability checks the required subcommands, and warns about missing optional ones.
// On Windows it also checks the version floor.
// run is the multiplexer invocation.
func probeCapability(run func(args ...string) (string, error)) error {
	if runtime.GOOS == "windows" {
		if err := checkPsmuxVersion(run); err != nil {
			return err
		}
	}

	listOut, err := run("list-commands")
	if err != nil {
		return fmt.Errorf("run list-commands: %w", err)
	}
	available := parseCommandNames(listOut)
	for _, want := range requiredSubcommands {
		if !available[want] {
			return &CapabilityError{
				Reason: fmt.Sprintf("multiplexer is missing required subcommand %q", want),
			}
		}
	}
	for _, optional := range optionalSubcommands {
		if !available[optional] {
			logger.Warn("reed: multiplexer lacks an optional subcommand; the key bindings and verbs that need it do not work", "subcommand", optional)
		}
	}
	return nil
}

// parseCommandNames returns the set of command names in list-commands output.
func parseCommandNames(out string) map[string]bool {
	names := make(map[string]bool)
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		names[fields[0]] = true
	}
	return names
}

// probeCapabilityLocked runs the capability probe against the configured multiplexer binary.
// Off Windows it addresses a private `-L` socket that no client of the hub's socket reaches,
// and removes that socket's file once the server is gone; a removal failure is only logged.
func (e *Engine) probeCapabilityLocked() error {
	// Run the probe through `TmuxCmd`, never the bare binary:
	// a failure then carries tmux's own stderr instead of a bare exit status.
	// Windows keeps the engine's own `TmuxCmd`, since psmux has no /dev/null.
	if runtime.GOOS == "windows" {
		return probeCapability(e.tmux.output)
	}
	// Do not share the hub's socket: `list-commands` is answered by a server.
	// On a socket with none, tmux starts a transient one that exits as soon as it has answered,
	// and a concurrent reed invocation whose client connects while it exits fails with `server exited unexpectedly`.
	// `-f /dev/null` stops an operator config that creates a session from keeping the transient server alive.
	probe := e.tmux
	probe.configFile = os.DevNull
	probe.socket = newProbeSocketKey()
	defer func() {
		if err := removeSocketFileOnceGonePolling(socketDirFromEnv(), probe.socket, socketGoneWait, e.socketGonePoll); err != nil {
			logger.Warn("reed: could not remove the capability probe's socket file", "socket", probe.socket, "err", err)
		}
	}()
	return probeCapability(probe.output)
}

// newProbeSocketKey returns a fresh `-L` key for one capability probe: `lym-p` and seven random hex digits.
// The key is 12 bytes, no longer than any hub socket key reed forms,
// so the probe's socket path fits wherever the hub's does.
// Two concurrent probes drawing the same key share one transient server, which only costs the isolation.
func newProbeSocketKey() string {
	return fmt.Sprintf("lym-p%07x", rand.Uint32()>>4)
}

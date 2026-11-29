// open.go holds `lym board open`: it makes sure the hub's board server answers and hands the opener its launcher.
// runOpen decides over the seams openDeps names; openVerb wires the production values into it.

package boardcli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/boardserve"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

const (
	// serverStartBound bounds how long open waits for a board server to answer.
	serverStartBound = 15 * time.Second
	// serverPollInterval is the pause between open's reads of the server's state while it waits.
	serverPollInterval = time.Second
)

// openResult is what `lym board open` prints on success.
// Address is the page's address without its token.
// Launcher is the file the opener was handed.
// Started reports whether open started the server.
type openResult struct {
	Address  string
	Launcher string
	Started  bool
}

// openDeps holds the seams runOpen reaches the server, the opener and the clock through.
// openVerb fills them with production values; a test fills them with fakes.
type openDeps struct {
	// Paths names the server's state directory.
	Paths boardserve.StatePaths
	// Prime returns the anchored directory of the hub's prime worktree, where a new server starts.
	Prime func() (string, error)
	// Spawn starts a server in primeAnchor, with its stdout and stderr appended to logPath.
	Spawn func(primeAnchor, logPath string) error
	// Probe reports whether the server on port answers with token.
	Probe func(port int, token string) bool
	// Running reports whether the process pid runs.
	Running func(pid int) bool
	// StartOpener starts the opener on the launcher at path.
	// The channel it returns receives the opener's exit status once the opener exits.
	StartOpener func(launcher string) (<-chan error, error)
	// StartBound bounds the wait for a server to answer, and Poll is the pause between its reads of the state.
	StartBound time.Duration
	Poll       time.Duration
	// OpenerCap bounds the wait for the opener; zero waits until the opener exits.
	OpenerCap time.Duration
}

// runOpen makes sure a board server answers, then hands the opener the launcher for its page.
// A held lock means a server is starting or serving, so runOpen waits for that server's state to answer.
// A free lock means no server runs, whatever a leftover state file says, so runOpen starts one and waits for it.
func runOpen(deps openDeps) (openResult, error) {
	held, err := boardserve.Live(deps.Paths)
	if err != nil {
		return openResult{}, err
	}
	if !held {
		primeAnchor, err := deps.Prime()
		if err != nil {
			return openResult{}, err
		}
		if err := os.MkdirAll(deps.Paths.Dir, 0o755); err != nil {
			return openResult{}, fmt.Errorf("create the board server's state directory: %w", err)
		}
		if err := deps.Spawn(primeAnchor, deps.Paths.Log); err != nil {
			return openResult{}, fmt.Errorf("start the board server: %w: way forward: check that lym runs from this shell and read the server log %s, then run lym board open again", err, deps.Paths.Log)
		}
	}
	state, answered, err := awaitServer(deps)
	if err != nil {
		return openResult{}, err
	}
	if !answered {
		return openResult{}, serverSilent(deps)
	}
	launcher, err := boardserve.WriteLauncher(deps.Paths, state.Port, state.Token)
	if err != nil {
		return openResult{}, err
	}
	exited, err := deps.StartOpener(launcher)
	if err != nil {
		return openResult{}, openerFailure(launcher, err)
	}
	if err := waitOpener(exited, deps.OpenerCap); err != nil {
		return openResult{}, openerFailure(launcher, err)
	}
	return openResult{Address: boardserve.PageAddress(state.Port), Launcher: launcher, Started: !held}, nil
}

// awaitServer reads the state file on each try, every deps.Poll.
// It stops at a state whose pid runs and whose server answers a probe with the state's token.
// It gives up once deps.StartBound has passed, probes included, and the boolean reports whether a state answered.
func awaitServer(deps openDeps) (boardserve.State, bool, error) {
	deadline := time.Now().Add(deps.StartBound)
	for {
		state, found, err := boardserve.ReadState(deps.Paths)
		if err != nil {
			return boardserve.State{}, false, err
		}
		if found && deps.Running(state.PID) && deps.Probe(state.Port, state.Token) {
			return state, true, nil
		}
		if !time.Now().Before(deadline) {
			return boardserve.State{}, false, nil
		}
		time.Sleep(deps.Poll)
	}
}

// waitOpener waits for the opener's exit status, or for bound when bound is set.
// At a set bound the opener is left to finish on its own and the wait succeeds.
func waitOpener(exited <-chan error, bound time.Duration) error {
	var capped <-chan time.Time
	if bound > 0 {
		capped = time.After(bound)
	}
	select {
	case err := <-exited:
		return err
	case <-capped:
		return nil
	}
}

// serverSilent is the refusal for a server that did not answer within the start bound.
func serverSilent(deps openDeps) error {
	return fmt.Errorf("the board server did not answer within %s: way forward: read its log %s for the server's error first, end the process named there only if it still runs and hangs, then run lym board open again", deps.StartBound, deps.Paths.Log)
}

// openerFailure names the opener that failed and the launcher the operator can open by hand.
func openerFailure(launcher string, err error) error {
	return fmt.Errorf("the opener %s failed: %w: way forward: open %s in a browser by hand", openerName, err, launcher)
}

// refuseRunAgent refuses `lym board verb` in a run agent's session.
// A server or page an agent started would carry its session into the operator's page.
func refuseRunAgent(verb, strand string) error {
	if !boardengine.IsRunAgentSession(strand) {
		return nil
	}
	return fmt.Errorf("the run session %s cannot run lym board %s: the board viewer and its server are the operator's tools, and a server an agent started would carry its session into the operator's page: way forward: ask your orch or the operator to run lym board open", strand, verb)
}

// refuseBoardPath refuses `lym board verb` under --board-path, where no worktree resolves the hub's config.
func refuseBoardPath(verb string) error {
	return fmt.Errorf("lym board %s needs the hub's board config, which only a run from a worktree of the hub resolves: way forward: run it from a worktree of the hub, without --board-path", verb)
}

// openVerb is `lym board open`, over the resolved location, which is nil under --board-path.
func openVerb(out io.Writer, location *lymcwd.Location, strand string) int {
	if err := refuseRunAgent("open", strand); err != nil {
		return outputError(out, err.Error())
	}
	if location == nil {
		return outputError(out, refuseBoardPath("open").Error())
	}
	result, err := runOpen(openProductionDeps(location, strand))
	if err != nil {
		return outputError(out, err.Error())
	}
	return output.Ok(out, map[string]any{"address": result.Address, "launcher": result.Launcher, "started": result.Started})
}

// openProductionDeps wires runOpen to the production seams for the hub location and the caller's strand name.
func openProductionDeps(location *lymcwd.Location, strand string) openDeps {
	return openDeps{
		Paths:       boardserve.Paths(fabricengine.HubScratchDir(location.HubPath)),
		Prime:       func() (string, error) { return primeAnchorOf(location) },
		Spawn:       spawnServer,
		Probe:       boardserve.Probe,
		Running:     proc.IsRunning,
		StartOpener: startOpener,
		StartBound:  serverStartBound,
		Poll:        serverPollInterval,
		OpenerCap:   openerCap(location, strand),
	}
}

// primeAnchorOf returns the anchored directory of the hub's prime worktree, wherever the caller runs.
func primeAnchorOf(location *lymcwd.Location) (string, error) {
	prime, err := fabricengine.PrimeName(location)
	if err != nil {
		return "", err
	}
	primeLocation, err := lymcwd.NamedWorktree(location.HubPath, prime)
	if err != nil {
		return "", err
	}
	return primeLocation.AnchorPath(), nil
}

// openerCap is the cap on open's wait for its opener.
// A caller with a strand name gets the keep-warm cap of its role; the operator's call with no strand name gets none.
func openerCap(location *lymcwd.Location, strand string) time.Duration {
	if strand == "" {
		return 0
	}
	return shuttleengines.KeepWarm(fabricengine.ConfigDirs(location), strand).Cap
}

// spawnServer starts `lym board serve` in primeAnchor, with its stdout and stderr appended to logPath.
// A server that fails to start prints its reason to stdout.
// The server is detached and reaped in the background.
func spawnServer(primeAnchor, logPath string) error {
	binary, err := selfexec.LymBinary()
	if err != nil {
		return err
	}
	logFile, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open the server log: %w", err)
	}
	defer logFile.Close()
	cmd := exec.Command(binary, "board", "serve")
	cmd.Dir = primeAnchor
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	proc.Detach(cmd)
	logger.Info("boardcli: spawn the board server", "binary", binary, "dir", primeAnchor)
	if err := cmd.Start(); err != nil {
		return err
	}
	proc.Reap(cmd)
	return nil
}

// launchOpener starts cmd, the opener process, detached.
// It returns a channel that receives the opener's exit status once it exits.
// One goroutine waits on the process, so a failed opener's status reaches the caller.
func launchOpener(cmd *exec.Cmd) (<-chan error, error) {
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	return exited, nil
}

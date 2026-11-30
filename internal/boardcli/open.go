// open.go holds the code behind the serve and open verbs.
// That is the run-agent refusal, the open flow over its seams, the board server's spawn and the report of its exit.

package boardcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/boardserve"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

const (
	// serveLockWait is how long a starting server waits for the lock.
	// It is long enough that an instant liveness read never turns the server away.
	serveLockWait = 5 * time.Second
	// serveIdleBound is how long the server serves with no API request.
	serveIdleBound = 30 * time.Minute
	// servePollBound is the longest the server holds a page's long poll.
	servePollBound = 50 * time.Second

	// openStartBound is how long open waits for a server to answer.
	openStartBound = 15 * time.Second
	// openPoll is the wait between open's tries.
	openPoll = time.Second
)

// refuseRunAgent refuses verb when strand names a session of a run's agent.
// An orch's strand name and an empty one pass.
func refuseRunAgent(verb, strand string) error {
	if !boardengine.IsRunAgentSession(strand) {
		return nil
	}
	return fmt.Errorf("the run session %s cannot run lym board %s: the board viewer and its server are the operator's tools, "+
		"and a server an agent started would carry its session into the operator's page: way forward: ask your orch or the operator to run lym board open", strand, verb)
}

// refuseWithoutHub is the refusal of verb in a run that resolved no worktree of a hub.
func refuseWithoutHub(verb string) error {
	return fmt.Errorf("lym board %s needs the hub's board config, which only a run from a worktree of the hub resolves: "+
		"way forward: run it from a worktree of the hub, without --board-path", verb)
}

// writeServeExit reports how the board server's run ended and returns the exit code.
// A run that gave way to a server already holding the lock is a success.
func writeServeExit(out io.Writer, err error) int {
	if errors.Is(err, boardserve.ErrRunning) {
		return output.Ok(out, map[string]any{"running": true})
	}
	if err != nil {
		return outputError(out, err.Error())
	}
	return outputSuccess(out)
}

// openDeps is what opening the board page runs with.
type openDeps struct {
	Paths boardserve.StatePaths
	// Prime resolves the prime worktree's anchored directory.
	Prime func() (string, error)
	// Spawn starts a detached board server in primeAnchor, its stderr appended to logPath.
	Spawn func(primeAnchor, logPath string) error
	// Probe returns nil when the server on port answers a request carrying token.
	Probe func(ctx context.Context, port int, token string) error
	// Running reports whether pid is a running process.
	Running func(pid int) bool
	// StartOpener starts the program that opens launcher and delivers its exit on the returned channel.
	StartOpener func(launcher string) (<-chan error, error)
	// StartBound is the longest wait for a server to answer.
	StartBound time.Duration
	// Poll is the wait between tries within StartBound.
	Poll time.Duration
	// OpenerCap is the longest wait on the opener; zero waits until it exits.
	OpenerCap time.Duration
}

// openResult is what opening the board page did.
type openResult struct {
	// Address is the page's address, without the server's token.
	Address string
	// Launcher is the path of the file the opener was handed.
	Launcher string
	// Started reports whether a new server was started.
	Started bool
}

// runOpen makes sure a board server runs, writes the launcher file and opens it.
// It starts a server only when none holds the lock.
func runOpen(ctx context.Context, deps openDeps) (openResult, error) {
	live, err := boardserve.Live(deps.Paths)
	if err != nil {
		return openResult{}, err
	}
	if !live {
		primeAnchor, err := deps.Prime()
		if err != nil {
			return openResult{}, err
		}
		if err := deps.Spawn(primeAnchor, deps.Paths.Log); err != nil {
			return openResult{}, fmt.Errorf("start the board server: %w: way forward: check that lym runs from this shell and read the server log %s, "+
				"then run lym board open again", err, deps.Paths.Log)
		}
	}
	server, err := awaitServer(ctx, deps)
	if err != nil {
		return openResult{}, err
	}

	launcher, err := boardserve.WriteLauncher(deps.Paths, server.Port, server.Token)
	if err != nil {
		return openResult{}, err
	}
	if err := awaitOpener(deps, launcher); err != nil {
		return openResult{}, fmt.Errorf("the opener %s failed: %w: way forward: open %s in a browser by hand", openerName, err, launcher)
	}
	return openResult{Address: boardserve.PageAddress(server.Port), Launcher: launcher, Started: !live}, nil
}

// awaitServer waits, within the start bound, until a server holds the lock and its recorded state answers.
// The record of a process that is not running is passed over, since a record outlives its server.
func awaitServer(ctx context.Context, deps openDeps) (boardserve.State, error) {
	bounded, cancel := context.WithTimeout(ctx, deps.StartBound)
	defer cancel()
	for {
		live, err := boardserve.Live(deps.Paths)
		if err != nil {
			return boardserve.State{}, err
		}
		if live {
			server, found, err := boardserve.ReadState(deps.Paths)
			if err != nil {
				return boardserve.State{}, err
			}
			if found && deps.Running(server.PID) && deps.Probe(bounded, server.Port, server.Token) == nil {
				return server, nil
			}
		}
		select {
		case <-bounded.Done():
			return boardserve.State{}, fmt.Errorf("the board server did not answer within %s; its log %s opens with its pid: "+
				"way forward: end that process if it hangs, then run lym board open again", deps.StartBound, deps.Paths.Log)
		case <-time.After(deps.Poll):
		}
	}
}

// awaitOpener starts the opener on launcher and waits for its exit, no longer than a non-zero cap.
// An opener still running at the cap is left running and counts as a success.
func awaitOpener(deps openDeps, launcher string) error {
	exited, err := deps.StartOpener(launcher)
	if err != nil {
		return err
	}
	var capped <-chan time.Time
	if deps.OpenerCap > 0 {
		capped = time.After(deps.OpenerCap)
	}
	select {
	case err := <-exited:
		return err
	case <-capped:
		return nil
	}
}

// spawnServer starts a detached `lym board serve` in primeAnchor, with its stderr appended to the log at logPath.
// The server outlives the caller.
func spawnServer(primeAnchor, logPath string) error {
	exe, err := selfexec.LymBinary()
	if err != nil {
		return fmt.Errorf("resolve this binary: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return fmt.Errorf("create the server log directory: %w", err)
	}
	// Append mode keeps later writes at the end once the server has emptied the log.
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open the server log: %w", err)
	}
	defer logFile.Close()

	cmd := exec.Command(exe, "board", "serve")
	cmd.Dir = primeAnchor
	cmd.Stderr = logFile
	proc.Detach(cmd)
	logger.Info("boardcli: spawning the detached board server", "exe", exe, "dir", primeAnchor, "log", logPath)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", exe, err)
	}
	proc.Reap(cmd)
	return nil
}

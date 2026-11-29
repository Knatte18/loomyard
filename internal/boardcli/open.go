// open.go implements what lym board open does once its command line is read:
// it makes sure the hub's board server answers, starting one when none holds the lock, and opens the page in a browser.
// It also holds the refusal the open and serve verbs share.

package boardcli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/boardserve"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

// refuseRunAgent refuses the board viewer verb to a session of a run's agent.
func refuseRunAgent(verb, strand string) error {
	if !boardengine.IsRunAgentSession(strand) {
		return nil
	}
	return fmt.Errorf("the run session %s cannot run lym board %s: the board viewer and its server are the operator's tools, "+
		"and a server an agent started would carry its session into the operator's page: way forward: ask your orch or the operator to run lym board open",
		strand, verb)
}

// openDeps is everything outside itself that opening the board page touches.
type openDeps struct {
	Paths boardserve.StatePaths
	// Prime returns the anchored directory of the hub's prime, which a started server runs in.
	Prime func() (string, error)
	// Spawn starts a detached server in primeAnchor, its errors appended to the file at logPath.
	Spawn func(primeAnchor, logPath string) error
	Probe func(boardserve.State) error
	// Running reports whether the process pid runs.
	Running func(pid int) bool
	// StartOpener starts the program that shows launcher, and delivers its exit.
	StartOpener func(launcher string) (<-chan error, error)
	// StartBound is how long the server has to answer, and Poll how often it is asked.
	StartBound time.Duration
	Poll       time.Duration
	// OpenerCap bounds the wait for the opener's exit; zero waits until it exits.
	OpenerCap time.Duration
}

// openResult is what opening the board page did.
type openResult struct {
	// Address is the page's address, without the token.
	Address  string
	Launcher string
	// Started reports that this call started the server.
	Started bool
}

// runOpen makes sure the hub's board server answers and opens its page.
// It starts a server only when none holds the lock.
// The token reaches the browser through the launcher file alone, never a command line.
func runOpen(deps openDeps) (openResult, error) {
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
			return openResult{}, fmt.Errorf("start the board server: %w: way forward: check that lym runs from this shell and read the server log %s, then run lym board open again", err, deps.Paths.Log)
		}
	}

	var server boardserve.State
	bound := time.After(deps.StartBound)
	for {
		// A server this call started has not answered for itself until it holds the lock.
		held := live
		if !held {
			if held, err = boardserve.Live(deps.Paths); err != nil {
				return openResult{}, err
			}
		}
		if held {
			recorded, found, err := boardserve.ReadState(deps.Paths)
			if err == nil && found && deps.Running(recorded.PID) && deps.Probe(recorded) == nil {
				server = recorded
				break
			}
		}
		select {
		case <-bound:
			return openResult{}, fmt.Errorf("the board server did not answer within %s; its log %s opens with its pid: way forward: end that process if it hangs, then run lym board open again", deps.StartBound, deps.Paths.Log)
		case <-time.After(deps.Poll):
		}
	}

	launcher, err := boardserve.WriteLauncher(deps.Paths, server.Port, server.Token)
	if err != nil {
		return openResult{}, err
	}
	openerFailed := func(err error) error {
		return fmt.Errorf("the opener %s failed: %w: way forward: open %s in a browser by hand", openerName, err, launcher)
	}
	exited, err := deps.StartOpener(launcher)
	if err != nil {
		return openResult{}, openerFailed(err)
	}
	var capped <-chan time.Time
	if deps.OpenerCap > 0 {
		capped = time.After(deps.OpenerCap)
	}
	select {
	case err := <-exited:
		if err != nil {
			return openResult{}, openerFailed(err)
		}
	case <-capped:
	}
	return openResult{Address: boardserve.PageAddress(server.Port), Launcher: launcher, Started: !live}, nil
}

// spawnServer starts a detached `lym board serve` in primeAnchor, with its stderr appended to the file at logPath.
func spawnServer(primeAnchor, logPath string) error {
	binary, err := selfexec.LymBinary()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return err
	}
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()

	cmd := exec.Command(binary, "board", "serve")
	cmd.Dir = primeAnchor
	cmd.Stderr = log
	proc.Detach(cmd)
	logger.Info("boardcli: starting the board server", "dir", primeAnchor, "log", logPath)
	if err := cmd.Start(); err != nil {
		return err
	}
	proc.Reap(cmd)
	return nil
}

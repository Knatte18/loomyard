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
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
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
	// Spawn starts a detached server in primeAnchor, its output appended to the file at logPath.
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

// openerCap bounds how long a caller of strand waits for the opener's exit.
// An agent's call must end while its session is warm; the operator's, with an empty strand, is not capped.
func openerCap(dirs configengine.Dirs, strand string) time.Duration {
	if strand == "" {
		return 0
	}
	return shuttleengines.KeepWarm(dirs, strand).Cap
}

// runOpen makes sure the hub's board server answers and opens its page.
// It starts a server when none holds the lock, one that held it and exited before answering included.
// The token reaches the browser through the launcher file alone, never a command line.
func runOpen(deps openDeps) (openResult, error) {
	live, err := boardserve.Live(deps.Paths)
	if err != nil {
		return openResult{}, err
	}
	spawn := func() error {
		primeAnchor, err := deps.Prime()
		if err != nil {
			return err
		}
		if err := deps.Spawn(primeAnchor, deps.Paths.Log); err != nil {
			return fmt.Errorf("start the board server: %w: way forward: check that lym runs from this shell and read the server log %s, then run lym board open again", err, deps.Paths.Log)
		}
		return nil
	}
	if !live {
		if err := spawn(); err != nil {
			return openResult{}, err
		}
	}

	var server boardserve.State
	bound := time.After(deps.StartBound)
	for {
		// A server this call started has not answered for itself until it holds the lock.
		held, err := boardserve.Live(deps.Paths)
		if err != nil {
			return openResult{}, err
		}
		// The server that held the lock has exited before it answered, so this call starts one.
		if live && !held {
			if err := spawn(); err != nil {
				return openResult{}, err
			}
			live = false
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
			return openResult{}, fmt.Errorf("the board server did not answer within %s; its log %s opens with the pid of the last server that took the lock: "+
				"way forward: read the log for the server's error, end that process if it hangs, then run lym board open again", deps.StartBound, deps.Paths.Log)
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

// spawnServer starts a detached `lym board serve` in primeAnchor, appending its output to the file at logPath.
// Both streams go there, since the server reports a failure as an envelope on stdout.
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
	cmd.Stdout = log
	cmd.Stderr = log
	proc.Detach(cmd)
	logger.Info("boardcli: starting the board server", "dir", primeAnchor, "log", logPath)
	if err := cmd.Start(); err != nil {
		return err
	}
	proc.Reap(cmd)
	return nil
}

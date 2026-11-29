// open.go holds the `open` verb's run: it makes sure the hub's board server answers, then opens its page.
// It also holds the seams that run drives, their production values, and the refusals both board server verbs share.

package boardcli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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
	// serverStartBound is how long open waits for a board server to answer.
	serverStartBound = 15 * time.Second
	// serverAnswerPoll is the pause between two readings of a starting server's state.
	serverAnswerPoll = time.Second
)

// openDeps holds the seams runOpen drives, so a test substitutes each one.
type openDeps struct {
	// Paths names the files of the hub's board server.
	Paths boardserve.StatePaths
	// Prime returns the anchored directory of the prime, where the server starts.
	Prime func() (string, error)
	// Spawn starts the board server in dir, with its stderr appended to the log at logPath.
	Spawn func(dir, logPath string) error
	// Probe reports whether the server at port answers a request that carries token.
	Probe func(port int, token string) error
	// Running reports whether the process pid runs.
	Running func(pid int) bool
	// StartOpener starts the page opener on the launcher at path and returns the channel its exit reports to.
	StartOpener func(path string) (<-chan error, error)
	// StartBound bounds the wait for a server to answer.
	StartBound time.Duration
	// Poll is the pause between two readings of the server's state.
	Poll time.Duration
	// OpenerCap bounds the wait on the opener; zero waits until the opener exits.
	OpenerCap time.Duration
}

// openResult is what runOpen reports on success.
type openResult struct {
	// Address is the page's address, which holds no token.
	Address string
	// Launcher is the path of the launcher page the opener was handed.
	Launcher string
	// Started reports whether this run started the server.
	Started bool
}

// openVerb runs `lym board open` and writes its envelope to out.
// It refuses a run agent's session and a run without the hub's config before it starts anything.
func openVerb(out io.Writer, location *lymcwd.Location) int {
	strand := strandNameFromEnv()
	if err := refuseRunAgent("open", strand); err != nil {
		return outputError(out, err.Error())
	}
	if location == nil {
		return outputError(out, needsHubConfigRefusal("open").Error())
	}
	result, err := runOpen(productionOpenDeps(location, strand))
	if err != nil {
		return outputError(out, err.Error())
	}
	return output.Ok(out, map[string]any{"address": result.Address, "launcher": result.Launcher, "started": result.Started})
}

// runOpen makes sure the hub's board server answers, then hands the opener the launcher that opens its page.
// A held lock is a server that is starting or serving, so runOpen waits for that server's state to answer.
// A free lock means no server, whatever a leftover state file says, so runOpen starts one and waits for it.
func runOpen(deps openDeps) (openResult, error) {
	live, err := boardserve.Live(deps.Paths)
	if err != nil {
		return openResult{}, err
	}
	started := false
	if !live {
		anchor, err := deps.Prime()
		if err != nil {
			return openResult{}, err
		}
		if err := deps.Spawn(anchor, deps.Paths.Log); err != nil {
			return openResult{}, fmt.Errorf("start the board server: %v: way forward: check that lym runs from this shell and read the server log %s, then run lym board open again", err, deps.Paths.Log)
		}
		started = true
	}
	current, err := waitForServer(deps)
	if err != nil {
		return openResult{}, err
	}
	launcher, err := boardserve.WriteLauncher(deps.Paths, current.Port, current.Token)
	if err != nil {
		return openResult{}, err
	}
	exited, err := deps.StartOpener(launcher)
	if err != nil {
		return openResult{}, openerFailure(launcher, err)
	}
	if err := awaitOpener(exited, deps.OpenerCap); err != nil {
		return openResult{}, openerFailure(launcher, err)
	}
	return openResult{Address: boardserve.PageAddress(current.Port), Launcher: launcher, Started: started}, nil
}

// waitForServer returns the state of the server that holds the lock and answers its token.
// It reads the lock and the state again on each try, and gives up after deps.StartBound.
func waitForServer(deps openDeps) (boardserve.State, error) {
	deadline := time.Now().Add(deps.StartBound)
	for {
		current, answered, err := answeringServer(deps)
		if err != nil {
			return boardserve.State{}, err
		}
		if answered {
			return current, nil
		}
		if !time.Now().Before(deadline) {
			return boardserve.State{}, fmt.Errorf("the board server did not answer within %s; its log %s opens with its pid: way forward: end that process if it hangs, then run lym board open again", deps.StartBound, deps.Paths.Log)
		}
		time.Sleep(deps.Poll)
	}
}

// answeringServer reports whether a server holds the lock, has a state whose pid runs, and answers that state's token.
func answeringServer(deps openDeps) (boardserve.State, bool, error) {
	held, err := boardserve.Live(deps.Paths)
	if err != nil || !held {
		return boardserve.State{}, false, err
	}
	current, found, err := boardserve.ReadState(deps.Paths)
	if err != nil || !found || !deps.Running(current.PID) {
		return boardserve.State{}, false, err
	}
	if deps.Probe(current.Port, current.Token) != nil {
		return boardserve.State{}, false, nil
	}
	return current, true, nil
}

// awaitOpener waits for the opener to exit and returns its exit error.
// When limit is set, the wait ends at limit with nil and leaves the opener running.
func awaitOpener(exited <-chan error, limit time.Duration) error {
	if limit <= 0 {
		return <-exited
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case err := <-exited:
		return err
	case <-timer.C:
		return nil
	}
}

// openerFailure names the opener that failed and the launcher to open by hand.
func openerFailure(launcher string, err error) error {
	return fmt.Errorf("the opener %s failed: %v: way forward: open %s in a browser by hand", openerName, err, launcher)
}

// productionOpenDeps returns the seams of `open` run from location, with the production values.
// The opener's wait is capped only for a caller with a strand name, at the cap its role keeps warm.
func productionOpenDeps(location *lymcwd.Location, strand string) openDeps {
	hub := location.HubPath
	deps := openDeps{
		Paths: boardserve.Paths(fabricengine.HubScratchDir(hub)),
		Prime: func() (string, error) {
			name, err := fabricengine.PrimeName(location)
			if err != nil {
				return "", err
			}
			prime, err := lymcwd.NamedWorktree(hub, name)
			if err != nil {
				return "", err
			}
			return prime.AnchorPath(), nil
		},
		Spawn:       spawnServer,
		Probe:       boardserve.Probe,
		Running:     proc.IsRunning,
		StartOpener: startOpener,
		StartBound:  serverStartBound,
		Poll:        serverAnswerPoll,
	}
	if strand != "" {
		deps.OpenerCap = shuttleengines.KeepWarm(fabricengine.ConfigDirs(location), strand).Cap
	}
	return deps
}

// spawnServer starts `lym board serve` in dir, with its output appended to the server log at logPath.
// The server registers its own process, so the spawn records nothing.
func spawnServer(dir, logPath string) error {
	binary, err := selfexec.LymBinary()
	if err != nil {
		return err
	}
	return startServerProcess(binary, dir, logPath)
}

// startServerProcess starts the lym binary's `board serve` detached in dir.
// Both of its streams append to the log at logPath, since a refusal at startup is written to stdout.
func startServerProcess(binary, dir, logPath string) error {
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return fmt.Errorf("create the board server's state directory: %w", err)
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open the board server's log: %w", err)
	}
	defer logFile.Close()
	cmd := exec.Command(binary, "board", "serve")
	cmd.Dir = dir
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	proc.Detach(cmd)
	logger.Info("boardcli: spawning the board server", "binary", binary, "dir", dir)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start the board server: %w", err)
	}
	proc.Reap(cmd)
	return nil
}

// startDetached starts the opener command cmd detached and returns the channel its exit reports to.
// The goroutine that waits on cmd is the opener's reap, so the exit status reaches the caller.
func startDetached(cmd *exec.Cmd) (<-chan error, error) {
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		logger.Info("boardcli: the page opener exited", "opener", openerName, "error", err)
		exited <- err
	}()
	return exited, nil
}

// refuseRunAgent refuses the board server verb verb from a run agent's session named strand.
// A server an agent started would carry its session into the operator's page.
func refuseRunAgent(verb, strand string) error {
	if !boardengine.IsRunAgentSession(strand) {
		return nil
	}
	return fmt.Errorf("the run session %s cannot run lym board %s: the board viewer and its server are the operator's tools, "+
		"and a server an agent started would carry its session into the operator's page: "+
		"way forward: ask your orch or the operator to run lym board open", strand, verb)
}

// needsHubConfigRefusal refuses a run of the named board server verb that has no hub worktree's location.
// Only a run from a worktree of the hub resolves one.
func needsHubConfigRefusal(verb string) error {
	return fmt.Errorf("lym board %s needs the hub's board config, which only a run from a worktree of the hub resolves: "+
		"way forward: run it from a worktree of the hub, without --board-path", verb)
}

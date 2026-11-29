// open.go holds the run behind `lym board open`:
// it finds or starts the hub's board server and hands the browser the launcher page.

package boardcli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/boardserve"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

const (
	// serverStartBound is how long open waits for a board server to answer.
	serverStartBound = 15 * time.Second
	// serverPoll is how often open re-reads the server's state while it waits.
	serverPoll = time.Second
)

// openDeps is what runOpen reaches the machine through.
type openDeps struct {
	// Paths is where the hub's board server keeps its files.
	Paths boardserve.StatePaths
	// Prime resolves the directory a started server works in.
	Prime func() (string, error)
	// Spawn starts a server in dir, its log appended to logPath.
	Spawn func(dir, logPath string) error
	// Probe returns nil when the server on port answers token.
	Probe func(port int, token string) error
	// Running reports whether the process pid is running.
	Running func(pid int) bool
	// StartOpener starts the platform's opener on path; the channel receives the opener's exit.
	StartOpener func(path string) (<-chan error, error)
	// StartBound is how long to wait for a server to answer, and Poll the pause between tries.
	StartBound time.Duration
	Poll       time.Duration
	// OpenerCap is the longest wait on the opener; zero waits until it exits.
	OpenerCap time.Duration
}

// openResult tells where the opened board page is.
type openResult struct {
	// Address is the page's address, without the server's token.
	Address string
	// Launcher is the file handed to the opener.
	Launcher string
	// Started is true when this call started the server.
	Started bool
}

// productionOpenDeps returns the openDeps of a call from location by the session strand.
// A call with a strand name waits on the opener no longer than the cap of its role.
func productionOpenDeps(location *lymcwd.Location, strand string) openDeps {
	deps := openDeps{
		Paths: boardserve.Paths(fabricengine.HubScratchDir(location.HubPath)),
		Prime: func() (string, error) {
			name, err := fabricengine.PrimeName(location)
			if err != nil {
				return "", err
			}
			prime, err := lymcwd.NamedWorktree(location.HubPath, name)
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
		Poll:        serverPoll,
	}
	if strand != "" {
		answer := shuttleengines.KeepWarm(fabricengine.ConfigDirs(location), strand)
		if answer.Fallback != nil {
			logger.Debug("boardcli: the keep-warm cap is the fallback", "strand", strand, "error", answer.Fallback)
		}
		deps.OpenerCap = answer.Cap
	}
	return deps
}

// runOpen makes sure the hub's board server answers, writes the launcher page and runs the opener on it.
// A server that is starting or serving is waited for; otherwise one is started.
// It returns an error when the server does not answer within the bound or the opener fails.
func runOpen(deps openDeps) (openResult, error) {
	live, err := boardserve.Live(deps.Paths)
	if err != nil {
		return openResult{}, err
	}
	if !live {
		prime, err := deps.Prime()
		if err != nil {
			return openResult{}, err
		}
		if err := deps.Spawn(prime, deps.Paths.Log); err != nil {
			return openResult{}, fmt.Errorf("start the board server: %w: way forward: check that lym runs from this shell and read the server log %s, then run lym board open again", err, deps.Paths.Log)
		}
	}
	server, err := awaitServer(deps)
	if err != nil {
		return openResult{}, err
	}
	launcher, err := boardserve.WriteLauncher(deps.Paths, server.Port, server.Token)
	if err != nil {
		return openResult{}, err
	}
	if err := runOpener(deps, launcher); err != nil {
		return openResult{}, fmt.Errorf("the opener %s failed: %w: way forward: open %s in a browser by hand", openerName, err, launcher)
	}
	return openResult{Address: boardserve.PageAddress(server.Port), Launcher: launcher, Started: !live}, nil
}

// awaitServer returns the state of the server once it holds the lock and answers with the token the state records.
func awaitServer(deps openDeps) (boardserve.State, error) {
	deadline := time.Now().Add(deps.StartBound)
	for {
		live, err := boardserve.Live(deps.Paths)
		if err != nil {
			return boardserve.State{}, err
		}
		if live {
			// A state left by an exited server names a stopped process or a port that does not answer its token.
			server, found, err := boardserve.ReadState(deps.Paths)
			if err != nil {
				return boardserve.State{}, err
			}
			if found && deps.Running(server.PID) && deps.Probe(server.Port, server.Token) == nil {
				return server, nil
			}
		}
		if !time.Now().Before(deadline) {
			return boardserve.State{}, fmt.Errorf("the board server did not answer within %s: way forward: read its log %s for the server's error, end the pid the log opens with only if that process still runs and hangs, then run lym board open again", deps.StartBound, deps.Paths.Log)
		}
		time.Sleep(deps.Poll)
	}
}

// runOpener starts the opener on launcher and waits for its exit, no longer than a non-zero cap.
// An opener still running at the cap is left to finish and counts as success.
func runOpener(deps openDeps, launcher string) error {
	exited, err := deps.StartOpener(launcher)
	if err != nil {
		return err
	}
	var capReached <-chan time.Time
	if deps.OpenerCap > 0 {
		capReached = time.After(deps.OpenerCap)
	}
	select {
	case err := <-exited:
		return err
	case <-capReached:
		return nil
	}
}

// spawnServer starts a detached board server in dir with its stdout and stderr appended to logPath.
func spawnServer(dir, logPath string) error {
	exe, err := selfexec.LymBinary()
	if err != nil {
		return fmt.Errorf("resolve this binary: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return fmt.Errorf("create the server's directory: %w", err)
	}
	logFile, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("open the server log: %w", err)
	}
	defer logFile.Close()
	cmd := exec.Command(exe, "board", "serve")
	cmd.Dir = dir
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	proc.Detach(cmd)
	logger.Info("boardcli: spawning the detached board server", "exe", exe, "dir", dir, "log", logPath)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", exe, err)
	}
	proc.Reap(cmd)
	return nil
}

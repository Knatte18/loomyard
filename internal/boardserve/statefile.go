// statefile.go holds what a client of the board server reads and writes in its state directory:
// the paths, the state record, the liveness read, the page's address, the launcher file and the probe.

package boardserve

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
)

// The files of the state directory.
const (
	stateFileName     = "state.json"
	stateLockFileName = "state.json.lock"
	serverLockName    = "server.lock"
	launcherFileName  = "launcher.html"
	logFileName       = "server.log"
)

// StatePaths are the paths of one board server's state directory and its files.
type StatePaths struct {
	Dir string
	// State is the record of the serving process.
	State string
	// Lock is held by the server for as long as it takes connections.
	Lock     string
	Launcher string
	Log      string

	stateLock string
}

// Paths returns the state paths of the board server under a hub's scratch directory.
func Paths(hubScratchDir string) StatePaths {
	dir := filepath.Join(hubScratchDir, lymdirs.BoardServeDirName)
	return StatePaths{
		Dir:       dir,
		State:     filepath.Join(dir, stateFileName),
		Lock:      filepath.Join(dir, serverLockName),
		Launcher:  filepath.Join(dir, launcherFileName),
		Log:       filepath.Join(dir, logFileName),
		stateLock: filepath.Join(dir, stateLockFileName),
	}
}

// State is what a serving board server records of itself.
// Its token lets the holder read and write the board through the server.
type State struct {
	PID   int    `json:"pid"`
	Port  int    `json:"port"`
	Token string `json:"token"`
}

// ReadState returns the recorded state and reports whether there is one.
// A record outlives its server, so it does not show that one is running.
func ReadState(paths StatePaths) (State, bool, error) {
	return state.ReadJSON[State](paths.State, paths.stateLock)
}

// writeState records recorded in a file only the user can read.
func writeState(paths StatePaths, recorded State) error {
	if err := state.WriteJSON(paths.State, paths.stateLock, recorded); err != nil {
		return fmt.Errorf("write board server state: %w", err)
	}
	return hardenFile(paths.State)
}

// Live reports whether a board server is serving or starting.
// A missing state directory reads as no server, and nothing is created.
func Live(paths StatePaths) (bool, error) {
	if _, err := os.Stat(paths.Dir); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	held, acquired, err := lock.TryAcquireWriteLock(paths.Lock)
	if err != nil {
		return false, err
	}
	if !acquired {
		return true, nil
	}
	return false, held.Release()
}

// PageAddress is the address of the page of a board server on port.
func PageAddress(port int) string {
	return "http://" + hostAddress(port) + "/"
}

// WriteLauncher writes a launcher file only the user can read and returns its path.
// The file sends a browser to the board page, with token in the address's fragment.
// Opening the file keeps the token off the opener's command line.
func WriteLauncher(paths StatePaths, port int, token string) (string, error) {
	page := fmt.Sprintf("<!DOCTYPE html>\n<meta charset=\"utf-8\">\n<title>Board</title>\n"+
		"<script>location.replace(%q);</script>\n", PageAddress(port)+"#"+token)
	if err := fsx.AtomicWriteBytes(paths.Launcher, []byte(page)); err != nil {
		return "", fmt.Errorf("write board launcher: %w", err)
	}
	if err := hardenFile(paths.Launcher); err != nil {
		return "", err
	}
	return paths.Launcher, nil
}

// Probe returns nil when the board server on port answers a board request carrying token.
func Probe(ctx context.Context, port int, token string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+hostAddress(port)+routeBoard, nil)
	if err != nil {
		return fmt.Errorf("probe board server: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return fmt.Errorf("probe board server: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("probe board server: port %d answered %s", port, response.Status)
	}
	return nil
}

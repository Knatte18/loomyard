// state.go holds what a running server leaves on disk, and the reads a caller makes of it:
// its paths, its state record, whether its lock is held, the page's address and launcher, and the probe.

package boardserve

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
)

const (
	stateFileName    = "state.json"
	lockFileName     = "server.lock"
	launcherFileName = "launcher.html"
	logFileName      = "server.log"
	// recordLockSuffix names the lock of a file the server writes atomically, beside that file.
	recordLockSuffix = ".lock"
	// probeBound is how long a probe waits for the server's answer.
	probeBound = 2 * time.Second
)

// StatePaths are the files of one hub's board server.
type StatePaths struct {
	// Dir holds the other files.
	Dir string
	// State is the record of the server that last bound a port.
	State string
	// Lock is held by the one server of the hub for as long as it takes connections.
	Lock string
	// Launcher is the page that opens the board with the server's token.
	Launcher string
	// Log holds the output of the server that holds the lock.
	Log string
}

// Paths returns the files of the board server under hubScratchDir, the hub's never-tracked scratch directory.
func Paths(hubScratchDir string) StatePaths {
	dir := filepath.Join(hubScratchDir, lymdirs.BoardServeDirName)
	return StatePaths{
		Dir:      dir,
		State:    filepath.Join(dir, stateFileName),
		Lock:     filepath.Join(dir, lockFileName),
		Launcher: filepath.Join(dir, launcherFileName),
		Log:      filepath.Join(dir, logFileName),
	}
}

// State is how to reach a server: its process, its loopback port and its token.
type State struct {
	PID   int    `json:"pid"`
	Port  int    `json:"port"`
	Token string `json:"token"`
}

// ReadState returns the recorded server of paths, and false when none is recorded.
// A record outlives its server, so it does not say that one is running.
func ReadState(paths StatePaths) (State, bool, error) {
	return state.ReadJSON[State](paths.State, paths.State+recordLockSuffix)
}

// Live reports whether a server of paths is starting or serving: its lock is held.
// The lock is tried without blocking and released at once when it was free.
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

// PageAddress returns the address of the page a server on port serves.
func PageAddress(port int) string {
	return "http://" + net.JoinHostPort(loopbackHost, strconv.Itoa(port)) + routePage
}

// WriteLauncher writes the page that sends a browser to the server on port with token, and returns its path.
// The token follows the "#" of the address, which a browser never sends to a server,
// and the file keeps it off the opener's command line.
func WriteLauncher(paths StatePaths, port int, token string) (string, error) {
	address, err := json.Marshal(PageAddress(port) + "#" + token)
	if err != nil {
		return "", fmt.Errorf("encode the launcher's address: %w", err)
	}
	page := fmt.Sprintf("<!doctype html>\n<meta charset=\"utf-8\">\n<title>board</title>\n<script>location.replace(%s)</script>\n", address)
	if err := state.WriteFile(paths.Launcher, paths.Launcher+recordLockSuffix, []byte(page)); err != nil {
		return "", fmt.Errorf("write the board launcher: %w", err)
	}
	if err := hardenFile(paths.Launcher); err != nil {
		return "", err
	}
	return paths.Launcher, nil
}

// Probe asks the server recorded as server for the board, and succeeds when it answers with it.
func Probe(server State) error {
	address := net.JoinHostPort(loopbackHost, strconv.Itoa(server.Port))
	request, err := http.NewRequest(http.MethodGet, "http://"+address+routeBoard, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+server.Token)
	client := http.Client{Timeout: probeBound, Transport: &http.Transport{DisableKeepAlives: true}}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("probe the board server: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("probe the board server: it answered %s", response.Status)
	}
	return nil
}

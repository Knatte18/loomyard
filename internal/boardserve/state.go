// state.go holds the board server's state record, the names of its state directory's files, its launcher and its probe.
// It reads the state file tolerantly of keys it does not declare.

package boardserve

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
)

const (
	// stateFileName is the name of the state file: the server's pid, port and token.
	stateFileName = "state.json"
	// lockFileName is the name of the lock a serving server holds for as long as it serves.
	lockFileName = "server.lock"
	// launcherFileName is the name of the launcher page, which opens the viewer page with the token in its fragment.
	launcherFileName = "launcher.html"
	// logFileName is the name of the server's log, which opens with the server's pid.
	logFileName = "server.log"
	// probeTimeout bounds how long Probe waits for an answer.
	probeTimeout = 2 * time.Second
)

// StatePaths names the files of one hub's board server, which all sit in its state directory.
type StatePaths struct {
	// Dir is the state directory.
	Dir string
	// State is the state file.
	State string
	// Lock is the lock a serving server holds.
	Lock string
	// Launcher is the launcher page.
	Launcher string
	// Log is the server's log.
	Log string
}

// Paths returns the state files of the board server of the hub whose scratch directory is hubScratchDir.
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

// State is the record a serving server writes: its process, its loopback port and its token.
type State struct {
	PID   int    `json:"pid"`
	Port  int    `json:"port"`
	Token string `json:"token"`
}

// ReadState reads the state file of paths and reports whether one was found.
// It ignores a key State does not declare.
func ReadState(paths StatePaths) (State, bool, error) {
	current, found, err := state.ReadJSON[State](paths.State, stateLockPath(paths.State))
	if err != nil {
		return State{}, false, fmt.Errorf("read the board server's state: %w", err)
	}
	return current, found, nil
}

// stateLockPath returns the lock that guards the state file at path.
func stateLockPath(path string) string {
	return lock.TrackedFileLockPath(path, ".lock")
}

// Live reports whether a board server holds paths' lock, which it does while it starts or serves.
// It tries the lock without blocking and releases it at once.
// A free lock therefore means no server, whatever the state file says.
// A missing state directory reads as no server, and nothing is created.
func Live(paths StatePaths) (bool, error) {
	if _, err := os.Stat(paths.Dir); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("stat the board server's state directory: %w", err)
	}
	probe, acquired, err := lock.TryAcquireWriteLock(paths.Lock)
	if err != nil {
		return false, fmt.Errorf("try the board server's lock: %w", err)
	}
	if !acquired {
		return true, nil
	}
	if err := probe.Release(); err != nil {
		return false, fmt.Errorf("release the board server's lock probe: %w", err)
	}
	return false, nil
}

// PageAddress returns the address of the viewer page on the server at port.
// It names 127.0.0.1, never localhost, as the server's Host check does.
func PageAddress(port int) string {
	return serverURL(port, routePage)
}

// serverURL returns the address of target on the server at port.
func serverURL(port int, target string) string {
	return "http://" + loopbackHost + ":" + strconv.Itoa(port) + target
}

// WriteLauncher writes the launcher page of the server at port into paths' state directory and returns its path.
// The page replaces its location with the viewer page's address and the token in the fragment, which no request sends.
// The file is readable by the owner alone.
func WriteLauncher(paths StatePaths, port int, token string) (string, error) {
	address, err := json.Marshal(PageAddress(port) + "#" + tokenParam + "=" + token)
	if err != nil {
		return "", fmt.Errorf("encode the launcher's address: %w", err)
	}
	page := fmt.Sprintf("<!doctype html>\n<meta charset=\"utf-8\">\n<title>lym board</title>\n<script>location.replace(%s);</script>\n", address)
	if err := fsx.AtomicWriteBytes(paths.Launcher, []byte(page)); err != nil {
		return "", fmt.Errorf("write the board launcher: %w", err)
	}
	if err := hardenFile(paths.Launcher); err != nil {
		return "", err
	}
	return paths.Launcher, nil
}

// Probe reports whether the server at port answers the board's projection request with token.
// It succeeds on a 200 and fails on any other answer, or on no answer.
func Probe(port int, token string) error {
	request, err := http.NewRequest(http.MethodGet, serverURL(port, routeBoard), nil)
	if err != nil {
		return fmt.Errorf("build the probe request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{Timeout: probeTimeout}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("probe the board server on port %d: %w", port, err)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, response.Body)
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("probe the board server on port %d: it answered %s", port, response.Status)
	}
	return nil
}

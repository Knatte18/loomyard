// state.go places a board server's files and reads what they tell another process:
// whether a server runs, where it listens, and the launcher page that opens the board.

package boardserve

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
)

// The files of the server's state directory.
const (
	stateFileName    = "state.json"
	lockFileName     = "server.lock"
	launcherFileName = "launcher.html"
	logFileName      = "server.log"
)

// stateSwapLockSuffix names the lock that guards a read or write of the state file.
const stateSwapLockSuffix = ".swaplock"

// probeTimeout bounds one probe, so a server that hangs reads as one that does not answer.
const probeTimeout = 5 * time.Second

// StatePaths is where a hub's board server keeps its files.
type StatePaths struct {
	// Dir is the directory that holds the others.
	Dir string
	// State records the running server's pid, port and token.
	State string
	// Lock is held by the one server for as long as it takes requests.
	Lock string
	// Launcher is the page that opens the board.
	Launcher string
	// Log is the server's log, which opens with its pid.
	Log string
}

// Paths returns the board server's files under hubScratchDir, the hub's never-tracked directory.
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

// State is what a running server records about itself.
// The file holding it is readable by its owner alone, since the token grants writes to the board.
type State struct {
	PID   int    `json:"pid"`
	Port  int    `json:"port"`
	Token string `json:"token"`
}

// ReadState reads the recorded state, and reports false when there is none.
// A state may be left by a server that has exited, so it does not tell that one runs.
func ReadState(paths StatePaths) (State, bool, error) {
	return state.ReadJSON[State](paths.State, lock.TrackedFileLockPath(paths.State, stateSwapLockSuffix))
}

// writeState records current in the state file and restricts the file to its owner.
func writeState(paths StatePaths, current State) error {
	if err := state.WriteJSON(paths.State, lock.TrackedFileLockPath(paths.State, stateSwapLockSuffix), current); err != nil {
		return fmt.Errorf("write the board server's state: %w", err)
	}
	if err := hardenFile(paths.State); err != nil {
		return errors.Join(err, os.Remove(paths.State))
	}
	return nil
}

// Live reports whether a board server is starting or serving, which is whether its lock is held.
// It takes a free lock only to release it at once, and creates nothing when the state directory is absent.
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

// PageAddress returns the address of the board page served on port.
func PageAddress(port int) string {
	return "http://" + loopbackHost + ":" + strconv.Itoa(port) + routePage
}

// WriteLauncher writes the page that sends a browser to the board page on port, and returns its path.
// The token travels in the address's fragment, which a browser never sends in a request,
// and the file is readable by its owner alone.
func WriteLauncher(paths StatePaths, port int, token string) (string, error) {
	target, err := json.Marshal(PageAddress(port) + "#" + token)
	if err != nil {
		return "", fmt.Errorf("encode the launcher's address: %w", err)
	}
	page := "<!doctype html>\n<meta charset=\"utf-8\">\n<title>Board</title>\n<script>location.replace(" + string(target) + ")</script>\n"
	// The atomic write creates its file for the owner alone,
	// so on a file system that honors permission bits the token is at no time readable by others.
	// Windows restricts the file only once hardenFile returns.
	if err := fsx.AtomicWriteBytes(paths.Launcher, []byte(page)); err != nil {
		return "", fmt.Errorf("write the board launcher: %w", err)
	}
	if err := hardenFile(paths.Launcher); err != nil {
		return "", errors.Join(err, os.Remove(paths.Launcher))
	}
	return paths.Launcher, nil
}

// Probe asks the server on port for the board with token, and returns nil only when it answers with success.
func Probe(port int, token string) error {
	request, err := http.NewRequest(http.MethodGet, strings.TrimSuffix(PageAddress(port), routePage)+routeBoard, nil)
	if err != nil {
		return fmt.Errorf("probe the board server: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Close = true
	client := &http.Client{Timeout: probeTimeout}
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

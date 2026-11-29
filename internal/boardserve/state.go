// state.go holds the board server's state directory and what a client reads from it.
// That is its paths, the state file, the liveness read, the launcher page and the probe of a server's address.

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
	"time"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
)

// loopbackHost is the one address the server listens on, and the only address a page or a probe names.
const loopbackHost = "127.0.0.1"

// The names of the files in the state directory.
const (
	stateFileName    = "state.json"
	stateLockName    = "state.lock"
	serverLockName   = "server.lock"
	launcherFileName = "launcher.html"
	serverLogName    = "server.log"
)

// fragmentTokenParam is the parameter of the launcher's URL fragment that carries the token, as the page reads it.
const fragmentTokenParam = "t"

// probeTimeout bounds one probe of a server's address.
const probeTimeout = 2 * time.Second

// StatePaths names the files of a board server's state directory.
// The state file has its own lock, since the server holds the server lock for its whole life,
// and a reader of the state file must not wait on it.
type StatePaths struct {
	Dir       string
	State     string
	StateLock string
	Lock      string
	Launcher  string
	Log       string
}

// Paths returns the state paths under hubScratchDir, the hub's board-level `.lym` directory.
func Paths(hubScratchDir string) StatePaths {
	dir := filepath.Join(hubScratchDir, lymdirs.BoardServeDirName)
	return StatePaths{
		Dir:       dir,
		State:     filepath.Join(dir, stateFileName),
		StateLock: filepath.Join(dir, stateLockName),
		Lock:      filepath.Join(dir, serverLockName),
		Launcher:  filepath.Join(dir, launcherFileName),
		Log:       filepath.Join(dir, serverLogName),
	}
}

// State is what a running board server records for the opener to find it: its pid, its port and its token.
type State struct {
	PID   int    `json:"pid"`
	Port  int    `json:"port"`
	Token string `json:"token"`
}

// ReadState reads the state file, ignoring the keys State does not declare.
// It reports false when no state file exists.
func ReadState(paths StatePaths) (State, bool, error) {
	return state.ReadJSON[State](paths.State, paths.StateLock)
}

// writeState writes s as the state file, then hardens the file.
func writeState(paths StatePaths, s State) error {
	if err := state.WriteJSON(paths.State, paths.StateLock, s); err != nil {
		return fmt.Errorf("write the state file: %w", err)
	}
	return hardenFile(paths.State)
}

// Live reports whether a board server holds its lock, that is whether one is starting or serving.
// It tries the lock without blocking and releases it at once.
// A free lock means no server, whatever the state file says.
// A missing state directory reads as no server, and nothing is created.
func Live(paths StatePaths) (bool, error) {
	if _, err := os.Stat(paths.Dir); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	held, acquired, err := lock.TryAcquireWriteLock(paths.Lock)
	if err != nil {
		return false, fmt.Errorf("try the board server's lock: %w", err)
	}
	if !acquired {
		return true, nil
	}
	if err := held.Release(); err != nil {
		return false, fmt.Errorf("release the board server's lock: %w", err)
	}
	return false, nil
}

// PageAddress returns the address of the board page a server on port serves.
func PageAddress(port int) string {
	return serverURL(port, routePage)
}

// serverURL returns the URL of path on the server at port, at the loopback address.
func serverURL(port int, path string) string {
	return "http://" + loopbackHost + ":" + strconv.Itoa(port) + path
}

// WriteLauncher writes the launcher page under the state directory and returns its path.
// The page's script replaces its location with the page address, carrying the token in the fragment,
// so the token never appears on the opener's command line.
func WriteLauncher(paths StatePaths, port int, token string) (string, error) {
	target, err := json.Marshal(PageAddress(port) + "#" + fragmentTokenParam + "=" + token)
	if err != nil {
		return "", fmt.Errorf("encode the launcher's address: %w", err)
	}
	page := "<!doctype html>\n<meta charset=\"utf-8\">\n<title>lym board</title>\n" +
		"<script>location.replace(" + string(target) + ");</script>\n"
	if err := fsx.AtomicWriteBytes(paths.Launcher, []byte(page)); err != nil {
		return "", fmt.Errorf("write the launcher: %w", err)
	}
	if err := hardenFile(paths.Launcher); err != nil {
		return "", err
	}
	return paths.Launcher, nil
}

// Probe reports whether the server on port answers GET /api/board with the token, past its token check.
// That is a 200, or the 500 of a server whose board does not load, whose page shows the error.
func Probe(port int, token string) bool {
	request, err := http.NewRequest(http.MethodGet, serverURL(port, routeBoard), nil)
	if err != nil {
		return false
	}
	request.Header.Set("Authorization", bearerScheme+token)
	client := &http.Client{Timeout: probeTimeout}
	response, err := client.Do(request)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	return response.StatusCode == http.StatusOK || response.StatusCode == http.StatusInternalServerError
}

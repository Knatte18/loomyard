// state.go holds the hub view server's files and the reads that describe a running server:
// the state record, the liveness test and the launcher page.

package hubview

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/movedpath"
	"github.com/Knatte18/loomyard/internal/state"
)

// File names under the server's directory.
const (
	stateFileName    = "state.json"
	stateLockName    = "state.lock"
	serverLockName   = "server.lock"
	launcherFileName = "launcher.html"
	serverLogName    = "server.log"
)

// stateDirPerm keeps the server's directory, which holds its token, to its owner.
const stateDirPerm = 0o700

// StatePaths holds where the hub view server keeps its files.
type StatePaths struct {
	// Dir is the server's directory.
	Dir string
	// State is the server's state record.
	State string
	// StateLock guards State;
	// it is never the server's own lock.
	StateLock string
	// Lock is held for as long as a server runs.
	Lock string
	// Launcher is the page that sends the browser to the server with its token.
	Launcher string
	// Log is the server's log.
	Log string
}

// Paths returns the hub view server's files under stateDir, the per-user lym state directory.
func Paths(stateDir string) StatePaths {
	dir := filepath.Join(stateDir, lymdirs.HubViewDirName)
	return StatePaths{
		Dir:       dir,
		State:     filepath.Join(dir, stateFileName),
		StateLock: filepath.Join(dir, stateLockName),
		Lock:      filepath.Join(dir, serverLockName),
		Launcher:  filepath.Join(dir, launcherFileName),
		Log:       filepath.Join(dir, serverLogName),
	}
}

// State is the record a hub view server leaves for the commands and the servers after it.
// The token is the server's credential, so the file holding it is readable by its owner alone.
type State struct {
	PID   int    `json:"pid"`
	Token string `json:"token"`
	// Port is the port of a server without dev mode.
	Port int `json:"port"`
	// DevDir is the directory of a server in dev mode.
	DevDir string `json:"dev_dir,omitempty"`
	// DevPort is the port a dev-mode server serves on, 0 in the record of a server without dev mode.
	DevPort int `json:"dev_port,omitempty"`
	// DevPorts holds every port a dev-mode server has bound, which a server without dev mode never binds.
	DevPorts []int `json:"dev_ports,omitempty"`
	// Actions holds the note of each action in flight.
	Actions []string `json:"actions,omitempty"`
	// Hubs holds the hubs handed to the server by path.
	Hubs []HandedHub `json:"hubs,omitempty"`
	// Outcomes holds how the latest action of each item ended.
	Outcomes []ActionOutcome `json:"outcomes,omitempty"`
}

// ServingPort returns the port the server of the record serves on, in dev mode or not.
func (s State) ServingPort() int {
	if s.DevPort != 0 {
		return s.DevPort
	}
	return s.Port
}

// ActionOutcome is how one item's action ended.
type ActionOutcome struct {
	// Hub is the shortname of the item's hub, and Key the item's key within it.
	Hub    string    `json:"hub"`
	Key    string    `json:"key"`
	Action string    `json:"action"`
	Ended  time.Time `json:"ended"`
	// Refusal is why the verb refused, empty for an action that succeeded.
	Refusal string `json:"refusal,omitempty"`
}

// HandedHub is one hub handed to the server by its path.
type HandedHub struct {
	Path string `json:"path"`
	// Dev marks a path a dev-mode server took.
	Dev bool `json:"dev,omitempty"`
}

// ReadState reads the state record.
// It reports false, with no error, when none exists.
func ReadState(paths StatePaths) (State, bool, error) {
	return state.ReadJSON[State](paths.State, paths.StateLock)
}

// writeState writes the state record readable by its owner alone.
func writeState(paths StatePaths, st State) error {
	if err := state.WriteJSON(paths.State, paths.StateLock, st); err != nil {
		return fmt.Errorf("write the hub view state: %w", err)
	}
	return hardenFile(paths.State)
}

// ErrServerRuns means that a running server keeps the state record from being mended.
var ErrServerRuns = errors.New("the hub view server runs and holds its list of hubs in memory")

// MendMovedHub makes the list of handed hubs name the present place of the hub that move moved.
// It reports whether the state record changed; a record that does not list the hub's former place is no change.
// It wraps ErrServerRuns, with nothing changed, when the list needs mending while a server runs.
func MendMovedHub(paths StatePaths, move movedpath.Move) (bool, error) {
	record, _, err := ReadState(paths)
	if err != nil {
		return false, fmt.Errorf("read the hub view state: %w", err)
	}
	listed := slices.ContainsFunc(record.Hubs, func(hub HandedHub) bool {
		_, moved := move.Moved(hub.Path)
		return moved
	})
	if !listed {
		return false, nil
	}
	live, err := Live(paths)
	if err != nil {
		return false, fmt.Errorf("read whether the hub view server runs: %w", err)
	}
	if live {
		return false, ErrServerRuns
	}
	if _, err := state.RewriteFile(paths.State, paths.StateLock, move.InJSON); err != nil {
		return false, fmt.Errorf("mend the hub view state: %w", err)
	}
	return true, hardenFile(paths.State)
}

// Live reports whether a server holds the server lock, which is a serving or a starting server.
// It never waits for the lock and never keeps it.
// A directory that does not exist reads as no server and is not created.
func Live(paths StatePaths) (bool, error) {
	return lock.Held(paths.Lock)
}

// WriteLauncher writes the page that sends the browser to the server st describes, at the hub shortname names.
// The browser lands on the layout whose URL segment is layout, or on the hub's first layout when layout is empty.
// It returns the page's path.
// The file is readable by its owner alone, since it holds the token.
func WriteLauncher(paths StatePaths, st State, shortname, layout string) (string, error) {
	address := fmt.Sprintf("%s%s?token=%s&hub=%s",
		Origin(st.ServingPort()), authRoute, url.QueryEscape(st.Token), url.QueryEscape(shortname))
	if layout != "" {
		address += "&layout=" + url.QueryEscape(layout)
	}
	target, err := json.Marshal(address)
	if err != nil {
		return "", fmt.Errorf("encode the launcher address: %w", err)
	}
	page := "<!doctype html>\n<meta charset=\"utf-8\">\n<title>lym view</title>\n<script>location.replace(" + string(target) + ")</script>\n"
	if err := os.MkdirAll(paths.Dir, stateDirPerm); err != nil {
		return "", fmt.Errorf("create the hub view state directory: %w", err)
	}
	if err := os.WriteFile(paths.Launcher, []byte(page), 0o600); err != nil {
		return "", fmt.Errorf("write the launcher page: %w", err)
	}
	if err := hardenFile(paths.Launcher); err != nil {
		return "", err
	}
	return paths.Launcher, nil
}

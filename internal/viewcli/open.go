// open.go holds `lym view open`: the sequence that makes sure a server runs, hands it the hub and starts the browser,
// and the server's detached spawn.

package viewcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubview"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// What `lym view open` waits with.
const (
	// openStartBound is how long open waits for a server to take its hub before it refuses.
	openStartBound = 15 * time.Second
	// openPollInterval is how often open re-reads the server's state while it waits.
	openPollInterval = time.Second
	// handTimeout bounds one hand of the hub to a server.
	handTimeout = 5 * time.Second
)

// refusalBodyLimit bounds how much of a server's refusal open repeats.
const refusalBodyLimit = 4096

// errNoServer marks a hand that reached no server holding the state's token, which the next poll tries again.
var errNoServer = errors.New("no hub view server answered")

// openCommand builds `lym view open`.
func openCommand() *cobra.Command {
	var dev string
	open := &cobra.Command{
		Use:         "open",
		Short:       "open the hub view in the default browser, starting its server when none runs",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Make sure the hub view server runs, hand it the hub this is run from, then open that hub's page
in the default browser. Run it from a worktree of a hub.
The browser opens a launcher page in the server's state directory, which carries the page's access token;
the printed address does not.

With --dev the server is in dev mode on the files of that directory, and takes no action.
A server running in another mode is ended first, once no action is in flight.

Output:
  {"ok":true,"address":"http://127.0.0.1:<port>/","launcher":"<path>","started":true}

"started" is false when a server already ran. Takes no argument, and is refused from a run's agent session.`,
		Args: cobra.NoArgs,
		RunE: clihelp.WrapRunCtx(func(ctx context.Context, out io.Writer, args []string) int {
			if err := refuseRunAgent("open"); err != nil {
				return output.Err(out, err.Error())
			}
			devDir, err := resolveDevDir(dev)
			if err != nil {
				return output.Err(out, err.Error())
			}
			fields, err := Open(ctx, "", devDir)
			if err != nil {
				return output.Err(out, err.Error())
			}
			return output.Ok(out, fields)
		}),
	}
	open.Flags().StringVar(&dev, devFlag, "", devFlagHelp)
	return open
}

// Open makes sure a hub view server runs, hands it the hub of the working directory and opens the browser on it.
// The browser lands on the layout whose URL segment is layout, or on the hub's first layout when layout is empty.
// A server in dev mode on devDir is asked for when devDir is set.
// It returns the fields of the verb's envelope: address, launcher and started.
// It does not refuse a run agent's session; its callers do.
func Open(ctx context.Context, layout, devDir string) (map[string]any, error) {
	deps, err := resolveOpenDeps(ctx)
	if err != nil {
		return nil, err
	}
	deps.DevDir = devDir
	deps.Layout = layout
	result, err := runOpen(deps)
	if err != nil {
		return nil, err
	}
	return map[string]any{"address": result.Address, "launcher": result.Launcher, "started": result.Started}, nil
}

// openDeps is what one run of open works from.
type openDeps struct {
	// Paths is where the server keeps its files.
	Paths hubview.StatePaths
	// HubPath is the hub open was run from.
	HubPath string
	// OpenerCap bounds the wait on the browser opener; zero waits until it exits.
	OpenerCap time.Duration
	// DevDir is the dev directory of the server asked for, empty for a server without dev mode.
	DevDir string
	// Layout is the URL segment of the layout the browser lands on, empty for the hub's first layout.
	Layout string
	// Note shows the operator one line of what open waits for.
	Note func(line string)
}

// resolveOpenDeps resolves the hub of the working directory and the server's files.
// A named agent session, such as an orch's, waits on the opener only as long as its keep-warm cap allows.
func resolveOpenDeps(ctx context.Context) (openDeps, error) {
	location, hubPath, err := resolveWorkingHub(ctx)
	if err != nil {
		return openDeps{}, err
	}
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return openDeps{}, err
	}
	deps := openDeps{
		Paths:   hubview.Paths(stateDir),
		HubPath: hubPath,
		// Standard output holds the verb's envelope alone.
		Note: func(line string) { fmt.Fprintln(os.Stderr, line) },
	}
	if strand := os.Getenv(agentname.StrandNameEnv); strand != "" {
		deps.OpenerCap = shuttleengines.KeepWarm(fabricengine.ConfigDirs(location), strand).Cap
	}
	return deps, nil
}

// resolveWorkingHub returns the location of the working directory and the path of its hub.
// It refuses a hub the server would refuse, so the refusal comes before any server is started.
func resolveWorkingHub(ctx context.Context) (*lymcwd.Location, string, error) {
	outsideHub := func(err error) error {
		return fmt.Errorf("lym view open hands the server the hub it is run from, and none resolves here: %w: "+
			"way forward: run it from a worktree of a hub", err)
	}
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return nil, "", outsideHub(err)
	}
	location, err := lymcwd.Resolve(cwd)
	if err != nil {
		return nil, "", outsideHub(err)
	}
	hubPath, err := checkHandedHub(location.HubPath)
	if err != nil {
		// Any git worktree resolves with its parent directory as the hub, and only a hub holds a Bolt checkout.
		if _, statErr := os.Stat(fabriclayout.BoltDir(location.HubPath)); errors.Is(statErr, os.ErrNotExist) {
			return nil, "", outsideHub(err)
		}
		return nil, "", err
	}
	return location, hubPath, nil
}

// openResult is what a successful open reports.
type openResult struct {
	// Address is the server's address, which carries no token.
	Address string
	// Launcher is the launcher page the browser was opened on.
	Launcher string
	// Started reports whether this open started the server.
	Started bool
}

// runOpen makes sure a server runs, hands it the hub, writes the launcher page and starts the browser opener on it.
func runOpen(deps openDeps) (openResult, error) {
	st, started, err := handToServer(deps)
	if err != nil {
		return openResult{}, err
	}
	// The server has just taken the hub, which it does only for a hub with a recorded shortname.
	shortname, _ := fabricengine.ReadShortname(fabriclayout.BoltDir(deps.HubPath))
	launcher, err := hubview.WriteLauncher(deps.Paths, st, shortname, deps.Layout)
	if err != nil {
		return openResult{}, err
	}
	if err := awaitOpener(launcher, deps.OpenerCap); err != nil {
		return openResult{}, fmt.Errorf("the opener %s failed: %w: way forward: open %s in a browser by hand", openerName, err, launcher)
	}
	return openResult{Address: hubview.Origin(st.ServingPort()) + "/", Launcher: launcher, Started: started}, nil
}

// handToServer waits up to openStartBound for a server of the asked mode to take the hub.
// It returns that server's state and reports whether this call started a server.
// A running server of another mode is ended first, and the wait for that is outside the bound.
// A held server lock reads as a live or starting server, which is waited on.
// A free lock gets a new server, so one that exits while it is waited on is replaced.
// A server that replaces itself with its new binary frees its lock for a moment.
// A lock that was held is therefore taken as free only when two polls in a row find it so.
func handToServer(deps openDeps) (hubview.State, bool, error) {
	deadline := time.Now().Add(openStartBound)
	started := false
	lockWasHeld, freeAtLastPoll := false, false
	// The record a previous server left is told from the new one's by its token.
	previousToken := ""
	for {
		// The state is read anew at each poll, since a starting server holds its lock before it replaces the previous record.
		if st, running := runningState(deps.Paths, previousToken); running {
			if st.DevDir != deps.DevDir {
				if err := awaitActionsAndEnd(deps.Paths, deps.OpenerCap, deps.Note); err != nil {
					return hubview.State{}, false, err
				}
				// The ended server freed its lock for good, so the next one is started at once.
				lockWasHeld, started = false, false
				deadline = time.Now().Add(openStartBound)
			} else {
				lockWasHeld = true
				err := handHub(st, deps.HubPath)
				if err == nil {
					return st, started, nil
				}
				if !errors.Is(err, errNoServer) {
					return hubview.State{}, false, err
				}
			}
		}
		if !started {
			live, err := hubview.Live(deps.Paths)
			if err != nil {
				return hubview.State{}, false, err
			}
			switch {
			case live:
				lockWasHeld, freeAtLastPoll = true, false
			case lockWasHeld && !freeAtLastPoll:
				freeAtLastPoll = true
			default:
				if previous, found, err := hubview.ReadState(deps.Paths); err == nil && found {
					previousToken = previous.Token
				}
				if err := spawnServer(deps.Paths.Dir, deps.Paths.Log, deps.DevDir); err != nil {
					return hubview.State{}, false, fmt.Errorf("start the hub view server: %w: way forward: check that lym runs "+
						"from this shell and read the server log %s, then run lym view open again", err, deps.Paths.Log)
				}
				started = true
			}
		}
		if !time.Now().Before(deadline) {
			return hubview.State{}, false, fmt.Errorf("the hub view server did not answer within %s: way forward: "+
				"read the server log %s for why it ended and clear that cause, "+
				"or, when its last pid line names a process that still runs, end that process, then run lym view open again",
				openStartBound, deps.Paths.Log)
		}
		time.Sleep(openPollInterval)
	}
}

// awaitActionsAndEnd stops the server the state record names and waits until it has released the server lock.
// The server ends only once no action is in flight, and note is told the actions it still waits for.
// A limit above zero bounds the wait, and zero waits until the server ends.
func awaitActionsAndEnd(paths hubview.StatePaths, limit time.Duration, note func(string)) error {
	st, found, err := hubview.ReadState(paths)
	if err != nil || !found {
		return err
	}
	if err := proc.SignalProcess(st.PID, false); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("stop the hub view server, pid %d: %w: way forward: end that process, "+
			"then run lym view open again", st.PID, err)
	}
	var capped <-chan time.Time
	if limit > 0 {
		capped = time.After(limit)
	}
	noted := ""
	for {
		live, err := hubview.Live(paths)
		if err != nil || !live {
			return err
		}
		st, _, err := hubview.ReadState(paths)
		if err != nil {
			return err
		}
		actions := strings.Join(st.Actions, ", ")
		if actions != "" && actions != noted {
			note("waiting for the hub view server to end, which waits for these actions: " + actions)
			noted = actions
		}
		select {
		case <-capped:
			if actions == "" {
				return errors.New("the hub view server has not ended yet; way forward: run lym view open again")
			}
			return fmt.Errorf("the hub view server still waits for these actions: %s; end each with the end action "+
				"on its item, or end the process the note names, then run lym view open again", actions)
		case <-time.After(openPollInterval):
		}
	}
}

// runningState reads the server state and reports whether it describes a running server:
// its process runs and the server lock is held.
func runningState(paths hubview.StatePaths, previousToken string) (hubview.State, bool) {
	st, found, err := hubview.ReadState(paths)
	if err != nil || !found || (previousToken != "" && st.Token == previousToken) || !proc.IsRunning(st.PID) {
		return hubview.State{}, false
	}
	if live, err := hubview.Live(paths); err != nil || !live {
		return hubview.State{}, false
	}
	return st, true
}

// handHub posts hubPath to the server st describes, to add it to the server's handed hubs.
// A server that cannot be reached, or holds another token, gives errNoServer.
// Any other answer but success is the server's refusal.
func handHub(st hubview.State, hubPath string) error {
	form := url.Values{hubview.HubsPathField: {hubPath}}.Encode()
	port := st.ServingPort()
	request, err := http.NewRequest(http.MethodPost, hubview.Origin(port)+hubview.HubsRoute, strings.NewReader(form))
	if err != nil {
		return fmt.Errorf("build the hand of the hub: %w", err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Origin", hubview.Origin(port))
	request.AddCookie(&http.Cookie{Name: hubview.CookieName(port), Value: st.Token})

	client := &http.Client{Timeout: handTimeout}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("%w: %v", errNoServer, err)
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusUnauthorized:
		return fmt.Errorf("%w: the server on port %d holds another token", errNoServer, port)
	}
	// A body that cannot be read leaves the status to name the refusal.
	body, _ := io.ReadAll(io.LimitReader(response.Body, refusalBodyLimit))
	refusal := fmt.Sprintf("the hub view server refused the hub %s with %s: %s",
		hubPath, response.Status, strings.TrimSpace(string(body)))
	// The refusal of a hub that fails the server's check carries its own way forward.
	if response.StatusCode != http.StatusUnprocessableEntity {
		refusal += fmt.Sprintf(": way forward: end the server process %d, then run lym view open again", st.PID)
	}
	return errors.New(refusal)
}

// spawnServer starts `<this binary> view serve` detached, with dir as its working directory.
// The server is in dev mode on devDir when it is set.
// The server's stderr is appended to the log at logPath, and the child is reaped in the background.
func spawnServer(dir, logPath, devDir string) error {
	exe, err := selfexec.LymBinary()
	if err != nil {
		return fmt.Errorf("resolve this binary: %w", err)
	}
	// The directory holds the server's token, so it is its owner's alone.
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return fmt.Errorf("create the server log directory: %w", err)
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open the server log: %w", err)
	}
	defer logFile.Close()

	args := []string{"view", "serve"}
	if devDir != "" {
		args = append(args, "--"+devFlag, devDir)
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	cmd.Stderr = logFile
	proc.Detach(cmd)
	logger.Info("view: spawning the detached hub view server", "exe", exe, "dir", dir, "log", logPath)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", exe, err)
	}
	proc.Reap(cmd)
	return nil
}

// awaitOpener starts the browser opener on path and waits for it to exit, at most limit when limit is above zero.
// An opener still running at the limit is left running, as one that blocks until the browser closes does.
func awaitOpener(path string, limit time.Duration) error {
	cmd := openerCommand(path)
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	// One goroutine waits on the process, so the opener is reaped and a failed exit reaches the caller.
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	var capped <-chan time.Time
	if limit > 0 {
		capped = time.After(limit)
	}
	select {
	case err := <-exited:
		return err
	case <-capped:
		return nil
	}
}

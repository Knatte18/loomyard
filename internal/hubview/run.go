// run.go is the hub view server's lifecycle:
// the single-instance lock, the listener and state record, the watch loop and the ways a server ends.

package hubview

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
)

// ReexecEnv is the environment variable a server sets before it replaces itself with its new binary.
// The new process is to keep the previous server's token, so that open pages go on refreshing.
const ReexecEnv = "LYM_VIEW_REEXEC"

// The watch loop's timer starts at watchBaseInterval and doubles to watchCeilingInterval
// while no authorized request comes,
// and returns to watchBaseInterval when one does.
const (
	watchBaseInterval    = time.Second
	watchCeilingInterval = 8 * time.Second
)

// readHeaderTimeout bounds how long a connection may take to send its request header.
const readHeaderTimeout = 10 * time.Second

// The reasons a server exits.
const (
	exitReplaced = "replaced"
	exitIdle     = "idle"
	exitStopped  = "stopped"
)

// ErrRunning is what Run returns when another server already holds the server lock.
var ErrRunning = errors.New("another hub view server is running")

// Options holds what Run is built from.
type Options struct {
	// Paths is where the server keeps its files.
	Paths StatePaths
	// LockWait is how long Run waits for the server lock before it returns ErrRunning.
	LockWait time.Duration
	// IdleBound is how long the server serves with no authorized request before it exits.
	IdleBound time.Duration
	// ShutdownBound is how long an exiting server waits for its requests in flight before it closes their connections.
	ShutdownBound time.Duration
	// KeepIdentity keeps the previous server's token instead of drawing a new one.
	KeepIdentity bool
	// DevDir puts the server in dev mode on that directory;
	// empty is no dev mode.
	DevDir string
	// CheckHub resolves a handed path to its absolute form, or refuses it with the cause.
	CheckHub func(path string) (string, error)
	// ListHubs returns every hub of the machine, the handed ones included.
	ListHubs func(handed []string) []Hub
	// CheckBinary replaces the process when its binary was replaced on disk.
	// It runs beforeExec right before the replacement, and failed when the replacement fails.
	CheckBinary func(beforeExec func(), failed func(error))
	// Replaced reports whether the binary was replaced on disk;
	// nil reads as not replaced.
	// CheckBinary runs only once it answered true and no action is in flight.
	Replaced func() bool
	// LymBinary names the binary an action's child runs.
	LymBinary func() (string, error)
	// ActionWait is how long a request waits on its action's child;
	// zero is the default bound.
	ActionWait time.Duration
	// Setenv sets a variable of the environment the replacement starts with;
	// nil is os.Setenv.
	Setenv func(key, value string) error
	// Listen opens the server's listener, which implements syscall.Conn and whose address is a *net.TCPAddr;
	// nil is net.Listen.
	Listen func(network, address string) (net.Listener, error)
	// Inherited is the listener a replaced server left open.
	// When it is on the previous server's port for this mode, the server serves on it instead of opening one.
	// The server closes a listener on any other port.
	// nil is none.
	Inherited net.Listener
	// Log receives the server's log lines.
	Log io.Writer
	// Now is the clock the idle exit and the request stamp read.
	Now func() time.Time
	// After returns a channel that delivers once the duration has passed.
	After func(time.Duration) <-chan time.Time

	// beforeExec and execFailed are the running server's two callbacks to CheckBinary.
	beforeExec func()
	execFailed func(error)
}

// Run serves the hub view on a loopback port until it is idle, ctx ends or replacing its binary fails.
// Each of those exits waits until no action is in flight.
// It returns nil when it exits cleanly, and the failure's error when the replacement failed.
// It returns ErrRunning, having written nothing, when another server holds the server lock.
// On exit the server stops taking connections.
// It waits up to ShutdownBound for the requests in flight, and only then releases the lock.
func Run(ctx context.Context, opts Options) error {
	if opts.Setenv == nil {
		opts.Setenv = os.Setenv
	}
	if opts.Listen == nil {
		opts.Listen = net.Listen
	}
	if err := os.MkdirAll(opts.Paths.Dir, stateDirPerm); err != nil {
		return fmt.Errorf("create the hub view state directory: %w", err)
	}
	serverLock, acquired, err := lock.AcquireWriteLockWithin(opts.Paths.Lock, opts.LockWait)
	if err != nil {
		return err
	}
	if !acquired {
		return ErrRunning
	}
	serverLock.MarkLasting()
	releaseLock := sync.OnceValue(serverLock.Release)
	defer releaseLock()

	previous, _, err := ReadState(opts.Paths)
	if err != nil {
		return fmt.Errorf("read the hub view state; remove %s to start over: %w", opts.Paths.State, err)
	}
	starting, err := startingState(opts, previous)
	if err != nil {
		return err
	}
	listener, err := listenForMode(opts, previous, &starting)
	if err != nil {
		return err
	}
	record := &stateRecord{paths: opts.Paths, state: starting}
	if err := record.write(); err != nil {
		_ = listener.Close()
		return err
	}
	if _, err := fmt.Fprintf(opts.Log, "lym view serve pid %d\n", starting.PID); err != nil {
		_ = listener.Close()
		return fmt.Errorf("write the hub view log: %w", err)
	}

	handed := make([]string, 0, len(starting.Hubs))
	for _, hub := range starting.Hubs {
		handed = append(handed, hub.Path)
	}
	server := NewServer(ServerConfig{
		Token:           starting.Token,
		Port:            starting.ServingPort(),
		DevDir:          starting.DevDir,
		Handed:          handed,
		ListHubs:        opts.ListHubs,
		CheckHub:        opts.CheckHub,
		HandedChanged:   record.setHanded,
		Now:             opts.Now,
		LymBinary:       opts.LymBinary,
		ActionWait:      opts.ActionWait,
		Outcomes:        starting.Outcomes,
		OutcomesChanged: record.setOutcomes,
	})
	server.life.changed = func(notes []string) {
		if err := record.setActions(notes); err != nil {
			fmt.Fprintf(opts.Log, "lym view serve: %v\n", err)
		}
	}
	httpServer := &http.Server{Handler: server, ReadHeaderTimeout: readHeaderTimeout}
	serveCtx, stopServing := context.WithCancel(ctx)
	defer stopServing()
	serveErrors := make(chan error, 1)
	go func() {
		serveErrors <- httpServer.Serve(listener)
		stopServing()
	}()

	var execErr error
	closeKept := func() {}
	opts.beforeExec = func() {
		if err := opts.Setenv(ReexecEnv, "1"); err != nil {
			fmt.Fprintf(opts.Log, "lym view serve could not set %s: %v\n", ReexecEnv, err)
		}
		if err := record.write(); err != nil {
			fmt.Fprintf(opts.Log, "lym view serve: %v\n", err)
		}
		// A child started from here on would inherit the kept descriptor, so it is opened as late as possible.
		if descriptor, closeDescriptor, err := keepAcrossExec(listener); err != nil {
			fmt.Fprintf(opts.Log, "lym view serve could not keep its port open: %v\n", err)
		} else if err := opts.Setenv(ListenerEnv, strconv.Itoa(descriptor)); err != nil {
			fmt.Fprintf(opts.Log, "lym view serve could not set %s: %v\n", ListenerEnv, err)
			// A replacement that does not know of the socket could not open its port again while it is held.
			closeDescriptor()
		} else {
			closeKept = closeDescriptor
		}
		// Both close errors are moot: the replacement drops both descriptors,
		// and a failed one ends the server.
		_ = listener.Close()
		_ = httpServer.Close()
		if err := releaseLock(); err != nil {
			fmt.Fprintf(opts.Log, "lym view serve: %v\n", err)
		}
	}
	opts.execFailed = func(err error) {
		closeKept()
		execErr = fmt.Errorf("replace the hub view server with its new binary: %w", err)
		fmt.Fprintf(opts.Log, "lym view serve: %v\n", execErr)
	}

	reason := watchServer(serveCtx, opts, server)
	fmt.Fprintf(opts.Log, "lym view serve exits: %s\n", reason)

	httpServer.SetKeepAlivesEnabled(false)
	_ = listener.Close()
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), opts.ShutdownBound)
	// Shutdown also reports the listener this function already closed;
	// what it waits for is the requests in flight.
	shutdownErr := httpServer.Shutdown(shutdownCtx)
	cancelShutdown()
	if errors.Is(shutdownErr, context.DeadlineExceeded) {
		fmt.Fprintf(opts.Log, "lym view serve closes the requests still in flight after %s\n", opts.ShutdownBound)
		_ = httpServer.Close()
	}

	exitErr := errors.Join(execErr, releaseLock())
	if serveErr := <-serveErrors; !errors.Is(serveErr, net.ErrClosed) && !errors.Is(serveErr, http.ErrServerClosed) {
		exitErr = errors.Join(exitErr, fmt.Errorf("serve the hub view: %w", serveErr))
	}
	return exitErr
}

// startingState returns the record a starting server writes, its ports aside.
// It keeps the ports dev-mode servers have bound and every handed hub that still passes the check.
// A server without dev mode drops the hubs a dev-mode server took.
// The action outcomes are kept only along with the identity.
func startingState(opts Options, previous State) (State, error) {
	starting := State{PID: os.Getpid(), Token: previous.Token, DevDir: opts.DevDir, DevPorts: previous.DevPorts}
	if opts.KeepIdentity {
		starting.Outcomes = previous.Outcomes
	}
	if !opts.KeepIdentity || starting.Token == "" {
		raw := make([]byte, 16)
		if _, err := rand.Read(raw); err != nil {
			return State{}, fmt.Errorf("draw the hub view token: %w", err)
		}
		starting.Token = hex.EncodeToString(raw)
	}
	for _, hub := range previous.Hubs {
		if hub.Dev && opts.DevDir == "" {
			continue
		}
		resolved, err := opts.CheckHub(hub.Path)
		if err != nil {
			fmt.Fprintf(opts.Log, "lym view serve drops the handed hub %s: %v\n", hub.Path, err)
			continue
		}
		starting.Hubs = append(starting.Hubs, HandedHub{Path: resolved, Dev: hub.Dev})
	}
	return starting, nil
}

// listenForMode returns the listener of the starting server's mode and records its port in starting.
// It is the inherited listener when that one is on the previous server's port for this mode;
// an inherited listener on another port is closed.
// A dev-mode server and a server without dev mode never bind each other's port.
// A dev-mode server takes its previous port again only when it replaces itself.
func listenForMode(opts Options, previous State, starting *State) (net.Listener, error) {
	wanted, excluded := previous.Port, previous.DevPorts
	if opts.DevDir != "" {
		wanted, excluded = 0, []int{previous.Port}
		if opts.KeepIdentity {
			wanted = previous.DevPort
		}
	}
	listener := opts.Inherited
	if listener != nil {
		if port := listener.Addr().(*net.TCPAddr).Port; port != wanted {
			fmt.Fprintf(opts.Log, "lym view serve closes the inherited socket on port %d, which is not its previous port\n", port)
			_ = listener.Close()
			listener = nil
		}
	}
	if listener == nil {
		var err error
		if listener, err = listenLoopback(opts.Listen, wanted, excluded); err != nil {
			return nil, err
		}
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if opts.DevDir == "" {
		starting.Port = port
		return listener, nil
	}
	starting.Port, starting.DevPort = previous.Port, port
	if !slices.Contains(starting.DevPorts, port) {
		starting.DevPorts = append(starting.DevPorts, port)
	}
	return listener, nil
}

// listenLoopback returns a listener that listen opened on the loopback port previous when it is free and not excluded.
// Otherwise the listener is on a free port that is not excluded.
func listenLoopback(
	listen func(network, address string) (net.Listener, error), previous int, excluded []int,
) (net.Listener, error) {
	if previous != 0 && !slices.Contains(excluded, previous) {
		if listener, err := listen("tcp", net.JoinHostPort(loopbackHost, strconv.Itoa(previous))); err == nil {
			return listener, nil
		}
	}
	// A rejected listener stays open until a port is chosen, so that no port is offered twice.
	var rejected []net.Listener
	defer func() {
		for _, listener := range rejected {
			_ = listener.Close()
		}
	}()
	for {
		listener, err := listen("tcp", net.JoinHostPort(loopbackHost, "0"))
		if err != nil {
			return nil, fmt.Errorf("listen on the loopback address: %w", err)
		}
		if !slices.Contains(excluded, listener.Addr().(*net.TCPAddr).Port) {
			return listener, nil
		}
		rejected = append(rejected, listener)
	}
}

// stateRecord is a running server's state record.
// It is safe for concurrent use.
type stateRecord struct {
	paths StatePaths

	mu    sync.Mutex
	state State
}

// write persists the record.
func (r *stateRecord) write() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return writeState(r.paths, r.state)
}

// setHanded persists the record with handed as its handed hubs.
// A path the record holds keeps its mark,
// and a dev-mode server marks each new one.
func (r *stateRecord) setHanded(handed []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	next := r.state
	marks := map[string]bool{}
	for _, hub := range r.state.Hubs {
		marks[hub.Path] = hub.Dev
	}
	next.Hubs = make([]HandedHub, 0, len(handed))
	for _, path := range handed {
		dev, held := marks[path]
		if !held {
			dev = r.state.DevDir != ""
		}
		next.Hubs = append(next.Hubs, HandedHub{Path: path, Dev: dev})
	}
	if err := writeState(r.paths, next); err != nil {
		return err
	}
	r.state = next
	return nil
}

// setOutcomes persists the record with outcomes as its action outcomes.
func (r *stateRecord) setOutcomes(outcomes []ActionOutcome) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	next := r.state
	next.Outcomes = outcomes
	if err := writeState(r.paths, next); err != nil {
		return err
	}
	r.state = next
	return nil
}

// setActions persists the record with notes as its actions in flight.
func (r *stateRecord) setActions(notes []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	next := r.state
	next.Actions = notes
	if err := writeState(r.paths, next); err != nil {
		return err
	}
	r.state = next
	return nil
}

// replaceAttempts is how many replacement attempts that try no exec end a server whose binary was replaced.
const replaceAttempts = 2

// watchServer returns the reason a running server should exit:
// its binary was replaced, the idle bound passed or ctx ended.
// None of these ends the server while an action is in flight.
func watchServer(ctx context.Context, opts Options, server *Server) string {
	interval := watchBaseInterval
	seen := server.lastRequest()
	replaced, attempts := false, 0
	for {
		select {
		case <-ctx.Done():
			return stopServer(opts, server)
		case <-opts.After(interval):
		}

		// The answer is kept, since each true answer is logged.
		if !replaced && opts.Replaced != nil {
			replaced = opts.Replaced()
		}
		last := server.lastRequest()
		_, exit := server.life.check(replaced, opts.Now().Sub(last) >= opts.IdleBound, false)
		if exit && !replaced {
			return exitIdle
		}
		if exit {
			// A successful exec does not return, so every return is a failure or an attempt that tried none.
			failed := false
			opts.CheckBinary(opts.beforeExec, func(err error) {
				failed = true
				opts.execFailed(err)
			})
			attempts++
			if failed || attempts == replaceAttempts {
				return exitReplaced
			}
		}

		if last.Equal(seen) {
			interval = min(interval*2, watchCeilingInterval)
		} else {
			interval = watchBaseInterval
		}
		seen = last
	}
}

// stopServer waits until no action is in flight and returns the reason of a stop.
func stopServer(opts Options, server *Server) string {
	for {
		if _, exit := server.life.check(false, false, true); exit {
			return exitStopped
		}
		<-opts.After(watchBaseInterval)
	}
}

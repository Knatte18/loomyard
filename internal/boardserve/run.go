// run.go runs one board server from taking the hub's server lock to its last answered request.
// It holds the watch loop that follows the board and decides when the server exits.

package boardserve

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fswatch"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	// watchBaseInterval is the watch loop's first timer, and the least time between the starts of two wakes by event.
	watchBaseInterval = time.Second
	// watchMaxInterval is where the watch loop's timer stops doubling while the board is unchanged.
	watchMaxInterval = 8 * time.Second
)

// requestHeaderTimeout bounds how long a connection may take to send its request's headers,
// so an exiting server does not wait on one that never does.
const requestHeaderTimeout = 10 * time.Second

// tokenBytes is the length of the server's random token before hex encoding.
const tokenBytes = 16

// The reasons the watch loop ends the server.
const (
	exitReplaced = "replaced"
	exitIdle     = "idle"
)

// Options is what Run serves with.
type Options struct {
	Paths StatePaths
	// Board is the board the server reads and writes.
	Board *boardengine.Board
	// BoardPath is the board's data directory.
	BoardPath string
	// LockWait is how long Run waits for the server lock, long enough to outlast a reading of whether a server runs.
	LockWait time.Duration
	// IdleBound is how long the server stays up with no API request.
	IdleBound time.Duration
	// PollBound is the longest a request waits for the board to change.
	PollBound time.Duration
	// Log is the writer the server logs to.
	Log io.Writer
	// Register records the server's process once it holds the lock.
	Register func() error
	// Replaced reports whether the server's binary was replaced.
	Replaced func() bool
	// Watch opens a watch on the named files of a directory; when it fails, the server follows the board by its timer.
	Watch func(dir string, names ...string) (*fswatch.Watcher, error)
	// Now and After are the clock of the idle bound and the watch loop.
	Now   func() time.Time
	After func(time.Duration) <-chan time.Time
}

// ErrRunning reports that another board server holds the hub's server lock.
var ErrRunning = errors.New("boardserve: a board server is already running")

// Run serves the board on a loopback port.
// It stops when ctx ends, the binary is replaced or no API request arrives in the idle bound.
// It returns ErrRunning, having changed neither the log nor the state, when another server holds the lock.
// On exit it stops taking connections, releases the lock and then waits for the requests in flight,
// so a write that has started completes.
// The state file stays behind for the next server to remove.
func Run(ctx context.Context, opts Options) error {
	if err := os.MkdirAll(opts.Paths.Dir, 0o755); err != nil {
		return fmt.Errorf("boardserve: create %s: %w", opts.Paths.Dir, err)
	}
	held, acquired, err := lock.AcquireWriteLockWithin(opts.Paths.Lock, opts.LockWait)
	if err != nil {
		return fmt.Errorf("boardserve: take the server lock: %w", err)
	}
	if !acquired {
		return ErrRunning
	}
	release := sync.OnceValue(held.Release)
	defer func() { _ = release() }()

	// The log is emptied only under the lock, so it always names the server that holds it.
	if err := os.Truncate(opts.Paths.Log, 0); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("boardserve: empty the server log: %w", err)
	}
	// The pid goes into the log file itself, so a server run by hand on a terminal records it there too.
	logFile, err := os.OpenFile(opts.Paths.Log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("boardserve: open the server log: %w", err)
	}
	_, err = fmt.Fprintf(logFile, "lym board serve pid %d\n", os.Getpid())
	if err := errors.Join(err, logFile.Close()); err != nil {
		return fmt.Errorf("boardserve: write the server log: %w", err)
	}
	if err := os.Remove(opts.Paths.State); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("boardserve: remove the previous server's state: %w", err)
	}
	if err := opts.Register(); err != nil {
		return fmt.Errorf("boardserve: register the server process: %w", err)
	}

	listener, err := net.Listen("tcp4", loopbackHost+":0")
	if err != nil {
		return fmt.Errorf("boardserve: listen: %w", err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	secret := make([]byte, tokenBytes)
	if _, err := rand.Read(secret); err != nil {
		return fmt.Errorf("boardserve: draw the token: %w", err)
	}
	token := hex.EncodeToString(secret)
	server, err := NewServer(ServerConfig{
		Board: opts.Board, BoardPath: opts.BoardPath, Token: token, Port: port, LongPollBound: opts.PollBound, Now: opts.Now,
	})
	if err != nil {
		return fmt.Errorf("boardserve: %w", err)
	}
	if err := writeState(opts.Paths, State{PID: os.Getpid(), Port: port, Token: token}); err != nil {
		return err
	}

	httpServer := &http.Server{
		Handler:           server,
		ErrorLog:          log.New(opts.Log, "", log.LstdFlags),
		ReadHeaderTimeout: requestHeaderTimeout,
	}
	watchContext, stopWatching := context.WithCancel(ctx)
	defer stopWatching()
	served := make(chan error, 1)
	go func() {
		served <- httpServer.Serve(listener)
		stopWatching()
	}()

	reason := watchBoard(watchContext, opts, server)
	logger.Info("boardserve: the server exits", "reason", reason)

	// The lock is released only once no new connection is taken, and before the wait on the requests in flight,
	// so the next server may start while a write here completes.
	httpServer.SetKeepAlivesEnabled(false)
	_ = listener.Close()
	releaseErr := release()
	server.beginDrain()
	// Its one error is that of closing the listener a second time.
	_ = httpServer.Shutdown(context.Background())
	if err := <-served; !errors.Is(err, net.ErrClosed) && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("boardserve: serve: %w", err)
	}
	return releaseErr
}

// watchBoard follows the board's revision until the server should exit or ctx ends.
// It wakes the server's waiting requests when the revision changes.
// It returns why the server should exit, or "" when ctx ended.
// It wakes on a change event of the board's file or on a timer that backs off while the board is unchanged.
func watchBoard(ctx context.Context, opts Options, server *Server) string {
	var watched <-chan fswatch.Event
	watcher, err := opts.Watch(opts.BoardPath, boardengine.BoardFileName)
	if err != nil {
		logger.Debug("boardserve: could not watch the board; the timer alone reads it", "error", err)
	} else {
		defer watcher.Close()
		watched = watcher.Events()
	}

	server.mu.Lock()
	revision := server.revision
	server.mu.Unlock()
	interval := watchBaseInterval
	timer := opts.After(interval)
	// events is nil while an event waits for the floor to pass.
	events := watched
	var lastWake time.Time
	for {
		select {
		case <-ctx.Done():
			return ""
		case _, open := <-events:
			if !open {
				events, watched = nil, nil
				continue
			}
			if wait := lastWake.Add(watchBaseInterval).Sub(opts.Now()); wait > 0 {
				events = nil
				timer = opts.After(wait)
				continue
			}
		case <-timer:
		}
		lastWake = opts.Now()
		events = watched

		current, err := boardengine.BoardRevision(opts.BoardPath)
		switch {
		case err != nil:
			logger.Debug("boardserve: could not read the board's revision", "error", err)
			interval = min(2*interval, watchMaxInterval)
		case current != revision:
			revision = current
			server.BoardChanged(current)
			interval = watchBaseInterval
		default:
			interval = min(2*interval, watchMaxInterval)
		}
		if opts.Replaced() {
			return exitReplaced
		}
		if opts.Now().Sub(server.lastAPIRequest()) >= opts.IdleBound {
			return exitIdle
		}
		timer = opts.After(interval)
	}
}

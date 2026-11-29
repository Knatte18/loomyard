// run.go runs the one board server of a hub.
// It takes the server lock, serves on a loopback port and watches the board.
// It exits when idle or replaced.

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
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fswatch"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/state"
)

const (
	// watchBase and watchCeiling bound the timer of the watch loop.
	// The timer doubles from the first to the second while the board does not change.
	watchBase    = time.Second
	watchCeiling = 8 * time.Second
	// tokenBytes is the entropy of a server's token.
	tokenBytes = 16
	// headerBound is how long a connection may take to send a request's headers.
	headerBound = 10 * time.Second
	// The reasons the watch loop ends a server for.
	exitReplaced = "replaced"
	exitIdle     = "idle"
)

// Options configures Run.
type Options struct {
	Paths StatePaths
	Board *boardengine.Board
	// BoardPath is the board directory Board reads and writes.
	BoardPath string
	// LockWait is how long Run waits for the server lock, so a momentary liveness read does not turn it away.
	LockWait time.Duration
	// IdleBound is how long the server lives with no request to the board.
	IdleBound time.Duration
	// PollBound bounds how long a request waits for the board to change.
	PollBound time.Duration
	// Log is the writer of the server log.
	Log io.Writer
	// Register records the server's process, once it holds the lock.
	Register func() error
	// Replaced reports whether the server's binary was replaced.
	Replaced func() bool
	// Watch delivers an event for each change of the entry name in dir, until stop is called.
	// When it fails, the server's timer alone notices a changed board.
	Watch func(dir, name string) (events <-chan fswatch.Event, stop func(), err error)
	Now   func() time.Time
	After func(time.Duration) <-chan time.Time
}

// ErrRunning reports that another server holds the hub's lock.
var ErrRunning = errors.New("boardserve: another board server holds this hub's lock")

// Run serves the board on a loopback port until ctx ends, the binary is replaced or the server goes idle.
// It then returns nil once the requests in flight have been answered.
// It returns ErrRunning, having written neither the log nor the state, when another server holds the lock.
// The lock is released as soon as the server takes no new connection, ahead of the requests in flight.
func Run(ctx context.Context, opts Options) error {
	if err := os.MkdirAll(opts.Paths.Dir, 0o700); err != nil {
		return fmt.Errorf("create the board server directory: %w", err)
	}
	held, acquired, err := lock.AcquireWriteLockWithin(opts.Paths.Lock, opts.LockWait)
	if err != nil {
		return fmt.Errorf("take the board server lock: %w", err)
	}
	if !acquired {
		return ErrRunning
	}
	released := false
	release := func() {
		if released {
			return
		}
		released = true
		if err := held.Release(); err != nil {
			logger.Warn("boardserve: could not release the server lock", "error", err)
		}
	}
	defer release()

	// The log of the server that holds the lock opens with its pid, so a caller can name the process to end.
	if err := os.WriteFile(opts.Paths.Log, nil, 0o600); err != nil {
		return fmt.Errorf("truncate the board server log: %w", err)
	}
	if _, err := fmt.Fprintf(opts.Log, "lym board serve pid %d\n", os.Getpid()); err != nil {
		return fmt.Errorf("write the board server log: %w", err)
	}
	if err := os.Remove(opts.Paths.State); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the previous board server state: %w", err)
	}
	if err := opts.Register(); err != nil {
		return fmt.Errorf("register the board server: %w", err)
	}

	listener, err := net.Listen("tcp", net.JoinHostPort(loopbackHost, "0"))
	if err != nil {
		return fmt.Errorf("bind the board server: %w", err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port

	secret := make([]byte, tokenBytes)
	if _, err := rand.Read(secret); err != nil {
		return fmt.Errorf("draw the board server token: %w", err)
	}
	token := hex.EncodeToString(secret)

	handler, err := NewServer(ServerConfig{
		Board: opts.Board, BoardPath: opts.BoardPath, Token: token, Port: port, LongPoll: opts.PollBound, Now: opts.Now,
	})
	if err != nil {
		return err
	}
	if err := state.WriteJSON(opts.Paths.State, opts.Paths.State+recordLockSuffix, State{PID: os.Getpid(), Port: port, Token: token}); err != nil {
		return fmt.Errorf("write the board server state: %w", err)
	}
	if err := hardenFile(opts.Paths.State); err != nil {
		return err
	}

	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: headerBound,
		ErrorLog:          log.New(opts.Log, "", log.LstdFlags),
	}
	watching, stopWatching := context.WithCancel(ctx)
	defer stopWatching()
	serveFailed := make(chan error, 1)
	go func() {
		serveFailed <- server.Serve(listener)
		stopWatching()
	}()

	reason := watchBoard(watching, opts, handler)
	select {
	case err := <-serveFailed:
		return fmt.Errorf("serve the board: %w", err)
	default:
	}
	logger.Info("boardserve: the server is exiting", "reason", reason)

	// The lock is released with no new connection possible and before the drain,
	// so the next server can start while a write here still completes.
	server.SetKeepAlivesEnabled(false)
	_ = listener.Close()
	release()
	handler.beginDrain()
	// The one error left is the listener this function already closed.
	_ = server.Shutdown(context.Background())
	return nil
}

// watchBoard tells server of each change of the board until ctx ends or the server is due to exit.
// It wakes on a change event of the entry store, and on a timer that backs off while the board is unchanged.
// An event is handled no sooner than a second after the previous wake began, so a burst of writes wakes it once a second.
// It returns why the server is to exit, or "" when ctx ended.
func watchBoard(ctx context.Context, opts Options, server *Server) string {
	started := opts.Now()
	events, stop, err := opts.Watch(opts.BoardPath, boardengine.BoardFileRel())
	if err != nil {
		logger.Warn("boardserve: could not watch the board, reading it on a timer alone", "error", err)
	} else {
		defer stop()
	}

	var seen string
	failing := false
	// changed tells server the board's revision when it differs from the last one told.
	changed := func() bool {
		revision, err := boardengine.BoardRevision(opts.BoardPath)
		if err != nil {
			if !failing {
				logger.Warn("boardserve: could not read the board revision", "error", err)
			}
			failing = true
			return false
		}
		failing = false
		if revision == seen {
			return false
		}
		seen = revision
		server.BoardChanged(revision)
		return true
	}
	// A change between the server's construction and the watch's start has no event.
	changed()

	interval := watchBase
	woke := started
	for {
		select {
		case <-ctx.Done():
			return ""
		case _, open := <-events:
			if !open {
				events = nil
			}
			if wait := watchBase - opts.Now().Sub(woke); wait > 0 {
				select {
				case <-ctx.Done():
					return ""
				case <-opts.After(wait):
				}
			}
		case <-opts.After(interval):
		}
		woke = opts.Now()

		if changed() {
			interval = watchBase
		} else {
			interval = min(2*interval, watchCeiling)
		}
		if opts.Replaced() {
			return exitReplaced
		}
		last := server.lastAPIRequest()
		if last.Before(started) {
			last = started
		}
		if opts.Now().Sub(last) >= opts.IdleBound {
			return exitIdle
		}
	}
}

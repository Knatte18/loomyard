// run.go holds Run, the serve verb's body: it takes the server's lock, writes its state and serves until it exits.
// It also holds the watch loop that wakes on a board change, a replaced binary or the idle bound.
// Exit stops new connections, releases the lock, answers waiting polls unchanged, and drains the requests in flight.

package boardserve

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
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fswatch"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/state"
)

const (
	// listenAddress asks the OS for a free loopback port.
	listenAddress = loopbackHost + ":0"
	// watchFloor is the first wait of the watch loop, the wait it returns to on a change,
	// and the least time between two of its reads of the board.
	watchFloor = time.Second
	// watchCeiling is the longest wait of the watch loop while the board's revision holds.
	watchCeiling = 8 * time.Second
	// tokenBytes is the size of the server's token in random bytes; its hex form is twice as long.
	tokenBytes = 16
)

// ErrRunning reports that another board server holds the hub's lock, so this one exits without serving.
var ErrRunning = errors.New("a board server already serves this hub")

// Options configures one run of the board server.
// A nil clock, timer, replacement check or watch takes the production one.
type Options struct {
	// Paths names the files of the state directory.
	Paths StatePaths
	// Board is the board the server reads and writes, built once by the caller.
	Board *boardengine.Board
	// BoardPath is the board directory, which holds board.json.
	BoardPath string
	// LockWait is how long the server waits for a held lock before it returns ErrRunning.
	LockWait time.Duration
	// IdleBound is how long the server serves without an /api request before it exits.
	IdleBound time.Duration
	// PollBound is how long a GET /api/board holds an unchanged board before it answers unchanged.
	PollBound time.Duration
	// Log receives the server's log lines; nil makes the server's log file the sink.
	Log io.Writer
	// Register registers the server's process with runproc.
	Register func() error
	// Replaced reports whether the server's binary was replaced, which ends the server.
	Replaced func() bool
	// Watch opens a watch of the named files in dir, and fails when none can be opened.
	Watch func(dir string, names ...string) (*fswatch.Watcher, error)
	// Now is the clock.
	Now func() time.Time
	// After returns a channel that receives once d has passed.
	After func(d time.Duration) <-chan time.Time
}

// Run serves the hub's board until it exits, and returns nil after a clean exit.
// It returns ErrRunning, having written nothing, when another server still holds the lock after LockWait.
// Otherwise it takes the lock, truncates the log to its pid line and registers the process.
// It then binds a loopback port, writes the state and serves.
func Run(ctx context.Context, opts Options) error {
	opts = withDefaults(opts)
	started := opts.Now()
	if err := os.MkdirAll(opts.Paths.Dir, 0o700); err != nil {
		return fmt.Errorf("create the board server's state directory: %w", err)
	}
	serverLock, held, err := lock.AcquireWriteLockWithin(opts.Paths.Lock, opts.LockWait)
	if err != nil {
		return fmt.Errorf("take the board server's lock: %w", err)
	}
	if !held {
		return ErrRunning
	}
	unlocked := false
	unlock := func() error {
		if unlocked {
			return nil
		}
		unlocked = true
		if err := serverLock.Release(); err != nil {
			return fmt.Errorf("release the board server's lock: %w", err)
		}
		return nil
	}
	defer func() { _ = unlock() }()

	if err := os.Remove(opts.Paths.State); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove the leftover state file: %w", err)
	}
	logFile, err := os.OpenFile(opts.Paths.Log, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open the board server's log: %w", err)
	}
	defer logFile.Close()
	logSink := opts.Log
	if logSink == nil {
		logSink = logFile
	}
	if _, err := fmt.Fprintf(logSink, "lym board serve pid %d\n", os.Getpid()); err != nil {
		return fmt.Errorf("write the board server's log: %w", err)
	}
	if err := opts.Register(); err != nil {
		return fmt.Errorf("register the board server's process: %w", err)
	}

	listener, err := net.Listen("tcp", listenAddress)
	if err != nil {
		return fmt.Errorf("bind the board server's loopback port: %w", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	var watcher *fswatch.Watcher
	fail := func(err error) error {
		_ = listener.Close()
		if watcher != nil {
			_ = watcher.Close()
		}
		return err
	}
	token, err := newToken()
	if err != nil {
		return fail(err)
	}
	srv, err := NewServer(ServerConfig{
		Board:         opts.Board,
		BoardPath:     opts.BoardPath,
		Token:         token,
		Port:          port,
		LongPollBound: opts.PollBound,
		Now:           opts.Now,
	})
	if err != nil {
		return fail(err)
	}
	// The watch opens before the state is written, so a test that writes the board once the state answers sees its event.
	watcher, err = opts.Watch(opts.BoardPath, boardengine.BoardFileRel())
	if err != nil {
		_, _ = fmt.Fprintf(logSink, "board serve: no file watch, the timer alone reads the board: %v\n", err)
	}
	if err := state.WriteJSON(opts.Paths.State, stateLockPath(opts.Paths.State), State{PID: os.Getpid(), Port: port, Token: token}); err != nil {
		return fail(fmt.Errorf("write the board server's state: %w", err))
	}
	if err := hardenFile(opts.Paths.State); err != nil {
		return fail(err)
	}

	httpServer := &http.Server{Handler: srv}
	// Serve returns once the listener closes at exit, which is its normal end, so its error is not reported.
	go func() { _ = httpServer.Serve(listener) }()

	reason := watchBoard(ctx, srv, opts, watcher, logSink, started)
	if watcher != nil {
		_ = watcher.Close()
	}
	_, _ = fmt.Fprintf(logSink, "board serve: exiting: %s\n", reason)

	httpServer.SetKeepAlivesEnabled(false)
	_ = listener.Close()
	unlockErr := unlock()
	srv.beginDrain()
	// Shutdown reports the error of the listener closed above; the drain it runs is what matters.
	_ = httpServer.Shutdown(context.Background())
	return unlockErr
}

// withDefaults fills each option a caller left nil with the production one.
func withDefaults(opts Options) Options {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.After == nil {
		opts.After = time.After
	}
	if opts.Replaced == nil {
		opts.Replaced = func() bool { return false }
	}
	if opts.Watch == nil {
		opts.Watch = fswatch.Watch
	}
	return opts
}

// watchBoard waits until the server should exit, and returns the reason it should.
// It wakes on a board.json event while the watch is open, and on a timer.
// The timer starts at watchFloor and doubles to watchCeiling while the board's revision holds.
// A change returns it to watchFloor.
// An event that arrives less than watchFloor after the last read waits out the rest of it.
// Each wake reads the revision and reports a change to srv, and then checks the binary and the idle bound.
func watchBoard(ctx context.Context, srv *Server, opts Options, watcher *fswatch.Watcher, logSink io.Writer, started time.Time) string {
	var events <-chan fswatch.Event
	if watcher != nil {
		events = watcher.Events()
	}
	delay := watchFloor
	// The server read the revision as it started.
	lastRead := started
	for {
		timer := opts.After(delay)
		timedOut := false
		select {
		case <-ctx.Done():
			return "the context ended"
		case _, open := <-events:
			if !open {
				events = nil
			}
			if rest := watchFloor - opts.Now().Sub(lastRead); rest > 0 {
				select {
				case <-ctx.Done():
					return "the context ended"
				case <-opts.After(rest):
				}
			}
		case <-timer:
			timedOut = true
		}
		lastRead = opts.Now()
		changed, err := reviseBoard(srv, opts.BoardPath)
		switch {
		case err != nil:
			_, _ = fmt.Fprintf(logSink, "board serve: read the board's revision: %v\n", err)
		case changed:
			delay = watchFloor
		case timedOut:
			delay = min(2*delay, watchCeiling)
		}
		if opts.Replaced() {
			return "the binary was replaced"
		}
		last := srv.lastAPIRequest()
		if last.IsZero() {
			last = started
		}
		if opts.Now().Sub(last) >= opts.IdleBound {
			return "no /api request within the idle bound"
		}
	}
}

// reviseBoard reads the board's revision and, when it differs from the server's, reports the change to srv.
// It reports whether the revision changed.
func reviseBoard(srv *Server, boardPath string) (bool, error) {
	revision, err := boardengine.BoardRevision(boardPath)
	if err != nil {
		return false, err
	}
	if revision == srv.currentRevision() {
		return false, nil
	}
	return true, srv.BoardChanged()
}

// newToken draws a token of tokenBytes random bytes from crypto/rand, as hex characters.
func newToken() (string, error) {
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("draw the board server's token: %w", err)
	}
	return hex.EncodeToString(raw), nil
}

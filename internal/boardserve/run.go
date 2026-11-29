// run.go holds the board server's lifecycle.
// Run takes the lock, writes the state and serves until its watch loop ends.
// watchBoard is that loop: it reads board.json for changes,
// and it ends the server when the binary is replaced or the board goes idle.

package boardserve

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fswatch"
	"github.com/Knatte18/loomyard/internal/lock"
)

// watchFloor is the shortest time between two wakes of the watch loop, and the wait a change returns the loop to.
const watchFloor = time.Second

// watchCeiling is the longest wait the watch loop backs off to while the board holds still.
const watchCeiling = 8 * time.Second

// ErrRunning is what Run returns when another server holds the lock of the hub's state directory.
var ErrRunning = errors.New("a board server already runs for this hub")

// EventSource delivers the events of one watched directory; an fswatch watcher satisfies it.
type EventSource interface {
	Events() <-chan fswatch.Event
	Close() error
}

// Options configures Run.
// Log receives the server's lines and is opened in append mode, since Run empties the log file before it writes.
// Register records the server's process in the hub's run registry.
// Replaced reports whether the server's binary was replaced.
// Watch opens the event source on a directory; when it fails, the watch loop reads the board on its timer alone.
// Now and After are the clock, which production passes as time.Now and time.After.
type Options struct {
	Paths     StatePaths
	Board     *boardengine.Board
	BoardPath string
	LockWait  time.Duration
	IdleBound time.Duration
	PollBound time.Duration
	Log       io.Writer
	Register  func() error
	Replaced  func() bool
	Watch     func(dir string, names ...string) (EventSource, error)
	Now       func() time.Time
	After     func(wait time.Duration) <-chan time.Time
}

// Run serves the board in opts until its watch loop ends or ctx ends, and returns nil once the server has drained.
// It returns ErrRunning, having written nothing, when another server still holds the lock after opts.LockWait.
func Run(ctx context.Context, opts Options) error {
	if err := os.MkdirAll(opts.Paths.Dir, 0o755); err != nil {
		return fmt.Errorf("create the board server's state directory: %w", err)
	}
	held, acquired, err := lock.AcquireWriteLockWithin(opts.Paths.Lock, opts.LockWait)
	if err != nil {
		return fmt.Errorf("take the board server's lock: %w", err)
	}
	if !acquired {
		return ErrRunning
	}
	releaseLock := sync.OnceFunc(func() {
		if err := held.Release(); err != nil {
			logf(opts.Log, "board server: release the lock: %v", err)
		}
	})
	defer releaseLock()

	if err := startLog(opts); err != nil {
		return err
	}
	if err := opts.Register(); err != nil {
		return fmt.Errorf("register the board server: %w", err)
	}
	listener, err := net.Listen("tcp", loopbackHost+":0")
	if err != nil {
		return fmt.Errorf("bind the board server's address: %w", err)
	}
	defer listener.Close()
	token, err := newToken()
	if err != nil {
		return err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	server, err := NewServer(ServerConfig{
		Board:     opts.Board,
		BoardPath: opts.BoardPath,
		Token:     token,
		Port:      port,
		PollBound: opts.PollBound,
		Now:       opts.Now,
	})
	if err != nil {
		return err
	}
	if err := writeState(opts.Paths, State{PID: os.Getpid(), Port: port, Token: token}); err != nil {
		return err
	}
	httpServer := &http.Server{Handler: server}
	go func() { _ = httpServer.Serve(listener) }()

	reason := watchBoard(ctx, opts, server, opts.Now())
	logf(opts.Log, "board server exits: %s", reason)

	httpServer.SetKeepAlivesEnabled(false)
	_ = listener.Close()
	releaseLock()
	server.beginDrain()
	_ = httpServer.Shutdown(context.Background())
	return nil
}

// startLog empties the server's log, logs the server's pid as its first line and removes any leftover state file.
func startLog(opts Options) error {
	if err := os.WriteFile(opts.Paths.Log, nil, 0o600); err != nil {
		return fmt.Errorf("empty the board server's log: %w", err)
	}
	logf(opts.Log, "lym board serve pid %d", os.Getpid())
	if err := os.Remove(opts.Paths.State); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the leftover state file: %w", err)
	}
	return nil
}

// newToken draws a 128-bit token from crypto/rand and returns it as 32 hex characters.
func newToken() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("draw the board server's token: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

// watchBoard is the server's one watch loop.
// It wakes on an event on board.json or on its timer, and each wake reads the board's revision:
// a change wakes the server's waiting polls, and the wait returns to watchFloor.
// While the board holds still the wait doubles, up to watchCeiling.
// An event less than watchFloor after the last wake is held until that much time has passed.
// It returns why the server ends.
// The reason is "stopped" when ctx ends and "replaced" when the binary was replaced.
// It is "idle" when no API request has come for opts.IdleBound.
// The bound counts from started when no request has come at all.
func watchBoard(ctx context.Context, opts Options, server *Server, started time.Time) string {
	var events <-chan fswatch.Event
	if source, err := opts.Watch(opts.BoardPath, boardengine.BoardFileRel()); err != nil {
		logf(opts.Log, "board server: watch %s: %v; reading it on the timer alone", boardengine.BoardFileRel(), err)
	} else {
		defer source.Close()
		events = source.Events()
	}
	known := server.storedRevision()
	wait := watchFloor
	lastWake := started
	for {
		timer := opts.After(wait)
		select {
		case <-ctx.Done():
			return "stopped"
		case _, live := <-events:
			if !live {
				events = nil
			}
			if rest := watchFloor - opts.Now().Sub(lastWake); rest > 0 {
				select {
				case <-ctx.Done():
					return "stopped"
				case <-opts.After(rest):
				}
			}
		case <-timer:
		}
		lastWake = opts.Now()
		if opts.Replaced() {
			return "replaced"
		}
		if lastWake.Sub(lastActive(server, started)) >= opts.IdleBound {
			return "idle"
		}
		revision, err := server.refreshRevision()
		switch {
		case err != nil:
			logf(opts.Log, "board server: %v", err)
		case revision != known:
			known = revision
			wait = watchFloor
			continue
		}
		wait = min(2*wait, watchCeiling)
	}
}

// lastActive returns when the server last took an API request, or started when none has come.
func lastActive(server *Server, started time.Time) time.Time {
	if last := server.lastAPIRequest(); !last.IsZero() {
		return last
	}
	return started
}

// logf writes one line to the server's log.
func logf(log io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(log, format+"\n", args...)
}

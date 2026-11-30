// run.go holds the board server's life: the single-instance start, serving, the watch loop and the exit.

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
)

const (
	// The watch loop's timer starts at watchBaseDelay and doubles to watchMaxDelay while the board is unchanged.
	watchBaseDelay = time.Second
	watchMaxDelay  = 8 * time.Second

	// headerReadBound is how long a connection may take to send a request's headers.
	headerReadBound = 10 * time.Second

	// tokenBytes is the length of the random token before hex encoding.
	tokenBytes = 16
)

// The reasons the server stops serving.
const (
	exitStopped  = "stopped"
	exitReplaced = "binary replaced"
	exitIdle     = "idle"
)

// ErrRunning is returned when another board server holds the state directory's lock.
var ErrRunning = errors.New("a board server already runs")

// Options is what one board server runs with.
type Options struct {
	Paths     StatePaths
	Board     *boardengine.Board
	BoardPath string
	// LockWait is how long a start waits for the lock before it gives way to the server holding it.
	LockWait time.Duration
	// IdleBound is how long the server serves with no API request.
	IdleBound time.Duration
	// PollBound is the longest a long poll waits for a change.
	PollBound time.Duration
	// Log is where the server logs; its first line there names the serving process.
	Log io.Writer
	// Register records the serving process, once it holds the lock.
	Register func() error
	// Replaced reports whether the server's binary has been replaced.
	Replaced func() bool
	// Watch delivers the events of the named files of dir, with the function that ends the watch.
	// When it fails, the server reads the board on its timer alone.
	Watch func(dir string, names ...string) (<-chan fswatch.Event, func() error, error)
	Now   func() time.Time
	After func(time.Duration) <-chan time.Time
}

// Run serves the board on a loopback port until ctx ends, the binary is replaced or the server has been idle.
// It returns ErrRunning, having written nothing, when another server holds the lock.
// On exit it takes no new connection, releases the lock and then waits for the requests in flight.
// The state file stays for the next server to remove.
func Run(ctx context.Context, opts Options) error {
	if err := os.MkdirAll(opts.Paths.Dir, 0o700); err != nil {
		return fmt.Errorf("create board server state directory: %w", err)
	}
	held, acquired, err := lock.AcquireWriteLockWithin(opts.Paths.Lock, opts.LockWait)
	if err != nil {
		return err
	}
	if !acquired {
		return ErrRunning
	}
	release := sync.OnceValue(held.Release)
	defer release()

	if err := os.Truncate(opts.Paths.Log, 0); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("empty board server log: %w", err)
	}
	fmt.Fprintf(opts.Log, "lym board serve pid %d\n", os.Getpid())
	if err := os.Remove(opts.Paths.State); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove leftover board server state: %w", err)
	}
	if err := opts.Register(); err != nil {
		return fmt.Errorf("register board server: %w", err)
	}

	listener, err := net.Listen("tcp4", net.JoinHostPort(loopbackHost, "0"))
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	defer listener.Close()
	secret := make([]byte, tokenBytes)
	// crypto/rand.Read never returns an error.
	_, _ = rand.Read(secret)
	token := hex.EncodeToString(secret)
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

	httpServer := &http.Server{
		Handler:           server,
		ReadHeaderTimeout: headerReadBound,
		ErrorLog:          log.New(opts.Log, "", log.LstdFlags),
	}
	serving, stopServing := context.WithCancel(ctx)
	defer stopServing()
	serveFailed := make(chan error, 1)
	go func() {
		err := httpServer.Serve(listener)
		if !errors.Is(err, net.ErrClosed) && !errors.Is(err, http.ErrServerClosed) {
			serveFailed <- fmt.Errorf("serve: %w", err)
			stopServing()
		}
	}()

	fmt.Fprintf(opts.Log, "board server exiting: %s\n", watchBoard(serving, opts, server))

	// The lock goes before the wait for requests in flight, so a start during that wait finds it free.
	httpServer.SetKeepAlivesEnabled(false)
	_ = listener.Close()
	releaseErr := release()
	server.beginDrain()
	// Shutdown waits for the requests in flight; its error only reports the listener closed above.
	_ = httpServer.Shutdown(context.WithoutCancel(ctx))

	select {
	case err := <-serveFailed:
		return err
	default:
		return releaseErr
	}
}

// watchBoard tells server of each change to board.json until the server should stop, and returns why.
// It wakes on a file event or its timer, and judges the binary and the idle bound on each wake.
func watchBoard(ctx context.Context, opts Options, server *Server) string {
	events, closeWatch, err := opts.Watch(opts.BoardPath, boardengine.BoardFileRel())
	if err != nil {
		fmt.Fprintf(opts.Log, "board server: no file watch, so the board is read on a timer: %v\n", err)
		events = nil
	} else {
		defer closeWatch()
	}

	started := opts.Now()
	delay := watchBaseDelay
	var timer <-chan time.Time
	for {
		// A pending timer is kept across file events, so a stream of them never puts it off.
		if timer == nil {
			timer = opts.After(delay)
		}
		select {
		case <-ctx.Done():
			return exitStopped
		case _, open := <-events:
			if !open {
				events = nil
			}
		case <-timer:
			timer = nil
			delay = min(2*delay, watchMaxDelay)
		}

		published, _ := server.currentRevision()
		revision, err := boardengine.BoardRevision(opts.BoardPath)
		switch {
		case err != nil:
			fmt.Fprintf(opts.Log, "board server: %v\n", err)
		case revision != published:
			server.BoardChanged(revision)
			delay, timer = watchBaseDelay, nil
		}

		if opts.Replaced() {
			return exitReplaced
		}
		lastUse := server.lastAPIRequest()
		if lastUse.Before(started) {
			lastUse = started
		}
		if opts.Now().Sub(lastUse) >= opts.IdleBound {
			return exitIdle
		}
	}
}

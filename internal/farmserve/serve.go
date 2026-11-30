// serve.go holds the serve mode's entry point: its options, the one-server lock and the start of the dial loops.

package farmserve

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// threadsPerSlot is how many hardware threads one run slot takes.
const threadsPerSlot = 8

// ErrRunning says another farm server holds the install directory's lock.
var ErrRunning = errors.New("farmserve: a farm server is already running")

// Options is what one serve mode run works with.
type Options struct {
	// InstallDir holds the server's lock, pid file and stored pairings.
	InstallDir string
	// Pairing yields the one pairing this start stores.
	Pairing io.Reader
	// BuildID, Machine and Slots are what the server tells each caller about itself.
	BuildID string
	Machine string
	Slots   int
	// Dial opens a connection to a candidate address; nil dials over the network.
	Dial func(ctx context.Context, network, address string) (net.Conn, error)
	// Timing is the timing of every connection.
	Timing farmwire.Timing
	// Backoff is the wait between passes in which no candidate answers.
	Backoff Backoff
	// After waits as time.After does; nil means time.After.
	After func(time.Duration) <-chan time.Time
	// Now tells the time the redial floor is measured by; nil means time.Now.
	Now func() time.Time
}

// Backoff is a wait that doubles from First up to Max.
type Backoff struct {
	First time.Duration
	Max   time.Duration
}

// DefaultBackoff returns the backoff a server uses outside tests.
func DefaultBackoff() Backoff {
	return Backoff{First: time.Second, Max: 30 * time.Second}
}

// DefaultSlots returns the number of run slots a machine with threads hardware threads offers:
// two per 16 threads, and at least one.
func DefaultSlots(threads int) int {
	return max(1, threads/threadsPerSlot)
}

// BuildID returns the identity of the farm server binary at path: its SHA-256 in hex.
func BuildID(path string) (string, error) {
	return gaterun.FileSHA256(path)
}

// Run serves until ctx ends.
// It takes the install directory's lock, stores the pairing opts yields and holds a connection per stored pairing.
// It returns ErrRunning, with the way to stop the holder, when another server has the lock.
// It returns an error naming the field for a pairing it cannot serve,
// and an error wrapping ctx's error when ctx ends before the pairing is read.
func Run(ctx context.Context, opts Options) error {
	if opts.Dial == nil {
		opts.Dial = (&net.Dialer{Timeout: farmwire.DefaultTiming().Silence}).DialContext
	}
	if opts.After == nil {
		opts.After = time.After
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}

	lockPath := filepath.Join(opts.InstallDir, lymdirs.FarmServerLockName)
	pidPath := filepath.Join(opts.InstallDir, lymdirs.FarmServerPidName)
	held, ok, err := lock.TryAcquireWriteLock(lockPath)
	if err != nil {
		return fmt.Errorf("farmserve: lock %s: %w", lockPath, err)
	}
	if !ok {
		return runningError(lockPath, pidPath)
	}
	defer held.Release()
	if err := fsx.AtomicWriteBytes(pidPath, []byte(strconv.Itoa(os.Getpid())+"\n")); err != nil {
		return fmt.Errorf("farmserve: write the pid file: %w", err)
	}
	// Deferred after the lock's release, so it runs before it and never removes a later holder's file.
	defer os.Remove(pidPath)

	input, closeInput := readerUntilDone(ctx, opts.Pairing)
	defer closeInput()
	if err := storeNewPairing(opts.InstallDir, input); err != nil {
		return err
	}
	stored, err := loadPairings(opts.InstallDir)
	if err != nil {
		return err
	}

	var loops sync.WaitGroup
	for _, pairing := range stored {
		loops.Go(func() { dialLoop(ctx, opts, pairing) })
	}
	loops.Wait()
	return nil
}

// readerUntilDone returns a reader of r whose reads fail with ctx's error once ctx ends,
// and the function that releases it.
// A read of r that is blocked then stays behind, since r offers no way to end it.
func readerUntilDone(ctx context.Context, r io.Reader) (io.Reader, func()) {
	reader, writer := io.Pipe()
	go func() {
		_, err := io.Copy(writer, r)
		writer.CloseWithError(err)
	}()
	// Closing the write end hands ctx's error to the reads; closing the read end would not.
	stop := context.AfterFunc(ctx, func() { writer.CloseWithError(ctx.Err()) })
	return reader, func() {
		stop()
		reader.Close()
	}
}

// runningError wraps ErrRunning with the holder pidPath names, or with lockPath when it names none.
func runningError(lockPath, pidPath string) error {
	holder, pid := "the lock "+lockPath+" is held", "<pid>"
	if data, err := os.ReadFile(pidPath); err == nil {
		if number, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
			pid = strconv.Itoa(number)
			holder = "pid " + pid + " holds the lock"
		}
	}
	return fmt.Errorf("%w: %s; way forward: stop that server with `%s kill %s` from Windows, "+
		"then start the farm again from its shortcut, which reads the pairing a newer pasted command wrote",
		ErrRunning, holder, farmwire.WSLAsRoot, pid)
}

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
	"github.com/Knatte18/loomyard/internal/logger"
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
	// RAMRoot is the directory the server mounts its in-memory root at; empty mounts nothing.
	RAMRoot string
	// RAMRootSize is the size of that mount, in the form the tmpfs mount option takes.
	RAMRootSize string
	// Pairing yields the one pairing this start stores.
	Pairing io.Reader
	// BuildID, Machine and Slots are what the server tells each caller about itself.
	BuildID string
	Machine string
	Slots   int
	// RunnerBinary is the farm server binary whose runner mode runs each run.
	RunnerBinary string
	// NonRoot selects the mode tests run the server in, as a user other than root.
	// It creates no run user, so the runs' commands keep the server's identity,
	// and it starts each runner in a user namespace of its own when the kernel allows one.
	NonRoot bool
	// Steps are the mount steps of every runner.
	Steps MountSteps
	// Probes are the files and the address the start probes read.
	Probes Probes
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
// It takes the install directory's lock, and then mounts and empties the RAM root.
// It stores the pairing opts yields and holds a connection per stored pairing.
// Over each connection it runs that caller's runs, and all runs share the farm's slots.
// Outside the non-root mode it keeps the install directory to root alone.
// It also makes the runner binary executable for the run user and creates the Go directory, which every user may read.
// It then makes the run user.
// A RAM root it cannot create, mount or give the run user is warned about, and it serves without one.
// A RAM root it keeps then gets the server's log lines, and its runners' standard error, in a log of its own.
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
	if !opts.NonRoot {
		prepareInstallDirs(opts.InstallDir, opts.RunnerBinary)
	}
	// Before the pid file, so a pid file names a server whose root is already mounted and swept.
	var root *ramRoot
	if opts.RAMRoot != "" {
		root = prepareRAMRoot(opts)
	}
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

	freeMB := func() (int64, error) { return 0, fmt.Errorf("farmserve: no RAM root at %q", opts.RAMRoot) }
	if root != nil {
		freeMB = root.freeMB
	}
	sched := newScheduler(opts.Slots, freeMB, opts.Now)
	var loops sync.WaitGroup
	for _, pairing := range stored {
		loops.Go(func() { dialLoop(ctx, opts, sched, root, pairing) })
	}
	loops.Wait()
	return nil
}

// prepareRAMRoot mounts the RAM root opts names and removes what an earlier server left in it.
// Outside the non-root mode it then makes the run user and gives it the root's shared directories.
// A mount or a run user that fails is warned about and yields nil, so the server still serves, granting no run.
func prepareRAMRoot(opts Options) *ramRoot {
	root, err := openRAMRoot(opts.RAMRoot, opts.RAMRootSize)
	if err != nil {
		logger.Warn("farmserve: serving with no RAM root; way forward: start the farm from its shortcut, "+
			"which runs the server as root", "err", err)
		return nil
	}
	if err := root.sweep(); err != nil {
		logger.Warn("farmserve: the RAM root keeps leftovers of an earlier server", "err", err)
	}
	if opts.NonRoot {
		return withLog(root)
	}
	owner, err := ensureRunUser()
	if err != nil {
		logger.Warn("farmserve: serving with no RAM root, since the run user is not ready; "+
			"way forward: create the run user the error names by hand with useradd, as a system user with a group of its own",
			"err", err)
		return nil
	}
	root.owner = &owner
	if err := root.ownSharedDirs(); err != nil {
		logger.Warn("farmserve: serving with no RAM root, since the run user cannot be given its shared directories",
			"dir", opts.RAMRoot, "err", err)
		return nil
	}
	return withLog(root)
}

// withLog opens root's log and returns root, so the server's lines go to a root only once the server keeps it.
// A log that cannot be opened is warned about, and the server logs to its standard error.
func withLog(root *ramRoot) *ramRoot {
	// After the sweep, which would remove it.
	if err := root.openLog(); err != nil {
		logger.Warn("farmserve: the server logs to its standard error", "err", err)
	}
	return root
}

// prepareInstallDirs keeps installDir to root alone and creates the Go directory, which every user may read.
// It also makes runnerBinary executable for every user, since each run's commands process starts it as the run user.
// A change that fails is warned about.
func prepareInstallDirs(installDir, runnerBinary string) {
	if err := os.Chmod(installDir, 0o700); err != nil {
		logger.Warn("farmserve: the install directory stays open to other users", "dir", installDir, "err", err)
	}
	if err := os.Chmod(runnerBinary, 0o755); err != nil {
		logger.Warn("farmserve: the run user may be unable to start the runner binary", "binary", runnerBinary, "err", err)
	}
	// The mode is set again, since MkdirAll applies the umask.
	if err := errors.Join(os.MkdirAll(lymdirs.FarmGoDir, 0o755), os.Chmod(lymdirs.FarmGoDir, 0o755)); err != nil {
		logger.Warn("farmserve: the Go directory is not ready", "dir", lymdirs.FarmGoDir, "err", err)
	}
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

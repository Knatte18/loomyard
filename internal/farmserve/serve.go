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
	"github.com/Knatte18/loomyard/internal/proc"
)

// threadsPerSlot is how many hardware threads one run slot takes.
const threadsPerSlot = 8

// dialTimeout bounds one dial of a candidate address,
// so a candidate that does not answer delays a dial pass by no more than this.
const dialTimeout = 15 * time.Second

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
	// CacheBoundMB bounds what the root's Go caches, prebuilt binaries and log hold together, in MB;
	// 0 means DefaultCacheBoundMB.
	CacheBoundMB int64
	// Pairing yields the one pairing this start stores.
	Pairing io.Reader
	// Args are the serve mode's flags this server was started with, past the mode word.
	// An update's probe and the restart into it take them too.
	Args []string
	// Swapped says this start follows an update that put the server's binary in place.
	// It reads no pairing and serves the stored ones.
	// It waits on the children the replaced image left, before it starts a child of its own.
	// When its start probes fail, it puts the previous binary back and restarts as it.
	Swapped bool
	// BuildID, Machine, Slots and Threads are what the server tells each caller about itself.
	// A caller whose build id differs updates the server.
	BuildID string
	Machine string
	Slots   int
	// Threads is the machine's hardware thread count, by which a caller sizes the parallelism of its runs.
	Threads int
	// NamedSlots is the run slot count the server's start named, 0 when it named none.
	// A handoff carries it, so a start that names no count joins a running server whatever count that server offers.
	NamedSlots int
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
	// Probe runs the start probes once the lock is held; nil runs none.
	Probe func() error
	// ToolchainParent holds the toolchain directory of each language.
	// Each of those holds the distributions callers send, one directory per version.
	// Empty means the farm's toolchain parent.
	ToolchainParent string
	// SharedCaches, in the non-root mode, holds every language's caches in place of the RAM root.
	// The root links to each of them, so servers that name one directory share their caches.
	// A trim follows no such link and leaves the shared caches as they are.
	// Empty keeps the caches in the root.
	SharedCaches string
	// DpkgStatus is the dpkg status file the installed packages are read from; empty means the distribution's own.
	DpkgStatus string
	// AptGet is the package tool the server installs packages with; empty means apt-get on the server's PATH.
	// In the non-root mode empty means no package tool, since apt-get installs only as root:
	// the server then installs no package and serves without those the machine lacks.
	// It still refuses a caller's runs while the machine's git or tmux fails lym's floor.
	AptGet string
	// ToolLines reads the version lines of the machine's git and tmux, empty for a tool that does not run;
	// nil runs `git --version` and `tmux -V`.
	ToolLines func() (git, tmux string)
	// HandshakeVersion is the version of the protocol's frozen part this server speaks; 0 means farmwire.HandshakeVersion.
	HandshakeVersion int
	// Notices takes the lines a start that finds another server running prints for the operator; nil discards them.
	Notices io.Writer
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
	return Backoff{First: time.Second, Max: farmwire.RedialBackoffCeiling}
}

// DefaultSlots returns the number of run slots a machine with threads hardware threads offers when its start names none:
// two per 16 threads, and at least one.
func DefaultSlots(threads int) int {
	return max(1, threads/threadsPerSlot)
}

// BuildID returns the identity of the farm server binary at path: its SHA-256 in hex.
func BuildID(path string) (string, error) {
	return gaterun.FileSHA256(path)
}

// Run serves until ctx ends, or until a drain has no active run left.
// It takes the install directory's lock before anything else, and then runs opts.Probe.
// It mounts and empties the RAM root.
// It stores the pairing opts yields and holds a connection per stored pairing.
// Over each connection it runs that caller's runs, and all runs share the farm's slots.
// It listens on the handoff socket, through which a later start joins a pairing or makes this server drain.
// Outside the non-root mode it keeps the install directory to root alone.
// It also makes the runner binary executable for the run user.
// It creates each language's toolchain directory, which every user may read.
// It holds the toolchain parent's live lock shared while it serves.
// When it can take that lock exclusive first, no other live server shares the parent.
// Only then does it remove the staging directories an earlier server left in any language's toolchain directory.
// It then makes the run user.
// A RAM root it cannot create, mount or give the run user is warned about, and it serves without one.
// A RAM root it keeps then gets the server's log lines, and its runners' standard error, in a log of its own.
// When another server holds the lock, Run reads the pairing and hands it to that server.
// It returns nil once that server joined it.
// When that server drains instead, it keeps handing over until it serves,
// or the server that then runs joins the pairing, which returns nil, or refuses it.
// It returns ErrRunning, with the way to stop the holder, when that server's handoff socket answers no try.
// It returns an error naming the field for a pairing it cannot serve,
// and an error wrapping ctx's error when ctx ends before the pairing is read.
// A caller of another build may update the server.
// Run then replaces the process with a swapped start of the binary the update put in place.
// It returns only when that fails.
// A swapped start reads no pairing, and returns ErrRunning when another server holds the lock.
// When its start probes fail it puts the previous binary back and restarts as it.
func Run(ctx context.Context, opts Options) error {
	if opts.Dial == nil {
		opts.Dial = (&net.Dialer{Timeout: dialTimeout}).DialContext
	}
	if opts.After == nil {
		opts.After = time.After
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.HandshakeVersion == 0 {
		opts.HandshakeVersion = farmwire.HandshakeVersion
	}
	if opts.Notices == nil {
		opts.Notices = io.Discard
	}
	if opts.ToolchainParent == "" {
		opts.ToolchainParent = lymdirs.FarmToolchainParent
	}
	if opts.DpkgStatus == "" {
		opts.DpkgStatus = lymdirs.FarmDpkgStatusFile
	}
	if opts.AptGet == "" && !opts.NonRoot {
		opts.AptGet = aptGetProgram
	}
	if opts.ToolLines == nil {
		opts.ToolLines = readToolLines
	}
	if opts.CacheBoundMB == 0 {
		opts.CacheBoundMB = DefaultCacheBoundMB
	}

	restart, err := serveHeld(ctx, opts)
	if err != nil || restart == "" {
		return err
	}
	// After serveHeld, so the lock is released and the pid file removed before the process is replaced.
	return restartAs(restart, opts.Args)
}

// serveHeld serves under the install directory's lock until ctx ends, a drain does or an update is put in place.
// It returns the binary to restart as once the server ended for an update, or a swapped start put the previous one back.
func serveHeld(ctx context.Context, opts Options) (string, error) {
	lockPath := filepath.Join(opts.InstallDir, lymdirs.FarmServerLockName)
	pidPath := filepath.Join(opts.InstallDir, lymdirs.FarmServerPidName)
	held, ok, err := lock.TryAcquireWriteLock(lockPath)
	if err != nil {
		return "", fmt.Errorf("farmserve: lock %s: %w", lockPath, err)
	}
	// A start that hands its pairing over reads it first; one that holds the lock reads it once the root is ready.
	var handed *farmwire.Pairing
	if !ok {
		// A swapped start has no pairing to hand over, so the server that took the lock meanwhile serves alone.
		if opts.Swapped {
			return "", runningError(lockPath, pidPath)
		}
		pairing, err := readPairingUntilDone(ctx, opts)
		if err != nil {
			return "", err
		}
		if held, err = handOff(ctx, opts, pairing, lockPath, pidPath); held == nil {
			return "", err
		}
		handed = &pairing
	}
	defer held.Release()
	if opts.Swapped {
		// Before the start probes, which spawn the runner's probe.
		reapReplacedImageChildren()
	}
	if opts.Probe != nil {
		if err := opts.Probe(); err != nil {
			if !opts.Swapped {
				return "", err
			}
			restored, restoreErr := restorePrevious(opts, err)
			if restored == "" {
				return "", errors.Join(err, restoreErr)
			}
			return restored, nil
		}
	}
	if !opts.NonRoot {
		prepareInstallDirs(opts.InstallDir, opts.ToolchainParent, opts.RunnerBinary)
	}
	defer holdToolchainParent(opts.ToolchainParent)()
	removeUpdateLeftovers(opts.InstallDir)
	// Before the pid file, so a pid file names a server whose root is already mounted and swept.
	var root *ramRoot
	if opts.RAMRoot != "" {
		root = prepareRAMRoot(opts)
	}
	if err := fsx.AtomicWriteBytes(pidPath, []byte(strconv.Itoa(os.Getpid())+"\n")); err != nil {
		return "", fmt.Errorf("farmserve: write the pid file: %w", err)
	}
	// Deferred after the lock's release, so it runs before it and never removes a later holder's file.
	defer os.Remove(pidPath)

	if handed == nil && !opts.Swapped {
		pairing, err := readPairingUntilDone(ctx, opts)
		if err != nil {
			return "", err
		}
		handed = &pairing
	}
	if handed != nil {
		if err := storePairing(opts.InstallDir, *handed); err != nil {
			return "", err
		}
	}
	stored, err := loadPairings(opts.InstallDir)
	if err != nil {
		return "", err
	}
	return serveStored(ctx, opts, root, stored), nil
}

// reapReplacedImageChildren waits in the background on every child the replaced image left, so none stays a zombie.
// A failure to list the children is warned about, and the start goes on.
func reapReplacedImageChildren() {
	pids, err := proc.ReapInheritedChildren()
	if err != nil {
		logger.Warn("farmserve: the children of the replaced image are not waited on", "err", err)
		return
	}
	logger.Info("farmserve: waiting on the children of the replaced image", "pids", pids)
}

// readPairingUntilDone reads the pairing opts yields and refuses one this server cannot serve.
// It returns an error wrapping ctx's error when ctx ends first.
func readPairingUntilDone(ctx context.Context, opts Options) (farmwire.Pairing, error) {
	input, closeInput := readerUntilDone(ctx, opts.Pairing)
	defer closeInput()
	return readNewPairing(input, opts.HandshakeVersion)
}

// server is a running farm server's dial loops, with the slots, the RAM root and the machine their runs share.
type server struct {
	opts    Options
	sched   *scheduler
	root    *ramRoot
	machine *machine
	updates *updater
	// ctx ends the server, and stop ends ctx.
	ctx  context.Context
	stop context.CancelFunc
	// loops counts the dial loops and the server's other goroutines.
	loops sync.WaitGroup

	// mu guards dialers, draining, closed and restart.
	mu      sync.Mutex
	dialers map[string]*dialer
	// draining is set once the server drains for a server of another handshake version or of more slots.
	draining bool
	// closed is set once ctx has ended, after which no dial loop starts.
	closed bool
	// restart is the binary an update put in place, which the server restarts as once it has ended.
	restart string
}

// serveStored holds a connection per stored pairing and takes the handoffs of later starts and the updates of callers.
// It runs until ctx ends, a drain does or an update is put in place.
// It returns once every dial loop and the runs of each have ended, with the binary an update put in place, if any.
func serveStored(ctx context.Context, opts Options, root *ramRoot, stored []farmwire.Pairing) string {
	var gauge rootGauge = noRoot{dir: opts.RAMRoot}
	if root != nil {
		gauge = root
	}
	serving, stop := context.WithCancel(ctx)
	defer stop()
	s := &server{
		opts: opts, sched: newScheduler(opts.Slots, gauge, opts.Now), root: root,
		machine: &machine{
			toolchains: opts.ToolchainParent, dpkgStatus: opts.DpkgStatus, readTools: opts.ToolLines,
			installer: &installer{program: opts.AptGet, after: opts.After, now: opts.Now},
		},
		ctx: serving, stop: stop, dialers: map[string]*dialer{},
	}
	s.updates = &updater{
		opts: opts, sched: s.sched, machine: s.machine, ctx: serving, restart: s.restartInto, goroutines: &s.loops,
	}
	s.mu.Lock()
	for _, pairing := range stored {
		s.startLocked(pairing)
	}
	s.mu.Unlock()
	if listener, err := listenHandoff(opts.InstallDir); err != nil {
		logger.Warn("farmserve: a later start cannot hand this server its pairing; "+
			"way forward: start the farm again once this server has ended", "err", err)
	} else {
		s.loops.Go(func() { s.serveHandoffs(listener) })
	}
	<-serving.Done()
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.loops.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.restart
}

// startLocked starts the dial loop of pairing, which is stored already; the caller holds mu.
func (s *server) startLocked(pairing farmwire.Pairing) {
	d := newDialer(s.opts, s.sched, s.root, s.machine, s.updates, pairing)
	s.dialers[pairing.Hub] = d
	s.loops.Go(func() { d.loop(s.ctx) })
}

// restartInto ends the server, which then restarts as binary.
func (s *server) restartInto(binary string) {
	s.mu.Lock()
	s.restart = binary
	s.mu.Unlock()
	s.stop()
}

// join stores pairing and serves it from now on, beside the server's other pairings.
// A pairing of a hub the server serves replaces that hub's for its next dial, and the runs of its held connection go on.
func (s *server) join(pairing farmwire.Pairing) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.draining {
		return errors.New("farmserve: the farm server is ending; way forward: start the farm again once it has exited")
	}
	if d := s.dialers[pairing.Hub]; d != nil {
		return d.replace(pairing)
	}
	if err := storePairing(s.opts.InstallDir, pairing); err != nil {
		return err
	}
	s.startLocked(pairing)
	return nil
}

// prepareRAMRoot mounts the RAM root opts names and removes what an earlier server left in it.
// In the non-root mode it then links the root's caches to the shared caches opts names, if any.
// Outside that mode it makes the run user and gives it the root's shared directories.
// A mount or a run user that fails is warned about and yields nil, so the server still serves, granting no run.
// A link that fails is warned about, and that cache stays in the root.
func prepareRAMRoot(opts Options) *ramRoot {
	root, err := openRAMRoot(opts.RAMRoot, opts.RAMRootSize, opts.CacheBoundMB)
	if err != nil {
		logger.Warn("farmserve: serving with no RAM root; way forward: stop the farm's server as root on the farm machine, "+
			"then run `lym gate farm start` on the hub's machine, which starts it as root", "err", err)
		return nil
	}
	if err := root.sweep(); err != nil {
		logger.Warn("farmserve: the RAM root keeps leftovers of an earlier server", "err", err)
	}
	if opts.NonRoot {
		if opts.SharedCaches != "" {
			if err := root.linkSharedCaches(opts.SharedCaches); err != nil {
				logger.Warn("farmserve: a cache stays in the RAM root, unshared", "dir", opts.SharedCaches, "err", err)
			}
		}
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

// prepareInstallDirs keeps installDir to root alone.
// It creates the toolchain directory of each language under toolchains, which every user may read.
// Every user may read each distribution kept there and run its programs.
// That includes one an earlier server kept with modes its umask masked, so the run user reaches it too.
// It also makes runnerBinary executable for every user, since each run's commands process starts it as the run user.
// A change that fails is warned about.
func prepareInstallDirs(installDir, toolchains, runnerBinary string) {
	if err := os.Chmod(installDir, 0o700); err != nil {
		logger.Warn("farmserve: the install directory stays open to other users", "dir", installDir, "err", err)
	}
	if err := os.Chmod(runnerBinary, 0o755); err != nil {
		logger.Warn("farmserve: the run user may be unable to start the runner binary", "binary", runnerBinary, "err", err)
	}
	for _, lang := range servedLanguages() {
		dir := toolchainDir(toolchains, lang.name)
		// The mode is set again, since MkdirAll applies the umask.
		if err := errors.Join(os.MkdirAll(dir, 0o755), os.Chmod(dir, 0o755)); err != nil {
			logger.Warn("farmserve: a toolchain directory is not ready", "dir", dir, "err", err)
		}
		for _, version := range toolchainVersions(toolchains, lang) {
			if err := openToEveryUser(filepath.Join(dir, version)); err != nil {
				logger.Warn("farmserve: a kept toolchain distribution may stay closed to the run user",
					"dir", filepath.Join(dir, version), "err", err)
			}
		}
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
	pid := holderPid(pidPath)
	holder := "pid " + pid + " holds the lock"
	if pid == "" {
		pid, holder = "<pid>", "the lock "+lockPath+" is held"
	}
	return fmt.Errorf("%w: %s; way forward: stop that server with `kill %s` as root on the farm machine, "+
		"then start the farm again with `lym gate farm start` on the hub's machine",
		ErrRunning, holder, pid)
}

// describeHolder names the server that holds the lock at lockPath: its pid, which pidPath holds, or the lock.
func describeHolder(lockPath, pidPath string) string {
	if pid := holderPid(pidPath); pid != "" {
		return "pid " + pid
	}
	return "the holder of " + lockPath
}

// holderPid returns the pid the pid file at pidPath holds, or "" when it holds none.
func holderPid(pidPath string) string {
	data, err := os.ReadFile(pidPath)
	if err != nil {
		return ""
	}
	number, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return ""
	}
	return strconv.Itoa(number)
}

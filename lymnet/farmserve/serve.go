// serve.go holds the serve mode's entry point: its options, the one-server lock and the server's start and end.

package farmserve

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/lymnet/farmjob"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/internal/records"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/spawn"
)

// lockAttempts bounds how often a start tries a held server lock, one lockRetry apart.
// A holder that answers on no socket is starting or ending, which takes seconds.
const (
	lockAttempts = 60
	lockRetry    = time.Second
)

// ErrRunning says another farm server holds the install directory's lock.
var ErrRunning = errors.New("farmserve: a farm server is already running")

// Options is what one serve mode run works with.
type Options struct {
	// InstallDir holds the server's lock, pid file and release.
	InstallDir string
	// StatusDir is the directory of the server's socket and of the status record of the runs for peers.
	// Every runner masks it.
	// An own-user server and one in the test-only mode make it.
	StatusDir string
	// RAMRoot is the directory the server mounts its in-memory root at; empty mounts nothing.
	RAMRoot string
	// RAMRootSize is the size of that mount, in the form the tmpfs mount option takes.
	RAMRootSize string
	// SizeRAMRoot returns the size in MB the RAM root is to have, read again before each weighing of a grant.
	// The server mounts the root again at that size when it differs from the size the root has.
	// Nil keeps the root at the size it has, as a root the farm machine mounted for the farm user stays.
	SizeRAMRoot func() (int64, error)
	// CacheBoundMB bounds what the root's Go caches, prebuilt binaries and log hold together, in MB;
	// 0 means DefaultCacheBoundMB.
	CacheBoundMB int64
	// Args are the serve mode's flags this server was started with, past the mode word.
	// An update's probe and the restart into it take them too.
	Args []string
	// Swapped says this start follows an update that put the server's binary in place.
	// It waits on the children the replaced image left, before it starts a child of its own.
	// When its start probes fail, it puts the previous binary back and restarts as it.
	Swapped bool
	// BuildID, Machine and Threads are what the server tells each caller about itself, beside its pool.
	// The server changes its build only by a release a caller pushes or its machine shares.
	BuildID string
	Machine string
	// Threads is the machine's hardware thread count, for sizing the parallelism of a caller's runs.
	Threads int
	// CPUs reads which CPUs the server's runs may use now; nil reads none, so each lease and result names none.
	CPUs func() farmwire.CPUs
	// BusyShare reads the share, from 0 to 1, of the time of the CPUs the server's runs may use that is busy now;
	// nil reads none, so each result says 0.
	BusyShare func(ctx context.Context) float64
	// MemoryRoomMB reads how much memory, in MB, the server's runs may still take, 0 for no known limit;
	// nil reads none, so each lease says 0.
	MemoryRoomMB func() int64
	// RunnerBinary is the farm server binary whose runner mode runs each run.
	RunnerBinary string
	// StandIns selects the mode tests run the server in.
	// Each runner binds each path of Steps.ReadOnly onto itself first, standing in for a disk mount.
	// It binds each path of Steps.Writable the same way.
	// It keeps a hard core file size limit below 1 instead of refusing it.
	StandIns bool
	// Steps are the mount steps of every runner.
	// The server adds the mask of its install directory, and each run's view of the RAM root.
	Steps MountSteps
	// Probes are the files and the address the start probes read.
	Probes Probes
	// AheadOfUnit says the start probes run ahead of a start through the server's unit, whose cgroup limits its swap.
	AheadOfUnit bool
	// Probe runs the start probes once the lock is held; nil runs none.
	Probe func() error
	// ToolchainParent holds the toolchain directory of each language.
	// Each of those holds the distributions callers send, one directory per version and digest.
	// Empty means the farm's toolchain parent.
	ToolchainParent string
	// SharedCaches, for tests, holds every language's caches in place of the RAM root.
	// Each peer's directory links to each of them, so servers that name one directory share their caches.
	// A trim follows no such link and leaves the shared caches as they are.
	// Empty keeps the caches in the root.
	SharedCaches string
	// DpkgStatus is the dpkg status file the installed packages are read from; empty means the distribution's own.
	DpkgStatus string
	// ToolLines reads the version lines of the machine's git and tmux, empty for a tool that does not run;
	// nil runs `git --version` and `tmux -V`.
	ToolLines func() (git, tmux string)
	// Floors are the oldest git and tmux a provisioning admits.
	Floors ToolFloors
	// Jobs removes the prebuilt binaries a trim chooses and tells their hold files.
	Jobs farmjob.Jobs
	// TempDir returns the process's temp directory, where a pushed plugin is unpacked; nil drops every push.
	TempDir func() (string, error)
	// HandshakeVersion is the version of the protocol's frozen part this server speaks; 0 means farmwire.HandshakeVersion.
	HandshakeVersion int
	// Timing is the timing of every connection.
	Timing farmwire.Timing
	// After waits as time.After does; nil means time.After.
	After func(time.Duration) <-chan time.Time
	// Now tells the time; nil means time.Now.
	Now func() time.Time
	// PolicyFile is the policy file the server rereads at every lease; an empty path reads as no file and covers no peer.
	// In own-user mode it is the peer record, which states the policy.
	// Its owner, or its directory's while there is no file, is the one user the server takes farm connections from.
	// The slot count is the server's pool of run slots while the policy covers a peer.
	PolicyFile string
	// PolicyRecheck is a connection's first wait before it rereads the policy to report a change; 0 means 5 seconds.
	// The wait doubles while nothing changes, up to a minute.
	// A change of the policy file schedules a reread a second after the last one at the earliest,
	// or this wait after it when that is shorter.
	PolicyRecheck time.Duration
	// IDFiles are the files the operator's subordinate ids are read from in own-user mode.
	IDFiles IDFiles
	// OwnUser is set in own-user mode, as AsOwnUser sets it; nil for a farm user's server.
	OwnUser *OwnUser
	// ReleaseShare is the directory a farm user's server finds the release its machine's operator shares in.
	// The server takes that release by the checks of a caller's push.
	// Empty, and every start in own-user mode, follows none.
	ReleaseShare string
	// Ready is called once the server takes farm connections; nil calls nothing.
	Ready func()
}

// noCPUs returns the zero CPUs, by which a farm says nothing of its CPUs.
func noCPUs() farmwire.CPUs { return farmwire.CPUs{} }

// noLoad returns 0, by which a farm says nothing of the load of its CPUs.
func noLoad(context.Context) float64 { return 0 }

// noMemoryRoom returns 0, by which a farm says nothing of the memory its runs may take.
func noMemoryRoom() int64 { return 0 }

// BuildID returns the identity of the farm server binary at path: its SHA-256 in hex.
func BuildID(path string) (string, error) {
	return lymrelease.FileSHA256(path)
}

// Run serves until ctx ends.
// It takes the install directory's lock before anything else.
// It mounts the RAM root, removes what earlier runs left in both roots, and removes the pairings an earlier build stored.
// It dials nothing: it takes one farm connection per hub on its unix socket.
// Over each connection it runs that caller's runs, and all runs share the farm's slots.
// Their pool is the policy's, read again at every lease and resized live.
// It holds the toolchain parent's live lock shared while it serves.
// When no other live server shares that parent, it removes two things from every language's toolchain directory:
// the staging directories an earlier server left, and the distributions unused for a week.
// While it serves it removes the distributions that go unused so long, whoever shares the parent.
// A RAM root it can neither find mounted nor mount is warned about, and it serves without one.
// A RAM root it keeps then gets the server's log lines, and its runners' standard error, in a log of its own.
// It keeps the status record of the runs for peers while it serves.
// No run sees the install directory or the status directory,
// and of the roots each sees its own run and its peer's caches alone.
// It keeps the files of a hub on disk below the install directory while the policy allows disk, and cleans them up.
// The directories of each peer the policy no longer names are removed before any hub is served.
// When another server holds the lock and takes connections, Run returns ErrRunning.
// It waits a bounded time for a holder that takes none, which is starting or ending.
// A caller may update the server by pushing a release the key its machine trusts signed, newer than the one it runs.
// A farm user's server takes such a release from opts.ReleaseShare too, where its machine shares the one it holds.
// Run then replaces the process with a swapped start of the binary the update put in place.
// A swapped start, and one in own-user mode, returns ErrRunning at once when another server holds the lock.
// A server in own-user mode returns ErrRestart once its runs drained for a release it installed.
// The caller then runs that release.
func Run(ctx context.Context, opts Options) error {
	if opts.After == nil {
		opts.After = time.After
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.CPUs == nil {
		opts.CPUs = noCPUs
	}
	if opts.BusyShare == nil {
		opts.BusyShare = noLoad
	}
	if opts.MemoryRoomMB == nil {
		opts.MemoryRoomMB = noMemoryRoom
	}
	if opts.HandshakeVersion == 0 {
		opts.HandshakeVersion = farmwire.HandshakeVersion
	}
	if opts.ToolchainParent == "" {
		opts.ToolchainParent = netdirs.FarmToolchainParent
	}
	if opts.DpkgStatus == "" {
		opts.DpkgStatus = netdirs.FarmDpkgStatusFile
	}
	if opts.ToolLines == nil {
		opts.ToolLines = readToolLines
	}
	if opts.CacheBoundMB == 0 {
		opts.CacheBoundMB = DefaultCacheBoundMB
	}
	// A run's commands may run as the server's user, so only the mask keeps them from the server's binary and release there.
	if opts.InstallDir != "" {
		opts.Steps.Masks = append(slices.Clone(opts.Steps.Masks), opts.InstallDir)
	}
	// The record names every peer's hubs and runs, which no other peer's run is to read or write, nor reach the socket.
	if opts.StatusDir != "" {
		opts.Steps.Masks = append(slices.Clone(opts.Steps.Masks), opts.StatusDir)
	}

	restart, err := serveHeld(ctx, opts)
	if err != nil || restart == "" {
		return err
	}
	if opts.OwnUser != nil {
		return ErrRestart
	}
	// After serveHeld, so the lock is released and the pid file removed before the process is replaced.
	return restartAs(restart, opts.Args)
}

// takeLock returns the server lock at lockPath held.
// While a holder answers on no socket it is starting or ending, and takeLock tries again a bounded number of times.
// It returns ErrRunning when the holder serves, or keeps the lock past the last try.
func takeLock(ctx context.Context, opts Options, lockPath, pidPath string) (*filelock.Lock, error) {
	for attempt := 1; ; attempt++ {
		held, ok, err := filelock.TryAcquire(lockPath)
		switch {
		case err != nil:
			return nil, fmt.Errorf("farmserve: lock %s: %w", lockPath, err)
		case ok:
			return held, nil
		case opts.OwnUser != nil:
			return nil, fmt.Errorf("%w in own-user mode: %s; way forward: none is needed while it serves; "+
				"to start it anew, end that process, then run `lym machine start`", ErrRunning, describeHolder(lockPath, pidPath))
		case !opts.Swapped && answers(ctx, opts.StatusDir):
			return nil, fmt.Errorf("%w: %s; way forward: none is needed, since it serves every peer",
				ErrRunning, describeHolder(lockPath, pidPath))
		case opts.Swapped || attempt == lockAttempts:
			return nil, runningError(lockPath, pidPath)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-opts.After(lockRetry):
		}
	}
}

// serveHeld serves under the install directory's lock until ctx ends or an update is put in place.
// It returns the binary to restart as once the server ended for an update, or a swapped start put the previous one back.
func serveHeld(ctx context.Context, opts Options) (string, error) {
	lockPath := filepath.Join(opts.InstallDir, netdirs.FarmServerLockName)
	pidPath := filepath.Join(opts.InstallDir, netdirs.FarmServerPidName)
	held, err := takeLock(ctx, opts, lockPath, pidPath)
	if err != nil {
		return "", err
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
	defer holdToolchainParent(opts.ToolchainParent)()
	removeUpdateLeftovers(opts.InstallDir)
	removeStoredPairings(opts.InstallDir)
	// Before the pid file, so a pid file names a server whose root is already mounted and swept.
	roots := prepareRoots(opts)
	pruneRevokedPeers(opts, roots)
	if roots.ram != nil && roots.ram.own != nil {
		pruneIdentities(opts, roots)
	}
	if err := records.WriteFile(pidPath, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("farmserve: write the pid file: %w", err)
	}
	// Deferred after the lock's release, so it runs before it and never removes a later holder's file.
	defer os.Remove(pidPath)

	listener, err := listenFarms(opts)
	if err != nil {
		return "", err
	}
	if opts.Ready != nil {
		opts.Ready()
	}
	return serveHubs(ctx, opts, roots, listener), nil
}

// reapReplacedImageChildren waits in the background on every child the replaced image left, so none stays a zombie.
// A failure to list the children is warned about, and the start goes on.
func reapReplacedImageChildren() {
	pids, err := spawn.AdoptChildren()
	if err != nil {
		netlog.Warn("farmserve: the children of the replaced image are not waited on", "err", err)
		return
	}
	netlog.Info("farmserve: waiting on the children of the replaced image", "pids", pids)
}

// server is a running farm server: the hubs it serves, with the slots, the roots and the machine their runs share.
type server struct {
	opts    Options
	sched   *scheduler
	roots   farmRoots
	machine *machine
	updates *updater
	// shares keeps the runs of every hub on the CPUs each may use.
	shares *cpuShares
	// links holds the peers a connection is served of.
	links *peerLinks
	// looked holds a signal once the roots were looked at since it was last received.
	looked chan struct{}
	// ctx ends the server, and stop ends ctx.
	ctx  context.Context
	stop context.CancelFunc
	// loops counts the connections served and the server's other goroutines.
	loops sync.WaitGroup

	// mu guards hubs and restart.
	mu sync.Mutex
	// hubs holds each hub that has connected, by its `<peer>/<hub>/<origin>`.
	hubs map[string]*servedHub
	// restart is the binary an update put in place, which the server restarts as once it has ended.
	restart string
}

// serveHubs serves the farm connections listener accepts, one per hub, and takes the updates of their callers.
// It runs until ctx ends or an update is put in place, and closes listener.
// It returns once every connection and the runs of each have ended, with the binary an update put in place, if any.
func serveHubs(ctx context.Context, opts Options, roots farmRoots, listener net.Listener) string {
	var gauge rootGauge = noRoot{dir: opts.RAMRoot}
	if roots.ram != nil {
		gauge = roots.ram
	}
	serving, stop := context.WithCancel(ctx)
	defer stop()
	s := &server{
		opts: opts, sched: newScheduler(readPolicy(opts).Pool(opts.Now()), gauge, opts.Now), roots: roots,
		machine: &machine{
			toolchains: opts.ToolchainParent, dpkgStatus: opts.DpkgStatus, readTools: opts.ToolLines, ownUser: opts.OwnUser != nil,
			floors: opts.Floors,
		},
		links: newPeerLinks(), looked: make(chan struct{}, 1), ctx: serving, stop: stop, hubs: map[string]*servedHub{},
	}
	s.shares = newCPUShares(s.sched.landingHolds)
	s.updates = &updater{
		opts: opts, sched: s.sched, machine: s.machine, ctx: serving, restart: s.restartInto, goroutines: &s.loops,
		releases: newReleaseStore(opts),
	}
	if opts.OwnUser != nil {
		s.sched.ownUser = true
	} else {
		// A farm user's login installs a release without reading its plugin, so the server checks it before it serves.
		s.updates.releases.checkStoredPlugin(opts.TempDir)
	}
	if opts.OwnUser != nil {
		s.loops.Go(s.updates.followInstalled)
	} else if opts.ReleaseShare != "" {
		s.loops.Go(s.updates.followShared)
	}
	s.loops.Go(s.keepToolchains)
	if roots.ram != nil {
		s.loops.Go(s.keepLogBounded)
	}
	if roots.disk != nil {
		s.sched.useDisk(roots.disk)
		s.loops.Go(s.keepRoots)
	}
	changed, unwatch := s.sched.watch()
	s.loops.Go(func() {
		defer unwatch()
		s.keepPeerRuns(changed)
	})
	shared, unwatchShared := s.sched.watch()
	s.loops.Go(func() {
		defer unwatchShared()
		s.shares.follow(serving, shared)
	})
	s.loops.Go(func() { s.acceptFarms(listener) })
	<-serving.Done()
	s.loops.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, hub := range s.hubs {
		hub.running.Wait()
	}
	return s.restart
}

// restartInto ends the server, which then restarts as binary.
func (s *server) restartInto(binary string) {
	s.mu.Lock()
	s.restart = binary
	s.mu.Unlock()
	s.stop()
}

// prepareRAMRoot opens the RAM root opts names and removes what an earlier server left in it.
// A root it cannot open is warned about and yields nil, so the server still serves, granting no run.
func prepareRAMRoot(opts Options) *storageRoot {
	root, err := openRAMRoot(opts.RAMRoot, opts.RAMRootSize, opts.CacheBoundMB)
	if err != nil {
		forward := "run `lym peer start` in the farm machine's distribution, then run " + netdirs.WindowsSetupScriptName +
			" it prints as administrator, which mounts the RAM root for the farm user, " +
			"then end this server as the farm user there, which that machine's peer service starts again"
		if opts.OwnUser != nil {
			forward = "end this server, then run `lym machine start`"
		}
		netlog.Warn("farmserve: serving with no RAM root; way forward: "+forward, "err", err)
		return nil
	}
	if err := root.sweep(); err != nil {
		netlog.Warn("farmserve: the RAM root keeps leftovers of an earlier server", "err", err)
	}
	root.sharedCaches = opts.SharedCaches
	root.jobs = opts.Jobs
	root.wantMB = opts.SizeRAMRoot
	if opts.OwnUser != nil {
		root.own = &ownStores{installDir: opts.InstallDir, ids: opts.OwnUser.IDs}
	}
	return withLog(root)
}

// withLog opens root's log and returns root, so the server's lines go to a root only once the server keeps it.
// A log that cannot be opened is warned about, and the server logs to its standard error.
func withLog(root *storageRoot) *storageRoot {
	// After the sweep, which would remove it.
	if err := root.openLog(); err != nil {
		netlog.Warn("farmserve: the server logs to its standard error", "err", err)
	}
	return root
}

// runningError wraps ErrRunning with the holder pidPath names, or with lockPath when it names none.
func runningError(lockPath, pidPath string) error {
	pid := holderPid(pidPath)
	holder := "pid " + pid + " holds the lock"
	if pid == "" {
		pid, holder = "<pid>", "the lock "+lockPath+" is held"
	}
	return fmt.Errorf("%w: %s; way forward: stop that server with `kill %s` as the farm user on the farm machine, "+
		"whose peer service then starts it again",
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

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

// dialTimeout bounds one dial of a candidate address,
// so a candidate that does not answer delays a dial pass by no more than this.
const dialTimeout = 15 * time.Second

// ErrRunning says another farm server holds the install directory's lock.
var ErrRunning = errors.New("farmserve: a farm server is already running")

// Options is what one serve mode run works with.
type Options struct {
	// InstallDir holds the server's lock, pid file and stored pairings.
	InstallDir string
	// StatusDir is the directory of the status record of the runs for peers, which every runner masks.
	// An own-user server and one in the test-only mode make it; empty keeps no record.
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
	// BuildID, Machine and Threads are what the server tells each caller about itself, beside its pool.
	// The server changes its build only by a release a caller pushes or its machine shares.
	BuildID string
	Machine string
	// Threads is the machine's hardware thread count, by which a caller sizes the parallelism of its runs.
	Threads int
	// RunnerBinary is the farm server binary whose runner mode runs each run.
	RunnerBinary string
	// StandIns selects the mode tests run the server in.
	// Each runner binds each path of Steps.ReadOnly onto itself first, standing in for a disk mount.
	// It keeps a hard core file size limit below 1 instead of refusing it.
	StandIns bool
	// Steps are the mount steps of every runner.
	// The server adds the mask of its install directory, and each run's view of the RAM root.
	Steps MountSteps
	// Probes are the files and the address the start probes read.
	Probes Probes
	// Probe runs the start probes once the lock is held; nil runs none.
	Probe func() error
	// ToolchainParent holds the toolchain directory of each language.
	// Each of those holds the distributions callers send, one directory per version.
	// Empty means the farm's toolchain parent.
	ToolchainParent string
	// SharedCaches, which tests name, holds every language's caches in place of the RAM root.
	// Each peer's directory links to each of them, so servers that name one directory share their caches.
	// A trim follows no such link and leaves the shared caches as they are.
	// Empty keeps the caches in the root.
	SharedCaches string
	// DpkgStatus is the dpkg status file the installed packages are read from; empty means the distribution's own.
	DpkgStatus string
	// ToolLines reads the version lines of the machine's git and tmux, empty for a tool that does not run;
	// nil runs `git --version` and `tmux -V`.
	ToolLines func() (git, tmux string)
	// Floors are the oldest git and tmux a Provision admits.
	Floors ToolFloors
	// Jobs removes the prebuilt binaries a trim chooses and tells their hold files.
	Jobs farmjob.Jobs
	// TempDir returns the process's temp directory, where a pushed plugin is unpacked; nil drops every push.
	TempDir func() (string, error)
	// HandshakeVersion is the version of the protocol's frozen part this server speaks; 0 means farmwire.HandshakeVersion.
	HandshakeVersion int
	// Notices takes the lines a start that finds another server running prints for the operator; nil discards them.
	Notices io.Writer
	// Dial opens a connection to a candidate address.
	// Nil dials over the network and never connects to a loopback address other than the pinned port.
	Dial func(ctx context.Context, network, address string) (net.Conn, error)
	// AnyLoopback lets the server dial any loopback port, which tests need for listeners on free ports.
	// Without it a loopback candidate is dialled only at the port the policy pins for its pairing.
	AnyLoopback bool
	// Timing is the timing of every connection.
	Timing farmwire.Timing
	// Backoff is the wait between passes in which no candidate answers.
	Backoff Backoff
	// After waits as time.After does; nil means time.After.
	After func(time.Duration) <-chan time.Time
	// Now tells the time the redial floor is measured by; nil means time.Now.
	Now func() time.Time
	// PolicyFile is the policy file the server rereads at every lease; an empty path reads as no file and covers no peer.
	// In own-user mode it is the peer record, which states the policy.
	// The slot count is the server's pool of run slots while the policy covers a peer.
	PolicyFile string
	// PolicyRecheck is a connection's first wait before it rereads the policy to report a change; 0 means 5 seconds.
	// The wait doubles while nothing changes, up to a minute, and is at least a second.
	PolicyRecheck time.Duration
	// HubsRecheck is the wait between two asks of an own-user server's sender for its hubs; 0 means a minute.
	// It is at least a second.
	HubsRecheck time.Duration
	// IDFiles are the files the operator's subordinate ids are read from in own-user mode.
	IDFiles IDFiles
	// OwnUser is set in own-user mode, as AsOwnUser sets it; nil for a farm user's server.
	OwnUser *OwnUser
	// ReleaseShare is the directory a farm user's server finds the release its machine's operator shares in.
	// The server takes that release by the checks of a caller's push.
	// Empty, and every start in own-user mode, follows none.
	ReleaseShare string
	// Ready is called once the server is about to serve its stored pairings; nil calls nothing.
	Ready func()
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

// BuildID returns the identity of the farm server binary at path: its SHA-256 in hex.
func BuildID(path string) (string, error) {
	return lymrelease.FileSHA256(path)
}

// Run serves until ctx ends, or until a drain has no active run left.
// It takes the install directory's lock before anything else, and then runs opts.Probe.
// It mounts and empties the RAM root.
// It stores the pairing opts yields and holds a connection per stored pairing.
// Over each connection it runs that caller's runs, and all runs share the farm's slots.
// Their pool is the policy's, read again at every lease and resized live.
// It listens on the handoff socket, through which a later start joins a pairing or makes this server drain.
// It holds the toolchain parent's live lock shared while it serves.
// When it can take that lock exclusive first, no other live server shares the parent.
// Only then does it remove the staging directories an earlier server left in any language's toolchain directory.
// A RAM root it can neither find mounted nor mount is warned about, and it serves without one.
// A RAM root it keeps then gets the server's log lines, and its runners' standard error, in a log of its own.
// With opts.SizeRAMRoot set, it mounts that root again at the size it returns before each weighing of a grant.
// It keeps the status record of the runs for peers while it serves.
// Every runner masks the install directory and the status directory.
// It sees of the RAM root its own run and its peer's caches alone.
// The directories of each peer the policy no longer names are removed before any pairing is served.
// When another server holds the lock, Run reads the pairing and hands it to that server.
// It returns nil once that server joined it.
// When that server drains instead, it keeps handing over until it serves,
// or the server that then runs joins the pairing, which returns nil, or refuses it.
// It returns ErrRunning, with the way to stop the holder, when that server's handoff socket answers no try.
// It returns an error naming the field for a pairing it cannot serve,
// and an error wrapping ctx's error when ctx ends before the pairing is read.
// A caller may update the server by pushing a release the pinned key signed, newer than the one it runs.
// A farm user's server takes such a release from opts.ReleaseShare too, where its machine shares the one it holds.
// Run then replaces the process with a swapped start of the binary the update put in place.
// It returns only when that fails.
// A swapped start reads no pairing, and returns ErrRunning when another server holds the lock.
// When its start probes fail it puts the previous binary back and restarts as it.
// A start in own-user mode reads no pairing either, and hands none over.
// It returns ErrRestart once its runs drained for a release it installed, whose lym its starter then runs.
func Run(ctx context.Context, opts Options) error {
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
	// A run's commands may run as the server's user, so only the mask keeps them from the pairings' tokens there.
	if opts.InstallDir != "" {
		opts.Steps.Masks = append(slices.Clone(opts.Steps.Masks), opts.InstallDir)
	}
	// The record names every peer's hubs and runs, which no other peer's run is to read or write.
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

// serveHeld serves under the install directory's lock until ctx ends, a drain does or an update is put in place.
// It returns the binary to restart as once the server ended for an update, or a swapped start put the previous one back.
func serveHeld(ctx context.Context, opts Options) (string, error) {
	lockPath := filepath.Join(opts.InstallDir, netdirs.FarmServerLockName)
	pidPath := filepath.Join(opts.InstallDir, netdirs.FarmServerPidName)
	held, ok, err := filelock.TryAcquire(lockPath)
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
		if opts.OwnUser != nil {
			return "", fmt.Errorf("%w in own-user mode: %s; way forward: none is needed while it serves; "+
				"to start it anew, end that process, then run `lym machine start`", ErrRunning, describeHolder(lockPath, pidPath))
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
	defer holdToolchainParent(opts.ToolchainParent)()
	removeUpdateLeftovers(opts.InstallDir)
	// Before the pid file, so a pid file names a server whose root is already mounted and swept.
	var root *ramRoot
	if opts.RAMRoot != "" {
		root = prepareRAMRoot(opts)
	}
	pruneRevokedPeers(opts, root)
	if err := records.WriteFile(pidPath, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("farmserve: write the pid file: %w", err)
	}
	// Deferred after the lock's release, so it runs before it and never removes a later holder's file.
	defer os.Remove(pidPath)

	if handed == nil && !opts.Swapped && opts.OwnUser == nil {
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
	if opts.Ready != nil {
		opts.Ready()
	}
	return serveStored(ctx, opts, root, stored), nil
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
	// links holds the peers the dial loops have a connection to.
	links *peerLinks
	// ctx ends the server, and stop ends ctx.
	ctx  context.Context
	stop context.CancelFunc
	// loops counts the dial loops and the server's other goroutines.
	loops sync.WaitGroup

	// mu guards dialers, followed, linked, draining, closed and restart.
	mu      sync.Mutex
	dialers map[string]*dialer
	// followed holds the names of the senders whose loop runs, and linked the `<sender>/<hub>` keys of the hubs' dial loops.
	followed map[string]struct{}
	linked   map[string]struct{}
	// draining is set once the server drains for a server of another handshake version.
	draining bool
	// closed is set once ctx has ended, after which no dial loop starts.
	closed bool
	// restart is the binary an update put in place, which the server restarts as once it has ended.
	restart string
}

// serveStored holds a connection per stored pairing and takes the handoffs of later starts and the updates of callers.
// In own-user mode it also holds a session to each hub of each sender the machine's farm role covers.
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
		opts: opts, sched: newScheduler(readPolicy(opts).Pool(), gauge, opts.Now), root: root,
		machine: &machine{
			toolchains: opts.ToolchainParent, dpkgStatus: opts.DpkgStatus, readTools: opts.ToolLines, ownUser: opts.OwnUser != nil,
			floors: opts.Floors,
		},
		links: newPeerLinks(), ctx: serving, stop: stop, dialers: map[string]*dialer{}, followed: map[string]struct{}{}, linked: map[string]struct{}{},
	}
	s.updates = &updater{
		opts: opts, sched: s.sched, machine: s.machine, ctx: serving, restart: s.restartInto, goroutines: &s.loops,
		releases: newReleaseStore(opts.InstallDir, opts.BuildID),
	}
	if opts.OwnUser != nil {
		s.updates.releases.machine = &opts.OwnUser.Release
		s.sched.ownUser = true
	} else {
		// A farm user's login installs a release without reading its plugin, so the server checks it before it serves.
		s.updates.releases.checkStoredPlugin(opts.TempDir)
	}
	s.mu.Lock()
	for _, pairing := range stored {
		s.startLocked(pairing)
	}
	s.mu.Unlock()
	if opts.OwnUser != nil {
		s.loops.Go(s.updates.followInstalled)
		if opts.OwnUser.Senders != nil {
			s.loops.Go(s.followSenders)
		}
	} else if opts.ReleaseShare != "" {
		s.loops.Go(s.updates.followShared)
	}
	if opts.StatusDir != "" {
		readyStatusDir(opts)
		changed, unwatch := s.sched.watch()
		s.loops.Go(func() {
			defer unwatch()
			s.keepPeerRuns(changed)
		})
	}
	if listener, err := listenHandoff(opts.InstallDir); err != nil {
		netlog.Warn("farmserve: a later start cannot hand this server its pairing; "+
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
	d := s.newDialer(pairing)
	s.dialers[d.key] = d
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
// A pairing of a peer and hub the server serves replaces that pairing for its next dial.
// The runs of its held connection go on.
func (s *server) join(pairing farmwire.Pairing) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.draining {
		return errors.New("farmserve: the farm server is ending; way forward: start the farm again once it has exited")
	}
	if d := s.dialers[pairingKey(pairing)]; d != nil {
		return d.replace(pairing)
	}
	if err := storePairing(s.opts.InstallDir, pairing); err != nil {
		return err
	}
	s.startLocked(pairing)
	return nil
}

// prepareRAMRoot opens the RAM root opts names and removes what an earlier server left in it.
// A root it cannot open is warned about and yields nil, so the server still serves, granting no run.
func prepareRAMRoot(opts Options) *ramRoot {
	root, err := openRAMRoot(opts.RAMRoot, opts.RAMRootSize, opts.CacheBoundMB)
	if err != nil {
		forward := "run `lym peer start` in the farm machine's distribution, then run " + netdirs.WindowsSetupScriptName +
			" it prints as administrator, which mounts the RAM root for the farm user, " +
			"then run `lym gate farm start` on the hub's machine"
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
func withLog(root *ramRoot) *ramRoot {
	// After the sweep, which would remove it.
	if err := root.openLog(); err != nil {
		netlog.Warn("farmserve: the server logs to its standard error", "err", err)
	}
	return root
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
	return fmt.Errorf("%w: %s; way forward: stop that server with `kill %s` as the farm user on the farm machine, "+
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

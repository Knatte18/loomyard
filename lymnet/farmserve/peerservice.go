// peerservice.go runs the peer service, the long-lived farm mode that keeps the policy file in step with the peer record.

package farmserve

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"reflect"
	"sync"
	"syscall"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/filewatch"
	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
	"github.com/Knatte18/lymnet/tailnet"
)

// peerServiceMode is the mode word of the peer service, the word after `lym farm`.
const peerServiceMode = farmwire.PeerServiceMode

// peerServiceRecheck is the wait between two syncs of the policy that no change of the record wakes.
const peerServiceRecheck = time.Minute

// peerServiceFloor is the least time between the start of one sync and the start of the next.
const peerServiceFloor = time.Second

// testDialBound bounds a dial of the peer the test-only flag names.
const testDialBound = 10 * time.Second

// peersDirMode is the mode of the peers directory the service makes when it is missing.
const peersDirMode = 0o755

// PeerService is the peer service's input.
type PeerService struct {
	// Dirs are the directories of the machine's peer link.
	Dirs peerengine.Dirs
	// FarmUser reports whether the machine has the farm user's account; nil asks the system.
	FarmUser func() bool
	// Recheck is the wait between two syncs that no change of the record wakes; 0 means a minute.
	Recheck time.Duration
	// After returns a channel that receives once d has passed; nil means time.After.
	After func(time.Duration) <-chan time.Time
	// Discovery finds the machine's peers and links with them; nil runs no discovery.
	Discovery *peerservice.Discovery
	// Release is the machine whose release a machine with the farm user shares in Dirs.ReleaseShare.
	// A Release with no Lym shares none.
	Release lymrelease.Machine
	// Server starts, stops and updates the machine's farm server as the peer record wants it; nil leaves the server alone.
	Server *ServerSteps
}

// RunPeerService keeps the policy file in step with the peer record until ctx ends, and then returns nil.
// It syncs at its start, at each change of the record, and once every recheck period,
// so a policy directory a root step makes later gets the policy within that period.
// On a machine with the farm user each sync also shares the release the machine holds with the farm user's server.
// Two syncs start at least a second apart.
// A failed sync or share is logged once per episode and never ends the service.
// After each sync it has the farm server run, or not, as the record's role and mode want it, when Server is set.
// It also runs the service's Discovery, and has it look again at each change of the record.
// A new gaming report alone does not have discovery look again.
// A discovery that returns an error is logged once per episode and run again after the recheck period.
// A discovery that returns peerservice.ErrInstalled or peerservice.ErrNotJoined ends the service.
// The service then returns that error.
// It returns ErrRunning when another peer service already runs with the same Dirs.State.
func RunPeerService(ctx context.Context, service PeerService) error {
	peersDir := filepath.Join(service.Dirs.State, netdirs.PeersDirName)
	if err := os.MkdirAll(peersDir, peersDirMode); err != nil {
		return fmt.Errorf("farmserve: make the peers directory: %w", err)
	}
	lockPath := filepath.Join(peersDir, netdirs.PeerServiceLockName)
	lock, held, err := filelock.TryAcquire(lockPath)
	if err != nil {
		return fmt.Errorf("farmserve: take the peer service's lock: %w", err)
	}
	if !held {
		return fmt.Errorf("%w: another peer service holds %s", ErrRunning, lockPath)
	}
	defer func() { _ = lock.Release() }()

	farmUser, after, recheck := service.FarmUser, service.After, service.Recheck
	if farmUser == nil {
		farmUser = peerengine.HasFarmUser
	}
	if after == nil {
		after = time.After
	}
	if recheck == 0 {
		recheck = peerServiceRecheck
	}

	var events <-chan filewatch.Event
	watcher, err := filewatch.Watch(peersDir, filepath.Base(service.Dirs.RecordPath()))
	if err != nil {
		netlog.Debug("farmserve: the peer record is not watched", "dir", peersDir, "err", err)
	} else {
		defer func() { _ = watcher.Close() }()
		events = watcher.Events()
	}

	besideCtx, stopBeside := context.WithCancel(ctx)
	var beside sync.WaitGroup
	defer func() {
		stopBeside()
		beside.Wait()
	}()
	// ended takes the error of a discovery that ends the service.
	ended := make(chan error, 1)
	if service.Discovery != nil {
		beside.Go(func() {
			if err := runDiscovery(besideCtx, service.Discovery, after, recheck); err != nil {
				ended <- err
			}
		})
	}
	var keeper *serverKeeper
	if service.Server != nil {
		keeper = newServerKeeper(*service.Server)
		beside.Go(func() { keeper.keep(besideCtx) })
	}

	record, recordErr := peerengine.ReadRecord(service.Dirs)
	warned, shareWarned := false, false
	for {
		hasFarmUser := farmUser()
		if _, err := peerengine.SyncPolicy(service.Dirs, hasFarmUser); err != nil {
			err = fmt.Errorf("%w; way forward: fix the cause named there, or run `lym peer start` on this machine", err)
			if warned {
				netlog.Debug("farmserve: the policy is still not in step with the peer record", "err", err)
			} else {
				netlog.Warn("farmserve: the policy is not in step with the peer record", "err", err)
			}
			warned = true
		} else {
			warned = false
		}
		if hasFarmUser {
			shareWarned = shareRelease(service, shareWarned)
		}
		if keeper != nil {
			keeper.look()
		}
		floor := after(peerServiceFloor)
		wake := after(recheck)
		for woken := false; !woken; {
			select {
			case <-ctx.Done():
				return nil
			case err := <-ended:
				return err
			case <-wake:
				woken = true
			case _, open := <-events:
				if !open {
					events = nil
					continue
				}
				woken = true
				before, beforeErr := record, recordErr
				record, recordErr = peerengine.ReadRecord(service.Dirs)
				if beforeErr == nil && recordErr == nil && differsInGamingReportAlone(before, record) {
					continue
				}
				if service.Discovery != nil {
					service.Discovery.Kick()
				}
				if keeper != nil {
					keeper.retry()
				}
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case err := <-ended:
			return err
		case <-floor:
		}
	}
}

// differsInGamingReportAlone reports whether the two records hold different gaming reports and are otherwise equal.
// It is false for two equal records.
func differsInGamingReportAlone(before, after peerengine.Record) bool {
	if reflect.DeepEqual(before.GamingOn, after.GamingOn) {
		return false
	}
	before.GamingOn, after.GamingOn = nil, nil
	return reflect.DeepEqual(before, after)
}

// shareRelease shares the release service's machine holds with the farm user's server, and reports whether it failed.
// A failure is warned about when warned is false, the first of its episode, and logged at debug while it repeats.
func shareRelease(service PeerService, warned bool) bool {
	if service.Release.Lym == "" || service.Dirs.ReleaseShare == "" {
		return false
	}
	_, err := lymrelease.Share(service.Release, service.Dirs.ReleaseShare)
	if err == nil {
		return false
	}
	err = fmt.Errorf("%w; way forward: fix the cause named there, after which the next sync shares the release", err)
	if warned {
		netlog.Debug("farmserve: the release is still not shared with the farm user", "err", err)
	} else {
		netlog.Warn("farmserve: the release is not shared with the farm user", "err", err)
	}
	return true
}

// runDiscovery runs discovery until ctx ends and runs it again after the wait whenever it returns an error.
// An error is logged once per episode, which the next run that stays up ends.
// It runs discovery no more, and returns its error, once another lym is installed or the machine is found not joined.
// Otherwise it returns nil.
func runDiscovery(ctx context.Context, discovery *peerservice.Discovery, after func(time.Duration) <-chan time.Time, wait time.Duration) error {
	warned := false
	for {
		err := discovery.Run(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, peerservice.ErrInstalled) || errors.Is(err, peerservice.ErrNotJoined) {
			return err
		}
		if err != nil {
			if warned {
				netlog.Debug("farmserve: discovery is still not running", "err", err)
			} else {
				netlog.Warn("farmserve: discovery ended; it runs again after the recheck", "err", err)
			}
			warned = true
		} else {
			warned = false
		}
		select {
		case <-ctx.Done():
			return nil
		case <-after(wait):
		}
	}
}

// errPeerServiceArgs is the refusal of an argument the peer service mode does not know.
var errPeerServiceArgs = errors.New("farmserve: the peer service takes no such argument")

// peerServiceTestFlags parses the arguments after the peer service's mode word: its test-only flags.
// listen and peer are both set or both empty, and each is a host and port on a loopback address.
// A positive recheck below one second counts as one second.
func peerServiceTestFlags(args []string) (listen, peer string, recheck time.Duration, err error) {
	flags := flag.NewFlagSet(peerServiceMode, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&listen, "test-listen", "", "")
	flags.StringVar(&peer, "test-peer", "", "")
	flags.DurationVar(&recheck, "test-recheck", 0, "")
	if flags.Parse(args) != nil || flags.NArg() != 0 {
		return "", "", 0, errPeerServiceArgs
	}
	const wayForward = "way forward: run `lym farm " + peerServiceMode + "` with no flags"
	if (listen == "") != (peer == "") {
		return "", "", 0, fmt.Errorf("farmserve: -test-listen and -test-peer go together; %s", wayForward)
	}
	for _, address := range []string{listen, peer} {
		if address == "" {
			continue
		}
		if parsed, err := netip.ParseAddrPort(address); err != nil || !parsed.Addr().IsLoopback() {
			return "", "", 0, fmt.Errorf("farmserve: the test address %q is no loopback IP and port; %s", address, wayForward)
		}
	}
	if recheck > 0 && recheck < testRecheckFloor {
		fmt.Fprintf(os.Stderr, "lym farm: -test-recheck %s is below the floor, so %s stands\n", recheck, testRecheckFloor)
		recheck = testRecheckFloor
	}
	return listen, peer, recheck, nil
}

// meetOnTestAddresses has discovery listen on listen and dial peer alone, as two machines of one tailnet user.
// Both must be loopback hosts and ports.
func meetOnTestAddresses(discovery *peerservice.Discovery, listen, peer string) {
	node := func(address netip.Addr) tailnet.Node {
		return tailnet.Node{Addresses: []netip.Addr{address}, UserID: 1, Online: true}
	}
	own := netip.MustParseAddrPort(listen).Addr()
	status := tailnet.Status{Self: node(own), Peers: []tailnet.Node{node(netip.MustParseAddrPort(peer).Addr())}}
	discovery.FarmUser, discovery.HiddenSource = false, false
	discovery.Status = func(context.Context) (tailnet.Status, error) { return status, nil }
	discovery.Listen = func(ctx context.Context, _ string) (net.Listener, error) {
		var config net.ListenConfig
		return config.Listen(ctx, "tcp", listen)
	}
	// The default dial would connect from 127.0.0.1, which the built status does not list.
	discovery.Dial = func(ctx context.Context, _ string) (net.Conn, error) {
		dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: own.AsSlice()}, Timeout: testDialBound}
		return dialer.DialContext(ctx, "tcp", peer)
	}
}

// runningBuild returns the SHA-256 in hex of the program this process runs, and "" where the system does not tell it.
func runningBuild() string {
	// The link leads to the running program also once another file has taken its path.
	build, err := lymrelease.FileSHA256("/proc/self/exe")
	if err != nil {
		netlog.Warn("farmserve: the running lym is not read, so the peer service does not restart when another is installed", "err", err)
	}
	return build
}

// runPeerServiceMode runs the peer service mode over args: the mode word and the test-only flags.
// It runs the service until SIGINT or SIGTERM.
// It exits 3 when another peer service runs already, and when the machine has not joined.
// Once another lym is installed and no run is active, the process replaces itself with that lym under the same args.
func runPeerServiceMode(host Host, args []string) int {
	listen, peer, recheck, err := peerServiceTestFlags(args[1:])
	switch {
	case errors.Is(err, errPeerServiceArgs):
		return refuseUnknownMode(args)
	case err != nil:
		return fail(exitUsage, err)
	}
	if host.HubFacts == nil {
		return fail(exitFailure, errors.New("farmserve: the host has no HubFacts; this is a wiring fault"))
	}
	dirs, err := host.Peers()
	if err != nil {
		return fail(exitFailure, err)
	}
	machine, err := host.Machine()
	if err != nil {
		return fail(exitFailure, fmt.Errorf("read the machine's name: %w", err))
	}
	operator, err := user.Current()
	if err != nil {
		return fail(exitFailure, fmt.Errorf("read the operator's login name: %w", err))
	}
	// Read before any install replaces the file, after which the running program's path names no file.
	lym, err := host.Lym()
	if err != nil {
		return fail(exitFailure, fmt.Errorf("find the executable: %w", err))
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fail(exitFailure, fmt.Errorf("find the operator's home directory: %w", err))
	}
	service := PeerService{}
	statusDirs := StatusDirs(dirs.State)
	// An own-user peer's relay key line runs this lym with this PATH.
	dirs.Lym, dirs.Path = lym, os.Getenv("PATH")
	dirs.AuthorizedKeys = filepath.Join(home, ".ssh", "authorized_keys")
	if listen == "" {
		configHome, err := os.UserConfigDir()
		if err != nil {
			return fail(exitFailure, fmt.Errorf("find the operator's config directory: %w", err))
		}
		units := UnitStarts{Units: UserUnitsOf(configHome), Lym: lym, StateDir: dirs.State}
		service.Server = &ServerSteps{Dirs: dirs, Units: units}
	} else {
		// No test writes the machine's real policy or authorized keys, or reaches the server of its real farm user.
		statusDirs = []string{filepath.Join(dirs.State, netdirs.OwnFarmStatusDirName)}
		dirs.PolicyFile = filepath.Join(dirs.State, netdirs.PeersDirName, "test-"+netdirs.FarmPolicyFileName)
		dirs.AuthorizedKeys = ""
		service.FarmUser = func() bool { return false }
	}
	release := lymrelease.Machine{
		Dirs: dirs.Release, Lym: lym, Home: home,
		Production: host.Production,
		ProbeBound: farmwire.UpdateProbeBound,
		Probe: func(ctx context.Context, binary string) (string, error) {
			return lymrelease.RunProbe(ctx, binary, farmwire.UpdateProbeBound)
		},
		TempDir: host.TempDir,
	}
	// A WSL distribution with no tailscale of its own is fed its host's status, and its port proxy hides every caller.
	hidden := peerservice.InWSL() && !tailnet.Installed()
	server := FarmServer{StatusDirs: statusDirs}
	discovery := &peerservice.Discovery{
		Dirs:         dirs,
		Facts:        host.HubFacts,
		FarmServer:   server,
		HoldFarmRuns: server.HoldRuns,
		Build:        runningBuild(),
		Mail:         host.Mail,
		Machine:      machine,
		FarmUser:     peerengine.HasFarmUser(),
		Operator:     operator.Username,
		HiddenSource: hidden,
		Status:       tailnet.Reader(dirs.TailnetFeedPath(), hidden),
		Release:      release,
	}
	switch {
	case listen != "":
		meetOnTestAddresses(discovery, listen, peer)
	case peerservice.InWSL():
		discovery.Local = &peerservice.HostNetwork{Dirs: dirs}
	default:
		discovery.Local = &peerservice.Multicast{}
	}
	if recheck > 0 {
		discovery.After = func(wait time.Duration) <-chan time.Time { return time.After(min(wait, recheck)) }
	}
	service.Dirs, service.Discovery, service.Release = dirs, discovery, release
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	err = RunPeerService(ctx, service)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, ErrRunning):
		return fail(RunningExit, err)
	case errors.Is(err, peerservice.ErrNotJoined):
		return fail(RunningExit, fmt.Errorf("%w; way forward: the operator runs `lym peer join` on this machine "+
			"from a shell outside any lym session", err))
	case errors.Is(err, peerservice.ErrInstalled):
		argv := append([]string{lym, farmwire.FarmCommand}, args...)
		return fail(exitFailure, "restart as the installed lym:", syscall.Exec(lym, argv, os.Environ()))
	}
	return fail(exitFailure, err)
}

// ownfarmserver_integration_linux_test.go runs a peer service that keeps the farm user's server of its own machine.
// The service runs in the test's process,
// and a built lym serves in place of the farm user's.

package farmlive_test

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/netkit"
)

// farmRecheck is the wait between two syncs of the service, above the second its syncs are at least apart.
const farmRecheck = 2 * time.Second

// farmUserMachine is a machine that signs releases and farms, with a farm user whose files lie in the test's directories.
type farmUserMachine struct {
	dirs    peerengine.Dirs
	release lymrelease.Machine
	signer  ed25519.PrivateKey
	// installed is the farm user's lym,
	// and flags are the serve flags of its server.
	installed string
	flags     []string
	statusDir string
	// syncs counts the syncs of the service.
	syncs atomic.Int64

	mu sync.Mutex
	// logins are the words the service's logins to the farm user asked for.
	logins []string
}

// newFarmUserMachine returns a joined machine whose farm user holds a copy of the lym at bin and runs no server.
// A server of the build failing fails its start probes.
func newFarmUserMachine(t *testing.T, bin, failing string) *farmUserMachine {
	t.Helper()
	release := netkit.Machine(t, filepath.Join(t.TempDir(), "lym"))
	signer := netkit.Signer(1)
	netkit.OwnKey(t, release, signer)
	testRoot := farmkit.ShortDir(t)
	m := &farmUserMachine{
		release: release, signer: signer, installed: lymbin.InstallFarm(t, bin), statusDir: farmkit.StatusDir(testRoot),
		dirs: peerengine.Dirs{
			Release: release.Dirs, State: release.Dirs.State, Lym: release.Lym,
			PolicyFile:     filepath.Join(t.TempDir(), netdirs.FarmPolicyFileName),
			SetupRecordDir: t.TempDir(), ReleaseShare: t.TempDir(),
		},
	}
	m.flags = slices.Concat(
		[]string{"-test-root", testRoot, "-test-release-share", m.dirs.ReleaseShare, "-test-fail-start", failing},
		farmkit.ProbeFlagsWithPolicy(t, m.dirs.PolicyFile))
	setup, err := json.Marshal(peerengine.SetupRecord{Revision: peerengine.PeerSetupRevision, Port: "22"})
	mustDo(t, err)
	mustDo(t, os.WriteFile(filepath.Join(m.dirs.SetupRecordDir, netdirs.PeerSetupRecordName), setup, 0o600))
	m.farmFor(t, peerengine.FarmFor{All: true})
	m.peerStart(t)
	return m
}

// farmFor records whom the machine farms for.
func (m *farmUserMachine) farmFor(t *testing.T, whom peerengine.FarmFor) {
	t.Helper()
	_, err := peerengine.Join(m.dirs, peerengine.JoinRequest{FarmFor: &whom, FarmUser: true})
	mustDo(t, err)
}

// peerStart lifts a failed release and writes the peer record, as `lym peer start` does.
func (m *farmUserMachine) peerStart(t *testing.T) {
	t.Helper()
	mustDo(t, peerengine.LiftFailedRelease(m.dirs))
	_, err := peerengine.Start(m.dirs, peerengine.StartRequest{FarmUser: true})
	mustDo(t, err)
}

// deploy installs the lym at path on the machine and has the machine hold a release of it with serial.
func (m *farmUserMachine) deploy(t *testing.T, serial uint64, path string) {
	t.Helper()
	ref, pluginTar := netkit.Plugin(t, "the plugin of the release")
	signed := netkit.Release(t, m.signer, serial, "c0ffee", path, ref, pluginTar)
	mustDo(t, os.Rename(path, m.release.Lym))
	netkit.Hold(t, m.release, signed, pluginTar)
}

// login returns the command the farm user's login runs for word, and records word as asked for.
func (m *farmUserMachine) login(ctx context.Context, word string) *exec.Cmd {
	m.mu.Lock()
	m.logins = append(m.logins, word)
	m.mu.Unlock()
	argv := append([]string{m.installed, farmwire.FarmCommand, peerengine.FarmEntryMode}, m.flags...)
	if word == peerengine.ReleaseInstallWord {
		script := peerengine.LoginScript(filepath.Dir(m.installed), m.signer.Public().(ed25519.PublicKey), lymrelease.ThisPlatform())
		argv = []string{"sh", "-c", script, "login"}
	}
	cmd := execkit.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = append(os.Environ(), peerengine.OriginalCommandEnv+"="+word)
	return cmd
}

// asked returns the words the logins asked for so far.
func (m *farmUserMachine) asked() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.logins)
}

// serve runs the machine's peer service until the test ends, which also ends the farm user's server.
func (m *farmUserMachine) serve(t *testing.T) {
	t.Helper()
	// Registered before the service's own end, so it runs once nothing starts a server any more.
	t.Cleanup(func() {
		if out, err := m.login(context.Background(), peerengine.EntryStop).CombinedOutput(); err != nil {
			t.Errorf("stop the farm user's server: %v: %s", err, out)
		}
		if t.Failed() {
			log, _ := os.ReadFile(filepath.Join(filepath.Dir(m.installed), netdirs.FarmStartLogName))
			t.Logf("logins %q; start log:\n%s", m.asked(), log)
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	service := farmserve.PeerService{
		Dirs: m.dirs, Release: m.release, FarmUser: func() bool { return true }, Recheck: farmRecheck,
		After: func(wait time.Duration) <-chan time.Time {
			if wait == farmRecheck {
				m.syncs.Add(1)
			}
			return time.After(wait)
		},
		Server: &farmserve.ServerSteps{Dirs: m.dirs, Login: m.login, FarmUserStatusDir: m.statusDir},
	}
	go func() { ended <- farmserve.RunPeerService(ctx, service) }()
	t.Cleanup(func() {
		cancel()
		if err := <-ended; err != nil {
			t.Errorf("RunPeerService() = %v; want nil once its context ends", err)
		}
	})
}

// serving returns the status record of the live farm server, and false while none serves.
func (m *farmUserMachine) serving(t *testing.T) (farmserve.PeerRuns, bool) {
	t.Helper()
	status, err := farmserve.ReadPeerStatus(m.statusDir)
	mustDo(t, err)
	if !status.Serving {
		return farmserve.PeerRuns{}, false
	}
	data, err := os.ReadFile(filepath.Join(m.statusDir, netdirs.FarmStatusRecordName))
	mustDo(t, err)
	var record farmserve.PeerRuns
	mustDo(t, json.Unmarshal(data, &record))
	return record, true
}

// awaitServing waits until a server serves the release with serial, checks that it runs build and returns its pid.
func (m *farmUserMachine) awaitServing(t *testing.T, serial uint64, build string) int {
	t.Helper()
	var record farmserve.PeerRuns
	waitUntil(t, "a farm server of release "+strconv.FormatUint(serial, 10), m.statusDir, func() bool {
		var serves bool
		record, serves = m.serving(t)
		return serves && record.Release == serial
	})
	if got := buildIDOf(t, filepath.Join("/proc", strconv.Itoa(record.PID), "exe")); got != build {
		t.Errorf("the server of release %d runs build %s; want %s", serial, got, build)
	}
	return record.PID
}

// awaitSync waits until a sync of the service that started after this call has ended.
func (m *farmUserMachine) awaitSync(t *testing.T) {
	t.Helper()
	from := m.syncs.Load()
	// A sync under way at the call counts once, so the second count is the first that is sure to be of a later sync.
	waitUntil(t, "two more syncs", filepath.Dir(m.dirs.RecordPath()), func() bool { return m.syncs.Load() >= from+2 })
}

// awaitFailed waits until the release with serial is recorded as failed for the start probe the test fails.
func (m *farmUserMachine) awaitFailed(t *testing.T, serial uint64) {
	t.Helper()
	waitUntil(t, "the record of the failed release", filepath.Dir(m.dirs.RecordPath()), func() bool {
		failed, found, err := peerengine.ReadFailedRelease(m.dirs)
		mustDo(t, err)
		return found && failed.Serial == serial && strings.Contains(failed.Cause, "-test-fail-start names this build")
	})
}

func TestAFarmUsersServerFollowsTheReleaseItsOwnMachineHolds(t *testing.T) {
	tiergate.Require(t, 5)
	t.Parallel()
	bin := lymbin.Build(t)
	first, firstBuild := buildOf(t, bin, "first")
	second, secondBuild := buildOf(t, bin, "second")
	failing, failingBuild := buildOf(t, bin, "fails its start")
	last, lastBuild := buildOf(t, bin, "last")
	const install, start, stop = peerengine.ReleaseInstallWord, peerengine.EntryStart, peerengine.EntryStop
	// The steps run in order, each on what the ones before it left.
	m := newFarmUserMachine(t, bin, failingBuild)

	// No server runs, so the release goes in through the login and the server is started.
	m.deploy(t, 1, first)
	m.serve(t)
	pid := m.awaitServing(t, 1, firstBuild)

	// The serving server takes the next release itself, in the same process.
	m.deploy(t, 2, second)
	if got := m.awaitServing(t, 2, secondBuild); got != pid {
		t.Errorf("release 2 is served by process %d; want the process %d of release 1", got, pid)
	}
	if got, want := m.asked(), []string{install, start}; !slices.Equal(got, want) {
		t.Errorf("logins after the server updated itself = %q; want %q", got, want)
	}

	m.farmFor(t, peerengine.FarmFor{})
	waitUntil(t, "the end of the server without a farm role", m.statusDir, func() bool {
		_, serves := m.serving(t)
		return !serves
	})
	m.deploy(t, 3, failing)
	// The server is to start with release 3 already shared, so that the release goes in through the login.
	m.awaitSync(t)
	m.farmFor(t, peerengine.FarmFor{All: true})
	m.awaitFailed(t, 3)
	want := []string{install, start, stop, install, start}
	if got := m.asked(); !slices.Equal(got, want) {
		t.Errorf("logins up to the failed release = %q; want %q", got, want)
	}

	// A change of the peer record has the service look at once,
	// and the failed release still stands.
	m.farmFor(t, peerengine.FarmFor{All: true})
	m.awaitSync(t)
	if _, serves := m.serving(t); serves || !slices.Equal(m.asked(), want) {
		t.Errorf("a server serves: %v, logins %q; want the farm down and no login past %q", serves, m.asked(), want)
	}

	m.peerStart(t)
	want = append(want, install, start)
	waitUntil(t, "the second try of the failed release", filepath.Dir(m.dirs.RecordPath()), func() bool {
		return slices.Equal(m.asked(), want)
	})
	m.awaitFailed(t, 3)

	m.deploy(t, 4, last)
	m.farmFor(t, peerengine.FarmFor{All: true})
	m.awaitServing(t, 4, lastBuild)
	lifted := func() bool {
		_, failed, err := peerengine.ReadFailedRelease(m.dirs)
		mustDo(t, err)
		return !failed
	}
	waitUntil(t, "the lift of the failed release", filepath.Dir(m.dirs.RecordPath()), lifted)

	// A server that serves after its start was given up on leaves a record of the release it serves.
	mark, err := peerengine.ReadLiftMark(m.dirs)
	mustDo(t, err)
	recorded, err := peerengine.RecordFailedRelease(m.dirs, peerengine.FailedRelease{Serial: 4, Cause: "the start was given up on"}, mark)
	mustDo(t, err)
	if !recorded {
		t.Fatal("RecordFailedRelease() = false; want the release recorded, since nothing lifted it since the mark was read")
	}
	waitUntil(t, "the lift of the record of the served release", filepath.Dir(m.dirs.RecordPath()), lifted)
}

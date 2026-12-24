// peerservice_integration_linux_test.go runs two peer services of a production lym over loopback addresses.
// It checks which releases the link between them installs.

package farmlive_test

import (
	"bytes"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/buildinfo"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/netkit"
)

// peerRecheck is the recheck the services run under, above the second two link frames of one side are apart.
const peerRecheck = 2 * time.Second

// pushLine is the line a service logs when a peer's release push reaches it.
const pushLine = "peerservice: receiving a release push"

// roundLine is the debug line a service logs each time it weighs pushing its release over a link.
// It weighs that as the link opens and at each recheck.
const roundLine = "peerservice: weighing a push of this machine's release"

// lockedBuffer collects a process's standard error while the test reads it.
type lockedBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
	// wrote holds one pending signal of a write since the last wake.
	wrote chan struct{}
}

// newLockedBuffer returns an empty lockedBuffer.
func newLockedBuffer() *lockedBuffer {
	return &lockedBuffer{wrote: make(chan struct{}, 1)}
}

// Write implements io.Writer.
func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	select {
	case b.wrote <- struct{}{}:
	default:
	}
	return b.buffer.Write(p)
}

// String implements fmt.Stringer.
func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

// waitFor returns once holds reports true of the text collected so far.
// It fails the test past the session deadline.
func (b *lockedBuffer) waitFor(t *testing.T, what string, holds func(string) bool) {
	t.Helper()
	deadline := time.After(sessionDeadline)
	for !holds(b.String()) {
		select {
		case <-b.wrote:
		case <-deadline:
			t.Fatalf("%s did not happen", what)
		}
	}
}

// peerMachine is one machine that runs a peer service: its own home, state and installed lym.
type peerMachine struct {
	name, home, address string
	release             lymrelease.Machine
	dirs                peerengine.Dirs
	log                 *lockedBuffer
	process             *exec.Cmd
}

// newPeerMachine installs a copy of the lym at bin for the machine name, which meets its peer at host.
func newPeerMachine(t *testing.T, name, host, port, bin string) *peerMachine {
	t.Helper()
	home := t.TempDir()
	state := filepath.Join(home, "state", "lym")
	dirs := peerengine.UserDirs(state)
	config := filepath.Join(home, ".config", "lym")
	mustDo(t, os.MkdirAll(config, 0o700))
	named, err := json.Marshal(map[string]any{"name": name, "names": []string{name}})
	mustDo(t, err)
	mustDo(t, os.WriteFile(filepath.Join(config, "machine.json"), named, 0o600))
	mustDo(t, os.MkdirAll(dirs.Release.Credential, 0o700))
	release := netkit.Machine(t, lymbin.InstallFarm(t, bin))
	release.Dirs, release.Home = dirs.Release, home
	return &peerMachine{
		name: name, home: home, address: net.JoinHostPort(host, port), release: release, dirs: dirs, log: newLockedBuffer(),
	}
}

// link joins both machines, to send and to run tier runs for each other, and links each record with the other.
// It links them ahead of their services.
// A service on a loopback address has no tailnet status to learn a peer from.
func link(t *testing.T, one, other *peerMachine) {
	t.Helper()
	send := true
	for _, machine := range []*peerMachine{one, other} {
		_, err := peerengine.Join(machine.dirs, peerengine.JoinRequest{Send: &send, FarmFor: &peerengine.FarmFor{All: true}})
		mustDo(t, err)
	}
	for _, pair := range [][2]*peerMachine{{one, other}, {other, one}} {
		from, on := pair[0], pair[1]
		word, err := peerengine.BuildOffer(from.dirs, peerengine.OfferRequest{
			Machine: from.name, Peer: on.name, Mode: peerengine.ModeNone, Send: true, Farms: true,
		})
		mustDo(t, err)
		farmkit.LinkPeer(t, on.dirs, false, word)
	}
}

// start runs the machine's peer service, which dials peer, until stop or the test's end.
func (m *peerMachine) start(t *testing.T, peer *peerMachine) {
	t.Helper()
	cmd := exec.Command(m.release.Lym, "farm", "peer-service",
		"-test-listen", m.address, "-test-peer", peer.address, "-test-recheck", peerRecheck.String())
	cmd.Env = append(os.Environ(),
		"HOME="+m.home, "XDG_CONFIG_HOME="+filepath.Join(m.home, ".config"),
		"XDG_STATE_HOME="+filepath.Join(m.home, "state"), "LYM_STATE_HOME="+filepath.Join(m.home, "state"),
		"LYM_LOG_LEVEL=debug")
	cmd.Stderr = m.log
	mustDo(t, cmd.Start())
	m.process = cmd
	t.Cleanup(func() {
		m.stop()
		if t.Failed() {
			t.Logf("standard error of %s:\n%s", m.name, m.log.String())
		}
	})
}

// stop ends the machine's peer service and waits for it.
func (m *peerMachine) stop() {
	if m.process.ProcessState != nil {
		return
	}
	_ = m.process.Process.Kill()
	_ = m.process.Wait()
}

// linked reports whether the machine records an open link to peer.
func (m *peerMachine) linked(t *testing.T, peer *peerMachine) bool {
	t.Helper()
	meetings, err := peerservice.ReadMeetings(m.dirs)
	mustDo(t, err)
	for _, meeting := range meetings {
		if meeting.Machine == peer.name {
			return meeting.Linked
		}
	}
	return false
}

// meetingsDir returns the directory of the machine's record of the peers it met, which a link's opening and end write.
func (m *peerMachine) meetingsDir() string {
	return filepath.Join(m.dirs.State, netdirs.PeersDirName)
}

// pushes returns how many release pushes have reached the machine.
func (m *peerMachine) pushes() int {
	return strings.Count(m.log.String(), pushLine)
}

// hashOf returns the SHA-256 of the file at path.
func hashOf(t *testing.T, path string) string {
	t.Helper()
	sum, err := lymrelease.FileSHA256(path)
	mustDo(t, err)
	return sum
}

// wantUntouched fails the test unless the machine's lym has hash and it holds no release.
func (m *peerMachine) wantUntouched(t *testing.T, hash string) {
	t.Helper()
	if got := hashOf(t, m.release.Lym); got != hash {
		t.Errorf("%s's lym hashes to %s; want it kept at %s", m.name, got, hash)
	}
	if serial, found, err := lymrelease.ReleaseSerial(m.dirs.Release.ReleaseDir()); err != nil || found {
		t.Errorf("%s's release = %d, %v, %v; want none", m.name, serial, found, err)
	}
}

// stayLinked returns once three more rounds in which the machine could push to its peer are decided and sent.
func (m *peerMachine) stayLinked(t *testing.T) {
	t.Helper()
	from := strings.Count(m.log.String(), roundLine)
	// An open link records nothing else a test can wait on.
	// A link's rounds run one after another, so the fourth round's line follows the third round's send.
	m.log.waitFor(t, "four more link rounds of "+m.name, func(log string) bool {
		return strings.Count(log, roundLine) >= from+4
	})
}

func TestAPeerServiceInstallsOnlyAVerifiedNewerProbedReleaseAndPushesTheOneItHolds(t *testing.T) {
	tiergate.Require(t, 5)
	t.Parallel()
	bin := lymbin.BuildWithLDFlags(t, "-X github.com/Knatte18/loomyard/internal/buildinfo.Channel="+buildinfo.ChannelProduction)
	commit := netkit.ProbedCommit(t, bin)
	signer := netkit.Signer(1)
	ref, pluginTar := netkit.Plugin(t, "the plugin of the release")

	// pair returns a sender that signs releases and runs a lym of its own build, and a receiver that pins a key.
	pair := func(t *testing.T, loopback string, trusted byte) (sender, receiver *peerMachine) {
		t.Helper()
		newer, _ := buildOf(t, bin, "newer")
		port := strconv.Itoa(freeLoopbackPort(t))
		sender = newPeerMachine(t, "sender", loopback+"2", port, newer)
		receiver = newPeerMachine(t, "receiver", loopback+"3", port, bin)
		netkit.OwnKey(t, sender.release, signer)
		link(t, sender, receiver)
		netkit.Pin(t, receiver.release, netkit.Signer(trusted))
		return sender, receiver
	}
	hold := func(t *testing.T, sender *peerMachine, serial uint64, commit string) {
		t.Helper()
		netkit.Hold(t, sender.release, netkit.Release(t, signer, serial, commit, sender.release.Lym, ref, pluginTar), pluginTar)
	}
	awaitInstalled := func(t *testing.T, sender, receiver *peerMachine, serial uint64) {
		t.Helper()
		want := hashOf(t, sender.release.Lym)
		running := filepath.Join("/proc", strconv.Itoa(receiver.process.Process.Pid), "exe")
		// The restarted process records its new link after it starts, so the meetings record changes once it runs.
		waitUntil(t, "the receiver's process running the release's lym", receiver.meetingsDir(), func() bool {
			sum, err := lymrelease.FileSHA256(running)
			return err == nil && sum == want
		})
		if got := hashOf(t, receiver.release.Lym); got != want {
			t.Errorf("the receiver's lym hashes to %s; want the release's %s", got, want)
		}
		if got := storedSerial(t, receiver.dirs.Release.ReleaseDir(), signer); got != serial {
			t.Errorf("the receiver's release serial = %d; want %d", got, serial)
		}
	}

	t.Run("AReleaseWhoseLymFailsItsProbeIsRefusedAndNotPushedAgain", func(t *testing.T) {
		t.Parallel()
		sender, receiver := pair(t, "127.0.1.", 1)
		kept := hashOf(t, receiver.release.Lym)
		hold(t, sender, 5, "another")
		receiver.start(t, sender)
		sender.start(t, receiver)

		waitUntil(t, "the receiver's refusal of the release", receiver.dirs.Release.PinDir(), func() bool {
			refusal, refused, err := lymrelease.ReadRefused(receiver.dirs.Release)
			return err == nil && refused && refusal.Serial == 5
		})
		receiver.wantUntouched(t, kept)
		sender.stop()
		waitUntil(t, "the end of the link", receiver.meetingsDir(), func() bool { return !receiver.linked(t, sender) })
		sender.start(t, receiver)
		waitUntil(t, "a later link", receiver.meetingsDir(), func() bool { return receiver.linked(t, sender) })
		sender.stayLinked(t)

		if got := receiver.pushes(); got != 1 {
			t.Errorf("release pushes to the receiver = %d; want the refused one alone", got)
		}
		receiver.wantUntouched(t, kept)
	})

	t.Run("AVerifiedNewerReleaseIsInstalledAndRunsInTheSameProcess", func(t *testing.T) {
		t.Parallel()
		sender, receiver := pair(t, "127.0.2.", 1)
		hold(t, sender, 6, commit)
		receiver.start(t, sender)
		sender.start(t, receiver)

		awaitInstalled(t, sender, receiver, 6)
		waitUntil(t, "the link of the restarted receiver", receiver.meetingsDir(), func() bool { return receiver.linked(t, sender) })
		receiver.stayLinked(t)
		if got := sender.pushes(); got != 0 {
			t.Errorf("release pushes back to the sender = %d; want none", got)
		}
	})

	t.Run("AReleaseStoredAfterTheLinkOpenedIsPushed", func(t *testing.T) {
		t.Parallel()
		sender, receiver := pair(t, "127.0.3.", 1)
		receiver.start(t, sender)
		sender.start(t, receiver)
		waitUntil(t, "the link", receiver.meetingsDir(), func() bool { return receiver.linked(t, sender) && sender.linked(t, receiver) })

		hold(t, sender, 7, commit)

		awaitInstalled(t, sender, receiver, 7)
	})

	t.Run("AReceiverThatTrustsAnotherKeyIsSentNoRelease", func(t *testing.T) {
		t.Parallel()
		sender, receiver := pair(t, "127.0.4.", 3)
		kept := hashOf(t, receiver.release.Lym)
		hold(t, sender, 8, commit)
		receiver.start(t, sender)
		sender.start(t, receiver)
		waitUntil(t, "the link", receiver.meetingsDir(), func() bool { return receiver.linked(t, sender) })

		sender.stayLinked(t)

		if got := receiver.pushes(); got != 0 {
			t.Errorf("release pushes to the receiver = %d; want none", got)
		}
		receiver.wantUntouched(t, kept)
	})
}

// freeLoopbackPort returns a port that no socket of any loopback address holds as the test starts.
func freeLoopbackPort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	mustDo(t, err)
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

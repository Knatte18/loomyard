// ownuser_integration_linux_test.go installs releases through an own-user server.
// One release is carried from the server's machine to a machine it serves, and a caller pushes others to it.
// The server runs in the test's process over temporary directories, and the listener is a real one.

package farmlive_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/toolfloor"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/netkit"
)

// serverOptions returns the options of a server of installDir that runs in this process, before it has a mode.
func serverOptions(t *testing.T, installDir, buildID, runnerBinary string) farmserve.Options {
	t.Helper()
	return farmserve.Options{
		// The status directory holds the server's socket, whose path the system bounds.
		InstallDir: installDir, ToolchainParent: t.TempDir(), StatusDir: farmkit.ShortDir(t),
		ToolLines: func() (string, string) { return "", "" }, StandIns: true,
		BuildID: buildID, RunnerBinary: runnerBinary, Machine: "osl46",
		Timing: farmwire.DefaultTiming(),
	}
}

// ownUserOptions returns opts as the server of the operator's own user, whose machine is machine.
// Its policy is a peer record that joins the machine to run tier runs for the kit's peer.
func ownUserOptions(t *testing.T, opts farmserve.Options, machine lymrelease.Machine) farmserve.Options {
	t.Helper()
	state := t.TempDir()
	farmkit.WriteSenderRecord(t, state, peerengine.Peer{
		Name: farmkit.Peer, Mode: peerengine.ModeNone, Hubs: []peerengine.AcceptedHub{{Origin: farmkit.Origin}},
	})
	opts.PolicyFile = peerengine.Dirs{State: state}.RecordPath()
	opts.OwnUser = &farmserve.OwnUser{Release: machine}
	opts.Floors = farmserve.ToolFloors{Git: toolfloor.GitFloor, Tmux: toolfloor.TmuxFloor}
	opts.TempDir = lymtemp.Dir
	return opts
}

// startServer runs a server of opts until the test ends, and returns the error it ends with.
func startServer(t *testing.T, opts farmserve.Options) <-chan error {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		ended <- farmserve.Run(ctx, opts)
	}()
	t.Cleanup(func() {
		cancel()
		<-finished
	})
	return ended
}

// listenFor runs a listener that holds machine's release and connects the server of opts to it.
// It returns the listener's options and its stop.
func listenFor(t *testing.T, opts farmserve.Options, machine lymrelease.Machine) (farmlisten.Options, func()) {
	t.Helper()
	listener, stop := farmkit.Listen(t, farmkit.ShortPaths(t), holding(machine))
	farmkit.Carry(t, listener.Paths.Farms, lymbin.FarmServerAt(opts.StatusDir), farmkit.Pairing(farmkit.Token))
	return listener, stop
}

// awaitRestart fails the test unless the server whose end ended reports ends to restart as the lym it installed.
func awaitRestart(t *testing.T, ended <-chan error) {
	t.Helper()
	if err := farmkit.OutcomeOf(t, ended); !errors.Is(err, farmserve.ErrRestart) {
		t.Fatalf("Run() = %v once its machine installed a release; want ErrRestart", err)
	}
}

// TestAReleaseOfTheServersMachineInstallsOnTheMachineItServes deploys on the serving machine while its server runs.
// The release then travels from the server to the sender, the way that no push of the sender's covers.
func TestAReleaseOfTheServersMachineInstallsOnTheMachineItServes(t *testing.T) {
	tiergate.Require(t, 5)
	t.Parallel()
	bin := lymbin.Build(t)
	signer := netkit.Signer(1)
	earlier, earlierBuild := buildOf(t, bin, "earlier")
	deployed, deployedBuild := buildOf(t, bin, "deployed")
	older, _ := buildOf(t, bin, "older")

	serving := netkit.Machine(t, earlier)
	netkit.OwnKey(t, serving, signer)
	mustDo(t, os.MkdirAll(serving.Dirs.ReleaseDir(), 0o700))
	receiver := netkit.Machine(t, older)
	netkit.Pin(t, receiver, signer)

	opts := serverOptions(t, farmkit.ShortDir(t), earlierBuild, serving.Lym)
	listener, _ := listenFor(t, opts, receiver)

	first := startServer(t, ownUserOptions(t, opts, serving))
	farmkit.WaitState(t, listener.Paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })
	ref, pluginTar := netkit.Plugin(t, "the plugin of the release")
	release := netkit.Release(t, signer, 10, netkit.ProbedCommit(t, bin), deployed, ref, pluginTar)
	mustDo(t, os.Rename(deployed, serving.Lym))
	netkit.Hold(t, serving, release, pluginTar)

	awaitRestart(t, first)
	opts.BuildID = buildIDOf(t, serving.Lym)
	startServer(t, ownUserOptions(t, opts, serving))

	waitUntil(t, "the install of the release on the machine served", filepath.Dir(receiver.Lym), func() bool {
		return buildIDOf(t, receiver.Lym) == deployedBuild
	})
	if got := storedSerial(t, receiver.Dirs.ReleaseDir(), signer); got != 10 {
		t.Errorf("the receiver's release serial = %d; want 10", got)
	}
}

func TestOwnUserFarmInstallsAReleaseAsItsMachineDoes(t *testing.T) {
	tiergate.Require(t, 5)
	t.Parallel()
	bin := lymbin.Build(t)
	build := buildIDOf(t, bin)
	signer := netkit.Signer(1)
	tests := []struct {
		name, commit string
		// held says the machine holds the release's lym before the release arrives, and records no release.
		held bool
		// wantRefusal is part of the refusal, empty for an installed release.
		wantRefusal string
	}{
		{"AReleaseWhoseLymPassesItsProbe", netkit.ProbedCommit(t, bin), false, ""},
		{"AReleaseWhoseLymTheMachineHoldsAlready", netkit.ProbedCommit(t, bin), true, ""},
		{"AReleaseWhoseLymNamesAnotherCommit", "another", false, `the release names "another"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			installed := filepath.Join(t.TempDir(), "lym")
			if tt.held {
				lymbin.CopyExecutable(t, bin, installed)
			} else {
				mustDo(t, os.WriteFile(installed, []byte("earlier lym"), 0o755))
			}
			receiver := netkit.Machine(t, installed)
			netkit.Pin(t, receiver, signer)
			sender := netkit.Machine(t, bin)
			netkit.OwnKey(t, sender, signer)
			ref, pluginTar := netkit.Plugin(t, "plugin")
			netkit.Hold(t, sender, netkit.Release(t, signer, 30, tt.commit, bin, ref, pluginTar), pluginTar)

			// The server's build is another than the release's, since a push of its own build is stored without an install.
			opts := serverOptions(t, farmkit.ShortDir(t), strings.Repeat("e", 64), installed)
			listener, stop := listenFor(t, opts, sender)

			ended := startServer(t, ownUserOptions(t, opts, receiver))

			if tt.wantRefusal == "" {
				awaitRestart(t, ended)
				if got := buildIDOf(t, installed); got != build {
					t.Errorf("the machine's lym build = %s; want the release's %s", got, build)
				}
				if got := storedSerial(t, receiver.Dirs.ReleaseDir(), signer); got != 30 {
					t.Errorf("the machine's release serial = %d; want 30", got)
				}
				return
			}
			farmkit.WaitState(t, listener.Paths, func(s farmlisten.State) bool {
				return len(s.Farms) == 1 && strings.Contains(s.DownReason(true), tt.wantRefusal)
			})
			if content, err := os.ReadFile(installed); err != nil || string(content) != "earlier lym" {
				t.Errorf("the installed lym after a refusal holds %d bytes, %v; want the earlier one kept", len(content), err)
			}
			select {
			case err := <-ended:
				t.Errorf("Run() = %v after a refusal; want the server serving on", err)
			default:
			}
			record, _ := checkRefused(t, listener, stop, 30)
			if serials := record.Farms[0].ReleaseSerials; !slices.Equal(serials, []uint64{30}) {
				t.Errorf("release serials of the farm's Hello = %v; want the refused 30, so its caller pushes it no more", serials)
			}
		})
	}
}

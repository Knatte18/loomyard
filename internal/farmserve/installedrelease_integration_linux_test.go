// installedrelease_integration_linux_test.go carries a release from an own-user server's machine to a machine it serves.
// The server runs in the test's process over temporary directories, and the receiver is a real listener.

package farmserve

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/peerengine"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/releasekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestAReleaseOfTheServersMachineInstallsOnTheMachineItServes deploys on the serving machine while its server runs.
// The release then travels from the server to the sender, the way that no push of the sender's covers.
func TestAReleaseOfTheServersMachineInstallsOnTheMachineItServes(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	bin := lymbin.Build(t)
	signer := releasekit.Signer(1)
	earlier, _ := buildOf(t, bin, "earlier")
	deployed, deployedBuild := buildOf(t, bin, "deployed")
	older, _ := buildOf(t, bin, "older")

	serving := releasekit.Machine(t, earlier)
	releasekit.OwnKey(t, serving, signer)
	mustDo(t, os.MkdirAll(serving.Dirs.ReleaseDir(), 0o700))
	receiver := releasekit.Machine(t, older)
	releasekit.Pin(t, receiver, signer)
	listener, _ := farmkit.StartOnFreePort(t, farmkit.ShortPaths(t), holding(receiver))

	installDir := farmkit.ShortDir(t)
	pairing, err := farmwire.DecodePairing(bytes.NewReader(farmkit.Pairing(t, farmkit.Token, installDir, listener.Addr)))
	mustDo(t, err)
	mustDo(t, storePairing(installDir, pairing))
	policy := farmkit.PolicyFile(t, peerengine.Policy{Peers: []peerengine.PolicyPeer{{
		Name: farmkit.Peer, Hubs: []peerengine.AcceptedHub{{Origin: farmkit.Origin}}, Slots: 1,
	}}})
	// serve starts the server as the machine's installed lym, as `lym machine start` and a restart do.
	serve := func() <-chan error {
		ctx, cancel := context.WithCancel(context.Background())
		ended := make(chan error, 1)
		finished := make(chan struct{})
		opts := Options{
			InstallDir: installDir, ToolchainParent: t.TempDir(), StatusDir: t.TempDir(), PolicyFile: policy,
			ToolLines: func() (string, string) { return "", "" }, AnyLoopback: true, StandIns: true,
			BuildID: buildIDOf(t, serving.Lym), RunnerBinary: serving.Lym, Machine: "osl46", Slots: 1,
			Timing: farmwire.DefaultTiming(), Backoff: DefaultBackoff(), OwnUser: &OwnUser{Release: serving},
		}
		go func() {
			defer close(finished)
			ended <- Run(ctx, opts)
		}()
		t.Cleanup(func() {
			cancel()
			<-finished
		})
		return ended
	}

	first := serve()
	farmkit.WaitState(t, listener.Paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })
	ref, pluginTar := releasekit.Plugin(t, "the plugin of the release")
	release := releasekit.Release(t, signer, 10, releasekit.ProbedCommit(t, bin), deployed, ref, pluginTar)
	mustDo(t, os.Rename(deployed, serving.Lym))
	releasekit.Hold(t, serving, release, pluginTar)

	select {
	case err := <-first:
		if !errors.Is(err, ErrRestart) {
			t.Fatalf("Run() = %v once its machine installed a release; want ErrRestart", err)
		}
	case <-time.After(time.Minute):
		t.Fatal("the server never took the release its machine installed")
	}
	serve()

	waitUntil(t, "the install of the release on the machine served", func() bool {
		return buildIDOf(t, receiver.Lym) == deployedBuild
	})
	if got := storedSerial(t, receiver.Dirs.ReleaseDir()); got != 10 {
		t.Errorf("the receiver's release serial = %d; want 10", got)
	}
}

// release_integration_test.go has two peer services meet over loopback sockets, of which one holds a release to push.
// It checks that a machine whose install of a pushed release broke off is sent that release again.

package peerservice_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// releaseMachines returns alpha as a machine that holds a release it signed, and beta as one that installs its releases.
// The release has the given serial.
func releaseMachines(t *testing.T, alpha, beta peerengine.Dirs, serial uint64) (sender, receiver lymrelease.Machine) {
	t.Helper()
	const commit = "c0ffee"
	lymHolding := func(content string) string {
		path := filepath.Join(t.TempDir(), "lym")
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	signer := netkit.Signer(trustedSeed)

	sender = netkit.Machine(t, lymHolding("the new lym"))
	sender.Dirs = alpha.Release
	ref, pluginTar := netkit.Plugin(t, "the plugin of the release")
	netkit.Hold(t, sender, netkit.Release(t, signer, serial, commit, sender.Lym, ref, pluginTar), pluginTar)

	receiver = netkit.Machine(t, lymHolding("the old lym"))
	receiver.Dirs = beta.Release
	receiver.Probe = func(context.Context, string) (string, error) { return commit, nil }
	// A machine that trusts its own key installs no release, so beta gets a key of its own beside the pin.
	netkit.OwnKey(t, receiver, netkit.Signer(trustedSeed+1))
	netkit.Pin(t, receiver, signer)
	return sender, receiver
}

func TestAReleaseWhoseInstallBrokeOffIsSentAgain(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	const serial = 7
	alpha, beta := machine(t, "alpha"), machine(t, "beta")
	setup := pairSetup{}
	setup.alphaRelease, setup.betaRelease = releaseMachines(t, alpha, beta, serial)
	// A directory in the plugin tar's place fails the store after the manifest is written.
	obstacle := filepath.Join(beta.Release.ReleaseDir(), netdirs.ReleasePluginTarFileName)
	if err := os.MkdirAll(filepath.Join(obstacle, "full"), 0o700); err != nil {
		t.Fatal(err)
	}

	broken := startPairWith(t, alpha, beta, setup)
	linkThrough(t, broken)
	waitFor(t, "beta stores the manifest", func() bool {
		stored, _, err := lymrelease.ReleaseSerial(beta.Release.ReleaseDir())
		return err == nil && stored == serial
	})
	broken.stopAlpha()
	broken.stopBeta()
	if err := os.RemoveAll(obstacle); err != nil {
		t.Fatal(err)
	}

	want, err := lymrelease.FileSHA256(setup.alphaRelease.Lym)
	if err != nil {
		t.Fatal(err)
	}
	again := startPairWith(t, alpha, beta, setup)
	// Beta's service ends once it installed the release, so the link may close before a test sees it open.
	fireUntil(t, "beta installs the release sent again", func() { again.fire(t) }, func() bool {
		got, err := lymrelease.FileSHA256(setup.betaRelease.Lym)
		return err == nil && got == want
	})
}

// deploy_test.go covers the fetch of the release a farm runs, which a listener that deploys over SSH keeps.
// The farm end is in the test, and the releases are those of netkit.

package farmlisten_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestAListenerThatKeepsNoReleaseFetchesTheOneTheFarmRuns(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	signer := netkit.Signer(1)
	ref, tar := netkit.Plugin(t, "the plugin of the release")
	hello := farmwire.Hello{
		BuildID: strings.Repeat("0", 64), Protocol: farmwire.ProtocolVersion, Slots: 1, Machine: "septim",
		Releases: true, ReleaseRunning: 3,
	}
	// writeLym writes content as a lym binary and returns its path.
	writeLym := func(t *testing.T, content string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "lym")
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}

	tests := []struct {
		name string
		// signs says the farm sends the offer of its running release ahead of the parts, as a farm of this build does.
		signs bool
	}{
		{"AFarmThatSendsItsSignedReleaseHasItKept", true},
		{"AFarmThatSendsThePartsAloneIsPushedTheReleaseOverTheLink", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			callerLym := writeLym(t, "the caller's lym")
			machine := netkit.Machine(t, callerLym)
			netkit.Pin(t, machine, signer)
			netkit.Hold(t, machine, netkit.Release(t, signer, 5, "c0ffee", callerLym, ref, tar), tar)
			const farmLym = "the farm's lym"
			running := netkit.Release(t, signer, 3, "c0ffee", writeLym(t, farmLym), ref, tar)
			deployDir := t.TempDir()
			opts, _ := listen(t, farmkit.ShortPaths(t), func(opts *farmlisten.Options) {
				opts.FarmBinary, opts.Release, opts.Machine = callerLym, &machine, "the-hub-machine"
				opts.Deploys = []farmlisten.Deploy{{Dir: deployDir}}
			})

			conn := greetAs(t, opts.Paths.Farms, hello)

			receiveMessage[farmwire.ReleaseHeld](t, conn, farmwire.FrameReleaseHeld)
			if fetch := receiveMessage[farmwire.ReleaseFetch](t, conn, farmwire.FrameReleaseFetch); fetch.Serial != 3 {
				t.Fatalf("the listener asked for release %d; want the farm's running 3", fetch.Serial)
			}
			frames := []farmwire.Frame{
				frameOf(farmwire.FrameReleaseChunk, 0, farmwire.ReleaseChunk{Part: farmwire.ReleasePartPlugin, Data: tar, Last: true}),
				frameOf(farmwire.FrameReleaseChunk, 0, farmwire.ReleaseChunk{Part: farmwire.ReleasePartLym, Data: []byte(farmLym), Last: true}),
			}
			if tt.signs {
				offer := farmwire.ReleaseOffer{Manifest: running.Manifest, Signature: running.Signature}
				frames = append([]farmwire.Frame{frameOf(farmwire.FrameReleaseOffer, 0, offer)}, frames...)
			}
			for _, frame := range frames {
				// A send after the listener closed the connection fails, which the listener's close explains.
				_ = conn.Send(frame)
			}
			for {
				if _, err := farmkit.Receive(t, conn); err != nil {
					break
				}
			}
			waitState(t, opts.Paths, func(s farmlisten.State) bool { return len(s.Farms) == 0 })

			kept := filepath.Join(deployDir, netdirs.DeployKeptDirName)
			if tt.signs {
				serial, found, err := lymrelease.ReleaseSerial(kept)
				if err != nil || !found || serial != 3 {
					t.Errorf("kept release serial = %d, %v, %v; want 3", serial, found, err)
				}
				if got, err := os.ReadFile(filepath.Join(kept, netdirs.DeployLymName)); err != nil || string(got) != farmLym {
					t.Errorf("kept lym = %q, %v; want %q", got, err, farmLym)
				}
				return
			}
			conn = greetAs(t, opts.Paths.Farms, hello)
			_, plugin, lym := receivePush(t, conn, nil)
			if !bytes.Equal(plugin, tar) || string(lym) != "the caller's lym" {
				t.Errorf("push = %d plugin and %d lym bytes; want the caller's release over the link", len(plugin), len(lym))
			}
		})
	}
}

// releaseprobe_integration_linux_test.go covers the install of an offered release over the real probe of its lym.
// The farm end is in the test.

package farmlive_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/netkit"
)

// send sends frame over conn.
func send(t *testing.T, conn *farmwire.Conn, frame farmwire.Frame) {
	t.Helper()
	if err := conn.Send(frame); err != nil {
		t.Fatal(err)
	}
}

// releaseDownNaming returns a condition that reports whether the held farm's release down cause names cause.
func releaseDownNaming(cause string) func(farmlisten.State) bool {
	return func(s farmlisten.State) bool {
		return len(s.Farms) == 1 && strings.Contains(s.Farms[0].ReleaseDown, cause)
	}
}

// sendParts sends conn every part in chunks, each part's last one marked.
func sendParts(t *testing.T, conn *farmwire.Conn, parts map[string][]byte) {
	t.Helper()
	for part, content := range parts {
		for offset := 0; ; {
			end := min(offset+farmwire.MaxChunkBytes, len(content))
			last := end == len(content)
			send(t, conn, farmkit.FrameOf(farmwire.FrameReleaseChunk, 0, farmwire.ReleaseChunk{
				Part: part, Offset: int64(offset), Data: content[offset:end], Last: last,
			}))
			if last {
				break
			}
			offset = end
		}
	}
}

// receiver is a machine holding an old lym that pins the key of signer and probes a new lym by running it.
type receiver struct {
	machine lymrelease.Machine
	signer  ed25519.PrivateKey
}

// probedReceiver returns a receiver whose machine holds an old lym and pins the key of its signer.
func probedReceiver(t *testing.T) receiver {
	t.Helper()
	lym := filepath.Join(t.TempDir(), "lym")
	if err := os.WriteFile(lym, []byte("old lym"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := receiver{machine: netkit.Machine(t, lym), signer: netkit.Signer(2)}
	netkit.Pin(t, r.machine, r.signer)
	return r
}

func TestAProbedReleaseIsInstalled(t *testing.T) {
	tiergate.Require(t, 5)
	t.Parallel()

	t.Run("AVerifiedOfferIsFetchedAndInstalled", func(t *testing.T) {
		t.Parallel()
		receiving := probedReceiver(t)
		listener := farmkit.ListenForReleases(t, receiving.machine)
		built := lymbin.Build(t)
		lym, err := os.ReadFile(built)
		if err != nil {
			t.Fatal(err)
		}
		manifest, parts := farmkit.ReleaseOf(t, 7, netkit.ProbedCommit(t, built), lym)

		conn, fetches := listener.Connect(t, farmwire.Hello{})
		send(t, conn, farmkit.OfferOf(t, receiving.signer, manifest))
		farmkit.OutcomeOf(t, fetches)
		sendParts(t, conn, parts)

		// The new lym is renamed in last, so the release is installed once it is.
		waitUntil(t, "the install of the release's lym", filepath.Dir(receiving.machine.Lym), func() bool {
			sum, err := lymrelease.FileSHA256(receiving.machine.Lym)
			mustDo(t, err)
			return sum == manifest.LymSHA256
		})
	})

	t.Run("AFailedProbeRefusesTheReleaseForThisAndLaterConnections", func(t *testing.T) {
		t.Parallel()
		receiving := probedReceiver(t)
		events := make(chan string, 1)
		listener := farmkit.ListenForReleases(t, receiving.machine, func(opts *farmlisten.Options) {
			opts.RecordEvent = func(what string) { events <- what }
		})
		manifest, parts := farmkit.ReleaseOf(t, 7, "c0ffee", []byte("no executable"))

		conn, fetches := listener.Connect(t, farmwire.Hello{})
		send(t, conn, farmkit.OfferOf(t, receiving.signer, manifest))
		farmkit.OutcomeOf(t, fetches)
		sendParts(t, conn, parts)

		if event := farmkit.OutcomeOf(t, events); !strings.Contains(event, "release 7 refused") {
			t.Errorf("RecordEvent(%q); want it to name the refused release 7", event)
		}
		record := farmkit.WaitState(t, listener.Paths, releaseDownNaming("newer signed deploy"))
		if reason := record.DownReason(true); !strings.Contains(reason, "newer signed deploy") {
			t.Errorf("DownReason() = %q; want it to name a newer signed deploy", reason)
		}
		asked := farmkit.OutcomeOf(t, farmkit.AskLease(context.Background(), listener.Paths.Socket))
		if reason := farmkit.RefusalReason(asked.Err); !strings.Contains(reason, "newer signed deploy") {
			t.Errorf("RequestFarmLease() error = %v; want a farm refusal naming a newer signed deploy", asked.Err)
		}
		if refusal, found, err := lymrelease.ReadRefused(receiving.machine.Dirs); err != nil || !found || refusal.Serial != 7 {
			t.Errorf("ReadRefused() = %+v, %v, %v; want serial 7", refusal, found, err)
		}
		if got, err := os.ReadFile(receiving.machine.Lym); err != nil || string(got) != "old lym" {
			t.Errorf("the installed lym holds %q, %v; want the old one kept", got, err)
		}

		listener.Disconnect(t, conn)
		listener.Connect(t, farmwire.Hello{ReleaseRunning: 7})

		farmkit.WaitState(t, listener.Paths, releaseDownNaming("newer signed deploy"))
	})

	t.Run("TheFarmLoginInstallsNoReleaseTheTrustedKeyDidNotSign", func(t *testing.T) {
		t.Parallel()
		trusted := netkit.Signer(2)
		installDir := t.TempDir()
		installed := filepath.Join(installDir, lymdirs.FarmServerName)
		mustDo(t, os.WriteFile(installed, []byte("old lym"), 0o700))
		lym := filepath.Join(t.TempDir(), "lym")
		mustDo(t, os.WriteFile(lym, []byte("new lym"), 0o700))
		ref, pluginTar := netkit.Plugin(t, "the plugin of the release")
		pluginPath := filepath.Join(t.TempDir(), "plugin.tar")
		mustDo(t, os.WriteFile(pluginPath, pluginTar, 0o600))
		unsigned := netkit.Release(t, trusted, 7, "c0ffee", lym, ref, pluginTar)
		unsigned.Signature = nil
		login := peerengine.LoginScript(installDir, trusted.Public().(ed25519.PublicKey), lymrelease.ThisPlatform())

		for _, tt := range []struct {
			name   string
			signed lymrelease.Signed
		}{
			{"Unsigned", unsigned},
			{"SignedByAnotherKey", netkit.Release(t, netkit.Signer(3), 7, "c0ffee", lym, ref, pluginTar)},
		} {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				var payload, stderr bytes.Buffer
				mustDo(t, peerengine.WriteReleasePayload(&payload, tt.signed, pluginPath, lym))
				cmd := execkit.Command("sh", "-c", login, "login")
				cmd.Env = append(os.Environ(), peerengine.OriginalCommandEnv+"="+peerengine.ReleaseInstallWord)
				cmd.Stdin, cmd.Stderr = &payload, &stderr

				if err := cmd.Run(); err == nil || !strings.Contains(stderr.String(), "not signed by the release key this farm machine trusts") {
					t.Errorf("the login's install = %v, stderr %q; want it refused as not signed by the trusted key", err, stderr.String())
				}
				if got, err := os.ReadFile(installed); err != nil || string(got) != "old lym" {
					t.Errorf("the installed lym holds %q, %v; want the old one kept", got, err)
				}
			})
		}
	})
}

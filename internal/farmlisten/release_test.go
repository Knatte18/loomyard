// release_test.go covers what the listener records of a farm's releases and the offers that never reach a probe.
// The farm end is in the test, and the release records are lymrelease's own, in temporary directories.

package farmlisten_test

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/lymrelease"
)

// receiver is a machine holding an old lym that pins the key of signer.
type receiver struct {
	machine lymrelease.Machine
	signer  ed25519.PrivateKey
}

func newReceiver(t *testing.T) receiver {
	t.Helper()
	state, bin, temp := t.TempDir(), t.TempDir(), t.TempDir()
	r := receiver{
		signer: ed25519.NewKeyFromSeed(bytes.Repeat([]byte{2}, ed25519.SeedSize)),
		machine: lymrelease.Machine{
			Dirs:       lymrelease.Dirs{State: state, Credential: filepath.Join(state, lymdirs.CredentialDirName)},
			Lym:        filepath.Join(bin, "lym"),
			Home:       t.TempDir(),
			Production: true,
			TempDir:    func() (string, error) { return temp, nil },
		},
	}
	if err := os.WriteFile(r.machine.Lym, []byte("old lym"), 0o755); err != nil {
		t.Fatal(err)
	}
	pin := lymrelease.Pin{Machine: "signer", PublicKey: r.signer.Public().(ed25519.PublicKey)}
	if err := lymrelease.WritePin(r.machine.Dirs, pin); err != nil {
		t.Fatal(err)
	}
	return r
}

// releaseOf returns the parts of a release of serial holding lym, and its manifest naming commit.
// The plugin has no file.
func releaseOf(t *testing.T, serial uint64, commit string, lym []byte) (lymrelease.Manifest, map[string][]byte) {
	t.Helper()
	var plugin bytes.Buffer
	if err := tar.NewWriter(&plugin).Close(); err != nil {
		t.Fatal(err)
	}
	parts := map[string][]byte{
		farmwire.ReleasePartLym:    lym,
		farmwire.ReleasePartPlugin: plugin.Bytes(),
	}
	digest := func(part string) string {
		sum := sha256.Sum256(parts[part])
		return hex.EncodeToString(sum[:])
	}
	return lymrelease.Manifest{
		Commit: commit, Serial: serial, Platform: lymrelease.ThisPlatform(), PluginTreeHash: lymrelease.TreeHash(nil),
		LymSHA256: digest(farmwire.ReleasePartLym),
	}, parts
}

// offerOf returns the frame that offers manifest signed by signer.
func offerOf(t *testing.T, signer ed25519.PrivateKey, manifest lymrelease.Manifest) farmwire.Frame {
	t.Helper()
	signed, err := lymrelease.Sign(manifest, signer)
	if err != nil {
		t.Fatal(err)
	}
	return frameOf(farmwire.FrameReleaseOffer, 0, farmwire.ReleaseOffer{Manifest: signed.Manifest, Signature: signed.Signature})
}

// releaseListener is a listener that takes the releases offered to one machine.
type releaseListener struct {
	address string
	paths   farmlisten.Paths
}

func listenForReleases(t *testing.T, machine lymrelease.Machine, configure ...func(*farmlisten.Options)) releaseListener {
	t.Helper()
	paths := farmkit.ShortPaths(t)
	configure = append([]func(*farmlisten.Options){func(opts *farmlisten.Options) { opts.Release = &machine }}, configure...)
	opts, _ := startOnFreePort(t, paths, configure...)
	return releaseListener{opts.Addr, paths}
}

// connect greets the listener as a farm whose Hello is hello, and waits until the farm is held.
// It returns the connection and the serial of each release fetch the listener sends over it.
func (l releaseListener) connect(t *testing.T, hello farmwire.Hello) (*farmwire.Conn, <-chan uint64) {
	t.Helper()
	hello.Protocol, hello.Slots, hello.Machine = farmwire.ProtocolVersion, 1, "septim"
	conn := greetAs(t, l.address, hello)
	waitState(t, l.paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })
	fetches := make(chan uint64, 4)
	go func() {
		for {
			frame, err := conn.Receive()
			if err != nil {
				return
			}
			var fetch farmwire.ReleaseFetch
			if frame.Type == farmwire.FrameReleaseFetch && json.Unmarshal(frame.Body, &fetch) == nil {
				fetches <- fetch.Serial
			}
		}
	}()
	return conn, fetches
}

// disconnect closes conn and waits until the listener has dropped its farm.
func (l releaseListener) disconnect(t *testing.T, conn *farmwire.Conn) {
	t.Helper()
	conn.Close()
	waitState(t, l.paths, func(s farmlisten.State) bool { return len(s.Farms) == 0 })
}

func send(t *testing.T, conn *farmwire.Conn, frame farmwire.Frame) {
	t.Helper()
	if err := conn.Send(frame); err != nil {
		t.Fatal(err)
	}
}

// offerUntilFetched sends offer over conn until the listener asks for a release, and returns that release's serial.
// An offer whose fetch is abandoned is not taken again, so one send may draw no fetch.
func offerUntilFetched(t *testing.T, conn *farmwire.Conn, offer farmwire.Frame, fetches <-chan uint64) uint64 {
	t.Helper()
	deadline := time.After(time.Minute)
	for {
		send(t, conn, offer)
		select {
		case fetched := <-fetches:
			return fetched
		case <-time.After(10 * time.Millisecond):
		case <-deadline:
			t.Fatal("the offer drew no fetch")
		}
	}
}

// releaseDownNaming reports whether the held farm's release down cause names cause.
func releaseDownNaming(cause string) func(farmlisten.State) bool {
	return func(s farmlisten.State) bool {
		return len(s.Farms) == 1 && strings.Contains(s.Farms[0].ReleaseDown, cause)
	}
}

func TestAReleaseOfferShortOfTheProbeInstallsNothing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("TheHelloSerialsAndTheBinaryIdentityAreRecorded", func(t *testing.T) {
		t.Parallel()
		listener := listenForReleases(t, newReceiver(t).machine, func(opts *farmlisten.Options) { opts.BinarySHA256 = "abc123" })

		listener.connect(t, farmwire.Hello{ReleaseRunning: 3, ReleasePending: 4, ReleaseRefused: []uint64{5}})

		record := waitState(t, listener.paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })
		if record.BinarySHA256 != "abc123" || !slices.Equal(record.Farms[0].ReleaseSerials, []uint64{3, 4, 5}) ||
			record.Farms[0].ReleaseDown != "" {
			t.Errorf("state = %+v; want the binary identity, the serials 3, 4 and 5 and no release cause", record)
		}
	})

	t.Run("ADevBuildFetchesNothingAndTakesNoRun", func(t *testing.T) {
		t.Parallel()
		receiving := newReceiver(t)
		receiving.machine.Production = false
		listener := listenForReleases(t, receiving.machine)
		manifest, _ := releaseOf(t, 7, "c0ffee", []byte("new lym"))

		conn, fetches := listener.connect(t, farmwire.Hello{})
		waitState(t, listener.paths, releaseDownNaming("dev build"))
		send(t, conn, offerOf(t, receiving.signer, manifest))
		send(t, conn, frameOf(farmwire.FrameProvisionState, 0, farmwire.ProvisionState{Ready: true}))

		record := waitState(t, listener.paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 && s.Farms[0].Provisioned })
		if reason := record.DownReason(true); !strings.Contains(reason, "dev build") {
			t.Errorf("DownReason() = %q; want it to name the dev build", reason)
		}
		requireRefusal(t, outcomeOf(t, askLease(context.Background(), listener.paths.Socket)).err, "dev build")
		if len(fetches) != 0 {
			t.Errorf("the listener asked for release %d; want no fetch", <-fetches)
		}
	})

	t.Run("AnOfferOfAnotherKeyFetchesNothingAndMarksNothingDown", func(t *testing.T) {
		t.Parallel()
		receiving := newReceiver(t)
		listener := listenForReleases(t, receiving.machine)
		other := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{3}, ed25519.SeedSize))
		foreign, _ := releaseOf(t, 7, "c0ffee", []byte("new lym"))
		trusted, _ := releaseOf(t, 8, "c0ffee", []byte("new lym"))

		conn, fetches := listener.connect(t, farmwire.Hello{})
		send(t, conn, offerOf(t, other, foreign))

		// The trusted offer is made until it is taken, so the first fetch tells which offers the listener acted on.
		if fetched := offerUntilFetched(t, conn, offerOf(t, receiving.signer, trusted), fetches); fetched != 8 {
			t.Errorf("the listener asked for release %d; want the trusted release 8", fetched)
		}
		record := waitState(t, listener.paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })
		if reason := record.DownReason(true); reason != "" {
			t.Errorf("DownReason() = %q; want the farm up", reason)
		}
	})

	t.Run("AnOfferOfAnotherPeerOutlastsAStalledPeersFetch", func(t *testing.T) {
		t.Parallel()
		receiving := newReceiver(t)
		listener := listenForReleases(t, receiving.machine, func(opts *farmlisten.Options) { opts.Peers = []string{"one", "two"} })
		stalled, _ := releaseOf(t, 7, "c0ffee", []byte("new lym"))
		newer, _ := releaseOf(t, 8, "c0ffee", []byte("newer lym"))

		first, fetches := listener.connect(t, farmwire.Hello{PeerName: "one"})
		send(t, first, offerOf(t, receiving.signer, stalled))
		outcomeOf(t, fetches)
		second := greetAs(t, listener.address, farmwire.Hello{
			PeerName: "two", Protocol: farmwire.ProtocolVersion, Slots: 1, Machine: "octavia",
		})
		send(t, second, offerOf(t, receiving.signer, newer))
		send(t, second, frameOf(farmwire.FrameProvisionState, 0, farmwire.ProvisionState{Ready: true}))
		// The listener reads a farm's frames in order, so it holds the second offer once it recorded the frame after it.
		waitState(t, listener.paths, func(s farmlisten.State) bool {
			return len(s.Others) == 1 && len(s.Others[0].Farms) == 1 && s.Others[0].Farms[0].Provisioned
		})
		listener.disconnect(t, first)

		for {
			frame, err := farmkit.Receive(t, second)
			if err != nil {
				t.Fatalf("the second peer's connection ended with %v; want a fetch of its release", err)
			}
			if frame.Type != farmwire.FrameReleaseFetch {
				continue
			}
			var fetch farmwire.ReleaseFetch
			if err := json.Unmarshal(frame.Body, &fetch); err != nil || fetch.Serial != 8 {
				t.Errorf("the listener asked the second peer for release %d, %v; want 8", fetch.Serial, err)
			}
			return
		}
	})

	t.Run("AStalledFetchIsAbandonedAndTheNextConnectionsOfferFetchesAgain", func(t *testing.T) {
		t.Parallel()
		receiving := newReceiver(t)
		listener := listenForReleases(t, receiving.machine, func(opts *farmlisten.Options) {
			opts.ReleaseFetchBound = 100 * time.Millisecond
		})
		manifest, _ := releaseOf(t, 7, "c0ffee", []byte("new lym"))
		offer := offerOf(t, receiving.signer, manifest)

		conn, fetches := listener.connect(t, farmwire.Hello{})
		send(t, conn, offer)
		outcomeOf(t, fetches)
		send(t, conn, frameOf(farmwire.FrameReleaseChunk, 0, farmwire.ReleaseChunk{Part: farmwire.ReleasePartLym, Data: []byte("new ")}))

		// The connection stays open, so only the bound ends the stalled fetch, and no offer is taken before that.
		offerUntilFetched(t, conn, offer, fetches)
		listener.disconnect(t, conn)
		conn, fetches = listener.connect(t, farmwire.Hello{})

		if fetched := offerUntilFetched(t, conn, offer, fetches); fetched != 7 {
			t.Errorf("the listener asked for release %d; want 7 again", fetched)
		}
		if got, err := os.ReadFile(receiving.machine.Lym); err != nil || string(got) != "old lym" {
			t.Errorf("the installed lym holds %q, %v; want it untouched", got, err)
		}
	})
}

// releases.go plays a release's route in tests.
// The route runs from the releases a farm offers, through the listener that takes them, to the lease asked of it.

package farmkit

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
)

// ReleaseOf returns the manifest of a release of serial holding lym and naming commit, and the release's parts.
// The plugin has no file.
func ReleaseOf(t testing.TB, serial uint64, commit string, lym []byte) (lymrelease.Manifest, map[string][]byte) {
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

// OfferOf returns the frame that offers manifest signed by signer.
func OfferOf(t testing.TB, signer ed25519.PrivateKey, manifest lymrelease.Manifest) farmwire.Frame {
	t.Helper()
	signed, err := lymrelease.Sign(manifest, signer)
	if err != nil {
		t.Fatal(err)
	}
	return FrameOf(farmwire.FrameReleaseOffer, 0, farmwire.ReleaseOffer{Manifest: signed.Manifest, Signature: signed.Signature})
}

// ReleaseListener is a listener that takes the releases offered to one machine.
type ReleaseListener struct {
	// Address is the address the listener holds.
	Address string
	// Paths are the listener's files.
	Paths farmlisten.Paths
}

// ListenForReleases runs a listener that installs on machine the releases its farms offer, once it is bound.
// Each of configure changes the listener's options before it starts.
func ListenForReleases(t testing.TB, machine lymrelease.Machine, configure ...func(*farmlisten.Options)) ReleaseListener {
	t.Helper()
	paths := ShortPaths(t)
	configure = append([]func(*farmlisten.Options){func(opts *farmlisten.Options) { opts.Release = &machine }}, configure...)
	opts, _ := StartOnFreePort(t, paths, configure...)
	return ReleaseListener{Address: opts.Addr, Paths: paths}
}

// Connect greets the listener as a farm whose Hello is hello, and waits until the farm is held.
// It returns the connection and the serial of each release fetch the listener sends over it.
func (l ReleaseListener) Connect(t testing.TB, hello farmwire.Hello) (*farmwire.Conn, <-chan uint64) {
	t.Helper()
	hello.Protocol, hello.Slots, hello.Machine = farmwire.ProtocolVersion, 1, "septim"
	conn := GreetAs(t, l.Address, hello)
	WaitState(t, l.Paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })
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

// Disconnect closes conn and waits until the listener has dropped its farm.
func (l ReleaseListener) Disconnect(t testing.TB, conn *farmwire.Conn) {
	t.Helper()
	conn.Close()
	WaitState(t, l.Paths, func(s farmlisten.State) bool { return len(s.Farms) == 0 })
}

// AskedLease is what one request for a farm lease returned.
type AskedLease struct {
	Lease *farmlisten.FarmLease
	Err   error
}

// AskLease requests a lease of one slot over socket and returns the outcome to come.
func AskLease(ctx context.Context, socket string) <-chan AskedLease {
	outcome := make(chan AskedLease, 1)
	go func() {
		lease, err := farmlisten.RequestFarmLease(ctx, socket, farmwire.LeaseRequest{Slots: 1, Tier: "unit"})
		outcome <- AskedLease{Lease: lease, Err: err}
	}()
	return outcome
}

// OutcomeOf waits for what a call running aside returns, failing the test after a minute.
func OutcomeOf[T any](t testing.TB, outcome <-chan T) T {
	t.Helper()
	select {
	case got := <-outcome:
		return got
	case <-time.After(time.Minute):
		t.Fatal("the call never returned")
	}
	var none T
	return none
}

// RefusalReason returns the reason of the farm refusal err is, and "" for any other error.
func RefusalReason(err error) string {
	var refusal *farmlisten.FarmRefusal
	if !errors.As(err, &refusal) {
		return ""
	}
	return refusal.Reason
}

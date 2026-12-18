// pending_test.go covers the pending store's caps, expiry and marked keys.

package peerengine_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestPendingOffersKeepEachAddressToItsCapAndKeepTheirKeys(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	sender := machineDirs(t, trustedSeed, false)
	// offerOf makes this machine's discovery key for name, as discovery does, and returns the offer name sends.
	offerOf := func(t *testing.T, dirs peerengine.Dirs, name string) peerengine.Offer {
		t.Helper()
		if _, err := peerengine.DiscoveryKey(dirs, name, start); err != nil {
			t.Fatalf("DiscoveryKey(%s) failed: %v", name, err)
		}
		offer, err := peerengine.BuildOffer(sender, peerengine.OfferRequest{Machine: name, Peer: "home", Mode: peerengine.ModeOwnUser})
		if err != nil {
			t.Fatalf("BuildOffer(%s) failed: %v", name, err)
		}
		return offer
	}
	record := func(t *testing.T, dirs peerengine.Dirs, offer peerengine.Offer, source peerengine.PendingSource) {
		t.Helper()
		if err := peerengine.RecordPending(dirs, offer, source, start); err != nil {
			t.Fatalf("RecordPending(%s) failed: %v", offer.Machine, err)
		}
	}
	held := func(t *testing.T, dirs peerengine.Dirs, name string, now time.Time) []peerengine.PendingOffer {
		t.Helper()
		offers, err := peerengine.PendingOffers(dirs, name, now)
		if err != nil {
			t.Fatalf("PendingOffers(%s) failed: %v", name, err)
		}
		return offers
	}
	digest := func(t *testing.T, offer peerengine.PendingOffer) string {
		t.Helper()
		sum, err := offer.Digest()
		if err != nil {
			t.Fatalf("Digest() failed: %v", err)
		}
		return sum
	}
	// filled records count offers, sourceCap to an address unless shared, and returns their machine names.
	filled := func(t *testing.T, dirs peerengine.Dirs, count int, shared bool) []string {
		t.Helper()
		var names []string
		for i := range count {
			name := fmt.Sprintf("m%d", i)
			address := fmt.Sprintf("100.0.0.%d", i/8)
			if shared {
				address = "172.16.0.1"
			}
			record(t, dirs, offerOf(t, dirs, name), peerengine.PendingSource{Address: address, Shared: shared})
			names = append(names, name)
		}
		return names
	}
	wantHeld := func(t *testing.T, dirs peerengine.Dirs, names []string, dropped string) {
		t.Helper()
		for _, name := range names {
			want := 1
			if name == dropped {
				want = 0
			}
			if got := len(held(t, dirs, name, start)); got != want {
				t.Errorf("PendingOffers(%s) holds %d offers; want %d", name, got, want)
			}
		}
	}
	wantKey := func(t *testing.T, dirs peerengine.Dirs, peer string) {
		t.Helper()
		if _, err := os.Stat(dirs.KeyPath(peer)); err != nil {
			t.Errorf("key for peer %s: %v; want it kept", peer, err)
		}
	}

	t.Run("ANewerOfferOfTheSameKeyReplacesTheOlder", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, 0, false)
		offer := offerOf(t, dirs, "alpha")
		record(t, dirs, offer, peerengine.PendingSource{Address: "100.0.0.1"})
		first := digest(t, held(t, dirs, "alpha", start)[0])

		later := start.Add(time.Hour)
		if err := peerengine.RecordPending(dirs, offer, peerengine.PendingSource{Address: "100.0.0.2"}, later); err != nil {
			t.Fatalf("RecordPending() failed: %v", err)
		}
		again := held(t, dirs, "alpha", later)
		if len(again) != 1 || again[0].Source != "100.0.0.2" || !again[0].Exchanged.Equal(later) {
			t.Fatalf("PendingOffers() = %+v; want one offer from 100.0.0.2 exchanged at %v", again, later)
		}
		if got := digest(t, again[0]); got != first {
			t.Errorf("Digest() after a new exchange = %s; want %s", got, first)
		}

		offer.SSH = "ssh://lymfarm@alpha.example:22"
		record(t, dirs, offer, peerengine.PendingSource{Address: "100.0.0.2"})
		newer := held(t, dirs, "alpha", start)
		if len(newer) != 1 || newer[0].Offer.SSH != offer.SSH {
			t.Fatalf("PendingOffers() = %+v; want the one newer offer", newer)
		}
		if got := digest(t, newer[0]); got == first {
			t.Errorf("Digest() of another destination = %s; want another digest", got)
		}
	})

	t.Run("AnAddressAtItsCapLosesItsOwnOldestOffer", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, 0, false)
		record(t, dirs, offerOf(t, dirs, "other"), peerengine.PendingSource{Address: "100.0.0.9"})
		names := append(filled(t, dirs, 8, false), "other")
		record(t, dirs, offerOf(t, dirs, "ninth"), peerengine.PendingSource{Address: "100.0.0.0"})
		wantHeld(t, dirs, append(names, "ninth"), "m0")
		wantKey(t, dirs, "m0")
	})

	t.Run("AFullStoreRefusesAnotherAddress", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, 0, false)
		names := filled(t, dirs, 64, false)
		err := peerengine.RecordPending(dirs, offerOf(t, dirs, "late"), peerengine.PendingSource{Address: "100.0.0.99"}, start)
		if !errors.Is(err, peerengine.ErrPendingFull) || !strings.Contains(err.Error(), "--offer") {
			t.Fatalf("RecordPending() error = %v; want ErrPendingFull naming `--offer`", err)
		}
		wantHeld(t, dirs, names, "")
	})

	t.Run("AFullSharedSourceLosesItsOldestOffer", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, 0, false)
		names := filled(t, dirs, 64, true)
		record(t, dirs, offerOf(t, dirs, "late"), peerengine.PendingSource{Address: "172.16.0.1", Shared: true})
		wantHeld(t, dirs, append(names, "late"), "m0")
	})

	t.Run("AnExpiredOfferIsGoneAndItsKeyStays", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, 0, false)
		record(t, dirs, offerOf(t, dirs, "alpha"), peerengine.PendingSource{Address: "100.0.0.1"})
		if got := held(t, dirs, "alpha", start.Add(8*24*time.Hour)); len(got) != 0 {
			t.Errorf("PendingOffers() eight days later = %+v; want none", got)
		}
		wantKey(t, dirs, "alpha")
	})

	t.Run("TheKeyOfAPeerApprovedFromItsPendingOfferStays", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, 0, false)
		offer := offerOf(t, dirs, "approved")
		sum := recordPending(t, dirs, offer)
		if _, _, err := peerengine.Approve(dirs, peerengine.Approval{Machine: "home", Peer: "approved", Pending: true, PendingDigest: sum}); err != nil {
			t.Fatalf("Approve() failed: %v", err)
		}
		for i := range 257 {
			if _, err := peerengine.DiscoveryKey(dirs, fmt.Sprintf("filler%d", i), start); err != nil {
				t.Fatalf("DiscoveryKey() failed: %v", err)
			}
		}
		wantKey(t, dirs, "approved")
	})

	t.Run("PastTheCapOnMarksTheOldestUnusedKeyGoes", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, 0, false)
		mark := func(peer string) {
			if _, err := peerengine.DiscoveryKey(dirs, peer, start); err != nil {
				t.Fatalf("DiscoveryKey(%s) failed: %v", peer, err)
			}
		}
		mark("handed-out")
		if _, err := peerengine.MakeOffer(dirs, peerengine.OfferRequest{Machine: "home", Peer: "handed-out", Mode: peerengine.ModeNone}); err != nil {
			t.Fatalf("MakeOffer() failed: %v", err)
		}
		record(t, dirs, offerOf(t, dirs, "offered"), peerengine.PendingSource{Address: "100.0.0.1"})
		mark("unused")
		for i := range 255 {
			mark(fmt.Sprintf("filler%d", i))
		}

		left, err := filepath.Glob(dirs.KeyPath("unused") + "*")
		if err != nil || len(left) != 0 {
			t.Errorf("files of the oldest unused key = %v, %v; want none", left, err)
		}
		wantKey(t, dirs, "offered")
		wantKey(t, dirs, "handed-out")
		wantKey(t, dirs, "filler0")
	})
}

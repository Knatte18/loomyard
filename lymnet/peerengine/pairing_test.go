// pairing_test.go covers the pairing code two machines derive from each other's offers.

package peerengine_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestBothMachinesDeriveTheSamePairingCode(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	offer := func(dirs peerengine.Dirs, machine, peer string) peerengine.Offer {
		built, err := peerengine.BuildOffer(dirs, peerengine.OfferRequest{Machine: machine, Peer: peer, Mode: peerengine.ModeOwnUser})
		if err != nil {
			t.Fatalf("BuildOffer(%s) failed: %v", machine, err)
		}
		return built
	}
	code := func(a, b peerengine.Offer) string {
		got, err := peerengine.PairingCode(a, b)
		if err != nil {
			t.Fatalf("PairingCode(%s, %s) failed: %v", a.Machine, b.Machine, err)
		}
		return got
	}
	alpha := offer(machineDirs(t, trustedSeed, false), "alpha", "beta")
	beta := offer(machineDirs(t, trustedSeed, false), "beta", "alpha")

	if got, swapped := code(alpha, beta), code(beta, alpha); got != swapped {
		t.Errorf("PairingCode() = %q one way and %q the other; want one code", got, swapped)
	}

	// The hashed text is "beta\nssh-ed25519 AAAAA\nalpha\nssh-ed25519 AAAAB\nrelease cmVsZWFzZQ==\n".
	// Its code is the first 26 characters of its SHA-256 in base32.
	fixedAlpha := peerengine.Offer{Machine: "alpha", PublicKey: "ssh-ed25519 AAAAB", ReleaseKey: "cmVsZWFzZQ=="}
	fixedBeta := peerengine.Offer{Machine: "beta", PublicKey: "ssh-ed25519 AAAAA", ReleaseKey: "cmVsZWFzZQ=="}
	const want = "DEUX PY2Z C5FX RJAS SOJW 3TDE EI"
	if got := code(fixedAlpha, fixedBeta); got != want {
		t.Errorf("PairingCode() of the fixed offers = %q; want %q", got, want)
	}

	replaced := offer(machineDirs(t, trustedSeed, false), "beta", "alpha")
	if got := code(alpha, replaced); got == code(alpha, beta) {
		t.Errorf("PairingCode() with the second machine's key replaced = %q; want another code", got)
	}

	unpinned := beta
	unpinned.ReleaseKey = ""
	if got, pinned := code(alpha, unpinned), code(alpha, beta); got != pinned {
		t.Errorf("PairingCode() with one offer naming the release key = %q; want %q, as with both", got, pinned)
	}

	other := offer(machineDirs(t, otherSeed, false), "beta", "alpha")
	if _, err := peerengine.PairingCode(alpha, other); err == nil || !strings.Contains(err.Error(), "lym machine release trust") {
		t.Errorf("PairingCode() of two release keys error = %v; want a refusal naming `lym machine release trust`", err)
	}
}

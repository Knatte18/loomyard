// peerengine_test.go covers the offer token's trip into an approving record and the policy file's upkeep.

package peerengine_test

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

const (
	trustedSeed = 1
	otherSeed   = 2
	hubOne      = "git@example.com:org/one.git"
	hubTwo      = "git@example.com:org/two.git"
	hubThree    = "git@example.com:org/three.git"
	hubFour     = "git@example.com:org/four.git"
)

// machineDirs returns the directories of a machine whose own release key is the key of seed, or of no key when seed is 0.
// Its policy directory exists only when withPolicyDir is set.
// It starts in boot "boot-1" with no root step recorded.
func machineDirs(t *testing.T, seed byte, withPolicyDir bool) peerengine.Dirs {
	t.Helper()
	state := t.TempDir()
	policyDir := filepath.Join(t.TempDir(), "policy")
	if withPolicyDir {
		if err := os.Mkdir(policyDir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	dirs := peerengine.Dirs{
		Release:        lymrelease.Dirs{State: state, Credential: filepath.Join(state, netdirs.CredentialDirName)},
		State:          state,
		PolicyFile:     filepath.Join(policyDir, netdirs.FarmPolicyFileName),
		SetupRecordDir: filepath.Join(t.TempDir(), "setup"),
		BootIDFile:     filepath.Join(t.TempDir(), "boot_id"),
	}
	setBoot(t, dirs, "boot-1")
	if seed != 0 {
		if err := os.MkdirAll(dirs.Release.Credential, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := lymrelease.StoreKey(dirs.Release, netkit.Signer(seed)); err != nil {
			t.Fatal(err)
		}
	}
	return dirs
}

// setBoot makes the machine of dirs run in the boot with the given id.
func setBoot(t *testing.T, dirs peerengine.Dirs, boot string) {
	t.Helper()
	if err := os.WriteFile(dirs.BootIDFile, []byte(boot+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writePeerSetupRecord writes the peer setup record that the script of the given revision leaves after a run in boot.
// It writes the JSON the script prints, with the port 22.
func writePeerSetupRecord(t *testing.T, dirs peerengine.Dirs, revision int, boot string) {
	t.Helper()
	if err := os.MkdirAll(dirs.SetupRecordDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := fmt.Sprintf("{\"revision\":%d,\"boot\":%q,\"port\":\"22\"}\n", revision, boot)
	if err := os.WriteFile(filepath.Join(dirs.SetupRecordDir, netdirs.PeerSetupRecordName), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// offerToken returns the token of a machine called name that trusts the release key of trustedSeed, made for peer.
func offerToken(t *testing.T, name, peer string) string {
	t.Helper()
	token, err := peerengine.MakeOffer(machineDirs(t, trustedSeed, false), peerengine.OfferRequest{
		Machine: name, Peer: peer, SSH: "lymfarm@" + name + ".example", Mode: peerengine.ModeFarmUser,
	})
	if err != nil {
		t.Fatalf("MakeOffer(%s) failed: %v", name, err)
	}
	return token
}

// approveFarmPeer approves peer for hubs on a farm-user machine from token.
func approveFarmPeer(t *testing.T, dirs peerengine.Dirs, peer, token string, hubs ...string) {
	t.Helper()
	if _, _, err := peerengine.Approve(dirs, peerengine.Approval{
		Machine: "home", Peer: peer, Token: token, Hubs: hubs, FarmUser: true,
	}); err != nil {
		t.Fatalf("Approve(%s) failed: %v", peer, err)
	}
}

// recordPending records offer as pending on the machine of dirs, exchanged now, and returns its digest.
func recordPending(t *testing.T, dirs peerengine.Dirs, offer peerengine.Offer) string {
	t.Helper()
	if err := peerengine.RecordPending(dirs, offer, peerengine.PendingSource{Address: "100.0.0.1"}, time.Now()); err != nil {
		t.Fatalf("RecordPending(%s) failed: %v", offer.Machine, err)
	}
	digest, err := peerengine.PendingOffer{Offer: offer}.Digest()
	if err != nil {
		t.Fatalf("Digest() failed: %v", err)
	}
	return digest
}

// wantPin checks that the machine of dirs pins the key of trustedSeed from machine, or with machine empty pins none.
func wantPin(t *testing.T, dirs peerengine.Dirs, machine string) {
	t.Helper()
	pin, pinned, err := lymrelease.ReadPin(dirs.Release)
	if err != nil {
		t.Fatalf("ReadPin() failed: %v", err)
	}
	if pinned != (machine != "") || pin.Machine != machine {
		t.Errorf("ReadPin() = machine %q, pinned %v; want machine %q", pin.Machine, pinned, machine)
	}
	if pinned && !pin.PublicKey.Equal(netkit.Signer(trustedSeed).Public()) {
		t.Errorf("ReadPin() key = %x; want the offer's key", pin.PublicKey)
	}
}

// offeredKey returns the public key the offer of token carries.
func offeredKey(t *testing.T, token string) string {
	t.Helper()
	offer, err := peerengine.ReadOffer(token)
	if err != nil {
		t.Fatalf("ReadOffer() failed: %v", err)
	}
	return offer.PublicKey
}

// decodeLogonCommand returns the PowerShell command the Windows script hands -EncodedCommand.
func decodeLogonCommand(t *testing.T, windows string) string {
	t.Helper()
	match := regexp.MustCompile(`-EncodedCommand ([A-Za-z0-9+/=]+)`).FindStringSubmatch(windows)
	if match == nil {
		t.Fatal("the Windows script holds no encoded command")
	}
	raw, err := base64.StdEncoding.DecodeString(match[1])
	if err != nil {
		t.Fatalf("decode the logon command: %v", err)
	}
	units := make([]uint16, len(raw)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(raw[2*i:])
	}
	return string(utf16.Decode(units))
}

func TestOfferRoundTripsIntoTheApprovingRecord(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	t.Run("ApprovedOfferLandsInTheRecord", func(t *testing.T) {
		t.Parallel()
		sender := machineDirs(t, trustedSeed, false)
		token, err := peerengine.MakeOffer(sender, peerengine.OfferRequest{
			Machine: "alpha", Peer: "beta", SSH: "lymfarm@alpha.example", Mode: peerengine.ModeFarmUser,
		})
		if err != nil {
			t.Fatalf("MakeOffer() failed: %v", err)
		}
		senderPublicKey, err := os.ReadFile(filepath.Join(sender.Release.Credential, "peer-beta.pub"))
		if err != nil {
			t.Fatalf("read the sender's public key: %v", err)
		}

		receiver := machineDirs(t, trustedSeed, false)
		record, write, err := peerengine.Approve(receiver, peerengine.Approval{
			Machine: "beta", Peer: "alpha", Token: token, Hubs: []string{hubOne, "https://user:secret@example.com/org/web.git"},
		})
		if err != nil {
			t.Fatalf("Approve() failed: %v", err)
		}
		if write != peerengine.PolicyNone {
			t.Errorf("Approve() policy write = %v; want PolicyNone", write)
		}

		stored, err := peerengine.ReadRecord(receiver)
		if err != nil {
			t.Fatalf("ReadRecord() failed: %v", err)
		}
		if diff := cmp.Diff(record, stored); diff != "" {
			t.Errorf("ReadRecord() differs from Approve()'s record (-approve +read):\n%s", diff)
		}
		want := peerengine.Peer{
			Name:      "alpha",
			SSH:       "lymfarm@alpha.example",
			PublicKey: strings.TrimSpace(string(senderPublicKey)),
			Mode:      peerengine.ModeFarmUser,
			KeyFile:   "peer-alpha",
			Hubs: []peerengine.AcceptedHub{
				{Origin: hubOne, Port: netdirs.PeerPortFirst},
				{Origin: "https://example.com/org/web.git", Port: netdirs.PeerPortFirst + 1},
			},
			Slots: 1,
		}
		if diff := cmp.Diff([]peerengine.Peer{want}, stored.Peers); diff != "" {
			t.Errorf("approved peers mismatch (-want +got):\n%s", diff)
		}

		info, err := os.Stat(filepath.Join(receiver.Release.Credential, "peer-alpha"))
		if err != nil {
			t.Fatalf("the receiver made no key for alpha: %v", err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("the receiver's private key mode = %v; want 0600", info.Mode().Perm())
		}
		wantPin(t, receiver, "")
	})

	t.Run("OfferNamingAnotherReleaseKeyIsRefused", func(t *testing.T) {
		t.Parallel()
		token := offerToken(t, "alpha", "beta")
		receiver := machineDirs(t, otherSeed, false)
		_, _, err := peerengine.Approve(receiver, peerengine.Approval{
			Machine: "beta", Peer: "alpha", Token: token, Hubs: []string{hubOne},
		})
		if err == nil || !strings.Contains(err.Error(), "lym machine release trust") {
			t.Fatalf("Approve() error = %v; want a refusal naming `lym machine release trust`", err)
		}
		stored, err := peerengine.ReadRecord(receiver)
		if err != nil {
			t.Fatalf("ReadRecord() failed: %v", err)
		}
		if len(stored.Peers) != 0 {
			t.Errorf("the record holds peers %v after a refused approval; want none", stored.Peers)
		}
	})

	t.Run("MachineTrustingNoKeyOffersNoReleaseKey", func(t *testing.T) {
		t.Parallel()
		token, err := peerengine.MakeOffer(machineDirs(t, 0, false), peerengine.OfferRequest{Machine: "beta", Peer: "alpha"})
		if err != nil {
			t.Fatalf("MakeOffer() failed: %v", err)
		}
		offer, err := peerengine.ReadOffer(token)
		if err != nil || offer.ReleaseKey != "" {
			t.Errorf("ReadOffer() = release key %q, error %v; want no release key", offer.ReleaseKey, err)
		}
	})

	t.Run("MachineTrustingNoKeyPinsTheOffersKey", func(t *testing.T) {
		t.Parallel()
		receiver := machineDirs(t, 0, false)
		approveFarmPeer(t, receiver, "alpha", offerToken(t, "alpha", "beta"), hubOne)
		wantPin(t, receiver, "alpha")
	})

	t.Run("AnOfferOfNoKeyIsApprovedAndPinsNothing", func(t *testing.T) {
		t.Parallel()
		token, err := peerengine.MakeOffer(machineDirs(t, 0, false), peerengine.OfferRequest{Machine: "alpha", Peer: "beta"})
		if err != nil {
			t.Fatalf("MakeOffer() failed: %v", err)
		}
		for _, seed := range []byte{0, trustedSeed} {
			receiver := machineDirs(t, seed, false)
			approveFarmPeer(t, receiver, "alpha", token, hubOne)
			wantPin(t, receiver, "")
		}
	})

	// pend records as pending on receiver the offer machine alpha builds with sender for it, and returns it with its digest.
	pend := func(t *testing.T, receiver, sender peerengine.Dirs, hubs ...peerengine.OfferHub) (peerengine.Offer, string) {
		t.Helper()
		offer, err := peerengine.BuildOffer(sender, peerengine.OfferRequest{
			Machine: "alpha", Peer: "home", SSH: "lymfarm@alpha.example", Mode: peerengine.ModeFarmUser, Hubs: hubs,
		})
		if err != nil {
			t.Fatalf("BuildOffer() failed: %v", err)
		}
		return offer, recordPending(t, receiver, offer)
	}
	twoHubs := []peerengine.OfferHub{{Origin: hubOne, Packages: []string{"libssl-dev"}}, {Origin: hubTwo, Packages: []string{"libicu-dev"}}}
	approvePending := func(dirs peerengine.Dirs, digest string, hubs ...string) (peerengine.Record, error) {
		record, _, err := peerengine.Approve(dirs, peerengine.Approval{
			Machine: "home", Peer: "alpha", Pending: true, PendingDigest: digest, Hubs: hubs, FarmUser: true,
		})
		return record, err
	}
	wantRecord := func(t *testing.T, dirs peerengine.Dirs, want peerengine.Record) {
		t.Helper()
		got, err := peerengine.ReadRecord(dirs)
		if err != nil {
			t.Fatalf("ReadRecord() failed: %v", err)
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("record mismatch (-want +got):\n%s", diff)
		}
	}
	pendingCount := func(t *testing.T, dirs peerengine.Dirs) int {
		t.Helper()
		offers, err := peerengine.PendingOffers(dirs, "alpha", time.Now())
		if err != nil {
			t.Fatalf("PendingOffers() failed: %v", err)
		}
		return len(offers)
	}

	t.Run("APendingApprovalTakesTheOfferAndRecordsItsPackages", func(t *testing.T) {
		t.Parallel()
		receiver := machineDirs(t, 0, false)
		_, digest := pend(t, receiver, machineDirs(t, trustedSeed, false), twoHubs...)

		record, err := approvePending(receiver, digest, hubOne)
		if err != nil {
			t.Fatalf("Approve() failed: %v", err)
		}
		wantHubs := []peerengine.AcceptedHub{{Origin: hubOne, Port: netdirs.PeerPortFirst, Packages: []string{"libssl-dev"}}}
		if diff := cmp.Diff(wantHubs, record.Peers[0].Hubs); diff != "" {
			t.Errorf("accepted hubs mismatch (-want +got):\n%s", diff)
		}
		wantDeclined := []peerengine.DeclinedHub{{Origin: hubTwo, Packages: []string{"libicu-dev"}}}
		if diff := cmp.Diff(wantDeclined, record.Peers[0].Declined); diff != "" {
			t.Errorf("declined hubs mismatch (-want +got):\n%s", diff)
		}
		if got := pendingCount(t, receiver); got != 0 {
			t.Errorf("pending offers of alpha = %d; want none", got)
		}
		wantPin(t, receiver, "alpha")

		// A change of hubs and slots keeps a kept hub's packages, declines a dropped one and takes an approved one back.
		change := func(hubs ...string) peerengine.Peer {
			record, _, err := peerengine.Approve(receiver, peerengine.Approval{Machine: "home", Peer: "alpha", Hubs: hubs, FarmUser: true})
			if err != nil {
				t.Fatalf("Approve(%v) failed: %v", hubs, err)
			}
			return record.Peers[0]
		}
		if diff := cmp.Diff(wantDeclined, change(hubOne).Declined); diff != "" {
			t.Errorf("declined hubs after keeping one (-want +got):\n%s", diff)
		}
		both := change(hubOne, hubTwo)
		if len(both.Declined) != 0 || !slices.Equal(both.Hubs[0].Packages, []string{"libssl-dev"}) {
			t.Errorf("Approve() of both hubs = %+v; want none declined and the kept hub's packages", both)
		}
		want := []peerengine.DeclinedHub{{Origin: hubOne, Packages: []string{"libssl-dev"}}}
		if diff := cmp.Diff(want, change(hubTwo).Declined); diff != "" {
			t.Errorf("declined hubs after dropping one (-want +got):\n%s", diff)
		}
	})

	t.Run("TwoPendingOffersOfOneMachineAreRefused", func(t *testing.T) {
		t.Parallel()
		receiver := machineDirs(t, trustedSeed, false)
		_, digest := pend(t, receiver, machineDirs(t, trustedSeed, false))
		pend(t, receiver, machineDirs(t, trustedSeed, false))

		_, err := approvePending(receiver, digest, hubOne)

		if !errors.Is(err, peerengine.ErrTwoPendingOffers) || !strings.Contains(err.Error(), "--offer") {
			t.Errorf("Approve() error = %v; want ErrTwoPendingOffers naming `--offer`", err)
		}
		wantRecord(t, receiver, peerengine.Record{})
	})

	t.Run("AnOfferReplacedSinceItWasShownIsRefused", func(t *testing.T) {
		t.Parallel()
		otherKey, err := peerengine.BuildOffer(machineDirs(t, otherSeed, false), peerengine.OfferRequest{Machine: "alpha", Peer: "home"})
		if err != nil {
			t.Fatalf("BuildOffer() failed: %v", err)
		}
		replacements := map[string]func(*peerengine.Offer){
			"AnotherReleaseKey": func(o *peerengine.Offer) { o.ReleaseKey = otherKey.ReleaseKey },
			"AnotherHub":        func(o *peerengine.Offer) { o.Hubs = []peerengine.OfferHub{{Origin: hubThree}} },
		}
		for name, replace := range replacements {
			receiver := machineDirs(t, 0, false)
			offer, digest := pend(t, receiver, machineDirs(t, trustedSeed, false), twoHubs...)
			replace(&offer)
			recordPending(t, receiver, offer)

			_, err := approvePending(receiver, digest, hubOne)

			if err == nil || !strings.Contains(err.Error(), "lym peer approve alpha") {
				t.Errorf("%s: Approve() error = %v; want a refusal naming `lym peer approve alpha`", name, err)
			}
			wantRecord(t, receiver, peerengine.Record{})
			wantPin(t, receiver, "")
			if got := pendingCount(t, receiver); got != 1 {
				t.Errorf("%s: pending offers of alpha = %d; want 1", name, got)
			}
		}
	})

	t.Run("APendingOfferOfAnotherKeyChangesNothingUntilApproved", func(t *testing.T) {
		t.Parallel()
		receiver := machineDirs(t, trustedSeed, true)
		approveFarmPeer(t, receiver, "alpha", offerToken(t, "alpha", "home"), hubOne)
		before, err := peerengine.ReadRecord(receiver)
		if err != nil {
			t.Fatalf("ReadRecord() failed: %v", err)
		}
		policyBefore, err := os.ReadFile(receiver.PolicyFile)
		if err != nil {
			t.Fatal(err)
		}

		offer, digest := pend(t, receiver, machineDirs(t, trustedSeed, false))

		wantRecord(t, receiver, before)
		if policy, err := os.ReadFile(receiver.PolicyFile); err != nil || string(policy) != string(policyBefore) {
			t.Errorf("policy = %s, %v; want it unchanged", policy, err)
		}
		record, err := approvePending(receiver, digest, hubOne)
		if err != nil {
			t.Fatalf("Approve() failed: %v", err)
		}
		if record.Peers[0].PublicKey != offer.PublicKey {
			t.Errorf("public key = %q; want the pending offer's %q", record.Peers[0].PublicKey, offer.PublicKey)
		}
	})

	t.Run("HubsReadBackAndAPackageThatIsNoNameIsRefused", func(t *testing.T) {
		t.Parallel()
		sender := machineDirs(t, trustedSeed, false)
		hubs := []peerengine.OfferHub{{Origin: hubOne, Packages: []string{"git", "libssl-dev"}}, {Origin: hubTwo}}
		built, err := peerengine.BuildOffer(sender, peerengine.OfferRequest{Machine: "alpha", Peer: "beta", Hubs: hubs})
		if err != nil {
			t.Fatalf("BuildOffer() failed: %v", err)
		}
		token, err := peerengine.EncodeOffer(built)
		if err != nil {
			t.Fatalf("EncodeOffer() failed: %v", err)
		}
		offer, err := peerengine.ReadOffer(token)
		if err != nil {
			t.Fatalf("ReadOffer() failed: %v", err)
		}
		if diff := cmp.Diff(hubs, offer.Hubs); diff != "" {
			t.Errorf("offer hubs mismatch (-want +got):\n%s", diff)
		}

		bad := []peerengine.OfferHub{{Origin: hubThree, Packages: []string{"git;reboot"}}}
		_, err = peerengine.BuildOffer(sender, peerengine.OfferRequest{Machine: "alpha", Peer: "beta", Hubs: bad})
		if err == nil || !strings.Contains(err.Error(), hubThree) {
			t.Errorf("BuildOffer() error = %v; want a refusal naming the hub %s", err, hubThree)
		}
		refused := map[string]peerengine.OfferHub{
			"AShellPackage":               {Origin: hubThree, Packages: []string{"git;reboot"}},
			"APackageWithATrailingHyphen": {Origin: hubThree, Packages: []string{"openssh-server-"}},
			"AnOriginWithEscapesAndALine": {Origin: hubThree + "\x1b[2J\nHubs: none"},
		}
		for name, hub := range refused {
			built.Hubs = []peerengine.OfferHub{hub}
			badToken, err := peerengine.EncodeOffer(built)
			if err != nil {
				t.Fatalf("EncodeOffer() failed: %v", err)
			}
			if _, err := peerengine.ReadOffer(badToken); err == nil || !strings.Contains(err.Error(), "machine alpha") {
				t.Errorf("%s: ReadOffer() error = %v; want a refusal naming machine alpha", name, err)
			}
		}
	})

	t.Run("HostlessOfferTakesTheDialledHostAndIsNotApprovedWithoutOne", func(t *testing.T) {
		t.Parallel()
		token, err := peerengine.MakeOffer(machineDirs(t, trustedSeed, false), peerengine.OfferRequest{
			Machine: "alpha", Peer: "beta", SSHUser: "lymfarm", SSHPort: "2222", Mode: peerengine.ModeFarmUser,
		})
		if err != nil {
			t.Fatalf("MakeOffer() failed: %v", err)
		}
		offer, err := peerengine.ReadOffer(token)
		if err != nil {
			t.Fatalf("ReadOffer() failed: %v", err)
		}
		if got, want := offer.WithHost("100.64.0.7").SSH, "ssh://lymfarm@100.64.0.7:2222"; got != want {
			t.Errorf("WithHost().SSH = %q; want %q", got, want)
		}
		_, _, err = peerengine.Approve(machineDirs(t, trustedSeed, false), peerengine.Approval{
			Machine: "beta", Peer: "alpha", Token: token, Hubs: []string{hubOne},
		})
		if err == nil || !strings.Contains(err.Error(), "--ssh") {
			t.Errorf("Approve() error = %v; want a refusal naming `--ssh`", err)
		}
	})

	t.Run("OfferLoginNamesTheUserOfTheMode", func(t *testing.T) {
		t.Parallel()
		recorded := peerengine.Record{SSHPort: "2222"}
		tests := []struct {
			name     string
			record   peerengine.Record
			mode     peerengine.Mode
			answers  bool
			wantUser string
			wantPort string
			// wantErr is what the refusal names; empty means none.
			wantErr string
		}{
			{"FarmUserWithAnSSHD", recorded, peerengine.ModeFarmUser, true, "lymfarm", "2222", ""},
			{"FarmUserWithNoSSHD", recorded, peerengine.ModeFarmUser, false, "lymfarm", "2222", ""},
			{"OwnUserWithAnSSHD", recorded, peerengine.ModeOwnUser, true, "operator", "2222", ""},
			{"OwnUserWithNoSSHD", recorded, peerengine.ModeOwnUser, false, "", "", ""},
			{"FarmUserWithNoPort", peerengine.Record{}, peerengine.ModeFarmUser, true, "", "", "lym peer start"},
			{"NoModeWithNoPort", peerengine.Record{}, peerengine.ModeNone, true, "", "", ""},
		}
		for _, tt := range tests {
			user, port, err := peerengine.OfferLogin(tt.record, tt.mode, "operator", tt.answers)
			refused := tt.wantErr != ""
			if user != tt.wantUser || port != tt.wantPort || (err != nil) != refused || refused && !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("OfferLogin(%s) = %q, %q, %v; want %q, %q, refusal naming %q",
					tt.name, user, port, err, tt.wantUser, tt.wantPort, tt.wantErr)
			}
		}
	})

	t.Run("OfferForAnotherMachineNameIsRefused", func(t *testing.T) {
		t.Parallel()
		token := offerToken(t, "alpha", "beta")
		receiver := machineDirs(t, trustedSeed, false)
		_, _, err := peerengine.Approve(receiver, peerengine.Approval{
			Machine: "beta", Peer: "gamma", Token: token, Hubs: []string{hubOne},
		})
		if err == nil || !strings.Contains(err.Error(), "alpha") {
			t.Fatalf("Approve() error = %v; want a refusal naming the token's machine alpha", err)
		}
	})

	t.Run("FirstApprovalWithoutTokenIsRefused", func(t *testing.T) {
		t.Parallel()
		receiver := machineDirs(t, trustedSeed, false)
		_, _, err := peerengine.Approve(receiver, peerengine.Approval{Machine: "beta", Peer: "alpha", Hubs: []string{hubOne}})
		if err == nil || !strings.Contains(err.Error(), "--offer") {
			t.Fatalf("Approve() error = %v; want a refusal naming `--offer`", err)
		}
	})

	t.Run("TokenOfAnotherFormatIsRefused", func(t *testing.T) {
		t.Parallel()
		if _, err := peerengine.ReadOffer("nonsense"); err == nil || !strings.Contains(err.Error(), "lym peer offer") {
			t.Fatalf("ReadOffer() error = %v; want a refusal naming `lym peer offer`", err)
		}
	})
}

func TestPoolSumsTheApprovedCapsWithACapBelowOneCountingAsOne(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		slots []int
		want  int
	}{
		{"NoPeer", nil, 0},
		{"OnePeer", []int{3}, 3},
		{"SeveralPeers", []int{3, 2, 4}, 9},
		{"ACapOfZero", []int{0, 3}, 4},
		{"ANegativeCap", []int{-2, 1}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var policy peerengine.Policy
			var record peerengine.Record
			for _, slots := range tt.slots {
				policy.Peers = append(policy.Peers, peerengine.PolicyPeer{Slots: slots})
				record.Peers = append(record.Peers, peerengine.Peer{Slots: slots})
			}
			if got := policy.Pool(); got != tt.want {
				t.Errorf("Policy.Pool() over caps %v = %d; want %d", tt.slots, got, tt.want)
			}
			if got := record.Pool(); got != tt.want {
				t.Errorf("Record.Pool() over caps %v = %d; want %d", tt.slots, got, tt.want)
			}
		})
	}
}

func TestKeyLinesHoldEachApprovedPeerToItsForcedCommandAndPorts(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	t.Run("EachApprovedPeerHasOneLine", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, trustedSeed, true)
		alphaToken, betaToken := offerToken(t, "alpha", "home"), offerToken(t, "beta", "home")
		approveFarmPeer(t, dirs, "alpha", alphaToken, hubOne, hubTwo)
		approveFarmPeer(t, dirs, "beta", betaToken)
		alphaKey, betaKey := offeredKey(t, alphaToken), offeredKey(t, betaToken)
		// Gamma's offer carries an option and a second key line after its key.
		gammaOffer, err := peerengine.ReadOffer(offerToken(t, "gamma", "home"))
		if err != nil {
			t.Fatalf("ReadOffer(gamma) failed: %v", err)
		}
		gammaKey := gammaOffer.PublicKey
		gammaOffer.PublicKey += ` evil" command="/bin/sh -c x"` + "\nssh-ed25519 AAAAsecond"
		data, err := json.Marshal(gammaOffer)
		if err != nil {
			t.Fatal(err)
		}
		approveFarmPeer(t, dirs, "gamma", "lympeer1."+base64.RawURLEncoding.EncodeToString(data), hubThree)
		// The record, which an own-user machine reads as its policy, holds each key as its offer made it.
		policy, err := peerengine.ReadPolicy(dirs.RecordPath())
		if err != nil {
			t.Fatalf("ReadPolicy() failed: %v", err)
		}

		got, err := peerengine.KeyLines(policy)

		if err != nil {
			t.Fatalf("KeyLines() failed: %v", err)
		}
		want := `restrict,port-forwarding,permitlisten="localhost:42100",permitlisten="localhost:42101",` +
			`command="/usr/local/lib/lymfarm/login alpha" ` + alphaKey + " lym-peer-alpha\n" +
			`restrict,command="/usr/local/lib/lymfarm/login beta" ` + betaKey + " lym-peer-beta\n" +
			`restrict,port-forwarding,permitlisten="localhost:42102",` +
			`command="/usr/local/lib/lymfarm/login gamma" ` + gammaKey + " lym-peer-gamma\n"
		if got != want {
			t.Errorf("KeyLines() = %q; want %q", got, want)
		}
	})

	t.Run("PeerOfAnEarlierBuildsPolicyWithoutAKeyIsRefused", func(t *testing.T) {
		t.Parallel()
		const earlierPolicy = `{"serving_off":false,"peers":[{"name":"alpha","hubs":[],"slots":1}]}`
		var policy peerengine.Policy
		if err := json.Unmarshal([]byte(earlierPolicy), &policy); err != nil {
			t.Fatal(err)
		}

		lines, err := peerengine.KeyLines(policy)

		if err == nil || lines != "" || !strings.Contains(err.Error(), "lym peer start") {
			t.Errorf("KeyLines() = %q, %v; want no line and a refusal naming `lym peer start`", lines, err)
		}
	})
}

func TestRootStepScriptsCarryNoPeerDataAndRunNoFarmUserFileAsRoot(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	dirs := machineDirs(t, trustedSeed, true)
	// The quote in the path pins the quoting of a word the peer setup script runs as root.
	const lym = "/opt/operator's/lym"
	dirs.Lym = lym
	alphaToken, betaToken := offerToken(t, "alpha", "home"), offerToken(t, "beta", "home")
	approveFarmPeer(t, dirs, "alpha", alphaToken, hubOne, hubTwo)
	approveFarmPeer(t, dirs, "beta", betaToken, hubThree)
	alphaKey, betaKey := offeredKey(t, alphaToken), offeredKey(t, betaToken)
	const distro, operator = "Ubuntu-24.04", "operator"
	scripts, err := peerengine.WriteRootSteps(dirs, peerengine.RootSteps{
		Port: "2222", FarmUser: true, WSL: true, Distro: distro, User: operator, Slots: 4,
	})
	if err != nil {
		t.Fatalf("WriteRootSteps() failed: %v", err)
	}
	if scripts.Peer != dirs.SetupScriptPath() || scripts.Windows != dirs.WindowsSetupScriptPath() {
		t.Fatalf("WriteRootSteps() = %+v; want the paths %s and %s", scripts, dirs.SetupScriptPath(), dirs.WindowsSetupScriptPath())
	}
	readScript := func(t *testing.T, path string) string {
		t.Helper()
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}

	t.Run("PeerSetupScript", func(t *testing.T) {
		t.Parallel()
		info, err := os.Stat(scripts.Peer)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("peer setup script mode = %v; want 0600", info.Mode().Perm())
		}
		script := readScript(t, scripts.Peer)

		for _, unwanted := range []string{"alpha", "beta", strings.Fields(alphaKey)[1], strings.Fields(betaKey)[1],
			`"serving_off"`, `"public_key"`, "example.com"} {
			if strings.Contains(script, unwanted) {
				t.Errorf("the peer setup script holds %q; want no peer, key or policy text", unwanted)
			}
		}
		for _, want := range []string{
			"revision=2\n",
			"Match User lymfarm\nAuthorizedKeysCommand /usr/local/lib/lymfarm/keys %u\nAuthorizedKeysCommandUser lymfarm\n",
			"printf '%s' '' >\"$file\"\nchown root:root \"$file\"\nchmod 0644 \"$file\"\nmv -f \"$file\" \"$home/.ssh\"/authorized_keys\n",
			"runuser -u lymfarm -- sh -c '",
			"' < '/opt/operator'\\''s/lym'\n",
		} {
			if !strings.Contains(script, want) {
				t.Errorf("the peer setup script lacks %q", want)
			}
		}
		check := strings.Index(script, "runuser -u lymfarm -- /usr/local/lib/lymfarm/keys lymfarm >/dev/null")
		dropIn := strings.Index(script, "Match User lymfarm")
		if check < 0 || dropIn < 0 || check > dropIn {
			t.Errorf("the keys check stands at %d and the drop-in at %d; want the check first", check, dropIn)
		}

		if !strings.Contains(script, "/var/lib/lymfarm/") {
			t.Fatal("the peer setup script names nothing under /var/lib/lymfarm/, so the check below proves nothing")
		}
		quoted := regexp.MustCompile(`'(?:[^']|'\\'')*'`)
		for line := range strings.Lines(quoted.ReplaceAllString(script, "''")) {
			if strings.HasPrefix(line, "runuser -u lymfarm") {
				continue
			}
			words := strings.Fields(line)
			for i, word := range words {
				if strings.HasPrefix(word, "/var/lib/lymfarm/") && (i == 0 || slices.Contains([]string{"exec", "sh", ";", "&&", "||", "|"}, words[i-1])) {
					t.Errorf("root runs %s in the line %q; want the farm user's files run behind runuser", word, strings.TrimSpace(line))
				}
			}
		}
	})

	t.Run("WindowsScript", func(t *testing.T) {
		t.Parallel()
		windows := readScript(t, scripts.Windows)

		if strings.Contains(strings.ReplaceAll(windows, "\r\n", ""), "\n") {
			t.Error("the Windows script holds a line ending that is no CRLF")
		}
		for _, line := range strings.Split(windows, "\r\n") {
			if len(line) > 8191 {
				t.Errorf("a Windows script line is %d characters; want at most 8191, which cmd reads", len(line))
			}
		}
		for _, unwanted := range []string{"example.com", "openssh-server", "tmux", "apt-get",
			"authorized_keys", "sshd_config", "PermitRootLogin"} {
			if strings.Contains(windows, unwanted) {
				t.Errorf("the Windows script holds %q; want no hub origin, package, SSH key or sshd setting", unwanted)
			}
		}
		if regexp.MustCompile(`\bgit\b`).MatchString(windows) {
			t.Error("the Windows script names the package git; want no package")
		}
		if got := strings.Count(windows, "Register-ScheduledTask"); got != 1 || !strings.Contains(windows, "-TaskName 'lym farm logon'") {
			t.Errorf("the Windows script registers %d tasks; want the one task 'lym farm logon'", got)
		}
		for _, want := range []string{
			"Unregister-ScheduledTask", "lymfarm-setup.cmd", "lymfarm SSH", "-LogonType Interactive", "-RunLevel Highest",
			// A RAM root of the least 16384 MB beside 4 slots of 2048 MB and 4096 MB for the distribution: 28 GB.
			// Windows keeps 8192 MB of the host's memory.
			"$gb=[Math]::Max([int64]28,[int64][Math]::Floor(($hostmb-8192)/1024))", "elseif ($have -lt $gb*1024)",
			"'vmIdleTimeout=-1','swap=0'", "$keys+=('memory='+$gb+'GB')",
			"case $r in ''|*[!0-9]*) echo cannot read the size of /srv/lf >&2; exit 1;; esac;",
			"s=0; [ $s -gt 0 ] || s=$(( $(awk '/^MemTotal:/ {print $2}' /proc/meminfo) / 1024 - 12288 )); [ $s -ge 16384 ] || s=16384;",
			"[ $s -le 16384 ] || [ $s -le $m ] || {",
			"if mountpoint -q /srv/lf; then mount -o remount,size=${s}m /srv/lf; else mount /srv/lf; fi",
			`\042ram_root_mb\042:%%s\175\n' $r >$f`,
		} {
			if !strings.Contains(windows, want) {
				t.Errorf("the Windows script lacks %q", want)
			}
		}
		for line := range strings.Lines(windows) {
			if strings.Contains(line, "windows-setup.json") && !strings.HasPrefix(line, "if not defined failed wsl ") {
				t.Errorf("the line that writes the setup record is %q; want it behind the no-failure check", line)
			}
		}
		lines := strings.Split(strings.TrimSpace(windows), "\r\n")
		wantLast := `wsl.exe -d ` + distro + ` -u ` + operator + ` -e "` + lym + `" peer start & pause`
		if got := lines[len(lines)-1]; got != wantLast {
			t.Errorf("the Windows script's last line = %q; want %q", got, wantLast)
		}

		logon := decodeLogonCommand(t, windows)
		for _, want := range []string{
			"tailscale ip -4", "listenport=42099 listenaddress=$tail", "listenport=2222 listenaddress=0.0.0.0",
			"'/c title lym farm - keep open & wsl.exe -d " + distro + " -u " + operator + ` -e sh "` + dirs.FarmWindowScriptPath() + `"'`,
		} {
			if !strings.Contains(logon, want) {
				t.Errorf("the logon command lacks %q", want)
			}
		}
		// The windows an earlier script opened are closed, and the one window that replaces them is not.
		earlier := "-d " + distro + " -u " + operator + " -e sleep infinity|-d " + distro + " -u lymfarm -e /var/lib/lymfarm/lym farm watch"
		if !strings.Contains(windows, "$_.CommandLine -match '"+earlier+"'") {
			t.Errorf("the Windows script closes no window by %q", earlier)
		}
		if match := regexp.MustCompile(earlier).FindString(logon); match != "" {
			t.Errorf("the logon command holds %q, by which the Windows script closes earlier windows; want its own window kept", match)
		}
		for _, name := range []string{"distro", "user", "farmuser", "port", "disc", "task", "log", "window", "windowscript",
			"minutes", "earlier", "keeper", "keeperhold", "logon", "earlierwindows", "install", "toolchains",
			"ramroot", "ramsize", "override", "least", "runsmb", "rootmb", "slots", "wslgb", "windowsreservemb", "meminfo",
			"recorddir", "recordfile", "revision", "lym"} {
			if placeholder := "{" + name + "}"; strings.Contains(windows, placeholder) || strings.Contains(logon, placeholder) {
				t.Errorf("the Windows script or its logon command still holds the placeholder %s", placeholder)
			}
		}
		calls := strings.Split(logon, "wsl.exe")[1:]
		if len(calls) == 0 {
			t.Error("the logon command calls no wsl.exe")
		}
		for _, call := range calls {
			if !strings.HasPrefix(call, " -d "+distro+" -u "+operator+" ") {
				t.Errorf("a wsl.exe call of the logon command continues %q; want it to run as the operator's user %s", call[:min(len(call), 40)], operator)
			}
		}
	})
}

func TestPolicyFileFollowsEveryChange(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	// One token per peer name, so a second approval of a peer keeps its key.
	var tokensLock sync.Mutex
	tokens := map[string]string{}
	tokenOf := func(t *testing.T, peer string) string {
		t.Helper()
		tokensLock.Lock()
		defer tokensLock.Unlock()
		if tokens[peer] == "" {
			tokens[peer] = offerToken(t, peer, "home")
		}
		return tokens[peer]
	}
	approve := func(t *testing.T, dirs peerengine.Dirs, peer string, farmUser bool, hubs ...string) peerengine.PolicyWrite {
		t.Helper()
		_, write, err := peerengine.Approve(dirs, peerengine.Approval{
			Machine: "home", Peer: peer, Token: tokenOf(t, peer), Hubs: hubs, FarmUser: farmUser,
		})
		if err != nil {
			t.Fatalf("Approve(%s) failed: %v", peer, err)
		}
		return write
	}
	readPolicy := func(t *testing.T, path string) peerengine.Policy {
		t.Helper()
		policy, err := peerengine.ReadPolicy(path)
		if err != nil {
			t.Fatalf("ReadPolicy(%s) failed: %v", path, err)
		}
		return policy
	}
	hub := func(name string) string { return "git@example.com:org/" + name + ".git" }
	portOf := func(t *testing.T, dirs peerengine.Dirs, peer string) int {
		t.Helper()
		entry, accepted := readPolicy(t, dirs.PolicyFile).Accepts(peer)
		if !accepted || len(entry.Hubs) == 0 {
			t.Fatalf("Accepts(%s) = %v, %v; want a peer with a hub", peer, entry, accepted)
		}
		return entry.Hubs[0].Port
	}

	t.Run("FarmUserMachineKeepsPolicyThroughApproveSlotsServeAndRevoke", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, trustedSeed, true)
		// A lym and a destination are in place, which once made every verb write a setup script.
		dirs.Lym = "/unused/lym"
		if _, err := peerengine.MakeOffer(dirs, peerengine.OfferRequest{
			Machine: "home", Peer: "probe", SSH: "ssh://lymfarm@home.lan:2222", Mode: peerengine.ModeFarmUser, FarmUser: true,
		}); err != nil {
			t.Fatalf("MakeOffer() failed: %v", err)
		}

		if write := approve(t, dirs, "alpha", true, hubOne, hubTwo); write != peerengine.PolicyWritten {
			t.Fatalf("Approve(alpha) policy write = %v; want PolicyWritten", write)
		}
		offer, err := peerengine.ReadOffer(tokenOf(t, "alpha"))
		if err != nil {
			t.Fatalf("ReadOffer(alpha) failed: %v", err)
		}
		want := peerengine.Policy{Peers: []peerengine.PolicyPeer{{
			Name:      "alpha",
			PublicKey: offer.PublicKey,
			Hubs:      []peerengine.AcceptedHub{{Origin: hubOne, Port: 42100}, {Origin: hubTwo, Port: 42101}},
			Slots:     1,
		}}}
		if diff := cmp.Diff(want, readPolicy(t, dirs.PolicyFile)); diff != "" {
			t.Errorf("policy after approving alpha mismatch (-want +got):\n%s", diff)
		}
		info, err := os.Stat(dirs.PolicyFile)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o644 {
			t.Errorf("policy file mode = %v; want 0644", info.Mode().Perm())
		}

		approve(t, dirs, "beta", true, hubThree)
		policy := readPolicy(t, dirs.PolicyFile)
		beta, accepted := policy.Accepts("beta")
		if !accepted || len(beta.Hubs) != 1 || beta.Hubs[0].Port != 42102 {
			t.Errorf("Accepts(beta) = %v, %v; want hub three pinned to 42102", beta, accepted)
		}
		if _, replaced, write, err := peerengine.SetSlots(dirs, "beta", 3, true); err != nil || write != peerengine.PolicyWritten || replaced != 1 {
			t.Fatalf("SetSlots(beta, 3) = replaced %d, %v, %v; want replaced 1, PolicyWritten", replaced, write, err)
		}
		if beta, _ := readPolicy(t, dirs.PolicyFile).Accepts("beta"); beta.Slots != 3 || len(beta.Hubs) != 1 || beta.Hubs[0].Port != 42102 {
			t.Errorf("Accepts(beta) after SetSlots = %+v; want 3 slots with hub three kept at 42102", beta)
		}

		if _, write, err := peerengine.SetServing(dirs, false, peerengine.ModeFarmUser, true); err != nil || write != peerengine.PolicyWritten {
			t.Fatalf("SetServing(off) = %v, %v; want PolicyWritten", write, err)
		}
		if !readPolicy(t, dirs.PolicyFile).ServingOff {
			t.Error("policy after serve off has ServingOff false; want true")
		}

		// Alpha is revoked in boot-1, which holds ports 42100 and 42101.
		if _, _, err := peerengine.Revoke(dirs, "alpha", true); err != nil {
			t.Fatalf("Revoke(alpha) failed: %v", err)
		}
		policy = readPolicy(t, dirs.PolicyFile)
		if _, accepted := policy.Accepts("alpha"); accepted {
			t.Error("policy still accepts alpha after its revoke")
		}
		for _, untouched := range []string{dirs.SetupScriptPath(), dirs.SetupRecordDir} {
			if _, err := os.Stat(untouched); !os.IsNotExist(err) {
				t.Errorf("stat %s error = %v; want it absent, since no verb writes a root step or its record", untouched, err)
			}
		}

		parkedRows := []struct {
			name string
			// prepare moves the machine to the row's boot and root step record.
			prepare func(t *testing.T)
			peer    string
			want    int
		}{
			{"NoPeerSetupRecord", func(t *testing.T) {}, "gamma", 42103},
			{"BootEqualToTheRevokesBootAfterTheDropInRan", func(t *testing.T) {
				writePeerSetupRecord(t, dirs, peerengine.KeysDropInRevision, "boot-0")
			}, "delta", 42104},
			{"BootEqualToTheRootStepsBoot", func(t *testing.T) {
				setBoot(t, dirs, "boot-2")
				writePeerSetupRecord(t, dirs, peerengine.KeysDropInRevision, "boot-2")
			}, "epsilon", 42105},
			{"RootStepBelowTheDropInAfterABootChange", func(t *testing.T) {
				setBoot(t, dirs, "boot-3")
				writePeerSetupRecord(t, dirs, peerengine.KeysDropInRevision-1, "boot-2")
			}, "zeta", 42106},
			{"NoPeerSetupRecordAfterABootChange", func(t *testing.T) {
				if err := os.Remove(filepath.Join(dirs.SetupRecordDir, netdirs.PeerSetupRecordName)); err != nil {
					t.Fatal(err)
				}
			}, "eta", 42107},
			{"BootDiffersFromTheRevokesAndTheRootStepsAfterTheDropIn", func(t *testing.T) {
				writePeerSetupRecord(t, dirs, peerengine.KeysDropInRevision, "boot-2")
			}, "theta", 42100},
		}
		for _, row := range parkedRows {
			row.prepare(t)
			approve(t, dirs, row.peer, true, hub(row.peer))
			if got := portOf(t, dirs, row.peer); got != row.want {
				t.Errorf("%s: %s's port = %d; want %d", row.name, row.peer, got, row.want)
			}
		}
		approve(t, dirs, "alpha-again", true, hub("again"))
		if got := portOf(t, dirs, "alpha-again"); got != 42101 {
			t.Errorf("alpha-again's port = %d; want alpha's second port 42101, freed with the first", got)
		}

		// Narrowing iota to one hub parks the dropped hub's port in the boot the approval ran in.
		approve(t, dirs, "iota", true, hub("seven"), hub("eight"))
		approve(t, dirs, "iota", true, hub("seven"))
		approve(t, dirs, "kappa", true, hub("nine"))
		if got := portOf(t, dirs, "kappa"); got != 42110 {
			t.Errorf("kappa's port = %d; want 42110, since iota's dropped port 42109 stays parked in the boot of its approval", got)
		}
		setBoot(t, dirs, "boot-4")
		approve(t, dirs, "lambda", true, hub("ten"))
		if got := portOf(t, dirs, "lambda"); got != 42109 {
			t.Errorf("lambda's port = %d; want iota's dropped port 42109 once a boot freed it", got)
		}
	})

	t.Run("ApprovalWithAChangedKeyParksTheOldPortsAndPinsFreshOnes", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, trustedSeed, true)
		approve(t, dirs, "alpha", true, hubOne, hubTwo)
		approve(t, dirs, "beta", true, hubThree)

		if _, _, err := peerengine.Approve(dirs, peerengine.Approval{
			Machine: "home", Peer: "alpha", Token: offerToken(t, "alpha", "home"), Hubs: []string{hubOne, hubTwo}, FarmUser: true,
		}); err != nil {
			t.Fatalf("Approve(alpha, new key) failed: %v", err)
		}
		alpha, _ := readPolicy(t, dirs.PolicyFile).Accepts("alpha")
		want := []peerengine.AcceptedHub{{Origin: hubOne, Port: 42103}, {Origin: hubTwo, Port: 42104}}
		if diff := cmp.Diff(want, alpha.Hubs); diff != "" {
			t.Errorf("alpha's hubs after a key change mismatch (-want +got):\n%s", diff)
		}

		approve(t, dirs, "gamma", true, hubFour)
		if got := portOf(t, dirs, "gamma"); got != 42105 {
			t.Errorf("gamma's port = %d; want 42105, since alpha's old ports 42100 and 42101 stay parked", got)
		}
	})

	t.Run("EntryOfAnEarlierBuildIsFreedByTheRootStepsBootChange", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, trustedSeed, true)
		const earlierRecord = `{"serving_off":false,"peers":[],"revoked":[{"name":"old","ports":[42100],"setup":3}],"setup":3}`
		if err := os.MkdirAll(filepath.Dir(dirs.RecordPath()), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dirs.RecordPath(), []byte(earlierRecord), 0o644); err != nil {
			t.Fatal(err)
		}

		approve(t, dirs, "alpha", true, hubOne)
		if got := portOf(t, dirs, "alpha"); got != 42101 {
			t.Errorf("alpha's port = %d; want 42101, since the earlier entry's port 42100 stays parked with no peer setup record", got)
		}
		writePeerSetupRecord(t, dirs, peerengine.KeysDropInRevision, "boot-1")
		setBoot(t, dirs, "boot-2")
		approve(t, dirs, "beta", true, hubTwo)
		if got := portOf(t, dirs, "beta"); got != 42100 {
			t.Errorf("beta's port = %d; want the earlier entry's port 42100 once the boot changed since the root step", got)
		}
	})

	t.Run("MissingPolicyFileApprovesNoPeer", func(t *testing.T) {
		t.Parallel()
		policy := readPolicy(t, filepath.Join(t.TempDir(), netdirs.FarmPolicyFileName))
		if _, accepted := policy.Accepts("alpha"); accepted {
			t.Error("a missing policy file accepts alpha; want no peer approved")
		}
	})

	t.Run("MissingPolicyDirectoryAwaitsSetupAndLaterVerbWritesWholePolicy", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, trustedSeed, false)
		if write := approve(t, dirs, "alpha", true, hubOne); write != peerengine.PolicyAwaitsSetup {
			t.Fatalf("Approve(alpha) policy write = %v; want PolicyAwaitsSetup", write)
		}
		record, err := peerengine.ReadRecord(dirs)
		if err != nil || len(record.Peers) != 1 {
			t.Fatalf("ReadRecord() = %v, %v; want the approved peer alpha", record, err)
		}

		if err := os.Mkdir(filepath.Dir(dirs.PolicyFile), 0o755); err != nil {
			t.Fatal(err)
		}
		sync := func() os.FileInfo {
			t.Helper()
			if write, err := peerengine.SyncPolicy(dirs, true); err != nil || write != peerengine.PolicyWritten {
				t.Fatalf("SyncPolicy() = %v, %v; want PolicyWritten", write, err)
			}
			info, err := os.Stat(dirs.PolicyFile)
			if err != nil {
				t.Fatal(err)
			}
			return info
		}
		written := sync()
		alpha, accepted := readPolicy(t, dirs.PolicyFile).Accepts("alpha")
		if !accepted || len(alpha.Hubs) != 1 || alpha.Hubs[0].Origin != hubOne {
			t.Errorf("Accepts(alpha) = %v, %v; want the earlier approval of hub one", alpha, accepted)
		}
		// A rewrite renames a new file over the old one.
		if unchanged := sync(); !os.SameFile(written, unchanged) || !unchanged.ModTime().Equal(written.ModTime()) {
			t.Error("SyncPolicy() rewrote a policy file that already matched the record")
		}
	})

	t.Run("OwnUserMachineReadsTheRecordAsItsPolicy", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, trustedSeed, false)
		if _, write, err := peerengine.SetServing(dirs, true, peerengine.ModeOwnUser, false); err != nil || write != peerengine.PolicyInRecord {
			t.Fatalf("SetServing(on, own-user) = %v, %v; want PolicyInRecord", write, err)
		}
		if write := approve(t, dirs, "alpha", false, hubOne); write != peerengine.PolicyInRecord {
			t.Fatalf("Approve(alpha) policy write = %v; want PolicyInRecord", write)
		}
		alpha, accepted := readPolicy(t, dirs.RecordPath()).Accepts("alpha")
		if !accepted || len(alpha.Hubs) != 1 || alpha.Hubs[0].Origin != hubOne || alpha.Slots != 1 {
			t.Errorf("Accepts(alpha) from the record = %v, %v; want hub one with 1 slot", alpha, accepted)
		}
	})

	t.Run("FarmUserMachineThatChoseOwnUserModeStillWritesThePolicyFile", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, trustedSeed, true)
		if _, write, err := peerengine.SetServing(dirs, true, peerengine.ModeOwnUser, true); err != nil || write != peerengine.PolicyWritten {
			t.Fatalf("SetServing(on, own-user) = %v, %v; want PolicyWritten", write, err)
		}
		approve(t, dirs, "alpha", true, hubOne)
		if _, _, err := peerengine.Revoke(dirs, "alpha", true); err != nil {
			t.Fatalf("Revoke(alpha) failed: %v", err)
		}
		if _, _, err := peerengine.SetServing(dirs, false, peerengine.ModeNone, true); err != nil {
			t.Fatalf("SetServing(off) failed: %v", err)
		}

		policy := readPolicy(t, dirs.PolicyFile)
		if _, accepted := policy.Accepts("alpha"); accepted || !policy.ServingOff {
			t.Errorf("policy = %+v; want serving off and alpha no longer accepted", policy)
		}
	})

	t.Run("KeepOffLandsInRecordAndPolicyAndRemovalTakesItOut", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, trustedSeed, true)
		keepOff := func(row string, remove bool) peerengine.Record {
			t.Helper()
			record, write, err := peerengine.SetKeptOff(dirs, row, remove, true)
			if err != nil || write != peerengine.PolicyWritten {
				t.Fatalf("SetKeptOff(%s, remove=%v) = %v, %v; want PolicyWritten", row, remove, write, err)
			}
			return record
		}

		keepOff("go", false)
		keepOff("all", false)
		record := keepOff("go", false)
		if diff := cmp.Diff([]string{"go", "all"}, record.KeptOff); diff != "" {
			t.Errorf("record KeptOff after keeping go and all off mismatch (-want +got):\n%s", diff)
		}
		if diff := cmp.Diff([]string{"go", "all"}, readPolicy(t, dirs.PolicyFile).KeptOff); diff != "" {
			t.Errorf("policy KeptOff mismatch (-want +got):\n%s", diff)
		}

		keepOff("go", true)
		if diff := cmp.Diff([]string{"all"}, readPolicy(t, dirs.PolicyFile).KeptOff); diff != "" {
			t.Errorf("policy KeptOff after removing go mismatch (-want +got):\n%s", diff)
		}
		if _, _, err := peerengine.SetKeptOff(dirs, "go", true, true); err == nil || !strings.Contains(err.Error(), "lym peer list") {
			t.Errorf("SetKeptOff(go, remove) of a row not kept off error = %v; want one naming `lym peer list`", err)
		}
	})

	t.Run("MachineThatOnlySendsWritesNoPolicy", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, trustedSeed, true)
		if write := approve(t, dirs, "alpha", false, hubOne); write != peerengine.PolicyNone {
			t.Fatalf("Approve(alpha) policy write = %v; want PolicyNone", write)
		}
		if _, err := os.Stat(dirs.PolicyFile); !os.IsNotExist(err) {
			t.Errorf("stat policy file error = %v; want it absent", err)
		}
	})
}

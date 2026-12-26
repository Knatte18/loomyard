// pending_test.go covers what a sighting does to the record and to the keys discovery marked,
// what blocking or forgetting a relay drops, and how hubs in offers and in a peer's word are checked.

package peerengine_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestLearningAPeerFollowsItsProvenKey(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	const (
		keyA  = "ssh-ed25519 AAAAa"
		keyB  = "ssh-ed25519 AAAAb"
		nodeA = "node-a"
		nodeB = "node-b"
	)
	// entry returns the peer entry of name, with key behind node.
	entry := func(name, key, node string, proven bool) peerengine.Peer {
		return peerengine.Peer{
			Name: name, PublicKey: key, KeyFile: "peer-" + name, Hubs: []peerengine.AcceptedHub{}, Node: node, Proven: proven,
		}
	}
	// bound returns peer with both of the join's flags on it.
	bound := func(peer peerengine.Peer) peerengine.Peer {
		peer.Farmed, peer.TrustOrch = true, true
		return peer
	}
	sighting := func(name, key, node string, vouched bool) peerengine.Sighting {
		return peerengine.Sighting{Name: name, PublicKey: key, NodeID: node, Vouched: vouched}
	}
	var full []peerengine.Peer
	for i := range 64 {
		full = append(full, entry(fmt.Sprintf("m%d", i), fmt.Sprintf("ssh-ed25519 AAAA%d", i), "", true))
	}
	blocked := []peerengine.BlockedPeer{{Name: "alpha", PublicKey: keyA, NodeID: nodeA}}
	// keyLinked is a key that parses, which a key line needs.
	keyLinked := peerWord(t, "alpha").PublicKey
	// overSSH returns peer with a link over SSH both ways.
	overSSH := func(peer peerengine.Peer) peerengine.Peer {
		peer.SSHLink = peerengine.SSHLink{Destination: "operator@alpha.lan", Admitted: true}
		return peer
	}
	rekeyed := entry("alpha", keyB, nodeA, true)
	rekeyed.Unbound = []string{"--farm-for", "--trust-orch"}
	relay := entry("relay", "ssh-ed25519 AAAArelay", "node-relay", true)
	// introduced returns the sighting of a machine that the peer called relay brought here.
	introduced := func(name, key string) peerengine.Sighting {
		return peerengine.Sighting{Name: name, PublicKey: key, Relay: "relay"}
	}
	// via returns peer as one that relay reaches.
	via := func(peer peerengine.Peer) peerengine.Peer {
		peer.Via = []string{"relay"}
		return peer
	}

	rows := []struct {
		name     string
		held     []peerengine.Peer
		blocked  []peerengine.BlockedPeer
		sighting peerengine.Sighting
		want     peerengine.Learned
		// wantPeers are the entries afterwards, nil for those the row holds.
		wantPeers []peerengine.Peer
		// linked gives the machine a key line and a confirmed host key for alpha, which must end under the new name alone.
		linked bool
	}{
		{"AVouchedMachineIsAdded", nil, nil, sighting("alpha", keyA, nodeA, true),
			peerengine.Learned{Name: "alpha"}, []peerengine.Peer{entry("alpha", keyA, nodeA, true)}, false},
		{"AMachineTheTailnetDoesNotVouchForIsNotAdded", nil, nil, sighting("alpha", keyA, nodeA, false),
			peerengine.Learned{Verdict: peerengine.LearnUnlearned}, nil, false},
		{"ABlockedKeyIsRefusedUnderAnyName", nil, blocked, sighting("beta", keyA, nodeB, true),
			peerengine.Learned{Verdict: peerengine.LearnBlockedKey}, nil, false},
		{"ABlockedNodeIsRefusedUnderANewNameAndKey", nil, blocked, sighting("beta", keyB, nodeA, true),
			peerengine.Learned{Verdict: peerengine.LearnBlocked}, nil, false},
		{"ABlockedNameIsRefused", nil, blocked, sighting("alpha", keyB, nodeB, true),
			peerengine.Learned{Verdict: peerengine.LearnBlocked}, nil, false},
		{"ABlockWithNoNodeIDLeavesAPeerWithNoneAdmitted", []peerengine.Peer{entry("beta", keyB, "", true)},
			[]peerengine.BlockedPeer{{Name: "alpha"}}, sighting("beta", keyB, "", false),
			peerengine.Learned{Name: "beta"}, nil, false},
		{"AHeldKeyBecomesProvenAndTakesAMissingNodeID", []peerengine.Peer{entry("alpha", keyA, "", false)}, nil,
			sighting("alpha", keyA, nodeA, true), peerengine.Learned{Name: "alpha"},
			[]peerengine.Peer{entry("alpha", keyA, nodeA, true)}, false},
		{"ASightingTheTailnetDoesNotVouchForGivesNoNodeID", []peerengine.Peer{entry("alpha", keyA, "", false)}, nil,
			sighting("alpha", keyA, nodeA, false), peerengine.Learned{Name: "alpha"},
			[]peerengine.Peer{entry("alpha", keyA, "", true)}, false},
		{"AHeldKeyTakesItsNewName", []peerengine.Peer{overSSH(bound(entry("alpha", keyLinked, nodeA, true)))}, nil,
			sighting("gamma", keyLinked, nodeA, true), peerengine.Learned{Name: "gamma"},
			[]peerengine.Peer{overSSH(bound(entry("gamma", keyLinked, nodeA, true)))}, true},
		{"AProvenNameRefusesAnotherKey", []peerengine.Peer{entry("alpha", keyA, nodeA, true)}, nil,
			sighting("alpha", keyB, nodeA, true), peerengine.Learned{Verdict: peerengine.LearnNameHeld}, nil, false},
		{"AnUnprovenEntryTakesANewKeyFromItsNodeAndLosesItsJoinFlags", []peerengine.Peer{bound(entry("alpha", keyA, nodeA, false))}, nil,
			sighting("alpha", keyB, nodeA, false), peerengine.Learned{Name: "alpha"}, []peerengine.Peer{rekeyed}, false},
		{"AnUnprovenEntryRefusesANewKeyFromAnotherNode", []peerengine.Peer{entry("alpha", keyA, nodeA, false)}, nil,
			sighting("alpha", keyB, nodeB, true), peerengine.Learned{Verdict: peerengine.LearnNameHeld}, nil, false},
		{"ASixtyFifthMachineIsRefused", full, nil, sighting("late", keyA, nodeA, true),
			peerengine.Learned{Verdict: peerengine.LearnFull}, nil, false},
		{"AMachineAHeldRelayIntroducedIsAddedWithItsRelay", []peerengine.Peer{relay}, nil, introduced("alpha", keyA),
			peerengine.Learned{Name: "alpha"}, []peerengine.Peer{relay, via(entry("alpha", keyA, "", true))}, false},
		{"AKnownMachineARelayIntroducedKeepsItsName", []peerengine.Peer{relay, entry("alpha", keyA, nodeA, true)}, nil,
			introduced("gamma", keyA), peerengine.Learned{Name: "alpha"},
			[]peerengine.Peer{relay, via(entry("alpha", keyA, nodeA, true))}, false},
		{"AKnownNameRefusesAnotherKeyFromARelay", []peerengine.Peer{relay, entry("alpha", keyA, nodeA, true)}, nil,
			introduced("alpha", keyB), peerengine.Learned{Verdict: peerengine.LearnNameHeld}, nil, false},
		{"ABlockHoldsForAMachineARelayIntroduced", []peerengine.Peer{relay}, blocked, introduced("alpha", keyB),
			peerengine.Learned{Verdict: peerengine.LearnBlocked}, nil, false},
		{"ARelayThatIsNoPeerAddsNoMachine", nil, nil, introduced("alpha", keyA),
			peerengine.Learned{Verdict: peerengine.LearnUnlearned}, nil, false},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			dirs := machineDirs(t, 0, false)
			for _, peer := range row.held {
				if _, err := peerengine.DiscoveryKey(dirs, peer.Name, start); err != nil {
					t.Fatalf("DiscoveryKey(%s) failed: %v", peer.Name, err)
				}
			}
			// An entry not yet proven is what a join leaves of a machine it only asked.
			if len(row.held) == 1 && !row.held[0].Proven {
				held := row.held[0]
				request := peerengine.JoinRequest{Found: []peerengine.Sighting{sighting(held.Name, held.PublicKey, held.Node, true)}}
				if held.Farmed {
					request.FarmFor = &peerengine.FarmFor{Machines: []string{held.Name}}
					request.TrustOrch = &[]string{held.Name}
				}
				join(t, dirs, request)
			} else {
				data, err := json.Marshal(peerengine.Record{Joined: row.linked, Peers: row.held, Blocked: row.blocked})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Dir(dirs.RecordPath()), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(dirs.RecordPath(), data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if row.linked {
				dirs.Lym, dirs.AuthorizedKeys = "/opt/operator/lym", filepath.Join(t.TempDir(), "authorized_keys")
				if err := peerengine.SyncLinkLine(dirs, "alpha"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(dirs.HostKeyPath("alpha"), []byte("alpha.lan ssh-ed25519 AAAAhost\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			got, err := peerengine.LearnPeer(dirs, row.sighting, false)

			if err != nil || got != row.want {
				t.Fatalf("LearnPeer() = %+v, %v; want %+v", got, err, row.want)
			}
			record, err := peerengine.ReadRecord(dirs)
			if err != nil {
				t.Fatal(err)
			}
			want := row.wantPeers
			if want == nil {
				want = row.held
			}
			if diff := cmp.Diff(want, record.Peers); diff != "" {
				t.Errorf("peers mismatch (-want +got):\n%s", diff)
			}
			if !row.linked {
				return
			}
			keys, err := os.ReadFile(dirs.AuthorizedKeys)
			if err != nil || strings.Count(string(keys), "\n") != 1 || !strings.HasSuffix(string(keys), " lym-peer-gamma\n") {
				t.Errorf("authorized keys = %q, %v; want the line of gamma alone", keys, err)
			}
			hostKeys, err := filepath.Glob(dirs.HostKeyPath("*"))
			if diff := cmp.Diff([]string{dirs.HostKeyPath("gamma")}, hostKeys); err != nil || diff != "" {
				t.Errorf("host key files mismatch, %v (-want +got):\n%s", err, diff)
			}
		})
	}

	t.Run("ABlockedOrForgottenRelayTakesThePeersKnownThroughItAlone", func(t *testing.T) {
		t.Parallel()
		both := via(entry("both", "ssh-ed25519 AAAAboth", "", true))
		both.Via = append(both.Via, "second")
		second := entry("second", "ssh-ed25519 AAAAsecond", nodeB, true)
		bothLeft := both
		bothLeft.Via = []string{"second"}
		held := []peerengine.Peer{relay, second, via(entry("alone", keyA, "", true)), via(entry("direct", keyB, nodeA, true)), both}
		direct := entry("direct", keyB, nodeA, true)
		direct.Via = []string{}
		drops := map[string]func(peerengine.Dirs, string, bool) (peerengine.Dropped, peerengine.PolicyWrite, error){
			"BlockPeer": peerengine.BlockPeer, "ForgetPeer": peerengine.ForgetPeer,
		}
		for name, drop := range drops {
			dirs := machineDirs(t, 0, false)
			data, err := json.Marshal(peerengine.Record{Joined: true, Peers: held})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(dirs.RecordPath()), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(dirs.RecordPath(), data, 0o600); err != nil {
				t.Fatal(err)
			}

			dropped, _, err := drop(dirs, "relay", false)

			if diff := cmp.Diff([]string{"alone"}, dropped.Relayed); err != nil || diff != "" {
				t.Errorf("%s(relay) error = %v, relayed peers mismatch (-want +got):\n%s", name, err, diff)
			}
			record, err := peerengine.ReadRecord(dirs)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff([]peerengine.Peer{second, direct, bothLeft}, record.Peers, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("peers after %s(relay) mismatch (-want +got):\n%s", name, diff)
			}
		}
	})

	t.Run("ARenameWhosePolicyWriteFailsKeepsTheKeysUnderTheOldName", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, 0, true)
		if _, err := peerengine.DiscoveryKey(dirs, "alpha", start); err != nil {
			t.Fatalf("DiscoveryKey() failed: %v", err)
		}
		if _, err := peerengine.LearnPeer(dirs, sighting("alpha", keyLinked, nodeA, true), false); err != nil {
			t.Fatalf("LearnPeer() failed: %v", err)
		}
		if err := os.WriteFile(dirs.HostKeyPath("alpha"), []byte("alpha.lan ssh-ed25519 AAAAhost\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		// A directory where the policy file goes fails the policy's write.
		if err := os.Mkdir(dirs.PolicyFile, 0o755); err != nil {
			t.Fatal(err)
		}

		_, err := peerengine.LearnPeer(dirs, sighting("gamma", keyLinked, nodeA, true), true)

		if err == nil {
			t.Fatal("LearnPeer() succeeded; want the failed policy write")
		}
		for _, file := range []string{dirs.KeyPath("alpha"), dirs.HostKeyPath("alpha")} {
			if _, err := os.Stat(file); err != nil {
				t.Errorf("Stat() = %v; want the old name's file kept", err)
			}
		}
	})

	t.Run("CallersThatAreNotLearnedLeaveABoundedNumberOfKeysAndPushOutNoPeers", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, 0, false)
		mark := func(peer string) {
			if _, err := peerengine.DiscoveryKey(dirs, peer, start); err != nil {
				t.Fatalf("DiscoveryKey(%s) failed: %v", peer, err)
			}
		}
		prove := func(peer, key string, vouched bool) {
			mark(peer)
			if _, err := peerengine.LearnPeer(dirs, sighting(peer, key, "", vouched), false); err != nil {
				t.Fatalf("LearnPeer(%s) failed: %v", peer, err)
			}
		}
		prove("known", keyB, true)
		prove("proved", keyA, false)
		mark("unused")
		for i := range 256 {
			mark(fmt.Sprintf("filler%d", i))
		}

		left, err := filepath.Glob(dirs.KeyPath("unused") + "*")
		if err != nil || len(left) != 0 {
			t.Errorf("files of the oldest unused key = %v, %v; want none", left, err)
		}
		for _, peer := range []string{"proved", "filler0"} {
			if _, err := os.Stat(dirs.KeyPath(peer)); err != nil {
				t.Errorf("key for peer %s: %v; want it kept", peer, err)
			}
		}

		for i := range 256 {
			prove(fmt.Sprintf("caller%d", i), keyA, false)
		}

		left, err = filepath.Glob(dirs.KeyPath("proved") + "*")
		if err != nil || len(left) != 0 {
			t.Errorf("files of the key proved longest ago = %v, %v; want none", left, err)
		}
		for _, peer := range []string{"known", "caller0"} {
			if _, err := os.Stat(dirs.KeyPath(peer)); err != nil {
				t.Errorf("key for peer %s: %v; want it kept", peer, err)
			}
		}
		// The known peer's key, 256 proved ones, and the fillers left once the last caller's key counted as proved.
		if keys, err := filepath.Glob(dirs.KeyPath("*") + ".pub"); err != nil || len(keys) != 1+256+255 {
			t.Errorf("keys kept = %d, %v; want 512", len(keys), err)
		}
	})

	t.Run("APackageNameThatIsNoNameIsRefusedInWhatAPeerSays", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, 0, false)
		if _, err := peerengine.LearnPeer(dirs, sighting("alpha", keyA, nodeA, true), false); err != nil {
			t.Fatalf("LearnPeer() failed: %v", err)
		}

		word := peerengine.Offer{Hubs: []peerengine.OfferHub{{Origin: hubOne, Packages: []string{"git;reboot"}}}}
		_, err := peerengine.RecordPeerWord(dirs, "alpha", word, false)

		if err == nil || !strings.Contains(err.Error(), "alpha") {
			t.Errorf("RecordPeerWord() error = %v; want a refusal naming machine alpha", err)
		}
		if record, err := peerengine.ReadRecord(dirs); err != nil || len(record.Peers[0].Hubs) != 0 {
			t.Errorf("ReadRecord() = %+v, %v; want no hub taken", record, err)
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

	t.Run("TokenOfAnotherFormatIsRefused", func(t *testing.T) {
		t.Parallel()
		if _, err := peerengine.ReadOffer("nonsense"); err == nil || !strings.Contains(err.Error(), "lym peer start") {
			t.Fatalf("ReadOffer() error = %v; want a refusal naming `lym peer start`", err)
		}
	})
}

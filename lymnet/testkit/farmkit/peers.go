// peers.go writes the peer records and policy files of tests through the peer link's own writers.

package farmkit

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/netkit"
)

// FarmPeer is the name the kit's pairing gives the farm machine, which a sender's record holds it under.
const FarmPeer = "rig-farm"

// senderName is the name of this machine in what the kit's peers say of themselves.
const senderName = "sender"

// releaseSeed seeds the release key that both ends of the kit's links trust.
const releaseSeed = 1

// LinkPeer links the machine of dirs with the machine that says word of itself.
// It links them as a proven connection from a node the tailnet lists would.
// The record then holds word, and the authorized keys file that dirs names matches it.
func LinkPeer(t testing.TB, dirs peerengine.Dirs, farmUser bool, word peerengine.Offer) {
	t.Helper()
	learned, err := peerengine.LearnPeer(dirs, peerengine.Sighting{
		Name: word.Machine, PublicKey: word.PublicKey, NodeID: "node-" + word.Machine, Vouched: true,
	}, farmUser)
	if err != nil {
		t.Fatal(err)
	}
	if learned.Verdict != peerengine.LearnAdmitted {
		t.Fatalf("LearnPeer(%s) verdict = %d; want the machine admitted", word.Machine, learned.Verdict)
	}
	if _, err := peerengine.RecordPeerWord(dirs, learned.Name, word, farmUser); err != nil {
		t.Fatal(err)
	}
	if err := peerengine.SyncLinkLine(dirs, learned.Name); err != nil {
		t.Fatal(err)
	}
}

// WriteSenderRecord makes the peer record under the lym state directory stateDir hold peers and no other.
// A machine that has not joined is joined first, to send and to run tier runs for every linked sender.
// Of each peer it takes the name, the SSH destination, the mode and the hubs' origins.
func WriteSenderRecord(t testing.TB, stateDir string, peers ...peerengine.Peer) {
	t.Helper()
	words := make([]peerengine.Offer, len(peers))
	for i, peer := range peers {
		words[i] = peerengine.Offer{Machine: peer.Name, SSH: peer.SSH, Mode: peer.Mode}
		for _, hub := range peer.Hubs {
			words[i].Hubs = append(words[i].Hubs, peerengine.OfferHub{Origin: hub.Origin})
		}
	}
	setPeers(t, peerDirs(t, stateDir, ""), false, words)
}

// SetupSSHD returns what the peer setup script of dirs, which peerengine.WriteRootSteps wrote, holds for sshd:
// the sshd drop-in, the keys wrapper and the farm user's login.
func SetupSSHD(t testing.TB, dirs peerengine.Dirs) (settings, keysCommand, login string) {
	t.Helper()
	script, err := os.ReadFile(dirs.SetupScriptPath())
	if err != nil {
		t.Fatal(err)
	}
	// word returns the text of the quoted word that the script prints into redirect.
	word := func(text, redirect string) string {
		const printed = "\nprintf '%s' '"
		before, _, found := strings.Cut(text, "' "+redirect)
		start := strings.LastIndex(before, printed)
		if !found || start < 0 {
			t.Fatalf("the setup script prints nothing into %s:\n%s", redirect, script)
		}
		return strings.ReplaceAll(before[start+len(printed):], `'\''`, "'")
	}
	_, loginStep, _ := strings.Cut(string(script), "install -d -o root -g root -m 0755 "+netdirs.FarmLoginDir+"\n")
	// The keys wrapper's steps follow the login's.
	_, keysStep, found := strings.Cut(loginStep, "mv -f \"$file\" "+path.Join(netdirs.FarmLoginDir, netdirs.FarmLoginName)+"\n")
	if !found {
		t.Fatalf("the setup script writes no keys wrapper after the login:\n%s", script)
	}
	return word(string(script), ">/etc/ssh/sshd_config.d/10-lymfarm.conf"), word(keysStep, `>"$file"`), word(loginStep, `>"$file"`)
}

// writePolicyThroughRecord makes the policy file at path state policy, through a record kept beside it.
func writePolicyThroughRecord(t testing.TB, path string, policy peerengine.Policy) {
	t.Helper()
	dirs := peerDirs(t, path+".record", path)
	words := make([]peerengine.Offer, len(policy.Peers))
	for i, peer := range policy.Peers {
		words[i] = peerengine.Offer{Machine: peer.Name, Mode: peerengine.ModeFarmUser}
		for _, hub := range peer.Hubs {
			words[i].Hubs = append(words[i].Hubs, peerengine.OfferHub{Origin: hub.Origin})
		}
	}
	setPeers(t, dirs, true, words)
	join(t, dirs, peerengine.JoinRequest{FarmFor: &peerengine.FarmFor{All: !policy.ServingOff}, Slots: policy.Slots, FarmUser: true})
	setKeptOff(t, dirs, policy.KeptOff)
}

// setKeptOff makes the record keep the rows of keptOff off and no other.
func setKeptOff(t testing.TB, dirs peerengine.Dirs, keptOff []string) {
	t.Helper()
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range record.KeptOff {
		if slices.Contains(keptOff, row) {
			continue
		}
		if _, _, err := peerengine.SetKeptOff(dirs, row, true, true); err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range keptOff {
		if _, _, err := peerengine.SetKeptOff(dirs, row, false, true); err != nil {
			t.Fatal(err)
		}
	}
}

// peerDirs returns the directories of a machine whose record lies under stateDir and whose policy file is policyFile.
// Its release key lies apart from stateDir, so no program that runs on that state directory signs with it.
func peerDirs(t testing.TB, stateDir, policyFile string) peerengine.Dirs {
	t.Helper()
	keys := t.TempDir()
	release := lymrelease.Dirs{State: keys, Credential: filepath.Join(keys, netdirs.CredentialDirName)}
	netkit.OwnKey(t, lymrelease.Machine{Dirs: release}, netkit.Signer(releaseSeed))
	return peerengine.Dirs{Release: release, State: stateDir, PolicyFile: policyFile}
}

// join joins the machine of dirs, or changes its join, as request names.
func join(t testing.TB, dirs peerengine.Dirs, request peerengine.JoinRequest) {
	t.Helper()
	if _, err := peerengine.Join(dirs, request); err != nil {
		t.Fatal(err)
	}
}

// setPeers joins a machine that has not joined, to send and to run tier runs for every linked sender.
// It then forgets every peer of the record that words does not name, and links the machine of each word.
// A peer the record holds under the same name and destination keeps its key and its ports.
// A peer the record lacks, or holds at another destination, is linked under a new key.
func setPeers(t testing.TB, dirs peerengine.Dirs, farmUser bool, words []peerengine.Offer) {
	t.Helper()
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		t.Fatal(err)
	}
	if !record.Joined {
		send := true
		join(t, dirs, peerengine.JoinRequest{Send: &send, FarmFor: &peerengine.FarmFor{All: true}, FarmUser: farmUser})
		// The first join removes every peer, so the record holds none to keep.
		record.Peers = nil
	}
	same := func(word peerengine.Offer, held peerengine.Peer) bool {
		return word.Machine == held.Name && word.SSH == held.SSH
	}
	for _, held := range record.Peers {
		if slices.ContainsFunc(words, func(word peerengine.Offer) bool { return same(word, held) }) {
			continue
		}
		if _, _, err := peerengine.ForgetPeer(dirs, held.Name, farmUser); err != nil {
			t.Fatal(err)
		}
	}
	for _, word := range words {
		if index := slices.IndexFunc(record.Peers, func(held peerengine.Peer) bool { return same(word, held) }); index >= 0 {
			word.PublicKey = record.Peers[index].PublicKey
		} else {
			made, err := peerengine.BuildOffer(peerDirs(t, t.TempDir(), ""), peerengine.OfferRequest{Machine: word.Machine, Peer: senderName})
			if err != nil {
				t.Fatal(err)
			}
			word.PublicKey = made.PublicKey
		}
		word.Send, word.Farms = true, true
		LinkPeer(t, dirs, farmUser, word)
	}
}

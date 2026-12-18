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

// FarmPeer is the name the kit's pairing gives the farm machine, which a sender's record approves it under.
const FarmPeer = "rig-farm"

// senderName is the name of the approving machine in the offers the kit makes.
const senderName = "sender"

// releaseSeed seeds the release key that both ends of the kit's offers trust.
const releaseSeed = 1

// WriteSenderRecord makes the peer record under the lym state directory stateDir approve peers and no other.
// Of each peer it takes the name, the SSH destination, the mode, the hubs' origins and the slot cap.
func WriteSenderRecord(t testing.TB, stateDir string, peers ...peerengine.Peer) {
	t.Helper()
	approvals := make([]kitApproval, len(peers))
	for i, peer := range peers {
		approvals[i] = kitApproval{name: peer.Name, ssh: peer.SSH, mode: peer.Mode, slots: peer.Slots}
		for _, hub := range peer.Hubs {
			approvals[i].hubs = append(approvals[i].hubs, hub.Origin)
		}
	}
	setPeers(t, peerDirs(t, stateDir, ""), false, approvals)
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
	approvals := make([]kitApproval, len(policy.Peers))
	for i, peer := range policy.Peers {
		approvals[i] = kitApproval{name: peer.Name, mode: peerengine.ModeFarmUser, slots: peer.Slots}
		for _, hub := range peer.Hubs {
			approvals[i].hubs = append(approvals[i].hubs, hub.Origin)
		}
	}
	setPeers(t, dirs, true, approvals)
	if _, _, err := peerengine.SetServing(dirs, !policy.ServingOff, peerengine.ModeFarmUser, true); err != nil {
		t.Fatal(err)
	}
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

// kitApproval is one peer a record of the kit approves.
type kitApproval struct {
	name, ssh string
	mode      peerengine.Mode
	hubs      []string
	slots     int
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

// setPeers revokes every peer of the record that approvals does not name, then approves each of approvals.
// A peer the record holds under the same name and destination is approved again with no token.
// It keeps its key and its ports.
// A peer the record lacks, or holds at another destination, is approved by an offer.
func setPeers(t testing.TB, dirs peerengine.Dirs, farmUser bool, approvals []kitApproval) {
	t.Helper()
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		t.Fatal(err)
	}
	approves := func(approval kitApproval, held peerengine.Peer) bool {
		return approval.name == held.Name && approval.ssh == held.SSH
	}
	for _, held := range record.Peers {
		if slices.ContainsFunc(approvals, func(approval kitApproval) bool { return approves(approval, held) }) {
			continue
		}
		if _, _, err := peerengine.Revoke(dirs, held.Name, farmUser); err != nil {
			t.Fatal(err)
		}
	}
	for _, approval := range approvals {
		var token string
		if !slices.ContainsFunc(record.Peers, func(held peerengine.Peer) bool { return approves(approval, held) }) {
			var err error
			token, err = peerengine.MakeOffer(peerDirs(t, t.TempDir(), ""), peerengine.OfferRequest{
				Machine: approval.name, Peer: senderName, SSH: approval.ssh, Mode: approval.mode,
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		if _, _, err := peerengine.Approve(dirs, peerengine.Approval{
			Machine: senderName, Peer: approval.name, Token: token, Hubs: approval.hubs, Slots: approval.slots, FarmUser: farmUser,
		}); err != nil {
			t.Fatal(err)
		}
	}
}

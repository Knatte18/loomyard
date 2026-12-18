// peerengine_test.go covers the offer token's trip into an approving record and the policy file's upkeep.

package peerengine_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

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
		Release:    lymrelease.Dirs{State: state, Credential: filepath.Join(state, netdirs.CredentialDirName)},
		State:      state,
		PolicyFile: filepath.Join(policyDir, netdirs.FarmPolicyFileName),
	}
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

	t.Run("MachineTrustingNoKeyRefusesBothVerbs", func(t *testing.T) {
		t.Parallel()
		token := offerToken(t, "alpha", "beta")
		bare := machineDirs(t, 0, false)
		_, offerErr := peerengine.MakeOffer(bare, peerengine.OfferRequest{Machine: "beta", Peer: "alpha"})
		_, _, approveErr := peerengine.Approve(bare, peerengine.Approval{
			Machine: "beta", Peer: "alpha", Token: token, Hubs: []string{hubOne},
		})
		for name, err := range map[string]error{"MakeOffer": offerErr, "Approve": approveErr} {
			if err == nil || !strings.Contains(err.Error(), "lym machine release trust") {
				t.Errorf("%s() error = %v; want a refusal naming `lym machine release trust`", name, err)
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

func TestPolicyFileFollowsEveryChange(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	approve := func(t *testing.T, dirs peerengine.Dirs, peer string, farmUser bool, hubs ...string) peerengine.PolicyWrite {
		t.Helper()
		_, write, err := peerengine.Approve(dirs, peerengine.Approval{
			Machine: "home", Peer: peer, Token: offerToken(t, peer, "home"), Hubs: hubs, FarmUser: farmUser,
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
	revision := func(t *testing.T, dirs peerengine.Dirs) int {
		t.Helper()
		record, err := peerengine.ReadRecord(dirs)
		if err != nil {
			t.Fatalf("ReadRecord() failed: %v", err)
		}
		return record.Setup
	}
	writeApplied := func(t *testing.T, dirs peerengine.Dirs, applied int) {
		t.Helper()
		file := filepath.Join(filepath.Dir(dirs.PolicyFile), netdirs.PeerSetupAppliedName)
		if err := os.WriteFile(file, []byte(strconv.Itoa(applied)+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	portOf := func(t *testing.T, dirs peerengine.Dirs, peer string) int {
		t.Helper()
		entry, accepted := readPolicy(t, dirs.PolicyFile).Accepts(peer)
		if !accepted || len(entry.Hubs) == 0 {
			t.Fatalf("Accepts(%s) = %v, %v; want a peer with a hub", peer, entry, accepted)
		}
		return entry.Hubs[0].Port
	}

	t.Run("FarmUserMachineKeepsPolicyThroughApproveServeAndRevoke", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, trustedSeed, true)

		if write := approve(t, dirs, "alpha", true, hubOne, hubTwo); write != peerengine.PolicyWritten {
			t.Fatalf("Approve(alpha) policy write = %v; want PolicyWritten", write)
		}
		want := peerengine.Policy{Peers: []peerengine.PolicyPeer{{
			Name:  "alpha",
			Hubs:  []peerengine.AcceptedHub{{Origin: hubOne, Port: 42100}, {Origin: hubTwo, Port: 42101}},
			Slots: 1,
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

		if _, write, err := peerengine.SetServing(dirs, false, peerengine.ModeFarmUser, true); err != nil || write != peerengine.PolicyWritten {
			t.Fatalf("SetServing(off) = %v, %v; want PolicyWritten", write, err)
		}
		if !readPolicy(t, dirs.PolicyFile).ServingOff {
			t.Error("policy after serve off has ServingOff false; want true")
		}

		beforeRevoke := revision(t, dirs)
		if _, _, err := peerengine.Revoke(dirs, "alpha", true); err != nil {
			t.Fatalf("Revoke(alpha) failed: %v", err)
		}
		policy = readPolicy(t, dirs.PolicyFile)
		if _, accepted := policy.Accepts("alpha"); accepted {
			t.Error("policy still accepts alpha after its revoke")
		}

		approve(t, dirs, "gamma", true, hubFour)
		gamma, _ := readPolicy(t, dirs.PolicyFile).Accepts("gamma")
		if len(gamma.Hubs) != 1 || gamma.Hubs[0].Port != 42103 {
			t.Errorf("gamma's hubs = %v; want hub four pinned to 42103, since alpha's ports stay out of reach", gamma.Hubs)
		}

		// A script of the revision before alpha's revoke still holds alpha's key line.
		writeApplied(t, dirs, beforeRevoke)
		approve(t, dirs, "delta", true, hub("five"))
		if got := portOf(t, dirs, "delta"); got != 42104 {
			t.Errorf("delta's port = %d; want 42104, since alpha's ports stay held for a script before its revoke", got)
		}

		writeApplied(t, dirs, revision(t, dirs))
		approve(t, dirs, "epsilon", true, hub("six"))
		if got := portOf(t, dirs, "epsilon"); got != 42100 {
			t.Errorf("epsilon's port = %d; want alpha's lowest port 42100, freed by a script of the current revision", got)
		}

		// Narrowing eta to one hub leaves the dropped hub's port in the applied key line.
		approve(t, dirs, "eta", true, hub("seven"), hub("eight"))
		approve(t, dirs, "eta", true, hub("seven"))
		approve(t, dirs, "theta", true, hub("nine"))
		if got := portOf(t, dirs, "theta"); got != 42106 {
			t.Errorf("theta's port = %d; want 42106, since eta's dropped port 42105 stays held until its approval's revision is written", got)
		}
		writeApplied(t, dirs, revision(t, dirs))
		approve(t, dirs, "iota", true, hub("ten"))
		if got := portOf(t, dirs, "iota"); got != 42105 {
			t.Errorf("iota's port = %d; want eta's dropped port 42105 once a script of that approval's revision ran", got)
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
		if _, write, err := peerengine.SetServing(dirs, true, peerengine.ModeFarmUser, true); err != nil || write != peerengine.PolicyWritten {
			t.Fatalf("SetServing(on) = %v, %v; want PolicyWritten", write, err)
		}
		alpha, accepted := readPolicy(t, dirs.PolicyFile).Accepts("alpha")
		if !accepted || len(alpha.Hubs) != 1 || alpha.Hubs[0].Origin != hubOne {
			t.Errorf("Accepts(alpha) = %v, %v; want the earlier approval of hub one", alpha, accepted)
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

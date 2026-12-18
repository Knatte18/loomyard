// peerservice_test.go checks that the peer service keeps the policy file in step with the peer record.

package farmserve_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// peerServiceBound bounds each wait of the peer service test.
const peerServiceBound = 30 * time.Second

// peerServiceMachine returns the peer directories of a machine of its own that trusts the tests' release key.
func peerServiceMachine(t *testing.T) peerengine.Dirs {
	t.Helper()
	keys := t.TempDir()
	release := lymrelease.Dirs{State: keys, Credential: filepath.Join(keys, netdirs.CredentialDirName)}
	netkit.OwnKey(t, lymrelease.Machine{Dirs: release}, netkit.Signer(1))
	return peerengine.Dirs{Release: release, State: t.TempDir()}
}

// approveWithoutPolicy approves peer for hub on the farm machine of farm, with a policy directory that never exists.
// Only the record takes the approval, so a policy file that follows it is the peer service's.
func approveWithoutPolicy(t *testing.T, farm peerengine.Dirs, peer, hub string) {
	t.Helper()
	sender := peerServiceMachine(t)
	token, err := peerengine.MakeOffer(sender, peerengine.OfferRequest{Machine: peer, Peer: "farm", Mode: peerengine.ModeNone})
	if err != nil {
		t.Fatal(err)
	}
	farm.PolicyFile = filepath.Join(t.TempDir(), "missing", netdirs.FarmPolicyFileName)
	if _, _, err := peerengine.Approve(farm, peerengine.Approval{
		Machine: "farm", Peer: peer, Token: token, Hubs: []string{hub}, FarmUser: true,
	}); err != nil {
		t.Fatal(err)
	}
}

// awaitPolicyApproving waits until the policy file at path approves every peer of peers.
func awaitPolicyApproving(t *testing.T, path string, peers ...string) {
	t.Helper()
	deadline := time.Now().Add(peerServiceBound)
	for {
		policy, err := peerengine.ReadPolicy(path)
		approved := err == nil
		for _, peer := range peers {
			if _, ok := policy.Accepts(peer); !ok {
				approved = false
			}
		}
		if approved {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the policy at %s does not approve %v; last read error: %v", path, peers, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestThePeerServiceWritesThePolicyOnceItsDirectoryExists(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	const recheck = time.Hour
	farm := peerServiceMachine(t)
	policyDir := filepath.Join(t.TempDir(), "policy")
	farm.PolicyFile = filepath.Join(policyDir, netdirs.FarmPolicyFileName)
	approveWithoutPolicy(t, farm, "alpha", "git@example.com:org/one.git")

	// The service arms its recheck after each sync, so a receive on armed says a sync ended.
	// Every other wait, the second between two syncs, is over at once.
	armed := make(chan struct{}, 64)
	recheckFired := make(chan time.Time)
	after := func(wait time.Duration) <-chan time.Time {
		if wait != recheck {
			fired := make(chan time.Time, 1)
			fired <- time.Time{}
			return fired
		}
		select {
		case armed <- struct{}{}:
		default:
		}
		return recheckFired
	}
	service := farmserve.PeerService{Dirs: farm, FarmUser: func() bool { return true }, Recheck: recheck, After: after}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- farmserve.RunPeerService(ctx, service) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-stopped:
			if err != nil {
				t.Errorf("RunPeerService() = %v after its context ended; want nil", err)
			}
		case <-time.After(peerServiceBound):
			t.Error("RunPeerService did not return after its context ended")
		}
	})

	select {
	case <-armed:
	case <-time.After(peerServiceBound):
		t.Fatal("the peer service made no sync")
	}
	if _, err := os.Stat(policyDir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Stat(%s) = %v; want the policy directory missing", policyDir, err)
	}
	if err := farmserve.RunPeerService(context.Background(), service); !errors.Is(err, farmserve.ErrRunning) {
		t.Errorf("a second RunPeerService = %v; want ErrRunning", err)
	}

	if err := os.Mkdir(policyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	recheckFired <- time.Time{}
	awaitPolicyApproving(t, farm.PolicyFile, "alpha")

	approveWithoutPolicy(t, farm, "beta", "git@example.com:org/two.git")
	recheckFired <- time.Time{}
	awaitPolicyApproving(t, farm.PolicyFile, "alpha", "beta")
}

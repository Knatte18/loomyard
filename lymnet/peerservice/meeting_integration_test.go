// meeting_integration_test.go has two peer services meet over loopback sockets.
// It checks which offers each records as pending, which links open and the letters a link carries.

package peerservice_test

import (
	"context"
	"crypto/ed25519"
	"errors"
	"maps"
	"net"
	"net/netip"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
	"github.com/Knatte18/lymnet/tailnet"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

const (
	firstHub  = "https://example.invalid/one.git"
	secondHub = "https://example.invalid/second.git"
)

// mutableFacts is a HubFacts the test changes between exchanges.
type mutableFacts struct {
	mu   sync.Mutex
	hubs []peerservice.Hub
}

// newMutableFacts returns facts that start as the hubs of set "one".
func newMutableFacts(t *testing.T) *mutableFacts {
	t.Helper()
	hubs, err := netkit.StandInHubFacts{Set: "one"}.Hubs()
	if err != nil {
		t.Fatal(err)
	}
	return &mutableFacts{hubs: hubs}
}

func (f *mutableFacts) Hubs() ([]peerservice.Hub, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	hubs := make([]peerservice.Hub, len(f.hubs))
	for i, hub := range f.hubs {
		hubs[i] = peerservice.Hub{Origin: hub.Origin, Peers: append([]string(nil), hub.Peers...), Packages: append([]string(nil), hub.Packages...)}
	}
	return hubs, nil
}

// change lets edit change the hubs.
func (f *mutableFacts) change(edit func(hubs []peerservice.Hub) []peerservice.Hub) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hubs = edit(f.hubs)
}

// signalConn is a connection that tells the test when this side closed it, which is when its exchange ended.
type signalConn struct {
	net.Conn
	once   sync.Once
	closed chan struct{}
}

func (c *signalConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() { close(c.closed) })
	return err
}

// recordedStatus returns the recorded tailnet status with its machine at self and its one peer at peer.
// A self of "" leaves the machine with no address.
func recordedStatus(t *testing.T, self, peer string) tailnet.Status {
	t.Helper()
	data, err := os.ReadFile("../tailnet/testdata/status.json")
	if err != nil {
		t.Fatal(err)
	}
	status, err := tailnet.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	status.Self.Addresses = nil
	if self != "" {
		status.Self.Addresses = []netip.Addr{netip.MustParseAddr(self)}
	}
	status.Peers[0].Addresses = []netip.Addr{netip.MustParseAddr(peer)}
	return status
}

// watchRounds returns a channel that receives each time a round of d's dials ends.
func watchRounds(d *peerservice.Discovery) chan struct{} {
	rounds := make(chan struct{}, 16)
	peerservice.OnDialRoundEnd(d, func() { rounds <- struct{}{} })
	return rounds
}

// fireRound ends the wait of request and returns once the round of dials that the next read starts has ended.
// A read made while a round still runs starts none, so a test fires the next wait only after this returns.
func fireRound(t *testing.T, request wait, rounds <-chan struct{}) {
	t.Helper()
	request.fire <- time.Time{}
	select {
	case <-rounds:
	case <-time.After(waitBound):
		t.Fatal("no round of dials ended after the timer fired")
	}
}

// pair is machine "alpha", which dials from 127.0.0.2 and is read at the test's pace.
// It also holds machine "beta" in WSL at 127.0.0.3.
type pair struct {
	alpha, beta peerengine.Dirs
	betaFacts   *mutableFacts
	after       *fakeAfter
	exchanges   chan chan struct{}
	rounds      <-chan struct{}
	waiting     *wait
}

// startPair starts both services on the machines' directories.
// Alpha's first status holds no address of its own, and the next one the recording with both addresses.
func startPair(t *testing.T, alpha, beta peerengine.Dirs) *pair {
	t.Helper()
	p := &pair{alpha: alpha, beta: beta, betaFacts: newMutableFacts(t), after: newFakeAfter(), exchanges: make(chan chan struct{}, 16)}
	port := freePort(t)
	script := &statusScript{results: []statusResult{
		{status: recordedStatus(t, "", "127.0.0.3")},
		{status: recordedStatus(t, "127.0.0.2", "127.0.0.3")},
	}}
	betaAfter := newFakeAfter()
	run(t, &peerservice.Discovery{
		Dirs: beta, Facts: p.betaFacts, Machine: "beta", FarmUser: true, Operator: "operator", WSL: true,
		WSLAddress: func() (netip.Addr, error) { return netip.MustParseAddr("127.0.0.3"), nil }, Port: port,
		After: betaAfter.After,
	})
	// Beta asks for its first timer once it listens, so alpha starts only then.
	betaAfter.next(t)
	dialling := &peerservice.Discovery{
		Dirs: alpha, Facts: netkit.StandInHubFacts{Set: "one"}, Machine: "alpha", FarmUser: true, Operator: "operator",
		Status: script.read, Port: port, After: p.after.After,
		Dial: func(ctx context.Context, address string) (net.Conn, error) {
			dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP("127.0.0.2")}, Timeout: waitBound}
			conn, err := dialer.DialContext(ctx, "tcp", address)
			if err != nil {
				return nil, err
			}
			signalled := &signalConn{Conn: conn, closed: make(chan struct{})}
			p.exchanges <- signalled.closed
			return signalled, nil
		},
	}
	p.rounds = watchRounds(dialling)
	run(t, dialling)
	return p
}

// await returns alpha's outstanding timer request, waiting for it when there is none.
func (p *pair) await(t *testing.T) *wait {
	t.Helper()
	if p.waiting == nil {
		request := p.after.next(t)
		p.waiting = &request
	}
	return p.waiting
}

// noExchange fails the test when alpha dialled beta.
func (p *pair) noExchange(t *testing.T) {
	t.Helper()
	select {
	case <-p.exchanges:
		t.Error("alpha dialled beta; want no dial")
	default:
	}
}

// fire ends alpha's outstanding wait and returns once the round of dials it starts has ended.
func (p *pair) fire(t *testing.T) {
	t.Helper()
	fireRound(t, *p.await(t), p.rounds)
	p.waiting = nil
}

// recheck fires alpha's timer and returns once the exchange that read starts has ended on alpha's side.
func (p *pair) recheck(t *testing.T) {
	t.Helper()
	fireUntil(t, "alpha dials", func() { p.fire(t) }, func() bool { return len(p.exchanges) > 0 })
	select {
	case <-<-p.exchanges:
	case <-time.After(waitBound):
		t.Fatal("the exchange did not end")
	}
}

// refireAfter is how long a fired read has to show its effect before the test fires the next one.
const refireAfter = time.Second

// fireUntil fires a timed read, and fires again until done holds.
// A timed read starts no dials while an earlier round still runs, which can be so after its connections closed.
func fireUntil(t *testing.T, step string, fire func(), done func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitBound)
	for {
		fire()
		refire := time.Now().Add(refireAfter)
		for time.Now().Before(refire) {
			if done() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: no fired read had its effect", step)
		}
	}
}

// pendingOf returns the pending offers on dirs that name machine.
func pendingOf(t *testing.T, dirs peerengine.Dirs, machine string) []peerengine.PendingOffer {
	t.Helper()
	offers, err := peerengine.PendingOffers(dirs, machine, time.Now())
	if err != nil {
		t.Fatalf("PendingOffers(%s) = %v", machine, err)
	}
	return offers
}

// approvePending approves the one pending offer of peer on dirs for hubs.
func approvePending(t *testing.T, dirs peerengine.Dirs, name, peer string, hubs ...string) {
	t.Helper()
	offers := pendingOf(t, dirs, peer)
	if len(offers) != 1 {
		t.Fatalf("pending offers of %s = %d; want 1", peer, len(offers))
	}
	digest, err := offers[0].Digest()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := peerengine.Approve(dirs, peerengine.Approval{
		Machine: name, Peer: peer, Pending: true, PendingDigest: digest, Hubs: hubs, FarmUser: true,
	}); err != nil {
		t.Fatalf("Approve(%s) = %v", peer, err)
	}
}

// wantNoPending fails the test when dirs holds a pending offer of machine.
func wantNoPending(t *testing.T, step string, dirs peerengine.Dirs, machine string) {
	t.Helper()
	if offers := pendingOf(t, dirs, machine); len(offers) != 0 {
		t.Errorf("%s: pending offers of %s = %+v; want none", step, machine, offers)
	}
}

// wantPendingHubs fails the test unless dirs holds one pending offer of machine that names exactly hubs.
func wantPendingHubs(t *testing.T, step string, dirs peerengine.Dirs, machine string, hubs []peerengine.OfferHub) {
	t.Helper()
	offers := pendingOf(t, dirs, machine)
	if len(offers) != 1 {
		t.Fatalf("%s: pending offers of %s = %d; want 1", step, machine, len(offers))
	}
	if diff := cmp.Diff(hubs, offers[0].Offer.Hubs); diff != "" {
		t.Errorf("%s: hubs of the pending offer mismatch (-want +got):\n%s", step, diff)
	}
}

// meetingState is what a test expects of one recorded meeting.
type meetingState struct {
	approves, linked, mail bool
}

// meetingsOf returns the meetings recorded on dirs by machine, and fails the test when a machine has two.
func meetingsOf(t *testing.T, dirs peerengine.Dirs) map[string]meetingState {
	t.Helper()
	meetings, err := peerservice.ReadMeetings(dirs)
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]meetingState{}
	for _, meeting := range meetings {
		if _, twice := states[meeting.Machine]; twice {
			t.Errorf("meetings of %s: more than one in %+v", meeting.Machine, meetings)
		}
		states[meeting.Machine] = meetingState{approves: meeting.Approves, linked: meeting.Linked, mail: meeting.Mail}
	}
	return states
}

// wantMeetings fails the test unless dirs comes to record exactly want.
func wantMeetings(t *testing.T, step string, dirs peerengine.Dirs, want map[string]meetingState) {
	t.Helper()
	deadline := time.Now().Add(waitBound)
	for {
		got := meetingsOf(t, dirs)
		if maps.Equal(got, want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: meetings = %+v; want %+v", step, got, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// awaitLinked waits until dirs records a meeting with machine whose link is open or not, as linked says.
func awaitLinked(t *testing.T, step string, dirs peerengine.Dirs, machine string, linked bool) {
	t.Helper()
	waitFor(t, step, func() bool { return hasLink(t, dirs, machine, linked) })
}

// hasLink reports whether dirs records a meeting with machine whose link is open or not, as linked says.
func hasLink(t *testing.T, dirs peerengine.Dirs, machine string, linked bool) bool {
	t.Helper()
	state, met := meetingsOf(t, dirs)[machine]
	return met && state.linked == linked
}

// waitFor polls done until it holds, since a link records nothing a test can wait on.
func waitFor(t *testing.T, step string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitBound)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("%s: the awaited record did not appear", step)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestTwoPeerServicesMeetAndEachRecordsTheOthersOfferAsPending(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()

	oneHubPackages := []string{"git", "libssl-dev", "libunwind8", "libicu-dev"}

	t.Run("RecordsOffersThatNeedApprovalAndGrantsNothing", func(t *testing.T) {
		t.Parallel()
		alpha, beta := machine(t, "alpha"), machine(t, "beta")
		// Beta approved a machine called alpha earlier, under another key.
		token, err := peerengine.MakeOffer(machine(t, "other"), peerengine.OfferRequest{
			Machine: "alpha", Peer: "beta", SSH: "lymfarm@alpha.example", Mode: peerengine.ModeFarmUser,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := peerengine.Approve(beta, peerengine.Approval{
			Machine: "beta", Peer: "alpha", Token: token, Hubs: []string{firstHub}, FarmUser: true,
		}); err != nil {
			t.Fatal(err)
		}
		approved, err := peerengine.ReadRecord(beta)
		if err != nil {
			t.Fatal(err)
		}
		policyBefore, err := os.ReadFile(beta.PolicyFile)
		if err != nil {
			t.Fatal(err)
		}

		p := startPair(t, alpha, beta)
		p.await(t)
		p.noExchange(t)
		wantNoPending(t, "before alpha has an address", beta, "alpha")

		p.recheck(t)

		hubs := []peerengine.OfferHub{{Origin: firstHub, Packages: oneHubPackages}}
		wantPendingHubs(t, "alpha's view", alpha, "beta", hubs)
		wantPendingHubs(t, "beta's view", beta, "alpha", hubs)
		fromBeta := pendingOf(t, alpha, "beta")[0]
		if fromBeta.Offer.SSH != "ssh://lymfarm@127.0.0.3:2222" || fromBeta.Source != "127.0.0.3" {
			t.Errorf("beta's offer on alpha = destination %q from %q; want the dialled address filled in", fromBeta.Offer.SSH, fromBeta.Source)
		}
		fromAlpha := pendingOf(t, beta, "alpha")[0]
		if fromAlpha.Offer.SSH != "ssh://lymfarm@127.0.0.2:2222" {
			t.Errorf("alpha's offer on beta = destination %q; want alpha's first IPv4 address", fromAlpha.Offer.SSH)
		}

		after, err := peerengine.ReadRecord(beta)
		if err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff(approved.Peers, after.Peers); diff != "" {
			t.Errorf("beta's approved peers changed (-want +got):\n%s", diff)
		}
		if policyAfter, err := os.ReadFile(beta.PolicyFile); err != nil || string(policyAfter) != string(policyBefore) {
			t.Errorf("beta's policy file = %q, %v; want it unchanged: %q", policyAfter, err, policyBefore)
		}
		policy, err := peerengine.ReadPolicy(beta.PolicyFile)
		if err != nil {
			t.Fatal(err)
		}
		if entry, ok := policy.Accepts("alpha"); !ok || entry.PublicKey != approved.Peers[0].PublicKey || entry.PublicKey == fromAlpha.Offer.PublicKey {
			t.Errorf("beta's policy entry for alpha = %+v, %v; want the approved key %q and not the pending one", entry, ok, approved.Peers[0].PublicKey)
		}

		// An approved peer's routine exchange adds no pending offer.
		approvePending(t, alpha, "alpha", "beta", firstHub)
		p.recheck(t)
		wantNoPending(t, "after the approval", alpha, "beta")

		// A hub added later asks for its own approval.
		p.betaFacts.change(func(hubs []peerservice.Hub) []peerservice.Hub {
			return append(hubs, peerservice.Hub{Origin: secondHub, Peers: []string{"alpha", "beta"}, Packages: []string{"jq"}})
		})
		p.recheck(t)
		wantPendingHubs(t, "a hub added", alpha, "beta", []peerengine.OfferHub{
			{Origin: firstHub, Packages: oneHubPackages}, {Origin: secondHub, Packages: []string{"jq"}},
		})

		// A hub left out of an approval asks again only when its packages change.
		approvePending(t, alpha, "alpha", "beta", firstHub)
		p.recheck(t)
		wantNoPending(t, "a hub left out", alpha, "beta")
		p.betaFacts.change(func(hubs []peerservice.Hub) []peerservice.Hub {
			hubs[1].Packages = append(hubs[1].Packages, "curl")
			return hubs
		})
		p.recheck(t)
		wantPendingHubs(t, "a left-out hub's packages changed", alpha, "beta", []peerengine.OfferHub{
			{Origin: firstHub, Packages: oneHubPackages}, {Origin: secondHub, Packages: []string{"jq", "curl"}},
		})

		// A package added to an accepted hub asks again.
		approvePending(t, alpha, "alpha", "beta", firstHub, secondHub)
		p.recheck(t)
		wantNoPending(t, "both hubs accepted", alpha, "beta")
		p.betaFacts.change(func(hubs []peerservice.Hub) []peerservice.Hub {
			hubs[0].Packages = append(hubs[0].Packages, "libz-dev")
			return hubs
		})
		p.recheck(t)
		wantPendingHubs(t, "a package added", alpha, "beta", []peerengine.OfferHub{
			{Origin: firstHub, Packages: append(append([]string(nil), oneHubPackages...), "libz-dev")},
			{Origin: secondHub, Packages: []string{"jq", "curl"}},
		})

		// A hub that names an invalid package is left out, and the other hubs still reach the peer.
		approvePending(t, alpha, "alpha", "beta", firstHub, secondHub)
		p.betaFacts.change(func(hubs []peerservice.Hub) []peerservice.Hub {
			hubs[1].Packages = append(hubs[1].Packages, "wget")
			return append(hubs, peerservice.Hub{Origin: "https://example.invalid/bad.git", Peers: []string{"alpha", "beta"}, Packages: []string{"Bad_Name"}})
		})
		p.recheck(t)
		wantPendingHubs(t, "an invalid hub left out", alpha, "beta", []peerengine.OfferHub{
			{Origin: firstHub, Packages: append(append([]string(nil), oneHubPackages...), "libz-dev")},
			{Origin: secondHub, Packages: []string{"jq", "curl", "wget"}},
		})
	})

	t.Run("AsksForAnApprovalWhenAReleaseKeyAppearsOnATrustingNoneMachine", func(t *testing.T) {
		t.Parallel()
		alpha, beta := machine(t, "alpha"), machine(t, "beta")
		for _, dirs := range []peerengine.Dirs{alpha, beta} {
			if err := os.RemoveAll(dirs.Release.Credential); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(dirs.Release.Credential, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		p := startPair(t, alpha, beta)
		p.recheck(t)
		approvePending(t, alpha, "alpha", "beta", firstHub)
		approvePending(t, beta, "beta", "alpha", firstHub)
		// Both approve now, so this read opens a link, and alpha dials no more.
		fireUntil(t, "beta approves alpha too", func() { p.fire(t) }, func() bool { return hasLink(t, beta, "alpha", true) })
		wantNoPending(t, "neither trusts a key", beta, "alpha")

		if err := lymrelease.StoreKey(alpha.Release, netkit.Signer(trustedSeed)); err != nil {
			t.Fatal(err)
		}
		p.fire(t)
		waitFor(t, "beta records alpha's fresh offer", func() bool { return len(pendingOf(t, beta, "alpha")) > 0 })

		offers := pendingOf(t, beta, "alpha")
		if len(offers) != 1 || offers[0].Offer.ReleaseKey != lymrelease.EncodeKey(netkit.Signer(trustedSeed).Public().(ed25519.PublicKey)) {
			t.Errorf("pending offers of alpha on beta = %+v; want one that names alpha's release key", offers)
		}
		wantNoPending(t, "the machine that trusts a key", alpha, "beta")
	})

	t.Run("LinksOnlyMachinesThatApproveEachOther", func(t *testing.T) {
		t.Parallel()
		alpha, beta, gamma := machine(t, "alpha"), machine(t, "beta"), machine(t, "gamma")
		port := freePort(t)
		status := recordedStatus(t, "127.0.0.2", "127.0.0.3")
		second := status.Peers[0]
		second.Addresses = []netip.Addr{netip.MustParseAddr("127.0.0.4")}
		status.Peers = append(status.Peers, second)
		script := &statusScript{results: []statusResult{
			{status: recordedStatus(t, "", "127.0.0.3")},
			{status: status},
		}}
		alphaAfter, betaAfter := newFakeAfter(), newFakeAfter()
		dialled := make(chan chan struct{}, 16)
		gammaAfter := newFakeAfter()
		for _, other := range []struct {
			name, address string
			dirs          peerengine.Dirs
			after         *fakeAfter
		}{
			{"beta", "127.0.0.3", beta, betaAfter},
			{"gamma", "127.0.0.4", gamma, gammaAfter},
		} {
			address := netip.MustParseAddr(other.address)
			run(t, &peerservice.Discovery{
				Dirs: other.dirs, Facts: netkit.StandInHubFacts{Set: "one"}, Machine: other.name, FarmUser: true,
				Operator: "operator", WSL: true, Port: port, After: other.after.After,
				WSLAddress: func() (netip.Addr, error) { return address, nil },
			})
		}
		// Each asks for its first timer once it listens, so alpha starts only then.
		betaWait := betaAfter.next(t)
		gammaAfter.next(t)
		dialling := &peerservice.Discovery{
			Dirs: alpha, Facts: netkit.StandInHubFacts{Set: "one"}, Machine: "alpha", FarmUser: true, Operator: "operator",
			Status: script.read, Port: port, After: alphaAfter.After,
			Dial: func(ctx context.Context, address string) (net.Conn, error) {
				dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP("127.0.0.2")}, Timeout: waitBound}
				conn, err := dialer.DialContext(ctx, "tcp", address)
				if err != nil {
					return nil, err
				}
				signalled := &signalConn{Conn: conn, closed: make(chan struct{})}
				dialled <- signalled.closed
				return signalled, nil
			},
		}
		rounds := watchRounds(dialling)
		run(t, dialling)
		// fire ends alpha's outstanding wait, so it reads the status again and wakes its links.
		fire := func() { fireRound(t, alphaAfter.next(t), rounds) }
		closedDial := func() {
			t.Helper()
			select {
			case closed := <-dialled:
				select {
				case <-closed:
				case <-time.After(waitBound):
					t.Fatal("a connection that opens no link did not end")
				}
			case <-time.After(waitBound):
				t.Fatal("alpha dialled no one after its timer fired")
			}
		}

		fire()
		closedDial()
		closedDial()
		wantMeetings(t, "no one approves anyone", alpha, map[string]meetingState{"beta": {}, "gamma": {}})
		awaitLinked(t, "no one approves anyone", beta, "alpha", false)

		approvePending(t, alpha, "alpha", "beta", firstHub)
		approvePending(t, beta, "beta", "alpha", firstHub)
		approvePending(t, alpha, "alpha", "gamma", firstHub)
		fireUntil(t, "both approve", fire, func() bool { return hasLink(t, alpha, "beta", true) })
		awaitLinked(t, "both approve", beta, "alpha", true)
		// The first dial is beta's, whose link stays open.
		<-dialled
		closedDial()
		wantMeetings(t, "only alpha approves gamma", alpha, map[string]meetingState{
			"beta": {approves: true, linked: true}, "gamma": {},
		})
		wantMeetings(t, "only alpha approves gamma", gamma, map[string]meetingState{"alpha": {approves: true}})

		fireUntil(t, "a recheck while linked", fire, func() bool { return len(dialled) > 0 })
		betaWait.fire <- time.Time{}
		betaWait = betaAfter.next(t)
		// Alpha holds beta's link, so it dials gamma alone.
		closedDial()
		wantMeetings(t, "a recheck while linked", alpha, map[string]meetingState{
			"beta": {approves: true, linked: true}, "gamma": {},
		})
		wantMeetings(t, "a recheck while linked", beta, map[string]meetingState{"alpha": {approves: true, linked: true}})

		if _, _, err := peerengine.Revoke(beta, "alpha", true); err != nil {
			t.Fatal(err)
		}
		betaWait.fire <- time.Time{}
		awaitLinked(t, "beta revoked alpha", beta, "alpha", false)
		awaitLinked(t, "beta revoked alpha", alpha, "beta", false)
	})

	t.Run("CarriesLettersBothWaysOverALinkAndSettlesEachAnswer", func(t *testing.T) {
		t.Parallel()
		alpha, beta := machine(t, "alpha"), machine(t, "beta")
		posted := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
		toBeta := farmwire.PeerMail{From: "al:orch", ID: 7, To: "be:orch", Body: "hello", Posted: posted}
		toNoOne := farmwire.PeerMail{From: "al:orch", ID: 8, To: "be:driver", Body: "for no one", Posted: posted}
		toAlpha := farmwire.PeerMail{From: "be:orch", ID: 3, To: "al:orch", ReplyTo: 7, Body: "hello back", Posted: posted, Tented: true}
		alphaMail := &netkit.StandInMachineMail{Orchs: []string{"al:orch"}}
		alphaMail.Hold("beta", toBeta, toNoOne)
		betaMail := &netkit.StandInMachineMail{Orchs: []string{"be:orch"}}
		betaMail.Hold("alpha", toAlpha)

		port := freePort(t)
		script := &statusScript{results: []statusResult{
			{status: recordedStatus(t, "", "127.0.0.3")},
			{status: recordedStatus(t, "127.0.0.2", "127.0.0.3")},
		}}
		after, betaAfter := newFakeAfter(), newFakeAfter()
		run(t, &peerservice.Discovery{
			Dirs: beta, Facts: netkit.StandInHubFacts{Set: "one"}, Mail: betaMail, Machine: "beta", FarmUser: true,
			Operator: "operator", WSL: true, Port: port, After: betaAfter.After,
			WSLAddress: func() (netip.Addr, error) { return netip.MustParseAddr("127.0.0.3"), nil },
		})
		// Beta asks for its first timer once it listens, so alpha starts only then.
		betaAfter.next(t)
		dialling := &peerservice.Discovery{
			Dirs: alpha, Facts: netkit.StandInHubFacts{Set: "one"}, Mail: alphaMail, Machine: "alpha", FarmUser: true,
			Operator: "operator", Status: script.read, Port: port, After: after.After,
			Dial: func(ctx context.Context, address string) (net.Conn, error) {
				dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP("127.0.0.2")}, Timeout: waitBound}
				return dialer.DialContext(ctx, "tcp", address)
			},
		}
		rounds := watchRounds(dialling)
		run(t, dialling)
		fire := func() { fireRound(t, after.next(t), rounds) }

		fire()
		waitFor(t, "each records the other's offer", func() bool {
			return len(pendingOf(t, alpha, "beta")) == 1 && len(pendingOf(t, beta, "alpha")) == 1
		})
		approvePending(t, alpha, "alpha", "beta", firstHub)
		approvePending(t, beta, "beta", "alpha", firstHub)
		fireUntil(t, "both approve", fire, func() bool { return hasLink(t, alpha, "beta", true) })
		waitFor(t, "every letter is answered", func() bool { return len(alphaMail.Settled()) == 2 && len(betaMail.Settled()) == 1 })

		if diff := cmp.Diff([]netkit.DeliveredLetter{{Peer: "alpha", Letter: toBeta}}, betaMail.Delivered()); diff != "" {
			t.Errorf("letters beta took mismatch (-want +got):\n%s", diff)
		}
		if diff := cmp.Diff([]netkit.DeliveredLetter{{Peer: "beta", Letter: toAlpha}}, alphaMail.Delivered()); diff != "" {
			t.Errorf("letters alpha took mismatch (-want +got):\n%s", diff)
		}
		wantAlphaSettled := []netkit.SettledLetter{
			{Peer: "beta", Letter: toBeta},
			{Peer: "beta", Letter: toNoOne, Refusal: "no orch of this machine is called be:driver"},
		}
		if diff := cmp.Diff(wantAlphaSettled, alphaMail.Settled()); diff != "" {
			t.Errorf("answers alpha settled mismatch (-want +got):\n%s", diff)
		}
		if diff := cmp.Diff([]netkit.SettledLetter{{Peer: "alpha", Letter: toAlpha}}, betaMail.Settled()); diff != "" {
			t.Errorf("answers beta settled mismatch (-want +got):\n%s", diff)
		}
		if got := meetingsOf(t, alpha)["beta"]; got != (meetingState{approves: true, linked: true, mail: true}) {
			t.Errorf("alpha's meeting with beta = %+v; want an approved link that carries mail", got)
		}
	})

	t.Run("EndsAnExchangeWhoseOfferNamesAnotherMachineThanTheHello", func(t *testing.T) {
		t.Parallel()
		alpha, port := machine(t, "alpha"), freePort(t)
		after := newFakeAfter()
		script := &statusScript{results: []statusResult{{status: recordedStatus(t, "127.0.0.2", "127.0.0.9")}}}
		run(t, &peerservice.Discovery{
			Dirs: alpha, Facts: netkit.StandInHubFacts{Set: "one"}, Machine: "alpha", FarmUser: true, Operator: "operator",
			Status: script.read, Port: port, After: after.After,
			Dial: func(context.Context, string) (net.Conn, error) { return nil, errors.New("this test dials no peer") },
		})
		after.next(t)

		for _, offered := range []string{"delta", "alpha"} {
			token, err := peerengine.MakeOffer(machine(t, "other-"+offered), peerengine.OfferRequest{
				Machine: offered, Peer: "alpha", Mode: peerengine.ModeNone,
			})
			if err != nil {
				t.Fatal(err)
			}
			link := connect(t, "127.0.0.9", net.JoinHostPort("127.0.0.2", strconv.Itoa(port)))
			sayHello(t, link, "gamma")
			send(t, link, farmwire.FramePeerOffer, farmwire.PeerOffer{Token: token})
			if frame, err := link.Receive(); err == nil {
				t.Errorf("offer naming %s: received frame type %d; want the connection ended", offered, frame.Type)
			}
			wantNoPending(t, "offer naming "+offered, alpha, offered)
			wantNoPending(t, "offer naming "+offered, alpha, "gamma")
			if _, err := os.Stat(alpha.KeyPath(offered)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("offer naming %s: stat of its key = %v; want no key file", offered, err)
			}
		}
	})
}

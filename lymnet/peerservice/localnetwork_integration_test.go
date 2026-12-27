// localnetwork_integration_test.go has peer services find each other by announcements on a local network the test holds.
// It checks what is found, that nothing links before the operator's join, and how a peer is found again elsewhere.
// One subtest sends a question and its answer over the real sockets of this host.

package peerservice_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"maps"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"golang.org/x/crypto/ssh"

	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// localNet is a local network whose machines hear each announcement before the call that sends it returns.
type localNet struct {
	mu    sync.Mutex
	takes map[netip.Addr]func(peerservice.LocalPacket)
	// sent holds how many announcements came from each address.
	sent map[netip.Addr]int
}

// newLocalNet returns a local network on which no machine listens yet.
func newLocalNet() *localNet {
	return &localNet{takes: map[netip.Addr]func(peerservice.LocalPacket){}, sent: map[netip.Addr]int{}}
}

// at returns the network as the machine at address sees it.
func (n *localNet) at(address string) localSeat {
	return localSeat{net: n, address: netip.MustParseAddr(address)}
}

// holds reports whether a machine at address listens.
func (n *localNet) holds(address netip.Addr) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.takes[address] != nil
}

// listening returns what takes the packets of each machine that listens, by its address.
func (n *localNet) listening() map[netip.Addr]func(peerservice.LocalPacket) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return maps.Clone(n.takes)
}

// sentFrom returns how many announcements came from address.
func (n *localNet) sentFrom(address string) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.sent[netip.MustParseAddr(address)]
}

// localSeat is the local network of one machine on a localNet.
type localSeat struct {
	net     *localNet
	address netip.Addr
}

func (s localSeat) Listen(take func(peerservice.LocalPacket)) error {
	s.net.mu.Lock()
	defer s.net.mu.Unlock()
	s.net.takes[s.address] = take
	return nil
}

func (s localSeat) Announce(packet []byte) error {
	s.net.mu.Lock()
	s.net.sent[s.address]++
	s.net.mu.Unlock()
	for _, take := range s.net.listening() {
		take(peerservice.LocalPacket{From: s.address, Content: packet})
	}
	return nil
}

// Ask has each machine that listens answer question to this seat alone, which need not listen.
func (s localSeat) Ask(ctx context.Context, question []byte, take func(peerservice.LocalPacket)) error {
	for address, asked := range s.net.listening() {
		asked(peerservice.LocalPacket{From: s.address, Content: question, Answer: func(answer []byte) error {
			take(peerservice.LocalPacket{From: address, Content: answer})
			return nil
		}})
	}
	<-ctx.Done()
	return nil
}

func (s localSeat) Close() error {
	s.net.mu.Lock()
	defer s.net.mu.Unlock()
	delete(s.net.takes, s.address)
	return nil
}

// windowsHost is the Windows host of a WSL distribution, on a localNet at its seat.
type windowsHost struct {
	seat localSeat
	dirs peerengine.Dirs

	mu    sync.Mutex
	heard []string
}

// newWindowsHost returns the host of the distribution of dirs, listening at seat.
func newWindowsHost(t *testing.T, seat localSeat, dirs peerengine.Dirs) *windowsHost {
	t.Helper()
	host := &windowsHost{seat: seat, dirs: dirs}
	err := seat.Listen(func(packet peerservice.LocalPacket) {
		host.mu.Lock()
		defer host.mu.Unlock()
		host.heard = append(host.heard, packet.From.String()+","+base64.StdEncoding.EncodeToString(packet.Content))
	})
	if err != nil {
		t.Fatal(err)
	}
	return host
}

// exchange hands the distribution what the host heard while port leads to it, and announces what it answers with.
// It reports whether there was a packet to announce.
func (h *windowsHost) exchange(t *testing.T, port string) bool {
	t.Helper()
	h.mu.Lock()
	heard := h.heard
	h.heard = nil
	h.mu.Unlock()
	answer, err := peerservice.ExchangeWithHost(h.dirs, port, heard, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	packet, err := base64.StdEncoding.DecodeString(answer)
	if err != nil {
		t.Fatal(err)
	}
	if len(packet) == 0 {
		return false
	}
	if err := h.seat.Announce(packet); err != nil {
		t.Fatal(err)
	}
	return true
}

// foundOn returns what the machine of dirs hears at now.
func foundOn(t *testing.T, dirs peerengine.Dirs, now time.Time) peerservice.LocalFinding {
	t.Helper()
	finding, err := peerservice.ReadLocalFinding(dirs, now)
	if err != nil {
		t.Fatal(err)
	}
	return finding
}

func TestMachinesOnALocalNetworkFindEachOtherAndLinkByOneJoin(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()

	const alphaKey = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	const betaKey = "SHA256:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"

	t.Run("AFoundMachineLinksOnceJoinedAndAgainAtAnotherAddress", func(t *testing.T) {
		t.Parallel()
		network := newLocalNet()
		alpha, beta := machine(t, "alpha"), machineUnder(t, farmkit.ShortDir(t), "beta")
		gamma := machine(t, "gamma")
		if _, _, err := peerengine.Leave(gamma, true); err != nil {
			t.Fatal(err)
		}
		// serve runs the service of a machine with no tailnet on local.
		// Its sessions over SSH reach beta's service, only while beta is at the address of the destination.
		serve := func(dirs peerengine.Dirs, name string, local peerservice.LocalNetwork, hostKey string) (*fakeAfter, func()) {
			after := newFakeAfter()
			script := &statusScript{results: []statusResult{{status: recordedStatus(t, "", "127.0.0.9")}}}
			stop := run(t, &peerservice.Discovery{
				Dirs: dirs, Facts: netkit.StandInHubFacts{Set: "one"}, Machine: name, FarmUser: true, Operator: "operator",
				Status: script.read, After: after.After, Local: local,
				HostKey: func() (string, error) { return hostKey, nil },
				DialSSH: func(_ context.Context, _ peerengine.Dirs, peer peerengine.Peer) (net.Conn, error) {
					host, ok := strings.CutPrefix(peer.SSHLink.Destination, "ssh://operator@")
					at, err := netip.ParseAddrPort(host)
					if !ok || err != nil || !network.holds(at.Addr()) {
						return nil, errors.New("no machine at " + peer.SSHLink.Destination)
					}
					return net.Dial("unix", peerservice.LinkSocketPath(beta))
				},
			})
			return after, stop
		}
		alphaAfter, _ := serve(alpha, "alpha", network.at("192.168.1.2"), alphaKey)
		alphaWaiting := alphaAfter.next(t)
		_, stopGamma := serve(gamma, "gamma", network.at("192.168.1.4"), betaKey)
		stopGamma()
		betaAfter, stopBeta := serve(beta, "beta", network.at("192.168.1.3"), betaKey)
		betaAfter.next(t)

		// The record of the machines names an SSH port of 2222.
		want := []peerservice.LocalMachine{{Machine: "beta", Address: netip.MustParseAddrPort("192.168.1.3:2222"), HostKey: betaKey}}
		found := foundOn(t, alpha, time.Now())
		if diff := cmp.Diff(want, found.Machines, cmpopts.IgnoreFields(peerservice.LocalMachine{}, "Heard"), cmpopts.EquateComparable(netip.AddrPort{})); diff != "" {
			t.Fatalf("machines alpha found mismatch (-want +got):\n%s", diff)
		}
		if later := foundOn(t, alpha, time.Now().Add(10*time.Minute)); len(later.Machines) != 0 {
			t.Errorf("machines found ten minutes after the last announcement = %+v; want none", later.Machines)
		}
		if sent := network.sentFrom("192.168.1.4"); sent != 0 {
			t.Errorf("a machine that has not joined sent %d announcements; want none", sent)
		}

		// A machine that asks is answered between two rounds, though it has not joined and hears no announcement.
		ask := peerservice.LocalAsk{Network: network.at("192.168.1.9"), Machine: "alpha", Within: time.Minute, Settle: time.Millisecond}
		answered, err := ask.Find(t.Context(), "beta")
		if diff := cmp.Diff(want, answered, cmpopts.IgnoreFields(peerservice.LocalMachine{}, "Heard"), cmpopts.EquateComparable(netip.AddrPort{})); err != nil || diff != "" {
			t.Errorf("Find(beta) error = %v; machines mismatch (-want +got):\n%s", err, diff)
		}
		ask.Within = time.Millisecond
		if answered, err := ask.Find(t.Context(), "gamma"); err != nil || len(answered) != 1 || answered[0].Machine != "beta" {
			t.Errorf("Find(gamma) of a machine that left = %+v, %v; want beta alone", answered, err)
		}
		alphaWaiting.fire <- time.Time{}
		alphaWaiting = alphaAfter.next(t)
		if names := append(peerNames(t, alpha), peerNames(t, beta)...); len(names) != 0 {
			t.Fatalf("peers before the join = %q; want none", names)
		}

		// The join over SSH records both sides, as the operator's yes does.
		admit := func(dirs peerengine.Dirs, name string, from peerengine.Dirs, toward string, link peerengine.SSHLink) {
			key, err := peerengine.DiscoveryKey(from, toward, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			learned, err := peerengine.AdmitPeer(dirs, peerengine.Offer{Machine: name, PublicKey: key}, link, true)
			if err != nil || learned.Verdict != peerengine.LearnAdmitted {
				t.Fatalf("AdmitPeer(%s) = %+v, %v; want it admitted", name, learned, err)
			}
		}
		admit(alpha, "beta", beta, "alpha",
			peerengine.SSHLink{Destination: peerservice.LoginAt("operator", found.Machines[0].Address), HostKey: betaKey})
		admit(beta, "alpha", alpha, "beta", peerengine.SSHLink{Admitted: true})
		alphaWaiting.fire <- time.Time{}
		awaitLinked(t, "the join", alpha, "beta", true)

		stopBeta()
		awaitLinked(t, "beta left the network", alpha, "beta", false)

		// At its next address beta is a WSL distribution, whose Windows host is on the network in its place.
		host := newWindowsHost(t, network.at("192.168.7.30"), beta)
		alphaWaiting = alphaAfter.next(t)
		alphaWaiting.fire <- time.Time{}
		alphaAfter.next(t)
		betaAfter, _ = serve(beta, "beta", &peerservice.HostNetwork{Dirs: beta}, betaKey)
		betaWaiting := betaAfter.next(t)
		if cannot := foundOn(t, beta, time.Now()).CannotAnnounce; !strings.Contains(cannot, "Windows host") {
			t.Errorf("why beta is not announced before its host's first exchange = %q; want the Windows host named", cannot)
		}
		if !host.exchange(t, "2222") {
			t.Fatal("the host of beta got nothing to announce for the port beta names")
		}

		awaitLinked(t, "beta's host announced it at another address", alpha, "beta", true)
		waitFor(t, "alpha records beta's new address", func() bool {
			return peersOf(t, alpha)[0].SSHLink.Destination == "ssh://operator@192.168.7.30:2222"
		})
		betaWaiting.fire <- time.Time{}
		betaWaiting = betaAfter.next(t)
		heard := foundOn(t, beta, time.Now())
		if len(heard.Machines) != 1 || heard.Machines[0].Machine != "alpha" ||
			heard.Machines[0].Address != netip.MustParseAddrPort("192.168.1.2:2222") || heard.CannotAnnounce != "" || heard.CannotListen != "" {
			t.Errorf("beta found %+v through its host; want alpha at 192.168.1.2:2222 and nothing it cannot do", heard)
		}

		// A login that no port of the host leads on is announced to no one, and neither is a machine that left.
		if host.exchange(t, "0") {
			t.Error("a host that points no SSH port at beta got an announcement of one")
		}
		betaWaiting.fire <- time.Time{}
		betaAfter.next(t)
		if cannot := foundOn(t, beta, time.Now()).CannotAnnounce; !strings.Contains(cannot, "points no SSH port") {
			t.Errorf("why beta is not announced with no port = %q; want the missing port named", cannot)
		}
		if _, _, err := peerengine.Leave(beta, true); err != nil {
			t.Fatal(err)
		}
		if host.exchange(t, "2222") {
			t.Error("the host of a machine that left got an announcement of it")
		}
	})

	t.Run("AQuestionOverTheRealSocketsIsAnswered", func(t *testing.T) {
		t.Parallel()
		// Neither packet is a question or an announcement of a machine, so every other program drops both.
		question, answer := []byte("lym-peer-lan-test-question"), []byte("lym-peer-lan-test-answer")
		answering, asking := &peerservice.Multicast{}, &peerservice.Multicast{}
		t.Cleanup(func() { _ = answering.Close() })
		var heard atomic.Bool
		err := answering.Listen(func(packet peerservice.LocalPacket) {
			if !bytes.Equal(packet.Content, question) {
				return
			}
			heard.Store(true)
			if packet.Answer != nil {
				_ = packet.Answer(answer)
			}
		})
		if errors.Is(err, peerservice.ErrNoLocalNetwork) {
			t.Skip("this host is on no local network")
		}
		if err != nil {
			t.Fatal(err)
		}
		addresses, err := net.InterfaceAddrs()
		if err != nil {
			t.Fatal(err)
		}
		own := map[netip.Addr]bool{}
		for _, address := range addresses {
			if prefix, err := netip.ParsePrefix(address.String()); err == nil && prefix.Addr().IsPrivate() {
				own[prefix.Addr()] = true
			}
		}

		within, stop := context.WithTimeout(t.Context(), 10*time.Second)
		defer stop()
		var answered atomic.Bool
		err = asking.Ask(within, question, func(packet peerservice.LocalPacket) {
			if own[packet.From] && bytes.Equal(packet.Content, answer) {
				answered.Store(true)
				stop()
			}
		})

		if err == nil && !heard.Load() {
			t.Skip("no multicast of this host reaches its own listener, as behind a firewall that drops it")
		}
		if err != nil || !answered.Load() {
			t.Errorf("Ask() error = %v, answered from a private address of this host = %t; want an answer", err, answered.Load())
		}
	})

	t.Run("APacketThatIsNoAnnouncementOfTheLocalNetworkIsDropped", func(t *testing.T) {
		t.Parallel()
		network := newLocalNet()
		alpha := machine(t, "alpha")
		after := newFakeAfter()
		script := &statusScript{results: []statusResult{{status: recordedStatus(t, "", "127.0.0.9")}}}
		run(t, &peerservice.Discovery{
			Dirs: alpha, Facts: netkit.StandInHubFacts{Set: "one"}, Machine: "alpha", FarmUser: true, Operator: "operator",
			Status: script.read, After: after.After, Local: network.at("192.168.1.2"),
			HostKey: func() (string, error) { return "", errors.New("no host key") },
		})
		after.next(t)
		for _, sent := range []struct{ from, packet string }{
			{"192.168.1.5", `no announcement`},
			{"192.168.1.5", `{"protocol":"another","machine":"eve","ssh_port":22,"host_key":"` + betaKey + `"}`},
			{"192.168.1.5", `{"protocol":"lym-peer-lan-1","machine":"../eve","ssh_port":22,"host_key":"` + betaKey + `"}`},
			{"192.168.1.5", `{"protocol":"lym-peer-lan-1","machine":"eve","ssh_port":22,"host_key":"-oProxyCommand=x"}`},
			{"203.0.113.5", `{"protocol":"lym-peer-lan-1","machine":"eve","ssh_port":22,"host_key":"` + betaKey + `"}`},
			{"192.168.1.5", `{"protocol":"lym-peer-lan-1","machine":"alpha","ssh_port":22,"host_key":"` + betaKey + `"}`},
		} {
			if err := network.at(sent.from).Announce([]byte(sent.packet)); err != nil {
				t.Fatal(err)
			}
		}

		finding := foundOn(t, alpha, time.Now())

		if len(finding.Machines) != 0 || !strings.Contains(finding.CannotAnnounce, "no host key") || finding.CannotListen != "" {
			t.Errorf("ReadLocalFinding() = %+v; want no machine and a machine that listens and cannot announce", finding)
		}
	})

	t.Run("AHostKeyThatIsNotTheAnnouncedOneIsRefused", func(t *testing.T) {
		t.Parallel()
		private, err := ssh.NewSignerFromKey(netkit.Signer(trustedSeed))
		if err != nil {
			t.Fatal(err)
		}
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = listener.Close() })
		go func() {
			config := &ssh.ServerConfig{NoClientAuth: true}
			config.AddHostKey(private)
			for {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				// The client ends the handshake once it has the key.
				_, _, _, _ = ssh.NewServerConn(conn, config)
				_ = conn.Close()
			}
		}()
		shown := private.PublicKey()
		announced := peerservice.LocalMachine{
			Machine: "beta", Address: netip.MustParseAddrPort(listener.Addr().String()), HostKey: ssh.FingerprintSHA256(shown),
		}

		line, err := peerservice.ReadHostKey(t.Context(), announced)
		if want := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(shown))); err != nil || line != want {
			t.Errorf("ReadHostKey() = %q, %v; want %q", line, err, want)
		}

		announced.HostKey = betaKey
		if line, err := peerservice.ReadHostKey(t.Context(), announced); err == nil || line != "" {
			t.Errorf("ReadHostKey() of another announced key = %q, %v; want an error and no key", line, err)
		}
	})
}

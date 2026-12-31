// meeting_integration_test.go has peer services meet over loopback sockets, one test through a relay between two.
// It checks what each records of the others, which links open, the letters a link carries and the farm connections.

package peerservice_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
	"github.com/Knatte18/lymnet/tailnet"
	"github.com/Knatte18/lymnet/testkit/farmkit"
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

// Hubs returns a copy of the current hubs, which a later change leaves as it is.
func (f *mutableFacts) Hubs() ([]peerservice.Hub, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	hubs := make([]peerservice.Hub, len(f.hubs))
	for i, hub := range f.hubs {
		hubs[i] = hub
		hubs[i].Packages = slices.Clone(hub.Packages)
	}
	return hubs, nil
}

// change lets edit change the hubs.
func (f *mutableFacts) change(edit func(hubs []peerservice.Hub) []peerservice.Hub) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hubs = edit(f.hubs)
}

// pipeFarmEnd is a FarmEnd that hands out one end of a pipe for each connection and keeps the other for the test.
type pipeFarmEnd struct{ connected chan pipeConnection }

// pipeConnection is one connection a pipeFarmEnd took: the pairing it was asked with and the test's end of the pipe.
type pipeConnection struct {
	pairing farmwire.Pairing
	far     net.Conn
}

// newPipeFarmEnd returns a pipeFarmEnd that has taken no connection.
func newPipeFarmEnd() pipeFarmEnd {
	return pipeFarmEnd{connected: make(chan pipeConnection, 16)}
}

// ConnectFarm returns one end of a new pipe, and keeps the other end and pairing for next.
func (e pipeFarmEnd) ConnectFarm(_ context.Context, pairing farmwire.Pairing) (net.Conn, error) {
	near, far := net.Pipe()
	e.connected <- pipeConnection{pairing: pairing, far: far}
	return near, nil
}

// next returns the next connection the end took.
// A read or write of its far end fails after the tests' wait bound.
func (e pipeFarmEnd) next(t *testing.T) pipeConnection {
	t.Helper()
	select {
	case taken := <-e.connected:
		t.Cleanup(func() { _ = taken.far.Close() })
		// A pipe whose other end is closed already takes no deadline, and fails its reads and writes at once.
		_ = taken.far.SetDeadline(time.Now().Add(waitBound))
		return taken
	case <-time.After(waitBound):
		t.Fatal("the farm end took no connection")
		return pipeConnection{}
	}
}

// lateFarmEnd is a pipeFarmEnd that refuses each connection until it listens.
type lateFarmEnd struct {
	pipeFarmEnd
	listens atomic.Bool
	// refused receives when a connection is refused, and holds one refusal at most.
	refused chan struct{}
}

// ConnectFarm connects as pipeFarmEnd does once the end listens, and fails before.
func (e *lateFarmEnd) ConnectFarm(ctx context.Context, pairing farmwire.Pairing) (net.Conn, error) {
	if e.listens.Load() {
		return e.pipeFarmEnd.ConnectFarm(ctx, pairing)
	}
	select {
	case e.refused <- struct{}{}:
	default:
	}
	return nil, errors.New("the listener has not started")
}

// holdingFarmEnd is a pipeFarmEnd that answers a connection of one hub only once it is released.
type holdingFarmEnd struct {
	pipeFarmEnd
	hub      string
	released chan struct{}
}

// ConnectFarm connects as pipeFarmEnd does, and for the held hub returns only after the release.
func (e holdingFarmEnd) ConnectFarm(ctx context.Context, pairing farmwire.Pairing) (net.Conn, error) {
	local, err := e.pipeFarmEnd.ConnectFarm(ctx, pairing)
	if err != nil || pairing.Hub != e.hub {
		return local, err
	}
	select {
	case <-e.released:
		return local, nil
	case <-ctx.Done():
		_ = local.Close()
		return nil, ctx.Err()
	}
}

// wantBytes fails the test unless the next bytes of from are want.
func wantBytes(t *testing.T, from io.Reader, want string) {
	t.Helper()
	got := make([]byte, len(want))
	if _, err := io.ReadFull(from, got); err != nil || string(got) != want {
		t.Fatalf("ReadFull() = %q, %v; want %q", got, err, want)
	}
}

// signalConn is a connection that tells the test when this side closed it, which is when its exchange ended.
type signalConn struct {
	net.Conn
	once   sync.Once
	closed chan struct{}
}

// Close closes the connection, and the first call also closes the closed channel.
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

// statusOf returns the status of a machine at self whose peers are at the addresses of peers, each on a node of its own.
func statusOf(t *testing.T, self string, peers ...string) tailnet.Status {
	t.Helper()
	status := recordedStatus(t, self, peers[0])
	for i, address := range peers[1:] {
		node := status.Peers[0]
		node.ID = fmt.Sprintf("%s-%d", node.ID, i)
		node.Addresses = []netip.Addr{netip.MustParseAddr(address)}
		status.Peers = append(status.Peers, node)
	}
	return status
}

// dialFrom returns a Dial seam that connects from the address local.
func dialFrom(local string) func(ctx context.Context, address string) (net.Conn, error) {
	return func(ctx context.Context, address string) (net.Conn, error) {
		dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(local)}, Timeout: waitBound}
		return dialer.DialContext(ctx, "tcp", address)
	}
}

// pair is two machines.
// Machine "alpha" at 127.0.0.2 dials and is read at the test's pace.
// Machine "beta" at 127.0.0.3 only answers.
type pair struct {
	alpha, beta peerengine.Dirs
	// dialling is alpha's service.
	dialling    *peerservice.Discovery
	port        int
	betaFacts   *mutableFacts
	after       *fakeAfter
	betaAfter   *fakeAfter
	betaWaiting wait
	stopAlpha   func()
	stopBeta    func()
	exchanges   chan chan struct{}
	rounds      <-chan struct{}
	waiting     *wait
}

// pairSetup is what a test changes of a pair; its zero value changes nothing.
type pairSetup struct {
	// port is the discovery port, 0 for a free one.
	port int
	// route returns the address alpha connects to for the one it dials.
	route func(address string) string
	// others are the addresses of further peers that both statuses list.
	others []string
	// node changes the node each machine's status lists for the other.
	node func(node *tailnet.Node)
	// facts are alpha's hubs, nil for the stand-in set "one".
	facts peerservice.HubFacts
	// betaFarmServer is beta's farm server, nil for none.
	betaFarmServer peerservice.FarmEnd
	// alphaRelease and betaRelease are the machines as they send and install releases, zero for one that does neither.
	// Beta's service may end for a restart once it installed one.
	alphaRelease, betaRelease lymrelease.Machine
}

// startPair starts both services on the machines' directories.
// Alpha's first status holds no address of its own, and the next one holds it.
func startPair(t *testing.T, alpha, beta peerengine.Dirs) *pair {
	t.Helper()
	return startPairWith(t, alpha, beta, pairSetup{})
}

// startPairWith is startPair with the changes of setup.
func startPairWith(t *testing.T, alpha, beta peerengine.Dirs, setup pairSetup) *pair {
	t.Helper()
	if setup.port == 0 {
		setup.port = freePort(t)
	}
	if setup.route == nil {
		setup.route = func(address string) string { return address }
	}
	if setup.facts == nil {
		setup.facts = netkit.StandInHubFacts{Set: "one"}
	}
	p := &pair{
		alpha: alpha, beta: beta, port: setup.port, betaFacts: newMutableFacts(t),
		after: newFakeAfter(), betaAfter: newFakeAfter(), exchanges: make(chan chan struct{}, 16),
	}
	status := func(self, other string) tailnet.Status {
		listed := statusOf(t, self, append([]string{other}, setup.others...)...)
		if setup.node != nil {
			setup.node(&listed.Peers[0])
		}
		return listed
	}
	betaScript := &statusScript{results: []statusResult{{status: status("127.0.0.3", "127.0.0.2")}}}
	var betaEnds []error
	if setup.betaRelease.Lym != "" {
		betaEnds = append(betaEnds, peerservice.ErrInstalled)
	}
	p.stopBeta = run(t, &peerservice.Discovery{
		Dirs: beta, Facts: p.betaFacts, Machine: "beta", FarmUser: true, Operator: "operator",
		Status: betaScript.read, Port: p.port, After: p.betaAfter.After, FarmServer: setup.betaFarmServer,
		Release: setup.betaRelease,
		// A dial of beta's own would pass by whatever stands on alpha's way to it.
		Dial: func(context.Context, string) (net.Conn, error) { return nil, errors.New("beta only answers") },
	}, betaEnds...)
	// Beta asks for its first timer once it listens, so alpha starts only then.
	// A machine that has not joined asks for none.
	record, err := peerengine.ReadRecord(beta)
	if err != nil {
		t.Fatal(err)
	}
	if record.Joined {
		p.betaWaiting = p.betaAfter.next(t)
	}
	script := &statusScript{results: []statusResult{
		{status: status("", "127.0.0.3")},
		{status: status("127.0.0.2", "127.0.0.3")},
	}}
	dial := dialFrom("127.0.0.2")
	dialling := &peerservice.Discovery{
		Dirs: alpha, Facts: setup.facts, Machine: "alpha", FarmUser: true, Operator: "operator",
		Status: script.read, Port: p.port, After: p.after.After, Release: setup.alphaRelease,
		Dial: func(ctx context.Context, address string) (net.Conn, error) {
			conn, err := dial(ctx, setup.route(address))
			if err != nil {
				return nil, err
			}
			signalled := &signalConn{Conn: conn, closed: make(chan struct{})}
			p.exchanges <- signalled.closed
			return signalled, nil
		},
	}
	p.dialling, p.rounds = dialling, watchRounds(dialling)
	p.stopAlpha = run(t, dialling)
	return p
}

// addThird starts machine "gamma" at 127.0.0.4, which lists both machines of p and dials them, and returns it.
func (p *pair) addThird(t *testing.T) peerengine.Dirs {
	t.Helper()
	gamma := machine(t, "gamma")
	script := &statusScript{results: []statusResult{{status: statusOf(t, "127.0.0.4", "127.0.0.2", "127.0.0.3")}}}
	run(t, &peerservice.Discovery{
		Dirs: gamma, Facts: netkit.StandInHubFacts{Set: "one"}, Machine: "gamma", FarmUser: true, Operator: "operator",
		Status: script.read, Port: p.port, After: newFakeAfter().After, Dial: dialFrom("127.0.0.4"),
	})
	return gamma
}

// fireBeta ends beta's outstanding wait and returns once beta asks for its next one.
func (p *pair) fireBeta(t *testing.T) {
	t.Helper()
	p.betaWaiting.fire <- time.Time{}
	p.betaWaiting = p.betaAfter.next(t)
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

// peersOf returns the peer entries of dirs.
func peersOf(t *testing.T, dirs peerengine.Dirs) []peerengine.Peer {
	t.Helper()
	record, err := peerengine.ReadRecord(dirs)
	if err != nil {
		t.Fatal(err)
	}
	return record.Peers
}

// peerNames returns the names of the peers of dirs, sorted.
func peerNames(t *testing.T, dirs peerengine.Dirs) []string {
	t.Helper()
	var names []string
	for _, peer := range peersOf(t, dirs) {
		names = append(names, peer.Name)
	}
	slices.Sort(names)
	return names
}

// meetingState is what a test expects of one recorded meeting.
type meetingState struct {
	linked, mail bool
	cause        string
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
		states[meeting.Machine] = meetingState{linked: meeting.Linked, mail: meeting.Mail, cause: meeting.Cause}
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

// lingeringMail is a stand-in mail whose lists keep letter after it is settled.
type lingeringMail struct {
	*netkit.StandInMachineMail
	letter farmwire.PeerMail
}

// Outbound implements peerservice.MachineMail.
func (m lingeringMail) Outbound(peer string) ([]farmwire.PeerMail, error) {
	held, err := m.StandInMachineMail.Outbound(peer)
	if !slices.ContainsFunc(held, func(letter farmwire.PeerMail) bool { return letter.ID == m.letter.ID }) {
		held = append([]farmwire.PeerMail{m.letter}, held...)
	}
	return held, err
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

// waitFor waits until done holds.
// A link records nothing a test can wait on.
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

// proxiedListener hands out each connection as from the one address of a port proxy.
type proxiedListener struct{ net.Listener }

// Accept returns the next connection, with its source hidden behind the port proxy's address.
func (l proxiedListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return proxiedConn{conn}, nil
}

// proxiedConn is a connection whose source a port proxy hides.
type proxiedConn struct{ net.Conn }

// RemoteAddr returns the port proxy's address in place of the source's.
func (proxiedConn) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.ParseIP("127.0.0.9")}
}

// runBehindProxy starts the machine of dirs, called name, listening at self behind a port proxy.
// It returns the machine's timer, a channel that receives each time a round of its dials ends, and what stops it.
func runBehindProxy(
	t *testing.T, dirs peerengine.Dirs, name, self string, port int, script *statusScript,
) (after *fakeAfter, rounds <-chan struct{}, stop func()) {
	t.Helper()
	after = newFakeAfter()
	discovery := &peerservice.Discovery{
		Dirs: dirs, Facts: netkit.StandInHubFacts{Set: "one"}, Machine: name, FarmUser: true, Operator: "operator",
		HiddenSource: true, WSLAddress: func() (netip.Addr, error) { return netip.MustParseAddr(self), nil },
		Status: script.read, Port: port, After: after.After,
		Listen: func(ctx context.Context, address string) (net.Listener, error) {
			var config net.ListenConfig
			listener, err := config.Listen(ctx, "tcp", address)
			return proxiedListener{listener}, err
		},
	}
	rounds = watchRounds(discovery)
	return after, rounds, run(t, discovery)
}

// callUnlearned connects to the machine at address under name, proves key and waits until it is told it is unlearned.
func callUnlearned(t *testing.T, address, name string, key ed25519.PrivateKey) {
	t.Helper()
	conn := connect(t, "127.0.0.5", address)
	link, _, err := sayHello(t, conn, name).Prove(func(ed25519.PublicKey) (ed25519.PrivateKey, error) { return key, nil })
	if err != nil {
		t.Fatalf("Prove() as %s = %v", name, err)
	}
	defer func() { _ = link.Close() }()
	send(t, link, farmwire.FramePeerVerdict, farmwire.PeerVerdict{})
	frame, err := link.Receive()
	if err != nil {
		t.Fatalf("Receive() as %s = %v; want the answering verdict", name, err)
	}
	var verdict farmwire.PeerVerdict
	if err := json.Unmarshal(frame.Body, &verdict); err != nil || verdict.Refusal != "unlearned" {
		t.Fatalf("the verdict on %s = %+v, %v; want it unlearned", name, verdict, err)
	}
}

// peerLabel opens every message of the handshake, ahead of the message's four-byte length.
const peerLabel = "lym-peer-link-1"

// relayMode says what a relay does to what the dialling side sends.
type relayMode int

const (
	relayClean relayMode = iota
	// relayTamper changes a byte of every frame after the proofs.
	relayTamper
	// relayKeepProof keeps the next proof back and ends its connection, and then turns to relayReplayProof.
	relayKeepProof
	// relayReplayProof sends the kept proof in place of the connection's own.
	relayReplayProof
)

// relay passes each connection made to it on to the answering service, as a process between the two would.
type relay struct {
	address string
	mu      sync.Mutex
	mode    relayMode
	proof   []byte
	carried bytes.Buffer
}

// startRelay returns a relay in mode that connects to target from 127.0.0.2.
func startRelay(t *testing.T, target string, mode relayMode) *relay {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.3:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	r := &relay{address: listener.Addr().String(), mode: mode}
	go func() {
		for {
			in, err := listener.Accept()
			if err != nil {
				return
			}
			dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP("127.0.0.2")}, Timeout: waitBound}
			out, err := dialer.Dial("tcp", target)
			if err != nil {
				_ = in.Close()
				continue
			}
			end := func() { _, _ = in.Close(), out.Close() }
			go func() {
				defer end()
				_, _ = io.Copy(out, r.carry(in))
			}()
			go func() {
				defer end()
				_, _ = io.Copy(in, r.carry(out))
			}()
			t.Cleanup(end)
		}
	}()
	return r
}

// carry returns what the relay passes on of from: everything it reads, changed as the mode says.
func (r *relay) carry(from net.Conn) io.Reader {
	reader, writer := io.Pipe()
	dialling := from.LocalAddr().String() == r.address
	go func() {
		defer writer.Close()
		// The dialling side's hello, key and proof come ahead of its first frame.
		for message := 0; dialling && message < 3; message++ {
			head := make([]byte, len(peerLabel)+4)
			if _, err := io.ReadFull(from, head); err != nil {
				return
			}
			body := make([]byte, binary.BigEndian.Uint32(head[len(peerLabel):]))
			if _, err := io.ReadFull(from, body); err != nil {
				return
			}
			passed := append(head, body...)
			if message == 2 {
				passed = r.passProof(passed)
			}
			if passed == nil || r.record(writer, passed) != nil {
				return
			}
		}
		chunk := make([]byte, 4096)
		for {
			n, err := from.Read(chunk)
			if err != nil {
				return
			}
			if dialling && r.currentMode() == relayTamper {
				chunk[n-1] ^= 1
			}
			if r.record(writer, chunk[:n]) != nil {
				return
			}
		}
	}()
	return reader
}

// passProof returns what to send for the dialling side's proof, nil to end the connection.
func (r *relay) passProof(proof []byte) []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch r.mode {
	case relayKeepProof:
		r.proof, r.mode = proof, relayReplayProof
		return nil
	case relayReplayProof:
		return r.proof
	}
	return proof
}

// record keeps a copy of data and writes it to writer.
func (r *relay) record(writer io.Writer, data []byte) error {
	r.mu.Lock()
	r.carried.Write(data)
	r.mu.Unlock()
	_, err := writer.Write(data)
	return err
}

// currentMode returns the mode the relay is in.
func (r *relay) currentMode() relayMode {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.mode
}

// setMode changes the relay's mode, also for connections already open.
func (r *relay) setMode(mode relayMode) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.mode = mode
}

// sawOfferText reports whether anything the relay carried holds an offer token in clear.
func (r *relay) sawOfferText() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return bytes.Contains(r.carried.Bytes(), []byte("lympeer1."))
}

// linkThrough has alpha of p dial and waits until both machines hold the link, whose connection stays open.
func linkThrough(t *testing.T, p *pair) {
	t.Helper()
	fireUntil(t, "alpha dials", func() { p.fire(t) }, func() bool { return hasLink(t, p.alpha, "beta", true) })
	awaitLinked(t, "alpha dialled", p.beta, "alpha", true)
	for len(p.exchanges) > 0 {
		<-p.exchanges
	}
}

// relayCases are what a relay between two peer services does to them.
var relayCases = []struct {
	name  string
	mode  relayMode
	check func(t *testing.T, p *pair, between *relay)
}{
	{"PassesEveryFrameAndReadsNoOffer", relayClean, func(t *testing.T, p *pair, between *relay) {
		linkThrough(t, p)
		if between.sawOfferText() {
			t.Error("the relay carried an offer token in clear; want every offer encrypted")
		}
	}},
	{"ChangesAFrameAndEndsTheConnection", relayClean, func(t *testing.T, p *pair, between *relay) {
		linkThrough(t, p)
		between.setMode(relayTamper)
		fireUntil(t, "a changed frame", func() { p.fire(t) }, func() bool { return hasLink(t, p.alpha, "beta", false) })
		awaitLinked(t, "a changed frame", p.beta, "alpha", false)
		for len(p.exchanges) > 0 {
			<-p.exchanges
		}
		p.recheck(t)
		if hasLink(t, p.alpha, "beta", true) || hasLink(t, p.beta, "alpha", true) {
			t.Error("a link opened over a connection whose frames were changed; want none")
		}
		between.setMode(relayClean)
		fireUntil(t, "a clean connection", func() { p.fire(t) }, func() bool { return hasLink(t, p.alpha, "beta", true) })
		awaitLinked(t, "a clean connection", p.beta, "alpha", true)
	}},
	{"ReplaysAProofAndIsRefused", relayKeepProof, func(t *testing.T, p *pair, between *relay) {
		p.recheck(t)
		if between.currentMode() != relayReplayProof {
			t.Fatal("the relay kept no proof of the first connection")
		}
		p.recheck(t)
		if names := peerNames(t, p.beta); len(names) != 0 {
			t.Errorf("beta's peers after a replayed proof = %q; want none", names)
		}
		wantMeetings(t, "a replayed proof", p.beta, map[string]meetingState{})
	}},
}

func TestJoinedMachinesLinkAndNoOtherDoes(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()

	oneHubPackages := []string{"git", "libssl-dev", "libunwind8", "libicu-dev"}

	t.Run("TwoLinkWithNoStepAndAThirdThatJoinsIsListedByBoth", func(t *testing.T) {
		t.Parallel()
		alpha, beta := machine(t, "alpha"), machine(t, "beta")
		p := startPairWith(t, alpha, beta, pairSetup{others: []string{"127.0.0.4"}})
		p.await(t)
		p.noExchange(t)

		linkThrough(t, p)

		// said is what an entry records of what its peer says of itself.
		type said struct {
			Name, SSH    string
			Mode         peerengine.Mode
			Sends, Farms bool
			Hubs         []peerengine.AcceptedHub
		}
		hubs := []peerengine.AcceptedHub{{Origin: firstHub, Packages: oneHubPackages}}
		for _, tt := range []struct {
			dirs peerengine.Dirs
			want said
		}{
			{alpha, said{"beta", "ssh://lymfarm@127.0.0.3:2222", peerengine.ModeFarmUser, true, true, hubs}},
			{beta, said{"alpha", "ssh://lymfarm@127.0.0.2:2222", peerengine.ModeFarmUser, true, true, hubs}},
		} {
			var got []said
			for _, peer := range peersOf(t, tt.dirs) {
				got = append(got, said{peer.Name, peer.SSH, peer.Mode, peer.Sends, peer.Farms, peer.Hubs})
			}
			if diff := cmp.Diff([]said{tt.want}, got); diff != "" {
				t.Errorf("the entry of %s mismatch (-want +got):\n%s", tt.want.Name, diff)
			}
		}

		// A hub added later reaches the peer over the link, and one that names an invalid package is left out.
		p.betaFacts.change(func(hubs []peerservice.Hub) []peerservice.Hub {
			return append(hubs,
				peerservice.Hub{Origin: "https://example.invalid/bad.git", Packages: []string{"Bad_Name"}},
				peerservice.Hub{Origin: secondHub, Packages: []string{"jq"}})
		})
		p.fireBeta(t)
		waitFor(t, "alpha records beta's added hub", func() bool { return len(peersOf(t, alpha)[0].Hubs) > 1 })
		var origins []string
		for _, hub := range peersOf(t, alpha)[0].Hubs {
			origins = append(origins, hub.Origin)
		}
		if diff := cmp.Diff([]string{firstHub, secondHub}, origins); diff != "" {
			t.Errorf("beta's hubs on alpha mismatch (-want +got):\n%s", diff)
		}

		gamma := p.addThird(t)
		awaitLinked(t, "gamma joined", alpha, "gamma", true)
		awaitLinked(t, "gamma joined", beta, "gamma", true)
		for _, tt := range []struct {
			dirs peerengine.Dirs
			want []string
		}{{alpha, []string{"beta", "gamma"}}, {beta, []string{"alpha", "gamma"}}, {gamma, []string{"alpha", "beta"}}} {
			waitFor(t, "each lists the other two", func() bool { return slices.Equal(peerNames(t, tt.dirs), tt.want) })
		}
	})

	t.Run("TwoBehindAPortProxyLinkByDiallingAndRecordNoCallerThroughIt", func(t *testing.T) {
		t.Parallel()
		alpha, beta, gamma := machine(t, "alpha"), machine(t, "beta"), machine(t, "gamma")
		port := freePort(t)
		betaScript := &statusScript{results: []statusResult{{status: recordedStatus(t, "127.0.0.3", "127.0.0.2")}}}
		// Beta asks for its first timer once it listens, so alpha starts only then.
		betaAfter, betaRounds, stopBeta := runBehindProxy(t, beta, "beta", "127.0.0.3", port, betaScript)
		betaWaiting := betaAfter.next(t)
		alphaScript := &statusScript{results: []statusResult{
			{status: recordedStatus(t, "127.0.0.2", "127.0.0.3")},
			{err: tailnet.ErrStaleFeed},
		}}
		after, _, _ := runBehindProxy(t, alpha, "alpha", "127.0.0.2", port, alphaScript)
		// Neither learns a caller through the proxy, so each has to dial the other.
		// Beta's first round can end before alpha listens.
		fireBeta := func() {
			fireRound(t, betaWaiting, betaRounds)
			betaWaiting = betaAfter.next(t)
		}
		fireUntil(t, "beta dials", fireBeta, func() bool { return hasLink(t, alpha, "beta", true) })
		awaitLinked(t, "beta dialled", beta, "alpha", true)

		after.next(t).fire <- time.Time{}
		after.next(t)
		if names := peerNames(t, alpha); !slices.Equal(names, []string{"beta"}) || !hasLink(t, alpha, "beta", true) {
			t.Errorf("alpha's peers on a stale feed = %q; want beta, still linked", names)
		}

		alphaPeers, betaPeers := peersOf(t, alpha), peersOf(t, beta)
		run(t, &peerservice.Discovery{
			Dirs: gamma, Facts: netkit.StandInHubFacts{Set: "one"}, Machine: "gamma", FarmUser: true, Operator: "operator",
			Status: (&statusScript{results: []statusResult{{status: statusOf(t, "127.0.0.4", "127.0.0.2", "127.0.0.3")}}}).read,
			Port:   port, After: newFakeAfter().After,
		})
		wantMeetings(t, "a caller through the proxy", gamma, map[string]meetingState{
			"alpha": {cause: peerservice.CausePeerUnlearned}, "beta": {cause: peerservice.CausePeerUnlearned},
		})
		for _, side := range []struct {
			dirs  peerengine.Dirs
			peers []peerengine.Peer
			other string
		}{{alpha, alphaPeers, "beta"}, {beta, betaPeers, "alpha"}} {
			if diff := cmp.Diff(side.peers, peersOf(t, side.dirs)); diff != "" {
				t.Errorf("the peers beside %s changed (-want +got):\n%s", side.other, diff)
			}
			if met := meetingsOf(t, side.dirs); len(met) != 1 || !met[side.other].linked {
				t.Errorf("meetings = %+v; want the link to %s alone", met, side.other)
			}
		}

		// More callers than alpha keeps proved keys for, and beta still links with the key it holds of alpha.
		for i := range 257 {
			callUnlearned(t, net.JoinHostPort("127.0.0.2", strconv.Itoa(port)), fmt.Sprintf("caller%d", i), netkit.Signer(trustedSeed))
		}
		if _, err := os.Stat(alpha.KeyPath("caller0")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("stat of alpha's key for the first caller = %v; want no key file", err)
		}
		stopBeta()
		awaitLinked(t, "beta stopped", alpha, "beta", false)
		runBehindProxy(t, beta, "beta", "127.0.0.3", port, betaScript)
		awaitLinked(t, "beta came back", alpha, "beta", true)
	})

	for _, tt := range []struct {
		name string
		node func(node *tailnet.Node)
	}{
		{"AMachineOfAnotherUser", func(node *tailnet.Node) { node.UserID++ }},
		{"ATaggedMachine", func(node *tailnet.Node) { node.Tags = []string{"tag:server"} }},
	} {
		t.Run(tt.name+"DoesNotLink", func(t *testing.T) {
			t.Parallel()
			alpha, beta := machine(t, "alpha"), machine(t, "beta")
			// A service that was killed leaves its open link on record.
			// This one is to a machine that stays away, and holds the cause of a connection refused beside it.
			killed := peerservice.Meeting{
				Machine: "gamma", Linked: true, SSH: true, Mail: true, Cause: peerservice.CauseNameHeld,
			}
			if err := peerservice.RecordMeeting(alpha, killed); err != nil {
				t.Fatal(err)
			}
			p := startPairWith(t, alpha, beta, pairSetup{node: tt.node})

			// Alpha asks for its next timer once it has acted on the status that holds its address.
			p.await(t).fire <- time.Time{}
			p.waiting = nil
			p.await(t)

			p.noExchange(t)
			wantMeetings(t, "alpha", alpha, map[string]meetingState{"gamma": {}})
			if a, b := peerNames(t, alpha), peerNames(t, beta); len(a) != 0 || len(b) != 0 {
				t.Errorf("peers = %q and %q; want none", a, b)
			}
		})
	}

	t.Run("AMachineThatHasNotJoinedDoesNotLink", func(t *testing.T) {
		t.Parallel()
		alpha, beta := machine(t, "alpha"), machine(t, "beta")
		if err := os.WriteFile(beta.RecordPath(), []byte(`{"peers":[]}`), 0o644); err != nil {
			t.Fatal(err)
		}
		p := startPair(t, alpha, beta)

		p.fire(t)

		p.noExchange(t)
		if a, b := peerNames(t, alpha), peerNames(t, beta); len(a) != 0 || len(b) != 0 {
			t.Errorf("peers = %q and %q; want none", a, b)
		}
	})

	for _, tt := range []struct{ name, node string }{
		// The recorded status gives the node this id.
		{"FromTheSameNode", "nXk4Rt9CNTRL"},
		{"FromAnotherNode", "node-other"},
	} {
		t.Run("AKnownNameUnderANewKeyIsRefused"+tt.name, func(t *testing.T) {
			t.Parallel()
			alpha, beta := machine(t, "alpha"), machine(t, "beta")
			if _, err := peerengine.LearnPeer(alpha, peerengine.Sighting{
				Name: "beta", PublicKey: "ssh-ed25519 AAAAheld", NodeID: tt.node, Vouched: true,
			}, true); err != nil {
				t.Fatal(err)
			}
			held := peersOf(t, alpha)
			p := startPair(t, alpha, beta)

			p.recheck(t)

			wantMeetings(t, "alpha", alpha, map[string]meetingState{"beta": {cause: peerservice.CauseNameHeld}})
			wantMeetings(t, "beta", beta, map[string]meetingState{"alpha": {cause: peerservice.CausePeerNameHeld}})
			if diff := cmp.Diff(held, peersOf(t, alpha)); diff != "" {
				t.Errorf("alpha's entry changed (-want +got):\n%s", diff)
			}
		})
	}

	for _, tt := range []struct {
		name string
		// holder holds the other machine of the pair under an earlier name.
		holder string
	}{{"AndIsDialled", "alpha"}, {"AndDials", "beta"}} {
		t.Run("ARenamedMachineProvingItsKeyKeepsItsEntry"+tt.name, func(t *testing.T) {
			t.Parallel()
			alpha, beta := machine(t, "alpha"), machine(t, "beta")
			holder, renamed, newName := alpha, beta, "beta"
			if tt.holder == "beta" {
				holder, renamed, newName = beta, alpha, "alpha"
			}
			key, err := peerengine.DiscoveryKey(renamed, tt.holder, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := peerengine.DiscoveryKey(holder, "earlier", time.Now()); err != nil {
				t.Fatal(err)
			}
			sighting := peerengine.Sighting{Name: "earlier", PublicKey: key, Vouched: true}
			if _, err := peerengine.LearnPeer(holder, sighting, true); err != nil {
				t.Fatal(err)
			}
			p := startPair(t, alpha, beta)

			linkThrough(t, p)

			peers := peersOf(t, holder)
			if len(peers) != 1 || peers[0].Name != newName || peers[0].PublicKey != key {
				t.Errorf("the holder's peers = %+v; want %s alone under the key it was held by", peers, newName)
			}
		})
	}

	t.Run("AStartedListenerGetsItsFarmConnectionAtOnceAndABlockedPeerLosesAllAndStaysOut", func(t *testing.T) {
		t.Parallel()
		alpha, beta := machine(t, "alpha"), machine(t, "beta")
		listener, twin, tokenless := newPipeFarmEnd(), newPipeFarmEnd(), newPipeFarmEnd()
		server := holdingFarmEnd{pipeFarmEnd: newPipeFarmEnd(), hub: "late", released: make(chan struct{})}
		const token = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
		facts := &mutableFacts{hubs: []peerservice.Hub{
			{Origin: firstHub, Name: "one", Row: "go", OtherRows: []string{"python"}, Token: token, Listener: listener},
			{Origin: secondHub, Name: "second", Row: "go", Listener: tokenless},
			{Origin: firstHub, Name: "twin", Row: "go", Token: token, Listener: twin},
		}}
		p := startPairWith(t, alpha, beta, pairSetup{facts: facts, betaFarmServer: server})
		linkThrough(t, p)

		// The two hubs of one origin each get a connection, in either order.
		byHub := map[string]pipeConnection{}
		for range 2 {
			connection := server.next(t)
			byHub[connection.pairing.Hub] = connection
		}
		served, twinServed := byHub["one"], byHub["twin"]
		if served.far == nil || twinServed.far == nil {
			t.Fatalf("beta's farm server took connections of %v; want one of hub one and one of hub twin", slices.Collect(maps.Keys(byHub)))
		}
		want := farmwire.Pairing{
			Hub: "one", Token: token, HandshakeVersion: farmwire.HandshakeVersion,
			Peer: "alpha", Farm: "beta", Origin: firstHub, Row: "go", OtherRows: []string{"python"},
		}
		if diff := cmp.Diff(want, served.pairing); diff != "" {
			t.Errorf("the pairing beta's farm server took mismatch (-want +got):\n%s", diff)
		}
		// A try that beta refused left the listener's end closed, so the connection carried is the first that takes bytes.
		taken := listener.next(t)
		for {
			if _, err := taken.far.Write([]byte("to the farm")); err == nil {
				break
			}
			taken = listener.next(t)
		}
		wantBytes(t, served.far, "to the farm")
		if _, err := served.far.Write([]byte("to the hub")); err != nil {
			t.Fatalf("Write() = %v", err)
		}
		wantBytes(t, taken.far, "to the hub")
		if len(tokenless.connected) != 0 {
			t.Error("a hub with no farm token got a farm connection; want none")
		}

		// Alpha's timers stand still and a failed try is never made again by itself, so only the signals reach the new hub.
		peerservice.HoldFarmTries(p.dialling)
		late := &lateFarmEnd{pipeFarmEnd: newPipeFarmEnd(), refused: make(chan struct{}, 1)}
		facts.change(func(hubs []peerservice.Hub) []peerservice.Hub {
			return append(hubs, peerservice.Hub{Origin: secondHub, Name: "late", Row: "go", Token: token, Listener: late})
		})
		signalListener := func() {
			if err := peerservice.SignalFarmListener(alpha); err != nil {
				t.Fatal(err)
			}
		}
		signalListener()
		select {
		case <-late.refused:
		case <-time.After(waitBound):
			t.Fatal("alpha did not try the farm connection of a hub added while it ran")
		}
		late.listens.Store(true)
		fireUntil(t, "the late hub's farm connection opens", signalListener, func() bool { return len(server.connected) > 0 })
		lateServed := server.next(t)
		if got := lateServed.pairing.Hub; got != "late" {
			t.Errorf("beta's farm server took a connection of hub %q; want late", got)
		}

		// The farm connection was dialled as an exchange is, and only exchanges are to be awaited below.
		for len(p.exchanges) > 0 {
			<-p.exchanges
		}

		// The late hub's connection is still opening when alpha ends the ones of the peer it blocked.
		if _, _, err := peerengine.BlockPeer(alpha, "beta", true); err != nil {
			t.Fatal(err)
		}
		p.fire(t)
		close(server.released)

		for side, far := range map[string]net.Conn{
			"the listener": taken.far, "the farm server": served.far, "the farm server for the late hub": lateServed.far,
		} {
			if _, err := far.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
				t.Errorf("Read() on %s's end after the block = %v; want end-of-file", side, err)
			}
		}
		awaitLinked(t, "alpha blocked beta", alpha, "beta", false)
		waitFor(t, "beta records the block", func() bool { return peersOf(t, beta)[0].BlockedBy })
		p.recheck(t)
		wantMeetings(t, "after a new dial", alpha, map[string]meetingState{"beta": {cause: peerservice.CauseBlocked}})
		wantMeetings(t, "after a new dial", beta, map[string]meetingState{"alpha": {cause: peerservice.CauseBlockedBy}})
		if names := peerNames(t, alpha); len(names) != 0 {
			t.Errorf("alpha's peers = %q; want none", names)
		}

		// Beta comes back under a new name, from the same node and with its key.
		p.stopBeta()
		script := &statusScript{results: []statusResult{{status: recordedStatus(t, "127.0.0.3", "127.0.0.2")}}}
		run(t, &peerservice.Discovery{
			Dirs: beta, Facts: netkit.StandInHubFacts{Set: "one"}, Machine: "beta-renamed", FarmUser: true, Operator: "operator",
			Status: script.read, Port: p.port, After: newFakeAfter().After, Dial: dialFrom("127.0.0.3"),
		})

		wantMeetings(t, "a new name", alpha, map[string]meetingState{
			"beta": {cause: peerservice.CauseBlocked}, "beta-renamed": {cause: peerservice.CauseBlocked},
		})
		if names := peerNames(t, alpha); len(names) != 0 {
			t.Errorf("alpha's peers after a new name = %q; want none", names)
		}
		if !peersOf(t, beta)[0].BlockedBy {
			t.Error("beta's entry of alpha records no block; want it kept")
		}
	})

	t.Run("AStaleFeedKeepsTheDestinationAMachineNamesToThePeerItDialled", func(t *testing.T) {
		t.Parallel()
		alpha, beta := machine(t, "alpha"), machine(t, "beta")
		port, facts := freePort(t), newMutableFacts(t)
		betaAfter, after := newFakeAfter(), newFakeAfter()
		betaScript := &statusScript{results: []statusResult{{status: recordedStatus(t, "127.0.0.3", "127.0.0.2")}}}
		run(t, &peerservice.Discovery{
			Dirs: beta, Facts: netkit.StandInHubFacts{Set: "one"}, Machine: "beta", FarmUser: true, Operator: "operator",
			Status: betaScript.read, Port: port, After: betaAfter.After,
			Dial: func(context.Context, string) (net.Conn, error) { return nil, errors.New("beta only answers") },
		})
		// Beta asks for its first timer once it listens, so alpha starts only then.
		betaAfter.next(t)
		script := &statusScript{results: []statusResult{
			{status: recordedStatus(t, "127.0.0.2", "127.0.0.3")},
			{err: tailnet.ErrStaleFeed},
		}}
		run(t, &peerservice.Discovery{
			Dirs: alpha, Facts: facts, Machine: "alpha", FarmUser: true, Operator: "operator",
			Status: script.read, Port: port, After: after.After, Dial: dialFrom("127.0.0.2"),
		})
		awaitLinked(t, "alpha dialled", alpha, "beta", true)
		awaitLinked(t, "alpha dialled", beta, "alpha", true)

		// The first fired read finds the feed stale, and the second sends a round after it.
		after.next(t).fire <- time.Time{}
		waiting := after.next(t)
		facts.change(func(hubs []peerservice.Hub) []peerservice.Hub {
			return append(hubs, peerservice.Hub{Origin: secondHub, Packages: []string{"jq"}})
		})
		waiting.fire <- time.Time{}
		waitFor(t, "beta records alpha's added hub", func() bool { return len(peersOf(t, beta)[0].Hubs) > 1 })

		if got, want := peersOf(t, beta)[0].SSH, "ssh://lymfarm@127.0.0.2:2222"; got != want {
			t.Errorf("alpha's destination on beta after a stale feed = %q; want %q", got, want)
		}
	})

	t.Run("LinkOverSSHWithNoTailnetAndRefuseAProvenKeyNoEntryAdmits", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS == "windows" {
			t.Skip("no stand-in for ssh is installed on Windows")
		}
		// The link socket's path must fit a unix socket address, which a test's own temp directory can overrun.
		alpha, beta := machine(t, "alpha"), machineUnder(t, farmkit.ShortDir(t), "beta")
		gamma := machine(t, "gamma")
		// keyFor returns the key the machine of dirs keeps for peer.
		keyFor := func(dirs peerengine.Dirs, peer string) string {
			key, err := peerengine.DiscoveryKey(dirs, peer, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			return key
		}
		admit := func(dirs peerengine.Dirs, name, key string, link peerengine.SSHLink) {
			learned, err := peerengine.AdmitPeer(dirs, peerengine.Offer{Machine: name, PublicKey: key}, link, true)
			if err != nil || learned.Verdict != peerengine.LearnAdmitted {
				t.Fatalf("AdmitPeer(%s) = %+v, %v; want it admitted", name, learned, err)
			}
		}
		// Alpha runs the stand-in for ssh, whose destination is the socket it reaches.
		admit(alpha, "beta", keyFor(beta, "alpha"), peerengine.SSHLink{Destination: peerservice.LinkSocketPath(beta)})
		admit(beta, "alpha", keyFor(alpha, "beta"), peerengine.SSHLink{Admitted: true})
		admit(gamma, "beta", keyFor(beta, "gamma"), peerengine.SSHLink{Destination: "operator@beta"})
		betaFacts := newMutableFacts(t)
		// serve runs the service of a machine with no tailnet, which opens its SSH sessions with dialSSH.
		serve := func(
			dirs peerengine.Dirs, name string, facts peerservice.HubFacts,
			dialSSH func(context.Context, peerengine.Dirs, peerengine.Peer) (net.Conn, error),
		) *fakeAfter {
			after := newFakeAfter()
			script := &statusScript{results: []statusResult{{status: recordedStatus(t, "", "127.0.0.9")}}}
			run(t, &peerservice.Discovery{
				Dirs: dirs, Facts: facts, Machine: name, FarmUser: true, Operator: "operator",
				Status: script.read, After: after.After, DialSSH: dialSSH,
			})
			return after
		}
		// Beta asks for its first timer once it listens, so the others start only then.
		betaAfter := serve(beta, "beta", betaFacts, nil)
		betaWaiting := betaAfter.next(t)

		alphaAfter := serve(alpha, "alpha", netkit.StandInHubFacts{Set: "one"}, nil)

		awaitLinked(t, "alpha logged in", alpha, "beta", true)
		awaitLinked(t, "alpha logged in", beta, "alpha", true)

		// A later round over the link names no destination, and the link reads as one over SSH on both sides.
		betaFacts.change(func(hubs []peerservice.Hub) []peerservice.Hub {
			return append(hubs, peerservice.Hub{Origin: secondHub, Packages: []string{"jq"}})
		})
		betaWaiting.fire <- time.Time{}
		waitFor(t, "alpha records beta's added hub", func() bool { return len(peersOf(t, alpha)[0].Hubs) > 1 })
		if got := peersOf(t, alpha)[0].SSH; got != "" {
			t.Errorf("beta's destination on alpha over SSH = %q; want none", got)
		}
		for _, dirs := range []peerengine.Dirs{alpha, beta} {
			meetings, err := peerservice.ReadMeetings(dirs)
			if err != nil || len(meetings) != 1 || !meetings[0].SSH {
				t.Errorf("ReadMeetings() = %+v, %v; want one link over SSH", meetings, err)
			}
		}

		serve(gamma, "gamma", netkit.StandInHubFacts{Set: "one"},
			func(context.Context, peerengine.Dirs, peerengine.Peer) (net.Conn, error) {
				return net.Dial("unix", peerservice.LinkSocketPath(beta))
			})

		wantMeetings(t, "a key no entry of beta admits", gamma, map[string]meetingState{"beta": {cause: peerservice.CausePeerUnlearned}})
		if names := peerNames(t, beta); !slices.Equal(names, []string{"alpha"}) {
			t.Errorf("beta's peers = %q; want alpha alone", names)
		}

		if _, _, err := peerengine.BlockPeer(alpha, "beta", true); err != nil {
			t.Fatal(err)
		}
		alphaAfter.next(t).fire <- time.Time{}
		waitFor(t, "beta is told of the block over SSH", func() bool { return peersOf(t, beta)[0].BlockedBy })
	})

	t.Run("CarriesLettersBothWaysOverALinkAndSettlesEachAnswer", func(t *testing.T) {
		t.Parallel()
		alpha, beta := machine(t, "alpha"), machine(t, "beta")
		posted := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
		toBeta := farmwire.PeerMail{From: "al:orch", ID: 7, To: "be:orch", Body: "hello", Posted: posted}
		toNoOne := farmwire.PeerMail{From: "al:orch", ID: 8, To: "be:driver", Body: "for no one", Posted: posted}
		toAlpha := farmwire.PeerMail{From: "be:orch", ID: 3, To: "al:orch", ReplyTo: 7, Body: "hello back", Posted: posted}
		alphaMail := &netkit.StandInMachineMail{Orchs: []string{"al:orch"}}
		alphaMail.Hold("beta", toBeta, toNoOne)
		betaMail := &netkit.StandInMachineMail{Orchs: []string{"be:orch"}}
		betaMail.Hold("alpha", toAlpha)
		// Alpha names beta as a machine whose orch it trusts, and beta names none.
		betaKey, err := peerengine.DiscoveryKey(beta, "alpha", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		trust := peerengine.JoinRequest{
			TrustOrch: &[]string{"beta"}, Found: []peerengine.Sighting{{Name: "beta", PublicKey: betaKey}}, FarmUser: true,
		}
		if _, err := peerengine.Join(alpha, trust); err != nil {
			t.Fatal(err)
		}

		port := freePort(t)
		script := &statusScript{results: []statusResult{
			{status: recordedStatus(t, "", "127.0.0.3")},
			{status: recordedStatus(t, "127.0.0.2", "127.0.0.3")},
		}}
		after, betaAfter := newFakeAfter(), newFakeAfter()
		betaScript := &statusScript{results: []statusResult{{status: recordedStatus(t, "127.0.0.3", "127.0.0.2")}}}
		answering := &peerservice.Discovery{
			Dirs: beta, Facts: netkit.StandInHubFacts{Set: "one"}, Mail: betaMail, Machine: "beta", FarmUser: true,
			Operator: "operator", Status: betaScript.read, Port: port, After: betaAfter.After, Dial: dialFrom("127.0.0.3"),
		}
		peerservice.HoldMailTimer(answering)
		answeringRounds := watchRounds(answering)
		run(t, answering)
		// Beta asks for its first timer once it listens, so alpha starts only then.
		betaAfter.next(t)
		// A dial of beta's that reached alpha would open a second link, whose replacement sends answers again.
		select {
		case <-answeringRounds:
		case <-time.After(waitBound):
			t.Fatal("beta's first round of dials did not end")
		}
		dialling := &peerservice.Discovery{
			Dirs: alpha, Facts: netkit.StandInHubFacts{Set: "one"}, Machine: "alpha", FarmUser: true,
			Mail:     lingeringMail{StandInMachineMail: alphaMail, letter: toBeta},
			Operator: "operator", Status: script.read, Port: port, After: after.After, Dial: dialFrom("127.0.0.2"),
		}
		peerservice.HoldMailTimer(dialling)
		rounds := watchRounds(dialling)
		run(t, dialling)
		fire := func() { fireRound(t, after.next(t), rounds) }

		fireUntil(t, "alpha dials", fire, func() bool { return hasLink(t, alpha, "beta", true) })
		waitFor(t, "every letter is answered", func() bool { return len(alphaMail.Settled()) == 2 && len(betaMail.Settled()) == 1 })

		// The links' timers never fire again, so only the signal of a post can carry these two.
		laterToBeta := farmwire.PeerMail{From: "al:orch", ID: 9, To: "be:orch", Body: "after a quiet time", Posted: posted}
		alphaMail.Hold("beta", laterToBeta)
		if err := peerservice.SignalMail(alpha); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the letter posted on the idle link is answered", func() bool { return len(alphaMail.Settled()) == 3 })
		laterToAlpha := farmwire.PeerMail{From: "be:orch", ID: 4, To: "al:orch", ReplyTo: 9, Body: "answered at once", Posted: posted}
		betaMail.Hold("alpha", laterToAlpha)
		if err := peerservice.SignalMail(beta); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the reply posted on the idle link is answered", func() bool { return len(betaMail.Settled()) == 2 })

		wantBetaTook := []netkit.DeliveredLetter{{Peer: "alpha", Letter: toBeta}, {Peer: "alpha", Letter: laterToBeta}}
		if diff := cmp.Diff(wantBetaTook, betaMail.Delivered()); diff != "" {
			t.Errorf("letters beta took mismatch (-want +got):\n%s", diff)
		}
		wantAlphaTook := []netkit.DeliveredLetter{
			{Peer: "beta", TrustOrch: true, Letter: toAlpha}, {Peer: "beta", TrustOrch: true, Letter: laterToAlpha},
		}
		if diff := cmp.Diff(wantAlphaTook, alphaMail.Delivered()); diff != "" {
			t.Errorf("letters alpha took mismatch (-want +got):\n%s", diff)
		}
		wantAlphaSettled := []netkit.SettledLetter{
			{Peer: "beta", Letter: toBeta},
			{Peer: "beta", Letter: toNoOne, Refusal: "no orch of this machine is called be:driver"},
			{Peer: "beta", Letter: laterToBeta},
		}
		if diff := cmp.Diff(wantAlphaSettled, alphaMail.Settled()); diff != "" {
			t.Errorf("answers alpha settled mismatch (-want +got):\n%s", diff)
		}
		wantBetaSettled := []netkit.SettledLetter{{Peer: "alpha", Letter: toAlpha}, {Peer: "alpha", Letter: laterToAlpha}}
		if diff := cmp.Diff(wantBetaSettled, betaMail.Settled()); diff != "" {
			t.Errorf("answers beta settled mismatch (-want +got):\n%s", diff)
		}
		if got := meetingsOf(t, alpha)["beta"]; got != (meetingState{linked: true, mail: true}) {
			t.Errorf("alpha's meeting with beta = %+v; want a link that carries mail", got)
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

		// The last row's offer names the hello's machine under a key its connection did not prove.
		// Each row says hello under a name of its own, since a name held under another key is refused earlier.
		for _, row := range []struct {
			hello, offered string
		}{{"gamma1", "delta"}, {"gamma2", "alpha"}, {"gamma3", "gamma3"}} {
			offered := row.offered
			other, unproved := machine(t, "other-"+row.hello), machine(t, "unproved-"+row.hello)
			word, err := peerengine.BuildOffer(other, peerengine.OfferRequest{Machine: offered, Peer: "alpha", Mode: peerengine.ModeNone})
			if err != nil {
				t.Fatal(err)
			}
			token, err := peerengine.EncodeOffer(word)
			if err != nil {
				t.Fatal(err)
			}
			signing := other
			if offered == row.hello {
				signing = unproved
				if _, err := peerengine.DiscoveryKey(unproved, "alpha", time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			key, err := peerengine.PeerPrivateKey(signing, "alpha")
			if err != nil {
				t.Fatal(err)
			}
			conn := connect(t, "127.0.0.9", net.JoinHostPort("127.0.0.2", strconv.Itoa(port)))
			link, _, err := sayHello(t, conn, row.hello).Prove(func(ed25519.PublicKey) (ed25519.PrivateKey, error) { return key, nil })
			if err != nil {
				t.Fatalf("Prove() = %v", err)
			}
			t.Cleanup(func() { _ = link.Close() })
			send(t, link, farmwire.FramePeerVerdict, farmwire.PeerVerdict{})
			if frame, err := link.Receive(); err != nil || frame.Type != farmwire.FramePeerVerdict {
				t.Fatalf("Receive() = frame type %d, %v; want the answering verdict", frame.Type, err)
			}
			send(t, link, farmwire.FramePeerOffer, farmwire.PeerOffer{Token: token})
			if frame, err := link.Receive(); err == nil {
				t.Errorf("offer naming %s: received frame type %d; want the connection ended", offered, frame.Type)
			}
			for _, peer := range peersOf(t, alpha) {
				if peer.Mode != "" || peer.Name != row.hello && peer.Name == offered {
					t.Errorf("offer naming %s: alpha's entry %+v; want nothing taken from the offer", offered, peer)
				}
			}
			if _, err := os.Stat(alpha.KeyPath(offered)); offered != row.hello && !errors.Is(err, os.ErrNotExist) {
				t.Errorf("offer naming %s: stat of its key = %v; want no key file", offered, err)
			}
		}
	})

	t.Run("ARoundOfAskingReturnsARunningServicesKeysAndChangesNothingThere", func(t *testing.T) {
		t.Parallel()
		alpha, beta := machine(t, "alpha"), machine(t, "beta")
		port, betaAfter := freePort(t), newFakeAfter()
		betaScript := &statusScript{results: []statusResult{{status: recordedStatus(t, "127.0.0.3", "127.0.0.2")}}}
		run(t, &peerservice.Discovery{
			Dirs: beta, Facts: netkit.StandInHubFacts{Set: "one"}, Machine: "beta", FarmUser: true, Operator: "operator",
			Status: betaScript.read, Port: port, After: betaAfter.After,
			Dial: func(context.Context, string) (net.Conn, error) { return nil, errors.New("beta only answers") },
		})
		betaAfter.next(t)
		held := peersOf(t, beta)
		script := &statusScript{results: []statusResult{{status: recordedStatus(t, "127.0.0.2", "127.0.0.3")}}}

		got, err := peerservice.AskRound(context.Background(), &peerservice.Discovery{
			Dirs: alpha, Machine: "alpha", Status: script.read, Port: port, Dial: dialFrom("127.0.0.2"),
		})

		if err != nil {
			t.Fatalf("AskRound() failed: %v", err)
		}
		// Beta made its key for alpha when it was asked, and this returns that key.
		key, err := peerengine.DiscoveryKey(beta, "alpha", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		release := lymrelease.EncodeKey(netkit.Signer(trustedSeed).Public().(ed25519.PublicKey))
		// The recorded status gives the node this id.
		want := []peerservice.Found{{Machine: "beta", PublicKey: key, ReleaseKey: release, Node: "nXk4Rt9CNTRL"}}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("AskRound() mismatch (-want +got):\n%s", diff)
		}
		if diff := cmp.Diff(held, peersOf(t, beta)); diff != "" {
			t.Errorf("beta's peers changed (-want +got):\n%s", diff)
		}
		wantMeetings(t, "beta", beta, map[string]meetingState{})
	})

	for _, tt := range relayCases {
		t.Run("ARelayThat"+tt.name, func(t *testing.T) {
			t.Parallel()
			port := freePort(t)
			between := startRelay(t, net.JoinHostPort("127.0.0.3", strconv.Itoa(port)), tt.mode)
			setup := pairSetup{port: port, route: func(string) string { return between.address }}
			p := startPairWith(t, machine(t, "alpha"), machine(t, "beta"), setup)
			tt.check(t, p, between)
		})
	}
}

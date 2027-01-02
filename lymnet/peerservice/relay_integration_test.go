// relay_integration_test.go has three peer services meet, of which the first and the third reach only the middle one.
// It checks what the middle one connects as a relay, over the tailnet and over SSH logins, and what it cannot change.

package peerservice_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
	"github.com/Knatte18/lymnet/tailnet"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// farmPlayer is a FarmEnd whose farm grants each lease and answers a run once the test lets it.
type farmPlayer struct {
	// connected receives once per farm connection that opened.
	connected chan struct{}
	// started receives the command of each run whose tree has ended, which finish then lets end.
	started chan string
	finish  chan struct{}
}

// newFarmPlayer returns a farmPlayer that holds up to 16 unread connections, commands and finishes each.
func newFarmPlayer() farmPlayer {
	return farmPlayer{connected: make(chan struct{}, 16), started: make(chan string, 16), finish: make(chan struct{}, 16)}
}

// ConnectFarm implements peerservice.FarmEnd.
func (f farmPlayer) ConnectFarm(context.Context, farmwire.Pairing) (net.Conn, error) {
	near, far := net.Pipe()
	go func() {
		defer far.Close()
		// The caller's context ends once the connection is handed over.
		conn, err := farmwire.Handshake(context.Background(), far, farmwire.RoleFarm, farmkit.Token, rand.Reader, farmwire.DefaultTiming())
		if err != nil {
			return
		}
		defer conn.Close()
		hello := farmwire.Hello{BuildID: "build-1", Protocol: farmwire.ProtocolVersion, Slots: 1, Machine: "gamma", PeerName: "gamma"}
		if conn.Send(farmkit.FrameOf(farmwire.FrameHello, 0, hello)) != nil {
			return
		}
		f.connected <- struct{}{}
		f.serve(conn)
	}()
	return near, nil
}

// serve answers the leases and runs of one connection until it ends.
func (f farmPlayer) serve(conn *farmwire.Conn) {
	for {
		frame, err := conn.Receive()
		if err != nil {
			return
		}
		var reply farmwire.Frame
		switch frame.Type {
		case farmwire.FrameLeaseRequest:
			reply = farmkit.FrameOf(farmwire.FrameLeaseAnswer, frame.RunID,
				farmwire.LeaseAnswer{RunID: frame.RunID, Granted: true, Slots: 1, Machine: "gamma", Tree: "/tree"})
		case farmwire.FrameRunStart:
			f.started <- string(frame.Body)
			continue
		case farmwire.FrameRunEnd:
			<-f.finish
			reply = farmkit.FrameOf(farmwire.FrameRunEnd, frame.RunID, farmwire.RunResult{Started: true})
		default:
			continue
		}
		if conn.Send(reply) != nil {
			return
		}
	}
}

// relayTap sees every piece the middle machine relays, and changes one byte of each while told to.
type relayTap struct {
	mu      sync.Mutex
	carried bytes.Buffer
	tamper  bool
}

// piece records the relayed bytes of piece, and then changes its last byte in place while the tap tampers.
func (r *relayTap) piece(piece []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.carried.Write(piece)
	if r.tamper && len(piece) > 0 {
		piece[len(piece)-1] ^= 1
	}
}

// startTampering has the tap change one byte of each later piece that is not empty.
func (r *relayTap) startTampering() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tamper = true
}

// saw reports whether anything the machine relayed holds text in clear.
func (r *relayTap) saw(text string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return bytes.Contains(r.carried.Bytes(), []byte(text))
}

// trio is three machines: "alpha" and "gamma" each reach "beta", and neither reaches the other.
// Alpha's hub sends its runs to gamma, through a listener of its own.
type trio struct {
	alpha, beta, gamma peerengine.Dirs
	listener           farmlisten.Paths
	farm               farmPlayer
	tap                *relayTap
	betaFacts          *mutableFacts
	alphaStatus        *mutableStatus
	gammaStatus        *mutableStatus
	alphaAfter         *fakeAfter
	betaAfter          *fakeAfter
	gammaAfter         *fakeAfter
	stopBeta           func()
	// alphaSessions, when set, takes each session alpha opens over its login.
	alphaSessions chan *pausedSession
	// beforeGamma, when set, runs once alpha and beta are linked and before gamma's service starts.
	beforeGamma func()
}

// pausedSession is a connection whose writes wait while it is paused.
type pausedSession struct {
	net.Conn
	mu sync.Mutex
	// resumed is closed once the writes go on, and nil before the first pause.
	resumed chan struct{}
}

// Write implements io.Writer.
func (s *pausedSession) Write(piece []byte) (int, error) {
	s.mu.Lock()
	resumed := s.resumed
	s.mu.Unlock()
	if resumed != nil {
		<-resumed
	}
	return s.Conn.Write(piece)
}

// pause has each later write wait until the returned resume runs, which the test's end does otherwise.
func (s *pausedSession) pause(t *testing.T) (resume func()) {
	t.Helper()
	resumed := make(chan struct{})
	s.mu.Lock()
	s.resumed = resumed
	s.mu.Unlock()
	resume = sync.OnceFunc(func() { close(resumed) })
	t.Cleanup(resume)
	return resume
}

// earlyAskWatch is how long a test watches for a connection asked for too early.
// A machine that waits as it should passes however short this is.
const earlyAskWatch = 300 * time.Millisecond

// mutableStatus is a Status seam whose answer the test changes.
type mutableStatus struct {
	mu     sync.Mutex
	status tailnet.Status
}

// read returns the status last set, the zero Status before any, and a nil error.
func (s *mutableStatus) read(context.Context) (tailnet.Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status, nil
}

// set makes status the answer of every later read.
func (s *mutableStatus) set(status tailnet.Status) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = status
}

// setRelay turns relaying on or off in the record of dirs.
func setRelay(t *testing.T, dirs peerengine.Dirs, relay bool) {
	t.Helper()
	if _, err := peerengine.Join(dirs, peerengine.JoinRequest{Relay: &relay, FarmUser: true}); err != nil {
		t.Fatal(err)
	}
}

// admitLogin records in dirs, the machine called own, the machine of far called name as linked by link.
func admitLogin(t *testing.T, dirs peerengine.Dirs, own string, far peerengine.Dirs, name string, link peerengine.SSHLink) {
	t.Helper()
	key, err := peerengine.DiscoveryKey(far, own, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	record, err := peerengine.ReadRecord(far)
	if err != nil {
		t.Fatal(err)
	}
	offer := peerengine.Offer{Machine: name, PublicKey: key, Send: true, Farms: record.FarmsFor(own)}
	learned, err := peerengine.AdmitPeer(dirs, offer, link, true)
	if err != nil || learned.Verdict != peerengine.LearnAdmitted {
		t.Fatalf("AdmitPeer(%s) = %+v, %v; want it admitted", name, learned, err)
	}
}

// newTrio returns the three machines, of which beta relays when relays is set.
func newTrio(t *testing.T, relays bool) *trio {
	t.Helper()
	// The link socket's path must fit a unix socket address, which a test's own temp directory can overrun.
	m := &trio{
		alpha: machine(t, "alpha"), beta: machineUnder(t, farmkit.ShortDir(t), "beta"), gamma: machine(t, "gamma"),
		listener: farmkit.ShortPaths(t), farm: newFarmPlayer(), tap: &relayTap{}, betaFacts: newMutableFacts(t),
		alphaStatus: &mutableStatus{}, gammaStatus: &mutableStatus{},
		alphaAfter: newFakeAfter(), betaAfter: newFakeAfter(), gammaAfter: newFakeAfter(),
	}
	// Beta runs no tier run, so gamma is the one farm alpha's hub sends to.
	if _, err := peerengine.Join(m.beta, peerengine.JoinRequest{FarmFor: &peerengine.FarmFor{}, FarmUser: true}); err != nil {
		t.Fatal(err)
	}
	setRelay(t, m.beta, relays)
	m.betaFacts.change(func(hubs []peerservice.Hub) []peerservice.Hub {
		return []peerservice.Hub{{Origin: firstHub}}
	})
	return m
}

// start runs the three services and returns once alpha, beta and gamma each hold their links through beta's side.
// With overSSH the machines have no tailnet, and alpha and gamma each hold a login to beta.
func (m *trio) start(t *testing.T, overSSH bool) {
	t.Helper()
	farmkit.Listen(t, m.listener)
	betaStatus := &mutableStatus{}
	if overSSH {
		none := recordedStatus(t, "", "127.0.0.9")
		m.alphaStatus.set(none)
		betaStatus.set(none)
		m.gammaStatus.set(none)
		login := peerengine.SSHLink{Destination: "operator@beta"}
		admitLogin(t, m.alpha, "alpha", m.beta, "beta", login)
		admitLogin(t, m.beta, "beta", m.alpha, "alpha", peerengine.SSHLink{Admitted: true})
		admitLogin(t, m.gamma, "gamma", m.beta, "beta", login)
		admitLogin(t, m.beta, "beta", m.gamma, "gamma", peerengine.SSHLink{Admitted: true})
	} else {
		m.alphaStatus.set(statusOf(t, "127.0.0.2", "127.0.0.3"))
		betaStatus.set(statusOf(t, "127.0.0.3", "127.0.0.2", "127.0.0.4"))
		m.gammaStatus.set(statusOf(t, "127.0.0.4", "127.0.0.3"))
	}
	dialSSH := func(context.Context, peerengine.Dirs, peerengine.Peer) (net.Conn, error) {
		return net.Dial("unix", peerservice.LinkSocketPath(m.beta))
	}
	port := freePort(t)
	service := func(dirs peerengine.Dirs, name, address string, status *mutableStatus, after *fakeAfter) *peerservice.Discovery {
		return &peerservice.Discovery{
			Dirs: dirs, Facts: hubsOf{}, Machine: name, FarmUser: true, Operator: "operator", Status: status.read,
			Port: port, After: after.After, Dial: dialFrom(address), DialSSH: dialSSH,
		}
	}

	beta := service(m.beta, "beta", "127.0.0.3", betaStatus, m.betaAfter)
	beta.Facts = m.betaFacts
	peerservice.OnRelayedPiece(beta, m.tap.piece)
	rounds := watchRounds(beta)
	m.stopBeta = run(t, beta)
	// Beta asks for its first timer once it listens, so the others start only then.
	waiting := m.betaAfter.next(t)
	m.betaAfter.requests <- waiting
	// A late dial of beta's first round opens a second connection, which can replace a link at any later point.
	// Over SSH alone beta has nothing to dial.
	if !overSSH {
		farmkit.OutcomeOf(t, rounds)
	}

	alpha := service(m.alpha, "alpha", "127.0.0.2", m.alphaStatus, m.alphaAfter)
	alpha.Facts = hubsOf{{
		Origin: firstHub, Name: "one", Row: "go", Token: hex.EncodeToString(farmkit.Token),
		Listener: m.listener.Farms,
		Calls:    func(peer string) (int, error) { return farmlisten.Calls(m.listener, peer) },
	}}
	if m.alphaSessions != nil {
		alpha.DialSSH = func(ctx context.Context, dirs peerengine.Dirs, peer peerengine.Peer) (net.Conn, error) {
			conn, err := dialSSH(ctx, dirs, peer)
			if err != nil {
				return nil, err
			}
			session := &pausedSession{Conn: conn}
			m.alphaSessions <- session
			return session, nil
		}
	}
	run(t, alpha)
	if m.beforeGamma != nil {
		awaitLinked(t, "alpha reaches beta", m.alpha, "beta", true)
		awaitLinked(t, "beta holds alpha's link", m.beta, "alpha", true)
		m.beforeGamma()
	}
	gamma := service(m.gamma, "gamma", "127.0.0.4", m.gammaStatus, m.gammaAfter)
	gamma.FarmServer = m.farm
	run(t, gamma)
	awaitLinked(t, "alpha reaches beta", m.alpha, "beta", true)
	awaitLinked(t, "gamma reaches beta", m.gamma, "beta", true)
	// A side records a link on its own, and a timer beta gets before it holds one sends nothing over that link.
	awaitLinked(t, "beta holds alpha's link", m.beta, "alpha", true)
	awaitLinked(t, "beta holds gamma's link", m.beta, "gamma", true)
}

// settle has beta name one more hub to both others and returns once each recorded it.
// Each has then also taken what beta introduced to it before.
func (m *trio) settle(t *testing.T) {
	t.Helper()
	before := len(peerOf(t, m.alpha, "beta").Hubs)
	m.betaFacts.change(func(hubs []peerservice.Hub) []peerservice.Hub {
		origin := "https://example.invalid/more-" + strconv.Itoa(len(hubs)) + ".git"
		return append(hubs, peerservice.Hub{Origin: origin})
	})
	m.betaAfter.next(t).fire <- time.Time{}
	for _, dirs := range []peerengine.Dirs{m.alpha, m.gamma} {
		waitFor(t, "beta's added hub is recorded", func() bool { return len(peerOf(t, dirs, "beta").Hubs) > before })
	}
}

// peerOf returns the entry of the peer called name in dirs, the zero Peer when there is none.
func peerOf(t *testing.T, dirs peerengine.Dirs, name string) peerengine.Peer {
	t.Helper()
	for _, peer := range peersOf(t, dirs) {
		if peer.Name == name {
			return peer
		}
	}
	return peerengine.Peer{}
}

// linkRelay returns the relay of the open link dirs records with machine, and whether one is open.
func linkRelay(t *testing.T, dirs peerengine.Dirs, machine string) (string, bool) {
	t.Helper()
	meetings, err := peerservice.ReadMeetings(dirs)
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(meetings, func(meeting peerservice.Meeting) bool { return meeting.Machine == machine })
	if at < 0 || !meetings[at].Linked {
		return "", false
	}
	return meetings[at].Relay, true
}

// awaitRelayed waits until alpha and gamma are linked through beta.
func (m *trio) awaitRelayed(t *testing.T) {
	t.Helper()
	for _, side := range []struct {
		dirs  peerengine.Dirs
		other string
	}{{m.alpha, "gamma"}, {m.gamma, "alpha"}} {
		waitFor(t, "a link to "+side.other+" through beta", func() bool {
			relay, linked := linkRelay(t, side.dirs, side.other)
			return linked && relay == "beta"
		})
		if via := peerOf(t, side.dirs, side.other).Via; !slices.Equal(via, []string{"beta"}) {
			t.Errorf("Via of %s = %q; want beta", side.other, via)
		}
	}
}

// startRun takes a lease of gamma's farm on alpha and starts a run that ends its tree and then waits for the farm.
// It returns the lease and what Run comes to return.
func (m *trio) startRun(t *testing.T) (*farmlisten.FarmLease, <-chan error) {
	t.Helper()
	var asked farmkit.AskedLease
	waitFor(t, "gamma's farm grants a lease", func() bool {
		asked = farmkit.OutcomeOf(t, farmkit.AskLease(t.Context(), m.listener.Socket))
		return asked.Err == nil
	})
	ran := make(chan error, 1)
	go func() {
		request := farmwire.RunRequest{
			Tier: "unit", Commands: []farmwire.TierCommand{{Line: "secret-command", Dir: "/tree"}},
			TimeoutSeconds: 600, GraceSeconds: 5, PipeWaitDelay: 5 * time.Second,
		}
		_, ended, err := asked.Lease.Run(context.Background(), request, func(io.Writer) error { return nil }, io.Discard)
		if err == nil && !ended {
			err = errNoVerdict
		}
		ran <- err
	}()
	if command := farmkit.OutcomeOf(t, m.farm.started); !bytes.Contains([]byte(command), []byte("secret-command")) {
		t.Errorf("the run gamma's farm started = %s; want alpha's command", command)
	}
	return asked.Lease, ran
}

// errNoVerdict stands for a run that ended with no result.
var errNoVerdict = errors.New("the run ended with no result")

func TestARelayConnectsTwoPeersThatReachOnlyIt(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()

	t.Run("ARunPassesUnreadAndTheNextTakesADirectLinkOnceOneOpens", func(t *testing.T) {
		t.Parallel()
		m := newTrio(t, true)
		m.start(t, false)
		m.awaitRelayed(t)
		lease, ran := m.startRun(t)

		// Both machines come to share a tailnet while the run is active.
		m.gammaStatus.set(statusOf(t, "127.0.0.4", "127.0.0.3", "127.0.0.2"))
		m.gammaAfter.next(t).fire <- time.Time{}
		m.gammaAfter.next(t)
		m.alphaStatus.set(statusOf(t, "127.0.0.2", "127.0.0.3", "127.0.0.4"))
		m.alphaAfter.next(t).fire <- time.Time{}
		waitFor(t, "a direct link", func() bool {
			relay, linked := linkRelay(t, m.alpha, "gamma")
			return linked && relay == ""
		})
		m.farm.finish <- struct{}{}
		if err := farmkit.OutcomeOf(t, ran); err != nil {
			t.Errorf("Run() of the active run = %v; want it to finish where it is", err)
		}
		if opened := len(m.farm.connected); opened != 1 {
			t.Errorf("farm connections while the run was active = %d; want the relayed one alone", opened)
		}
		<-m.farm.connected

		if err := lease.Release(); err != nil {
			t.Fatal(err)
		}
		farmkit.OutcomeOf(t, m.farm.connected)
		m.stopBeta()
		_, ran = m.startRun(t)
		m.farm.finish <- struct{}{}
		if err := farmkit.OutcomeOf(t, ran); err != nil {
			t.Errorf("Run() with the relay stopped = %v; want it carried by the direct link", err)
		}
		for _, text := range []string{"lympeer1.", "secret-command"} {
			if m.tap.saw(text) {
				t.Errorf("the relay carried %q in clear; want every byte encrypted", text)
			}
		}
	})

	t.Run("OverLoginsAStoppedRelayEndsTheRunWithNoVerdictAndIsNamedAway", func(t *testing.T) {
		t.Parallel()
		m := newTrio(t, true)
		m.alphaSessions = make(chan *pausedSession, 16)
		var resume func()
		// Alpha learns of gamma only later, so what the pause holds back is alpha's key toward gamma.
		m.beforeGamma = func() { resume = farmkit.OutcomeOf(t, m.alphaSessions).pause(t) }
		m.start(t, true)
		select {
		case <-m.alphaSessions:
			t.Error("alpha asked for a connection to gamma before beta held alpha's key; want it to wait")
		case <-time.After(earlyAskWatch):
		}
		resume()
		m.awaitRelayed(t)
		_, ran := m.startRun(t)

		m.stopBeta()

		if err := farmkit.OutcomeOf(t, ran); err == nil {
			t.Error("Run() = nil once the relay stopped; want no verdict")
		}
		m.farm.finish <- struct{}{}
		awaitLinked(t, "the relay stopped", m.alpha, "gamma", false)
		awaitLinked(t, "the relay stopped", m.alpha, "beta", false)
		meetings, err := peerservice.ReadMeetings(m.alpha)
		if err != nil {
			t.Fatal(err)
		}
		if away := peerservice.AwayRelays(peerOf(t, m.alpha, "gamma"), meetings); !slices.Equal(away, []string{"beta"}) {
			t.Errorf("AwayRelays(gamma) = %q; want beta", away)
		}
	})

	t.Run("OnlyWhileTheOperatorHasItRelay", func(t *testing.T) {
		t.Parallel()
		m := newTrio(t, false)
		m.start(t, false)
		m.settle(t)
		for _, dirs := range []peerengine.Dirs{m.alpha, m.gamma} {
			if names := peerNames(t, dirs); !slices.Equal(names, []string{"beta"}) {
				t.Errorf("peers with no relay = %q; want beta alone", names)
			}
		}

		setRelay(t, m.beta, true)
		m.betaAfter.next(t).fire <- time.Time{}
		m.awaitRelayed(t)

		setRelay(t, m.beta, false)
		m.betaAfter.next(t).fire <- time.Time{}
		awaitLinked(t, "beta relays no more", m.alpha, "gamma", false)
		awaitLinked(t, "beta relays no more", m.gamma, "alpha", false)
	})

	t.Run("AChangedByteEndsTheConnection", func(t *testing.T) {
		t.Parallel()
		m := newTrio(t, true)
		m.start(t, false)
		m.awaitRelayed(t)
		_, ran := m.startRun(t)

		m.tap.startTampering()
		m.farm.finish <- struct{}{}

		if err := farmkit.OutcomeOf(t, ran); err == nil {
			t.Error("Run() = nil over a connection whose bytes the relay changed; want no verdict")
		}
		if _, linked := linkRelay(t, m.alpha, "beta"); !linked {
			t.Error("alpha's own link to the relay ended; want the relayed connection alone ended")
		}
	})

	held := peerengine.Sighting{Name: "gamma", PublicKey: "ssh-ed25519 AAAAheld", Vouched: true}
	for _, tt := range []struct {
		name string
		// bar has alpha refuse gamma before any service runs.
		bar  func(dirs peerengine.Dirs) error
		want meetingState
	}{
		{"UnderAKnownNameWithAnotherKey", func(dirs peerengine.Dirs) error {
			_, err := peerengine.LearnPeer(dirs, held, true)
			return err
		}, meetingState{cause: peerservice.CauseNameHeld}},
		{"OfABlockedMachine", func(dirs peerengine.Dirs) error {
			_, _, err := peerengine.BlockPeer(dirs, "gamma", true)
			return err
		}, meetingState{}},
	} {
		t.Run("AnIntroduction"+tt.name+"IsRefused", func(t *testing.T) {
			t.Parallel()
			m := newTrio(t, true)
			if err := tt.bar(m.alpha); err != nil {
				t.Fatal(err)
			}
			before := peerOf(t, m.alpha, "gamma")
			m.start(t, false)
			if tt.want != (meetingState{}) {
				waitFor(t, "the refusal is recorded", func() bool { return meetingsOf(t, m.alpha)["gamma"] == tt.want })
			}
			m.settle(t)

			if diff := cmp.Diff(before, peerOf(t, m.alpha, "gamma")); diff != "" {
				t.Errorf("alpha's entry of gamma changed (-want +got):\n%s", diff)
			}
			if got := meetingsOf(t, m.alpha)["gamma"]; got != tt.want {
				t.Errorf("alpha's meeting with gamma = %+v; want %+v", got, tt.want)
			}
			if names := peerNames(t, m.gamma); !slices.Equal(names, []string{"beta"}) {
				t.Errorf("gamma's peers = %q; want beta alone", names)
			}
		})
	}
}

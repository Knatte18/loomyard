// connection_test.go covers how a connection meets the caller's Provision, with the caller's end in the test.

package farmserve

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// mustDo fails the test on err.
func mustDo(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestALinksPairingIsTakenOnlyFromItsOwnPeerAndHub(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	pairing := func(peer, hub string) string {
		line, err := json.Marshal(farmwire.Pairing{
			Hub: hub, Token: strings.Repeat("ab", 32), SHA256: strings.Repeat("a", 64), HandshakeVersion: farmwire.HandshakeVersion,
			InstallDir: "/var/lib/lymfarm", Candidates: []string{"127.0.0.1:1"}, Peer: peer, Origin: farmkit.Origin,
		})
		mustDo(t, err)
		return string(line) + "\n"
	}
	const firstHandshakeByte = 0x07
	tests := []struct {
		name    string
		session string
		wantErr string
	}{
		{"TheRightPairingLeavesTheFirstHandshakeByteUnread", pairing("sender", "hub") + string(rune(firstHandshakeByte)), ""},
		{"AnotherPeersPairing", pairing("other", "hub"), `names the peer "other"`},
		{"AnotherHubsPairing", pairing("sender", "other"), `pairing of hub "other"`},
		{"AnErrorEnvelope", "{\"ok\":false,\"error\":\"the hub is off\"}\n", "the hub is off"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reader := bufio.NewReader(strings.NewReader(tt.session))
			got, err := readLinkPairing(reader, "sender", "hub", farmwire.HandshakeVersion)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("readLinkPairing() error = %v; want one containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || got.Peer != "sender" || got.Hub != "hub" {
				t.Fatalf("readLinkPairing() = %+v, %v; want the pairing of hub of sender", got, err)
			}
			if next, err := reader.ReadByte(); err != nil || next != firstHandshakeByte {
				t.Errorf("the byte after the pairing = %#x, %v; want %#x left unread", next, err, firstHandshakeByte)
			}
		})
	}
}

// callerPair returns the farm's end and the caller's end of one connection over an in-memory pipe.
// The farm's end is read in the background, so the caller's heartbeats never block.
func callerPair(t *testing.T) (farmEnd, callerEnd *farmwire.Conn) {
	t.Helper()
	token := bytes.Repeat([]byte{1}, 32)
	farmRaw, callerRaw := net.Pipe()
	type handshaken struct {
		conn *farmwire.Conn
		err  error
	}
	caller := make(chan handshaken, 1)
	go func() {
		conn, err := farmwire.Handshake(context.Background(), callerRaw, farmwire.RoleCaller, token, rand.Reader, farmwire.DefaultTiming())
		caller <- handshaken{conn, err}
	}()
	farmEnd, err := farmwire.Handshake(context.Background(), farmRaw, farmwire.RoleFarm, token, rand.Reader, farmwire.DefaultTiming())
	if err != nil {
		t.Fatal(err)
	}
	answered := <-caller
	if answered.err != nil {
		t.Fatal(answered.err)
	}
	t.Cleanup(func() {
		farmEnd.Close()
		answered.conn.Close()
	})
	go func() {
		for {
			if _, err := farmEnd.Receive(); err != nil {
				return
			}
		}
	}()
	return farmEnd, answered.conn
}

// connectionOn returns a connection over farmEnd whose caller's Provisions are met on m.
// Its scheduler's pool is resized to its policy's at each admission, so a test sets the pool through the policy's caps.
func connectionOn(farmEnd *farmwire.Conn, m *machine) *connection {
	return &connection{
		dialer: &dialer{
			opts: Options{Machine: "septim"}, hub: "hub", machine: m,
			sched: newScheduler(1, &fakeRoot{free: 1 << 20}, time.Now),
		},
		conn: farmEnd, ctx: context.Background(), serverCtx: context.Background(),
		caller: "hub#1", provisioned: make(chan struct{}), runs: map[uint32]*callerRun{},
	}
}

// kitPolicy returns a policy that approves the kit's peer with cap slots for the hubs of origins.
func kitPolicy(slots int, origins ...string) peerengine.Policy {
	var hubs []peerengine.AcceptedHub
	for _, origin := range origins {
		hubs = append(hubs, peerengine.AcceptedHub{Origin: origin})
	}
	return peerengine.Policy{Peers: []peerengine.PolicyPeer{{Name: farmkit.Peer, Hubs: hubs, Slots: slots}}}
}

// keptOffPolicy returns a policy that approves the kit's peer and origin and keeps the entries off.
func keptOffPolicy(entries ...string) peerengine.Policy {
	policy := kitPolicy(2, farmkit.Origin)
	policy.KeptOff = entries
	return policy
}

// admitKitPeer makes c's pairing the kit's peer and origin, and points c at a policy file approving them.
func admitKitPeer(t *testing.T, c *connection) {
	t.Helper()
	c.dialer.pairing = farmwire.Pairing{Hub: "hub", Peer: farmkit.Peer, Origin: farmkit.Origin}
	c.dialer.opts.PolicyFile = farmkit.PolicyFile(t, kitPolicy(1, farmkit.Origin))
}

func TestAdmitNamesTheShareOrTheCauseAndWayForward(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	servingOff := kitPolicy(2, farmkit.Origin)
	servingOff.ServingOff = true
	tests := []struct {
		name string
		// row is the language row the pairing names, empty for a pairing that names none.
		row         string
		policy      peerengine.Policy
		wantShare   peerShare
		wantRefusal []string
	}{
		{"AnApprovedPeerAndAcceptedHub", "", kitPolicy(2, farmkit.Origin), peerShare{name: farmkit.Peer, slots: 2}, nil},
		{"ServingOff", "", servingOff, peerShare{}, []string{"serving is off", "`lym peer serve on` on septim"}},
		{"AnUnapprovedPeer", "", peerengine.Policy{}, peerShare{}, []string{
			"does not approve peer peer", "`lym peer offer septim` on peer", "`lym peer approve peer --offer <token>` on septim",
			"`lym peer start` on septim", "outside any lym session"}},
		{"AnUnacceptedHub", "", kitPolicy(2, "other"), peerShare{}, []string{
			"`lym peer approve peer --hubs other," + farmkit.Origin + " --slots 2` on septim"}},
		{"ARowKeptOff", "go", keptOffPolicy("go"), peerShare{}, []string{
			"septim keeps the go language row off itself", "no run of hub " + farmkit.Origin,
			"`lym peer keep-off --remove go` on septim", "outside any lym session"}},
		{"EveryRowKeptOff", "dotnet", keptOffPolicy(farmcore.KeepOffAll), peerShare{}, []string{
			"septim keeps every language row off itself", "`lym peer keep-off --remove all` on septim"}},
		{"ARowlessPairingWhileARowIsKeptOff", "", keptOffPolicy("go"), peerShare{}, []string{
			"septim keeps language rows off itself", "names no row", "install this build's lym on peer",
			"`lym peer keep-off --remove <entry>` on septim for each of go"}},
		{"ARowAndEveryRowKeptOff", "go", keptOffPolicy("go", farmcore.KeepOffAll), peerShare{}, []string{
			"`lym peer keep-off --remove go`", "`lym peer keep-off --remove all`"}},
		{"ARowNotKeptOff", "dotnet", keptOffPolicy("go"), peerShare{name: farmkit.Peer, slots: 2}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := connectionOn(nil, &machine{})
			c.dialer.pairing = farmwire.Pairing{Hub: "hub", Peer: farmkit.Peer, Origin: farmkit.Origin, Row: tt.row}
			c.dialer.opts.PolicyFile = farmkit.PolicyFile(t, tt.policy)

			share, _, refusal := c.admit()

			if share != tt.wantShare {
				t.Errorf("admit() share = %+v; want %+v", share, tt.wantShare)
			}
			if (refusal == "") != (tt.wantRefusal == nil) {
				t.Errorf("admit() refusal = %q; want a refusal only when %q are named", refusal, tt.wantRefusal)
			}
			for _, want := range tt.wantRefusal {
				if !strings.Contains(refusal, want) {
					t.Errorf("admit() refusal = %q; want it to name %q", refusal, want)
				}
			}
		})
	}
}

func TestALeaseThatWaitedIsAnsweredByThePolicyAsItThenReads(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	servingOff := kitPolicy(4, farmkit.Origin)
	servingOff.ServingOff = true
	tests := []struct {
		name   string
		policy peerengine.Policy
		// wantSlots is the slot count of the grant, 0 for a refusal that wantRefusal names.
		wantSlots   int
		wantRefusal string
	}{
		{"ServingTurnedOff", servingOff, 0, "serving is off"},
		{"TheCapLowered", kitPolicy(1, farmkit.Origin), 1, ""},
		{"ARowKeptOffMeanwhile", keptOffPolicy("go"), 0, "keeps language rows off"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			farmEnd, callerEnd := callerPair(t)
			c := connectionOn(farmEnd, &machine{})
			c.dialer.pairing = farmwire.Pairing{Hub: "hub", Peer: farmkit.Peer, Origin: farmkit.Origin}
			policyFile := farmkit.PolicyFile(t, kitPolicy(4, farmkit.Origin))
			c.dialer.opts.PolicyFile = policyFile
			c.dialer.root = &ramRoot{dir: t.TempDir()}
			c.dialer.trees = newTreeStore(c.dialer.root.peerAt(farmkit.Peer).dir, "hub")
			c.dialer.sched = newScheduler(4, &fakeRoot{free: 1 << 20}, time.Now)
			c.dialer.sched.request("other#1", peerShare{}, farmwire.LeaseRequest{RunID: 1, Slots: 4}, func(farmwire.LeaseAnswer) {})
			close(c.provisioned)
			lease, err := json.Marshal(farmwire.LeaseRequest{RunID: 7, Slots: 4, Tier: "tier1"})
			mustDo(t, err)
			// An answer nobody reads fails the test at this bound instead of hanging it.
			stop := time.AfterFunc(10*time.Second, func() { callerEnd.Close() })
			defer stop.Stop()
			c.requestLease(lease)

			farmkit.WritePolicy(t, policyFile, tt.policy)
			c.dialer.sched.release("other#1", 1)

			frame := receiveEach(t, callerEnd, farmwire.FrameLeaseAnswer)[farmwire.FrameLeaseAnswer]
			c.dialer.running.Wait()
			// The close frees a blocked send, so the wait returns and only the timer tells that it blocked.
			if !stop.Stop() {
				t.Error("a send stayed blocked until the bound closed the caller's end; want every frame sent to be read")
			}
			var answer farmwire.LeaseAnswer
			mustDo(t, json.Unmarshal(frame.Body, &answer))
			if answer.Granted != (tt.wantRefusal == "") || answer.Slots != tt.wantSlots || !strings.Contains(answer.Refusal, tt.wantRefusal) {
				t.Errorf("lease answer = %+v; want %d slots granted, or a refusal naming %q", answer, tt.wantSlots, tt.wantRefusal)
			}
			if report, _ := c.queueReport(); tt.wantRefusal != "" && (report.Slots != 0 || len(c.dialer.sched.report("").Holders) != 0) {
				t.Errorf("queueReport() = %+v after a refusal; want no slot for the peer and none held", report)
			}
		})
	}
}

func TestALeaseThatWaitedUnderACapSinceLoweredStaysQueuedUntilItFits(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	farmEnd, callerEnd := callerPair(t)
	c := connectionOn(farmEnd, &machine{})
	c.dialer.pairing = farmwire.Pairing{Hub: "hub", Peer: farmkit.Peer, Origin: farmkit.Origin}
	policyFile := farmkit.PolicyFile(t, kitPolicy(2, farmkit.Origin))
	c.dialer.opts.PolicyFile = policyFile
	c.dialer.root = &ramRoot{dir: t.TempDir()}
	c.dialer.trees = newTreeStore(c.dialer.root.peerAt(farmkit.Peer).dir, "hub")
	c.dialer.sched = newScheduler(2, &fakeRoot{free: 1 << 20}, time.Now)
	c.dialer.sched.request("other#1", peerShare{}, farmwire.LeaseRequest{RunID: 1, Slots: 1}, func(farmwire.LeaseAnswer) {})
	close(c.provisioned)
	// An answer nobody reads fails the test at this bound instead of hanging it.
	stop := time.AfterFunc(10*time.Second, func() { callerEnd.Close() })
	defer stop.Stop()
	request := func(runID uint32) {
		lease, err := json.Marshal(farmwire.LeaseRequest{RunID: runID, Slots: 1, Tier: "tier1"})
		mustDo(t, err)
		c.requestLease(lease)
	}
	request(5)
	receiveEach(t, callerEnd, farmwire.FrameLeaseAnswer)
	request(7)

	farmkit.WritePolicy(t, policyFile, kitPolicy(1, farmkit.Origin))
	c.dialer.sched.release("other#1", 1)
	c.dialer.running.Wait()

	if held := c.dialer.sched.report("").Holders; len(held) != 1 {
		t.Fatalf("holders under a cap lowered to 1 = %+v; want the earlier lease alone", held)
	}
	c.dialer.sched.release(c.caller, 5)
	frame := receiveEach(t, callerEnd, farmwire.FrameLeaseAnswer)[farmwire.FrameLeaseAnswer]
	c.dialer.running.Wait()
	// The close frees a blocked send, so the wait returns and only the timer tells that it blocked.
	if !stop.Stop() {
		t.Error("a send stayed blocked until the bound closed the caller's end; want every frame sent to be read")
	}
	var answer farmwire.LeaseAnswer
	mustDo(t, json.Unmarshal(frame.Body, &answer))
	if answer.RunID != 7 || !answer.Granted {
		t.Errorf("lease answer = %+v; want run 7 granted once it fits the cap", answer)
	}
}

func TestAPairingThatRenamesTheFarmClosesTheHeldConnection(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	pairing := farmwire.Pairing{Hub: "hub", Peer: farmkit.Peer, Token: strings.Repeat("01", 32), Farm: "farm-a"}
	tests := []struct {
		name       string
		farm       string
		wantClosed bool
	}{
		{"TheSameName", "", false},
		{"AnotherName", "farm-a", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			farmEnd, callerEnd := callerPair(t)
			go func() {
				for {
					if _, err := callerEnd.Receive(); err != nil {
						return
					}
				}
			}()
			d := &dialer{opts: Options{InstallDir: t.TempDir()}}
			d.hold(farmEnd, "")
			next := pairing
			next.Farm = tt.farm

			mustDo(t, d.replace(next))

			err := farmEnd.Send(farmwire.Frame{Type: farmwire.FrameQueueReport, Body: []byte("{}")})
			if (err != nil) != tt.wantClosed {
				t.Errorf("Send() after replace error = %v; want the connection closed: %v", err, tt.wantClosed)
			}
		})
	}
}

// receiveEach reads frames from conn until it has one of each of types, and returns them by type.
func receiveEach(t *testing.T, conn *farmwire.Conn, types ...farmwire.FrameType) map[farmwire.FrameType]farmwire.Frame {
	t.Helper()
	got := map[farmwire.FrameType]farmwire.Frame{}
	for len(got) < len(types) {
		frame, err := farmkit.Receive(t, conn)
		if err != nil {
			t.Fatalf("Receive() error = %v; want a frame of each of %v, got %v", err, types, got)
		}
		for _, want := range types {
			if frame.Type == want {
				got[want] = frame
			}
		}
	}
	return got
}

func TestEndRunKeepsTheLeaseOnlyWhenTheDirectoryWasEmptied(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		emptied     bool
		wantHolders int
		wantKnown   bool
	}{
		{"ADirectoryThatWasEmptied", true, 1, true},
		{"ADirectoryThatWasNotEmptied", false, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			farmEnd, _ := callerPair(t)
			c := connectionOn(farmEnd, &machine{})
			c.mux = farmwire.NewMux(farmEnd)
			c.dialer.sched = newScheduler(1, &fakeRoot{free: 1 << 20}, time.Now)
			c.dialer.sched.request(c.caller, peerShare{}, farmwire.LeaseRequest{RunID: 1}, func(farmwire.LeaseAnswer) {})
			run := &callerRun{cancel: func() {}}
			c.runs[1] = run

			c.endRun(1, run, tt.emptied)

			if _, known := c.runs[1]; known != tt.wantKnown {
				t.Errorf("lease known after endRun(emptied %v) = %v; want %v", tt.emptied, known, tt.wantKnown)
			}
			if held := c.dialer.sched.report("").Holders; len(held) != tt.wantHolders {
				t.Errorf("holders after endRun(emptied %v) = %+v; want %d", tt.emptied, held, tt.wantHolders)
			}
		})
	}
}

func TestStartRunOfALeaseTheFarmNoLongerHoldsEndsWithNoResult(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	farmEnd, callerEnd := callerPair(t)
	c := connectionOn(farmEnd, &machine{})
	// An answer nobody reads fails the test at this bound instead of hanging it.
	stop := time.AfterFunc(10*time.Second, func() { callerEnd.Close() })
	defer stop.Stop()

	c.startRun(7, []byte("{}"))

	frame := receiveEach(t, callerEnd, farmwire.FrameRunEnd)[farmwire.FrameRunEnd]
	if frame.RunID != 7 || len(frame.Body) != 0 {
		t.Errorf("run end = run %d with body %q; want run 7 with an empty body", frame.RunID, frame.Body)
	}
}

func TestBeginProvisionRefusesWhatItCannotMeet(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		body string
		// keptOff and row make the pairing's row one the machine keeps off; a nil keptOff leaves the policy unread.
		keptOff  []string
		row      string
		wantDown string
	}{
		{"ARowKeptOff", `{"toolchain":{"language":"go","version":"1.24.0"},"sends_toolchain":true}`, []string{"go"}, "go",
			"septim keeps the go language row off itself"},
		{"AProvisionThatDoesNotDecode", "{", nil, "", "does not decode"},
		{"AGoVersionThatIsNoRelease", `{"toolchain":{"language":"go","version":"../x"},"sends_toolchain":true}`, nil, "",
			"takes no toolchain distribution"},
		{"ADotnetVersionThatIsNoRelease", `{"toolchain":{"language":"dotnet","version":"../x"},"sends_toolchain":true}`, nil, "",
			"takes no toolchain distribution"},
		{"ALanguageTheFarmDoesNotRun", `{"toolchain":{"language":"cobol","version":"3.12.0"},"sends_toolchain":true}`, nil, "",
			"is no language the farm runs"},
		{"ARowlessPairingWhileARowIsKeptOff", "{}", []string{"go"}, "", "names no row"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			farmEnd, callerEnd := callerPair(t)
			c := connectionOn(farmEnd, &machine{toolchains: t.TempDir()})
			if tt.keptOff != nil {
				c.dialer.pairing = farmwire.Pairing{Hub: "hub", Peer: farmkit.Peer, Origin: farmkit.Origin, Row: tt.row}
				c.dialer.opts.PolicyFile = farmkit.PolicyFile(t, keptOffPolicy(tt.keptOff...))
			}

			c.beginProvision([]byte(tt.body))

			var state farmwire.ProvisionState
			frame := receiveEach(t, callerEnd, farmwire.FrameProvisionState)[farmwire.FrameProvisionState]
			if err := json.Unmarshal(frame.Body, &state); err != nil {
				t.Fatal(err)
			}
			if state.Ready || !strings.Contains(state.Down, tt.wantDown) {
				t.Errorf("provision state = %+v; want it down for a cause naming %q", state, tt.wantDown)
			}
		})
	}

	t.Run("AKeptOffRefusalEndsTheConnectionOnceTheKeepOffIsRemoved", func(t *testing.T) {
		t.Parallel()
		farmEnd, callerEnd := callerPair(t)
		c := connectionOn(farmEnd, &machine{})
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		c.ctx = ctx
		c.reported = make(chan struct{})
		c.dialer.sched = newScheduler(2, &fakeRoot{free: 1 << 20}, time.Now)
		c.dialer.pairing = farmwire.Pairing{Hub: "hub", Peer: farmkit.Peer, Origin: farmkit.Origin, Row: "go"}
		policyFile := farmkit.PolicyFile(t, keptOffPolicy("go"))
		c.dialer.opts.PolicyFile = policyFile
		c.beginProvision([]byte("{}"))
		receiveEach(t, callerEnd, farmwire.FrameProvisionState)
		changed := make(chan struct{}, 1)
		go c.reportQueue(changed)
		receiveEach(t, callerEnd, farmwire.FrameQueueReport)
		// A connection that stays open fails the test at this bound instead of hanging it.
		stop := time.AfterFunc(10*time.Second, func() { callerEnd.Close() })
		defer stop.Stop()

		farmkit.WritePolicy(t, policyFile, kitPolicy(2, farmkit.Origin))
		changed <- struct{}{}
		for {
			if _, err := callerEnd.Receive(); err != nil {
				break
			}
		}

		if !stop.Stop() {
			t.Errorf("the connection stayed open after the keep-off was removed; want it closed by the farm")
		}
	})

	t.Run("ASecondProvisionIsIgnored", func(t *testing.T) {
		t.Parallel()
		farmEnd, callerEnd := callerPair(t)
		c := connectionOn(farmEnd, &machine{toolchains: t.TempDir()})
		received := make(chan int, 1)
		go func() {
			states := 0
			for {
				frame, err := callerEnd.Receive()
				if err != nil {
					received <- states
					return
				}
				if frame.Type == farmwire.FrameProvisionState {
					states++
				}
			}
		}()

		c.beginProvision([]byte("{"))
		c.beginProvision([]byte(`{"toolchain":{"language":"go","version":"../x"},"sends_toolchain":true}`))
		c.dialer.running.Wait()
		farmEnd.Close()

		if got := <-received; got != 1 {
			t.Errorf("provision states sent = %d; want 1", got)
		}
	})
}

func TestALeaseThatWaitsForAProvisionHeldByAnUpdateIsRefusedOnceTheServerEnds(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	farmEnd, callerEnd := callerPair(t)
	serverCtx, endServer := context.WithCancel(context.Background())
	t.Cleanup(endServer)
	m := &machine{toolchains: t.TempDir()}
	// An update being put in place holds every later provision off.
	m.holdProvisions()
	c := connectionOn(farmEnd, m)
	admitKitPeer(t, c)
	c.serverCtx = serverCtx
	lease, err := json.Marshal(farmwire.LeaseRequest{RunID: 7, Slots: 1, Tier: "tier1"})
	mustDo(t, err)

	c.beginProvision([]byte(`{"packages":["jq"]}`))
	c.requestLease(lease)

	c.mu.Lock()
	waiting := len(c.waiting)
	c.mu.Unlock()
	if waiting != 1 {
		t.Fatalf("leases waiting for the Provision = %d; want 1", waiting)
	}
	endServer()
	frames := receiveEach(t, callerEnd, farmwire.FrameLeaseAnswer, farmwire.FrameProvisionState)
	c.dialer.running.Wait()

	var answer farmwire.LeaseAnswer
	mustDo(t, json.Unmarshal(frames[farmwire.FrameLeaseAnswer].Body, &answer))
	if answer.Granted || answer.RunID != 7 || !strings.Contains(answer.Refusal, "restarting into an update") {
		t.Errorf("lease answer = %+v; want run 7 refused with the cause of the held provision", answer)
	}
}

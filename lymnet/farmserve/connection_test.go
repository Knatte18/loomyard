// connection_test.go covers how a connection meets the caller's Provision, with the caller's end in the test.

package farmserve

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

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
		// ownUser has the server serve as its own user, which reads the policy from a peer record.
		ownUser bool
		// blocked has that record block the peer.
		blocked bool
		// farmAll has that record cover every sender, so no refusal may name a list of them.
		farmAll bool
	}{
		{"TheFarmRoleDropped", servingOff, 0, "has no farm role", false, false, false},
		// The grant is made before the lowered pool is read, so it keeps the slots it took.
		{"ThePoolLowered", kitPolicy(1, farmkit.Origin), 4, "", false, false, false},
		{"ARowKeptOffMeanwhile", keptOffPolicy("go"), 0, "keeps language rows off", false, false, false},
		{"AnOwnUserRecordThatNoLongerCoversThePeer", peerengine.Policy{}, 0, "runs no tier run for " + farmkit.Peer, true, false, false},
		{"AnOwnUserRecordThatBlocksThePeer", peerengine.Policy{}, 0, "blocks " + farmkit.Peer, true, true, false},
		{"AnOwnUserRecordForEverySenderThatBlocksThePeer", peerengine.Policy{}, 0, "blocks " + farmkit.Peer, true, true, true},
	}
	// writeRecord makes the file at path the record of a machine that accepts the peer's hub and runs tier runs for farmFor.
	// It blocks each machine of blocked.
	writeRecord := func(t *testing.T, path, farmFor string, farmAll bool, blocked ...peerengine.BlockedPeer) {
		t.Helper()
		data, err := json.Marshal(peerengine.Record{Joined: true, FarmAll: farmAll, Slots: 4, Blocked: blocked, Peers: []peerengine.Peer{
			{Name: farmkit.Peer, Farmed: farmFor == farmkit.Peer, Hubs: []peerengine.AcceptedHub{{Origin: farmkit.Origin}}},
			{Name: "other", Farmed: farmFor == "other"},
		}})
		mustDo(t, err)
		mustDo(t, os.WriteFile(path, data, 0o600))
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			farmEnd, callerEnd := callerPair(t)
			c := connectionOn(farmEnd, &machine{})
			c.dialer.pairing = farmwire.Pairing{Hub: "hub", Peer: farmkit.Peer, Origin: farmkit.Origin}
			policyFile := farmkit.PolicyFile(t, kitPolicy(4, farmkit.Origin))
			c.dialer.opts.PolicyFile = policyFile
			if tt.ownUser {
				c.dialer.opts.OwnUser = &OwnUser{}
				writeRecord(t, policyFile, farmkit.Peer, tt.farmAll)
			}
			c.dialer.root = &ramRoot{dir: t.TempDir()}
			c.dialer.trees = newTreeStore(c.dialer.root.peerAt(farmkit.Peer).dir, "hub")
			c.dialer.sched = newScheduler(4, &fakeRoot{free: 1 << 20}, time.Now)
			c.dialer.sched.request("other#1", farmwire.LeaseRequest{RunID: 1, Slots: 4}, func(farmwire.LeaseAnswer) {})
			close(c.provisioned)
			lease, err := json.Marshal(farmwire.LeaseRequest{RunID: 7, Slots: 4, Tier: "tier1"})
			mustDo(t, err)
			// An answer nobody reads fails the test at this bound instead of hanging it.
			stop := time.AfterFunc(10*time.Second, func() { callerEnd.Close() })
			defer stop.Stop()
			c.requestLease(lease)

			if tt.blocked {
				writeRecord(t, policyFile, "other", tt.farmAll, peerengine.BlockedPeer{Name: farmkit.Peer})
			} else if tt.ownUser {
				writeRecord(t, policyFile, "other", tt.farmAll)
			} else {
				farmkit.WritePolicy(t, policyFile, tt.policy)
			}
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
			if tt.farmAll && strings.Contains(answer.Refusal, "--farm-for") {
				t.Errorf("refusal = %q; want no step that would narrow a role for every sender", answer.Refusal)
			}
			if report, _ := c.queueReport(); tt.wantRefusal != "" && (report.Slots != 0 || len(c.dialer.sched.report("").Holders) != 0) {
				t.Errorf("queueReport() = %+v after a refusal; want no slot for the peer and none held", report)
			}
		})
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
			c.dialer.sched.request(c.caller, farmwire.LeaseRequest{RunID: 1}, func(farmwire.LeaseAnswer) {})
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

	t.Run("TheRefusalOfAProvisionStart", func(t *testing.T) {
		t.Parallel()
		failed := errors.New("failed")
		tests := []struct {
			name  string
			facts provisionStartFacts
			// want is what the refusal starts with, empty for no refusal.
			want        string
			wantKeptOff bool
		}{
			{"RowKeptOff", provisionStartFacts{admission: farmcore.AdmitRowKeptOff, admissionRefusal: "kept off"}, "kept off", true},
			{"RowUnnamed", provisionStartFacts{admission: farmcore.AdmitRowUnnamed, admissionRefusal: "no row"}, "no row", true},
			{"ServingOff", provisionStartFacts{admission: farmcore.AdmitServingOff, admissionRefusal: "off"}, "", false},
			{"PeerUncovered", provisionStartFacts{admission: farmcore.AdmitPeerUncovered, admissionRefusal: "off"}, "", false},
			{"OriginUnaccepted", provisionStartFacts{admission: farmcore.AdmitOriginUnaccepted, admissionRefusal: "off"}, "", false},
			{"ABodyThatDoesNotDecode", provisionStartFacts{decodeErr: failed},
				"the caller's provision request does not decode: failed; way forward: run `lym gate farm pair`", false},
			{"AStreamThatCannotOpen", provisionStartFacts{streamErr: failed},
				"the farm takes no toolchain distribution from the caller: failed", false},
			{"NoRefusingFact", provisionStartFacts{admission: farmcore.Admitted}, "", false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got, keptOff := provisionStartRefusal(tt.facts)
				if !strings.HasPrefix(got, tt.want) || (got == "") != (tt.want == "") || keptOff != tt.wantKeptOff {
					t.Errorf("provisionStartRefusal(%+v) = %q, %v; want a refusal starting %q, %v",
						tt.facts, got, keptOff, tt.want, tt.wantKeptOff)
				}
			})
		}
	})

	t.Run("WhenAKeptOffRefusalEnds", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			facts keptOffFacts
			want  bool
		}{
			{"Admitted", keptOffFacts{refused: true, admission: farmcore.Admitted}, true},
			{"ServingOff", keptOffFacts{refused: true, admission: farmcore.AdmitServingOff}, true},
			{"PeerUncovered", keptOffFacts{refused: true, admission: farmcore.AdmitPeerUncovered}, true},
			{"OriginUnaccepted", keptOffFacts{refused: true, admission: farmcore.AdmitOriginUnaccepted}, true},
			{"RowUnnamed", keptOffFacts{refused: true, admission: farmcore.AdmitRowUnnamed}, false},
			{"RowKeptOff", keptOffFacts{refused: true, admission: farmcore.AdmitRowKeptOff}, false},
			{"NoKeptOffRefusal", keptOffFacts{admission: farmcore.Admitted}, false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := keptOffEnded(tt.facts); got != tt.want {
					t.Errorf("keptOffEnded(%+v) = %v; want %v", tt.facts, got, tt.want)
				}
			})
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

// connection_test.go covers how a connection meets the caller's Provision, with the caller's end in the test.

package farmserve

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// mustDo fails the test on err.
func mustDo(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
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
func connectionOn(farmEnd *farmwire.Conn, m *machine) *connection {
	return &connection{
		dialer: &dialer{opts: Options{Machine: "septim"}, hub: "hub", machine: m},
		conn:   farmEnd, ctx: context.Background(), serverCtx: context.Background(),
		caller: "hub#1", provisioned: make(chan struct{}), runs: map[uint32]*callerRun{},
	}
}

// receiveEach reads frames from conn until it has one of each of types, and returns them by type.
func receiveEach(t *testing.T, conn *farmwire.Conn, types ...farmwire.FrameType) map[farmwire.FrameType]farmwire.Frame {
	t.Helper()
	got := map[farmwire.FrameType]farmwire.Frame{}
	for len(got) < len(types) {
		frame, err := conn.Receive()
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
	tiergate.Require(t, 0)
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
			if held := c.dialer.sched.report().Holders; len(held) != tt.wantHolders {
				t.Errorf("holders after endRun(emptied %v) = %+v; want %d", tt.emptied, held, tt.wantHolders)
			}
		})
	}
}

func TestStartRunOfALeaseTheFarmNoLongerHoldsEndsWithNoResult(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	farmEnd, callerEnd := callerPair(t)
	c := connectionOn(farmEnd, &machine{})
	// A start that gets no answer fails the test at this bound instead of hanging it.
	stop := time.AfterFunc(10*time.Second, func() { callerEnd.Close() })
	defer stop.Stop()

	c.startRun(7, []byte("{}"))

	frame := receiveEach(t, callerEnd, farmwire.FrameRunEnd)[farmwire.FrameRunEnd]
	if frame.RunID != 7 || len(frame.Body) != 0 {
		t.Errorf("run end = run %d with body %q; want run 7 with an empty body", frame.RunID, frame.Body)
	}
}

func TestBeginProvisionRefusesWhatItCannotMeet(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		body     string
		wantDown string
	}{
		{"AProvisionThatDoesNotDecode", "{", "does not decode"},
		{"AGoVersionThatIsNoRelease", `{"toolchain":{"language":"go","version":"../x"},"sends_toolchain":true}`,
			"takes no toolchain distribution"},
		{"ADotnetVersionThatIsNoRelease", `{"toolchain":{"language":"dotnet","version":"../x"},"sends_toolchain":true}`,
			"takes no toolchain distribution"},
		{"ALanguageTheFarmDoesNotRun", `{"toolchain":{"language":"python","version":"3.12.0"},"sends_toolchain":true}`,
			"is no language the farm runs"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			farmEnd, callerEnd := callerPair(t)
			c := connectionOn(farmEnd, &machine{toolchains: t.TempDir()})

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
	tiergate.Require(t, 0)
	t.Parallel()
	farmEnd, callerEnd := callerPair(t)
	serverCtx, endServer := context.WithCancel(context.Background())
	t.Cleanup(endServer)
	m := &machine{toolchains: t.TempDir()}
	// An update being put in place holds every later provision off.
	m.holdProvisions()
	c := connectionOn(farmEnd, m)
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

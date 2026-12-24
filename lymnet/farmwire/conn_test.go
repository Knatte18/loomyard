// conn_test.go covers the handshake, the frames on the wire, the mux and the run writer, over in-memory pipes.

package farmwire_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// tap is a pipe end that keeps what is written to it and can corrupt the last byte of a write.
type tap struct {
	net.Conn

	mu      sync.Mutex
	writes  [][]byte
	corrupt bool
}

// Write implements io.Writer.
// It keeps p as given,
// and the bytes it sends on may have their last byte corrupted.
func (t *tap) Write(p []byte) (int, error) {
	t.mu.Lock()
	t.writes = append(t.writes, bytes.Clone(p))
	out := bytes.Clone(p)
	if t.corrupt {
		out[len(out)-1] ^= 1
	}
	t.mu.Unlock()
	return t.Conn.Write(out)
}

// forget drops the writes kept so far.
func (t *tap) forget() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.writes = nil
}

// written returns the writes kept so far.
func (t *tap) written() [][]byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.writes)
}

// handshakeResult is what one Handshake call returned.
type handshakeResult struct {
	conn *farmwire.Conn
	err  error
}

// handshake runs one end's handshake over conn in the background.
func handshake(conn net.Conn, role farmwire.Role, token, challenge []byte, timing farmwire.Timing) <-chan handshakeResult {
	done := make(chan handshakeResult, 1)
	go func() {
		c, err := farmwire.Handshake(context.Background(), conn, role, token, bytes.NewReader(challenge), timing)
		done <- handshakeResult{c, err}
	}()
	return done
}

// connected is two ends of one connection, with the pipe end under each.
type connected struct {
	farm, caller       *farmwire.Conn
	farmTap, callerTap *tap
}

// connect handshakes a farm and a caller over a pipe with the fixed token and challenges.
func connect(t *testing.T, farmTiming, callerTiming farmwire.Timing) connected {
	t.Helper()
	farmEnd, callerEnd := net.Pipe()
	c := connected{farmTap: &tap{Conn: farmEnd}, callerTap: &tap{Conn: callerEnd}}
	farm := handshake(c.farmTap, farmwire.RoleFarm, fixedToken, fixedFarm, farmTiming)
	caller := handshake(c.callerTap, farmwire.RoleCaller, fixedToken, fixedCaller, callerTiming)
	farmResult, callerResult := <-farm, <-caller
	if farmResult.err != nil || callerResult.err != nil {
		t.Fatalf("Handshake() errors = %v, %v; want none", farmResult.err, callerResult.err)
	}
	c.farm, c.caller = farmResult.conn, callerResult.conn
	t.Cleanup(func() {
		c.farm.Close()
		c.caller.Close()
	})
	c.farmTap.forget()
	c.callerTap.forget()
	return c
}

// received is what one Receive call returned.
type received struct {
	frame farmwire.Frame
	err   error
}

// receive reads conn's next frame in the background.
// The read fails after a minute, since the peer's heartbeats would keep one for a frame never sent waiting forever.
func receive(conn *farmwire.Conn) <-chan received {
	done := make(chan received, 1)
	go func() {
		expiry := time.AfterFunc(time.Minute, func() { conn.Close() })
		frame, err := conn.Receive()
		if !expiry.Stop() {
			err = fmt.Errorf("no frame within a minute: %w", err)
		}
		done <- received{frame, err}
	}()
	return done
}

// send sends frame from one end and returns what the other end receives.
func send(t *testing.T, from, to *farmwire.Conn, frame farmwire.Frame) received {
	t.Helper()
	got := receive(to)
	if err := from.Send(frame); err != nil {
		t.Fatalf("Send(%d) error = %v", frame.Type, err)
	}
	return <-got
}

func TestHandshake(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	t.Run("MatchingTokensExchangeAFrame", func(t *testing.T) {
		t.Parallel()
		c := connect(t, farmwire.DefaultTiming(), farmwire.DefaultTiming())

		got := send(t, c.farm, c.caller, farmwire.Frame{Type: farmwire.FrameHello, Body: []byte("hi")})

		if got.err != nil || got.frame.Type != farmwire.FrameHello || string(got.frame.Body) != "hi" {
			t.Errorf("Receive() = %+v, %v; want the hello frame", got.frame, got.err)
		}
	})

	otherToken := bytes.Repeat([]byte{9}, 32)
	for _, tt := range []struct {
		name                string
		farmToken, ownToken []byte
	}{
		{"AWrongTokenHeldByTheFarm", otherToken, fixedToken},
		{"AWrongTokenHeldByTheCaller", fixedToken, otherToken},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			farmEnd, callerEnd := net.Pipe()
			farm := handshake(farmEnd, farmwire.RoleFarm, tt.farmToken, fixedFarm, farmwire.DefaultTiming())
			caller := handshake(callerEnd, farmwire.RoleCaller, tt.ownToken, fixedCaller, farmwire.DefaultTiming())

			for end, result := range map[string]handshakeResult{"farm": <-farm, "caller": <-caller} {
				if !errors.Is(result.err, farmwire.ErrProof) || result.conn != nil {
					t.Errorf("Handshake(%s) = %v, %v; want no connection and ErrProof", end, result.conn, result.err)
				}
			}
		})
	}

	t.Run("AReflectedProofSendsNoFrame", func(t *testing.T) {
		t.Parallel()
		honestEnd, reflector := net.Pipe()
		t.Cleanup(func() { reflector.Close() })
		honest := handshake(honestEnd, farmwire.RoleFarm, fixedToken, fixedFarm, farmwire.DefaultTiming())
		item := make([]byte, 32)
		// Both the challenge and the proof come straight back.
		for range 2 {
			if _, err := io.ReadFull(reflector, item); err != nil {
				t.Fatal(err)
			}
			if _, err := reflector.Write(item); err != nil {
				t.Fatal(err)
			}
		}

		if result := <-honest; !errors.Is(result.err, farmwire.ErrProof) {
			t.Fatalf("Handshake() error = %v; want ErrProof", result.err)
		}
		if n, err := reflector.Read(item); n != 0 || err != io.EOF {
			t.Errorf("read after the refused proof = %d, %v; want the connection closed with nothing sent", n, err)
		}
	})

	t.Run("ASilentPeerEndsTheHandshake", func(t *testing.T) {
		t.Parallel()
		end, silent := net.Pipe()
		t.Cleanup(func() { silent.Close() })
		timing := farmwire.Timing{Heartbeat: time.Hour, Silence: 10 * time.Millisecond, After: time.After}

		result := <-handshake(end, farmwire.RoleFarm, fixedToken, fixedFarm, timing)

		if !errors.Is(result.err, os.ErrDeadlineExceeded) {
			t.Errorf("Handshake() error = %v; want a timeout", result.err)
		}
	})

	t.Run("AnEndedContextEndsTheHandshake", func(t *testing.T) {
		t.Parallel()
		end, silent := net.Pipe()
		t.Cleanup(func() { silent.Close() })
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		conn, err := farmwire.Handshake(ctx, end, farmwire.RoleFarm, fixedToken, bytes.NewReader(fixedFarm), farmwire.DefaultTiming())

		if conn != nil || !errors.Is(err, context.Canceled) {
			t.Errorf("Handshake() = %v, %v; want no connection and context.Canceled", conn, err)
		}
	})
}

func TestConn(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	// The wire bytes of a farm's first frame;
	// the MAC was computed with openssl.
	t.Run("AFrameRoundTripsInFixedBytes", func(t *testing.T) {
		t.Parallel()
		c := connect(t, farmwire.DefaultTiming(), farmwire.DefaultTiming())

		got := send(t, c.farm, c.caller, farmwire.Frame{Type: farmwire.FrameRunData, RunID: 7, Body: []byte("hello")})

		if got.err != nil || got.frame.Type != farmwire.FrameRunData || got.frame.RunID != 7 || string(got.frame.Body) != "hello" {
			t.Fatalf("Receive() = %+v, %v; want the run data frame", got.frame, got.err)
		}
		want := "06" + "00000007" + "0000000000000000" + "00000005" +
			hex.EncodeToString([]byte("hello")) +
			"218eefbb2711903e554038100d5671d9e5cdcdc0ce4645ef4808cb417810264c"
		writes := c.farmTap.written()
		if len(writes) != 1 || hex.EncodeToString(writes[0]) != want {
			t.Errorf("wire bytes = %x; want %s", writes, want)
		}
	})

	t.Run("AFlippedMACByteClosesTheConnection", func(t *testing.T) {
		t.Parallel()
		c := connect(t, farmwire.DefaultTiming(), farmwire.DefaultTiming())
		c.farmTap.corrupt = true

		got := send(t, c.farm, c.caller, farmwire.Frame{Type: farmwire.FrameHello})

		if !errors.Is(got.err, farmwire.ErrBadMAC) {
			t.Fatalf("Receive() error = %v; want ErrBadMAC", got.err)
		}
		if err := c.caller.Send(farmwire.Frame{Type: farmwire.FrameHello}); !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("Send() after ErrBadMAC = %v; want the connection closed", err)
		}
	})

	t.Run("AReplayedFrameIsRefused", func(t *testing.T) {
		t.Parallel()
		c := connect(t, farmwire.DefaultTiming(), farmwire.DefaultTiming())
		if got := send(t, c.farm, c.caller, farmwire.Frame{Type: farmwire.FrameHello}); got.err != nil {
			t.Fatal(got.err)
		}
		replayed := c.farmTap.written()[0]

		got := receive(c.caller)
		if _, err := c.farmTap.Conn.Write(replayed); err != nil {
			t.Fatal(err)
		}

		if result := <-got; !errors.Is(result.err, farmwire.ErrBadMAC) {
			t.Errorf("Receive() of a replayed frame error = %v; want ErrBadMAC", result.err)
		}
	})

	t.Run("SendRefusesABodyOverTheCap", func(t *testing.T) {
		t.Parallel()
		c := connect(t, farmwire.DefaultTiming(), farmwire.DefaultTiming())

		err := c.farm.Send(farmwire.Frame{Type: farmwire.FrameRunData, Body: make([]byte, farmwire.MaxFrameBytes+1)})

		if err == nil || !strings.Contains(err.Error(), "cap of 65536 bytes") {
			t.Errorf("Send() error = %v; want a refusal naming the cap", err)
		}
		if writes := c.farmTap.written(); len(writes) != 0 {
			t.Errorf("writes after the refusal = %d; want none", len(writes))
		}
	})

	t.Run("AFullUpdateChunkFitsAFrame", func(t *testing.T) {
		t.Parallel()
		c := connect(t, farmwire.DefaultTiming(), farmwire.DefaultTiming())
		body, err := json.Marshal(farmwire.UpdateChunk{Offset: math.MaxInt64, Data: bytes.Repeat([]byte{0xff}, farmwire.MaxChunkBytes), Last: true})
		if err != nil {
			t.Fatal(err)
		}

		got := send(t, c.farm, c.caller, farmwire.Frame{Type: farmwire.FrameUpdateChunk, Body: body})

		if len(body) >= 44<<10 || got.err != nil || !bytes.Equal(got.frame.Body, body) {
			t.Errorf("a full chunk encodes to %d bytes, received error %v; want under 44 KiB and received whole", len(body), got.err)
		}
	})

	t.Run("AHeaderAnnouncingMoreThanTheCapIsRefused", func(t *testing.T) {
		t.Parallel()
		c := connect(t, farmwire.DefaultTiming(), farmwire.DefaultTiming())
		// A run data header announcing 64 KiB plus one.
		header, err := hex.DecodeString("06" + "00000001" + "0000000000000000" + "00010001")
		if err != nil {
			t.Fatal(err)
		}

		got := receive(c.caller)
		if _, err := c.farmTap.Conn.Write(header); err != nil {
			t.Fatal(err)
		}

		if result := <-got; result.err == nil || !strings.Contains(result.err.Error(), "over the cap") {
			t.Fatalf("Receive() error = %v; want a refusal of the announced length", result.err)
		}
		if err := c.caller.Send(farmwire.Frame{Type: farmwire.FrameHello}); !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("Send() after the refusal = %v; want the connection closed", err)
		}
	})

	t.Run("ASilentPeerEndsTheConnection", func(t *testing.T) {
		t.Parallel()
		silence := make(chan time.Time)
		timing := farmwire.Timing{Heartbeat: time.Hour, Silence: time.Minute, After: func(d time.Duration) <-chan time.Time {
			if d == time.Minute {
				return silence
			}
			return nil
		}}
		c := connect(t, farmwire.DefaultTiming(), timing)
		got := receive(c.caller)

		silence <- time.Time{}

		if result := <-got; !errors.Is(result.err, os.ErrDeadlineExceeded) {
			t.Errorf("Receive() error = %v; want a timeout", result.err)
		}
		if err := c.caller.Send(farmwire.Frame{Type: farmwire.FrameHello}); !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("Send() after the silence = %v; want the connection closed", err)
		}
	})

	t.Run("DefaultTimingBeatsEveryFiveSecondsAndWaitsAMinute", func(t *testing.T) {
		t.Parallel()
		timing := farmwire.DefaultTiming()
		if timing.Heartbeat != 5*time.Second || timing.Silence != time.Minute {
			t.Errorf("DefaultTiming() = heartbeat %v, silence %v; want 5s and 1m0s", timing.Heartbeat, timing.Silence)
		}
	})

	t.Run("APeriodWithASentFrameEmitsNoHeartbeat", func(t *testing.T) {
		t.Parallel()
		beat := make(chan time.Time)
		// armed receives each time the sender starts to wait out a heartbeat period.
		armed := make(chan struct{}, 4)
		timing := farmwire.Timing{Heartbeat: time.Second, Silence: time.Minute, After: func(d time.Duration) <-chan time.Time {
			if d == time.Second {
				armed <- struct{}{}
				return beat
			}
			return nil
		}}
		c := connect(t, timing, farmwire.DefaultTiming())
		<-armed
		if got := send(t, c.farm, c.caller, farmwire.Frame{Type: farmwire.FrameHello}); got.err != nil {
			t.Fatal(got.err)
		}
		// A heartbeat written by mistake needs a reader,
		// or its write blocks.
		receive(c.caller)

		beat <- time.Time{}
		<-armed

		if writes := c.farmTap.written(); len(writes) != 1 {
			t.Errorf("writes after the period = %d; want the sent frame alone", len(writes))
		}
	})

	t.Run("AQuietSendersHeartbeatIsConsumed", func(t *testing.T) {
		t.Parallel()
		beat := make(chan time.Time)
		timing := farmwire.Timing{Heartbeat: time.Second, Silence: time.Minute, After: func(d time.Duration) <-chan time.Time {
			if d == time.Second {
				return beat
			}
			return nil
		}}
		c := connect(t, timing, farmwire.DefaultTiming())
		got := receive(c.caller)

		// The second tick is taken only once the first one's heartbeat is written.
		beat <- time.Time{}
		beat <- time.Time{}
		if err := c.farm.Send(farmwire.Frame{Type: farmwire.FrameHello}); err != nil {
			t.Fatal(err)
		}

		result := <-got
		if result.err != nil || result.frame.Type != farmwire.FrameHello {
			t.Fatalf("Receive() = %+v, %v; want the hello frame past the heartbeats", result.frame, result.err)
		}
		if first := c.farmTap.written()[0]; farmwire.FrameType(first[0]) != farmwire.FrameHeartbeat {
			t.Errorf("first frame sent has type %d; want a heartbeat", first[0])
		}
	})
}

func TestMux(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	c := connect(t, farmwire.DefaultTiming(), farmwire.DefaultTiming())
	delivered := make(chan string, 8)
	into := func(name string) func(farmwire.Frame) {
		return func(frame farmwire.Frame) { delivered <- name + ":" + string(frame.Body) }
	}
	mux := farmwire.NewMux(c.caller)
	mux.Register(1, into("one"))
	mux.Register(2, into("two"))
	served := make(chan error, 1)
	go func() { served <- mux.Serve(into("control")) }()
	next := func() string {
		t.Helper()
		select {
		case delivery := <-delivered:
			return delivery
		case <-time.After(time.Minute):
			t.Fatal("the mux delivered no frame within a minute")
		}
		return ""
	}

	var got []string
	for _, frame := range []farmwire.Frame{
		{Type: farmwire.FrameRunData, RunID: 1, Body: []byte("a")},
		{Type: farmwire.FrameRunEnd, RunID: 2, Body: []byte("b")},
		{Type: farmwire.FrameResultsChunk, RunID: 2, Body: []byte("f")},
		{Type: farmwire.FrameWrittenChunk, RunID: 2, Body: []byte("w")},
		{Type: farmwire.FrameProvision, Body: []byte("c")},
		{Type: farmwire.FrameRunData, RunID: 3, Body: []byte("d")},
	} {
		if err := c.farm.Send(frame); err != nil {
			t.Fatal(err)
		}
		got = append(got, next())
	}
	mux.Unregister(1)
	if err := c.farm.Send(farmwire.Frame{Type: farmwire.FrameRunData, RunID: 1, Body: []byte("e")}); err != nil {
		t.Fatal(err)
	}
	got = append(got, next())
	c.farm.Close()

	if want := []string{"one:a", "two:b", "two:f", "two:w", "control:c", "control:d", "control:e"}; !slices.Equal(got, want) {
		t.Errorf("deliveries = %q; want %q", got, want)
	}
	if err := <-served; err == nil {
		t.Error("Serve() error = nil; want the connection's failure")
	}
}

func TestRunWriter(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	c := connect(t, farmwire.DefaultTiming(), farmwire.DefaultTiming())
	written := make([]byte, 2*farmwire.MaxFrameBytes+1)
	for i := range written {
		written[i] = byte(i % 251)
	}
	type result struct {
		n   int
		err error
	}
	// A pipe write waits for its reader, so the write runs beside the receives.
	wrote := make(chan result, 1)
	go func() {
		n, err := farmwire.NewRunWriter(c.farm, 7).Write(written)
		wrote <- result{n, err}
	}()

	var joined []byte
	var sizes []int
	for range 3 {
		got := <-receive(c.caller)
		if got.err != nil {
			t.Fatal(got.err)
		}
		if got.frame.Type != farmwire.FrameRunData || got.frame.RunID != 7 {
			t.Errorf("frame = type %d of run %d; want run data of run 7", got.frame.Type, got.frame.RunID)
		}
		sizes = append(sizes, len(got.frame.Body))
		joined = append(joined, got.frame.Body...)
	}

	if got := <-wrote; got.n != len(written) || got.err != nil {
		t.Errorf("Write() = %d, %v; want %d and no error", got.n, got.err, len(written))
	}
	if want := []int{65536, 65536, 1}; !slices.Equal(sizes, want) {
		t.Errorf("frame body sizes = %v; want %v", sizes, want)
	}
	if !bytes.Equal(joined, written) {
		t.Error("joined frame bodies differ from the written bytes")
	}
}

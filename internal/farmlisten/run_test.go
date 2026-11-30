// run_test.go covers the listener's bind, lock, proof check and the farms it records, with farm ends in the test.

package farmlisten_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// connectFarm dials address as a farm of machine, says Hello and returns the connection and the frame it reads back.
func connectFarm(t *testing.T, address, machine string, slots int) (*farmwire.Conn, farmwire.Frame) {
	t.Helper()
	raw, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := farmwire.Handshake(context.Background(), raw, farmwire.RoleFarm, farmToken, rand.Reader, farmwire.DefaultTiming())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	hello, err := json.Marshal(farmwire.Hello{BuildID: "build-1", Protocol: farmwire.ProtocolVersion, Slots: slots, Machine: machine})
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Send(farmwire.Frame{Type: farmwire.FrameHello, Body: hello}); err != nil {
		t.Fatal(err)
	}
	frame, err := conn.Receive()
	if err != nil {
		t.Fatal(err)
	}
	return conn, frame
}

// listening starts a listener of its own and returns its address and files.
func listening(t *testing.T) (string, farmlisten.Paths) {
	t.Helper()
	address, paths := freeAddress(t), farmlisten.NewPaths(t.TempDir())
	startListener(t, listenerOptions(address, paths, "10.0.0.1:7"))
	return address, paths
}

func TestRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("AHeldAddressIsRecordedWithTheWayForward", func(t *testing.T) {
		t.Parallel()
		holder, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { holder.Close() })
		paths := farmlisten.NewPaths(t.TempDir())

		err = farmlisten.Run(context.Background(), listenerOptions(holder.Addr().String(), paths))

		record, found, readErr := farmlisten.ReadState(paths)
		if readErr != nil || !found || err == nil || err.Error() != record.BindCause {
			t.Fatalf("Run() error = %v, state = %+v, %v, %v; want the error recorded as the cause", err, record, found, readErr)
		}
		for _, want := range []string{holder.Addr().String(), "`lym gate farm pair`", "gate.farm.listen"} {
			if !strings.Contains(record.BindCause, want) {
				t.Errorf("BindCause = %q; want it to name %q", record.BindCause, want)
			}
		}
	})

	t.Run("AHeldLockRefusesASecondListener", func(t *testing.T) {
		t.Parallel()
		paths := farmlisten.NewPaths(t.TempDir())
		if err := os.MkdirAll(filepath.Dir(paths.Lock), 0o700); err != nil {
			t.Fatal(err)
		}
		held, err := lock.AcquireWriteLock(paths.Lock)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { held.Release() })

		err = farmlisten.Run(context.Background(), listenerOptions(freeAddress(t), paths))

		if !errors.Is(err, farmlisten.ErrRunning) {
			t.Errorf("Run() error = %v; want ErrRunning", err)
		}
	})

	t.Run("APeerThatFailsTheProofIsClosed", func(t *testing.T) {
		t.Parallel()
		address, paths := listening(t)
		raw, err := net.Dial("tcp", address)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { raw.Close() })
		// A challenge and then a proof of nothing, each answered by the listener's own.
		for range 2 {
			if _, err := raw.Write(make([]byte, farmwire.ChallengeBytes)); err != nil {
				t.Fatal(err)
			}
			if _, err := io.ReadFull(raw, make([]byte, farmwire.ChallengeBytes)); err != nil {
				t.Fatal(err)
			}
		}

		if n, err := raw.Read(make([]byte, 1)); n != 0 || err != io.EOF {
			t.Errorf("read after the false proof = %d, %v; want the connection closed", n, err)
		}
		if record, _, err := farmlisten.ReadState(paths); err != nil || len(record.Farms) != 0 {
			t.Errorf("state = %+v, %v; want no farm", record, err)
		}
	})

	t.Run("AFirstFrameThatIsNotHelloIsClosed", func(t *testing.T) {
		t.Parallel()
		address, paths := listening(t)
		raw, err := net.Dial("tcp", address)
		if err != nil {
			t.Fatal(err)
		}
		conn, err := farmwire.Handshake(context.Background(), raw, farmwire.RoleFarm, farmToken, rand.Reader, farmwire.DefaultTiming())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		// The body is a Hello's, so only the frame's type is wrong.
		body, err := json.Marshal(farmwire.Hello{Machine: "septim", Slots: 1})
		if err != nil {
			t.Fatal(err)
		}

		if err := conn.Send(farmwire.Frame{Type: farmwire.FrameCandidates, Body: body}); err != nil {
			t.Fatal(err)
		}

		if frame, err := conn.Receive(); !errors.Is(err, io.EOF) {
			t.Errorf("Receive() = %+v, %v; want end of stream", frame, err)
		}
		if record, _, err := farmlisten.ReadState(paths); err != nil || len(record.Farms) != 0 {
			t.Errorf("state = %+v, %v; want no farm", record, err)
		}
	})

	t.Run("TheStateRecordIsReadableByItsOwnerAlone", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS == "windows" {
			t.Skip("Windows keeps no owner-only mode bits")
		}
		_, paths := listening(t)

		info, err := os.Stat(paths.State)

		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("stat of the state record = %v, %v; want mode 0600", info, err)
		}
	})

	t.Run("AFarmIsRecordedSentTheCandidatesAndDroppedWhenItLeaves", func(t *testing.T) {
		t.Parallel()
		address, paths := listening(t)

		conn, frame := connectFarm(t, address, "septim", 3)

		var candidates farmwire.Candidates
		if err := json.Unmarshal(frame.Body, &candidates); err != nil || frame.Type != farmwire.FrameCandidates ||
			!slices.Equal(candidates.Addresses, []string{"10.0.0.1:7"}) {
			t.Errorf("first frame = %d %s, %v; want the candidates", frame.Type, frame.Body, err)
		}
		record := waitState(t, paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })
		farm := record.Farms[0]
		if record.PID != os.Getpid() || record.Address != address || farm.Machine != "septim" || farm.Slots != 3 ||
			farm.BuildID != "build-1" || farm.Protocol != farmwire.ProtocolVersion || farm.Since.IsZero() {
			t.Errorf("state = %+v; want this process, the address as given and the farm's Hello", record)
		}

		conn.Close()
		waitState(t, paths, func(s farmlisten.State) bool { return len(s.Farms) == 0 })
	})

	t.Run("ASecondConnectionOfAMachineReplacesTheFirst", func(t *testing.T) {
		t.Parallel()
		address, paths := listening(t)
		first, _ := connectFarm(t, address, "septim", 3)
		waitState(t, paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })

		connectFarm(t, address, "septim", 4)

		if _, err := first.Receive(); !errors.Is(err, io.EOF) {
			t.Errorf("Receive() on the first connection = %v; want end of stream", err)
		}
		// The record holds the farm once, as its second connection told it.
		waitState(t, paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 && s.Farms[0].Slots == 4 })
	})
}

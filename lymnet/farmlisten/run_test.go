// run_test.go covers the listener's farm socket, lock, proof check and the farms it records, with farm ends in the test.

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
	"time"

	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// connectFarm greets the listener on socket as a farm of machine with slots run slots.
func connectFarm(t *testing.T, socket farmlisten.FarmSocket, machine string, slots int) *farmwire.Conn {
	t.Helper()
	return connectFarmHolding(t, socket, machine, slots, nil)
}

// connectFarmHolding greets the listener on socket as a farm of machine, whose peer name is machine.
// Its Hello reports holding toolchains.
func connectFarmHolding(
	t *testing.T, socket farmlisten.FarmSocket, machine string, slots int, toolchains []farmwire.Toolchain,
) *farmwire.Conn {
	t.Helper()
	return greetAs(t, socket, farmwire.Hello{
		BuildID: "build-1", Protocol: farmwire.ProtocolVersion, Slots: slots, Machine: machine, PeerName: machine,
		Threads: 16, Toolchains: toolchains,
	})
}

// listening starts a listener of its own and returns its files.
func listening(t *testing.T) farmlisten.Paths {
	t.Helper()
	paths := farmkit.ShortPaths(t)
	listen(t, paths)
	return paths
}

// farmSocketEnd connects to the farm socket of paths with no handshake.
func farmSocketEnd(t *testing.T, paths farmlisten.Paths) net.Conn {
	t.Helper()
	raw, err := paths.Farms.ConnectFarm(context.Background(), farmwire.Pairing{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { raw.Close() })
	return raw
}

// serveRuns answers each lease request the listener relays over conn with a grant.
// It answers each run's end of tree with a result, and returns the run requests the farm receives, in order.
func serveRuns(conn *farmwire.Conn) <-chan farmwire.RunRequest {
	requests := make(chan farmwire.RunRequest, 4)
	go func() {
		for {
			frame, err := conn.Receive()
			if err != nil {
				return
			}
			var reply farmwire.Frame
			switch frame.Type {
			case farmwire.FrameLeaseRequest:
				reply = frameOf(farmwire.FrameLeaseAnswer, frame.RunID,
					farmwire.LeaseAnswer{RunID: frame.RunID, Granted: true, Slots: 1, Machine: "septim", Tree: "/tree"})
			case farmwire.FrameRunStart:
				var request farmwire.RunRequest
				if json.Unmarshal(frame.Body, &request) == nil {
					requests <- request
				}
				continue
			case farmwire.FrameRunEnd:
				reply = frameOf(farmwire.FrameRunEnd, frame.RunID, farmwire.RunResult{Started: true})
			default:
				continue
			}
			if conn.Send(reply) != nil {
				return
			}
		}
	}()
	return requests
}

func TestRunToolchainAdmission(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	provisioned := farmwire.Toolchain{Language: "python", Version: "3.12.7+uv0.13.9"}
	held := farmwire.Toolchain{Language: "python", Version: "3.10.12+uv0.13.9"}
	second := farmwire.Toolchain{Language: "go", Version: "go1.25.1"}
	third := farmwire.Toolchain{Language: "rust", Version: "1.83.0+nextest0.9.85"}
	// farmLacksRust are the languages of a farm that runs no rust.
	farmLacksRust := []farmwire.Language{"python", "go"}
	tests := []struct {
		name  string
		named farmwire.Toolchain
		// farmRuns are the languages the farm's Hello names, nil for a farm that names none.
		farmRuns []farmwire.Language
		// wantRefusal is what the refusal names; empty means the run reaches the farm.
		wantRefusal string
		// want is the toolchain the run request the farm receives names, and wantOthers those of other languages.
		want       farmwire.Toolchain
		wantOthers []farmwire.Toolchain
		// withheld is a toolchain a channel withholds from the farm, zero for none.
		withheld farmwire.Toolchain
	}{
		{"ARunNamingAToolchainTheFarmHoldsKeepsIt", held, nil, "", held, []farmwire.Toolchain{second, third}, farmwire.Toolchain{}},
		{"ARunNamingNoToolchainGetsTheProvisionedOne", farmwire.Toolchain{}, nil, "", provisioned,
			[]farmwire.Toolchain{second, third}, farmwire.Toolchain{}},
		{"ARunNamingAToolchainNeitherProvisionedNorHeldIsRefused", farmwire.Toolchain{Language: "python", Version: "3.9.1+uv0.13.9"},
			nil, provisioned.Version, farmwire.Toolchain{}, nil, farmwire.Toolchain{}},
		{"ARunOfAnotherProvisionedLanguageGetsThatOneBesideTheRest", second, nil, "", second,
			[]farmwire.Toolchain{provisioned, third}, farmwire.Toolchain{}},
		{"ARunOfAnotherProvisionedLanguageAtAnotherVersionIsRefused", farmwire.Toolchain{Language: "go", Version: "go1.24.0"},
			nil, second.Version, farmwire.Toolchain{}, nil, farmwire.Toolchain{}},
		{"ARunOfALanguageNotProvisionedIsRefused", farmwire.Toolchain{Language: "dotnet", Version: "9.0.100"},
			nil, "no dotnet toolchain", farmwire.Toolchain{}, nil, farmwire.Toolchain{}},
		{"AFarmIsAskedForNoToolchainOfALanguageItDoesNotRun", held, farmLacksRust, "", held,
			[]farmwire.Toolchain{second}, farmwire.Toolchain{}},
		{"ARunOfALanguageTheFarmDoesNotRunIsRefused", third, farmLacksRust, "runs no rust", farmwire.Toolchain{}, nil,
			farmwire.Toolchain{}},
		{"ARunOfAWithheldToolchainIsRefused", second, nil, "cannot be read", farmwire.Toolchain{}, nil, second},
		{"ARunNamingNoToolchainIsRefusedWhenTheProvisionedOneIsWithheld", farmwire.Toolchain{}, nil, "python toolchain distribution cannot be read",
			farmwire.Toolchain{}, nil, provisioned},
		{"AWithheldToolchainIsAskedBesideNoOtherRun", held, nil, "", held, []farmwire.Toolchain{third}, second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			paths := farmkit.ShortPaths(t)
			// opened is closed once the channel has withheld, which a run asked earlier would not see.
			opened := make(chan struct{})
			var channels []farmlisten.Channel
			if tt.withheld.Version == "" {
				close(opened)
			} else {
				channels = []farmlisten.Channel{{Name: "withholding", Open: func(link *farmlisten.HeldLink, _ farmwire.Hello) {
					link.Withhold(tt.withheld)
					close(opened)
				}}}
			}
			listen(t, paths, func(opts *farmlisten.Options) {
				opts.Toolchain, opts.ExtraToolchains = provisioned, []farmwire.Toolchain{second, third}
				opts.Channels = channels
			})
			conn := greetAs(t, paths.Farms, farmwire.Hello{
				BuildID: "build-1", Protocol: farmwire.ProtocolVersion, Slots: 1, Machine: "septim", PeerName: "septim",
				Toolchains: []farmwire.Toolchain{provisioned, held}, Languages: tt.farmRuns,
			})
			requests := serveRuns(conn)
			// The listener holds the farm only after it has read the Hello, so a lease asked at once may find none.
			waitState(t, paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })
			outcomeOf(t, opened)
			granted := outcomeOf(t, askLease(context.Background(), paths.Socket))
			if granted.Err != nil {
				t.Fatalf("RequestFarmLease() error = %v", granted.Err)
			}
			t.Cleanup(func() { granted.Lease.Release() })
			request := farmwire.RunRequest{
				Tier: "unit", Toolchain: tt.named, Commands: []farmwire.TierCommand{{Line: "true", Dir: granted.Lease.Answer().Tree}},
				TimeoutSeconds: 600, GraceSeconds: 5, PipeWaitDelay: 5 * time.Second,
			}

			_, _, err := granted.Lease.Run(context.Background(), request, func(io.Writer) error { return nil }, io.Discard)

			if tt.wantRefusal != "" {
				requireRefusal(t, err, tt.wantRefusal)
				return
			}
			if err != nil {
				t.Fatalf("Run() error = %v; want the run to reach the farm", err)
			}
			if got := outcomeOf(t, requests); got.Toolchain != tt.want || !slices.Equal(got.ExtraToolchains, tt.wantOthers) {
				t.Errorf("the farm's run request names the toolchain %+v beside %+v; want %+v beside %+v",
					got.Toolchain, got.ExtraToolchains, tt.want, tt.wantOthers)
			}
		})
	}
}

func TestRun(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	t.Run("AFarmSocketThatCannotBeListenedOnIsRecordedWithTheWayForward", func(t *testing.T) {
		t.Parallel()
		paths := farmkit.ShortPaths(t)
		// A directory that holds something cannot be removed, so it keeps the socket's path taken.
		if err := os.MkdirAll(filepath.Join(string(paths.Farms), "taken"), 0o700); err != nil {
			t.Fatal(err)
		}

		err := farmlisten.Run(context.Background(), listenerOptions(paths))

		record, found, readErr := farmlisten.ReadState(paths)
		if readErr != nil || !found || err == nil || err.Error() != record.BindCause {
			t.Fatalf("Run() error = %v, state = %+v, %v, %v; want the error recorded as the cause", err, record, found, readErr)
		}
		for _, want := range []string{string(paths.Farms), "way forward: "} {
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
		held, err := filelock.Acquire(paths.Lock)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { held.Release() })

		err = farmlisten.Run(context.Background(), listenerOptions(paths))

		if !errors.Is(err, farmlisten.ErrRunning) {
			t.Errorf("Run() error = %v; want ErrRunning", err)
		}
	})

	t.Run("APeerThatFailsTheProofIsClosed", func(t *testing.T) {
		t.Parallel()
		paths := listening(t)
		raw := farmSocketEnd(t, paths)
		if err := raw.SetDeadline(time.Now().Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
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
		paths := listening(t)
		conn, err := farmwire.Handshake(context.Background(), farmSocketEnd(t, paths), farmwire.RoleFarm, farmToken, rand.Reader, farmwire.DefaultTiming())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		// The body is a Hello's, so only the frame's type is wrong.
		body, err := json.Marshal(farmwire.Hello{Machine: "septim", Slots: 1})
		if err != nil {
			t.Fatal(err)
		}

		if err := conn.Send(farmwire.Frame{Type: farmwire.FrameProvisionState, Body: body}); err != nil {
			t.Fatal(err)
		}

		if frame, err := farmkit.Receive(t, conn); !errors.Is(err, io.EOF) {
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
		paths := listening(t)

		info, err := os.Stat(paths.State)

		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("stat of the state record = %v, %v; want mode 0600", info, err)
		}
	})

	t.Run("AFarmThatLeavesIsRecordedLostAndItsEndedRunKeepsItsWholeOutput", func(t *testing.T) {
		t.Parallel()
		paths := listening(t)

		conn := connectFarm(t, paths.Farms, "septim", 3)

		record := waitState(t, paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })
		farm := record.Farms[0]
		if record.PID != os.Getpid() || farm.Machine != "septim" || farm.Slots != 3 || farm.Threads != 16 ||
			farm.BuildID != "build-1" || farm.Protocol != farmwire.ProtocolVersion || farm.Since.IsZero() || record.Lost != nil {
			t.Errorf("state = %+v; want this process, the farm's Hello and no farm lost", record)
		}

		// awaitFrame returns the run id of the next frame of frameType the farm receives.
		awaitFrame := func(frameType farmwire.FrameType) uint32 {
			t.Helper()
			for {
				frame, err := farmkit.Receive(t, conn)
				if err != nil {
					t.Fatal(err)
				}
				if frame.Type == frameType {
					return frame.RunID
				}
			}
		}
		sendFrame := func(frame farmwire.Frame) {
			t.Helper()
			if err := conn.Send(frame); err != nil {
				t.Fatal(err)
			}
		}
		asked := askLease(context.Background(), paths.Socket)
		runID := awaitFrame(farmwire.FrameLeaseRequest)
		sendFrame(frameOf(farmwire.FrameLeaseAnswer, runID,
			farmwire.LeaseAnswer{RunID: runID, Granted: true, Slots: 1, Machine: "septim", Tree: "/tree"}))
		granted := outcomeOf(t, asked)
		if granted.Err != nil {
			t.Fatalf("RequestFarmLease() error = %v", granted.Err)
		}
		t.Cleanup(func() { granted.Lease.Release() })
		// The run's output is taken only once the test reads the pipe.
		held, output := io.Pipe()
		t.Cleanup(func() { held.Close() })
		type runEnd struct {
			result   farmwire.RunResult
			finished bool
			err      error
		}
		ran := make(chan runEnd, 1)
		go func() {
			result, finished, err := granted.Lease.Run(context.Background(), farmwire.RunRequest{Tier: "unit"},
				func(io.Writer) error { return nil }, output)
			output.Close()
			ran <- runEnd{result, finished, err}
		}()
		awaitFrame(farmwire.FrameRunEnd)
		// More than the gate call's socket holds, and less than the listener buffers.
		const outputBytes = farmwire.RunBufferBytes * 3 / 4
		for range outputBytes / farmwire.MaxFrameBytes {
			sendFrame(farmwire.Frame{Type: farmwire.FrameRunData, RunID: runID, Body: make([]byte, farmwire.MaxFrameBytes)})
		}
		sendFrame(frameOf(farmwire.FrameRunEnd, runID, farmwire.RunResult{Started: true, AllRan: true}))
		// A recorded report shows that the listener has read the run's end, which was sent before it.
		sendFrame(frameOf(farmwire.FrameQueueReport, 0, farmwire.QueueReport{Slots: 3}))
		waitState(t, paths, func(s farmlisten.State) bool { return s.Queue != nil })

		conn.Close()
		record = waitState(t, paths, func(s farmlisten.State) bool { return len(s.Farms) == 0 })
		taken, err := io.Copy(io.Discard, held)
		if err != nil {
			t.Fatal(err)
		}
		if got := outcomeOf(t, ran); got.err != nil || !got.finished || !got.result.AllRan || taken != outputBytes {
			t.Errorf("Run() of a run that ended before its farm was lost = %+v with %d bytes of output; want its result and all %d bytes",
				got, taken, outputBytes)
		}
		if record.Lost == nil || record.Lost.Machine != "septim" || record.Lost.At.IsZero() || !record.Redialing(record.Lost.At) {
			t.Errorf("state after the farm left = %+v; want septim lost, with the time, and redialing then", record)
		}
		if record.Redialing(record.Lost.At.Add(farmlisten.RedialGrace)) {
			t.Errorf("Redialing(%s after the loss) = true; want false once the grace has passed", farmlisten.RedialGrace)
		}

		connectFarm(t, paths.Farms, "septim", 3)
		waitState(t, paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 && s.Lost == nil })
	})

	t.Run("TheFarmsOfTwoPeersAreHeldApart", func(t *testing.T) {
		t.Parallel()
		paths := farmkit.ShortPaths(t)
		listen(t, paths, func(opts *farmlisten.Options) { opts.Peers = []string{"septim", "skyrim"} })
		first := connectFarm(t, paths.Farms, "septim", 1)
		second := connectFarm(t, paths.Farms, "skyrim", 1)
		serveRuns(second)
		waitState(t, paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 && len(s.For("skyrim").Farms) == 1 })

		if err := second.Send(frameOf(farmwire.FrameQueueReport, 0, farmwire.QueueReport{Slots: 1})); err != nil {
			t.Fatal(err)
		}
		record := waitState(t, paths, func(s farmlisten.State) bool { return s.For("skyrim").Queue != nil })
		if record.Queue != nil {
			t.Errorf("the first peer's queue = %+v; want none, since the second peer's farm reported it", record.Queue)
		}

		first.Close()
		record = waitState(t, paths, func(s farmlisten.State) bool { return len(s.Farms) == 0 })
		if held := record.HeldFarms(); len(held) != 1 || held[0].Machine != "skyrim" {
			t.Errorf("HeldFarms() after the first farm left = %+v; want skyrim alone", held)
		}

		lease, err := farmlisten.RequestFarmLease(t.Context(), paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: "unit", Peer: "skyrim"})
		if err != nil {
			t.Fatalf("RequestFarmLease(skyrim) error = %v; want a grant", err)
		}
		for peer, want := range map[string]int{"septim": 0, "skyrim": 1} {
			if calls, err := farmlisten.Calls(paths, peer); err != nil || calls != want {
				t.Errorf("Calls(%s) under a lease of skyrim's farm = %d, %v; want %d", peer, calls, err, want)
			}
		}
		lease.Release()
		waitState(t, paths, func(s farmlisten.State) bool { return s.For("skyrim").Calls == 0 })
		_, err = farmlisten.RequestFarmLease(t.Context(), paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: "unit", Peer: "septim"})
		requireRefusal(t, err, "no farm is connected for the peer septim")
	})
}

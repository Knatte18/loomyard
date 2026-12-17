// serve_test.go covers the serve mode's lock, pairing store, dial loop and slot count.
// Its callers answer over in-memory pipes.

package farmserve_test

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

var (
	tokenOne   = bytes.Repeat([]byte{1}, 32)
	tokenTwo   = bytes.Repeat([]byte{2}, 32)
	otherToken = bytes.Repeat([]byte{9}, 32)
)

// pairingJSON renders a pairing of hub from the kit's peer and origin as a start hands it over.
func pairingJSON(t *testing.T, hub string, token []byte, version int, candidates ...string) io.Reader {
	t.Helper()
	return pairingJSONFromPeer(t, farmkit.Peer, hub, token, version, candidates...)
}

// pairingJSONFromPeer renders a pairing of hub from peer and the kit's origin as a start hands it over.
func pairingJSONFromPeer(t *testing.T, peer, hub string, token []byte, version int, candidates ...string) io.Reader {
	t.Helper()
	data, err := json.Marshal(farmwire.Pairing{
		Hub: hub, Token: hex.EncodeToString(token), SHA256: strings.Repeat("a", 64), HandshakeVersion: version,
		InstallDir: "/var/lib/lymfarm", Candidates: candidates, Peer: peer, Origin: farmkit.Origin,
	})
	if err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(data)
}

// answer is what a dial yields: nil refuses it.
type answer func(callerEnd net.Conn)

// pipeDial returns a dial function that answers the dials of each address with that address's answers in order.
// It refuses every dial past them.
// An answer's reads and writes fail a minute after its dial,
// so a farm that never sends a frame, or stops reading, loses the connection.
// Without that bound the farm's heartbeats would keep the read waiting and hang the run.
func pipeDial(answers map[string][]answer) func(context.Context, string, string) (net.Conn, error) {
	var mu sync.Mutex
	return func(_ context.Context, _, address string) (net.Conn, error) {
		mu.Lock()
		defer mu.Unlock()
		queue := answers[address]
		if len(queue) == 0 || queue[0] == nil {
			answers[address] = queue[min(1, len(queue)):]
			return nil, errors.New("refused")
		}
		answers[address] = queue[1:]
		farmEnd, callerEnd := net.Pipe()
		if err := callerEnd.SetDeadline(time.Now().Add(time.Minute)); err != nil {
			return nil, err
		}
		go queue[0](callerEnd)
		return farmEnd, nil
	}
}

// awaitHello returns the Hello a caller hands to hellos.
// It fails the test when the run whose end done yields ends first, or when no Hello comes within a minute.
func awaitHello(t *testing.T, hellos <-chan farmwire.Hello, done <-chan error) farmwire.Hello {
	t.Helper()
	select {
	case hello := <-hellos:
		return hello
	case err := <-done:
		t.Fatalf("Run() ended with %v before the caller read a Hello", err)
	case <-time.After(time.Minute):
		t.Fatal("the caller read no Hello within a minute")
	}
	return farmwire.Hello{}
}

// closes ends the connection before the handshake completes.
func closes(callerEnd net.Conn) { callerEnd.Close() }

// caller handshakes as the caller with token, hands the farm's Hello to hellos and then closes unless it holds.
// A nil hellos closes right after the handshake.
func caller(token []byte, hellos chan<- farmwire.Hello, holds bool) answer {
	return func(callerEnd net.Conn) {
		conn, err := farmwire.Handshake(context.Background(), callerEnd, farmwire.RoleCaller, token, rand.Reader, farmwire.DefaultTiming())
		if err != nil {
			return
		}
		if hellos == nil {
			conn.Close()
			return
		}
		frame, err := conn.Receive()
		var hello farmwire.Hello
		if err == nil && frame.Type == farmwire.FrameHello && json.Unmarshal(frame.Body, &hello) == nil {
			hellos <- hello
		}
		for holds && err == nil {
			_, err = conn.Receive()
		}
		conn.Close()
	}
}

// sendsCandidates answers a dial as a caller with token that sends a candidates frame holding body.
// It reads the farm's Hello before that frame and closes after it.
func sendsCandidates(token []byte, body string) answer {
	return func(callerEnd net.Conn) {
		conn, err := farmwire.Handshake(context.Background(), callerEnd, farmwire.RoleCaller, token, rand.Reader, farmwire.DefaultTiming())
		if err != nil {
			return
		}
		defer conn.Close()
		if _, err := conn.Receive(); err != nil {
			return
		}
		_ = conn.Send(farmwire.Frame{Type: farmwire.FrameCandidates, Body: []byte(body)})
	}
}

// provisions answers a dial as a caller with token that sends request as its Provision once it has read the farm's Hello.
// It then waits for the farm's answer to the Provision, hands it to states unless states is nil, and closes.
func provisions(token []byte, request farmwire.Provision, states chan<- farmwire.ProvisionState) answer {
	return func(callerEnd net.Conn) {
		conn, err := farmwire.Handshake(context.Background(), callerEnd, farmwire.RoleCaller, token, rand.Reader, farmwire.DefaultTiming())
		if err != nil {
			return
		}
		defer conn.Close()
		if _, err := conn.Receive(); err != nil {
			return
		}
		body, err := json.Marshal(request)
		if err != nil {
			return
		}
		if err := conn.Send(farmwire.Frame{Type: farmwire.FrameProvision, Body: body}); err != nil {
			return
		}
		for {
			frame, err := conn.Receive()
			if err != nil {
				return
			}
			if frame.Type != farmwire.FrameProvisionState {
				continue
			}
			var state farmwire.ProvisionState
			if states != nil && json.Unmarshal(frame.Body, &state) == nil {
				states <- state
			}
			return
		}
	}
}

// waitRecorder is an After that records each wait, ends it at once and cancels the run at the wait numbered last.
type waitRecorder struct {
	mu     sync.Mutex
	waits  []time.Duration
	last   int
	cancel context.CancelFunc
}

func (r *waitRecorder) after(d time.Duration) <-chan time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.waits = append(r.waits, d)
	if len(r.waits) >= r.last {
		r.cancel()
		return nil
	}
	ready := make(chan time.Time, 1)
	ready <- time.Time{}
	return ready
}

func (r *waitRecorder) recorded() []time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.waits)
}

// options returns the options of a run over installDir whose clock never advances.
// The run is in the test-only mode, which stands in for the disk mounts of a farm machine.
// Its toolchain parent is installDir, which holds no toolchain directory, and no git or tmux runs on its machine.
// Its policy file approves the kit's peer for the kit's origin.
func options(t *testing.T, installDir string, pairing io.Reader) farmserve.Options {
	t.Helper()
	policy := peerengine.Policy{Peers: []peerengine.PolicyPeer{{
		Name: farmkit.Peer, Hubs: []peerengine.AcceptedHub{{Origin: farmkit.Origin}}, Slots: 3,
	}}}
	temp := t.TempDir()
	return farmserve.Options{
		InstallDir: installDir, Pairing: pairing, StandIns: true, PolicyFile: farmkit.PolicyFile(t, policy),
		ToolchainParent: installDir,
		ToolLines:       func() (string, string) { return "", "" },
		Floors:          farmserve.ToolFloors{Git: "2.43.0", Tmux: "3.4"},
		TempDir:         func() (string, error) { return temp, nil },
		BuildID:         "build-1", Machine: "septim", Slots: 3,
		Timing: farmwire.DefaultTiming(), Backoff: farmserve.DefaultBackoff(),
		Now: func() time.Time { return time.Unix(0, 0) },
	}
}

// storeOnly runs a server that dials nothing and ends at its first wait, so only its pairing store changes.
func storeOnly(t *testing.T, installDir string, pairing io.Reader) error {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opts := options(t, installDir, pairing)
	opts.Dial = pipeDial(map[string][]answer{})
	opts.After = (&waitRecorder{last: 1, cancel: cancel}).after
	return farmserve.Run(ctx, opts)
}

func TestRun(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	for _, tt := range []struct {
		name    string
		pid     string
		wantErr []string
	}{
		{"AHeldLockWhoseHandoffSocketNeverAnswersNamesTheHolder", "4242\n", []string{"pid 4242", "`kill 4242` as the farm user"}},
		{"AHeldLockWithNoPidFileNamesTheLock", "", []string{netdirs.FarmServerLockName, "`kill <pid>` as the farm user"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			held, err := filelock.Acquire(filepath.Join(dir, netdirs.FarmServerLockName))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { held.Release() })
			if tt.pid != "" {
				if err := os.WriteFile(filepath.Join(dir, netdirs.FarmServerPidName), []byte(tt.pid), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			opts := options(t, dir, pairingJSON(t, "hub", tokenOne, 1, "a:1"))
			probed := false
			opts.Probe = func() error {
				probed = true
				return nil
			}
			// Every try at the handoff socket follows the last at once.
			opts.After = func(time.Duration) <-chan time.Time {
				ready := make(chan time.Time, 1)
				ready <- time.Time{}
				return ready
			}

			err = farmserve.Run(context.Background(), opts)

			if !errors.Is(err, farmserve.ErrRunning) {
				t.Fatalf("Run() error = %v; want ErrRunning", err)
			}
			for _, want := range append(tt.wantErr, "handoff socket answered no try") {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Run() error = %q; want it to name %q", err, want)
				}
			}
			if probed {
				t.Error("Run() ran the start probe while another server held the lock; want none")
			}
			if _, err := os.Stat(filepath.Join(dir, netdirs.FarmPairingsDirName)); !os.IsNotExist(err) {
				t.Errorf("pairings directory stat error = %v; want nothing stored beside the running server", err)
			}
		})
	}

	for _, tt := range []struct {
		name    string
		hub     string
		token   []byte
		version int
		// peer is the pairing's peer; empty means the kit's.
		peer    string
		wantErr string
	}{
		{"AShortToken", "hub", []byte{1}, 1, "", "field token"},
		{"AHubNameThatIsAPath", "../hub", tokenOne, 1, "", "field hub"},
		{"APeerNameThatIsAPath", "hub", tokenOne, 1, "..", "field peer"},
		{"AnotherHandshakeVersion", "hub", tokenOne, 2, "", "field handshake_version"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()

			err := storeOnly(t, dir, pairingJSONFromPeer(t, cmp.Or(tt.peer, farmkit.Peer), tt.hub, tt.token, tt.version, "a:1"))

			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Run() error = %v; want a refusal naming %q", err, tt.wantErr)
			}
			if _, err := os.Stat(filepath.Join(dir, netdirs.FarmPairingsDirName)); !os.IsNotExist(err) {
				t.Errorf("pairings directory stat error = %v; want nothing stored", err)
			}
		})
	}

	t.Run("APairingIsStoredPrivatelyAndReplacedByItsHubsNext", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		path := filepath.Join(dir, netdirs.FarmPairingsDirName, farmkit.Peer, "hub.json")

		for _, address := range []string{"first:1", "second:2"} {
			if err := storeOnly(t, dir, pairingJSON(t, "hub", tokenOne, 1, address)); err != nil {
				t.Fatalf("Run() error = %v", err)
			}
		}

		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Errorf("stored pairing mode = %v; want 0600", info.Mode().Perm())
		}
		stored, err := farmwire.DecodePairing(file)
		if err != nil || !slices.Equal(stored.Candidates, []string{"second:2"}) {
			t.Errorf("stored pairing = %+v, %v; want the second pairing", stored, err)
		}
	})

	t.Run("EveryStoredPairingIsDialledAndGreeted", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if err := storeOnly(t, dir, pairingJSON(t, "one", tokenOne, 1, "one:1")); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		hellosOne, hellosTwo := make(chan farmwire.Hello, 1), make(chan farmwire.Hello, 1)
		opts := options(t, dir, pairingJSON(t, "two", tokenTwo, 1, "two:1"))
		opts.Dial = pipeDial(map[string][]answer{
			"one:1": {caller(tokenOne, hellosOne, true)},
			"two:1": {caller(tokenTwo, hellosTwo, true)},
		})
		done := make(chan error, 1)
		go func() { done <- farmserve.Run(ctx, opts) }()

		want := farmwire.Hello{
			BuildID: "build-1", Protocol: farmwire.ProtocolVersion, Slots: 3, Machine: "septim",
			GoVersions: []string{}, Toolchains: []farmwire.Toolchain{}, Packages: []string{},
			Releases: true,
		}
		for hub, hellos := range map[string]chan farmwire.Hello{"one": hellosOne, "two": hellosTwo} {
			if got := awaitHello(t, hellos, done); !reflect.DeepEqual(got, want) {
				t.Errorf("hub %s read Hello %+v; want %+v", hub, got, want)
			}
		}
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run() error = %v; want none once its context ends", err)
		}
	})

	t.Run("AnEndedContextEndsTheWaitForThePairing", func(t *testing.T) {
		t.Parallel()
		silent, writer := io.Pipe()
		t.Cleanup(func() { writer.Close() })
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		err := farmserve.Run(ctx, options(t, t.TempDir(), silent))

		if !errors.Is(err, context.Canceled) {
			t.Errorf("Run() error = %v; want context.Canceled", err)
		}
	})

	for _, tt := range []struct {
		name string
		body string
		want []string
	}{
		{"AReceivedCandidateListIsStored", `{"addresses":["new:1","new:2"]}`, []string{"new:1", "new:2"}},
		{"AnEmptyCandidateListIsIgnored", `{"addresses":[]}`, []string{"a:1"}},
		{"AMalformedCandidateListIsIgnored", `{`, []string{"a:1"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			opts := options(t, dir, pairingJSON(t, "hub", tokenOne, 1, "a:1"))
			opts.Dial = pipeDial(map[string][]answer{"a:1": {sendsCandidates(tokenOne, tt.body)}})
			// The first wait is the redial floor after the connection ends.
			opts.After = (&waitRecorder{last: 1, cancel: cancel}).after

			if err := farmserve.Run(ctx, opts); err != nil {
				t.Fatalf("Run() error = %v", err)
			}

			file, err := os.Open(filepath.Join(dir, netdirs.FarmPairingsDirName, farmkit.Peer, "hub.json"))
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			stored, err := farmwire.DecodePairing(file)
			if err != nil || !slices.Equal(stored.Candidates, tt.want) {
				t.Errorf("stored pairing = %+v, %v; want candidates %q", stored, err, tt.want)
			}
		})
	}

	t.Run("APairingAnEarlierBuildStoredIsRemovedWhileAPairingOfAPeerIsServed", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		pairings := filepath.Join(dir, netdirs.FarmPairingsDirName)
		if err := os.MkdirAll(pairings, 0o700); err != nil {
			t.Fatal(err)
		}
		earlier, err := json.Marshal(farmwire.Pairing{
			Hub: "old", Token: hex.EncodeToString(tokenTwo), SHA256: strings.Repeat("a", 64), HandshakeVersion: 1,
			InstallDir: "/var/lib/lymfarm", Candidates: []string{"old:1"},
		})
		if err != nil {
			t.Fatal(err)
		}
		earlierPath := filepath.Join(pairings, "old.json")
		if err := os.WriteFile(earlierPath, earlier, 0o600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		greeted := make(chan farmwire.Hello, 1)
		opts := options(t, dir, pairingJSON(t, "hub", tokenOne, 1, "a:1"))
		opts.Dial = pipeDial(map[string][]answer{"a:1": {caller(tokenOne, greeted, true)}})
		done := make(chan error, 1)
		go func() { done <- farmserve.Run(ctx, opts) }()

		awaitHello(t, greeted, done)
		cancel()

		if err := <-done; err != nil {
			t.Errorf("Run() error = %v", err)
		}
		if _, err := os.Stat(earlierPath); !os.IsNotExist(err) {
			t.Errorf("earlier build's pairing stat error = %v; want it removed", err)
		}
		if _, err := os.Stat(filepath.Join(pairings, farmkit.Peer, "hub.json")); err != nil {
			t.Errorf("stat of the pairing of the peer = %v; want it stored", err)
		}
	})

	t.Run("AStoredPairingThatCannotBeDecodedLeavesTheOthersServed", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		pairings := filepath.Join(dir, netdirs.FarmPairingsDirName, farmkit.Peer)
		if err := os.MkdirAll(pairings, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pairings, "broken.json"), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		greeted := make(chan farmwire.Hello, 1)
		opts := options(t, dir, pairingJSON(t, "hub", tokenOne, 1, "a:1"))
		opts.Dial = pipeDial(map[string][]answer{"a:1": {caller(tokenOne, greeted, true)}})
		done := make(chan error, 1)
		go func() { done <- farmserve.Run(ctx, opts) }()

		awaitHello(t, greeted, done)
		liveLock := filepath.Join(dir, netdirs.FarmToolchainLiveLockName)
		if sole, ok, err := filelock.TryAcquire(liveLock); err != nil || ok {
			t.Errorf("TryAcquireWriteLock() while serving = ok %v, %v; want the serving Run to hold the live lock shared", ok, err)
			if ok {
				_ = sole.Release()
			}
		}
		cancel()

		if err := <-done; err != nil {
			t.Errorf("Run() error = %v", err)
		}
		sole, ok, err := filelock.TryAcquire(liveLock)
		if err != nil || !ok {
			t.Fatalf("TryAcquireWriteLock() after Run = ok %v, %v; want the live lock released", ok, err)
		}
		_ = sole.Release()
	})

	for _, tt := range []struct {
		name     string
		language farmwire.Language
		version  string
		// liveServer has another live server share the toolchain parent.
		liveServer bool
	}{
		{"AGoStagingDirectoryAnEarlierServerLeftIsRemoved", farmwire.LanguageGo, "go1.99.0", false},
		{"ADotnetStagingDirectoryAnEarlierServerLeftIsRemoved", farmwire.Language("dotnet"), "8.0.100", false},
		{"AStagingDirectoryStaysWhileAnotherLiveServerSharesTheToolchainParent", farmwire.LanguageGo, "go1.99.0", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tt.liveServer {
				live, err := filelock.AcquireShared(filepath.Join(dir, netdirs.FarmToolchainLiveLockName))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = live.Release() })
			}
			toolchains := filepath.Join(dir, netdirs.FarmToolchainDirName(string(tt.language)))
			staging, kept := filepath.Join(toolchains, ".incoming-x"), filepath.Join(toolchains, tt.version)
			for _, made := range []string{staging, kept} {
				if err := os.MkdirAll(made, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(staging, "toolchain.tar"), []byte("partial"), 0o600); err != nil {
				t.Fatal(err)
			}

			if err := storeOnly(t, dir, pairingJSON(t, "hub", tokenOne, 1, "a:1")); err != nil {
				t.Fatalf("Run() error = %v", err)
			}

			if _, err := os.Stat(staging); os.IsNotExist(err) != !tt.liveServer {
				t.Errorf("staging directory stat error = %v; want it removed only with no other live server", err)
			}
			if _, err := os.Stat(kept); err != nil {
				t.Errorf("kept version stat error = %v; want it kept", err)
			}
		})
	}

	t.Run("AnUpdateFileAnEarlierServerLeftIsRemoved", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		leftover := filepath.Join(dir, netdirs.FarmUpdatePrefix+"x")
		if err := os.WriteFile(leftover, []byte("partial"), 0o600); err != nil {
			t.Fatal(err)
		}

		if err := storeOnly(t, dir, pairingJSON(t, "hub", tokenOne, 1, "a:1")); err != nil {
			t.Fatalf("Run() error = %v", err)
		}

		if _, err := os.Stat(leftover); !os.IsNotExist(err) {
			t.Errorf("update file stat error = %v; want it removed", err)
		}
	})

	t.Run("AHelloListsTheKeptToolchainsAndThePackagesTheCallerNamedBefore", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		for _, binary := range []string{
			filepath.Join(dir, netdirs.FarmToolchainDirName("go"), "go1.99.0", "bin", "go"),
			filepath.Join(dir, netdirs.FarmToolchainDirName("dotnet"), "8.0.100", "dotnet"),
		} {
			if err := os.MkdirAll(filepath.Dir(binary), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(binary, []byte("binary"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		second := make(chan farmwire.Hello, 1)
		opts := options(t, dir, pairingJSON(t, "hub", tokenOne, 1, "a:1"))
		opts.DpkgStatus = dpkgRecording
		opts.Dial = pipeDial(map[string][]answer{"a:1": {
			provisions(tokenOne, farmwire.Provision{Packages: []string{"gcc", "jq"}}, nil),
			caller(tokenOne, second, false),
		}})
		// Each connection's end waits out the redial floor; the run ends at the second.
		opts.After = (&waitRecorder{last: 2, cancel: cancel}).after

		if err := farmserve.Run(ctx, opts); err != nil {
			t.Fatalf("Run() error = %v", err)
		}

		got := awaitHello(t, second, nil)
		if want := []string{"go1.99.0"}; !slices.Equal(got.GoVersions, want) {
			t.Errorf("second Hello GoVersions = %q; want %q", got.GoVersions, want)
		}
		wantToolchains := []farmwire.Toolchain{
			{Language: farmwire.LanguageGo, Version: "go1.99.0"},
			{Language: farmwire.Language("dotnet"), Version: "8.0.100"},
		}
		if !slices.Equal(got.Toolchains, wantToolchains) {
			t.Errorf("second Hello Toolchains = %v; want %v", got.Toolchains, wantToolchains)
		}
		if want := []string{"gcc"}; !slices.Equal(got.Packages, want) {
			t.Errorf("second Hello Packages = %q; want %q", got.Packages, want)
		}
	})

	for _, tt := range []struct {
		name      string
		gitLine   string
		wantReady bool
		// wantDown is what a refusal names; empty for a provision that is met.
		wantDown string
	}{
		{"ALackingPackageIsServedWithout", "", true, ""},
		{"AGitBelowTheFloorRefusesTheProvision", "git version 2.40.1", false, "the farm's git fails lym's floor"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			states := make(chan farmwire.ProvisionState, 1)
			opts := options(t, t.TempDir(), pairingJSON(t, "hub", tokenOne, 1, "a:1"))
			// The recorded dpkg status lacks jq, which the server never installs.
			opts.DpkgStatus = dpkgRecording
			opts.ToolLines = func() (string, string) { return tt.gitLine, "" }
			opts.Dial = pipeDial(map[string][]answer{"a:1": {
				provisions(tokenOne, farmwire.Provision{Packages: []string{"jq"}}, states),
			}})
			// The connection's end waits out the redial floor, where the run ends.
			opts.After = (&waitRecorder{last: 1, cancel: cancel}).after

			if err := farmserve.Run(ctx, opts); err != nil {
				t.Fatalf("Run() error = %v", err)
			}

			select {
			case got := <-states:
				if got.Ready != tt.wantReady || !strings.Contains(got.Down, tt.wantDown) || (tt.wantDown == "") != (got.Down == "") {
					t.Errorf("provision state = %+v; want ready %v with a refusal naming %q", got, tt.wantReady, tt.wantDown)
				}
			default:
				t.Error("the caller read no provision state; want one")
			}
		})
	}

	hellos := make(chan farmwire.Hello, 8)
	for _, tt := range []struct {
		name    string
		answers []answer
		// step is how far the clock advances each time it is read.
		step time.Duration
		want []time.Duration
	}{
		{
			"RefusedPassesBackOff", nil, 0,
			[]time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 30 * time.Second, 30 * time.Second},
		},
		{
			"ACompletedHandshakeResetsTheBackoff",
			[]answer{nil, caller(otherToken, nil, false), caller(tokenOne, hellos, false)}, 0,
			[]time.Duration{time.Second, 2 * time.Second, time.Second, time.Second},
		},
		{"AStreamEndingInTheHandshakeFailsThePass", []answer{closes, closes}, 0, []time.Duration{time.Second, 2 * time.Second}},
		{"ALostConnectionWaitsOutTheRedialFloor", []answer{caller(tokenOne, nil, false)}, 0, []time.Duration{time.Second}},
		// Both waits are the backoff of refused passes, so no floor wait came before them.
		{"AConnectionLostPastTheFloorIsRedialledAtOnce", []answer{caller(tokenOne, nil, false)}, 2 * time.Second, []time.Duration{time.Second, 2 * time.Second}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			recorder := &waitRecorder{last: len(tt.want), cancel: cancel}
			opts := options(t, t.TempDir(), pairingJSON(t, "hub", tokenOne, 1, "a:1"))
			opts.Dial = pipeDial(map[string][]answer{"a:1": tt.answers})
			opts.After = recorder.after
			// One dial loop reads the clock, so it needs no lock.
			now := time.Unix(0, 0)
			opts.Now = func() time.Time {
				now = now.Add(tt.step)
				return now
			}

			if err := farmserve.Run(ctx, opts); err != nil {
				t.Fatalf("Run() error = %v", err)
			}

			if got := recorder.recorded(); !slices.Equal(got, tt.want) {
				t.Errorf("waits = %v; want %v", got, tt.want)
			}
		})
	}

	t.Run("AFailedCandidateGivesWayToTheNextInTheSamePass", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		recorder := &waitRecorder{last: 1, cancel: cancel}
		greeted := make(chan farmwire.Hello, 1)
		opts := options(t, t.TempDir(), pairingJSON(t, "hub", tokenOne, 1, "a:1", "b:1"))
		opts.Dial = pipeDial(map[string][]answer{
			"a:1": {caller(otherToken, nil, false)},
			"b:1": {caller(tokenOne, greeted, true)},
		})
		opts.After = recorder.after
		done := make(chan error, 1)
		go func() { done <- farmserve.Run(ctx, opts) }()

		awaitHello(t, greeted, done)
		cancel()

		if err := <-done; err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if got := recorder.recorded(); len(got) != 0 {
			t.Errorf("waits = %v; want none", got)
		}
	})

	t.Run("ALoopbackCandidateIsDialledOnlyAtThePinnedPort", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { listener.Close() })
		// What the listener reads from the connection the farm opened to it: the length before it ended.
		received := make(chan int, 1)
		go func() {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			n, _ := io.Copy(io.Discard, conn)
			received <- int(n)
		}()

		pinned := "127.0.0.1:" + strconv.Itoa(netdirs.PeerPortFirst)
		other := "127.0.0.1:" + strconv.Itoa(netdirs.PeerPortFirst+1)
		named := "localhost:" + strconv.Itoa(netdirs.PeerPortFirst+2)
		resolving := "resolves-to-loopback.test:1"
		greeted := make(chan farmwire.Hello, 1)
		piped := pipeDial(map[string][]answer{pinned: {caller(tokenOne, greeted, true)}})
		var mu sync.Mutex
		var dialled []string
		opts := options(t, t.TempDir(), pairingJSON(t, "hub", tokenOne, 1, other, named, resolving, pinned))
		opts.Dial = func(ctx context.Context, network, address string) (net.Conn, error) {
			mu.Lock()
			dialled = append(dialled, address)
			mu.Unlock()
			if address == resolving {
				return net.Dial("tcp", listener.Addr().String())
			}
			return piped(ctx, network, address)
		}
		opts.After = (&waitRecorder{last: 1, cancel: cancel}).after
		done := make(chan error, 1)
		go func() { done <- farmserve.Run(ctx, opts) }()

		awaitHello(t, greeted, done)
		cancel()

		if err := <-done; err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		if want := []string{resolving, pinned}; !slices.Equal(dialled, want) {
			t.Errorf("dialled = %v; want %v", dialled, want)
		}
		if got := <-received; got != 0 {
			t.Errorf("the resolved loopback connection received %d bytes; want it closed before any", got)
		}
	})

	t.Run("TheDefaultDialNeverConnectsToAnUnpinnedLoopbackPort", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		connected := make(chan struct{})
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			close(connected)
			_, _ = io.Copy(io.Discard, conn)
		}()

		// The trailing dot keeps the name from being a loopback name before the dial, and it resolves to the loopback.
		if _, err := net.DefaultResolver.LookupHost(ctx, "localhost."); err != nil {
			t.Skipf("localhost. does not resolve on this machine: %v", err)
		}
		_, port, err := net.SplitHostPort(listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		opts := options(t, t.TempDir(), pairingJSON(t, "hub", tokenOne, 1, "localhost.:"+port))
		opts.After = (&waitRecorder{last: 1, cancel: cancel}).after

		if err := farmserve.Run(ctx, opts); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
		listener.Close()
		<-finished
		select {
		case <-connected:
			t.Error("the listener accepted a connection; want the default dial to refuse the loopback port before it connects")
		default:
		}
	})
}

func TestDefaultSlots(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	for _, tt := range []struct{ threads, want int }{{1, 1}, {8, 1}, {16, 2}, {24, 3}, {32, 4}} {
		if got := farmserve.DefaultSlots(tt.threads); got != tt.want {
			t.Errorf("DefaultSlots(%d) = %d; want %d", tt.threads, got, tt.want)
		}
	}
}

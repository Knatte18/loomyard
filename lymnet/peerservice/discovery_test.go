// discovery_test.go covers the addresses discovery listens on and the peers it answers, over seams and loopback sockets.
// It covers the end of discovery for a restart once another lym is installed, too.
// It also holds shared test helpers.

package peerservice_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	mathrand "math/rand/v2"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
	"github.com/Knatte18/lymnet/tailnet"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

const (
	trustedSeed = 1
	// waitBound is the longest a test waits for something that must happen, never a pause the test relies on.
	waitBound = 10 * time.Second
)

// machine returns the directories of a machine called name that trusts the release key of trustedSeed.
// It has a policy directory and a peer record that holds the SSH port 2222,
// and it has joined to run tier runs for every linked sender.
func machine(t *testing.T, name string) peerengine.Dirs {
	t.Helper()
	return machineUnder(t, t.TempDir(), name)
}

// machineUnder returns the directories of machine, made under base.
func machineUnder(t *testing.T, base, name string) peerengine.Dirs {
	t.Helper()
	root := filepath.Join(base, name)
	state := filepath.Join(root, "state")
	dirs := peerengine.Dirs{
		Release:        lymrelease.Dirs{State: state, Credential: filepath.Join(state, netdirs.CredentialDirName)},
		State:          state,
		PolicyFile:     filepath.Join(root, "policy", netdirs.FarmPolicyFileName),
		SetupRecordDir: filepath.Join(root, "setup"),
	}
	for _, dir := range []string{dirs.Release.Credential, filepath.Dir(dirs.PolicyFile), filepath.Dir(dirs.RecordPath())} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := lymrelease.StoreKey(dirs.Release, netkit.Signer(trustedSeed)); err != nil {
		t.Fatal(err)
	}
	record, err := json.Marshal(peerengine.Record{SSHPort: "2222", Peers: []peerengine.Peer{}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dirs.RecordPath(), record, 0o644); err != nil {
		t.Fatal(err)
	}
	send := true
	join := peerengine.JoinRequest{Send: &send, FarmFor: &peerengine.FarmFor{All: true}, FarmUser: true}
	if _, err := peerengine.Join(dirs, join); err != nil {
		t.Fatal(err)
	}
	return dirs
}

// reservationHost is the loopback address whose ports stand for the same port at every machine of these tests.
// No machine of these tests takes it.
const reservationHost = "127.0.0.10"

// freePort returns a TCP port that no one listens on at the loopback addresses the machines of these tests take.
// No other call on this host returns the same port before t ends, whichever process makes it,
// so parallel tests and test runs never take a port from each other's machines.
func freePort(t *testing.T) int {
	t.Helper()
	// Linux by default gives a dialling socket a port above this range,
	// so no connection takes the port before its machine binds it.
	const first, count = 20000, 10000
	for range count {
		port := first + mathrand.IntN(count)
		if reservePort(t, port) {
			return port
		}
	}
	t.Fatalf("no free port from %d to %d", first, first+count-1)
	return 0
}

// reservePort reserves port until t ends, and reports false when another test has it reserved.
// It also reports false when port is in use at the loopback address of any machine of these tests.
func reservePort(t *testing.T, port int) bool {
	t.Helper()
	// A child forked while a listener is open holds it until the child runs its program.
	// The port would then still be in use when its machine binds it, so no process forks before the listeners close.
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	reservation, err := net.Listen("tcp", net.JoinHostPort(reservationHost, strconv.Itoa(port)))
	if err != nil {
		return false
	}
	for _, host := range []string{"127.0.0.2", "127.0.0.3", "127.0.0.4"} {
		listener, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
		if err != nil {
			_ = reservation.Close()
			return false
		}
		defer listener.Close()
	}
	t.Cleanup(func() { _ = reservation.Close() })
	return true
}

// node returns an online node of user with the given tags and addresses.
func node(userID int64, tags []string, addresses ...string) tailnet.Node {
	n := tailnet.Node{UserID: userID, Tags: tags, Online: true}
	for _, address := range addresses {
		n.Addresses = append(n.Addresses, netip.MustParseAddr(address))
	}
	return n
}

// wait is one request of a discovery loop for a timer, which the test fires.
type wait struct {
	duration time.Duration
	fire     chan time.Time
}

// fakeAfter is a discovery's After seam: each request waits until the test fires it.
type fakeAfter struct {
	requests chan wait
}

// newFakeAfter returns a fakeAfter with no request recorded.
func newFakeAfter() *fakeAfter {
	return &fakeAfter{requests: make(chan wait, 16)}
}

// After records a request and returns the channel the test fires.
func (f *fakeAfter) After(duration time.Duration) <-chan time.Time {
	fire := make(chan time.Time, 1)
	f.requests <- wait{duration: duration, fire: fire}
	return fire
}

// next returns the loop's next request, and fails the test when the loop makes none.
func (f *fakeAfter) next(t *testing.T) wait {
	t.Helper()
	select {
	case request := <-f.requests:
		return request
	case <-time.After(waitBound):
		t.Fatal("the discovery loop requested no timer")
		return wait{}
	}
}

// hubsOf are hub facts that answer with these hubs.
type hubsOf []peerservice.Hub

func (h hubsOf) Hubs() ([]peerservice.Hub, error) { return h, nil }

// statusResult is one answer of a scripted Status seam.
type statusResult struct {
	status tailnet.Status
	err    error
}

// statusScript answers each read with the next result, and the last result once the others are used.
type statusScript struct {
	mu      sync.Mutex
	results []statusResult
}

// read returns the status and error of the next scripted result.
func (s *statusScript) read(context.Context) (tailnet.Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := s.results[0]
	if len(s.results) > 1 {
		s.results = s.results[1:]
	}
	return result.status, result.err
}

// listenLog is a Listen seam that listens on TCP and remembers every host it was asked for.
type listenLog struct {
	mu    sync.Mutex
	hosts []string
}

// listen records the host of address and returns a TCP listener on address.
func (l *listenLog) listen(ctx context.Context, address string) (net.Listener, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	l.hosts = append(l.hosts, host)
	l.mu.Unlock()
	var config net.ListenConfig
	return config.Listen(ctx, "tcp", address)
}

// asked returns the hosts Listen was asked for, in order.
func (l *listenLog) asked() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.hosts)
}

// run starts the discovery and returns what ends it and waits for that, which the test's end does otherwise.
// A discovery that found its machine not joined has ended of itself, and so may one that ended with an error of ends.
func run(t *testing.T, d *peerservice.Discovery, ends ...error) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()
	stop = sync.OnceFunc(func() {
		cancel()
		err := <-done
		expected := func(end error) bool { return errors.Is(err, end) }
		if err != nil && !expected(peerservice.ErrNotJoined) && !slices.ContainsFunc(ends, expected) {
			t.Errorf("Run() = %v; want nil once its context ends", err)
		}
	})
	t.Cleanup(stop)
	return stop
}

// connect dials remote from the local address.
func connect(t *testing.T, local, remote string) net.Conn {
	t.Helper()
	dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(local)}, Timeout: waitBound}
	conn, err := dialer.Dial("tcp", remote)
	if err != nil {
		t.Fatalf("dial %s from %s: %v", remote, local, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// send sends message as a frame of kind.
func send(t *testing.T, link *farmwire.Conn, kind farmwire.FrameType, message any) {
	t.Helper()
	body, err := json.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	if err := link.Send(farmwire.Frame{Type: kind, Body: body}); err != nil {
		t.Fatalf("send a frame of type %d: %v", kind, err)
	}
}

// sayHello sends a hello that names name and returns the handshake, which holds the answering side's hello.
func sayHello(t *testing.T, conn net.Conn, name string) *farmwire.PeerHandshake {
	t.Helper()
	handshake, err := farmwire.DialPeer(context.Background(), conn, farmwire.PeerHello{Machine: name}, rand.Reader, farmwire.DefaultTiming())
	if err != nil {
		t.Fatalf("DialPeer() = %v; want the answering hello", err)
	}
	return handshake
}

func TestDiscoveryBindsOnlyTheTailnetAddressesItReadAndAnswersOnlyItsOwnUser(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	// start returns a running discovery of machine "alpha" and the seams its test drives.
	start := func(t *testing.T, status func(context.Context) (tailnet.Status, error)) (*peerservice.Discovery, *fakeAfter, *listenLog, int) {
		t.Helper()
		after, listened, port := newFakeAfter(), &listenLog{}, freePort(t)
		d := &peerservice.Discovery{
			Dirs: machine(t, "alpha"), Facts: netkit.StandInHubFacts{Set: "one"}, Machine: "alpha", FarmUser: true,
			Operator: "operator", Status: status, Listen: listened.listen, Port: port, After: after.After,
			Dial: func(context.Context, string) (net.Conn, error) { return nil, errors.New("this test dials no peer") },
		}
		return d, after, listened, port
	}

	t.Run("ListensOnTheStatusAddressesAndRebindsOnAChangedRead", func(t *testing.T) {
		t.Parallel()
		script := &statusScript{results: []statusResult{
			{status: tailnet.Status{Self: node(7, nil, "127.0.0.2", "127.0.0.3")}},
			{status: tailnet.Status{Self: node(7, nil, "127.0.0.4")}},
		}}
		d, after, listened, port := start(t, script.read)
		run(t, d)

		first := after.next(t)
		if first.duration != time.Minute {
			t.Errorf("first wait = %v; want a minute", first.duration)
		}
		if got, want := listened.asked(), []string{"127.0.0.2", "127.0.0.3"}; !slices.Equal(got, want) {
			t.Errorf("addresses listened on = %q; want %q", got, want)
		}
		first.fire <- time.Time{}
		after.next(t)

		if got, want := listened.asked(), []string{"127.0.0.2", "127.0.0.3", "127.0.0.4"}; !slices.Equal(got, want) {
			t.Errorf("addresses listened on after the changed read = %q; want %q", got, want)
		}
		for address, wantOpen := range map[string]bool{"127.0.0.2": false, "127.0.0.3": false, "127.0.0.4": true} {
			conn, err := net.DialTimeout("tcp", net.JoinHostPort(address, strconv.Itoa(port)), waitBound)
			if (err == nil) != wantOpen {
				t.Errorf("dial %s error = %v; want open %v", address, err, wantOpen)
			}
			if err == nil {
				_ = conn.Close()
			}
		}
	})

	t.Run("RunsNoneOnAMachineThatHasNotJoined", func(t *testing.T) {
		t.Parallel()
		script := &statusScript{results: []statusResult{{status: tailnet.Status{Self: node(7, nil, "127.0.0.2")}}}}
		d, _, listened, _ := start(t, script.read)
		if err := os.WriteFile(d.Dirs.RecordPath(), []byte(`{"peers":[]}`), 0o644); err != nil {
			t.Fatal(err)
		}

		err := d.Run(t.Context())

		if !errors.Is(err, peerservice.ErrNotJoined) || len(listened.asked()) != 0 {
			t.Errorf("Run() = %v, listening on %q; want ErrNotJoined and no address", err, listened.asked())
		}
	})

	t.Run("EndsForARestartOnceAnotherLymIsInstalledAndTheRunsItCarriesEnded", func(t *testing.T) {
		t.Parallel()
		script := &statusScript{results: []statusResult{{status: tailnet.Status{Self: node(7, nil, "127.0.0.2")}}}}
		d, after, _, _ := start(t, script.read)
		lym := filepath.Join(t.TempDir(), "lym")
		install := func(content string) (build string) {
			t.Helper()
			if err := os.WriteFile(lym, []byte(content), 0o755); err != nil {
				t.Fatal(err)
			}
			build, err := lymrelease.FileSHA256(lym)
			if err != nil {
				t.Fatal(err)
			}
			return build
		}
		d.Release, d.Build = lymrelease.Machine{Dirs: d.Dirs.Release, Lym: lym}, install("the running lym")
		asked, runless := make(chan struct{}, 1), make(chan struct{})
		var held, resumed, hubResumed atomic.Bool
		d.Facts = hubsOf{{
			Origin: "https://example.invalid/hub.git", Name: "hub",
			HoldRuns: func(ctx context.Context) (func(), error) {
				asked <- struct{}{}
				select {
				case <-runless:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				return func() { hubResumed.Store(true) }, nil
			},
		}}
		d.HoldFarmRuns = func(context.Context) (func(), error) {
			held.Store(true)
			return func() { resumed.Store(true) }, nil
		}
		ended := make(chan error, 1)
		go func() { ended <- d.Run(t.Context()) }()

		first := after.next(t)
		install("another build of lym")
		first.fire <- time.Time{}
		select {
		case <-asked:
		case <-time.After(waitBound):
			t.Fatal("Run() did not have the hub hold its runs")
		}
		select {
		case err := <-ended:
			t.Fatalf("Run() = %v while the hub's hold had not answered; want it to wait", err)
		default:
		}
		close(runless)

		select {
		case err := <-ended:
			if !errors.Is(err, peerservice.ErrInstalled) || !held.Load() || !resumed.Load() || !hubResumed.Load() {
				t.Errorf("Run() = %v, farm runs held %v and resumed %v, hub's runs resumed %v; want ErrInstalled and all",
					err, held.Load(), resumed.Load(), hubResumed.Load())
			}
		case <-time.After(waitBound):
			t.Fatal("Run() did not end once no run was active")
		}
	})

	t.Run("ReadsAgainAfterAFailedReadAndWarnsWhenItCannotWatchForSignals", func(t *testing.T) {
		t.Parallel()
		script := &statusScript{results: []statusResult{
			{err: errors.New("tailscale did not answer")},
			{status: tailnet.Status{Self: node(7, nil, "127.0.0.2")}},
		}}
		d, after, listened, _ := start(t, script.read)
		peersDir := filepath.Dir(d.Dirs.RecordPath())
		// Windows and root watch a directory whatever its mode.
		unwatched := runtime.GOOS != "windows" && os.Geteuid() != 0
		if unwatched {
			// The files in the directory still open, and only a watch or a listing of it is refused.
			if err := os.Chmod(peersDir, 0o300); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(peersDir, 0o700) })
		}
		run(t, d)

		failed := after.next(t)
		if got := warnings.naming(peersDir); unwatched && got != 1 {
			t.Errorf("warnings that name the unwatched peers directory = %d; want 1", got)
		}
		if failed.duration != 10*time.Second {
			t.Errorf("wait after a failed read = %v; want ten seconds", failed.duration)
		}
		if got := listened.asked(); len(got) != 0 {
			t.Errorf("addresses listened on after a failed read = %q; want none", got)
		}
		failed.fire <- time.Time{}
		succeeded := after.next(t)
		if succeeded.duration != time.Minute {
			t.Errorf("wait after a good read = %v; want a minute", succeeded.duration)
		}
		if got, want := listened.asked(), []string{"127.0.0.2"}; !slices.Equal(got, want) {
			t.Errorf("addresses listened on = %q; want %q", got, want)
		}
	})

	for _, tt := range []struct {
		name   string
		result statusResult
	}{
		{"ATaggedMachine", statusResult{status: tailnet.Status{Self: node(7, []string{"tag:server"}, "127.0.0.2")}}},
		{"NoTailscale", statusResult{err: tailnet.ErrNoTailscale}},
		{"NoTailnetAddressYet", statusResult{status: tailnet.Status{Self: node(7, nil)}}},
	} {
		t.Run("ListensOnNothingFor"+tt.name, func(t *testing.T) {
			t.Parallel()
			d, after, listened, _ := start(t, (&statusScript{results: []statusResult{tt.result}}).read)
			run(t, d)

			if first := after.next(t); first.duration != time.Minute {
				t.Errorf("wait = %v; want a minute", first.duration)
			}
			if got := listened.asked(); len(got) != 0 {
				t.Errorf("addresses listened on = %q; want none", got)
			}
		})
	}

	t.Run("InWSLListensOnTheProxyAddressAloneAndAnswersEveryConnection", func(t *testing.T) {
		t.Parallel()
		script := &statusScript{results: []statusResult{{status: tailnet.Status{Self: node(7, nil, "100.64.0.1")}}}}
		d, after, listened, port := start(t, script.read)
		d.HiddenSource = true
		d.WSLAddress = func() (netip.Addr, error) { return netip.MustParseAddr("127.0.0.2"), nil }
		run(t, d)

		after.next(t)
		if got, want := listened.asked(), []string{"127.0.0.2"}; !slices.Equal(got, want) {
			t.Errorf("addresses listened on = %q; want %q", got, want)
		}
		conn := connect(t, "127.0.0.9", net.JoinHostPort("127.0.0.2", strconv.Itoa(port)))
		if hello := sayHello(t, conn, "gamma").Theirs; hello.Machine != "alpha" {
			t.Errorf("answering hello = %+v; want machine alpha", hello)
		}
	})

	script := &statusScript{results: []statusResult{{status: tailnet.Status{
		Self: node(7, nil, "127.0.0.2"),
		Peers: []tailnet.Node{
			node(7, nil, "127.0.0.5"),
			node(8, nil, "127.0.0.6"),
			node(7, []string{"tag:server"}, "127.0.0.7"),
		},
	}}}}
	d, after, _, port := start(t, script.read)
	run(t, d)
	after.next(t)
	for _, tt := range []struct {
		name      string
		local     string
		wantHello bool
	}{
		{"APeerOfItsOwnUserGetsTheHello", "127.0.0.5", true},
		{"APeerOfAnotherUserIsClosedUnanswered", "127.0.0.6", false},
		{"ATaggedPeerOfItsOwnUserIsClosedUnanswered", "127.0.0.7", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			remote := net.JoinHostPort("127.0.0.2", strconv.Itoa(port))
			if tt.wantHello {
				if hello := sayHello(t, connect(t, tt.local, remote), "gamma").Theirs; hello.Machine != "alpha" {
					t.Errorf("answering hello = %+v; want machine alpha", hello)
				}
				return
			}
			dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(tt.local)}, Timeout: waitBound}
			conn, err := dialer.Dial("tcp", remote)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			_ = conn.SetReadDeadline(time.Now().Add(waitBound))
			if n, err := conn.Read(make([]byte, 1)); n != 0 || !errors.Is(err, io.EOF) {
				t.Errorf("Read() = %d bytes, %v; want end-of-file with no byte", n, err)
			}
		})
	}
}

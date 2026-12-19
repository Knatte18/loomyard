// Package farmkit starts a farm listener in the test's process and connects a farm server to it.
// The listener is the real one.
// The server is the built binary the test hands it, started by the function the test hands it.
// The kit also hands tests the recordings of the files the server's start probes read.
// A test that plays one end of a connection reads its frames through Receive, which bounds each read.
package farmkit

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/tempdir"
	"github.com/Knatte18/lymnet/internal/watch"
	"github.com/Knatte18/lymnet/testkit/netkit"
)

// Token is the farm token of every listener ListenerOptions describes.
var Token = bytes.Repeat([]byte{1}, 32)

// SkipInsideFarmRun skips t when it runs inside a farm run, which sets farmwire.RunEnv.
// why says what of the farm run's sandbox keeps the test from judging its code there.
func SkipInsideFarmRun(t testing.TB, why string) {
	t.Helper()
	if os.Getenv(farmwire.RunEnv) != "" {
		t.Skipf("skipped inside a farm run: %s", why)
	}
}

// FreeAddress returns a loopback address that nothing listens on.
func FreeAddress(t testing.TB) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	return address
}

// ShortDir returns a new directory with a short path, removed with the test,
// so a unix socket path below it stays within the system's limit.
func ShortDir(t testing.TB) string {
	t.Helper()
	dir, err := tempdir.Make(os.TempDir(), "k")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// ShortPaths returns listener files short enough for a socket path, under the directories below.
func ShortPaths(t testing.TB, below ...string) farmlisten.Paths {
	t.Helper()
	return farmlisten.NewPaths(filepath.Join(append([]string{ShortDir(t)}, below...)...))
}

// ListenerOptions returns the options of a listener on address that tells its farms to dial candidates.
// Its farms run Go, the go on the farm server's PATH, since a relayed run takes the toolchain the listener provisions.
func ListenerOptions(address string, paths farmlisten.Paths, candidates ...string) farmlisten.Options {
	toolchain := farmwire.Toolchain{Language: farmwire.LanguageGo}
	return farmlisten.Options{
		Addr: address, Token: Token, Paths: paths,
		Toolchain:  toolchain,
		Channels:   []farmlisten.Channel{farmcaller.ProvisionChannel(farmcaller.Provision{Toolchain: toolchain}, netkit.ShippedFarmLanguages())},
		AddrKey:    "gate.farm.listen",
		Candidates: func() []string { return candidates },
		Register:   func() error { return nil },
		Timing:     farmwire.DefaultTiming(),
	}
}

// StartListener runs a listener and returns once it is bound.
// The returned stop ends it and waits for it; cleanup calls it too.
// A listener that ends with an error fails the test.
func StartListener(t testing.TB, opts farmlisten.Options) (stop func()) {
	t.Helper()
	stop, failed := start(t, opts)
	if failed != nil {
		t.Fatalf("Run() of the listener error = %v", failed)
	}
	return stop
}

// start runs a listener and returns once it is bound, or with the error it ended with before that.
// A listener that ends with an error later fails the test.
func start(t testing.TB, opts farmlisten.Options) (stop func(), failed error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var ended error
	go func() {
		defer close(done)
		ended = farmlisten.Run(ctx, opts)
	}()
	stop = sync.OnceFunc(func() {
		cancel()
		<-done
		if ended != nil && failed == nil {
			t.Errorf("Run() of the listener error = %v", ended)
		}
	})
	t.Cleanup(stop)
	// A listener may end before it writes any record, so its end is watched beside the record.
	record, found, held := awaitState(t, opts.Paths, done, func(s farmlisten.State) bool {
		// A record an earlier listener left at the paths names its bind cause, so only this one's counts.
		return s.Address == opts.Addr && s.BindCause == ""
	})
	if held {
		return stop, nil
	}
	select {
	case <-done:
		failed = ended
		return stop, failed
	default:
	}
	t.Fatalf("the listener on %s never bound; last record = %+v, found %v", opts.Addr, record, found)
	return stop, nil
}

// stateWaitBound bounds a wait on a state record; no passing wait comes near it.
const stateWaitBound = time.Minute

// stateBackstop bounds how long a wait on a state record goes without reading it,
// so a replace whose file event the platform dropped still ends the wait.
const stateBackstop = time.Second

// stateWatch wakes a wait on the state record at path.
// It watches the record's directory, or that directory's parent while the directory cannot be watched.
type stateWatch struct {
	path     string
	watcher  *watch.Watcher
	onRecord bool
}

// advance moves the watch as close to the record as the directories present allow.
func (w *stateWatch) advance() {
	if w.onRecord || w.watchRecord() || w.watcher != nil {
		return
	}
	dir := filepath.Dir(w.path)
	parent, err := watch.Watch(filepath.Dir(dir), filepath.Base(dir))
	if err != nil {
		return
	}
	w.watcher = parent
	// The directory may have appeared before its parent's watch opened.
	w.watchRecord()
}

// watchRecord replaces the watch held with one on the record's directory, and reports whether that one opened.
func (w *stateWatch) watchRecord() bool {
	watcher, err := watch.Watch(filepath.Dir(w.path), filepath.Base(w.path))
	if err != nil {
		return false
	}
	w.close()
	w.watcher, w.onRecord = watcher, true
	return true
}

// events returns the channel of the watch held, or nil when none is.
func (w *stateWatch) events() <-chan watch.Event {
	if w.watcher == nil {
		return nil
	}
	return w.watcher.Events()
}

func (w *stateWatch) close() {
	if w.watcher != nil {
		w.watcher.Close()
	}
}

// awaitState reads the state record at paths each time it is replaced, until holds reports true of a record found.
// It returns that record and true, or the last read and false once ended closes or stateWaitBound passes first.
// A nil ended never closes.
// While the record's directory is missing, it wakes as that directory appears in its parent.
// Where neither directory can be watched, it reads the record every five milliseconds instead.
func awaitState(
	t testing.TB, paths farmlisten.Paths, ended <-chan struct{}, holds func(farmlisten.State) bool,
) (record farmlisten.State, found, held bool) {
	t.Helper()
	watched := &stateWatch{path: paths.State}
	defer watched.close()
	deadline := time.Now().Add(stateWaitBound)
	for {
		// The watch opens before the read, so a replace between the two still wakes the wait.
		watched.advance()
		select {
		case <-ended:
			return record, found, false
		default:
		}
		var err error
		record, found, err = farmlisten.ReadState(paths)
		if err != nil {
			t.Fatalf("ReadState() error = %v", err)
		}
		if found && holds(record) {
			return record, true, true
		}
		if time.Now().After(deadline) {
			return record, found, false
		}
		replaced := watched.events()
		if replaced == nil {
			time.Sleep(5 * time.Millisecond)
			continue
		}
		select {
		case <-replaced:
		case <-ended:
		case <-time.After(stateBackstop):
		}
	}
}

// RestartListener runs a listener on the address and files of one that stopped, and returns once it is bound.
// The returned stop ends it and waits for it; cleanup calls it too.
// The record the stopped listener left is removed first, so only the new listener's record counts as bound.
// Another process may hold the address for a moment, so a bind that fails with it in use is tried again for a minute.
func RestartListener(t testing.TB, opts farmlisten.Options) (stop func()) {
	t.Helper()
	if err := os.Remove(opts.Paths.State); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Minute)
	for {
		stop, failed := start(t, opts)
		if failed == nil {
			return stop
		}
		if !errors.Is(failed, syscall.EADDRINUSE) || time.Now().After(deadline) {
			t.Fatalf("Run() of the listener error = %v", failed)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// WaitState reads the state record each time the listener replaces it, until it satisfies holds, and returns it.
// A wait past a minute fails the test.
func WaitState(t testing.TB, paths farmlisten.Paths, holds func(farmlisten.State) bool) farmlisten.State {
	t.Helper()
	record, found, held := awaitState(t, paths, nil, holds)
	if !held {
		t.Fatalf("state never held what the test waits for; last = %+v, found %v", record, found)
	}
	return record
}

// Pairing returns what a farm server installed in installDir reads to pair with a caller of token at candidates.
// It names Peer and Origin, which the policy ProbeFlags names approves, and FarmPeer as the farm machine.
func Pairing(t testing.TB, token []byte, installDir string, candidates ...string) []byte {
	t.Helper()
	pairing, err := json.Marshal(farmwire.Pairing{
		Hub: "hub", Token: hex.EncodeToString(token), SHA256: strings.Repeat("a", 64),
		HandshakeVersion: farmwire.HandshakeVersion, InstallDir: installDir, Candidates: candidates,
		Peer: Peer, Origin: Origin, Farm: FarmPeer,
	})
	if err != nil {
		t.Fatal(err)
	}
	return pairing
}

// Handoff returns what a farm entry's start reads on stdin: Pairing's value under the current handshake version.
func Handoff(t testing.TB, token []byte, installDir string, candidates ...string) []byte {
	t.Helper()
	var pairing farmwire.Pairing
	if err := json.Unmarshal(Pairing(t, token, installDir, candidates...), &pairing); err != nil {
		t.Fatal(err)
	}
	handoff, err := json.Marshal(farmwire.Handoff{HandshakeVersion: farmwire.HandshakeVersion, Pairing: pairing})
	if err != nil {
		t.Fatal(err)
	}
	return handoff
}

// StartOnFreePort runs a listener of the files at paths on a free loopback port.
// Once it is bound, it returns the listener's options and a stop that ends it and waits for it; cleanup calls it too.
// Each of configure changes the options before it starts.
// Another socket may take a free port before the listener binds it, so such a failed bind draws a new one.
func StartOnFreePort(
	t testing.TB, paths farmlisten.Paths, configure ...func(*farmlisten.Options),
) (farmlisten.Options, func()) {
	t.Helper()
	return StartOnAddressFrom(t, FreeAddress, paths, configure...)
}

// StartOnAddressFrom runs a listener of the files at paths on an address that draw returns.
// draw returns an address nothing listens on, such as one of a port range the test keeps to.
// Once it is bound, it returns the listener's options and a stop that ends it and waits for it; cleanup calls it too.
// Each of configure changes the options before it starts.
// Another socket may take a drawn address before the listener binds it, so such a failed bind draws a new one.
func StartOnAddressFrom(
	t testing.TB, draw func(testing.TB) string, paths farmlisten.Paths, configure ...func(*farmlisten.Options),
) (farmlisten.Options, func()) {
	t.Helper()
	for attempt := 1; ; attempt++ {
		opts := ListenerOptions(draw(t), paths)
		for _, change := range configure {
			change(&opts)
		}
		stop, failed := start(t, opts)
		if failed == nil {
			return opts, stop
		}
		if attempt == 5 || !errors.Is(failed, syscall.EADDRINUSE) {
			t.Fatalf("Run() of the listener error = %v", failed)
		}
	}
}

// Farm is a listener with a farm server connected to it.
type Farm[P any] struct {
	// Paths are the listener's files.
	Paths farmlisten.Paths
	// Server is what starting the server returned.
	Server P
	// TestRoot is the server's test root, below which it keeps its runs.
	TestRoot string
	// PolicyFile is the policy file the server reads, whose peer caps set its pool.
	PolicyFile string
}

// ProcessesNaming returns the pids of the live processes whose arguments contain marker.
// The pids are those the test's process table holds.
// A farm run's commands see their own process ids, which the test's table does not share,
// so a test finds a command by a marker it put in the command line, such as the path of a file the command writes.
func ProcessesNaming(t testing.TB, marker string) []int {
	t.Helper()
	return ProcessesWhere(t, func(argv []string) bool {
		return strings.Contains(strings.Join(argv, "\x00"), marker)
	})
}

// ProcessesWhere returns the pids of the live processes whose arguments holds reports true for.
// The pids are those the test's process table holds.
// A process that ended since the listing, or has no arguments to read, is left out.
func ProcessesWhere(t testing.TB, holds func(argv []string) bool) []int {
	t.Helper()
	files, err := filepath.Glob("/proc/[0-9]*/cmdline")
	if err != nil {
		t.Fatal(err)
	}
	var pids []int
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil || len(data) == 0 {
			continue
		}
		if !holds(strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")) {
			continue
		}
		if pid, err := strconv.Atoi(filepath.Base(filepath.Dir(file))); err == nil {
			pids = append(pids, pid)
		}
	}
	return pids
}

// ConnectFarm starts a listener and a farm server of slots run slots, and returns once the listener holds the server.
// The pool is slots because the policy file, which Farm names, caps Peer at slots.
// serve starts the built server binary.
// binary is installed in a directory of its own, which becomes the server's install directory.
// The server runs in the test mode, with the start probes ProbeFlagsWithPolicy names.
// Each of configure changes the listener's options before it starts.
// The server's stderr is logged when the test fails.
func ConnectFarm[P any](
	t testing.TB, binary string, slots int, serve func(testing.TB, []string, []byte, io.Writer) P,
	configure ...func(*farmlisten.Options),
) Farm[P] {
	t.Helper()
	opts, _ := StartOnFreePort(t, ShortPaths(t), configure...)
	testRoot, err := filepath.EvalSymlinks(ShortDir(t))
	if err != nil {
		t.Fatal(err)
	}
	stderr := &bytes.Buffer{}
	// Registered before the start, so it runs once the server has ended and nothing writes the buffer.
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("farm server stderr:\n%s", stderr)
		}
	})
	policyFile := PolicyFile(t, PeerPolicy(slots))
	argv := append([]string{binary, farmwire.FarmCommand, farmwire.ServeMode, "-test-root", testRoot}, ProbeFlagsWithPolicy(t, policyFile)...)
	server := serve(t, argv, Pairing(t, Token, filepath.Dir(binary), opts.Addr), stderr)
	WaitState(t, opts.Paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })
	return Farm[P]{Paths: opts.Paths, Server: server, TestRoot: testRoot, PolicyFile: policyFile}
}

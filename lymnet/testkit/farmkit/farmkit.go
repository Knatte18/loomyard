// Package farmkit starts a farm listener in the test's process and connects a farm server to it.
// The listener is the real one.
// The server is the built binary the test hands it, started by the function the test hands it.
// Carry stands in for the two peer services between them, with no link and no encryption.
// The kit also hands tests the recordings of the files the server's start probes read.
// A test that plays one end of a connection reads its frames through Receive, which bounds each read.
package farmkit

import (
	"bytes"
	"context"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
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

// ListenerOptions returns the options of a listener of the files at paths.
// Its farms run Go, the go on the farm server's PATH, since a relayed run takes the toolchain the listener provisions.
func ListenerOptions(paths farmlisten.Paths) farmlisten.Options {
	toolchain := farmwire.Toolchain{Language: farmwire.LanguageGo}
	return farmlisten.Options{
		Token: Token, Paths: paths,
		Toolchain: toolchain,
		Channels:  []farmlisten.Channel{farmcaller.ProvisionChannel(farmcaller.Provision{Toolchain: toolchain}, netkit.ShippedFarmLanguages())},
		Register:  func() error { return nil },
		Timing:    farmwire.DefaultTiming(),
	}
}

// Listen runs a listener of the files at paths under ListenerOptions, each of configure applied to them.
// Once it is bound, it returns those options and a stop that ends it and waits for it; cleanup calls it too.
func Listen(t testing.TB, paths farmlisten.Paths, configure ...func(*farmlisten.Options)) (farmlisten.Options, func()) {
	t.Helper()
	opts := ListenerOptions(paths)
	for _, change := range configure {
		change(&opts)
	}
	return opts, StartListener(t, opts)
}

// StartListener runs a listener and returns once it is bound, also over the files of one that stopped.
// The returned stop ends it and waits for it; cleanup calls it too.
// A listener that ends with an error fails the test.
func StartListener(t testing.TB, opts farmlisten.Options) (stop func()) {
	t.Helper()
	began := time.Now()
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
		if ended != nil {
			t.Errorf("Run() of the listener error = %v", ended)
		}
	})
	t.Cleanup(stop)
	// A listener may end before it writes any record, so its end is watched beside the record.
	record, found, held := awaitState(t, opts.Paths, done, func(s farmlisten.State) bool {
		// An earlier listener may have left a record at the paths, so only one written since the start counts.
		return !s.Started.Before(began) && s.BindCause == ""
	})
	if !held {
		t.Fatalf("the listener of %s never bound; last record = %+v, found %v", opts.Paths.State, record, found)
	}
	return stop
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

// Pairing returns what a farm server needs to serve a listener of token.
// It names Peer and Origin, which the policy ProbeFlags names admits, and FarmPeer as the farm machine.
func Pairing(token []byte) farmwire.Pairing {
	return farmwire.Pairing{
		Hub: "hub", Token: hex.EncodeToString(token), HandshakeVersion: farmwire.HandshakeVersion,
		Peer: Peer, Origin: Origin, Farm: FarmPeer,
	}
}

// StatusDir returns the status directory of a farm server whose test root is testRoot, which holds its socket.
func StatusDir(testRoot string) string {
	return filepath.Join(testRoot, "status")
}

// Farm is a listener with a farm server connected to it.
type Farm[P any] struct {
	// Paths are the listener's files.
	Paths farmlisten.Paths
	// Server is what starting the server returned.
	Server P
	// StopCarrying ends the connection between the two, and opens no other.
	StopCarrying func()
	// TestRoot is the server's test root, below which it keeps its runs.
	TestRoot string
	// PolicyFile is the policy file the server reads, which sets its pool.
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
// The pool is slots because the policy file, which Farm names, states a pool of slots.
// serve starts the built server binary.
// server returns the end that reaches the farm server whose socket lies in the status directory it is given.
// binary is installed in a directory of its own, which becomes the server's install directory.
// The server runs in the test mode, with the start probes ProbeFlagsWithPolicy names.
// Each of configure changes the listener's options before it starts.
// The server's stderr is logged when the test fails.
func ConnectFarm[P any](
	t testing.TB, binary string, slots int, serve func(testing.TB, []string, io.Writer) P, server func(statusDir string) FarmEnd,
	configure ...func(*farmlisten.Options),
) Farm[P] {
	t.Helper()
	opts, _ := Listen(t, ShortPaths(t), configure...)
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
	started := serve(t, argv, stderr)
	stop := Carry(t, opts.Paths.Farms, server(StatusDir(testRoot)), Pairing(opts.Token))
	WaitState(t, opts.Paths, func(s farmlisten.State) bool { return len(s.Farms) == 1 })
	return Farm[P]{Paths: opts.Paths, Server: started, StopCarrying: stop, TestRoot: testRoot, PolicyFile: policyFile}
}

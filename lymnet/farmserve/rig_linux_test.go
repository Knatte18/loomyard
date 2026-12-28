// rig_linux_test.go holds the helpers that drive an installed farm server.
// They start it, lease from it, start its runs and wait for what the runs leave behind.

package farmserve

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/farmstart"
)

// sessionDeadline bounds a wait of a test that hangs; no passing wait comes near it.
const sessionDeadline = time.Minute

// plentiful reads a free space no bound is near.
func plentiful() (int64, error) { return 1 << 20, nil }

// atOnce returns a wait that is over at once, for use as an After.
func atOnce(time.Duration) <-chan time.Time {
	fired := make(chan time.Time, 1)
	fired <- time.Time{}
	return fired
}

// startedAs returns a match of the processes whose first argument is argv0.
func startedAs(argv0 string) func(argv []string) bool {
	return func(argv []string) bool { return argv[0] == argv0 }
}

// waitUntil waits until done holds, failing the test past the session deadline.
func waitUntil(t testing.TB, what string, done func() bool) {
	t.Helper()
	deadline := time.After(sessionDeadline)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for !done() {
		select {
		case <-deadline:
			t.Fatalf("%s did not happen", what)
		case <-tick.C:
		}
	}
}

// checkGone checks that each process whose pid the file lists has ended.
func checkGone(t *testing.T, pidFile string, want int) {
	t.Helper()
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pids := strings.Fields(string(data))
	if len(pids) != want {
		t.Fatalf("pids = %q; want %d", pids, want)
	}
	for _, field := range pids {
		pid, err := strconv.Atoi(field)
		if err != nil {
			t.Fatal(err)
		}
		if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
			t.Errorf("signal 0 to process %d = %v; want it ended", pid, err)
		}
	}
}

var (
	askLease  = farmkit.AskLease
	waitState = farmkit.WaitState
)

// startedFarm is a listener with an installed farm server connected to it.
type startedFarm = farmkit.Farm[*exec.Cmd]

// serverAt returns the end that hands farm connections to the server whose status directory is statusDir.
func serverAt(statusDir string) farmkit.FarmEnd {
	return FarmServer{StatusDirs: []string{statusDir}}
}

// startFarm starts a listener and an installed farm server of slots run slots.
func startFarm(t *testing.T, slots int, configure ...func(*farmlisten.Options)) startedFarm {
	t.Helper()
	return farmkit.ConnectFarm(t, farmstart.Install(t), slots, farmstart.StartFarm, serverAt, configure...)
}

// newMarksDir returns a new directory, with no symlink in its path, for files a farm command writes for its test.
// A runner that is told to leave it writable does so on any file system.
func newMarksDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// startMarkedFarm starts a farm as startFarm does, and returns it with a directory its runs can write in for the test.
func startMarkedFarm(t *testing.T, slots int, configure ...func(*farmlisten.Options)) (farm startedFarm, marks string) {
	t.Helper()
	marks = newMarksDir(t)
	serve := func(tb testing.TB, argv []string, stderr io.Writer) *exec.Cmd {
		return farmstart.StartFarm(tb, append(argv, "-test-writable", marks), stderr)
	}
	return farmkit.ConnectFarm(t, farmstart.Install(t), slots, serve, serverAt, configure...), marks
}

// lose kills the farm server and waits until the listener has dropped it and its queue report.
func lose(t *testing.T, farm startedFarm) {
	t.Helper()
	if err := syscall.Kill(-farm.Server.Process.Pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	waitState(t, farm.Paths, func(s farmlisten.State) bool { return len(s.Farms) == 0 && s.Queue == nil })
}

// ranLease is what one FarmLease.Run call returned.
type ranLease struct {
	result farmwire.RunResult
	ok     bool
	err    error
}

// runLease runs the shell line under lease over the tree that tree writes, and returns the outcome to come.
func runLease(lease *farmlisten.FarmLease, line string, tree func(io.Writer) error, output io.Writer) <-chan ranLease {
	request := farmwire.RunRequest{
		Tier: "unit", Commands: []farmwire.TierCommand{{Line: line, Dir: lease.Answer().Tree}},
		TimeoutSeconds: 600, GraceSeconds: 5, PipeWaitDelay: 5 * time.Second,
	}
	outcome := make(chan ranLease, 1)
	go func() {
		result, ok, err := lease.Run(context.Background(), request, tree, output)
		outcome <- ranLease{result, ok, err}
	}()
	return outcome
}

// resultsOutput is a run output that records the results chunks it receives, and discards the run's text.
type resultsOutput struct {
	chunks []farmwire.ResultsChunk
}

// Write implements io.Writer.
func (o *resultsOutput) Write(p []byte) (int, error) { return len(p), nil }

// ReceiveResults implements farmlisten.FarmResultsReceiver.
func (o *resultsOutput) ReceiveResults(chunk farmwire.ResultsChunk) error {
	o.chunks = append(o.chunks, chunk)
	return nil
}

// runResultsLease runs under lease a command that writes written bytes to the JUnit results file,
// and returns the outcome to come.
// It asks for the file when asks is set.
func runResultsLease(lease *farmlisten.FarmLease, asks bool, written int, output io.Writer) <-chan ranLease {
	line := "head -c " + strconv.Itoa(written) + ` /dev/zero | tr '\0' x > "$` + farmwire.JUnitFileEnv + `"`
	request := farmwire.RunRequest{
		Tier: "unit", Commands: []farmwire.TierCommand{{Line: line, Dir: lease.Answer().Tree}},
		TimeoutSeconds: 600, GraceSeconds: 5, PipeWaitDelay: 5 * time.Second,
	}
	if asks {
		request.ResultsFormat = farmwire.ResultsJUnit
	}
	outcome := make(chan ranLease, 1)
	go func() {
		result, ok, err := lease.Run(context.Background(), request, farmkit.NoTree, output)
		outcome <- ranLease{result, ok, err}
	}()
	return outcome
}

// requireRefusal fails the test unless err is a farm refusal that names want.
func requireRefusal(t *testing.T, err error, want string) {
	t.Helper()
	if reason := farmkit.RefusalReason(err); !strings.Contains(reason, want) {
		t.Errorf("error = %v; want a farm refusal that names %q", err, want)
	}
}

// awaitFile waits for a file at path that holds a line, which a farm command writes, and returns it trimmed.
func awaitFile(t *testing.T, path string) string {
	t.Helper()
	var data []byte
	waitUntil(t, "a line in "+path, func() bool {
		data, _ = os.ReadFile(path)
		return bytes.HasSuffix(data, []byte("\n"))
	})
	return strings.TrimSpace(string(data))
}

// holds returns a match of the states whose last queue report names held runs that hold slots
// and queued ones that wait.
func holds(held, queued int) func(farmlisten.State) bool {
	return func(s farmlisten.State) bool {
		return s.Queue != nil && len(s.Queue.Holders) == held && len(s.Queue.Queued) == queued
	}
}

// waitForRelease returns a shell piece that writes to started and then waits for a file at release.
func waitForRelease(started, release string) string {
	return "echo up > '" + started + "'; while [ ! -e '" + release + "' ]; do sleep 0.05; done"
}

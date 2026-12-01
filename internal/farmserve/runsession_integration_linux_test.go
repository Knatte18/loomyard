// runsession_integration_linux_test.go drives run sessions, with the built farm server or a script as their runner,
// and the runs of a built farm server that a listener holds.

package farmserve

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// sessionDeadline bounds a wait of a test that hangs; no passing wait comes near it.
const sessionDeadline = time.Minute

// plentiful reads a free space no bound is near.
func plentiful() (int64, error) { return 1 << 20, nil }

// atOnce is an After whose waits are over at once.
func atOnce(time.Duration) <-chan time.Time {
	fired := make(chan time.Time, 1)
	fired <- time.Time{}
	return fired
}

// leasedSession is a session whose run holds the one slot of a scheduler.
type leasedSession struct {
	*runSession
	sched *scheduler
}

// newLeasedSession returns a session of runner in a new run directory.
func newLeasedSession(t *testing.T, runner string) leasedSession {
	t.Helper()
	dir, err := (&ramRoot{dir: t.TempDir()}).newRun()
	if err != nil {
		t.Fatal(err)
	}
	sched := newScheduler(1, func() (int64, error) { return 1 << 20, nil }, time.Now)
	sched.request("hub", farmwire.LeaseRequest{RunID: 1}, func(farmwire.LeaseAnswer) {})
	return leasedSession{
		runSession: &runSession{
			dir: dir, runner: runner, output: io.Discard, freeMB: plentiful, after: atOnce,
			release: func() { sched.release("hub", 1) },
		},
		sched: sched,
	}
}

// requestOf returns the request of one command with line in the tree of the session.
func (s leasedSession) requestOf(line string) farmwire.RunRequest {
	return commandRequest(filepath.Join(s.dir.path, lymdirs.FarmRunTreeName), line)
}

// commandRequest returns the request of one command with line in tree, with short bounds.
func commandRequest(tree, line string) farmwire.RunRequest {
	return farmwire.RunRequest{
		Tier:           "tier1",
		Commands:       []farmwire.TierCommand{{Line: line, Dir: tree}},
		PipeWaitDelay:  100 * time.Millisecond,
		TimeoutSeconds: 1,
		GraceSeconds:   2,
	}
}

// ended is what one call of run returned.
type ended struct {
	result farmwire.RunResult
	ok     bool
}

// runWithin runs request over tree and returns what run returned, failing the test past deadline.
func (s leasedSession) runWithin(t *testing.T, ctx context.Context, deadline time.Duration, request farmwire.RunRequest, tree io.Reader) ended {
	t.Helper()
	returned := make(chan ended, 1)
	go func() {
		result, ok := s.run(ctx, request, tree)
		returned <- ended{result, ok}
	}()
	select {
	case got := <-returned:
		return got
	case <-time.After(deadline):
		t.Fatalf("run did not return within %s", deadline)
	}
	return ended{}
}

// checkCleanedUp checks that the run directory is gone and the run's slot free.
func (s leasedSession) checkCleanedUp(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(s.dir.path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat of the run directory = %v; want it removed", err)
	}
	if held := s.sched.report().Holders; len(held) != 0 {
		t.Errorf("holders = %+v; want the slot released", held)
	}
}

// tarOf returns a tar stream of entries, a regular one holding "new".
func tarOf(t *testing.T, entries ...tar.Header) *bytes.Reader {
	t.Helper()
	var stream bytes.Buffer
	writer := tar.NewWriter(&stream)
	for _, header := range entries {
		header.Mode = 0o644
		content := ""
		if header.Typeflag == tar.TypeReg {
			content = "new"
		}
		header.Size = int64(len(content))
		if err := writer.WriteHeader(&header); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(writer, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(stream.Bytes())
}

// scriptRunner writes a shell script of body as a runner binary and returns its path.
func scriptRunner(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "runner.sh")
	// No process forks while the file is open for writing, or the script's start could find it busy.
	syscall.ForkLock.RLock()
	err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// strayingSleep is a script piece that starts a sleep and waits until it leads a process group of its own.
const strayingSleep = `setsid sleep 600 &
until [ "$(cut -d' ' -f5 /proc/$!/stat)" = "$!" ]; do :; done
`

// waitUntil polls done until it holds, failing the test past the session deadline.
func waitUntil(t *testing.T, what string, done func() bool) {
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

// checkGone waits for each process whose pid the file lists to be gone.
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
		waitUntil(t, "the end of process "+field, func() bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) })
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestRunSession(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	bin := lymbin.BuildFarm(t)

	outside := func(t *testing.T) (dir, file string) {
		t.Helper()
		dir = t.TempDir()
		file = filepath.Join(t.TempDir(), "kept")
		if err := os.WriteFile(file, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
		return dir, file
	}
	for _, tt := range []struct {
		name    string
		entries func(outsideDir, outsideFile string) []tar.Header
	}{
		{"APathThatLeavesTheTree", func(string, string) []tar.Header {
			return []tar.Header{{Typeflag: tar.TypeReg, Name: "../escape"}}
		}},
		{"AFileBelowASymlink", func(dir, _ string) []tar.Header {
			return []tar.Header{{Typeflag: tar.TypeSymlink, Name: "link", Linkname: dir}, {Typeflag: tar.TypeReg, Name: "link/file"}}
		}},
		{"AFileOverASymlink", func(_, file string) []tar.Header {
			return []tar.Header{{Typeflag: tar.TypeSymlink, Name: "link", Linkname: file}, {Typeflag: tar.TypeReg, Name: "link"}}
		}},
		{"AHardLink", func(_, file string) []tar.Header {
			return []tar.Header{{Typeflag: tar.TypeLink, Name: "hard", Linkname: file}}
		}},
		{"AGitComponent", func(_, file string) []tar.Header {
			return []tar.Header{{Typeflag: tar.TypeSymlink, Name: ".git/info/exclude", Linkname: file}}
		}},
	} {
		t.Run("RefusedTree_"+tt.name, func(t *testing.T) {
			t.Parallel()
			outsideDir, outsideFile := outside(t)
			started := filepath.Join(t.TempDir(), "started")
			session := newLeasedSession(t, scriptRunner(t, "touch "+started))
			var beside []string
			// The run directory is removed afterwards, so what lies beside the tree is listed as the unpack ends.
			session.unpack = func(stream io.Reader, dir string) error {
				err := unpackTar(stream, dir)
				entries, listErr := os.ReadDir(filepath.Dir(dir))
				for _, entry := range entries {
					beside = append(beside, entry.Name())
				}
				return errors.Join(err, listErr)
			}

			got := session.runWithin(t, context.Background(), sessionDeadline,
				session.requestOf("true"), tarOf(t, tt.entries(outsideDir, outsideFile)...))

			if got.ok || exists(started) {
				t.Errorf("run = %+v, runner started %v; want no result and no runner", got, exists(started))
			}
			want := []string{lymdirs.FarmRunHomeName, lymdirs.FarmRunPoolName, lymdirs.FarmRunTmpName, lymdirs.FarmRunTreeName}
			slices.Sort(want)
			if !slices.Equal(beside, want) {
				t.Errorf("run directory entries = %q; want %q", beside, want)
			}
			if entries, err := os.ReadDir(outsideDir); err != nil || len(entries) != 0 {
				t.Errorf("outside directory = %v, %v; want it empty", entries, err)
			}
			if content, err := os.ReadFile(outsideFile); err != nil || string(content) != "old" {
				t.Errorf("outside file = %q, %v; want it unchanged", content, err)
			}
			session.checkCleanedUp(t)
		})
	}

	t.Run("ASpoolThatCannotBeWrittenEndsTheRun", func(t *testing.T) {
		t.Parallel()
		started := filepath.Join(t.TempDir(), "started")
		session := newLeasedSession(t, scriptRunner(t, "touch "+started))
		tree := newSpool(filepath.Join(t.TempDir(), spoolName))
		// A closed file takes no write.
		if err := tree.file.Close(); err != nil {
			t.Fatal(err)
		}
		tree.receive(farmwire.Frame{Type: farmwire.FrameRunData, Body: []byte("part of a tree")})

		got := session.runWithin(t, context.Background(), sessionDeadline, session.requestOf("true"), tree)

		if got.ok || exists(started) {
			t.Errorf("run = %+v, runner started %v; want no result and no runner", got, exists(started))
		}
		session.checkCleanedUp(t)
	})

	t.Run("AnEscapedProcessHoldingTheResultPipeDoesNotHoldTheRun", func(t *testing.T) {
		t.Parallel()
		pidFile := filepath.Join(t.TempDir(), "pid")
		// The sleep clears its environment and leads a group of its own, so neither kill reaches it.
		session := newLeasedSession(t, scriptRunner(t, `env -i setsid sleep 600 >/dev/null 2>&1 &
until [ "$(cut -d' ' -f5 /proc/$!/stat)" = "$!" ]; do :; done
echo $! >`+pidFile+`
printf '{"started":true}' >&3`))
		t.Cleanup(func() {
			data, err := os.ReadFile(pidFile)
			if err != nil {
				return
			}
			if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		})

		got := session.runWithin(t, context.Background(), sessionDeadline, session.requestOf("true"), tarOf(t))

		if !got.ok || !got.result.Started {
			t.Errorf("run = %+v; want the result the runner wrote", got)
		}
		session.checkCleanedUp(t)
	})

	t.Run("AnOversizedResultEndsTheRunWithNoResult", func(t *testing.T) {
		t.Parallel()
		checkOversizedResultIsDropped(t, bin)
	})

	t.Run("ACancelEndsTheWaitForTheTree", func(t *testing.T) {
		t.Parallel()
		started := filepath.Join(t.TempDir(), "started")
		session := newLeasedSession(t, scriptRunner(t, "touch "+started))
		tree, writer := io.Pipe()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			// The write returns once the unpack reads the pipe.
			if _, err := writer.Write([]byte{0}); err == nil {
				cancel()
			}
		}()

		got := session.runWithin(t, ctx, sessionDeadline, session.requestOf("true"), tree)

		if got.ok || exists(started) {
			t.Errorf("run = %+v, runner started %v; want no result and no runner", got, exists(started))
		}
		session.checkCleanedUp(t)
	})

	t.Run("TheRunnersTimeoutIsInItsResult", func(t *testing.T) {
		t.Parallel()
		session := newLeasedSession(t, bin)
		session.overdueAfter = func(time.Duration) <-chan time.Time { return nil }

		got := session.runWithin(t, context.Background(), sessionDeadline, session.requestOf("sleep 600"), tarOf(t))

		if !got.ok || !got.result.TimedOut {
			t.Errorf("run = %+v; want a result with the timeout flag", got)
		}
		session.checkCleanedUp(t)
	})

	for _, tt := range []struct {
		name string
		// script writes the pids of its processes to the file it is given.
		script func(pidFile string) string
		pids   int
	}{
		{"AnOverdueRunnerThatIgnoresItsEndIsKilled", func(pidFile string) string {
			return "trap '' TERM\n" + strayingSleep + "echo $! $$ >" + pidFile + "\nexec sleep 600"
		}, 2},
		{"ACrashedRunnersStrayProcessIsKilled", func(pidFile string) string {
			return strayingSleep + "echo $! >" + pidFile + "\nkill -9 $$"
		}, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pidFile := filepath.Join(t.TempDir(), "pids")
			session := newLeasedSession(t, scriptRunner(t, tt.script(pidFile)))

			got := session.runWithin(t, context.Background(), sessionDeadline, session.requestOf("true"), tarOf(t))

			if got.ok {
				t.Errorf("run = %+v; want no result", got)
			}
			checkGone(t, pidFile, tt.pids)
			session.checkCleanedUp(t)
		})
	}

	for _, tt := range []struct {
		name    string
		free    int64
		wantLow bool
	}{
		{"APassingCommandGivesItsResult", 1 << 20, false},
		{"ShortFreeSpaceDuringTheRunIsFlagged", 100, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			session := newLeasedSession(t, bin)
			session.freeMB = func() (int64, error) { return tt.free, nil }
			request := session.requestOf("true")
			request.TimeoutSeconds, request.GraceSeconds = 60, 60

			got := session.runWithin(t, context.Background(), sessionDeadline, request, tarOf(t))

			if !got.ok || !got.result.Started || got.result.ExitCode != 0 || got.result.LowFreeSpace != tt.wantLow {
				t.Errorf("run = %+v; want exit 0 with the low-free-space flag %v", got, tt.wantLow)
			}
			session.checkCleanedUp(t)
		})
	}

	t.Run("ACancelClosesTheRunnersInput", func(t *testing.T) {
		t.Parallel()
		marker := filepath.Join(t.TempDir(), "marker")
		session := newLeasedSession(t, bin)
		request := session.requestOf("touch " + marker + "; sleep 600")
		// The grace outlasts the deadline below, so only the closed input can end the runner in time.
		request.TimeoutSeconds, request.GraceSeconds = 60, 60
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		returned := make(chan ended, 1)
		tree := tarOf(t)
		go func() {
			result, ok := session.run(ctx, request, tree)
			returned <- ended{result, ok}
		}()
		waitUntil(t, "the command's start", func() bool { return exists(marker) })

		cancel()

		select {
		case got := <-returned:
			if got.ok {
				t.Errorf("run = %+v; want no result", got)
			}
		case <-time.After(30 * time.Second):
			t.Fatal("run did not return after its cancel")
		}
		session.checkCleanedUp(t)
	})

	t.Run("AHeldUnpackNeverHoldsBackAnotherRunsCancel", func(t *testing.T) {
		t.Parallel()
		checkHeldUnpackLetsACancelThrough(t, bin)
	})
}

// leaseOn returns a lease of one slot on farm, released with the test.
func leaseOn(t *testing.T, farm farmkit.Farm[*exec.Cmd]) *gateslot.FarmLease {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), sessionDeadline)
	defer cancel()
	lease, err := gateslot.RequestFarmLease(ctx, farm.Paths.Socket, farmwire.LeaseRequest{Slots: 1, Tier: "tier1"})
	if err != nil {
		t.Fatalf("RequestFarmLease() error = %v", err)
	}
	t.Cleanup(func() { _ = lease.Release() })
	return lease
}

// connectedServer starts a listener and the farm server binary bin with slots run slots.
func connectedServer(t *testing.T, bin string, slots int) farmkit.Farm[*exec.Cmd] {
	t.Helper()
	return farmkit.ConnectFarm(t, lymbin.InstallFarm(t, bin), slots, lymbin.StartFarm)
}

// leaseEnded is what one call of a lease's Run returned.
type leaseEnded struct {
	ok  bool
	err error
}

// runOn runs request under lease over the tree that tree writes, and returns the outcome to come.
func runOn(lease *gateslot.FarmLease, request farmwire.RunRequest, tree func(io.Writer) error) <-chan leaseEnded {
	returned := make(chan leaseEnded, 1)
	go func() {
		_, ok, err := lease.Run(context.Background(), request, tree, io.Discard)
		returned <- leaseEnded{ok, err}
	}()
	return returned
}

// outcomeOf waits for the end of a run.
func outcomeOf(t *testing.T, returned <-chan leaseEnded) leaseEnded {
	t.Helper()
	select {
	case got := <-returned:
		return got
	case <-time.After(sessionDeadline):
		t.Fatal("the run never ended")
	}
	return leaseEnded{}
}

func noTree(io.Writer) error { return nil }

// checkOversizedResultIsDropped checks that a result that fits no frame ends its run with no result.
// It also checks that the connection to the farm stays up.
func checkOversizedResultIsDropped(t *testing.T, bin string) {
	t.Helper()
	farm := connectedServer(t, bin, 1)
	connected, _, err := farmlisten.ReadState(farm.Paths)
	if err != nil {
		t.Fatal(err)
	}
	lease := leaseOn(t, farm)
	// The memory guard's line of its kill names the whole test filter of the binary it killed.
	request := commandRequest(lease.Answer().Tree, `cp /bin/sh "$TMPDIR/m.test"; "$TMPDIR/m.test" -c 'sleep 600; true' m -test.run="$(head -c 70000 /dev/zero | tr '\0' a)"`)
	request.TimeoutSeconds, request.GraceSeconds = 600, 5
	request.MemoryGuarding, request.MemoryQuitBytes = true, 1

	got := outcomeOf(t, runOn(lease, request, noTree))

	if got.ok || got.err != nil {
		t.Errorf("Run() = %+v; want no result and no error", got)
	}
	again := outcomeOf(t, runOn(leaseOn(t, farm), commandRequest("/", "true"), noTree))
	record, _, err := farmlisten.ReadState(farm.Paths)
	if err != nil || len(record.Farms) != 1 || !record.Farms[0].Since.Equal(connected.Farms[0].Since) || !again.ok {
		t.Errorf("state = %+v, %v, a later run %+v; want the same connection, which runs on", record, err, again)
	}
}

// checkHeldUnpackLetsACancelThrough checks that a run whose tree is still arriving blocks no other run's cancel.
// Both runs share one connection.
func checkHeldUnpackLetsACancelThrough(t *testing.T, bin string) {
	t.Helper()
	farm := connectedServer(t, bin, 2)
	uploading, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(release) })
	held := leaseOn(t, farm)
	runOn(held, commandRequest(held.Answer().Tree, "true"), func(io.Writer) error {
		close(uploading)
		<-release
		return nil
	})
	select {
	case <-uploading:
	case <-time.After(sessionDeadline):
		t.Fatal("the first run's tree never started")
	}
	second := leaseOn(t, farm)
	pidFile := filepath.Join(t.TempDir(), "pid")
	request := commandRequest(second.Answer().Tree, "echo $$ > '"+pidFile+"'; exec sleep 600")
	request.TimeoutSeconds, request.GraceSeconds = 600, 600
	returned := runOn(second, request, noTree)
	waitUntil(t, "the second command's start", func() bool {
		data, err := os.ReadFile(pidFile)
		return err == nil && bytes.HasSuffix(data, []byte("\n"))
	})

	if err := second.Release(); err != nil {
		t.Fatalf("Release() error = %v", err)
	}

	checkGone(t, pidFile, 1)
	if got := outcomeOf(t, returned); got.ok {
		t.Errorf("Run() = %+v; want no result", got)
	}
}

// socket_integration_linux_test.go drives a listener's unix socket with the farm lease client and a built farm server.

package farmlisten_test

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
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// startedFarm is a listener with the built farm server connected to it.
type startedFarm = farmkit.Farm[*exec.Cmd]

// startFarm starts a listener and a built farm server of slots run slots.
func startFarm(t *testing.T, slots int, configure ...func(*farmlisten.Options)) startedFarm {
	t.Helper()
	binary := lymbin.InstallFarm(t, lymbin.BuildFarm(t))
	return farmkit.ConnectFarm(t, binary, slots, lymbin.StartFarm, configure...)
}

// lose kills the farm server and waits until the listener has dropped it and its queue report.
func lose(t *testing.T, farm startedFarm) {
	t.Helper()
	if err := syscall.Kill(-farm.Server.Process.Pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	waitState(t, farm.Paths, func(s farmlisten.State) bool { return len(s.Farms) == 0 && s.Queue == nil })
}

// grantedLease returns a lease of one slot the farm grants, released with the test.
func grantedLease(t *testing.T, farm startedFarm) *gateslot.FarmLease {
	t.Helper()
	got := outcomeOf(t, askLease(context.Background(), farm.Paths.Socket))
	if got.err != nil {
		t.Fatalf("RequestFarmLease() error = %v", got.err)
	}
	t.Cleanup(func() { got.lease.Release() })
	return got.lease
}

// ranLease is what one FarmLease.Run call returned.
type ranLease struct {
	result farmwire.RunResult
	ok     bool
	err    error
}

// runLease runs the shell line under lease over the tree that tree writes, and returns the outcome to come.
func runLease(lease *gateslot.FarmLease, line string, tree func(io.Writer) error, output io.Writer) <-chan ranLease {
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

func emptyTree(io.Writer) error { return nil }

// resultsOutput is a run output that records the results chunks it receives, and discards the run's text.
type resultsOutput struct {
	chunks []farmwire.ResultsChunk
}

// Write implements io.Writer.
func (o *resultsOutput) Write(p []byte) (int, error) { return len(p), nil }

// ReceiveResults implements gateslot.FarmResultsReceiver.
func (o *resultsOutput) ReceiveResults(chunk farmwire.ResultsChunk) error {
	o.chunks = append(o.chunks, chunk)
	return nil
}

// runResultsLease runs a command that writes written to the JUnit results file, asking for the file when asks is set.
func runResultsLease(lease *gateslot.FarmLease, asks bool, written int, output io.Writer) <-chan ranLease {
	line := "head -c " + strconv.Itoa(written) + ` /dev/zero | tr '\0' x > "$` + farmwire.JUnitFileEnv + `"`
	request := farmwire.RunRequest{
		Tier: "unit", Commands: []farmwire.TierCommand{{Line: line, Dir: lease.Answer().Tree}},
		TimeoutSeconds: 600, GraceSeconds: 5, PipeWaitDelay: 5 * time.Second,
	}
	if asks {
		request.ResultsFormat = langtable.ResultsJUnit.String()
	}
	outcome := make(chan ranLease, 1)
	go func() {
		result, ok, err := lease.Run(context.Background(), request, emptyTree, output)
		outcome <- ranLease{result, ok, err}
	}()
	return outcome
}

// eventually polls ok until it holds, failing the test after a minute.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.After(time.Minute)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for !ok() {
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		case <-tick.C:
		}
	}
}

// awaitFile waits for a file at path that holds a line, which a farm command writes, and returns it trimmed.
func awaitFile(t *testing.T, path string) string {
	t.Helper()
	var data []byte
	eventually(t, "a line in "+path, func() bool {
		data, _ = os.ReadFile(path)
		return bytes.HasSuffix(data, []byte("\n"))
	})
	return strings.TrimSpace(string(data))
}

// holds reports whether the farm's last report names held runs that hold slots and queued ones that wait.
func holds(held, queued int) func(farmlisten.State) bool {
	return func(s farmlisten.State) bool {
		return s.Queue != nil && len(s.Queue.Holders) == held && len(s.Queue.Queued) == queued
	}
}

// waitForRelease is a shell piece that writes to started and then waits for a file at release.
func waitForRelease(started, release string) string {
	return "echo up > '" + started + "'; while [ ! -e '" + release + "' ]; do sleep 0.05; done"
}

func TestSocketWithAFarm(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	machine, err := machinename.Name()
	if err != nil {
		t.Fatal(err)
	}
	lost := "the connection to the farm on " + machine + " was lost"

	t.Run("ARunReachesTheFarmAndItsOutputAndResultComeBack", func(t *testing.T) {
		t.Parallel()
		farm := startFarm(t, 1)
		lease := grantedLease(t, farm)
		if got := lease.Answer(); !strings.HasPrefix(got.Tree, farm.TestRoot+"/") || got.Machine != machine || got.Slots != 1 {
			t.Errorf("Answer() = %+v; want the farm's grant", got)
		}
		worktree := t.TempDir()
		gitkit.Git(t, worktree, "init")
		// The file is several frames long.
		size := 2*farmwire.MaxFrameBytes + 7
		if err := os.WriteFile(filepath.Join(worktree, "big"), bytes.Repeat([]byte("x"), size), 0o644); err != nil {
			t.Fatal(err)
		}
		marks := t.TempDir()
		started, release := filepath.Join(marks, "started"), filepath.Join(marks, "release")
		var output bytes.Buffer

		outcome := runLease(lease, "wc -c < big; "+waitForRelease(started, release)+"; exit 3", gitrepo.New(worktree).WriteWorktreeTar, &output)

		awaitFile(t, started)
		if record, _, err := farmlisten.ReadState(farm.Paths); err != nil || record.ActiveRuns != 1 {
			t.Errorf("state while the run is relayed = %+v, %v; want 1 active run", record, err)
		}
		if err := os.WriteFile(release, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		got := outcomeOf(t, outcome)
		if got.err != nil || !got.ok || got.result.ExitCode != 3 || strings.TrimSpace(output.String()) != strconv.Itoa(size) {
			t.Errorf("Run() = %+v with output %q; want exit 3 after %d", got, output.String(), size)
		}
		waitState(t, farm.Paths, func(s farmlisten.State) bool { return s.ActiveRuns == 0 })
	})

	t.Run("AFollowUpRunRunsOnTheSlotsOfItsLease", func(t *testing.T) {
		t.Parallel()
		farm := startFarm(t, 1)
		lease := grantedLease(t, farm)
		var first, second bytes.Buffer
		if got := outcomeOf(t, runLease(lease, "echo one", emptyTree, &first)); got.err != nil || !got.ok || strings.TrimSpace(first.String()) != "one" {
			t.Fatalf("first Run() = %+v with output %q; want its result after one", got, first.String())
		}
		queued := askLease(context.Background(), farm.Paths.Socket)
		waitState(t, farm.Paths, holds(1, 1))

		got := outcomeOf(t, runLease(lease, "echo two; exit 4", emptyTree, &second))

		if got.err != nil || !got.ok || got.result.ExitCode != 4 || strings.TrimSpace(second.String()) != "two" {
			t.Errorf("follow-up Run() = %+v with output %q; want exit 4 after two", got, second.String())
		}
		if err := lease.Release(); err != nil {
			t.Errorf("Release() error = %v", err)
		}
		next := outcomeOf(t, queued)
		if next.err != nil {
			t.Fatalf("queued RequestFarmLease() error = %v; want the grant once the lease is released", next.err)
		}
		next.lease.Release()
	})

	t.Run("AResultsFileReachesTheOutputAsChunksBeforeTheResult", func(t *testing.T) {
		t.Parallel()
		farm := startFarm(t, 1)
		lease := grantedLease(t, farm)
		// The file is more than two chunks long.
		size := 2*farmwire.MaxChunkBytes + 1000
		var asked, notAsked resultsOutput

		got := outcomeOf(t, runResultsLease(lease, true, size, &asked))

		if got.err != nil || !got.ok || got.result.ExitCode != 0 {
			t.Fatalf("Run() = %+v; want its result with exit 0", got)
		}
		var joined []byte
		for i, chunk := range asked.chunks {
			if chunk.Offset != int64(len(joined)) || len(chunk.Data) > farmwire.MaxChunkBytes || chunk.Last != (i == len(asked.chunks)-1) {
				t.Errorf("chunk %d = offset %d, %d bytes, last %v; want it to follow the %d bytes before it", i, chunk.Offset, len(chunk.Data), chunk.Last, len(joined))
			}
			joined = append(joined, chunk.Data...)
		}
		if want := bytes.Repeat([]byte("x"), size); !bytes.Equal(joined, want) {
			t.Errorf("results file = %d bytes in %d chunks; want %d bytes of x", len(joined), len(asked.chunks), size)
		}

		if got := outcomeOf(t, runResultsLease(lease, false, size, &notAsked)); got.err != nil || !got.ok {
			t.Fatalf("follow-up Run() = %+v; want its result", got)
		}
		if len(notAsked.chunks) != 0 {
			t.Errorf("a run that did not ask for the file received %d chunks; want none", len(notAsked.chunks))
		}
	})

	t.Run("AFailingTreeEndsTheRunWithItsError", func(t *testing.T) {
		t.Parallel()
		farm := startFarm(t, 1)
		lease := grantedLease(t, farm)
		waitState(t, farm.Paths, holds(1, 0))
		failure := errors.New("the tree cannot be read")

		got := outcomeOf(t, runLease(lease, "true", func(io.Writer) error { return failure }, io.Discard))

		if !errors.Is(got.err, failure) || got.ok {
			t.Errorf("Run() = %+v; want the tree's error and no result", got)
		}
		waitState(t, farm.Paths, holds(0, 0))
	})

	t.Run("AFarmLostWhileALeaseWaitsFailsTheLease", func(t *testing.T) {
		t.Parallel()
		farm := startFarm(t, 1)
		grantedLease(t, farm)
		queued := askLease(context.Background(), farm.Paths.Socket)
		waitState(t, farm.Paths, holds(1, 1))

		lose(t, farm)

		requireRefusal(t, outcomeOf(t, queued).err, "was lost while the lease waited")
	})

	t.Run("AnEndedContextCancelsAQueuedLease", func(t *testing.T) {
		t.Parallel()
		farm := startFarm(t, 1)
		grantedLease(t, farm)
		ctx, cancel := context.WithCancel(context.Background())
		outcome := askLease(ctx, farm.Paths.Socket)
		waitState(t, farm.Paths, holds(1, 1))

		cancel()

		if got := outcomeOf(t, outcome); !errors.Is(got.err, context.Canceled) {
			t.Errorf("RequestFarmLease() error = %v; want context.Canceled", got.err)
		}
		waitState(t, farm.Paths, holds(1, 0))
	})

	t.Run("AFarmLostDuringTheUploadRefusesTheRun", func(t *testing.T) {
		t.Parallel()
		farm := startFarm(t, 1)
		lease := grantedLease(t, farm)
		uploading, dropped := make(chan struct{}), make(chan struct{})
		outcome := runLease(lease, "true", func(w io.Writer) error {
			if _, err := io.WriteString(w, "part of a tree"); err != nil {
				return err
			}
			close(uploading)
			<-dropped
			_, err := io.WriteString(w, "the rest")
			return err
		}, io.Discard)
		outcomeOf(t, uploading)
		waitState(t, farm.Paths, func(s farmlisten.State) bool { return s.ActiveRuns == 1 })

		lose(t, farm)
		close(dropped)

		requireRefusal(t, outcomeOf(t, outcome).err, lost)
	})

	t.Run("AFarmLostBeforeTheRunRequestRefusesTheRun", func(t *testing.T) {
		t.Parallel()
		farm := startFarm(t, 1)
		lease := grantedLease(t, farm)

		lose(t, farm)

		requireRefusal(t, outcomeOf(t, runLease(lease, "true", emptyTree, io.Discard)).err, lost)
	})

	t.Run("AReleaseMidRunCancelsTheRunOnTheFarm", func(t *testing.T) {
		t.Parallel()
		farm := startFarm(t, 1)
		lease := grantedLease(t, farm)
		pidFile := filepath.Join(t.TempDir(), "pid")
		outcome := runLease(lease, "echo up > '"+pidFile+"'; exec tail -f '"+pidFile+"'", emptyTree, io.Discard)
		awaitFile(t, pidFile)

		if err := lease.Release(); err != nil {
			t.Errorf("Release() error = %v", err)
		}

		eventually(t, "the run's command ends", func() bool { return len(farmkit.ProcessesNaming(t, pidFile)) == 0 })
		waitState(t, farm.Paths, holds(0, 0))
		if got := outcomeOf(t, outcome); got.ok {
			t.Errorf("Run() = %+v; want no result", got)
		}
	})

	t.Run("ASocketPathPastTheLimitIsRecordedAndTheFarmStillHeld", func(t *testing.T) {
		t.Parallel()
		paths := farmkit.ShortPaths(t, strings.Repeat("d", 108))

		farm := startFarm(t, 1, func(opts *farmlisten.Options) { opts.Paths = paths })

		record, _, err := farmlisten.ReadState(farm.Paths)
		if err != nil || len(record.Farms) != 1 || !strings.Contains(record.SocketCause, "hub path") {
			t.Errorf("state = %+v, %v; want the farm held and a socket cause naming the hub path", record, err)
		}
	})

	t.Run("ADrainRefusesWhatHasNotRunAndWaitsForWhatHas", func(t *testing.T) {
		t.Parallel()
		const cause = "the test drains it"
		var drain atomic.Bool
		fired := make(chan time.Time)
		close(fired)
		farm := startFarm(t, 3, func(opts *farmlisten.Options) {
			opts.Draining = func() (bool, string) { return drain.Load(), cause }
			opts.DrainAfter = func(time.Duration) <-chan time.Time { return fired }
		})
		marks := t.TempDir()
		started, release := filepath.Join(marks, "started"), filepath.Join(marks, "release")
		active := grantedLease(t, farm)
		activeRun := runLease(active, waitForRelease(started, release), emptyTree, io.Discard)
		awaitFile(t, started)
		uploading := grantedLease(t, farm)
		sent, blocked := make(chan struct{}), make(chan struct{})
		unblock := sync.OnceFunc(func() { close(blocked) })
		t.Cleanup(unblock)
		uploadingRun := runLease(uploading, "true", func(w io.Writer) error {
			_, err := io.WriteString(w, "part of a tree")
			close(sent)
			<-blocked
			return err
		}, io.Discard)
		outcomeOf(t, sent)
		waitState(t, farm.Paths, func(s farmlisten.State) bool { return s.ActiveRuns == 2 })
		idle := grantedLease(t, farm)
		queued := askLease(context.Background(), farm.Paths.Socket)
		waitState(t, farm.Paths, holds(3, 1))

		drain.Store(true)

		requireRefusal(t, outcomeOf(t, queued).err, cause)
		requireRefusal(t, outcomeOf(t, askLease(context.Background(), farm.Paths.Socket)).err, cause)
		requireRefusal(t, outcomeOf(t, runLease(idle, "true", emptyTree, io.Discard)).err, cause)
		// The farm was told to give up all but the active run.
		waitState(t, farm.Paths, holds(1, 0))

		if err := os.WriteFile(release, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if got := outcomeOf(t, activeRun); got.err != nil || !got.ok {
			t.Errorf("active Run() = %+v; want its result", got)
		}
		eventually(t, "the drained listener ends", func() bool {
			held, err := farmlisten.Held(farm.Paths)
			if err != nil {
				t.Fatal(err)
			}
			return !held
		})
		record, _, err := farmlisten.ReadState(farm.Paths)
		if err != nil || !record.Draining || record.DrainCause != cause {
			t.Errorf("state = %+v, %v; want the drain and its cause", record, err)
		}
		unblock()
		requireRefusal(t, outcomeOf(t, uploadingRun).err, cause)
	})
}

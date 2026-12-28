//go:build !windows

// capture_integration_test.go drives the built `lym drift` verbs in a hub pair.
// It covers a detached capture that outlives its caller, and a capture ended by the owned-process end of a teardown.
// It also covers a capture taken after the parent's upstream tip is merged into the pair.
// The same pair then runs the capture child at a running and a paused Drift-Await, where a new capture is refused.

package driftcli_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	pairSlug  = hubforge.TemplatePairSlug
	verbWait  = 2 * time.Minute
	pollTick  = 50 * time.Millisecond
	pollLimit = 30 * time.Second
)

// driftYAML returns a hub drift.yaml whose capture command fails while mark is absent.
// With mark present, the command waits for release, then writes a profile file.
func driftYAML(mark, release, pidFile string) string {
	return fmt.Sprintf(`capture:
  command: |
    echo $$ > "$PIDFILE"
    [ -f "$MARK" ] || exit 1
    while [ ! -f "$RELEASE" ]; do sleep 0.05; done
    mkdir -p {baseline_dir} && echo ok > {baseline_dir}/profile.txt
  timeout_min: 1
  env:
    MARK: %q
    RELEASE: %q
    PIDFILE: %q
`, mark, release, pidFile)
}

// lymRun runs `lym drift <args>` in dir and decodes its envelope.
func lymRun(t *testing.T, bin, dir string, args ...string) envelope.Envelope {
	t.Helper()
	out, _, err := lymbin.Run(bin, dir, verbWait, append([]string{"drift"}, args...)...)
	if err != nil {
		t.Fatalf("lym drift %v: %v", args, err)
	}
	return envelope.Decode(t, out)
}

// statusBody runs `lym drift status` and returns its body.
func statusBody(t *testing.T, bin, dir string) map[string]any {
	t.Helper()
	env := lymRun(t, bin, dir, "status")
	if !env.OK {
		t.Fatalf("lym drift status: %s", env.Error)
	}
	body, _ := env.Raw["status"].(map[string]any)
	return body
}

// captureState returns the state of the capture record `drift status` prints, or "" when it prints none.
func captureState(body map[string]any) string {
	capture, _ := body["capture"].(map[string]any)
	state, _ := capture["state"].(string)
	return state
}

// touch creates an empty file at path.
func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

// lastLogEnvelope decodes the last non-empty line of the log at path as an envelope.
func lastLogEnvelope(path string) (envelope.Envelope, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return envelope.Envelope{}, false
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	env, err := envelope.Parse(lines[len(lines)-1])
	return env, err == nil
}

// writeDriftConfig writes content as the drift config of the hub h.
func writeDriftConfig(t *testing.T, h *hubforge.Hub, content string) {
	t.Helper()
	driftFile := configengine.ConfigFile(h.BoardDir(), "drift")
	if err := os.MkdirAll(filepath.Dir(driftFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(driftFile, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeRunStatus writes the status of the run at loc, standing at row in status.
func writeRunStatus(t *testing.T, loc *lymcwd.Location, row string, status shedengine.State) {
	t.Helper()
	lockPath := shedrun.StatusLock(loc, shedrun.SelfRunID)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatal(err)
	}
	err := state.WriteJSON(shedrun.StatusFile(loc, shedrun.SelfRunID), lockPath, shedengine.Status{CurrentProducer: row, State: status})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCapture_AfterTheParentMerge(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	bin := lymbin.Build(t)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{pairSlug}})
	testmain.KillPushersOnCleanup(t, h.Path)
	gitkit.Git(t, h.PrimeWorktree(), "push", "-q", "-u", "origin", "HEAD")
	parent := gitkit.CurrentBranch(t, h.PrimeWorktree())
	pair := h.PairCodeWorktree(pairSlug)
	loc, err := lymcwd.Resolve(pair)
	if err != nil {
		t.Fatal(err)
	}

	forkPoint := gitkit.RevParse(t, pair, "HEAD")
	landed := gitkit.CommitOnBare(t, h.CodeBare, parent, "landed.txt", "landed\n", "the dependency landed")
	gitkit.Git(t, pair, "fetch", "-q", "origin")
	gitkit.Git(t, pair, "merge", "-q", "--ff-only", landed)
	if local := gitkit.RevParse(t, h.PrimeWorktree(), "refs/heads/"+parent); local != forkPoint {
		t.Fatalf("local parent = %s; want it left behind origin at %s", local, forkPoint)
	}
	record := landingshed.MergeRecord{ParentBranch: parent, MergedTip: landed}
	if err := landingshed.WriteMergeRecord(landingshed.MergeRecordPath(loomengine.LoomScratchDir(loc)), record); err != nil {
		t.Fatal(err)
	}

	work := t.TempDir()
	mark, release, pidFile := filepath.Join(work, "mark"), filepath.Join(work, "release"), filepath.Join(work, "pid")
	touch(t, mark)
	touch(t, release)
	writeDriftConfig(t, h, driftYAML(mark, release, pidFile))
	if err := shedrun.WriteSeed(loc, shedrun.SelfRunID, shedrun.Seed{Recipe: shedrun.RecipeTapestry, Driver: shedrun.DriverGo}); err != nil {
		t.Fatal(err)
	}
	writeRunStatus(t, loc, "Drift-Baseline", shedengine.StateRunning)

	if env := lymRun(t, bin, pair, "capture"); !env.OK {
		t.Fatalf("lym drift capture: %s", env.Error)
	}
	pollkit.WaitFor(t, pollLimit, pollTick, "the capture record to read passed", func() bool { return captureState(statusBody(t, bin, pair)) == driftengine.CapturePassed })

	// A child queued for its gate slot judges the run's row only after the run was resumed and perhaps paused again.
	for _, status := range []shedengine.State{shedengine.StateRunning, shedengine.StatePaused} {
		writeRunStatus(t, loc, "Drift-Await", status)
		if out, exit, err := lymbin.Run(bin, pair, verbWait, "drift", "capture-child"); err != nil || exit != 0 {
			t.Errorf("lym drift capture-child at a %s Drift-Await = exit %d, %v: %s; want the capture taken", status, exit, err, out)
		}
	}
}

func TestCapture_OutlivesCaller(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	bin := lymbin.Build(t)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{pairSlug}})
	testmain.KillPushersOnCleanup(t, h.Path)
	pair := h.PairCodeWorktree(pairSlug)
	loc, err := lymcwd.Resolve(pair)
	if err != nil {
		t.Fatal(err)
	}
	paths := driftengine.NewPaths(loc.AnchorPath())

	work := t.TempDir()
	mark, release, pidFile := filepath.Join(work, "mark"), filepath.Join(work, "release"), filepath.Join(work, "pid")
	writeDriftConfig(t, h, driftYAML(mark, release, pidFile))
	if err := shedrun.WriteSeed(loc, shedrun.SelfRunID, shedrun.Seed{Recipe: shedrun.RecipeTapestry, Driver: shedrun.DriverGo}); err != nil {
		t.Fatal(err)
	}
	writeRunStatus(t, loc, "Drift-Await", shedengine.StateBlocked)

	t.Run("a capture with the marker absent records failed and its child logs the reason", func(t *testing.T) {
		// The command exits non-zero at once, so the record may already read failed when the verb reads it.
		// The verb then either starts the child and succeeds, or refuses with the capture's reason.
		env := lymRun(t, bin, pair, "capture")
		if env.OK && captureState(env.Raw) == driftengine.CaptureFailed {
			t.Errorf("lym drift capture succeeded with %v; want a refusal once the record reads failed", env.Raw["capture"])
		}
		pollkit.WaitFor(t, pollLimit, pollTick, "the capture record to read failed", func() bool { return captureState(statusBody(t, bin, pair)) == driftengine.CaptureFailed })

		rec, found, err := driftengine.ReadCapture(paths)
		if err != nil || !found {
			t.Fatalf("ReadCapture() = %+v, %v, %v; want the failed record", rec, found, err)
		}
		wantError := "drift: the baseline capture ended failed (" + rec.Reason + ")"
		if !env.OK && !strings.HasPrefix(env.Error, wantError) {
			t.Errorf("lym drift capture refused with %q; want it to open %q", env.Error, wantError)
		}
		logs, err := filepath.Glob(filepath.Join(paths.LogsDir, "capture-child-*.log"))
		if err != nil || len(logs) != 1 {
			t.Fatalf("capture child logs = %v, %v; want exactly one", logs, err)
		}
		var childEnv envelope.Envelope
		pollkit.WaitFor(t, pollLimit, pollTick, "the capture child to log its error envelope", func() bool {
			var ok bool
			childEnv, ok = lastLogEnvelope(logs[0])
			return ok && !childEnv.OK
		})
		if !strings.HasPrefix(childEnv.Error, wantError) {
			t.Errorf("capture child envelope error = %q; want it to open %q", childEnv.Error, wantError)
		}
	})

	t.Run("a capture returns while it holds the lock and passes after the caller exited", func(t *testing.T) {
		touch(t, mark)
		env := lymRun(t, bin, pair, "capture")
		if !env.OK {
			t.Fatalf("lym drift capture: %s", env.Error)
		}
		body := statusBody(t, bin, pair)
		if body["capture_held"] != true || captureState(body) != driftengine.CaptureRunning {
			t.Errorf("status after the caller returned = %v; want the capture lock held and the record running", body)
		}
		if body["diff"] != driftengine.DiffLines || body["compare_ignored"] != true {
			t.Errorf("status diff and compare_ignored = %v, %v; want %s and true under the template's mode", body["diff"], body["compare_ignored"], driftengine.DiffLines)
		}

		touch(t, release)
		pollkit.WaitFor(t, pollLimit, pollTick, "the capture record to read passed", func() bool { return captureState(statusBody(t, bin, pair)) == driftengine.CapturePassed })
		if body := statusBody(t, bin, pair); body["capture_held"] != false {
			t.Errorf("status after the capture passed = %v; want the capture lock free", body)
		}
	})

	t.Run("a capture is ended with its command by the owned-process end of a teardown", func(t *testing.T) {
		if err := os.Remove(release); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(pidFile); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if env := lymRun(t, bin, pair, "capture"); !env.OK {
			t.Fatalf("lym drift capture: %s", env.Error)
		}
		var commandPid int
		pollkit.WaitFor(t, pollLimit, pollTick, "the capture command to write its pid", func() bool {
			data, err := os.ReadFile(pidFile)
			if err != nil {
				return false
			}
			commandPid, err = strconv.Atoi(strings.TrimSpace(string(data)))
			return err == nil
		})

		if _, err := runproc.End(fabriclayout.RunProcDir(h.Path), loc.WorktreeName, os.Getpid()); err != nil {
			t.Fatalf("runproc.End() = %v", err)
		}
		pollkit.WaitFor(t, pollLimit, pollTick, "the capture lock to be free", func() bool {
			held, err := lock.Held(paths.CaptureLock)
			return err == nil && !held
		})
		pollkit.WaitFor(t, pollLimit, pollTick, "the capture command to be gone", func() bool {
			return errors.Is(syscall.Kill(commandPid, 0), syscall.ESRCH)
		})
	})
}

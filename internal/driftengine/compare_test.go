//go:build !windows

// compare_test.go — tier 1 tests for RunCompare, driven by fake sh commands against a temp gate-slot pool.

package driftengine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// compareCase is one row of the compare flow.
type compareCase struct {
	name    string
	command string
	// setup changes the request before the compare.
	setup func(t *testing.T, req *CompareRequest)
	check func(t *testing.T, req CompareRequest, got CompareResult, err error)
	// play, when set, makes the calls itself in place of the single one.
	play func(t *testing.T, req CompareRequest, pool *gateslot.Pool)
}

// passed checks the compare passed with no reason.
func passed(t *testing.T, got CompareResult, err error) {
	t.Helper()
	if err != nil || !got.Passed || got.ExitCode != 0 || got.Reason != "" {
		t.Fatalf("RunCompare() = %+v, %v; want a pass", got, err)
	}
}

// requireErrorNaming checks err names every one of wants.
func requireErrorNaming(t *testing.T, err error, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v; want one naming %q", err, want)
		}
	}
}

// requireMarker checks whether the compare marker is held.
func requireMarker(t *testing.T, p Paths, want bool) {
	t.Helper()
	if held, err := ProbeLock(p.CompareMarker); held != want || err != nil {
		t.Errorf("ProbeLock(CompareMarker) = %v, %v; want %v", held, err, want)
	}
}

// seenBy is a row whose command echoes placeholder, and which checks the command saw want of the request's paths.
func seenBy(name, command string, want func(Paths) string) compareCase {
	return compareCase{
		name:    name,
		command: command,
		check: func(t *testing.T, req CompareRequest, got CompareResult, err error) {
			passed(t, got, err)
			if text := readFileString(t, filepath.Join(req.AnchorDir, "seen.txt")); text != want(req.Paths)+"\n" {
				t.Errorf("seen.txt = %q; want %q", text, want(req.Paths)+"\n")
			}
		},
	}
}

// TestRunCompare is the flow over the compare.
// It covers success, failure, a timeout's tree kill, a held marker and a held slot,
// and each way the compare wires its directories, placeholders and refusals.
func TestRunCompare(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []compareCase{
		{
			name:    "exit 0 passes",
			command: "true",
			check: func(t *testing.T, _ CompareRequest, got CompareResult, err error) {
				passed(t, got, err)
			},
		},
		{
			name:    "a non-zero exit fails and names the directory, the last output and the log",
			command: "echo drifted; exit 4",
			check: func(t *testing.T, req CompareRequest, got CompareResult, err error) {
				wantReason := "exit 4; it ran in " + req.AnchorDir + " and its last output was: drifted; log " + got.Log
				if err != nil || got.Passed || got.ExitCode != 4 || got.Reason != wantReason {
					t.Fatalf("RunCompare() = %+v, %v; want a failure with reason %q", got, err, wantReason)
				}
				if text := readFileString(t, got.Log); text != "drifted\n" {
					t.Errorf("log = %q; want the command's output", text)
				}
			},
		},
		{
			name:    "a tenter that cannot start the command refuses it unrun",
			command: "touch ran",
			setup: func(_ *testing.T, req *CompareRequest) {
				req.Confine = func() (tenting.Confinement, error) {
					return tenting.Confinement{}, errors.New("no lym binary runs tenter")
				}
			},
			check: func(t *testing.T, req CompareRequest, _ CompareResult, err error) {
				var refusal *stepRefusal
				if want := "drift: the drift compare command cannot start: no lym binary runs tenter"; !errors.As(err, &refusal) || err.Error() != want {
					t.Errorf("RunCompare() error = %v; want the refusal %q", err, want)
				}
				if _, statErr := os.Stat(filepath.Join(req.AnchorDir, "ran")); !errors.Is(statErr, os.ErrNotExist) {
					t.Errorf("the command ran (stat ran: %v); want it not run", statErr)
				}
			},
		},
		{
			name:    "the step's env and the slot variable reach the command inside tenter",
			command: `test "$DRIFT_PROBE" = set && test -n "$` + gateslot.InheritEnv + `"`,
			setup: func(t *testing.T, req *CompareRequest) {
				// As tenter does under a policy that keeps PATH alone, this stub passes the program no other variable.
				scrubbing := filepath.Join(t.TempDir(), "tenter")
				if err := os.WriteFile(scrubbing, []byte("#!/bin/sh\nwhile [ \"$1\" != -- ]; do shift; done\nshift\nexec env -i PATH=\"$PATH\" \"$@\"\n"), 0o755); err != nil {
					t.Fatal(err)
				}
				req.Step.Env = map[string]string{"DRIFT_PROBE": "set"}
				req.Confine = func() (tenting.Confinement, error) { return tenting.Confinement{Tenter: scrubbing}, nil }
			},
			check: func(t *testing.T, _ CompareRequest, got CompareResult, err error) {
				passed(t, got, err)
			},
		},
		seenBy("the command sees the baseline directory", "echo {baseline_dir} > seen.txt", func(p Paths) string { return p.BaselineDir }),
		seenBy("the command sees the baseline's meta directory, which exists before it runs", "echo {meta_dir} > seen.txt; test -d {meta_dir}",
			func(p Paths) string { return p.BaselineMetaDir }),
		{
			name:    "a command holding the retired skip file placeholder is refused naming the edit, with the marker free",
			command: "cat {skip_file}",
			check: func(t *testing.T, req CompareRequest, _ CompareResult, err error) {
				requireErrorNaming(t, err, "the drift compare command holds {skip_file}, which drift no longer renders", "the operator or the hub orch removes every use of it", "from drift.compare with lym config drift --set from the hub's prime worktree")
				requireMarker(t, req.Paths, false)
			},
		},
		{
			name:    "a missing dir is refused naming the compare key",
			command: "true",
			setup:   func(_ *testing.T, req *CompareRequest) { req.Step.Dir = "gone" },
			check: func(t *testing.T, req CompareRequest, _ CompareResult, err error) {
				requireErrorNaming(t, err, filepath.Join(req.WorktreeDir, "gone"), `config key "drift.compare.dir"`)
			},
		},
		{
			name:    "a relative dir joins the worktree root, not the anchor",
			command: "pwd -P > ran.txt",
			setup: func(t *testing.T, req *CompareRequest) {
				req.AnchorDir = filepath.Join(req.WorktreeDir, "dotnet")
				if err := os.MkdirAll(req.AnchorDir, 0o755); err != nil {
					t.Fatalf("MkdirAll() = %v; want nil", err)
				}
				req.Step.Dir = "dotnet"
			},
			check: func(t *testing.T, req CompareRequest, got CompareResult, err error) {
				passed(t, got, err)
				want, err := filepath.EvalSymlinks(req.AnchorDir)
				if err != nil {
					t.Fatalf("EvalSymlinks() = %v; want nil", err)
				}
				if got := strings.TrimSpace(readFileString(t, filepath.Join(req.AnchorDir, "ran.txt"))); got != want {
					t.Errorf("the command ran in %s; want %s", got, want)
				}
			},
		},
		{
			name:    "a shortened timeout kills the tree and fails",
			command: "sleep 60",
			setup:   func(_ *testing.T, req *CompareRequest) { req.Timeout = 300 * time.Millisecond },
			check: func(t *testing.T, req CompareRequest, got CompareResult, err error) {
				if err != nil || got.Passed || !strings.HasPrefix(got.Reason, "timed out after ") {
					t.Errorf("RunCompare() = %+v, %v; want a failure naming the timeout", got, err)
				}
				if want := "; it ran in " + req.WorktreeDir + " and printed nothing; log " + got.Log; !strings.HasSuffix(got.Reason, want) {
					t.Errorf("RunCompare() reason = %q; want it to end %q", got.Reason, want)
				}
			},
		},
		{
			name:    "the marker reads held while the run waits for a slot and free once it ends",
			command: "true",
			play: func(t *testing.T, req CompareRequest, pool *gateslot.Pool) {
				lease, err := pool.Acquire(context.Background(), gateslot.Holder{Worktree: req.AnchorDir, Site: "test"})
				if err != nil {
					t.Fatalf("Acquire() = %v; want nil", err)
				}
				done := make(chan CompareResult, 1)
				go func() {
					got, err := RunCompare(context.Background(), req)
					if err != nil {
						t.Errorf("RunCompare() = _, %v; want nil", err)
					}
					done <- got
				}()
				eventually(t, "the compare's wait record", func() bool {
					waits, _ := gateslot.ReadWaits(req.WaitDir)
					return len(waits) == 1
				})
				requireMarker(t, req.Paths, true)
				if err := lease.Release(); err != nil {
					t.Fatalf("Release() = %v; want nil", err)
				}
				if got := <-done; !got.Passed {
					t.Errorf("RunCompare() = %+v; want a pass once the slot is free", got)
				}
				requireMarker(t, req.Paths, false)
			},
		},
		{
			name:    "a marker held past LockRetry refuses, and one held briefly inside it does not",
			command: "true",
			play: func(t *testing.T, req CompareRequest, _ *gateslot.Pool) {
				held := holdLock(t, req.Paths.CompareMarker)
				req.LockRetry = 30 * time.Millisecond
				_, err := RunCompare(context.Background(), req)
				requireErrorNaming(t, err, "a compare is already running")

				req.LockRetry = 10 * time.Second
				time.AfterFunc(50*time.Millisecond, func() { _ = held.Release() })
				got, err := RunCompare(context.Background(), req)
				passed(t, got, err)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			req, pool := newCompareFixture(t, tt.command)
			if tt.setup != nil {
				tt.setup(t, &req)
			}
			if tt.play != nil {
				tt.play(t, req, pool)
			} else {
				got, err := RunCompare(context.Background(), req)
				tt.check(t, req, got, err)
			}
			if !slotFree(t, pool) {
				t.Errorf("the slot is still held after the compare")
			}
		})
	}
}

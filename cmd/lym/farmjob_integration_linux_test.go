// farmjob_integration_linux_test.go is the contract of the job stand-in the network module's tests take:
// the stand-in and the gate's implementation answer the same jobs alike.

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/lymnet/farmjob"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/farmstart"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFarmJobs_TheStandInAnswersAsTheGateDoes(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// newTree returns a repository of its own, since the gate lists the untracked files of a job's tree.
	newTree := func(t *testing.T) string {
		t.Helper()
		tree := t.TempDir()
		gitkit.MustRun(t, tree, "git", "init", "--quiet")
		return tree
	}
	path := "PATH=" + os.Getenv("PATH")

	tests := []struct {
		name  string
		lines []string
		// dir is the commands' directory below the tree.
		dir     string
		env     []string
		final   farmjob.Overrides
		timeout time.Duration
		// marks has FirstPassed write the file that MARKER names.
		marks       bool
		wantExit    int
		wantOutput  string
		wantRefusal bool
	}{
		{
			name:  "OverridesSetUnsetAndAppend",
			lines: []string{`echo "$SET ${UNSET-unset} $GOFLAGS"`},
			env:   []string{"SET=command", "UNSET=command", "GOFLAGS=-v"},
			final: farmjob.Overrides{Set: []string{"SET=final"}, Unset: []string{"UNSET"}, GoFlags: []string{"-trimpath"}},

			wantOutput: "final unset -v -trimpath\n",
		},
		{name: "AFailingCommandStopsTheJob", lines: []string{"exit 7", "echo unreached"}, wantExit: 7},
		{name: "ACrashSignal", lines: []string{"kill -ABRT $$"}, wantExit: 134},
		{
			name:       "FirstPassedRunsBeforeTheSecondCommand",
			lines:      []string{"true", `if [ -e "$MARKER" ]; then echo after; else echo before; fi`},
			marks:      true,
			wantOutput: "after\n",
		},
		{name: "ACommandThatOutlivesTheTimeout", lines: []string{"sleep 60"}, timeout: time.Second, wantExit: 1},
		{name: "AMissingDirectory", lines: []string{"true"}, dir: "missing", wantRefusal: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			run := func(jobs farmjob.Jobs) (farmwire.RunResult, string) {
				tree, marker := newTree(t), filepath.Join(t.TempDir(), "first-passed")
				job := farmjob.Job{
					Tier:    "tier1",
					Tree:    tree,
					Final:   tt.final,
					Guards:  farmjob.Guards{PipeWaitDelay: time.Second},
					Timeout: tt.timeout,
				}
				if job.Timeout == 0 {
					job.Timeout = time.Minute
				}
				for _, line := range tt.lines {
					job.Commands = append(job.Commands, farmwire.TierCommand{
						Line: line, Dir: filepath.Join(tree, tt.dir), Env: append([]string{path, "MARKER=" + marker}, tt.env...),
					})
				}
				if tt.marks {
					job.FirstPassed = func() {
						if err := os.WriteFile(marker, nil, 0o644); err != nil {
							t.Errorf("write the marker: %v", err)
						}
					}
				}
				var output bytes.Buffer
				result := jobs.Run(context.Background(), job, &output)
				result.PrebuildSeconds, result.CommandSeconds = 0, 0
				return result, output.String()
			}

			gate, gateOutput := run(gateJobs{})
			standIn, standInOutput := run(farmstart.Jobs{})

			if gate.ExitCode != tt.wantExit || (gate.Refusal != "") != tt.wantRefusal || gate.Started == tt.wantRefusal {
				t.Errorf("gate Run() = %+v; want exit %d, a refusal %v", gate, tt.wantExit, tt.wantRefusal)
			}
			if !tt.wantRefusal && gateOutput != tt.wantOutput {
				t.Errorf("gate Run() output = %q; want %q", gateOutput, tt.wantOutput)
			}
			if (gate.Refusal != "") != (standIn.Refusal != "") {
				t.Errorf("refusals = %q by the gate, %q by the stand-in; want both or neither", gate.Refusal, standIn.Refusal)
			}
			gate.Refusal, standIn.Refusal = "", ""
			if diff := cmp.Diff(gate, standIn); diff != "" {
				t.Errorf("Run() results differ (-gate +standIn):\n%s", diff)
			}
			if diff := cmp.Diff(gateOutput, standInOutput); diff != "" {
				t.Errorf("Run() outputs differ (-gate +standIn):\n%s", diff)
			}
		})
	}

	t.Run("BothKeepAHeldPrebuiltBinaryAndRemoveAnUnheldOne", func(t *testing.T) {
		t.Parallel()
		store := filepath.Join(t.TempDir(), "store")
		if err := os.Mkdir(store, 0o755); err != nil {
			t.Fatal(err)
		}
		for i, jobs := range []farmjob.Jobs{gateJobs{}, farmstart.Jobs{}} {
			held := filepath.Join(store, fmt.Sprintf("held-%d", i))
			unheld := filepath.Join(store, fmt.Sprintf("unheld-%d", i))
			for _, binary := range []string{held, unheld} {
				if err := os.WriteFile(binary, []byte("binary"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			hold, err := lock.AcquireReadLock(held + ".hold")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = hold.Release() })

			if jobs.RemovePrebuilt(held) {
				t.Errorf("%T.RemovePrebuilt(held) = true; want false", jobs)
			}
			if _, err := os.Stat(held); err != nil {
				t.Errorf("%T: stat of the held binary = %v; want it kept", jobs, err)
			}
			if !jobs.RemovePrebuilt(unheld) {
				t.Errorf("%T.RemovePrebuilt(unheld) = false; want true", jobs)
			}
			if _, err := os.Stat(unheld); !os.IsNotExist(err) {
				t.Errorf("%T: stat of the unheld binary = %v; want it removed", jobs, err)
			}
			if !jobs.IsPrebuiltHold(held+".hold") || jobs.IsPrebuiltHold(held) {
				t.Errorf("%T.IsPrebuiltHold() does not tell the hold file from its binary", jobs)
			}
		}
	})

	t.Run("TheStandInRefusesWhatItLeavesOut", func(t *testing.T) {
		t.Parallel()
		for name, job := range map[string]farmjob.Job{
			"AGuard":    {Guards: farmjob.Guards{MemoryGuarding: true}},
			"APrebuild": {Prebuild: &farmjob.Prebuild{}},
		} {
			tree := newTree(t)
			job.Tier, job.Tree, job.Timeout = "tier1", tree, time.Minute
			job.Commands = []farmwire.TierCommand{{Line: "echo ran", Dir: tree, Env: []string{path}}}
			var output bytes.Buffer

			result := farmstart.Jobs{}.Run(context.Background(), job, &output)

			if result.Refusal == "" || output.Len() != 0 {
				t.Errorf("%s: Run() = %+v with output %q; want a refusal and no output", name, result, output.String())
			}
		}
	})
}

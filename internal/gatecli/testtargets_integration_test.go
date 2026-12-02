// testtargets_integration_test.go covers how the packages of a covered caching tier go to that tier's own command.

package gatecli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRunInvocationsCoveredTierShares pins how a tier run hands the packages of a covered caching tier to that tier.
// Each such package runs under the covered tier's command with its cache flag, and the rest under the tier's own.
func TestRunInvocationsCoveredTierShares(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the commands echo a POSIX shell variable")
	}

	moduleDir := writeTierModule(t)
	mixed := "package p\n\nimport (\n\t\"testing\"\n\n\t\"github.com/Knatte18/loomyard/internal/testkit/tiergate\"\n)\n\n" +
		"func TestZero(t *testing.T) {\n\ttiergate.Require(t, 0)\n}\n\nfunc TestOne(t *testing.T) {\n\ttiergate.Require(t, 1)\n}\n"
	if err := os.MkdirAll(filepath.Join(moduleDir, "c"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(moduleDir, "c", "p_test.go"), []byte(mixed), 0o644); err != nil {
		t.Fatal(err)
	}
	env := slices.DeleteFunc(os.Environ(), func(entry string) bool { return strings.HasPrefix(entry, "GOFLAGS=") })
	cachedTier0 := gateslot.Tier{Command: "echo zero {test_targets} {args} $GOFLAGS", Counter: counterGoJSON, TestCache: true}
	uncachedTier0 := cachedTier0
	uncachedTier0.TestCache = false
	argslessTier0 := cachedTier0
	argslessTier0.Command = "echo zero {test_targets} $GOFLAGS"
	unsplit := "narrowed ./a ./b ./c -count=1\nwhole ./a ./b ./c\n"

	tests := []struct {
		name       string
		covered    gateslot.Tier
		targets    []string
		runsLive   bool
		wantOutput string
		wantStderr string
	}{
		{
			name:       "a package with tests of a cached covered tier alone runs under that tier's command and cache flag",
			covered:    cachedTier0,
			targets:    []string{"./a", "./b", "./c"},
			wantOutput: "zero ./b -skip=^tier0$\nnarrowed ./a ./c -count=1\nwhole ./a ./b ./c\n",
		},
		{
			name:       "a covered tier without test_cache runs inside the tier's own command",
			covered:    uncachedTier0,
			targets:    []string{"./a", "./b", "./c"},
			wantOutput: unsplit,
		},
		{
			name:       "a call whose runs must start their tests hands no package to a covered tier",
			covered:    cachedTier0,
			targets:    []string{"./a", "./b", "./c"},
			runsLive:   true,
			wantOutput: unsplit,
		},
		{
			name:       "a covered tier whose command lacks {args} runs inside the tier's own command",
			covered:    argslessTier0,
			targets:    []string{"./a", "./b", "./c"},
			wantOutput: unsplit,
		},
		{
			name:       "an invocation whose packages would all go to a covered tier runs unsplit under the tier's own command",
			covered:    cachedTier0,
			targets:    []string{"./b"},
			wantOutput: "narrowed ./b -count=1\nwhole ./b\n",
			wantStderr: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var output, stderr bytes.Buffer
			counter, err := newCounter(counterGoJSON, &output)
			if err != nil {
				t.Fatal(err)
			}
			run := tierRun{
				number:       1,
				tier:         gateslot.Tier{Command: "echo narrowed {test_targets} $GOFLAGS && echo whole {targets}", Counter: counterGoJSON, Covers: []int{0}},
				invocations:  []invocation{{dir: moduleDir, targets: tt.targets}},
				coveredTiers: map[int]gateslot.Tier{0: tt.covered},
			}
			request := testRequest{goBinary: defaultGoBinary, root: moduleDir, stderr: &stderr, pipeWaitDelay: defaultPipeWaitDelay, runsLive: tt.runsLive}

			exit, _, _, refusal := runInvocations(context.Background(), run, counter, env, request, func(string) {})
			if err := counter.Flush(); err != nil {
				t.Fatal(err)
			}
			if exit != 0 || refusal != "" {
				t.Errorf("runInvocations() = exit %d, refusal %q; want exit 0 and no refusal", exit, refusal)
			}
			if output.String() != tt.wantOutput {
				t.Errorf("command output = %q; want %q", output.String(), tt.wantOutput)
			}
			if stderr.String() != tt.wantStderr {
				t.Errorf("stderr = %q; want %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}

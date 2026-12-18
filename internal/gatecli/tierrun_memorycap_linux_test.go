// tierrun_memorycap_linux_test.go covers a tier run under its memory_mb where the user manager caps a scope's memory.
// The kernel kills the runaway command, and the tier reports a kill at its cap.
// It also covers the low-CPU-weight scope of a tier's and the build's shell with no cap of its own:
// the cap it keeps, a kill at that cap and a scope that cannot start.

package gatecli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRunTierMemoryCapThatCannotBeSetRefusesWithItsWayForward(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	if !proc.MemoryCapCoversTree() {
		t.Skip("this host has no systemd user manager that caps a scope's memory")
	}

	dir := t.TempDir()
	request := testRequest{root: dir, timeoutUnit: 30 * time.Second, pipeWaitDelay: defaultPipeWaitDelay}
	run := tierRun{
		number:      1,
		tier:        gateslot.Tier{Command: "true", Counter: counterGoJSON, TimeoutMin: 1, MemoryMB: 64},
		invocations: []invocation{{dir: dir}},
	}

	// With only PATH, systemd-run cannot reach the user manager's bus, so the scope never runs the command.
	result := runTier(context.Background(), io.Discard, run, []string{"PATH=" + os.Getenv("PATH")}, request)

	for _, want := range []string{"did not run under its gate.tiers.tier1.memory_mb of 64 MB", "remove gate.tiers.tier1.memory_mb"} {
		if !strings.Contains(result.refusal, want) {
			t.Errorf("runTier() refusal = %q; want it to hold %q", result.refusal, want)
		}
	}
}

// TestUncappedTierAndBuildShellsRunInALowCPUWeightScopeThatKeepsTheSessionsCap pins where such a shell runs.
// It runs in a scope of its own, not in this process's cgroup,
// and that scope holds this process's cgroup's memory.max and a cpu.weight of 1.
func TestUncappedTierAndBuildShellsRunInALowCPUWeightScopeThatKeepsTheSessionsCap(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	if !proc.MemoryCapCoversTree() {
		t.Skip("this host has no systemd user manager that caps a scope's memory")
	}

	own := cgroupFileLines(t, "/proc/self/cgroup")
	ownMax := cgroupFileLines(t, "/sys/fs/cgroup"+own[0]+"/memory.max")
	tests := []struct {
		name string
		run  shellRunner
	}{
		{"ATiersShell", runTierShell},
		{"TheBuildsShell", runBuildShell},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			cgroupFile := filepath.Join(dir, "cgroup")
			// The shell writes its cgroup, that cgroup's memory.max and, where the cpu controller reaches it, its cpu.weight.
			command := `while IFS= read -r l; do case $l in 0::*) c=${l#0::};; esac; done < /proc/self/cgroup; ` +
				`{ echo "$c"; cat "/sys/fs/cgroup$c/memory.max"; cat "/sys/fs/cgroup$c/cpu.weight" 2>/dev/null || echo none; } > "` + cgroupFile + `"`

			// The scope starts through the user manager's bus, which the whole environment names.
			if result, passed := tt.run(t, dir, command, os.Environ(), io.Discard); !passed {
				t.Fatalf("the shell = refusal %q, log %q; want it to pass", result.refusal, result.log)
			}

			got := cgroupFileLines(t, cgroupFile)
			if len(got) != 3 {
				t.Fatalf("the shell wrote %q; want its cgroup, memory.max and cpu.weight", got)
			}
			if got[0] == own[0] {
				t.Errorf("the shell's cgroup = %q; want a scope of its own, not this process's", got[0])
			}
			if got[1] != ownMax[0] {
				t.Errorf("the shell's scope holds memory.max %q; want this process's cgroup's %q", got[1], ownMax[0])
			}
			if got[2] == "none" {
				t.Skip("this user manager does not hand the cpu controller to its scopes")
			}
			if got[2] != "1" {
				t.Errorf("the shell's scope holds cpu.weight %q; want 1", got[2])
			}
		})
	}
}

func TestAKillAtTheCarriedSessionCapFailsTheShellAndIsReported(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	if !proc.MemoryCapCoversTree() {
		t.Skip("this host has no systemd user manager that caps a scope's memory")
	}

	tests := []struct {
		name     string
		run      shellRunner
		wantLine []string
		// wantStopped is set for a shell whose result marks the run as stopped, so it is never rerun.
		wantStopped bool
	}{
		{"ATiersShell", runTierShell, []string{"gate test: tier1 had a process killed by the kernel at the memory cap of the session", "set gate.tiers.tier1.memory_mb"}, true},
		{"TheBuildsShell", runBuildShell, []string{"gate test: the build had a process killed by the kernel at the memory cap of the session"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if !inScope(t, "256M") {
				return
			}
			var stderr bytes.Buffer

			// head stops at 512 MB, so a cap that does not hold fails the test and never the machine.
			result, passed := tt.run(t, t.TempDir(), "head -c 536870912 /dev/zero | tail", os.Environ(), &stderr)

			if passed || result.refusal != "" {
				t.Errorf("the shell = passed %v, refusal %q; want a failed run and no refusal", passed, result.refusal)
			}
			sessionCapKey := configengine.KeyName(reedengine.ConfigSpec().Name, reedengine.PaneMemoryMaxKey)
			for _, want := range append([]string{"after an edit of " + sessionCapKey}, tt.wantLine...) {
				if !strings.Contains(stderr.String(), want) {
					t.Errorf("stderr = %q; want it to hold %q", stderr.String(), want)
				}
			}
			if strings.Contains(stderr.String(), "held more than its") {
				t.Errorf("stderr = %q; want no line of a kill at a tier's own cap", stderr.String())
			}
			if result.memoryStopped != tt.wantStopped {
				t.Errorf("memoryStopped = %v; want %v", result.memoryStopped, tt.wantStopped)
			}
		})
	}
}

func TestAShellWhoseScopeCannotStartIsRefusedOnlyUnderACarriedCap(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	if !proc.MemoryCapCoversTree() {
		t.Skip("this host has no systemd user manager that caps a scope's memory")
	}

	tests := []struct {
		name string
		run  shellRunner
		// sessionCap is the memory limit of the scope the verb runs in, "" for none.
		sessionCap  string
		wantRefused bool
	}{
		{"ATiersShellUnderACap", runTierShell, "256M", true},
		{"TheBuildsShellUnderACap", runBuildShell, "256M", true},
		{"ATiersShellWithNoCap", runTierShell, "", false},
		{"TheBuildsShellWithNoCap", runBuildShell, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if !inScope(t, tt.sessionCap) {
				return
			}
			// The environment names a user bus that systemd-run cannot reach.
			env := []string{"PATH=" + os.Getenv("PATH"), "DBUS_SESSION_BUS_ADDRESS=unix:path=" + filepath.Join(t.TempDir(), "no-bus")}

			result, passed := tt.run(t, t.TempDir(), "true", env, io.Discard)

			if !tt.wantRefused {
				if !passed {
					t.Errorf("the shell = refusal %q, log %q; want it to run in place and pass", result.refusal, result.log)
				}
				return
			}
			for _, want := range []string{"did not start in a scope of its own", "way forward:"} {
				if !strings.Contains(result.refusal, want) {
					t.Errorf("refusal = %q; want it to hold %q", result.refusal, want)
				}
			}
		})
	}
}

// shellRunner runs command in dir as a tier's or the build's shell with no cap of its own.
// passed reports a shell that ran and exited 0.
type shellRunner func(t *testing.T, dir, command string, env []string, stderr io.Writer) (result tierResult, passed bool)

// runTierShell runs command as the shell of a tier with no `gate.tiers.<tier>.memory_mb`.
func runTierShell(t *testing.T, dir, command string, env []string, stderr io.Writer) (tierResult, bool) {
	t.Helper()
	request := testRequest{root: dir, stderr: stderr, timeoutUnit: 30 * time.Second, pipeWaitDelay: defaultPipeWaitDelay}
	run := tierRun{number: 1, tier: gateslot.Tier{Command: command, Counter: counterGoJSON, TimeoutMin: 1}, invocations: []invocation{{dir: dir}}}
	result := runTier(context.Background(), io.Discard, run, env, request)
	return result, result.refusal == "" && result.record.ExitCode == 0
}

// runBuildShell runs command as the shell of the hub's build step.
func runBuildShell(t *testing.T, dir, command string, env []string, stderr io.Writer) (tierResult, bool) {
	t.Helper()
	e := &execution{
		ctx:       context.Background(),
		out:       io.Discard,
		request:   testRequest{root: dir, stderr: stderr, timeoutUnit: 30 * time.Second, pipeWaitDelay: defaultPipeWaitDelay},
		cfg:       gateslot.Config{Build: gateslot.BuildStep{Command: command, Dir: dir, TimeoutMin: 1}},
		runLogDir: t.TempDir(),
	}
	return e.runBuild(tierRun{number: 0}, env)
}

// inScopeEnv names, in a test process inScope started, the test it was started for.
const inScopeEnv = "GATECLI_TEST_IN_SCOPE"

// inScope reports whether this process runs the calling test inside a scope inScope started for it.
// Elsewhere it runs the test again in such a scope, fails the test unless that run passed, and reports false.
// The scope holds memoryMax, a MemoryMax value, with no swap; "" sets no memory limit.
func inScope(t *testing.T, memoryMax string) bool {
	t.Helper()
	if os.Getenv(inScopeEnv) == t.Name() {
		return true
	}
	args := []string{"--user", "--scope", "--quiet", "--collect", "-p", "OOMPolicy=continue"}
	if memoryMax != "" {
		args = append(args, "-p", "MemoryMax="+memoryMax, "-p", "MemorySwapMax=0")
	}
	parts := strings.Split(t.Name(), "/")
	for i, part := range parts {
		parts[i] = "^" + regexp.QuoteMeta(part) + "$"
	}
	cmd := execkit.Command("systemd-run", append(args, "--", os.Args[0], "-test.run="+strings.Join(parts, "/"), "-test.v")...)
	cmd.Env = append(os.Environ(), inScopeEnv+"="+t.Name())
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "--- PASS: "+t.Name()) {
		t.Fatalf("the test's run in a scope of its own = %v, output:\n%s", err, out)
	}
	return false
}

// cgroupFileLines returns the lines of the file at path, with a cgroup listing's `0::` prefix cut from each.
func cgroupFileLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimPrefix(line, "0::")
	}
	return lines
}

func TestRunTierMemoryCapKillsARunawayCommandAndNamesTheCap(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	if !proc.MemoryCapCoversTree() {
		t.Skip("this host has no systemd user manager that caps a scope's memory")
	}

	const memoryMB = 64
	dir := t.TempDir()
	var stderr bytes.Buffer
	request := testRequest{root: dir, stderr: &stderr, timeoutUnit: 30 * time.Second, pipeWaitDelay: defaultPipeWaitDelay}
	// tail keeps a line with no newline in memory, and the zero bytes hold none, so it grows past the cap.
	// They reach it through a pipe, as tail seeks past a device file it can size.
	// head stops them at a fixed 256 MB, so a cap that does not hold fails the test and never the machine.
	run := tierRun{
		number: 1,
		tier: gateslot.Tier{
			Command: "head -c 268435456 /dev/zero | tail", Counter: counterGoJSON, TimeoutMin: 1, MemoryMB: memoryMB,
		},
		invocations: []invocation{{dir: dir}},
	}

	// The scope starts through the user manager's bus, which the whole environment names.
	result := runTier(context.Background(), io.Discard, run, os.Environ(), request)

	if result.refusal != "" {
		t.Fatalf("runTier() refusal = %q; want the tier to run under its cap", result.refusal)
	}
	capLine := gaterun.TierMemoryCapLine("tier1", memoryMB)
	if result.record.ExitCode == 0 {
		t.Errorf("runTier() exit = 0; want a failing exit for a command the kernel killed at its cap")
	}
	if !result.memoryStopped {
		t.Errorf("runTier() memoryStopped = false; want it set, so the run is never rerun")
	}
	if !slices.Contains(result.causes, capLine) || !strings.Contains(stderr.String(), capLine) || !strings.Contains(string(result.log), capLine+"\n") {
		t.Errorf("runTier() causes = %q, stderr = %q, log = %q; want the memory cap line in each", result.causes, stderr.String(), result.log)
	}
}

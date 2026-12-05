// farmattempt_test.go covers the request a farm attempt renders for the farm.
// Nothing is spawned.

package gatecli

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFarmRunRequest(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	root := t.TempDir()
	const treeDir = "/farm/tree"
	other := t.TempDir()
	env := []string{
		"SESSION_ONLY=1",
		"X=" + filepath.Join(root, "a"),
		"Y=" + other,
		"XDG_RUNTIME_DIR=/run/user/1000",
		"DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus",
		"HUB_SAME=1",
		"SHADOW=b",
		"MSBUILDDISABLENODEREUSE=1",
	}
	identity := buildvcs.Identity{Revision: "abc123", Modified: true}
	run := tierRun{
		number: 1,
		tier: gateslot.Tier{
			Command: "go test {targets}", TimeoutMin: 2,
			Env: map[string]string{"LYM_TEST_TIER": "0-1", "SHADOW": "a"},
		},
		invocations: []invocation{{dir: "sub", targets: []string{"./a"}}},
	}
	// The session holds SESSION_ONLY, and the hub env's, the build-server's and the tier's entries, all unchanged.
	// Only SESSION_ONLY is no gate-set name, so only it is left out.
	// Its Y differs from the call's, and the hub's SHADOW is overridden by the tier's, which equals the session's.
	request := testRequest{
		root: root, timeoutUnit: time.Minute, farmGrace: 30 * time.Second, watching: false,
		hubEnv: envconfig.Config{Vars: map[string]string{"HUB_SAME": "1", "SHADOW": "b"}},
		sessionEnv: []string{
			"SESSION_ONLY=1", "Y=/session", "HUB_SAME=1", "MSBUILDDISABLENODEREUSE=1", "LYM_TEST_TIER=0-1", "SHADOW=a",
		},
	}

	got, commands, reason := farmRunRequest(context.Background(), run, env, request, farmBuildStep{}, treeDir, identity)

	if reason != "" || len(got.Commands) != 1 || len(commands) != 1 || got.BuildKey != "" {
		t.Fatalf("farmRunRequest() = %d commands, %q, reason %q, build key %q; want one command, no reason and no build key",
			len(got.Commands), commands, reason, got.BuildKey)
	}
	sent := got.Commands[0]
	if sent.Dir != "/farm/tree/sub" || sent.Line != commands[0] {
		t.Errorf("sent command = %q in %q; want %q in /farm/tree/sub", sent.Line, sent.Dir, commands[0])
	}
	wantEnv := []string{
		"X=/farm/tree/a", "Y=" + other, "HUB_SAME=1", "MSBUILDDISABLENODEREUSE=1", "LYM_TEST_TIER=0-1", "SHADOW=a", "GOFLAGS=-count=1",
	}
	if !slices.Equal(got.Env, wantEnv) {
		t.Errorf("sent env = %q; want %q", got.Env, wantEnv)
	}
	if got.Watching || got.Revision != "abc123" || !got.Modified || got.TimeoutSeconds != 120 || got.GraceSeconds != 30 || got.Tier != "tier1" {
		t.Errorf("request = %+v; want the watchdog off, the identity abc123 modified, timeout 120 s, grace 30 s and tier1", got)
	}

	cacheFlags := []struct {
		name     string
		manual   bool
		runsLive bool
		want     string
	}{
		{"a test_cache tier keeps its results under its own cache key", false, false, "GOFLAGS=-skip=^tier1$"},
		{"a test_cache tier in a call that must start its tests keeps no cache", false, true, "GOFLAGS=-count=1"},
		{"a manual test_cache tier keeps no cache", true, false, "GOFLAGS=-count=1"},
	}
	for _, tt := range cacheFlags {
		cached := run
		cached.tier.TestCache, cached.tier.Manual = true, tt.manual
		live := request
		live.runsLive = tt.runsLive
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, _, _ := farmRunRequest(context.Background(), cached, env, live, farmBuildStep{}, treeDir, identity)
			if len(got.Env) == 0 || got.Env[len(got.Env)-1] != tt.want {
				t.Errorf("farmRunRequest() sent env = %q; want one that ends with %s", got.Env, tt.want)
			}
		})
	}

	// A build runs first, in its dir, and its timeout of 3 minutes adds to the tier's 2.
	// It gets the call's own SHADOW, which the tier's env overrides for the tier's command, and then its own env.
	// The request names the build's key, under which the farm keeps the build for the call's later runs.
	build := farmBuildStep{
		step: gateslot.BuildStep{Command: "dotnet build All.sln", Dir: "sln", Env: map[string]string{"OUT": filepath.Join(root, "out")}, TimeoutMin: 3},
		key:  "call",
	}
	got, commands, reason = farmRunRequest(context.Background(), run, env, request, build, treeDir, identity)
	wantCommands := []farmwire.TierCommand{
		{Line: "dotnet build All.sln", Dir: "/farm/tree/sln", Env: []string{"SHADOW=b", "OUT=/farm/tree/out"}},
		{Line: "go test './a'", Dir: "/farm/tree/sub"},
	}
	if reason != "" || !reflect.DeepEqual(got.Commands, wantCommands) || !slices.Equal(commands, []string{"dotnet build All.sln", "go test './a'"}) ||
		got.TimeoutSeconds != 300 || got.BuildKey != "call" {
		t.Errorf("farmRunRequest(with a build) = commands %+v, rendered %q, timeout %d s, build key %q, reason %q; want %+v, timeout 300 s, key call and no reason",
			got.Commands, commands, got.TimeoutSeconds, got.BuildKey, reason, wantCommands)
	}

	// A junit tier's command holds the gate's word ahead of its quoted args, and its build's line holds none.
	junitRun := run
	junitRun.tier.Command, junitRun.tier.Results = "pytest {args}", gateslot.ResultsJUnit
	junitRun.args = []string{"-k", "a b"}
	got, _, reason = farmRunRequest(context.Background(), junitRun, env, request, build, treeDir, identity)
	wantJUnitCommands := []farmwire.TierCommand{
		{Line: "dotnet build All.sln", Dir: "/farm/tree/sln", Env: []string{"SHADOW=b", "OUT=/farm/tree/out"}},
		{Line: `pytest --junit-xml="$LYM_JUNIT_FILE" '-k' 'a b'`, Dir: "/farm/tree/sub"},
	}
	if reason != "" || !reflect.DeepEqual(got.Commands, wantJUnitCommands) || !got.JUnitResults {
		t.Errorf("farmRunRequest(junit tier with a build) = commands %+v, JUnitResults %t, reason %q; want %+v, JUnitResults true and no reason",
			got.Commands, got.JUnitResults, reason, wantJUnitCommands)
	}

	run.invocations = []invocation{{dir: other}}
	got, _, reason = farmRunRequest(context.Background(), run, env, request, farmBuildStep{}, treeDir, identity)
	if !strings.Contains(reason, other) || len(got.Commands) != 0 {
		t.Errorf("farmRunRequest(dir outside the worktree) = %d commands, reason %q; want no command and a reason naming %s", len(got.Commands), reason, other)
	}
}

func TestToolchainCrash(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// compilerFault is the output of a tier whose compiler faulted on a farm machine while it built a test package.
	const compilerFault = "# example.com/m/a [example.com/m/b.test]\n" +
		"unexpected fault address 0x0\n" +
		"fatal error: fault\n" +
		"[signal SIGSEGV: segmentation violation code=0x80 addr=0x0 pc=0x59a15b]\n" +
		"runtime.sigpanic()\n" +
		"cmd/internal/obj.(*writer).StringTable.func1(...)\n" +
		"cmd/compile/internal/gc.dumpLinkerObj(...)\n"
	// testBinaryFault is the output of a test binary that faulted in the code under test.
	const testBinaryFault = "panic: runtime error: invalid memory address or nil pointer dereference\n" +
		"[signal SIGSEGV: segmentation violation code=0x1 addr=0x0 pc=0x4a1b2c]\n" +
		"example.com/m/a.Load(...)\n"
	tests := []struct {
		name   string
		result tierResult
		want   string
	}{
		{"a compiler fault with no failing test is a toolchain crash",
			tierResult{record: gateslot.RunRecord{ExitCode: 1}, log: []byte(compilerFault)}, "unexpected fault address"},
		{"a linker's fatal signal is a toolchain crash",
			tierResult{record: gateslot.RunRecord{ExitCode: 1}, log: []byte("fatal error: unexpected signal during runtime execution\ncmd/link/internal/ld.Main(...)\n")},
			"unexpected signal during runtime execution"},
		{"a test binary's own fault is no toolchain crash",
			tierResult{record: gateslot.RunRecord{ExitCode: 1}, log: []byte(testBinaryFault)}, ""},
		{"a compile error that names a toolchain frame but no fault is no toolchain crash",
			tierResult{record: gateslot.RunRecord{ExitCode: 1}, log: []byte("internal compiler error: bad type\ncmd/compile/internal/types2.(*Checker).expr(...)\n")}, ""},
		{"a test binary's fault followed by another package's output quoting a toolchain frame is no toolchain crash",
			tierResult{record: gateslot.RunRecord{ExitCode: 1}, log: []byte(
				"[signal SIGSEGV: segmentation violation code=0x1 addr=0x0 pc=0x4a1b2c]\nFAIL\texample.com/m/a\t0.01s\n" +
					"cmd/compile/internal/gc.Main(...)\nok  \texample.com/m/b\t0.01s\n")}, ""},
		{"a run with a failing test is no toolchain crash",
			tierResult{record: gateslot.RunRecord{ExitCode: 1, Failed: 1}, log: []byte(compilerFault)}, ""},
		{"a timed-out run is no toolchain crash",
			tierResult{record: gateslot.RunRecord{ExitCode: 1, TimedOut: true}, log: []byte(compilerFault)}, ""},
		{"a passing run is no toolchain crash",
			tierResult{log: []byte(compilerFault)}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := toolchainCrash(tt.result); got != tt.want {
				t.Errorf("toolchainCrash() = %q; want %q", got, tt.want)
			}
		})
	}
}

func TestSplitMissingDependencies(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	module := farmwire.Dependency{Name: "example.com/m", Version: "v1.0.0"}
	nunit := farmwire.Dependency{Name: "NUnit", Version: "4.3.2", Language: farmwire.Language("dotnet")}
	sdk := farmwire.Dependency{Name: "Microsoft.NET.Test.Sdk", Version: "17.14.1", Language: farmwire.Language("dotnet")}
	python := farmwire.Dependency{Name: "requests", Version: "2.0.0", Language: "python"}

	own, groups := splitMissingDependencies([]farmwire.Dependency{nunit, module, python, sdk})

	if want := []farmwire.Dependency{module}; !reflect.DeepEqual(own, want) {
		t.Errorf("splitMissingDependencies() own = %+v; want %+v", own, want)
	}
	wantGroups := []dependencyGroup{
		{language: farmwire.Language("dotnet"), missing: []farmwire.Dependency{nunit, sdk}},
		{language: "python", missing: []farmwire.Dependency{python}},
	}
	if !reflect.DeepEqual(groups, wantGroups) {
		t.Errorf("splitMissingDependencies() groups = %+v; want %+v", groups, wantGroups)
	}
}

func TestFarmTierRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	pinned := map[string]string{"GOFLAGS": "-p={parallel}", "GOMAXPROCS": "4"}
	tests := []struct {
		name         string
		tierEnv      map[string]string
		tierParallel map[string]map[string]int
		threads      int
		wantParallel int
		wantEnv      []string
	}{
		{"TheFarmsThreadsSetParallelAndGOMAXPROCS", pinned, nil, 16, 16, []string{"GOFLAGS=-p=16", "GOMAXPROCS=16"}},
		{"AnEntryForTheTierOnThisFarmBeatsTheThreads", pinned, map[string]map[string]int{"septim": {"tier1": 6}}, 16, 6, []string{"GOFLAGS=-p=6", "GOMAXPROCS=6"}},
		{"AnEntryForAnotherTierLeavesTheThreads", pinned, map[string]map[string]int{"septim": {"tier2": 6}}, 16, 16, []string{"GOFLAGS=-p=16", "GOMAXPROCS=16"}},
		{"AnEntryForAnotherFarmLeavesTheThreads", pinned, map[string]map[string]int{"octavia": {"tier1": 6}}, 16, 16, []string{"GOFLAGS=-p=16", "GOMAXPROCS=16"}},
		{"AFarmThatNamesNoThreadsKeepsThisMachinesSettings", pinned, nil, 0, 4, []string{"GOFLAGS=-p=4", "GOMAXPROCS=4"}},
		{"ATierThatSetsNoGOMAXPROCSIsGivenNone", map[string]string{"GOFLAGS": "-p={parallel}"}, nil, 16, 16, []string{"GOFLAGS=-p=16"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			run := tierRun{number: 1, tier: gateslot.Tier{Parallel: 4, Env: tt.tierEnv}}
			before := renderTierEnv(run.tier)

			got := farmTierRun(run, gateslot.FarmConfig{TierParallel: tt.tierParallel}, "septim", tt.threads)

			if env := renderTierEnv(got.tier); got.tier.Parallel != tt.wantParallel || !slices.Equal(env, tt.wantEnv) {
				t.Errorf("farmTierRun() = parallel %d, env %q; want parallel %d, env %q", got.tier.Parallel, env, tt.wantParallel, tt.wantEnv)
			}
			if after := renderTierEnv(run.tier); !slices.Equal(after, before) {
				t.Errorf("run's own env after farmTierRun() = %q; want %q, unchanged", after, before)
			}
		})
	}
}

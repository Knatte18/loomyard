// counters_test.go covers the counters a tier names: the text they pass through and the test counts they report.

package gatecli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The counter and results values the tests' tiers set, as a hub's gate.yaml spells them.
const (
	counterGoJSON  = "go-json"
	counterVSTest  = "vstest"
	counterPytest  = "pytest"
	counterVitest  = "vitest"
	counterNextest = "nextest"
	counterJUnit   = "junit"
	resultsTRX     = "trx"
	resultsJUnit   = "junit"
)

// buildEvent renders one `go test -json` event line of a package's build, without its newline.
// The line names its package by ImportPath.
// An empty output is left out.
func buildEvent(action, output string) string {
	line := fmt.Sprintf(`{"Action":%q,"ImportPath":"example.com/p [example.com/p.test]"`, action)
	if output != "" {
		line += fmt.Sprintf(`,"Output":%q`, output)
	}
	return line + "}"
}

// goEvent renders one `go test -json` event line, without its newline.
// An empty test renders a package-level event, and an empty output is left out.
func goEvent(action, test, output string) string {
	line := fmt.Sprintf(`{"Action":%q,"Package":"example.com/p"`, action)
	if test != "" {
		line += fmt.Sprintf(`,"Test":%q`, test)
	}
	if output != "" {
		line += fmt.Sprintf(`,"Output":%q`, output)
	}
	return line + "}"
}

// goPackageEvent renders one package-level `go test -json` event line for pkg, without its newline.
// The event is stamped at offset seconds past a fixed start.
// An empty output and a zero elapsed are left out.
func goPackageEvent(pkg, action, output string, offset, elapsed float64) string {
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	event := map[string]any{"Action": action, "Package": pkg, "Time": base.Add(time.Duration(offset * float64(time.Second))).Format(time.RFC3339Nano)}
	if output != "" {
		event["Output"] = output
	}
	if elapsed != 0 {
		event["Elapsed"] = elapsed
	}
	line, err := json.Marshal(event)
	if err != nil {
		panic(err)
	}
	return string(line)
}

// numberedLines returns the n lines l1 through l<n>.
func numberedLines(n int) []string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprintf("l%d", i+1)
	}
	return lines
}

// outputEvents renders one output event per line of test, each without its newline.
// An empty test renders package-level events.
func outputEvents(test string, lines []string) []string {
	events := make([]string, len(lines))
	for i, line := range lines {
		events[i] = goEvent("output", test, line+"\n")
	}
	return events
}

// errorLinesNumbered returns count distinct lines that each state an error without a code.
func errorLinesNumbered(count int) []string {
	lines := numberedLines(count)
	for i := range lines {
		lines[i] = "error: " + lines[i]
	}
	return lines
}

func TestCounters(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	splitEvent := goEvent("output", "TestA", "=== RUN   TestA\n") + "\n"
	vstestPassed := "Passed!  - Failed:     0, Passed:    12, Skipped:     0, Total:    12, Duration: 1 s - x.dll (net8.0)\n"
	vstestFailed := "Failed!  - Failed:     2, Passed:     3, Skipped:     1, Total:     6, Duration: 2 s - y.dll (net8.0)\n"
	vstestDetailedPassed := "Test Run Successful.\nTotal tests: 1\n     Passed: 1\n Total time: 0.6 Seconds\n"
	vstestDetailedFailed := "Test Run Failed.\nTotal tests: 6\n     Passed: 3\n     Failed: 2\n    Skipped: 1\n Total time: 2.1 Seconds\n"
	vstestFailedBlocks := "  Passed Ns.Tests.Kept [3 ms]\n" +
		"  Failed Ns.Tests.EnumeratesTree [12 ms]\n  Error Message:\n   System.UnauthorizedAccessException : Access to the path '/r/bin/t' is denied.\n" +
		"  Stack Trace:\n     at System.IO.Enumeration.FileSystemEnumerator`1.Init()\n\n" +
		"  Failed Ns.Tests.Second(x: 1) [< 1 ms]\n  Error Message:\n   Assert.Equal() Failure\n"
	// long is two lines more than one failure keeps.
	long := numberedLines(failureKeptLines + 2)
	vstestLongBlock := "  Failed Ns.Tests.Long [1 ms]\n  Error Message:\n   " + strings.Join(long, "\n   ") + "\n"
	const besideFailure = "vstest-compile-error-beside-failure.txt"
	compileError := recordedLine(t, "vstest-compile-error.txt", "error CS0117")
	// Another project's compile error, moved into the block of a failed test that printed an error of its own.
	besideError := recordedLine(t, besideFailure, "error CS0117")
	besideBlock := strings.Join([]string{
		recordedLine(t, besideFailure, "Failed Breaks"), recordedLine(t, besideFailure, "Error Message:"),
		recordedLine(t, besideFailure, "error CS1002"), besideError, "", recordedLine(t, besideFailure, "Failed!  -"),
	}, "\n") + "\n"

	tests := []struct {
		name string
		kind string
		// opening are the chunks written after an invocation starts and before the boundary step.
		opening []string
		// boundary, when set, is a vstest invocation step taken between the opening chunks and writes.
		boundary func(c *vstestCounter)
		// writes are the chunks written in order.
		writes []string
		// held is the suffix of wantOut that only Flush emits.
		held         string
		wantOut      string
		wantCounts   tierCounts
		wantLaunches []gateslot.PackageLaunch
		// wantTestsRun is the per-package count of tests that ran.
		wantTestsRun map[string]int
		// wantStartedTests and wantStartedBinaries are the tests and test binaries the counter reports as started.
		wantStartedTests, wantStartedBinaries int
		// wantFailures is the failed leaf tests and unexplained failed packages the counter reports.
		wantFailures []runFailure
		// wantUnparsed is the first lines that were no JSON event.
		wantUnparsed []string
		// wantBuildErrors is the error lines the counter reports beside its failed tests.
		wantBuildErrors []string
		// wantUnfinished is the per-package tests that started and never ended.
		wantUnfinished map[string][]string
		// wantCutShort is the packages with a failed test whose test binary ended early.
		wantCutShort []string
		// wantToolSkips is the tests that skipped for a missing program or host capability.
		wantToolSkips []toolSkip
	}{
		{
			name: "a package with start, a later event and a closing pass has one launch entry",
			kind: "go-json",
			writes: []string{strings.Join([]string{
				goPackageEvent("example.com/p", "start", "", 0, 0), goPackageEvent("example.com/p", "output", "ok  \texample.com/p\t1.5s\n", 0.25, 0), goPackageEvent("example.com/p", "pass", "", 1.5, 1.5),
				goPackageEvent("example.com/q", "start", "", 1, 0), goPackageEvent("example.com/q", "output", "FAIL\texample.com/q\t0.5s\n", 1.75, 0), goPackageEvent("example.com/q", "fail", "", 2, 0.5),
			}, "\n") + "\n"},
			wantOut:             "ok  \texample.com/p\t1.5s\nFAIL\texample.com/q\t0.5s\n",
			wantStartedBinaries: 2,
			wantLaunches:        []gateslot.PackageLaunch{{Package: "example.com/p", LaunchSeconds: 0.25, ElapsedSeconds: 1.5}, {Package: "example.com/q", LaunchSeconds: 0.75, ElapsedSeconds: 0.5}},
			wantTestsRun:        map[string]int{"example.com/p": 0, "example.com/q": 0},
			wantFailures:        []runFailure{{pkg: "example.com/q"}},
		},
		{
			name: "a cached package and a package with no test files have no launch entry",
			kind: "go-json",
			writes: []string{strings.Join([]string{
				goPackageEvent("example.com/c", "start", "", 0, 0), `{"Action":"run","Package":"example.com/c","Test":"TestA"}`, `{"Action":"pass","Package":"example.com/c","Test":"TestA"}`,
				goPackageEvent("example.com/c", "output", "ok  \texample.com/c\t(cached)\n", 0.01, 0), goPackageEvent("example.com/c", "pass", "", 0.02, 0),
				goPackageEvent("example.com/n", "start", "", 0, 0), goPackageEvent("example.com/n", "output", "?   \texample.com/n\t[no test files]\n", 0.01, 0), goPackageEvent("example.com/n", "skip", "", 0.02, 0),
			}, "\n") + "\n"},
			wantOut:      "ok  \texample.com/c\t(cached)\n?   \texample.com/n\t[no test files]\n",
			wantCounts:   tierCounts{discovered: 1, passed: 1},
			wantTestsRun: map[string]int{"example.com/c": 1, "example.com/n": 0},
		},
		{
			name: "a passing and a failing test",
			kind: "go-json",
			writes: []string{strings.Join([]string{
				goEvent("run", "TestA", ""), goEvent("output", "TestA", "=== RUN   TestA\n"), goEvent("pass", "TestA", ""),
				goEvent("run", "TestB", ""), goEvent("output", "TestB", "--- FAIL: TestB (0.00s)\n"), goEvent("fail", "TestB", ""),
				goEvent("output", "", "FAIL\n"), goEvent("fail", "", ""),
			}, "\n") + "\n"},
			wantOut:      "=== RUN   TestA\n--- FAIL: TestB (0.00s)\nFAIL\n",
			wantCounts:   tierCounts{discovered: 2, passed: 1, failed: 1},
			wantTestsRun: map[string]int{"example.com/p": 2},
			wantFailures: []runFailure{{pkg: "example.com/p", test: "TestB"}},
		},
		{
			name:         "a skipped test",
			kind:         "go-json",
			writes:       []string{goEvent("run", "TestA", "") + "\n" + goEvent("skip", "TestA", "") + "\n"},
			wantCounts:   tierCounts{discovered: 1, skipped: 1},
			wantTestsRun: map[string]int{"example.com/p": 1},
		},
		{
			name: "a test that skips because a program is not on PATH or a host capability is missing is a tool skip, and one skipped for another reason is not",
			kind: "go-json",
			writes: []string{strings.Join([]string{
				goEvent("run", "TestA", ""), goEvent("output", "TestA", "    a_test.go:9: dotnet is not on PATH\n"),
				goEvent("output", "TestA", "--- SKIP: TestA (0.00s)\n"), goEvent("skip", "TestA", ""),
				goEvent("run", "TestB", ""), goEvent("output", "TestB", "    b_test.go:4: needs tier1\n"), goEvent("skip", "TestB", ""),
				goEvent("run", "TestC", ""), goEvent("output", "TestC", "    c_test.go:2: git is not on PATH, falling back\n"),
				goEvent("output", "TestC", "    c_test.go:3: needs tier1\n"), goEvent("skip", "TestC", ""),
				goEvent("run", "TestD", ""), goEvent("output", "TestD", "    d_test.go:5: tmux not found on PATH; set LYM_LOOM_TMUX to override\n"), goEvent("skip", "TestD", ""),
				goEvent("run", "TestE", ""), goEvent("output", "TestE", "    e_test.go:6: tmux not found: exec: \"tmux\": executable file not found in $PATH\n"), goEvent("skip", "TestE", ""),
				goEvent("run", "TestF", ""), goEvent("output", "TestF", "    f_test.go:7: an area needs Landlock ABI 9, and this kernel answers ABI 3 (<nil>)\n"), goEvent("skip", "TestF", ""),
				goEvent("run", "TestG", ""), goEvent("output", "TestG", "    g_test.go:8: an area needs the user bus, which busctl --user cannot reach: exit status 1\n"), goEvent("skip", "TestG", ""),
				goEvent("run", "TestI", ""), goEvent("output", "TestI", "    i_test.go:10: skipped inside a farm run: the farm run's own namespaces stand between this test and the host\n"), goEvent("skip", "TestI", ""),
				goEvent("run", "TestK", ""), goEvent("output", "TestK", "    k_test.go:12: this host has no systemd user manager that caps a scope's memory\n"), goEvent("skip", "TestK", ""),
				goEvent("run", "TestL", ""), goEvent("output", "TestL", "    l_test.go:13: this machine has no uv-managed CPython >=3.11; `uv python install` installs one\n"), goEvent("skip", "TestL", ""),
				goEvent("run", "TestM", ""), goEvent("output", "TestM", "    m_test.go:14: localhost. does not resolve on this machine: lookup localhost.: connection refused\n"), goEvent("skip", "TestM", ""),
				goEvent("run", "TestN", ""), goEvent("output", "TestN", "    n_test.go:15: no registered account on this machine holds an unexpired OAuth access token\n"), goEvent("skip", "TestN", ""),
				goEvent("run", "TestO", ""), goEvent("output", "TestO", "    o_test.go:16: this host refuses an unprivileged PID namespace, which a confined session needs: operation not permitted\n"), goEvent("skip", "TestO", ""),
				goEvent("run", "TestP", ""), goEvent("output", "TestP", "    p_test.go:17: this user manager does not hand the cpu controller to its scopes\n"), goEvent("skip", "TestP", ""),
				goEvent("run", "TestQ", ""), goEvent("output", "TestQ", "    q_test.go:18: this host lists no memory.events for the test process's cgroup: no such file\n"), goEvent("skip", "TestQ", ""),
				goEvent("run", "TestR", ""), goEvent("output", "TestR", "    r_test.go:19: this host lists no cgroup v2 path for a process\n"), goEvent("skip", "TestR", ""),
				goEvent("run", "TestS", ""), goEvent("output", "TestS", "    s_test.go:20: this kernel does not list a process's children in /proc\n"), goEvent("skip", "TestS", ""),
				goEvent("run", "TestT", ""), goEvent("output", "TestT", "    t_test.go:21: this host keeps no dpkg status at /var/lib/dpkg/status\n"), goEvent("skip", "TestT", ""),
				goEvent("run", "TestV", ""), goEvent("output", "TestV", "    v_test.go:23: git 2.43.0 is below 2.48, which a relative worktree gitdir needs\n"), goEvent("skip", "TestV", ""),
				goEvent("run", "TestW", ""), goEvent("output", "TestW", "    w_test.go:24: this git cannot create a reftable repository\n"), goEvent("skip", "TestW", ""),
				goEvent("run", "TestX", ""), goEvent("output", "TestX", "    x_test.go:25: vitest is not in npm's local cache\n"), goEvent("skip", "TestX", ""),
				goEvent("run", "TestY", ""), goEvent("output", "TestY", "    y_test.go:26: npm's local cache cannot resolve the project\n"), goEvent("skip", "TestY", ""),
				goEvent("run", "TestZ", ""), goEvent("output", "TestZ", "    z_test.go:27: cargo-nextest is not installed\n"), goEvent("skip", "TestZ", ""),
				goEvent("run", "TestAB", ""), goEvent("output", "TestAB", "    ab_test.go:28: pytest is not in uv's local cache\n"), goEvent("skip", "TestAB", ""),
			}, "\n") + "\n"},
			wantOut: "    a_test.go:9: dotnet is not on PATH\n--- SKIP: TestA (0.00s)\n    b_test.go:4: needs tier1\n" +
				"    c_test.go:2: git is not on PATH, falling back\n    c_test.go:3: needs tier1\n" +
				"    d_test.go:5: tmux not found on PATH; set LYM_LOOM_TMUX to override\n" +
				"    e_test.go:6: tmux not found: exec: \"tmux\": executable file not found in $PATH\n" +
				"    f_test.go:7: an area needs Landlock ABI 9, and this kernel answers ABI 3 (<nil>)\n" +
				"    g_test.go:8: an area needs the user bus, which busctl --user cannot reach: exit status 1\n" +
				"    i_test.go:10: skipped inside a farm run: the farm run's own namespaces stand between this test and the host\n" +
				"    k_test.go:12: this host has no systemd user manager that caps a scope's memory\n" +
				"    l_test.go:13: this machine has no uv-managed CPython >=3.11; `uv python install` installs one\n" +
				"    m_test.go:14: localhost. does not resolve on this machine: lookup localhost.: connection refused\n" +
				"    n_test.go:15: no registered account on this machine holds an unexpired OAuth access token\n" +
				"    o_test.go:16: this host refuses an unprivileged PID namespace, which a confined session needs: operation not permitted\n" +
				"    p_test.go:17: this user manager does not hand the cpu controller to its scopes\n" +
				"    q_test.go:18: this host lists no memory.events for the test process's cgroup: no such file\n" +
				"    r_test.go:19: this host lists no cgroup v2 path for a process\n" +
				"    s_test.go:20: this kernel does not list a process's children in /proc\n" +
				"    t_test.go:21: this host keeps no dpkg status at /var/lib/dpkg/status\n" +
				"    v_test.go:23: git 2.43.0 is below 2.48, which a relative worktree gitdir needs\n" +
				"    w_test.go:24: this git cannot create a reftable repository\n" +
				"    x_test.go:25: vitest is not in npm's local cache\n" +
				"    y_test.go:26: npm's local cache cannot resolve the project\n" +
				"    z_test.go:27: cargo-nextest is not installed\n" +
				"    ab_test.go:28: pytest is not in uv's local cache\n",
			wantCounts:   tierCounts{discovered: 24, skipped: 24},
			wantTestsRun: map[string]int{"example.com/p": 24},
			wantToolSkips: []toolSkip{
				{pkg: "example.com/p", test: "TestA", reason: "a_test.go:9: dotnet is not on PATH"},
				{pkg: "example.com/p", test: "TestD", reason: "d_test.go:5: tmux not found on PATH; set LYM_LOOM_TMUX to override"},
				{pkg: "example.com/p", test: "TestE", reason: "e_test.go:6: tmux not found: exec: \"tmux\": executable file not found in $PATH"},
				{pkg: "example.com/p", test: "TestF", reason: "f_test.go:7: an area needs Landlock ABI 9, and this kernel answers ABI 3 (<nil>)"},
				{pkg: "example.com/p", test: "TestG", reason: "g_test.go:8: an area needs the user bus, which busctl --user cannot reach: exit status 1"},
				{pkg: "example.com/p", test: "TestI", reason: "i_test.go:10: skipped inside a farm run: the farm run's own namespaces stand between this test and the host"},
				{pkg: "example.com/p", test: "TestK", reason: "k_test.go:12: this host has no systemd user manager that caps a scope's memory"},
				{pkg: "example.com/p", test: "TestL", reason: "l_test.go:13: this machine has no uv-managed CPython >=3.11; `uv python install` installs one"},
				{pkg: "example.com/p", test: "TestM", reason: "m_test.go:14: localhost. does not resolve on this machine: lookup localhost.: connection refused"},
				{pkg: "example.com/p", test: "TestO", reason: "o_test.go:16: this host refuses an unprivileged PID namespace, which a confined session needs: operation not permitted"},
				{pkg: "example.com/p", test: "TestP", reason: "p_test.go:17: this user manager does not hand the cpu controller to its scopes"},
				{pkg: "example.com/p", test: "TestQ", reason: "q_test.go:18: this host lists no memory.events for the test process's cgroup: no such file"},
				{pkg: "example.com/p", test: "TestR", reason: "r_test.go:19: this host lists no cgroup v2 path for a process"},
				{pkg: "example.com/p", test: "TestS", reason: "s_test.go:20: this kernel does not list a process's children in /proc"},
				{pkg: "example.com/p", test: "TestT", reason: "t_test.go:21: this host keeps no dpkg status at /var/lib/dpkg/status"},
				{pkg: "example.com/p", test: "TestV", reason: "v_test.go:23: git 2.43.0 is below 2.48, which a relative worktree gitdir needs"},
				{pkg: "example.com/p", test: "TestW", reason: "w_test.go:24: this git cannot create a reftable repository"},
				{pkg: "example.com/p", test: "TestX", reason: "x_test.go:25: vitest is not in npm's local cache"},
				{pkg: "example.com/p", test: "TestY", reason: "y_test.go:26: npm's local cache cannot resolve the project"},
				{pkg: "example.com/p", test: "TestZ", reason: "z_test.go:27: cargo-nextest is not installed"},
				{pkg: "example.com/p", test: "TestAB", reason: "ab_test.go:28: pytest is not in uv's local cache"},
			},
		},
		{
			name: "tests that started and never passed, failed or skipped are unfinished, as a killed test binary leaves them",
			kind: "go-json",
			writes: []string{strings.Join([]string{
				goEvent("start", "", ""),
				goEvent("run", "TestA", ""), goEvent("pass", "TestA", ""),
				goEvent("run", "TestAA", ""), goEvent("pause", "TestAA", ""),
				goEvent("run", "TestB", ""), goEvent("pause", "TestB", ""), goEvent("cont", "TestB", ""), goEvent("run", "TestB/sub", ""),
				goEvent("run", "TestC", ""), goEvent("fail", "TestC", ""),
			}, "\n") + "\n"},
			wantStartedTests: 5, wantStartedBinaries: 1,
			wantCounts:     tierCounts{discovered: 5, passed: 1, failed: 1},
			wantTestsRun:   map[string]int{"example.com/p": 5},
			wantFailures:   []runFailure{{pkg: "example.com/p", test: "TestC"}},
			wantUnfinished: map[string][]string{"example.com/p": {"TestB", "TestB/sub", "TestAA"}},
		},
		{
			name: "subtests count each",
			kind: "go-json",
			writes: []string{strings.Join([]string{
				goEvent("run", "TestA", ""), goEvent("run", "TestA/sub", ""), goEvent("pass", "TestA/sub", ""), goEvent("pass", "TestA", ""),
			}, "\n") + "\n"},
			wantCounts:   tierCounts{discovered: 2, passed: 2},
			wantTestsRun: map[string]int{"example.com/p": 2},
		},
		{
			name: "a failed subtest is named with its error lines and its failed parent is left out",
			kind: "go-json",
			writes: []string{strings.Join([]string{
				goEvent("run", "TestA", ""), goEvent("output", "TestA", "=== RUN   TestA\n"),
				goEvent("run", "TestA/sub", ""), goEvent("output", "TestA/sub", "=== RUN   TestA/sub\n"),
				goEvent("output", "TestA/sub", "    a_test.go:12: got 1; want 2\n"), goEvent("output", "TestA/sub", "    a_test.go:13: second\n"),
				goEvent("output", "TestA/sub", "    --- FAIL: TestA/sub (0.00s)\n"), goEvent("fail", "TestA/sub", ""),
				goEvent("output", "TestA", "--- FAIL: TestA (0.00s)\n"), goEvent("fail", "TestA", ""),
				goEvent("run", "TestB", ""), goEvent("output", "TestB", "    b_test.go:5: passing note\n"), goEvent("pass", "TestB", ""),
			}, "\n") + "\n"},
			wantOut: "=== RUN   TestA\n=== RUN   TestA/sub\n    a_test.go:12: got 1; want 2\n    a_test.go:13: second\n    --- FAIL: TestA/sub (0.00s)\n--- FAIL: TestA (0.00s)\n" +
				"    b_test.go:5: passing note\n",
			wantCounts:   tierCounts{discovered: 3, passed: 1, failed: 2},
			wantTestsRun: map[string]int{"example.com/p": 3},
			wantFailures: []runFailure{{pkg: "example.com/p", test: "TestA/sub", lines: []string{"a_test.go:12: got 1; want 2", "a_test.go:13: second"}}},
		},
		{
			name: "a failed test keeps its first failureKeptLines lines and counts the rest",
			kind: "go-json",
			writes: []string{strings.Join(slices.Concat(
				[]string{goEvent("run", "TestA", "")}, outputEvents("TestA", long), []string{goEvent("fail", "TestA", "")},
			), "\n") + "\n"},
			wantOut:      strings.Join(long, "\n") + "\n",
			wantCounts:   tierCounts{discovered: 1, failed: 1},
			wantTestsRun: map[string]int{"example.com/p": 1},
			wantFailures: []runFailure{{pkg: "example.com/p", test: "TestA", lines: long[:failureKeptLines], dropped: 2}},
		},
		{
			name: "a package that fails outside any test keeps its first failureKeptLines lines and counts the rest",
			kind: "go-json",
			writes: []string{strings.Join(slices.Concat(
				[]string{goEvent("start", "", "")}, outputEvents("", long), []string{goEvent("fail", "", "")},
			), "\n") + "\n"},
			wantOut:             strings.Join(long, "\n") + "\n",
			wantStartedBinaries: 1,
			wantTestsRun:        map[string]int{"example.com/p": 0},
			wantFailures:        []runFailure{{pkg: "example.com/p", lines: long[:failureKeptLines], dropped: 2}},
		},
		{
			name: "a package whose build failed is a failure with its build output",
			kind: "go-json",
			writes: []string{strings.Join([]string{
				buildEvent("build-output", "# example.com/p\n"), buildEvent("build-output", "x.go:3:2: undefined: y\n"), buildEvent("build-fail", ""),
				goEvent("start", "", ""), goEvent("output", "", "FAIL\texample.com/p [build failed]\n"),
				`{"Action":"fail","Package":"example.com/p","FailedBuild":"example.com/p [example.com/p.test]"}`,
			}, "\n") + "\n"},
			wantOut:      "# example.com/p\nx.go:3:2: undefined: y\nFAIL\texample.com/p [build failed]\n",
			wantTestsRun: map[string]int{"example.com/p": 0},
			wantFailures: []runFailure{{pkg: "example.com/p", lines: []string{"x.go:3:2: undefined: y"}, build: true}},
		},
		{
			name: "a package that panics outside any test is a failure with its own lines",
			kind: "go-json",
			writes: []string{strings.Join([]string{
				goEvent("start", "", ""), goEvent("output", "", "panic: init failed\n"), goEvent("output", "", "goroutine 1 [running]:\n"),
				goEvent("output", "", "FAIL\texample.com/p\t0.01s\n"), goEvent("fail", "", ""),
			}, "\n") + "\n"},
			wantOut:             "panic: init failed\ngoroutine 1 [running]:\nFAIL\texample.com/p\t0.01s\n",
			wantStartedBinaries: 1,
			wantTestsRun:        map[string]int{"example.com/p": 0},
			wantFailures:        []runFailure{{pkg: "example.com/p", lines: []string{"panic: init failed", "goroutine 1 [running]:"}}},
		},
		{
			name: "a package whose test panics is cut short, since its test binary prints no closing FAIL",
			kind: "go-json",
			writes: []string{strings.Join([]string{
				goEvent("start", "", ""), goEvent("run", "TestA", ""), goEvent("output", "TestA", "panic: boom\n"), goEvent("fail", "TestA", ""),
				goEvent("output", "", "FAIL\texample.com/p\t0.01s\n"), goEvent("fail", "", ""),
			}, "\n") + "\n"},
			wantOut:          "panic: boom\nFAIL\texample.com/p\t0.01s\n",
			wantCounts:       tierCounts{discovered: 1, failed: 1},
			wantStartedTests: 1, wantStartedBinaries: 1,
			wantTestsRun: map[string]int{"example.com/p": 1},
			wantFailures: []runFailure{{pkg: "example.com/p", test: "TestA", lines: []string{"panic: boom"}}},
			wantCutShort: []string{"example.com/p"},
		},
		{
			name: "a package whose test binary go test reports ended by SIGKILL is a failure marked killed",
			kind: "go-json",
			writes: []string{strings.Join([]string{
				goEvent("start", "", ""), goEvent("output", "", "signal: killed\n"),
				goEvent("output", "", "FAIL\texample.com/p\t0.01s\n"), goEvent("fail", "", ""),
			}, "\n") + "\n"},
			wantOut:             "signal: killed\nFAIL\texample.com/p\t0.01s\n",
			wantStartedBinaries: 1,
			wantTestsRun:        map[string]int{"example.com/p": 0},
			wantFailures:        []runFailure{{pkg: "example.com/p", lines: []string{"signal: killed"}, killed: true}},
		},
		{
			name: "a package whose test binary was killed in the middle of a test says so in its own failure",
			kind: "go-json",
			writes: []string{strings.Join([]string{
				goEvent("start", "", ""), goEvent("run", "TestA", ""), goEvent("output", "TestA", "signal: killed\n"),
				goEvent("output", "", "FAIL\texample.com/p\t0.01s\n"), goEvent("fail", "", ""),
			}, "\n") + "\n"},
			wantOut:          "signal: killed\nFAIL\texample.com/p\t0.01s\n",
			wantCounts:       tierCounts{discovered: 1},
			wantStartedTests: 1, wantStartedBinaries: 1,
			wantTestsRun:   map[string]int{"example.com/p": 1},
			wantFailures:   []runFailure{{pkg: "example.com/p", lines: []string{"signal: killed"}, killed: true}},
			wantUnfinished: map[string][]string{"example.com/p": {"TestA"}},
		},
		{
			name: "a failed test whose name prefixes another failed test's name without a slash is still named",
			kind: "go-json",
			writes: []string{strings.Join([]string{
				goEvent("run", "TestA", ""), goEvent("fail", "TestA", ""),
				goEvent("run", "TestAB", ""), goEvent("fail", "TestAB", ""),
			}, "\n") + "\n"},
			wantCounts:   tierCounts{discovered: 2, failed: 2},
			wantTestsRun: map[string]int{"example.com/p": 2},
			wantFailures: []runFailure{{pkg: "example.com/p", test: "TestA"}, {pkg: "example.com/p", test: "TestAB"}},
		},
		{
			name: "a panic's output and a build error's non-JSON lines read as text, the non-JSON ones kept as unparsed bar status lines",
			kind: "go-json",
			writes: []string{
				"# example.com/p\nx.go:1:1: undefined: y\n" + goEvent("output", "TestA", "panic: boom\n") + "\n" + goEvent("fail", "TestA", "") + "\nFAIL\texample.com/p [build failed]\n",
			},
			wantOut:      "# example.com/p\nx.go:1:1: undefined: y\npanic: boom\nFAIL\texample.com/p [build failed]\n",
			wantCounts:   tierCounts{failed: 1},
			wantTestsRun: map[string]int{"example.com/p": 0},
			wantFailures: []runFailure{{pkg: "example.com/p", test: "TestA", lines: []string{"panic: boom"}}},
			wantUnparsed: []string{"# example.com/p", "x.go:1:1: undefined: y"},
		},
		{
			name:         "a line split across two writes",
			kind:         "go-json",
			writes:       []string{splitEvent[:20], splitEvent[20:]},
			wantOut:      "=== RUN   TestA\n",
			wantCounts:   tierCounts{},
			wantTestsRun: map[string]int{"example.com/p": 0},
		},
		{
			name:         "a trailing line with no newline comes out on Flush",
			kind:         "go-json",
			writes:       []string{"ok\n", "tail"},
			held:         "tail",
			wantOut:      "ok\ntail",
			wantCounts:   tierCounts{},
			wantUnparsed: []string{"ok", "tail"},
		},
		{
			name: "package-level events alone, as an untagged TestMain gives, discover zero and count the package at zero",
			kind: "go-json",
			writes: []string{strings.Join([]string{
				goEvent("start", "", ""), goEvent("output", "", "ok  \texample.com/p\t0.01s [no tests to run]\n"), goEvent("pass", "", ""),
			}, "\n") + "\n"},
			wantOut:             "ok  \texample.com/p\t0.01s [no tests to run]\n",
			wantCounts:          tierCounts{},
			wantStartedBinaries: 1,
			wantTestsRun:        map[string]int{"example.com/p": 0},
		},
		{
			name:       "two VSTest summary lines are summed and passed through",
			kind:       "vstest",
			writes:     []string{"Starting test run\n" + vstestPassed + vstestPassed},
			wantOut:    "Starting test run\n" + vstestPassed + vstestPassed,
			wantCounts: tierCounts{discovered: 24, passed: 24},
		},
		{
			name:       "a detailed console logger's summary of several lines is summed per outcome",
			kind:       "vstest",
			writes:     []string{vstestDetailedPassed + vstestDetailedFailed},
			wantOut:    vstestDetailedPassed + vstestDetailedFailed,
			wantCounts: tierCounts{discovered: 7, passed: 4, failed: 2, skipped: 1},
		},
		{
			name:       "a VSTest Failed! summary",
			kind:       "vstest",
			writes:     []string{vstestFailed},
			wantOut:    vstestFailed,
			wantCounts: tierCounts{discovered: 6, passed: 3, failed: 2, skipped: 1},
		},
		{
			name:       "each VSTest failed test is named with its block's lines, headings left out, up to a blank or summary line",
			kind:       "vstest",
			writes:     []string{vstestFailedBlocks + vstestFailed + "Results File: r.trx\n"},
			wantOut:    vstestFailedBlocks + vstestFailed + "Results File: r.trx\n",
			wantCounts: tierCounts{discovered: 6, passed: 3, failed: 2, skipped: 1},
			wantFailures: []runFailure{
				{test: "Ns.Tests.EnumeratesTree", lines: []string{"System.UnauthorizedAccessException : Access to the path '/r/bin/t' is denied.", "at System.IO.Enumeration.FileSystemEnumerator`1.Init()"}},
				{test: "Ns.Tests.Second(x: 1)", lines: []string{"Assert.Equal() Failure"}},
			},
		},
		{
			name:    "a VSTest failed test keeps its first failureKeptLines lines and counts the rest",
			kind:    "vstest",
			writes:  []string{vstestLongBlock},
			wantOut: vstestLongBlock,
			wantFailures: []runFailure{
				{test: "Ns.Tests.Long", lines: long[:failureKeptLines], dropped: 2},
			},
		},
		{
			name:       "a Total tests line closes a failed test's block with no blank line between",
			kind:       "vstest",
			writes:     []string{"  Failed Ns.Tests.One [1 ms]\n  Error Message:\n   boom\nTotal tests: 1\n     Failed: 1\n Total time: 1.0 Seconds\n"},
			wantOut:    "  Failed Ns.Tests.One [1 ms]\n  Error Message:\n   boom\nTotal tests: 1\n     Failed: 1\n Total time: 1.0 Seconds\n",
			wantCounts: tierCounts{discovered: 1, failed: 1},
			wantFailures: []runFailure{
				{test: "Ns.Tests.One", lines: []string{"boom"}},
			},
		},
		{
			name:       "a foreign line inside a Total tests summary is passed over, and Total time closes it",
			kind:       "vstest",
			writes:     []string{"Total tests: 2\nbuild output of another project\n     Passed: 2\n Total time: 1.0 Seconds\n     Passed: 5\n"},
			wantOut:    "Total tests: 2\nbuild output of another project\n     Passed: 2\n Total time: 1.0 Seconds\n     Passed: 5\n",
			wantCounts: tierCounts{discovered: 2, passed: 2},
		},
		{
			name:    "a VSTest result line closes a failed test's block with no blank line between",
			kind:    "vstest",
			writes:  []string{"  Failed Ns.Tests.One [1 ms]\n  Error Message:\n   boom\n  Passed Ns.Tests.Two [1 ms]\n   stray line of the passing test\n"},
			wantOut: "  Failed Ns.Tests.One [1 ms]\n  Error Message:\n   boom\n  Passed Ns.Tests.Two [1 ms]\n   stray line of the passing test\n",
			wantFailures: []runFailure{
				{test: "Ns.Tests.One", lines: []string{"boom"}},
			},
		},
		{
			name:       "a started VSTest invocation closes an open Total tests summary",
			kind:       "vstest",
			opening:    []string{"Total tests: 9\n"},
			boundary:   func(c *vstestCounter) { c.startInvocation() },
			writes:     []string{"     Passed: 4\n"},
			wantOut:    "Total tests: 9\n     Passed: 4\n",
			wantCounts: tierCounts{discovered: 9},
		},
		{
			name:     "a VSTest invocation that counted no test gives each of its error lines once after one that ran tests",
			kind:     "vstest",
			opening:  []string{vstestPassed},
			boundary: func(c *vstestCounter) { c.startInvocation() },
			writes: []string{
				"/r/A.csproj : error NU1008: Serilog\n/r/B.csproj : error NU1008: NUnit\n",
				"  /r/A.csproj : error NU1008: Serilog\n    2 Error(s)\n",
			},
			wantOut: vstestPassed + "/r/A.csproj : error NU1008: Serilog\n/r/B.csproj : error NU1008: NUnit\n" +
				"  /r/A.csproj : error NU1008: Serilog\n    2 Error(s)\n",
			wantCounts:   tierCounts{discovered: 12, passed: 12},
			wantUnparsed: []string{"/r/A.csproj : error NU1008: Serilog", "/r/B.csproj : error NU1008: NUnit"},
		},
		{
			name:         "later error lines never push a VSTest compile error out of the report",
			kind:         "vstest",
			writes:       []string{compileError + "\n" + strings.Join(errorLinesNumbered(unparsedLines), "\n") + "\n"},
			wantOut:      compileError + "\n" + strings.Join(errorLinesNumbered(unparsedLines), "\n") + "\n",
			wantUnparsed: append([]string{compileError}, errorLinesNumbered(unparsedLines)[1:]...),
		},
		{
			name:            "another project's compile error inside a VSTest failed test's block is a build error, and a test's own is not",
			kind:            "vstest",
			writes:          []string{besideBlock},
			wantOut:         besideBlock,
			wantCounts:      tierCounts{discovered: 4, passed: 1, failed: 2, skipped: 1},
			wantFailures:    []runFailure{{test: "Breaks", lines: []string{"out: error CS1002: printed by the test", besideError}}},
			wantBuildErrors: []string{besideError},
		},
		{
			name:       "a results file that replaces a VSTest invocation closes its open Total tests summary",
			kind:       "vstest",
			opening:    []string{"Total tests: 9\n"},
			boundary:   func(c *vstestCounter) { c.replaceInvocation(trxResults{counts: tierCounts{discovered: 1, passed: 1}}) },
			writes:     []string{"     Passed: 4\n"},
			wantOut:    "Total tests: 9\n     Passed: 4\n",
			wantCounts: tierCounts{discovered: 1, passed: 1},
		},
		{
			name:         "an exit-code run counts nothing and keeps its last lines",
			kind:         "exit-code",
			writes:       []string{"checking\n\n" + strings.Join(numberedLines(unparsedLines), "\n") + "\n"},
			wantOut:      "checking\n\n" + strings.Join(numberedLines(unparsedLines), "\n") + "\n",
			wantUnparsed: numberedLines(unparsedLines),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var out bytes.Buffer
			c, err := newCounter(tt.kind, &out)
			if err != nil {
				t.Fatalf("newCounter(%q) error = %v; want nil", tt.kind, err)
			}
			write := func(chunks []string) {
				t.Helper()
				for _, chunk := range chunks {
					if n, err := c.Write([]byte(chunk)); n != len(chunk) || err != nil {
						t.Fatalf("Write(%q) = %d, %v; want %d, nil", chunk, n, err, len(chunk))
					}
				}
			}
			if tt.boundary != nil {
				vstest := c.(*vstestCounter)
				vstest.startInvocation()
				write(tt.opening)
				tt.boundary(vstest)
			}
			write(tt.writes)
			if want := strings.TrimSuffix(tt.wantOut, tt.held); out.String() != want {
				t.Errorf("output before Flush = %q; want %q", out.String(), want)
			}
			if err := c.Flush(); err != nil {
				t.Fatalf("Flush() error = %v; want nil", err)
			}
			if out.String() != tt.wantOut {
				t.Errorf("output = %q; want %q", out.String(), tt.wantOut)
			}
			if got := c.Counts(); got != tt.wantCounts {
				t.Errorf("Counts() = %+v; want %+v", got, tt.wantCounts)
			}
			result := c.result()
			if !slices.Equal(result.launches, tt.wantLaunches) {
				t.Errorf("launches = %+v; want %+v", result.launches, tt.wantLaunches)
			}
			if !maps.Equal(result.testsRun, tt.wantTestsRun) {
				t.Errorf("testsRun = %v; want %v", result.testsRun, tt.wantTestsRun)
			}
			if result.startedTests != tt.wantStartedTests || result.startedBinaries != tt.wantStartedBinaries {
				t.Errorf("started = %d, %d; want %d, %d", result.startedTests, result.startedBinaries, tt.wantStartedTests, tt.wantStartedBinaries)
			}
			if diff := cmp.Diff(tt.wantFailures, result.failures, cmp.AllowUnexported(runFailure{})); diff != "" {
				t.Errorf("failures mismatch (-want +got):\n%s", diff)
			}
			if !slices.Equal(result.unparsed, tt.wantUnparsed) {
				t.Errorf("unparsed = %q; want %q", result.unparsed, tt.wantUnparsed)
			}
			if !slices.Equal(result.buildErrors, tt.wantBuildErrors) {
				t.Errorf("buildErrors = %q; want %q", result.buildErrors, tt.wantBuildErrors)
			}
			if diff := cmp.Diff(tt.wantUnfinished, result.unfinished); diff != "" {
				t.Errorf("unfinished mismatch (-want +got):\n%s", diff)
			}
			if !slices.Equal(result.cutShort, tt.wantCutShort) {
				t.Errorf("cutShort = %q; want %q", result.cutShort, tt.wantCutShort)
			}
			if diff := cmp.Diff(tt.wantToolSkips, result.toolSkips, cmp.AllowUnexported(toolSkip{})); diff != "" {
				t.Errorf("toolSkips mismatch (-want +got):\n%s", diff)
			}
		})
	}

	t.Run("an unknown kind is an error", func(t *testing.T) {
		t.Parallel()

		if _, err := newCounter("tap", &bytes.Buffer{}); err == nil {
			t.Error("newCounter(\"tap\") error = nil; want an error")
		}
	})
}

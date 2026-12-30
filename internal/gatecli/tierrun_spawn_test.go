//go:build !windows

// tierrun_spawn_test.go tests the tier runs that start a POSIX shell and the commands it runs,
// covering the verdict read from VSTest results files, the command line and env line,
// the kill of processes that left a command's process group,
// and the priority and core limit of the tier and build shells.

package gatecli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// linesOf returns the lines of the file at path, or none when the file does not exist.
func linesOf(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func TestRunTierReadsTheVSTestResultsFile(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	trx := func(results, runInfos string) string {
		return `<?xml version="1.0" encoding="utf-8"?>
<TestRun xmlns="http://microsoft.com/schemas/VisualStudio/TeamTest/2010">
  <Results>` + results + `</Results>
  <ResultSummary outcome="Completed"><RunInfos>` + runInfos + `</RunInfos></ResultSummary>
</TestRun>
`
	}
	const passed = `<UnitTestResult testName="Ns.Tests.Kept" outcome="Passed" />`
	const failed = `<UnitTestResult testName="Ns.Tests.Broken" outcome="Failed"><Output><ErrorInfo>
<Message>Assert.That failed
  Expected: 1</Message><StackTrace>   at Ns.Tests.Broken() in Tests.cs:line 9</StackTrace></ErrorInfo></Output></UnitTestResult>`
	failedOther := strings.ReplaceAll(failed, "Broken", "Other")
	const crash = `<RunInfo outcome="Error"><Text>The active test run was aborted. Reason: Test host process crashed : Fatal error.
The test running when the crash occurred: Ns.Tests.Kept</Text></RunInfo>`
	const warning = `<RunInfo outcome="Warning"><Text>No test matches the given testcase filter</Text></RunInfo>`
	crashLine := "gate test: the test results file of tier0 reports: The active test run was aborted. Reason: Test host process crashed : Fatal error.; The test running when the crash occurred: Ns.Tests.Kept"
	// The texts of the two aborted runs are cut from real ones of 2026-12-30, under the .NET SDK 10.0.116 and NUnit 4.3.2.
	// One is of a test that threw on 16 threads at once, and the other of a test that called Environment.FailFast.
	const (
		clrAbort      = "The active test run was aborted. Reason: Test host process crashed : Fatal error.\nInternal CLR error. (0x80131506)"
		failFastAbort = "The active test run was aborted. Reason: Test host process crashed : Process terminated.\nPROBE the code died\n   at System.Environment.FailFast(System.String)"
		// failFastReport is the line of that run's crash report that holds the error's number.
		failFastReport = `    "managed_exception_hresult": "0x80131506",`
	)
	runError := func(text string) string {
		return `<RunInfo outcome="Error"><Text>` + text + `</Text></RunInfo>`
	}
	const (
		detailedConsole = `echo 'Total tests: 1'; echo '     Passed: 1'`
		summaryOfFour   = `echo 'Passed!  - Failed:     0, Passed:     3, Skipped:     1, Total:     4, Duration: 1 s - a.dll (net8.0)'`
	)
	refusal := func(word string) string {
		return fmt.Sprintf("gate test: the words after \"--\" hold %s, which the gate sets itself because tier0 reads its results file; way forward: drop %s from the words after \"--\", then re-run the same command", word, word)
	}
	tests := []struct {
		name string
		// files is the results file each invocation's command copies, "" for an invocation whose command copies none.
		files []string
		// console is the shell text that prints the console summary;
		// empty means detailedConsole.
		console string
		// args are the call's own words after `--`;
		// nil means a detailed console logger.
		args         []string
		exit         int
		wantRecord   gateslot.RunRecord
		wantFailures []runFailure
		// wantLine is the line stderr, the log and the causes hold,
		// or "" when stderr stays empty and no cause is named.
		wantLine string
		// wantCrash names the crash that keeps the run from judging the code, empty for a run that judges it.
		wantCrash string
		// wantRefusal is the refusal that ends the run before any command starts.
		wantRefusal string
	}{
		{
			name:       "ADetailedConsoleLoggerLeavesTheCountsToTheResultsFile",
			files:      []string{trx(passed, "")},
			wantRecord: gateslot.RunRecord{Discovered: 1, Passed: 1},
		},
		{
			name:         "AFailedTestAndACrashedTestHostAreReadFromTheResultsFileNamingTheCrashAlone",
			files:        []string{trx(passed+failed, crash+warning)},
			console:      `echo '` + clrAbort + `'`,
			exit:         1,
			wantRecord:   gateslot.RunRecord{ExitCode: 1, Discovered: 2, Passed: 1, Failed: 1},
			wantFailures: []runFailure{{test: "Ns.Tests.Broken", lines: []string{"Assert.That failed", "Expected: 1", "at Ns.Tests.Broken() in Tests.cs:line 9"}}},
			wantLine:     crashLine,
		},
		{
			name:       "ATestHostThatDiedOfTheRuntimesOwnErrorIsACrash",
			files:      []string{trx("", runError(clrAbort))},
			console:    `echo '` + clrAbort + `'`,
			exit:       1,
			wantRecord: gateslot.RunRecord{ExitCode: 1},
			wantLine:   "gate test: the test results file of tier0 reports: The active test run was aborted. Reason: Test host process crashed : Fatal error.; Internal CLR error. (0x80131506)",
			wantCrash:  "internal CLR error 0x80131506",
		},
		{
			name:       "ATestHostTheCodeEndedIsAFailure",
			files:      []string{trx("", runError(failFastAbort))},
			console:    `echo '` + failFastAbort + "\n" + failFastReport + `'`,
			exit:       1,
			wantRecord: gateslot.RunRecord{ExitCode: 1},
			wantLine:   "gate test: the test results file of tier0 reports: The active test run was aborted. Reason: Test host process crashed : Process terminated.; PROBE the code died; at System.Environment.FailFast(System.String)",
		},
		{
			name:       "APassingRunKeepsItsRunMessagesOutOfTheCauses",
			files:      []string{trx(passed, crash)},
			wantRecord: gateslot.RunRecord{Discovered: 1, Passed: 1},
		},
		{
			// The middle invocation writes no file, so its console counts stand between the two files' counts.
			name:       "EachInvocationReplacesOnlyItsOwnConsoleCounts",
			files:      []string{trx(passed+failed, ""), "", trx(passed+failedOther, "")},
			console:    summaryOfFour,
			wantRecord: gateslot.RunRecord{Discovered: 8, Passed: 5, Failed: 2, Skipped: 1},
			wantFailures: []runFailure{
				{test: "Ns.Tests.Broken", lines: []string{"Assert.That failed", "Expected: 1", "at Ns.Tests.Broken() in Tests.cs:line 9"}},
				{test: "Ns.Tests.Other", lines: []string{"Assert.That failed", "Expected: 1", "at Ns.Tests.Other() in Tests.cs:line 9"}},
			},
		},
		{
			name:        "ACallThatSetsTheResultsDirectoryIsRefusedBeforeAnyCommandStarts",
			files:       []string{""},
			args:        []string{"--results-directory", "/elsewhere"},
			wantRefusal: refusal("--results-directory"),
		},
		{
			name:       "ALastConsoleLineWithNoNewlineIsReadBeforeTheFileReplacesTheCounts",
			files:      []string{trx(passed, "")},
			console:    `printf 'Passed!  - Failed:     0, Passed:     9, Skipped:     0, Total:     9, Duration: 1 s - a.dll (net8.0)'`,
			wantRecord: gateslot.RunRecord{Discovered: 1, Passed: 1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			argsLog, seenLog := filepath.Join(dir, "args"), filepath.Join(dir, "results-dirs")
			var invocations []invocation
			for i, content := range tt.files {
				one := invocation{dir: dir}
				if content != "" {
					fixture := filepath.Join(dir, fmt.Sprintf("fixture%d.trx", i))
					if err := os.WriteFile(fixture, []byte(content), 0o644); err != nil {
						t.Fatal(err)
					}
					one.targets = []string{fixture}
				}
				invocations = append(invocations, one)
			}
			console, args := tt.console, tt.args
			if console == "" {
				console = detailedConsole
			}
			if args == nil {
				args = []string{"--logger", "console;verbosity=detailed"}
			}
			command := fmt.Sprintf(`printf '%%s\n' {args} >> %[1]q; set -- {args}; while [ $# -gt 0 ] && [ "$1" != --results-directory ]; do shift; done; printf '%%s\n' "$2" >> %[2]q; fixture={targets}; if [ -n "$fixture" ]; then cp "$fixture" "$2/gate_net8.0_1.trx"; fi; %[3]s; exit %[4]d`, argsLog, seenLog, console, tt.exit)
			var stderr bytes.Buffer
			request := testRequest{root: dir, stderr: &stderr, timeoutUnit: 30 * time.Second, pipeWaitDelay: defaultPipeWaitDelay, args: args}
			run := tierRun{
				number:      0,
				tier:        gateslot.Tier{Command: command, Counter: counterVSTest, Results: resultsTRX, TimeoutMin: 1},
				invocations: invocations,
				args:        args,
			}

			result := runTierUnlisted(context.Background(), io.Discard, run, []string{"PATH=" + os.Getenv("PATH")}, request)

			if tt.wantRefusal != "" {
				if result.refusal != tt.wantRefusal {
					t.Errorf("runTier() refusal = %q; want %q", result.refusal, tt.wantRefusal)
				}
				if ran := linesOf(t, seenLog); len(ran) != 0 {
					t.Errorf("runTier() ran the command, which saw the results directories %q; want a refusal before any command", ran)
				}
				return
			}
			if result.refusal != "" {
				t.Fatalf("runTier() refusal = %q; want none", result.refusal)
			}
			got := result.record
			want := tt.wantRecord
			if got.ExitCode != want.ExitCode || got.Discovered != want.Discovered || got.Passed != want.Passed || got.Failed != want.Failed || got.Skipped != want.Skipped {
				t.Errorf("runTier() record = exit %d, discovered %d, passed %d, failed %d, skipped %d; want exit %d, discovered %d, passed %d, failed %d, skipped %d",
					got.ExitCode, got.Discovered, got.Passed, got.Failed, got.Skipped, want.ExitCode, want.Discovered, want.Passed, want.Failed, want.Skipped)
			}
			if diff := cmp.Diff(tt.wantFailures, result.failures, cmp.AllowUnexported(runFailure{})); diff != "" {
				t.Errorf("runTier() failures mismatch (-want +got):\n%s", diff)
			}
			if crash := runnerCrash(result); crash != tt.wantCrash {
				t.Errorf("runnerCrash() = %q; want %q", crash, tt.wantCrash)
			}
			wantStderr := ""
			var wantCauses []string
			if tt.wantLine != "" {
				wantStderr, wantCauses = tt.wantLine+"\n", []string{tt.wantLine}
				if !strings.Contains(string(result.log), tt.wantLine+"\n") {
					t.Errorf("runTier() log = %q; want it to hold %q", result.log, tt.wantLine)
				}
			}
			if stderr.String() != wantStderr {
				t.Errorf("runTier() stderr = %q; want %q", stderr.String(), wantStderr)
			}
			if diff := cmp.Diff(wantCauses, result.causes); diff != "" {
				t.Errorf("runTier() causes mismatch (-want +got):\n%s", diff)
			}

			seen := linesOf(t, seenLog)
			if len(seen) != len(tt.files) {
				t.Fatalf("the command saw the results directories %q; want one per invocation, %d", seen, len(tt.files))
			}
			var wantArgs []string
			for _, resultsDir := range seen {
				wantArgs = append(wantArgs, "--results-directory", resultsDir, "--logger", "trx;LogFilePrefix=gate", "--blame")
				wantArgs = append(wantArgs, args...)
				if _, err := os.Stat(resultsDir); !os.IsNotExist(err) {
					t.Errorf("results directory %s after the run: stat error %v; want it removed", resultsDir, err)
				}
			}
			if diff := cmp.Diff(wantArgs, linesOf(t, argsLog)); diff != "" {
				t.Errorf("the command's args mismatch (-want +got), want the gate's result words before the call's own:\n%s", diff)
			}
		})
	}
}

func TestRunTierKillsWhatLeftTheProcessGroup(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name string
		// tail ends the command once the escaped process is running.
		tail string
		// clearsEnv starts the escaped process with an empty environment, so only the command's scope still holds it.
		clearsEnv    bool
		wantTimedOut bool
	}{
		{name: "ACommandThatExits", tail: "exit 0"},
		{name: "ACommandThatOutlivesTheTimeout", tail: "sleep 300", wantTimedOut: true},
		{name: "ACommandThatExitsBesideAProcessWithNoEnvironment", tail: "exit 0", clearsEnv: true},
		{name: "ACommandThatOutlivesTheTimeoutBesideAProcessWithNoEnvironment", tail: "sleep 300", clearsEnv: true, wantTimedOut: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			pidFile := filepath.Join(dir, "escaped.pid")
			escape, env, timeoutUnit := "setsid", []string{"PATH=" + os.Getenv("PATH")}, time.Second
			if tt.clearsEnv {
				if !proc.MemoryCapCoversTree() {
					t.Skip("this host has no systemd user manager that runs a command in a scope")
				}
				// The scope starts through the user manager's bus, which the whole environment names, and takes a moment.
				escape, env, timeoutUnit = "setsid env -i", os.Environ(), 5*time.Second
			}
			const events = `{"Action":"run","Package":"example.com/m/p","Test":"TestDone"}' ` +
				`'{"Action":"pass","Package":"example.com/m/p","Test":"TestDone"}' ` +
				`'{"Action":"run","Package":"example.com/m/p","Test":"TestHung"}`
			// The process has escaped once it has become sleep.
			command := fmt.Sprintf(`printf '%%s\n' '%s'; %s sleep 300 >/dev/null 2>&1 & p=$!; `+
				`until [ "$(cat /proc/$p/comm)" = sleep ]; do sleep 0.01; done; echo $p > "%s"; %s`, events, escape, pidFile, tt.tail)
			request := testRequest{root: dir, stderr: io.Discard, timeoutUnit: timeoutUnit, pipeWaitDelay: defaultPipeWaitDelay}
			run := tierRun{number: 0, tier: gateslot.Tier{Command: command, Counter: counterGoJSON, TimeoutMin: 1}, invocations: []invocation{{dir: dir}}}

			result := runTier(context.Background(), io.Discard, run, env, request)

			data, err := os.ReadFile(pidFile)
			if err != nil {
				t.Fatalf("read the escaped process's pid: %v; runTier() = refusal %q, log %q", err, result.refusal, result.log)
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err != nil {
				t.Fatalf("parse the escaped process's pid %q: %v", data, err)
			}
			t.Cleanup(func() { _ = proc.SignalProcess(pid, true) })
			if result.record.TimedOut != tt.wantTimedOut {
				t.Errorf("runTier() TimedOut = %v; want %v", result.record.TimedOut, tt.wantTimedOut)
			}
			const unfinished = "example.com/m/p: TestHung"
			named := slices.ContainsFunc(result.causes, func(cause string) bool { return strings.HasSuffix(cause, unfinished) })
			if logged := strings.Contains(string(result.log), unfinished+"\n"); named != tt.wantTimedOut || logged != tt.wantTimedOut {
				t.Errorf("runTier() causes = %q, log = %q; want both to name TestHung alone as unfinished: %v", result.causes, result.log, tt.wantTimedOut)
			}
			// The killed process is reaped by whichever process adopted it, a moment after the kill.
			for deadline := time.Now().Add(10 * time.Second); proc.IsRunning(pid); time.Sleep(10 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatalf("process %d, which left the command's process group, still runs after runTier() returned; want it killed with the run", pid)
				}
			}
		})
	}
}

func TestTierAndBuildShellsRunAtLowPriorityWithCoreDumpsOff(t *testing.T) {
	tiergate.Require(t, 1)
	// The core file size limit is process-wide, so this test and its rows run alone:
	// a crashing child that another test starts meanwhile would inherit 0,
	// at which a piped core dump still runs its helper.

	out, err := execkit.Command("ps", "-o", "nice=", "-p", strconv.Itoa(os.Getpid())).Output()
	if err != nil {
		t.Fatalf("read this process's nice value: %v", err)
	}
	own, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("parse this process's nice value %q: %v", out, err)
	}
	const highestNiceness = 19
	if own >= highestNiceness {
		t.Skipf("this process already runs at nice %d, so no shell can be asked for a higher value", own)
	}
	// A request of 0 asks for the default, so a requested value stays above it.
	requested := max(1, min(own+3, highestNiceness))
	const defaultNiceness = 10
	env := []string{"PATH=" + os.Getenv("PATH")}
	var coreLimit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_CORE, &coreLimit); err != nil {
		t.Fatalf("read this process's core file size limit: %v", err)
	}
	t.Cleanup(func() {
		if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &coreLimit); err != nil {
			t.Errorf("restore this process's core file size limit: %v", err)
		}
	})
	// A child of the shell holds a soft core limit of 1 byte, at which the kernel starts no core dump helper,
	// and this process's own hard core limit.
	// The kernel's table gives a limit in bytes, and an infinite one, all bits set, as "unlimited".
	wantCoreLimits := "1 unlimited"
	if coreLimit.Max != ^uint64(0) {
		wantCoreLimits = fmt.Sprintf("%d %d", min(1, coreLimit.Max), coreLimit.Max)
	}

	tierShell := func(t *testing.T, dir, command string, request testRequest) {
		run := tierRun{number: 1, tier: gateslot.Tier{Command: command, Counter: counterGoJSON, TimeoutMin: 1}, invocations: []invocation{{dir: dir}}}
		result := runTier(context.Background(), io.Discard, run, env, request)
		if result.refusal != "" || result.record.ExitCode != 0 {
			t.Fatalf("runTier() = refusal %q, exit %d, log %q; want exit 0 and no refusal", result.refusal, result.record.ExitCode, result.log)
		}
	}
	buildShell := func(t *testing.T, dir, command string, request testRequest) {
		e := &execution{
			ctx:       context.Background(),
			out:       io.Discard,
			request:   request,
			cfg:       gateslot.Config{Build: gateslot.BuildStep{Command: command, Dir: dir, TimeoutMin: 1}},
			runLogDir: t.TempDir(),
		}
		if result, ok := e.runBuild(tierRun{number: 0}, env); !ok {
			t.Fatalf("runBuild() = refusal %q, buildFailed %v; want a passed build", result.refusal, result.buildFailed)
		}
	}
	tests := []struct {
		name string
		// niceness is the request's value, and want the nice value the shell then holds.
		niceness, want int
		run            func(t *testing.T, dir, command string, request testRequest)
	}{
		{name: "ATiersShell", niceness: requested, want: requested, run: tierShell},
		{name: "TheBuildsShell", niceness: requested, want: requested, run: buildShell},
		{name: "ATiersShellByDefault", want: defaultNiceness, run: tierShell},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if own >= tt.want {
				t.Skipf("this process already runs at nice %d, so an inherited value would satisfy %d", own, tt.want)
			}
			// Lowering the soft limit first keeps a limit this process held, or an earlier row's shell set,
			// from satisfying the row.
			if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{Cur: 0, Max: coreLimit.Max}); err != nil {
				t.Fatalf("lower this process's soft core file size limit to 0: %v", err)
			}
			dir := t.TempDir()
			nicenessFile, coreFile := filepath.Join(dir, "niceness"), filepath.Join(dir, "core")
			// The nice value is set after the shell starts, so the command waits until it holds the value.
			// The core limit is read from the kernel's table,
			// since a shell's ulimit rounds it down to 0 blocks of 512 bytes.
			command := fmt.Sprintf(`until [ $(ps -o nice= -p $$) -eq %d ]; do sleep 0.01; done; sh -c 'ps -o nice= -p $$' > "%s"; `+
				`awk '/^Max core file size/ { print $5, $6 }' /proc/self/limits > "%s"; true`, tt.want, nicenessFile, coreFile)
			request := testRequest{root: dir, stderr: io.Discard, timeoutUnit: 30 * time.Second, pipeWaitDelay: defaultPipeWaitDelay, niceness: tt.niceness}

			tt.run(t, dir, command, request)

			if got := strings.TrimSpace(strings.Join(linesOf(t, coreFile), "\n")); got != wantCoreLimits {
				t.Errorf("the soft and hard core limits of a child of the shell = %q; want %q", got, wantCoreLimits)
			}
			if got := strings.TrimSpace(strings.Join(linesOf(t, nicenessFile), "\n")); got != strconv.Itoa(tt.want) {
				t.Errorf("the nice value of a child of the shell = %q; want %d", got, tt.want)
			}
		})
	}
}

func TestRunTierNamesEnvThatDiffersFromTheSession(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const sessionValue = "/session/CommonLib"
	session := []string{"COMMONLIB_REPO=" + sessionValue, "SAME=x"}
	const differingLine = "gate test: tier1 runs with env values that differ from this session's environment: COMMONLIB_REPO=/tier/CommonLib; " +
		"a result of tier1 reflects the tier's values, not the session's; " +
		"way forward: read the result under those values, or change tiers.tier1.env with \"lym config gate\" from the prime"
	tests := []struct {
		name   string
		env    map[string]string
		copies int
		// wantLine is the line stderr and the log hold,
		// or "" when stderr stays empty.
		wantLine string
	}{
		{
			name:     "AValueTheSessionSetsOtherwiseIsNamedWithoutTheSessionsValue",
			env:      map[string]string{"COMMONLIB_REPO": "/tier/CommonLib", "SAME": "x", "ONLY_TIER": "y"},
			wantLine: differingLine,
		},
		{
			name:     "CopiesPrintTheLineOnce",
			env:      map[string]string{"COMMONLIB_REPO": "/tier/CommonLib"},
			copies:   2,
			wantLine: differingLine,
		},
		{name: "ValuesTheSessionSharesOrLacksNameNothing", env: map[string]string{"SAME": "x", "ONLY_TIER": "y"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			var stderr bytes.Buffer
			request := testRequest{root: dir, stderr: &stderr, timeoutUnit: 30 * time.Second, pipeWaitDelay: defaultPipeWaitDelay, sessionEnv: session, copiesRun: tt.copies}
			run := tierRun{number: 1, tier: gateslot.Tier{Command: "true", Env: tt.env, Counter: counterGoJSON, TimeoutMin: 1}, invocations: []invocation{{dir: dir}}}

			result := runTierUnlisted(context.Background(), io.Discard, run, []string{"PATH=" + os.Getenv("PATH")}, request)

			if result.refusal != "" || result.record.ExitCode != 0 {
				t.Fatalf("runTier() = refusal %q, exit %d; want exit 0 and no refusal", result.refusal, result.record.ExitCode)
			}
			wantStderr := ""
			if tt.wantLine != "" {
				wantStderr = tt.wantLine + "\n"
			}
			if stderr.String() != wantStderr {
				t.Errorf("runTier() stderr = %q; want %q", stderr.String(), wantStderr)
			}
			if tt.wantLine != "" && !strings.Contains(string(result.log), tt.wantLine+"\n") {
				t.Errorf("runTier() log = %q; want it to hold %q", result.log, tt.wantLine)
			}
			if strings.Contains(stderr.String(), sessionValue) || strings.Contains(string(result.log), sessionValue) {
				t.Errorf("runTier() stderr = %q, log = %q; want the session's value %q in neither", stderr.String(), result.log, sessionValue)
			}
		})
	}
}

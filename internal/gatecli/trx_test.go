// trx_test.go covers reading the TRX results files of a vstest invocation and the JUnit XML results files of a test run.
// It also covers the call words the gate refuses for a tier that reads a results file, of each kind that owns some.
// It reads recordings and fixture files from a temporary directory and starts no process.

package gatecli

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeTRX writes content to the file called name inside dir.
func writeTRX(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadResultFiles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const file = `<?xml version="1.0" encoding="utf-8"?>
<TestRun xmlns="http://microsoft.com/schemas/VisualStudio/TeamTest/2010">
  <Results>
    <UnitTestResult testId="a" testName="A" outcome="Passed" />
    <UnitTestResult testName="B" outcome="Failed"><Output><ErrorInfo><Message>boom
  second</Message><StackTrace>at B()</StackTrace></ErrorInfo></Output></UnitTestResult>
    <UnitTestResult testName="C" outcome="NotExecuted" />
  </Results>
  <TestDefinitions><UnitTest id="a"><TestMethod className="Ns.Tests" name="A" /></UnitTest></TestDefinitions>
  <ResultSummary outcome="Failed"><RunInfos>
    <RunInfo outcome="Error"><Text>host crashed
running: A</Text></RunInfo>
    <RunInfo outcome="Warning"><Text>no match</Text></RunInfo>
  </RunInfos></ResultSummary>
</TestRun>
`
	trxRun := func(results string) string {
		return `<TestRun xmlns="http://microsoft.com/schemas/VisualStudio/TeamTest/2010"><Results>` + results + `</Results></TestRun>`
	}
	long := numberedLines(failureKeptLines + 3)
	failureOfB := runFailure{test: "B", lines: []string{"boom", "second", "at B()"}}

	tests := []struct {
		name string
		// reader is `trx`, `junit` or `skips`, the last a vstest invocation whose TRX files are read for tool skips alone.
		reader string
		// files are written into a fresh temporary directory.
		files map[string]string
		// recording is the results file read instead of one in the temporary directory.
		recording string
		// path is the name read inside the temporary directory;
		// an empty one reads the directory itself.
		path         string
		wantCounts   tierCounts
		wantFailures []runFailure
		// wantMessages, wantToolSkips and wantRead are what the TRX reader alone reports.
		wantMessages  []string
		wantToolSkips []toolSkip
		wantRead      bool
		// wantErr is what the JUnit reader alone reports.
		wantErr bool
	}{
		{
			name: "TRX files are summed, their outcomes mapped and only error run messages kept", reader: "trx",
			files:        map[string]string{"a.trx": file, "b.trx": file, "ignored.txt": "not a results file"},
			wantCounts:   tierCounts{discovered: 6, passed: 2, failed: 2, skipped: 2},
			wantFailures: []runFailure{failureOfB, failureOfB},
			wantMessages: []string{"host crashed; running: A", "host crashed; running: A"},
			wantRead:     true,
		},
		{
			name: "a long TRX failure keeps its first failureKeptLines lines and counts the rest", reader: "trx",
			files: map[string]string{"long.trx": trxRun(`<UnitTestResult testName="L" outcome="Failed"><Output><ErrorInfo><Message>` +
				strings.Join(long, "\n") + `</Message></ErrorInfo></Output></UnitTestResult>`)},
			wantCounts:   tierCounts{discovered: 1, failed: 1},
			wantFailures: []runFailure{{test: "L", lines: long[:failureKeptLines], dropped: 3}},
			wantRead:     true,
		},
		{
			name: "TRX Error, Timeout and Aborted count as failed and every other outcome as skipped", reader: "trx",
			files: map[string]string{"outcomes.trx": trxRun(`<UnitTestResult testName="Errored" outcome="Error" />` +
				`<UnitTestResult testName="TimedOut" outcome="Timeout" />` +
				`<UnitTestResult testName="Aborted" outcome="Aborted" />` +
				`<UnitTestResult testName="NotRun" outcome="NotExecuted" />`)},
			wantCounts:   tierCounts{discovered: 4, failed: 3, skipped: 1},
			wantFailures: []runFailure{{test: "Errored"}, {test: "TimedOut"}, {test: "Aborted"}},
			wantRead:     true,
		},
		{
			name: "a TRX skip that names a missing program is a tool skip, whether its reason is an error message or output", reader: "trx",
			files: map[string]string{"skips.trx": trxRun(`<UnitTestResult testName="M" outcome="NotExecuted"><Output><ErrorInfo><Message>farmtool is not on PATH</Message></ErrorInfo></Output></UnitTestResult>` +
				`<UnitTestResult testName="O" outcome="NotExecuted"><Output><StdOut>no farmtool on PATH</StdOut></Output></UnitTestResult>` +
				`<UnitTestResult testName="Other" outcome="NotExecuted"><Output><ErrorInfo><Message>not written yet</Message></ErrorInfo></Output></UnitTestResult>`)},
			wantCounts:    tierCounts{discovered: 3, skipped: 3},
			wantToolSkips: []toolSkip{{test: "M", reason: "farmtool is not on PATH"}, {test: "O", reason: "no farmtool on PATH"}},
			wantRead:      true,
		},
		{
			name: "TRX files read for skips alone leave the console's counts, which hold a project that wrote none", reader: "skips",
			files: map[string]string{"skips.trx": trxRun(`<UnitTestResult testName="M" outcome="NotExecuted">` +
				`<Output><ErrorInfo><Message>farmtool is not on PATH</Message></ErrorInfo></Output></UnitTestResult>`)},
			wantCounts:    tierCounts{discovered: 5, passed: 4, skipped: 1},
			wantToolSkips: []toolSkip{{test: "M", reason: "farmtool is not on PATH"}},
		},
		{
			name: "a malformed TRX file beside a readable one leaves the counts to the console and keeps the run messages", reader: "trx",
			files:        map[string]string{"good.trx": file, "torn.trx": "<TestRun"},
			wantMessages: []string{"host crashed; running: A"},
		},
		{name: "a malformed TRX file reads nothing", reader: "trx", files: map[string]string{"bad.trx": "<TestRun"}},
		{name: "a missing TRX directory reads nothing", reader: "trx", path: "none"},
		{name: "an empty TRX directory reads nothing", reader: "trx"},
		{name: "JUnit passed", reader: "junit", recording: "testdata/junit/passed.xml", wantCounts: tierCounts{discovered: 3, passed: 2, skipped: 1}},
		{
			name: "JUnit failed", reader: "junit", recording: "testdata/junit/failed.xml", wantCounts: tierCounts{discovered: 2, passed: 1, failed: 1},
			wantFailures: []runFailure{{test: "test_failing.test_breaks", lines: []string{
				"AssertionError: first line of the message",
				"second line of the message",
				"assert False",
				"def test_breaks():",
				">       assert False, \"first line of the message\\nsecond line of the message\"",
				"E       AssertionError: first line of the message",
				"E         second line of the message",
				"E       assert False",
				"test_failing.py:6: AssertionError",
			}}},
		},
		{
			name: "JUnit collection error", reader: "junit", recording: "testdata/junit/collection-error.xml", wantCounts: tierCounts{discovered: 1, failed: 1},
			wantFailures: []runFailure{{test: "test_broken", lines: []string{
				"collection failure",
				"ImportError while importing test module '/tmp/lym-1000/rwlgr/TestPytestJUnitContract4240755965/002/test_broken.py'.",
				"Hint: make sure your test modules/packages have valid Python names.",
				"Traceback:",
				"/home/knatte/.local/share/uv/python/cpython-3.12.16-linux-x86_64-gnu/lib/python3.12/importlib/__init__.py:90: in import_module",
				"return _bootstrap._gcd_import(name[level:], package, level)",
				strings.Repeat("^", 52),
				"test_broken.py:1: in <module>",
				"import module_that_does_not_exist",
				"E   ModuleNotFoundError: No module named 'module_that_does_not_exist'",
			}}},
		},
		{
			name: "JUnit parametrized test of a class", reader: "junit", recording: "testdata/junit/class-parametrized.xml", wantCounts: tierCounts{discovered: 3, passed: 2, failed: 1},
			wantFailures: []runFailure{{test: "tests.test_halves.TestHalves.test_halves_evenly[3]", lines: []string{
				"assert (3 % 2) == 0",
				"self = <test_halves.TestHalves object at 0x7b48edfaab70>, value = 3",
				"@pytest.mark.parametrize(\"value\", [2, 3])",
				"def test_halves_evenly(self, value):",
				">       assert value % 2 == 0",
				"E       assert (3 % 2) == 0",
				"app/tests/test_halves.py:7: AssertionError",
			}}},
		},
		{name: "JUnit no tests", reader: "junit", recording: "testdata/junit/no-tests.xml"},
		{name: "JUnit fixed tests", reader: "junit", recording: "testdata/junit/failed-fixed.xml", wantCounts: tierCounts{discovered: 2, passed: 2}},
		{name: "JUnit fixed collection error", reader: "junit", recording: "testdata/junit/collection-error-fixed.xml", wantCounts: tierCounts{discovered: 1, passed: 1}},
		{name: "JUnit fixed parametrized test", reader: "junit", recording: "testdata/junit/class-parametrized-fixed.xml", wantCounts: tierCounts{discovered: 2, passed: 2}},
		{name: "vitest JUnit fixed tests", reader: "junit", recording: "testdata/junit/vitest-failed-fixed.xml", wantCounts: tierCounts{discovered: 2, passed: 2}},
		{name: "vitest JUnit fixed load error", reader: "junit", recording: "testdata/junit/vitest-load-error-fixed.xml", wantCounts: tierCounts{discovered: 1, passed: 1}},
		{name: "vitest JUnit fixed unhandled rejection", reader: "junit", recording: "testdata/junit/vitest-unhandled-fixed.xml", wantCounts: tierCounts{discovered: 1, passed: 1}},
		{
			name: "vitest JUnit unhandled rejection", reader: "junit", recording: "testdata/junit/vitest-unhandled.xml", wantCounts: tierCounts{discovered: 2, passed: 1, failed: 1},
			wantFailures: []runFailure{{test: "vitest unhandled errors.Unhandled Rejection: write lost", lines: []string{
				"write lost",
				"Error: write lost",
				"❯ src/unhandled.test.ts:5:23",
				`This error originated in "src/unhandled.test.ts" test file. It doesn't mean the error was thrown inside the file itself, but while it was running.`,
				`The last test to run before this error was "halves while a write is lost". This means either:`,
				"- the error was thrown while Vitest was running this test, or",
				"- the error was thrown after the test completed, and this was the most recent test at that point.",
			}}},
		},
		{
			name: "vitest JUnit unhandled rejection of a skipped file", reader: "junit", recording: "testdata/junit/vitest-unhandled-skipped.xml",
			wantCounts: tierCounts{discovered: 5, passed: 2, failed: 1, skipped: 2},
			wantFailures: []runFailure{{test: "vitest unhandled errors.Unhandled Rejection: write lost", lines: []string{
				"write lost",
				"Error: write lost",
				"❯ src/skipped.test.ts:3:21",
				`This error originated in "src/skipped.test.ts" test file. It doesn't mean the error was thrown inside the file itself, but while it was running.`,
			}}},
		},
		{
			name: "JUnit bare testsuite root", reader: "junit", path: "bare-suite.xml",
			files:        map[string]string{"bare-suite.xml": `<testsuite name="pytest"><testcase classname="a" name="b"><failure message="boom" /></testcase></testsuite>`},
			wantCounts:   tierCounts{discovered: 1, failed: 1},
			wantFailures: []runFailure{{test: "a.b", lines: []string{"boom"}}},
		},
		{
			name: "JUnit suites inside a suite", reader: "junit", path: "nested.xml",
			files: map[string]string{"nested.xml": `<testsuites><testsuite name="outer" failures="1"><testcase classname="o" name="a"/>` +
				`<testsuite name="inner" failures="1"><testcase classname="i" name="b"><failure message="boom"/></testcase></testsuite></testsuite></testsuites>`},
			wantCounts:   tierCounts{discovered: 2, passed: 1, failed: 1},
			wantFailures: []runFailure{{test: "i.b", lines: []string{"boom"}}},
		},
		{name: "JUnit file that is no XML", reader: "junit", path: "not-xml.xml", files: map[string]string{"not-xml.xml": "this is not xml"}, wantErr: true},
		{
			name: "JUnit file in NUnit3's format", reader: "junit", path: "nunit.xml", wantErr: true,
			files: map[string]string{"nunit.xml": `<test-run total="1" failed="1" result="Failed"><test-suite><test-case name="A" result="Failed"/></test-suite></test-run>`},
		},
		{
			name: "JUnit file in xUnit's format", reader: "junit", path: "xunit.xml", wantErr: true,
			files: map[string]string{"xunit.xml": `<assemblies><assembly total="1" failed="1"><collection><test name="A" result="Fail"/></collection></assembly></assemblies>`},
		},
		{
			name: "JUnit file in TRX format", reader: "junit", path: "results.trx", wantErr: true,
			files: map[string]string{"results.trx": `<TestRun><Results><UnitTestResult testName="A" outcome="Failed"/></Results></TestRun>`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for name, content := range tt.files {
				writeTRX(t, dir, name, content)
			}
			path := tt.recording
			if path == "" {
				path = filepath.Join(dir, tt.path)
			}

			var counts tierCounts
			var failures []runFailure
			switch tt.reader {
			case "trx":
				got, read := readTRXResults(path)
				if read != tt.wantRead {
					t.Errorf("readTRXResults() read = %v; want %v", read, tt.wantRead)
				}
				if diff := cmp.Diff(tt.wantMessages, got.runMessages); diff != "" {
					t.Errorf("readTRXResults() run messages mismatch (-want +got):\n%s", diff)
				}
				if diff := cmp.Diff(tt.wantToolSkips, got.toolSkips, cmp.AllowUnexported(toolSkip{})); diff != "" {
					t.Errorf("readTRXResults() tool skips mismatch (-want +got):\n%s", diff)
				}
				if methods := readMethodResults(path); !tt.wantRead && len(methods) != 0 {
					t.Errorf("readMethodResults() = %+v beside a file that cannot be read; want none", methods)
				}
				counts, failures = got.counts, got.failures
			case "junit":
				got, err := readJUnitResults(path)
				if (err != nil) != tt.wantErr {
					t.Fatalf("readJUnitResults(%s) error = %v; want error %v", path, err, tt.wantErr)
				}
				counts, failures = got.counts, got.failures
			case "skips":
				counter, err := newCounter(counterVSTest, io.Discard)
				if err != nil {
					t.Fatal(err)
				}
				run := tierRun{tier: gateslot.Tier{Counter: counterVSTest, Results: resultsTRX}, trxDir: dir, trxForSkips: true}
				results, _ := startInvocationResults(run, counter, false, dir, nil)
				writeTRX(t, results.path, "skips.trx", tt.files["skips.trx"])
				if _, err := io.WriteString(counter, "Passed!  - Failed:     0, Passed:     4, Skipped:     1, Total:     5, Duration: 1 s - a.dll (net8.0)\n"); err != nil {
					t.Fatal(err)
				}
				results.finish(counter, 0, nil)
				if diff := cmp.Diff(tt.wantToolSkips, counter.(*vstestCounter).toolSkips, cmp.AllowUnexported(toolSkip{})); diff != "" {
					t.Errorf("tool skips mismatch (-want +got):\n%s", diff)
				}
				counts = counter.Counts()
			default:
				t.Fatalf("unknown reader %q", tt.reader)
			}
			if counts != tt.wantCounts {
				t.Errorf("%s counts = %+v; want %+v", tt.reader, counts, tt.wantCounts)
			}
			if diff := cmp.Diff(tt.wantFailures, failures, cmp.AllowUnexported(runFailure{})); diff != "" {
				t.Errorf("%s failures mismatch (-want +got):\n%s", tt.reader, diff)
			}
		})
	}
}

func TestResultsArgsRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	refusal := func(word string) string {
		return "gate test: the words after \"--\" hold " + word + ", which the gate sets itself because tier0 reads its results file; " +
			"way forward: drop " + word + " from the words after \"--\", then re-run the same command"
	}
	trxTier := gateslot.Tier{Counter: counterVSTest, Results: resultsTRX}
	junitTier := gateslot.Tier{Counter: counterPytest, Results: resultsJUnit}
	vitestTier := gateslot.Tier{Counter: counterVitest, Results: resultsJUnit}
	nextestTier := gateslot.Tier{Counter: counterNextest, Results: resultsJUnit}
	tests := []struct {
		name string
		tier gateslot.Tier
		args []string
		want string
	}{
		{name: "a results directory", tier: trxTier, args: []string{"--results-directory", "/elsewhere"}, want: refusal("--results-directory")},
		{name: "a joined results directory", tier: trxTier, args: []string{"--results-directory=/elsewhere"}, want: refusal("--results-directory=/elsewhere")},
		{name: "a trx logger with its value", tier: trxTier, args: []string{"--logger", "trx;LogFileName=mine.trx"}, want: refusal("--logger trx;LogFileName=mine.trx")},
		{name: "a joined trx logger", tier: trxTier, args: []string{"--logger:trx"}, want: refusal("--logger:trx")},
		{name: "a short trx logger", tier: trxTier, args: []string{"-l", "trx"}, want: refusal("-l trx")},
		{name: "a trx report of the testing platform", tier: trxTier, args: []string{"--report-trx"}, want: refusal("--report-trx")},
		{name: "a console logger is not refused", tier: trxTier, args: []string{"--logger", "console;verbosity=detailed"}},
		{name: "a runtime option is not refused", tier: trxTier, args: []string{"-r", "linux-x64"}},
		{name: "a tier that reads no results file refuses nothing", tier: gateslot.Tier{Counter: counterVSTest}, args: []string{"--results-directory", "/elsewhere"}},
		{name: "a vitest output file", tier: vitestTier, args: []string{"--outputFile", "out.xml"}, want: refusal("--outputFile")},
		{name: "a joined vitest output file", tier: vitestTier, args: []string{"--outputFile=out.xml"}, want: refusal("--outputFile=out.xml")},
		{name: "a vitest output file for the junit reporter", tier: vitestTier, args: []string{"--outputFile.junit=out.xml"}, want: refusal("--outputFile.junit=out.xml")},
		{name: "a vitest tier lets a pytest junit option pass", tier: vitestTier, args: []string{"--junit-xml=out.xml"}},
		{name: "a junit option", tier: junitTier, args: []string{"--junit-xml", "out.xml"}, want: refusal("--junit-xml")},
		{name: "a joined junit option", tier: junitTier, args: []string{"--junit-xml=out.xml"}, want: refusal("--junit-xml=out.xml")},
		{name: "the other junit spelling", tier: junitTier, args: []string{"--junitxml=out.xml"}, want: refusal("--junitxml=out.xml")},
		{name: "a junit tier lets a trx logger word pass", tier: junitTier, args: []string{"--logger", "trx"}},
		{name: "a trx tier lets a junit option pass", tier: trxTier, args: []string{"--junit-xml=out.xml"}},
		{name: "a nextest profile", tier: nextestTier, args: []string{"--profile", "ci"}, want: refusal("--profile")},
		{name: "a short nextest profile joined to its name", tier: nextestTier, args: []string{"-Pci"}, want: refusal("-Pci")},
		{name: "a nextest tool config file", tier: nextestTier, args: []string{"--tool-config-file=x:/c.toml"}, want: refusal("--tool-config-file=x:/c.toml")},
		{name: "a nextest filterset is not refused", tier: nextestTier, args: []string{"-E", "test(parse)"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := resultsArgsRefusal(0, tt.tier, tt.args); got != tt.want {
				t.Errorf("resultsArgsRefusal(%q) = %q; want %q", tt.args, got, tt.want)
			}
		})
	}
}

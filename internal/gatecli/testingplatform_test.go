// testingplatform_test.go runs the vstest counter over recorded output of `dotnet test` under each of its test runners.
// testdata/dotnettest/sources.txt names the command, date and versions of each recording.
// The word `host` stands there for the name of the machine it was made on.

package gatecli

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const dotnetTestRecordingsDir = "testdata/dotnettest"

// dotnetTestReading is what the gate reads from the output of one `dotnet test` run.
type dotnetTestReading struct {
	counts tierCounts
	failed []string
	// errors are the distinct codes of the error lines the failure report would list, sorted.
	errors                   []string
	noSummary, ignoredFilter bool
	endedEarly               []string
}

// dotnetTestRecordings are the recorded runs.
// Each names its file, the fixture it ran in, the words after `dotnet`, its exit code and what is read from it.
// The word RESULTS stands for the results directory of the run.
var dotnetTestRecordings = []struct {
	file, fixture string
	args          []string
	exit          int
	want          dotnetTestReading
}{
	{
		file: "vstest-failed.txt", fixture: "vstest", args: []string{"test", "P/P.csproj", "--no-build"}, exit: 1,
		want: dotnetTestReading{counts: tierCounts{discovered: 4, passed: 1, failed: 2, skipped: 1}, failed: []string{"Breaks", "Case(3)"}},
	},
	{
		file: "vstest-skipped.txt", fixture: "vstest", args: []string{"test", "P/P.csproj", "--no-build", "--filter", "FullyQualifiedName~Later"},
		want: dotnetTestReading{counts: tierCounts{discovered: 1, skipped: 1}},
	},
	{file: "vstest-no-match.txt", fixture: "vstest", args: []string{"test", "P/P.csproj", "--no-build", "--filter", "FullyQualifiedName~Nope"}},
	{
		file: "vstest-compile-error.txt", fixture: "vstest", args: []string{"test", "Green.slnx", "--no-restore"}, exit: 1,
		want: dotnetTestReading{counts: tierCounts{discovered: 1, passed: 1}, errors: []string{"CS0117"}},
	},
	{
		file: "vstest-compile-error-beside-failure.txt", fixture: "vstest", args: []string{"test", "Failing.slnx", "--no-restore"}, exit: 1,
		want: dotnetTestReading{
			counts: tierCounts{discovered: 4, passed: 1, failed: 2, skipped: 1}, failed: []string{"Breaks", "Case(3)"}, errors: []string{"CS0117"},
		},
	},
	{
		file: "analyzer-error.txt", fixture: "analyzer", args: []string{"test", "P.csproj", "--no-restore"}, exit: 1,
		want: dotnetTestReading{errors: []string{"xUnit1013"}, noSummary: true},
	},
	{
		file: "property-refused.txt", fixture: "property", args: []string{"test", "P.csproj", "--no-build", "--ignore-exit-code", "8"}, exit: 1,
		want: dotnetTestReading{errors: []string{"MSB1001"}, noSummary: true},
	},
	{
		file: "property-failed.txt", fixture: "property", args: []string{"test", "P.csproj", "--no-build"}, exit: 1,
		want: dotnetTestReading{counts: tierCounts{discovered: 4, passed: 1, failed: 2, skipped: 1}, errors: []string{"run failed"}},
	},
	{
		file: "property-filter.txt", fixture: "property", args: []string{"test", "P.csproj", "--no-build", "--", "--filter", "FullyQualifiedName~Ok", "--ignore-exit-code", "8"},
		want: dotnetTestReading{counts: tierCounts{discovered: 1, passed: 1}},
	},
	{
		file: "property-argument-filter.txt", fixture: "property",
		args: []string{"test", "P.csproj", "--no-build", "-p:TestingPlatformCommandLineArguments=--filter FullyQualifiedName~Ok --ignore-exit-code 8"},
		want: dotnetTestReading{counts: tierCounts{discovered: 1, passed: 1}},
	},
	{file: "property-no-match.txt", fixture: "property", args: []string{"test", "P.csproj", "--no-build", "--", "--filter", "FullyQualifiedName~Nope", "--ignore-exit-code", "8"}},
	{
		file: "property-exit-zero.txt", fixture: "property-exit", args: []string{"test", "P.csproj", "--no-build"},
		want: dotnetTestReading{noSummary: true, endedEarly: []string{"P.dll"}},
	},
	{
		file: "property-ignored-filter.txt", fixture: "mstest-property", args: []string{"test", "P.csproj", "--no-build", "--filter", "FullyQualifiedName~Ok"}, exit: 1,
		want: dotnetTestReading{counts: tierCounts{discovered: 4, passed: 1, failed: 2, skipped: 1}, errors: []string{"run failed"}, ignoredFilter: true},
	},
	{
		file: "platform-failed.txt", fixture: "mstest-global", args: []string{"test", "--project", "P.csproj", "--no-build", "--report-trx", "--results-directory", "RESULTS"}, exit: 2,
		want: dotnetTestReading{counts: tierCounts{discovered: 4, passed: 1, failed: 2, skipped: 1}, failed: []string{"Breaks", "Case (3)"}},
	},
	{
		file: "platform-no-match.txt", fixture: "mstest-global",
		args: []string{"test", "--project", "P.csproj", "--no-build", "--filter", "FullyQualifiedName~Nope", "--ignore-exit-code", "8"},
	},
	{
		file: "platform-refused.txt", fixture: "mstest-global", args: []string{"test", "P.csproj", "--no-build"}, exit: 1,
		want: dotnetTestReading{noSummary: true},
	},
}

// reportedErrorCode matches the code of an MSBuild error line, or the words that stand for one.
var reportedErrorCode = regexp.MustCompile(`error ([A-Za-z]+\d+|run failed)\s*:`)

// readDotnetTest returns what a vstest tier's counter reads from output, the whole output of one run.
func readDotnetTest(t *testing.T, output []byte) dotnetTestReading {
	t.Helper()
	c, err := newCounter(counterVSTest, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	c.(*vstestCounter).startInvocation()
	if _, err := c.Write(output); err != nil {
		t.Fatal(err)
	}
	if err := c.Flush(); err != nil {
		t.Fatal(err)
	}
	result := c.result()
	reading := dotnetTestReading{counts: c.Counts(), noSummary: result.noSummary, ignoredFilter: result.ignoredFilter, endedEarly: result.endedEarly}
	for _, failure := range result.failures {
		reading.failed = append(reading.failed, failure.test)
	}
	for _, line := range slices.Concat(result.unparsed, result.buildErrors) {
		code := line
		if match := reportedErrorCode.FindStringSubmatch(line); match != nil {
			code = match[1]
		}
		reading.errors = append(reading.errors, code)
	}
	slices.Sort(reading.errors)
	reading.errors = slices.Compact(reading.errors)
	return reading
}

// dotnetTestRecording returns the recorded output in file.
func dotnetTestRecording(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dotnetTestRecordingsDir, file))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// recordedLine returns the first line of the recording in file that holds part, without its newline.
func recordedLine(t *testing.T, file, part string) string {
	t.Helper()
	for line := range strings.Lines(dotnetTestRecording(t, file)) {
		if strings.Contains(line, part) {
			return strings.TrimRight(line, "\r\n")
		}
	}
	t.Fatalf("%s holds no line with %q", file, part)
	return ""
}

func TestVSTestCounterReadsEachRunnerOfDotnetTest(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, tt := range dotnetTestRecordings {
		t.Run(tt.file, func(t *testing.T) {
			t.Parallel()
			got := readDotnetTest(t, []byte(dotnetTestRecording(t, tt.file)))
			if diff := cmp.Diff(tt.want, got, cmp.AllowUnexported(dotnetTestReading{}, tierCounts{})); diff != "" {
				t.Errorf("reading of %s mismatch (-want +got):\n%s", tt.file, diff)
			}
		})
	}
}

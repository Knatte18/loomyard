// trx_test.go covers reading the TRX results files of a vstest invocation and folding them into the vstest counter.
// It also covers the call words the gate refuses for a tier that reads a results file, of each kind that owns some.
// It reads fixture files from a temporary directory and starts no process.

package gatecli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func writeTRX(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadTRXResults(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const file = `<?xml version="1.0" encoding="utf-8"?>
<TestRun xmlns="http://microsoft.com/schemas/VisualStudio/TeamTest/2010">
  <Results>
    <UnitTestResult testName="A" outcome="Passed" />
    <UnitTestResult testName="B" outcome="Failed"><Output><ErrorInfo><Message>boom
  second</Message><StackTrace>at B()</StackTrace></ErrorInfo></Output></UnitTestResult>
    <UnitTestResult testName="C" outcome="NotExecuted" />
  </Results>
  <ResultSummary outcome="Failed"><RunInfos>
    <RunInfo outcome="Error"><Text>host crashed
running: A</Text></RunInfo>
    <RunInfo outcome="Warning"><Text>no match</Text></RunInfo>
  </RunInfos></ResultSummary>
</TestRun>
`
	t.Run("sums the files, maps the outcomes and keeps only error run messages", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeTRX(t, dir, "a.trx", file)
		writeTRX(t, dir, "b.trx", file)
		writeTRX(t, dir, "ignored.txt", "not a results file")

		got, read := readTRXResults(dir)

		if !read {
			t.Fatal("readTRXResults() read = false; want true")
		}
		if want := (tierCounts{discovered: 6, passed: 2, failed: 2, skipped: 2}); got.counts != want {
			t.Errorf("readTRXResults() counts = %+v; want %+v", got.counts, want)
		}
		wantFailure := runFailure{test: "B", lines: []string{"boom", "second", "at B()"}}
		if diff := cmp.Diff([]runFailure{wantFailure, wantFailure}, got.failures, cmp.AllowUnexported(runFailure{})); diff != "" {
			t.Errorf("readTRXResults() failures mismatch (-want +got):\n%s", diff)
		}
		wantMessage := "host crashed; running: A"
		if diff := cmp.Diff([]string{wantMessage, wantMessage}, got.runMessages); diff != "" {
			t.Errorf("readTRXResults() run messages mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("keeps the first failureKeptLines lines of a long failure and counts the rest", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		long := numberedLines(failureKeptLines + 3)
		writeTRX(t, dir, "long.trx", `<TestRun xmlns="http://microsoft.com/schemas/VisualStudio/TeamTest/2010"><Results>`+
			`<UnitTestResult testName="L" outcome="Failed"><Output><ErrorInfo><Message>`+strings.Join(long, "\n")+
			`</Message></ErrorInfo></Output></UnitTestResult></Results></TestRun>`)

		got, read := readTRXResults(dir)

		if !read || len(got.failures) != 1 {
			t.Fatalf("readTRXResults() read = %v, failures = %d; want true, 1", read, len(got.failures))
		}
		if diff := cmp.Diff(long[:failureKeptLines], got.failures[0].lines); diff != "" {
			t.Errorf("readTRXResults() kept lines mismatch (-want +got):\n%s", diff)
		}
		if got.failures[0].dropped != 3 {
			t.Errorf("readTRXResults() dropped = %d; want 3", got.failures[0].dropped)
		}
	})

	t.Run("counts Error, Timeout and Aborted as failed and every other outcome as skipped", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeTRX(t, dir, "outcomes.trx", `<TestRun xmlns="http://microsoft.com/schemas/VisualStudio/TeamTest/2010"><Results>`+
			`<UnitTestResult testName="Errored" outcome="Error" />`+
			`<UnitTestResult testName="TimedOut" outcome="Timeout" />`+
			`<UnitTestResult testName="Aborted" outcome="Aborted" />`+
			`<UnitTestResult testName="NotRun" outcome="NotExecuted" />`+
			`</Results></TestRun>`)

		got, read := readTRXResults(dir)

		if !read {
			t.Fatal("readTRXResults() read = false; want true")
		}
		if want := (tierCounts{discovered: 4, failed: 3, skipped: 1}); got.counts != want {
			t.Errorf("readTRXResults() counts = %+v; want %+v", got.counts, want)
		}
		wantFailures := []runFailure{{test: "Errored"}, {test: "TimedOut"}, {test: "Aborted"}}
		if diff := cmp.Diff(wantFailures, got.failures, cmp.AllowUnexported(runFailure{})); diff != "" {
			t.Errorf("readTRXResults() failures mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("reports nothing read for a malformed file, a missing directory and an empty one", func(t *testing.T) {
		t.Parallel()
		malformed := t.TempDir()
		writeTRX(t, malformed, "bad.trx", "<TestRun")
		for name, dir := range map[string]string{"malformed": malformed, "missing": filepath.Join(t.TempDir(), "none"), "empty": t.TempDir()} {
			if _, read := readTRXResults(dir); read {
				t.Errorf("readTRXResults(%s) read = true; want false", name)
			}
		}
	})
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

// junit_integration_test.go pins the recordings the JUnit reader is tested on to real pytest and vitest output.
// It runs each real runner over a copy of its fixture suite.
// It also judges real runs whose exit code alone misleads from the JUnit files they write.
// Those are runs of pytest, vitest, `cargo nextest` and Node's own test runner.

package gatecli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// recordJUnit makes each JUnit contract test write its fresh files over its recordings instead of comparing.
// The pytest and vitest tests also rewrite their own lines of `sources.txt`,
// keeping the lines of other runners' recordings.
var recordJUnit = flag.Bool("record-junit", false, "rewrite the JUnit recordings and their sources from real test runs")

// junitSourcesMutex orders the rewrites of `sources.txt` by tests that record in parallel.
var junitSourcesMutex sync.Mutex

const (
	junitRecordingsDir = "testdata/junit"
	junitSourcesFile   = "sources.txt"
	pytestSuiteDir     = "testdata/pytestsuite"
	vitestSuiteDir     = "testdata/vitestsuite"
	// pythonWheelsDir holds the wheels of pytest and its dependencies.
	pythonWheelsDir = "testdata/pythonwheels"
	// junitSourceSeparator splits the fields of one line of `sources.txt`.
	junitSourceSeparator = " | "
)

// pytestRecordings are the JUnit recordings:
// the file each is kept in and the `python3 -m pytest` arguments that produce it.
var pytestRecordings = []struct {
	file string
	args []string
}{
	{"passed.xml", []string{"test_passing.py"}},
	{"failed.xml", []string{"test_failing.py"}},
	{"collection-error.xml", []string{"test_broken.py"}},
	{"no-tests.xml", []string{"test_passing.py", "-k", "nothing_matches"}},
	// app holds its own `pytest.ini`, so it is the rootdir,
	// and its two modules hold a `Test` class of one name.
	{"class-parametrized.xml", []string{"app/tests"}},
	// fixed is a rootdir of its own that holds passing tests under the names of the failing ones.
	{"failed-fixed.xml", []string{"fixed/test_failing.py"}},
	{"collection-error-fixed.xml", []string{"fixed/test_broken.py"}},
	{"class-parametrized-fixed.xml", []string{"fixed/tests"}},
}

// vitestRecordings are the JUnit recordings:
// the file each is kept in and the `vitest run` arguments that produce it.
var vitestRecordings = []struct {
	file string
	args []string
}{
	{"vitest-passed.xml", []string{"src/passing.test.ts"}},
	{"vitest-failed.xml", []string{"src/failing.test.ts"}},
	{"vitest-load-error.xml", []string{"src/broken.test.ts"}},
	// `src/halve.ts` matches no include glob, so the run finds no test.
	{"vitest-no-tests.xml", []string{"src/halve.ts", "--passWithNoTests"}},
	// The root fixed holds passing tests under the names of the failing ones.
	{"vitest-failed-fixed.xml", []string{"--root", "fixed", "src/failing.test.ts"}},
	{"vitest-load-error-fixed.xml", []string{"--root", "fixed", "src/broken.test.ts"}},
	{"vitest-unhandled.xml", []string{"src/unhandled.test.ts"}},
	{"vitest-unhandled-fixed.xml", []string{"--root", "fixed", "src/unhandled.test.ts"}},
	// The skipped file rejects a promise as it loads, so it alone fails the run.
	{"vitest-unhandled-skipped.xml", []string{"src/passing.test.ts", "src/skipped.test.ts"}},
}

//lym:watch internal/gatecli/junit*.go internal/gatecli/counter*.go internal/gatecli/rig_test.go internal/langtable/*
//lym:watch internal/gatecli/testdata/junit/* internal/gatecli/testdata/pythonwheels/*
//lym:watch internal/gatecli/testdata/pytestsuite/* internal/gatecli/testdata/pytestsuite/*/*
//lym:watch internal/gatecli/testdata/pytestsuite/*/*/*
func TestPytestJUnitContract(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	python, version := requirePytest(t)

	suite := t.TempDir()
	copySuite(t, pytestSuiteDir, suite)
	fresh := t.TempDir()

	var sources []string
	wantExit := map[string]int{}
	if !*recordJUnit {
		wantExit = recordedExitCodes(t)
	}
	for _, recording := range pytestRecordings {
		freshFile := filepath.Join(fresh, recording.file)
		args := append([]string{"-p", "no:cacheprovider", "--junit-xml=" + freshFile}, recording.args...)
		_, runErr := runPytest(t, python, suite, args...)
		exit := exitCodeOf(runErr)
		if *recordJUnit {
			sources = append(sources, recordJUnitFile(t, recording.file, freshFile, "python3 -m pytest "+strings.Join(recording.args, " "), exit, version))
			continue
		}
		compareWithRecording(t, recording.file, freshFile, exit, wantExit[recording.file])
	}
	if *recordJUnit {
		rewriteJUnitSources(t, sources)
	}

	plankit.WriteTree(t, suite, map[string]string{
		"test_lacking.py": "import pytest\n\npytest.skip(\"farmtool is not on PATH\", allow_module_level=True)\n",
	})
	file := filepath.Join(fresh, junitFileName)
	output, runErr := runPytest(t, python, suite, "-p", "no:cacheprovider", pytestJUnitArg+file, "test_lacking.py")
	if exit := exitCodeOf(runErr); exit != pytestRunner.noTestsExit {
		t.Errorf("pytest over a module that skips itself exit = %d; want %d; output: %s", exit, pytestRunner.noTestsExit, output)
	}
	counter := newJUnitCounter(pytestRunner, io.Discard)
	judged := counter.readInvocation(file, exitCodeOf(runErr), holdsATestFile)
	if want := (tierCounts{discovered: 1, skipped: 1}); judged != 0 || counter.Counts() != want || counter.result().selectedNothing {
		t.Errorf("a module that skips itself is judged %d with counts %+v, selected nothing: %t; want 0, %+v and false", judged, counter.Counts(), counter.result().selectedNothing, want)
	}
	if skips := counter.result().toolSkips; len(skips) != 1 || skips[0].test != "test_lacking" {
		t.Errorf("tool skips = %+v; want test_lacking, whose reason names a missing program", skips)
	}

	output, runErr = runPytest(t, python, suite, "-p", "no:cacheprovider", pytestJUnitArg+file, "test_passing.py", "-k", "nothing_matches")
	counter = newJUnitCounter(pytestRunner, io.Discard)
	if judged := counter.readInvocation(file, exitCodeOf(runErr), holdsATestFile); judged != 0 || !counter.result().selectedNothing {
		t.Errorf("a -k that matches no test is judged %d, selected nothing: %t; want 0 and true; output: %s", judged, counter.result().selectedNothing, output)
	}
	// A command that runs a step after pytest ends with that step's code.
	after := newJUnitCounter(pytestRunner, io.Discard)
	if judged := after.readInvocation(file, 0, holdsATestFile); judged != 0 || !after.result().selectedNothing {
		t.Errorf("an exit 0 over the same file is judged %d, selected nothing: %t; want 0 and true", judged, after.result().selectedNothing)
	}
	output, runErr = runPytest(t, python, suite, "-p", "no:cacheprovider", pytestJUnitArg+file, "test_passing.py", "--collect-only")
	collected := newJUnitCounter(pytestRunner, io.Discard)
	if judged := collected.readInvocation(file, exitCodeOf(runErr), holdsATestFile); judged != 0 || !collected.result().selectedNothing {
		t.Errorf("--collect-only is judged %d, selected nothing: %t; want 0 and true; output: %s", judged, collected.result().selectedNothing, output)
	}
	unwritten := filepath.Join(fresh, "unwritten.xml")
	output, runErr = runPytest(t, python, suite, "-p", "no:cacheprovider", pytestJUnitArg+unwritten, "--nosuchoption")
	checkKeptCause(t, pytestRunner, unwritten, output, exitCodeOf(runErr), "nosuchoption")
	counter.readInvocation(filepath.Join(junitRecordingsDir, "passed.xml"), 0, holdsATestFile)
	if counter.result().selectedNothing {
		t.Error("a run whose second invocation ran tests selected nothing: true; want false")
	}
}

// checkKeptCause checks that a run of runner that left no file at file reports a line of its output that holds cause.
func checkKeptCause(t *testing.T, runner junitRunner, file, output string, exit int, cause string) {
	t.Helper()
	counter := newJUnitCounter(runner, io.Discard)
	if _, err := io.WriteString(counter, output); err != nil {
		t.Fatal(err)
	}
	if err := counter.Flush(); err != nil {
		t.Fatal(err)
	}
	judged := counter.readInvocation(file, exit, holdsATestFile)
	kept := counter.result().unparsed
	if judged == 0 || !slices.ContainsFunc(kept, func(line string) bool { return strings.Contains(line, cause) }) {
		t.Errorf("a %s run that left no file is judged %d and reports %q; want a failing code and a line that holds %q", runner.name, judged, kept, cause)
	}
}

// holdsATestFile is the answer for a run whose directory holds test files.
func holdsATestFile() bool { return true }

// requirePytest returns a Python interpreter that runs pytest, and the version line pytest prints.
// It is `python3` when that has pytest, and else that of a fresh venv uv installs the wheels of pythonWheelsDir into.
func requirePytest(t *testing.T) (python, version string) {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on PATH")
	}
	if version, err := runPytest(t, python, t.TempDir(), "--version"); err == nil {
		return python, strings.TrimSpace(version)
	}
	uv, err := exec.LookPath("uv")
	if err != nil {
		t.Skip("python3 has no pytest, and uv is not on PATH")
	}
	wheels, err := filepath.Abs(pythonWheelsDir)
	if err != nil {
		t.Fatal(err)
	}
	venv := filepath.Join(t.TempDir(), "venv")
	for _, args := range [][]string{
		{"venv", "--offline", "--no-config", "--python", python, venv},
		{"pip", "install", "--offline", "--no-config", "--no-index", "--find-links", wheels, "--python", venv, "pytest"},
	} {
		if output, err := runInDir(t, t.TempDir(), uv, args...); err != nil {
			t.Fatalf("uv %q: %v: %s", args, err, output)
		}
	}
	python = filepath.Join(venv, "bin", "python")
	version, err = runPytest(t, python, t.TempDir(), "--version")
	if err != nil {
		t.Fatalf("pytest --version in a fresh venv: %v: %s", err, version)
	}
	return python, strings.TrimSpace(version)
}

//lym:watch internal/gatecli/junit*.go internal/gatecli/counter*.go internal/gatecli/rig_test.go internal/langtable/*
//lym:watch internal/gatecli/nocode.go internal/gatecli/closing.go internal/gatecli/testdata/junit/*
//lym:watch internal/gatecli/testdata/vitestsuite/* internal/gatecli/testdata/vitestsuite/*/*
//lym:watch internal/gatecli/testdata/vitestsuite/*/*/*
func TestNodeRunnersJUnitContract(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	for _, tool := range []string{"node", "npm", "npx"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not on PATH")
		}
	}
	todo, todoFile := t.TempDir(), filepath.Join(t.TempDir(), junitFileName)
	plankit.WriteTree(t, todo, map[string]string{
		"todo.test.mjs": "import { describe, test } from 'node:test';\n\n" +
			"describe('suite', () => {\n  test('later', { todo: true }, () => { throw new Error('not yet'); });\n});\ntest('holds', () => {});\n",
	})
	output, todoErr := runInDir(t, todo, "node", "--test", "--test-reporter=junit", "--test-reporter-destination="+todoFile, "todo.test.mjs")
	todoCounter := newJUnitCounter(anyCommandRunner, io.Discard)
	judgedTodo := todoCounter.readInvocation(todoFile, exitCodeOf(todoErr), holdsATestFile)
	if want := (tierCounts{discovered: 2, passed: 1, skipped: 1}); judgedTodo != 0 || todoCounter.Counts() != want {
		t.Errorf("a failing todo test under node --test is judged %d with counts %+v; want 0 and %+v; output: %s", judgedTodo, todoCounter.Counts(), want, output)
	}

	suite := t.TempDir()
	copySuite(t, vitestSuiteDir, suite)
	if output, err := runInDir(t, suite, "npm", "install", "--offline", "--no-audit", "--no-fund"); err != nil {
		// A skip is read by its last printed line, so npm's output goes before the reason.
		t.Log(output)
		t.Skip("vitest is not in npm's local cache")
	}
	versionOf := func(name string, args ...string) string {
		output, err := runInDir(t, suite, name, args...)
		if err != nil {
			t.Fatalf("%s %v: %v: %s", name, args, err, output)
		}
		return strings.TrimSpace(output)
	}
	// vitest prints `vitest/<version> <platform> node-<version>`.
	vitest, _, _ := strings.Cut(versionOf("npx", "--no-install", "vitest", "--version"), " ")
	version := fmt.Sprintf("%s, Node %s, npm %s", strings.Replace(vitest, "/", " ", 1), versionOf("node", "--version"), versionOf("npm", "--version"))
	fresh := t.TempDir()

	var sources []string
	wantExit := map[string]int{}
	if !*recordJUnit {
		wantExit = recordedExitCodes(t)
	}
	for _, recording := range vitestRecordings {
		freshFile := filepath.Join(fresh, recording.file)
		words := slices.Concat([]string{"--no-install", "vitest", "run"}, recording.args, []string{"--reporter=default", "--reporter=junit"})
		_, runErr := runInDir(t, suite, "npx", append(words, "--outputFile.junit="+freshFile)...)
		exit := exitCodeOf(runErr)
		if *recordJUnit {
			command := "npx vitest run " + strings.Join(recording.args, " ") + " --reporter=default --reporter=junit --outputFile.junit=<file>"
			sources = append(sources, recordJUnitFile(t, recording.file, freshFile, command, exit, version))
			continue
		}
		compareWithRecording(t, recording.file, freshFile, exit, wantExit[recording.file])
	}
	if *recordJUnit {
		rewriteJUnitSources(t, sources)
	}

	judge := func(target string, args ...string) (int, *junitCounter) {
		t.Helper()
		file := filepath.Join(t.TempDir(), junitFileName)
		_, runErr := runInDir(t, suite, "npx", slices.Concat([]string{"--no-install", "vitest", "run", target}, args, vitestResultsWords(file))...)
		counter := newJUnitCounter(vitestRunner, io.Discard)
		return counter.readInvocation(file, exitCodeOf(runErr), func() bool {
			return holdsTestFile(gateslot.Tier{Counter: counterVitest}, suite, suite)
		}), counter
	}
	// The walk for test files asks git which files of node_modules it tracks.
	gitkit.Git(t, suite, "init", "-q")
	plankit.WriteTree(t, suite, map[string]string{
		"src/focused.test.ts": "import { expect, it } from \"vitest\";\n\nit(\"breaks\", () => expect(1).toBe(2));\nit.only(\"focused\", () => {});\n",
	})
	if judged, counter := judge("src/focused.test.ts"); judged == 0 {
		t.Errorf("a leftover it.only over a failing test is judged 0 with counts %+v; want a failing code", counter.Counts())
	}
	for _, pick := range [][]string{{"-t", "nothing_matches"}, {"--test-name-pattern=nothing_matches"}} {
		judged, counter := judge("src/passing.test.ts", pick...)
		counts := counter.Counts()
		ended := tierResult{record: gateslot.RunRecord{Command: "vitest", Discovered: counts.discovered, Skipped: counts.skipped}}
		if got := selectionOf(ended, testRequest{args: pick}, counterKindOf(gateslot.Tier{Counter: counterVitest})); judged != 0 || got != selectionEmpty {
			t.Errorf("vitest %q, which matches no test, is judged %d with counts %+v and selection %d; want 0 and %d, no test selected", pick, judged, counts, got, selectionEmpty)
		}
	}
	unwritten := filepath.Join(t.TempDir(), junitFileName)
	output, runErr := runInDir(t, suite, "npx", slices.Concat([]string{"--no-install", "vitest", "run", "--nosuchoption"}, vitestResultsWords(unwritten))...)
	checkKeptCause(t, vitestRunner, unwritten, output, exitCodeOf(runErr), "nosuchoption")
	if judged, _ := judge("lib"); judged == 0 {
		t.Error("a run whose target matches none of the project's test files is judged 0; want a failing code")
	}
	testFiles, err := filepath.Glob(filepath.Join(suite, "src", "*.test.ts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, testFile := range testFiles {
		if err := os.Remove(testFile); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.RemoveAll(filepath.Join(suite, "fixed")); err != nil {
		t.Fatal(err)
	}
	if judged, counter := judge("src"); judged != 0 {
		t.Errorf("a run of a project with no test file is judged %d, messages %q; want 0", judged, counter.RunMessages("tier0"))
	}
}

//lym:watch internal/gatecli/junit*.go internal/gatecli/counter*.go internal/gatecli/rig_test.go internal/langtable/*
//lym:watch internal/gatecli/nextest*.go internal/gatecli/onetest.go internal/gatecli/rustscope.go internal/rustimpact/*.go
//lym:watch internal/gatecli/nocode.go internal/gatecli/closing.go internal/gatecli/failurereport.go
//lym:watch internal/gatecli/target*.go internal/gatecli/tiercommands.go internal/gatecli/tierrun*.go
func TestNextestJUnitContract(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	if _, err := exec.LookPath("cargo"); err != nil {
		t.Skip("cargo is not on PATH")
	}
	crate := t.TempDir()
	if output, err := runInDir(t, crate, "cargo", "nextest", "--version"); err != nil {
		t.Log(output)
		t.Skip("cargo-nextest is not installed")
	}
	checkRustPresetReports(t)
	checkNextestOneTestNames(t)
	checkGateOverCargoWorkspace(t)
	plankit.WriteTree(t, crate, map[string]string{
		"Cargo.toml": "[package]\nname = \"suite\"\nversion = \"0.1.0\"\nedition = \"2021\"\n",
		"src/lib.rs": "#[cfg(test)]\nmod tests {\n    #[test]\n    fn passes() {}\n\n    #[test]\n    fn fails() {\n        assert_eq!(1, 2);\n    }\n}\n",
	})
	file := filepath.Join(t.TempDir(), junitFileName)
	if err := writeNextestToolConfig(file); err != nil {
		t.Fatalf("writeNextestToolConfig(%s) = %v; want nil", file, err)
	}

	output, runErr := runInDir(t, crate, "cargo", slices.Concat([]string{"nextest", "run", "--no-fail-fast"}, nextestResultsWords(file))...)

	if exit := exitCodeOf(runErr); exit != 100 {
		t.Errorf("cargo nextest run exit = %d; want 100, the code of a failed test; output: %s", exit, output)
	}
	got, err := readJUnitResults(file)
	if err != nil {
		t.Fatalf("readJUnitResults(%s) = %v; want the file cargo-nextest wrote; output: %s", file, err, output)
	}
	if want := (tierCounts{discovered: 2, passed: 1, failed: 1}); got.counts != want {
		t.Errorf("counts = %+v; want %+v", got.counts, want)
	}
	if names := failedTestNames(got); len(names) != 1 || !strings.HasSuffix(names[0], ".tests::fails") {
		t.Errorf("failed tests = %q; want the one test tests::fails, after its binary's name", names)
	}

	// The flaky test fails until its first run has left the marker file.
	plankit.WriteTree(t, crate, map[string]string{
		".config/nextest.toml": "[profile.default]\nretries = 2\n\n[profile.default.junit]\nreport-skipped = \"ignored\"\n",
		"src/lib.rs": "#[cfg(test)]\nmod tests {\n    #[test]\n    fn flaky() {\n        let ran = std::path::Path::new(\"ran\");\n" +
			"        if !ran.exists() {\n            std::fs::write(ran, \"\").unwrap();\n            panic!(\"first run\");\n        }\n    }\n\n" +
			"    #[test]\n    #[ignore]\n    fn ignored() {}\n}\n",
	})
	for _, run := range []struct {
		filterset string
		wantExit  int
		want      tierCounts
	}{
		{"test(flaky)", 0, tierCounts{discovered: 2, passed: 1, skipped: 1}},
		{"test(ignored)", nextestRunner.noTestsExit, tierCounts{discovered: 1, skipped: 1}},
	} {
		output, runErr := runInDir(t, crate, "cargo", slices.Concat([]string{"nextest", "run", "-E", run.filterset}, nextestResultsWords(file))...)
		exit := exitCodeOf(runErr)
		counter := newJUnitCounter(nextestRunner, io.Discard)
		judged := counter.readInvocation(file, exit, holdsATestFile)
		selectedNothing := counter.result().selectedNothing
		if exit != run.wantExit || judged != 0 || counter.Counts() != run.want || selectedNothing != (run.wantExit != 0) {
			t.Errorf("cargo nextest run -E %q = exit %d, judged %d with counts %+v, selected nothing: %t; want exit %d, judged 0 with %+v; output: %s",
				run.filterset, exit, judged, counter.Counts(), selectedNothing, run.wantExit, run.want, output)
		}
	}
	if _, err := os.Stat(filepath.Join(crate, "ran")); err != nil {
		t.Errorf("the flaky test left no marker, so it never failed first: %v", err)
	}
}

// recordJUnitFile writes freshFile over the recording named file and returns the recording's line of `sources.txt`.
func recordJUnitFile(t *testing.T, file, freshFile, command string, exit int, version string) string {
	t.Helper()
	data, err := os.ReadFile(freshFile)
	if err != nil {
		t.Fatalf("%s wrote no JUnit file: %v", command, err)
	}
	if err := os.WriteFile(filepath.Join(junitRecordingsDir, file), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return strings.Join([]string{file, command, fmt.Sprintf("exit %d", exit), time.Now().UTC().Format(time.DateOnly), version}, junitSourceSeparator)
}

// compareWithRecording compares a fresh run's exit code, counts and failed tests with the recording named file.
func compareWithRecording(t *testing.T, file, freshFile string, exit, wantExit int) {
	t.Helper()
	if exit != wantExit {
		t.Errorf("%s exit = %d; want %d, which %s names", file, exit, wantExit, junitSourcesFile)
	}
	got, err := readJUnitResults(freshFile)
	if err != nil {
		t.Errorf("readJUnitResults(fresh %s) = %v; want the file the runner wrote read", file, err)
		return
	}
	recorded := filepath.Join(junitRecordingsDir, file)
	want, err := readJUnitResults(recorded)
	if err != nil {
		t.Errorf("readJUnitResults(%s) = %v; want the recording read", recorded, err)
		return
	}
	if got.counts != want.counts {
		t.Errorf("%s counts = %+v; want the recording's %+v", file, got.counts, want.counts)
	}
	if gotNames, wantNames := failedTestNames(got), failedTestNames(want); !slices.Equal(gotNames, wantNames) {
		t.Errorf("%s failed tests = %q; want the recording's %q", file, gotNames, wantNames)
	}
}

// rewriteJUnitSources replaces, in `sources.txt`, the line of each recording that lines names.
// It appends the lines of new recordings.
func rewriteJUnitSources(t *testing.T, lines []string) {
	t.Helper()
	junitSourcesMutex.Lock()
	defer junitSourcesMutex.Unlock()
	path := filepath.Join(junitRecordingsDir, junitSourcesFile)
	held, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	merged := nonEmptyLines(string(held))
	for _, line := range lines {
		file, _, _ := strings.Cut(line, junitSourceSeparator)
		at := slices.IndexFunc(merged, func(other string) bool { return strings.HasPrefix(other, file+junitSourceSeparator) })
		if at < 0 {
			merged = append(merged, line)
			continue
		}
		merged[at] = line
	}
	if err := os.WriteFile(path, []byte(strings.Join(merged, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// failedTestNames returns the names of the failed tests of results, in order.
func failedTestNames(results junitResults) []string {
	var names []string
	for _, failure := range results.failures {
		names = append(names, failure.test)
	}
	return names
}

// recordedExitCodes reads, per recording file, the exit code `sources.txt` names.
func recordedExitCodes(t *testing.T) map[string]int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(junitRecordingsDir, junitSourcesFile))
	if err != nil {
		t.Fatal(err)
	}
	codes := map[string]int{}
	for _, line := range nonEmptyLines(string(data)) {
		fields := strings.Split(line, junitSourceSeparator)
		if len(fields) < 3 {
			t.Fatalf("%s line %q; want file, command, exit code, date and version", junitSourcesFile, line)
		}
		code, err := strconv.Atoi(strings.TrimPrefix(fields[2], "exit "))
		if err != nil {
			t.Fatalf("%s line %q names no exit code: %v", junitSourcesFile, line, err)
		}
		codes[fields[0]] = code
	}
	return codes
}

// copySuite copies the fixture suite at source into dir, so the suite at source is never written to.
func copySuite(t *testing.T, source, dir string) {
	t.Helper()
	if err := os.CopyFS(dir, os.DirFS(source)); err != nil {
		t.Fatal(err)
	}
}

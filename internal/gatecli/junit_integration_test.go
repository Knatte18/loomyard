// junit_integration_test.go pins the recordings the JUnit reader is tested on to a real pytest's and vitest's output.
// It runs each real runner over a copy of its fixture suite.
// It also runs a real cargo-nextest with the gate's words and reads the JUnit file it writes.

package gatecli

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// recordJUnit makes each JUnit contract test write its fresh files over its recordings instead of comparing.
// A test rewrites its own lines of sources.txt too, keeping the lines of other runners' recordings.
var recordJUnit = flag.Bool("record-junit", false, "rewrite the JUnit recordings and their sources from real test runs")

// junitSourcesMutex orders the rewrites of sources.txt by tests that record in parallel.
var junitSourcesMutex sync.Mutex

const (
	junitRecordingsDir = "testdata/junit"
	junitSourcesFile   = "sources.txt"
	pytestSuiteDir     = "testdata/pytestsuite"
	vitestSuiteDir     = "testdata/vitestsuite"
	// junitSourceSeparator splits the fields of one line of sources.txt.
	junitSourceSeparator = " | "
)

// pytestRecordings are the JUnit recordings: the file each is kept in and the pytest arguments that produce it.
var pytestRecordings = []struct {
	file string
	args []string
}{
	{"passed.xml", []string{"test_passing.py"}},
	{"failed.xml", []string{"test_failing.py"}},
	{"collection-error.xml", []string{"test_broken.py"}},
	{"no-tests.xml", []string{"test_passing.py", "-k", "nothing_matches"}},
	// app holds its own pytest.ini, so it is the rootdir, and its two modules hold a Test class of one name.
	{"class-parametrized.xml", []string{"app/tests"}},
}

// vitestRecordings are vitest's JUnit recordings: each one's file and the `vitest run` arguments that produce it.
var vitestRecordings = []struct {
	file string
	args []string
}{
	{"vitest-passed.xml", []string{"src/passing.test.ts"}},
	{"vitest-failed.xml", []string{"src/failing.test.ts"}},
	{"vitest-load-error.xml", []string{"src/broken.test.ts"}},
	// src/halve.ts matches no include glob, so the run finds no test.
	{"vitest-no-tests.xml", []string{"src/halve.ts", "--passWithNoTests"}},
}

// TestPytestJUnitContract runs a real pytest over the fixture suite.
// It compares what the JUnit reader reads from pytest's files with what it reads from the recordings,
// and the exit codes with the ones sources.txt names.
// With -record-junit it rewrites the recordings and sources.txt instead.
// It skips when python3 or its pytest module is missing.
func TestPytestJUnitContract(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not on PATH")
	}
	version, err := runPytest(t, python, t.TempDir(), "--version")
	if err != nil {
		t.Skip("pytest is not installed for python3: " + version)
	}
	version = strings.TrimSpace(version)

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
}

// TestVitestJUnitContract runs a real vitest over the fixture suite.
// It compares what the JUnit reader reads from vitest's files with what it reads from the recordings,
// and the exit codes with the ones sources.txt names.
// With -record-junit it rewrites the recordings and sources.txt instead.
// It skips when Node's tools are missing or the suite's vitest cannot be installed from npm's local cache.
func TestVitestJUnitContract(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	for _, tool := range []string{"node", "npm", "npx"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not on PATH")
		}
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
}

// TestNextestJUnitContract runs a real cargo-nextest over a crate of one passing and one failing test.
// The run takes the tool config file and words the nextest counter kind gives an invocation.
// It pins that cargo-nextest writes its JUnit file at the gate's path, and that the reader counts that file.
// It skips when cargo or cargo-nextest is missing.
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
	sources := map[string]string{
		"Cargo.toml": "[package]\nname = \"suite\"\nversion = \"0.1.0\"\nedition = \"2021\"\n",
		"src/lib.rs": "#[cfg(test)]\nmod tests {\n    #[test]\n    fn passes() {}\n\n    #[test]\n    fn fails() {\n        assert_eq!(1, 2);\n    }\n}\n",
	}
	for name, content := range sources {
		path := filepath.Join(crate, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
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
}

// recordJUnitFile writes freshFile over the recording named file and returns the recording's line of sources.txt.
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

// rewriteJUnitSources replaces, in sources.txt, the line of each recording that lines names.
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

// recordedExitCodes reads, per recording file, the exit code sources.txt names.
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

// runPytest runs `python -m pytest args` in dir and returns its combined output.
func runPytest(t *testing.T, python, dir string, args ...string) (string, error) {
	t.Helper()
	return runInDir(t, dir, python, append([]string{"-m", "pytest"}, args...)...)
}

// runInDir runs name with args in dir, with no Python bytecode written, and returns its combined output.
func runInDir(t *testing.T, dir, name string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := execkit.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	err := cmd.Run()
	return output.String(), err
}

// copySuite copies the fixture suite at source into dir, so its runner leaves nothing in the tree.
func copySuite(t *testing.T, source, dir string) {
	t.Helper()
	if err := os.CopyFS(dir, os.DirFS(source)); err != nil {
		t.Fatal(err)
	}
}

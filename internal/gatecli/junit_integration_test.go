// junit_integration_test.go pins the recordings the JUnit reader is tested on to a real pytest's output.
// It runs the real `python3 -m pytest` over a copy of the fixture suite.

package gatecli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// recordJUnit makes TestPytestJUnitContract write each fresh file over its recording instead of comparing.
// It rewrites sources.txt too.
var recordJUnit = flag.Bool("record-junit", false, "rewrite the pytest JUnit recordings and their sources from a real pytest run")

const (
	junitRecordingsDir = "testdata/junit"
	junitSourcesFile   = "sources.txt"
	pytestSuiteDir     = "testdata/pytestsuite"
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
	copyPytestSuite(t, suite)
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
		exit := 0
		if runErr != nil {
			var exitErr *exec.ExitError
			if !errors.As(runErr, &exitErr) {
				t.Fatalf("pytest %v: %v", recording.args, runErr)
			}
			exit = exitErr.ExitCode()
		}

		recorded := filepath.Join(junitRecordingsDir, recording.file)
		if *recordJUnit {
			data, err := os.ReadFile(freshFile)
			if err != nil {
				t.Fatalf("pytest %v wrote no JUnit file: %v", recording.args, err)
			}
			if err := os.WriteFile(recorded, data, 0o644); err != nil {
				t.Fatal(err)
			}
			sources = append(sources, strings.Join([]string{
				recording.file,
				"python3 -m pytest " + strings.Join(recording.args, " "),
				fmt.Sprintf("exit %d", exit),
				time.Now().UTC().Format(time.DateOnly),
				version,
			}, junitSourceSeparator))
			continue
		}

		if want := wantExit[recording.file]; exit != want {
			t.Errorf("pytest %v exit = %d; want %d, which %s names", recording.args, exit, want, junitSourcesFile)
		}
		got, err := readJUnitResults(freshFile)
		if err != nil {
			t.Errorf("readJUnitResults(fresh %s) = %v; want the file pytest wrote read", recording.file, err)
			continue
		}
		want, err := readJUnitResults(recorded)
		if err != nil {
			t.Errorf("readJUnitResults(%s) = %v; want the recording read", recorded, err)
			continue
		}
		if got.counts != want.counts {
			t.Errorf("%s counts = %+v; want the recording's %+v", recording.file, got.counts, want.counts)
		}
		if gotNames, wantNames := failedTestNames(got), failedTestNames(want); !slices.Equal(gotNames, wantNames) {
			t.Errorf("%s failed tests = %q; want the recording's %q", recording.file, gotNames, wantNames)
		}
	}
	if *recordJUnit {
		content := strings.Join(sources, "\n") + "\n"
		if err := os.WriteFile(filepath.Join(junitRecordingsDir, junitSourcesFile), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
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

// runPytest runs `python -m pytest args` in dir, with no bytecode written, and returns its combined output.
func runPytest(t *testing.T, python, dir string, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, append([]string{"-m", "pytest"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	err := cmd.Run()
	return output.String(), err
}

// copyPytestSuite copies the fixture suite into dir, so pytest leaves no cache or bytecode in the tree.
func copyPytestSuite(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(pytestSuiteDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(pytestSuiteDir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, entry.Name()), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

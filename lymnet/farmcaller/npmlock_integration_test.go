// npmlock_integration_test.go pins the recorded package-lock.json to what a real npm writes.
// It runs npm over a copy of the project the recording locks.

package farmcaller_test

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// recordNPMLock makes the contract test write npm's fresh lock and its source over the recording instead of comparing.
var recordNPMLock = flag.Bool("record-npm-lock", false, "rewrite the recorded package-lock.json and its source from a real npm")

const (
	npmLockSuiteDir    = "testdata/npmlock/vitest-workspace"
	npmLockSourcesFile = "testdata/npmlock/sources.txt"
)

// TestNPMLockContract runs a real npm over the project of the recorded lock.
// It compares the packages a farm takes from npm's lock with those it takes from the recording.
// Versions are left out, since npm resolves a dependency's range to whatever its cache holds.
// With -record-npm-lock it rewrites the recording and sources.txt instead.
// It skips when Node's tools are missing or npm's local cache cannot resolve the project.
func TestNPMLockContract(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()

	for _, tool := range []string{"node", "npm"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not on PATH")
		}
	}
	project := t.TempDir()
	mustDo(t, os.CopyFS(project, os.DirFS(npmLockSuiteDir)))
	run := func(name string, args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir = project
		output, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(output)), err
	}
	args := []string{"install", "--package-lock-only", "--offline", "--ignore-scripts", "--no-audit", "--no-fund"}
	if output, err := run("npm", args...); err != nil {
		// A skip is read by its last printed line, so npm's output goes before the reason.
		t.Log(output)
		t.Skip("npm's local cache cannot resolve the project")
	}

	if *recordNPMLock {
		data, err := os.ReadFile(filepath.Join(project, "package-lock.json"))
		mustDo(t, err)
		mustDo(t, os.WriteFile(recordedNPMLock, data, 0o644))
		npmVersion, err := run("npm", "--version")
		mustDo(t, err)
		nodeVersion, err := run("node", "--version")
		mustDo(t, err)
		source := fmt.Sprintf("%s | npm %s | %s | npm %s, Node %s\n", filepath.Base(recordedNPMLock),
			strings.Join(args, " "), time.Now().UTC().Format(time.DateOnly), npmVersion, nodeVersion)
		mustDo(t, os.WriteFile(npmLockSourcesFile, []byte(source), 0o644))
		return
	}

	recorded := worktreeWithNPMLock(t, unchanged)
	for _, arch := range []string{"x64", "arm64"} {
		packagesOf := func(root string) []string {
			tarballs, err := farmcaller.NPMLockTarballs(root, arch)
			if err != nil {
				t.Fatalf("NPMLockTarballs(%s, %s) = %v; want the lock read", root, arch, err)
			}
			for i, tarball := range tarballs {
				tarballs[i] = tarball[:strings.LastIndex(tarball, "@")]
			}
			slices.Sort(tarballs)
			return tarballs
		}
		if got, want := packagesOf(project), packagesOf(recorded); !slices.Equal(got, want) {
			t.Errorf("a %s farm takes %q from npm's lock; want the recording's %q", arch, got, want)
		}
	}
}

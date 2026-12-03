// rootprep_linux_test.go drives the parts of the root-mode preparation that need no root:
// the run directory's hand-over to the run user and the install directory's modes.

package farmserve

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// groupOf returns the group id that owns the file at path, looking at a symlink itself and not at its target.
func groupOf(t *testing.T, path string) uint32 {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Sys().(*syscall.Stat_t).Gid
}

func TestRunDirOwnNeverFollowsASymlink(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	// An unprivileged user may hand a file only to a group it belongs to, so the owner given is such a group.
	groups, err := os.Getgroups()
	if err != nil {
		t.Fatal(err)
	}
	given := -1
	for _, group := range groups {
		if group != os.Getgid() {
			given = group
			break
		}
	}
	if given < 0 {
		t.Skip("the test user has no group besides its own to hand a file to")
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	run, err := (&ramRoot{dir: t.TempDir()}).newRun()
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(run.path, "tree", "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}

	if err := run.own(RunUser{UID: uint32(os.Getuid()), GID: uint32(given)}); err != nil {
		t.Fatalf("own() error = %v", err)
	}

	for _, path := range []string{run.path, filepath.Join(run.path, "tree"), link} {
		if got := groupOf(t, path); got != uint32(given) {
			t.Errorf("group of %s = %d; want %d", path, got, given)
		}
	}
	if got := groupOf(t, outside); got != uint32(os.Getgid()) {
		t.Errorf("group of the file the link points to = %d; want it unchanged at %d", got, os.Getgid())
	}
}

func TestPrepareInstallDirsKeepsTheInstallDirectoryToRootAndOpensTheBinary(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	installDir := t.TempDir()
	if err := os.Chmod(installDir, 0o755); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(installDir, "lymfarm")
	if err := os.WriteFile(binary, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	toolchains := filepath.Join(t.TempDir(), "toolchains")
	// A distribution an earlier server kept under the umask 077.
	kept := filepath.Join(toolchainDir(toolchains, farmwire.LanguageDotnet), "8.0.100")
	if err := os.MkdirAll(filepath.Join(kept, "sdk"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(kept, "dotnet"), nil, 0o700); err != nil {
		t.Fatal(err)
	}

	prepareInstallDirs(installDir, toolchains, binary)

	wanted := map[string]os.FileMode{
		installDir: 0o700, binary: 0o755, kept: 0o755, filepath.Join(kept, "sdk"): 0o755, filepath.Join(kept, "dotnet"): 0o755,
	}
	for _, name := range farmwire.Languages() {
		wanted[toolchainDir(toolchains, name)] = 0o755
	}
	for path, want := range wanted {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("mode of %s = %o; want %o", path, got, want)
		}
	}
}

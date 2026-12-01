// creelgeom_unix_test.go covers the modes MakeCreelSocketDir gives the creel directories, which Windows does not carry.

//go:build !windows

package hubgeom

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestMakeCreelSocketDir covers that both directories above the socket come out 0700,
// and that a creel root that is not private is refused, naming it.
func TestMakeCreelSocketDir(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("CreatesTheCreelRootAndTheHubDirectoryPrivate", func(t *testing.T) {
		t.Parallel()
		socketPath := CreelSocketPath(t.TempDir(), "abc", "/hubs/a")
		if err := MakeCreelSocketDir(socketPath); err != nil {
			t.Fatalf("MakeCreelSocketDir(%q) = %v; want nil", socketPath, err)
		}
		for _, dir := range []string{filepath.Dir(filepath.Dir(socketPath)), filepath.Dir(socketPath)} {
			info, err := os.Lstat(dir)
			if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
				t.Errorf("Lstat(%q) = (%v, %v); want a directory of mode 0700", dir, info, err)
			}
		}
	})

	t.Run("RefusesACreelRootThatIsNotPrivate", func(t *testing.T) {
		t.Parallel()
		socketPath := CreelSocketPath(t.TempDir(), "abc", "/hubs/a")
		creelRoot := filepath.Dir(filepath.Dir(socketPath))
		if err := os.Mkdir(creelRoot, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(creelRoot, 0o755); err != nil {
			t.Fatal(err)
		}
		err := MakeCreelSocketDir(socketPath)
		if err == nil || !strings.Contains(err.Error(), creelRoot) {
			t.Errorf("MakeCreelSocketDir(%q) = %v; want an error naming %q", socketPath, err, creelRoot)
		}
		if _, statErr := os.Lstat(filepath.Dir(socketPath)); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("Lstat(hub directory) = %v; want it absent after the refusal", statErr)
		}
	})
}

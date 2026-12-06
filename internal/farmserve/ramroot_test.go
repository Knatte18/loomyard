// ramroot_test.go covers the directories a new or emptied run directory holds.

package farmserve

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRunDirectory_HomeHoldsTheDotnetSharedMemoryDirectory(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// prepare returns the run directory the test reads, made from a fresh RAM root.
		prepare func(t *testing.T, root *ramRoot) runDir
	}{
		{"NewRun", func(t *testing.T, root *ramRoot) runDir {
			run, err := root.newRun()
			mustDo(t, err)
			return run
		}},
		{"EmptiedRun", func(t *testing.T, root *ramRoot) runDir {
			run, err := root.newRun()
			mustDo(t, err)
			mustDo(t, run.empty())
			return run
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			run := tt.prepare(t, &ramRoot{dir: t.TempDir()})

			shm := filepath.Join(run.path, "home", ".dotnet", "corefx", "Runtime", "SharedMemory", ".dotnet", "shm")
			info, err := os.Stat(shm)
			if err != nil {
				t.Fatalf("stat the run's .NET shared-memory directory: %v; want it present", err)
			}
			if !info.IsDir() || info.Mode().Perm() != 0o700 {
				t.Errorf("%s has mode %v; want a directory of mode 0700", shm, info.Mode())
			}
		})
	}
}

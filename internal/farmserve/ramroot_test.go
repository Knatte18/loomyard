// ramroot_test.go covers the directories a new or emptied run directory holds.

package farmserve

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSweepRemovesATreeStoreAnEarlierBuildKept(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	root := &ramRoot{dir: t.TempDir()}
	trees := filepath.Join(root.dir, lymdirs.FarmTreeStoreDirName)
	earlier, current := filepath.Join(trees, "hub"), filepath.Join(trees, "peer", "hub")
	mustDo(t, os.MkdirAll(filepath.Join(earlier, ".git"), 0o700))
	mustDo(t, os.MkdirAll(current, 0o700))
	for _, store := range []string{earlier, current} {
		mustDo(t, os.WriteFile(filepath.Join(store, lymdirs.FarmTreeListName), []byte("tree\n"), 0o600))
	}

	mustDo(t, root.sweep())

	items, err := root.cacheItems(nil)
	if err != nil {
		t.Fatalf("cacheItems() error = %v; want nil", err)
	}
	var stores []string
	for _, item := range items {
		if item.kind == itemTreeStore {
			stores = append(stores, item.path)
		}
	}
	if want := []string{current}; !slices.Equal(stores, want) {
		t.Errorf("tree stores after the sweep = %q; want %q", stores, want)
	}
	if _, err := os.Stat(earlier); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat of the earlier store = %v; want it removed", err)
	}
}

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

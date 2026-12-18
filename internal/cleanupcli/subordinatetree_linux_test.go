// subordinatetree_linux_test.go checks that the temp sweep removes a dead run's tree owned by a subordinate id.

package cleanupcli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSweepUserTempRemovesATreeTheUserCannot(t *testing.T) {
	tiergate.Require(t, 1)
	// Not parallel: it sets TMPDIR, so the user's temp root is a private one under the test's own directory.
	t.Setenv("TMPDIR", t.TempDir())
	root, err := lymtemp.ProcessRoot()
	if err != nil {
		t.Fatalf("lymtemp.ProcessRoot() = %v; want nil", err)
	}
	tree := filepath.Join(root.Path(), "rdead")
	owned := filepath.Join(tree, "stores", "neve")
	// Registered before the setup, so it also runs when the script fails after its chown.
	// It runs first and leaves the temp directory removable when the removal under test fails.
	t.Cleanup(func() {
		_ = execkit.Command(unshareProgram, "--map-auto", "--map-root-user", "rm", "-rf", "--", tree).Run()
	})
	// As the namespace's root the script gives the store to mapped id 1, the user's first subordinate id, with mode 0700.
	const script = `mkdir -p "$1" && touch "$1/left" && chown -R 1:1 "$1" && chmod 0700 "$1"`
	out, err := execkit.Command(unshareProgram, "--map-auto", "--map-root-user", "sh", "-c", script, "sh", owned).CombinedOutput()
	if err != nil {
		t.Skipf("the host maps the user no subordinate id: %v: %s", err, out)
	}
	// The run directory holds no lock file, so it is dead once it is older than the creation grace.
	stale := time.Now().Add(-time.Hour)
	if err := os.Chtimes(tree, stale, stale); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(tree); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("os.RemoveAll(%s) = %v; want a permission error, the case the removal exists for", tree, err)
	}

	report, err := sweepUserTemp(t.Context(), true)
	if err != nil {
		t.Fatalf("sweepUserTemp() = %v; want nil", err)
	}
	if want := []string{tree}; !slices.Equal(report.Candidates, want) || len(report.Failures) != 0 {
		t.Errorf("sweepUserTemp() = %+v; want candidates %v and no failures", report, want)
	}
	if _, err := os.Lstat(tree); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("os.Lstat(%s) after the sweep = %v; want not exist", tree, err)
	}
}

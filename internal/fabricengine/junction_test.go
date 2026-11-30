// junction_test.go unit-tests unseedJunctionRecords directly against synthetic WarpJunction slices.
// It has no build tag, since it touches only plain directories and fslink, never git.
// The synthetic slices let a test set up any number of junctions.

package fabricengine

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// wireTestJunction creates a real link at link that points to target, creating target first.
// fslink.CreateDirLink does not need target to exist.
// The helper creates it so the junction resolves and tests can remove it as a healthy junction.
func wireTestJunction(t *testing.T, link, target string) {
	t.Helper()

	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatalf("mkdir target %s: %v", target, err)
	}
	if err := fslink.CreateDirLink(link, target); err != nil {
		t.Fatalf("CreateDirLink(%s, %s): %v", link, target, err)
	}
}

// TestUnseedJunctionRecords_AccumulatesBeforeAbort checks that removals survive a later unwire failure.
// The returned removed slice names the earlier junction, which was removed before the abort.
// The case needs a synthetic slice with more than one record.
func TestUnseedJunctionRecords_AccumulatesBeforeAbort(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	root := t.TempDir()

	firstLink := filepath.Join(root, "first-link")
	firstTarget := filepath.Join(root, "first-target")
	wireTestJunction(t, firstLink, firstTarget)

	// The second junction's warp path is a real, non-link directory.
	// unseedJunctionRecords must refuse it as not a junction and abort there.
	// It must not touch anything past the first junction.
	secondLink := filepath.Join(root, "second-link")
	if err := os.MkdirAll(secondLink, 0o755); err != nil {
		t.Fatalf("mkdir real second-link dir: %v", err)
	}

	junctions := []WarpJunction{
		{Name: "first", Link: firstLink, Target: firstTarget},
		{Name: "second", Link: secondLink, Target: filepath.Join(root, "second-target")},
	}

	removed, err := unseedJunctionRecords(NewMutations(""), root, junctions)
	if err == nil {
		t.Fatal("unseedJunctionRecords = nil error; want error from the second (real-directory) junction")
	}
	if want := []string{"first"}; !slices.Equal(removed, want) {
		t.Errorf("removed = %v; want %v (the earlier junction, accumulated before the abort)", removed, want)
	}

	// The first junction is gone; the second, never a junction, is untouched.
	if _, statErr := os.Lstat(firstLink); !os.IsNotExist(statErr) {
		t.Errorf("first junction %s still exists after removal", firstLink)
	}
	if info, statErr := os.Stat(secondLink); statErr != nil || !info.IsDir() {
		t.Errorf("second warp dir %s not left untouched: stat err=%v", secondLink, statErr)
	}
}

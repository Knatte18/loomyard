// cleanreason_integration_test.go pins that real untracked files make Clean report a pair as not clean.
// The reason names each side that holds one.
// The wording and joining of the reason are decided by a fabriccore rule and tested there.

package fabricengine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestClean_UntrackedFileMakesThePairNotClean writes an untracked file in each checkout of a clean hub's pair.
func TestClean_UntrackedFileMakesThePairNotClean(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	for _, dir := range []string{h.PrimeWorktree(), h.PrimeRecords()} {
		if err := os.WriteFile(filepath.Join(dir, "untracked.txt"), []byte("new"), 0o644); err != nil {
			t.Fatalf("write untracked file: %v", err)
		}
	}

	ok, reason, err := fabricengine.Clean(h.Location)
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	if ok || !strings.Contains(reason, "uncommitted code changes: ") || !strings.Contains(reason, "uncommitted state changes under `_lym`: ") {
		t.Errorf("Clean = (%v, %q); want not clean with a reason naming both sides", ok, reason)
	}
}

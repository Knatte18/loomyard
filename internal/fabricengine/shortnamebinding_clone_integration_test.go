// shortnamebinding_clone_integration_test.go checks CloneHub's shortname rule end to end on local bare-repo fixtures.
// A fresh bind's record lands on weft:main beside .lym-warp.
// The fixture helpers are reused from clone_adopt_test.go.

package fabricengine_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCloneHub_ShortnameRecordLifecycle covers the shortname record a first clone makes and commits on weft:main.
func TestCloneHub_ShortnameRecordLifecycle(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	fixtures := t.TempDir()
	warpBare := makeBareRemote(t, fixtures, "life-warp")
	weftBare := makeEmptyBareRemote(t, fixtures, "life-weft")
	weftURL := filepath.ToSlash(weftBare)

	firstParent := t.TempDir()
	first, err := fabricengine.CloneHub(firstParent, fabriclayout.CloneOptions{
		WeftURL:   weftURL,
		WarpURL:   filepath.ToSlash(warpBare),
		Shortname: "tst",
	})
	if err != nil {
		t.Fatalf("first CloneHub() error = %v; want nil", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(first.HubPath) })
	// The clone writes its records on the board and leaves the commit to its caller.
	if _, _, err := fabricengine.NewBolt(first.BoardDir).Commit("fabric clone: record repo-wide config", fabricengine.SyncOptions{}); err != nil {
		t.Fatalf("commit the first clone's records: %v", err)
	}
	// Origin takes the records commits, so weft:main holds the record.
	gitkit.Git(t, filepath.Join(first.HubPath, "life-warp-weft"), "push", "-q", "origin", "--all")
	if first.Shortname != "tst" || !first.ShortnameRecorded {
		t.Errorf("first clone Shortname = %q, ShortnameRecorded = %v; want %q, true", first.Shortname, first.ShortnameRecorded, "tst")
	}
	if got := gitOutput(t, weftBare, "show", "main:"+fabriclayout.ShortnameFileName); got != "tst" {
		t.Errorf("weft:main %s = %q; want %q", fabriclayout.ShortnameFileName, got, "tst")
	}
}

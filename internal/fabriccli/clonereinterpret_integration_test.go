// clonereinterpret_integration_test.go checks what a new hub's clone does with the config reinterpretations.

package fabriccli_test

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/fabriccli"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCloneAndWire_NewHubMarksEveryReinterpretationAndMailsNothing clones a hub whose records repository is empty.
// Such a hub holds no earlier value whose meaning a build changed,
// so the clone commits every reinterpretation's marker and mails the orch nothing.
// It runs without t.Parallel because it installs the process-wide notifier.
func TestCloneAndWire_NewHubMarksEveryReinterpretationAndMailsNothing(t *testing.T) {
	tiergate.Require(t, 1)
	hubforge.InstallRequiredSeams()
	var mailed []string
	t.Cleanup(hubreconcile.InstallNotifier(func(_, line string) (bool, error) {
		mailed = append(mailed, line)
		return true, nil
	}))
	codeBare := hubforge.CopyCodeBare(t, "")
	recordsBare := makeCLICloneWeftBare(t, t.TempDir(), "newhub-weft")

	hubPath, _, err := fabriccli.CloneAndWireFromLocalBares(t.TempDir(), filepath.ToSlash(codeBare), filepath.ToSlash(recordsBare), hubforge.TestShortname)
	if err != nil {
		t.Fatalf("CloneAndWireFromLocalBares() error = %v; want nil", err)
	}
	hubforge.RegisterTeardown(t, hubPath)

	if len(mailed) != 0 {
		t.Errorf("orch mail = %q; want none from the clone of a new hub", mailed)
	}
	tracked := gitkit.LsFiles(t, fabriclayout.BoardDir(hubPath))
	for _, module := range configreg.Modules() {
		for _, change := range module.Reinterpretations {
			marker := filepath.ToSlash(configengine.ReinterpretedMarkerRel(change.ID))
			if !slices.Contains(tracked, marker) {
				t.Errorf("the board does not track %s after the clone", marker)
			}
		}
	}
}

// camp_integration_linux_test.go tries the move of a hub whose camp the installed tenter runs.

package hubmove_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubmove"
	"github.com/Knatte18/loomyard/internal/tentengine"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMove_RefusesAHubWhoseTentCampStands(t *testing.T) {
	tiergate.Require(t, 6)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	filekit.Write(t, filepath.Join(h.Path, "_tenter", "policy.yaml"), "path: ..\nwrite: [.]\n")
	t.Cleanup(func() {
		down := exec.CommandContext(context.WithoutCancel(t.Context()), "tenter", "down", "--yes")
		down.Dir = h.Path
		if out, err := down.CombinedOutput(); err != nil {
			t.Errorf("tenter down = %v: %s", err, out)
		}
	})
	if err := tentengine.EnsureCamp(t.Context(), hubgeom.TentGeometry(h.Path)); err != nil {
		t.Fatalf("EnsureCamp() = %v; want the hub's camp up", err)
	}

	parent := realTempDir(t)
	deps := hubmove.Deps{ServerAnswers: func(string, string) (bool, error) { return false, nil }, Steps: hubmove.Steps()}
	_, err := hubmove.Move(hubmove.Request{Hub: h.Path, NewParent: parent, Cwd: realTempDir(t)}, deps)
	if err == nil {
		// The camp's stop at the end of the test needs the hub where it was.
		if err := os.Rename(filepath.Join(parent, filepath.Base(h.Path)), h.Path); err != nil {
			t.Error(err)
		}
		t.Fatal("Move() of a hub whose camp runs = nil; want a refusal")
	}
	if !strings.Contains(err.Error(), "`tenter down`") {
		t.Errorf("Move() of a hub whose camp runs = %v; want a refusal naming tenter down", err)
	}
	if _, err := os.Stat(h.Path); err != nil {
		t.Errorf("the refused hub: %v; want it where it was", err)
	}
}

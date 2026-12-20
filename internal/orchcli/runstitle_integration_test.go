// runstitle_integration_test.go proves the pre-run wiring titles the runs strand's window.
// The title names the beam the verb runs in and opens with the handle the board gives it.

package orchcli

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRunsWindowTitle_WiredFromTheWorktreeTheVerbRunsIn(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "b"
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{SkipPush: true})
	if marked, err := fabricengine.MarkBeam(fabricengine.NewMutations(h.Location.HubPath), h.Location, slug); err != nil || !marked {
		t.Fatalf("MarkBeam(%q) = (%v, %v); want (true, nil)", slug, marked, err)
	}
	beam, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
	if err != nil {
		t.Fatalf("ResolveWorktree(%q): %v", slug, err)
	}

	// status runs the pre-run in full and only then talks to reed, whose answer this test ignores.
	c := &orchCLI{}
	var out bytes.Buffer
	clihelp.ExecuteIn(commandOf(c), beam.AnchorPath(), &out, []string{"status"})
	if c.runsWindowTitle == nil {
		t.Fatalf("status in the beam wired no runs window title; output: %s", out.String())
	}
	boardkit.WriteBoard(t, h.BoardDir(), fmt.Sprintf(`{"id":1,"slug":%q,"kind":"project","labels":["bug"],"beam":true,"handle":"P1"}`, slug))

	if got, want := c.runsWindowTitle(), "P1: beam: "+slug; got != want {
		t.Errorf("runsWindowTitle() = %q; want %q", got, want)
	}
}

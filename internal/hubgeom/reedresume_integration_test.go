// reedresume_integration_test.go resumes a real hub pair's reed over tmux after the pair has been changed.

package hubgeom_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

func TestReedEngine_ResumeReplaysNoLineInAChangedPair(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()

	h := hubforge.CopyRegistered(t, geometryHub)
	l, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(templatePrimeTaskA))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := reedengine.LoadConfig(fabricengine.ConfigDirs(l), "reed")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath(cfg.Tmux); err != nil {
		t.Skipf("the configured multiplexer %q is not on this machine: %v", cfg.Tmux, err)
	}
	socket := reedengine.ServerName(h.Path)
	tmuxkit.KillOnCleanup(t, cfg.Tmux, socket)

	reed, _, err := hubgeom.ReedEngine(l)
	if err != nil {
		t.Fatal(err)
	}
	strand, err := reed.AddStrand(reedengine.AddSpec{Role: "darn", Cmd: "sleep 300", Display: render.Display{Anchor: render.AnchorOwnWindow}})
	if err != nil || strand.PaneID == "" {
		t.Fatalf("AddStrand() = %+v, %v; want a strand in a pane", strand, err)
	}
	if out, err := exec.Command(cfg.Tmux, "-L", socket, "kill-pane", "-t", strand.PaneID).CombinedOutput(); err != nil {
		t.Fatalf("kill the strand's pane: %v: %s", err, out)
	}
	setTentAgents(t, l, "[burler]")
	link := filepath.Join(l.AnchorPath(), "_lym")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}

	_, err = reed.Resume()

	if err == nil || !strings.Contains(err.Error(), "the folder of its own pair") {
		t.Errorf("Resume() in a changed pair = %v; want the refusal of the pair check", err)
	}
	status, err := reed.Status()
	if err != nil {
		t.Fatal(err)
	}
	if len(status.Strands) != 1 || status.Strands[0].Live {
		t.Errorf("strands after a refused Resume() = %+v; want the one strand, not live", status.Strands)
	}
}

//go:build !windows

// naming_integration_test.go proves against a real tmux that a strand's full name reaches its pane.
// The name reaches the pane title and the process environment of the pane's shell.
// How the name is formed and what a title repair logs are pinned at tier0 in strand_test.go and calleefailures_test.go.
// The pane title is a display mirror, so the test reads it back through list-panes and never resolves anything by it.

package reedengine

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// addEnvProbeStrand adds a role strand whose command writes $LYM_STRAND_NAME and $LYM_PARENT to a file.
// It returns the strand and the path of that file.
func addEnvProbeStrand(t *testing.T, e *Engine, role string) (Strand, string) {
	t.Helper()
	e.executablePath = func() (string, error) { return filepath.Join(t.TempDir(), "lym"), nil }

	probe := filepath.Join(t.TempDir(), "env.txt")
	cmd := "printf '%s\\n%s\\n' \"$LYM_STRAND_NAME\" \"$LYM_PARENT\" > " + shell.Posix().Quote(probe)
	strand, err := e.AddStrand(AddSpec{Role: role, Cmd: cmd, Display: render.Display{Anchor: render.AnchorOwnWindow}})
	if err != nil {
		t.Fatalf("AddStrand: %v", err)
	}
	return strand, probe
}

// paneTitle returns the title list-panes reports for paneID.
func paneTitle(t *testing.T, e *Engine, paneID string) string {
	t.Helper()
	live, err := e.tmux.listPanes(exactSessionWindowTarget(e.SessionName()))
	if err != nil {
		t.Fatalf("listPanes: %v", err)
	}
	for _, p := range live {
		if p.ID == paneID {
			return p.Title
		}
	}
	t.Fatalf("pane %s not in list-panes %+v", paneID, live)
	return ""
}

// TestNaming_StrandNameReachesTheTitleAndEnvOfARealPane adds a task-worktree role strand to one cold session.
// It checks that the pane title carries the name with the title reset by the pane's program switched off,
// and that the pane's shell sees the name and its parent's name in its environment.
func TestNaming_StrandNameReachesTheTitleAndEnvOfARealPane(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newColdScratchEngine(t)
	e.geom.ParentName = "tc:tslug:orch"

	strand, probe := addEnvProbeStrand(t, e, "worker")

	const want = "tc:tslug:worker"
	if strand.Name != want {
		t.Errorf("strand name = %q, want %q", strand.Name, want)
	}
	if got := paneTitle(t, e, strand.PaneID); got != want {
		t.Errorf("pane title = %q, want %q", got, want)
	}

	// Spawn skips the allow-set-title option on a tmux older than 3.5, so the check applies only where the option exists.
	out, err := e.tmux.output("show-options", "-p", "-v", "-t", strand.PaneID, "allow-set-title")
	switch {
	case err != nil && strings.Contains(err.Error(), "invalid option"):
		t.Logf("tmux has no allow-set-title option, skipping its check: %v", err)
	case err != nil:
		t.Fatalf("show-options: %v", err)
	case strings.TrimSpace(out) != "off":
		t.Errorf("allow-set-title = %q, want off", strings.TrimSpace(out))
	}

	waitUntil(t, 10*time.Second, "strand command never wrote its env probe", func() bool {
		return strings.Count(readOrEmpty(probe), "\n") >= 2
	})
	lines := strings.Split(strings.TrimRight(readOrEmpty(probe), "\n"), "\n")
	if lines[0] != want {
		t.Errorf("LYM_STRAND_NAME in pane = %q, want %q", lines[0], want)
	}
	if lines[1] != "tc:tslug:orch" {
		t.Errorf("LYM_PARENT in pane = %q, want %q", lines[1], "tc:tslug:orch")
	}
}

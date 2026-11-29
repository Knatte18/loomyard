// readers_integration_test.go drives the readers NewReaders builds against a task worktree of a real hub.

package arbiterstop

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestNewReaders_ReadTheTaskWorktree pins that the readers read the task worktree's own autonomy level.
// It also pins that they find no escalation at a row that is no Bouncer.
func TestNewReaders_ReadTheTaskWorktree(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}})
	location, err := lymcwd.Resolve(h.PairCodeWorktree(hubforge.TemplatePairSlug))
	if err != nil {
		t.Fatalf("lymcwd.Resolve() = %v; want nil", err)
	}
	path := configengine.ConfigFile(location.AnchorPath(), "beam")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte("autonomy: unattended\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}

	readers := NewReaders(location)

	if level := readers.AutonomyLevel(); level != dobbyengine.AutonomyUnattended {
		t.Errorf("AutonomyLevel() = %q; want %q", level, dobbyengine.AutonomyUnattended)
	}
	if facts, found, err := readers.EscalationFacts("Plan-Write"); found || err != nil {
		t.Errorf("EscalationFacts(Plan-Write) = %+v, found %v, %v; want not found and no error", facts, found, err)
	}
}

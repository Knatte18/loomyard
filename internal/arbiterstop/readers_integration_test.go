// readers_integration_test.go drives the readers NewReaders builds against a task worktree of a real hub.

package arbiterstop

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestNewReaders_FindNoEscalationAtARowThatIsNoBouncer pins no escalation and no error off a Bouncer row.
func TestNewReaders_FindNoEscalationAtARowThatIsNoBouncer(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}})
	location, err := lymcwd.Resolve(h.PairCodeWorktree(hubforge.TemplatePairSlug))
	if err != nil {
		t.Fatalf("lymcwd.Resolve() = %v; want nil", err)
	}

	readers := NewReaders(location)

	if facts, found, err := readers.EscalationFacts("Plan-Write"); found || err != nil {
		t.Errorf("EscalationFacts(Plan-Write) = %+v, found %v, %v; want not found and no error", facts, found, err)
	}
}

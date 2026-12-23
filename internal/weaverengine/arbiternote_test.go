// arbiternote_test.go covers ArbiterNote's naming of Weaver's run files under an anchor.

package weaverengine_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

func TestArbiterNote(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	anchor := t.TempDir()
	runDir := weaverengine.Dir(anchor)
	got := weaverengine.ArbiterNote(anchor)
	for _, want := range []string{
		planparser.PlanDir(anchor),
		filepath.Join(runDir, "state.json"),
		weaverengine.ReportsDir(anchor),
		filepath.Join(runDir, "journal.md"),
	} {
		if !strings.Contains(got, want) {
			t.Errorf("ArbiterNote() = %q; want it to name %q", got, want)
		}
	}
}

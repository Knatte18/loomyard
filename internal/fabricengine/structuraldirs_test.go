// structuraldirs_test.go pins that `.lym` is a reserved hub name, refused as a worktree slug.

package fabricengine

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestStructuralNameSets_DotLymIsReservedWithNoJunctionNames asserts that `.lym` is refused as a worktree slug.
// It is refused even when the caller-supplied junctionNames argument is empty.
// The refusal comes from the fabriclayout.StructuralNeverCommittedDirs union in IsReservedHubName.
// It does not depend on what a config wires.
func TestStructuralNameSets_DotLymIsReservedWithNoJunctionNames(t *testing.T) {
	tiergate.Require(t, 0)

	if !fabriclayout.IsReservedHubName(".lym", nil) {
		t.Errorf("IsReservedHubName(%q, nil) = false; want true", ".lym")
	}
}

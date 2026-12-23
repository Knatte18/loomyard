// hubworkspace_test.go tests which beam workspace files are stale.

package fabriccore_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStaleBeamWorkspaces(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	files := []fabriccore.BeamWorkspaceFile{
		{Slug: "gone", Marked: true},
		{Slug: "operators", Marked: false},
		{Slug: "kept", Marked: true},
	}
	got := fabriccore.StaleBeamWorkspaces(files, map[string]bool{"kept": true})
	if want := []string{"gone"}; !slices.Equal(got, want) {
		t.Errorf("StaleBeamWorkspaces() = %q; want %q, the marked file of a slug not kept", got, want)
	}
}

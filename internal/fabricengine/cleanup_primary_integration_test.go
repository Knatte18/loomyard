// cleanup_primary_integration_test.go pins that `lym fabric cleanup` stops.
// It stops when it cannot determine the repo's primary weft branch.
// Cleanup's deletions are irreversible, so the sweep fails closed.
// Each test runs over a two-repository hub and a one-repository hub, whose primary comes from different sources.
//
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCleanup_RefusesWhenPrimaryWeftBranchIsUndeterminable asserts that a failed read of the primary stops the sweep.
// The read fails over real git, and the hub then gets no orphan sweep at all.
// One case is a two-repository hub whose board worktree is not a readable git checkout.
// The other is a one-repository hub whose records store cannot be read.
// Cleanup's deletions are irreversible, so an undeterminable primary branch must fail closed.
func TestCleanup_RefusesWhenPrimaryWeftBranchIsUndeterminable(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name  string
		build func(t *testing.T) *hubforge.Hub
		// spoil makes the primary undeterminable, given the hub and its records store's path.
		spoil func(t *testing.T, h *hubforge.Hub, recordsDir string)
		// wantErrorFormats are substrings of the refusal, each a format with the records store's path as its one operand.
		wantErrorFormats []string
	}{
		{
			name:  "TwoRepositoryBoardGone",
			build: func(t *testing.T) *hubforge.Hub { return hubforge.CopyHub(t, hubforge.Shape{Anchor: "."}) },
			spoil: func(t *testing.T, h *hubforge.Hub, recordsDir string) {
				if err := os.RemoveAll(fabriclayout.BoardDir(h.Location.HubPath)); err != nil {
					t.Fatalf("remove board worktree: %v", err)
				}
			},
		},
		{
			name:  "OneRepositoryConfigUnparsable",
			build: func(t *testing.T) *hubforge.Hub { return hubforge.NewOneRepoHub(t, hubforge.OneRepoOptions{}) },
			spoil: func(t *testing.T, h *hubforge.Hub, recordsDir string) {
				if err := os.WriteFile(filepath.Join(recordsDir, ".git", "config"), []byte("[core\nthis is not a config file\n"), 0o644); err != nil {
					t.Fatalf("overwrite the records store's config: %v", err)
				}
			},
			wantErrorFormats: []string{"cannot read the records store at %s"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := tt.build(t)
			recordsDir := mustRecordsRepoRoot(t, h.Location)
			tt.spoil(t, h, recordsDir)

			_, err := h.Topology.Cleanup(h.Location, true, true, false)
			if err == nil {
				t.Fatal("Cleanup() = nil error; want a refusal when the primary weft branch cannot be determined")
			}
			for _, format := range tt.wantErrorFormats {
				want := fmt.Sprintf(format, recordsDir)
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Cleanup() error = %q; want it to contain %q", err.Error(), want)
				}
			}
		})
	}
}

// dobbyrelay_test.go pins what the dobby relay's run-state read gives of a run awaiting at a Bouncer row.

package beamcli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestPairRunState_ReadsWhetherTheEscalatedRoundOfAnAwaitingBouncerHoldsADecision(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const bouncerRow = "Code-Bouncer"
	const escalationRecord = "---\nround: 1\ncause: budget\n---\nbrief\n"
	subdir, isBouncer, err := loomrecipe.BouncerRunSubdir(bouncerRow)
	if err != nil || !isBouncer {
		t.Fatalf("BouncerRunSubdir(%q) = %q, %v, %v; want a run_subdir", bouncerRow, subdir, isBouncer, err)
	}
	tests := []struct {
		slug  string
		state string
		// decisionFile is the round-1 circling decision file's content; empty leaves it absent.
		decisionFile string
		want         bool
	}{
		{"decided", "awaiting", "---\nround: 1\ndecision: accept\ncause: budget\nsettled: false\n---\n", true},
		{"undecided", "awaiting", "", false},
		{"malformed", "awaiting", "accept\n", false},
		{"running", "running", "---\nround: 1\ndecision: accept\ncause: budget\nsettled: false\n---\n", false},
	}

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	prime := h.Location
	for _, tt := range tests {
		hubforge.AddPair(t, h, tt.slug)
	}
	for _, tt := range tests {
		t.Run(tt.slug, func(t *testing.T) {
			t.Parallel()
			pair, err := pairLocation(prime, tt.slug)
			if err != nil {
				t.Fatalf("pairLocation(%s) = _, %v; want nil", tt.slug, err)
			}
			statusFile := shedrun.StatusFile(pair, shedrun.SelfRunID)
			runDir := filepath.Join(loomengine.LoomReviewsDir(pair), subdir)
			if err := os.MkdirAll(filepath.Dir(statusFile), 0o755); err != nil {
				t.Fatalf("mkdir %s: %v", filepath.Dir(statusFile), err)
			}
			if err := os.MkdirAll(runDir, 0o755); err != nil {
				t.Fatalf("mkdir %s: %v", runDir, err)
			}
			files := map[string]string{
				statusFile: `{"state":"` + tt.state + `","current_producer":"` + bouncerRow + `"}`,
				filepath.Join(runDir, "round-1-review.md"):     "review\n",
				filepath.Join(runDir, "round-1-escalation.md"): escalationRecord,
			}
			if tt.decisionFile != "" {
				files[filepath.Join(runDir, "round-1-circling-decision.md")] = tt.decisionFile
			}
			for path, content := range files {
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatalf("write %s: %v", path, err)
				}
			}

			got, found, err := pairRunState(prime)(tt.slug)

			if err != nil || !found || got.EscalationDecided != tt.want {
				t.Errorf("pairRunState(%s) = %+v, %v, %v; want EscalationDecided %v, found, nil", tt.slug, got, found, err, tt.want)
			}
		})
	}
}

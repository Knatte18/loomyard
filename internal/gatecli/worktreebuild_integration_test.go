// worktreebuild_integration_test.go drives BuildWorktree in a hub's worktree, with a shell command as the build step.
// It is Tier 1: it builds a hub and spawns the platform shell.

package gatecli

import (
	"bytes"
	"context"
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestBuildWorktree_AnswersWhetherTheWorktreeAsItStandsBuilds(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	cfg := gateslot.Config{Slots: 1, Build: gateslot.BuildStep{
		Command: "cat source.txt && grep -q \"$WANTED\" source.txt", Env: map[string]string{"WANTED": "builds"}, TimeoutMin: 1,
	}}
	for _, tt := range []struct {
		source  string
		wantErr string
	}{
		{"builds\n", ""},
		{"broken\n", "gate.build exited 1"},
	} {
		// The file is never committed, as a caller's rewrite is not when it asks.
		plankit.WriteTree(t, h.PrimeWorktree(), map[string]string{"source.txt": tt.source})
		var out bytes.Buffer

		err := BuildWorktree(context.Background(), h.Location, cfg, "test build", &out)

		if (err == nil) != (tt.wantErr == "") || (err != nil && err.Error() != tt.wantErr) {
			t.Errorf("BuildWorktree() over %q = %v; want error %q", tt.source, err, tt.wantErr)
		}
		if out.String() != tt.source {
			t.Errorf("BuildWorktree() over %q wrote %q; want the build's output %q", tt.source, out.String(), tt.source)
		}
	}
}

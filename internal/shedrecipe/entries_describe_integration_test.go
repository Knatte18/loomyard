// entries_describe_integration_test.go covers the Describe row's clean gate over a git repository.
// The lead never commits, so the row's clean entry must ask it to undo a stray edit.

package shedrecipe

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDescribeEntry_CleanGateAsksToUndoAStrayEdit(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	env := newDescribeTestEnv(t)
	gitkit.Git(t, env.WorktreeRoot, "init", "-b", "main")
	gitkit.Git(t, env.WorktreeRoot, "config", "user.email", "test@test.com")
	gitkit.Git(t, env.WorktreeRoot, "config", "user.name", "Test")
	gitkit.CommitFile(t, env.WorktreeRoot, "a.txt", "a\n", "init")
	if err := os.WriteFile(filepath.Join(env.WorktreeRoot, "a.txt"), []byte("stray edit\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(a.txt) = %v; want nil", err)
	}

	fake := &shedfake.SeatRunner{Results: []seatengine.Result{leadDoneResult(env.DescriptionPath)}}
	env.Seats = fake
	p, err := describeEntry(RowIdentity{Name: "Row"}, gatesCfg("clean", 3), env)
	if err != nil {
		t.Fatalf("describeEntry() error = %v; want nil", err)
	}
	shedfake.RequireOutcome(t, p, shedengine.Done)
	if len(fake.GotTables) != 1 {
		t.Fatalf("seat runner saw %d tables; want 1", len(fake.GotTables))
	}
	gate := fake.GotTables[0].Gate
	if len(gate) != 1 || gate[0].Name != "clean" || gate[0].Attempts != 3 {
		t.Fatalf("table gate = %+v; want the one \"clean\" entry with 3 attempts", gate)
	}

	got, err := gate[0].Gate()
	if err != nil {
		t.Fatalf("clean gate error = %v; want nil", err)
	}
	if got.Passed {
		t.Errorf("clean gate Passed = true; want false over the stray edit")
	}
	if !strings.Contains(got.Findings, "Never commit") {
		t.Errorf("clean gate Findings = %q; want it to contain %q", got.Findings, "Never commit")
	}
	if strings.Contains(got.Findings, "Commit each one") {
		t.Errorf("clean gate Findings = %q; want no instruction to commit", got.Findings)
	}
}

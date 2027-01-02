// entries_describe_integration_test.go covers the clean gates of the Describe and DarnWrite rows over a git repository.
// The Describe lead never commits, so the row's clean entry must ask it to undo a stray edit.
// The darn writer does commit, and its clean entry records the writer commit once the tree is clean.

package shedrecipe

import (
	"context"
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

func TestCleanGate_AsksDescribeToUndoAndRecordsTheDarnWritersCommit(t *testing.T) {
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

	darnEnv := darnTestEnv(t)
	darnEnv.WorktreeRoot = env.WorktreeRoot
	recorded := 0
	darnEnv.Darn.RecordWriterCommit = func() error { recorded++; return nil }
	darnFake := &shedfake.SeatRunner{Results: []seatengine.Result{leadDoneResult(filepath.Join(t.TempDir(), "description.md"))}}
	darnEnv.Seats = darnFake
	writer, err := darnWriteEntry(RowIdentity{Name: "Row"}, gatesCfg("clean", 3), darnEnv)
	if err != nil {
		t.Fatalf("darnWriteEntry() error = %v; want nil", err)
	}
	// The fake session runs no gate, so only the gate it was given matters here.
	_, _, _ = writer.Call(context.Background())
	if len(darnFake.GotTables) != 1 {
		t.Fatalf("seat runner saw %d darn tables; want 1", len(darnFake.GotTables))
	}
	for _, step := range []struct {
		content string
		want    int
	}{{"stray edit\n", 0}, {"a\n", 1}} {
		if err := os.WriteFile(filepath.Join(env.WorktreeRoot, "a.txt"), []byte(step.content), 0o644); err != nil {
			t.Fatalf("WriteFile(a.txt) = %v; want nil", err)
		}
		result, err := darnFake.GotTables[0].Gate[0].Gate()
		if err != nil || result.Passed != (step.want == 1) || recorded != step.want {
			t.Errorf("darn clean gate over %q = %+v, %v with %d commits recorded; want %d", step.content, result, err, recorded, step.want)
		}
	}
}

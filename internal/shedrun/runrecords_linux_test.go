// runrecords_linux_test.go covers run record writes that fail part-way, under a file size limit only Linux sets.

package shedrun

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/fsizekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// runRecordWriteLimitBytes is a file size limit below the length of every record the limited writes make.
const runRecordWriteLimitBytes = 4

// runRecordWrites holds one write of each record of the run "slug" that is made under the file size limit.
// before writes the record that stands when the limited write starts; nil leaves none.
var runRecordWrites = []struct {
	name   string
	path   func(l *lymcwd.Location) string
	before func(l *lymcwd.Location) error
	write  func(l *lymcwd.Location) error
}{
	{
		name: "seed",
		path: func(l *lymcwd.Location) string { return SeedFile(l, "slug") },
		write: func(l *lymcwd.Location) error {
			return WriteSeed(l, "slug", Seed{Recipe: RecipeDarn, Driver: DriverGo})
		},
	},
	{
		name:   "landed-commit",
		path:   func(l *lymcwd.Location) string { return LandedCommitFile(l, "slug") },
		before: func(l *lymcwd.Location) error { return WriteLandedCommit(l, "slug", LandedCommit{Commit: "abc123"}) },
		write:  func(l *lymcwd.Location) error { return WriteLandedCommit(l, "slug", LandedCommit{Commit: "def456"}) },
	},
	{
		name:   "child-recipe",
		path:   func(l *lymcwd.Location) string { return ChildRecipeFile(l, "slug") },
		before: func(l *lymcwd.Location) error { return WriteChildRecipe(l, "slug", RecipeMotif) },
		write:  func(l *lymcwd.Location) error { return WriteChildRecipe(l, "slug", RecipeDarn) },
	},
}

// hubLocation returns the location of a synthetic worktree in the hub directory hub.
func hubLocation(hub string) *lymcwd.Location {
	return &lymcwd.Location{RepoName: "repo", HubPath: hub, WorktreeName: worktreeName, AnchorRel: "."}
}

// init registers every run record write as an operation a child runs under the file size limit.
func init() {
	for _, record := range runRecordWrites {
		fsizekit.Register("run-record-"+record.name, func(hub string) error { return record.write(hubLocation(hub)) })
	}
}

func TestRunRecords_FailedWriteLeavesWhatStoodBefore(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	for _, record := range runRecordWrites {
		t.Run(record.name, func(t *testing.T) {
			t.Parallel()
			hub := t.TempDir()
			l := hubLocation(hub)
			var before []byte
			if record.before != nil {
				if err := record.before(l); err != nil {
					t.Fatalf("the write before = %v; want nil", err)
				}
				var err error
				if before, err = os.ReadFile(record.path(l)); err != nil {
					t.Fatal(err)
				}
			}

			if got := fsizekit.RunUnderLimit(t, "run-record-"+record.name, runRecordWriteLimitBytes, hub); got == "" {
				t.Fatal("the write under the file size limit = nil; want an error")
			}
			after, err := os.ReadFile(record.path(l))
			if string(after) != string(before) || os.IsNotExist(err) != (record.before == nil) {
				t.Errorf("the record after the failed write = %q, %v; want what stood before, %q", after, err, before)
			}
			if err := record.write(l); err != nil {
				t.Errorf("the write tried again = %v; want nil", err)
			}
		})
	}
}

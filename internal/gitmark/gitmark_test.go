// gitmark_test.go checks what two marks of a real worktree name as changed, for each point a mark holds.

package gitmark_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitmark"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCompareNamesWhatChangedInTheWorktree(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	write := func(t *testing.T, dir, rel, content string) {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	tests := []struct {
		name string
		// act runs between the marks;
		// dir is the marked worktree and other a second worktree of its repository.
		act func(t *testing.T, dir, other string)
		// want holds a leading part of each change in order, and wantRefs the ref each names.
		want     []string
		wantRefs []string
		// wantAdded holds the new files of all changes together.
		wantAdded []string
	}{
		{name: "NothingRan", act: func(*testing.T, string, string) {}},
		{
			name: "ReadsAndAnUndoneStash",
			act: func(t *testing.T, dir, _ string) {
				gitkit.Git(t, dir, "status")
				write(t, dir, "a.txt", "two\n")
				gitkit.Git(t, dir, "stash")
				gitkit.Git(t, dir, "stash", "pop")
				write(t, dir, "a.txt", "one\n")
			},
		},
		{
			name: "ThrowawayRepositoryInAnIgnoredDirectory",
			act: func(t *testing.T, dir, _ string) {
				write(t, dir, "scratch/r/x.txt", "x\n")
			},
		},
		{
			name: "Commit",
			act: func(t *testing.T, dir, _ string) {
				gitkit.Git(t, dir, "commit", "--allow-empty", "-m", "x")
			},
			want: []string{"HEAD moved from task at "}, wantRefs: []string{""},
		},
		{
			name: "StagedAndEditedFile",
			act: func(t *testing.T, dir, _ string) {
				write(t, dir, "a.txt", "two\n")
				gitkit.Git(t, dir, "add", "a.txt")
			},
			want: []string{"the index changed", "the working tree changed: a.txt"}, wantRefs: []string{"", ""},
		},
		{
			name: "UntrackedFileBesideAnEditedOne",
			act: func(t *testing.T, dir, _ string) {
				write(t, dir, "a.txt", "two\n")
				write(t, dir, "new.txt", "x\n")
			},
			want: []string{"the working tree changed: a.txt, new.txt"}, wantRefs: []string{""}, wantAdded: []string{"new.txt"},
		},
		{
			name: "SharedRefs",
			act: func(t *testing.T, dir, _ string) {
				gitkit.Git(t, dir, "branch", "extra")
				gitkit.Git(t, dir, "tag", "v1")
				gitkit.Git(t, dir, "branch", "-D", "idle")
				write(t, dir, "a.txt", "two\n")
				gitkit.Git(t, dir, "stash")
			},
			want:     []string{"branch extra was created at ", "branch idle was deleted", "the stash was created at ", "tag v1 was created at "},
			wantRefs: []string{"refs/heads/extra", "refs/heads/idle", "refs/stash", "refs/tags/v1"},
		},
		{
			name: "CommitInAnotherWorktree",
			act: func(t *testing.T, _, other string) {
				gitkit.Git(t, other, "commit", "--allow-empty", "-m", "x")
			},
			want: []string{"branch other moved from "}, wantRefs: []string{"refs/heads/other"},
		},
		{
			name: "CommitBesideAnUnreadableWorkingTree",
			act: func(t *testing.T, dir, _ string) {
				gitkit.Git(t, dir, "init", "nested")
				gitkit.Git(t, dir, "commit", "--allow-empty", "-m", "x")
			},
			want: []string{"HEAD moved from task at "}, wantRefs: []string{""},
		},
		{
			name: "PushOfTheBranchsOwnCommits",
			act:  func(t *testing.T, dir, _ string) { gitkit.Git(t, dir, "push", "origin", "HEAD:refs/heads/task") },
		},
		{
			name: "PushOfAForeignCommitToTheBranch",
			act: func(t *testing.T, dir, other string) {
				gitkit.Git(t, other, "commit", "--allow-empty", "-m", "x")
				gitkit.Git(t, other, "push", "--force", "origin", "HEAD:refs/heads/task")
			},
			want: []string{"branch other moved from ", "branch task on origin moved from "}, wantRefs: []string{"refs/heads/other", ""},
		},
		{
			name: "BranchDeletedOnOrigin",
			act:  func(t *testing.T, dir, _ string) { gitkit.Git(t, dir, "push", "origin", ":refs/heads/task") },
			want: []string{"branch task on origin was deleted"}, wantRefs: []string{""},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			dir, other, bare := filepath.Join(root, "task"), filepath.Join(root, "other"), filepath.Join(root, "bare")
			gitkit.Git(t, root, "init", "--bare", bare)
			gitkit.Git(t, root, "init", "-b", "task", dir)
			write(t, dir, "a.txt", "one\n")
			gitkit.Git(t, dir, "add", ".")
			gitkit.Git(t, dir, "commit", "-m", "first")
			gitkit.Git(t, dir, "remote", "add", "origin", bare)
			gitkit.Git(t, dir, "push", "origin", "task")
			gitkit.Git(t, dir, "commit", "--allow-empty", "-m", "second")
			gitkit.Git(t, dir, "branch", "idle")
			gitkit.Git(t, dir, "worktree", "add", "-b", "other", other)

			before, err := gitmark.Take(dir, time.Minute)
			if err != nil {
				t.Fatalf("Take() before = %v", err)
			}
			tt.act(t, dir, other)
			after, err := gitmark.Take(dir, time.Minute)
			if err != nil {
				t.Fatalf("Take() after = %v", err)
			}
			changes, err := gitmark.Compare(dir, before, after, func(path string) bool { return strings.HasPrefix(path, "scratch/") })
			if err != nil {
				t.Fatalf("Compare() = %v", err)
			}
			if !before.OriginRead || !after.OriginRead {
				t.Errorf("origin read = %t, %t (%s%s); want both read", before.OriginRead, after.OriginRead, before.OriginError, after.OriginError)
			}
			if len(changes) != len(tt.want) {
				t.Fatalf("Compare() = %+v; want %q", changes, tt.want)
			}
			var added []string
			for _, change := range changes {
				added = append(added, change.Added...)
			}
			if !slices.Equal(added, tt.wantAdded) {
				t.Errorf("added files = %q; want %q", added, tt.wantAdded)
			}
			for i, change := range changes {
				if !strings.HasPrefix(change.What, tt.want[i]) || change.Ref != tt.wantRefs[i] {
					t.Errorf("change %d = %+v; want %q on ref %q", i, change, tt.want[i], tt.wantRefs[i])
				}
				if want := strings.HasPrefix(tt.want[i], "branch task on origin "); change.Origin != want {
					t.Errorf("change %d = %+v; want Origin %t", i, change, want)
				}
				if want := strings.HasPrefix(tt.want[i], "HEAD moved "); change.Head != want {
					t.Errorf("change %d = %+v; want Head %t", i, change, want)
				}
			}
		})
	}
}

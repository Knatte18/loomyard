// reportreads_integration_test.go covers the reads that a report over finished runs builds on:
// TagRefs, Log, SubdirsAtRevision, PreImageLines and BlameLines.
// It runs them against one real git repository whose commits carry fixed committer dates.
// It reuses blobread_integration_test.go's commitAllAt and gitrepo_test.go's writeFile fixture helpers.

package gitrepo_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The fixed committer dates of the commits TestReportReads builds, one day apart.
const (
	dateA = "2026-01-01T12:00:00Z"
	dateB = "2026-01-02T12:00:00Z"
	dateS = "2026-01-03T12:00:00Z"
	dateM = "2026-01-04T12:00:00Z"
	dateF = "2026-01-05T12:00:00Z"
)

// mustParseDate parses an RFC 3339 fixture date.
func mustParseDate(t *testing.T, date string) time.Time {
	t.Helper()

	parsed, err := time.Parse(time.RFC3339, date)
	if err != nil {
		t.Fatalf("parse date %q: %v", date, err)
	}
	return parsed
}

// mergeNoFastForwardAt merges branch into the checked-out branch of dir with a --no-ff merge commit.
// Both the author and committer date are set to committerDate.
func mergeNoFastForwardAt(t *testing.T, dir, branch, committerDate string) {
	t.Helper()

	cmd := exec.Command("git", "merge", "--no-ff", "-m", "merge "+branch, branch)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_COMMITTER_DATE="+committerDate, "GIT_AUTHOR_DATE="+committerDate)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git merge %s in %s: %v; output: %s", branch, dir, err, out)
	}
}

// logSHAs returns the SHAs of commits in order.
func logSHAs(commits []gitrepo.LogCommit) []string {
	shas := make([]string, len(commits))
	for i, commit := range commits {
		shas[i] = commit.SHA
	}
	return shas
}

// TestReportReads drives the report reads over one repository:
// commit A adds runs/a/status.json holding four lines;
// commit B rewrites it to three lines and adds docs/x.md;
// a side branch commit S adds side.txt, and commit M merges S into the main line with --no-ff;
// commit F rewrites the first line of the file.
// An annotated tag archive/a/1 points at A, a lightweight archive/b/2 at M and other at B.
// Every step only reads, so the steps run serially in one order over the shared repository.
func TestReportReads(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir, repo := gitrepo.NewRigEmptyRepo(t)
	if err := os.MkdirAll(filepath.Join(dir, "runs", "a"), 0o755); err != nil {
		t.Fatalf("mkdir runs/a: %v", err)
	}
	writeFile(t, dir, "runs/a/status.json", "l1\nl2\nl3\nl4\n")
	gitkit.Git(t, dir, "add", ".")
	commitAllAt(t, dir, "commit A", dateA)
	shaA := requireCurrentSHA(t, repo)

	writeFile(t, dir, "runs/a/status.json", "l1\nL2\nl4\n")
	if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o755); err != nil {
		t.Fatalf("mkdir docs: %v", err)
	}
	writeFile(t, dir, "docs/x.md", "doc")
	gitkit.Git(t, dir, "add", ".")
	commitAllAt(t, dir, "commit B", dateB)
	shaB := requireCurrentSHA(t, repo)

	gitkit.Git(t, dir, "checkout", "-b", "side")
	writeFile(t, dir, "side.txt", "side")
	gitkit.Git(t, dir, "add", ".")
	commitAllAt(t, dir, "commit S", dateS)
	shaS := requireCurrentSHA(t, repo)
	gitkit.Git(t, dir, "checkout", "main")
	mergeNoFastForwardAt(t, dir, "side", dateM)
	shaM := requireCurrentSHA(t, repo)

	gitkit.Git(t, dir, "tag", "-a", "-m", "archive a", "archive/a/1", shaA)
	gitkit.Git(t, dir, "tag", "archive/b/2", shaM)
	gitkit.Git(t, dir, "tag", "other", shaB)

	writeFile(t, dir, "runs/a/status.json", "X1\nL2\nl4\n")
	gitkit.Git(t, dir, "add", ".")
	commitAllAt(t, dir, "commit F", dateF)
	shaF := requireCurrentSHA(t, repo)

	steps := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"TagRefs lists the prefixed tags peeled and ordered by date", func(t *testing.T) {
			got, err := repo.TagRefs("archive/")
			if err != nil {
				t.Fatalf("TagRefs error = %v", err)
			}
			want := []gitrepo.TagRef{
				{Name: "archive/a/1", Commit: shaA, Committed: mustParseDate(t, dateA)},
				{Name: "archive/b/2", Commit: shaM, Committed: mustParseDate(t, dateM)},
			}
			if len(got) != len(want) {
				t.Fatalf("TagRefs(archive/) = %+v; want %+v", got, want)
			}
			for i := range want {
				if got[i].Name != want[i].Name || got[i].Commit != want[i].Commit || !got[i].Committed.Equal(want[i].Committed) {
					t.Errorf("TagRefs(archive/)[%d] = %+v; want %+v", i, got[i], want[i])
				}
			}

			none, err := repo.TagRefs("nope/")
			if err != nil || len(none) != 0 {
				t.Errorf("TagRefs(nope/) = (%+v, %v); want none", none, err)
			}
		}},
		{"BranchRefs lists the local branches by name, skips git's ref lock files and errors on a tip that is no commit", func(t *testing.T) {
			gitkit.Git(t, dir, "branch", "pair/x", shaA)
			gitkit.Git(t, dir, "branch", "pair/y", shaB)

			// git creates a ref's lock file empty, writes the new value into it and renames it over the ref:
			// these stand for one update caught before its write and one caught before its rename.
			lockFiles := map[string]string{
				filepath.Join(dir, ".git", "refs", "heads", "pair", "z.lock"): "",
				filepath.Join(dir, ".git", "refs", "heads", "side.lock"):      shaA + "\n",
			}
			for path, content := range lockFiles {
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatalf("write the ref lock file: %v", err)
				}
				t.Cleanup(func() {
					if err := os.Remove(path); err != nil {
						t.Errorf("remove the ref lock file: %v", err)
					}
				})
			}

			got, err := repo.BranchRefs()
			if err != nil {
				t.Fatalf("BranchRefs error = %v", err)
			}
			want := []gitrepo.BranchRef{
				{Name: "main", Commit: shaF, Committed: mustParseDate(t, dateF)},
				{Name: "pair/x", Commit: shaA, Committed: mustParseDate(t, dateA)},
				{Name: "pair/y", Commit: shaB, Committed: mustParseDate(t, dateB)},
				{Name: "side", Commit: shaS, Committed: mustParseDate(t, dateS)},
			}
			if len(got) != len(want) {
				t.Fatalf("BranchRefs() = %+v; want %+v", got, want)
			}
			for i := range want {
				if got[i].Name != want[i].Name || got[i].Commit != want[i].Commit || !got[i].Committed.Equal(want[i].Committed) {
					t.Errorf("BranchRefs()[%d] = %+v; want %+v", i, got[i], want[i])
				}
			}

			blob := gitkit.Git(t, dir, "rev-parse", "HEAD:docs/x.md")
			// git update-ref refuses a non-commit under refs/heads, so the loose ref is written directly.
			blobbyRef := filepath.Join(dir, ".git", "refs", "heads", "blobby")
			if err := os.WriteFile(blobbyRef, []byte(blob+"\n"), 0o644); err != nil {
				t.Fatalf("write the blob branch ref: %v", err)
			}
			if _, err := repo.BranchRefs(); err == nil || !strings.Contains(err.Error(), `"blobby"`) {
				t.Errorf("BranchRefs() over a branch at a blob error = %v; want one naming blobby", err)
			}
			if err := os.Remove(blobbyRef); err != nil {
				t.Fatalf("remove the blob branch ref: %v", err)
			}
		}},
		{"Log walks from a tip as the query shapes it", func(t *testing.T) {
			// plainCommit accepts every commit but the merge, whose message opens "merge ".
			plainCommit := func(message string) bool { return strings.HasPrefix(message, "commit ") }
			tests := []struct {
				name  string
				query gitrepo.LogQuery
				want  []string
			}{
				{"every parent", gitrepo.LogQuery{}, []string{shaM, shaS, shaB, shaA}},
				{"first parent only", gitrepo.LogQuery{FirstParent: true}, []string{shaM, shaB, shaA}},
				{"first parent since a date", gitrepo.LogQuery{FirstParent: true, Since: mustParseDate(t, dateB)}, []string{shaM, shaB}},
				{"every parent since a date", gitrepo.LogQuery{Since: mustParseDate(t, dateS)}, []string{shaM, shaS}},
				{"path prefix", gitrepo.LogQuery{PathPrefix: "runs"}, []string{shaB, shaA}},
				{"limit", gitrepo.LogQuery{Limit: 1}, []string{shaM}},
				{"first parent through a message filter", gitrepo.LogQuery{FirstParent: true, MessageFilter: plainCommit}, []string{shaB, shaA}},
				{"first parent through a message filter with a limit", gitrepo.LogQuery{FirstParent: true, MessageFilter: plainCommit, Limit: 1}, []string{shaB}},
				{"message filter with a limit", gitrepo.LogQuery{MessageFilter: plainCommit, Limit: 1}, []string{shaS}},
			}
			for _, tt := range tests {
				got, err := repo.Log(shaM, tt.query)
				if err != nil {
					t.Fatalf("Log(%s) error = %v", tt.name, err)
				}
				if gotSHAs := logSHAs(got); !reflect.DeepEqual(gotSHAs, tt.want) {
					t.Errorf("Log(%s) = %v; want %v", tt.name, gotSHAs, tt.want)
				}
			}

			// A limited search ends at the commit it keeps, so it succeeds in a copy of the repository that lacks the one before.
			cut := t.TempDir()
			if err := os.CopyFS(cut, os.DirFS(dir)); err != nil {
				t.Fatalf("copy the repository: %v", err)
			}
			gitkit.RemoveLooseObject(t, cut, shaA)
			newest, err := gitrepo.New(cut).Log(shaM, gitrepo.LogQuery{FirstParent: true, MessageFilter: plainCommit, Limit: 1})
			if err != nil || !reflect.DeepEqual(logSHAs(newest), []string{shaB}) {
				t.Errorf("Log(limited search with A's object gone) = (%v, %v); want [%s]", logSHAs(newest), err, shaB)
			}

			byPath, err := repo.Log(shaM, gitrepo.LogQuery{PathPrefix: "runs"})
			if err != nil {
				t.Fatalf("Log(path prefix) error = %v", err)
			}
			for _, commit := range byPath {
				if !reflect.DeepEqual(commit.Paths, []string{"runs/a/status.json"}) {
					t.Errorf("Log(path prefix) commit %s Paths = %v; want [runs/a/status.json]", commit.SHA, commit.Paths)
				}
			}

			first, err := repo.Log(shaM, gitrepo.LogQuery{Limit: 1})
			if err != nil || len(first) != 1 {
				t.Fatalf("Log(limit) = (%+v, %v); want one commit", first, err)
			}
			if !reflect.DeepEqual(first[0].Parents, []string{shaB, shaS}) || first[0].Paths != nil || !first[0].Committed.Equal(mustParseDate(t, dateM)) {
				t.Errorf("Log(limit)[0] = %+v; want parents [B S], no paths and M's date", first[0])
			}

			if _, err := repo.Log("not-a-sha", gitrepo.LogQuery{}); !errors.Is(err, gitrepo.ErrInvalidSHA) {
				t.Errorf("Log(not-a-sha) error = %v; want ErrInvalidSHA", err)
			}
		}},
		{"SubdirsAtRevision lists the directories of one directory", func(t *testing.T) {
			tests := []struct {
				dir  string
				want []string
			}{
				{"runs", []string{"a"}},
				{"", []string{"docs", "runs"}},
				{"absent", nil},
			}
			for _, tt := range tests {
				got, err := repo.SubdirsAtRevision(shaB, tt.dir)
				if err != nil {
					t.Fatalf("SubdirsAtRevision(%q) error = %v", tt.dir, err)
				}
				if !reflect.DeepEqual(got, tt.want) {
					t.Errorf("SubdirsAtRevision(B, %q) = %v; want %v", tt.dir, got, tt.want)
				}
			}

			if _, err := repo.SubdirsAtRevision("not-a-sha", ""); !errors.Is(err, gitrepo.ErrInvalidSHA) {
				t.Errorf("SubdirsAtRevision(not-a-sha) error = %v; want ErrInvalidSHA", err)
			}
		}},
		{"PreImageLines lists the first parent's lines a commit removes or replaces", func(t *testing.T) {
			tests := []struct {
				name string
				sha  string
				want map[string][]int
			}{
				{"a rewrite of two lines, with the added file absent", shaB, map[string][]int{"runs/a/status.json": {2, 3}}},
				{"a replaced first line", shaF, map[string][]int{"runs/a/status.json": {1}}},
				{"a root commit", shaA, map[string][]int{}},
				{"a merge that only adds a file against its first parent", shaM, map[string][]int{}},
			}
			for _, tt := range tests {
				got, err := repo.PreImageLines(tt.sha)
				if err != nil {
					t.Fatalf("PreImageLines(%s) error = %v", tt.name, err)
				}
				if !reflect.DeepEqual(got, tt.want) {
					t.Errorf("PreImageLines(%s) = %v; want %v", tt.name, got, tt.want)
				}
			}

			if _, err := repo.PreImageLines("not-a-sha"); !errors.Is(err, gitrepo.ErrInvalidSHA) {
				t.Errorf("PreImageLines(not-a-sha) error = %v; want ErrInvalidSHA", err)
			}
		}},
		{"BlameLines attributes each line to the first-parent commit that brought it", func(t *testing.T) {
			got, err := repo.BlameLines(shaM, "runs/a/status.json", []int{1, 2, 3})
			if err != nil {
				t.Fatalf("BlameLines(status.json) error = %v", err)
			}
			if want := map[int]string{1: shaA, 2: shaB, 3: shaA}; !reflect.DeepEqual(got, want) {
				t.Errorf("BlameLines(M, status.json, [1 2 3]) = %v; want %v", got, want)
			}

			got, err = repo.BlameLines(shaM, "side.txt", []int{1})
			if err != nil {
				t.Fatalf("BlameLines(side.txt) error = %v", err)
			}
			if want := map[int]string{1: shaM}; !reflect.DeepEqual(got, want) {
				t.Errorf("BlameLines(M, side.txt, [1]) = %v; want %v, the merge and not the side commit %s", got, want, shaS)
			}

			got, err = repo.BlameLines(shaM, "runs/a/status.json", nil)
			if err != nil || len(got) != 0 {
				t.Errorf("BlameLines(no lines) = (%v, %v); want an empty map", got, err)
			}

			for _, bad := range []struct{ rev, path string }{{"not-a-sha", "side.txt"}, {shaM, "-x"}} {
				if _, err := repo.BlameLines(bad.rev, bad.path, []int{1}); !errors.Is(err, gitrepo.ErrInvalidSHA) {
					t.Errorf("BlameLines(%q, %q) error = %v; want ErrInvalidSHA", bad.rev, bad.path, err)
				}
			}
		}},
	}
	for _, step := range steps {
		t.Run(step.name, step.run)
	}
}

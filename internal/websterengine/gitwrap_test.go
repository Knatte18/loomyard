// gitwrap_test.go exercises the real-git probes and verbs:
// headSHA, dirty, otherWorktrees, reconcileReportHead and refuseMidMerge.
// Each test builds its own scratch repository under t.TempDir().
// It reuses the package's hermetic TestMain (testmain_test.go),
// so these git spawns never inherit the operator's global gitconfig.

package websterengine

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// gitwrapNewScratchRepo returns an initialised, empty git repository under t.TempDir() with a committer identity.
// It exists as a copy because the external test package cannot share an unexported helper with this one.
func gitwrapNewScratchRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()

	gitkit.Git(t, dir, "init")
	gitkit.Git(t, dir, "config", "user.name", "Test User")
	gitkit.Git(t, dir, "config", "user.email", "test@example.com")

	return dir
}

// TestOtherWorktrees names, from either side of a worktree pair, the one other worktree of the repository.
// A files-backed repository is read with no git on PATH, so the read starts no git process;
// a reftable repository is read through `git worktree list --porcelain`.
// It runs serially: the files-backed row empties PATH, which is process-global.
func TestOtherWorktrees(t *testing.T) {
	tiergate.Require(t, 1)

	tests := []struct {
		name string
		// initArgs are the `git init` arguments that create the repository.
		initArgs []string
		// noGit empties PATH before the read.
		noGit bool
		// minimumGit is the oldest git that can create the repository, empty for any.
		minimumGit string
	}{
		{name: "files backend read with no git process", initArgs: []string{"init"}, noGit: true},
		{name: "reftable backend falls back to git", initArgs: []string{"init", "--ref-format=reftable"}, minimumGit: "2.45"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.minimumGit != "" {
				gitkit.SkipBelowGitVersion(t, tt.minimumGit, "git init --ref-format=reftable")
			}
			dir := t.TempDir()
			gitkit.Git(t, dir, tt.initArgs...)
			gitkit.CommitFile(t, dir, "a.txt", "one", "first")
			added := filepath.Join(t.TempDir(), "added")
			gitkit.Git(t, dir, "worktree", "add", added)
			mainCanon, err := canonicalPath(dir)
			if err != nil {
				t.Fatal(err)
			}
			addedCanon, err := canonicalPath(added)
			if err != nil {
				t.Fatal(err)
			}
			if tt.noGit {
				t.Setenv("PATH", "")
			}

			for _, side := range []struct{ from, want string }{{dir, addedCanon}, {added, mainCanon}} {
				got, err := otherWorktrees(side.from)
				if err != nil {
					t.Fatalf("otherWorktrees(%s): %v", side.from, err)
				}
				if !slices.Equal(got, []string{side.want}) {
					t.Errorf("otherWorktrees(%s) = %v; want [%s]", side.from, got, side.want)
				}
			}
		})
	}
}

// TestRepositoryProbes walks one scratch repository through the real-git probes:
// headSHA returns the commit just made; dirty is false on a clean tree and true once an untracked file appears.
//
//testtiming:keep pins the real-git head and dirty probes' own return values and an untracked file counting as dirty; the covering verb tests observe them only through verb outcomes
func TestRepositoryProbes(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir := gitwrapNewScratchRepo(t)
	want := gitkit.CommitFile(t, dir, "a.txt", "one", "first")

	t.Run("headSHA returns HEAD", func(t *testing.T) {
		got, err := headSHA(dir)
		if err != nil {
			t.Fatalf("headSHA() error = %v; want nil", err)
		}
		if got != want {
			t.Errorf("headSHA() = %q; want %q", got, want)
		}
	})

	t.Run("dirty is false right after a commit", func(t *testing.T) {
		isDirty, err := dirty(directGit, dir)
		if err != nil {
			t.Fatalf("dirty() error = %v; want nil", err)
		}
		if isDirty {
			t.Errorf("dirty() = true right after a commit with no other changes; want false")
		}
	})

	t.Run("commitsNamedBy matches commit object names only", func(t *testing.T) {
		blob := strings.TrimSpace(gitkit.Git(t, dir, "rev-parse", "HEAD:a.txt"))
		for _, tt := range []struct {
			name   string
			prefix string
			want   []string
		}{
			{"a prefix of HEAD names HEAD alone", want[:9], []string{want}},
			{"a prefix of a blob id names no commit", blob[:9], nil},
			{"a prefix naming no object names no commit", "0000000", nil},
		} {
			got, err := commitsNamedBy(directGit, dir, tt.prefix)
			if err != nil {
				t.Fatalf("%s: commitsNamedBy(%q) error = %v; want nil", tt.name, tt.prefix, err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("%s: commitsNamedBy(%q) = %v; want %v", tt.name, tt.prefix, got, tt.want)
			}
		}
	})

	t.Run("nonMergeCommitsBetween sees a commit past the start, ignores merge-ins and refuses an absent start", func(t *testing.T) {
		repo := gitwrapNewScratchRepo(t)
		start := gitkit.CommitFile(t, repo, "a.txt", "one", "first")
		branch := strings.TrimSpace(gitkit.Git(t, repo, "branch", "--show-current"))
		gitkit.Git(t, repo, "switch", "-c", "side")
		gitkit.CommitFile(t, repo, "side.txt", "side", "side work")
		gitkit.Git(t, repo, "switch", branch)
		gitkit.Git(t, repo, "merge", "--no-ff", "-m", "merge side", "side")
		mergedHead := strings.TrimSpace(gitkit.Git(t, repo, "rev-parse", "HEAD"))
		ownHead := gitkit.CommitFile(t, repo, "b.txt", "two", "own work")

		for _, tt := range []struct {
			name    string
			base    string
			head    string
			want    bool
			wantErr bool
		}{
			{name: "a commit past the start is true", base: start, head: ownHead, want: true},
			{name: "a first-parent range of merge-ins only is false", base: start, head: mergedHead},
			{name: "an empty range is false", base: ownHead, head: ownHead},
			{name: "a start absent from the store is an error", base: strings.Repeat("0", 40), head: ownHead, wantErr: true},
		} {
			got, err := nonMergeCommitsBetween(directGit, repo, tt.base, tt.head)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Errorf("%s: nonMergeCommitsBetween() = (%v, %v); want (%v, error %v)", tt.name, got, err, tt.want, tt.wantErr)
			}
		}
	})

	t.Run("commitLog returns the first-parent non-merge commits with their trailer values", func(t *testing.T) {
		repo := gitwrapNewScratchRepo(t)
		base := gitkit.CommitFile(t, repo, "a.txt", "one", "base")
		branch := strings.TrimSpace(gitkit.Git(t, repo, "branch", "--show-current"))
		gitkit.CommitFile(t, repo, "b.txt", "two", "first work\n\nPattern-Departure: kept a legacy name\nPattern-Departure: skipped a scan")
		gitkit.CommitFile(t, repo, "c.txt", "three", "second work\n\nPattern-Departure: malformed: text; with, odd (punctuation)")
		gitkit.Git(t, repo, "switch", "-c", "side")
		gitkit.CommitFile(t, repo, "side.txt", "side", "side work\n\nPattern-Departure: from the side")
		gitkit.Git(t, repo, "switch", branch)
		gitkit.Git(t, repo, "merge", "--no-ff", "-m", "merge side", "side")
		head := strings.TrimSpace(gitkit.Git(t, repo, "rev-parse", "HEAD"))

		got, err := commitLog(repo, base, head)
		if err != nil {
			t.Fatalf("commitLog() error = %v; want nil", err)
		}
		want := []CommitLogEntry{
			{Subject: "first work", Departures: []string{"kept a legacy name", "skipped a scan"}},
			{Subject: "second work", Departures: []string{"malformed: text; with, odd (punctuation)"}},
		}
		if len(got) != len(want) {
			t.Fatalf("commitLog() = %+v; want %d commits", got, len(want))
		}
		for i := range want {
			if got[i].Subject != want[i].Subject || !slices.Equal(got[i].Departures, want[i].Departures) {
				t.Errorf("commitLog()[%d] = %+v; want subject %q and departures %v", i, got[i], want[i].Subject, want[i].Departures)
			}
		}

		if _, err := commitLog(repo, strings.TrimSpace(gitkit.Git(t, repo, "rev-parse", "side")), head); err == nil {
			t.Error("commitLog() with a base off the first-parent line error = nil; want an error")
		}
	})

	t.Run("commitsFromBatchCheck keeps the commit lines", func(t *testing.T) {
		for _, tt := range []struct {
			name    string
			output  string
			want    []string
			wantErr string
		}{
			{name: "commit, blob and tree lines return the commit alone", output: "aaaa commit 230\nbbbb blob 12\ncccc tree 33\n", want: []string{"aaaa"}},
			{name: "a missing line names the object", output: "aaaa commit 230\nbbbb missing\n", wantErr: "bbbb"},
			{name: "a malformed line is an error", output: "aaaa commit\n", wantErr: "malformed"},
			{name: "empty output returns nothing", output: ""},
		} {
			got, err := commitsFromBatchCheck(tt.output)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("%s: error = %v; want one containing %q", tt.name, err, tt.wantErr)
				}
				continue
			}
			if err != nil {
				t.Fatalf("%s: error = %v; want nil", tt.name, err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("%s: got %v; want %v", tt.name, got, tt.want)
			}
		}
	})

	// Runs last: the untracked file it writes leaves the tree dirty.
	t.Run("dirty is true with an untracked file", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(dir, "untracked.txt"), []byte("x"), 0o644); err != nil {
			t.Fatalf("write untracked file: %v", err)
		}
		isDirty, err := dirty(directGit, dir)
		if err != nil {
			t.Fatalf("dirty() error = %v; want nil", err)
		}
		if !isDirty {
			t.Errorf("dirty() = false with an untracked file present; want true")
		}
	})
}

// gitwrapObjectNamedLike returns the first candidate body whose object id starts with prefix.
// It hashes objects of kind with bodies from bodyFor(0), bodyFor(1), … in turn.
// A test uses it to plant a blob and a tree sharing the commit's abbreviated name.
func gitwrapObjectNamedLike(t *testing.T, kind, prefix string, bodyFor func(attempt int) []byte) []byte {
	t.Helper()
	for attempt := 0; attempt < 5_000_000; attempt++ {
		body := bodyFor(attempt)
		sum := sha1.Sum(append([]byte(fmt.Sprintf("%s %d\x00", kind, len(body))), body...))
		if strings.HasPrefix(hex.EncodeToString(sum[:]), prefix) {
			return body
		}
	}
	t.Fatalf("no %s body hashes to prefix %s", kind, prefix)
	return nil
}

// gitwrapParentBranch is the parent branch that the reconcile tests merge from.
const gitwrapParentBranch = "parent"

// gitwrapParent returns the parent branch of a reconcile run and never fails.
func gitwrapParent() (string, error) { return gitwrapParentBranch, nil }

// gitwrapMergeSide checks out side, branching it off the current branch when it does not exist yet.
// It commits one new file on side, returns to the original branch, and merges side in.
// The merge uses --no-ff, so a merge commit lands even without divergence.
// It returns the merge commit SHA and the side branch's own tip SHA.
func gitwrapMergeSide(t *testing.T, dir, side string) (mergeSHA, sideTip string) {
	t.Helper()
	base := strings.TrimSpace(gitkit.Git(t, dir, "rev-parse", "--abbrev-ref", "HEAD"))
	baseHead := strings.TrimSpace(gitkit.Git(t, dir, "rev-parse", "HEAD"))
	if _, _, exitCode, err := gitexec.RunGit([]string{"rev-parse", "--verify", "--quiet", "refs/heads/" + side}, dir); err == nil && exitCode == 0 {
		gitkit.Git(t, dir, "checkout", side)
	} else {
		gitkit.Git(t, dir, "checkout", "-b", side)
	}
	sideTip = gitkit.CommitFile(t, dir, side+"-"+baseHead[:12]+".txt", side, side+" commit")
	gitkit.Git(t, dir, "checkout", base)
	gitkit.Git(t, dir, "merge", "--no-ff", "-m", "merge "+side, side)
	return strings.TrimSpace(gitkit.Git(t, dir, "rev-parse", "HEAD")), sideTip
}

func TestReconcileReportHead_EqualIsFastPath(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	dir := gitwrapNewScratchRepo(t)
	head := gitkit.CommitFile(t, dir, "a.txt", "one", "first")

	warning, err := reconcileReportHead(realGit{}, dir, head, "batch report x", gitwrapParent, 1)
	if err != nil || warning != "" {
		t.Fatalf("reconcileReportHead() = (%q, %v); want (\"\", nil)", warning, err)
	}
}

func TestReconcileReportHead_MergesOnTopAccepted(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	dir := gitwrapNewScratchRepo(t)
	report := gitkit.CommitFile(t, dir, "a.txt", "one", "first")
	merge1, _ := gitwrapMergeSide(t, dir, gitwrapParentBranch)

	warning, err := reconcileReportHead(realGit{}, dir, report, "batch report x", gitwrapParent, 1)
	if err != nil {
		t.Fatalf("one merge: error = %v; want nil", err)
	}
	for _, want := range []string{"batch report x", report, merge1} {
		if !strings.Contains(warning, want) {
			t.Errorf("one merge: warning %q missing %q", warning, want)
		}
	}

	merge2, _ := gitwrapMergeSide(t, dir, gitwrapParentBranch)
	warning, err = reconcileReportHead(realGit{}, dir, report, "batch report x", gitwrapParent, 1)
	if err != nil {
		t.Fatalf("two merges: error = %v; want nil", err)
	}
	i2, i1 := strings.Index(warning, merge2), strings.Index(warning, merge1)
	if i2 < 0 || i1 < 0 || i2 > i1 {
		t.Errorf("two merges: warning %q must name %s then %s", warning, merge2, merge1)
	}
}

func TestReconcileReportHead_ReportHeadIsMergeCommit(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	dir := gitwrapNewScratchRepo(t)
	gitkit.CommitFile(t, dir, "a.txt", "one", "first")
	report, _ := gitwrapMergeSide(t, dir, gitwrapParentBranch)
	merge2, _ := gitwrapMergeSide(t, dir, gitwrapParentBranch)

	warning, err := reconcileReportHead(realGit{}, dir, report, "batch report x", gitwrapParent, 1)
	if err != nil {
		t.Fatalf("error = %v; want nil", err)
	}
	if !strings.Contains(warning, "("+merge2+")") {
		t.Errorf("warning %q; want the walked merges to be exactly (%s), without the report head", warning, merge2)
	}
}

func TestReconcileReportHead_Refusals(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("fast-forward onto side commits", func(t *testing.T) {
		t.Parallel()
		dir := gitwrapNewScratchRepo(t)
		report := gitkit.CommitFile(t, dir, "a.txt", "one", "first")
		base := strings.TrimSpace(gitkit.Git(t, dir, "rev-parse", "--abbrev-ref", "HEAD"))
		gitkit.Git(t, dir, "checkout", "-b", "side")
		gitkit.CommitFile(t, dir, "s.txt", "s", "side commit")
		gitkit.Git(t, dir, "checkout", base)
		gitkit.Git(t, dir, "merge", "--ff-only", "side")

		if _, err := reconcileReportHead(realGit{}, dir, report, "batch report x", gitwrapParent, 1); err == nil {
			t.Fatal("error = nil; want refusal")
		}
	})

	t.Run("non-merge commit after report head", func(t *testing.T) {
		t.Parallel()
		dir := gitwrapNewScratchRepo(t)
		report := gitkit.CommitFile(t, dir, "a.txt", "one", "first")
		head := gitkit.CommitFile(t, dir, "b.txt", "two", "second")

		_, err := reconcileReportHead(realGit{}, dir, report, "batch report x", gitwrapParent, 1)
		if err == nil {
			t.Fatal("error = nil; want refusal")
		}
		for _, want := range []string{"does not match the worktree's actual HEAD", report, head, "merge"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q missing %q", err, want)
			}
		}
	})

	t.Run("non-merge commit between merges", func(t *testing.T) {
		t.Parallel()
		dir := gitwrapNewScratchRepo(t)
		report := gitkit.CommitFile(t, dir, "a.txt", "one", "first")
		gitwrapMergeSide(t, dir, gitwrapParentBranch)
		gitkit.CommitFile(t, dir, "b.txt", "two", "second")
		head, _ := gitwrapMergeSide(t, dir, gitwrapParentBranch)

		_, err := reconcileReportHead(realGit{}, dir, report, "batch report x", gitwrapParent, 1)
		if err == nil {
			t.Fatal("error = nil; want refusal")
		}
		for _, want := range []string{"does not match the worktree's actual HEAD", report, head, "only merge commits"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q missing %q", err, want)
			}
		}
	})

	t.Run("report head only on merged-in side branch", func(t *testing.T) {
		t.Parallel()
		dir := gitwrapNewScratchRepo(t)
		gitkit.CommitFile(t, dir, "a.txt", "one", "first")
		_, sideTip := gitwrapMergeSide(t, dir, gitwrapParentBranch)

		if _, err := reconcileReportHead(realGit{}, dir, sideTip, "batch report x", gitwrapParent, 1); err == nil {
			t.Fatal("error = nil; want refusal")
		}
	})

	t.Run("all-zero report head", func(t *testing.T) {
		t.Parallel()
		dir := gitwrapNewScratchRepo(t)
		gitkit.CommitFile(t, dir, "a.txt", "one", "first")
		gitwrapMergeSide(t, dir, gitwrapParentBranch)

		zero := strings.Repeat("0", 40)
		if _, err := reconcileReportHead(realGit{}, dir, zero, "batch report x", gitwrapParent, 1); err == nil {
			t.Fatal("error = nil; want refusal")
		}
	})
}

// gitwrapParentCommit commits name=content on the parent branch, which it creates off the current branch when absent.
// It checks the current branch back out and returns its name.
func gitwrapParentCommit(t *testing.T, dir, name, content string) (base string) {
	t.Helper()
	base = strings.TrimSpace(gitkit.Git(t, dir, "rev-parse", "--abbrev-ref", "HEAD"))
	if _, _, exitCode, err := gitexec.RunGit([]string{"rev-parse", "--verify", "--quiet", "refs/heads/" + gitwrapParentBranch}, dir); err == nil && exitCode == 0 {
		gitkit.Git(t, dir, "checkout", gitwrapParentBranch)
	} else {
		gitkit.Git(t, dir, "checkout", "-b", gitwrapParentBranch)
	}
	gitkit.CommitFile(t, dir, name, content, "parent: "+name)
	gitkit.Git(t, dir, "checkout", base)
	return base
}

// TestReconcileReportHead_UncleanParentMergesRefused proves only a clean parent-branch merge is walked over.
// Every other merge with two or more parents is refused with the parent-merge refusal and its way forward.
func TestReconcileReportHead_UncleanParentMergesRefused(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	cases := []struct {
		name   string
		parent ParentBranchFunc
		// move builds the moved HEAD on top of the report head in dir.
		move       func(t *testing.T, dir string)
		wantReason string
	}{
		{
			name:   "evil merge carrying an extra edit",
			parent: gitwrapParent,
			move: func(t *testing.T, dir string) {
				gitwrapParentCommit(t, dir, "p.txt", "p")
				gitkit.Git(t, dir, "merge", "--no-ff", "--no-commit", gitwrapParentBranch)
				if err := os.WriteFile(filepath.Join(dir, "smuggled.txt"), []byte("unaudited"), 0o644); err != nil {
					t.Fatalf("write smuggled file: %v", err)
				}
				gitkit.Git(t, dir, "add", "smuggled.txt")
				gitkit.Git(t, dir, "commit", "--no-edit")
			},
			wantReason: "carries changes beyond a clean merge",
		},
		{
			name:   "merge of a non-parent branch",
			parent: gitwrapParent,
			move: func(t *testing.T, dir string) {
				gitwrapParentCommit(t, dir, "p.txt", "p")
				gitwrapMergeSide(t, dir, "other")
			},
			wantReason: "not on the run's parent branch",
		},
		{
			name:   "hand-made two-parent commit with an arbitrary tree",
			parent: gitwrapParent,
			move: func(t *testing.T, dir string) {
				gitwrapParentCommit(t, dir, "p.txt", "p")
				gitkit.CommitFile(t, dir, "scratch.txt", "arbitrary", "scratch")
				tree := strings.TrimSpace(gitkit.Git(t, dir, "rev-parse", "HEAD^{tree}"))
				gitkit.Git(t, dir, "reset", "--hard", "HEAD~1")
				forged := strings.TrimSpace(gitkit.Git(t, dir, "commit-tree", tree, "-p", "HEAD", "-p", gitwrapParentBranch, "-m", "forged merge"))
				gitkit.Git(t, dir, "reset", "--hard", forged)
			},
			wantReason: "carries changes beyond a clean merge",
		},
		{
			name:   "hand-resolved conflicting parent merge",
			parent: gitwrapParent,
			move: func(t *testing.T, dir string) {
				gitwrapParentCommit(t, dir, "a.txt", "parent side")
				gitkit.CommitFile(t, dir, "a.txt", "our side", "our side")
				if _, _, exitCode, err := gitexec.RunGit([]string{"merge", "--no-ff", gitwrapParentBranch}, dir); err != nil || exitCode == 0 {
					t.Fatalf("expected a conflicting merge; exit %d err %v", exitCode, err)
				}
				if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("resolved"), 0o644); err != nil {
					t.Fatalf("resolve conflict: %v", err)
				}
				gitkit.Git(t, dir, "add", "a.txt")
				gitkit.Git(t, dir, "commit", "--no-edit")
			},
			wantReason: "do not merge cleanly",
		},
		{
			name:   "octopus merge",
			parent: gitwrapParent,
			move: func(t *testing.T, dir string) {
				// Two independent lines, both merged into the parent branch, so each octopus head is reachable from its tip.
				base := strings.TrimSpace(gitkit.Git(t, dir, "rev-parse", "--abbrev-ref", "HEAD"))
				for _, line := range []string{"line-a", "line-b"} {
					gitkit.Git(t, dir, "checkout", "-b", line, base)
					gitkit.CommitFile(t, dir, line+".txt", line, line+" commit")
				}
				gitkit.Git(t, dir, "checkout", "-b", gitwrapParentBranch, "line-a")
				gitkit.Git(t, dir, "merge", "--no-ff", "-m", "parent takes line-b", "line-b")
				gitkit.Git(t, dir, "checkout", base)
				gitkit.Git(t, dir, "merge", "--no-ff", "-m", "octopus", "line-a", "line-b")
			},
			wantReason: "has 3 parents",
		},
		{
			name:   "no known parent branch",
			parent: nil,
			move: func(t *testing.T, dir string) {
				gitwrapMergeSide(t, dir, gitwrapParentBranch)
			},
			wantReason: "no known parent branch",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := gitwrapNewScratchRepo(t)
			report := gitkit.CommitFile(t, dir, "a.txt", "one", "first")
			tc.move(t, dir)
			head := strings.TrimSpace(gitkit.Git(t, dir, "rev-parse", "HEAD"))
			if head == report {
				t.Fatal("move left HEAD at the report head")
			}

			_, err := reconcileReportHead(realGit{}, dir, report, "batch report x", tc.parent, 1)
			if err == nil {
				t.Fatal("error = nil; want refusal")
			}
			for _, want := range []string{"does not match the worktree's actual HEAD", report, head, "merge commit " + head + " does not qualify", tc.wantReason, "way forward: 1) lym webster reset --to report-head --batch 01"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q missing %q", err, want)
				}
			}
		})
	}
}

// TestReconcileReportHead_ParentOnlyOnOrigin proves a merge of the origin remote-tracking tip is accepted.
// The parent branch exists only on origin in this case, with no local parent branch.
func TestReconcileReportHead_ParentOnlyOnOrigin(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	dir := gitwrapNewScratchRepo(t)
	report := gitkit.CommitFile(t, dir, "a.txt", "one", "first")
	merge, sideTip := gitwrapMergeSide(t, dir, gitwrapParentBranch)
	gitkit.Git(t, dir, "update-ref", "refs/remotes/origin/"+gitwrapParentBranch, sideTip)
	gitkit.Git(t, dir, "branch", "-D", gitwrapParentBranch)

	warning, err := reconcileReportHead(realGit{}, dir, report, "batch report x", gitwrapParent, 1)
	if err != nil {
		t.Fatalf("error = %v; want nil", err)
	}
	if !strings.Contains(warning, "("+merge+")") {
		t.Errorf("warning %q; want the walked merge (%s)", warning, merge)
	}
}

// gitwrapConflictingMerge makes a conflict on c.txt between the current branch and a side branch.
// It leaves the merge in progress in dir.
func gitwrapConflictingMerge(t *testing.T, dir string) {
	t.Helper()
	base := strings.TrimSpace(gitkit.Git(t, dir, "rev-parse", "--abbrev-ref", "HEAD"))
	gitkit.CommitFile(t, dir, "c.txt", "base", "add c")
	gitkit.Git(t, dir, "checkout", "-b", "conflict-side")
	gitkit.CommitFile(t, dir, "c.txt", "side", "side c")
	gitkit.Git(t, dir, "checkout", base)
	gitkit.CommitFile(t, dir, "c.txt", "main", "main c")
	if _, _, exitCode, err := gitexec.RunGit([]string{"merge", "conflict-side"}, dir); err != nil || exitCode == 0 {
		t.Fatalf("expected a conflicting merge; exit %d err %v", exitCode, err)
	}
}

func TestRefuseMidMerge(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	dir := gitwrapNewScratchRepo(t)
	gitkit.CommitFile(t, dir, "a.txt", "one", "first")

	if err := refuseMidMerge(realGit{}, dir); err != nil {
		t.Fatalf("clean repo: error = %v; want nil", err)
	}

	gitwrapConflictingMerge(t, dir)
	err := refuseMidMerge(realGit{}, dir)
	if err == nil {
		t.Fatal("mid-merge: error = nil; want refusal")
	}
	for _, want := range []string{"lym fabric merge --continue", "lym fabric merge --abort", "git merge --continue", "git merge --abort", "a session lym refuses the verb from reports status: FAILED and the orch runs it"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}

	gitkit.Git(t, dir, "merge", "--abort")
	if err := refuseMidMerge(realGit{}, dir); err != nil {
		t.Fatalf("after abort: error = %v; want nil", err)
	}
}

func TestRefuseMidMerge_LinkedWorktree(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	dir := gitwrapNewScratchRepo(t)
	gitkit.CommitFile(t, dir, "a.txt", "one", "first")
	linked := filepath.Join(t.TempDir(), "linked")
	gitkit.Git(t, dir, "worktree", "add", "-b", "linked-branch", linked)
	gitkit.Git(t, linked, "config", "user.name", "Test User")
	gitkit.Git(t, linked, "config", "user.email", "test@example.com")

	gitwrapConflictingMerge(t, linked)
	err := refuseMidMerge(realGit{}, linked)
	if err == nil || !strings.Contains(err.Error(), "merge in progress") {
		t.Fatalf("linked worktree: error = %v; want merge-in-progress refusal", err)
	}
}

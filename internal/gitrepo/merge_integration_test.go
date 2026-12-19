// merge_integration_test.go covers the merge primitives in merge.go against real git repositories.
// It reuses the fixture helpers newRepo, writeFile, commitAll and runGit from gitrepo_test.go.
// The remote-tracking-ref ResolveSHA case also uses newBareRemote and cloneFromBare from push_test.go.

package gitrepo_test

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// nonASCIIName is a filename outside core.quotepath's default ASCII set.
const nonASCIIName = "ä-nöte.txt"

func commitOnNewBranch(t *testing.T, dir, branch, file, content string) {
	t.Helper()

	gitkit.MustRun(t, dir, "git", "checkout", "-b", branch)
	writeFile(t, dir, file, content)
	commitAll(t, dir, branch+" edit")
	gitkit.MustRun(t, dir, "git", "checkout", "main")
}

// commitOnMain commits content to file on the checked-out branch, so the caller must have main checked out.
func commitOnMain(t *testing.T, dir, file, content string) {
	t.Helper()

	writeFile(t, dir, file, content)
	commitAll(t, dir, "main edit of "+file)
}

// stagedChanges reports whether the index differs from HEAD.
func stagedChanges(t *testing.T, dir string) bool {
	t.Helper()

	_, _, code, _ := runGit(t, dir, "diff", "--cached", "--quiet")
	return code == 1
}

// TestMergePrimitives drives the merge primitives through one repository:
// MergeStart, MergeConclude, MergeFFOnly, ConflictedFiles, MergeHeadPresent and MergeHeads.
// The repository carries a base commit with base.txt, shared.txt and a non-ASCII file.
// Every step starts by returning main to that base commit, clearing any merge state and untracked files.
// Steps run serially in one order,
// and each forks branches with names of its own, so none depends on what an earlier step leaves behind.
// The top-level test calls t.Parallel; no step does, because the steps share the repository.
func TestMergePrimitives(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir, repo := newRepo(t)
	writeFile(t, dir, "base.txt", "base\n")
	writeFile(t, dir, "shared.txt", "base\n")
	writeFile(t, dir, nonASCIIName, "base\n")
	commitAll(t, dir, "base")
	baseSHA := requireCurrentSHA(t, repo)

	// toBase returns main to the base commit with a clean tree and the default merge.ff.
	toBase := func(t *testing.T) {
		t.Helper()

		gitkit.MustRun(t, dir, "git", "checkout", "-f", "main")
		gitkit.MustRun(t, dir, "git", "reset", "--hard", baseSHA)
		gitkit.MustRun(t, dir, "git", "clean", "-fdq")
		gitkit.MustRun(t, dir, "git", "config", "merge.ff", "true")
	}

	branchCount := 0
	newBranchName := func() string {
		branchCount++
		return fmt.Sprintf("feature-%d", branchCount)
	}

	// conflict forks a branch and main that both edit file, leaving main checked out.
	conflict := func(t *testing.T, file string) string {
		t.Helper()

		branch := newBranchName()
		commitOnNewBranch(t, dir, branch, file, "feature\n")
		commitOnMain(t, dir, file, "main\n")
		return branch
	}

	steps := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"MergeStart rejects a leading-dash ref before any git spawn", func(t *testing.T) {
			_, err := repo.MergeStart("--squash", false)
			if !errors.Is(err, gitrepo.ErrInvalidSHA) {
				t.Fatalf("MergeStart(--squash, false) error = %v; want errors.Is(err, ErrInvalidSHA)", err)
			}
		}},
		{"MergeBase of two diverged branches is their fork commit", func(t *testing.T) {
			toBase(t)
			branch := conflict(t, "shared.txt")

			got, err := repo.MergeBase(resolveForTest(t, repo, branch), requireCurrentSHA(t, repo))
			if err != nil {
				t.Fatalf("MergeBase(%s, main) error = %v; want nil", branch, err)
			}
			if got != baseSHA {
				t.Errorf("MergeBase(%s, main) = %s; want the fork commit %s", branch, got, baseSHA)
			}
		}},
		{"ConflictedFiles and MergeHeads return an empty non-nil slice on a clean tree", func(t *testing.T) {
			toBase(t)

			conflicted, err := repo.ConflictedFiles()
			if err != nil {
				t.Fatalf("ConflictedFiles() error = %v; want nil", err)
			}
			if conflicted == nil || len(conflicted) != 0 {
				t.Errorf("ConflictedFiles() = %#v; want an empty, non-nil slice", conflicted)
			}

			heads, err := repo.MergeHeads()
			if err != nil {
				t.Fatalf("MergeHeads() on a clean checkout error = %v; want nil", err)
			}
			if heads == nil || len(heads) != 0 {
				t.Errorf("MergeHeads() on a clean checkout = %v (nil: %t); want an empty, non-nil slice", heads, heads == nil)
			}
		}},
		// Two branches edit the same line.
		// The conflicted outcome carries a nil error, since a conflict is a result, not an error.
		// It leaves unmerged index entries and a live MERGE_HEAD, and ConflictedFiles names the path.
		// ResetHard to the pre-merge SHA is the abort mechanism: it must clear both MergeHeadPresent and ConflictedFiles.
		{"a conflicted merge reports its conflict and is aborted by ResetHard", func(t *testing.T) {
			toBase(t)
			branch := conflict(t, "shared.txt")
			preMergeSHA := requireCurrentSHA(t, repo)

			outcome, err := repo.MergeStart(branch, false)
			if err != nil {
				t.Fatalf("MergeStart(%s, false) error = %v; want nil (conflict is a result, not an error)", branch, err)
			}
			if outcome != gitrepo.MergeConflicted {
				t.Fatalf("MergeStart(%s, false) outcome = %v; want MergeConflicted", branch, outcome)
			}

			got, err := repo.ConflictedFiles()
			if err != nil {
				t.Fatalf("ConflictedFiles() error = %v; want nil", err)
			}
			if len(got) != 1 || got[0] != "shared.txt" {
				t.Errorf("ConflictedFiles() = %v; want [shared.txt]", got)
			}

			stdout, _, code, err := runGit(t, dir, "ls-files", "--unmerged")
			if err != nil || code != 0 {
				t.Fatalf("git ls-files --unmerged = (code %d, %v)", code, err)
			}
			if strings.TrimSpace(stdout) == "" {
				t.Error("git ls-files --unmerged = \"\"; want unmerged entries present")
			}

			present, err := repo.MergeHeadPresent()
			if err != nil {
				t.Fatalf("MergeHeadPresent() error = %v; want nil", err)
			}
			if !present {
				t.Error("MergeHeadPresent() during a conflicted non-squash merge = false; want true")
			}

			if err := repo.ResetHard(preMergeSHA); err != nil {
				t.Fatalf("ResetHard(%q) error = %v; want nil", preMergeSHA, err)
			}
			present, err = repo.MergeHeadPresent()
			if err != nil {
				t.Fatalf("MergeHeadPresent() error = %v; want nil", err)
			}
			if present {
				t.Error("MergeHeadPresent() after ResetHard() = true; want false")
			}
			conflicted, err := repo.ConflictedFiles()
			if err != nil {
				t.Fatalf("ConflictedFiles() error = %v; want nil", err)
			}
			if len(conflicted) != 0 {
				t.Errorf("ConflictedFiles() after ResetHard() = %v; want empty", conflicted)
			}
		}},
		// ConflictedFiles returns the raw path bytes for a conflicted filename outside core.quotepath's default ASCII set.
		// It never returns git's C-quoted form (`"\303\244.txt"`, quotes included), which `--name-only` emits without `-z`.
		// The quoted form is not a real worktree path.
		{"ConflictedFiles returns a non-ASCII path raw, never quoted", func(t *testing.T) {
			toBase(t)
			branch := conflict(t, nonASCIIName)

			outcome, err := repo.MergeStart(branch, false)
			if err != nil || outcome != gitrepo.MergeConflicted {
				t.Fatalf("MergeStart(%s, false) = (%v, %v); want (MergeConflicted, nil)", branch, outcome, err)
			}

			got, err := repo.ConflictedFiles()
			if err != nil {
				t.Fatalf("ConflictedFiles() error = %v; want nil", err)
			}
			if len(got) != 1 || got[0] != nonASCIIName {
				t.Errorf("ConflictedFiles() = %q; want [%q] — the raw bytes, not git's C-quoted rendering", got, nonASCIIName)
			}
			if want := gitPaths(t, dir, "diff", "--name-only", "--diff-filter=U", "-z"); !slices.Equal(got, want) {
				t.Errorf("ConflictedFiles() = %q; want git's own %q", got, want)
			}
		}},
		// A path one side deleted and the other edited has only two of the three stages, and still counts as unmerged.
		// The path is listed once, though the index holds an entry for each stage.
		{"ConflictedFiles lists a modify/delete conflict once and Files falls back to git for it", func(t *testing.T) {
			toBase(t)
			branch := newBranchName()
			gitkit.MustRun(t, dir, "git", "checkout", "-b", branch)
			gitkit.MustRun(t, dir, "git", "rm", "-q", "shared.txt")
			commitAll(t, dir, "delete shared.txt")
			gitkit.MustRun(t, dir, "git", "checkout", "main")
			commitOnMain(t, dir, "shared.txt", "main\n")

			outcome, err := repo.MergeStart(branch, false)
			if err != nil || outcome != gitrepo.MergeConflicted {
				t.Fatalf("MergeStart(%s, false) = (%v, %v); want (MergeConflicted, nil)", branch, outcome, err)
			}

			got, err := repo.ConflictedFiles()
			if err != nil {
				t.Fatalf("ConflictedFiles() error = %v; want nil", err)
			}
			if want := []string{"shared.txt"}; !slices.Equal(got, want) {
				t.Errorf("ConflictedFiles() = %q; want %q", got, want)
			}
			if want := gitPaths(t, dir, "diff", "--name-only", "--diff-filter=U", "-z"); !slices.Equal(got, want) {
				t.Errorf("ConflictedFiles() = %q; want git's own %q", got, want)
			}

			files, err := repo.Files(gitrepo.FileQuery{Tracked: true})
			if err != nil {
				t.Fatalf("Files(tracked) error = %v; want nil", err)
			}
			if want := gitPaths(t, dir, "ls-files", "-z"); !slices.Equal(files, want) {
				t.Errorf("Files(tracked) mid-conflict = %q; want git's own %q", files, want)
			}
		}},
		// Files reads the index in process for plain pathspecs and hands anything else to git.
		// A directory pathspec matches the directory's files and not a sibling sharing its name as a prefix.
		{"Files answers as git does for plain and glob pathspecs", func(t *testing.T) {
			toBase(t)
			writeFile(t, dir, ".scratch/inner.txt", "x\n")
			writeFile(t, dir, ".scratchpad/other.txt", "x\n")
			gitkit.MustRun(t, dir, "git", "add", ".scratch", ".scratchpad")

			tests := []struct {
				name     string
				pathspec []string
				want     []string
			}{
				{"NoPathspec", nil, []string{".scratch/inner.txt", ".scratchpad/other.txt", "base.txt", "shared.txt", nonASCIIName}},
				{"DirectoryNotItsPrefixSibling", []string{".scratch"}, []string{".scratch/inner.txt"}},
				{"DirectoryWithTrailingSlash", []string{".scratchpad/"}, []string{".scratchpad/other.txt"}},
				{"FileAndDirectory", []string{"base.txt", ".scratch"}, []string{".scratch/inner.txt", "base.txt"}},
				{"NonASCIIFile", []string{nonASCIIName}, []string{nonASCIIName}},
				{"GlobFallsBackToGit", []string{".scratch*"}, []string{".scratch/inner.txt", ".scratchpad/other.txt"}},
			}
			for _, tt := range tests {
				got, err := repo.Files(gitrepo.FileQuery{Tracked: true, Pathspec: tt.pathspec})
				if err != nil {
					t.Fatalf("Files(%q) error = %v; want nil", tt.pathspec, err)
				}
				if !slices.Equal(got, tt.want) {
					t.Errorf("%s: Files(%q) = %q; want %q", tt.name, tt.pathspec, got, tt.want)
				}
				wantGit := gitPaths(t, dir, append([]string{"ls-files", "-z", "--"}, tt.pathspec...)...)
				if !slices.Equal(got, wantGit) {
					t.Errorf("%s: Files(%q) = %q; want git's own %q", tt.name, tt.pathspec, got, wantGit)
				}
			}
		}},
		// A non-conflicting, non-fast-forward merge stages the change and leaves HEAD unmoved and the merge uncommitted;
		// MergeConclude with a non-empty message commits with exactly that message.
		// MergeHeadPresent is false afterwards.
		{"a clean merge stages uncommitted and MergeConclude commits the explicit message", func(t *testing.T) {
			toBase(t)
			branch := newBranchName()
			commitOnNewBranch(t, dir, branch, "feat.txt", "feature\n")
			commitOnMain(t, dir, "base.txt", "base\nmain edit\n")
			headBefore := requireCurrentSHA(t, repo)

			if outcome, err := repo.MergeStart(branch, false); err != nil || outcome != gitrepo.MergeStaged {
				t.Fatalf("MergeStart(%s, false) = (%v, %v); want (MergeStaged, nil)", branch, outcome, err)
			}
			if !stagedChanges(t, dir) {
				t.Error("git diff --cached --quiet exit != 1; want something staged")
			}
			if headAfter := requireCurrentSHA(t, repo); headAfter != headBefore {
				t.Errorf("CurrentSHA() after MergeStart(clean-staged) = %q; want unchanged %q", headAfter, headBefore)
			}

			const msg = "explicit merge message"
			if err := repo.MergeConclude(msg); err != nil {
				t.Fatalf("MergeConclude(%q) error = %v; want nil", msg, err)
			}
			got, _, code, err := runGit(t, dir, "log", "-1", "--format=%s")
			if err != nil || code != 0 {
				t.Fatalf("git log -1 --format=%%s = (code %d, %v)", code, err)
			}
			if strings.TrimSpace(got) != msg {
				t.Errorf("commit message after MergeConclude(%q) = %q; want %q", msg, strings.TrimSpace(got), msg)
			}
			present, err := repo.MergeHeadPresent()
			if err != nil {
				t.Fatalf("MergeHeadPresent() error = %v; want nil", err)
			}
			if present {
				t.Error("MergeHeadPresent() after MergeConclude() = true; want false")
			}
		}},
		// MergeConclude with an empty message takes git's own prepared MERGE_MSG rather than opening an editor.
		{"MergeConclude with an empty message uses the prepared message", func(t *testing.T) {
			toBase(t)
			branch := newBranchName()
			commitOnNewBranch(t, dir, branch, "feat.txt", "feature\n")
			commitOnMain(t, dir, "base.txt", "base\nmain edit\n")

			if outcome, err := repo.MergeStart(branch, false); err != nil || outcome != gitrepo.MergeStaged {
				t.Fatalf("MergeStart(%s, false) = (%v, %v); want (MergeStaged, nil)", branch, outcome, err)
			}
			if err := repo.MergeConclude(""); err != nil {
				t.Fatalf("MergeConclude(\"\") error = %v; want nil", err)
			}

			got, _, code, err := runGit(t, dir, "log", "-1", "--format=%s")
			if err != nil || code != 0 {
				t.Fatalf("git log -1 --format=%%s = (code %d, %v)", code, err)
			}
			if !strings.Contains(strings.TrimSpace(got), "Merge branch '"+branch+"'") {
				t.Errorf("commit message after MergeConclude(\"\") = %q; want git's prepared MERGE_MSG (mentioning the merged branch)", strings.TrimSpace(got))
			}
		}},
		{"MergeStart outcomes", func(t *testing.T) {
			// An operator's own `merge.ff` setting must not change what MergeStart does.
			// With `merge.ff = only`, a plain `git merge --no-commit <ref>` aborts every non-fast-forward merge.
			// Git reports it as `fatal: Not possible to fast-forward`, so MergeStart passes `--ff` to override the setting.
			// With `merge.ff = false`, a plain `git merge --no-commit <ref>` would stage a fast-forward instead of moving HEAD,
			// so the outcome would be MergeStaged rather than MergeFastForwarded.
			tests := []struct {
				name          string
				squash        bool
				featureEdits  bool
				mainEdits     bool
				mergeFF       string
				wantOutcome   gitrepo.MergeOutcome
				wantHeadMoved bool
				wantStaged    bool
				wantMergeHead bool
			}{
				{name: "a clean merge stages without moving HEAD", featureEdits: true, mainEdits: true, wantOutcome: gitrepo.MergeStaged, wantStaged: true, wantMergeHead: true},
				// Under `--no-commit`, a fast-forward-eligible merge still moves HEAD, stages nothing and leaves no MERGE_HEAD.
				{name: "a fast-forward moves HEAD and stages nothing", featureEdits: true, wantOutcome: gitrepo.MergeFastForwarded, wantHeadMoved: true},
				{name: "an ancestor source is already up to date", wantOutcome: gitrepo.MergeAlreadyUpToDate},
				{name: "a squash of a diverging branch stages without MERGE_HEAD", squash: true, featureEdits: true, mainEdits: true, wantOutcome: gitrepo.MergeStaged, wantStaged: true},
				// Squash never fast-forwards, regardless of ff eligibility.
				{name: "a squash of a fast-forwardable branch stages without moving HEAD", squash: true, featureEdits: true, wantOutcome: gitrepo.MergeStaged, wantStaged: true},
				{name: "merge.ff=only does not break a real merge", featureEdits: true, mainEdits: true, mergeFF: "only", wantOutcome: gitrepo.MergeStaged, wantStaged: true, wantMergeHead: true},
				{name: "merge.ff=false does not suppress a fast-forward", featureEdits: true, mergeFF: "false", wantOutcome: gitrepo.MergeFastForwarded, wantHeadMoved: true},
			}
			for _, tt := range tests {
				if !t.Run(tt.name, func(t *testing.T) {
					toBase(t)
					branch := newBranchName()
					if tt.featureEdits {
						commitOnNewBranch(t, dir, branch, "feature.txt", "feature\n")
					} else {
						gitkit.MustRun(t, dir, "git", "branch", branch)
					}
					if tt.mainEdits {
						commitOnMain(t, dir, "main.txt", "main\n")
					}
					if tt.mergeFF != "" {
						gitkit.MustRun(t, dir, "git", "config", "merge.ff", tt.mergeFF)
					}
					headBefore := requireCurrentSHA(t, repo)
					featureSHA := resolveForTest(t, repo, branch)

					outcome, err := repo.MergeStart(branch, tt.squash)
					if err != nil {
						t.Fatalf("MergeStart(%s, %t) with merge.ff=%q error = %v; want nil — fabric pins --ff so the operator's config cannot reach it", branch, tt.squash, tt.mergeFF, err)
					}
					if outcome != tt.wantOutcome {
						t.Fatalf("MergeStart(%s, %t) with merge.ff=%q outcome = %v; want %v", branch, tt.squash, tt.mergeFF, outcome, tt.wantOutcome)
					}

					headAfter := requireCurrentSHA(t, repo)
					if tt.wantHeadMoved {
						if headAfter != featureSHA {
							t.Errorf("CurrentSHA() after fast-forward = %q; want %q (feature's tip)", headAfter, featureSHA)
						}
					} else if headAfter != headBefore {
						t.Errorf("CurrentSHA() after the merge = %q; want unchanged %q", headAfter, headBefore)
					}
					if got := stagedChanges(t, dir); got != tt.wantStaged {
						t.Errorf("staged changes = %t; want %t", got, tt.wantStaged)
					}
					if got := mergeHeadPresent(t, dir); got != tt.wantMergeHead {
						t.Errorf("MERGE_HEAD present = %t; want %t (a squash never sets MERGE_HEAD)", got, tt.wantMergeHead)
					}
				}) {
					return
				}
			}
		}},
		// A real, non-fast-forward merge whose result tree equals HEAD's own tree must classify as MergeStaged.
		// The fixture is the everyday shape a cherry-pick, backport, or duplicated hand-edit produces:
		// the source branch and the current branch each reach the same content independently,
		// so the source is not an ancestor of HEAD, yet merging it stages nothing and moves no HEAD.
		// Classifying it as MergeAlreadyUpToDate hides the live MERGE_HEAD that git writes.
		// Fabric would then report a clean no-op and delete its merge-state record.
		// That leaves a merge in progress that no fabric verb can clear.
		// The squash case is the companion direction.
		// Squash writes no MERGE_HEAD and has nothing to commit, so it must keep classifying as MergeAlreadyUpToDate.
		{"an empty result tree is classified staged, not already up to date", func(t *testing.T) {
			tests := []struct {
				name           string
				squash         bool
				wantOutcome    gitrepo.MergeOutcome
				wantMergeHead  bool
				wantConcludeOK bool
			}{
				{name: "NormalMergeIsStagedWithLiveMergeHead", squash: false, wantOutcome: gitrepo.MergeStaged, wantMergeHead: true, wantConcludeOK: true},
				{name: "SquashHasNothingToDoAndStaysAlreadyUpToDate", squash: true, wantOutcome: gitrepo.MergeAlreadyUpToDate, wantMergeHead: false, wantConcludeOK: false},
			}
			for _, tt := range tests {
				if !t.Run(tt.name, func(t *testing.T) {
					toBase(t)
					branch := newBranchName()
					commitOnNewBranch(t, dir, branch, "shared.txt", "same change\n")
					commitOnMain(t, dir, "shared.txt", "same change\n")

					// The fixture is only meaningful if the source is not an ancestor of HEAD:
					// an ancestor would be a real already-up-to-date merge and prove nothing.
					featureSHA := resolveForTest(t, repo, branch)
					headBefore := requireCurrentSHA(t, repo)
					ancestor, err := repo.IsAncestor(featureSHA, headBefore)
					if err != nil {
						t.Fatalf("IsAncestor(feature, HEAD) error = %v", err)
					}
					if ancestor {
						t.Fatal("fixture broken: feature is an ancestor of HEAD, so this is a genuine already-up-to-date merge")
					}

					outcome, err := repo.MergeStart(branch, tt.squash)
					if err != nil {
						t.Fatalf("MergeStart(%s, %t) error = %v; want nil", branch, tt.squash, err)
					}
					if outcome != tt.wantOutcome {
						t.Errorf("MergeStart(%s, %t) outcome = %v; want %v", branch, tt.squash, outcome, tt.wantOutcome)
					}
					if got := mergeHeadPresent(t, dir); got != tt.wantMergeHead {
						t.Errorf("MERGE_HEAD present = %t; want %t", got, tt.wantMergeHead)
					}
					if stagedChanges(t, dir) {
						t.Error("something staged; want nothing — this fixture's whole point is that the merge stages nothing")
					}
					if got := requireCurrentSHA(t, repo); got != headBefore {
						t.Errorf("CurrentSHA() = %q; want unchanged %q — this fixture's whole point is that HEAD does not move", got, headBefore)
					}

					// A MergeStaged outcome is only correct when the merge can be concluded.
					if !tt.wantConcludeOK {
						return
					}
					if err := repo.MergeConclude(""); err != nil {
						t.Fatalf("MergeConclude(\"\") error = %v; want nil — a MergeStaged outcome must be concludable", err)
					}
					if mergeHeadPresent(t, dir) {
						t.Error("MERGE_HEAD still present after MergeConclude; the merge was not concluded")
					}
					parents, _, _, err := runGit(t, dir, "rev-list", "--parents", "-n1", "HEAD")
					if err != nil {
						t.Fatalf("git rev-list --parents error = %v", err)
					}
					if got := len(strings.Fields(parents)); got != 3 {
						t.Errorf("conclude commit has %d parents (rev-list --parents fields = %d); want a two-parent merge commit", got-1, got)
					}
				}) {
					return
				}
			}
		}},
		// A single-head merge reports exactly the one SHA it is merging.
		{"MergeHeads reports the one head of a single-head merge", func(t *testing.T) {
			toBase(t)
			branch := newBranchName()
			commitOnNewBranch(t, dir, branch, "feature.txt", "feature\n")
			commitOnMain(t, dir, "main.txt", "main\n")

			featureSHA := resolveForTest(t, repo, branch)
			if _, err := repo.MergeStart(featureSHA, false); err != nil {
				t.Fatalf("MergeStart(%s, false) error = %v", featureSHA, err)
			}

			heads, err := repo.MergeHeads()
			if err != nil {
				t.Fatalf("MergeHeads() mid-merge error = %v; want nil", err)
			}
			if len(heads) != 1 || heads[0] != featureSHA {
				t.Errorf("MergeHeads() mid-merge = %v; want exactly [%s]", heads, featureSHA)
			}
		}},
		// MergeHeads reads MERGE_HEAD rather than running `git rev-parse --verify --quiet MERGE_HEAD`:
		// for a two-head merge, rev-parse reports only the first head.
		// A caller comparing that single answer with an expected SHA would accept a second head it never named:
		// `git merge --no-commit <expected> <decoy>` would pass as `git merge <expected>`.
		// The step asserts the full list MergeHeads returns.
		// It also asserts the truncated answer that rev-parse gives for the same state.
		// Rewriting MergeHeads onto rev-parse fails here, instead of silently reintroducing the first-entry-only read.
		{"MergeHeads enumerates every head of an octopus", func(t *testing.T) {
			toBase(t)
			first, second := newBranchName(), newBranchName()
			commitOnNewBranch(t, dir, first, "first.txt", "first\n")
			commitOnNewBranch(t, dir, second, "second.txt", "second\n")
			commitOnMain(t, dir, "main.txt", "main\n")

			firstSHA := resolveForTest(t, repo, first)
			secondSHA := resolveForTest(t, repo, second)
			gitkit.MustRun(t, dir, "git", "merge", "--no-commit", "--no-ff", first, second)

			// Precondition, asserted rather than assumed: the rev-parse spelling truncates here,
			// or this step would pass against the very implementation it exists to forbid.
			stdout, _, code, err := runGit(t, dir, "rev-parse", "--verify", "--quiet", "MERGE_HEAD")
			if err != nil || code != 0 {
				t.Fatalf("git rev-parse --verify --quiet MERGE_HEAD = (code %d, %v); want it to succeed on the octopus", code, err)
			}
			if got := strings.TrimSpace(stdout); got != firstSHA {
				t.Fatalf("git rev-parse --verify --quiet MERGE_HEAD = %q; want the FIRST head %q — the truncation this step is built on is not present", got, firstSHA)
			}

			heads, err := repo.MergeHeads()
			if err != nil {
				t.Fatalf("MergeHeads() error = %v; want nil", err)
			}
			if len(heads) != 2 || heads[0] != firstSHA || heads[1] != secondSHA {
				t.Errorf("MergeHeads() = %v; want [%s %s] — every head, in git's own order", heads, firstSHA, secondSHA)
			}
		}},
		{"MergeFFOnly advances a behind checkout", func(t *testing.T) {
			toBase(t)
			branch := newBranchName()
			commitOnNewBranch(t, dir, branch, "feat.txt", "ahead\n")
			aheadSHA := resolveForTest(t, repo, branch)

			if err := repo.MergeFFOnly(branch); err != nil {
				t.Fatalf("MergeFFOnly(%s) error = %v; want nil", branch, err)
			}
			if got := requireCurrentSHA(t, repo); got != aheadSHA {
				t.Errorf("CurrentSHA() after MergeFFOnly(%s) = %q; want %q", branch, got, aheadSHA)
			}
		}},
		// MergeFFOnly returns a non-nil error and leaves HEAD unmoved when the target has diverged:
		// it never silently discards local commits the way reset --hard would.
		{"MergeFFOnly fails loudly on a diverged pair", func(t *testing.T) {
			toBase(t)
			branch := newBranchName()
			commitOnNewBranch(t, dir, branch, "diverged.txt", "diverged\n")
			commitOnMain(t, dir, "main-only.txt", "main only\n")
			headBefore := requireCurrentSHA(t, repo)

			if err := repo.MergeFFOnly(branch); err == nil {
				t.Fatalf("MergeFFOnly(%s) on a genuinely diverged pair error = nil; want an error", branch)
			}
			if headAfter := requireCurrentSHA(t, repo); headAfter != headBefore {
				t.Errorf("CurrentSHA() after failed MergeFFOnly() = %q; want unchanged %q", headAfter, headBefore)
			}
		}},
		{"WriteCommitTree writes a merged tree with the parents and message it is told", func(t *testing.T) {
			toBase(t)
			branch := newBranchName()
			commitOnNewBranch(t, dir, branch, "feature.txt", "feature\n")
			commitOnMain(t, dir, "main.txt", "main\n")
			ours := requireCurrentSHA(t, repo)
			theirs := resolveForTest(t, repo, branch)
			tree, clean, err := repo.MergeTree(ours, theirs)
			if err != nil || !clean {
				t.Fatalf("MergeTree() = clean %t, %v; want a clean merge", clean, err)
			}

			// log shows format's rendering of commit, without the newline log itself ends it with.
			show := func(t *testing.T, commit, format string) string {
				t.Helper()

				stdout, _, code, err := runGit(t, dir, "log", "-1", "--format="+format, commit)
				if err != nil || code != 0 {
					t.Fatalf("git log %s = (code %d, %v)", commit, code, err)
				}
				return strings.TrimSuffix(stdout, "\n")
			}

			for _, parents := range [][]string{{ours}, {ours, theirs}} {
				commit, err := repo.WriteCommitTree(tree, parents, "land feature\n\nLym-Landing: feature")
				if err != nil {
					t.Fatalf("WriteCommitTree(%d parents) error = %v; want nil", len(parents), err)
				}
				if got, want := show(t, commit, "%P"), strings.Join(parents, " "); got != want {
					t.Errorf("parents = %q; want %q", got, want)
				}
				if got := show(t, commit, "%T"); got != tree {
					t.Errorf("tree = %q; want %q", got, tree)
				}
				if got, want := show(t, commit, "%B"), "land feature\n\nLym-Landing: feature\n"; got != want {
					t.Errorf("message = %q; want %q", got, want)
				}
			}
			if got := requireCurrentSHA(t, repo); got != ours {
				t.Errorf("CurrentSHA() after WriteCommitTree = %q; want unchanged %q", got, ours)
			}

			if _, err := repo.WriteCommitTree("--bad", []string{ours}, "message"); !errors.Is(err, gitrepo.ErrInvalidSHA) {
				t.Errorf("WriteCommitTree(non-SHA tree) error = %v; want errors.Is(err, ErrInvalidSHA)", err)
			}
		}},
	}
	for _, step := range steps {
		if !t.Run(step.name, step.run) {
			return
		}
	}
}

// TestMergeResolveSHA covers ResolveSHA against a clone of a bare remote:
// a branch name, an origin/<branch> remote-tracking ref and a full SHA all resolve to the same 40-character SHA,
// and a ref that resolves nowhere returns an error.
func TestMergeResolveSHA(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	container := t.TempDir()
	bareRemote := newBareRemote(t, container)

	seedPath, seedRepo := newRepoWithRemote(t, container, "seed", bareRemote)
	writeFile(t, seedPath, "a.txt", "content")
	commitAll(t, seedPath, "init")
	if err := seedRepo.Push(gitrepo.RefNamespace{}); err != nil {
		t.Fatalf("Push() error = %v; want nil", err)
	}

	_, cloneRepo := cloneFromBare(t, container, "clone", bareRemote)

	t.Run("a branch, an origin ref and a full sha resolve to the same sha", func(t *testing.T) {
		t.Parallel()

		branchSHA, err := cloneRepo.ResolveSHA("main")
		if err != nil {
			t.Fatalf("ResolveSHA(main) error = %v; want nil", err)
		}
		if len(branchSHA) != 40 {
			t.Errorf("ResolveSHA(main) = %q; want a 40-char SHA", branchSHA)
		}

		originSHA, err := cloneRepo.ResolveSHA("origin/main")
		if err != nil {
			t.Fatalf("ResolveSHA(origin/main) error = %v; want nil", err)
		}
		if originSHA != branchSHA {
			t.Errorf("ResolveSHA(origin/main) = %q; want %q (same as ResolveSHA(main))", originSHA, branchSHA)
		}

		shaSHA, err := cloneRepo.ResolveSHA(branchSHA)
		if err != nil {
			t.Fatalf("ResolveSHA(%q) error = %v; want nil", branchSHA, err)
		}
		if shaSHA != branchSHA {
			t.Errorf("ResolveSHA(%q) = %q; want %q", branchSHA, shaSHA, branchSHA)
		}
	})

	t.Run("an unknown ref returns an error", func(t *testing.T) {
		t.Parallel()

		if _, err := cloneRepo.ResolveSHA("no-such-ref-anywhere"); err == nil {
			t.Fatal("ResolveSHA(no-such-ref-anywhere) error = nil; want an error")
		}
	})
}

// The test sets the tent mark in the process environment, so it does not run in parallel.
func TestMergeTree_InsideATentLeavesTheStoreUnchanged(t *testing.T) {
	tiergate.Require(t, 1)

	dir, repo := newRepo(t)
	writeFile(t, dir, "base.txt", "base\n")
	commitAll(t, dir, "base")
	commitOnNewBranch(t, dir, "side", "side.txt", "side\n")
	commitOnMain(t, dir, "main.txt", "main\n")
	ours, theirs := resolveForTest(t, repo, "main"), resolveForTest(t, repo, "side")

	objectFiles := func() []string {
		t.Helper()
		var files []string
		err := filepath.WalkDir(filepath.Join(dir, ".git", "objects"), func(path string, entry fs.DirEntry, err error) error {
			if err == nil && !entry.IsDir() {
				files = append(files, path)
			}
			return err
		})
		if err != nil {
			t.Fatalf("list the object store: %v", err)
		}
		return files
	}
	before := objectFiles()
	t.Setenv(tenting.InsideEnv, "1")

	tree, clean, err := repo.MergeTree(ours, theirs)
	if err != nil || !clean || len(tree) != 40 {
		t.Errorf("MergeTree() = %q, %v, %v; want a clean merge to a tree", tree, clean, err)
	}
	if after := objectFiles(); !slices.Equal(after, before) {
		t.Errorf("object files after a tented merge-tree = %v; want %v", after, before)
	}
}

// gitPaths runs git with args in dir and returns the non-empty NUL-separated fields of its output.
func gitPaths(t *testing.T, dir string, args ...string) []string {
	t.Helper()

	stdout, _, code, err := runGit(t, dir, args...)
	if err != nil || code != 0 {
		t.Fatalf("git %s = (code %d, %v)", strings.Join(args, " "), code, err)
	}
	paths := []string{}
	for _, field := range strings.Split(stdout, "\x00") {
		if field != "" {
			paths = append(paths, field)
		}
	}
	return paths
}

// resolveForTest resolves ref through the Repo under test and fails the test on error.
// The merge steps use it to name their expected SHAs.
func resolveForTest(t *testing.T, repo *gitrepo.Repo, ref string) string {
	t.Helper()

	sha, err := repo.ResolveSHA(ref)
	if err != nil {
		t.Fatalf("ResolveSHA(%s) error = %v", ref, err)
	}
	return sha
}

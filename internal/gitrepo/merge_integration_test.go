// merge_integration_test.go tests merges:
// merges in the checkout, merges of two commits that touch no checkout, and the commits written over them.

package gitrepo_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
)

// nonASCIIName is a filename outside core.quotepath's default ASCII set.
const nonASCIIName = "ä-nöte.txt"

// mergeRepo is a repository whose merges each start from the commit base on main.
type mergeRepo struct {
	*gitrepo.Repo
	dir, base string
	branches  int
}

// branchWith commits files on a new branch off main and returns the branch and its tip, with main checked out.
func (m *mergeRepo) branchWith(t *testing.T, files map[string]string) (branch, tip string) {
	t.Helper()

	m.branches++
	branch = fmt.Sprintf("feature-%d", m.branches)
	gitkit.Git(t, m.dir, "checkout", "-q", "-b", branch)
	tip = requireCurrentSHA(t, m.Repo)
	if len(files) > 0 {
		tip = commitFiles(t, m.dir, files)
	}
	gitkit.Git(t, m.dir, "checkout", "-q", "main")
	return branch, tip
}

// fork returns main to base, commits theirs on a new branch and ours on main.
// It returns the branch with its tip, and main's tip.
func (m *mergeRepo) fork(t *testing.T, theirs, ours map[string]string) (branch, tip, head string) {
	t.Helper()

	gitkit.Git(t, m.dir, "reset", "-q", "--hard", m.base)
	branch, tip = m.branchWith(t, theirs)
	if len(ours) == 0 {
		return branch, tip, m.base
	}
	return branch, tip, commitFiles(t, m.dir, ours)
}

// writeMerges drives every merge over one base commit and leaves main there with a clean tree.
func writeMerges(t *testing.T, dir string, repo *gitrepo.Repo) {
	base := commitFiles(t, dir, map[string]string{"shared.txt": "base\n", "gone.txt": "base\n", nonASCIIName: "base\n"})
	m := &mergeRepo{Repo: repo, dir: dir, base: base}

	t.Run("AConflictIsReportedAndResetHardAbortsIt", m.conflictAndAbort)
	t.Run("Outcomes", m.outcomes)
	t.Run("FastForwardOnlyAndCommitsOverMergedTrees", m.fastForwardAndCommitTree)
	t.Run("AnOctopusKeepsEveryHead", m.octopus)
	gitkit.Git(t, dir, "reset", "-q", "--hard", base)
	gitkit.Git(t, dir, "clean", "-fdq")
}

// conflictAndAbort merges a branch that edits two of main's edited files and deletes a third.
func (m *mergeRepo) conflictAndAbort(t *testing.T) {
	branch, theirs, ours := m.fork(t,
		map[string]string{"shared.txt": "theirs\n", nonASCIIName: "theirs\n", "gone.txt": ""},
		map[string]string{"shared.txt": "ours\n", nonASCIIName: "ours\n", "gone.txt": "ours\n"})

	result, err := m.MergeTreeStages(ours, theirs)
	if err != nil || result.Clean {
		t.Fatalf("MergeTreeStages() = (%+v, %v); want a conflicted merge", result, err)
	}
	var want []gitrepo.IndexStage
	for i, side := range []string{m.base, ours, theirs} {
		want = append(want, gitrepo.IndexStage{Mode: "100644", Object: gitkit.RevParse(t, m.dir, side+":shared.txt"), Stage: i + 1, Path: "shared.txt"})
	}
	got := slices.DeleteFunc(result.Stages, func(stage gitrepo.IndexStage) bool { return stage.Path != "shared.txt" })
	if !slices.Equal(got, want) {
		t.Errorf("MergeTreeStages() stages of shared.txt = %+v; want %+v", got, want)
	}

	if outcome, err := m.MergeStart(branch, false); err != nil || outcome != gitrepo.MergeConflicted {
		t.Fatalf("MergeStart() = (%v, %v); want (MergeConflicted, nil)", outcome, err)
	}
	// A modify/delete conflict has two stages of three,
	// and every path is listed once and unquoted.
	conflicted, err := m.ConflictedFiles()
	requireList(t, "ConflictedFiles()", conflicted, err, "gone.txt", "shared.txt", nonASCIIName)
	present, err := m.MergeHeadPresent()
	requireRead(t, "MergeHeadPresent() mid-merge", present, err, true)

	if err := m.ResetHard(absentSHA); err == nil {
		t.Error("ResetHard() to an absent commit error = nil; want git's failure")
	}
	if err := m.ResetHard(ours); err != nil {
		t.Fatalf("ResetHard() error = %v; want nil", err)
	}
	requireHead(t, "the aborted merge", m.Repo, ours)
	requireFile(t, m.dir, "shared.txt", "ours\n")
	present, err = m.MergeHeadPresent()
	requireRead(t, "MergeHeadPresent() after ResetHard()", present, err, false)
	conflicted, err = m.ConflictedFiles()
	requireList(t, "ConflictedFiles() after ResetHard()", conflicted, err)
}

// outcomes starts a merge per shape of history and concludes each one left pending.
func (m *mergeRepo) outcomes(t *testing.T) {
	theirs, ours := map[string]string{"theirs.txt": "theirs\n"}, map[string]string{"ours.txt": "ours\n"}
	same, sameAndMore := map[string]string{"shared.txt": "same change\n"}, map[string]string{"shared.txt": "same change\n", "ours.txt": "ours\n"}
	tests := []struct {
		name         string
		theirs, ours map[string]string
		squash       bool
		// mergeFF is the operator's merge.ff setting, which must not change the outcome.
		mergeFF     string
		want        gitrepo.MergeOutcome
		wantStaged  bool
		wantPending bool
		// message concludes a pending merge;
		// empty takes the message git prepared.
		message string
	}{
		{name: "an ancestor", want: gitrepo.MergeAlreadyUpToDate},
		{name: "a squash of a diverged branch", theirs: theirs, ours: ours, squash: true, want: gitrepo.MergeStaged, wantStaged: true},
		{name: "a squash of a branch ahead", theirs: theirs, squash: true, want: gitrepo.MergeStaged, wantStaged: true},
		// Main made the same change in a commit of its own, so the merge stages nothing but is still pending.
		{name: "a change main already carries", theirs: same, ours: sameAndMore, want: gitrepo.MergeStaged, wantPending: true},
		{name: "a squash of a change main already carries", theirs: same, ours: sameAndMore, squash: true, want: gitrepo.MergeAlreadyUpToDate},
		{name: "a diverged branch", theirs: theirs, ours: ours, mergeFF: "only", want: gitrepo.MergeStaged, wantStaged: true, wantPending: true, message: "explicit message"},
		{name: "a branch ahead", theirs: theirs, mergeFF: "false", want: gitrepo.MergeFastForwarded},
	}
	for _, tt := range tests {
		branch, tip, head := m.fork(t, tt.theirs, tt.ours)
		if tt.mergeFF != "" {
			gitkit.Git(t, m.dir, "config", "merge.ff", tt.mergeFF)
		}
		if outcome, err := m.MergeStart(branch, tt.squash); err != nil || outcome != tt.want {
			t.Errorf("MergeStart() of %s = (%v, %v); want (%v, nil)", tt.name, outcome, err, tt.want)
			continue
		}
		wantHead := head
		if tt.want == gitrepo.MergeFastForwarded {
			wantHead = tip
		}
		requireHead(t, "a merge of "+tt.name, m.Repo, wantHead)
		if staged := gitkit.Git(t, m.dir, "diff", "--cached", "--name-only") != ""; staged != tt.wantStaged {
			t.Errorf("staged changes after a merge of %s = %v; want %v", tt.name, staged, tt.wantStaged)
		}
		heads, err := m.MergeHeads()
		if !tt.wantPending {
			requireList(t, "MergeHeads() after a merge of "+tt.name, heads, err)
			continue
		}
		requireList(t, "MergeHeads() after a merge of "+tt.name, heads, err, tip)

		if err := m.MergeConclude(tt.message); err != nil {
			t.Fatalf("MergeConclude(%q) of %s error = %v; want nil", tt.message, tt.name, err)
		}
		subject := tt.message
		if subject == "" {
			subject = "Merge branch '" + branch + "'"
		}
		if got, want := gitkit.Git(t, m.dir, "log", "-1", "--format=%P %s"), head+" "+tip+" "+subject; !strings.HasPrefix(got, want) {
			t.Errorf("the merge commit of %s = %q; want it to open with %q", tt.name, got, want)
		}
		heads, err = m.MergeHeads()
		requireList(t, "MergeHeads() after MergeConclude()", heads, err)
	}
}

// fastForwardAndCommitTree advances main to a branch ahead of it, then refuses a diverged one.
// The diverged pair is then merged and committed without a checkout.
func (m *mergeRepo) fastForwardAndCommitTree(t *testing.T) {
	branch, tip, _ := m.fork(t, map[string]string{"ahead.txt": "ahead\n"}, nil)
	if err := m.MergeFFOnly(branch); err != nil {
		t.Errorf("MergeFFOnly() of a branch ahead error = %v; want nil", err)
	}
	requireHead(t, "MergeFFOnly()", m.Repo, tip)

	branch, theirs, ours := m.fork(t, map[string]string{"theirs.txt": "theirs\n"}, map[string]string{"ours.txt": "ours\n"})
	if err := m.MergeFFOnly(branch); err == nil {
		t.Error("MergeFFOnly() of a diverged branch error = nil; want a refusal")
	}
	requireHead(t, "the refused MergeFFOnly()", m.Repo, ours)

	tree, clean, err := m.MergeTree(ours, theirs)
	if err != nil || !clean {
		t.Fatalf("MergeTree() = (%q, %v, %v); want a clean merge", tree, clean, err)
	}
	if files, want := gitkit.Git(t, m.dir, "ls-tree", "--name-only", tree, "ours.txt", "theirs.txt"), "ours.txt\ntheirs.txt"; files != want {
		t.Errorf("files of the merged tree = %q; want both sides' %q", files, want)
	}
	stages, err := m.MergeTreeStages(ours, theirs)
	requireRead(t, "MergeTreeStages() of a clean merge", stages, err, gitrepo.MergeTreeResult{Tree: tree, Clean: true})
	stages, err = m.MergeTreeFrom(theirs, ours, theirs)
	oursAlone := gitrepo.MergeTreeResult{Tree: gitkit.RevParse(t, m.dir, ours+"^{tree}"), Clean: true}
	requireRead(t, "MergeTreeFrom() of a side unchanged since the named base", stages, err, oursAlone)
	for _, parents := range [][]string{{ours}, {ours, theirs}} {
		commit, err := m.WriteCommitTree(tree, parents, "land feature\n\nKey: feature")
		if err != nil {
			t.Fatalf("WriteCommitTree(%d parents) error = %v; want nil", len(parents), err)
		}
		want := strings.Join(parents, " ") + "\n" + tree + "\nland feature\n\nKey: feature"
		if got := gitkit.Git(t, m.dir, "log", "-1", "--format=%P%n%T%n%B", commit); got != want {
			t.Errorf("the written commit = %q; want %q", got, want)
		}
	}
	requireHead(t, "WriteCommitTree()", m.Repo, ours)
}

// octopus leaves a merge of two branches pending, which a commit of one path must not complete.
func (m *mergeRepo) octopus(t *testing.T) {
	gitkit.Git(t, m.dir, "reset", "-q", "--hard", m.base)
	first, firstTip := m.branchWith(t, map[string]string{"first.txt": "first\n"})
	second, secondTip := m.branchWith(t, map[string]string{"second.txt": "second\n"})
	head := commitFiles(t, m.dir, map[string]string{"ours.txt": "ours\n"})
	gitkit.Git(t, m.dir, "merge", "--no-commit", "--no-ff", first, second)

	heads, err := m.MergeHeads()
	requireList(t, "MergeHeads() of an octopus", heads, err, firstTip, secondTip)

	filekit.WriteIn(t, m.dir, "other.txt", "written mid-merge\n")
	if sha, committed, err := m.StageAndCommit("must not happen", []string{"other.txt"}); err == nil || committed {
		t.Errorf("StageAndCommit() mid-merge = (%q, %v, %v); want git's refusal", sha, committed, err)
	}
	requireHead(t, "the refused commit", m.Repo, head)
	heads, err = m.MergeHeads()
	requireList(t, "MergeHeads() after the refused commit", heads, err, firstTip, secondTip)
}

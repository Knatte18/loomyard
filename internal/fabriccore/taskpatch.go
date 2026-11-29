// taskpatch.go holds the rules of the task patch's skip list and of the history that only merges from the parent made.

package fabriccore

import "strings"

// SkippedPath reports whether the untracked path is exempted by a skip entry:
// one equal to it, or one ending in "/" that it lies under.
func SkippedPath(path string, skip []string) bool {
	for _, entry := range skip {
		if strings.HasSuffix(entry, "/") {
			if strings.HasPrefix(path, entry) {
				return true
			}
		} else if path == entry {
			return true
		}
	}
	return false
}

// FirstParentCommit is one commit of a branch's first-parent history.
type FirstParentCommit struct {
	SHA     string
	Parents []string
}

// MergeInOnlyFacts is what is read for judging whether only merges from the parent moved a branch.
type MergeInOnlyFacts struct {
	// Commits are the first-parent commits from HEAD back.
	Commits []FirstParentCommit
	// Since is the commit the history is judged back to, itself excluded.
	Since string
	// FromParent holds, for each commit read so far, whether the parent's tip holds the tip it brought in.
	FromParent []bool
}

// JudgeMergeInOnly judges whether every commit back to Since came from a merge of the parent.
// A merge commit counts by its second parent, and any other commit by itself, which is how a fast-forward leaves it.
// While decided is false, ask names the commit whose ancestry in the parent's tip is to be read next.
// A history that never reaches Since is not shown to hold only merges, so it decides false.
func JudgeMergeInOnly(facts MergeInOnlyFacts) (decided, mergeInOnly bool, ask string) {
	for i, commit := range facts.Commits {
		if commit.SHA == facts.Since {
			return true, true, ""
		}
		if i >= len(facts.FromParent) {
			if len(commit.Parents) > 1 {
				return false, false, commit.Parents[1]
			}
			return false, false, commit.SHA
		}
		if !facts.FromParent[i] {
			return true, false, ""
		}
	}
	return true, false, ""
}

// boltrealign_test.go tests the realign verdict on a board branch against an origin whose history was squashed.

package fabriccore_test

import (
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// boardCommit is one commit of a fake board history: its first parent, its committer day, its tree and its message.
type boardCommit struct {
	parent  string
	day     string
	tree    string
	message string
}

// boardHistory is a fake board history in which every commit has at most one parent.
type boardHistory map[string]boardCommit

func (h boardHistory) chain(tip string) ([]fabriccore.ChainCommit, error) {
	var chain []fabriccore.ChainCommit
	for sha := tip; sha != ""; sha = h[sha].parent {
		commit := h[sha]
		day, err := time.Parse(time.DateOnly, commit.day)
		if err != nil {
			return nil, err
		}
		date := day.Add(10 * time.Hour)
		chain = append(chain, fabriccore.ChainCommit{
			SHA: sha, Tree: commit.tree, AuthorName: "Board", AuthorEmail: "board@example.com",
			Authored: date, Committed: date, Message: commit.message,
		})
	}
	slices.Reverse(chain)
	return chain, nil
}

func (h boardHistory) ancestors(tip string) (map[string]bool, error) {
	held := map[string]bool{}
	for sha := tip; sha != ""; sha = h[sha].parent {
		held[sha] = true
	}
	return held, nil
}

func (h boardHistory) isAncestor(commit, of string) (bool, error) {
	for sha := of; sha != ""; sha = h[sha].parent {
		if sha == commit {
			return true, nil
		}
	}
	return false, nil
}

func (h boardHistory) commitsNotIn(tip, base string) ([]string, error) {
	var only []string
	for sha := tip; sha != ""; sha = h[sha].parent {
		if held, _ := h.isAncestor(sha, base); !held {
			only = append(only, sha)
		}
	}
	return only, nil
}

// TestRealignVerdict judges a board branch against origin after a squash, from the reflog values to the verdict.
// The old history is o1, o2 and the last-held tip T; L is a local commit past T.
// Tw is origin's squash that folds o1 and o2 into a baseline and keeps T's twin, and S2 a later origin commit on it.
// N is origin's squash whose baseline folds T's day, so it holds no twin of T.
// R is an older squash that folded only o1 and keeps o2's twin.
func TestRealignVerdict(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const baseline = "Fold the board history\n\nLym-Bolt-Squash: baseline\n"
	history := boardHistory{
		"o1": {"", "2026-12-01", "tree-o1", "board: o1\n"},
		"o2": {"o1", "2026-12-02", "tree-o2", "board: o2\n"},
		"T":  {"o2", "2026-12-09", "tree-T", "board: T\n"},
		"L":  {"T", "2026-12-10", "tree-L", "board: L\n"},
		"B":  {"", "2026-12-02", "tree-o2", baseline},
		"Tw": {"B", "2026-12-09", "tree-T", "board: T\n"},
		"S2": {"Tw", "2026-12-10", "tree-S2", "board: S2\n"},
		"L2": {"Tw", "2026-12-10", "tree-L2", "board: L2\n"},
		"F":  {"", "2026-12-09", "tree-T", baseline},
		"N":  {"F", "2026-12-10", "tree-N", "board: N\n"},
		"R0": {"", "2026-12-01", "tree-o1", baseline},
		"R":  {"R0", "2026-12-02", "tree-o2", "board: o2\n"},
	}
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	reads := fabriccore.RealignReads{
		Ancestors: history.ancestors, IsAncestor: history.isAncestor, Chain: history.chain, CommitsNotIn: history.commitsNotIn,
	}

	tests := []struct {
		name       string
		head       string
		origin     string
		values     []string
		want       fabriccore.RealignKind
		wantBase   string
		wantLocal  []string
		wantFolded bool
		wantTwin   string
	}{
		{"ASquashWithLocalCommitsReplaysThemFromTheTwin", "L", "Tw", []string{"Tw", "T", "o2"}, fabriccore.RealignReplay, "T", []string{"L"}, false, "Tw"},
		{"ASquashWithNoLocalCommitAndTheTipsTwinOnOriginMoves", "T", "S2", []string{"S2", "T", "o2"}, fabriccore.RealignMove, "T", nil, false, "Tw"},
		{"ASquashWithNoLocalCommitAndTheTipsDayFoldedMoves", "T", "N", []string{"N", "T", "o2"}, fabriccore.RealignMove, "T", nil, true, ""},
		{"TheSquashingMachineRealignsFromTheTipItReadBeforeItsPush", "T", "Tw", []string{"Tw", "T", "o2"}, fabriccore.RealignMove, "T", nil, false, "Tw"},
		{"AnOrdinaryDivergenceAfterAnEarlierSquashKeepsTheReplay", "L2", "S2", []string{"S2", "Tw", "T", "o2"}, fabriccore.RealignKeep, "", nil, false, ""},
		{"ARollbackToAnOlderSquashedTipStaysDiverged", "T", "R", []string{"R", "T", "o2"}, fabriccore.RealignKeep, "", nil, false, ""},
		{"AnAbsentBoltWithCommitsPastTheWindowStaysDiverged", "L", "N", []string{"N", "T", "o2"}, fabriccore.RealignKeep, "", []string{"L"}, false, ""},
		{"AHeadHoldingNoReflogValueKeepsTheReplay", "L2", "S2", []string{"R", "N"}, fabriccore.RealignKeep, "", nil, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			facts, err := fabriccore.GatherRealignFacts(tt.head, tt.origin, tt.values, reads, now)
			if err != nil {
				t.Fatalf("GatherRealignFacts(%s, %s) error = %v; want nil", tt.head, tt.origin, err)
			}
			if got := fabriccore.RealignVerdict(facts); got != tt.want {
				t.Errorf("RealignVerdict(%+v) = %q; want %q", facts, got, tt.want)
			}
			if got := fabriccore.RealignBase(facts); got != tt.wantBase {
				t.Errorf("RealignBase(%+v) = %q; want %q", facts, got, tt.wantBase)
			}
			if facts.Folded != tt.wantFolded {
				t.Errorf("GatherRealignFacts(%s, %s) Folded = %v; want %v", tt.head, tt.origin, facts.Folded, tt.wantFolded)
			}
			if !slices.Equal(facts.Local, tt.wantLocal) {
				t.Errorf("GatherRealignFacts(%s, %s) Local = %v; want %v", tt.head, tt.origin, facts.Local, tt.wantLocal)
			}
			if facts.TwinCommit != tt.wantTwin {
				t.Errorf("GatherRealignFacts(%s, %s) TwinCommit = %q; want %q", tt.head, tt.origin, facts.TwinCommit, tt.wantTwin)
			}
		})
	}
}

// landingreads.go holds the rules that read landings off a branch's commits and decide the move onto a landing chain.
// The commits come from the engine, newest first; the rules run no git.

package fabriccore

import (
	"slices"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// LogCommit is one commit of a log: its SHA and its whole message.
type LogCommit struct {
	SHA     string
	Message string
}

// LandingsByRun returns the landing commits among commits, keyed by the run each landing trailer names.
// commits are newest first, and a run named twice keeps its newest commit.
// A commit with no landing trailer is left out.
func LandingsByRun(commits []LogCommit) map[string]string {
	landings := map[string]string{}
	for _, commit := range commits {
		run, _ := TrailerValue(commit.Message, fabriclayout.LandingTrailerKey)
		if _, seen := landings[run]; run != "" && !seen {
			landings[run] = commit.SHA
		}
	}
	return landings
}

// NewestLandingOf returns the SHA of the first of commits, newest first, whose landing trailer names slug.
// found is false when none does.
func NewestLandingOf(commits []LogCommit, slug string) (sha string, found bool) {
	for _, commit := range commits {
		if run, _ := TrailerValue(commit.Message, fabriclayout.LandingTrailerKey); run == slug {
			return commit.SHA, true
		}
	}
	return "", false
}

// OtherRunLandings returns the SHAs of the commits whose landing trailer names a run other than slug.
// The SHAs keep the order of commits.
func OtherRunLandings(commits []LogCommit, slug string) []string {
	var others []string
	for _, commit := range commits {
		if run, _ := TrailerValue(commit.Message, fabriclayout.LandingTrailerKey); run != "" && run != slug {
			others = append(others, commit.SHA)
		}
	}
	return others
}

// OnlyTips reports whether every one of commits is among tips.
// No commits reads true.
func OnlyTips(commits []LogCommit, tips []string) bool {
	return !slices.ContainsFunc(commits, func(commit LogCommit) bool {
		return !slices.Contains(tips, commit.SHA)
	})
}

// LandingShortSHAsByRun returns the landing commits among commits, keyed by the run each landing trailer names.
// Each run's list keeps the order of commits, and each SHA is cut to its first shortLength characters.
// A commit with no landing trailer is left out.
func LandingShortSHAsByRun(commits []LogCommit, shortLength int) map[string][]string {
	landings := map[string][]string{}
	for _, commit := range commits {
		if run, _ := TrailerValue(commit.Message, fabriclayout.LandingTrailerKey); run != "" {
			landings[run] = append(landings[run], commit.SHA[:shortLength])
		}
	}
	return landings
}

// CodeMoveKind is how a move of the checked-out code branch onto a landing tip ends.
type CodeMoveKind int

const (
	// CodeMoveStays leaves the branch as it is, since its head is not the base the move starts from.
	CodeMoveStays CodeMoveKind = iota
	// CodeMoveRefused refuses the move, since the head is detached or the worktree is dirty.
	CodeMoveRefused
	// CodeMoveNotDescending fails the move, since the tip does not descend from the base.
	CodeMoveNotDescending
	// CodeMoveFastForwards fast-forwards the branch to the tip.
	CodeMoveFastForwards
)

// CodeMoveProbes holds the answers a move onto a landing tip asks for.
// Each probe is read only when the decision reaches it, since a move that stays or is refused needs no later one.
type CodeMoveProbes struct {
	// Detached reports whether the head is detached.
	Detached bool
	// HeadAtBase reports whether the branch's head is the base the move starts from.
	HeadAtBase func() (bool, error)
	// Dirty reports whether the worktree holds tracked uncommitted changes.
	Dirty func() (bool, error)
	// TipDescendsFromBase reports whether the tip descends from the base.
	TipDescendsFromBase func() (bool, error)
}

// DecideCodeMove returns how a move of the checked-out code branch onto a landing tip ends.
// A branch with an attached head that is not the base stays.
// Otherwise a detached head or a dirty worktree refuses the move.
// A tip that does not descend from the base then fails, and any other tip fast-forwards.
// A probe's error is returned as it came, with the kind zero.
func DecideCodeMove(probes CodeMoveProbes) (CodeMoveKind, error) {
	if !probes.Detached {
		atBase, err := probes.HeadAtBase()
		if err != nil {
			return CodeMoveStays, err
		}
		if !atBase {
			return CodeMoveStays, nil
		}
	}
	dirty, err := probes.Dirty()
	if err != nil {
		return CodeMoveStays, err
	}
	if probes.Detached || dirty {
		return CodeMoveRefused, nil
	}
	descends, err := probes.TipDescendsFromBase()
	if err != nil {
		return CodeMoveStays, err
	}
	if !descends {
		return CodeMoveNotDescending, nil
	}
	return CodeMoveFastForwards, nil
}

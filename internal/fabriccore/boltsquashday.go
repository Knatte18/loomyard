// boltsquashday.go holds the rules that date each commit of the board branch's first-parent chain by its effective day.
// It also reads the trailer a folded commit carries, and judges which days a squash of the chain has folded.
// It plans the fold of the chain's old days, writes the chain the fold gives, and checks a rebuilt chain against it.

package fabriccore

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

const (
	// SquashTrailerKey is the key of the trailer a folded commit of the board branch carries.
	SquashTrailerKey = "Lym-Bolt-Squash"
	// SquashBaseline is the squash trailer's value on the baseline commit, which folds every day up to its own effective day.
	SquashBaseline = "baseline"
)

// squashWindowDays is how many whole days before today a commit's effective day must lie to fold.
const squashWindowDays = 7

// ErrBoltSquashBaselineSkew refuses a rebuilt chain whose baseline would take an earlier effective day.
// The day compared is that of the last commit the baseline folds.
// Accepting it would let a realign skip a day the baseline does not cover.
var ErrBoltSquashBaselineSkew = errors.New("a baseline would take an earlier day than its last commit")

// BoltSquashGroup is the run of commits a squash folds into one commit.
type BoltSquashGroup struct {
	// Value is the yyyy-mm-dd day the group folds, or SquashBaseline for the baseline.
	Value string
	// Commits is how many commits the group folds.
	Commits int
	// Last is the group's last commit, whose tree and identities the folded commit takes.
	Last ChainCommit
}

// BoltSquashPlan is how a squash folds the board branch's first-parent chain, root first.
// A plan with no Groups has nothing to fold.
type BoltSquashPlan struct {
	// Kept counts the leading commits that are already folded and stay as they are.
	Kept int
	// Groups are the runs of commits that fold, oldest first.
	Groups []BoltSquashGroup
	// Rest holds the commits after the last group, which keep their full detail.
	Rest []ChainCommit
}

// ChainCommit is one commit of a first-parent chain, as the rules over the board branch's history read it.
type ChainCommit struct {
	SHA            string
	Tree           string
	AuthorName     string
	AuthorEmail    string
	Authored       time.Time
	CommitterName  string
	CommitterEmail string
	Committed      time.Time
	Message        string
}

// EffectiveDays returns the effective day of each commit of chain, the root first, as a yyyy-mm-dd UTC day.
// A commit's effective day is the UTC day of its committer date, raised to its predecessor's effective day.
// It is capped at the UTC day of now.
// So the days never fall along the chain, clock skew between machines never interleaves two days,
// and a commit dated in the future counts as today's.
func EffectiveDays(chain []ChainCommit, now time.Time) []string {
	today := now.UTC().Format(time.DateOnly)
	days := make([]string, len(chain))
	previous := ""
	for i, commit := range chain {
		day := min(max(commit.Committed.UTC().Format(time.DateOnly), previous), today)
		days[i], previous = day, day
	}
	return days
}

// SquashTrailer returns the value of the squash trailer of a commit message:
// the yyyy-mm-dd day the commit folds, or `baseline` on the baseline commit.
// ok is false for a message with no such trailer, and for one whose value is neither.
func SquashTrailer(message string) (value string, ok bool) {
	value, ok = TrailerValue(message, SquashTrailerKey)
	switch {
	case !ok:
		return "", false
	case value == SquashBaseline:
		return value, true
	}
	if _, err := time.Parse(time.DateOnly, value); err != nil {
		return "", false
	}
	return value, true
}

// ChainFoldsDay reports whether chain has folded day, a yyyy-mm-dd effective day.
// days holds the effective day of each commit of chain, in the chain's order.
// A commit whose squash trailer names day folds it, and a baseline commit folds every day up to its own effective day.
func ChainFoldsDay(chain []ChainCommit, days []string, day string) bool {
	for i, commit := range chain {
		value, ok := SquashTrailer(commit.Message)
		switch {
		case !ok:
		case value == day:
			return true
		case value == SquashBaseline && days[i] >= day:
			return true
		}
	}
	return false
}

// PlanBoltSquash plans the fold of chain, the board branch's first-parent commits root first, as of now.
// The leading commits that carry a squash trailer are already folded and stay as they are.
// Of the others, those whose effective day lies before 00:00 UTC of the day seven days before now's fold.
// With nothing folded yet they fold into one baseline group; otherwise each day folds into a group of its own.
// The plan has no group when no unfolded commit lies before that cutoff.
func PlanBoltSquash(chain []ChainCommit, now time.Time) BoltSquashPlan {
	days := EffectiveDays(chain, now)
	cutoff := now.UTC().AddDate(0, 0, -squashWindowDays).Format(time.DateOnly)

	var plan BoltSquashPlan
	for plan.Kept < len(chain) {
		if _, folded := SquashTrailer(chain[plan.Kept].Message); !folded {
			break
		}
		plan.Kept++
	}

	end := plan.Kept
	for ; end < len(chain) && days[end] < cutoff; end++ {
		value := days[end]
		if plan.Kept == 0 {
			value = SquashBaseline
		}
		if last := len(plan.Groups) - 1; last >= 0 && plan.Groups[last].Value == value {
			plan.Groups[last].Commits++
			plan.Groups[last].Last = chain[end]
			continue
		}
		plan.Groups = append(plan.Groups, BoltSquashGroup{Value: value, Commits: 1, Last: chain[end]})
	}
	plan.Rest = chain[end:]
	return plan
}

// boltSquashMessage returns the message of the commit that folds group: its title and its squash trailer.
func boltSquashMessage(group BoltSquashGroup) string {
	if group.Value == SquashBaseline {
		return fmt.Sprintf("Fold the board history (%d commits)\n\n%s: %s\n", group.Commits, SquashTrailerKey, SquashBaseline)
	}
	return fmt.Sprintf("Fold %s (%d commits)\n\n%s: %s\n", group.Value, group.Commits, SquashTrailerKey, group.Value)
}

// SquashedChain returns the chain a squash of chain by plan writes.
// It is the kept commits as they are, then one commit per group, then the rest.
// A group's commit has no SHA and takes the tree, author and committer of the group's last commit.
// The rest keep every field but their SHA, which the rewrite changes.
func SquashedChain(chain []ChainCommit, plan BoltSquashPlan) []ChainCommit {
	squashed := slices.Clone(chain[:plan.Kept])
	for _, group := range plan.Groups {
		last := group.Last
		squashed = append(squashed, ChainCommit{
			Tree:           last.Tree,
			AuthorName:     last.AuthorName,
			AuthorEmail:    last.AuthorEmail,
			Authored:       last.Authored,
			CommitterName:  last.CommitterName,
			CommitterEmail: last.CommitterEmail,
			Committed:      last.Committed,
			Message:        boltSquashMessage(group),
		})
	}
	for _, commit := range plan.Rest {
		commit.SHA = ""
		squashed = append(squashed, commit)
	}
	return squashed
}

// CheckSquashedChain compares rebuilt, a chain written for plan, with read, the chain the plan was made from.
// It returns an error naming the first mismatch, and nil when the rebuild keeps everything the squash must keep:
// the kept commits, the tip's tree, each group's tree and the rest's trees, messages, authors and committers with dates.
// A rebuild whose baseline would take an earlier effective day than its last commit has is refused.
// The error is ErrBoltSquashBaselineSkew, since a realign onto it could skip days the baseline does not cover.
func CheckSquashedChain(read, rebuilt []ChainCommit, plan BoltSquashPlan, now time.Time) error {
	want := plan.Kept + len(plan.Groups) + len(plan.Rest)
	if len(rebuilt) != want {
		return fmt.Errorf("the rebuilt chain holds %d commits; want %d", len(rebuilt), want)
	}
	for i := range plan.Kept {
		if rebuilt[i].SHA != read[i].SHA {
			return fmt.Errorf("kept commit %d is %q; want %q", i, rebuilt[i].SHA, read[i].SHA)
		}
	}
	if want == 0 {
		return nil
	}
	if tip, readTip := rebuilt[want-1].Tree, read[len(read)-1].Tree; tip != readTip {
		return fmt.Errorf("the rebuilt tip holds tree %q; want %q", tip, readTip)
	}
	for i, group := range plan.Groups {
		if tree := rebuilt[plan.Kept+i].Tree; tree != group.Last.Tree {
			return fmt.Errorf("the commit folding %s holds tree %q; want %q", group.Value, tree, group.Last.Tree)
		}
	}
	for i, commit := range plan.Rest {
		at := plan.Kept + len(plan.Groups) + i
		if field := firstDifferingField(rebuilt[at], commit); field != "" {
			return fmt.Errorf("rebuilt commit %d differs from the read commit %q in its %s", at, commit.SHA, field)
		}
	}
	return checkBaselineDay(read, rebuilt, plan, now)
}

// checkBaselineDay returns ErrBoltSquashBaselineSkew, wrapped, when a baseline group's commit takes an earlier day.
// The comparison is its effective day on rebuilt against that of its last commit on read.
func checkBaselineDay(read, rebuilt []ChainCommit, plan BoltSquashPlan, now time.Time) error {
	readDays := EffectiveDays(read, now)
	rebuiltDays := EffectiveDays(rebuilt, now)
	lastRead := plan.Kept - 1
	for i, group := range plan.Groups {
		lastRead += group.Commits
		if group.Value != SquashBaseline {
			continue
		}
		if baseline, last := rebuiltDays[plan.Kept+i], readDays[lastRead]; baseline < last {
			return fmt.Errorf("the baseline's day %s is before its last commit's day %s: %w", baseline, last, ErrBoltSquashBaselineSkew)
		}
	}
	return nil
}

// firstDifferingField names the first of the fields a squash keeps in which a and b differ, empty when they match.
func firstDifferingField(a, b ChainCommit) string {
	switch {
	case a.Tree != b.Tree:
		return "tree"
	case a.Message != b.Message:
		return "message"
	case a.AuthorName != b.AuthorName || a.AuthorEmail != b.AuthorEmail:
		return "author"
	case !a.Authored.Equal(b.Authored):
		return "author date"
	case a.CommitterName != b.CommitterName || a.CommitterEmail != b.CommitterEmail:
		return "committer"
	case !a.Committed.Equal(b.Committed):
		return "committer date"
	}
	return ""
}

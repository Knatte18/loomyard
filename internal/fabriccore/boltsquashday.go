// boltsquashday.go holds the rules that date each commit of the board branch's first-parent chain by its effective day.
// It also reads the trailer a folded commit carries, and judges which days a squash of the chain has folded.

package fabriccore

import (
	"time"
)

const (
	// SquashTrailerKey is the key of the trailer a folded commit of the board branch carries.
	SquashTrailerKey = "Lym-Bolt-Squash"
	// SquashBaseline is the squash trailer's value on the baseline commit, which folds every day up to its own effective day.
	SquashBaseline = "baseline"
)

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

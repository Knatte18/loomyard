// boltsquashday_test.go tests the effective days of the board branch's chain and the reading of its squash trailer.
// It also tests the plan of the fold and the check of a rebuilt chain.

package fabriccore_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// committedAt returns a chain commit with the committer date the RFC 3339 text gives and the message.
func committedAt(t *testing.T, date, message string) fabriccore.ChainCommit {
	t.Helper()
	committed, err := time.Parse(time.RFC3339, date)
	if err != nil {
		t.Fatalf("parse %q: %v", date, err)
	}
	return fabriccore.ChainCommit{SHA: date, Committed: committed, Message: message}
}

func TestEffectiveDays(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		dates []string
		want  []string
	}{
		{"EachCommitTakesTheUTCDayOfItsCommitterDate", []string{"2026-12-01T10:00:00Z", "2026-12-02T23:30:00-02:00"}, []string{"2026-12-01", "2026-12-03"}},
		{"AnEarlierDateIsRaisedToItsPredecessorsDay", []string{"2026-12-03T08:00:00Z", "2026-12-02T09:00:00Z"}, []string{"2026-12-03", "2026-12-03"}},
		{"AFutureDateIsCappedAtToday", []string{"2026-12-10T08:00:00Z", "2026-12-14T09:00:00Z", "2026-12-15T09:00:00Z"}, []string{"2026-12-10", "2026-12-11", "2026-12-11"}},
		{"AnEmptyChainHasNoDays", nil, []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var chain []fabriccore.ChainCommit
			for _, date := range tt.dates {
				chain = append(chain, committedAt(t, date, "commit"))
			}
			if got := fabriccore.EffectiveDays(chain, now); !slices.Equal(got, tt.want) {
				t.Errorf("EffectiveDays(%v) = %v; want %v", tt.dates, got, tt.want)
			}
		})
	}
}

func TestSquashTrailer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		message   string
		wantValue string
		wantOK    bool
	}{
		{"ADayIsRead", "Fold 2026-12-01 (12 commits)\n\nLym-Bolt-Squash: 2026-12-01\n", "2026-12-01", true},
		{"TheBaselineIsRead", "Fold the board history (900 commits)\n\nLym-Bolt-Squash: baseline\n", "baseline", true},
		{"AMessageWithoutTheTrailerHasNone", "board: claim task\n", "", false},
		{"AValueThatIsNoDayIsNone", "Fold\n\nLym-Bolt-Squash: yesterday\n", "", false},
		{"AnImpossibleDayIsNone", "Fold\n\nLym-Bolt-Squash: 2026-13-01\n", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			value, ok := fabriccore.SquashTrailer(tt.message)
			if value != tt.wantValue || ok != tt.wantOK {
				t.Errorf("SquashTrailer(%q) = (%q, %v); want (%q, %v)", tt.message, value, ok, tt.wantValue, tt.wantOK)
			}
		})
	}
}

func TestChainFoldsDay(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name     string
		trailers []string
		day      string
		want     bool
	}{
		{"ADayTrailerFoldsItsDay", []string{"2026-12-02", "", ""}, "2026-12-02", true},
		{"ADayTrailerFoldsNoOtherDay", []string{"2026-12-02", "", ""}, "2026-12-01", false},
		{"ABaselineFoldsADayBeforeItsOwn", []string{"baseline", "", ""}, "2026-11-30", true},
		{"ABaselineFoldsItsOwnDay", []string{"baseline", "", ""}, "2026-12-02", true},
		{"ABaselineFoldsNoLaterDay", []string{"baseline", "", ""}, "2026-12-03", false},
		{"AChainWithNoTrailerFoldsNothing", []string{"", "", ""}, "2026-12-02", false},
	}
	dates := []string{"2026-12-02T10:00:00Z", "2026-12-03T10:00:00Z", "2026-12-04T10:00:00Z"}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var chain []fabriccore.ChainCommit
			for i, trailer := range tt.trailers {
				message := "board commit\n"
				if trailer != "" {
					message = "Fold\n\nLym-Bolt-Squash: " + trailer + "\n"
				}
				chain = append(chain, committedAt(t, dates[i], message))
			}
			if got := fabriccore.ChainFoldsDay(chain, fabriccore.EffectiveDays(chain, now), tt.day); got != tt.want {
				t.Errorf("ChainFoldsDay(%v, %s) = %v; want %v", tt.trailers, tt.day, got, tt.want)
			}
		})
	}
}

// squashChains builds the commits the squash tests chain, each by its committer date.
type squashChains struct{ t *testing.T }

// plain returns a commit that no squash folded.
func (c squashChains) plain(date string) fabriccore.ChainCommit {
	return committedAt(c.t, date, "board: change\n")
}

// folded returns a commit that carries the squash trailer value.
func (c squashChains) folded(date, value string) fabriccore.ChainCommit {
	return committedAt(c.t, date, "Fold\n\nLym-Bolt-Squash: "+value+"\n")
}

func TestPlanBoltSquash(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// The cutoff of this now is the start of 2026-12-04 UTC.
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	c := squashChains{t}
	type wantGroup struct {
		value   string
		commits int
		last    string
		message string
	}
	tests := []struct {
		name       string
		chain      []fabriccore.ChainCommit
		wantKept   int
		wantGroups []wantGroup
		wantRest   []string
	}{
		{"FirstRunFoldsEveryCommitBeforeTheCutoffIntoABaseline",
			[]fabriccore.ChainCommit{
				c.plain("2026-11-01T10:00:00Z"), c.plain("2026-11-02T10:00:00Z"), c.plain("2026-12-03T10:00:00Z"), c.plain("2026-12-08T10:00:00Z"),
			}, 0,
			[]wantGroup{{"baseline", 3, "2026-12-03T10:00:00Z", "Fold the board history (3 commits)\n\nLym-Bolt-Squash: baseline\n"}},
			[]string{"2026-12-08T10:00:00Z"}},
		{"ALaterRunFoldsOneCommitPerDayAfterTheBaseline",
			[]fabriccore.ChainCommit{
				c.folded("2026-11-02T10:00:00Z", "baseline"), c.plain("2026-12-01T09:00:00Z"), c.plain("2026-12-01T15:00:00Z"),
				c.plain("2026-12-02T10:00:00Z"), c.plain("2026-12-06T10:00:00Z"),
			}, 1,
			[]wantGroup{
				{"2026-12-01", 2, "2026-12-01T15:00:00Z", "Fold 2026-12-01 (2 commits)\n\nLym-Bolt-Squash: 2026-12-01\n"},
				{"2026-12-02", 1, "2026-12-02T10:00:00Z", "Fold 2026-12-02 (1 commits)\n\nLym-Bolt-Squash: 2026-12-02\n"},
			},
			[]string{"2026-12-06T10:00:00Z"}},
		{"MissedDaysFoldSeparately",
			[]fabriccore.ChainCommit{
				c.folded("2026-11-01T10:00:00Z", "baseline"), c.plain("2026-12-01T10:00:00Z"), c.plain("2026-12-02T10:00:00Z"),
				c.plain("2026-12-03T10:00:00Z"), c.plain("2026-12-09T10:00:00Z"),
			}, 1,
			[]wantGroup{
				{"2026-12-01", 1, "2026-12-01T10:00:00Z", "Fold 2026-12-01 (1 commits)\n\nLym-Bolt-Squash: 2026-12-01\n"},
				{"2026-12-02", 1, "2026-12-02T10:00:00Z", "Fold 2026-12-02 (1 commits)\n\nLym-Bolt-Squash: 2026-12-02\n"},
				{"2026-12-03", 1, "2026-12-03T10:00:00Z", "Fold 2026-12-03 (1 commits)\n\nLym-Bolt-Squash: 2026-12-03\n"},
			},
			[]string{"2026-12-09T10:00:00Z"}},
		{"ACommitDatedBeforeItsPredecessorFoldsWithItsPredecessorsDay",
			[]fabriccore.ChainCommit{
				c.folded("2026-11-01T10:00:00Z", "baseline"), c.plain("2026-12-02T10:00:00Z"), c.plain("2026-12-01T10:00:00Z"),
				c.plain("2026-12-03T10:00:00Z"), c.plain("2026-12-08T10:00:00Z"),
			}, 1,
			[]wantGroup{
				{"2026-12-02", 2, "2026-12-01T10:00:00Z", "Fold 2026-12-02 (2 commits)\n\nLym-Bolt-Squash: 2026-12-02\n"},
				{"2026-12-03", 1, "2026-12-03T10:00:00Z", "Fold 2026-12-03 (1 commits)\n\nLym-Bolt-Squash: 2026-12-03\n"},
			},
			[]string{"2026-12-08T10:00:00Z"}},
		{"AFutureDatedCommitHoldsNothingBack",
			[]fabriccore.ChainCommit{c.plain("2026-11-01T10:00:00Z"), c.plain("2026-11-02T10:00:00Z"), c.plain("2026-12-20T10:00:00Z")}, 0,
			[]wantGroup{{"baseline", 2, "2026-11-02T10:00:00Z", "Fold the board history (2 commits)\n\nLym-Bolt-Squash: baseline\n"}},
			[]string{"2026-12-20T10:00:00Z"}},
		{"NothingToFoldInsideTheWindow",
			[]fabriccore.ChainCommit{c.plain("2026-12-05T10:00:00Z"), c.plain("2026-12-06T10:00:00Z")}, 0,
			nil, []string{"2026-12-05T10:00:00Z", "2026-12-06T10:00:00Z"}},
		{"NothingNewToFoldAfterAFoldedPrefix",
			[]fabriccore.ChainCommit{c.folded("2026-11-01T10:00:00Z", "baseline"), c.plain("2026-12-06T10:00:00Z")}, 1,
			nil, []string{"2026-12-06T10:00:00Z"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			plan := fabriccore.PlanBoltSquash(tt.chain, now)
			if plan.Kept != tt.wantKept {
				t.Errorf("PlanBoltSquash().Kept = %d; want %d", plan.Kept, tt.wantKept)
			}
			squashed := fabriccore.SquashedChain(tt.chain, plan)
			var gotGroups []wantGroup
			for i, group := range plan.Groups {
				gotGroups = append(gotGroups, wantGroup{group.Value, group.Commits, group.Last.SHA, squashed[plan.Kept+i].Message})
			}
			if !slices.Equal(gotGroups, tt.wantGroups) {
				t.Errorf("PlanBoltSquash().Groups = %+v; want %+v", gotGroups, tt.wantGroups)
			}
			var gotRest []string
			for _, commit := range plan.Rest {
				gotRest = append(gotRest, commit.SHA)
			}
			if !slices.Equal(gotRest, tt.wantRest) {
				t.Errorf("PlanBoltSquash().Rest = %v; want %v", gotRest, tt.wantRest)
			}
		})
	}
}

func TestCheckSquashedChain(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	c := squashChains{t}
	withTree := func(commit fabriccore.ChainCommit, tree string) fabriccore.ChainCommit {
		commit.Tree = tree
		return commit
	}
	rest := withTree(c.plain("2026-12-06T10:00:00Z"), "t3")
	rest.CommitterName = "ann"
	// The squashed chain of read is the kept baseline, the commits folding 2026-12-01 and 2026-12-02, and the rest.
	read := []fabriccore.ChainCommit{
		withTree(c.folded("2026-11-01T10:00:00Z", "baseline"), "t0"), withTree(c.plain("2026-12-01T10:00:00Z"), "t1"),
		withTree(c.plain("2026-12-02T10:00:00Z"), "t2"), rest,
	}
	// A commit dated before its predecessor gives a baseline folding both an earlier day than the last commit has.
	skewed := []fabriccore.ChainCommit{
		withTree(c.plain("2026-12-02T10:00:00Z"), "t1"), withTree(c.plain("2026-12-01T10:00:00Z"), "t2"),
		withTree(c.plain("2026-12-08T10:00:00Z"), "t3"),
	}

	tests := []struct {
		name    string
		read    []fabriccore.ChainCommit
		change  func(rebuilt []fabriccore.ChainCommit) []fabriccore.ChainCommit
		wantErr string
		wantIs  error
	}{
		{"AFaithfulRebuildPasses", read, nil, "", nil},
		{"ATipTreeThatDiffersFails", read, func(r []fabriccore.ChainCommit) []fabriccore.ChainCommit { r[3].Tree = "other"; return r },
			`the rebuilt tip holds tree "other"; want "t3"`, nil},
		{"AGroupTreeThatDiffersFails", read, func(r []fabriccore.ChainCommit) []fabriccore.ChainCommit { r[1].Tree = "other"; return r },
			`the commit folding 2026-12-01 holds tree "other"; want "t1"`, nil},
		{"ARestCommitWhoseCommitterDiffersFails", read, func(r []fabriccore.ChainCommit) []fabriccore.ChainCommit { r[3].CommitterName = "bob"; return r },
			`rebuilt commit 3 differs from the read commit "2026-12-06T10:00:00Z" in its committer`, nil},
		{"AKeptPrefixWithAnotherSHAFails", read, func(r []fabriccore.ChainCommit) []fabriccore.ChainCommit { r[0].SHA = "other"; return r },
			`kept commit 0 is "other"; want "2026-11-01T10:00:00Z"`, nil},
		{"AChainOfAnotherLengthFails", read, func(r []fabriccore.ChainCommit) []fabriccore.ChainCommit { return r[:3] },
			"the rebuilt chain holds 3 commits; want 4", nil},
		{"ABaselineDatedBeforeItsLastCommitsDayFails", skewed, nil,
			"the baseline's day 2026-12-01 is before its last commit's day 2026-12-02: a baseline would take an earlier day than its last commit",
			fabriccore.ErrBoltSquashBaselineSkew},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			plan := fabriccore.PlanBoltSquash(tt.read, now)
			rebuilt := fabriccore.SquashedChain(tt.read, plan)
			if tt.change != nil {
				rebuilt = tt.change(rebuilt)
			}
			err := fabriccore.CheckSquashedChain(tt.read, rebuilt, plan, now)
			switch {
			case tt.wantErr == "" && err != nil:
				t.Errorf("CheckSquashedChain() = %v; want nil", err)
			case tt.wantErr != "" && (err == nil || err.Error() != tt.wantErr):
				t.Errorf("CheckSquashedChain() = %v; want %q", err, tt.wantErr)
			case tt.wantIs != nil && !errors.Is(err, tt.wantIs):
				t.Errorf("CheckSquashedChain() = %v; want it to wrap %v", err, tt.wantIs)
			}
		})
	}
}

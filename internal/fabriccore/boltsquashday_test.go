// boltsquashday_test.go tests the effective days of the board branch's chain and the reading of its squash trailer.

package fabriccore_test

import (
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

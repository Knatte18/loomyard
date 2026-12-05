// usagehistory_test.go pins the session history: what it keeps per key and the expected session time it gives.

package shedrun

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestExpectedSessionTime pins the expected session time read from spans added to the history.
// It is the median of the key's spans, given only from usageHistoryMinimum spans on.
// Spans of another recipe, profile, row or role never count, and only the newest spans of a key are kept.
func TestExpectedSessionTime(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	start := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	key := SessionKey{Recipe: "darn", Profile: "solid", Row: "Darn-Write", Role: "writer"}
	// span returns a span of key that started after past start and ran length.
	span := func(key SessionKey, after, length time.Duration) SessionSpan {
		started := start.Add(after)
		return SessionSpan{Recipe: key.Recipe, Profile: key.Profile, Row: key.Row, Role: key.Role, Started: started, Ended: started.Add(length)}
	}
	otherRole, otherProfile := key, key
	otherRole.Role, otherProfile.Profile = "fixer", "fast"
	tests := []struct {
		name  string
		spans []SessionSpan
		// existing is the content of a history file that holds before the spans are added; nil for none.
		existing []byte
		// wantTime is the expected time of key; wantKnown is false when the history gives none.
		wantTime  time.Duration
		wantKnown bool
	}{
		{name: "AnAbsentHistoryGivesNone"},
		{
			name:  "TwoSpansAreTooFew",
			spans: []SessionSpan{span(key, 0, 10*time.Minute), span(key, time.Hour, 20*time.Minute)},
		},
		{
			name:      "ThreeSpansGiveTheirMedian",
			spans:     []SessionSpan{span(key, 0, 10*time.Minute), span(key, time.Hour, 50*time.Minute), span(key, 2*time.Hour, 20*time.Minute)},
			wantTime:  20 * time.Minute,
			wantKnown: true,
		},
		{
			name:      "AHistoryThatDoesNotDecodeIsStartedAnewByTheNextSpans",
			existing:  []byte("{"),
			spans:     []SessionSpan{span(key, 0, 10*time.Minute), span(key, time.Hour, 50*time.Minute), span(key, 2*time.Hour, 20*time.Minute)},
			wantTime:  20 * time.Minute,
			wantKnown: true,
		},
		{
			name: "FourSpansGiveTheMeanOfTheMiddleTwo",
			spans: []SessionSpan{
				span(key, 0, 10*time.Minute), span(key, time.Hour, 50*time.Minute), span(key, 2*time.Hour, 20*time.Minute), span(key, 3*time.Hour, 30*time.Minute),
			},
			wantTime: 25 * time.Minute, wantKnown: true,
		},
		{
			name: "SpansOfAnotherRoleOrProfileNeverCount",
			spans: []SessionSpan{
				span(key, 0, 10*time.Minute), span(key, time.Hour, 20*time.Minute), span(otherRole, 2*time.Hour, time.Hour), span(otherProfile, 3*time.Hour, time.Hour),
			},
		},
		{
			// Eleven older spans of two hours would make the median two hours, were they kept beside the ten newer ones.
			name: "OnlyTheTenNewestSpansOfAKeyAreKept",
			spans: func() []SessionSpan {
				var spans []SessionSpan
				for i := range 11 {
					spans = append(spans, span(key, time.Duration(i)*time.Minute, 2*time.Hour))
				}
				for i := range 10 {
					spans = append(spans, span(key, time.Duration(5+i)*time.Hour, 15*time.Minute))
				}
				return spans
			}(),
			wantTime: 15 * time.Minute, wantKnown: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			path := filepath.Join(t.TempDir(), UsageHistoryFileName)
			if tt.existing != nil {
				if err := os.WriteFile(path, tt.existing, 0o644); err != nil {
					t.Fatalf("write %s: %v", path, err)
				}
			}
			for _, held := range tt.spans {
				if err := AppendSessionSpan(path, held); err != nil {
					t.Fatalf("AppendSessionSpan() error: %v", err)
				}
			}

			got, known, err := ExpectedSessionTime(path, key)
			if err != nil || got != tt.wantTime || known != tt.wantKnown {
				t.Errorf("ExpectedSessionTime() = %v, %v, %v; want %v, %v, nil", got, known, err, tt.wantTime, tt.wantKnown)
			}
		})
	}

	t.Run("AHistoryThatDoesNotDecodeIsNamed", func(t *testing.T) {
		t.Parallel()

		path := filepath.Join(t.TempDir(), UsageHistoryFileName)
		if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
		if _, _, err := ExpectedSessionTime(path, key); err == nil || !strings.Contains(err.Error(), path) {
			t.Errorf("ExpectedSessionTime() error = %v; want one naming %s", err, path)
		}
	})
}

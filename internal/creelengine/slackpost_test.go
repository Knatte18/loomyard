// slackpost_test.go pins the opening words a Slack post names its board entry by.

package creelengine

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestOpeningSlug(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		body string
		want string
	}{
		{"KnockOff", "[operator] knock-off fix-login Build/3: the gate failed", "fix-login"},
		{"KnockOffUnkeyed", "[operator] knock-off fix-login: scope change", "fix-login"},
		{"Held", "[operator] held fix-login: waits for you", "fix-login"},
		{"Released", "[operator] released fix-login: bundles B1, B2", "fix-login"},
		{"MergeReady", "[operator] merge ready fix-login: https://example/pr/1", "fix-login"},
		{"SplitReady", "[operator] split ready fix-login: attach", "fix-login"},
		{"SlugOnFirstLine", "[operator] merge ready fix-login\nsecond line", "fix-login"},
		{"NoMarker", "knock-off fix-login", ""},
		{"UnknownKind", "[operator] question fix-login", ""},
		{"KindWithoutSlug", "[operator] merge ready", ""},
		{"HalfPhrase", "[operator] merge fix-login", ""},
		{"Empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := openingSlug(tt.body); got != tt.want {
				t.Errorf("openingSlug(%q) = %q; want %q", tt.body, got, tt.want)
			}
		})
	}
}

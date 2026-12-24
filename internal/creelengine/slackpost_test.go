// `slackpost_test.go` pins the knock-off header a post to the operator opens with, and the slug a Slack post's event names.

package creelengine

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestParseKnockOffHeader(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name   string
		text   string
		want   KnockOffHeader
		wantOK bool
	}{
		{"KnockOff", "[operator] knock-off fix-login Build/3: the gate failed", KnockOffHeader{Kind: "knock-off", Slug: "fix-login", Key: "Build/3"}, true},
		{"KnockOffUnkeyed", "[operator] knock-off fix-login: scope change", KnockOffHeader{Kind: "knock-off", Slug: "fix-login"}, true},
		{"Legacy", "[operator] severe halt fix-login Build/3: halted", KnockOffHeader{Kind: "severe halt", Slug: "fix-login", Key: "Build/3"}, true},
		{"Held", "[operator] held fix-login: waits for you", KnockOffHeader{Kind: "held", Slug: "fix-login"}, true},
		{"HeldTakesNoKey", "[operator] held fix-login because of the gate", KnockOffHeader{Kind: "held", Slug: "fix-login"}, true},
		{"MergeReady", "[operator] merge ready fix-login: https://example/pr/1", KnockOffHeader{Kind: "merge ready", Slug: "fix-login"}, true},
		{"SplitReady", "[operator] split ready fix-login: attach", KnockOffHeader{Kind: "split ready", Slug: "fix-login"}, true},
		{"SlugOnFirstLine", "[operator] merge ready fix-login\nsecond line", KnockOffHeader{Kind: "merge ready", Slug: "fix-login"}, true},
		{"SlackMention", "<@U0OPERATOR> [operator] held fix-login: waits", KnockOffHeader{Kind: "held", Slug: "fix-login"}, true},
		{"SlackEscapes", "[operator] knock-off fix-login Build/3: a &lt;tag&gt; &amp; more", KnockOffHeader{Kind: "knock-off", Slug: "fix-login", Key: "Build/3"}, true},
		{"NoMarker", "knock-off fix-login", KnockOffHeader{}, false},
		{"UnknownKind", "[operator] question fix-login", KnockOffHeader{}, false},
		{"KindWithoutSlug", "[operator] merge ready", KnockOffHeader{}, false},
		{"ColonBeforeSlug", "[operator] held : fix-login", KnockOffHeader{}, false},
		{"HalfPhrase", "[operator] merge fix-login", KnockOffHeader{}, false},
		{"Empty", "", KnockOffHeader{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := ParseKnockOffHeader(tt.text)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("ParseKnockOffHeader(%q) = %+v, %v; want %+v, %v", tt.text, got, ok, tt.want, tt.wantOK)
			}
			if slug := openingSlug(tt.text); slug != tt.want.Slug {
				t.Errorf("openingSlug(%q) = %q; want %q", tt.text, slug, tt.want.Slug)
			}
		})
	}
}

// swap_test.go covers which occurrences of a word are swapped, named or passed over.

package rewriteengine_test

import (
	"reflect"
	"regexp"
	"testing"

	"github.com/Knatte18/loomyard/internal/rewriteengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSwapKeepsCaseAndNamesDoubtfulPlaces(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	place := func(line int, text string) []rewriteengine.Place {
		return []rewriteengine.Place{{Line: line, Text: text}}
	}
	tests := []struct {
		name, from, before, want string
		doubtful, skipped        []rewriteengine.Place
	}{
		{name: "Cases", from: "host", before: "host Host HOST", want: "pair Pair PAIR"},
		{name: "Identifiers", from: "Host", before: "hostPath HostPath HOST_PATH myHost my_host httpHOST host2 $HOST", want: "pairPath PairPath PAIR_PATH myPair my_pair httpPAIR pair2 $PAIR"},
		{name: "Prose", from: "host", before: "**host**, \"host\" and pair\r\nhost\n", want: "**pair**, \"pair\" and pair\r\npair\n"},
		{name: "InsideAnotherWord", from: "host", before: "ghost localhost GHOST åhost ghost名", want: "ghost localhost GHOST åhost ghost名"},
		{name: "FollowedByLowercase", from: "host", before: "host\r\na hostname\r\n", want: "pair\r\na hostname\r\n", doubtful: place(2, "a hostname")},
		{name: "FollowedByOtherAlphabetLetter", from: "host", before: "hostå", want: "hostå", doubtful: place(1, "hostå")},
		{name: "CapitalisedFollowedByLowercase", from: "host", before: "myHosts", want: "myHosts", doubtful: place(1, "myHosts")},
		{name: "UppercaseFollowedByUppercase", from: "host", before: "HOSTS", want: "HOSTS", doubtful: place(1, "HOSTS")},
		{name: "MixedCase", from: "host", before: "hOst", want: "hOst", doubtful: place(1, "hOst")},
		{name: "AfterDigit", from: "host", before: "2host", want: "2host", doubtful: place(1, "2host")},
		{name: "Skipped", from: "host", before: "a hosting pane, host\nhost\n", want: "a hosting pane, host\npair\n", skipped: append(place(1, "a hosting pane, host"), place(1, "a hosting pane, host")...)},
		{name: "OneLetter", from: "x", before: "x X MAX", want: "pair X MAX", doubtful: place(1, "x X MAX")},
		{name: "FollowedByMoreDigits", from: "v1", before: "v1 v12", want: "pair v12", doubtful: place(1, "v1 v12")},
		{name: "NextToMarkOrCaselessLetter", from: "host", before: "host名\n在host\ne\u0301host", want: "host名\n在host\ne\u0301host",
			doubtful: []rewriteengine.Place{{Line: 1, Text: "host名"}, {Line: 2, Text: "在host"}, {Line: 3, Text: "e\u0301host"}}},
		{name: "AfterEscape", from: "host", before: `\nhost`, want: `\nhost`, doubtful: place(1, `\nhost`)},
		{name: "LongerInLowercase", from: "host", before: "\u0130\u0130\u0130\u0130\u0130 host", want: "\u0130\u0130\u0130\u0130\u0130 pair"},
		{name: "ShorterInLowercase", from: "kart", before: "\u212a\u212a kart \u212aart", want: "\u212a\u212a pair \u212aart", doubtful: place(1, "\u212a\u212a kart \u212aart")},
		{name: "OtherAlphabet", from: "øre", before: "øre Øre ØRE", want: "pair Pair PAIR"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			swap, err := rewriteengine.NewSwap(tt.from, "pair", []*regexp.Regexp{regexp.MustCompile("hosting pane")})
			if err != nil {
				t.Fatal(err)
			}
			want := rewriteengine.TextEdit{Text: tt.want, Doubtful: tt.doubtful, Skipped: tt.skipped}
			if got := swap(tt.before); !reflect.DeepEqual(got, want) {
				t.Errorf("swap of %q in %q = %+v; want %+v", tt.from, tt.before, got, want)
			}
		})
	}
}

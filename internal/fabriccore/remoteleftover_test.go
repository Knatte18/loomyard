// remoteleftover_test.go tests the judgement of an origin branch left under a new pair's slug.

package fabriccore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRemoteLeftover(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	yes, no := true, false
	const tip = "aaa"
	tags := map[string]string{"archive/pair/1": "bbb", "archive/pair/2": "ccc"}

	weft := []struct {
		name  string
		facts fabriccore.WeftLeftoverFacts
		want  fabriccore.WeftLeftoverVerdict
	}{
		{"OriginAbsent", fabriccore.WeftLeftoverFacts{}, fabriccore.WeftLeftoverVerdict{OriginAbsent: true}},
		{"OriginAbsentWithLocalBranch", fabriccore.WeftLeftoverFacts{LocalExists: true},
			fabriccore.WeftLeftoverVerdict{Live: true, OriginAbsent: true}},
		{"LocalAsksOriginBehind", fabriccore.WeftLeftoverFacts{LocalExists: true, OriginTip: tip},
			fabriccore.WeftLeftoverVerdict{Next: fabriccore.WeftFactOriginBehindLocal}},
		{"OriginBehindLocalNeedsNothing", fabriccore.WeftLeftoverFacts{LocalExists: true, OriginTip: tip, OriginBehindLocal: &yes},
			fabriccore.WeftLeftoverVerdict{Live: true}},
		{"AsksLocalBehind", fabriccore.WeftLeftoverFacts{LocalExists: true, OriginTip: tip, OriginBehindLocal: &no},
			fabriccore.WeftLeftoverVerdict{Next: fabriccore.WeftFactLocalBehindOrigin}},
		{"LocalBehindFastForwards", fabriccore.WeftLeftoverFacts{LocalExists: true, OriginTip: tip, OriginBehindLocal: &no, LocalBehindOrigin: &yes},
			fabriccore.WeftLeftoverVerdict{Live: true, FastForwardTo: tip}},
		{"Diverged", fabriccore.WeftLeftoverFacts{LocalExists: true, OriginTip: tip, OriginBehindLocal: &no, LocalBehindOrigin: &no},
			fabriccore.WeftLeftoverVerdict{Diverged: true}},
		{"TagOnTheTipCovers", fabriccore.WeftLeftoverFacts{OriginTip: "ccc", Tags: tags},
			fabriccore.WeftLeftoverVerdict{Tip: "ccc", Tag: "archive/pair/2"}},
		{"NoTagIsLive", fabriccore.WeftLeftoverFacts{OriginTip: tip}, fabriccore.WeftLeftoverVerdict{Live: true}},
		{"AsksTheFirstTagsCover", fabriccore.WeftLeftoverFacts{OriginTip: tip, Tags: tags},
			fabriccore.WeftLeftoverVerdict{Next: fabriccore.WeftFactTagCovers, NextTag: "archive/pair/1"}},
		{"AsksTheNextTagsCover",
			fabriccore.WeftLeftoverFacts{OriginTip: tip, Tags: tags, TagCovers: map[string]*bool{"archive/pair/1": &no}},
			fabriccore.WeftLeftoverVerdict{Next: fabriccore.WeftFactTagCovers, NextTag: "archive/pair/2"}},
		{"CoveringTagIsReplaceable",
			fabriccore.WeftLeftoverFacts{OriginTip: tip, Tags: tags, TagCovers: map[string]*bool{"archive/pair/1": &yes}},
			fabriccore.WeftLeftoverVerdict{Tip: tip, Tag: "archive/pair/1"}},
		{"NoCoveringTagIsLive",
			fabriccore.WeftLeftoverFacts{OriginTip: tip, Tags: tags, TagCovers: map[string]*bool{"archive/pair/1": &no, "archive/pair/2": &no}},
			fabriccore.WeftLeftoverVerdict{Live: true}},
	}
	for _, tt := range weft {
		t.Run("Records_"+tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.JudgeWeftLeftover(tt.facts); got != tt.want {
				t.Errorf("JudgeWeftLeftover(%+v) = %+v; want %+v", tt.facts, got, tt.want)
			}
		})
	}

	warp := []struct {
		name                             string
		tip                              string
		live, fromOrigin, ancestorOfHead bool
		wantAdopt                        string
		wantOnOrigin                     bool
		wantRefused                      bool
	}{
		{"Absent", "", true, false, false, "", false, false},
		{"LiveAdopts", tip, true, false, false, tip, true, false},
		{"NamedOriginBranchAdopts", tip, false, true, false, tip, true, false},
		{"AncestorOfBaseForks", tip, false, false, true, "", true, false},
		{"LeftoverRefused", tip, false, false, false, "", true, true},
	}
	for _, tt := range warp {
		t.Run("Code_"+tt.name, func(t *testing.T) {
			t.Parallel()
			adopt, onOrigin, refused := fabriccore.JudgeWarpLeftover(tt.tip, tt.live, tt.fromOrigin, tt.ancestorOfHead)
			if adopt != tt.wantAdopt || onOrigin != tt.wantOnOrigin || refused != tt.wantRefused {
				t.Errorf("JudgeWarpLeftover(%q, %v, %v, %v) = (%q, %v, %v); want (%q, %v, %v)",
					tt.tip, tt.live, tt.fromOrigin, tt.ancestorOfHead, adopt, onOrigin, refused, tt.wantAdopt, tt.wantOnOrigin, tt.wantRefused)
			}
		})
	}
}

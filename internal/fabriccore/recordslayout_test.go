// recordslayout_test.go tests the rules of the one-repository layout and of the probes made before any hub exists.

package fabriccore_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRecordsLayoutRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("RecordsNamespaceOf", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name      string
			refspecs  []string
			wantHeads string
			wantTags  string
			wantFound bool
		}{
			{"Namespaced", []string{"+refs/lym/heads/*:refs/remotes/origin/*"}, "refs/lym/heads/", "refs/lym/tags/", true},
			{"GitDefault", []string{"+refs/heads/*:refs/remotes/origin/*"}, "", "", false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				heads, tags, found := fabriccore.RecordsNamespaceOf(tt.refspecs)
				if heads != tt.wantHeads || tags != tt.wantTags || found != tt.wantFound {
					t.Errorf("RecordsNamespaceOf(%q) = (%q, %q, %v); want (%q, %q, %v)", tt.refspecs, heads, tags, found, tt.wantHeads, tt.wantTags, tt.wantFound)
				}
			})
		}
	})

	t.Run("RecordsStoreClaim", func(t *testing.T) {
		t.Parallel()
		primeKey := "lym.primerecordsbranch"
		tests := []struct {
			name     string
			settings []fabriccore.ConfigSetting
			want     string
		}{
			{"PrimeKey", []fabriccore.ConfigSetting{{Key: primeKey, Value: "main-weft"}}, fabriclayout.PrimeRecordsBranchKey + " main-weft"},
			{"PushRefspec", []fabriccore.ConfigSetting{{Key: "remote.origin.push", Value: "refs/heads/*:refs/lym/heads/*"}}, "the push refspec refs/heads/*:refs/lym/heads/*"},
			{"BranchMerge", []fabriccore.ConfigSetting{{Key: "branch.main.merge", Value: "refs/lym/heads/main"}}, "the upstream setting branch.main.merge refs/lym/heads/main"},
			{"NoClaim", []fabriccore.ConfigSetting{
				{Key: primeKey},
				{Key: "remote.origin.push", Value: "refs/heads/*:refs/heads/*"},
				{Key: "branch.main.merge", Value: "refs/heads/main"},
			}, ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := fabriccore.RecordsStoreClaim(tt.settings, "remote.origin.push"); got != tt.want {
					t.Errorf("RecordsStoreClaim(%v) = %q; want %q", tt.settings, got, tt.want)
				}
			})
		}
	})

	t.Run("OriginLayoutOf", func(t *testing.T) {
		t.Parallel()
		advertised := map[string]string{
			"HEAD":                    "a1",
			"refs/heads/old-board":    "b2",
			"refs/lym/heads/main":     "c3",
			"refs/lym/heads/run-weft": "d4",
			"refs/lym/tags/archive/x": "e5",
		}
		got := fabriccore.OriginLayoutOf("refs/heads/trunk", advertised, "refs/heads/old-board")
		wantHeads := map[string]string{"main": "c3", "run-weft": "d4"}
		if got.DefaultBranch != "trunk" || got.BoardTip != "c3" || !maps.Equal(got.Heads, wantHeads) || !got.LegacyBolt || got.LegacyBranch != "old-board" {
			t.Errorf("OriginLayoutOf() = %+v; want default trunk, board tip c3, heads %v and the legacy branch old-board standing", got, wantHeads)
		}
	})

	t.Run("OneURLCloneRefusal", func(t *testing.T) {
		t.Parallel()
		base := fabriccore.OriginLayout{DefaultBranch: "trunk", LegacyBranch: "old-board", AnchorFile: ".marker", LymDir: "_dir"}
		legacy := base
		legacy.LegacyBolt = true
		recordsNoBoard := base
		recordsNoBoard.Heads = map[string]string{"run-weft": "d4"}
		boarded := recordsNoBoard
		boarded.BoardTip = "c3"
		legacyWords := "u holds the branch old-board, the layout of an earlier one-repository hub; " +
			"way forward: delete old-board on origin and remove .marker and _dir from the code branches, then clone again"
		tests := []struct {
			name       string
			layout     fabriccore.OriginLayout
			singleRepo bool
			probe      *fabriccore.CodeRootProbe
			// want is a part of the refusal, empty for none.
			want          string
			wantNeedProbe bool
		}{
			{"LegacyBranch", legacy, false, nil, legacyWords, false},
			{"StoppedSeed", recordsNoBoard, false, nil, "a one-repository seed stopped before its board landed", false},
			{"JoinOfABoard", boarded, false, nil, "", false},
			{"SeedOverABoard", boarded, true, nil, "already holds a one-repository hub's board", false},
			{"SeedAsksForTheRoot", recordsNoBoard, true, nil, "", true},
			{"SeedOfARecordsRepository", base, true, &fabriccore.CodeRootProbe{BindingFound: true, RecordsFound: true}, "it is a records repository", false},
			{"SeedOverTheEarlierLayout", base, true, &fabriccore.CodeRootProbe{RecordsFound: true}, legacyWords, false},
			{"SeedOfACleanRoot", base, true, &fabriccore.CodeRootProbe{}, "", false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				opts := fabriclayout.CloneOptions{WeftURL: "u", SingleRepo: tt.singleRepo}
				refusal, needProbe := fabriccore.OneURLCloneRefusal(tt.layout, opts, tt.probe)
				if (refusal == "") != (tt.want == "") || !strings.Contains(refusal, tt.want) || needProbe != tt.wantNeedProbe {
					t.Errorf("OneURLCloneRefusal() = (%q, %v); want (%q, %v)", refusal, needProbe, tt.want, tt.wantNeedProbe)
				}
			})
		}
	})

	t.Run("WeftProbeVerdict", func(t *testing.T) {
		t.Parallel()
		type judgment struct {
			bindingFound, looksLikeRecords, anchorFound bool
			binding                                     string
		}
		tests := []struct {
			name string
			// facts is what the candidate holds, every read of it made.
			facts fabriccore.WeftProbeFacts
			want  judgment
		}{
			{"Unborn", fabriccore.WeftProbeFacts{Unborn: true}, judgment{looksLikeRecords: true}},
			{"BindingFound", fabriccore.WeftProbeFacts{Binding: "url\n"}, judgment{bindingFound: true, binding: "url"}},
			{"AnchorAtHead", fabriccore.WeftProbeFacts{AnchorAtHead: true}, judgment{looksLikeRecords: true, anchorFound: true}},
			{"BlankBindingFallsThroughToTheAnchorOnMain", fabriccore.WeftProbeFacts{AnchorOnMain: true, Binding: " \n"},
				judgment{looksLikeRecords: true, anchorFound: true}},
			{"SupersededMarker", fabriccore.WeftProbeFacts{Superseded: true}, judgment{looksLikeRecords: true, anchorFound: true}},
			{"NoEvidence", fabriccore.WeftProbeFacts{}, judgment{}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				facts := tt.facts
				facts.UnbornRead, facts.ShortnameRead, facts.AnchorRead, facts.MainAnchorRead = true, true, true, true
				facts.BindingRead, facts.SupersededRead = true, true
				verdict, next := fabriccore.WeftProbeVerdict(facts)
				got := judgment{verdict.BindingFound, verdict.LooksLikeRecords, verdict.AnchorFound, verdict.Binding}
				if next != "" || got != tt.want {
					t.Errorf("WeftProbeVerdict(%+v) = (%+v, %q); want (%+v, \"\")", facts, got, next, tt.want)
				}
			})
		}
	})
}

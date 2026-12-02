// recordslayout_test.go tests the rules of the one-repository layout and of the probes made before any hub exists.

package fabriccore_test

import (
	"maps"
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
			{"Namespaced", []string{"refs/lym/heads/*:refs/remotes/origin/*"}, "refs/lym/heads/", "refs/lym/tags/", true},
			{"ForcedNamespaced", []string{"+refs/lym/heads/*:refs/remotes/origin/*"}, "refs/lym/heads/", "refs/lym/tags/", true},
			{"GitDefault", []string{"+refs/heads/*:refs/remotes/origin/*"}, "", "", false},
			{"None", nil, "", "", false},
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

	t.Run("RecordsLayoutMessage", func(t *testing.T) {
		t.Parallel()
		restore := "`git -C /r config --replace-all remote.origin.fetch '+refs/lym/heads/*:refs/remotes/origin/*'` and " +
			"`git -C /r config --add remote.origin.fetch '+refs/lym/tags/*:refs/tags/*'`"
		tests := []struct {
			name          string
			originMissing bool
			want          string
		}{
			{"FetchRefspecMissing", false, "fabricengine: the repository at /r holds a claim, so it is a one-repository records store, " +
				"but no origin fetch refspec maps refs/lym/heads/; way forward: restore its fetch refspecs with " + restore},
			{"OriginMissing", true, "fabricengine: the repository at /r holds a claim, so it is a one-repository records store, but it has no origin remote; " +
				"way forward: add it with `git -C /r remote add --no-tags origin <code-url>`, restore its fetch refspecs with " + restore +
				", and its push refspecs `refs/heads/*:refs/lym/heads/*` and `refs/tags/*:refs/lym/tags/*`"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := fabriccore.RecordsLayoutMessage("/r", "a claim", "origin", tt.originMissing); got != tt.want {
					t.Errorf("RecordsLayoutMessage(originMissing %v) = %q; want %q", tt.originMissing, got, tt.want)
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
		empty := fabriccore.OriginLayoutOf("", nil, "refs/heads/old-board")
		if empty.DefaultBranch != "" || empty.BoardTip != "" || len(empty.Heads) != 0 || empty.LegacyBolt {
			t.Errorf("OriginLayoutOf(\"\", nil) = %+v; want an empty layout", empty)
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
			name          string
			layout        fabriccore.OriginLayout
			singleRepo    bool
			probe         *fabriccore.CodeRootProbe
			want          string
			wantNeedProbe bool
		}{
			{"LegacyBranchOnAJoin", legacy, false, nil, legacyWords, false},
			{"LegacyBranchOnASeed", legacy, true, nil, legacyWords, false},
			{"StoppedSeed", recordsNoBoard, false, nil, "u holds records under refs/lym/ and no board, so a one-repository seed stopped before its board landed; " +
				"way forward: run `lym fabric clone --single-repo --shortname <shortname> u` to seed it", false},
			{"JoinOfABoard", boarded, false, nil, "", false},
			{"JoinOfAnEmptyOrigin", base, false, nil, "", false},
			{"SeedOverABoard", boarded, true, nil, "u already holds a one-repository hub's board under refs/lym/; " +
				"way forward: run the same clone without --single-repo to join it", false},
			{"SeedAsksForTheRoot", recordsNoBoard, true, nil, "", true},
			{"SeedOfARecordsRepository", base, true, &fabriccore.CodeRootProbe{BindingFound: true, RecordsFound: true},
				"u holds .lym-warp on its default branch trunk, so it is a records repository; " +
					"way forward: make a two-repository hub with `lym fabric clone <records-url> <code-url>`", false},
			{"SeedOverTheEarlierLayout", base, true, &fabriccore.CodeRootProbe{RecordsFound: true}, legacyWords, false},
			{"SeedOfACleanRoot", base, true, &fabriccore.CodeRootProbe{}, "", false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				opts := fabriclayout.CloneOptions{WeftURL: "u", SingleRepo: tt.singleRepo}
				refusal, needProbe := fabriccore.OneURLCloneRefusal(tt.layout, opts, tt.probe)
				if refusal != tt.want || needProbe != tt.wantNeedProbe {
					t.Errorf("OneURLCloneRefusal() = (%q, %v); want (%q, %v)", refusal, needProbe, tt.want, tt.wantNeedProbe)
				}
			})
		}
	})

	t.Run("WeftProbeVerdict", func(t *testing.T) {
		t.Parallel()
		// Each step is the facts read so far: the next read is named before it, and the case ends on its verdict.
		type judgment struct {
			bindingFound, looksLikeRecords, anchorFound bool
			binding                                     string
		}
		born := func(facts *fabriccore.WeftProbeFacts) { facts.UnbornRead = true }
		shortname := func(facts *fabriccore.WeftProbeFacts) { facts.ShortnameRead = true }
		anchorAtHead := func(held bool) func(*fabriccore.WeftProbeFacts) {
			return func(facts *fabriccore.WeftProbeFacts) { facts.AnchorRead, facts.AnchorAtHead = true, held }
		}
		anchorOnMain := func(held bool) func(*fabriccore.WeftProbeFacts) {
			return func(facts *fabriccore.WeftProbeFacts) { facts.MainAnchorRead, facts.AnchorOnMain = true, held }
		}
		binding := func(value string) func(*fabriccore.WeftProbeFacts) {
			return func(facts *fabriccore.WeftProbeFacts) { facts.BindingRead, facts.Binding = true, value }
		}
		superseded := func(held bool) func(*fabriccore.WeftProbeFacts) {
			return func(facts *fabriccore.WeftProbeFacts) { facts.SupersededRead, facts.Superseded = true, held }
		}
		type step struct {
			wantNext fabriccore.Field
			read     func(*fabriccore.WeftProbeFacts)
		}
		unbornStep := step{fabriccore.FieldProbeUnborn, born}
		shortnameStep := step{fabriccore.FieldProbeShortname, shortname}
		tests := []struct {
			name  string
			steps []step
			want  judgment
		}{
			{"Unborn", []step{
				{fabriccore.FieldProbeUnborn, func(facts *fabriccore.WeftProbeFacts) { facts.UnbornRead, facts.Unborn = true, true }},
			}, judgment{looksLikeRecords: true}},
			{"BindingFound", []step{
				unbornStep, shortnameStep,
				{fabriccore.FieldProbeAnchor, anchorAtHead(false)},
				{fabriccore.FieldProbeMainAnchor, anchorOnMain(false)},
				{fabriccore.FieldProbeBinding, binding("url\n")},
			}, judgment{bindingFound: true, binding: "url"}},
			{"AnchorAtHeadReadsNoMainBranch", []step{
				unbornStep, shortnameStep,
				{fabriccore.FieldProbeAnchor, anchorAtHead(true)},
				{fabriccore.FieldProbeBinding, binding("")},
			}, judgment{looksLikeRecords: true, anchorFound: true}},
			{"BlankBindingFallsThroughToTheAnchorOnMain", []step{
				unbornStep, shortnameStep,
				{fabriccore.FieldProbeAnchor, anchorAtHead(false)},
				{fabriccore.FieldProbeMainAnchor, anchorOnMain(true)},
				{fabriccore.FieldProbeBinding, binding(" \n")},
			}, judgment{looksLikeRecords: true, anchorFound: true}},
			{"SupersededMarker", []step{
				unbornStep, shortnameStep,
				{fabriccore.FieldProbeAnchor, anchorAtHead(false)},
				{fabriccore.FieldProbeMainAnchor, anchorOnMain(false)},
				{fabriccore.FieldProbeBinding, binding("")},
				{fabriccore.FieldProbeSuperseded, superseded(true)},
			}, judgment{looksLikeRecords: true, anchorFound: true}},
			{"NoEvidence", []step{
				unbornStep, shortnameStep,
				{fabriccore.FieldProbeAnchor, anchorAtHead(false)},
				{fabriccore.FieldProbeMainAnchor, anchorOnMain(false)},
				{fabriccore.FieldProbeBinding, binding("")},
				{fabriccore.FieldProbeSuperseded, superseded(false)},
			}, judgment{}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				var facts fabriccore.WeftProbeFacts
				for _, s := range tt.steps {
					if _, next := fabriccore.WeftProbeVerdict(facts); next != s.wantNext {
						t.Fatalf("WeftProbeVerdict(%+v) next = %q; want %q", facts, next, s.wantNext)
					}
					s.read(&facts)
				}
				verdict, next := fabriccore.WeftProbeVerdict(facts)
				got := judgment{verdict.BindingFound, verdict.LooksLikeRecords, verdict.AnchorFound, verdict.Binding}
				if next != "" || got != tt.want {
					t.Errorf("WeftProbeVerdict(%+v) = (%+v, %q); want (%+v, \"\")", facts, got, next, tt.want)
				}
			})
		}
	})
}

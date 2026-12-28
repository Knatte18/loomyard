// pairbranch_test.go tests the pair branch names and the flow that reads which branch a pair stands on.

package fabriccore_test

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestPairBranchFlow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		slug     = "pt"
		prefixed = "me/pt"
		other    = "them/pt"
		local    = fabriccore.PairBranchLocal
		orOrigin = fabriccore.PairBranchOrOrigin
		taskOnly = fabriccore.PairBranchTaskOnOrigin
		originly = fabriccore.PairBranchOriginOnly
	)
	localFields := []fabriccore.Field{
		fabriccore.FieldPairTaskWorktree, fabriccore.FieldPairRecordsWorktree, fabriccore.FieldPairLocalBranches,
	}
	allFields := append(append([]fabriccore.Field{}, localFields...),
		fabriccore.FieldPairOriginTask, fabriccore.FieldPairOriginRecords, fabriccore.FieldPairOtherPrefix)

	// at builds the snapshot of a read in mode that has read the fields and found what change sets.
	at := func(mode fabriccore.PairBranchMode, fields []fabriccore.Field, change func(*fabriccore.PairBranchFacts)) fabriccore.Snapshot {
		facts := fabriccore.PairBranchFacts{Mode: mode, Prefix: "me/", Slug: slug, Read: map[fabriccore.Field]bool{}}
		for _, field := range fields {
			facts.Read[field] = true
		}
		if change != nil {
			change(&facts)
		}
		return fabriccore.Snapshot{PairBranch: facts}
	}
	askLocal := func(field fabriccore.Field) fabriccore.Answer { return read(fabriccore.PhasePreLock, field) }
	askOrigin := func(field fabriccore.Field) fabriccore.Answer { return read(fabriccore.PhaseOrigin, field) }
	done := fabriccore.Answer{}

	type verdict struct {
		branch    string
		found     bool
		ambiguous []string
	}
	verdictOf := func(s fabriccore.Snapshot) verdict {
		branch, found, ambiguous := fabriccore.PairBranchVerdict(s)
		return verdict{branch, found, ambiguous}
	}
	checkFlowEnds(t, fabriccore.PairBranchRule, verdictOf, []flowEndRow[verdict]{
		{"ATaskWorktreeOnABranchWithRecordsAnswers", at(local, localFields[:1], func(f *fabriccore.PairBranchFacts) {
			f.TaskWorktreeBranch, f.TaskWorktreeHasRecords = other, true
		}), done, verdict{branch: other, found: true}},
		{"ATaskWorktreeOnAnUnrelatedBranchIsReadOn", at(local, localFields[:1], func(f *fabriccore.PairBranchFacts) {
			f.TaskWorktreeBranch = "elsewhere"
		}), askLocal(fabriccore.FieldPairRecordsWorktree), verdict{}},
		{"ARecordsWorktreeWithALocalCodeBranchAnswers", at(local, localFields[:2], func(f *fabriccore.PairBranchFacts) {
			f.RecordsWorktreeCodeBranch, f.RecordsWorktreeCodeBranchExists = other, true
		}), done, verdict{branch: other, found: true}},
		{"ARecordsWorktreeOnAnUnrelatedBranchIsReadOn", at(local, localFields[:2], func(f *fabriccore.PairBranchFacts) {
			f.RecordsWorktreeCodeBranch = "elsewhere"
		}), askLocal(fabriccore.FieldPairLocalBranches), verdict{}},
		{"ALocalNameAnswers", at(orOrigin, localFields, func(f *fabriccore.PairBranchFacts) { f.LocalName = slug }), done,
			verdict{branch: slug, found: true}},
		{"TheLocalModeEndsOnThePrefixedName", at(local, localFields, nil), done, verdict{branch: prefixed}},
		{"AnOriginTaskBranchAnswers", at(orOrigin, allFields[:4], func(f *fabriccore.PairBranchFacts) { f.OriginTaskName = slug }), done,
			verdict{branch: slug, found: true}},
		{"AnOriginRecordsBranchAnswers", at(orOrigin, allFields[:5], func(f *fabriccore.PairBranchFacts) { f.OriginRecordsName = prefixed }), done,
			verdict{branch: prefixed, found: true}},
		{"OneOtherPrefixBranchWithRecordsAnswers", at(orOrigin, allFields, func(f *fabriccore.PairBranchFacts) {
			f.OtherPrefix = map[string]bool{other: true, "stray/pt": false}
		}), done, verdict{branch: other, found: true}},
		{"TwoOtherPrefixBranchesAreAmbiguous", at(orOrigin, allFields, func(f *fabriccore.PairBranchFacts) {
			f.OtherPrefix = map[string]bool{"z/pt": true, other: true}
		}), done, verdict{branch: prefixed, ambiguous: []string{other, "z/pt"}}},
		{"NothingAnywhereIsThePrefixedName", at(orOrigin, allFields, nil), done, verdict{branch: prefixed}},
		{"TheTaskOnOriginModeAsksNoRecordsBranch", at(taskOnly, allFields[3:4], nil), askOrigin(fabriccore.FieldPairOtherPrefix), verdict{}},
		{"TheOriginOnlyModeAsksNoLocalField", at(originly, nil, nil), askOrigin(fabriccore.FieldPairOriginTask), verdict{}},
	})

	t.Run("NamesAndSlugs", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name      string
			got, want any
		}{
			{"PrefixedNameThenBareSlug", fabriccore.PairBranchNames("me/", slug), []string{prefixed, slug}},
			{"EmptyPrefixGivesOneName", fabriccore.PairBranchNames("", slug), []string{slug}},
			{"SlugOfAnotherPrefixesBranch", fabriccore.SlugOfBranch("me/", other), slug},
			{"SlugOfAnotherPrefixesBranchUnderAnEmptyPrefix", fabriccore.SlugOfBranch("", other), slug},
			{"SlugsAreFilteredDeduplicatedAndSorted",
				fabriccore.TaskBranchSlugs("me/", "p", []string{"me/pt", "pt", "them/pa", "other"}), []string{"pa", "pt"}},
			{"SlugsUnderAnEmptyPrefixHoldAnotherPrefixesSlug",
				fabriccore.TaskBranchSlugs("", "p", []string{"pt", "them/pa", "other"}), []string{"pa", "pt"}},
		}
		for _, tt := range tests {
			if !reflect.DeepEqual(tt.got, tt.want) {
				t.Errorf("%s = %#v; want %#v", tt.name, tt.got, tt.want)
			}
		}
	})
}

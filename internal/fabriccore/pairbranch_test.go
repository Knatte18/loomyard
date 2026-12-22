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

	checkFlow(t, fabriccore.PairBranchRule, []flowRow{
		{"TheTaskWorktreeIsAskedFirst", at(local, nil, nil), askLocal(fabriccore.FieldPairTaskWorktree)},
		{"ATaskWorktreeOnAPairNameEndsTheFlow", at(local, localFields[:1], func(f *fabriccore.PairBranchFacts) {
			f.TaskWorktreeBranch = slug
		}), done},
		{"ATaskWorktreeOnABranchWithRecordsEndsTheFlow", at(local, localFields[:1], func(f *fabriccore.PairBranchFacts) {
			f.TaskWorktreeBranch, f.TaskWorktreeHasRecords = other, true
		}), done},
		{"ATaskWorktreeOnAnUnrelatedBranchIsReadOn", at(local, localFields[:1], func(f *fabriccore.PairBranchFacts) {
			f.TaskWorktreeBranch = "elsewhere"
		}), askLocal(fabriccore.FieldPairRecordsWorktree)},
		{"ARecordsWorktreeAnswersBeforeTheLocalBranches", at(local, localFields[:2], func(f *fabriccore.PairBranchFacts) {
			f.RecordsWorktreeCodeBranch = slug
		}), done},
		{"ARecordsWorktreeWithALocalCodeBranchAnswers", at(local, localFields[:2], func(f *fabriccore.PairBranchFacts) {
			f.RecordsWorktreeCodeBranch, f.RecordsWorktreeCodeBranchExists = other, true
		}), done},
		{"ARecordsWorktreeOnAnUnrelatedBranchIsReadOn", at(local, localFields[:2], func(f *fabriccore.PairBranchFacts) {
			f.RecordsWorktreeCodeBranch = "elsewhere"
		}), askLocal(fabriccore.FieldPairLocalBranches)},
		{"ALocalNameEndsTheFlow", at(orOrigin, localFields, func(f *fabriccore.PairBranchFacts) { f.LocalName = slug }), done},
		{"TheLocalModeStopsAfterTheLocalFields", at(local, localFields, nil), done},
		{"TheOriginTaskIsAskedWithNothingLocal", at(orOrigin, localFields, nil), askOrigin(fabriccore.FieldPairOriginTask)},
		{"AnOriginTaskBranchEndsTheFlow", at(orOrigin, allFields[:4], func(f *fabriccore.PairBranchFacts) { f.OriginTaskName = slug }), done},
		{"TheOriginRecordsAreAskedNext", at(orOrigin, allFields[:4], nil), askOrigin(fabriccore.FieldPairOriginRecords)},
		{"AnOriginRecordsBranchEndsTheFlow", at(orOrigin, allFields[:5], func(f *fabriccore.PairBranchFacts) { f.OriginRecordsName = slug }), done},
		{"TheOtherPrefixesAreAskedLast", at(orOrigin, allFields[:5], nil), askOrigin(fabriccore.FieldPairOtherPrefix)},
		{"EveryFieldReadEndsTheFlow", at(orOrigin, allFields, nil), done},
		{"TheTaskOnOriginModeAsksNoLocalField", at(taskOnly, nil, nil), askOrigin(fabriccore.FieldPairOriginTask)},
		{"TheTaskOnOriginModeAsksNoRecordsBranch", at(taskOnly, allFields[3:4], nil), askOrigin(fabriccore.FieldPairOtherPrefix)},
		{"TheOriginOnlyModeAsksNoLocalField", at(originly, nil, nil), askOrigin(fabriccore.FieldPairOriginTask)},
		{"TheOriginOnlyModeAsksTheRecordsBranch", at(originly, allFields[3:4], nil), askOrigin(fabriccore.FieldPairOriginRecords)},
	})

	type verdict struct {
		branch    string
		found     bool
		ambiguous []string
	}
	checkVerdicts(t, "Verdict_", func(s fabriccore.Snapshot) verdict {
		branch, found, ambiguous := fabriccore.PairBranchVerdict(s)
		return verdict{branch, found, ambiguous}
	}, []flowVerdictRow[verdict]{
		{"AnOriginTaskBranch", at(orOrigin, allFields[:4], func(f *fabriccore.PairBranchFacts) { f.OriginTaskName = slug }),
			verdict{branch: slug, found: true}},
		{"AnOriginRecordsBranch", at(orOrigin, allFields[:5], func(f *fabriccore.PairBranchFacts) { f.OriginRecordsName = prefixed }),
			verdict{branch: prefixed, found: true}},
		{"OneOtherPrefixBranchWithRecords", at(orOrigin, allFields, func(f *fabriccore.PairBranchFacts) {
			f.CodeHasOrigin, f.RecordsHasOrigin = true, true
			f.OtherPrefix = map[string]bool{other: true, "stray/pt": false}
		}), verdict{branch: other, found: true}},
		{"NothingLeftIsThePrefixedName", at(local, localFields, nil), verdict{branch: prefixed}},
		{"NoOriginRemoteHoldsNone", at(orOrigin, allFields, nil), verdict{branch: prefixed}},
		{"TwoOtherPrefixBranchesAreAmbiguous", at(orOrigin, allFields, func(f *fabriccore.PairBranchFacts) {
			f.OtherPrefix = map[string]bool{"z/pt": true, other: true}
		}), verdict{branch: prefixed, ambiguous: []string{other, "z/pt"}}},
	})

	t.Run("NamesAndSlugs", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name      string
			got, want any
		}{
			{"PrefixedNameThenBareSlug", fabriccore.PairBranchNames("me/", slug), []string{prefixed, slug}},
			{"EmptyPrefixGivesOneName", fabriccore.PairBranchNames("", slug), []string{slug}},
			{"SlugOfThePrefixedBranch", fabriccore.SlugOfBranch("me/", prefixed), slug},
			{"SlugOfAnotherPrefixesBranch", fabriccore.SlugOfBranch("me/", other), slug},
			{"SlugOfABareBranch", fabriccore.SlugOfBranch("me/", slug), slug},
			{"SlugsAreFilteredDeduplicatedAndSorted",
				fabriccore.TaskBranchSlugs("me/", "p", []string{"me/pt", "pt", "them/pa", "other"}), []string{"pa", "pt"}},
			{"NoSlugIsEmpty", fabriccore.TaskBranchSlugs("me/", "p", nil), []string{}},
		}
		for _, tt := range tests {
			if !reflect.DeepEqual(tt.got, tt.want) {
				t.Errorf("%s = %#v; want %#v", tt.name, tt.got, tt.want)
			}
		}
	})
}

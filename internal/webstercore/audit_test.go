// audit_test.go tables which audit findings are accepted, what a refusal of the rest names and which HEAD stands.
// It also tables when a failed batch's fabric references are accepted.

package webstercore_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/webstercore"
)

// auditWant is what a TestAuditRules row expects.
type auditWant struct {
	accept   bool
	onAbsent bool
	kinds    []webstercore.AuditPartKind
	// names holds, for each refusal part, a text it contains, such as the verb its way forward names.
	names []string
	class webstercore.RecordsSideClass
	step  webstercore.AcceptHeadStep
	// fabric is the step on a batch's fabric references, zero for every other row.
	fabric webstercore.FabricAcceptStep
}

func TestAuditRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	judge := func(e webstercore.AuditEvidence) auditWant {
		e.Head, e.RecordsBase = "head1", "base1"
		e.PlanPathClause = `"lym webster restore-plan"`
		v := webstercore.JudgeAuditAcceptance(e)
		got := auditWant{accept: v.Accept, onAbsent: v.OnAbsentContract}
		for _, p := range v.Parts {
			got.kinds = append(got.kinds, p.Kind)
			got.names = append(got.names, p.Text)
		}
		return got
	}
	refused := func(kind webstercore.AuditPartKind, names string) auditWant {
		return auditWant{kinds: []webstercore.AuditPartKind{kind}, names: []string{names}}
	}
	class := func(onRecords, clean, kept bool) auditWant {
		return auditWant{class: webstercore.ClassifyRecordsSide(onRecords, clean, kept)}
	}
	head := func(f webstercore.AcceptHeadFacts) auditWant {
		return auditWant{step: webstercore.StepAcceptHead(f)}
	}
	due := func(s webstercore.AcceptHeadStep) auditWant { return auditWant{step: s} }

	yes, no := true, false
	ranged := func(exist *bool, base, fixed webstercore.HeadOutcome) webstercore.AcceptHeadFacts {
		return webstercore.AcceptHeadFacts{
			Last: webstercore.HeadMismatched, HasFixedBase: true, HasFixedHead: true,
			FixedExist: exist, FixedBase: base, FixedHead: fixed,
		}
	}
	const clean, mismatched, unchecked = webstercore.HeadReconciled, webstercore.HeadMismatched, webstercore.HeadUnchecked
	// fabric steps a failed batch of fabric references with a start commit, at the given reads.
	fabric := func(atStart, reachable, cleanTree, readOnly *bool) auditWant {
		return auditWant{fabric: webstercore.StepFabricAccept(webstercore.FabricAcceptFacts{
			FailedUncheckable: true, OnlyFabric: true, HasStart: true,
			AtStart: atStart, Reachable: reachable, Clean: cleanTree, ReadOnly: readOnly,
		})}
	}
	fabricFacts := func(f webstercore.FabricAcceptFacts) auditWant {
		return auditWant{fabric: webstercore.StepFabricAccept(f)}
	}
	then := func(s webstercore.FabricAcceptStep) auditWant { return auditWant{fabric: s} }

	tests := []struct {
		name string
		got  auditWant
		want auditWant
	}{
		{"EveryPathMatches", judge(webstercore.AuditEvidence{}), auditWant{accept: true}},
		{"AbsentContractFile", judge(webstercore.AuditEvidence{ContractAbsent: true}), auditWant{accept: true, onAbsent: true}},
		{"KeptNoteAlone", judge(webstercore.AuditEvidence{KeptNotes: []string{"note.md"}}), auditWant{accept: true}},
		{"DifferingGitPath", judge(webstercore.AuditEvidence{DifferingGit: []string{"a.go"}}), refused(webstercore.AuditHeadDiffers, "git checkout head1 -- a.go")},
		{"DifferingPlanPath", judge(webstercore.AuditEvidence{DifferingPlan: []string{"card.md"}}), refused(webstercore.AuditPlanDiffers, "restore-plan")},
		{"UnverifiableWithReason", judge(webstercore.AuditEvidence{Unverifiable: []webstercore.UncheckablePath{{Path: "x", Reason: "ignored by git"}}}), refused(webstercore.AuditUnverifiable, "x cannot be checked: ignored by git; way forward: 1) lym webster reset --to start")},
		{"UnverifiableWithoutReason", judge(webstercore.AuditEvidence{Unverifiable: []webstercore.UncheckablePath{{Path: "x"}}}), refused(webstercore.AuditUnverifiable, "no batch head recorded")},
		{"PathlessFinding", judge(webstercore.AuditEvidence{Pathless: true}), refused(webstercore.AuditUnverifiable, "the finding names no path; way forward: 1) lym webster reset --to start")},
		{"ChangedRecordsPath", judge(webstercore.AuditEvidence{RecordsChanged: []string{"r.md"}}), refused(webstercore.AuditRecordsChanged, "records-side commit base1")},
		{"KeptNoteBesideARefusal", judge(webstercore.AuditEvidence{KeptNotes: []string{"note.md"}, Pathless: true}), auditWant{
			kinds: []webstercore.AuditPartKind{webstercore.AuditKeptNote, webstercore.AuditUnverifiable},
			names: []string{"note.md: ", "lym webster run"},
		}},
		{"UnclearedContractFile", judge(webstercore.AuditEvidence{ContractDeleteClause: "rm report.yaml", ContractAbsent: true}), refused(webstercore.AuditContractFiles, "rm report.yaml")},

		{"OffTheRecordsSide", class(false, false, false), auditWant{class: webstercore.RecordsSideRest}},
		{"CleanRecordsPath", class(true, true, false), auditWant{class: webstercore.RecordsSideClean}},
		{"ChangedRecordsSidePath", class(true, false, false), auditWant{class: webstercore.RecordsSideChanged}},
		{"ChangedFrictionNote", class(true, false, true), auditWant{class: webstercore.RecordsSideKept}},

		{"HeadUnread", head(webstercore.AcceptHeadFacts{}), due(webstercore.CheckLastHead)},
		{"CleanMergesOnTheLastHead", head(webstercore.AcceptHeadFacts{Last: clean}), due(webstercore.AcceptHeadAccept)},
		{"LastHeadReadFails", head(webstercore.AcceptHeadFacts{Last: webstercore.HeadReadFailed}), due(webstercore.FailAcceptHead)},
		{"NoFixedRange", head(webstercore.AcceptHeadFacts{Last: mismatched}), due(webstercore.RefuseAcceptHead)},
		{"FixedHeadIsTheLastHead", head(webstercore.AcceptHeadFacts{Last: mismatched, HasFixedBase: true, HasFixedHead: true, FixedIsLast: true}), due(webstercore.RefuseAcceptHead)},
		{"FixedRangeUnread", head(ranged(nil, unchecked, unchecked)), due(webstercore.ReadFixedExist)},
		{"FixedCommitMissing", head(ranged(&no, unchecked, unchecked)), due(webstercore.RefuseAcceptHead)},
		{"FixedBaseUnwalked", head(ranged(&yes, unchecked, unchecked)), due(webstercore.WalkFixedBase)},
		{"FixedBaseMismatch", head(ranged(&yes, mismatched, unchecked)), due(webstercore.RefuseAcceptHead)},
		{"FixedHeadUnchecked", head(ranged(&yes, clean, unchecked)), due(webstercore.CheckFixedHead)},
		{"ThroughTheFixedRange", head(ranged(&yes, clean, clean)), due(webstercore.AcceptHeadAccept)},
		{"FixedHeadMismatch", head(ranged(&yes, clean, mismatched)), due(webstercore.RefuseAcceptHead)},
		{"FixedHeadReadFails", head(ranged(&yes, clean, webstercore.HeadReadFailed)), due(webstercore.FailAcceptHead)},

		{"BatchNotFailed", fabricFacts(webstercore.FabricAcceptFacts{}), then(webstercore.FabricRefuseNotFailed)},
		{"AnotherKindOfFinding", fabricFacts(webstercore.FabricAcceptFacts{FailedUncheckable: true}), then(webstercore.FabricRefuseOtherFinding)},
		{"NoStartCommit", fabricFacts(webstercore.FabricAcceptFacts{FailedUncheckable: true, OnlyFabric: true}), then(webstercore.FabricRefuseNoStart)},
		{"HeadOfTheBatchUnread", fabric(nil, nil, nil, nil), then(webstercore.FabricReadHead)},
		{"ReachabilityUnread", fabric(&no, nil, nil, nil), then(webstercore.FabricReadReachable)},
		{"HeadOffTheStart", fabric(&no, &no, nil, nil), then(webstercore.FabricRefuseUnreachable)},
		{"TreeUnread", fabric(&yes, nil, nil, nil), then(webstercore.FabricReadClean)},
		{"DirtyTree", fabric(&yes, nil, &no, nil), then(webstercore.FabricRefuseDirty)},
		{"CleanAtTheStart", fabric(&yes, nil, &yes, nil), then(webstercore.FabricAcceptAtStart)},
		{"CommandsUnread", fabric(&no, &yes, &yes, nil), then(webstercore.FabricReadReadOnly)},
		{"CommitsOverAWritingCommand", fabric(&no, &yes, &yes, &no), then(webstercore.FabricRefuseWriting)},
		{"CommitsOverReadOnlyCommands", fabric(&no, &yes, &yes, &yes), then(webstercore.FabricAcceptKeptCommits)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, want := tt.got, tt.want
			if got.accept != want.accept || got.onAbsent != want.onAbsent || got.class != want.class || got.step != want.step || got.fabric != want.fabric {
				t.Errorf("answer = %+v; want %+v", got, want)
			}
			if !slices.Equal(got.kinds, want.kinds) {
				t.Fatalf("part kinds = %v; want %v", got.kinds, want.kinds)
			}
			for i, name := range want.names {
				if !strings.Contains(got.names[i], name) {
					t.Errorf("part %d = %q; want it to name %q", i, got.names[i], name)
				}
			}
		})
	}
}

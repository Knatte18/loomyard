// reset_test.go tables what a reset refuses, which commit it moves to and which paths it counts as the run's own.

package webstercore_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/webstercore"
)

// resetWant is what a TestResetRules row expects, the zero value meaning nothing was refused or chosen.
type resetWant struct {
	// kind is the refusal's kind and verb a command its way forward, or its reason, names.
	kind webstercore.ResetRefusalKind
	verb string
	sha  string
	// archive is a part of the archive-only reason.
	archive string
	// octopus and liveness are the reads a step asks for.
	octopus  bool
	liveness bool
	own      []string
}

func TestResetRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	refused := func(r *webstercore.ResetRefusal) resetWant {
		if r == nil {
			return resetWant{}
		}
		return resetWant{kind: r.Kind, verb: r.Error()}
	}
	record := func(f webstercore.ResetRecordFacts) resetWant {
		step := webstercore.RefuseResetRecordedTarget(f)
		got := refused(step.Refusal)
		got.liveness = step.ReadStrandLiveness
		return got
	}
	choice := func(c webstercore.ResetTargetChoice) resetWant {
		got := refused(c.Refusal)
		got.sha, got.archive, got.octopus = c.SHA, c.ArchiveReason, c.OctopusDue
		return got
	}
	pairing := func(to string, batch int) resetWant { return refused(webstercore.RefuseResetBatchPairing(to, batch)) }
	branch := func(f webstercore.ResetBranchFacts) resetWant {
		f.To, f.Rerun = "start", "re-run `lym webster reset --to start`"
		return refused(webstercore.RefuseResetBranch(f))
	}
	target := func(f webstercore.ResetTargetFacts) resetWant { return choice(webstercore.ChooseResetTarget(f)) }
	own := func(writes ...webstercore.OwnWrite) resetWant {
		return resetWant{own: webstercore.OwnTrackedPaths(writes)}
	}
	dirt := func(dirty, own []string) resetWant {
		return refused(webstercore.ForeignDirt("start", dirty, own, "re-run `lym webster reset --to start`"))
	}

	live := true
	recovery := webstercore.ResetBatch{Number: 2, Begun: true, Kind: "recovery", StrandGUID: "strand-2"}
	const startVerb = "lym webster reset --to start"

	tests := []struct {
		name string
		got  resetWant
		want resetWant
	}{
		{"UnknownTargetPassesPairing", pairing("bogus", 3), resetWant{}},
		{"ReportHeadNeedsBatch", pairing("report-head", 0), resetWant{kind: "batch pairing", verb: "lym webster reset --to report-head --batch NN"}},
		{"BatchStartNeedsBatch", pairing("batch-start", 0), resetWant{kind: "batch pairing", verb: "lym webster reset --to batch-start --batch NN"}},
		{"StartRefusesBatch", pairing("start", 2), resetWant{kind: "batch pairing", verb: startVerb}},
		{"LastBatchHeadRefusesBatch", pairing("last-batch-head", 2), resetWant{kind: "batch pairing", verb: "lym webster reset --to last-batch-head"}},
		{"NoBranchReader", branch(webstercore.ResetBranchFacts{}), resetWant{kind: "branch unknown", verb: "git switch <task-branch>"}},
		{"BranchReadFails", branch(webstercore.ResetBranchFacts{HasReader: true, ReadError: "detached HEAD"}), resetWant{kind: "off the task branch", verb: "git switch <task-branch>"}},
		{"OnParentBranch", branch(webstercore.ResetBranchFacts{HasReader: true, Branch: "main", Parent: "main"}), resetWant{kind: "on the parent branch", verb: startVerb}},
		{"OnTaskBranch", branch(webstercore.ResetBranchFacts{HasReader: true, Branch: "task", Parent: "main"}), resetWant{}},
		{"NoPreFixHead", record(webstercore.ResetRecordFacts{To: "pre-fix"}), resetWant{kind: "no pre-fix head", verb: "lym webster run"}},
		{"NoBatchHead", record(webstercore.ResetRecordFacts{To: "last-batch-head"}), resetWant{kind: "no batch head", verb: startVerb}},
		{"NoBatchStart", record(webstercore.ResetRecordFacts{To: "batch-start"}), resetWant{kind: "no batch start", verb: startVerb}},
		{"LaterBatchStart", record(webstercore.ResetRecordFacts{To: "batch-start", Batch: webstercore.ResetBatch{Number: 1, Begun: true, StartSHA: "a"}, LaterStarted: []int{2}}),
			resetWant{kind: "later batch start", verb: startVerb}},
		{"ReportHeadNotBegun", record(webstercore.ResetRecordFacts{To: "report-head", Batch: webstercore.ResetBatch{Number: 3}}), resetWant{kind: "not begun", verb: "lym webster status"}},
		{"ReportHeadTerminal", record(webstercore.ResetRecordFacts{To: "report-head", Batch: webstercore.ResetBatch{Number: 1, Begun: true, Terminal: true, Status: "done"}}),
			resetWant{kind: "terminal", verb: "lym webster reset --to last-batch-head"}},
		{"ReportHeadLaterBegun", record(webstercore.ResetRecordFacts{To: "report-head", Batch: recovery, LaterBegun: []int{3}}), resetWant{kind: "later begun", verb: startVerb}},
		{"RecoveryStrandLivenessDue", record(webstercore.ResetRecordFacts{To: "report-head", Batch: recovery, ReedWired: true}), resetWant{liveness: true}},
		{"RecoveryStrandLive", record(webstercore.ResetRecordFacts{To: "report-head", Batch: recovery, ReedWired: true, StrandLive: &live}),
			resetWant{kind: "live recovery strand", verb: "lym webster recover-batch 02"}},
		{"RecoveryWithNoReed", record(webstercore.ResetRecordFacts{To: "report-head", Batch: recovery}), resetWant{}},
		{"NoRecordedStart", target(webstercore.ResetTargetFacts{To: "start"}), resetWant{archive: "no batch recorded a start commit"}},
		{"MissingStart", target(webstercore.ResetTargetFacts{To: "start", Starts: []string{"a", "b"}, Missing: []string{"b"}}), resetWant{archive: "b are not in this repository"}},
		{"OldestStart", target(webstercore.ResetTargetFacts{To: "start", Starts: []string{"a", "b"}, OldestStart: "a"}), resetWant{sha: "a"}},
		{"OctopusStart", target(webstercore.ResetTargetFacts{To: "start", Starts: []string{"a", "b"}}), resetWant{octopus: true}},
		{"MissingCommit", target(webstercore.ResetTargetFacts{To: "batch-start", Missing: []string{"a"}, MissingClause: "a is gone"}), resetWant{kind: "missing commit", verb: "a is gone"}},
		{"PreFix", target(webstercore.ResetTargetFacts{To: "pre-fix", PreFixHead: "p", PreFixExists: true, Missing: []string{"a"}}), resetWant{sha: "p"}},
		{"PreFixMissing", target(webstercore.ResetTargetFacts{To: "pre-fix", PreFixHead: "p", MissingClause: "p is gone"}), resetWant{kind: "missing commit", verb: "p is gone"}},
		{"BatchStart", target(webstercore.ResetTargetFacts{To: "batch-start", BatchStart: "s"}), resetWant{sha: "s"}},
		{"LastBatchHead", target(webstercore.ResetTargetFacts{To: "last-batch-head", LatestHead: "h"}), resetWant{sha: "h"}},
		{"NoLatestHead", target(webstercore.ResetTargetFacts{To: "last-batch-head"}), resetWant{kind: "no latest head", verb: startVerb}},
		{"Ancestor", choice(webstercore.ResetReach("start", "a", "b", true)), resetWant{sha: "a"}},
		{"StartNotAncestor", choice(webstercore.ResetReach("start", "a", "b", false)), resetWant{archive: "is not an ancestor of HEAD"}},
		{"PreFixNotAncestor", choice(webstercore.ResetReach("pre-fix", "a", "b", false)), resetWant{kind: "not an ancestor", verb: startVerb}},
		{"UnreadableReport", refused(webstercore.RefuseReportHead(webstercore.ReportHeadFacts{Batch: 2, ReadError: "no such file"})),
			resetWant{kind: "unreadable report", verb: "lym webster recover-batch 02"}},
		{"ReportHeadMissing", refused(webstercore.RefuseReportHead(webstercore.ReportHeadFacts{ReportRead: true, MissingClause: "h is gone"})),
			resetWant{kind: "missing commit", verb: "h is gone"}},
		{"ReportHeadNotDescending", refused(webstercore.RefuseReportHead(webstercore.ReportHeadFacts{ReportRead: true, HeadExists: true})),
			resetWant{kind: "not descending", verb: startVerb}},
		{"ReportHeadDescends", refused(webstercore.RefuseReportHead(webstercore.ReportHeadFacts{ReportRead: true, HeadExists: true, Descends: true})), resetWant{}},
		{"ForeignDirt", dirt([]string{"mine.go", "theirs.go"}, []string{"mine.go"}), resetWant{kind: "foreign dirt", verb: "lost: theirs.go; way forward"}},
		{"OwnDirtOnly", dirt([]string{"mine.go"}, []string{"mine.go"}), resetWant{}},
		// A path wrongly counted as the run's own lets a reset discard a change the run did not make.
		{"FailedWriteNotOwn", own(webstercore.OwnWrite{Path: "failed.go"}), resetWant{}},
		{"UntrackedWriteNotOwn", own(webstercore.OwnWrite{Succeeded: true}), resetWant{}},
		{"RecoveryWriteAndRepeatedPath", own(
			webstercore.OwnWrite{Succeeded: true, Path: "recovery.go"},
			webstercore.OwnWrite{Succeeded: true, Path: "a.go"},
			webstercore.OwnWrite{Succeeded: true, Path: "recovery.go"},
		), resetWant{own: []string{"a.go", "recovery.go"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, want := tt.got, tt.want
			if got.kind != want.kind || got.sha != want.sha || got.octopus != want.octopus || got.liveness != want.liveness || !slices.Equal(got.own, want.own) {
				t.Errorf("got %+v; want %+v", got, want)
			}
			if !strings.Contains(got.verb, want.verb) {
				t.Errorf("refusal %q; want it to name %q", got.verb, want.verb)
			}
			if (got.archive == "") != (want.archive == "") || !strings.Contains(got.archive, want.archive) {
				t.Errorf("archive reason %q; want %q", got.archive, want.archive)
			}
		})
	}
}

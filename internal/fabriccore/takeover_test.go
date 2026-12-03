// takeover_test.go tests the judgement of a takeover entry and the runs whose entries a push reads.
// It also tests the takeover flow, the landing of its entry and the refusal for a held lock.

package fabriccore_test

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestJudgeTakeover(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	here := fabriclayout.MachineNames{Current: "neve", Former: []string{"neve-old"}}
	entryOf := func(machine string) fabriccore.TakeoverFacts {
		return fabriccore.TakeoverFacts{
			Slug: "run", Here: here,
			EntryRead: true, EntryFound: true, Entry: fabriclayout.TakeoverEntry{Machine: machine},
		}
	}
	marked := func(machine string) fabriccore.TakeoverFacts {
		facts := entryOf("oslo")
		facts.MarkRead, facts.MarkFound, facts.Mark = true, true, fabriclayout.HandOverMark{Machine: machine}
		return facts
	}
	unmarked := entryOf("oslo")
	unmarked.MarkRead = true

	tests := []struct {
		name  string
		facts fabriccore.TakeoverFacts
		want  fabriccore.TakeoverVerdict
	}{
		{"EntryUnread", fabriccore.TakeoverFacts{Slug: "run", Here: here}, fabriccore.TakeoverReadEntry},
		{"NoEntry", fabriccore.TakeoverFacts{Slug: "run", Here: here, EntryRead: true}, fabriccore.TakeoverNone},
		{"EntryNamingThisMachine", entryOf("neve"), fabriccore.TakeoverNone},
		{"EntryNamingAFormerNameOfThisMachine", entryOf("neve-old"), fabriccore.TakeoverNone},
		{"MarkUnread", entryOf("oslo"), fabriccore.TakeoverReadMark},
		{"NoMark", unmarked, fabriccore.TakeoverPending},
		{"MarkNamingTheEntrysMachine", marked("oslo"), fabriccore.TakeoverHandedOver},
		{"MarkNamingAnotherMachineThanTheEntrys", marked("paris"), fabriccore.TakeoverPending},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.JudgeTakeover(tt.facts); got != tt.want {
				t.Errorf("JudgeTakeover(%+v) = %q; want %q", tt.facts, got, tt.want)
			}
		})
	}
}

// ranActions returns a done outcome per action, the last one failed when failLast is set.
func ranActions(failLast bool, actions ...fabriccore.Action) []fabriccore.Outcome {
	var outcomes []fabriccore.Outcome
	for _, action := range actions {
		outcomes = append(outcomes, fabriccore.Outcome{Action: action, Class: fabriccore.OutcomeDone})
	}
	if failLast {
		outcomes[len(outcomes)-1].Class = fabriccore.OutcomeFailed
	}
	return outcomes
}

// flowRow is one made-up snapshot and what a flow's rule answers to it.
type flowRow struct {
	name     string
	snapshot fabriccore.Snapshot
	want     fabriccore.Answer
}

// checkFlow runs each row's snapshot through rule.
func checkFlow(t *testing.T, rule fabriccore.Rule, rows []flowRow) {
	t.Helper()
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := rule(tt.snapshot); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("answer = %+v; want %+v", got, tt.want)
			}
		})
	}
}

// flowVerdictRow is one made-up snapshot and the verdict a flow gives on it.
type flowVerdictRow[V any] struct {
	name     string
	snapshot fabriccore.Snapshot
	want     V
}

// checkVerdicts runs each row's snapshot through verdict, in a subtest named prefix followed by the row's name.
func checkVerdicts[V any](t *testing.T, prefix string, verdict func(fabriccore.Snapshot) V, rows []flowVerdictRow[V]) {
	t.Helper()
	for _, tt := range rows {
		t.Run(prefix+tt.name, func(t *testing.T) {
			t.Parallel()
			if got := verdict(tt.snapshot); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("verdict = %+v; want %+v", got, tt.want)
			}
		})
	}
}

// read is the answer that asks phase to read field.
func read(phase fabriccore.Phase, field fabriccore.Field) fabriccore.Answer {
	return fabriccore.Answer{Phase: phase, Read: []fabriccore.Field{field}}
}

func TestTakeOverFlows(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	supplied := map[fabriccore.RequiredSeam]bool{fabriccore.SeamRunRecordPaths: true, fabriccore.SeamRunLocks: true}
	facts := fabriccore.TakeOverRunFacts{
		Slug: "run", ParentSlug: "root", Fetched: true,
		Machine: "oslo", Subject: "beam", At: time.Date(2026, 11, 17, 11, 0, 0, 0, time.FixedZone("CET", 3600)),
		Dirs: []string{"/pair", "/pair-weft", "/prime", "/prime-weft"},
		Sides: []fabriccore.TakeoverSide{
			{Slug: "run", Name: "code", Dir: "/pair"}, {Slug: "run", Name: "records", Dir: "/pair-weft"},
			{Slug: "root", Name: "code", Dir: "/prime"}, {Slug: "root", Name: "records", Dir: "/prime-weft"},
		},
	}
	archive := func(slug, side, dir string) fabriccore.Action {
		return fabriccore.Action{Kind: fabriccore.ActionOwnerArchive, Path: dir, Ref: slug, Message: side}
	}
	archives := []fabriccore.Action{
		archive("run", "code", "/pair"), archive("run", "records", "/pair-weft"),
		archive("root", "code", "/prime"), archive("root", "records", "/prime-weft"),
	}
	entry := &fabriclayout.TakeoverEntry{Machine: "oslo", Subject: "beam", At: "2026-11-17T10:00:00Z"}
	rest := []fabriccore.Action{
		{Kind: fabriccore.ActionDropLocal, Ref: "run"},
		{Kind: fabriccore.ActionTakeoverLand, Path: "/pair-weft", Slug: "run", Ref: "run", Entry: entry},
		{Kind: fabriccore.ActionTakeoverLand, Path: "/prime-weft", Slug: "root", Ref: "run", Entry: entry},
		{Kind: fabriccore.ActionUpstreamFastForward, Path: "/pair", Unrecorded: true},
		{Kind: fabriccore.ActionUpstreamFastForward, Path: "/pair-weft", Unrecorded: true},
		{Kind: fabriccore.ActionUpstreamFastForward, Path: "/prime-weft", Unrecorded: true},
		{Kind: fabriccore.ActionHandOverMarkDrop, Ref: "run"},
	}
	at := func(outcomes []fabriccore.Outcome) fabriccore.Snapshot {
		return fabriccore.Snapshot{
			Phases: []fabriccore.Phase{fabriccore.PhasePreLock, fabriccore.PhaseUnderLock},
			Seams:  supplied, TakeOver: facts, Outcomes: outcomes,
		}
	}
	unfetched := fabriccore.Snapshot{Phases: []fabriccore.Phase{fabriccore.PhasePreLock}, Seams: supplied}
	unsupplied := fabriccore.Snapshot{Phases: []fabriccore.Phase{fabriccore.PhasePreLock}}

	checkFlow(t, fabriccore.TakeOverRule, []flowRow{
		{"SeamsAreReadBeforeAnyLock", fabriccore.Snapshot{}, read(fabriccore.PhasePreLock, fabriccore.FieldSeams)},
		{"UnsuppliedSeamsRefuseBeforeAnyLock", unsupplied,
			fabriccore.Answer{Refusal: fabriccore.RefuseUnsupplied(unsupplied, fabriccore.SeamRunRecordPaths, fabriccore.SeamRunLocks)}},
		{"TheFetchRunsUnderTheLock", unfetched, read(fabriccore.PhaseUnderLock, fabriccore.FieldTakeoverFetch)},
		{"ThePairsCodeIsArchivedFirst", at(nil), fabriccore.Answer{Actions: archives[:1]}},
		{"ThenThePairsRecords", at(ranActions(false, archives[:1]...)), fabriccore.Answer{Actions: archives[1:2]}},
		{"AFailedArchiveEndsTheFlow", at(ranActions(true, archives[:2]...)), fabriccore.Answer{}},
		{"TheDropTheLandsTheFastForwardsAndTheMarkDropInOrder", at(ranActions(false, archives...)), fabriccore.Answer{Actions: rest}},
		{"AFailedLandEndsTheFlow", at(ranActions(true, append(slices.Clone(archives), rest[:2]...)...)), fabriccore.Answer{}},
		{"AllRunIsDone", at(ranActions(false, append(slices.Clone(archives), rest...)...)), fabriccore.Answer{}},
	})

	land := fabriccore.TakeoverLandFacts{
		Slug: "run", Entry: fabriclayout.TakeoverEntry{Machine: "oslo"}, Weft: "/weft", Base: "base", HasRecord: true,
		StatusRel: "_lym/status.json", StatusLock: "/status.lock", BranchReads: 1,
	}
	landWith := func(change func(*fabriccore.TakeoverLandFacts), outcomes []fabriccore.Outcome) fabriccore.Snapshot {
		changed := land
		if change != nil {
			change(&changed)
		}
		return fabriccore.Snapshot{
			Phases: []fabriccore.Phase{fabriccore.PhaseUnderLock}, Land: changed, Outcomes: outcomes,
			Backoff: []time.Duration{time.Second},
		}
	}
	commit := fabriccore.Action{
		Kind: fabriccore.ActionTakeoverEntryCommit, Path: "/weft", Paths: []string{"_lym/status.json"}, Message: "takeover of run by oslo",
		Lock: "/status.lock", Entry: &fabriclayout.TakeoverEntry{Machine: "oslo"},
	}
	push := fabriccore.Action{Kind: fabriccore.ActionTakeoverPush, Path: "/weft"}
	wait := fabriccore.Action{Kind: fabriccore.ActionWait, Delay: time.Second}
	replay := fabriccore.Action{
		Kind: fabriccore.ActionTakeoverReplay, Path: "/weft", SHA: "base", Ref: "origin", Commits: []string{"mine"}, Paths: []string{"_lym/a"},
	}
	dropEntry := fabriccore.Action{Kind: fabriccore.ActionTakeoverEntryDrop, Path: "/weft", SHA: "base"}
	commitAndPush := fabriccore.Answer{Actions: []fabriccore.Action{commit, push}, Reread: []fabriccore.Field{fabriccore.FieldTakeoverPush}}
	drops := fabriccore.Answer{Actions: []fabriccore.Action{dropEntry}}

	pushed := ranActions(false, commit, push)
	failedPush := ranActions(true, commit, push)
	waited := append(slices.Clone(failedPush), ranActions(false, wait)...)
	replayed := append(slices.Clone(waited), ranActions(false, replay)...)
	gaveUp := append(slices.Clone(failedPush), ranActions(false, dropEntry)...)
	rejected := func(attempts int) func(*fabriccore.TakeoverLandFacts) {
		return func(f *fabriccore.TakeoverLandFacts) { f.Attempts, f.Rejected = attempts, true }
	}
	retried := func(retryError string) func(*fabriccore.TakeoverLandFacts) {
		return func(f *fabriccore.TakeoverLandFacts) {
			f.Attempts, f.Rejected, f.RetryReads, f.RetryError, f.Upstream = 1, true, 1, retryError, "origin"
			f.Ahead, f.Touched = []string{"mine"}, []string{"_lym/a"}
		}
	}
	reread := func(f *fabriccore.TakeoverLandFacts) {
		retried("")(f)
		f.BranchReads, f.Base, f.StatusRel = 2, "base2", "sub/_lym/status.json"
	}
	secondCommit := commit
	secondCommit.Paths = []string{"sub/_lym/status.json"}
	noRecord := func(f *fabriccore.TakeoverLandFacts) { f.HasRecord = false }
	noRecordOnReplayed := func(f *fabriccore.TakeoverLandFacts) {
		retried("")(f)
		f.BranchReads, f.HasRecord = 2, false
	}
	emptyDelays := landWith(rejected(1), failedPush)
	emptyDelays.Backoff = []time.Duration{}

	checkFlow(t, fabriccore.TakeoverLandRule, []flowRow{
		{"TheBranchIsReadUnderThePushLock", fabriccore.Snapshot{}, read(fabriccore.PhaseUnderLock, fabriccore.FieldTakeoverBranch)},
		{"ABranchWithNoStatusRecordStops", landWith(noRecord, nil), fabriccore.Answer{}},
		{"TheCommitComesBeforeThePush", landWith(nil, nil), commitAndPush},
		{"ADonePushEndsTheLanding", landWith(nil, pushed), fabriccore.Answer{}},
		{"AFailureThatIsNoRejectionDropsTheEntry", landWith(func(f *fabriccore.TakeoverLandFacts) { f.Attempts = 1 }, failedPush), drops},
		{"ARejectionWaitsItsDelay", landWith(rejected(1), failedPush), fabriccore.Answer{Actions: []fabriccore.Action{wait}}},
		{"ARejectionPastTheLastDelayDropsTheEntry", landWith(rejected(2), failedPush), drops},
		{"ARejectionWithEmptyDelaysDropsTheEntry", emptyDelays, drops},
		{"AfterTheWaitTheRetryIsRead", landWith(rejected(1), waited), read(fabriccore.PhaseOrigin, fabriccore.FieldTakeoverRetry)},
		{"AFailedRetryReadDropsTheEntry", landWith(retried("fetch /weft failed"), waited), drops},
		{"AMissingUpstreamDropsTheEntry", landWith(retried("/weft has no upstream"), waited), drops},
		{"AReadRetryReplays", landWith(retried(""), waited), fabriccore.Answer{Actions: []fabriccore.Action{replay}}},
		{"AfterTheReplayTheBranchIsReadAgain", landWith(retried(""), replayed), read(fabriccore.PhaseOrigin, fabriccore.FieldTakeoverBranch)},
		{"TheRereadBaseAndFileAreCommittedAgain", landWith(reread, replayed),
			fabriccore.Answer{Actions: []fabriccore.Action{secondCommit, push}, Reread: []fabriccore.Field{fabriccore.FieldTakeoverPush}}},
		{"AReplayedTipWithNoRecordStopsWithNoDrop", landWith(noRecordOnReplayed, replayed), fabriccore.Answer{}},
		{"ADroppedEntryEndsTheLanding", landWith(rejected(2), gaveUp), fabriccore.Answer{}},
		{"AFailedActionEndsTheLanding", landWith(retried(""), append(slices.Clone(waited), ranActions(true, replay)...)), fabriccore.Answer{}},
	})

	const missing = `the records branch at /weft holds no status record of run "run", so no takeover entry is written there`
	verdicts := []struct {
		name     string
		snapshot fabriccore.Snapshot
		want     fabriccore.TakeoverLandStop
	}{
		{"Landed", landWith(nil, pushed), ""},
		{"NoRecord", landWith(noRecord, nil), missing},
		{"NoRecordAfterAReplay", landWith(noRecordOnReplayed, replayed), missing},
		{"NoRejection", landWith(func(f *fabriccore.TakeoverLandFacts) { f.Attempts = 1 }, gaveUp), `push the takeover entry of run "run" from /weft`},
		{"Exhausted", landWith(rejected(2), gaveUp), `push the takeover entry of run "run" from /weft: origin kept moving through 2 attempts`},
		{"FailedRetryRead", landWith(retried("fetch /weft failed"), gaveUp), "fetch /weft failed"},
	}
	for _, tt := range verdicts {
		t.Run("Verdict_"+tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.TakeoverLandVerdict(tt.snapshot); got != tt.want {
				t.Errorf("TakeoverLandVerdict() = %q; want %q", got, tt.want)
			}
		})
	}
}

func TestTakeoverLockRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, pair := range []string{"run", "root"} {
		want := `a push or removal of the pair "` + pair + `" still holds its teardown lock, so the takeover of run "run" is not started`
		if got := fabriccore.TakeoverLockRefusal(pair, "run"); got != want {
			t.Errorf("TakeoverLockRefusal(%q, run) = %q; want %q", pair, got, want)
		}
	}
}

func TestTakeoverSlugs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		trailers []string
		runSlug  string
		want     []string
	}{
		{"OldestFirstEachOnce", []string{"b", "a", "b"}, "", []string{"b", "a"}},
		{"CommitNamingNoRunSkipped", []string{"", "a", ""}, "", []string{"a"}},
		{"NamedRunAppendedWhenAbsent", []string{"a"}, "c", []string{"a", "c"}},
		{"NamedRunNotRepeated", []string{"a", "b"}, "a", []string{"a", "b"}},
		{"NamedRunAlone", nil, "c", []string{"c"}},
		{"EmptyNamedRunAddsNothing", nil, "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.TakeoverSlugs(tt.trailers, tt.runSlug); !slices.Equal(got, tt.want) {
				t.Errorf("TakeoverSlugs(%q, %q) = %q; want %q", tt.trailers, tt.runSlug, got, tt.want)
			}
		})
	}
}

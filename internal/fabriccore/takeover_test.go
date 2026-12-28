// takeover_test.go tests the judgement of a takeover entry and the takeover flow.
// It also tests the landing of the entry and the refusal for a held lock.

package fabriccore_test

import (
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

	mark := fabriclayout.HandOverMark{Machine: "oslo", Written: time.Date(2026, 11, 16, 10, 0, 0, 500, time.UTC)}
	for _, tt := range []struct {
		name, machine, at string
		want              bool
	}{
		{"TakenBackLater", "neve", "2026-11-16T11:00:00Z", true},
		{"TakenBackLaterUnderAFormerName", "neve-old", "2026-11-16T11:00:00Z", true},
		{"TakenBackInTheSecondOfTheMark", "neve", "2026-11-16T10:00:00Z", true},
		{"TakenBackBeforeTheMark", "neve", "2026-11-16T09:59:59Z", false},
		{"HeldByAnotherMachine", "oslo", "2026-11-16T11:00:00Z", false},
		{"UnreadableTime", "neve", "", false},
	} {
		if got := fabriccore.HandOverMarkStale(mark, fabriclayout.TakeoverEntry{Machine: tt.machine, At: tt.at}, here); got != tt.want {
			t.Errorf("%s: HandOverMarkStale() = %v; want %v", tt.name, got, tt.want)
		}
	}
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

	const missing = `the records branch at /weft holds no status record of run "run", so no takeover entry is written there`
	checkFlowEnds(t, fabriccore.TakeoverLandRule, fabriccore.TakeoverLandVerdict, []flowEndRow[fabriccore.TakeoverLandStop]{
		{"TheBranchIsReadUnderThePushLock", fabriccore.Snapshot{}, read(fabriccore.PhaseUnderLock, fabriccore.FieldTakeoverBranch), ""},
		{"ABranchWithNoStatusRecordStops", landWith(noRecord, nil), fabriccore.Answer{}, missing},
		{"TheCommitComesBeforeThePush", landWith(nil, nil), commitAndPush, ""},
		{"Landed", landWith(nil, pushed), fabriccore.Answer{}, ""},
		{"AFailureThatIsNoRejectionDropsTheEntry", landWith(func(f *fabriccore.TakeoverLandFacts) { f.Attempts = 1 }, failedPush), drops, ""},
		{"ARejectionWaitsItsDelay", landWith(rejected(1), failedPush), fabriccore.Answer{Actions: []fabriccore.Action{wait}}, ""},
		{"ARejectionPastTheLastDelayDropsTheEntry", landWith(rejected(2), failedPush), drops, ""},
		{"AFailedRetryReadDropsTheEntry", landWith(retried("fetch /weft failed"), waited), drops, ""},
		{"AReadRetryReplays", landWith(retried(""), waited), fabriccore.Answer{Actions: []fabriccore.Action{replay}}, ""},
		{"AfterTheReplayTheBranchIsReadAgain", landWith(retried(""), replayed), read(fabriccore.PhaseOrigin, fabriccore.FieldTakeoverBranch), ""},
		{"TheRereadBaseAndFileAreCommittedAgain", landWith(reread, replayed),
			fabriccore.Answer{Actions: []fabriccore.Action{secondCommit, push}, Reread: []fabriccore.Field{fabriccore.FieldTakeoverPush}}, ""},
		{"AReplayedTipWithNoRecordStopsWithNoDrop", landWith(noRecordOnReplayed, replayed), fabriccore.Answer{}, missing},
		{"ExhaustedRetries", landWith(rejected(2), gaveUp), fabriccore.Answer{},
			`push the takeover entry of run "run" from /weft: origin kept moving through 2 attempts`},
		{"FailedRetryRead", landWith(retried("fetch /weft failed"), gaveUp), fabriccore.Answer{}, "fetch /weft failed"},
	})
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

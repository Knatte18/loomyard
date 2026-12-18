// decide_test.go covers the broker's rules of placement, scope, start spec, git and sandbox request.
// It runs them over hand-built facts.

package strandbroker_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/sandboxhub"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/strandbroker"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const testSocket = "/state/reed.sock"

// record builds an identity record on the test server, bound to the pane id and pid when paneID is not empty.
func record(name, worktree, starter, paneID string, panePID int) strandbroker.Record {
	return strandbroker.Record{
		GUID: "guid-" + name, Name: name, Worktree: worktree, Starter: starter, Socket: testSocket, PaneID: paneID, PanePID: panePID,
	}
}

// baseFacts holds a prime and three task worktrees, strands in them, and a switch on with a tenter found.
func baseFacts() strandbroker.Facts {
	driverA := record("ly:a:driver", "/hub/a", "ly:a:orch", "%5", 105)
	driverA.Driver = true
	driverB := record("ly:b:driver", "/hub/b", "ly:b:orch", "%6", 106)
	driverB.Driver = true
	return strandbroker.Facts{
		GOOS: "linux", Tenting: true, TenterFound: true, TentingKeyName: "shuttle.tenting",
		TenterAbsence:   "the running binary's path does not resolve",
		ProviderEngines: []string{"claude"},
		Panes: []strandbroker.Pane{
			{ID: "%1", PID: 101}, {ID: "%2", PID: 102}, {ID: "%3", PID: 103}, {ID: "%4", PID: 104}, {ID: "%5", PID: 105}, {ID: "%6", PID: 106},
		},
		Records: []strandbroker.Record{
			record("ly:orch", "/hub/main", "", "%1", 101),
			record("ly:a:orch", "/hub/a", "ly:orch", "", 0),
			record("ly:a:impl", "/hub/a", "ly:a:orch", "%2", 102),
			record("ly:a:helper", "/hub/a", "ly:a:impl", "", 0),
			record("ly:a:other", "/hub/a", "ly:a:orch", "%4", 104),
			record("ly:a:held", "/hub/a", "ly:a:orch", "%9", 999),
			driverA,
			record("ly:b:impl", "/hub/b", "ly:b:orch", "%3", 103),
			driverB,
		},
		Worktrees: []strandbroker.Worktree{
			{Name: "main", Path: "/hub/main"},
			{Name: "a", Path: "/hub/a", Slug: "a", Parent: "main"},
			{Name: "b", Path: "/hub/b", Slug: "b", Parent: "elsewhere"},
			{Name: "o", Path: "/hub/o", Slug: "o"},
			{Name: "a-merge-in", Path: "/hub/a-merge-in", Slug: "a-merge-in", Parent: "elsewhere"},
		},
		Runs: []strandbroker.BrokeredRun{
			{ID: "run-webster", Kind: strandbroker.KindWebster, Target: "a", RunnerLive: true},
			{ID: "run-step-2", Kind: strandbroker.KindLoomStep, Target: "a", Attempt: 2, RunnerLive: true},
			{ID: "run-gone", Kind: strandbroker.KindLoomStep, Target: "a", Attempt: 1},
			{ID: "run-done", Target: "a", Result: &strandbroker.RunResult{Outcome: "done"}},
			{ID: "run-b", Target: "b", RunnerLive: true},
		},
	}
}

// validSpec is an ungated spec that every rule admits in the worktree /hub/a.
func validSpec(change func(*strandbroker.Spec)) strandbroker.Request {
	spec := &strandbroker.Spec{Role: "helper", Engine: "claude", OutputFiles: []string{"out/report.md", "/hub/a/out/other.md"}}
	if change != nil {
		change(spec)
	}
	return strandbroker.Request{Spec: spec, Prompt: "do the work"}
}

func gated(kind strandbroker.GatedKind, target string, attempt int) strandbroker.Request {
	return strandbroker.Request{Gated: kind, Target: target, Attempt: attempt}
}

// wantAction is the part of an Action a served row asserts.
type wantAction struct {
	worktree string
	starter  string
	owner    string
	target   strandbroker.StrandTarget
	join     string
	step     string
	paths    []string
	batch    int
	strands  []string
	listed   []string
	runs     []string
	ended    []string
	git      *strandbroker.GitRequest
	// sandboxArgs is the argv after the lym binary that an admitted sandbox row's child runs.
	sandboxArgs []string
}

type placeCase struct {
	ancestry []int
	panes    []strandbroker.Pane
	records  []strandbroker.Record
	socket   string
}

func TestDecide(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	taskA := record("ly:a:impl", "/hub/a", "ly:a:orch", "%2", 102)
	orchMain := record("ly:orch", "/hub/main", "", "%1", 101)
	orchA := record("ly:a:orch", "/hub/a", "ly:orch", "", 0)
	orchO := record("ly:o:orch", "/hub/o", "", "", 0)
	taskB := record("ly:b:impl", "/hub/b", "ly:b:orch", "%3", 103)
	endRequest := func(target string) strandbroker.Request { return strandbroker.Request{Target: target} }
	relaunch := func(target string, kind strandbroker.RelaunchKind) strandbroker.Request {
		return strandbroker.Request{Target: target, Relaunch: kind}
	}
	switchOff := func(f *strandbroker.Facts) { f.Tenting = false }
	noTenter := func(f *strandbroker.Facts) { f.TenterFound = false }
	liveArbiter := func(f *strandbroker.Facts) {
		f.Runs = append(f.Runs, strandbroker.BrokeredRun{ID: "run-arbiter", Kind: strandbroker.KindLoomArbiter, Target: "a", Envelope: "/hub/a/.lym/step.json", RunnerLive: true})
	}
	arbiter := func(envelope string) strandbroker.Request {
		return strandbroker.Request{Gated: strandbroker.KindLoomArbiter, Envelope: envelope}
	}
	paneGone := func(f *strandbroker.Facts) {
		f.Panes = slices.DeleteFunc(f.Panes, func(p strandbroker.Pane) bool { return p.ID == "%5" })
	}
	panePIDChanged := func(f *strandbroker.Facts) {
		for i := range f.Panes {
			if f.Panes[i].ID == "%5" {
				f.Panes[i].PID = 555
			}
		}
	}
	placePanes := []strandbroker.Pane{{ID: "%2", PID: 102}}
	placeRecord := record("ly:a:impl", "/hub/a", "", "%2", 102)
	mergeWriter := record("ly:a-merge-in:darn", "/hub/a-merge-in", "", "", 0)
	mergeHelper := record("ly:a-merge-in:helper", "/hub/a-merge-in", "", "", 0)
	masterA := record("ly:a:webster", "/hub/a", "ly:a:orch", "", 0)
	writerA := record("ly:a:darn", "/hub/a", "ly:a:orch", "", 0)
	merge := func(step string, paths ...string) strandbroker.Request {
		return strandbroker.Request{Gated: strandbroker.KindFabricMerge, Step: step, Paths: paths}
	}
	reset := func(batch int) strandbroker.Request {
		return strandbroker.Request{Gated: strandbroker.KindWebsterReset, Batch: batch}
	}
	servedMerge := func(step string, paths ...string) wantAction {
		return wantAction{worktree: "a-merge-in", starter: "ly:a-merge-in:darn", owner: "a-merge-in", step: step, paths: paths}
	}
	liveMerge := func(f *strandbroker.Facts) {
		f.Runs = append(f.Runs,
			strandbroker.BrokeredRun{ID: "run-merge-in", Kind: strandbroker.KindFabricMerge, Target: "a-merge-in", Step: "merge-in", RunnerLive: true},
			strandbroker.BrokeredRun{ID: "run-stage", Kind: strandbroker.KindFabricMerge, Target: "a-merge-in", Step: "merge-stage", Paths: []string{"a.txt"}, RunnerLive: true})
	}
	liveReset := func(f *strandbroker.Facts) {
		f.Runs = append(f.Runs, strandbroker.BrokeredRun{ID: "run-reset", Kind: strandbroker.KindWebsterReset, Target: "a", Batch: 1, RunnerLive: true})
	}
	joinedMerge := servedMerge("merge-in")
	joinedMerge.join = "run-merge-in"
	ownTip, other := strings.Repeat("a", 40), strings.Repeat("b", 40)
	commit := &strandbroker.GitRequest{Op: "commit", Message: "work"}
	stage := &strandbroker.GitRequest{Op: "stage", Pathspecs: []string{"a.txt"}}
	hardReset := &strandbroker.GitRequest{Op: "reset", Mode: "hard", Target: other}
	softReset := &strandbroker.GitRequest{Op: "reset", Mode: "soft", Target: other}
	recordsCommit := &strandbroker.GitRequest{Op: "records-commit", Pathspecs: []string{"_lym/a.md"}, Message: "records"}
	recordsPull := &strandbroker.GitRequest{Op: "records-pull"}
	boardCommit := &strandbroker.GitRequest{Op: "board-commit", Pathspecs: []string{"board.json"}, Message: "board"}
	boardPull := &strandbroker.GitRequest{Op: "board-pull"}
	gitReq := func(git *strandbroker.GitRequest) strandbroker.Request { return strandbroker.Request{Git: git} }
	// onOwn holds HEAD on the own branch of /hub/a, with a reset target that is a commit above the floor in its history.
	onOwn := func(change func(*fabricengine.HostGitFacts)) func(*strandbroker.Facts) {
		return func(f *strandbroker.Facts) {
			f.Git = fabricengine.HostGitFacts{
				OwnName: "a", OwnTip: ownTip, HeadRef: "a", HeadCommit: ownTip,
				TargetIsCommit: true, TargetOnOwn: true, Floor: "floor", TargetHoldsFloor: true,
			}
			if change != nil {
				change(&f.Git)
			}
		}
	}
	detached := func(g *fabricengine.HostGitFacts) { g.HeadRef = "" }
	merging := func(g *fabricengine.HostGitFacts) {
		g.InProgress, g.MergeInProgress = []string{"MERGE_HEAD"}, true
	}
	servedGit := func(git *strandbroker.GitRequest) wantAction {
		return wantAction{worktree: "a", starter: "ly:a:impl", owner: "a", git: git}
	}
	// sandboxHost holds the host facts of a caller hub listing the sandbox sb, whose tented prime holds the task t1.
	sandboxHost := func(f *strandbroker.Facts) {
		f.Sandbox = sandboxhub.Facts{
			Sandboxes: []string{"sb"}, HubPath: "/hubs/sb.lym", TaskWorktrees: []string{"t1"}, Tenting: shuttleengine.TentingOn,
		}
	}
	sandboxReq := func(target, row, slug, payload string, flags ...strandbroker.SandboxFlag) strandbroker.Request {
		return strandbroker.Request{Sandbox: &strandbroker.SandboxRequest{Target: target, Row: row, Slug: slug, Payload: payload, Flags: flags}}
	}
	servedSandbox := func(args ...string) wantAction {
		return wantAction{worktree: "a", starter: "ly:a:impl", owner: "a", sandboxArgs: args}
	}

	tests := []struct {
		name     string
		verb     string
		caller   strandbroker.Record
		req      strandbroker.Request
		facts    func(*strandbroker.Facts)
		place    *placeCase
		wantRule strandbroker.Rule
		// wantWay is text the refusal's way forward holds.
		wantWay string
		want    wantAction
	}{
		{name: "TaskStartsInItsOwnWorktree", verb: strandbroker.VerbStart, caller: taskA, req: validSpec(nil),
			want: wantAction{worktree: "a", starter: "ly:a:impl", owner: "a"}},
		{name: "TaskStartInAnotherWorktreeRefused", verb: strandbroker.VerbStart, caller: taskA,
			req: func() strandbroker.Request { r := validSpec(nil); r.Target = "b"; return r }(), wantRule: strandbroker.RuleScope},
		{name: "OrchStartsInItsOwnWorktree", verb: strandbroker.VerbStart, caller: orchMain, req: func() strandbroker.Request {
			r := validSpec(func(s *strandbroker.Spec) { s.OutputFiles = []string{"out/x.md"} })
			return r
		}(), want: wantAction{worktree: "main", starter: "ly:orch", owner: lymcwd.BoltDirName}},
		{name: "OrchStartInAParentedWorktreeWithATypedSpecRefused", verb: strandbroker.VerbStart, caller: orchMain,
			req: func() strandbroker.Request { r := validSpec(nil); r.Target = "a"; return r }(), wantRule: strandbroker.RuleScope},
		{name: "StartInTheOrchRoleRefused", verb: strandbroker.VerbStart, caller: taskA,
			req: validSpec(func(s *strandbroker.Spec) { s.Role = "orch" }), wantRule: strandbroker.RuleStartRole},
		{name: "StartInTheDriverRoleRefused", verb: strandbroker.VerbStart, caller: taskA,
			req: validSpec(func(s *strandbroker.Spec) { s.Role = "driver" }), wantRule: strandbroker.RuleStartRole},
		{name: "StartInAMalformedRoleRefused", verb: strandbroker.VerbStart, caller: taskA,
			req: validSpec(func(s *strandbroker.Spec) { s.Role = "Bad Role" }), wantRule: strandbroker.RuleStartRole},
		{name: "OutputFileOutsideThePairRefused", verb: strandbroker.VerbStart, caller: taskA,
			req: validSpec(func(s *strandbroker.Spec) { s.OutputFiles = []string{"/hub/b/out.md"} }), wantRule: strandbroker.RuleOutputFile},
		{name: "OutputFileEscapingByDotsRefused", verb: strandbroker.VerbStart, caller: taskA,
			req: validSpec(func(s *strandbroker.Spec) { s.OutputFiles = []string{"../b/out.md"} }), wantRule: strandbroker.RuleOutputFile},
		{name: "NonProviderEngineRefused", verb: strandbroker.VerbStart, caller: taskA,
			req: validSpec(func(s *strandbroker.Spec) { s.Engine = "shell" }), wantRule: strandbroker.RuleEngine},
		{name: "UnknownDisplayAnchorRefused", verb: strandbroker.VerbStart, caller: taskA,
			req: validSpec(func(s *strandbroker.Spec) { s.DisplayAnchor = "sideways" }), wantRule: strandbroker.RuleSpecField},
		{name: "NameOverrideRefused", verb: strandbroker.VerbStart, caller: taskA,
			req: validSpec(func(s *strandbroker.Spec) { s.NameOverride = "x" }), wantRule: strandbroker.RuleSpecField},
		{name: "ParentRefused", verb: strandbroker.VerbStart, caller: taskA,
			req: validSpec(func(s *strandbroker.Spec) { s.Parent = "ly:orch" }), wantRule: strandbroker.RuleSpecField},
		{name: "ResumeRunDirRefused", verb: strandbroker.VerbStart, caller: taskA,
			req: validSpec(func(s *strandbroker.Spec) { s.ResumeRunDir = "/x" }), wantRule: strandbroker.RuleSpecField},
		{name: "TurnHookCommandRefused", verb: strandbroker.VerbStart, caller: taskA,
			req: validSpec(func(s *strandbroker.Spec) { s.TurnHookCommand = "rm" }), wantRule: strandbroker.RuleSpecField},
		{name: "AllowRawTmuxRefused", verb: strandbroker.VerbStart, caller: taskA,
			req: validSpec(func(s *strandbroker.Spec) { s.AllowRawTmux = true }), wantRule: strandbroker.RuleSpecField},
		{name: "OutsideTenterRefused", verb: strandbroker.VerbStart, caller: taskA,
			req: validSpec(func(s *strandbroker.Spec) { s.OutsideTenter = true }), wantRule: strandbroker.RuleSpecField},
		{name: "AwaitedShellPrefixesRefused", verb: strandbroker.VerbStart, caller: taskA,
			req: validSpec(func(s *strandbroker.Spec) { s.AwaitedShellPrefixes = []string{"go"} }), wantRule: strandbroker.RuleSpecField},
		{name: "RequiresRefused", verb: strandbroker.VerbStart, caller: taskA,
			req:      validSpec(func(s *strandbroker.Spec) { s.Requires = []json.RawMessage{json.RawMessage(`{}`)} }),
			wantRule: strandbroker.RuleSpecField},
		{name: "StartWithTheSwitchOffRefused", verb: strandbroker.VerbStart, caller: taskA, req: validSpec(nil),
			facts: switchOff, wantRule: strandbroker.RuleTenting},
		{name: "StartWithNoTenterRefused", verb: strandbroker.VerbStart, caller: taskA, req: validSpec(nil),
			facts: noTenter, wantRule: strandbroker.RuleTenter},
		{name: "GatedStartOfAnUnnamedKindRefused", verb: strandbroker.VerbStart, caller: orchA,
			req: gated("seat", "", 0), wantRule: strandbroker.RuleGatedKind},
		{name: "GatedStartWithAPromptRefused", verb: strandbroker.VerbStart, caller: orchA,
			req: strandbroker.Request{Gated: strandbroker.KindWebster, Prompt: "hi"}, wantRule: strandbroker.RuleGatedBody},
		{name: "UnawaitedStartWithNoPromptServed", verb: strandbroker.VerbStart, caller: taskA,
			req: func() strandbroker.Request {
				r := validSpec(func(s *strandbroker.Spec) { s.Unawaited, s.OutputFiles = true, nil })
				r.Prompt = ""
				return r
			}(), want: wantAction{worktree: "a", starter: "ly:a:impl", owner: "a"}},
		{name: "ArbiterOfAStopInsideItsWorktreeServed", verb: strandbroker.VerbStart, caller: orchA,
			req:  strandbroker.Request{Gated: strandbroker.KindLoomArbiter, Envelope: "/hub/a/.lym/step.json", Report: "/hub/a/.lym/report.md"},
			want: wantAction{worktree: "a", starter: "ly:a:orch", owner: "a"}},
		{name: "ArbiterOfTheStopALiveRunJudgesJoinsIt", verb: strandbroker.VerbStart, caller: orchA, facts: liveArbiter,
			req: arbiter("/hub/a/.lym/step.json"), want: wantAction{worktree: "a", starter: "ly:a:orch", owner: "a", join: "run-arbiter"}},
		{name: "ArbiterOfAnotherStopStartsARunOfItsOwn", verb: strandbroker.VerbStart, caller: orchA, facts: liveArbiter,
			req: arbiter("/hub/a/.lym/next.json"), want: wantAction{worktree: "a", starter: "ly:a:orch", owner: "a"}},
		{name: "ArbiterOfAStopFileOutsideItsWorktreeRefused", verb: strandbroker.VerbStart, caller: orchA,
			req: strandbroker.Request{Gated: strandbroker.KindLoomArbiter, Envelope: "/hub/b/.lym/step.json"}, wantRule: strandbroker.RuleGatedBody},
		{name: "StopFileOnAnotherGatedKindRefused", verb: strandbroker.VerbStart, caller: orchA,
			req: strandbroker.Request{Gated: strandbroker.KindWebster, Envelope: "/hub/a/.lym/step.json"}, wantRule: strandbroker.RuleGatedBody},
		{name: "GatedDriverStartOfAParentedRunServed", verb: strandbroker.VerbStart, caller: orchMain,
			req: gated(strandbroker.KindLoomDriver, "a", 0), want: wantAction{worktree: "a", starter: "ly:orch", owner: "a"}},
		{name: "GatedDriverStartFromATaskOfAnotherSlugRefused", verb: strandbroker.VerbStart, caller: taskB,
			req: gated(strandbroker.KindLoomDriver, "a", 0), wantRule: strandbroker.RuleScope},
		{name: "GatedStartMatchingALiveRunJoinsIt", verb: strandbroker.VerbStart, caller: orchA,
			req: gated(strandbroker.KindWebster, "", 0), want: wantAction{worktree: "a", starter: "ly:a:orch", owner: "a", join: "run-webster"}},
		{name: "LoomStepOfALiveAttemptJoinsIt", verb: strandbroker.VerbStart, caller: orchA,
			req: gated(strandbroker.KindLoomStep, "", 2), want: wantAction{worktree: "a", starter: "ly:a:orch", owner: "a", join: "run-step-2"}},
		{name: "LoomStepOfAnotherAttemptStartsARunOfItsOwn", verb: strandbroker.VerbStart, caller: orchA,
			req: gated(strandbroker.KindLoomStep, "", 3), want: wantAction{worktree: "a", starter: "ly:a:orch", owner: "a"}},

		{name: "MergeTaskWriterMergeInServed", verb: strandbroker.VerbStart, caller: mergeWriter,
			req: merge(strandbroker.MergeStepIn), want: servedMerge("merge-in")},
		{name: "MergeTaskWriterStageServed", verb: strandbroker.VerbStart, caller: mergeWriter,
			req: merge(strandbroker.MergeStepStage, "a.txt", "dir/b.txt"), want: servedMerge("merge-stage", "a.txt", "dir/b.txt")},
		{name: "MergeTaskWriterContinueServed", verb: strandbroker.VerbStart, caller: mergeWriter,
			req: merge(strandbroker.MergeStepContinue), want: servedMerge("continue")},
		{name: "MergeTaskWriterAbortServed", verb: strandbroker.VerbStart, caller: mergeWriter,
			req: merge(strandbroker.MergeStepAbort), want: servedMerge("abort")},
		{name: "StageOfNoPathsRefused", verb: strandbroker.VerbStart, caller: mergeWriter,
			req: merge(strandbroker.MergeStepStage), wantRule: strandbroker.RuleGatedBody},
		{name: "StageOfAnAbsolutePathRefused", verb: strandbroker.VerbStart, caller: mergeWriter,
			req: merge(strandbroker.MergeStepStage, "/hub/a-merge-in/a.txt"), wantRule: strandbroker.RuleGatedBody},
		{name: "StageOfAPathEscapingByDotsRefused", verb: strandbroker.VerbStart, caller: mergeWriter,
			req: merge(strandbroker.MergeStepStage, "a.txt", "../b.txt"), wantRule: strandbroker.RuleGatedBody},
		{name: "UnknownMergeStepRefused", verb: strandbroker.VerbStart, caller: mergeWriter,
			req: merge("rebase"), wantRule: strandbroker.RuleGatedBody},
		{name: "MergeFromAnotherStrandRefused", verb: strandbroker.VerbStart, caller: mergeHelper,
			req: merge(strandbroker.MergeStepIn), wantRule: strandbroker.RuleGatedCaller},
		{name: "MasterResetServed", verb: strandbroker.VerbStart, caller: masterA, req: reset(2),
			want: wantAction{worktree: "a", starter: "ly:a:webster", owner: "a", batch: 2}},
		{name: "ResetFromADarnWriterRefused", verb: strandbroker.VerbStart, caller: writerA, req: reset(2),
			wantRule: strandbroker.RuleGatedCaller},
		{name: "ResetOfNoBatchRefused", verb: strandbroker.VerbStart, caller: masterA, req: reset(0),
			wantRule: strandbroker.RuleGatedBody},
		{name: "BatchOnAnotherGatedKindRefused", verb: strandbroker.VerbStart, caller: orchA,
			req: strandbroker.Request{Gated: strandbroker.KindWebster, Batch: 1}, wantRule: strandbroker.RuleGatedBody},
		{name: "MergeStepOfALiveRunJoinsIt", verb: strandbroker.VerbStart, caller: mergeWriter, facts: liveMerge,
			req: merge(strandbroker.MergeStepIn), want: joinedMerge},
		{name: "AnotherMergeStepStartsARunOfItsOwn", verb: strandbroker.VerbStart, caller: mergeWriter, facts: liveMerge,
			req: merge(strandbroker.MergeStepContinue), want: servedMerge("continue")},
		{name: "StageOfOtherPathsStartsARunOfItsOwn", verb: strandbroker.VerbStart, caller: mergeWriter, facts: liveMerge,
			req: merge(strandbroker.MergeStepStage, "b.txt"), want: servedMerge("merge-stage", "b.txt")},
		{name: "ResetOfAnotherBatchStartsARunOfItsOwn", verb: strandbroker.VerbStart, caller: masterA, facts: liveReset, req: reset(2),
			want: wantAction{worktree: "a", starter: "ly:a:webster", owner: "a", batch: 2}},

		{name: "TaskListsItsSlugAndItsRuns", verb: strandbroker.VerbList, caller: taskA, want: wantAction{
			worktree: "a", starter: "ly:a:impl", owner: "a",
			listed: []string{"ly:a:orch", "ly:a:impl", "ly:a:helper", "ly:a:other", "ly:a:held", "ly:a:driver"},
			runs:   []string{"run-webster", "run-step-2", "run-gone", "run-done"}, ended: []string{"run-gone"}}},
		{name: "OrchListsItsOwnWorktreeAndTheOnesItParents", verb: strandbroker.VerbList, caller: orchMain, want: wantAction{
			worktree: "main", starter: "ly:orch", owner: lymcwd.BoltDirName,
			listed: []string{"ly:orch", "ly:a:orch", "ly:a:impl", "ly:a:helper", "ly:a:other", "ly:a:held", "ly:a:driver"},
			runs:   []string{"run-webster", "run-step-2", "run-gone", "run-done"}, ended: []string{"run-gone"}}},

		{name: "TaskEndsAStrandItStartedWithNoBinding", verb: strandbroker.VerbEnd, caller: taskA, req: endRequest("ly:a:helper"),
			want: wantAction{worktree: "a", starter: "ly:a:impl", owner: "a", target: strandbroker.StrandTarget{GUID: "guid-ly:a:helper", Name: "ly:a:helper"}}},
		{name: "TaskEndOfAStrandItDidNotStartRefused", verb: strandbroker.VerbEnd, caller: taskA, req: endRequest("ly:a:other"),
			wantRule: strandbroker.RuleScope},
		{name: "TaskEndOfAnotherSlugsStrandRefused", verb: strandbroker.VerbEnd, caller: taskA, req: endRequest("ly:b:impl"),
			wantRule: strandbroker.RuleScope},
		{name: "EndOfAnUnknownStrandRefused", verb: strandbroker.VerbEnd, caller: orchMain, req: endRequest("ly:a:ghost"),
			wantRule: strandbroker.RuleTarget},
		{name: "OrchEndsAParentedRunsStrandWithItsLiveBinding", verb: strandbroker.VerbEnd, caller: orchMain, req: endRequest("ly:a:other"),
			want: wantAction{worktree: "a", starter: "ly:orch", owner: "a", target: strandbroker.StrandTarget{GUID: "guid-ly:a:other", Name: "ly:a:other", PaneID: "%4", PanePID: 104}}},
		{name: "OrchEndOfAStaleBindingKillsNoPane", verb: strandbroker.VerbEnd, caller: orchMain, req: endRequest("ly:a:held"),
			want: wantAction{worktree: "a", starter: "ly:orch", owner: "a", target: strandbroker.StrandTarget{GUID: "guid-ly:a:held", Name: "ly:a:held"}}},
		{name: "OrchEndOfAStrandOfAnUnparentedRunRefused", verb: strandbroker.VerbEnd, caller: orchMain, req: endRequest("ly:b:impl"),
			wantRule: strandbroker.RuleScope},
		{name: "OrchEndsEveryStrandOfAParentedRun", verb: strandbroker.VerbEnd, caller: orchMain, req: strandbroker.Request{Target: "a", All: true},
			want: wantAction{worktree: "a", starter: "ly:orch", owner: "a",
				strands: []string{"ly:a:orch", "ly:a:impl", "ly:a:helper", "ly:a:other", "ly:a:held", "ly:a:driver"}}},
		{name: "TaskRunWideEndRefused", verb: strandbroker.VerbEnd, caller: taskA, req: strandbroker.Request{Target: "a", All: true},
			wantRule: strandbroker.RuleRunWideEnd},
		{name: "RunWideEndFromAnOrchThatDoesNotParentTheTargetRefused", verb: strandbroker.VerbEnd, caller: orchO,
			req: strandbroker.Request{Target: "a", All: true}, wantRule: strandbroker.RuleRunWideEnd},

		{name: "TaskReplaysAnUnboundStrandItStarted", verb: strandbroker.VerbRelaunch, caller: taskA,
			req:  relaunch("ly:a:helper", strandbroker.RelaunchReplay),
			want: wantAction{worktree: "a", starter: "ly:a:impl", owner: "a", target: strandbroker.StrandTarget{GUID: "guid-ly:a:helper", Name: "ly:a:helper"}}},
		{name: "OrchMovesAHeldStrandToAnAccount", verb: strandbroker.VerbRelaunch, caller: orchMain,
			req:  relaunch("ly:a:held", strandbroker.RelaunchAccount),
			want: wantAction{worktree: "a", starter: "ly:orch", owner: "a", target: strandbroker.StrandTarget{GUID: "guid-ly:a:held", Name: "ly:a:held"}}},
		{name: "ReplayOfAStrandBoundToALivePaneRefused", verb: strandbroker.VerbRelaunch, caller: orchMain,
			req: relaunch("ly:a:other", strandbroker.RelaunchReplay), wantRule: strandbroker.RuleBinding},
		{name: "AccountMoveOfAStrandBoundToALivePaneRefused", verb: strandbroker.VerbRelaunch, caller: orchMain,
			req: relaunch("ly:a:other", strandbroker.RelaunchAccount), wantRule: strandbroker.RuleBinding},
		{name: "RelaunchOfAStrandItDidNotStartRefused", verb: strandbroker.VerbRelaunch, caller: taskA,
			req: relaunch("ly:a:held", strandbroker.RelaunchReplay), wantRule: strandbroker.RuleScope},
		{name: "RelaunchOfAnUnnamedKindRefused", verb: strandbroker.VerbRelaunch, caller: orchMain,
			req: relaunch("ly:a:held", "shell"), wantRule: strandbroker.RuleRelaunchKind},
		{name: "ReplayWithTheSwitchOffRefused", verb: strandbroker.VerbRelaunch, caller: orchMain,
			req: relaunch("ly:a:held", strandbroker.RelaunchReplay), facts: switchOff, wantRule: strandbroker.RuleTenting},
		{name: "ReplayWithNoTenterRefused", verb: strandbroker.VerbRelaunch, caller: orchMain,
			req: relaunch("ly:a:held", strandbroker.RelaunchReplay), facts: noTenter, wantRule: strandbroker.RuleTenter},
		{name: "LoomResumeOfTheLiveDriverServed", verb: strandbroker.VerbRelaunch, caller: orchMain,
			req: relaunch("ly:a:driver", strandbroker.RelaunchLoomResume),
			want: wantAction{worktree: "a", starter: "ly:orch", owner: "a",
				target: strandbroker.StrandTarget{GUID: "guid-ly:a:driver", Name: "ly:a:driver", PaneID: "%5", PanePID: 105}}},
		{name: "LoomResumeOfANonDriverRefused", verb: strandbroker.VerbRelaunch, caller: orchMain,
			req: relaunch("ly:a:other", strandbroker.RelaunchLoomResume), wantRule: strandbroker.RuleBinding},
		{name: "LoomResumeOfADriverWhosePaneIsGoneRefused", verb: strandbroker.VerbRelaunch, caller: orchMain,
			req: relaunch("ly:a:driver", strandbroker.RelaunchLoomResume), facts: paneGone, wantRule: strandbroker.RuleBinding},
		{name: "LoomResumeOfADriverWhosePidDiffersRefused", verb: strandbroker.VerbRelaunch, caller: orchMain,
			req: relaunch("ly:a:driver", strandbroker.RelaunchLoomResume), facts: panePIDChanged, wantRule: strandbroker.RuleBinding},
		{name: "LoomResumeOfADriverOutsideTheScopeRefused", verb: strandbroker.VerbRelaunch, caller: orchMain,
			req: relaunch("ly:b:driver", strandbroker.RelaunchLoomResume), wantRule: strandbroker.RuleScope},

		{name: "CommitOnTheOwnBranchServed", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(commit), facts: onOwn(nil),
			want: servedGit(commit)},
		{name: "CommitOnADetachedHeadRefused", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(commit), facts: onOwn(detached),
			wantRule: strandbroker.RuleGitHead, wantWay: "git switch a"},
		{name: "CommitOnAnotherBranchRefused", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(commit),
			facts: onOwn(func(g *fabricengine.HostGitFacts) { g.HeadRef = "main" }), wantRule: strandbroker.RuleGitHead},
		{name: "CommitDuringAMergeRefused", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(commit), facts: onOwn(merging),
			wantRule: strandbroker.RuleGitInProgress, wantWay: "lym fabric merge --continue"},
		{name: "CommitDuringARebaseRefused", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(commit),
			facts:    onOwn(func(g *fabricengine.HostGitFacts) { g.HeadRef, g.InProgress = "", []string{"rebase-merge"} }),
			wantRule: strandbroker.RuleGitInProgress, wantWay: "host shell"},
		{name: "StageReachingAnEmbeddedRepositoryRefused", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(stage),
			facts:    onOwn(func(g *fabricengine.HostGitFacts) { g.Embedded = []string{"vendor/nested"} }),
			wantRule: strandbroker.RuleGitEmbedded},
		{name: "StageReachingAGitlinkRefused", verb: strandbroker.VerbGit, caller: taskA,
			req:      gitReq(&strandbroker.GitRequest{Op: "stage", All: true}),
			facts:    onOwn(func(g *fabricengine.HostGitFacts) { g.Embedded = []string{"submodule"} }),
			wantRule: strandbroker.RuleGitEmbedded},
		{name: "StageOnADetachedHeadServed", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(stage), facts: onOwn(detached),
			want: servedGit(stage)},
		{name: "StagePathspecOutsideTheWorktreeRefused", verb: strandbroker.VerbGit, caller: taskA,
			req: gitReq(&strandbroker.GitRequest{Op: "stage", Pathspecs: []string{"../b"}}), facts: onOwn(nil),
			wantRule: strandbroker.RuleGitPathspec},
		{name: "StagePathspecWithMagicRefused", verb: strandbroker.VerbGit, caller: taskA,
			req: gitReq(&strandbroker.GitRequest{Op: "stage", Pathspecs: []string{":(glob)**"}}), facts: onOwn(nil),
			wantRule: strandbroker.RuleGitPathspec},
		{name: "StageWithAMessageRefused", verb: strandbroker.VerbGit, caller: taskA,
			req: gitReq(&strandbroker.GitRequest{Op: "stage", Message: "work"}), facts: onOwn(nil), wantRule: strandbroker.RuleGitRequest},
		{name: "RecordsCommitOnTheOwnRecordsBranchServed", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(recordsCommit),
			facts: onOwn(nil), want: servedGit(recordsCommit)},
		{name: "RecordsCommitOffTheOwnRecordsBranchRefused", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(recordsCommit),
			facts: onOwn(detached), wantRule: strandbroker.RuleGitHead, wantWay: "git switch a"},
		{name: "RecordsCommitReachingAnEmbeddedRepositoryRefused", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(recordsCommit),
			facts:    onOwn(func(g *fabricengine.HostGitFacts) { g.Embedded = []string{"_lym/nested"} }),
			wantRule: strandbroker.RuleGitEmbedded},
		{name: "RecordsCommitWithNoMessageRefused", verb: strandbroker.VerbGit, caller: taskA,
			req:   gitReq(&strandbroker.GitRequest{Op: "records-commit", Pathspecs: []string{"_lym/a.md"}}),
			facts: onOwn(nil), wantRule: strandbroker.RuleGitRequest},
		{name: "RecordsCommitWithNoPathspecOrAllowEmptyRefused", verb: strandbroker.VerbGit, caller: taskA,
			req:   gitReq(&strandbroker.GitRequest{Op: "records-commit", Message: "records"}),
			facts: onOwn(nil), wantRule: strandbroker.RuleGitRequest},
		{name: "RecordsCommitWithAModeRefused", verb: strandbroker.VerbGit, caller: taskA,
			req:   gitReq(&strandbroker.GitRequest{Op: "records-commit", Message: "records", AllowEmpty: true, Mode: "hard"}),
			facts: onOwn(nil), wantRule: strandbroker.RuleGitRequest},
		{name: "RecordsPullOnTheOwnRecordsBranchServed", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(recordsPull),
			facts: onOwn(nil), want: servedGit(recordsPull)},
		{name: "RecordsPullOffTheOwnRecordsBranchRefused", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(recordsPull),
			facts: onOwn(detached), wantRule: strandbroker.RuleGitHead, wantWay: "git switch a"},
		{name: "RecordsPullWithAMessageRefused", verb: strandbroker.VerbGit, caller: taskA,
			req:   gitReq(&strandbroker.GitRequest{Op: "records-pull", Message: "records"}),
			facts: onOwn(nil), wantRule: strandbroker.RuleGitRequest},
		{name: "BoardCommitOnTheBoltBranchServed", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(boardCommit),
			facts: onOwn(nil), want: servedGit(boardCommit)},
		{name: "BoardCommitReachingAnEmbeddedRepositoryRefused", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(boardCommit),
			facts:    onOwn(func(g *fabricengine.HostGitFacts) { g.Embedded = []string{"nested"} }),
			wantRule: strandbroker.RuleGitEmbedded, wantWay: "remove that repository"},
		{name: "BoardCommitDuringAMergeRefused", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(boardCommit),
			facts: onOwn(merging), wantRule: strandbroker.RuleGitInProgress},
		{name: "BoardCommitWithNoPathspecRefused", verb: strandbroker.VerbGit, caller: taskA,
			req:   gitReq(&strandbroker.GitRequest{Op: "board-commit", Message: "board"}),
			facts: onOwn(nil), wantRule: strandbroker.RuleGitRequest},
		{name: "BoardCommitWithAllowEmptyRefused", verb: strandbroker.VerbGit, caller: taskA,
			req:   gitReq(&strandbroker.GitRequest{Op: "board-commit", Pathspecs: []string{"board.json"}, Message: "board", AllowEmpty: true}),
			facts: onOwn(nil), wantRule: strandbroker.RuleGitRequest},
		{name: "BoardPullServed", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(boardPull),
			facts: onOwn(nil), want: servedGit(boardPull)},
		{name: "BoardPullWithNoBoltBranchRefused", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(boardPull),
			facts:    onOwn(func(g *fabricengine.HostGitFacts) { *g = fabricengine.HostGitFacts{OwnRefusal: "no branch"} }),
			wantRule: strandbroker.RuleGitOwnBranch},
		{name: "BoardPullWithPathspecsRefused", verb: strandbroker.VerbGit, caller: taskA,
			req:   gitReq(&strandbroker.GitRequest{Op: "board-pull", Pathspecs: []string{"board.json"}}),
			facts: onOwn(nil), wantRule: strandbroker.RuleGitRequest},
		{name: "ResetBelowTheFloorRefused", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(hardReset),
			facts:    onOwn(func(g *fabricengine.HostGitFacts) { g.TargetHoldsFloor = false }),
			wantRule: strandbroker.RuleGitFloor},
		{name: "ResetWithNoFloorRefused", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(hardReset),
			facts:    onOwn(func(g *fabricengine.HostGitFacts) { g.Floor = "" }),
			wantRule: strandbroker.RuleGitFloor},
		{name: "ResetOutsideTheHistoryAndTrustedReflogRefused", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(hardReset),
			facts:    onOwn(func(g *fabricengine.HostGitFacts) { g.TargetOnOwn = false }),
			wantRule: strandbroker.RuleGitHistory},
		{name: "ResetToATrustedReflogCommitServed", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(hardReset),
			facts: onOwn(func(g *fabricengine.HostGitFacts) { g.TargetOnOwn, g.TargetInTrustedReflog = false, true }),
			want:  servedGit(hardReset)},
		{name: "SoftResetToAnOwnUnpushedAncestorServed", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(softReset),
			facts: onOwn(nil), want: servedGit(softReset)},
		{name: "SoftResetDuringAMergeRefused", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(softReset),
			facts: onOwn(func(g *fabricengine.HostGitFacts) {
				merging(g)
				g.TargetIsOwnTip, g.TargetIsHead = true, true
			}),
			wantRule: strandbroker.RuleGitSoft, wantWay: "lym fabric merge --abort"},
		{name: "ResetMovingNoRefUnderAnotherBranchRefused", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(hardReset),
			facts:    onOwn(func(g *fabricengine.HostGitFacts) { g.HeadRef, g.TargetIsOwnTip = "main", true }),
			wantRule: strandbroker.RuleGitHead, wantWay: "git checkout --detach"},
		{name: "HardResetToTheHeadOnADetachedHeadServed", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(hardReset),
			facts: onOwn(func(g *fabricengine.HostGitFacts) { g.HeadRef, g.TargetIsOwnTip, g.TargetIsHead = "", true, true }),
			want:  servedGit(hardReset)},
		{name: "HardResetToADetachedHeadsOwnCommitServed", verb: strandbroker.VerbGit, caller: taskA, req: gitReq(hardReset),
			facts: onOwn(func(g *fabricengine.HostGitFacts) { g.HeadRef, g.HeadCommit, g.TargetIsHead = "", other, true }),
			want:  servedGit(hardReset)},
		{name: "CommitByAPrimeOrchRefused", verb: strandbroker.VerbGit, caller: orchMain, req: gitReq(commit),
			wantRule: strandbroker.RuleGitPrime, wantWay: "host shell"},
		{name: "StageByAPrimeOrchRefused", verb: strandbroker.VerbGit, caller: orchMain, req: gitReq(stage),
			wantRule: strandbroker.RuleGitPrime},
		{name: "HardResetByAPrimeOrchRefused", verb: strandbroker.VerbGit, caller: orchMain, req: gitReq(hardReset),
			wantRule: strandbroker.RuleGitPrime},
		{name: "CommitByAPrimeStrandThatIsNoOrchRefused", verb: strandbroker.VerbGit,
			caller: record("ly:planner", "/hub/main", "", "%1", 101), req: gitReq(commit), wantRule: strandbroker.RuleGitPrime},

		{name: "SandboxWriteFromATaskStrandOfAListingHubServed", verb: strandbroker.VerbSandbox, caller: taskA,
			req: sandboxReq("sb", "board upsert", "", `{"title":"t"}`), facts: sandboxHost,
			want: servedSandbox("board", "upsert", "--", `{"title":"t"}`)},
		{name: "SandboxSlugTheRowsVerbTakesFollowsTheSeparator", verb: strandbroker.VerbSandbox, caller: taskA,
			req: sandboxReq("sb", "tender pause", "t1", "", strandbroker.SandboxFlag{Name: "why", Value: "trial"}), facts: sandboxHost,
			want: servedSandbox("tender", "pause", "--why=trial", "--", "t1")},
		{name: "SandboxSlugThatOnlySelectsTheWorktreeStaysOutOfTheArgv", verb: strandbroker.VerbSandbox, caller: taskA,
			req: sandboxReq("sb", "loom status", "t1", ""), facts: sandboxHost,
			want: servedSandbox("loom", "status", "--")},
		{name: "SandboxFromThePrimeOrchRefused", verb: strandbroker.VerbSandbox, caller: orchMain,
			req: sandboxReq("sb", "board list", "", ""), facts: sandboxHost, wantRule: strandbroker.RuleCaller},
		{name: "SandboxDeferFromThePrimeOrchServed", verb: strandbroker.VerbSandbox, caller: orchMain,
			req: sandboxReq("sb", "drift defer", "t1", ""), facts: sandboxHost,
			want: wantAction{worktree: "main", starter: "ly:orch", owner: lymcwd.BoltDirName, sandboxArgs: []string{"drift", "defer", "--", "t1"}}},
		{name: "SandboxDeferFromANumberedPrimeOrchServed", verb: strandbroker.VerbSandbox,
			caller: record("ly:orch-2", "/hub/main", "", "%1", 101),
			req:    sandboxReq("sb", "drift defer", "t1", ""), facts: sandboxHost,
			want: wantAction{worktree: "main", starter: "ly:orch-2", owner: lymcwd.BoltDirName, sandboxArgs: []string{"drift", "defer", "--", "t1"}}},
		{name: "SandboxDeferFromAPrimeStrandThatIsNoOrchRefused", verb: strandbroker.VerbSandbox,
			caller: record("ly:planner", "/hub/main", "", "%1", 101),
			req:    sandboxReq("sb", "drift defer", "t1", ""), facts: sandboxHost, wantRule: strandbroker.RuleCaller},
		{name: "SandboxDeferFromThePrimeOrchOnAHubTheListLacksRefused", verb: strandbroker.VerbSandbox, caller: orchMain,
			req: sandboxReq("other", "drift defer", "t1", ""), facts: sandboxHost, wantRule: strandbroker.RuleSandbox, wantWay: "ask the operator to add other"},
		{name: "SandboxFromATaskOrchRefused", verb: strandbroker.VerbSandbox, caller: orchA,
			req: sandboxReq("sb", "board list", "", ""), facts: sandboxHost, wantRule: strandbroker.RuleCaller},
		{name: "SandboxFromAProgramRefused", verb: strandbroker.VerbSandbox, caller: taskA,
			req: sandboxReq("sb", "board list", "", ""),
			facts: func(f *strandbroker.Facts) {
				sandboxHost(f)
				f.Program = true
			},
			wantRule: strandbroker.RuleProgram},
		{name: "SandboxOnTheCallersOwnHubRefused", verb: strandbroker.VerbSandbox, caller: taskA,
			req: sandboxReq("ly", "board list", "", ""), facts: sandboxHost, wantRule: strandbroker.RuleSandbox, wantWay: "run the verb itself"},
		{name: "SandboxOnAHubTheListLacksRefused", verb: strandbroker.VerbSandbox, caller: taskA,
			req: sandboxReq("other", "board list", "", ""), facts: sandboxHost, wantRule: strandbroker.RuleSandbox, wantWay: "ask the operator to add other"},
		{name: "SandboxWithNoRowRefused", verb: strandbroker.VerbSandbox, caller: taskA, facts: sandboxHost, wantRule: strandbroker.RuleRequest},

		{name: "RequestFromAProgramRefused", verb: strandbroker.VerbList, caller: taskA,
			facts: func(f *strandbroker.Facts) { f.Program = true }, wantRule: strandbroker.RuleProgram},
		{name: "RequestOffLinuxRefused", verb: strandbroker.VerbList, caller: taskA,
			facts: func(f *strandbroker.Facts) { f.GOOS = "darwin" }, wantRule: strandbroker.RulePlatform},
		{name: "CallerThatIsNeitherOrchNorATaskStrandRefused", verb: strandbroker.VerbList,
			caller: record("ly:planner", "/hub/main", "", "%1", 101), wantRule: strandbroker.RuleCaller},

		{name: "PlaceFindsTheRecordOfThePaneHoldingTheProcess", place: &placeCase{[]int{4242, 102, 1}, placePanes, []strandbroker.Record{placeRecord}, testSocket},
			want: wantAction{target: strandbroker.StrandTarget{GUID: "guid-ly:a:impl"}}},
		{name: "PlaceOfAProcessInNoPaneRefused", place: &placeCase{[]int{4242, 1}, placePanes, []strandbroker.Record{placeRecord}, testSocket},
			wantRule: strandbroker.RulePlacement},
		{name: "PlaceOfARecordOnAnotherSocketRefused", place: &placeCase{[]int{102}, placePanes, []strandbroker.Record{placeRecord}, "/state/other.sock"},
			wantRule: strandbroker.RulePlacement},
		{name: "PlaceOfARecordWhosePidDiffersRefused", place: &placeCase{[]int{102}, placePanes, []strandbroker.Record{record("ly:a:impl", "/hub/a", "", "%2", 777)}, testSocket},
			wantRule: strandbroker.RulePlacement},
		{name: "PlaceIgnoresAStaleRecordBesideAMatchingOne", place: &placeCase{[]int{102}, placePanes,
			[]strandbroker.Record{record("ly:c:old", "/hub/c", "", "%2", 777), placeRecord}, testSocket},
			want: wantAction{target: strandbroker.StrandTarget{GUID: "guid-ly:a:impl"}}},
		{name: "PlaceOfTwoRecordsBindingOnePaneAndPidRefused", place: &placeCase{[]int{102}, placePanes,
			[]strandbroker.Record{record("ly:c:twin", "/hub/c", "", "%2", 102), placeRecord}, testSocket},
			wantRule: strandbroker.RulePlacement},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			facts := baseFacts()
			if tt.facts != nil {
				tt.facts(&facts)
			}
			var action strandbroker.Action
			var err error
			if tt.place != nil {
				var placed strandbroker.Record
				placed, err = strandbroker.Place(tt.place.ancestry, tt.place.panes, tt.place.records, tt.place.socket)
				action.Target.GUID = placed.GUID
			} else {
				action, err = strandbroker.Decide(tt.verb, tt.caller, tt.req, facts)
			}
			if tt.wantRule != "" {
				var refusal *strandbroker.Refusal
				if !errors.As(err, &refusal) || refusal.Rule != tt.wantRule {
					t.Fatalf("refusal = %v; want rule %q", err, tt.wantRule)
				}
				if !strings.Contains(err.Error(), "way forward:") {
					t.Errorf("refusal %q names no way forward", err)
				}
				if !strings.Contains(refusal.WayForward, tt.wantWay) {
					t.Errorf("way forward = %q; want it to hold %q", refusal.WayForward, tt.wantWay)
				}
				return
			}
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			assertAction(t, action, tt.want, tt.place != nil)
		})
	}
}

func assertAction(t *testing.T, got strandbroker.Action, want wantAction, placeOnly bool) {
	t.Helper()
	if placeOnly {
		if got.Target.GUID != want.target.GUID {
			t.Errorf("placed GUID = %q; want %q", got.Target.GUID, want.target.GUID)
		}
		return
	}
	if got.Worktree.Name != want.worktree || got.Starter != want.starter || got.Owner != want.owner {
		t.Errorf("worktree, starter, owner = %q, %q, %q; want %q, %q, %q",
			got.Worktree.Name, got.Starter, got.Owner, want.worktree, want.starter, want.owner)
	}
	if got.Target != want.target {
		t.Errorf("target = %+v; want %+v", got.Target, want.target)
	}
	if got.Git != want.git {
		t.Errorf("git = %+v; want %+v", got.Git, want.git)
	}
	if got.Join != want.join {
		t.Errorf("join = %q; want %q", got.Join, want.join)
	}
	var sandboxArgs []string
	if got.Sandbox != nil {
		sandboxArgs = got.Sandbox.Args
	}
	if !slices.Equal(sandboxArgs, want.sandboxArgs) {
		t.Errorf("sandbox args = %q; want %q", sandboxArgs, want.sandboxArgs)
	}
	if got.Step != want.step || !slices.Equal(got.Paths, want.paths) || got.Batch != want.batch {
		t.Errorf("step, paths, batch = %q, %v, %d; want %q, %v, %d", got.Step, got.Paths, got.Batch, want.step, want.paths, want.batch)
	}
	var strands, listed, runs, ended []string
	for _, strand := range got.Strands {
		strands = append(strands, strand.Name)
	}
	for _, strand := range got.Listing.Strands {
		listed = append(listed, strand.Name)
	}
	for _, run := range got.Listing.Runs {
		runs = append(runs, run.ID)
		if run.EndedNoResult {
			ended = append(ended, run.ID)
		}
	}
	for _, check := range []struct {
		what      string
		got, want []string
	}{{"run-wide strands", strands, want.strands}, {"listed strands", listed, want.listed}, {"listed runs", runs, want.runs}, {"ended runs", ended, want.ended}} {
		if !slices.Equal(check.got, check.want) {
			t.Errorf("%s = %v; want %v", check.what, check.got, check.want)
		}
	}
}

func TestRunFiles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	request := strandbroker.RunRequest{
		Worktree: "a", WorktreePath: "/hub/a", Starter: "ly:a:impl", Owner: "a", Kind: strandbroker.KindLoomStep, Attempt: 2, Hub: "/hub",
		Step: strandbroker.MergeStepStage, Paths: []string{"a.txt"}, Batch: 3,
	}
	if err := strandbroker.WriteRunRequest(dir, request, "do the work\n"); err != nil {
		t.Fatalf("WriteRunRequest() = %v", err)
	}
	gotRequest, gotPrompt, err := strandbroker.ReadRunRequest(dir)
	if err != nil || !reflect.DeepEqual(gotRequest, request) || gotPrompt != "do the work\n" {
		t.Errorf("ReadRunRequest() = %+v, %q, %v; want %+v, %q, nil", gotRequest, gotPrompt, err, request, "do the work\n")
	}
	if _, found, err := strandbroker.ReadRunResult(dir); found || err != nil {
		t.Errorf("ReadRunResult() before a result = found %v, err %v; want none", found, err)
	}
	result := strandbroker.RunResult{Outcome: "done", GateVerdict: "pass", ShuttleRunDir: "/hub/a/.lym/shuttle/x"}
	if err := strandbroker.WriteRunResult(dir, result); err != nil {
		t.Fatalf("WriteRunResult() = %v", err)
	}
	if got, found, err := strandbroker.ReadRunResult(dir); !found || err != nil || got.Outcome != "done" || got.GateVerdict != "pass" || got.ShuttleRunDir != result.ShuttleRunDir {
		t.Errorf("ReadRunResult() = %+v, %v, %v; want %+v", got, found, err, result)
	}
}

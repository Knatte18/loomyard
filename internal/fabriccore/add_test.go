// add_test.go tests the flow of an add, the verdict it ends in and the inverse list that rolls it back.

package fabriccore_test

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// addReadFields are the reads an add asks for before its first action, in order.
var addReadFields = []fabriccore.Field{
	fabriccore.FieldAddBranches, fabriccore.FieldAddSource, fabriccore.FieldAddTarget,
	fabriccore.FieldAddStores, fabriccore.FieldAddHead, fabriccore.FieldAddProbes,
}

// forkingAdd returns the facts of an add that forks a new pair and has passed every read, as change leaves them.
func forkingAdd(change func(*fabriccore.AddFacts)) fabriccore.AddFacts {
	facts := fabriccore.AddFacts{
		Slug: "pt", RunsRootRel: "runs", ActingWorktree: "prime",
		CodePath: "/hub/pt", RecordsPath: "/hub/pt-weft",
		CodeBranch: "pt", RecordsBranch: "pt-weft",
		HasRemote: true, RecordsRepo: true, HeadBranch: "trunk",
		Read: map[fabriccore.Field]bool{},
	}
	for _, field := range addReadFields {
		facts.Read[field] = true
	}
	if change != nil {
		change(&facts)
	}
	return facts
}

// describeAction names an action by its kind, with its store and an origin mark when set.
func describeAction(action fabriccore.Action) string {
	parts := []string{string(action.Kind)}
	if action.Store != "" {
		parts = append(parts, string(action.Store))
	}
	if action.Origin {
		parts = append(parts, "origin")
	}
	return strings.Join(parts, " ")
}

// walkAdd drives the rule with every action succeeding, producing what the engine's runners produce.
// The resolve finds the records branch, and tracked is whether the fork's start point tracks run records.
// It returns the snapshot it ends on and whether the origin record was asked for.
func walkAdd(t *testing.T, facts fabriccore.AddFacts, tracked bool) (snapshot fabriccore.Snapshot, askedOrigin bool) {
	t.Helper()
	facts.Read = maps.Clone(facts.Read)
	snapshot.Add = facts
	for range 40 {
		answer := fabriccore.AddRule(snapshot)
		switch {
		case answer.Phase != "":
			if want := read(fabriccore.PhaseUnderLock, fabriccore.FieldAddOriginRecord); !reflect.DeepEqual(answer, want) {
				t.Fatalf("answer = %+v; want %+v", answer, want)
			}
			askedOrigin = true
			snapshot.Add.Read[fabriccore.FieldAddOriginRecord] = true
		case len(answer.Actions) == 1:
			outcomes := ranActions(false, answer.Actions[0])
			switch answer.Actions[0].Kind {
			case fabriccore.ActionWeftBranchResolve:
				outcomes[0].Produced.BranchExists = true
			case fabriccore.ActionRecordsFork:
				outcomes[0].Produced.Tracked = tracked
			}
			snapshot.Outcomes = append(snapshot.Outcomes, outcomes...)
		default:
			if !reflect.DeepEqual(answer, fabriccore.Answer{}) {
				t.Fatalf("answer = %+v; want one action, a read or the end", answer)
			}
			return snapshot, askedOrigin
		}
	}
	t.Fatal("the flow did not end")
	return snapshot, askedOrigin
}

// ranNames describes the actions the snapshot ran.
func ranNames(snapshot fabriccore.Snapshot) []string {
	var names []string
	for _, outcome := range snapshot.Outcomes {
		names = append(names, describeAction(outcome.Action))
	}
	return names
}

func TestAddFlow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// upTo is the snapshot of an add that has made the first reads, as change leaves its facts.
	upTo := func(reads int, change func(*fabriccore.AddFacts)) fabriccore.Snapshot {
		return fabriccore.Snapshot{Add: forkingAdd(func(facts *fabriccore.AddFacts) {
			for _, field := range addReadFields[reads:] {
				delete(facts.Read, field)
			}
			if change != nil {
				change(facts)
			}
		})}
	}
	failure := errors.New("read failed")
	done := fabriccore.Answer{}
	regenerate := fabriccore.Answer{Actions: []fabriccore.Action{{Kind: fabriccore.ActionWorkspaceRegenerate, Message: "add"}}}
	gcOff := fabriccore.Action{Kind: fabriccore.ActionStoreGCOff}
	drop := fabriccore.Action{Kind: fabriccore.ActionTrackingDrop, Store: fabriccore.StoreRecords, Ref: "pt-weft"}
	fetch := fabriccore.Action{Kind: fabriccore.ActionBranchFetch, Store: fabriccore.StoreCode, Ref: "pt"}
	stray := fabriccore.Action{Kind: fabriccore.ActionStrayPathRemove, Path: "/hub/pt"}

	// failedAt is a snapshot past every read whose last action failed.
	failedAt := func(actions ...fabriccore.Action) fabriccore.Snapshot {
		snapshot := upTo(len(addReadFields), nil)
		snapshot.Outcomes = ranActions(true, actions...)
		return snapshot
	}
	thenRegenerated := func(snapshot fabriccore.Snapshot) fabriccore.Snapshot {
		snapshot.Outcomes = append(snapshot.Outcomes, ranActions(false, regenerate.Actions...)...)
		return snapshot
	}

	checkFlow(t, fabriccore.AddRule, []flowRow{
		{"AsksTheBranchesFirst", upTo(0, nil), read(fabriccore.PhasePreLock, fabriccore.FieldAddBranches)},
		{"ThenTheSourceUnderTheHold", upTo(1, nil), read(fabriccore.PhaseUnderLock, fabriccore.FieldAddSource)},
		{"ThenTheTarget", upTo(2, nil), read(fabriccore.PhaseUnderLock, fabriccore.FieldAddTarget)},
		{"ThenTheStores", upTo(3, nil), read(fabriccore.PhaseUnderLock, fabriccore.FieldAddStores)},
		{"ThenTheHead", upTo(4, nil), read(fabriccore.PhaseUnderLock, fabriccore.FieldAddHead)},
		{"ThenTheProbes", upTo(5, nil), read(fabriccore.PhaseOrigin, fabriccore.FieldAddProbes)},
		{"AFailedBranchReadEnds", upTo(1, func(f *fabriccore.AddFacts) { f.BranchesErr = failure }), done},
		{"AFailedSourceReadEnds", upTo(2, func(f *fabriccore.AddFacts) { f.SourceErr = failure }), done},
		{"ADirtySourceEnds", upTo(2, func(f *fabriccore.AddFacts) { f.SourceDirty = []string{"a"} }), done},
		{"AnExistingBranchEndsBeforeTheTarget", upTo(2, func(f *fabriccore.AddFacts) { f.CodeBranchExists = true }), done},
		{"AnAdoptedBranchGoesOn", upTo(2, func(f *fabriccore.AddFacts) { f.CodeBranchExists, f.AdoptLocal = true, true }), read(fabriccore.PhaseUnderLock, fabriccore.FieldAddTarget)},
		{"ATakenTargetEndsBeforeTheStores", upTo(3, func(f *fabriccore.AddFacts) { f.TargetStands = true }), done},
		{"AStopInTheStoresEndsBeforeTheHead", upTo(4, func(f *fabriccore.AddFacts) { f.HasRemote = false }), done},
		{"ADetachedHeadEndsBeforeTheProbes", upTo(5, func(f *fabriccore.AddFacts) { f.HeadDetachedUnborn = true }), done},
		{"AFailedFetchRegenerates", failedAt(gcOff, drop, fetch), regenerate},
		{"AFailedFetchThenEnds", thenRegenerated(failedAt(gcOff, drop, fetch)), done},
		{"ARefusedStrayPathRemovalRegenerates", failedAt(gcOff, drop, stray), regenerate},
		{"AFailedTrackingDropRegenerates", failedAt(gcOff, drop), regenerate},
	})

	t.Run("Actions", func(t *testing.T) {
		t.Parallel()
		forkedAfterGCOff := []string{
			"worktree_add code", "hook_install", "records_fork", "junction_wire",
			"origin_record_write", "commit records", "seam_call", "workspace_regenerate",
		}
		adopted := func(between ...string) []string {
			return slices.Concat([]string{"store_gc_off"}, between)
		}
		forked := adopted(forkedAfterGCOff...)
		tests := []struct {
			name        string
			change      func(*fabriccore.AddFacts)
			want        []string
			askedOrigin bool
		}{
			{name: "FromTheActingWorktree", want: forked},
			{name: "FromAParent", change: func(f *fabriccore.AddFacts) { f.Parent = "beam" }, want: forked},
			{
				name:   "DropsTheTrackingOfBranchesOriginLacks",
				change: func(f *fabriccore.AddFacts) { f.RecordsAbsentOnOrigin, f.CodeAbsentOnOrigin = true, true },
				want:   adopted(slices.Concat([]string{"tracking_drop records", "tracking_drop code"}, forkedAfterGCOff)...),
			},
			{
				name:   "WithoutGitCommitsNoOriginRecord",
				change: func(f *fabriccore.AddFacts) { f.SkipGit = true },
				want: adopted("worktree_add code", "hook_install", "records_fork", "junction_wire",
					"origin_record_write", "seam_call", "workspace_regenerate"),
			},
			{
				name: "AdoptOnlyOverALiveRecordsBranch",
				change: func(f *fabriccore.AddFacts) {
					f.AdoptOnly, f.AdoptLocal, f.CodeBranchExists, f.RecordsLive = true, true, true, true
				},
				want: adopted("worktree_add code", "hook_install", "weft_branch_resolve records", "worktree_add records",
					"lock_dir_restore", "anchor_record", "junction_wire", "seam_call", "workspace_regenerate"),
				askedOrigin: true,
			},
			{
				name: "AdoptLocalForksTheRecords",
				change: func(f *fabriccore.AddFacts) {
					f.AdoptLocal, f.CodeBranchExists, f.CodeAdoptTip = true, true, "tip"
				},
				want: forked,
			},
			{
				name: "ABranchFromOriginBehindAStrayPathWithAnAnchorAndALeftover",
				change: func(f *fabriccore.AddFacts) {
					f.CodeAdoptTip, f.TargetStands, f.TargetDeletable, f.AnchorTo, f.RecordsLeftoverTip = "tip", true, true, "sub", "old"
				},
				want: adopted("branch_fetch code", "stray_path_remove", "worktree_add code origin", "hook_install", "records_fork",
					"anchor_move", "junction_wire", "origin_record_write", "commit records", "move_record_remove",
					"ref_delete records origin", "seam_call", "workspace_regenerate"),
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				snapshot, askedOrigin := walkAdd(t, forkingAdd(tt.change), false)
				if got := ranNames(snapshot); !slices.Equal(got, tt.want) {
					t.Errorf("actions = %q; want %q", got, tt.want)
				}
				if askedOrigin != tt.askedOrigin {
					t.Errorf("origin record asked = %v; want %v", askedOrigin, tt.askedOrigin)
				}
			})
		}
	})

	t.Run("OriginRecordAndItsCommit", func(t *testing.T) {
		t.Parallel()
		adopting := func(change func(*fabriccore.AddFacts)) func(*fabriccore.AddFacts) {
			return func(f *fabriccore.AddFacts) {
				f.RecordsLive, f.RecordsBranchExists = true, true
				change(f)
			}
		}
		record := fabriclayout.Origin{ParentBranch: "other", ParentWorktree: "away"}
		tests := []struct {
			name    string
			change  func(*fabriccore.AddFacts)
			tracked bool
			// wantPaths are the commit's paths, nil for no commit.
			wantPaths []string
			want      fabriclayout.Origin
		}{
			{
				name:      "UntrackedRunRecordsStayOutOfTheCommit",
				wantPaths: []string{fabriclayout.OriginRecordRel()},
				want:      fabriclayout.Origin{ParentBranch: "trunk", ParentWorktree: "prime"},
			},
			{
				name:      "TrackedRunRecordsJoinTheCommit",
				tracked:   true,
				wantPaths: []string{fabriclayout.OriginRecordRel(), "runs"},
				want:      fabriclayout.Origin{ParentBranch: "trunk", ParentWorktree: "prime"},
			},
			{
				name:      "AnAnchorMoveAlreadyCommittedTheirDeletion",
				change:    func(f *fabriccore.AddFacts) { f.AnchorTo = "sub" },
				tracked:   true,
				wantPaths: []string{fabriclayout.OriginRecordRel()},
				want:      fabriclayout.Origin{ParentBranch: "trunk", ParentWorktree: "prime"},
			},
			{
				name: "APairOverTheDefaultBranchNamesNoParent",
				change: func(f *fabriccore.AddFacts) {
					f.AdoptLocal, f.CodeBranchExists, f.DefaultBranch = true, true, "pt"
				},
				wantPaths: []string{fabriclayout.OriginRecordRel()},
			},
			{
				name:      "APairOverANamedOriginBranchIsMarkedForReview",
				change:    func(f *fabriccore.AddFacts) { f.FromOrigin, f.CodeAdoptTip = true, "tip" },
				wantPaths: []string{fabriclayout.OriginRecordRel()},
				want:      fabriclayout.Origin{ParentBranch: "trunk", ParentWorktree: "prime", Review: true},
			},
			{
				name: "AFoundRecordWithABeamAskedKeepsItsParentAndGainsTheMark",
				change: adopting(func(f *fabriccore.AddFacts) {
					f.OriginFound, f.OriginRecord, f.Beam = true, record, true
				}),
				wantPaths: []string{fabriclayout.OriginRecordRel()},
				want:      fabriclayout.Origin{ParentBranch: "other", ParentWorktree: "away", Beam: true},
			},
			{
				name: "AFoundRecordAlreadyMarkedIsNotWritten",
				change: adopting(func(f *fabriccore.AddFacts) {
					f.OriginFound, f.Beam = true, true
					f.OriginRecord = fabriclayout.Origin{ParentBranch: "other", ParentWorktree: "away", Beam: true}
				}),
				want: fabriclayout.Origin{ParentBranch: "other", ParentWorktree: "away", Beam: true},
			},
			{
				name:   "AnAdoptOnlyAddInventsNoRecord",
				change: adopting(func(f *fabriccore.AddFacts) { f.AdoptOnly, f.AdoptLocal, f.CodeBranchExists = true, true, true }),
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				snapshot, _ := walkAdd(t, forkingAdd(tt.change), tt.tracked)
				var paths []string
				written := false
				for _, outcome := range snapshot.Outcomes {
					written = written || outcome.Action.Kind == fabriccore.ActionOriginRecordWrite
					if outcome.Action.Kind == fabriccore.ActionCommit {
						paths = outcome.Action.Paths
					}
				}
				if !slices.Equal(paths, tt.wantPaths) || written != (tt.wantPaths != nil) {
					t.Errorf("written = %v with commit paths %q; want %q", written, paths, tt.wantPaths)
				}
				verdict := fabriccore.AddVerdict(snapshot)
				if verdict.Origin != tt.want || verdict.WriteOrigin != written {
					t.Errorf("verdict origin = %+v written %v; want %+v written %v", verdict.Origin, verdict.WriteOrigin, tt.want, written)
				}
				if want := (fabriclayout.AddResult{Slug: "pt", Branch: "pt", Path: "/hub/pt"}); !reflect.DeepEqual(verdict.Result, want) {
					t.Errorf("result = %+v; want %+v", verdict.Result, want)
				}
			})
		}
	})

	t.Run("Stops", func(t *testing.T) {
		t.Parallel()
		recordsFailure, codeFailure := errors.New("records probe"), errors.New("code probe")
		tests := []struct {
			name     string
			change   func(*fabriccore.AddFacts)
			want     fabriccore.AddRefusalKind
			wantText string
			wantErr  error
		}{
			{name: "BranchExists", change: func(f *fabriccore.AddFacts) { f.CodeBranchExists = true }, want: fabriccore.AddRefusalBranchExists},
			{name: "SourceDirtyAheadOfTheBranch", change: func(f *fabriccore.AddFacts) { f.CodeBranchExists, f.SourceDirty = true, []string{"a"} }, want: fabriccore.AddRefusalSourceDirty},
			{name: "TaskPathTaken", change: func(f *fabriccore.AddFacts) { f.TargetStands, f.HasRemote = true, false }, want: fabriccore.AddRefusalTaskPathTaken},
			{name: "NoRemoteAheadOfTheRecordsRepository", change: func(f *fabriccore.AddFacts) { f.HasRemote, f.RecordsRepo = false, false }, wantText: "no remote configured"},
			{name: "NoRecordsRepository", change: func(f *fabriccore.AddFacts) { f.RecordsRepo, f.RecordsRoot = false, "/hub/records" }, wantText: `no weft repo at /hub/records; create the hub with "lym fabric clone" first`},
			{name: "RecordsWorktreeNotPair", change: func(f *fabriccore.AddFacts) { f.RecordsPathStands = true }, want: fabriccore.AddRefusalRecordsWorktreeNotPair},
			{name: "AdoptCheckedOut", change: func(f *fabriccore.AddFacts) { f.Held = &fabriccore.AdoptCheckedOut{Branch: "pt"} }, want: fabriccore.AddRefusalAdoptCheckedOut},
			{name: "DetachedHead", change: func(f *fabriccore.AddFacts) { f.HeadDetachedUnborn = true }, wantText: "cannot spawn weft branch: warp worktree is on a detached HEAD or unborn branch"},
			{name: "RecordsProbeAheadOfRecordsNotLive", change: func(f *fabriccore.AddFacts) { f.AdoptOnly, f.RecordsProbeErr = true, recordsFailure }, wantErr: recordsFailure},
			{name: "RecordsNotLiveAheadOfTheCodeProbe", change: func(f *fabriccore.AddFacts) { f.AdoptOnly, f.CodeProbeErr = true, codeFailure }, want: fabriccore.AddRefusalRecordsNotLive},
			{name: "CodeProbe", change: func(f *fabriccore.AddFacts) { f.CodeProbeErr = codeFailure }, wantErr: codeFailure},
			{name: "Judge", change: func(f *fabriccore.AddFacts) { f.JudgeErr = codeFailure }, wantErr: codeFailure},
			{name: "TaskNotLive", change: func(f *fabriccore.AddFacts) { f.AdoptOnly, f.RecordsLive = true, true }, want: fabriccore.AddRefusalTaskNotLive},
			{name: "OriginBranchMissing", change: func(f *fabriccore.AddFacts) { f.FromOrigin = true }, want: fabriccore.AddRefusalOriginBranchMissing},
			{
				name:     "AnchorOverALiveRecordsBranch",
				change:   func(f *fabriccore.AddFacts) { f.Anchor, f.RecordsLive = "sub", true },
				wantText: "the weft branch \"pt-weft\" already exists, so the pair is made over it at the anchor it records and cannot take the anchor sub; run the verb without the anchor, then `lym fabric anchor pt --set sub`",
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				snapshot := fabriccore.Snapshot{Add: forkingAdd(tt.change)}
				if got := fabriccore.AddRule(snapshot); !reflect.DeepEqual(got, fabriccore.Answer{}) {
					t.Errorf("answer = %+v; want the end with nothing listed", got)
				}
				got := fabriccore.AddVerdict(snapshot)
				// errors.Is on a plain error value holds only for the value the read kept.
				if got.Stop != tt.want || got.Text != tt.wantText || !errors.Is(got.Err, tt.wantErr) || got.Failed {
					t.Errorf("verdict = %+v; want stop %q text %q error %v", got, tt.want, tt.wantText, tt.wantErr)
				}
			})
		}
	})
}

func TestAddRollback(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	undo := func(ref, anchor string) fabriccore.Action {
		return fabriccore.Action{
			Kind: fabriccore.ActionRecordsWorktreeUndo, Path: "/hub/pt-weft", Ref: ref, Slug: "pt", Fork: "prime", Anchor: anchor, Force: true,
		}
	}
	unwire := func(anchor string) fabriccore.Action {
		return fabriccore.Action{Kind: fabriccore.ActionJunctionsUnwire, Path: "/hub/pt", Slug: "pt", Fork: "prime", Anchor: anchor}
	}
	remove := fabriccore.Action{
		Kind: fabriccore.ActionWorktreeRemove, Store: fabriccore.StoreCode, Path: "/hub/pt",
		Owner: fabriccore.OwnedCreated, Dirt: fabriccore.DirtyNone, Force: true,
	}
	deleteBranch := fabriccore.Action{
		Kind: fabriccore.ActionRefDelete, Store: fabriccore.StoreCode, Ref: "pt",
		Owner: fabriccore.OwnedCreated, Dirt: fabriccore.DirtyCheckedOut, Undo: true,
	}
	prune := fabriccore.Action{Kind: fabriccore.ActionWorktreePrune, Store: fabriccore.StoreCode}
	regenerate := fabriccore.Action{Kind: fabriccore.ActionWorkspaceRegenerate, Message: "add"}
	all := []fabriccore.Action{undo("pt-weft", ""), unwire(""), remove, deleteBranch, prune}
	moved := []fabriccore.Action{undo("pt-weft", "sub"), unwire("sub"), remove, deleteBranch, prune}

	// failedAt walks the add and cuts it so that the action described is the last one run, and failed.
	failedAt := func(t *testing.T, change func(*fabriccore.AddFacts), at string) fabriccore.Snapshot {
		t.Helper()
		snapshot, _ := walkAdd(t, forkingAdd(change), false)
		index := slices.Index(ranNames(snapshot), at)
		if index < 0 {
			t.Fatalf("the walk ran no %q: %q", at, ranNames(snapshot))
		}
		snapshot.Outcomes = snapshot.Outcomes[:index+1]
		snapshot.Outcomes[index].Class = fabriccore.OutcomeFailed
		return snapshot
	}
	// checkRollback asserts the rule answers want, then the regeneration once want ran, then ends.
	checkRollback := func(t *testing.T, snapshot fabriccore.Snapshot, want []fabriccore.Action) {
		t.Helper()
		if got := fabriccore.AddRollback(snapshot); !reflect.DeepEqual(got, want) {
			t.Errorf("AddRollback = %+v; want %+v", got, want)
		}
		if len(want) > 0 {
			if got := fabriccore.AddRule(snapshot); !reflect.DeepEqual(got, fabriccore.Answer{Actions: want}) {
				t.Errorf("answer = %+v; want the inverse list %+v", got, want)
			}
			snapshot.Outcomes = append(snapshot.Outcomes, ranActions(false, want...)...)
		}
		if got := fabriccore.AddRule(snapshot); !reflect.DeepEqual(got, fabriccore.Answer{Actions: []fabriccore.Action{regenerate}}) {
			t.Errorf("answer after the inverse list = %+v; want the regeneration", got)
		}
		snapshot.Outcomes = append(snapshot.Outcomes, ranActions(false, regenerate)...)
		if got := fabriccore.AddRule(snapshot); !reflect.DeepEqual(got, fabriccore.Answer{}) {
			t.Errorf("answer after the regeneration = %+v; want the end", got)
		}
		if !fabriccore.AddVerdict(snapshot).Failed {
			t.Error("verdict reports no failure")
		}
	}

	everyStep := func(f *fabriccore.AddFacts) { f.AnchorTo, f.RecordsLeftoverTip = "sub", "old" }
	adopting := func(f *fabriccore.AddFacts) { f.RecordsLive = true }
	beforeRecords := all[1:]
	tests := []struct {
		name   string
		change func(*fabriccore.AddFacts)
		at     string
		want   []fabriccore.Action
	}{
		{"AtTheHook", everyStep, "hook_install", beforeRecords},
		{"AtTheFastForwardLeavingTheBranchAtOriginsTip", func(f *fabriccore.AddFacts) {
			f.RecordsLive, f.RecordsBranchExists, f.RecordsFastForwardTo = true, true, "tip"
		}, "records_fast_forward", beforeRecords},
		{"AtTheResolve", adopting, "weft_branch_resolve records", all},
		{"AtTheFork", everyStep, "records_fork", all},
		{"AtTheSeamUndoesAtTheAnchorMovedTo", everyStep, "seam_call", moved},
		{"KeepsARecordsBranchThatStood", func(f *fabriccore.AddFacts) { f.RecordsLive, f.RecordsBranchExists = true, true }, "junction_wire",
			[]fabriccore.Action{undo("", ""), unwire(""), remove, deleteBranch, prune}},
		{"LeavesAReusedRecordsWorktree", func(f *fabriccore.AddFacts) {
			f.RecordsLive, f.RecordsBranchExists, f.RecordsReused = true, true, true
		}, "junction_wire", beforeRecords},
		{"KeepsAnAdoptedCodeBranch", func(f *fabriccore.AddFacts) { f.AdoptLocal, f.CodeBranchExists = true, true }, "junction_wire",
			[]fabriccore.Action{undo("pt-weft", ""), unwire(""), remove, prune}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			checkRollback(t, failedAt(t, tt.change, tt.at), tt.want)
		})
	}

	t.Run("ACodeWorktreeAddThatMadeNothingOnlyRegenerates", func(t *testing.T) {
		t.Parallel()
		checkRollback(t, failedAt(t, nil, "worktree_add code"), nil)
	})

	t.Run("AFailedOriginRecordReadAfterTheWiring", func(t *testing.T) {
		t.Parallel()
		failure := errors.New("unreadable record")
		snapshot := failedAt(t, adopting, "junction_wire")
		snapshot.Outcomes[len(snapshot.Outcomes)-1].Class = fabriccore.OutcomeDone
		snapshot.Add.OriginRecordErr = failure
		if got := fabriccore.AddVerdict(snapshot); !errors.Is(got.Err, failure) {
			t.Errorf("verdict error = %v; want the value the read kept", got.Err)
		}
		checkRollback(t, snapshot, all)
	})

	t.Run("AFailedInverseActionIsFollowedByTheRest", func(t *testing.T) {
		t.Parallel()
		snapshot := failedAt(t, nil, "junction_wire")
		snapshot.Outcomes = append(snapshot.Outcomes, ranActions(true, all[0])...)
		want := fabriccore.Answer{Actions: all[1:]}
		if got := fabriccore.AddRule(snapshot); !reflect.DeepEqual(got, want) {
			t.Errorf("answer = %+v; want %+v", got, want)
		}
	})
}

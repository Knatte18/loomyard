// add_test.go tests the flow of an add, the verdict it ends in and the inverse list that rolls it back.

package fabriccore_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// forkingAdd returns the facts of an add that forks a new pair and has passed every read, as change leaves them.
func forkingAdd(change func(*fabriccore.AddFacts)) fabriccore.AddFacts {
	facts := fabriccore.AddFacts{
		Slug: "pt", RunRecordRels: []string{"runs", "kept"}, ActingWorktree: "prime",
		CodePath: "/hub/pt", RecordsPath: "/hub/pt-weft",
		CodeBranch: "pt", RecordsBranch: "pt-weft",
		HasRemote: true, RecordsRepo: true, HeadBranch: "trunk",
		Read: map[fabriccore.Field]bool{
			fabriccore.FieldAddBranches: true, fabriccore.FieldAddSource: true, fabriccore.FieldAddTarget: true,
			fabriccore.FieldAddStores: true, fabriccore.FieldAddHead: true, fabriccore.FieldAddProbes: true,
		},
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

// walkAdd drives the rule from its first read with every action succeeding and producing what a real run produces.
// The resolve finds the records branch, and tracked holds the directories of run records the fork's start point tracks.
// Every read but the first must come under the lock.
func walkAdd(t *testing.T, facts fabriccore.AddFacts, tracked []string) fabriccore.Snapshot {
	t.Helper()
	facts.Read = map[fabriccore.Field]bool{}
	return walkFlow(t, fabriccore.AddRule, fabriccore.Snapshot{Add: facts},
		func(snapshot *fabriccore.Snapshot, fields []fabriccore.Field) {
			for _, field := range fields {
				if field != fabriccore.FieldAddBranches && !slices.Contains(snapshot.Phases, fabriccore.PhaseUnderLock) {
					t.Errorf("the add reads %s ahead of its lock", field)
				}
				snapshot.Add.Read[field] = true
			}
		},
		func(action fabriccore.Action) fabriccore.Outcome {
			outcome := fabriccore.Outcome{Action: action, Class: fabriccore.OutcomeDone}
			outcome.Produced.BranchExists = action.Kind == fabriccore.ActionWeftBranchResolve
			if action.Kind == fabriccore.ActionRecordsFork {
				outcome.Produced.TrackedRunRecords = tracked
			}
			return outcome
		})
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

	t.Run("Actions", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name   string
			change func(*fabriccore.AddFacts)
			want   []string
			// askedOrigin is whether the add reads the origin record a found records branch may carry.
			askedOrigin bool
		}{
			{
				name:   "WithoutGitCommitsNoOriginRecord",
				change: func(f *fabriccore.AddFacts) { f.SkipGit, f.RecordsAbsentOnOrigin = true, true },
				want: []string{"store_gc_off", "tracking_drop records", "worktree_add code", "records_fork",
					"junction_wire", "origin_record_write", "seam_call", "workspace_regenerate"},
			},
			{
				name: "AdoptOnlyOverALiveRecordsBranch",
				change: func(f *fabriccore.AddFacts) {
					f.AdoptOnly, f.AdoptLocal, f.CodeBranchExists, f.RecordsLive = true, true, true, true
				},
				want: []string{"store_gc_off", "worktree_add code", "weft_branch_resolve records", "worktree_add records",
					"lock_dir_restore", "anchor_record", "junction_wire", "seam_call", "workspace_regenerate"},
				askedOrigin: true,
			},
			{
				name: "AnAdoptedLocalBranchIsNeverFetchedFromOrigin",
				change: func(f *fabriccore.AddFacts) {
					f.AdoptLocal, f.CodeBranchExists, f.CodeAdoptTip = true, true, "tip"
				},
				want: []string{"store_gc_off", "worktree_add code", "records_fork", "junction_wire",
					"origin_record_write", "commit records", "seam_call", "workspace_regenerate"},
			},
			{
				name: "ABranchFromOriginBehindAStrayPathWithAnAnchorAndALeftover",
				change: func(f *fabriccore.AddFacts) {
					f.CodeAdoptTip, f.TargetStands, f.TargetDeletable, f.AnchorTo, f.RecordsLeftoverTip = "tip", true, true, "sub", "old"
				},
				want: []string{"store_gc_off", "branch_fetch code", "stray_path_remove",
					"worktree_add code origin", "records_fork", "anchor_move", "junction_wire",
					"origin_record_write", "commit records", "move_record_remove",
					"ref_delete records origin", "seam_call", "workspace_regenerate"},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				snapshot := walkAdd(t, forkingAdd(tt.change), nil)
				if got := ranNames(snapshot); !slices.Equal(got, tt.want) {
					t.Errorf("actions = %q; want %q", got, tt.want)
				}
				if asked := snapshot.Add.Read[fabriccore.FieldAddOriginRecord]; asked != tt.askedOrigin {
					t.Errorf("origin record asked = %v; want %v", asked, tt.askedOrigin)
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
			tracked []string
			// wantPaths are the commit's paths, nil for no commit.
			wantPaths []string
			// wantMove are the anchor move's paths, nil for no move.
			wantMove []string
			want     fabriclayout.Origin
		}{
			{
				name:      "TrackedRunRecordsJoinTheCommit",
				tracked:   []string{"runs", "kept"},
				wantPaths: []string{fabriclayout.OriginRecordRel(), "runs", "kept"},
				want:      fabriclayout.Origin{ParentBranch: "trunk", ParentWorktree: "prime"},
			},
			{
				name:      "UntrackedRunRecordsStayOutOfTheCommit",
				tracked:   []string{"kept"},
				wantPaths: []string{fabriclayout.OriginRecordRel(), "kept"},
				want:      fabriclayout.Origin{ParentBranch: "trunk", ParentWorktree: "prime"},
			},
			{
				name:      "AnAnchorMoveAlreadyCommittedTheirDeletion",
				change:    func(f *fabriccore.AddFacts) { f.AnchorTo = "sub" },
				tracked:   []string{"runs", "kept"},
				wantPaths: []string{fabriclayout.OriginRecordRel()},
				wantMove:  []string{"sub", "runs", "kept"},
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
				name:   "AnAdoptOnlyAddInventsNoRecord",
				change: adopting(func(f *fabriccore.AddFacts) { f.AdoptOnly, f.AdoptLocal, f.CodeBranchExists = true, true, true }),
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				snapshot := walkAdd(t, forkingAdd(tt.change), tt.tracked)
				var paths, moved []string
				written := false
				for _, outcome := range snapshot.Outcomes {
					written = written || outcome.Action.Kind == fabriccore.ActionOriginRecordWrite
					switch outcome.Action.Kind {
					case fabriccore.ActionCommit:
						paths = outcome.Action.Paths
					case fabriccore.ActionAnchorMove:
						moved = outcome.Action.Paths
					}
				}
				if !slices.Equal(moved, tt.wantMove) {
					t.Errorf("anchor move paths = %q; want %q", moved, tt.wantMove)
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
			name   string
			change func(*fabriccore.AddFacts)
			want   fabriccore.AddRefusalKind
			// wantText is a part of the message of a stop that has no kind.
			wantText string
			wantErr  error
		}{
			{name: "BranchExists", change: func(f *fabriccore.AddFacts) { f.CodeBranchExists = true }, want: fabriccore.AddRefusalBranchExists},
			{name: "SourceDirty", change: func(f *fabriccore.AddFacts) { f.SourceDirty = []string{"a"} }, want: fabriccore.AddRefusalSourceDirty},
			{name: "TaskPathTaken", change: func(f *fabriccore.AddFacts) { f.TargetStands = true }, want: fabriccore.AddRefusalTaskPathTaken},
			{name: "NoRemote", change: func(f *fabriccore.AddFacts) { f.HasRemote = false }, wantText: "no remote configured"},
			{name: "NoRecordsRepository", change: func(f *fabriccore.AddFacts) { f.RecordsRepo = false }, wantText: "no weft repo"},
			{name: "RecordsWorktreeNotPair", change: func(f *fabriccore.AddFacts) { f.RecordsPathStands = true }, want: fabriccore.AddRefusalRecordsWorktreeNotPair},
			{name: "AdoptCheckedOut", change: func(f *fabriccore.AddFacts) {
				code := []fabriclayout.WorktreeEntry{{Path: "/gone", Branch: "pt", Prunable: true}}
				records := []fabriclayout.WorktreeEntry{{Path: "/held", Branch: "pt-weft"}}
				f.Held = fabriccore.FindAdoptCheckedOut(code, records, "pt", "pt-weft")
			}, want: fabriccore.AddRefusalAdoptCheckedOut},
			{name: "AdoptCodeCheckedOut", change: func(f *fabriccore.AddFacts) {
				code := []fabriclayout.WorktreeEntry{{Path: "/held", Branch: "pt"}}
				f.Held = fabriccore.FindAdoptCheckedOut(code, nil, "pt", "pt-weft")
			}, want: fabriccore.AddRefusalAdoptCheckedOut},
			{name: "DetachedHead", change: func(f *fabriccore.AddFacts) { f.HeadDetachedUnborn = true }, wantText: "detached HEAD or unborn branch"},
			{name: "RecordsProbe", change: func(f *fabriccore.AddFacts) { f.RecordsProbeErr = recordsFailure }, wantErr: recordsFailure},
			{name: "RecordsNotLive", change: func(f *fabriccore.AddFacts) { f.AdoptOnly = true }, want: fabriccore.AddRefusalRecordsNotLive},
			{name: "CodeProbe", change: func(f *fabriccore.AddFacts) { f.CodeProbeErr = codeFailure }, wantErr: codeFailure},
			{name: "Judge", change: func(f *fabriccore.AddFacts) { f.JudgeErr = codeFailure }, wantErr: codeFailure},
			{name: "TaskNotLive", change: func(f *fabriccore.AddFacts) { f.AdoptOnly, f.RecordsLive = true, true }, want: fabriccore.AddRefusalTaskNotLive},
			{name: "OriginBranchMissing", change: func(f *fabriccore.AddFacts) { f.FromOrigin = true }, want: fabriccore.AddRefusalOriginBranchMissing},
			{
				name:     "AnchorOverALiveRecordsBranch",
				change:   func(f *fabriccore.AddFacts) { f.Anchor, f.RecordsLive = "sub", true },
				wantText: "cannot take the anchor sub",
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
				if got.Stop != tt.want || (got.Text == "") != (tt.wantText == "") || !strings.Contains(got.Text, tt.wantText) ||
					!errors.Is(got.Err, tt.wantErr) || got.Failed {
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

	// failedAt returns the snapshot of an add in which the action described is the last one run, and failed.
	failedAt := func(t *testing.T, change func(*fabriccore.AddFacts), at string) fabriccore.Snapshot {
		t.Helper()
		snapshot := walkAdd(t, forkingAdd(change), nil)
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

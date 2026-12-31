// startguard_test.go pins the pre-run guard's refusals over fake seams.
// It also pins the seed write's re-read of the cancel marker.

package battencli

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStartGuard_Refuse(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	markerAlive := &cancelMarkerReading{Present: true, WriterAlive: true, Intent: shedengine.CancelIntent{StartedAt: "2026-10-23T08:00:00Z"}}
	markerGone := &cancelMarkerReading{Present: true, Intent: shedengine.CancelIntent{Machine: "other-machine"}}
	tests := []struct {
		name  string
		verbs []string
		// slug is the entry started; empty is some-slug.
		slug string
		// marker is what the Marker seam reads; nil reads absent.
		marker *cancelMarkerReading
		dirty  []string
		parts  fabriclayout.PairParts
		// found, producer and taskPresent describe the run's status file and task worktree.
		found       bool
		producer    string
		taskPresent bool
		// parentBeam is the beam the ParentBeam seam reads; empty reads the prime.
		parentBeam string
		markerErr  error
		dirtyErr   error
		partsErr   error
		beamErr    error
		// promoted is what the Promoted seam reads: a task whose pair carries the beam mark.
		promoted    bool
		promotedErr error
		// reached is what the ReachedParent seam reads: the run's work reached its parent.
		reached    bool
		reachedErr error
		// project and beam feed the Project seam; marked and unreadable feed the PairMark seam.
		project, beam, marked, unreadable bool
		projectErr                        error
		// claimed is what the Claimed seam reads: the board entry holds a run status.
		claimed bool
		// unreleased is the board status of a task no run starts; it is empty for a released entry.
		unreleased    string
		unreleasedErr error
		// goalHold is what the GoalHold seam reads: the refusal of a start a goal holds back.
		goalHold *boardengine.GoalHoldError
		// raddle is the Raddle seam; nil leaves it unset.
		raddle func() error
		// storedRecord is the StoredRecord seam; nil leaves it unset.
		storedRecord func() error
		// noSeams leaves every seam nil.
		noSeams bool
		// wantExact is the refusal's whole text, "{verb}" standing for the verb under test.
		wantExact string
		// wantErrors are substrings the refusal carries; "{verb}" stands for the verb under test.
		wantErrors []string
	}{
		{
			name:       "MarkerWithTheWriterAliveRefusesTheDrivingVerbs",
			verbs:      []string{"run", "step", "goto"},
			marker:     markerAlive,
			found:      true,
			producer:   battenrecipe.NameRunShed,
			wantErrors: []string{"a cancel of some-slug is under way", "since 2026-10-23T08:00:00Z", "way forward: wait for it to end"},
		},
		{
			name:       "MarkerWithTheWriterGoneRefusesTheDrivingVerbs",
			verbs:      []string{"run", "step", "goto"},
			marker:     markerGone,
			found:      true,
			producer:   battenrecipe.NameRunShed,
			wantErrors: []string{"a cancel of some-slug was interrupted", `way forward: run "lym batten cancel some-slug"`, "machine other-machine"},
		},
		{
			name:     "MarkerPassesTheVerbsThatDoNotDrive",
			verbs:    []string{"status", "pause"},
			marker:   markerAlive,
			dirty:    []string{"a.txt"},
			parts:    fabriclayout.PairParts{TaskWorktree: true},
			found:    false,
			producer: "",
		},
		{
			name:       "DirtyStartRefusesNamingEachPathAndTheRerun",
			verbs:      []string{"run", "step"},
			dirty:      []string{"a.txt", "dir/b.txt"},
			wantErrors: []string{"a.txt, dir/b.txt", "commit or revert", `run "lym batten {verb} some-slug" again`},
		},
		{
			// A released task reads a nil status, so the Unreleased seam reads empty.
			name:  "CleanStartPasses",
			verbs: []string{"run", "step"},
		},
		{
			name:       "ASlugNoAgentCanTakeRefusesAFreshStartNamingTheRename",
			verbs:      []string{"run", "step"},
			slug:       "404-x",
			wantErrors: []string{"404-x", "[a-z][a-z0-9-]*", `lym board rename '{"slug":"404-x","to":"<new-slug>"}'`},
		},
		{
			name:       "ASlugNoAgentCanTakeRefusesAResumeThatHasNoTaskWorktree",
			verbs:      []string{"run", "step"},
			slug:       "Old_Slug",
			found:      true,
			producer:   battenrecipe.NameWorktreeCreate,
			wantErrors: []string{"Old_Slug", "lym batten cancel Old_Slug --remove", "lym board rename"},
		},
		{
			name:       "ASlugNoAgentCanTakeOnAClaimedEntryNamesTheCancelBeforeTheRename",
			verbs:      []string{"run", "step"},
			slug:       "404-x",
			claimed:    true,
			wantErrors: []string{"lym batten cancel 404-x --remove", "lym board rename"},
		},
		{
			name:       "ASlugNoAgentCanTakeOnABeamNamesANewProjectEntry",
			verbs:      []string{"run", "step"},
			slug:       "404-x",
			project:    true,
			beam:       true,
			wantErrors: []string{"a beam takes no rename", `"labels":["<type-label>"]`, "lym beam create <new-slug>"},
		},
		{
			name:     "ASlugNoAgentCanTakeLetsAStartedRunGoOn",
			verbs:    []string{"run", "step"},
			slug:     "404-x",
			found:    true,
			producer: battenrecipe.NameLand,
		},
		{
			name:       "DirtySourcePassesABeamMembersStart",
			verbs:      []string{"run", "step"},
			dirty:      []string{"a.txt"},
			parentBeam: "b",
		},
		{
			name:       "DirtySourceStillRefusesAPrimeTasksStart",
			verbs:      []string{"run", "step"},
			dirty:      []string{"a.txt"},
			wantErrors: []string{"a.txt", "commit or revert"},
		},
		{
			name:       "BeamProbeErrorRefusesNamingTheProbeAndTheRerun",
			verbs:      []string{"run", "step"},
			beamErr:    errors.New("board unreadable"),
			wantErrors: []string{"the task's beam", "board unreadable", `run "lym batten {verb} some-slug" again`},
		},
		{
			name:       "LeftPartsStillRefuseABeamMembersStart",
			verbs:      []string{"run", "step"},
			parts:      fabriclayout.PairParts{TaskWorktree: true},
			parentBeam: "b",
			wantErrors: []string{"some-slug left a pair from an earlier run (task worktree)"},
		},
		{
			name:       "ResumeAtWorktreeCreateWithNoTaskWorktreeRefusesWhenDirty",
			verbs:      []string{"run", "step"},
			dirty:      []string{"a.txt"},
			found:      true,
			producer:   battenrecipe.NameWorktreeCreate,
			wantErrors: []string{"a.txt", "commit or revert"},
		},
		{
			name:        "ResumeAtWorktreeCreateWithTheTaskWorktreePresentPassesWhileDirty",
			verbs:       []string{"run", "step"},
			dirty:       []string{"a.txt"},
			found:       true,
			producer:    battenrecipe.NameWorktreeCreate,
			taskPresent: true,
		},
		{
			name:     "ResumePastWorktreeCreatePassesWhileDirty",
			verbs:    []string{"run", "step"},
			dirty:    []string{"a.txt"},
			found:    true,
			producer: battenrecipe.NameRunShed,
		},
		{
			name:  "GotoRunsNoDirtyCheck",
			verbs: []string{"goto"},
			dirty: []string{"a.txt"},
		},
		{
			name:       "LeftTaskWorktreeRefusesAStart",
			verbs:      []string{"run", "step"},
			parts:      fabriclayout.PairParts{TaskWorktree: true},
			wantErrors: []string{"some-slug left a pair from an earlier run (task worktree)", `run "lym batten cancel some-slug --remove" from the prime`, `then "lym board set-status '{"slug":"some-slug","status":null}'" and "lym batten {verb} some-slug"`},
		},
		{
			name:       "DraftTaskRefusesAFreshStartNamingTheRelease",
			verbs:      []string{"run", "step"},
			unreleased: boardengine.StatusDraft,
			wantExact:  "some-slug is a draft task, which no run starts; way forward: run `lym board set-status '{\"slug\":\"some-slug\",\"status\":null}'` to release it, then `lym batten {verb} some-slug`",
		},
		{
			name:       "UnreleasedTaskWithARunStatusFileResumes",
			verbs:      []string{"run", "step"},
			unreleased: boardengine.StatusDraft,
			found:      true,
			producer:   battenrecipe.NameRunShed,
		},
		{
			name:          "UnreleasedProbeErrorRefusesNamingTheProbeAndTheRerun",
			verbs:         []string{"run", "step"},
			unreleasedErr: errors.New("board unreadable"),
			wantErrors:    []string{"the board entry's status", "board unreadable", `run "lym batten {verb} some-slug" again`},
		},
		{
			name:       "AReachedBudgetRefusesAFreshStartNamingTheLimit",
			verbs:      []string{"run", "step"},
			goalHold:   &boardengine.GoalHoldError{Slug: "some-slug", Project: "game", Reached: []boardengine.ReachedLimit{{Name: "runs", Used: 3, Limit: 3}}},
			wantErrors: []string{"some-slug", `"game"`, "runs 3 of 3", "way forward"},
		},
		{
			name:     "AReachedBudgetLetsAStartedRunGoOn",
			verbs:    []string{"run", "step"},
			goalHold: &boardengine.GoalHoldError{Slug: "some-slug", Project: "game", Reached: []boardengine.ReachedLimit{{Name: "runs", Used: 3, Limit: 3}}},
			found:    true,
			producer: battenrecipe.NameRunShed,
		},
		{
			name:       "LeftRecordsWorktreeRefusesAStart",
			verbs:      []string{"run", "step"},
			parts:      fabriclayout.PairParts{RecordsWorktree: true},
			wantErrors: []string{"(records worktree)", "lym batten cancel some-slug --remove"},
		},
		{
			name:       "LeftRecordsBranchRefusesAStart",
			verbs:      []string{"run", "step"},
			parts:      fabriclayout.PairParts{RecordsBranch: true},
			wantErrors: []string{"(records branch)", "lym batten cancel some-slug --remove"},
		},
		{
			name:  "LeftTaskBranchAlonePasses",
			verbs: []string{"run", "step"},
			parts: fabriclayout.PairParts{TaskBranch: true},
		},
		{
			name:     "LeftPartsDoNotRefuseAResume",
			verbs:    []string{"run", "step"},
			parts:    fabriclayout.PairParts{TaskWorktree: true, RecordsWorktree: true, RecordsBranch: true},
			found:    true,
			producer: battenrecipe.NameRunShed,
		},
		{
			name:       "MarkerProbeErrorRefusesNamingTheProbeAndTheRerun",
			verbs:      []string{"run", "step", "goto"},
			markerErr:  errors.New("marker unreadable"),
			wantErrors: []string{"the cancel intent", "marker unreadable", `run "lym batten {verb} some-slug" again`},
		},
		{
			name:       "DirtyProbeErrorRefusesNamingTheProbeAndTheRerun",
			verbs:      []string{"run", "step"},
			dirtyErr:   errors.New("git status failed"),
			wantErrors: []string{"the source worktree's tracked changes", "git status failed", `run "lym batten {verb} some-slug" again`},
		},
		{
			name:       "PartsProbeErrorRefusesNamingTheProbeAndTheRerun",
			verbs:      []string{"run", "step"},
			partsErr:   errors.New("worktree list failed"),
			wantErrors: []string{"the pair's parts", "worktree list failed", `run "lym batten {verb} some-slug" again`},
		},
		{
			name:       "MarkedPairTaskRefusesNamingThePromoteWithNoStatusFile",
			verbs:      []string{"run", "step"},
			promoted:   true,
			wantErrors: []string{"carries the beam mark", `run "lym batten cancel some-slug --remove" from the prime`},
		},
		{
			name:       "MarkedPairTaskRefusesNamingThePromoteWithAStatusFileFound",
			verbs:      []string{"run", "step"},
			promoted:   true,
			found:      true,
			producer:   battenrecipe.NameRunShed,
			wantErrors: []string{"carries the beam mark", `run "lym batten cancel some-slug --remove" from the prime`},
		},
		{
			name:     "MarkedPairTaskWhoseWorkReachedItsParentPasses",
			verbs:    []string{"run", "step"},
			promoted: true,
			reached:  true,
			found:    true,
			producer: battenrecipe.NameWorktreeTeardown,
		},
		{
			name:       "ReachedParentProbeErrorRefusesNamingTheProbeAndTheRerun",
			verbs:      []string{"run", "step"},
			promoted:   true,
			reachedErr: errors.New("child status unreadable"),
			found:      true,
			producer:   battenrecipe.NameLand,
			wantErrors: []string{"whether the work reached its parent", "child status unreadable", `run "lym batten {verb} some-slug" again`},
		},
		{
			name:     "MarkedPairPassesTheVerbsThatDoNotStartARun",
			verbs:    []string{"goto"},
			promoted: true,
		},
		{
			name:        "PromotedProbeErrorRefusesNamingTheProbeAndTheRerun",
			verbs:       []string{"run", "step"},
			promotedErr: errors.New("origin record unreadable"),
			wantErrors:  []string{"the pair's origin record", "origin record unreadable", `run "lym batten {verb} some-slug" again`},
		},
		{
			name:       "GroupingProjectRefusedNamingTheCreate",
			verbs:      []string{"run", "step"},
			project:    true,
			wantErrors: []string{"grouping project", `run "lym beam create some-slug"`},
		},
		{
			name:       "RunOfAGroupingProjectIsRefused",
			verbs:      []string{"run", "step"},
			project:    true,
			found:      true,
			producer:   battenrecipe.NameRunShed,
			wantErrors: []string{"grouping project", `run "lym beam create some-slug"`},
		},
		{
			name:    "FreshBeamProjectWithNoPairPassesOverACleanPrime",
			verbs:   []string{"run", "step"},
			project: true,
			beam:    true,
		},
		{
			name:       "FreshBeamProjectWithNoPairIsRefusedOverADirtyPrimeWhenItForksFromThePrime",
			verbs:      []string{"run", "step"},
			project:    true,
			beam:       true,
			dirty:      []string{"a.txt"},
			wantErrors: []string{"a.txt", "commit or revert"},
		},
		{
			name:       "FreshBeamProjectForkedFromAParentBeamPassesOverADirtyPrime",
			verbs:      []string{"run", "step"},
			project:    true,
			beam:       true,
			dirty:      []string{"a.txt"},
			parentBeam: "outer",
		},
		{
			name:       "FreshBeamProjectWithLeftRecordPartsIsRefused",
			verbs:      []string{"run", "step"},
			project:    true,
			beam:       true,
			parts:      fabriclayout.PairParts{RecordsWorktree: true},
			wantErrors: []string{"some-slug left a pair from an earlier run (records worktree)"},
		},
		{
			name:       "BeamProjectWhoseStatusIsDraftPassesWhereADraftTaskIsRefused",
			verbs:      []string{"run", "step"},
			project:    true,
			beam:       true,
			unreleased: boardengine.StatusDraft,
		},
		{
			name:       "UnmarkedBeamPairIsJudgedAsAFreshStart",
			verbs:      []string{"run", "step"},
			project:    true,
			beam:       true,
			parts:      fabriclayout.PairParts{TaskWorktree: true},
			wantErrors: []string{"some-slug left a pair from an earlier run (task worktree)"},
		},
		{
			name:       "UnreadableBeamPairRefusedNamingReconcileAndNotTheCancel",
			verbs:      []string{"run", "step"},
			project:    true,
			beam:       true,
			unreadable: true,
			parts:      fabriclayout.PairParts{TaskWorktree: true},
			wantErrors: []string{"no readable origin record", `"lym fabric reconcile"`},
		},
		{
			name:    "MarkedBeamPairPassesTheDirtAndLeftPairChecks",
			verbs:   []string{"run", "step"},
			project: true,
			beam:    true,
			marked:  true,
			parts:   fabriclayout.PairParts{TaskWorktree: true, RecordsWorktree: true, RecordsBranch: true},
			dirty:   []string{"a.txt"},
		},
		{
			name:     "BeamResumePastWorktreeCreateJudgesNothing",
			verbs:    []string{"run", "step"},
			project:  true,
			beam:     true,
			found:    true,
			producer: battenrecipe.NameLand,
			dirty:    []string{"a.txt"},
		},
		{
			name:       "ProjectProbeErrorRefusesNamingTheProbeAndTheRerun",
			verbs:      []string{"run", "step"},
			projectErr: errors.New("board unreadable"),
			wantErrors: []string{"the board entry", "board unreadable", `run "lym batten {verb} some-slug" again`},
		},
		{
			name:      "RaddleRefusalOfAFreshStartIsReturnedAsItStands",
			verbs:     []string{"run", "step"},
			raddle:    func() error { return startRefusal{"some-slug holds no record"} },
			wantExact: "some-slug holds no record",
		},
		{
			name:     "RaddleRefusalIsNotJudgedForAResume",
			verbs:    []string{"run", "step"},
			raddle:   func() error { return startRefusal{"some-slug holds no record"} },
			found:    true,
			producer: battenrecipe.NameRunShed,
		},
		{
			name:       "RaddleProbeErrorRefusesNamingTheProbeAndTheRerun",
			verbs:      []string{"run", "step"},
			raddle:     func() error { return errors.New("store unreadable") },
			wantErrors: []string{"the raddle entry's start", "store unreadable", `run "lym batten {verb} some-slug" again`},
		},
		{
			name:         "StoredRecordRefusalOfAFreshStartIsReturnedAsItStands",
			verbs:        []string{"run", "step"},
			storedRecord: func() error { return startRefusal{"some-slug holds no stored record"} },
			wantExact:    "some-slug holds no stored record",
		},
		{
			name:         "StoredRecordRefusalIsNotJudgedForAResume",
			verbs:        []string{"run", "step"},
			storedRecord: func() error { return startRefusal{"some-slug holds no stored record"} },
			found:        true,
			producer:     battenrecipe.NameRunShed,
		},
		{
			name:         "StoredRecordProbeErrorRefusesNamingTheProbeAndTheRerun",
			verbs:        []string{"run", "step"},
			storedRecord: func() error { return errors.New("board unreadable") },
			wantErrors:   []string{"the entry's stored decision record", "board unreadable", `run "lym batten {verb} some-slug" again`},
		},
		{
			name:    "NilSeamsCheckNothing",
			verbs:   []string{"run", "step", "goto"},
			noSeams: true,
		},
	}
	for _, tt := range tests {
		for _, verb := range tt.verbs {
			t.Run(verb+"/"+tt.name, func(t *testing.T) {
				t.Parallel()

				var guard startGuard
				if !tt.noSeams {
					guard = startGuard{
						Marker: func() (cancelMarkerReading, error) {
							if tt.marker == nil {
								return cancelMarkerReading{}, tt.markerErr
							}
							return *tt.marker, tt.markerErr
						},
						SourceDirty: func() ([]string, error) { return tt.dirty, tt.dirtyErr },
						PairParts:   func() (fabriclayout.PairParts, error) { return tt.parts, tt.partsErr },
						ParentBeam:  func() (string, error) { return tt.parentBeam, tt.beamErr },
						Promoted:    func() (bool, error) { return tt.promoted, tt.promotedErr },
						ReachedParent: func(shedengine.Status, bool) (bool, error) {
							return tt.reached, tt.reachedErr
						},
						Project:      func() (bool, bool, error) { return tt.project, tt.beam, tt.projectErr },
						PairMark:     func() (bool, bool, error) { return tt.marked, !tt.unreadable, nil },
						Claimed:      func() (bool, error) { return tt.claimed, nil },
						Unreleased:   func() (string, error) { return tt.unreleased, tt.unreleasedErr },
						GoalHold:     func() (*boardengine.GoalHoldError, error) { return tt.goalHold, nil },
						Raddle:       tt.raddle,
						StoredRecord: tt.storedRecord,
					}
				}

				err := guard.refuse(cmp.Or(tt.slug, "some-slug"), verb, shedengine.Status{CurrentProducer: tt.producer}, tt.found, tt.taskPresent)

				if tt.wantExact != "" {
					want := strings.ReplaceAll(tt.wantExact, "{verb}", verb)
					if err == nil || err.Error() != want {
						t.Errorf("refuse(%s) = %v; want %q", verb, err, want)
					}
					return
				}
				if len(tt.wantErrors) == 0 {
					if err != nil {
						t.Fatalf("refuse(%s) = %v; want nil", verb, err)
					}
					return
				}
				if err == nil {
					t.Fatalf("refuse(%s) = nil; want a refusal carrying %q", verb, tt.wantErrors)
				}
				for _, want := range tt.wantErrors {
					want = strings.ReplaceAll(want, "{verb}", verb)
					if !strings.Contains(err.Error(), want) {
						t.Errorf("refuse(%s) = %q; want it to carry %q", verb, err.Error(), want)
					}
				}
			})
		}
	}
}

func TestRefuseAtStart_JudgesADoneMotifRunAsTheFreshStartItsClearMakes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	clearsErr := errors.New("child recipe unreadable")
	refusal := startRefusal{"some-slug holds no record"}
	tests := []struct {
		name         string
		verb         string
		state        shedengine.State
		clears       bool
		clearsErr    error
		guardRefusal error
		wantAsked    bool
		wantFresh    bool
		wantPending  bool
	}{
		{name: "RunOverAClearingStartIsAFreshStart", verb: "run", state: shedengine.StateDone, clears: true, wantAsked: true, wantFresh: true, wantPending: true},
		{name: "StepOverAClearingStartIsAFreshStart", verb: "step", state: shedengine.StateDone, clears: true, wantAsked: true, wantFresh: true, wantPending: true},
		{name: "ADoneRunTheStartDoesNotClearIsNoFreshStart", verb: "run", state: shedengine.StateDone, wantAsked: true},
		{name: "AFailedReadRefuses", verb: "run", state: shedengine.StateDone, clearsErr: clearsErr, wantAsked: true},
		{name: "AGuardRefusalOfAClearingStartLeavesTheRunInPlace", verb: "run", state: shedengine.StateDone, clears: true, guardRefusal: refusal, wantAsked: true, wantFresh: true, wantPending: true},
		{name: "ARunningRunIsNotAsked", verb: "run", state: shedengine.StateRunning},
		{name: "GotoIsNotAsked", verb: "goto", state: shedengine.StateDone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			location := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "main", AnchorRel: "."}
			path := shedrun.StatusFile(location, "some-slug")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatalf("create the run directory: %v", err)
			}
			if err := os.WriteFile(path, []byte(`{"state":"`+string(tt.state)+`"}`), 0o644); err != nil {
				t.Fatalf("write the run status: %v", err)
			}

			asked, fresh, removed := false, false, false
			c := &battenCLI{location: location, slug: "some-slug", guard: startGuard{
				ClearsMotifRun: func() (bool, error) {
					asked = true
					return tt.clears, tt.clearsErr
				},
				ClearMotifRun: func() (bool, error) {
					removed = true
					return true, nil
				},
				Raddle: func() error {
					fresh = true
					return tt.guardRefusal
				},
			}}

			err := c.refuseAtStart(tt.verb)

			wantErr := tt.clearsErr
			if tt.guardRefusal != nil {
				wantErr = tt.guardRefusal
			}
			if wantErr == nil && err != nil {
				t.Fatalf("refuseAtStart(%q) error = %v; want nil", tt.verb, err)
			}
			if wantErr != nil && !errors.Is(err, wantErr) {
				t.Fatalf("refuseAtStart(%q) error = %v; want it to wrap %v", tt.verb, err, wantErr)
			}
			if tt.clearsErr != nil && !strings.Contains(err.Error(), `"lym batten run some-slug"`) {
				t.Errorf("refuseAtStart(%q) error = %q; want it to name the re-run", tt.verb, err)
			}
			if asked != tt.wantAsked {
				t.Errorf("ClearsMotifRun called = %v; want %v", asked, tt.wantAsked)
			}
			if fresh != tt.wantFresh {
				t.Errorf("the start judged fresh = %v; want %v", fresh, tt.wantFresh)
			}
			if c.motifRunClearPending != tt.wantPending {
				t.Errorf("motifRunClearPending = %v; want %v", c.motifRunClearPending, tt.wantPending)
			}
			if removed {
				t.Errorf("ClearMotifRun called by refuseAtStart; want the removal left to claimStart")
			}
		})
	}
}

func TestClaimStart_RemovesTheDoneMotifRunOnlyOnceTheOwnerCheckPasses(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	removeErr := errors.New("records commit refused")
	tests := []struct {
		name        string
		verb        string
		pending     bool
		owner       string
		removeErr   error
		wantOwned   bool
		wantPulls   int
		wantRemoved int
		wantPending bool
		// turnedAway makes the guard read the entry as not replacing the run after the owner check pulls the board.
		turnedAway bool
	}{
		{name: "AnOwnerCheckThatPassesRemovesTheRunOnce", verb: "run", pending: true, owner: "this", wantPulls: 1, wantRemoved: 1},
		{name: "AnOwnerCheckThatRefusesLeavesTheRunInPlace", verb: "run", pending: true, owner: "other", wantOwned: true, wantPulls: 1, wantPending: true},
		{name: "AFailedRemovalRefusesNamingTheRerun", verb: "step", pending: true, owner: "this", removeErr: removeErr, wantPulls: 1, wantRemoved: 1, wantPending: true},
		{name: "AnEntryThePullTurnedAwayFromRaddleLeavesTheRunInPlace", verb: "run", pending: true, owner: "this", turnedAway: true, wantPulls: 1},
		{name: "ADoneRunTheStartDoesNotReplaceIsNeitherPulledNorRemoved", verb: "run", owner: "other"},
		{name: "GotoJudgesNoOwnerAndRemovesNothing", verb: "goto", pending: true, owner: "other", wantPending: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			location := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "main", AnchorRel: "."}
			path := shedrun.StatusFile(location, "some-slug")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatalf("create the run directory: %v", err)
			}
			if err := os.WriteFile(path, []byte(`{"state":"done"}`), 0o644); err != nil {
				t.Fatalf("write the run status: %v", err)
			}
			owners := &fakeOwners{machine: "this", owners: ownedBy("this", tt.owner, false)}
			removed := 0
			c := &battenCLI{location: location, slug: "some-slug", owner: owners.seams(), motifRunClearPending: tt.pending, guard: startGuard{
				ClearsMotifRun: func() (bool, error) { return !tt.turnedAway, nil },
				ClearMotifRun: func() (bool, error) {
					removed++
					return true, tt.removeErr
				},
			}}

			err := c.claimStart(tt.verb)

			var owned *OwnedElsewhereError
			if got := errors.As(err, &owned); got != tt.wantOwned {
				t.Errorf("claimStart(%q) error = %v; want an owned-elsewhere refusal = %v", tt.verb, err, tt.wantOwned)
			}
			if tt.removeErr != nil && (!errors.Is(err, tt.removeErr) || !strings.Contains(err.Error(), `"lym batten step some-slug"`)) {
				t.Errorf("claimStart(%q) error = %v; want it to wrap the removal error and name the re-run", tt.verb, err)
			}
			if !tt.wantOwned && tt.removeErr == nil && err != nil {
				t.Errorf("claimStart(%q) error = %v; want nil", tt.verb, err)
			}
			if owners.pulls != tt.wantPulls {
				t.Errorf("owner pulls = %d; want %d", owners.pulls, tt.wantPulls)
			}
			if removed != tt.wantRemoved {
				t.Errorf("ClearMotifRun calls = %d; want %d", removed, tt.wantRemoved)
			}
			if c.motifRunClearPending != tt.wantPending {
				t.Errorf("motifRunClearPending = %v; want %v", c.motifRunClearPending, tt.wantPending)
			}
		})
	}
}

func TestClearsMotifRunOfRaddleEntry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const slug = "some-slug"
	entryOf := func(name, recipe string) string {
		return `{"id":0,"slug":"` + name + `","title":"R","kind":"task","labels":["bug"],"recipe":"` + recipe + `"}`
	}
	tests := []struct {
		name string
		// board is the entry list of board.json, or the whole file when rawBoard is set.
		board         string
		rawBoard      bool
		defaultRecipe string
		childRecipe   string
		want          bool
		wantErr       bool
	}{
		{name: "ASlugTheBoardLacksClearsNothing", board: entryOf("other-slug", shedrun.RecipeRaddle), childRecipe: shedrun.RecipeMotif},
		{name: "ABoardThatDoesNotReadIsAnError", board: "{not json", rawBoard: true, childRecipe: shedrun.RecipeMotif, wantErr: true},
		{name: "ADarnEntryWithADoneMotifRunClearsNothing", board: entryOf(slug, shedrun.RecipeDarn), childRecipe: shedrun.RecipeMotif},
		{name: "ARaddleEntryWhoseDoneRunRanRaddleClearsNothing", board: entryOf(slug, shedrun.RecipeRaddle), childRecipe: shedrun.RecipeRaddle},
		{name: "ARaddleEntryWhoseDoneRunRanMotifIsCleared", board: entryOf(slug, shedrun.RecipeRaddle), childRecipe: shedrun.RecipeMotif, want: true},
		{name: "AnEntryWithNoRecipeUnderARaddleDefaultIsCleared", board: entryOf(slug, ""), defaultRecipe: shedrun.RecipeRaddle, childRecipe: shedrun.RecipeMotif, want: true},
		{name: "AnEntryWithNoRecipeUnderTheTemplateDefaultClearsNothing", board: entryOf(slug, ""), childRecipe: shedrun.RecipeMotif},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			location := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "main", AnchorRel: "."}
			board := tt.board
			if !tt.rawBoard {
				board = `{"version":1,"entries":[` + board + `]}`
			}
			writeBoardHub(t, location, tt.defaultRecipe, board)
			statusPath := shedrun.StatusFile(location, slug)
			if err := os.MkdirAll(filepath.Dir(statusPath), 0o755); err != nil {
				t.Fatalf("create the run directory: %v", err)
			}
			if err := os.WriteFile(statusPath, []byte(`{"state":"done"}`), 0o644); err != nil {
				t.Fatalf("write the run status: %v", err)
			}
			if err := shedrun.WriteChildRecipe(location, slug, tt.childRecipe); err != nil {
				t.Fatalf("write the child recipe: %v", err)
			}

			got, err := clearsMotifRunOfRaddleEntry(location, slug)

			if (err != nil) != tt.wantErr {
				t.Fatalf("clearsMotifRunOfRaddleEntry() error = %v; want an error = %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("clearsMotifRunOfRaddleEntry() = %v; want %v", got, tt.want)
			}
			if _, statErr := os.Stat(statusPath); statErr != nil {
				t.Errorf("run status after the read: %v; want the run left in place", statErr)
			}
		})
	}
}

func TestRaddleStartRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const slug = "some-slug"
	created := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	other := created.Add(time.Hour)
	tests := []struct {
		name         string
		recordStored bool
		// stores maps a Sketch slug to its store.json record.
		stores map[string]boardengine.RaddleStoreEntry
		// wantErrors are substrings the refusal carries; none means the entry passes.
		wantErrors []string
	}{
		{
			name:       "NoStoredRecordRefusedNamingTheMotifUpsertAndTheRaddlePromote",
			wantErrors: []string{"holds none", `lym board upsert '{"slug":"some-slug","recipe":"motif"}'`, `"motif_reason":"<reason>"`, `lym board promote '{"slug":"some-slug"}'`},
		},
		{
			name:         "SlugFiledByAnotherSketchRefusedNamingTheRename",
			recordStored: true,
			stores:       map[string]boardengine.RaddleStoreEntry{"older-sketch": {Created: created, Filed: []string{"older-sketch", slug}}},
			wantErrors:   []string{"older-sketch", "lym board rename some-slug some-slug-2"},
		},
		{
			name:         "SlugAsItsOwnSketchUnderAnotherCreatedStampRefusedNamingTheRename",
			recordStored: true,
			stores:       map[string]boardengine.RaddleStoreEntry{slug: {Created: other, Filed: []string{slug}}},
			wantErrors:   []string{"lym board rename some-slug some-slug-2"},
		},
		{
			name:         "RenameTargetSkipsASlugTheStoreHolds",
			recordStored: true,
			stores: map[string]boardengine.RaddleStoreEntry{
				"older-sketch": {Created: created, Filed: []string{slug, slug + "-2"}},
			},
			wantErrors: []string{"lym board rename some-slug some-slug-3"},
		},
		{
			name:         "SlugAsItsOwnSketchUnderItsOwnStampPasses",
			recordStored: true,
			stores:       map[string]boardengine.RaddleStoreEntry{slug: {Created: created, Filed: []string{slug}}},
		},
		{
			name:         "StoreNotHoldingTheSlugPasses",
			recordStored: true,
			stores:       map[string]boardengine.RaddleStoreEntry{"unrelated": {Created: created, Filed: []string{"unrelated"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			boardDir := t.TempDir()
			for sketch, record := range tt.stores {
				directory := boardengine.RaddleStoreDir(boardDir, sketch)
				if err := os.MkdirAll(directory, 0o755); err != nil {
					t.Fatalf("create store directory: %v", err)
				}
				data, err := json.Marshal(record)
				if err != nil {
					t.Fatalf("encode store record: %v", err)
				}
				if err := os.WriteFile(filepath.Join(directory, "store.json"), data, 0o644); err != nil {
					t.Fatalf("write store record: %v", err)
				}
			}
			store, err := boardengine.ReadRaddleStore(boardDir)
			if err != nil {
				t.Fatalf("ReadRaddleStore: %v", err)
			}
			entry := boardengine.Task{Slug: slug, Created: created}

			got := raddleStartRefusal(entry, tt.recordStored, store)

			if len(tt.wantErrors) == 0 {
				if got != nil {
					t.Fatalf("raddleStartRefusal = %v; want nil", got)
				}
				return
			}
			if got == nil {
				t.Fatalf("raddleStartRefusal = nil; want a refusal carrying %q", tt.wantErrors)
			}
			for _, want := range tt.wantErrors {
				if !strings.Contains(got.Error(), want) {
					t.Errorf("raddleStartRefusal = %q; want it to carry %q", got.Error(), want)
				}
			}
		})
	}
}

func TestReadStoredRecordStartRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const slug = "some-slug"
	entryOf := func(name, recipe string, discussed bool) string {
		return fmt.Sprintf(`{"id":0,"slug":%q,"title":"J","kind":"task","labels":["bug"],"recipe":%q,"discussed":%v}`, name, recipe, discussed)
	}
	refusal := "some-slug runs the arras recipe, which builds from a stored decision record, and it holds none; " +
		"way forward: run its Discussion first as motif: " +
		"`lym board upsert '{\"slug\":\"some-slug\",\"recipe\":\"motif\"}'` " +
		"(a bug or enhancement entry also needs \"motif_reason\":\"<reason>\" in that payload), then `lym batten run some-slug`"
	tests := []struct {
		name string
		// board is the entry list of board.json, or the whole file when rawBoard is set.
		board         string
		rawBoard      bool
		defaultRecipe string
		// recordFile writes the slug's decision record file into the board directory.
		recordFile  bool
		wantRefusal bool
		// wantText is the refusal's text when it is not the missing stored record's.
		wantText string
		wantErr  bool
	}{
		{name: "AArrasEntryWithNoStoredRecordIsRefused", board: entryOf(slug, shedrun.RecipeArras, false), wantRefusal: true},
		{name: "AFlaggedArrasEntryWithNoRecordFileIsRefused", board: entryOf(slug, shedrun.RecipeArras, true), wantRefusal: true},
		{name: "AnEntryWithNoRecipeUnderAArrasDefaultIsRefused", board: entryOf(slug, "", false), defaultRecipe: shedrun.RecipeArras, wantRefusal: true},
		{name: "AnUnflaggedArrasEntryWithAStaleRecordFileIsRefused", board: entryOf(slug, shedrun.RecipeArras, false), recordFile: true, wantRefusal: true},
		{name: "AArrasEntryWithAStoredRecordPasses", board: entryOf(slug, shedrun.RecipeArras, true), recordFile: true},
		{name: "AnUndiscussedTapestryEntryPasses", board: entryOf(slug, shedrun.RecipeTapestry, false)},
		{name: "ASlugTheBoardLacksPasses", board: entryOf("other-slug", shedrun.RecipeArras, false)},
		{name: "ARecipeNoTaskWorktreeRunsIsLeftToTheChildSeed", board: entryOf(slug, "no-such-recipe", false)},
		{name: "ABoardThatDoesNotReadIsAnError", board: "{not json", rawBoard: true, wantErr: true},
		{
			name:        "ADossierIsRefused",
			board:       fmt.Sprintf(`{"id":0,"slug":%q,"title":"J","kind":"note","labels":["dossier"]}`, slug),
			wantRefusal: true,
			wantText: "some-slug is a dossier, which never runs; way forward: file a task or a project of its own with `lym board upsert`, " +
				"whose body holds the dossier's conclusion and whose dossiers names the dossier",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			location := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "main", AnchorRel: "."}
			board := tt.board
			if !tt.rawBoard {
				board = `{"version":1,"entries":[` + board + `]}`
			}
			writeBoardHub(t, location, tt.defaultRecipe, board)
			if tt.recordFile {
				path := filepath.Join(fabriclayout.BoardDir(location.HubPath), boardengine.DecisionFileName(slug))
				if err := os.WriteFile(path, []byte("# Record\n"), 0o644); err != nil {
					t.Fatalf("write the stored record: %v", err)
				}
			}

			err := readStoredRecordStartRefusal(location, slug)

			var refused startRefusal
			switch {
			case tt.wantRefusal:
				want := cmp.Or(tt.wantText, refusal)
				if !errors.As(err, &refused) || err.Error() != want {
					t.Errorf("readStoredRecordStartRefusal() = %v; want the start refusal %q", err, want)
				}
			case tt.wantErr:
				if err == nil || errors.As(err, &refused) {
					t.Errorf("readStoredRecordStartRefusal() = %v; want a probe error", err)
				}
			case err != nil:
				t.Errorf("readStoredRecordStartRefusal() = %v; want nil", err)
			}
		})
	}
}

func TestArmSeed_CancelMarkerRefusesTheWrite(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const slug = "some-slug"
	tests := []struct {
		name       string
		marker     cancelMarkerReading
		wantErr    string
		wantSeeded bool
	}{
		{name: "PresentMarkerRefusesAndWritesNoSeed", marker: cancelMarkerReading{Present: true, WriterAlive: true}, wantErr: "a cancel of some-slug is under way"},
		{name: "AbsentMarkerSeedsAsBefore", wantSeeded: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			location := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "code", AnchorRel: "."}
			c := &battenCLI{slug: slug, guard: startGuard{Marker: func() (cancelMarkerReading, error) { return tt.marker, nil }}}

			err := c.armSeed(location, slug, "run")

			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("armSeed(run) = %v; want a refusal carrying %q", err, tt.wantErr)
			}
			if tt.wantErr == "" && err != nil {
				t.Fatalf("armSeed(run) = %v; want nil", err)
			}
			if _, found, readErr := shedrun.ReadSeed(location, slug); readErr != nil || found != tt.wantSeeded {
				t.Errorf("ReadSeed = (found %v, err %v); want found %v", found, readErr, tt.wantSeeded)
			}
			records := listRunRecords(t, location, slug)
			if tt.wantSeeded && (len(records) != 1 || records[0].Role != runproc.RoleBatten) {
				t.Errorf("run records = %+v; want one batten record", records)
			}
			if !tt.wantSeeded && len(records) != 0 {
				t.Errorf("run records = %+v; want none after the refusal", records)
			}
		})
	}
}

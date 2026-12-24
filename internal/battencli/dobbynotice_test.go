// dobbynotice_test.go pins what the run notices read of a child over a task worktree on disk:
// the mapping of its status file, stop record and respawn memory record into dobby's reading;
// the held-lock reading of a child's driver; and the end time of its newest ended shuttle run.
// It also pins the stall chase's reading of a declared wait and of a running verify.

package battencli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/locationkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

func TestRunNotifyTags(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	got := runNotifyTags("pay")
	want := creelengine.PostTags{Run: "pay"}
	if got != want {
		t.Errorf("runNotifyTags(pay) = %+v; want %+v", got, want)
	}
}

// noticeTaskWorktree creates a directory the repository walk accepts as the root of the task worktree slug.
// The directory sits under a new hub, and it returns the hub's prime location.
func noticeTaskWorktree(t *testing.T, slug string) *lymcwd.Location {
	t.Helper()
	hub := t.TempDir()
	worktree := filepath.Join(hub, slug)
	for _, dir := range []string{filepath.Join(worktree, ".git", "objects"), filepath.Join(worktree, ".git", "refs")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(worktree, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return locationkit.Location(hub, "prime", ".")
}

// writeRecord writes content to path, making its directory.
func writeRecord(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDeclaredWait(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const slug = "run-a"
	passing := loomshed.RaddleState{Mode: loomengine.RaddleModeInteractive, Session: 2, ProposedSession: 2}
	approved := passing
	approved.Approval = &loomshed.RaddleApprovalRecord{Hash: "h", Session: 2}
	earlierSession := passing
	earlierSession.Session = 3
	noSession := loomshed.RaddleState{Mode: loomengine.RaddleModeInteractive}
	lockWait := parentlock.NewWait("main", "other")
	heldLanding := parentlock.NewWait("main", "")
	heldLanding.Hold = "action A3"

	tests := []struct {
		name string
		row  string
		// planAhead and raddle are the plan-ahead record and raddle state written, none when nil.
		planAhead *loomshed.PlanAheadRecord
		raddle    *loomshed.RaddleState
		// landingWait is the landing's wait record written, none when nil.
		landingWait *parentlock.Wait
		// approvalFile leaves the approval file the approval verb writes, whose presence alone ends the wait.
		approvalFile bool
		// otherSlug asks about a run whose task worktree is absent.
		otherSlug bool
		want      bool
	}{
		{name: "AParkMarkDeclaresAWaitAtAnyRow", row: "Darn-Write", planAhead: &loomshed.PlanAheadRecord{Parked: "Dependency-Await"}, want: true},
		{name: "APlanAheadRecordWithNoParkMarkDeclaresNone", row: "Darn-Write", planAhead: &loomshed.PlanAheadRecord{Verdict: loomshed.AheadVerdictAhead}},
		{name: "AnInteractiveProposalOfTheCurrentSessionWithNoApprovalDeclaresAWait", row: loomshed.NameRaddleWrite, raddle: &passing, want: true},
		{name: "AnApprovalFileEndsTheWait", row: loomshed.NameRaddleWrite, raddle: &passing, approvalFile: true},
		{name: "ARecordedApprovalEndsTheWait", row: loomshed.NameRaddleWrite, raddle: &approved},
		{name: "AProposalOfAnEarlierSessionDeclaresNone", row: loomshed.NameRaddleWrite, raddle: &earlierSession},
		{name: "ARaddleStateCountsOnlyAtRaddleWrite", row: "Darn-Write", raddle: &passing},
		{name: "AnInteractiveStateWithNoSessionDeclaresNone", row: loomshed.NameRaddleWrite, raddle: &noSession},
		{name: "AHeldLandingDeclaresAWait", row: loomshed.NameFinalize, landingWait: &heldLanding, want: true},
		{name: "AParentLockWaitDeclaresNone", row: loomshed.NameFinalize, landingWait: &lockWait},
		{name: "NoRecordsDeclareNone", row: loomshed.NameRaddleWrite},
		{name: "AnAbsentTaskWorktreeDeclaresNone", row: "Darn-Write", otherSlug: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			prime := noticeTaskWorktree(t, slug)
			taskLocation, err := taskWorktreeLocator(prime, slug)()
			if err != nil {
				t.Fatalf("locate the task worktree: %v", err)
			}
			if tt.planAhead != nil {
				record := *tt.planAhead
				err := loomshed.UpdatePlanAhead(loomengine.PlanAheadRecordPath(taskLocation), loomengine.PlanAheadRecordLockPath(taskLocation),
					func(loomshed.PlanAheadRecord, bool) (loomshed.PlanAheadRecord, error) { return record, nil })
				if err != nil {
					t.Fatalf("write the plan-ahead record: %v", err)
				}
			}
			if tt.raddle != nil {
				written := *tt.raddle
				_, err := loomshed.UpdateRaddleState(loomengine.RaddleStatePath(taskLocation), loomengine.RaddleStateLockPath(taskLocation),
					func(current *loomshed.RaddleState) { *current = written })
				if err != nil {
					t.Fatalf("write the raddle state: %v", err)
				}
			}
			if tt.landingWait != nil {
				scratch := loomengine.LoomScratchDir(taskLocation)
				if err := os.MkdirAll(scratch, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := parentlock.WriteWait(parentlock.WaitRecordPath(scratch), *tt.landingWait); err != nil {
					t.Fatal(err)
				}
			}
			if tt.approvalFile {
				writeRecord(t, loomengine.RaddleApproval(taskLocation), "")
			}
			asked := slug
			if tt.otherSlug {
				asked = "run-gone"
			}
			got, err := DeclaredWait(prime, asked, tt.row)
			if err != nil {
				t.Fatalf("DeclaredWait(%s, %s) = %v; want nil error", asked, tt.row, err)
			}
			if got != tt.want {
				t.Errorf("DeclaredWait(%s, %s) = %v; want %v", asked, tt.row, got, tt.want)
			}
		})
	}
}

func TestVerifyRunning(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const slug = "run-a"
	started := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	marker := func(pid int, state string) string {
		return fmt.Sprintf("site: verify\nattempt: 1\ncommand: lym gate test\nstarted: %s\npid: %d\nstate: %s\n", started.Format(time.RFC3339), pid, state)
	}

	tests := []struct {
		name string
		// marker is the verify marker written, none when empty.
		marker string
		// absent asks about a run whose task worktree is absent.
		absent      bool
		wantRunning bool
	}{
		{name: "AnAbsentTaskWorktreeIsNoneRunning", absent: true},
		{name: "ARunningMarkerReadsItsStartAndPID", marker: marker(os.Getpid(), "running"), wantRunning: true},
		{name: "AMarkerWaitingForASlotIsNoneRunning", marker: marker(os.Getpid(), "waiting")},
		{name: "AMarkerHeldByAPauseIsNoneRunning", marker: marker(os.Getpid(), "paused")},
		{name: "AMarkerWhoseProcessIsGoneIsNoneRunning", marker: marker(1<<30, "running")},
		{name: "NoMarkerIsNoneRunning"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			prime := noticeTaskWorktree(t, slug)
			taskLocation, err := taskWorktreeLocator(prime, slug)()
			if err != nil {
				t.Fatalf("locate the task worktree: %v", err)
			}
			if tt.marker != "" {
				writeRecord(t, verifytree.NewPaths(taskLocation.WorktreePath(), verifytree.Dir(taskLocation.AnchorPath())).Marker, tt.marker)
			}
			asked := slug
			if tt.absent {
				asked = "run-gone"
			}
			got, running, err := VerifyRunning(prime, asked)
			if err != nil {
				t.Fatalf("VerifyRunning() = %v; want nil error", err)
			}
			var want dobbyengine.VerifyReading
			if tt.wantRunning {
				want = dobbyengine.VerifyReading{Started: started, PID: os.Getpid()}
			}
			if running != tt.wantRunning || !got.Started.Equal(want.Started) || got.PID != want.PID {
				t.Errorf("VerifyRunning() = %+v, %v; want %+v, %v", got, running, want, tt.wantRunning)
			}
		})
	}
}

// writeProgressRecord writes the plan-ahead record of the task worktree at taskLocation with the modification time at.
func writeProgressRecord(t *testing.T, taskLocation *lymcwd.Location, at time.Time) {
	t.Helper()
	path := loomengine.PlanAheadRecordPath(taskLocation)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// TestDobbyRunNotices_NewestAgentEndReadsOnlyTheTaskWorktreesEndedRuns asserts the end-time seam:
// it returns the latest end of the ended runs under the slug's task worktree;
// it ignores a run still running there and an ended run of a sibling worktree;
// and it returns the zero time when the task worktree has none.
func TestDobbyRunNotices_NewestAgentEndReadsOnlyTheTaskWorktreesEndedRuns(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const slug = "run-a"
	prime := noticeTaskWorktree(t, slug)
	notices := DobbyRunNotices(prime, filepath.Join(prime.HubPath, "pause.json"), time.Minute)

	if ended, err := notices.NewestAgentEnd(context.Background(), slug); err != nil || !ended.IsZero() {
		t.Fatalf("NewestAgentEnd() = %v, %v with no run record; want the zero time, nil", ended, err)
	}

	writeRun := func(runsRoot, name, outcome string, modified time.Time) {
		t.Helper()
		dir := filepath.Join(runsRoot, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		record := fmt.Sprintf(`{"runId":%q,"strandName":"hub:task:impl","outcome":%q,"pid":1,"createdAt":"2026-01-01T09:00:00Z"}`, name, outcome)
		recordPath := filepath.Join(dir, "run.json")
		if err := os.WriteFile(recordPath, []byte(record), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(recordPath, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	taskLocation, err := taskWorktreeLocator(prime, slug)()
	if err != nil {
		t.Fatalf("locate the task worktree: %v", err)
	}
	taskRuns := filepath.Join(taskLocation.AnchorPath(), ".lym", "shuttle")
	siblingRuns := filepath.Join(prime.HubPath, "sibling", ".lym", "shuttle")
	taskEnded := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	writeRun(taskRuns, "older", "stopped", taskEnded.Add(-time.Hour))
	writeRun(taskRuns, "newest", "stopped", taskEnded)
	writeRun(taskRuns, "live", "running", taskEnded.Add(time.Hour))
	writeRun(siblingRuns, "elsewhere", "stopped", taskEnded.Add(2*time.Hour))

	if ended, err := notices.NewestAgentEnd(context.Background(), slug); err != nil || !ended.Equal(taskEnded) {
		t.Errorf("NewestAgentEnd() = %v, %v; want %v, nil, the newest ended run of the task worktree alone", ended, err, taskEnded)
	}
}

func TestReadNoticeChild(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const slug = "run-a"
	statusWritten := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	newestHistory := time.Date(2026, 1, 1, 11, 30, 0, 0, time.UTC)

	writeMemory := func(respawnStatusTime time.Time) func(t *testing.T, scratchDir string) {
		return func(t *testing.T, scratchDir string) {
			t.Helper()
			record := `{"respawns":3,"respawn_status_time":"` + respawnStatusTime.Format(time.RFC3339) + `"}`
			path := filepath.Join(scratchDir, battenrecipe.NameRunShed+"-memory.json")
			if err := os.WriteFile(path, []byte(record), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	tests := []struct {
		name string
		// memory writes the memory record into the scratch directory, none when nil.
		memory     func(t *testing.T, scratchDir string)
		wantCapped bool
		// progressWritten is the progress record's modification time, none written when zero.
		progressWritten time.Time
		// repeats is the folded repeats of the child status's newest history entry.
		repeats int
	}{
		{name: "ARepeatedNewestHistoryEntryCarriesItsRepeats", repeats: 2},
		{name: "ACappedChildCarriesTheRespawnCap", memory: writeMemory(statusWritten), wantCapped: true},
		{name: "AStatusWriteSinceTheLastRespawnIsNotCapped", memory: writeMemory(statusWritten.Add(-time.Minute))},
		{name: "AProgressWriteSinceTheLastRespawnIsNotCapped", memory: writeMemory(statusWritten), progressWritten: statusWritten.Add(time.Minute)},
		{name: "AMissingMemoryRecordIsNotCapped"},
		{
			name: "AnUnreadableMemoryRecordIsNotCappedAndStillReadsTheChild",
			memory: func(t *testing.T, scratchDir string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(scratchDir, battenrecipe.NameRunShed+"-memory.json"), []byte("{not json"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			prime := noticeTaskWorktree(t, slug)
			locateTask := taskWorktreeLocator(prime, slug)
			taskLocation, err := locateTask()
			if err != nil {
				t.Fatalf("locate the task worktree: %v", err)
			}
			statusPath, statusLockPath := shedrun.StatusFile(taskLocation, shedrun.SelfRunID), shedrun.StatusLock(taskLocation, shedrun.SelfRunID)
			for _, dir := range []string{filepath.Dir(statusPath), filepath.Dir(statusLockPath)} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			absent, found, err := readNoticeChild(prime, slug, locateTask)
			if err != nil || found || absent.PairDir != taskLocation.WorktreePath() {
				t.Fatalf("readNoticeChild() with no status = %+v, %v, %v; want not found with the task worktree root %q", absent, found, err, taskLocation.WorktreePath())
			}
			status := shedengine.Status{
				State:           shedengine.StateRunning,
				CurrentProducer: "Plan-Write",
				Error:           "waits on the plan",
				History: []shedengine.HistoryEntry{
					{Producer: "Worktree-Create", At: newestHistory.Add(-time.Hour).Format(time.RFC3339)},
					{Producer: "Seed-Child", At: newestHistory.Format(time.RFC3339), Repeats: tt.repeats},
				},
			}
			if err := state.WriteJSON(statusPath, statusLockPath, status); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(statusPath, statusWritten, statusWritten); err != nil {
				t.Fatal(err)
			}
			if err := shedrun.WriteChildRecipe(prime, slug, "darn"); err != nil {
				t.Fatal(err)
			}
			if tt.memory != nil {
				scratchDir := shedrun.ScratchDir(prime, slug)
				if err := os.MkdirAll(scratchDir, 0o755); err != nil {
					t.Fatal(err)
				}
				tt.memory(t, scratchDir)
			}
			if !tt.progressWritten.IsZero() {
				writeProgressRecord(t, taskLocation, tt.progressWritten)
			}

			child, found, err := readNoticeChild(prime, slug, locateTask)
			if err != nil || !found {
				t.Fatalf("readNoticeChild() found=%v, error=%v; want the child found", found, err)
			}
			if child.State != "running" || child.CurrentProducer != "Plan-Write" || child.Error != "waits on the plan" || child.HistoryLen != 2 {
				t.Errorf("readNoticeChild() = %+v; want the status file's state, producer, error and history length", child)
			}
			if child.Recipe != "darn" {
				t.Errorf("readNoticeChild() Recipe = %q; want the recorded child recipe \"darn\"", child.Recipe)
			}
			if child.LastRepeats != tt.repeats {
				t.Errorf("readNoticeChild() LastRepeats = %d; want %d", child.LastRepeats, tt.repeats)
			}
			if !child.NewestHistory.Equal(newestHistory) || !child.Modified.Equal(statusWritten) {
				t.Errorf("readNoticeChild() newest history %v, modified %v; want %v and %v", child.NewestHistory, child.Modified, newestHistory, statusWritten)
			}
			if child.PairDir != taskLocation.WorktreePath() {
				t.Errorf("readNoticeChild() PairDir = %q; want the task worktree root %q", child.PairDir, taskLocation.WorktreePath())
			}
			wantCap := 0
			if tt.wantCapped {
				wantCap = battenshed.RespawnCap
			}
			if child.RespawnCap != wantCap {
				t.Errorf("readNoticeChild() RespawnCap = %d; want %d", child.RespawnCap, wantCap)
			}
		})
	}
}

func TestReadNoticeChild_HaltFacts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const slug = "run-a"
	onEntry := shedengine.HaltFacts{Class: "unnamed", Settle: "operator", HaltsAtRow: 3, Halt: "Code-Review/s1"}
	onRecord := shedengine.HaltFacts{Class: "agent-launch", Settle: "orch", HaltsAtRow: 1, Halt: "Code-Review/s2"}
	entryIndex := 1
	history := func(facts shedengine.HaltFacts) []shedengine.HistoryEntry {
		return []shedengine.HistoryEntry{{Producer: "Worktree-Create"}, {Producer: "Code-Review", HaltFacts: facts}}
	}
	stopAt := func(runState shedengine.State, length int, index *int, facts shedengine.HaltFacts) shedrun.RecordedStop {
		return shedrun.RecordedStop{
			ID: "s", StopKey: shedrun.StopKey{CurrentProducer: "Code-Review", HistoryLength: length, State: string(runState)},
			HistoryIndex: index, Facts: facts,
		}
	}

	pastHistory := 2

	tests := []struct {
		name   string
		status shedengine.Status
		record shedrun.StopRecord
		// noRecord writes no stop record, and corrupt writes one that does not parse.
		noRecord, corrupt bool
		want              dobbyengine.HaltReading
		wantUnread        bool
	}{
		{
			name:     "NoStopRecordReadsNone",
			status:   shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Code-Review", History: history(onEntry)},
			noRecord: true,
		},
		{
			name:   "AnIndexPastTheHistoryReadsNone",
			status: shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Code-Review", History: history(onEntry)},
			record: shedrun.StopRecord{Open: true, Stop: stopAt(shedengine.StateBlocked, 2, &pastHistory, onRecord)},
		},
		{
			name:       "AnUnreadableStopRecordSaysTheHaltIsUnread",
			status:     shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Code-Review", History: history(onEntry)},
			corrupt:    true,
			wantUnread: true,
		},
		{
			name:   "TheHaltEntryTheRecordNamesCarriesTheFacts",
			status: shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Code-Review", History: history(onEntry)},
			record: shedrun.StopRecord{Open: true, Stop: stopAt(shedengine.StateBlocked, 2, &entryIndex, onRecord)},
			want:   dobbyengine.HaltReading{Class: "unnamed", Settle: "operator", HaltsAtRow: 3, Key: "Code-Review/s1"},
		},
		{
			name:   "AFailedStopWithNoHistoryEntryReadsTheRecordsFacts",
			status: shedengine.Status{State: shedengine.StateFailed, CurrentProducer: "Code-Review", History: history(shedengine.HaltFacts{})},
			record: shedrun.StopRecord{Open: true, Stop: stopAt(shedengine.StateFailed, 2, nil, onRecord)},
			want:   dobbyengine.HaltReading{Class: "agent-launch", Settle: "orch", HaltsAtRow: 1, Key: "Code-Review/s2"},
		},
		{
			name:   "AFoldThatClearedTheEntrysFactsReadsNone",
			status: shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Code-Review", History: history(shedengine.HaltFacts{})},
			record: shedrun.StopRecord{Open: true, Stop: stopAt(shedengine.StateBlocked, 2, &entryIndex, onRecord)},
		},
		{
			name: "TheNextTransitionReadsNone",
			status: shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Code-Review",
				History: append(history(onEntry), shedengine.HistoryEntry{Producer: "Code-Review"})},
			record: shedrun.StopRecord{Open: true, Stop: stopAt(shedengine.StateBlocked, 2, &entryIndex, onRecord)},
		},
		{
			name:   "AClosedStopReadsNone",
			status: shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Code-Review", History: history(onEntry)},
			record: shedrun.StopRecord{Stop: stopAt(shedengine.StateBlocked, 2, &entryIndex, onRecord)},
		},
		{
			name:   "ARunningChildReadsNone",
			status: shedengine.Status{State: shedengine.StateRunning, CurrentProducer: "Code-Review", History: history(onEntry)},
			record: shedrun.StopRecord{Open: true, Stop: stopAt(shedengine.StateRunning, 2, &entryIndex, onRecord)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			prime := noticeTaskWorktree(t, slug)
			locateTask := taskWorktreeLocator(prime, slug)
			taskLocation, err := locateTask()
			if err != nil {
				t.Fatalf("locate the task worktree: %v", err)
			}
			statusPath, statusLockPath := shedrun.StatusFile(taskLocation, shedrun.SelfRunID), shedrun.StatusLock(taskLocation, shedrun.SelfRunID)
			recordPath, recordLockPath := shedrun.StopRecordFile(taskLocation, shedrun.SelfRunID), shedrun.StopRecordLock(taskLocation, shedrun.SelfRunID)
			for _, dir := range []string{filepath.Dir(statusPath), filepath.Dir(statusLockPath), filepath.Dir(recordPath), filepath.Dir(recordLockPath)} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := state.WriteJSON(statusPath, statusLockPath, tt.status); err != nil {
				t.Fatal(err)
			}
			switch {
			case tt.corrupt:
				if err := os.WriteFile(recordPath, []byte("{not json"), 0o644); err != nil {
					t.Fatal(err)
				}
			case !tt.noRecord:
				if err := state.WriteJSON(recordPath, recordLockPath, tt.record); err != nil {
					t.Fatal(err)
				}
			}
			child, found, err := readNoticeChild(prime, slug, locateTask)
			if err != nil || !found {
				t.Fatalf("readNoticeChild() found=%v, error=%v; want the child found", found, err)
			}
			if child.Halt != tt.want || child.HaltUnread != tt.wantUnread {
				t.Errorf("readNoticeChild() Halt = %+v, HaltUnread = %v; want %+v, %v", child.Halt, child.HaltUnread, tt.want, tt.wantUnread)
			}
		})
	}
}

func TestBattenRunHalt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const slug = "run-a"
	stamped := shedengine.HaltFacts{Class: "unnamed", Settle: "orch", HaltsAtRow: 2, Halt: "Land/k1"}
	status := func(runState shedengine.State) shedengine.Status {
		return shedengine.Status{
			State: runState, CurrentProducer: "Land",
			History: []shedengine.HistoryEntry{{Producer: "Land", HaltFacts: stamped}},
		}
	}
	entryIndex := 0
	record := shedrun.StopRecord{Open: true, Stop: shedrun.RecordedStop{
		ID: "s", StopKey: shedrun.StopKey{CurrentProducer: "Land", HistoryLength: 1, State: "blocked"}, HistoryIndex: &entryIndex,
	}}

	tests := []struct {
		name   string
		status shedengine.Status
		// noStatus writes no status, and corrupt writes a stop record that does not parse.
		noStatus, corrupt bool
		want              dobbyengine.HaltReading
		wantErr           bool
	}{
		{
			name:   "ABlockedRunReadsTheFactsOfItsHaltEntry",
			status: status(shedengine.StateBlocked),
			want:   dobbyengine.HaltReading{Class: "unnamed", Settle: "orch", HaltsAtRow: 2, Key: "Land/k1"},
		},
		{name: "ARunningRunReadsNone", status: status(shedengine.StateRunning)},
		{name: "ARunWithNoStatusReadsNone", noStatus: true},
		{name: "AnUnreadableStopRecordIsAnError", status: status(shedengine.StateBlocked), corrupt: true, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			prime := noticeTaskWorktree(t, slug)
			statusPath, statusLockPath := shedrun.StatusFile(prime, slug), shedrun.StatusLock(prime, slug)
			recordPath, recordLockPath := shedrun.StopRecordFile(prime, slug), shedrun.StopRecordLock(prime, slug)
			for _, dir := range []string{filepath.Dir(statusPath), filepath.Dir(statusLockPath), filepath.Dir(recordPath), filepath.Dir(recordLockPath)} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if !tt.noStatus {
				if err := state.WriteJSON(statusPath, statusLockPath, tt.status); err != nil {
					t.Fatal(err)
				}
			}
			if tt.corrupt {
				if err := os.WriteFile(recordPath, []byte("{not json"), 0o644); err != nil {
					t.Fatal(err)
				}
			} else if err := state.WriteJSON(recordPath, recordLockPath, record); err != nil {
				t.Fatal(err)
			}

			got, err := BattenRunHalt(prime, slug)
			if (err != nil) != tt.wantErr {
				t.Fatalf("BattenRunHalt() error = %v; want error %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("BattenRunHalt() = %+v; want %+v", got, tt.want)
			}
		})
	}
}

func TestArbiterAttempts_BattenRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const slug = "run-a"
	deadline := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	attempt := loomengine.ArbiterAttempt{
		Number: 2, StopKey: shedrun.StopKey{CurrentProducer: "Land", HistoryLength: 7, State: "blocked"},
		StrandGUID: "g1", Deadline: deadline,
	}
	reading := dobbyengine.ArbiterAttemptReading{
		Number: 2, Row: "Land", HistoryLen: 7, State: "blocked", StrandGUID: "g1", Deadline: deadline,
	}
	settled := reading
	settled.Settled = true

	tests := []struct {
		name string
		// written writes the attempt, and envelope its envelope, into the batten run's arbiter directory.
		written, envelope bool
		// unreadable adds an attempt directory with no attempt record.
		unreadable bool
		want       []dobbyengine.ArbiterAttemptReading
		wantErr    bool
	}{
		{name: "NoAttemptReadsNone", want: []dobbyengine.ArbiterAttemptReading{}},
		{name: "AnAttemptWithNoEnvelopeReadsItsStopKeyUnsettled", written: true, want: []dobbyengine.ArbiterAttemptReading{reading}},
		{name: "AnAttemptWithItsEnvelopeReadsSettled", written: true, envelope: true, want: []dobbyengine.ArbiterAttemptReading{settled}},
		{name: "AnAttemptDirectoryWithNoRecordIsAnError", unreadable: true, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			prime := noticeTaskWorktree(t, slug)
			arbiterDir := shedrun.ArbiterDir(prime, slug)
			attemptDir := filepath.Join(arbiterDir, "attempt-2")
			if tt.written {
				if err := loomengine.WriteArbiterAttempt(attemptDir, attempt); err != nil {
					t.Fatal(err)
				}
			}
			if tt.envelope {
				if err := loomengine.WriteArbiterEnvelope(loomengine.ArbiterEnvelopePath(attemptDir), loomengine.ArbiterEnvelope{Verdict: loomengine.ArbiterVerdictResume}); err != nil {
					t.Fatal(err)
				}
			}
			if tt.unreadable {
				if err := os.MkdirAll(attemptDir, 0o755); err != nil {
					t.Fatal(err)
				}
			}

			got, err := ArbiterAttempts(prime, slug, true)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ArbiterAttempts() error = %v; want error %v", err, tt.wantErr)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("ArbiterAttempts() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestChildDriverLockHeld(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const slug = "run-a"

	tests := []struct {
		name string
		// arrange holds or breaks the child's locks under taskLocation.
		arrange func(t *testing.T, taskLocation *lymcwd.Location)
		want    bool
	}{
		{name: "NoLockHeldReadsNotAlive", arrange: func(*testing.T, *lymcwd.Location) {}},
		{
			name: "AHeldDriverLockReadsAlive",
			arrange: func(t *testing.T, taskLocation *lymcwd.Location) {
				t.Helper()
				holdLock(t, shedrun.DriverLock(taskLocation, shedrun.SelfRunID))
			},
			want: true,
		},
		{
			name: "AHeldRunLockReadsAlive",
			arrange: func(t *testing.T, taskLocation *lymcwd.Location) {
				t.Helper()
				holdLock(t, shedrun.RunLock(taskLocation, shedrun.SelfRunID))
			},
			want: true,
		},
		{
			name: "AHeldLoomBootstrapLockReadsAlive",
			arrange: func(t *testing.T, taskLocation *lymcwd.Location) {
				t.Helper()
				holdLock(t, loomengine.LoomBootstrapLock(taskLocation))
			},
			want: true,
		},
		{
			name: "AnUnreadableLockReadsAlive",
			arrange: func(t *testing.T, taskLocation *lymcwd.Location) {
				t.Helper()
				// A file where the scratch directory belongs makes the lock's directory impossible to create.
				scratchDir := shedrun.ScratchDir(taskLocation, shedrun.SelfRunID)
				if err := os.MkdirAll(filepath.Dir(scratchDir), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(scratchDir, nil, 0o644); err != nil {
					t.Fatal(err)
				}
			},
			want: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			taskLocation := locationkit.Location(t.TempDir(), slug, ".")
			tt.arrange(t, taskLocation)
			if got := childDriverLockHeld(slug, taskLocation); got != tt.want {
				t.Errorf("childDriverLockHeld() = %v; want %v", got, tt.want)
			}
		})
	}
}

// holdLock takes the write lock at lockPath until the test ends.
func holdLock(t *testing.T, lockPath string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatal(err)
	}
	held, free, err := lock.TryAcquireWriteLock(lockPath)
	if err != nil || !free {
		t.Fatalf("TryAcquireWriteLock(%q) free=%v, error=%v; want the lock taken", lockPath, free, err)
	}
	t.Cleanup(func() { _ = held.Release() })
}

// recoverbatch_test.go exercises RecoverBatch end to end.
// A temp directory backs WorktreeRoot over a fakeGit for the head, dirty and merge questions.
// A real *shuttleengine.Runner wired over the shuttlefake Reed/Engine is the Starter.
// A fake clock replays the whole bounded-wait sequence with no real sleeps.
// This file's tests centre on the re-entrancy contract: spawn once, attach thereafter, elapsed time across calls.

package websterengine_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/languageconfig"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/planglyph"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
	"github.com/Knatte18/quarry/quarry"
)

// TestRecoverBatch_FirstCallSpawnsArchivesStaleReportAndStopsLiveStrand proves the following:
// for a batch with no live recovery record, the first call spawns a fresh recovery strand:
// a stale report at the batch's own report path is archived, renamed with a timestamp suffix and never deleted;
// a prior recorded strand still reported live by the reed is stopped;
// the fresh BatchState's strand fields are recorded;
// and, with no report landing inside the wait window, the call returns Running with Spawned: true.
//
//testtiming:keep pins the whole first-spawn effect — the stale report archived under the injected clock's stamp, the prior live strand stopped and every recorded strand field — which the spawn-decision table only samples one field at a time
func TestRecoverBatch_FirstCallSpawnsArchivesStaleReportAndStopsLiveStrand(t *testing.T) {
	tiergate.Require(t, 0)
	fx := newRecoverFixture(t)

	stalePath := filepath.Join(fx.ReportsDir, "01-json-flag.yaml")
	if err := os.WriteFile(stalePath, []byte("status: FAILED\nhead_sha: deadbeef\n"), 0o644); err != nil {
		t.Fatalf("seed stale report: %v", err)
	}

	fx.Deps.State.Batches[1] = &websterengine.BatchState{
		Slug: "json-flag", Kind: "recovery", Terminal: true, Status: "dead", StrandGUID: "orphan-1",
	}
	fx.Reed.Strands = []reedengine.StrandStatus{{GUID: "orphan-1", Live: true}}

	clk := &recoverFakeClock{now: time.Unix(0, 0)}
	result, err := driveRecoverBatch(fx.Deps, 1, 3*time.Second, clk)
	if err != nil {
		t.Fatalf("RecoverBatch() error = %v; want nil", err)
	}
	if !result.Spawned {
		t.Error("RecoverResult.Spawned = false; want true (first call spawns)")
	}
	if !result.Running {
		t.Errorf("RecoverResult.Running = false; want true (no report landed inside the wait window)")
	}
	if result.Digest != nil {
		t.Errorf("RecoverResult.Digest = %+v; want nil for a running result", result.Digest)
	}

	// The stale report was archived, renamed with a timestamp suffix and never deleted;
	// the live path is free for the fresh recovery's own report.
	if _, statErr := os.Stat(stalePath); !os.IsNotExist(statErr) {
		t.Errorf("stat(%s) = %v; want the live report path freed (archived away)", stalePath, statErr)
	}
	archived, globErr := filepath.Glob(filepath.Join(fx.ReportsDir, "01-json-flag-*.yaml"))
	if globErr != nil || len(archived) != 1 {
		t.Fatalf("archived report glob = %v, %v; want exactly 1 archive", archived, globErr)
	}
	// The archive timestamp comes from the injected clock, not the wall clock;
	// the clock starts at time.Unix(0,0).
	// recoverSpawn archives with clk.Now, so a test clock makes the archive name deterministic.
	if !strings.Contains(archived[0], "19700101T000000Z") {
		t.Errorf("archived report %q; want the injected-clock epoch stamp 19700101T000000Z", archived[0])
	}
	data, err := os.ReadFile(archived[0])
	if err != nil {
		t.Fatalf("read archived report %s: %v", archived[0], err)
	}
	if !strings.Contains(string(data), "status: FAILED") {
		t.Errorf("archived report content = %q; want the prior report preserved verbatim", string(data))
	}

	// The prior orphan's live strand was stopped before the fresh spawn.
	found := false
	for _, guid := range fx.Reed.RemovedGUIDs {
		if guid == "orphan-1" {
			found = true
		}
	}
	if !found {
		t.Errorf("RemoveStrand calls = %v; want the prior live strand %q stopped", fx.Reed.RemovedGUIDs, "orphan-1")
	}

	if len(fx.Reed.AddedSpecs) != 1 || fx.Reed.AddedSpecs[0].Segment != string(segmentcolor.Webster) {
		t.Errorf("AddStrand specs = %+v; want exactly one carrying Segment %q", fx.Reed.AddedSpecs, segmentcolor.Webster)
	}

	// The fresh BatchState's strand fields are recorded.
	bs := fx.Deps.State.Batches[1]
	if bs.Kind != "recovery" {
		t.Errorf("BatchState.Kind = %q; want %q", bs.Kind, "recovery")
	}
	if bs.Terminal {
		t.Error("BatchState.Terminal = true after a running result; want false")
	}
	if bs.StrandGUID == "" || bs.StrandGUID == "orphan-1" {
		t.Errorf("BatchState.StrandGUID = %q; want a freshly minted guid distinct from the stopped orphan", bs.StrandGUID)
	}
	if bs.ShuttleRunDir == "" {
		t.Error("BatchState.ShuttleRunDir is empty; want the resolved run directory")
	}
	if bs.EventsPath == "" {
		t.Error("BatchState.EventsPath is empty; want the resolved events.jsonl path")
	}
	if _, parseErr := time.Parse(time.RFC3339, bs.SpawnedAt); parseErr != nil {
		t.Errorf("BatchState.SpawnedAt = %q: %v; want a valid RFC3339 timestamp", bs.SpawnedAt, parseErr)
	}
	wantHead := fx.Git.head
	if bs.StartSHA != wantHead {
		t.Errorf("BatchState.StartSHA = %q; want the fresh HeadSHA %q", bs.StartSHA, wantHead)
	}

	if fx.Engine.PrepareCalls != 1 {
		t.Errorf("Engine.prepareCalls = %d; want exactly 1", fx.Engine.PrepareCalls)
	}
}

// TestRecoverBatch_DoneReportGuard proves the finished-work guard.
// A batch whose on-disk report already parses to status: done is refused.
// The refusal names record-batch as the consuming verb and leaves the report in place for it;
// recover-batch never archives finished work.
// The exception is a batch whose persisted state is terminal dead, the dead-orphan late-report case:
// the report is archived and the spawn proceeds.
func TestRecoverBatch_DoneReportGuard(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const doneReport = "status: OK\nhead_sha: deadbeef\n"
	cases := []struct {
		name  string
		prior *websterengine.BatchState
		check func(t *testing.T, fx *recoverFixture, result *recoverDriveResult, err error)
	}{
		{
			name: "a done report with no prior record is refused",
			check: func(t *testing.T, fx *recoverFixture, result *recoverDriveResult, err error) {
				if err == nil {
					t.Fatal("RecoverBatch() with a done report = nil error; want the finished-work refusal")
				}
				if !strings.Contains(err.Error(), "record-batch") || !strings.Contains(err.Error(), "`lym webster record-batch 1`") {
					t.Errorf("error = %q; want it to name `lym webster record-batch 1` as the consuming verb", err.Error())
				}
				// The done report must be untouched — never archived by a refusal.
				if _, statErr := os.Stat(filepath.Join(fx.ReportsDir, "01-json-flag.yaml")); statErr != nil {
					t.Errorf("stat(done report) = %v; want the report left in place for record-batch", statErr)
				}
				if fx.Engine.PrepareCalls != 0 {
					t.Errorf("Engine.prepareCalls = %d; want 0 (no spawn on refusal)", fx.Engine.PrepareCalls)
				}
			},
		},
		{
			name:  "a done report over a terminal dead prior is archived and a strand spawned",
			prior: &websterengine.BatchState{Slug: "json-flag", Kind: "recovery", Terminal: true, Status: "dead"},
			check: func(t *testing.T, fx *recoverFixture, result *recoverDriveResult, err error) {
				if err != nil {
					t.Fatalf("RecoverBatch() for a dead batch with a late done report = %v; want the archive-and-respawn path", err)
				}
				if !result.Spawned {
					t.Error("RecoverResult.Spawned = false; want true (dead-orphan late report is archive-never-refuse)")
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fx := newRecoverFixture(t)
			if err := os.WriteFile(filepath.Join(fx.ReportsDir, "01-json-flag.yaml"), []byte(doneReport), 0o644); err != nil {
				t.Fatalf("seed done report: %v", err)
			}
			if tc.prior != nil {
				fx.Deps.State.Batches[1] = tc.prior
			}

			result, err := driveRecoverBatch(fx.Deps, 1, time.Second, &recoverFakeClock{now: time.Unix(0, 0)})
			tc.check(t, fx, result, err)
		})
	}
}

// TestRecoverBatch_SecondCall asserts how a re-entrant second call classifies a recovery strand the first call spawned.
// A landed report attaches without re-spawning and persists the done digest.
// A report that disagrees with the worktree, or a HEAD moved by anything but a clean parent merge, is refused;
// it leaves the batch non-terminal.
// The recovery timeout is measured from the recorded SpawnedAt across calls.
// The default wait budget ends a silent strand dead inside one call, but returns at a report that landed.
// Over real Claude hook lines, a turn end counts dead/asking only when no later turn start follows it;
// it has stood past the settle, and nothing keeps it waiting.
func TestRecoverBatch_SecondCall(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// secondCall is what a case's afterFirst reports about the second call it prepared.
	type secondCall struct {
		// head is the head_sha the seeded report names.
		head string
		// refusal lists what the second call's error contains; nil means it succeeds.
		refusal []string
	}
	// attempt is one second call's outcome, with the facts recorded before it ran.
	type attempt struct {
		second      *recoverDriveResult
		runDir      string
		strandGUID  string
		clockBefore time.Time
		head        string
	}
	seedReportAtHead := func(t *testing.T, fx *recoverFixture) string {
		head := fx.Head(t)
		writeRecoverReport(t, fx.ReportsDir, "status: OK\nhead_sha: "+head+"\n")
		return head
	}
	// checkRecoveryRunning asserts the second call left the recovery strand running: no digest and the strand not stopped.
	checkRecoveryRunning := func(t *testing.T, fx *recoverFixture, a attempt) {
		if !a.second.Running || a.second.Digest != nil {
			t.Fatalf("second call = %+v (digest %+v); want Running with no digest", a.second, a.second.Digest)
		}
		if slices.Contains(fx.Reed.RemovedGUIDs, a.strandGUID) {
			t.Errorf("RemoveStrand calls = %v; want the running strand %q kept", fx.Reed.RemovedGUIDs, a.strandGUID)
		}
	}
	// checkRecoveryAsking asserts the second call classified the strand dead/asking.
	checkRecoveryAsking := func(t *testing.T, _ *recoverFixture, a attempt) {
		if a.second.Running || a.second.Digest == nil {
			t.Fatalf("second call = %+v; want a terminal digest", a.second)
		}
		if a.second.Digest.Status != websterengine.DigestStatusDead || a.second.Digest.DeadReason != websterengine.DeadReasonAsking {
			t.Errorf("Digest = %+v; want dead/%s", a.second.Digest, websterengine.DeadReasonAsking)
		}
	}

	cases := []struct {
		name string
		// config edits the deps before the first call.
		config func(fx *recoverFixture)
		// singleCall drives one call only, with the default wait budget.
		singleCall bool
		// afterFirst prepares the second call, between the two separate CLI invocations.
		afterFirst func(t *testing.T, fx *recoverFixture, clk *recoverFakeClock) secondCall
		// useBudget gives the second call the default wait budget instead of a short wait.
		useBudget bool
		check     func(t *testing.T, fx *recoverFixture, a attempt)
	}{
		{
			// The re-fork's report self-reports the worktree's real HEAD;
			// the head_sha cross-check refuses a report whose SHA disagrees with the worktree it left behind.
			name: "a landed report attaches and persists the done digest",
			afterFirst: func(t *testing.T, fx *recoverFixture, clk *recoverFakeClock) secondCall {
				return secondCall{head: seedReportAtHead(t, fx)}
			},
			check: func(t *testing.T, fx *recoverFixture, a attempt) {
				if a.second.Spawned {
					t.Error("second call Spawned = true; want false (ATTACH, not a re-spawn)")
				}
				if a.second.Running {
					t.Error("second call Running = true; want false (terminal once the report landed)")
				}
				if a.second.Digest == nil || a.second.Digest.Status != websterengine.DigestStatusDone {
					t.Fatalf("second call Digest = %+v; want a done digest", a.second.Digest)
				}
				if len(a.second.Warnings) != 0 {
					t.Errorf("second call Warnings = %v; want none", a.second.Warnings)
				}
				if fx.Engine.PrepareCalls != 1 {
					t.Errorf("Engine.prepareCalls = %d; want exactly 1 (no second spawn on ATTACH)", fx.Engine.PrepareCalls)
				}

				bs := fx.Deps.State.Batches[1]
				if !bs.Terminal {
					t.Error("BatchState.Terminal = false; want true")
				}
				if bs.Status != websterengine.DigestStatusDone {
					t.Errorf("BatchState.Status = %q; want %q", bs.Status, websterengine.DigestStatusDone)
				}
				if bs.Digest == nil {
					t.Error("BatchState.Digest = nil; want the persisted digest")
				}
				// A recovery-completed batch must land in the accumulated CardSHAs trail exactly like a fork batch;
				// otherwise the integration-suite bisect searches a gapped trail and blames the wrong card.
				if len(bs.CardSHAs) != 1 || bs.CardSHAs[0] != a.head {
					t.Errorf("BatchState.CardSHAs = %v; want [%s] persisted at recovery terminal", bs.CardSHAs, a.head)
				}
				if fx.Deps.State.CurrentBatch != 0 {
					t.Errorf("State.CurrentBatch = %d; want 0 (cleared)", fx.Deps.State.CurrentBatch)
				}

				// done-substrate release: strand removed, run dir removed.
				if !slices.Contains(fx.Reed.RemovedGUIDs, a.strandGUID) {
					t.Errorf("RemoveStrand calls = %v; want the done strand %q removed", fx.Reed.RemovedGUIDs, a.strandGUID)
				}
				if _, statErr := os.Stat(a.runDir); !os.IsNotExist(statErr) {
					t.Errorf("stat(%s) = %v; want the done run dir removed", a.runDir, statErr)
				}
			},
		},
		{
			name: "a landed report records the guard's deviations in the persisted digest",
			config: func(fx *recoverFixture) {
				fx.Index.delta.Created = []quarry.Symbol{
					{ID: "other#C", File: "other/b.go"},
					{ID: "other#B", File: "other/b.go"},
					{ID: "other#A", File: "other/a.go"},
				}
			},
			afterFirst: func(t *testing.T, fx *recoverFixture, clk *recoverFakeClock) secondCall {
				return secondCall{head: seedReportAtHead(t, fx)}
			},
			check: func(t *testing.T, fx *recoverFixture, a attempt) {
				want := []string{"other/a.go", "other/b.go"}
				if got := fx.Deps.State.Batches[1].Digest.Deviations; !slices.Equal(got, want) {
					t.Errorf("persisted Digest.Deviations = %v; want %v, deduplicated and sorted", got, want)
				}
				for _, w := range a.second.Warnings {
					if strings.Contains(w, "scope-outside-plan") {
						t.Errorf("Warnings = %v; want no scope-outside-plan warning", a.second.Warnings)
					}
				}
			},
		},
		{
			// The recovery path applies RecordBatch's own head_sha cross-check:
			// a report that disagrees with the worktree is refused loudly.
			// It is never persisted into the digest or the bisect trail.
			name: "a report whose head_sha disagrees with the worktree is a hard error",
			afterFirst: func(t *testing.T, fx *recoverFixture, clk *recoverFakeClock) secondCall {
				writeRecoverReport(t, fx.ReportsDir, "status: OK\nhead_sha: main\n")
				return secondCall{refusal: []string{"does not match the worktree's actual HEAD"}}
			},
		},
		{
			name: "an abbreviated head_sha records the full SHA",
			afterFirst: func(t *testing.T, fx *recoverFixture, clk *recoverFakeClock) secondCall {
				head := fx.Head(t)
				writeRecoverReport(t, fx.ReportsDir, "status: OK\nhead_sha: "+head[:9]+"\n")
				return secondCall{head: head}
			},
			check: func(t *testing.T, fx *recoverFixture, a attempt) {
				if a.second.Digest == nil || a.second.Digest.HeadSHA != a.head {
					t.Errorf("Digest = %+v; want HeadSHA %q", a.second.Digest, a.head)
				}
				if got := fx.Deps.State.Batches[1].CardSHAs; len(got) != 1 || got[0] != a.head {
					t.Errorf("CardSHAs = %v; want [%s]", got, a.head)
				}
			},
		},
		{
			name: "an abbreviated head_sha naming no commit is refused",
			afterFirst: func(t *testing.T, fx *recoverFixture, clk *recoverFakeClock) secondCall {
				writeRecoverReport(t, fx.ReportsDir, "status: OK\nhead_sha: abcdef123\n")
				return secondCall{refusal: []string{"report head_sha unresolved", "names no commit", "`git rev-parse HEAD`"}}
			},
		},
		{
			name: "a plain commit on top of the report's head is refused with both SHAs",
			afterFirst: func(t *testing.T, fx *recoverFixture, clk *recoverFakeClock) secondCall {
				head := seedReportAtHead(t, fx)
				newHead := fx.Git.commit()
				return secondCall{head: head, refusal: []string{head, newHead, "only merge commits"}}
			},
		},
		{
			name: "a conflicting merge left in progress is refused with the continue/abort pointer",
			afterFirst: func(t *testing.T, fx *recoverFixture, clk *recoverFakeClock) secondCall {
				head := seedReportAtHead(t, fx)
				fx.Git.merging = true
				return secondCall{head: head, refusal: []string{"merge --continue", "merge --abort"}}
			},
			// A refusing call returns no result, so the check reads only the reed double.
			check: func(t *testing.T, fx *recoverFixture, a attempt) {
				if !slices.Contains(fx.Reed.RemovedGUIDs, a.strandGUID) {
					t.Errorf("RemoveStrand calls = %v; want the recovery strand %q removed although the call refused", fx.Reed.RemovedGUIDs, a.strandGUID)
				}
			},
		},
		{
			// recover-batch follows record-batch's merge-only head rule.
			// A --no-ff parent merge landing after the report's head is accepted, and the moved-HEAD notice names the merge.
			name: "a parent merge after the report's head is accepted",
			afterFirst: func(t *testing.T, fx *recoverFixture, clk *recoverFakeClock) secondCall {
				head := seedReportAtHead(t, fx)
				fx.Deps.ParentBranch = func() (string, error) { return "parent1", nil }
				merge, _ := fx.Git.merge("")
				return secondCall{head: head + " " + merge}
			},
			check: func(t *testing.T, fx *recoverFixture, a attempt) {
				head, merge, _ := strings.Cut(a.head, " ")
				if a.second.Digest == nil || a.second.Digest.Status != websterengine.DigestStatusDone {
					t.Fatalf("Digest = %+v; want a done digest", a.second.Digest)
				}
				bs := fx.Deps.State.Batches[1]
				if !bs.Terminal {
					t.Error("BatchState.Terminal = false; want true")
				}
				if len(bs.CardSHAs) != 1 || bs.CardSHAs[0] != head {
					t.Errorf("BatchState.CardSHAs = %v; want [%s]", bs.CardSHAs, head)
				}
				if !warningsContain(a.second.Warnings, "only merge commits", merge) {
					t.Errorf("Warnings = %v; want the moved-HEAD notice naming merge %s", a.second.Warnings, merge)
				}
			},
		},
		{
			// RecoveryTimeoutMin is measured from the recorded SpawnedAt across re-entrant calls.
			// Virtual time advanced past the timeout between two calls classifies the second call dead/timeout.
			// Neither call's own wait budget crosses the timeout.
			// The dead classification removes the strand but keeps the run directory, which holds diagnosis material.
			name:   "the recovery timeout is measured across calls and a dead strand is removed with its run dir kept",
			config: func(fx *recoverFixture) { fx.Deps.Config.RecoveryTimeoutMin = 1 },
			afterFirst: func(t *testing.T, fx *recoverFixture, clk *recoverFakeClock) secondCall {
				// Two minutes pass between the two separate CLI invocations, with no report ever landing.
				clk.now = clk.now.Add(2 * time.Minute)
				return secondCall{}
			},
			check: func(t *testing.T, fx *recoverFixture, a attempt) {
				if a.second.Running {
					t.Error("second call Running = true; want false (terminal dead/timeout)")
				}
				if a.second.Digest == nil || a.second.Digest.Status != websterengine.DigestStatusDead {
					t.Fatalf("second call Digest = %+v; want a dead digest", a.second.Digest)
				}
				if a.second.Digest.DeadReason != websterengine.DeadReasonTimeout {
					t.Errorf("second call Digest.DeadReason = %q; want %q", a.second.Digest.DeadReason, websterengine.DeadReasonTimeout)
				}
				if a.second.ElapsedS < 120 {
					t.Errorf("second call ElapsedS = %d; want >= 120 (measured since the original spawn)", a.second.ElapsedS)
				}
				if !slices.Contains(fx.Reed.RemovedGUIDs, a.strandGUID) {
					t.Errorf("RemoveStrand calls = %v; want the dead-classified strand %q removed", fx.Reed.RemovedGUIDs, a.strandGUID)
				}
				if _, statErr := os.Stat(a.runDir); statErr != nil {
					t.Errorf("stat(%s) = %v; want the dead-classified run dir kept", a.runDir, statErr)
				}
			},
		},
		{
			// The default wait budget outlasts webster.recovery_timeout_min.
			// A strand that never reports classifies dead/timeout inside one call,
			// and it never returns a running snapshot.
			name:       "the default wait budget ends a silent strand dead inside one call",
			config:     func(fx *recoverFixture) { fx.Deps.Config.RecoveryTimeoutMin = 1 },
			singleCall: true,
			check: func(t *testing.T, fx *recoverFixture, a attempt) {
				if budget := websterengine.RecoveryWaitBudget(fx.Deps.Config); budget <= time.Duration(fx.Deps.Config.RecoveryTimeoutMin)*time.Minute {
					t.Fatalf("RecoveryWaitBudget() = %v; want more than recovery_timeout_min", budget)
				}
				if a.second.Running || a.second.Digest == nil {
					t.Fatalf("result = %+v; want a terminal digest, never a running snapshot", a.second)
				}
				if a.second.Digest.Status != websterengine.DigestStatusDead || a.second.Digest.DeadReason != websterengine.DeadReasonTimeout {
					t.Errorf("Digest = %+v; want dead/%s", a.second.Digest, websterengine.DeadReasonTimeout)
				}
			},
		},
		{
			name: "a report landing before the timeout ends the call without waiting out the budget",
			afterFirst: func(t *testing.T, fx *recoverFixture, clk *recoverFakeClock) secondCall {
				return secondCall{head: seedReportAtHead(t, fx)}
			},
			useBudget: true,
			check: func(t *testing.T, fx *recoverFixture, a attempt) {
				if a.second.Running || a.second.Digest == nil || a.second.Digest.Status != websterengine.DigestStatusDone {
					t.Fatalf("second call = %+v; want a done digest", a.second)
				}
			},
		},
		{
			// The strand's gate shell finished just before its turn ended, so the Stop lists it completed,
			// and the queued completion notification started the next turn, which writes the report.
			name: "a turn end whose finished shell's notification starts the next turn keeps the strand running",
			afterFirst: func(t *testing.T, fx *recoverFixture, clk *recoverFakeClock) secondCall {
				fx.Deps.Engines = namedEngines(shuttlefake.EngineName, claudeengine.New())
				appendClaudeHook(t, fx, "Stop", clk.now, map[string]any{"background_tasks": []any{
					map[string]any{"id": "bgate0001", "type": "shell", "status": "completed", "command": "lym gate test ./x"},
				}})
				appendClaudeHook(t, fx, "UserPromptSubmit", clk.now, map[string]any{"prompt": "<task-notification>bgate0001 completed</task-notification>"})
				return secondCall{}
			},
			check: checkRecoveryRunning,
		},
		{
			// The bound Master's wait applies: a shell the Stop payload reports running is live work and never expires.
			name: "a turn end waiting on a payload-reported shell keeps the strand running past background_shell_wait_min",
			afterFirst: func(t *testing.T, fx *recoverFixture, clk *recoverFakeClock) secondCall {
				fx.Deps.Engines = namedEngines(shuttlefake.EngineName, claudeengine.New())
				appendClaudeHook(t, fx, "Stop", clk.now, map[string]any{"background_tasks": []any{
					map[string]any{"id": "bgate0001", "type": "shell", "status": "running", "command": "lym gate test ./x"},
				}})
				clk.now = clk.now.Add(20 * time.Minute)
				return secondCall{}
			},
			check: checkRecoveryRunning,
		},
		{
			// A shell only the transcript reports keeps the strand running past shuttle.background_shell_wait_min.
			// As with a payload-reported shell, no shell expires; webster.recovery_timeout_min bounds the strand.
			name: "a turn end waiting on a transcript-reported shell keeps the strand running past background_shell_wait_min",
			afterFirst: func(t *testing.T, fx *recoverFixture, clk *recoverFakeClock) secondCall {
				fx.Deps.Engines = namedEngines(shuttlefake.EngineName, claudeengine.New())
				transcript := filepath.Join(t.TempDir(), "session.jsonl")
				launch := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"lym gate test ./x","run_in_background":true}}]}}` + "\n" +
					`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_1"}]},"toolUseResult":{"backgroundTaskId":"bgate0001"}}` + "\n"
				if err := os.WriteFile(transcript, []byte(launch), 0o644); err != nil {
					t.Fatalf("write transcript: %v", err)
				}
				appendClaudeHook(t, fx, "Stop", clk.now.Add(-11*time.Minute), map[string]any{"transcript_path": transcript})
				return secondCall{}
			},
			check: checkRecoveryRunning,
		},
		{
			name: "a report present beside a turn end with a shell outstanding classifies done",
			afterFirst: func(t *testing.T, fx *recoverFixture, clk *recoverFakeClock) secondCall {
				fx.Deps.Engines = namedEngines(shuttlefake.EngineName, claudeengine.New())
				appendClaudeHook(t, fx, "Stop", clk.now, map[string]any{"background_tasks": []any{
					map[string]any{"id": "bgate0001", "type": "shell", "status": "running", "command": "lym gate test ./x"},
				}})
				return secondCall{head: seedReportAtHead(t, fx)}
			},
			check: func(t *testing.T, fx *recoverFixture, a attempt) {
				if a.second.Running || a.second.Digest == nil || a.second.Digest.Status != websterengine.DigestStatusDone {
					t.Fatalf("second call = %+v; want a done digest from the report", a.second)
				}
			},
		},
		{
			name: "a plain turn end that has stood past the settle is dead asking",
			afterFirst: func(t *testing.T, fx *recoverFixture, clk *recoverFakeClock) secondCall {
				fx.Deps.Engines = namedEngines(shuttlefake.EngineName, claudeengine.New())
				appendClaudeHook(t, fx, "Stop", clk.now.Add(-10*time.Second), map[string]any{"background_tasks": []any{}})
				return secondCall{}
			},
			check: checkRecoveryAsking,
		},
		{
			// A closing message is no request to the parent: the strand stays dead, and the message is kept for the halt note.
			name: "a turn end carrying a message stays dead asking and records the message",
			afterFirst: func(t *testing.T, fx *recoverFixture, clk *recoverFakeClock) secondCall {
				fx.Deps.Engines = namedEngines(shuttlefake.EngineName, claudeengine.New())
				appendClaudeHook(t, fx, "Stop", clk.now.Add(-10*time.Second), map[string]any{
					"background_tasks":       []any{},
					"last_assistant_message": "  All cards are\ncommitted,   I think.\n",
				})
				return secondCall{}
			},
			check: func(t *testing.T, fx *recoverFixture, a attempt) {
				checkRecoveryAsking(t, fx, a)
				const wantMessage = "All cards are committed, I think."
				bs := fx.Deps.State.Batches[1]
				if !bs.Terminal || bs.Digest == nil || bs.Digest.LastMessage != wantMessage {
					t.Errorf("Batches[1] Terminal, Digest = %v, %+v; want true and LastMessage %q", bs.Terminal, bs.Digest, wantMessage)
				}
			},
		},
		{
			name: "a recorded session whose engine key is absent reads its turn end through the default",
			afterFirst: func(t *testing.T, fx *recoverFixture, clk *recoverFakeClock) secondCall {
				fx.Deps.Engines = namedEngines(shuttlefake.EngineName, claudeengine.New())
				fx.Deps.State.Batches[1].RecoveryEngines = nil
				appendClaudeHook(t, fx, "Stop", clk.now.Add(-10*time.Second), map[string]any{"background_tasks": []any{}})
				return secondCall{}
			},
			check: checkRecoveryAsking,
		},
		{
			name: "a live record listing no session, as written before engines were recorded, reads through the default",
			afterFirst: func(t *testing.T, fx *recoverFixture, clk *recoverFakeClock) secondCall {
				fx.Deps.Engines = namedEngines(shuttlefake.EngineName, claudeengine.New())
				fx.Deps.State.Batches[1].RecoverySessions = nil
				fx.Deps.State.Batches[1].RecoveryEngines = nil
				appendClaudeHook(t, fx, "Stop", clk.now.Add(-10*time.Second), map[string]any{"background_tasks": []any{}})
				return secondCall{}
			},
			check: checkRecoveryAsking,
		},
		{
			name: "a recorded session whose engine the set does not hold is refused naming it",
			afterFirst: func(t *testing.T, fx *recoverFixture, clk *recoverFakeClock) secondCall {
				fx.Deps.State.Batches[1].RecoveryEngines = map[string]string{"fake-session": "gone"}
				return secondCall{refusal: []string{`"gone"`, "fake-session", shuttleengine.ErrEngineNotRegistered.Error()}}
			},
		},
		{
			name: "a recorded session whose engine key is absent is refused when the default hides its fork audit",
			afterFirst: func(t *testing.T, fx *recoverFixture, clk *recoverFakeClock) secondCall {
				fx.Deps.Engines = namedEngines(shuttlefake.EngineName, struct{ shuttleengine.Engine }{fx.Engine})
				fx.Deps.State.Batches[1].RecoveryEngines = nil
				return secondCall{refusal: []string{"shuttle.engine", "set shuttle.engine in shuttle.yaml back to an engine with fork audit"}}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fx := newRecoverFixture(t)
			if tc.config != nil {
				tc.config(fx)
			}
			clk := &recoverFakeClock{now: time.Unix(0, 0)}

			var a attempt
			var prepared secondCall
			var wait time.Duration
			if tc.singleCall {
				wait = websterengine.RecoveryWaitBudget(fx.Deps.Config)
			} else {
				first, err := driveRecoverBatch(fx.Deps, 1, 2*time.Second, clk)
				if err != nil {
					t.Fatalf("RecoverBatch() first call error = %v; want nil", err)
				}
				if !first.Spawned || !first.Running {
					t.Fatalf("first call = %+v; want Spawned=true Running=true", first)
				}
				a.runDir = fx.Deps.State.Batches[1].ShuttleRunDir
				a.strandGUID = fx.Deps.State.Batches[1].StrandGUID
				prepared = tc.afterFirst(t, fx, clk)
				a.head = prepared.head
				wait = 2 * time.Second
				if tc.useBudget {
					wait = websterengine.RecoveryWaitBudget(fx.Deps.Config)
				}
			}
			a.clockBefore = clk.now

			second, err := driveRecoverBatch(fx.Deps, 1, wait, clk)
			if prepared.refusal != nil {
				if err == nil {
					t.Fatal("RecoverBatch() second call = nil error; want a refusal")
				}
				for _, want := range prepared.refusal {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error %q missing %q", err.Error(), want)
					}
				}
				// Nothing was persisted terminal.
				// The batch record stays non-terminal for a corrected report or an operator to resolve.
				if bs := fx.Deps.State.Batches[1]; bs.Terminal {
					t.Errorf("BatchState.Terminal = true; want false after a refusal")
				}
				if tc.check != nil {
					tc.check(t, fx, a)
				}
				return
			}
			if err != nil {
				t.Fatalf("RecoverBatch() second call error = %v; want nil", err)
			}
			a.second = second
			if tc.useBudget && clk.now.Sub(a.clockBefore) >= time.Minute {
				t.Errorf("call advanced the clock by %v; want it to return at the report, not wait out the budget", clk.now.Sub(a.clockBefore))
			}
			tc.check(t, fx, a)
		})
	}
}

// TestRecoverBatch_TerminalRunsTheSamePostBatchChecksAsRecordBatch guards a recovery that reports done.
// It must run the post-batch checks that record-batch runs:
// done-checks, handle binding, scope guard, drift detection, and plan-staleness re-baseline.
// Master moves on from a terminal recovery digest,
// so a batch recorded terminal without these checks leaves the plan's handles unbound for the rest of the plan's life.
//
// Here the recovery reports done over a Create card whose target never appeared in the tree.
// The mechanical pass refuses it, and records the batch terminal failed with its report archived.
// As record-batch does, the next recover-batch then spawns a fresh strand.
// The way forward is the card amendment alone, since a recovery has already failed the same target.
func TestRecoverBatch_TerminalRunsTheSamePostBatchChecksAsRecordBatch(t *testing.T) {
	tiergate.Require(t, 0)
	logs := captureLogs(t)
	logger.SetVerbosity(1)
	t.Cleanup(func() { logger.SetVerbosity(0) })

	fx := newRecoverFixture(t)
	clk := &recoverFakeClock{now: time.Unix(0, 0)}

	// The batch's card declares a Create target that the recovery never lands, and a plan: handle it never binds.
	card := planparser.Card{
		Number: 1, Slug: "json-flag", Title: "json-flag", Intent: "add the --json flag",
		Targets:      []string{"internal/never/there.go#"},
		TargetGroups: []planparser.TargetGroup{{Type: planparser.CardTypeCreate, Refs: []string{"internal/never/there.go#"}}},
		Declarations: []planparser.CardDeclaration{{Handle: "plan:internal/never#There", Decl: "func There()"}},
	}
	fx.Deps.Plan.Cards = []planparser.Card{card}
	fx.Deps.Batches[0].Cards = []planparser.Card{card}

	first, err := driveRecoverBatch(fx.Deps, 1, 2*time.Second, clk)
	if err != nil {
		t.Fatalf("RecoverBatch() first call error = %v; want nil", err)
	}
	if !first.Spawned || !first.Running {
		t.Fatalf("first call = %+v; want Spawned=true Running=true", first)
	}

	realHead := fx.Git.head
	writeRecoverReport(t, fx.ReportsDir, "status: OK\nhead_sha: "+realHead+"\n")

	_, err = driveRecoverBatch(fx.Deps, 1, 2*time.Second, clk)
	if !errors.Is(err, websterengine.ErrBatchFailed) {
		t.Fatalf("RecoverBatch() second call error = %v; want errors.Is(err, ErrBatchFailed) — a recovery reporting done over an unlanded Create target must be failed", err)
	}
	bs := fx.Deps.State.Batches[1]
	if !bs.Terminal || bs.Status != websterengine.DigestStatusFailed {
		t.Errorf("BatchState = terminal %v status %q; want terminal failed", bs.Terminal, bs.Status)
	}
	if bs.Digest == nil || len(bs.Digest.Reasons) == 0 {
		t.Errorf("failed digest = %+v; want reasons naming the done-check finding", bs.Digest)
	}
	if !strings.Contains(err.Error(), "way forward: amend the card's Create target") || !strings.Contains(err.Error(), "--drops-create <target>") || !strings.Contains(err.Error(), "to build the target as the card names it") {
		t.Errorf("RecoverBatch() second call error = %q; want the card amendment, the dropping decision and recover-batch as its way forward", err)
	}
	if _, statErr := os.Stat(filepath.Join(fx.ReportsDir, websterengine.ReportFileName(1, "json-flag"))); !os.IsNotExist(statErr) {
		t.Errorf("stat(live report) = %v; want the report archived away", statErr)
	}
	if fx.Deps.State.CurrentBatch != 0 {
		t.Errorf("State.CurrentBatch = %d; want 0", fx.Deps.State.CurrentBatch)
	}
	if want := "batch=1 card=1 handle=plan:internal/never#There outcome=failed reason=card-not-done"; !strings.Contains(logs.String(), want) {
		t.Errorf("logs = %q; want the recovery's bind line %q", logs.String(), want)
	}

	// The next recover-batch spawns a fresh strand rather than re-attaching to the finished one.
	again, err := driveRecoverBatch(fx.Deps, 1, 1*time.Second, clk)
	if err != nil {
		t.Fatalf("RecoverBatch() third call error = %v; want nil", err)
	}
	if !again.Spawned {
		t.Errorf("third call = %+v; want Spawned=true after a failed recovery", again)
	}

	// The fresh strand lands, and the card declares no unlanded work.
	// The fork's commit and the recovery's commit both carry trailers.
	landed := planparser.Card{Number: 1, Slug: "json-flag", Title: "json-flag", Intent: "add the --json flag"}
	fx.Deps.Plan.Cards = []planparser.Card{landed}
	fx.Deps.Batches[0].Cards = []planparser.Card{landed}
	fx.Git.commitWith("fork work", "fork departure")
	fx.Git.commitWith("recovery work", "recovery departure")
	writeRecoverReport(t, fx.ReportsDir, "status: OK\nhead_sha: "+fx.Git.head+"\n")
	recovered, err := driveRecoverBatch(fx.Deps, 1, 2*time.Second, clk)
	if err != nil {
		t.Fatalf("RecoverBatch() fourth call error = %v; want nil", err)
	}
	wantDepartures := []string{"fork work: fork departure", "recovery work: recovery departure"}
	if recovered.Digest == nil || !slices.Equal(recovered.Digest.Departures, wantDepartures) {
		t.Errorf("recovered Digest = %+v; want Departures %v from the whole bracket", recovered.Digest, wantDepartures)
	}

	// A recovery that lands a C# re-sign carries it into the plan exactly as record-batch does.
	t.Run("a recovered C# re-sign rewrites the pending card to the minted id", func(t *testing.T) {
		fx := newRecoverFixture(t)
		clk := &recoverFakeClock{now: time.Unix(0, 0)}
		writeWorktreeFile(t, fx.Worktree, "csharp/Renderer.cs", csharpRendererSource("long"))

		planDir, plan := csharpResignPlanDir(t)
		fx.Deps.Geom.PlanDir = planDir
		fx.Deps.Plan = plan
		fx.Deps.Batches = []batcher.Batch{{Cards: plan.Cards[:1]}, {Cards: plan.Cards[1:]}}
		if err := websterengine.RestampPlanBaseline(fx.Deps.State, planDir, fx.Deps.Geom.WebsterDir); err != nil {
			t.Fatalf("RestampPlanBaseline() error = %v", err)
		}

		if first, err := driveRecoverBatch(fx.Deps, 1, 2*time.Second, clk); err != nil || !first.Spawned || !first.Running {
			t.Fatalf("RecoverBatch() first call = %+v, %v; want a running spawned recovery", first, err)
		}
		writeRecoverReport(t, fx.ReportsDir, "status: OK\nhead_sha: "+fx.Git.head+"\n")
		recovered, err := driveRecoverBatch(fx.Deps, 1, 2*time.Second, clk)
		if err != nil {
			t.Fatalf("RecoverBatch() second call error = %v; want nil", err)
		}
		if recovered.Digest == nil || recovered.Digest.Status != websterengine.DigestStatusDone {
			t.Fatalf("recovered Digest = %+v; want a terminal done digest", recovered.Digest)
		}

		pending, readErr := os.ReadFile(filepath.Join(planDir, "02-pending.md"))
		if readErr != nil {
			t.Fatalf("read 02-pending.md: %v", readErr)
		}
		if !strings.Contains(string(pending), "Glyphchain.Sharp#Renderer.Draw(long)") || strings.Contains(string(pending), "Renderer.Draw(int)") {
			t.Errorf("02-pending.md = %q; want it to name the minted id and not the old glyph", pending)
		}
		if want, err := websterengine.Fingerprint(planDir); err != nil || fx.Deps.State.PlanFingerprint != want {
			t.Errorf("State.PlanFingerprint = %q; want the plan directory's own %q (err %v)", fx.Deps.State.PlanFingerprint, want, err)
		}
	})

	// A recovery's reported rename is repaired exactly as a fork's is.
	// This holds even where the delta reports only the old glyph deleted.
	// An unreported one records the batch with the later-card warning.
	// A recovery strand has ended, so nothing is handed back.
	for _, tt := range []struct {
		name        string
		renames     string
		wantPending string
	}{
		{"a recovered reported rename rewrites the pending card", "renames:\n  - old: internal/foo#WillMove\n    new: internal/foo#Moved\n    reason: WillMove collides with an existing symbol\n", "internal/foo#Moved"},
		{"a recovered unreported removal records the batch and warns about the later card", "", "internal/foo#WillMove"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			recoverRemovedLaterTarget(t, tt.renames, tt.wantPending)
		})
	}
}

// recoverRemovedLaterTarget drives one recovery whose delta deletes a glyph a pending card uses.
// The renames argument is the report's renames block.
// It checks the batch is recorded done with the pending card naming wantPending.
// A warning is expected while the pending card still names the removed glyph.
func recoverRemovedLaterTarget(t *testing.T, renames, wantPending string) {
	t.Helper()
	fx := newRecoverFixture(t)
	clk := &recoverFakeClock{now: time.Unix(0, 0)}
	writeWorktreeFile(t, fx.Worktree, "internal/foo/impl.go", "package foo\n\nfunc Moved() int { return 1 }\n")
	fx.Index.delta = quarry.GitDeltaAnswer{DeltaAnswer: quarry.DeltaAnswer{Deleted: []quarry.Symbol{{ID: "internal/foo#WillMove"}}}}

	planDir := t.TempDir()
	base := []plankit.Group{{Label: "Prosa", Targets: []string{"//base.txt"}}}
	plankit.Write(t, planDir, plankit.Plan{
		Approved: true,
		Language: "go",
		Framing:  "A two-card fixture whose second card names a glyph the first card's batch renamed.",
		Cards: []plankit.Card{
			{Number: 1, Slug: "json-flag", Summary: "the recovered card", Groups: base, Intent: "The recovered card."},
			{Number: 2, Slug: "pending", Summary: "the not-yet-built card", Groups: base, Uses: []string{"internal/foo#WillMove"}, Intent: "The pending card."},
		},
	})
	plan, err := planparser.ParsePlan(planDir)
	if err != nil {
		t.Fatalf("ParsePlan(%q) returned error: %v", planDir, err)
	}
	fx.Deps.Geom.PlanDir = planDir
	fx.Deps.Plan = plan
	fx.Deps.Batches = []batcher.Batch{{Cards: plan.Cards[:1]}, {Cards: plan.Cards[1:]}}
	if err := websterengine.RestampPlanBaseline(fx.Deps.State, planDir, fx.Deps.Geom.WebsterDir); err != nil {
		t.Fatalf("RestampPlanBaseline() error = %v", err)
	}

	if first, err := driveRecoverBatch(fx.Deps, 1, 2*time.Second, clk); err != nil || !first.Spawned || !first.Running {
		t.Fatalf("RecoverBatch() first call = %+v, %v; want a running spawned recovery", first, err)
	}
	writeRecoverReport(t, fx.ReportsDir, "status: OK\nhead_sha: "+fx.Git.head+"\n"+renames)
	recovered, err := driveRecoverBatch(fx.Deps, 1, 2*time.Second, clk)
	if err != nil {
		t.Fatalf("RecoverBatch() second call error = %v; want nil", err)
	}
	if recovered.Digest == nil || recovered.Digest.Status != websterengine.DigestStatusDone {
		t.Fatalf("recovered Digest = %+v; want a terminal done digest", recovered.Digest)
	}

	pending, readErr := os.ReadFile(filepath.Join(planDir, "02-pending.md"))
	if readErr != nil {
		t.Fatalf("read 02-pending.md: %v", readErr)
	}
	removedKept := wantPending == "internal/foo#WillMove"
	if !strings.Contains(string(pending), wantPending) || (!removedKept && strings.Contains(string(pending), "internal/foo#WillMove")) {
		t.Errorf("02-pending.md = %q; want it naming %s alone", pending, wantPending)
	}
	warned := slices.ContainsFunc(recovered.Warnings, func(w string) bool { return strings.Contains(w, "later card:") })
	if warned != removedKept {
		t.Errorf("recovered Warnings = %v; want a later card: warning %v", recovered.Warnings, removedKept)
	}
}

// TestRecoverBatch_DigestKeepsEarlierAttemptsRenames walks a stuck fork's batch through four recoveries:
// stuck, failed on a card amended while it ran, waiting on the parent, and the done resume.
// The post-batch pass applied the stuck and failed attempts' renames to the later cards,
// so the done recovery's persisted digest lists them beside its own.
// A failed digest lists its own attempt's renames, and a waiting digest's renames are never carried on.
// An old glyph a recovery renames again is listed once, as the recovery renames it.
func TestRecoverBatch_DigestKeepsEarlierAttemptsRenames(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	fx := newRecoverFixture(t)
	clk := &recoverFakeClock{now: time.Unix(0, 0)}

	forkRename := websterengine.ReportRename{Old: "internal/foo#Parse", New: "internal/foo#ParseFlags", Reason: "Parse collides with an existing function"}
	stuckRename := websterengine.ReportRename{Old: "internal/foo#Render", New: "internal/foo#RenderJSON", Reason: "Render is taken"}
	amendedRename := websterengine.ReportRename{Old: "internal/foo#Emit", New: "internal/foo#EmitJSON", Reason: "Emit is taken"}
	waitingRename := websterengine.ReportRename{Old: "internal/foo#Load", New: "internal/foo#LoadFile", Reason: "Load is taken"}
	doneRename := websterengine.ReportRename{Old: "internal/foo#Parse", New: "internal/foo#ParseArgs", Reason: "ParseFlags is taken too"}
	// The answer is read only by the spawn that resumes the waiting recovery.
	fx.Deps.Answer = "keep it"
	fx.Deps.State.Batches[1] = &websterengine.BatchState{
		Slug: "json-flag", Kind: "fork", Terminal: true, Status: websterengine.DigestStatusStuck, StartSHA: fx.Git.head,
		Digest: &websterengine.Digest{
			Batch: "01-json-flag", Status: websterengine.DigestStatusStuck, HeadSHA: fx.Git.head,
			Renames: []websterengine.ReportRename{forkRename},
		},
	}

	steps := []struct {
		name   string
		report string
		// amend accepts a card amendment while the recovery runs, which fails it.
		amend       bool
		wantStatus  string
		wantRenames []websterengine.ReportRename
	}{
		{
			name:        "stuck recovery",
			report:      "status: FAILED\nrenames:\n  - old: internal/foo#Render\n    new: internal/foo#RenderJSON\n    reason: Render is taken\n",
			wantStatus:  websterengine.DigestStatusStuck,
			wantRenames: []websterengine.ReportRename{forkRename, stuckRename},
		},
		{
			name:        "recovery failed on an amended card",
			report:      "status: OK\nrenames:\n  - old: internal/foo#Emit\n    new: internal/foo#EmitJSON\n    reason: Emit is taken\n",
			amend:       true,
			wantStatus:  websterengine.DigestStatusFailed,
			wantRenames: []websterengine.ReportRename{amendedRename},
		},
		{
			name:        "waiting recovery",
			report:      "status: NEEDS_PARENT\nneed: keep the old flag?\nrenames:\n  - old: internal/foo#Load\n    new: internal/foo#LoadFile\n    reason: Load is taken\n",
			wantStatus:  websterengine.DigestStatusWaiting,
			wantRenames: []websterengine.ReportRename{waitingRename},
		},
		{
			name:        "done recovery",
			report:      "status: OK\nrenames:\n  - old: internal/foo#Parse\n    new: internal/foo#ParseArgs\n    reason: ParseFlags is taken too\n",
			wantStatus:  websterengine.DigestStatusDone,
			wantRenames: []websterengine.ReportRename{stuckRename, amendedRename, doneRename},
		},
	}
	for _, step := range steps {
		if res, err := driveRecoverBatch(fx.Deps, 1, time.Second, clk); err != nil || !res.Spawned || !res.Running {
			t.Fatalf("%s: spawn = %+v, %v; want a running spawned recovery", step.name, res, err)
		}
		if step.amend {
			fx.Deps.State.Batches[1].AmendedCards = []websterengine.AmendedCard{{Card: "01-json-flag"}}
		}
		writeRecoverReport(t, fx.ReportsDir, "head_sha: "+fx.Git.head+"\n"+step.report)
		if _, err := driveRecoverBatch(fx.Deps, 1, time.Second, clk); errors.Is(err, websterengine.ErrBatchFailed) != step.amend || (!step.amend && err != nil) {
			t.Fatalf("%s: RecoverBatch() error = %v; want a batch failure %v and no other error", step.name, err, step.amend)
		}
		bs := fx.Deps.State.Batches[1]
		if bs.Status != step.wantStatus || bs.Digest == nil {
			t.Fatalf("%s: record = status %q, digest %+v; want status %q with a digest", step.name, bs.Status, bs.Digest, step.wantStatus)
		}
		if !slices.Equal(bs.Digest.Renames, step.wantRenames) {
			t.Errorf("%s: persisted Digest.Renames = %+v; want %+v", step.name, bs.Digest.Renames, step.wantRenames)
		}
	}
}

// TestRecoverBatch_DigestKeepsEarlierAttemptsSignatureChanges walks one batch through three recoveries.
// They end failed, waiting and done.
// The failed digest lists its own attempt's changes.
// The done digest lists every attempt's, one per target, with the later attempt's signatures winning.
func TestRecoverBatch_DigestKeepsEarlierAttemptsSignatureChanges(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	fx := newRecoverFixture(t)
	clk := &recoverFakeClock{now: time.Unix(0, 0)}
	fx.Deps.Answer = "keep it"
	fx.Deps.State.Batches[1] = failedRecord("an earlier reason")

	change := func(target, built string) websterengine.ReportSignatureChange {
		return websterengine.ReportSignatureChange{Target: "internal/foo#" + target, Built: built}
	}
	block := func(target, built string) string {
		return "  - target: internal/foo#" + target + "\n    built: " + built + "\n"
	}
	attempt := func(report string, amend bool) *websterengine.Digest {
		t.Helper()
		if res, err := driveRecoverBatch(fx.Deps, 1, time.Second, clk); err != nil || !res.Spawned || !res.Running {
			t.Fatalf("spawn = %+v, %v; want a running spawned recovery", res, err)
		}
		if amend {
			fx.Deps.State.Batches[1].AmendedCards = []websterengine.AmendedCard{{Card: "01-json-flag"}}
		}
		writeRecoverReport(t, fx.ReportsDir, "head_sha: "+fx.Git.head+"\n"+report)
		if _, err := driveRecoverBatch(fx.Deps, 1, time.Second, clk); errors.Is(err, websterengine.ErrBatchFailed) != amend || (!amend && err != nil) {
			t.Fatalf("RecoverBatch() error = %v; want a batch failure %v and no other error", err, amend)
		}
		return fx.Deps.State.Batches[1].Digest
	}

	failed := attempt("status: OK\nsignature_changes:\n"+block("A", "one")+block("B", "one"), true)
	if want := []websterengine.ReportSignatureChange{change("A", "one"), change("B", "one")}; !slices.Equal(failed.SignatureChanges, want) {
		t.Fatalf("failed digest's SignatureChanges = %+v; want %+v", failed.SignatureChanges, want)
	}
	attempt("status: NEEDS_PARENT\nneed: keep the old flag?\nsignature_changes:\n"+block("C", "two"), false)
	done := attempt("status: OK\nsignature_changes:\n"+block("B", "three"), false)
	if want := []websterengine.ReportSignatureChange{change("A", "one"), change("C", "two"), change("B", "three")}; !slices.Equal(done.SignatureChanges, want) {
		t.Errorf("done digest's SignatureChanges = %+v; want %+v", done.SignatureChanges, want)
	}
}

// TestRecoverBatch_KeepsEarlierAttemptsBatchGates fails an OK report over a red batch gate, then passes a recovery.
// The failed digest keeps the red gate, the fresh record carries it, and the run summary still names its failures.
func TestRecoverBatch_KeepsEarlierAttemptsBatchGates(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	fx := newRecoverFixture(t)
	clk := &recoverFakeClock{now: time.Unix(0, 0)}
	fx.Deps.State.Batches[1] = failedRecord("an earlier reason")
	red := websterengine.ReportBatchGate{Result: websterengine.BatchGateResultFailed, Unrelated: []string{"pkg TestX: a timeout"}}

	spawn := func(report string) {
		t.Helper()
		if res, err := driveRecoverBatch(fx.Deps, 1, time.Second, clk); err != nil || !res.Spawned || !res.Running {
			t.Fatalf("spawn = %+v, %v; want a running spawned recovery", res, err)
		}
		writeRecoverReport(t, fx.ReportsDir, "head_sha: "+fx.Git.head+"\n"+report)
	}

	spawn("status: OK\nbatch_gate:\n  result: failed\n  unrelated:\n    - \"pkg TestX: a timeout\"\n")
	// An amendment accepted while the recovery runs fails its OK report.
	fx.Deps.State.Batches[1].AmendedCards = []websterengine.AmendedCard{{Card: "01-json-flag"}}
	if _, err := driveRecoverBatch(fx.Deps, 1, time.Second, clk); !errors.Is(err, websterengine.ErrBatchFailed) {
		t.Fatalf("RecoverBatch() error = %v; want ErrBatchFailed", err)
	}
	if got := fx.Deps.State.Batches[1].Digest.BatchGate; got == nil || !reflect.DeepEqual(*got, red) {
		t.Fatalf("failed digest's BatchGate = %+v; want %+v", got, red)
	}

	spawn("status: OK\nbatch_gate:\n  result: passed\n")
	if _, err := driveRecoverBatch(fx.Deps, 1, time.Second, clk); err != nil {
		t.Fatalf("passing recovery: error = %v; want nil", err)
	}
	if got, want := fx.Deps.State.Batches[1].EarlierBatchGates, []websterengine.ReportBatchGate{red}; !reflect.DeepEqual(got, want) {
		t.Errorf("EarlierBatchGates = %+v; want %+v", got, want)
	}

	dir := t.TempDir()
	writeSummaryFile(t, summaryparser.Path(dir), "# S\n")
	if err := websterengine.AppendBatchGateFailures(dir, fx.Deps.Batches, fx.Deps.State); err != nil {
		t.Fatalf("AppendBatchGateFailures() error = %v", err)
	}
	if got, want := readSummaryFile(t, dir), "# S\n"+batchGateSectionHead+"- `01-json-flag`: pkg TestX: a timeout\n"; got != want {
		t.Errorf("summary = %q; want %q", got, want)
	}
}

// TestRecoverBatch_AmendedCards walks one batch's amendment through its recoveries.
// A spawn renders the amended card into the prompt and carries the entry as rendered.
// The rendering recovery's own stuck record is therefore not forced failed.
// A re-edit during a recovery forces that recovery's done report failed with card_amended.
// A stuck recovery keeps the entry for the next spawn, and a done recovery clears it.
func TestRecoverBatch_AmendedCards(t *testing.T) {
	tiergate.Require(t, 0)
	fx := newRecoverFixture(t)
	clk := &recoverFakeClock{now: time.Unix(0, 0)}
	const amendedLine = "card 01-json-flag was amended after the previous attempt began"

	spawnRendering := func(step string) {
		t.Helper()
		prompts := fx.Engine.PrepareCalls
		res, err := driveRecoverBatch(fx.Deps, 1, time.Second, clk)
		if err != nil || !res.Spawned || !res.Running {
			t.Fatalf("%s: spawn = %+v, %v; want a running spawned recovery", step, res, err)
		}
		if fx.Engine.PrepareCalls != prompts+1 || !strings.Contains(fx.Engine.LastPrompt, amendedLine) {
			t.Fatalf("%s: prompt does not carry the amended card instruction %q", step, amendedLine)
		}
		if got := fx.Deps.State.Batches[1].AmendedCards; len(got) != 1 || got[0].Card != "01-json-flag" || !got[0].Rendered {
			t.Fatalf("%s: AmendedCards = %+v; want the entry carried as rendered", step, got)
		}
	}

	// A fork attempt failed on a different reason while its card was amended, so the failure carries both.
	prior := failedRecord("an earlier reason")
	prior.AmendedCards = []websterengine.AmendedCard{{Card: "01-json-flag"}}
	fx.Deps.State.Batches[1] = prior

	spawnRendering("first spawn")
	head := fx.Git.head

	// An amendment accepted while that recovery runs forces its done report failed, whatever the report says.
	fx.Deps.State.Batches[1].AmendedCards[0].Rendered = false
	writeRecoverReport(t, fx.ReportsDir, "status: OK\nhead_sha: "+head+"\n")
	_, err := driveRecoverBatch(fx.Deps, 1, time.Second, clk)
	var failed *websterengine.BatchFailedError
	if !errors.As(err, &failed) || !failed.CardAmended {
		t.Fatalf("done report over a re-edited card: err = %v; want a BatchFailedError with CardAmended", err)
	}
	if bs := fx.Deps.State.Batches[1]; !bs.Terminal || bs.Status != websterengine.DigestStatusFailed || len(bs.AmendedCards) != 1 || bs.AmendedCards[0].Rendered {
		t.Fatalf("record after the forced failure = %+v; want terminal failed with the entry still unrendered", bs)
	}

	// The next spawn renders it again, and the recovery ending stuck keeps the entry.
	spawnRendering("second spawn")
	writeRecoverReport(t, fx.ReportsDir, "status: FAILED\nhead_sha: "+head+"\n")
	if _, err := driveRecoverBatch(fx.Deps, 1, time.Second, clk); err != nil {
		t.Fatalf("stuck recovery over a rendered amendment: err = %v; want it recorded, not forced failed", err)
	}
	if bs := fx.Deps.State.Batches[1]; bs.Status != websterengine.DigestStatusStuck || len(bs.AmendedCards) != 1 {
		t.Fatalf("record after the stuck recovery = status %q, AmendedCards %+v; want stuck with the entry kept", bs.Status, bs.AmendedCards)
	}

	// A stuck prior is no failed digest, yet its kept entry is rendered into the next spawn,
	// and a done recovery clears it.
	spawnRendering("third spawn")
	writeRecoverReport(t, fx.ReportsDir, "status: OK\nhead_sha: "+head+"\n")
	if _, err := driveRecoverBatch(fx.Deps, 1, time.Second, clk); err != nil {
		t.Fatalf("done recovery over a rendered amendment: err = %v; want it recorded done", err)
	}
	if bs := fx.Deps.State.Batches[1]; bs.Status != websterengine.DigestStatusDone || len(bs.AmendedCards) != 0 {
		t.Fatalf("record after the done recovery = status %q, AmendedCards %+v; want done with the entries cleared", bs.Status, bs.AmendedCards)
	}
}

// TestRecoverBatch_WaitingResume walks a waiting recovery through two resumes.
// A resume with no answer is refused before any strand starts, so a repeated wait never loops unanswered.
// A resume whose strand fails to start says the re-run needs the answer again.
// A resumed strand's prompt holds every need the batch waited on beside the parent's answer, and spends no recovery.
func TestRecoverBatch_WaitingResume(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fx := newRecoverFixture(t)
	clk := &recoverFakeClock{now: time.Unix(0, 0)}
	fx.Deps.State.Batches[1] = &websterengine.BatchState{
		Slug: "json-flag", Kind: "recovery", Status: websterengine.DigestStatusWaiting, Recoveries: 1,
		Digest: &websterengine.Digest{Batch: "01-json-flag", Status: websterengine.DigestStatusWaiting, Need: "keep the old flag?"},
	}

	resume := func(answer string) (*recoverDriveResult, error) {
		deps := fx.Deps
		deps.Answer = answer
		return driveRecoverBatch(deps, 1, time.Second, clk)
	}
	requireRefused := func(need string) {
		t.Helper()
		prompts := fx.Engine.PrepareCalls
		_, err := resume(" \n")
		if err == nil || !strings.Contains(err.Error(), need) || !strings.Contains(err.Error(), "lym webster recover-batch 1 --answer") {
			t.Fatalf("resume with no answer: err = %v; want a refusal naming %q and --answer", err, need)
		}
		if fx.Engine.PrepareCalls != prompts {
			t.Fatalf("resume with no answer started a strand; want none")
		}
	}
	requireResumed := func(answer string, wantEntries ...string) {
		t.Helper()
		res, err := resume(answer)
		if err != nil || !res.Spawned || !res.Running {
			t.Fatalf("resume(%q) = %+v, %v; want a running spawned recovery", answer, res, err)
		}
		for _, want := range wantEntries {
			if !strings.Contains(fx.Engine.LastPrompt, want) {
				t.Errorf("resumed prompt lacks %q", want)
			}
		}
		if got := fx.Deps.State.Batches[1].Recoveries; got != 1 {
			t.Errorf("Recoveries = %d; want 1, since a resume is not counted", got)
		}
	}

	const first = "- need: keep the old flag?\n  answer: keep it\n  for one release"
	const second = "- need: which default?\n  answer: false"
	requireRefused("keep the old flag?")
	failing := fx.Deps
	failing.Answer, failing.Starter = "keep it", erroringStarter{}
	if _, err := driveRecoverBatch(failing, 1, time.Second, clk); !errors.Is(err, shuttleengine.ErrNotStarted) || !strings.Contains(err.Error(), "pass the same --answer") {
		t.Fatalf("resume with a failing start: err = %v; want the start error naming the same --answer", err)
	}
	requireResumed("keep it\nfor one release\n", first)

	writeRecoverReport(t, fx.ReportsDir, "status: NEEDS_PARENT\nhead_sha: "+fx.Git.head+"\nneed: which default?\n")
	if res, err := resume(""); err != nil || res.Digest == nil || res.Digest.Status != websterengine.DigestStatusWaiting {
		t.Fatalf("attach to the asking recovery = %+v, %v; want a waiting digest", res, err)
	}
	requireRefused("which default?")
	requireResumed("false", first, second)
}

// failedRecord builds the record a batch leaves behind when it failed on its merits:
// terminal, status failed, reasons ending with the suspect paths.
func failedRecord(reasons ...string) *websterengine.BatchState {
	return &websterengine.BatchState{
		Slug: "json-flag", Kind: "fork", Terminal: true, Status: websterengine.DigestStatusFailed,
		Digest: &websterengine.Digest{Batch: "01-json-flag", Status: websterengine.DigestStatusFailed, Reasons: reasons},
	}
}

// erroringStarter is a websterengine.Starter double whose Start always fails wrapping shuttleengine.ErrNotStarted.
// The fake engine behind the fixture's real runner reports ready at startup by default.
// Only this double therefore reaches the not-ready start error.
type erroringStarter struct{}

func (erroringStarter) Start(spec shuttleengine.Spec) (*shuttleengine.Run, error) {
	return nil, fmt.Errorf("webster test: recovery strand never became ready: %w", shuttleengine.ErrNotStarted)
}

var _ websterengine.Starter = erroringStarter{}

// recoverSpawnCase is one TestRecoverSpawnOrAttach row.
type recoverSpawnCase struct {
	name  string
	batch int
	// setup seeds the state the decision is made over; nil leaves the batch unrecorded.
	setup func(fx *recoverFixture)
	check func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error)
}

// TestRecoverSpawnOrAttach asserts RecoverSpawnOrAttach's spawn-or-attach decision for the state a batch is in:
// No record, a terminal prior or a failed batch spawns fresh.
// The prompt then carries the recorded card set, the original bracket's start commit, and the failure digest;
// it also carries the execution predecessor's digest.
// A late or malformed report is archived.
// A recorded non-terminal recovery attaches.
// Findings recovery cannot check are refused toward the reset-to-start route.
// A failed or not-ready start surfaces without recording a strand.
//
//testtiming:keep pins the spawn-or-attach decision for every batch state, the prompt's card set, start commit and digests, the archived late report and the refusals; each covering test reaches one state
func TestRecoverSpawnOrAttach(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	reorderedBatches := func(fx *recoverFixture) {
		// Batch 2 (list-tests) runs before batch 1 (json-flag) in execution order.
		// Batch 1's declared number is lower, so the order does not follow the numbers.
		fx.Deps.Batches = []batcher.Batch{
			{Cards: []planparser.Card{{Number: 2, Slug: "list-tests", Title: "list-tests", Intent: "list the tests"}}},
			{Cards: []planparser.Card{{Number: 1, Slug: "json-flag", Title: "json-flag", Intent: "add the --json flag"}}},
		}
	}
	requireSpawned := func(t *testing.T, spawned bool, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("RecoverSpawnOrAttach() error = %v; want nil", err)
		}
		if !spawned {
			t.Fatal("RecoverSpawnOrAttach() spawned = false; want a fresh recovery strand")
		}
	}
	failedBatchPrompt := func(reasons ...string) (func(fx *recoverFixture), func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error)) {
		setup := func(fx *recoverFixture) { fx.Deps.State.Batches[1] = failedRecord(reasons...) }
		check := func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
			requireSpawned(t, spawned, err)
			for _, reason := range reasons {
				if !strings.Contains(fx.Engine.LastPrompt, reason) {
					t.Errorf("recovery prompt lacks reason %q", reason)
				}
			}
		}
		return setup, check
	}
	forkContractSetup, forkContractCheck := failedBatchPrompt("fork wrote the report contract file", "suspect path: _lym/webster/state.json")
	fabricSetup, fabricCheck := failedBatchPrompt("fabric-reference in parent transcript", "card verify failed: go test ./x", "suspect path: internal/x/x.go")
	doneCheckSetup, doneCheckCheck := failedBatchPrompt("Create target internal/never/there.go# does not resolve")
	uncheckableRefusal := func(uncheckable ...string) (func(fx *recoverFixture) *websterengine.BatchState, func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error)) {
		setup := func(fx *recoverFixture) *websterengine.BatchState {
			rec := failedRecord("correctness finding")
			rec.Uncheckable = uncheckable
			fx.Deps.State.Batches[1] = rec
			fx.Seeded = rec
			return rec
		}
		check := func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
			if !errors.Is(err, websterengine.ErrRecoveryNeedsFresh) {
				t.Fatalf("RecoverSpawnOrAttach() error = %v; want ErrRecoveryNeedsFresh", err)
			}
			if spawned {
				t.Error("spawned = true; want no strand")
			}
			for _, want := range append([]string{"1) lym webster reset --to start; 2) lym webster run", "batch 01"}, uncheckable...) {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q lacks %q", err, want)
				}
			}
			rec := fx.Seeded
			if fx.Deps.State.Batches[1] != rec || !rec.Terminal || rec.Status != websterengine.DigestStatusFailed || rec.StrandGUID != "" {
				t.Errorf("record changed: %+v", rec)
			}
			if got := fx.Engine.LastPrompt; got != "" {
				t.Errorf("a recovery prompt was rendered: %q", got)
			}
		}
		return setup, check
	}
	fabricRefusalSetup, fabricRefusalBase := uncheckableRefusal("fabric-reference: Bash command references the fabric")
	pauseRefusalSetup, pauseRefusalBase := uncheckableRefusal(".lym/webster/pause")
	notReadOnlySetup, notReadOnlyCheck := uncheckableRefusal(readOnlyEntry("lym fabric add x"))
	nilClassifierSetup, nilClassifierCheck := uncheckableRefusal(readOnlyEntry("cat a"))
	mixedSetup, mixedCheck := uncheckableRefusal(readOnlyEntry("cat a"), ".lym/webster/pause")
	withPathSetup, withPathCheck := uncheckableRefusal("internal/fabric/x.go")
	// A command longer than NAME_MAX would fail link resolution if its entry were ever resolved as a path.
	longEntry := readOnlyEntry("lym fabric add " + strings.Repeat("x", 300))
	longAloneSetup, longAloneBase := uncheckableRefusal(longEntry)
	// The fixture sets no scratch directory, so the row gives it one and names a path under it.
	var longBesidePathBase func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error)
	var scratchPath string
	longBesidePathSetup := func(fx *recoverFixture) {
		fx.Deps.Geom.ScratchDir = filepath.Join(fx.Worktree, "scratch")
		scratchPath = filepath.Join(fx.Deps.Geom.ScratchDir, "pause")
		var setup func(fx *recoverFixture) *websterengine.BatchState
		setup, longBesidePathBase = uncheckableRefusal(scratchPath, longEntry)
		setup(fx)
	}
	longBesidePathCheck := func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
		longBesidePathBase(t, fx, bs, spawned, err)
		if err == nil {
			return
		}
		for _, want := range []string{scratchPath + " (under webster's scratch directory)", longEntry + " (the finding names no path)"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q lacks %q", err, want)
			}
		}
		if strings.Contains(err.Error(), "resolve links") {
			t.Errorf("error %q resolved the pathless entry as a path", err)
		}
	}
	// readOnlyInLine seeds a failed batch with the given uncheckable entries and its start commit at HEAD.
	// It uses the real read-only classifier.
	readOnlyInLine := func(fx *recoverFixture, entries ...string) {
		rec := failedRecord("correctness finding")
		rec.Uncheckable = entries
		rec.StartSHA = fx.Git.head
		fx.Deps.State.Batches[1] = rec
		fx.Deps.ReadOnly = fabricengine.IsReadOnlyCommand
	}
	// A refusal over pathless fabric references names the accept-audit --batch route only where accept-audit's own evidence check admits it.
	const acceptBatchStep = `"lym webster accept-audit --batch 1" then "lym webster recover-batch 1"`
	const noStartText = "accept-audit --batch 1 refuses it: batch 01 recorded no start commit"
	// noStartCheck wraps base for a batch with no recorded start.
	// It requires the accept-audit refusal to be named, and the accept-audit route not to be named.
	noStartCheck := func(base func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error)) func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
		return func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
			base(t, fx, bs, spawned, err)
			if err == nil {
				return
			}
			if !strings.Contains(err.Error(), noStartText) {
				t.Errorf("error %q lacks %q", err, noStartText)
			}
			if strings.Contains(err.Error(), acceptBatchStep) {
				t.Errorf("error %q names %s, which accept-audit refuses", err, acceptBatchStep)
			}
		}
	}
	fabricRefusalCheck := noStartCheck(fabricRefusalBase)
	// atStartSetup and committedSetup seed a mutating fabric reference with a recorded start.
	// atStartSetup leaves HEAD at the start; committedSetup commits once, leaving HEAD one commit past it.
	atStartBaseSetup, atStartBase := uncheckableRefusal(readOnlyEntry("lym fabric add x"))
	atStartSetup := func(fx *recoverFixture) {
		atStartBaseSetup(fx).StartSHA = fx.Git.head
		fx.Deps.ReadOnly = fabricengine.IsReadOnlyCommand
	}
	committedBaseSetup, _ := uncheckableRefusal(readOnlyEntry("lym fabric add x"))
	committedSetup := func(fx *recoverFixture) {
		committedBaseSetup(fx).StartSHA = fx.Git.head
		fx.Git.commit()
		fx.Deps.ReadOnly = fabricengine.IsReadOnlyCommand
	}
	pauseRefusalCheck := func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
		pauseRefusalBase(t, fx, bs, spawned, err)
		if err != nil && strings.Contains(err.Error(), "accept-audit --batch") {
			t.Errorf("error %q names accept-audit --batch for a finding that is not a fabric reference", err)
		}
	}

	// roleEngineRefusal returns a row where the recovery choice names engine over a terminal prior recovery.
	// The spawn is refused before it touches the prior record, report or strand.
	roleEngineRefusal := func(name, engine string) recoverSpawnCase {
		var stateBefore []byte
		marshalState := func(t *testing.T, fx *recoverFixture) []byte {
			t.Helper()
			data, err := json.Marshal(fx.Deps.State)
			if err != nil {
				t.Fatalf("marshal state: %v", err)
			}
			return data
		}
		return recoverSpawnCase{
			name: name,
			setup: func(fx *recoverFixture) {
				fx.Deps.Engines = enginesWithHiddenX(shuttlefake.EngineName)
				fx.Deps.Roles[websterengine.RoleRecovery] = shuttleengine.ModelChoice{Model: "r", Engine: engine}
				fx.Deps.State.Batches[1] = &websterengine.BatchState{Slug: "json-flag", Kind: "recovery", Terminal: true, Status: "dead", StrandGUID: "prior-dead-1"}
				fx.Deps.Stopper = &recordingStopper{}
				writeWorktreeFile(t, fx.ReportsDir, websterengine.ReportFileName(1, "json-flag"), "status: FAILED\nhead_sha: deadbeef\n")
				stateBefore = marshalState(t, fx)
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				if err == nil || spawned {
					t.Fatalf("RecoverSpawnOrAttach() = spawned %v, error %v; want a refusal", spawned, err)
				}
				for _, want := range []string{"recovery", strconv.Quote(engine), "set webster.recovery in webster.yaml"} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error %q lacks %q", err, want)
					}
				}
				if fx.Engine.PrepareCalls != 0 {
					t.Errorf("prepareCalls = %d; want no strand started", fx.Engine.PrepareCalls)
				}
				if _, statErr := os.Stat(filepath.Join(fx.ReportsDir, websterengine.ReportFileName(1, "json-flag"))); statErr != nil {
					t.Errorf("the prior report is not in place: %v", statErr)
				}
				if stopped := fx.Deps.Stopper.(*recordingStopper).Stopped; len(stopped) != 0 {
					t.Errorf("stopped = %q; want the prior strand left alone", stopped)
				}
				if got := marshalState(t, fx); !bytes.Equal(got, stateBefore) {
					t.Errorf("state changed by a refused spawn:\n got %s\nwant %s", got, stateBefore)
				}
			},
		}
	}

	cases := []recoverSpawnCase{
		{
			name: "no recorded batch state spawns fresh and records the card set",
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				requireSpawned(t, spawned, err)
				got := fx.Deps.State.Batches[1].Cards
				if want := []string{"01-json-flag"}; !slices.Equal(got, want) {
					t.Errorf("recovery BatchState.Cards = %v; want %v", got, want)
				}
				if hashes := fx.Deps.State.Batches[1].CardHashes; len(hashes) != 1 || hashes["01-json-flag"] == "" {
					t.Errorf("recovery BatchState.CardHashes = %v; want one hash for 01-json-flag", hashes)
				}
				if rec := fx.Deps.State.Batches[1]; rec.Recoveries != 1 || rec.RecoveryStartSHA != fx.Git.head {
					t.Errorf("recovery BatchState Recoveries = %d, RecoveryStartSHA = %q; want 1 and HEAD %q", rec.Recoveries, rec.RecoveryStartSHA, fx.Git.head)
				}
				if got, want := fx.Deps.State.Batches[1].RecoverySessions, []string{"fake-session"}; !slices.Equal(got, want) {
					t.Errorf("recovery BatchState.RecoverySessions = %v; want %v", got, want)
				}
				if got, want := fx.Deps.State.Batches[1].RecoveryEngines, map[string]string{"fake-session": shuttlefake.EngineName}; !maps.Equal(got, want) {
					t.Errorf("recovery BatchState.RecoveryEngines = %v; want %v, the spawned run's engine under its session id", got, want)
				}
				if got := fx.Engine.LastSpec.PromptEngine; got != shuttlefake.EngineName {
					t.Errorf("recovery spec PromptEngine = %q; want %q, the engine the recovery choice resolves to", got, shuttlefake.EngineName)
				}
				if got := fx.Engine.LastSpec.Requires; len(got) != 0 {
					t.Errorf("recovery spec Requires = %v; want none", got)
				}
			},
		},
		{
			name: "no language list spawns the strand with the webster role and no skills of its own",
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				requireSpawned(t, spawned, err)
				if got := fx.Engine.LastSpec.ConfigRole; got != agentconfig.RoleWebster {
					t.Errorf("recovery spec ConfigRole = %q; want %q", got, agentconfig.RoleWebster)
				}
				want, skillsErr := shuttlefake.Agents(t).Skills(agentconfig.RoleWebster, nil)
				if skillsErr != nil {
					t.Fatalf("Skills(webster) error = %v", skillsErr)
				}
				if !slices.Equal(fx.Engine.LastSpec.Skills, want) {
					t.Errorf("recovery spec Skills = %v; want the webster role's agents.yaml skills %v", fx.Engine.LastSpec.Skills, want)
				}
			},
		},
		{
			name:  "a told language list is the spec's skills",
			setup: func(fx *recoverFixture) { fx.Deps.LanguageSkills = []string{"scribe:golang-testing"} },
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				requireSpawned(t, spawned, err)
				want, skillsErr := shuttlefake.Agents(t).Skills(agentconfig.RoleWebster, []string{"scribe:golang-testing"})
				if skillsErr != nil {
					t.Fatalf("Skills(webster) error = %v", skillsErr)
				}
				if !slices.Equal(fx.Engine.LastSpec.Skills, want) {
					t.Errorf("recovery spec Skills = %v; want %v", fx.Engine.LastSpec.Skills, want)
				}
			},
		},
		{
			name: "a spawn over a prior recovery raises the count and records HEAD as its start",
			setup: func(fx *recoverFixture) {
				fx.Deps.State.Batches[1] = &websterengine.BatchState{Slug: "json-flag", Kind: "recovery", Terminal: true, Status: "dead", Recoveries: 1, RecoveryStartSHA: fx.Git.head, StartSHA: fx.Git.head, RecoverySessions: []string{"earlier-session"}, RecoveryEngines: map[string]string{"earlier-session": "claude"}}
				fx.Git.commit()
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				requireSpawned(t, spawned, err)
				if rec := fx.Deps.State.Batches[1]; rec.Recoveries != 2 || rec.RecoveryStartSHA != fx.Git.head {
					t.Errorf("recovery BatchState Recoveries = %d, RecoveryStartSHA = %q; want 2 and HEAD %q", rec.Recoveries, rec.RecoveryStartSHA, fx.Git.head)
				}
				if got, want := fx.Deps.State.Batches[1].RecoverySessions, []string{"earlier-session", "fake-session"}; !slices.Equal(got, want) {
					t.Errorf("recovery BatchState.RecoverySessions = %v; want %v", got, want)
				}
				if got, want := fx.Deps.State.Batches[1].RecoveryEngines, map[string]string{"earlier-session": "claude", "fake-session": shuttlefake.EngineName}; !maps.Equal(got, want) {
					t.Errorf("recovery BatchState.RecoveryEngines = %v; want the first entry kept and the second added: %v", got, want)
				}
			},
		},
		{
			name: "a decision record with a malformed PATTERN changes section refuses before any strand starts",
			setup: func(fx *recoverFixture) {
				fx.Deps.Geom.DecisionRecordPath = filepath.Join(fx.Worktree, "decision-record.md")
				writeWorktreeFile(t, fx.Worktree, "decision-record.md", "## PATTERN changes\n\n- `PATTERN-a` — renames: x\n")
				fx.Deps.State.Batches[1] = failedRecord("correctness finding")
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				if !errors.Is(err, discussionparser.ErrPatternChangesInvalid) {
					t.Fatalf("RecoverSpawnOrAttach() error = %v; want ErrPatternChangesInvalid", err)
				}
				for _, want := range []string{"lym loom validate-discussion", "lym webster recover-batch 1"} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error %q lacks %q", err, want)
					}
				}
				if spawned || fx.Engine.PrepareCalls != 0 {
					t.Errorf("spawned = %v, prepareCalls = %d; want no strand started", spawned, fx.Engine.PrepareCalls)
				}
				if rec := fx.Deps.State.Batches[1]; !rec.Terminal || rec.Status != websterengine.DigestStatusFailed || rec.StrandGUID != "" {
					t.Errorf("record changed: %+v", rec)
				}
			},
		},
		{
			name: "a batch holding a symbol Rename pair under an empty rename tool list refuses before any strand starts",
			setup: func(fx *recoverFixture) {
				fx.Deps.Batches[0].Cards[0].Pairs = []planparser.MovePair{{Old: "sub#Foo", New: "plan:sub#Bar"}}
				fx.Deps.State.Batches[1] = failedRecord("correctness finding")
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				if !errors.Is(err, websterengine.ErrRenameToolMissing) {
					t.Fatalf("RecoverSpawnOrAttach() error = %v; want ErrRenameToolMissing", err)
				}
				if !strings.Contains(err.Error(), "lym webster recover-batch 1") {
					t.Errorf("error %q lacks the recover-batch way forward", err)
				}
				if spawned || fx.Engine.PrepareCalls != 0 {
					t.Errorf("spawned = %v, prepareCalls = %d; want no strand started", spawned, fx.Engine.PrepareCalls)
				}
				if rec := fx.Deps.State.Batches[1]; !rec.Terminal || rec.Status != websterengine.DigestStatusFailed || rec.StrandGUID != "" {
					t.Errorf("record changed: %+v", rec)
				}
			},
		},
		{
			name: "a batch holding a symbol Rename pair whose rename check fails refuses before any strand starts",
			setup: func(fx *recoverFixture) {
				fx.Deps.Batches[0].Cards[0].Pairs = []planparser.MovePair{{Old: "sub#Foo", New: "plan:sub#Bar"}}
				fx.Deps.State.Batches[1] = failedRecord("correctness finding")
				fx.Deps.Rename = websterengine.RenameTooling{
					Tools:  []string{"rename Python symbols with rope"},
					Checks: []string{"import rope"},
					Run:    func(string, string) (int, string, error) { return 1, "No module named 'rope'", nil },
				}
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				if !errors.Is(err, websterengine.ErrRenameToolMissing) || !errors.Is(err, languageconfig.ErrRenameToolUnrunnable) {
					t.Fatalf("RecoverSpawnOrAttach() error = %v; want ErrRenameToolMissing and ErrRenameToolUnrunnable", err)
				}
				for _, want := range []string{"exited 1: No module named 'rope'", "lym webster recover-batch 1"} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error %q lacks %q", err, want)
					}
				}
				if spawned || fx.Engine.PrepareCalls != 0 {
					t.Errorf("spawned = %v, prepareCalls = %d; want no strand started", spawned, fx.Engine.PrepareCalls)
				}
				if rec := fx.Deps.State.Batches[1]; !rec.Terminal || rec.Status != websterengine.DigestStatusFailed || rec.StrandGUID != "" {
					t.Errorf("record changed: %+v", rec)
				}
			},
		},
		{
			name: "a batch holding only a file Rename pair under an empty rename tool list spawns",
			setup: func(fx *recoverFixture) {
				fx.Deps.Batches[0].Cards[0].Pairs = []planparser.MovePair{{Old: "internal/a/old.go#", New: "internal/a/new.go#"}}
				fx.Deps.State.Batches[1] = failedRecord("correctness finding")
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				requireSpawned(t, spawned, err)
			},
		},
		{
			name: "a third counted spawn refuses ErrRecoveryExhausted naming the reset routes",
			setup: func(fx *recoverFixture) {
				fx.Deps.State.Batches[1] = &websterengine.BatchState{Slug: "json-flag", Kind: "recovery", Terminal: true, Status: "dead", Recoveries: 2}
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				if !errors.Is(err, websterengine.ErrRecoveryExhausted) {
					t.Fatalf("RecoverSpawnOrAttach() error = %v; want ErrRecoveryExhausted", err)
				}
				for _, want := range []string{"lym webster reset --to batch-start --batch 01", "lym webster recover-batch 1", "lym webster reset --to start"} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error %q lacks %q", err, want)
					}
				}
				// A dead record names no failure of its last attempt.
				if strings.Contains(err.Error(), "last attempt failed") {
					t.Errorf("error %q names a failure over a dead record", err)
				}
				if spawned || fx.Engine.PrepareCalls != 0 || fx.Deps.State.Batches[1].Recoveries != 2 {
					t.Errorf("spawned = %v, prepareCalls = %d, Recoveries = %d; want no spawn and the count unchanged at 2", spawned, fx.Engine.PrepareCalls, fx.Deps.State.Batches[1].Recoveries)
				}
			},
		},
		{
			name: "an exhausted failed batch names the reasons it last failed on",
			setup: func(fx *recoverFixture) {
				rec := failedRecord("first reason", "second reason")
				rec.Recoveries = 2
				fx.Deps.State.Batches[1] = rec
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				want := "webster: the batch's recoveries are exhausted: batch 01 has had 2 recoveries, and its last attempt failed: first reason; second reason; " +
					"way forward: 1) lym webster reset --to batch-start --batch 01; 2) lym webster recover-batch 1; or 1) lym webster reset --to start; 2) lym webster run"
				if err == nil || err.Error() != want {
					t.Errorf("RecoverSpawnOrAttach() error = %v; want %q", err, want)
				}
			},
		},
		{
			name: "a card_amended re-run at two recoveries spawns uncounted",
			setup: func(fx *recoverFixture) {
				fx.Deps.State.Batches[1] = &websterengine.BatchState{
					Slug: "json-flag", Kind: "recovery", Terminal: true, Status: websterengine.DigestStatusFailed, Recoveries: 2,
					AmendedCards: []websterengine.AmendedCard{{Card: "01-json-flag"}},
				}
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				requireSpawned(t, spawned, err)
				rec := fx.Deps.State.Batches[1]
				if rec.Recoveries != 2 || len(rec.AmendedCards) != 1 || !rec.AmendedCards[0].Rendered {
					t.Errorf("recovery BatchState Recoveries = %d, AmendedCards = %+v; want 2 and the amendment rendered", rec.Recoveries, rec.AmendedCards)
				}
			},
		},
		{
			name: "a terminal prior recovery attempt spawns fresh",
			setup: func(fx *recoverFixture) {
				fx.Deps.State.Batches[1] = &websterengine.BatchState{Slug: "json-flag", Kind: "recovery", Terminal: true, Status: "dead", StrandGUID: "prior-dead-1"}
				fx.Reed.Strands = []reedengine.StrandStatus{{GUID: "prior-dead-1", Live: true}}
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				requireSpawned(t, spawned, err)
				if fx.Engine.PrepareCalls != 1 {
					t.Errorf("Engine.prepareCalls = %d; want 1", fx.Engine.PrepareCalls)
				}
			},
		},
		{
			name: "a prior recovery strand that cannot be stopped fails the spawn",
			setup: func(fx *recoverFixture) {
				fx.Deps.State.Batches[1] = &websterengine.BatchState{Slug: "json-flag", Kind: "recovery", Terminal: true, Status: "dead", StrandGUID: "prior-dead-1"}
				fx.Deps.Stopper = &recordingStopper{Err: errors.New("record write refused")}
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				if err == nil || !strings.Contains(err.Error(), "record write refused") {
					t.Fatalf("RecoverSpawnOrAttach() error = %v; want the stop failure", err)
				}
				if spawned || fx.Engine.PrepareCalls != 0 {
					t.Errorf("spawned = %v, prepareCalls = %d; want no strand started beside the unstopped one", spawned, fx.Engine.PrepareCalls)
				}
			},
		},
		{
			name: "a failed fork batch, which records no strand, spawns without stopping one",
			setup: func(fx *recoverFixture) {
				fx.Deps.State.Batches[1] = failedRecord("fork reported stuck")
				fx.Deps.Stopper = &recordingStopper{}
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				requireSpawned(t, spawned, err)
				if stopped := fx.Deps.Stopper.(*recordingStopper).Stopped; len(stopped) != 0 {
					t.Errorf("stopped = %q; want none", stopped)
				}
			},
		},
		roleEngineRefusal("a recovery choice on an engine without fork audit is refused", "x"),
		roleEngineRefusal("a recovery choice on an engine the set does not hold is refused", "absent"),
		{
			name: "a recovery choice on an engine without fork audit still attaches to a live recovery",
			setup: func(fx *recoverFixture) {
				fx.Deps.Engines = enginesWithHiddenX(shuttlefake.EngineName)
				fx.Deps.Roles[websterengine.RoleRecovery] = shuttleengine.ModelChoice{Model: "r", Engine: "x"}
				fx.Deps.State.Batches[1] = &websterengine.BatchState{
					Slug: "json-flag", Kind: "recovery", Terminal: false, StrandGUID: "still-live-1",
					SpawnedAt: time.Unix(0, 0).UTC().Format(time.RFC3339),
				}
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				if err != nil || spawned || bs == nil || bs.StrandGUID != "still-live-1" {
					t.Errorf("RecoverSpawnOrAttach() = %+v, spawned %v, error %v; want the live recovery attached", bs, spawned, err)
				}
			},
		},
		{
			name: "a non-terminal recorded recovery attaches",
			setup: func(fx *recoverFixture) {
				fx.Deps.State.Batches[1] = &websterengine.BatchState{
					Slug: "json-flag", Kind: "recovery", Terminal: false, StrandGUID: "still-live-1",
					SpawnedAt: time.Unix(0, 0).UTC().Format(time.RFC3339),
				}
				fx.Reed.Strands = []reedengine.StrandStatus{{GUID: "still-live-1", Live: true}}
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				if err != nil {
					t.Fatalf("RecoverSpawnOrAttach() error = %v; want nil", err)
				}
				if spawned || fx.Engine.PrepareCalls != 0 {
					t.Errorf("spawned = %v, prepareCalls = %d; want an attach with no spawn", spawned, fx.Engine.PrepareCalls)
				}
			},
		},
		{name: "a failed batch on a fork contract write spawns with the failure digest", setup: forkContractSetup, check: forkContractCheck},
		{name: "a failed batch on a fabric reference with a failing verify spawns with the failure digest", setup: fabricSetup, check: fabricCheck},
		{name: "a failed batch on a done-check finding spawns with the failure digest", setup: doneCheckSetup, check: doneCheckCheck},
		{
			name: "a delete an unbegun later card still references is refused before spawning toward the plan edit",
			setup: func(fx *recoverFixture) {
				fx.Deps.Batches = deleteReferencedBatches(t, fx.Worktree, deleteGone, userCallsGone)
				fx.Deps.State.Batches[1] = failedRecord("delete-not-done/1-json-flag[blocking]: Delete target \"internal/foo#Gone\" still resolves found")
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				if !errors.Is(err, websterengine.ErrRecoveryDeleteReferenced) {
					t.Fatalf("RecoverSpawnOrAttach() error = %v; want ErrRecoveryDeleteReferenced", err)
				}
				if spawned || fx.Engine.PrepareCalls != 0 || fx.Engine.LastPrompt != "" {
					t.Errorf("spawned = %v, prepareCalls = %d, prompt %q; want no strand started", spawned, fx.Engine.PrepareCalls, fx.Engine.LastPrompt)
				}
				for _, want := range []string{"batch 01", "2-later", "internal/foo/user.go:4", "way forward: move the delete to a card after", "lym webster rebaseline --card NN", "lym webster recover-batch 01"} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error %q lacks %q", err, want)
					}
				}
			},
		},
		{
			name: "the same failed batch spawns once the later card no longer references the delete",
			setup: func(fx *recoverFixture) {
				fx.Deps.Batches = deleteReferencedBatches(t, fx.Worktree, deleteGone, userCallsNothing)
				fx.Deps.State.Batches[1] = failedRecord("delete-not-done/1-json-flag[blocking]: Delete target \"internal/foo#Gone\" still resolves found")
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				requireSpawned(t, spawned, err)
			},
		},
		{
			name: "the same failed batch spawns when the later card only calls a method of the same name",
			setup: func(fx *recoverFixture) {
				fx.Deps.Batches = deleteReferencedBatches(t, fx.Worktree, deleteThingGone, userCallsThingGone)
				fx.Deps.State.Batches[1] = failedRecord("delete-not-done/1-json-flag[blocking]: Delete target \"internal/foo#Thing.Gone\" still resolves found")
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				requireSpawned(t, spawned, err)
			},
		},
		{
			name: "a failed batch on a fabric reference recovery cannot check is refused toward the reset-to-start route",
			setup: func(fx *recoverFixture) {
				fabricRefusalSetup(fx)
			},
			check: fabricRefusalCheck,
		},
		{
			name:  "a pathless entry longer than NAME_MAX beside a scratch path is never resolved as a path",
			setup: func(fx *recoverFixture) { longBesidePathSetup(fx) },
			check: longBesidePathCheck,
		},
		{
			name:  "a pathless entry longer than NAME_MAX alone with no recorded start names why accept-audit refuses",
			setup: func(fx *recoverFixture) { longAloneSetup(fx) },
			check: noStartCheck(longAloneBase),
		},
		{
			name:  "a mutating fabric reference at the batch's start on a clean tree is refused toward the accept-audit route",
			setup: atStartSetup,
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				atStartBase(t, fx, bs, spawned, err)
				if err != nil && !strings.Contains(err.Error(), "way forward: "+acceptBatchStep+"; otherwise 1) lym webster reset --to start; 2) lym webster run") {
					t.Errorf("error %q lacks the accept-audit route", err)
				}
			},
		},
		{
			name:  "a mutating fabric reference past the batch's start names the batch-start reset before accept-audit",
			setup: committedSetup,
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				if !errors.Is(err, websterengine.ErrRecoveryNeedsFresh) || spawned {
					t.Fatalf("RecoverSpawnOrAttach() = spawned %v, err %v; want ErrRecoveryNeedsFresh and no strand", spawned, err)
				}
				want := "accept-audit --batch 1 refuses it: batch 01's commits are kept only when every fabric reference is a read-only command" +
					`, and this one is not: ` + readOnlyEntry("lym fabric add x") +
					`; way forward: 1) lym webster reset --to batch-start --batch 01; 2) re-run ` + acceptBatchStep +
					"; otherwise 1) lym webster reset --to start; 2) lym webster run"
				if !strings.HasSuffix(err.Error(), want) {
					t.Errorf("error %q; want it to end %q", err, want)
				}
			},
		},
		{
			name: "a mutating fabric reference on a dirty tree names accept-audit's dirty-tree reason and the re-run",
			setup: func(fx *recoverFixture) {
				atStartSetup(fx)
				fx.Git.dirtyPaths = []string{"internal/x/x.go"}
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				if !errors.Is(err, websterengine.ErrRecoveryNeedsFresh) || spawned {
					t.Fatalf("RecoverSpawnOrAttach() = spawned %v, err %v; want ErrRecoveryNeedsFresh and no strand", spawned, err)
				}
				want := "accept-audit --batch 1 refuses it: the worktree has uncommitted or untracked changes: internal/x/x.go" +
					"; way forward: restore or remove them with git, then re-run " + acceptBatchStep +
					"; otherwise 1) lym webster reset --to start; 2) lym webster run"
				if !strings.HasSuffix(err.Error(), want) {
					t.Errorf("error %q; want it to end %q", err, want)
				}
			},
		},
		{
			name: "a mutating fabric reference with a HEAD that does not descend from the start names only the reset-to-start route",
			setup: func(fx *recoverFixture) {
				atStartSetup(fx)
				unrelated := fx.Git.mint()
				fx.Git.parents[unrelated] = nil
				fx.Git.head = unrelated
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				if !errors.Is(err, websterengine.ErrRecoveryNeedsFresh) || spawned {
					t.Fatalf("RecoverSpawnOrAttach() = spawned %v, err %v; want ErrRecoveryNeedsFresh and no strand", spawned, err)
				}
				want := "nor does it descend from it; way forward: 1) lym webster reset --to start; 2) lym webster run"
				if !strings.HasSuffix(err.Error(), want) {
					t.Errorf("error %q; want it to end %q", err, want)
				}
				if strings.Contains(err.Error(), "; otherwise") || strings.Contains(err.Error(), acceptBatchStep) {
					t.Errorf("error %q names a route beyond reset-to-start", err)
				}
			},
		},
		{
			name: "a git read failure while checking accept-audit's evidence is returned and is not needs_fresh",
			setup: func(fx *recoverFixture) {
				atStartSetup(fx)
				fx.Git.headErr = errors.New("git head unreadable")
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				if err == nil || spawned {
					t.Fatalf("RecoverSpawnOrAttach() = spawned %v, err %v; want the git error and no strand", spawned, err)
				}
				if errors.Is(err, websterengine.ErrRecoveryNeedsFresh) || !strings.Contains(err.Error(), "git head unreadable") {
					t.Errorf("error %q; want the git read failure, not ErrRecoveryNeedsFresh", err)
				}
			},
		},
		{
			name: "a committed batch with no read-only classifier names the batch-start reset",
			setup: func(fx *recoverFixture) {
				committedSetup(fx)
				fx.Deps.ReadOnly = nil
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				if !errors.Is(err, websterengine.ErrRecoveryNeedsFresh) || spawned {
					t.Fatalf("RecoverSpawnOrAttach() = spawned %v, err %v; want ErrRecoveryNeedsFresh and no strand", spawned, err)
				}
				want := "way forward: 1) lym webster reset --to batch-start --batch 01; 2) re-run " + acceptBatchStep +
					"; otherwise 1) lym webster reset --to start; 2) lym webster run"
				if !strings.HasSuffix(err.Error(), want) {
					t.Errorf("error %q; want it to end %q", err, want)
				}
			},
		},
		{
			name: "a failed batch on the scratch pause flag recovery cannot check is refused toward the reset-to-start route",
			setup: func(fx *recoverFixture) {
				pauseRefusalSetup(fx)
			},
			check: pauseRefusalCheck,
		},
		{
			name: "a failed batch whose findings are all read-only fabric references recovers in line with warnings naming recover-batch",
			setup: func(fx *recoverFixture) {
				readOnlyInLine(fx, readOnlyEntry("cat x/a.md | grep needle"), readOnlyEntry("lym fabric list"))
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				requireSpawned(t, spawned, err)
				warnings := fx.Deps.State.Batches[1].AuditWarnings
				if len(warnings) != 2 {
					t.Fatalf("AuditWarnings = %+v; want one per accepted entry", warnings)
				}
				for _, w := range warnings {
					if !strings.Contains(w.Detail, "accepted by recover-batch, ") {
						t.Errorf("warning detail = %q; want it to name recover-batch", w.Detail)
					}
				}
			},
		},
		{
			name: "a failed batch with a mutating fabric reference still refuses needs_fresh",
			setup: func(fx *recoverFixture) {
				fx.Deps.ReadOnly = fabricengine.IsReadOnlyCommand
				notReadOnlySetup(fx)
			},
			check: notReadOnlyCheck,
		},
		{
			name:  "a nil classifier refuses needs_fresh over read-only fabric references",
			setup: func(fx *recoverFixture) { nilClassifierSetup(fx) },
			check: nilClassifierCheck,
		},
		{
			name: "read-only fabric references beside an uncheckable entry of another kind refuse needs_fresh",
			setup: func(fx *recoverFixture) {
				fx.Deps.ReadOnly = fabricengine.IsReadOnlyCommand
				mixedSetup(fx)
			},
			check: mixedCheck,
		},
		{
			name: "a fabric reference recorded with a path refuses needs_fresh",
			setup: func(fx *recoverFixture) {
				fx.Deps.ReadOnly = fabricengine.IsReadOnlyCommand
				withPathSetup(fx)
			},
			check: withPathCheck,
		},
		{
			name: "a dirty tree refuses the in-line route with the evidence text naming recover-batch",
			setup: func(fx *recoverFixture) {
				readOnlyInLine(fx, readOnlyEntry("cat x/a.md"))
				fx.Git.dirtyPaths = []string{"internal/x/x.go"}
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				if !errors.Is(err, websterengine.ErrAuditNotAcceptable) || spawned {
					t.Fatalf("RecoverSpawnOrAttach() = spawned %v, err %v; want ErrAuditNotAcceptable and no strand", spawned, err)
				}
				if want := `re-run "lym webster recover-batch 1"`; !strings.Contains(err.Error(), want) {
					t.Errorf("error %q lacks %q", err, want)
				}
			},
		},
		{
			// An OK report a still-running fork writes after the batch failed is archived, not refused, so no refusal loop forms.
			name: "a failed batch archives a late OK report instead of refusing it",
			setup: func(fx *recoverFixture) {
				fx.Deps.State.Batches[1] = failedRecord("fork wrote the report contract file")
				writeRecoverReport(t, fx.ReportsDir, "status: OK\nhead_sha: abc\n")
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				requireSpawned(t, spawned, err)
				if _, statErr := os.Stat(filepath.Join(fx.ReportsDir, websterengine.ReportFileName(1, "json-flag"))); !os.IsNotExist(statErr) {
					t.Errorf("stat(live report) = %v; want the late report archived away", statErr)
				}
				archived, _ := filepath.Glob(filepath.Join(fx.ReportsDir, "01-json-flag-*.yaml"))
				if len(archived) != 1 {
					t.Errorf("archived reports = %v; want exactly 1", archived)
				}
			},
		},
		{
			// record-batch names recover-batch as the way forward for a malformed report: it is archived and a recovery strand spawned.
			name: "a malformed report is archived and a strand spawned",
			setup: func(fx *recoverFixture) {
				writeRecoverReport(t, fx.ReportsDir, "status: bogus\nhead_sha: deadbeef\n")
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				requireSpawned(t, spawned, err)
				if _, statErr := os.Stat(filepath.Join(fx.ReportsDir, "01-json-flag.yaml")); !os.IsNotExist(statErr) {
					t.Errorf("stat(malformed report) = %v; want it archived out of the report path", statErr)
				}
			},
		},
		{
			// A recovery record carries the original bracket's base commit, not the head at recovery-spawn time:
			// a fork often commits part of its work before getting stuck,
			// and a start SHA captured at recovery time would exclude that part.
			name: "the recovery record inherits the stuck fork's start commit",
			setup: func(fx *recoverFixture) {
				fx.Deps.State.Batches[1] = &websterengine.BatchState{Slug: "json-flag", StartSHA: fx.Git.head, Kind: "fork"}
				// The stuck fork committed part of its work before reporting stuck.
				writeWorktreeFile(t, fx.Worktree, "internal/partial/impl.go", "package partial\n")
				fx.Git.commit()
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				if err != nil {
					t.Fatalf("RecoverSpawnOrAttach() error = %v; want nil", err)
				}
				got := fx.Deps.State.Batches[1]
				if got.Kind != "recovery" {
					t.Fatalf("BatchState.Kind = %q; want %q", got.Kind, "recovery")
				}
				// setup made exactly one commit on top of the stuck fork's start commit.
				if want := fx.Git.parents[fx.Git.head][0]; got.StartSHA != want {
					t.Errorf("recovery BatchState.StartSHA = %q; want the stuck fork's own %q — the post-batch delta must span the whole bracket, not just the recovery's own share of it", got.StartSHA, want)
				}
			},
		},
		{
			name: "the prompt carries the execution predecessor's digest, not the batch numbered one lower",
			setup: func(fx *recoverFixture) {
				reorderedBatches(fx)
				fx.Deps.State.Batches[2] = &websterengine.BatchState{
					Slug:     "list-tests",
					Terminal: true,
					Status:   "done",
					Digest:   &websterengine.Digest{Batch: "02-list-tests", Status: websterengine.DigestStatusDone, HeadSHA: "cafef00d"},
				}
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				requireSpawned(t, spawned, err)
				for _, want := range []string{"02-list-tests", "head_sha=cafef00d"} {
					if !strings.Contains(fx.Engine.LastPrompt, want) {
						t.Errorf("recovery prompt does not contain %q; got:\n%s", want, fx.Engine.LastPrompt)
					}
				}
			},
		},
		{
			name:  "the batch sitting first renders the no-previous-digest sentinel regardless of its number",
			batch: 2,
			setup: reorderedBatches,
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				requireSpawned(t, spawned, err)
				if !strings.Contains(fx.Engine.LastPrompt, "none (first batch)") {
					t.Errorf("recovery prompt does not contain the first-batch sentinel; got:\n%s", fx.Engine.LastPrompt)
				}
			},
		},
		{
			name: "the prompt carries the hub's rename tools and the rendered gate calls",
			setup: func(fx *recoverFixture) {
				fx.Deps.Rename.Tools = []string{"rename Go symbols with `gopls rename`"}
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				requireSpawned(t, spawned, err)
				for _, want := range []string{
					"- rename Go symbols with `gopls rename`\n",
					"  - `lym gate test --gate card --card 1-json-flag`\n",
					"- `lym gate test --gate batch --card 1-json-flag --main-packages`",
				} {
					if !strings.Contains(fx.Engine.LastPrompt, want) {
						t.Errorf("recovery prompt does not contain %q; got:\n%s", want, fx.Engine.LastPrompt)
					}
				}
			},
		},
		{
			name: "a dangling card list refuses before archiving the stale report or starting a strand",
			setup: func(fx *recoverFixture) {
				fx.Deps.Gate.Gates["card"] = gateslot.GateKey{Tiers: []int{7}, Scope: "card"}
				writeWorktreeFile(t, fx.ReportsDir, websterengine.ReportFileName(1, "json-flag"), "status: FAILED\nhead_sha: deadbeef\n")
			},
			check: func(t *testing.T, fx *recoverFixture, bs *websterengine.BatchState, spawned bool, err error) {
				if err == nil || spawned {
					t.Fatalf("RecoverSpawnOrAttach() = spawned %v, error %v; want a refusal", spawned, err)
				}
				if !strings.Contains(err.Error(), "lym config gate") {
					t.Errorf("error %q does not name lym config gate", err)
				}
				if fx.Engine.PrepareCalls != 0 {
					t.Errorf("prepareCalls = %d; want no strand started", fx.Engine.PrepareCalls)
				}
				if _, statErr := os.Stat(filepath.Join(fx.ReportsDir, websterengine.ReportFileName(1, "json-flag"))); statErr != nil {
					t.Errorf("the stale report is not in place: %v", statErr)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fx := newRecoverFixture(t)
			if tc.setup != nil {
				tc.setup(fx)
			}
			batch := tc.batch
			if batch == 0 {
				batch = 1
			}

			bs, spawned, err := websterengine.RecoverSpawnOrAttach(fx.Deps, batch, &recoverFakeClock{now: time.Unix(0, 0)})
			tc.check(t, fx, bs, spawned, err)
		})
	}
}

// TestRecoveryRetry asserts the one retry rule that recover-batch and begin-batch read.
// A terminal dead recovery retries at no counted recovery.
// Otherwise, below the cap, a retry needs HEAD to descend from the recovery's start.
// That first-parent range must hold a non-merge commit.
// It gives true with the batch's recovery count when a batch-start reset cleared a dead recovery record;
// the recovery made commits of its own.
// It gives false in these cases: no commits of its own; only a fork's earlier commits; no start recorded;
// HEAD moved off the start by a reset; a range of merge-ins only; the cap reached; a stuck or failed recovery;
// and a reset-cleared record that is not a recovery, not terminal, or not dead.
// a failed git read, a start absent from the store, gives false and a Warn line.
// It captures the logger's process-global output, so it and its rows run without t.Parallel.
func TestRecoveryRetry(t *testing.T) {
	tiergate.Require(t, 0)
	const unreadMessage = "could not tell whether the dead recovery committed"
	cases := []struct {
		name string
		// setup builds the history and returns the recovery record the rule reads.
		setup          func(g *fakeGit) *websterengine.BatchState
		wantRetry      bool
		wantRecoveries int
		wantWarn       bool
	}{
		{
			name: "a dead recovery with commits past its start retries",
			setup: func(g *fakeGit) *websterengine.BatchState {
				start := g.head
				g.commit()
				return deadRecovery(1, start)
			},
			wantRetry: true, wantRecoveries: 1,
		},
		{
			name: "a dead recovery a batch-start reset cleared retries",
			setup: func(g *fakeGit) *websterengine.BatchState {
				return deadRecovery(0, "")
			},
			wantRetry: true, wantRecoveries: 0,
		},
		{
			name: "a fork record a batch-start reset cleared does not retry",
			setup: func(g *fakeGit) *websterengine.BatchState {
				rec := deadRecovery(0, "")
				rec.Kind = "fork"
				return rec
			},
		},
		{
			name: "a non-terminal recovery a batch-start reset cleared does not retry",
			setup: func(g *fakeGit) *websterengine.BatchState {
				rec := deadRecovery(0, "")
				rec.Terminal = false
				return rec
			},
		},
		{
			name: "a stuck recovery a batch-start reset cleared does not retry",
			setup: func(g *fakeGit) *websterengine.BatchState {
				rec := deadRecovery(0, "")
				rec.Status = websterengine.DigestStatusStuck
				return rec
			},
		},
		{
			name: "a dead recovery without commits of its own does not retry",
			setup: func(g *fakeGit) *websterengine.BatchState {
				return deadRecovery(1, g.head)
			},
			wantRecoveries: 1,
		},
		{
			name: "a fork's commits before the recovery's start do not make it retry",
			setup: func(g *fakeGit) *websterengine.BatchState {
				g.commit()
				return deadRecovery(1, g.head)
			},
			wantRecoveries: 1,
		},
		{
			name: "a record with no start does not retry",
			setup: func(g *fakeGit) *websterengine.BatchState {
				g.commit()
				return deadRecovery(1, "")
			},
			wantRecoveries: 1,
		},
		{
			name: "a HEAD a reset moved off the start does not retry",
			setup: func(g *fakeGit) *websterengine.BatchState {
				before := g.head
				start := g.commit()
				g.head = before
				return deadRecovery(1, start)
			},
			wantRecoveries: 1,
		},
		{
			name: "a range of merge-ins only does not retry",
			setup: func(g *fakeGit) *websterengine.BatchState {
				start := g.head
				g.merge("")
				return deadRecovery(1, start)
			},
			wantRecoveries: 1,
		},
		{
			name: "a dead recovery at two recoveries does not retry",
			setup: func(g *fakeGit) *websterengine.BatchState {
				start := g.head
				g.commit()
				return deadRecovery(2, start)
			},
			wantRecoveries: 2,
		},
		{
			name: "a dead recovery at two recoveries holding an unrendered amendment retries",
			setup: func(g *fakeGit) *websterengine.BatchState {
				rec := deadRecovery(2, g.head)
				rec.AmendedCards = []websterengine.AmendedCard{{Card: "01-json-flag", Rendered: false}}
				return rec
			},
			wantRetry: true, wantRecoveries: 2,
		},
		{
			name: "a dead recovery at two recoveries holding only a rendered amendment does not retry",
			setup: func(g *fakeGit) *websterengine.BatchState {
				rec := deadRecovery(2, g.head)
				rec.AmendedCards = []websterengine.AmendedCard{{Card: "01-json-flag", Rendered: true}}
				return rec
			},
			wantRecoveries: 2,
		},
		{
			name: "a stuck recovery holding commits does not retry",
			setup: func(g *fakeGit) *websterengine.BatchState {
				start := g.head
				g.commit()
				rec := deadRecovery(1, start)
				rec.Status = websterengine.DigestStatusStuck
				return rec
			},
			wantRecoveries: 1,
		},
		{
			name: "a failed recovery holding commits does not retry",
			setup: func(g *fakeGit) *websterengine.BatchState {
				start := g.head
				g.commit()
				rec := deadRecovery(1, start)
				rec.Status = websterengine.DigestStatusFailed
				return rec
			},
			wantRecoveries: 1,
		},
		{
			name: "a start absent from the store is a failed read that does not retry and warns",
			setup: func(g *fakeGit) *websterengine.BatchState {
				g.commit()
				return deadRecovery(1, "ffffffffffffffffffffffffffffffffffffffff")
			},
			wantRecoveries: 1,
			wantWarn:       true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			buf := logcapture.CaptureVerbose(t)
			fx := newRecoverFixture(t)
			fx.Deps.State.Batches[1] = tc.setup(fx.Git)

			retry, recoveries := websterengine.RecoveryRetry(fx.Deps.Geom, fx.Deps.State, 1)

			if retry != tc.wantRetry || recoveries != tc.wantRecoveries {
				t.Errorf("RecoveryRetry() = (%v, %d); want (%v, %d)", retry, recoveries, tc.wantRetry, tc.wantRecoveries)
			}
			if warned := strings.Contains(buf.String(), unreadMessage); warned != tc.wantWarn {
				t.Errorf("Warn line %q present = %v; want %v; log:\n%s", unreadMessage, warned, tc.wantWarn, buf.String())
			}
		})
	}
}

// deadRecovery is a terminal dead recovery record that spawned at start with recoveries counted spawns.
func deadRecovery(recoveries int, start string) *websterengine.BatchState {
	return &websterengine.BatchState{Slug: "json-flag", Kind: "recovery", Terminal: true, Status: websterengine.DigestStatusDead, Recoveries: recoveries, RecoveryStartSHA: start}
}

// TestRecoverSpawnOrAttach_StartFailures asserts that a transient failure refuses the recovery spawn.
// The refusal comes before the strand is recorded and names the transient re-run as the way forward.
// The batch's record and its recovery count stay unchanged, and no strand spawns.
// Re-running the verb once the failure clears spawns the strand and counts it.
// The failures are a not-ready start, where shuttle's Start returns ErrNotStarted after tearing its own strand down;
// that strand must never be persisted as this batch's recovery record.
// The other failures are a HEAD that cannot be read before the spawn.
// For the recovery prompt's uncommitted paths, a git status that cannot list them is a failure.
// So is an audit of the run's sessions that cannot tell which of them the run wrote.
func TestRecoverSpawnOrAttach_StartFailures(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	statusErr := errors.New("git status failed")
	auditErr := errors.New("transcript unreadable")
	headErr := errors.New("git rev-parse HEAD failed")
	tests := []struct {
		name    string
		fail    func(fx *recoverFixture) (restore func())
		wantErr error
	}{
		{
			name: "a not-ready start",
			fail: func(fx *recoverFixture) func() {
				realStarter := fx.Deps.Starter
				fx.Deps.Starter = erroringStarter{}
				return func() { fx.Deps.Starter = realStarter }
			},
			wantErr: shuttleengine.ErrNotStarted,
		},
		{
			name: "an unreadable HEAD",
			fail: func(fx *recoverFixture) func() {
				fx.Git.headErr = headErr
				return func() { fx.Git.headErr = nil }
			},
			wantErr: headErr,
		},
		{
			name: "an unreadable uncommitted-path listing",
			fail: func(fx *recoverFixture) func() {
				fx.Git.dirtyPathsErr = statusErr
				return func() { fx.Git.dirtyPathsErr = nil }
			},
			wantErr: statusErr,
		},
		{
			name: "a failed audit of the run's writes to the uncommitted paths",
			fail: func(fx *recoverFixture) func() {
				fx.Git.dirtyPaths = []string{"base.txt"}
				fx.Deps.State.MasterSessionID = "s1"
				fx.Engine.AuditErr = auditErr
				return func() { fx.Engine.AuditErr = nil }
			},
			wantErr: auditErr,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newRecoverFixture(t)
			prior := &websterengine.BatchState{Slug: "json-flag", Kind: "recovery", Terminal: true, Status: websterengine.DigestStatusDead, Recoveries: 1, RecoveryStartSHA: fx.Git.head}
			fx.Deps.State.Batches[1] = prior
			restore := tt.fail(fx)
			clk := &recoverFakeClock{now: time.Unix(0, 0)}

			bs, spawned, err := websterengine.RecoverSpawnOrAttach(fx.Deps, 1, clk)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("RecoverSpawnOrAttach() error = %v; want it to wrap %v", err, tt.wantErr)
			}
			if err == nil || !strings.HasSuffix(err.Error(), "way forward: transient, re-run `lym webster recover-batch 1`") {
				t.Fatalf("RecoverSpawnOrAttach() error = %v; want the transient re-run way forward", err)
			}
			if spawned {
				t.Error("RecoverSpawnOrAttach() spawned = true; want false")
			}
			if bs != nil {
				t.Errorf("RecoverSpawnOrAttach() BatchState = %+v; want nil", bs)
			}
			if fx.Deps.State.Batches[1] != prior || prior.Recoveries != 1 {
				t.Errorf("State.Batches[1] = %+v; want the prior record unchanged at one recovery", fx.Deps.State.Batches[1])
			}
			if fx.Engine.PrepareCalls != 0 {
				t.Errorf("Engine.PrepareCalls = %d; want no strand prepared", fx.Engine.PrepareCalls)
			}

			restore()
			_, spawned, err = websterengine.RecoverSpawnOrAttach(fx.Deps, 1, clk)
			if err != nil || !spawned {
				t.Fatalf("RecoverSpawnOrAttach() after the retry = spawned %v, error %v; want a spawned strand", spawned, err)
			}
			if got := fx.Deps.State.Batches[1].Recoveries; got != 2 {
				t.Errorf("Recoveries after the retried spawn = %d; want 2", got)
			}
		})
	}
}

// TestRecoverSpawnOrAttach_UnresolvableRunStopsStrand proves that the strand is stopped and left unrecorded.
// The strand is stopped when its run cannot be resolved after the spawn.
func TestRecoverSpawnOrAttach_UnresolvableRunStopsStrand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	fx := newRecoverFixture(t)
	prior := &websterengine.BatchState{Slug: "json-flag", Kind: "recovery", Terminal: true, Status: websterengine.DigestStatusDead, Recoveries: 1, RecoveryStartSHA: fx.Git.head}
	fx.Deps.State.Batches[1] = prior
	fx.Deps.ShuttleCfg.RunDir = t.TempDir()

	bs, spawned, err := websterengine.RecoverSpawnOrAttach(fx.Deps, 1, &recoverFakeClock{now: time.Unix(0, 0)})
	if err == nil || !strings.Contains(err.Error(), "resolve spawned recovery run") {
		t.Fatalf("RecoverSpawnOrAttach() error = %v; want the resolve refusal", err)
	}
	if spawned || bs != nil || fx.Deps.State.Batches[1] != prior {
		t.Errorf("spawned = %v, BatchState = %+v, record = %+v; want no spawn and the prior record kept", spawned, bs, fx.Deps.State.Batches[1])
	}
	if len(fx.Reed.AddedSpecs) != 1 || len(fx.Reed.RemovedGUIDs) != 1 {
		t.Errorf("AddStrand calls = %d, RemoveStrand calls = %v; want the one spawned strand removed", len(fx.Reed.AddedSpecs), fx.Reed.RemovedGUIDs)
	}
}

// TestRecoverSpawnOrAttach_ContractFileEvidence proves that a failed batch is refused toward the delete route.
// The batch is refused when its only uncheckable entry is a contract file and a fork wrote the file last.
// It recovers once Master wrote the file after the fork.
func TestRecoverSpawnOrAttach_ContractFileEvidence(t *testing.T) {
	tiergate.Require(t, 0)
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		master []shuttleengine.WriteEvent
		// recovery holds the writes of a recorded earlier recovery session; its path is the contract file.
		recovery  []shuttleengine.WriteEvent
		wantSpawn bool
		// pathless adds a pathless entry longer than NAME_MAX beside the contract path; the call must never take it for a path.
		pathless string
		// wantInErr entries ending in "wrote /" match the writer clause, which precedes an absolute contract path.
		wantInErr []string
		notInErr  []string
		// needsFresh expects ErrRecoveryNeedsFresh instead of the delete refusal.
		needsFresh bool
	}{
		{
			name:       "master wrote after the fork, beside a pathless entry",
			master:     []shuttleengine.WriteEvent{{At: at.Add(2 * time.Minute), Succeeded: true}},
			pathless:   readOnlyEntry("lym fabric add " + strings.Repeat("x", 300)),
			needsFresh: true,
			wantInErr:  []string{"the finding names no path"},
			notInErr:   []string{"outcome.yaml (", "resolve links"},
		},
		{
			name:      "fork wrote last",
			master:    []shuttleengine.WriteEvent{{At: at, Succeeded: true}},
			wantInErr: []string{"batch 01", "rm ", "lym webster recover-batch 1", "a fork, recovery or verify-fixer session wrote last", "a fork wrote /", "after Master's last write"},
			notInErr:  []string{"--fresh", "a recovery or verify-fixer session wrote /"},
		},
		{
			name:      "recovery wrote last",
			master:    []shuttleengine.WriteEvent{{At: at, Succeeded: true}},
			recovery:  []shuttleengine.WriteEvent{{At: at.Add(2 * time.Minute), Succeeded: true}},
			wantInErr: []string{"batch 01", "rm ", "lym webster recover-batch 1", "a fork, recovery or verify-fixer session wrote last", "a recovery or verify-fixer session wrote /", "after Master's last write"},
			notInErr:  []string{"--fresh", "a fork wrote /"},
		},
		{
			name:      "master wrote after the fork",
			master:    []shuttleengine.WriteEvent{{At: at.Add(2 * time.Minute), Succeeded: true}},
			wantSpawn: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newRecoverFixture(t)
			contract := websterengine.OutcomePath(fx.Deps.Geom.WebsterDir)
			if err := os.MkdirAll(filepath.Dir(contract), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(contract, []byte("outcome: done\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			master := slices.Clone(tt.master)
			master[0].Path = contract
			recovery := slices.Clone(tt.recovery)
			for i := range recovery {
				recovery[i].Path = contract
			}
			fx.Engine.AuditForksFn = func(session, _ string) (shuttleengine.ForkAudit, error) {
				if session == "r1" {
					return shuttleengine.ForkAudit{ParentWriteEvents: recovery}, nil
				}
				return shuttleengine.ForkAudit{
					ParentWriteEvents: master,
					Forks:             []shuttleengine.ForkReport{{WriteEvents: []shuttleengine.WriteEvent{{Path: contract, At: at.Add(time.Minute), Succeeded: true}}}},
				}, nil
			}
			fx.Deps.State.MasterSessionID = "s1"
			rec := failedRecord("fork wrote the contract file")
			if tt.recovery != nil {
				rec.RecoverySessions = []string{"r1"}
			}
			rec.Uncheckable = []string{contract}
			if tt.pathless != "" {
				rec.Uncheckable = append(rec.Uncheckable, tt.pathless)
			}
			fx.Deps.State.Batches[1] = rec
			clk := &recoverFakeClock{now: time.Unix(0, 0)}

			_, spawned, err := websterengine.RecoverSpawnOrAttach(fx.Deps, 1, clk)
			if tt.wantSpawn {
				if err != nil || !spawned {
					t.Fatalf("RecoverSpawnOrAttach() = spawned %v, err %v; want a spawned recovery", spawned, err)
				}
				return
			}
			if errors.Is(err, websterengine.ErrRecoveryNeedsFresh) != tt.needsFresh || err == nil {
				t.Fatalf("RecoverSpawnOrAttach() error = %v; want ErrRecoveryNeedsFresh = %v", err, tt.needsFresh)
			}
			for _, want := range tt.wantInErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q lacks %q", err, want)
				}
			}
			for _, bad := range tt.notInErr {
				if strings.Contains(err.Error(), bad) {
					t.Errorf("error %q contains %q", err, bad)
				}
			}
			if spawned {
				t.Error("spawned = true; want no strand")
			}
		})
	}
}

// TestPersistRecoveryTerminal_WayForward_NoRecordedState proves the way forward for a batch with no recorded state:
// whose record vanished under the recovery wait names the recover-batch re-run,
// and that re-running spawns afresh.
func TestPersistRecoveryTerminal_WayForward_NoRecordedState(t *testing.T) {
	tiergate.Require(t, 0)
	fx := newRecoverFixture(t)
	clk := &recoverFakeClock{now: time.Unix(0, 0)}

	_, err := websterengine.PersistRecoveryTerminal(fx.Deps, fx.Deps.State, 1, &websterengine.Digest{Batch: "01-json-flag", Status: websterengine.DigestStatusDone})
	if err == nil || !strings.Contains(err.Error(), "way forward: re-run `lym webster recover-batch 1`") {
		t.Fatalf("PersistRecoveryTerminal() error = %v; want the recover-batch re-run way forward", err)
	}

	if _, spawned, err := websterengine.RecoverSpawnOrAttach(fx.Deps, 1, clk); err != nil || !spawned {
		t.Fatalf("RecoverSpawnOrAttach() after the way forward = spawned %v, error %v; want a spawned strand", spawned, err)
	}
}

// TestPersistRecoveryTerminal_RefusesForeignPlanEdit proves that a card edited after the recovery spawned is refused.
// The refusal carries ErrFingerprintMismatch and comes before the post-batch pass restamps over the card.
// The record stays non-terminal, and the refusal leaves the begun card's CardHashes unchanged.
// That holds too when a canonicalizing planglyph.ValidateDispatch ran after the edit with no restamp.
// The validate path does so when its edit check refuses.
func TestPersistRecoveryTerminal_RefusesForeignPlanEdit(t *testing.T) {
	tiergate.Require(t, 0)
	for _, canonicalize := range []bool{false, true} {
		t.Run(fmt.Sprintf("canonicalize=%v", canonicalize), func(t *testing.T) {
			t.Parallel()
			fx := newRecoverFixture(t)
			planDir := fx.Deps.Geom.PlanDir
			if canonicalize {
				draft := "# Card 2 — list-tests\n\n**Create:**\n- `plan:internal/foo#Barr` -> `func Bar()`\n\n**Intent:** declare a draft handle.\n"
				if err := os.WriteFile(filepath.Join(planDir, "02-list-tests.md"), []byte(draft), 0o644); err != nil {
					t.Fatalf("write card 2: %v", err)
				}
				if err := websterengine.RestampPlanBaseline(fx.Deps.State, planDir, fx.Deps.Geom.WebsterDir); err != nil {
					t.Fatalf("RestampPlanBaseline() error = %v", err)
				}
			}
			clk := &recoverFakeClock{now: time.Unix(0, 0)}
			if _, err := driveRecoverBatch(fx.Deps, 1, 2*time.Second, clk); err != nil {
				t.Fatalf("first call error = %v; want nil", err)
			}
			recorded := fmt.Sprint(fx.Deps.State.Batches[1].CardHashes)
			if recorded == "map[]" {
				t.Fatal("recovery BatchState.CardHashes is empty; the test needs a recorded hash")
			}
			realHead := fx.Git.head
			writeRecoverReport(t, fx.ReportsDir, "status: OK\nhead_sha: "+realHead+"\n")

			if err := os.WriteFile(filepath.Join(planDir, "01-json-flag.md"), []byte("# Card 1 — json-flag\n\n**Intent:** edited after the spawn.\n"), 0o644); err != nil {
				t.Fatalf("edit card: %v", err)
			}
			if canonicalize {
				plan, err := planparser.ParsePlan(planDir)
				if err != nil {
					t.Fatalf("ParsePlan() error = %v", err)
				}
				if _, err := planglyph.ValidateDispatch(plan, fx.Worktree, nil, nil); err != nil {
					t.Fatalf("ValidateDispatch() error = %v", err)
				}
				rewritten, err := os.ReadFile(filepath.Join(planDir, "02-list-tests.md"))
				if err != nil {
					t.Fatalf("read card 2: %v", err)
				}
				if !strings.Contains(string(rewritten), "plan:internal/foo#Bar`") {
					t.Fatalf("card 2 = %q; want the handle canonicalized, or the fixture exercises no rewrite", rewritten)
				}
			}

			if _, err := driveRecoverBatch(fx.Deps, 1, 2*time.Second, clk); !errors.Is(err, websterengine.ErrFingerprintMismatch) {
				t.Fatalf("second call error = %v; want errors.Is(err, ErrFingerprintMismatch)", err)
			}
			if bs := fx.Deps.State.Batches[1]; bs.Terminal {
				t.Errorf("BatchState.Terminal = true; want the record left non-terminal")
			}
			if got := fmt.Sprint(fx.Deps.State.Batches[1].CardHashes); got != recorded {
				t.Errorf("CardHashes = %s; want %s unchanged by the refusal", got, recorded)
			}
		})
	}
}

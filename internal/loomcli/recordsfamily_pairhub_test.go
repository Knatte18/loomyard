// recordsfamily_pairhub_test.go drives the records-writing seams that need a real hub pair and no process-global state.
// One broad test runs the commit-status seam, the goto hook's drift step and the review carry-over write.
// It also runs the board note filer and the raddle run filing, all over one hub copy.

package loomcli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRecordsFamily_PairHubSeamsWriteTheirRecords runs the records-writing seams over one copy of the pair hub.
// Each step is a subtest and the steps run in order, since they share the pair's records sibling and the board.
// The commit-status step runs first, as it needs a records sibling with nothing of the later steps in it.
// The carry-over step leaves the support log dirty, so it runs after the steps that commit.
// The raddle filing step overwrites the board file, so it runs last.
func TestRecordsFamily_PairHubSeamsWriteTheirRecords(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub := copyHubTemplate(t, pairHubRegistration)

	t.Run("CommitStatusSeam", func(t *testing.T) { recordsCommitStatusSeamSteps(t, hub) })
	t.Run("GotoSetsAsideTheJudgeSnapshotOnADriftCheckRow", func(t *testing.T) { recordsGotoSnapshotStep(t, hub) })
	t.Run("CarryOverCommitsTheRecordAlone", func(t *testing.T) { recordsCarryOverStep(t, hub) })
	t.Run("BoardNoteFilerFilesNotes", func(t *testing.T) { recordsBoardNoteFilerStep(t, hub) })
	t.Run("RaddleRunFiling", func(t *testing.T) { recordsRaddleRunFilingSteps(t, hub) })
}

// recordsCommitStatusSeamSteps drives the commit-status seam through every disposition.
// It runs them over the pair of hub, as subtests that share state, so a step that relies on an earlier one says so.
// The ordinary dispositions run first, and the mid-merge skips share one live foreign merge.
// The seam commits locally and starts the pair's pusher.
// Under go test the pusher start spawns no process, so origin is never touched.
// Each step changes the status file first, so every seam call has something of its own to commit.
func recordsCommitStatusSeamSteps(t *testing.T, hub *hubforge.Hub) {
	t.Helper()
	const slug = hubforge.TemplatePairSlug
	codeWorktree := hub.PairCodeWorktree(slug)
	location, err := lymcwd.ResolveWorktree(codeWorktree)
	if err != nil {
		t.Fatalf("ResolveWorktree(%s) error = %v; want nil", codeWorktree, err)
	}
	writeStatusFile(t, location, `{"current_producer":"seed","state":"running"}`)
	seam := newCommitStatusSeam(loomCommitStatusDeps(location, shedrun.SelfRunID))
	recordsSibling := hub.PairRecordsSibling(slug)

	statusRel := shedrun.StatusRel(location, shedrun.SelfRunID)
	statusChanges := 0
	changeStatus := func() {
		t.Helper()
		statusChanges++
		writeStatusFile(t, location, fmt.Sprintf(`{"current_producer":"seed","state":"running","change":%d}`, statusChanges))
	}
	headChangedFiles := func() string {
		t.Helper()
		return gitkit.Git(t, recordsSibling, "show", "--name-only", "--format=", "HEAD")
	}

	// The seed written above is this step's own change.
	t.Run("OrdinaryPathCommitsTheTransitionLocallyAndLeavesOriginUntouched", func(t *testing.T) {
		before := gitkit.RevParse(t, recordsSibling, "HEAD")
		originBefore := remoteBranchTip(t, recordsSibling)

		if err := seam("Discussion-Write", "running"); err != nil {
			t.Fatalf("seam(Discussion-Write, running) error = %v; want nil", err)
		}

		after := gitkit.RevParse(t, recordsSibling, "HEAD")
		if after == before {
			t.Fatalf("records HEAD = %q; want it moved off %q — the seam must land a real commit", after, before)
		}
		if got := gitkit.Git(t, recordsSibling, "log", "-1", "--format=%s"); got != "loom: Discussion-Write -> running" {
			t.Errorf("records HEAD subject = %q; want %q", got, "loom: Discussion-Write -> running")
		}
		if got := headChangedFiles(); !strings.Contains(got, statusRel) {
			t.Errorf("records HEAD touched %q; want it to include %q", got, statusRel)
		}
		if got := gitkit.Git(t, recordsSibling, "log", "--oneline", "@{u}..HEAD"); got == "" {
			t.Error("unpushed records commits after the seam = none; want the transition's commit, since the seam pushes nothing")
		}
		if got := remoteBranchTip(t, recordsSibling); got != originBefore {
			t.Errorf("remote records branch = %q; want it left at %q", got, originBefore)
		}
	})

	t.Run("RoundRecordFrictionNoteAndDriveReportAreCommitted", func(t *testing.T) {
		files := []string{"plan/round-1-review.md", "plan/round-1-fixer-report.md", "plan/round-1-focus.md"}
		for _, f := range files {
			writeReviewsDirFile(t, location, f, "record\n")
		}
		writeRecordFile(t, filepath.Join(loomengine.LoomFrictionDir(location), "note.md"), "friction\n")
		writeRecordFile(t, filepath.Join(shedrun.DriveReportsDir(location, shedrun.SelfRunID), "report.md"), "report\n")
		changeStatus()

		if err := seam("Plan-Review", "running"); err != nil {
			t.Fatalf("seam error = %v; want nil", err)
		}

		got := headChangedFiles()
		wants := []string{
			filepath.ToSlash(filepath.Join(loomengine.LoomDurableDirRel(), "friction", "note.md")),
			filepath.ToSlash(filepath.Join(shedrun.DriveReportsRel(location, shedrun.SelfRunID), "report.md")),
		}
		for _, f := range files {
			wants = append(wants, filepath.ToSlash(filepath.Join(loomengine.LoomReviewsDirRel(), f)))
		}
		for _, want := range wants {
			if !strings.Contains(got, want) {
				t.Errorf("records HEAD touched %q; want it to include %q", got, want)
			}
		}
		dirs := []string{"status", "--porcelain", "--"}
		for _, dir := range []string{loomengine.LoomReviewsDirRel(), loomengine.LoomDurableDirRel(), shedrun.DriveReportsRel(location, shedrun.SelfRunID)} {
			dirs = append(dirs, filepath.ToSlash(dir))
		}
		if st := gitkit.Git(t, recordsSibling, dirs...); st != "" {
			t.Errorf("records status under the reviews, durable and drive report directories = %q; want clean", st)
		}
	})

	// Relies on RoundRecordFrictionNoteAndDriveReportAreCommitted: round-1-review.md is already in the records HEAD.
	t.Run("ArchiveRenameCommitsAdditionAndDeletion", func(t *testing.T) {
		dir := filepath.Join(loomengine.LoomReviewsDir(location), "plan")
		if err := os.Rename(filepath.Join(dir, "round-1-review.md"), filepath.Join(dir, "round-1-review-20260101T000000.md")); err != nil {
			t.Fatal(err)
		}
		changeStatus()
		if err := seam("Plan-Review", "done"); err != nil {
			t.Fatalf("seam error = %v; want nil", err)
		}

		got := gitkit.Git(t, recordsSibling, "show", "--no-renames", "--name-status", "--format=", "HEAD")
		prefix := filepath.ToSlash(filepath.Join(loomengine.LoomReviewsDirRel(), "plan")) + "/"
		if !strings.Contains(got, "A\t"+prefix+"round-1-review-20260101T000000.md") {
			t.Errorf("records HEAD = %q; want the timestamped sibling added", got)
		}
		if !strings.Contains(got, "D\t"+prefix+"round-1-review.md") {
			t.Errorf("records HEAD = %q; want the original deleted", got)
		}
	})

	// The skip disposition against a real foreign merge: nothing is committed or staged into the operator's index,
	// and their MERGE_HEAD survives untouched.
	// The merge is aborted at the end, so the steps after this one run with no merge in progress.
	t.Run("MidMergeSkipsWithoutTouchingTheMerge", func(t *testing.T) {
		changeStatus()
		startForeignMergeInRecords(t, recordsSibling)
		before := gitkit.RevParse(t, recordsSibling, "HEAD")
		stagedBefore := gitkit.Git(t, recordsSibling, "diff", "--cached", "--name-only")

		if err := seam("Discussion-Write", "running"); err != nil {
			t.Fatalf("seam(...) error = %v; want nil — a mid-merge records side skips, it does not halt the run", err)
		}

		if got := gitkit.RevParse(t, recordsSibling, "HEAD"); got != before {
			t.Errorf("records HEAD = %q; want unchanged %q — the skip must commit nothing", got, before)
		}
		if !mergeHeadPresent(t, recordsSibling) {
			t.Error("MERGE_HEAD is gone after the seam ran; want the operator's merge left exactly as it was")
		}
		if got := gitkit.Git(t, recordsSibling, "diff", "--cached", "--name-only"); got != stagedBefore {
			t.Errorf("staged paths = %q; want unchanged %q — the skip must not stage the status file into the operator's merge index", got, stagedBefore)
		}

		gitkit.Git(t, recordsSibling, "merge", "--abort")
		if mergeHeadPresent(t, recordsSibling) {
			t.Fatal("MERGE_HEAD survives the abort; the steps after this one need a records side with no merge in progress")
		}
	})

	// A records cherry-pick in a two-repository hub does not count.
	// Fabric's own replay cherry-picks under the write lock the commit waits on.
	// The real probe runs while the pick is in progress; the pick then ends, as the replay does, before the commit.
	// Relies on the step above leaving no merge in progress.
	t.Run("RecordsCherryPickInProgressCommitsTheTransition", func(t *testing.T) {
		changeStatus()
		startStoppedCherryPickInRecords(t, recordsSibling)
		before := gitkit.RevParse(t, recordsSibling, "HEAD")

		deps := loomCommitStatusDeps(location, shedrun.SelfRunID)
		realMergeActive := deps.MergeActive
		probes := 0
		deps.MergeActive = func() (bool, error) {
			probes++
			active, err := realMergeActive()
			if probes == 1 {
				gitkit.Git(t, recordsSibling, "cherry-pick", "--abort")
			}
			return active, err
		}

		if err := newCommitStatusSeam(deps)("Discussion-Write", "running"); err != nil {
			t.Fatalf("seam(...) error = %v; want nil", err)
		}
		if got := gitkit.RevParse(t, recordsSibling, "HEAD"); got == before {
			t.Errorf("records HEAD = %q; want a transition commit — a records cherry-pick must not skip it", got)
		}
		if got := headChangedFiles(); got != filepath.ToSlash(statusRel) {
			t.Errorf("records HEAD touched %q; want only the status file", got)
		}
	})
}

// recordsGotoSnapshotStep pins where the goto hook sets a judge's snapshot aside, over the pair of hub.
// A goto onto Drift-Recheck sets it aside in the committed scope record.
// It sets it aside even when the park-mark step fails, and returns that step's error.
func recordsGotoSnapshotStep(t *testing.T, hub *hubforge.Hub) {
	t.Helper()
	location, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree(hubforge.TemplatePairSlug))
	if err != nil {
		t.Fatalf("ResolveWorktree() error = %v; want nil", err)
	}
	deps := driftRecordsDeps(location)
	deps.CommitWithTrailers = driftRecordsCommit(location)
	err = driftengine.WriteRecords(deps, func(scope *driftengine.ScopeRecord, _ *driftengine.JudgedRecord) error {
		scope.Scope = driftengine.ScopeFull
		scope.JudgeSession = driftengine.SessionMark{Open: true, OpenedAt: "2026-01-01T00:00:00Z", SpawnID: "judge-1"}
		return nil
	})
	if err != nil {
		t.Fatalf("WriteRecords() error = %v; want nil", err)
	}
	snapshotLost := func() bool {
		t.Helper()
		records, err := driftengine.ReadRecords(deps)
		if err != nil || records.Mismatch {
			t.Fatalf("ReadRecords() = mismatch %v, error %v; want the committed records", records.Mismatch, err)
		}
		return records.Scope.SnapshotLost
	}
	c := &loomCLI{location: location, runID: shedrun.SelfRunID, retireRuns: func() (int, error) { return 0, nil }}
	hook := c.gotoAdmitted()

	// A plan-ahead record that does not decode fails the park-mark step, which must not keep the snapshot.
	planAhead := loomengine.PlanAheadRecordPath(location)
	if err := os.MkdirAll(filepath.Dir(planAhead), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planAhead, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	err = hook(loomshed.NameDriftRecheck)
	if err == nil || !strings.Contains(err.Error(), "does not decode") || !snapshotLost() {
		t.Errorf("hook(%s) over an undecodable plan-ahead record = %v with snapshot lost %v; want the park-mark error and the snapshot set aside", loomshed.NameDriftRecheck, err, snapshotLost())
	}
}

// recordsCarryOverStep asserts writeCarryOver commits the decision record and nothing else, over the pair of hub.
// The segment's entry goes into that record.
// A dirty file elsewhere in the discussion directory stays uncommitted.
// Writing the same entry again commits nothing.
func recordsCarryOverStep(t *testing.T, hub *hubforge.Hub) {
	t.Helper()
	const slug = hubforge.TemplatePairSlug
	location, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree(slug))
	if err != nil {
		t.Fatalf("ResolveWorktree error = %v; want nil", err)
	}
	recordsSibling := hub.PairRecordsSibling(slug)

	recordPath := loomengine.DiscussionDecisionRecord(location)
	supportLogPath := loomengine.DiscussionSupportLog(location)
	writeTestFile(t, recordPath, "# Record\n\n## Goal\n\ng.\n\n## Decisions\n\nd.\n\n## Open risks\n\nnone yet.\n\n## Acceptance criteria\n\na.\n")
	writeTestFile(t, supportLogPath, "log\n")
	if _, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), location, []string{loomengine.DiscussionDirRel()}, "discussion", fabricengine.EnvSyncOptions()); err != nil {
		t.Fatalf("commit discussion: %v", err)
	}
	writeTestFile(t, supportLogPath, "log, edited and not yet committed\n")

	entry := discussionparser.CarryOver{
		Segment:         "Plan-Review",
		Round:           2,
		Closing:         discussionparser.CarryOverConverged,
		ReviewPath:      "reviews/plan/round-2-review.md",
		FixerReportPath: "reviews/plan/round-2-fixer-report.md",
		Findings:        []discussionparser.CarryOverFinding{{Key: "cache-key", Class: "design", Severity: "MEDIUM", Rounds: []int{1, 2}}},
	}
	before := gitkit.Git(t, recordsSibling, "rev-list", "--count", "HEAD")
	if err := writeCarryOver(location, entry); err != nil {
		t.Fatalf("writeCarryOver() = %v; want nil", err)
	}

	recordBytes, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatalf("read decision record: %v", err)
	}
	record := string(recordBytes)
	for _, want := range []string{"<!-- lym:carry-over Plan-Review -->", "cache-key (class design, severity MEDIUM, open in rounds 1, 2)", "<!-- /lym:carry-over Plan-Review -->"} {
		if !strings.Contains(record, want) {
			t.Errorf("decision record does not contain %q:\n%s", want, record)
		}
	}
	after := gitkit.Git(t, recordsSibling, "rev-list", "--count", "HEAD")
	if want := atoiOrFail(t, before) + 1; atoiOrFail(t, after) != want {
		t.Fatalf("records commit count %s -> %s; want exactly one commit", strings.TrimSpace(before), strings.TrimSpace(after))
	}
	if subject := strings.TrimSpace(gitkit.Git(t, recordsSibling, "log", "-1", "--format=%s")); !strings.HasPrefix(subject, "loom: review carry-over for ") {
		t.Errorf("commit subject = %q; want the loom: review carry-over message", subject)
	}
	changed := strings.Fields(gitkit.Git(t, recordsSibling, "show", "--no-renames", "--name-only", "--format=", "HEAD"))
	if len(changed) != 1 || filepath.Base(changed[0]) != filepath.Base(loomengine.DiscussionDecisionRecordRel()) {
		t.Errorf("commit changed %v; want the decision record alone", changed)
	}
	if status := gitkit.Git(t, recordsSibling, "status", "--porcelain"); !strings.Contains(status, "support-log.md") || strings.Contains(status, "decision-record.md") {
		t.Errorf("git status = %q; want only the support log left dirty", status)
	}

	if err := writeCarryOver(location, entry); err != nil {
		t.Fatalf("second writeCarryOver() = %v; want nil", err)
	}
	if again := gitkit.Git(t, recordsSibling, "rev-list", "--count", "HEAD"); atoiOrFail(t, again) != atoiOrFail(t, after) {
		t.Errorf("records commit count after an unchanged write = %s; want %s", strings.TrimSpace(again), strings.TrimSpace(after))
	}
}

// recordsBoardNoteFilerStep pins that a note is filed as a board entry of kind note on the board of hub,
// and that filing its slug again rewrites that entry.
// A note filed in the task's project lands in the project of the run's own entry.
func recordsBoardNoteFilerStep(t *testing.T, hub *hubforge.Hub) {
	t.Helper()
	board, err := boardengine.OpenHub(hub.Location.HubPath)
	if err != nil {
		t.Fatalf("OpenHub() = %v; want nil", err)
	}
	for _, entry := range []map[string]any{
		{"slug": "owning-project", "title": "Owning project", "kind": boardengine.KindProject, "labels": []string{"enhancement"}},
		{"slug": "owner-task", "title": "Owner task", "kind": boardengine.KindTask, "labels": []string{"bug"}, "project": "owning-project"},
	} {
		if _, err := board.UpsertTask(entry); err != nil {
			t.Fatalf("UpsertTask(%v) = %v; want nil", entry["slug"], err)
		}
	}
	file := boardNoteFiler(hub.Location.HubPath, "owner-task")
	// The slug has the shape and the full length of a derived deferred-findings slug.
	note := sheddriver.ArbiterNote{Slug: "a-very-long-task-deferred-0a1b2c", Title: "Deferred findings", Body: "first body"}
	for _, body := range []string{"first body", "second body"} {
		note.Body = body
		if err := file(note); err != nil {
			t.Fatalf("file(%q) = %v; want nil", body, err)
		}
	}
	followUp := sheddriver.ArbiterNote{Slug: "owner-task-followup-0a1b2c", Title: "Set the hub key", Body: "work", Label: "enhancement", InTaskProject: true}
	if err := file(followUp); err != nil {
		t.Fatalf("file(follow-up) = %v; want nil", err)
	}

	reread, err := boardengine.OpenHub(hub.Location.HubPath)
	if err != nil {
		t.Fatalf("OpenHub() = %v; want nil", err)
	}
	entries, err := reread.ListTasksFull()
	if err != nil {
		t.Fatalf("ListTasksFull() = %v; want nil", err)
	}
	var filed []boardengine.Task
	for _, entry := range entries {
		if entry.Slug == note.Slug {
			filed = append(filed, entry)
		}
	}
	if len(filed) != 1 || filed[0].Kind != boardengine.KindNote || filed[0].Body != "second body" || filed[0].Project != "" {
		t.Errorf("entries of slug %q = %+v; want one note with the second body in no project", note.Slug, filed)
	}
	got, found, err := reread.GetTask(followUp.Slug)
	if err != nil || !found || got.Kind != boardengine.KindNote || got.Project != "owning-project" {
		t.Errorf("GetTask(%q) = %+v, %v, %v; want a note in project owning-project", followUp.Slug, got, found, err)
	}
}

// recordsRaddleRunFilingSteps drives the decision deps' raddleFiled over the board file and raddle store of hub.
// It has one row per store state.
// Each row rewrites the board file and removes the store directory it planted, so the rows run in order over one hub.
// It overwrites the board file, so it runs after every step that reads the board's own entries.
func recordsRaddleRunFilingSteps(t *testing.T, hub *hubforge.Hub) {
	t.Helper()
	created := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	const (
		slug           = hubforge.TemplatePairSlug
		boardWithEntry = `{"version":1,"entries":[{"id":1,"slug":"` + slug + `","title":"Plan","kind":"task","created":"2026-11-01T09:00:00Z"}]}`
		boardWithout   = `{"version":1,"entries":[]}`
		boardBroken    = `{not json`
	)
	location, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree(slug))
	if err != nil {
		t.Fatalf("ResolveWorktree() error = %v; want nil", err)
	}
	tests := []struct {
		name  string
		board string
		// storeSketch is the Sketch the store.json belongs to, empty for a store with none.
		storeSketch  string
		storeCreated time.Time
		wantFiled    []string
		wantFound    bool
		wantErr      bool
	}{
		{name: "NoStoreEntry", board: boardWithEntry},
		{name: "StoreEntryOfAnotherSketch", board: boardWithEntry, storeSketch: "other", storeCreated: created},
		{name: "StoreEntryOfAnEarlierEntryWithTheSlug", board: boardWithEntry, storeSketch: slug, storeCreated: created.Add(-time.Hour)},
		{name: "MatchingStoreEntry", board: boardWithEntry, storeSketch: slug, storeCreated: created, wantFiled: []string{slug, "part-a"}, wantFound: true},
		{name: "MatchingStoreEntryWithItsBoardEntryGone", board: boardWithout, storeSketch: slug, storeCreated: created, wantFiled: []string{slug, "part-a"}, wantFound: true},
		{name: "BoardReadFailure", board: boardBroken, storeSketch: slug, storeCreated: created, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(hub.BoardDir(), "board.json"), []byte(tt.board), 0o644); err != nil {
				t.Fatalf("write board.json: %v", err)
			}
			if tt.storeSketch != "" {
				// Filed names the run's slug too, so a store entry of another Sketch still holds it.
				data, err := json.Marshal(boardengine.RaddleStoreEntry{Created: tt.storeCreated, Hash: "h", Filed: []string{slug, "part-a"}})
				if err != nil {
					t.Fatalf("marshal the store record: %v", err)
				}
				dir := boardengine.RaddleStoreDir(fabriclayout.BoardDir(location.HubPath), tt.storeSketch)
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatalf("create the store directory: %v", err)
				}
				t.Cleanup(func() { _ = os.RemoveAll(dir) })
				if err := os.WriteFile(filepath.Join(dir, "store.json"), data, 0o644); err != nil {
					t.Fatalf("write store.json: %v", err)
				}
			}

			deps, err := newDecisionDeps(location, shedrun.RecipeTapestry, "")
			if err != nil {
				t.Fatalf("newDecisionDeps() error = %v; want nil", err)
			}
			filed, found, err := deps.raddleFiled()
			if (err != nil) != tt.wantErr {
				t.Fatalf("raddleFiled() error = %v; want error %v", err, tt.wantErr)
			}
			if found != tt.wantFound || !slices.Equal(filed, tt.wantFiled) {
				t.Errorf("raddleFiled() = %v, %v; want %v, %v", filed, found, tt.wantFiled, tt.wantFound)
			}
		})
	}
}

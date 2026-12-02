// wiring_commitstatus_test.go pins loom's side of the per-transition status seam:
// its board status write, both ShedPaths fill sites, and the status pathspec.
// The core's skip and commit dispositions and its start of the pusher live in internal/statuscommit, which pins them.
// Every test here drives newCommitStatusSeam against injected commitStatusDeps stub closures.
// It spawns no git and no process, so the file stays Tier 1 with no hub fixture.

package loomcli

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/partsparser"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weaverengine"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// selfStatusRel is the status file's relative path for the self run.
func selfStatusRel(location *lymcwd.Location) string {
	return shedrun.StatusRel(location, shedrun.SelfRunID)
}

// TestNewCommitStatusSeam_OrdinaryPath checks the seam with MergeActive false and no board-status writer.
// A commit that landed something is followed by one StartPush, in that order;
// a commit that landed nothing starts no pusher.
// Both return nil.
//
//testtiming:keep pins the seam with no board-status writer calling commit then StartPush once each, in that order, and starting no pusher for a no-op commit; the board-status test always installs a writer
func TestNewCommitStatusSeam_OrdinaryPath(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		committed bool
		want      []string
	}{
		{"committed transition starts the pusher once", true, []string{"commit", "start-push"}},
		{"no-op transition starts none", false, []string{"commit"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var calls []string
			deps := commitStatusDeps{
				MergeActive: func() (bool, error) { return false, nil },
				Commit: func(msg string) (bool, error) {
					calls = append(calls, "commit")
					return tt.committed, nil
				},
				StartPush: func() bool {
					calls = append(calls, "start-push")
					return true
				},
			}

			seam := newCommitStatusSeam(deps)
			if err := seam("Discussion-Write", "running"); err != nil {
				t.Fatalf("seam(...) = %v; want nil", err)
			}
			if !reflect.DeepEqual(calls, tt.want) {
				t.Errorf("calls = %v; want %v", calls, tt.want)
			}
		})
	}
}

// TestNewCommitStatusSeam_BoardStatus asserts the seam's board status write.
// The status reads "<FSM state> · <producer>" and is written only when it changed.
// At the implementer row it also shows the run's active implementer.
// A running transition at Finalize reads landing, a paused one paused and an awaiting one halted.
// It writes nothing for a finished run.
// It retries a failed write on the next transition and still commits when the board write fails.
func TestNewCommitStatusSeam_BoardStatus(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	var written []string
	commits, starts := 0, 0
	failNext := false
	deps := commitStatusDeps{
		MergeActive: func() (bool, error) { return false, nil },
		Commit: func(string) (bool, error) {
			commits++
			return true, nil
		},
		StartPush: func() bool {
			starts++
			return true
		},
		SetBoardStatus: func(status string) error {
			if failNext {
				failNext = false
				return errors.New("board locked")
			}
			written = append(written, status)
			return nil
		},
		Implementer: func() string { return "Weaver" },
	}

	seam := newCommitStatusSeam(deps)
	steps := []struct {
		producer, state string
		fail            bool
	}{
		{"Plan-Write", "running", false},
		{"Plan-Write", "running", false},
		{"Plan-Review", "running", true},
		{"Plan-Review", "running", false},
		{loomshed.NameWeave, "running", false},
		{"PR-Gate", "awaiting", false},
		{"Finalize", "running", false},
		{"Finalize", "paused", false},
		{"Friction-Reflect", "done", false},
	}
	for _, st := range steps {
		failNext = st.fail
		if err := seam(st.producer, st.state); err != nil {
			t.Fatalf("seam(%q, %q) = %v; want nil", st.producer, st.state, err)
		}
	}

	want := []string{"running · Plan-Write", "running · Plan-Review", "running · Weave · Weaver", "halted · PR-Gate", "landing · Finalize", "paused · Finalize"}
	if !reflect.DeepEqual(written, want) {
		t.Errorf("board writes = %q; want %q", written, want)
	}
	if commits != len(steps) {
		t.Errorf("commits = %d; want %d", commits, len(steps))
	}
	if starts != len(steps) {
		t.Errorf("pusher starts = %d; want %d -- one per committed transition", starts, len(steps))
	}
}

// TestSkipAfterFamilyFiling asserts a raddle run's board status write goes through only while its filing mark is absent.
// A failed read of the mark writes nothing and returns the failure.
func TestSkipAfterFamilyFiling(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	readFailure := errors.New("stat failed")
	tests := []struct {
		name        string
		marked      bool
		markErr     error
		wantWritten []string
	}{
		{"UnmarkedWrites", false, nil, []string{"running · Raddle-File"}},
		{"MarkedWritesNothing", true, nil, nil},
		{"UnreadableMarkWritesNothing", false, readFailure, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var written []string
			set := skipAfterFamilyFiling(
				func() (bool, error) { return tt.marked, tt.markErr },
				func(status string) error { written = append(written, status); return nil },
			)

			err := set("running · Raddle-File")

			if !errors.Is(err, tt.markErr) {
				t.Errorf("SetBoardStatus() error = %v; want %v", err, tt.markErr)
			}
			if !reflect.DeepEqual(written, tt.wantWritten) {
				t.Errorf("board writes = %q; want %q", written, tt.wantWritten)
			}
		})
	}
}

// TestNewCommitStatusSeam_Finish asserts a finished run calls the seam's Finish after the run status it last wrote.
// It retries a failed Finish at the next finished transition and calls it no more once it succeeded.
func TestNewCommitStatusSeam_Finish(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	var written []string
	failNext := true
	seam := newCommitStatusSeam(commitStatusDeps{
		MergeActive: func() (bool, error) { return false, nil },
		Commit:      func(string) (bool, error) { return false, nil },
		StartPush:   func() bool { return true },
		SetBoardStatus: func(status string) error {
			written = append(written, status)
			return nil
		},
		Finish: func() error {
			if failNext {
				failNext = false
				written = append(written, "finish failed")
				return errors.New("board locked")
			}
			written = append(written, "finish")
			return nil
		},
	})
	for _, state := range []string{"running", "done", "done", "done"} {
		if err := seam("Discussion-Bouncer", state); err != nil {
			t.Fatalf("seam(Discussion-Bouncer, %q) = %v; want nil", state, err)
		}
	}

	want := []string{"running · Discussion-Bouncer", "finish failed", "finish"}
	if !reflect.DeepEqual(written, want) {
		t.Errorf("board writes = %q; want %q", written, want)
	}
}

// TestStatusCommitPathspec asserts the pathspec always names the run's status file.
// It names the reviews, loom durable and drive-reports directories only when each holds a file at any depth.
// Empty directories, segment directories and subdirectories would make the commit's pathspec match nothing and fail.
// An archive sibling alone still counts.
//
//testtiming:keep pins the status commit pathspec naming the status file always and the reviews, loom durable and drive-reports directories only once they hold a file; the covering integration test commits one fixed layout
func TestStatusCommitPathspec(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	writeFile := func(t *testing.T, path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name        string
		setup       func(t *testing.T, loc *lymcwd.Location)
		wantReviews bool
		wantLoom    bool
		wantDrive   bool
		wantArbiter bool
		wantTackler bool
		wantSettle  bool
		// wantStop is whether the driver's stop record joins the pathspec.
		wantStop  bool
		wantUsage bool
		wantKept  bool
		// wantPullRequest is whether the pull request record joins the pathspec.
		wantPullRequest bool
	}{
		{
			name: "pull request record",
			setup: func(t *testing.T, loc *lymcwd.Location) {
				writeFile(t, shedrun.PullRequestRecord(loc, shedrun.SelfRunID), "{}\n")
			},
			wantPullRequest: true,
		},
		{
			name: "usage file",
			setup: func(t *testing.T, loc *lymcwd.Location) {
				writeFile(t, filepath.Join(shedrun.UsageDir(loc), "session-s1.json"), "{}\n")
			},
			wantUsage: true,
		},
		{
			name: "empty usage directory",
			setup: func(t *testing.T, loc *lymcwd.Location) {
				if err := os.MkdirAll(shedrun.UsageDir(loc), 0o755); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "kept file",
			setup: func(t *testing.T, loc *lymcwd.Location) {
				writeFile(t, filepath.Join(shedrun.KeptDir(loc), "asks", "asks.json"), "{}\n")
			},
			wantKept: true,
		},
		{
			name: "settle records",
			setup: func(t *testing.T, loc *lymcwd.Location) {
				writeFile(t, shedrun.SettleRecords(loc, shedrun.SelfRunID), "{}\n")
			},
			wantSettle: true,
		},
		{
			name: "settle records and the stop record",
			setup: func(t *testing.T, loc *lymcwd.Location) {
				writeFile(t, shedrun.SettleRecords(loc, shedrun.SelfRunID), "{}\n")
				writeFile(t, shedrun.StopRecordFile(loc, shedrun.SelfRunID), "{}\n")
			},
			wantSettle: true,
			wantStop:   true,
		},
		{
			name: "arbiter directory holding only an empty attempt directory",
			setup: func(t *testing.T, loc *lymcwd.Location) {
				if err := os.MkdirAll(shedrun.ArbiterAttemptDir(loc, shedrun.SelfRunID, 1), 0o755); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "arbiter attempt file",
			setup: func(t *testing.T, loc *lymcwd.Location) {
				writeFile(t, filepath.Join(shedrun.ArbiterAttemptDir(loc, shedrun.SelfRunID, 1), "attempt.json"), "{}\n")
			},
			wantArbiter: true,
		},
		{
			name: "tackler directory holding only an empty attempt directory",
			setup: func(t *testing.T, loc *lymcwd.Location) {
				if err := os.MkdirAll(shedrun.TacklerAttemptDir(loc, shedrun.SelfRunID, 1), 0o755); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "tackler attempt file",
			setup: func(t *testing.T, loc *lymcwd.Location) {
				writeFile(t, filepath.Join(shedrun.TacklerAttemptDir(loc, shedrun.SelfRunID, 1), "attempt.json"), "{}\n")
			},
			wantTackler: true,
		},
		{name: "nothing on disk", setup: func(t *testing.T, loc *lymcwd.Location) {}},
		{
			name: "only empty segment directories",
			setup: func(t *testing.T, loc *lymcwd.Location) {
				if err := os.MkdirAll(filepath.Join(loomengine.LoomReviewsDir(loc), "plan"), 0o755); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "file in a segment directory",
			setup: func(t *testing.T, loc *lymcwd.Location) {
				writeFile(t, filepath.Join(loomengine.LoomReviewsDir(loc), "plan", "round-1-review.md"), "x\n")
			},
			wantReviews: true,
		},
		{
			name: "regular file at the reviews path",
			setup: func(t *testing.T, loc *lymcwd.Location) {
				writeFile(t, loomengine.LoomReviewsDir(loc), "x\n")
			},
		},
		{
			name: "empty directories",
			setup: func(t *testing.T, loc *lymcwd.Location) {
				for _, d := range []string{loomengine.LoomDurableDir(loc), shedrun.DriveReportsDir(loc, shedrun.SelfRunID)} {
					if err := os.MkdirAll(d, 0o755); err != nil {
						t.Fatal(err)
					}
				}
			},
		},
		{
			name: "only empty subdirectories",
			setup: func(t *testing.T, loc *lymcwd.Location) {
				for _, d := range []string{loomengine.LoomFrictionDir(loc), filepath.Join(shedrun.DriveReportsDir(loc, shedrun.SelfRunID), "sub")} {
					if err := os.MkdirAll(d, 0o755); err != nil {
						t.Fatal(err)
					}
				}
			},
		},
		{
			name: "friction note",
			setup: func(t *testing.T, loc *lymcwd.Location) {
				writeFile(t, filepath.Join(loomengine.LoomFrictionDir(loc), "note.md"), "x\n")
			},
			wantLoom: true,
		},
		{
			name: "only an archive sibling",
			setup: func(t *testing.T, loc *lymcwd.Location) {
				writeFile(t, filepath.Join(loomengine.LoomDurableDir(loc), "friction-20260101T000000", "note.md"), "x\n")
			},
			wantLoom: true,
		},
		{
			name: "drive report",
			setup: func(t *testing.T, loc *lymcwd.Location) {
				writeFile(t, filepath.Join(shedrun.DriveReportsDir(loc, shedrun.SelfRunID), "report.md"), "x\n")
			},
			wantDrive: true,
		},
		{
			name: "friction note and drive report",
			setup: func(t *testing.T, loc *lymcwd.Location) {
				writeFile(t, filepath.Join(loomengine.LoomFrictionDir(loc), "note.md"), "x\n")
				writeFile(t, filepath.Join(shedrun.DriveReportsDir(loc, shedrun.SelfRunID), "report.md"), "x\n")
			},
			wantLoom:  true,
			wantDrive: true,
		},
		{
			name:        "rework round, review file and drive report",
			setup:       reworkRoundSetup(writeFile, `{"first_card":3,"class":"exempt"}`),
			wantReviews: true,
			wantLoom:    true,
			wantDrive:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			location := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "pair", AnchorRel: "."}
			tt.setup(t, location)
			want := []string{selfStatusRel(location)}
			if tt.wantReviews {
				want = append(want, loomengine.LoomReviewsDirRel())
			}
			if tt.wantLoom {
				want = append(want, loomengine.LoomDurableDirRel())
			}
			if tt.wantDrive {
				want = append(want, shedrun.DriveReportsRel(location, shedrun.SelfRunID))
			}
			if tt.wantArbiter {
				want = append(want, shedrun.ArbiterRel(location, shedrun.SelfRunID))
			}
			if tt.wantTackler {
				want = append(want, shedrun.TacklerRel(location, shedrun.SelfRunID))
			}
			if tt.wantSettle {
				want = append(want, shedrun.SettleRecordsRel(location, shedrun.SelfRunID))
			}
			if tt.wantStop {
				want = append(want, shedrun.StopRecordRel(location, shedrun.SelfRunID))
			}
			if tt.wantUsage {
				want = append(want, shedrun.UsageDirRel())
			}
			if tt.wantKept {
				want = append(want, shedrun.KeptDirRel())
			}
			if tt.wantPullRequest {
				want = append(want, shedrun.PullRequestRecordRel(location, shedrun.SelfRunID))
			}
			got := statusCommitPathspec(location, shedrun.SelfRunID)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("statusCommitPathspec() = %v; want %v", got, want)
			}
		})
	}
}

// reworkRoundSetup returns a setup that writes a rework round record, a review file and a drive report.
func reworkRoundSetup(writeFile func(t *testing.T, path, content string), record string) func(t *testing.T, loc *lymcwd.Location) {
	return func(t *testing.T, loc *lymcwd.Location) {
		writeFile(t, filepath.Join(loomengine.LoomReworkDir(loc), "round-1", "record.json"), record)
		writeFile(t, filepath.Join(loomengine.LoomReviewsDir(loc), "plan", "round-1-review.md"), "x\n")
		writeFile(t, filepath.Join(shedrun.DriveReportsDir(loc, shedrun.SelfRunID), "report.md"), "x\n")
	}
}

// TestPlanCommitPathspec asserts the plan commit always names the plan directory.
// It adds each implementer's durable directory only when it holds a file.
// Plan-Write's rotation archiving a run record under the plan also adds it.
// The moved-from deletions and the archive then land in one commit.
// An empty or absent directory would make the pathspec match nothing and fail.
func TestPlanCommitPathspec(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	writeFile := func(t *testing.T, path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	tests := []struct {
		name        string
		setup       func(t *testing.T, anchorPath string)
		tracked     bool
		trackedErr  error
		wantWebster bool
		// weaverTracked answers whether git tracks a path under weaver's directory.
		weaverTracked bool
		wantWeaver    bool
		// wantAmendment marks a row whose setup writes the plan amendment record.
		wantAmendment bool
	}{
		{name: "no webster directory", setup: func(t *testing.T, anchorPath string) {}},
		{
			name: "amendment record present",
			setup: func(t *testing.T, anchorPath string) {
				writeFile(t, filepath.Join(anchorPath, loomengine.LoomAmendmentRecordRel()))
			},
			wantAmendment: true,
		},
		{
			name: "empty webster and archive directories",
			setup: func(t *testing.T, anchorPath string) {
				for _, d := range []string{websterengine.Dir(anchorPath), filepath.Join(planparser.PlanDir(anchorPath), planparser.ArchiveDirName("20260101T000000Z", ""), "webster")} {
					if err := os.MkdirAll(d, 0o755); err != nil {
						t.Fatal(err)
					}
				}
			},
		},
		{
			name: "webster directory holding a file",
			setup: func(t *testing.T, anchorPath string) {
				writeFile(t, filepath.Join(websterengine.Dir(anchorPath), "state.json"))
			},
			wantWebster: true,
		},
		{
			name: "record moved into the archive with the deletions still pending",
			setup: func(t *testing.T, anchorPath string) {
				writeFile(t, filepath.Join(planparser.PlanDir(anchorPath), planparser.ArchiveDirName("20260101T000000Z", ""), "webster", "state.json"))
			},
			tracked:     true,
			wantWebster: true,
		},
		{
			name: "archived record with the deletions already committed and nothing tracked",
			setup: func(t *testing.T, anchorPath string) {
				writeFile(t, filepath.Join(planparser.PlanDir(anchorPath), planparser.ArchiveDirName("20260101T000000Z", ""), "webster", "state.json"))
			},
		},
		{
			name:        "tracked check failing keeps the path",
			setup:       func(t *testing.T, anchorPath string) {},
			trackedErr:  errors.New("git failed"),
			wantWebster: true,
		},
		{
			name: "weaver directory holding a file",
			setup: func(t *testing.T, anchorPath string) {
				writeFile(t, filepath.Join(weaverengine.Dir(anchorPath), "state.json"))
			},
			wantWeaver: true,
		},
		{
			name:          "weaver directory tracked and emptied by an archive",
			setup:         func(t *testing.T, anchorPath string) {},
			weaverTracked: true,
			wantWeaver:    true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			location := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "pair", AnchorRel: "."}
			tt.setup(t, location.AnchorPath())
			want := []string{planparser.PlanDirRel()}
			if tt.wantWebster {
				want = append(want, websterengine.DirRel())
			}
			if tt.wantWeaver {
				want = append(want, weaverengine.DirRel())
			}
			if tt.wantAmendment {
				want = append(want, loomengine.LoomAmendmentRecordRel())
			}
			// The tracked answer is each implementer directory's alone: the amendment record is untracked in every row.
			tracked := func(rel string) (bool, error) {
				switch rel {
				case websterengine.DirRel():
					return tt.tracked, tt.trackedErr
				case weaverengine.DirRel():
					return tt.weaverTracked, nil
				}
				return false, nil
			}
			if got := planCommitPathspecWith(location, tracked); !reflect.DeepEqual(got, want) {
				t.Errorf("planCommitPathspecWith() = %v; want %v", got, want)
			}
			// The Parts-Plan-Write commit stages the same paths, then the parts directory.
			wantParts := append(append([]string{}, want...), partsparser.DirRel())
			if got := partsPlanCommitPathspecWith(location, tracked); !reflect.DeepEqual(got, wantParts) {
				t.Errorf("partsPlanCommitPathspecWith() = %v; want %v", got, wantParts)
			}
		})
	}
}

// TestRemoveSettledAmendment asserts the amendment record is removed only under one condition:
// the live settle's recorded round start is after the record's latest write.
func TestRemoveSettledAmendment(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		settleWithStart = `{"subject":{"kind":"document"},"generation":1,"round":1,"settled_at":"2026-10-20T10:00:00Z","settled":true,"round_started_at":"2026-10-20T09:30:00Z"}`
		settleNoStart   = `{"subject":{"kind":"document"},"generation":1,"round":1,"settled_at":"2026-10-20T10:00:00Z","settled":true}`
	)
	before := time.Date(2026, 10, 20, 9, 0, 0, 0, time.UTC)
	after := time.Date(2026, 10, 20, 9, 45, 0, 0, time.UTC)

	tests := []struct {
		name string
		// writtenAt is the amendment record's write time; the zero time writes no record.
		writtenAt time.Time
		// raw, when set, is written as the amendment record's bytes in place of a decoded one.
		raw         string
		settle      string
		wantRemoved bool
		wantErr     bool
	}{
		{name: "no record", settle: settleWithStart},
		{name: "written before the judged round started", writtenAt: before, settle: settleWithStart, wantRemoved: true},
		{name: "written after the judged round started", writtenAt: after, settle: settleWithStart},
		{name: "settle with no recorded start", writtenAt: before, settle: settleNoStart},
		{name: "undecodable record", raw: "titles: [", settle: settleWithStart, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			amendmentPath := filepath.Join(dir, "amendment.yaml")
			planRunDir := filepath.Join(dir, "plan")
			if err := os.MkdirAll(planRunDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(planRunDir, "settle-record.json"), []byte(tt.settle), 0o644); err != nil {
				t.Fatal(err)
			}
			switch {
			case tt.raw != "":
				if err := os.WriteFile(amendmentPath, []byte(tt.raw), 0o644); err != nil {
					t.Fatal(err)
				}
			case !tt.writtenAt.IsZero():
				if err := loomshed.AppendAmendment(amendmentPath, "Keep the cache", tt.writtenAt); err != nil {
					t.Fatal(err)
				}
			}

			err := removeSettledAmendment(amendmentPath, planRunDir)

			if (err != nil) != tt.wantErr {
				t.Fatalf("removeSettledAmendment() error = %v; want error %v", err, tt.wantErr)
			}
			_, statErr := os.Stat(amendmentPath)
			recordExists := statErr == nil
			wantExists := (tt.raw != "" || !tt.writtenAt.IsZero()) && !tt.wantRemoved
			if recordExists != wantExists {
				t.Errorf("amendment record exists = %t; want %t", recordExists, wantExists)
			}
		})
	}
}

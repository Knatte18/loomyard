// agent_test.go pins the triage agent's start: its spec, its prompt, its record and the stop of an unrecorded strand.
// It also pins the updates and removal of the record, and the board's reading of it.

package triageagent_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/triageagent"
)

// shuttleFake starts every agent as one strand and records the specs it started and the strands it stopped.
type shuttleFake struct {
	started []shuttleengine.Spec
	stopped []string
	// afterStart, when set, runs inside each start, after the strand is up.
	afterStart func()
}

func (f *shuttleFake) EngineName(shuttleengine.ModelChoice) (string, error) { return "claude", nil }

func (f *shuttleFake) StartNamed(spec shuttleengine.Spec) (string, string, error) {
	f.started = append(f.started, spec)
	if f.afterStart != nil {
		f.afterStart()
	}
	return "strand-1", "ly:triage", nil
}

func (f *shuttleFake) StopStrand(guid string) error {
	f.stopped = append(f.stopped, guid)
	return nil
}

func TestStart(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	root := t.TempDir()
	stencils := filepath.Join(root, "stencils")
	stencilkit.SeedInto(t, stencils)
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	request := triageagent.StartRequest{
		RecordPath: filepath.Join(root, "beam", "triage.json"), AttemptsDir: filepath.Join(root, "beam", "triage-agent"),
		StencilsDir: stencils, Parent: "ly:orch", Model: shuttleengine.ModelChoice{Engine: "claude"}, Timeout: 20 * time.Minute,
		Starter: "operator", Level: stopclass.LevelOn, Releases: true, Now: now, New: []string{"beta"}, Due: []string{"alpha"},
		Notes: []triageagent.Note{
			{Slug: "beta", Handle: "B2", Created: now.Add(-time.Hour), Labels: []string{"bug", "board"}, TriageTypes: []string{"bug"},
				ModuleLabels: []string{"board"}, YieldingTasks: []string{"polish"}},
			{Slug: "alpha", Handle: "B1", Created: now.Add(-2 * time.Hour), Labels: []string{"enhancement", "board"}, TriageTypes: []string{"enhancement"},
				ModuleLabels: []string{"board"}, ModuleWaits: []string{"running-task"}},
		},
	}
	shuttle := &shuttleFake{}

	record, err := triageagent.Start(shuttle, request)
	if err != nil {
		t.Fatalf("Start() = %v; want nil", err)
	}
	want := triageagent.Record{
		StrandGUID: "strand-1", Strand: "ly:triage", Starter: "operator", Level: stopclass.LevelOn, Listing: []string{"beta", "alpha"},
		New: []string{"beta"}, Due: []string{"alpha"}, Dir: filepath.Join(request.AttemptsDir, "20261202T120000Z"), Started: now,
		Deadline: now.Add(20 * time.Minute), Releases: true,
		Waits: map[string]string{"alpha": ", waits on `running-task`, the task made from `beta`", "beta": ", to be waited on by `polish`"},
	}
	if diff := cmp.Diff(want, record); diff != "" {
		t.Errorf("Start() record mismatch (-want +got):\n%s", diff)
	}
	stored, found, err := triageagent.ReadRecord(request.RecordPath)
	if err != nil || !found {
		t.Fatalf("ReadRecord() = found %t, %v; want the record", found, err)
	}
	if diff := cmp.Diff(want, stored); diff != "" {
		t.Errorf("ReadRecord() mismatch (-want +got):\n%s", diff)
	}
	// A record an earlier build wrote under its name for a level reads under the current name.
	earlier := filepath.Join(root, "earlier.json")
	if err := os.WriteFile(earlier, []byte(`{"level":"full"}`), 0o644); err != nil {
		t.Fatalf("WriteFile(an earlier build's record) = %v; want nil", err)
	}
	if got, _, err := triageagent.ReadRecord(earlier); err != nil || got.Level != stopclass.LevelOn {
		t.Errorf("ReadRecord(an earlier build's record) = level %q, %v; want %q", got.Level, err, stopclass.LevelOn)
	}
	if info, err := os.Stat(record.Dir); err != nil || !info.IsDir() {
		t.Errorf("the attempt directory %s: %v; want it made", record.Dir, err)
	}
	if len(shuttle.started) != 1 {
		t.Fatalf("starts = %d; want 1", len(shuttle.started))
	}
	spec := shuttle.started[0]
	if spec.Role != triageagent.Role || spec.ConfigRole != agentconfig.RoleTriage || spec.ContextCap != 0 || spec.Timeout != 20*time.Minute ||
		!slices.Equal(spec.OutputFiles, []string{record.ReportPath()}) {
		t.Errorf("spec role %q, config role %q, context cap %d, timeout %v, outputs %q; want the triage role, no cap, 20m and the report",
			spec.Role, spec.ConfigRole, spec.ContextCap, spec.Timeout, spec.OutputFiles)
	}
	// alpha is the older note, so it is listed first, but it waits on the task made from beta, a bug.
	items := "- B1 `alpha` (board) 2h old due, waits on `running-task`, the task made from `beta`\n" +
		"- B2 `beta` (board) 1h old new, to be waited on by `polish`"
	if !strings.Contains(spec.Prompt, items) || !strings.Contains(spec.Prompt, triageagent.ReleaseWrite) || !strings.Contains(spec.Prompt, record.ReportPath()) {
		t.Errorf("prompt = %q; want the items %q, the release write and the report path", spec.Prompt, items)
	}

	t.Run("ARecordThatDoesNotWriteAfterTheLaunchStopsTheStrand", func(t *testing.T) {
		t.Parallel()
		failing := request
		failing.RecordPath = filepath.Join(root, "unwritable", "triage.json")
		failing.AttemptsDir = filepath.Join(root, "unwritable", "triage-agent")
		// A directory at the record's path fails the write that follows the launch.
		shuttle := &shuttleFake{afterStart: func() {
			if err := os.Mkdir(failing.RecordPath, 0o755); err != nil {
				t.Errorf("Mkdir(%s) = %v; want nil", failing.RecordPath, err)
			}
		}}

		_, err := triageagent.Start(shuttle, failing)

		if err == nil || !slices.Equal(shuttle.stopped, []string{"strand-1"}) {
			t.Errorf("Start() = %v, strands stopped %q; want an error and strand-1 stopped", err, shuttle.stopped)
		}
	})

	t.Run("TheConcludersWritesAndTheBoardsReading", func(t *testing.T) {
		if err := triageagent.Update(request.RecordPath, "another-strand", func(r *triageagent.Record) { r.Ended = true }); err != nil {
			t.Fatalf("Update(another strand) = %v; want nil", err)
		}
		listing, _, _ := triageagent.BoardListing(request.RecordPath)()
		if listing.Ended {
			t.Error("an update for another strand marked the record ended; want it untouched")
		}
		mark := func(r *triageagent.Record) {
			r.Ended, r.HandOn, r.Mailed = true, "the triage agent wrote no report by its deadline", true
		}
		if err := triageagent.Update(request.RecordPath, "strand-1", mark); err != nil {
			t.Fatalf("Update(strand-1) = %v; want nil", err)
		}
		listing, found, err := triageagent.BoardListing(request.RecordPath)()
		if err != nil || !found || !listing.Ended || listing.Strand != "ly:triage" || !listing.Releases || !slices.Equal(listing.Listing, []string{"beta", "alpha"}) {
			t.Errorf("the board's reading = %+v (found %t, %v); want ly:triage ended, releasing, listing beta and alpha", listing, found, err)
		}
		if err := triageagent.Remove(request.RecordPath); err != nil {
			t.Fatalf("Remove() = %v; want nil", err)
		}
		if _, found, err := triageagent.ReadRecord(request.RecordPath); err != nil || found {
			t.Errorf("ReadRecord() after Remove = found %t, %v; want none", found, err)
		}
		if err := triageagent.Update(request.RecordPath, "strand-1", mark); err != nil {
			t.Errorf("Update() with no record = %v; want nil", err)
		}
		if _, found, _ := triageagent.ReadRecord(request.RecordPath); found {
			t.Error("an update with no record wrote one; want none")
		}
	})
}

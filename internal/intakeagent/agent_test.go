// agent_test.go pins the intake agent's start, record, deadline and conclusion.
// It runs over a real shuttle runner, whose engine and reed are the shuttlefake kit's, and a temp record.

package intakeagent_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// kitEngineName is the engine name the test runner registers its fake engine under.
// The seeded stencils hold a copy for that name.
const kitEngineName = "claude"

// shuttleKit is the intake agent's shuttle over a real runner, with the fake engine and reed the runner drives.
type shuttleKit struct {
	shuttle *intakeagent.Shuttle
	engine  *shuttlefake.Engine
	reed    *shuttlefake.Reed
}

func newShuttleKit(t *testing.T) shuttleKit {
	t.Helper()
	dir := t.TempDir()
	engine := &shuttlefake.Engine{}
	reed := &shuttlefake.Reed{Shortname: "ly"}
	engines := shuttleengine.NewEngineSet(kitEngineName, map[string]shuttleengine.Engine{kitEngineName: engine})
	runner := shuttleengine.NewRunner(reed, engines, dir, dir,
		shuttleengine.Config{RunDir: t.TempDir(), RunTimeoutMin: 60, StartupTimeoutS: 30, Agents: shuttlefake.Agents(t)})
	return shuttleKit{shuttle: intakeagent.NewShuttle(runner, reed), engine: engine, reed: reed}
}

// startHarness holds a seeded stencils directory and a record path in a temp hub.
type startHarness struct {
	stencils   string
	recordPath string
	reportDir  string
	now        time.Time
}

func newStartHarness(t *testing.T) startHarness {
	t.Helper()
	stencils := filepath.Join(t.TempDir(), "stencils")
	stencilkit.SeedInto(t, stencils)
	beamDir := t.TempDir()
	return startHarness{
		stencils:   stencils,
		recordPath: filepath.Join(beamDir, "intake.json"),
		reportDir:  filepath.Join(beamDir, "intake"),
		now:        time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC),
	}
}

func (h startHarness) request(issues ...intakeagent.ListedIssue) intakeagent.StartRequest {
	return intakeagent.StartRequest{
		RecordPath: h.recordPath, ReportDir: h.reportDir, StencilsDir: h.stencils, Parent: "ly:orch",
		Model: shuttleengine.ModelChoice{Engine: kitEngineName, Model: "sonnet"}, Starter: "operator", Issues: issues, Now: h.now,
	}
}

// TestStart_LaunchesTheAgentAndRecordsIt pins the launch spec and the prompt's filled markers.
// It pins the record written too.
func TestStart_LaunchesTheAgentAndRecordsIt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	h := newStartHarness(t)
	kit := newShuttleKit(t)
	issues := []intakeagent.ListedIssue{{Number: 12}, {Number: 14, Untrusted: true}}

	record, err := intakeagent.Start(kit.shuttle, h.request(issues...))
	if err != nil {
		t.Fatalf("Start() error = %v; want nil", err)
	}

	if !intakeagent.IsStrand(record.AgentName) {
		t.Errorf("record.AgentName = %q; want a name of the intake role", record.AgentName)
	}
	wantReport := filepath.Join(h.reportDir, "20261202T120000Z.md")
	want := intakeagent.Record{StrandGUID: "fake-guid-1", AgentName: record.AgentName, StartedAt: h.now, ReportPath: wantReport, Starter: "operator", Issues: issues}
	if !reflect.DeepEqual(record, want) {
		t.Errorf("Start() = %+v; want %+v", record, want)
	}
	stored, found, err := intakeagent.ReadRecord(h.recordPath)
	if err != nil || !found || !reflect.DeepEqual(stored, want) {
		t.Errorf("ReadRecord() = %+v, %v, %v; want %+v", stored, found, err, want)
	}
	if kit.engine.PrepareCalls != 1 {
		t.Fatalf("prepared %d agents; want 1", kit.engine.PrepareCalls)
	}
	spec := kit.engine.LastSpec
	if spec.Role != intakeagent.Role || spec.ConfigRole != agentconfig.RoleIntake || spec.Timeout != intakeagent.Timeout ||
		!reflect.DeepEqual(spec.OutputFiles, []string{wantReport}) {
		t.Errorf("spec = role %q, config role %q, timeout %s, outputs %v; want the intake role, its timeout and the report",
			spec.Role, spec.ConfigRole, spec.Timeout, spec.OutputFiles)
	}
	for _, fragment := range []string{"- #12\n- waiting for the operator's vetting: #14", wantReport, "ly:orch"} {
		if !strings.Contains(kit.engine.LastPrompt, fragment) {
			t.Errorf("prompt lacks %q", fragment)
		}
	}
}

// TestStart_RefusesWhileTheRecordNamesALiveStrand pins the one-agent rule: a live strand refuses, a gone one is replaced.
func TestStart_RefusesWhileTheRecordNamesALiveStrand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name            string
		live            bool
		wantPrepareCall int
	}{
		{name: "LiveStrandRefuses", live: true, wantPrepareCall: 1},
		{name: "GoneStrandIsReplaced", wantPrepareCall: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newStartHarness(t)
			kit := newShuttleKit(t)
			first, err := intakeagent.Start(kit.shuttle, h.request(intakeagent.ListedIssue{Number: 1}))
			if err != nil {
				t.Fatalf("first Start() error = %v", err)
			}
			if !tt.live {
				kit.reed.Strands = nil
			}

			_, err = intakeagent.Start(kit.shuttle, h.request(intakeagent.ListedIssue{Number: 2}))

			if kit.engine.PrepareCalls != tt.wantPrepareCall {
				t.Errorf("second Start() prepared %d agents in all; want %d", kit.engine.PrepareCalls, tt.wantPrepareCall)
			}
			if tt.live && (err == nil || !strings.Contains(err.Error(), first.AgentName) || !strings.Contains(err.Error(), "way forward")) {
				t.Errorf("second Start() error = %v; want a refusal naming the live strand and its way forward", err)
			}
			if !tt.live && err != nil {
				t.Errorf("second Start() error = %v; want nil", err)
			}
		})
	}
}

// TestRecordVerdicts_SetsAndKeepsUntrusted pins that a verdict write sets a listed issue untrusted and never clears it.
// It also pins that the write ignores an unlisted issue and is refused for a strand the record does not name.
func TestRecordVerdicts_SetsAndKeepsUntrusted(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	h := newStartHarness(t)
	record, err := intakeagent.Start(newShuttleKit(t).shuttle, h.request(intakeagent.ListedIssue{Number: 1}, intakeagent.ListedIssue{Number: 2}))
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	for _, verdicts := range []map[int]bool{{1: true, 9: true}, {1: false, 2: false}} {
		if err := intakeagent.RecordVerdicts(h.recordPath, record.AgentName, verdicts); err != nil {
			t.Fatalf("RecordVerdicts(%v) error = %v", verdicts, err)
		}
	}
	err = intakeagent.RecordVerdicts(h.recordPath, record.AgentName+"-2", map[int]bool{2: true})

	if !errors.Is(err, intakeagent.ErrNotNamed) {
		t.Errorf("RecordVerdicts from another strand error = %v; want ErrNotNamed", err)
	}
	stored, _, err := intakeagent.ReadRecord(h.recordPath)
	if err != nil {
		t.Fatalf("ReadRecord() error = %v", err)
	}
	if want := map[int]bool{1: true, 2: false}; !reflect.DeepEqual(stored.Untrusted(), want) {
		t.Errorf("verdicts = %v; want %v", stored.Untrusted(), want)
	}
}

// TestConclude_StopsReadsAndClears pins the conclusion: the strand stops, the report is read and the record is gone.
// The deadline is the time limit after the start, since the run recorded no wait at a usage limit.
func TestConclude_StopsReadsAndClears(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		report   *string
		wantDone bool
	}{
		{name: "FinishedReport", report: new("#1 note-a bug\ndone\n"), wantDone: true},
		{name: "UnfinishedReport", report: new("#1 note-a bug\n")},
		{name: "NoReport"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newStartHarness(t)
			kit := newShuttleKit(t)
			record, err := intakeagent.Start(kit.shuttle, h.request(intakeagent.ListedIssue{Number: 1}))
			if err != nil {
				t.Fatalf("Start() error = %v", err)
			}
			if tt.report != nil {
				if err := os.WriteFile(record.ReportPath, []byte(*tt.report), 0o644); err != nil {
					t.Fatalf("write report: %v", err)
				}
			}
			deadline, err := intakeagent.Deadline(kit.shuttle, record, h.now.Add(time.Hour))
			if want := h.now.Add(30 * time.Minute); err != nil || !deadline.Equal(want) {
				t.Errorf("Deadline() = %s, %v; want %s", deadline, err, want)
			}

			conclusion, found, err := intakeagent.Conclude(kit.shuttle, h.recordPath)

			if err != nil || !found {
				t.Fatalf("Conclude() = %v, %v; want a found record", found, err)
			}
			if conclusion.Done != tt.wantDone || conclusion.Record.StrandGUID != record.StrandGUID {
				t.Errorf("Conclude() = %+v; want done %v for strand %s", conclusion, tt.wantDone, record.StrandGUID)
			}
			if !reflect.DeepEqual(kit.reed.RemovedGUIDs, []string{record.StrandGUID}) {
				t.Errorf("removed strands %v; want [%s]", kit.reed.RemovedGUIDs, record.StrandGUID)
			}
			if _, found, err := intakeagent.ReadRecord(h.recordPath); found || err != nil {
				t.Errorf("ReadRecord() after Conclude = %v, %v; want no record", found, err)
			}
			if _, found, err := intakeagent.Conclude(kit.shuttle, h.recordPath); found || err != nil {
				t.Errorf("second Conclude() = %v, %v; want no record", found, err)
			}
		})
	}
}

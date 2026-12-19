// rig_test.go is the shared rig of the intake verb flow: the boards a verb writes, over a temp dir,
// and the intake agent's strand with the record its own start writes.
// That start runs over a real shuttle runner with the shuttlefake kit's engine and reed.

package boardcli

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
)

// testShuttleEngine is the engine name the test runner registers its fake engine under.
// The seeded stencils hold a copy for that name.
const testShuttleEngine = "claude"

// newIntakeBoard returns a Board over a temp dir with a configured vocabulary and its board.json path.
func newIntakeBoard(t *testing.T) (*boardengine.Board, string) {
	t.Helper()
	dir := t.TempDir()
	cfg := boardengine.Config{
		Path: dir, Readme: "Home.md", DesignPrefix: "proposal-",
		Types: []boardengine.Label{{Name: "bug"}, {Name: "enhancement"}}, Labels: []boardengine.Label{{Name: "undecided"}}, SkipGit: true,
	}
	return boardengine.New(cfg), filepath.Join(dir, "board.json")
}

// newTestShuttle returns the intake agent's shuttle over a real runner driven by the shuttlefake kit's engine and reed.
func newTestShuttle(t *testing.T) *intakeagent.Shuttle {
	t.Helper()
	dir := t.TempDir()
	reed := &shuttlefake.Reed{Shortname: "ly"}
	engines := shuttleengine.NewEngineSet(testShuttleEngine, map[string]shuttleengine.Engine{testShuttleEngine: &shuttlefake.Engine{}})
	runner := shuttleengine.NewRunner(reed, engines, dir, dir,
		shuttleengine.Config{RunDir: t.TempDir(), RunTimeoutMin: 60, StartupTimeoutS: 30, Agents: shuttlefake.Agents(t)})
	return intakeagent.NewShuttle(runner, reed)
}

// newIntakeStrand starts the intake agent's record over issues, all trusted at the start.
// It returns the caller for the strand the start named with the record's directory.
func newIntakeStrand(t *testing.T, issues ...int) (intakeCaller, string) {
	t.Helper()
	stencils := filepath.Join(t.TempDir(), "stencils")
	stencilkit.SeedInto(t, stencils)
	beamDir := t.TempDir()
	recordPath := filepath.Join(beamDir, "intake.json")
	var listing []intakeagent.ListedIssue
	for _, number := range issues {
		listing = append(listing, intakeagent.ListedIssue{Number: number})
	}
	record, err := intakeagent.Start(newTestShuttle(t), intakeagent.StartRequest{
		RecordPath: recordPath, ReportDir: filepath.Join(beamDir, "intake"), StencilsDir: stencils,
		Model:   shuttleengine.ModelChoice{Engine: testShuttleEngine, Model: "sonnet"},
		Starter: "operator", Issues: listing, Now: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("start the intake record: %v", err)
	}
	return intakeCaller{strandName: record.AgentName, recordPath: recordPath}, beamDir
}

// newStrandBoard returns a board that writes as the intake strand of caller, judged against its record.
// It also returns the board's board.json path.
func newStrandBoard(t *testing.T, caller intakeCaller) (*boardengine.Board, string) {
	t.Helper()
	dir := t.TempDir()
	cfg := boardengine.Config{
		Path: dir, Readme: "Home.md", DesignPrefix: "proposal-",
		Types: []boardengine.Label{{Name: "bug"}, {Name: "enhancement"}}, Labels: []boardengine.Label{{Name: "undecided"}}, SkipGit: true,
		StrandName:    caller.strandName,
		IntakeListing: intakeagent.BoardListing(caller.recordPath),
	}
	return boardengine.New(cfg), filepath.Join(dir, "board.json")
}

// verdicts reads the trust verdicts the intake record of caller holds.
func verdicts(t *testing.T, caller intakeCaller) map[int]bool {
	t.Helper()
	record, _, err := intakeagent.ReadRecord(caller.recordPath)
	if err != nil {
		t.Fatalf("read the intake record: %v", err)
	}
	return record.Untrusted()
}

// issueNumbers returns the number of each issue a list envelope prints.
func issueNumbers(envelope map[string]any) []float64 {
	var numbers []float64
	issues, _ := envelope["issues"].([]any)
	for _, issue := range issues {
		numbers = append(numbers, issue.(map[string]any)["number"].(float64))
	}
	return numbers
}

// fixture_test.go is the package's shared test rig.
// It holds decision record and plan fixtures, run state plants and runner and producer fakes.
// It also holds file helpers and the scratch git repository builder.

package loomshed

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/weaverengine"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// newScratchRepo returns a temp directory holding a git repository on main, with a test identity and one commit of a.txt.
func newScratchRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitkit.Git(t, dir, "init", "-b", "main")
	gitkit.Git(t, dir, "config", "user.email", "test@test.com")
	gitkit.Git(t, dir, "config", "user.name", "Test")
	gitkit.CommitFile(t, dir, "a.txt", "a\n", "init")
	return dir
}

// writeTestFile writes content at path, creating its directory.
func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// mustRead returns the content of path.
func mustRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// verifyLogs returns the per-run verify logs in verifyDir, so a step can tell whether a command ran.
func verifyLogs(t *testing.T, verifyDir string) []string {
	t.Helper()
	logs, err := filepath.Glob(filepath.Join(verifyDir, "verify-*.log"))
	if err != nil {
		t.Fatal(err)
	}
	return logs
}

// writeBatcherConfig writes content as <anchorPath>/_lym/config/batcher.yaml.
func writeBatcherConfig(t *testing.T, anchorPath, content string) {
	t.Helper()
	configDir := filepath.Join(anchorPath, lymdirs.LymDirName, "config")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "batcher.yaml"), []byte(content), 0o644); err != nil {
		t.Fatalf("write batcher.yaml: %v", err)
	}
}

// plantWebsterBegun writes a Webster state file holding one begun batch under anchorPath.
func plantWebsterBegun(t *testing.T, anchorPath string) {
	t.Helper()
	st := &websterengine.State{State: runplan.State{Batches: map[int]*runplan.BatchState{1: {Slug: "first"}}}}
	if err := websterengine.SaveState(websterengine.Dir(anchorPath), websterengine.ScratchDir(anchorPath), st); err != nil {
		t.Fatal(err)
	}
}

// plantWeaverBegun writes a Weaver state file holding one begun batch under anchorPath.
func plantWeaverBegun(t *testing.T, anchorPath string) {
	t.Helper()
	st := &weaverengine.State{State: runplan.State{Batches: map[int]*runplan.BatchState{1: {Slug: "first"}}}}
	if err := weaverengine.SaveState(weaverengine.Dir(anchorPath), weaverengine.ScratchDir(anchorPath), st); err != nil {
		t.Fatal(err)
	}
}

// archiveWebsterRecord archives Webster's record in place, as `lym webster reset --to start` leaves it.
func archiveWebsterRecord(t *testing.T, anchorPath string) {
	t.Helper()
	geom := websterengine.Geometry{
		WebsterDir:   websterengine.Dir(anchorPath),
		ReportsDir:   websterengine.ReportsDir(anchorPath),
		PromptsDir:   websterengine.PromptsDir(anchorPath),
		ScratchDir:   websterengine.ScratchDir(anchorPath),
		AnchorRoot:   anchorPath,
		WorktreeRoot: anchorPath,
	}
	if _, err := websterengine.ArchiveRunAfterReset(nil, geom, nil); err != nil {
		t.Fatal(err)
	}
}

// archiveWeaverRecord moves Weaver's record out of its run directory, as `lym weaver reset` leaves it.
func archiveWeaverRecord(t *testing.T, anchorPath string) {
	t.Helper()
	geom := weaverengine.Geometry{RunDir: weaverengine.Dir(anchorPath), ScratchDir: weaverengine.ScratchDir(anchorPath)}
	if err := weaverengine.ArchiveRunRecord(geom, t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

// plantCorruptState writes unparsable bytes as the state file in runDir.
func plantCorruptState(t *testing.T, runDir string) {
	t.Helper()
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "state.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fakeWebsterRun is a shedadapters.WebsterRunner fake recording the RunDeps it was called with.
// It returns outcome, or "done" when outcome is empty.
type fakeWebsterRun struct {
	receivedDeps []websterengine.RunDeps
	outcome      string
}

func (f *fakeWebsterRun) run(deps websterengine.RunDeps, _ websterengine.RunOptions) (websterengine.RunResult, error) {
	f.receivedDeps = append(f.receivedDeps, deps)
	if f.outcome != "" {
		return websterengine.RunResult{Outcome: f.outcome}, nil
	}
	return websterengine.RunResult{Outcome: "done"}, nil
}

// fakeWeaverRun is a shedadapters.WeaverRunner fake recording the RunDeps it was called with.
type fakeWeaverRun struct {
	receivedDeps []weaverengine.RunDeps
}

func (f *fakeWeaverRun) run(deps weaverengine.RunDeps) (weaverengine.RunResult, error) {
	f.receivedDeps = append(f.receivedDeps, deps)
	return weaverengine.RunResult{Outcome: "done"}, nil
}

// planInnerProducer is a caller-settable shedengine.ShedProducer stand-in recording its call count.
type planInnerProducer struct {
	outcome shedengine.Outcome
	pointer shedengine.OutputPointer
	err     error
	calls   int
}

func (f *planInnerProducer) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	f.calls++
	return f.outcome, f.pointer, f.err
}

// planCommitRecorder is a caller-settable commit closure stand-in.
// Commit returns commitErr and records how many times it was invoked.
type planCommitRecorder struct {
	commitErr error
	calls     int
}

func (c *planCommitRecorder) Commit() error {
	c.calls++
	return c.commitErr
}

// validDecisionRecord is a complete decision record: the seven required sections in order, plus the optional eighth.
// It is a literal here rather than an export of internal/discussionparser:
// no caller outside that package needs the section list.
const validDecisionRecord = `# Decision record

## Goal

Goal text.

## Scope

Scope text.

## Decisions

Decisions text.

## Constraints

Constraints text.

## Auto-mode assumptions

Assumptions text.

## Open risks

Risks text.

## Acceptance criteria

Criteria text.

## Notes for the plan writer

Notes text.
`

func writeDiscussionFixture(t *testing.T, dir, decisionRecord, supportLog string) (decisionRecordPath, supportLogPath string) {
	t.Helper()
	decisionRecordPath = filepath.Join(dir, "decision-record.md")
	supportLogPath = filepath.Join(dir, "support-log.md")
	if decisionRecord != "" {
		if err := os.WriteFile(decisionRecordPath, []byte(decisionRecord), 0o644); err != nil {
			t.Fatalf("write decision record: %v", err)
		}
	}
	if supportLog != "" {
		if err := os.WriteFile(supportLogPath, []byte(supportLog), 0o644); err != nil {
			t.Fatalf("write support log: %v", err)
		}
	}
	return decisionRecordPath, supportLogPath
}

// seedPlanFormatFixture writes a syntactically complete, one-card plan under <anchorPath>/_lym/plan/.
// The plan is approved when approved is true.
// The sole card carries a Create group, so the path-missing check never fires whatever the worktree holds:
// a Create group's targets are exempt from on-disk existence checking.
func seedPlanFormatFixture(t *testing.T, anchorPath string, approved bool) {
	t.Helper()
	plankit.Write(t, filepath.Join(anchorPath, lymdirs.LymDirName, "plan"), firstCardPlan(approved, "none", "internal/firstcard/new.go", ""))
}

// firstCardPlan describes a one-card plan whose sole Create group targets createTarget.
// When useTarget is non-empty, the card also uses it.
func firstCardPlan(approved bool, language, createTarget, useTarget string) plankit.Plan {
	card := plankit.Card{
		Number:  1,
		Slug:    "first-card",
		Summary: "placeholder card 1",
		Groups:  []plankit.Group{{Label: "Create", Targets: []string{createTarget}}},
		Intent:  "placeholder card.",
	}
	if useTarget != "" {
		card.Uses = []string{useTarget}
	}
	return plankit.Plan{Approved: approved, Language: language, Framing: "Framing.", Cards: []plankit.Card{card}}
}

// seedPlanContextFixture writes a one-card plan under anchorPath.
// The card renames by renamePair, a complete "`old` -> `new`" line, or edits a file when renamePair is empty.
// planSection is the body of the overview's `## PATTERN changes` section, omitted when empty.
// It writes a decision record next to the plan, with recordSection as its `## PATTERN changes` body.
// When recordSection is empty, the record has no such section; when it is the literal "absent", no record is written.
// cardFence is fenced text written into the card's Intent, omitted when empty.
// The returned PlanContext names the record path and lists no rename tool.
func seedPlanContextFixture(t *testing.T, anchorPath, renamePair, planSection, recordSection, cardFence string) PlanContext {
	t.Helper()
	plan := firstCardPlan(true, "none", "internal/firstcard/new.go", "")
	if cardFence != "" {
		plan.Cards[0].Intent += "\n\n" + cardFence
	}
	if renamePair != "" {
		plan.Cards[0].Groups = []plankit.Group{{Label: "Rename", Targets: []string{renamePair}}}
		plan.Sections = append(plan.Sections, plankit.Section{Heading: "Rename mechanic", Body: "1. Run the rename tool."})
	}
	if planSection != "" {
		plan.Sections = append(plan.Sections, plankit.Section{Heading: "PATTERN changes", Body: planSection})
	}
	plankit.Write(t, filepath.Join(anchorPath, lymdirs.LymDirName, "plan"), plan)

	recordPath := filepath.Join(anchorPath, "decision-record.md")
	if recordSection != "absent" {
		record := validDecisionRecord
		if recordSection != "" {
			record += "\n## PATTERN changes\n\n" + recordSection + "\n"
		}
		if err := os.WriteFile(recordPath, []byte(record), 0o644); err != nil {
			t.Fatalf("write decision record: %v", err)
		}
	}
	return PlanContext{DecisionRecordPath: recordPath}
}

// overviewOf returns a PATTERN.md of exactly total bytes: a heading, one filler line, then entries.
// The filler sits above the entries, so a replaced bullet never swallows it as a continuation line.
func overviewOf(total int, entries ...string) string {
	const heading = "# PATTERN\n"
	tail := strings.Join(entries, "\n") + "\n"
	return heading + strings.Repeat("x", total-len(heading)-len("\n\n")-len(tail)) + "\n\n" + tail
}

// fenceOf returns lines as one fenced code block, the form a card carries a verbatim PATTERN.md entry line in.
func fenceOf(lines ...string) string {
	return "```\n" + strings.Join(lines, "\n") + "\n```"
}

// seedFormatInvalidPlanFixture writes a plan whose overview declares an unrecognized format.
// The format trips format-unrecognized whatever requireApproved is.
// The mode dimension must not change a format-invalid plan's Stuck disposition, in either mode.
func seedFormatInvalidPlanFixture(t *testing.T, anchorPath string) {
	t.Helper()

	files := plankit.Render(firstCardPlan(true, "none", "internal/firstcard/new.go", ""))
	recognized := fmt.Sprintf("format: %d\n", planparser.RecognizedFormat)
	overview := strings.Replace(string(files["00-overview.md"]), recognized, "format: 99\n", 1)
	if overview == string(files["00-overview.md"]) {
		t.Fatalf("overview does not carry %q", recognized)
	}
	files["00-overview.md"] = []byte(overview)

	planDir := filepath.Join(anchorPath, lymdirs.LymDirName, "plan")
	if err := os.MkdirAll(planDir, 0o755); err != nil {
		t.Fatalf("mkdir plan dir: %v", err)
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(planDir, name), data, 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
}

// seedGlyphPlanFixture writes a syntactically complete, one-card go plan under <anchorPath>/_lym/plan/.
// createTarget names the card's sole Create group entry.
// A non-empty useTarget adds a Uses: entry naming it,
// so a test can add a second glyph target resolved outside the Create inversion.
func seedGlyphPlanFixture(t *testing.T, anchorPath string, approved bool, createTarget, useTarget string) {
	t.Helper()
	plankit.Write(t, filepath.Join(anchorPath, lymdirs.LymDirName, "plan"), firstCardPlan(approved, "go", createTarget, useTarget))
}

// spec_test.go — tier 0 unit tests for DarnTable.
// Pure Go over an in-memory Config, a temp-dir modelspec registry and seeded stencils;
// nothing is started.

package darnengine

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// newSpecInputs returns inputs over a seeded stencils directory.
// Every required field is set and every optional one is empty.
func newSpecInputs(t *testing.T) DarnInputs {
	t.Helper()
	return DarnInputs{
		StencilsDir:     stencilkit.Seed(t),
		SpecsDir:        filepath.Join(t.TempDir(), "specs"),
		WorktreeRoot:    t.TempDir(),
		Slug:            "fix-the-thing",
		DescriptionPath: filepath.Join(t.TempDir(), "description.md"),
		DossierPath:     dossierPath,

		DecisionRecordPath: filepath.Join(t.TempDir(), "decision-record.md"),
		StopMarkerPath:     filepath.Join(t.TempDir(), "stop-marker"),

		ConditionStopMarkerPath: filepath.Join(t.TempDir(), "condition-stop-marker"),
		ProfileSwitchMarkerPath: filepath.Join(t.TempDir(), "profile-switch-marker"),
		SubagentModel:           "haiku",
		MeasureCall:             measureCall,
	}
}

// measureCall is the measuring call the inputs carry, a form no stencil spells itself.
const measureCall = "lym gate test --tier 0 -- <args>"

// newTestRegistry loads an empty-directory model registry, which still resolves the built-in aliases.
func newTestRegistry(t *testing.T) modelspec.Registry {
	t.Helper()
	reg, err := modelspec.LoadRegistry(configengine.Dirs{Anchor: t.TempDir()})
	if err != nil {
		t.Fatalf("modelspec.LoadRegistry(t.TempDir()) = _, %v; want nil error", err)
	}
	return reg
}

// leadPrompt returns the prompt of table's lead over in's stencils directory, naming parentName.
func leadPrompt(t *testing.T, in DarnInputs, parentName string, table seatengine.Table) string {
	t.Helper()
	prompts, err := seatengine.Prompts(seatengine.Geometry{
		WorktreeRoot: in.WorktreeRoot,
		AnchorPath:   in.WorktreeRoot,
		StencilsDir:  in.StencilsDir,
		// A seat naming no engine needs a default for its edit directive.
		DefaultEngine: "claude",
		ParentName:    parentName,
		Shortname:     "ly",
		Slug:          in.Slug,
	}, table)
	if err != nil {
		t.Fatalf("seatengine.Prompts() = _, %v; want nil error", err)
	}
	return prompts[""]
}

// The Step 4 lines that tell the gate rule apart.
// The writer's gate runs have the verify gate's fixer off,
// and the no-gate step has it on.
const (
	ungatedTestStep     = "3. Test with `lym gate test` after the last edit of each commit"
	ungatedSubagentGate = "tells the subagent to run no `lym gate test`: your gate run after the commit's last edit tests its package"
	gatedNoGateStep     = "3. Run no `lym gate test` yourself"
)

// The Step 4 line a gated writer on a hub that declares no test tier carries in place of the measuring call.
const noTierStep = "This hub declares no test tier, so no `lym gate test` call runs a test"

// The Step 4 lines of the rule for an entry whose deliverable is gate measurements, which both gate rules carry.
// One keeps the calls out of every subagent;
// the other names how a stopped run with no parent gets them allowed and resumes.
const (
	measureNoSubagent         = "Run them in this session: no subagent runs them."
	measureNoParentWayForward = "as the way forward `lym loom decision add` with an entry naming the calls it allows and their limits"
)

// The headings of the passages a writer's prompt carries only where they apply.
const (
	sealedExpectationHeading = "## The sealed expectation"
	bugEntryHeading          = "## A bug entry"
	profileSwitchHeading     = "## When the task needs a search or a design choice"
	testEconomyHeading       = "\n## Test economy\n"
	loosenedCheckHeading     = "\n## Loosened checks\n"
)

// The texts on a project that ran no test, in the list of a writer that runs the gate and of one whose gate has a fixer.
const (
	ungatedSkippedProject = "bar the way forward a gate line names for a project that ran no test"
	gatedSkippedProject   = "`IsTestProject` condition"
)

// measureSubagentLine is the ungated list's pointer at the rule for measurement calls.
const measureSubagentLine = "Keep here too the measurement calls"

// labelled returns a configure function that gives the inputs labels and the shipped vocabulary's types.
func labelled(labels ...string) func(in *DarnInputs) {
	return func(in *DarnInputs) {
		in.EntryLabels = labels
		in.Vocabulary = boardengine.Vocabulary{
			Types:  []string{"bug", "enhancement", "feature", "research"},
			Labels: []string{"gate", "loom"},
		}
	}
}

// The values the report passage fills for a darn.report_dir of reportDir,
// and the heading of the step the passage follows.
const (
	reportDir   = "docs/research"
	reportPath  = reportDir + "/fix-the-thing.md"
	reportIndex = reportDir + "/README.md"
	step4Marker = "## Step 4"
)

// The file a dossier run's report goes to, and a line of the study rules that both report passages carry.
const (
	dossierPath = "/pair/_lym/landing/dossier.md"
	studyRule   = "The task's body says who runs each trial program it asks for"
)

func TestDarnSpec(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cfg := Config{Writer: "opus[effort=high]", WriterTimeoutMin: 45, WriterTimeoutNoticeMin: 10}
	tests := []struct {
		name      string
		configure func(in *DarnInputs)
		// reportDir is the Config's darn.report_dir for the row;
		// empty asks for no report file.
		reportDir string
		// dossier is the Config's darn.dossier for the row.
		dossier bool
		// switchTo is the Config's darn.switch_profile_to for the row.
		switchTo     string
		parentName   string
		wantInPrompt func(in DarnInputs) []string
		// wantAfterStep4 lists values the prompt must carry after the Step 4 heading.
		wantAfterStep4  []string
		wantNotInPrompt []string
		wantNone        int
		wantNoParent    bool
		wantSkills      []string
	}{
		{
			name:      "first spawn renders the prior-work token as none",
			configure: func(in *DarnInputs) {},
			wantInPrompt: func(in DarnInputs) []string {
				return []string{"fix-the-thing", in.DescriptionPath, filepath.ToSlash(in.SpecsDir), in.DecisionRecordPath, in.StopMarkerPath, in.ConditionStopMarkerPath, `model: "haiku"`, ungatedTestStep, ungatedSubagentGate, measureSubagentLine, measureNoSubagent, measureNoParentWayForward, testEconomyHeading, loosenedCheckHeading, "or a module-wide run.\n"}
			},
			wantNotInPrompt: []string{gatedNoGateStep, reportPath, dossierPath, studyRule, measureCall, sealedExpectationHeading, bugEntryHeading, profileSwitchHeading, ungatedSkippedProject},
			wantNone:        1,
			wantNoParent:    true,
		},
		{
			name:      "an entry whose types all name a change keeps the measurement rule and the test rules",
			configure: labelled("bug", "enhancement", "loom"),
			wantInPrompt: func(in DarnInputs) []string {
				return []string{measureSubagentLine, measureNoSubagent, testEconomyHeading, loosenedCheckHeading}
			},
			wantNone:     1,
			wantNoParent: true,
		},
		{
			name:      "a research entry in a run that writes no report keeps the measurement rule and the test rules",
			configure: labelled("research", "loom"),
			wantInPrompt: func(in DarnInputs) []string {
				return []string{measureNoSubagent, testEconomyHeading, loosenedCheckHeading}
			},
			wantNone:     1,
			wantNoParent: true,
		},
		{
			name:            "a study that commits a report leaves out the test rules and keeps the measurement rule",
			configure:       labelled("research", "loom"),
			reportDir:       reportDir,
			wantInPrompt:    func(in DarnInputs) []string { return []string{measureNoSubagent} },
			wantAfterStep4:  []string{reportPath, "through it.\n\n## Names of the tooling"},
			wantNotInPrompt: []string{testEconomyHeading, loosenedCheckHeading},
			wantNone:        1,
			wantNoParent:    true,
		},
		{
			name:      "an entry that asks for a change beside its report keeps the test rules",
			configure: labelled("research", "enhancement"),
			reportDir: reportDir,
			wantInPrompt: func(in DarnInputs) []string {
				return []string{measureNoSubagent, testEconomyHeading, loosenedCheckHeading}
			},
			wantNone:     1,
			wantNoParent: true,
		},
		{
			name:         "a gate that names a project that ran no test has an ungated writer told of the way forward",
			configure:    func(in *DarnInputs) { in.NamesEmptyInvocations = true },
			wantInPrompt: func(in DarnInputs) []string { return []string{ungatedSkippedProject} },
			wantNone:     1,
			wantNoParent: true,
		},
		{
			name: "a gate that names a project that ran no test has a gated writer told how to run it",
			configure: func(in *DarnInputs) {
				in.GateFixed = true
				in.NamesEmptyInvocations = true
			},
			wantInPrompt: func(in DarnInputs) []string { return []string{gatedSkippedProject} },
			wantNone:     1,
			wantNoParent: true,
		},
		{
			name:      "a run that can switch its profile tells the writer how to hand the task back",
			configure: func(in *DarnInputs) {},
			switchTo:  "light",
			wantInPrompt: func(in DarnInputs) []string {
				return []string{in.ProfileSwitchMarkerPath, "goes on under the profile `light`"}
			},
			wantAfterStep4: []string{profileSwitchHeading},
			wantNone:       1,
			wantNoParent:   true,
		},
		{
			name: "a sealed drift expectation and a bug entry each bring their passage",
			configure: func(in *DarnInputs) {
				in.ExpectationSealed = true
				in.BugEntry = true
			},
			wantInPrompt: func(in DarnInputs) []string {
				return []string{"through it.\n\n" + sealedExpectationHeading, "before you end your turn.\n\n" + bugEntryHeading, "Root-Cause:"}
			},
			wantNone:     1,
			wantNoParent: true,
		},
		{
			name:           "a report directory has the writer commit the report there, named for the slug by default, with the index's preamble",
			configure:      func(in *DarnInputs) {},
			reportDir:      reportDir,
			wantInPrompt:   func(in DarnInputs) []string { return nil },
			wantAfterStep4: []string{reportPath, reportIndex, studyRule},
			wantNone:       1,
			wantNoParent:   true,
		},
		{
			name:            "a dossier run has the writer write its report to the dossier's file, whatever the report directory or the entry's type",
			configure:       labelled("feature"),
			reportDir:       reportDir,
			dossier:         true,
			wantInPrompt:    func(in DarnInputs) []string { return []string{measureNoSubagent} },
			wantAfterStep4:  []string{dossierPath, studyRule},
			wantNotInPrompt: []string{reportPath, testEconomyHeading, loosenedCheckHeading},
			wantNone:        1,
			wantNoParent:    true,
		},
		{
			name:           "a task with a follow-up note has the writer fill the note the board holds",
			configure:      func(in *DarnInputs) { in.FollowupNote = "the-note" },
			reportDir:      reportDir,
			wantInPrompt:   func(in DarnInputs) []string { return nil },
			wantAfterStep4: []string{reportPath, "`the-note`"},
			wantNone:       1,
			wantNoParent:   true,
		},
		{
			name:      "an ungated writer builds with no measuring call",
			configure: func(in *DarnInputs) { in.MeasureCall = "" },
			wantInPrompt: func(in DarnInputs) []string {
				return []string{ungatedTestStep}
			},
			wantNone:     1,
			wantNoParent: true,
		},
		{
			name:      "a cold fixer on the verify gate has the writer and its subagents run no gate",
			configure: func(in *DarnInputs) { in.GateFixed = true },
			wantInPrompt: func(in DarnInputs) []string {
				return []string{`model: "haiku"`, gatedNoGateStep, "run that one test class once through `" + measureCall + "`", measureNoSubagent, measureNoParentWayForward}
			},
			wantNotInPrompt: []string{ungatedTestStep, ungatedSubagentGate, "--gate darn-write", noTierStep, gatedSkippedProject},
			wantNone:        1,
			wantNoParent:    true,
		},
		{
			name: "a hub with no test tier tells the gated writer no test run exists, and names no measuring call",
			configure: func(in *DarnInputs) {
				in.GateFixed = true
				in.MeasureCall = ""
			},
			wantInPrompt: func(in DarnInputs) []string {
				return []string{gatedNoGateStep, noTierStep, measureNoSubagent}
			},
			wantNotInPrompt: []string{"run that one test class once through", "IsTestProject"},
			wantNone:        1,
			wantNoParent:    true,
		},
		{
			name: "resumed spawn renders the prior work, the parent and the friction note path",
			configure: func(in *DarnInputs) {
				in.PriorWork = "the verify gate failed on TestCache"
				in.FrictionDir = t.TempDir()
			},
			parentName: "the-parent",
			wantInPrompt: func(in DarnInputs) []string {
				return []string{"the verify gate failed on TestCache", "the-parent", filepath.Join(in.FrictionDir, "Darn-Write.md")}
			},
		},
		{
			name: "the seat's skills are the hub's language skills alone, the role's coming from agents.yaml",
			configure: func(in *DarnInputs) {
				in.LanguageSkills = []string{"scribe:golang-testing"}
			},
			wantInPrompt: func(in DarnInputs) []string { return nil },
			wantNone:     1,
			wantNoParent: true,
			wantSkills:   []string{"scribe:golang-testing"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			in := newSpecInputs(t)
			tt.configure(&in)
			reg := newTestRegistry(t)
			cfg := cfg
			cfg.ReportDir, cfg.Dossier, cfg.SwitchProfileTo = tt.reportDir, tt.dossier, tt.switchTo
			table, err := DarnTable(in, cfg, reg)
			if err != nil {
				t.Fatalf("DarnTable() = _, %v; want nil error", err)
			}
			if err := table.Validate(in.StencilsDir, ""); err != nil {
				t.Fatalf("table.Validate() = %v; want nil", err)
			}
			// This marker is blank for a pair under no beam, which only an Optional marker accepts.
			table.Values["project_directive"] = ""
			if err := table.Validate(in.StencilsDir, ""); err != nil {
				t.Errorf("table.Validate() with a blank project_directive = %v; want nil, the marker is optional", err)
			}
			if len(table.Seats) != 1 {
				t.Fatalf("table has %d seats; want the lead alone", len(table.Seats))
			}

			lead := table.Chair()
			if role := seatengine.SeatRole(table.RolePrefix, lead.Name); lead.Name != "" || role != "darn" {
				t.Errorf("lead name %q and role %q; want no name and the role %q", lead.Name, role, "darn")
			}
			if lead.Engine != "claude" || lead.Model != "opus" || lead.Effort != "high" || lead.Version != "" {
				t.Errorf("lead engine/model/effort/version = %q/%q/%q/%q; want claude/opus/high/none", lead.Engine, lead.Model, lead.Effort, lead.Version)
			}
			if len(lead.Requires) != 0 {
				t.Errorf("lead Requires = %v; want none, a lone seat declares nothing", lead.Requires)
			}
			wantOutputs := []string{in.DescriptionPath}
			if tt.dossier {
				wantOutputs = append(wantOutputs, dossierPath)
			}
			if !slices.Equal(lead.Outputs, wantOutputs) {
				t.Errorf("lead outputs = %v; want %v", lead.Outputs, wantOutputs)
			}
			if lead.ConfigRole != agentconfig.RoleDarn {
				t.Errorf("lead config role = %q; want %q", lead.ConfigRole, agentconfig.RoleDarn)
			}
			if !slices.Equal(lead.Skills, tt.wantSkills) {
				t.Errorf("lead skills = %v; want %v", lead.Skills, tt.wantSkills)
			}
			if table.Segment != segmentcolor.Darn {
				t.Errorf("table segment = %q; want %q", table.Segment, segmentcolor.Darn)
			}
			if table.Timeout != 45*time.Minute {
				t.Errorf("table timeout = %s; want 45m0s", table.Timeout)
			}
			if want := (shuttleengine.DeadlineNotice{Lead: 10 * time.Minute, LimitKey: "darn.writer_timeout_min"}); table.DeadlineNotice != want {
				t.Errorf("table deadline notice = %+v; want %+v", table.DeadlineNotice, want)
			}
			if table.Interactive || lead.ForkSubagents {
				t.Errorf("table interactive %v and lead fork %v; want both false", table.Interactive, lead.ForkSubagents)
			}

			prompt := leadPrompt(t, in, tt.parentName, table)
			for _, want := range tt.wantInPrompt(in) {
				if !strings.Contains(prompt, want) {
					t.Errorf("lead prompt does not contain %q", want)
				}
			}
			step4 := strings.Index(prompt, step4Marker)
			for _, want := range tt.wantAfterStep4 {
				if step4 < 0 || strings.LastIndex(prompt, want) < step4 {
					t.Errorf("lead prompt does not carry %q after the Step 4 heading", want)
				}
			}
			for _, unwanted := range tt.wantNotInPrompt {
				if strings.Contains(prompt, unwanted) {
					t.Errorf("lead prompt contains %q; want it absent", unwanted)
				}
			}
			if got := strings.Count(prompt, "\n(none)\n"); got != tt.wantNone {
				t.Errorf("lead prompt renders (none) on its own line %d times; want %d", got, tt.wantNone)
			}
			if got := strings.Contains(prompt, "the-parent"); got == tt.wantNoParent {
				t.Errorf("lead prompt names the parent = %v; want %v", got, !tt.wantNoParent)
			}
		})
	}
}

func TestDarnSpec_PromptFollowsWriterEngine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	in := newSpecInputs(t)
	reg := newTestRegistry(t)
	table, err := DarnTable(in, Config{Writer: "sol", WriterTimeoutMin: 45}, reg)
	if err != nil {
		t.Fatalf("DarnTable() = _, %v; want nil error", err)
	}
	if got := table.Chair().Engine; got != "codex" {
		t.Fatalf("lead engine = %q; want codex", got)
	}

	prompt := leadPrompt(t, in, "", table)
	if !strings.Contains(prompt, "`spawn_agent`") {
		t.Errorf("lead prompt lacks the Codex subagent wording `spawn_agent`")
	}
	for _, unwanted := range []string{"Agent tool", `model: "haiku"`} {
		if strings.Contains(prompt, unwanted) {
			t.Errorf("lead prompt contains %q; want the Codex copy only", unwanted)
		}
	}
}

func TestDarnSpec_Refusals(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		configure func(t *testing.T, in *DarnInputs, cfg *Config)
		want      string
	}{
		{"empty StencilsDir", func(t *testing.T, in *DarnInputs, cfg *Config) { in.StencilsDir = "" }, "StencilsDir"},
		{"empty SpecsDir", func(t *testing.T, in *DarnInputs, cfg *Config) { in.SpecsDir = "" }, "SpecsDir"},
		{"empty WorktreeRoot", func(t *testing.T, in *DarnInputs, cfg *Config) { in.WorktreeRoot = "" }, "WorktreeRoot"},
		{"empty Slug", func(t *testing.T, in *DarnInputs, cfg *Config) { in.Slug = "" }, "Slug"},
		{"empty DescriptionPath", func(t *testing.T, in *DarnInputs, cfg *Config) { in.DescriptionPath = "" }, "DescriptionPath"},
		{"empty DecisionRecordPath", func(t *testing.T, in *DarnInputs, cfg *Config) { in.DecisionRecordPath = "" }, "DecisionRecordPath"},
		{"empty StopMarkerPath", func(t *testing.T, in *DarnInputs, cfg *Config) { in.StopMarkerPath = "" }, "StopMarkerPath"},
		{"empty ConditionStopMarkerPath", func(t *testing.T, in *DarnInputs, cfg *Config) { in.ConditionStopMarkerPath = "" }, "ConditionStopMarkerPath"},
		{"empty ProfileSwitchMarkerPath under a profile to switch to", func(t *testing.T, in *DarnInputs, cfg *Config) {
			cfg.SwitchProfileTo = "light"
			in.ProfileSwitchMarkerPath = ""
		}, "ProfileSwitchMarkerPath"},
		{"empty SubagentModel", func(t *testing.T, in *DarnInputs, cfg *Config) { in.SubagentModel = "" }, "SubagentModel"},
		{"malformed writer spec", func(t *testing.T, in *DarnInputs, cfg *Config) { cfg.Writer = "opus[effort=high" }, "writer model-spec"},
		{"missing stencil", func(t *testing.T, in *DarnInputs, cfg *Config) { stencilkit.Remove(t, in.StencilsDir, darnStencilName) }, darnStencilName},
		{"missing Step 4 fragment", func(t *testing.T, in *DarnInputs, cfg *Config) {
			stencilkit.Remove(t, in.StencilsDir, makeChangeStencil)
		}, makeChangeStencil},
		{"missing report fragment under a report directory", func(t *testing.T, in *DarnInputs, cfg *Config) {
			cfg.ReportDir = reportDir
			stencilkit.Remove(t, in.StencilsDir, reportStencil)
		}, reportStencil},
		{"missing gated Step 4 fragment", func(t *testing.T, in *DarnInputs, cfg *Config) {
			in.GateFixed = true
			stencilkit.Remove(t, in.StencilsDir, makeChangeGatedStencil)
		}, makeChangeGatedStencil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			in := newSpecInputs(t)
			cfg := Config{Writer: "opus[medium]", WriterTimeoutMin: 45}
			tt.configure(t, &in, &cfg)
			table, err := DarnTable(in, cfg, newTestRegistry(t))
			if err != nil && len(table.Seats) != 0 {
				t.Errorf("DarnTable() seats = %d alongside the error; want none", len(table.Seats))
			}
			if err == nil {
				err = table.Validate(in.StencilsDir, "")
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("DarnTable() and its Validate = %v; want an error containing %q", err, tt.want)
			}
		})
	}
}

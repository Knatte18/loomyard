// prompt_test.go covers the seat value maps, the include-filled prompts and the shuttle specs a table composes.

package seatengine

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// promptGeometry returns a geometry whose stencils directory holds the shipped seat blocks and the test seat stencils.
func promptGeometry(t *testing.T) Geometry {
	t.Helper()
	return Geometry{
		WorktreeRoot: "/w",
		AnchorPath:   "/anchor",
		StencilsDir:  seatedStencils(t),
		ParentName:   "ly:orch",
		Shortname:    "ly",
		Slug:         "task",
		// Every seat's edit directive is its engine's copy, so a seat naming no engine needs a default.
		DefaultEngine: "claude",
	}
}

// promptTable returns a chair with two advisors, carrying the settings every spec reads.
func promptTable() Table {
	table := validTable()
	table.Timeout = 7 * time.Minute
	table.Interactive = true
	table.Values = map[string]string{"topic": "the topic"}
	table.Seats[0].Inputs = []string{"/w/a1.md", "/w/a2.md"}
	table.Seats[0].ModelChoice = shuttleengine.ModelChoice{Engine: "claude", Model: "opus", Effort: "high", Version: "5"}
	table.Seats[0].ConfigRole = agentconfig.RoleBurler
	table.Seats[0].Skills = []string{"scribe:prose"}
	table.Seats[1].Inputs = []string{"/w/in.md"}
	table.Seats[1].Values = map[string]string{"focus": "the focus"}
	return table
}

func TestSeatPrompts_ValuesPromptsAndSpecs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	geom := promptGeometry(t)
	table := promptTable()

	names, err := strandNames(geom, table)
	if err != nil {
		t.Fatalf("strandNames() = %v", err)
	}
	wantNames := map[string]string{
		"":             "ly:task:multi",
		advisorName(1): "ly:task:multi-advisor-1",
		advisorName(2): "ly:task:multi-advisor-2",
	}
	for seat, want := range wantNames {
		if names[seat] != want {
			t.Errorf("strandNames()[%q] = %q, want %q", seat, names[seat], want)
		}
	}

	chairValues, err := seatValues(geom, table, table.Seats[0], names)
	if err != nil {
		t.Fatalf("seatValues(chair) = %v", err)
	}
	advisorValues, err := seatValues(geom, table, table.Seats[1], names)
	if err != nil {
		t.Fatalf("seatValues(advisor) = %v", err)
	}
	for label, values := range map[string]map[string]string{"chair": chairValues, "advisor": advisorValues} {
		for _, marker := range reservedMarkers {
			if values[marker] == "" {
				t.Errorf("%s values: reserved marker %q is empty", label, marker)
			}
		}
		if values["topic"] != "the topic" || values["worktree_root"] != "/w" || values["anchor_path"] != "/anchor" || values["stencils_dir"] != geom.StencilsDir {
			t.Errorf("%s values = %v, want the table value and the three roots", label, values)
		}
		if want := "ly:task:multi-advisor-1\nly:task:multi-advisor-2"; values["advisor_names"] != want {
			t.Errorf("%s advisor_names = %q, want %q", label, values["advisor_names"], want)
		}
		if values["chair_name"] != "ly:task:multi" {
			t.Errorf("%s chair_name = %q, want the lead's strand name", label, values["chair_name"])
		}
	}

	if got := chairValues["inputs"]; got != "/w/a1.md\n/w/a2.md" {
		t.Errorf("chair inputs = %q, want the chair's inputs one per line", got)
	}
	if got := chairValues["outputs"]; got != "/w/out.md" || chairValues["output_files"] != got {
		t.Errorf("chair outputs = %q, output_files = %q, want the chair's output in both", got, chairValues["output_files"])
	}
	if got := advisorValues["focus"]; got != "the focus" {
		t.Errorf("advisor focus = %q, want the seat's own value", got)
	}

	emptyInputs, err := seatValues(geom, table, table.Seats[2], names)
	if err != nil {
		t.Fatalf("seatValues(advisor with no inputs) = %v", err)
	}
	if emptyInputs["inputs"] != noneValue {
		t.Errorf("empty inputs = %q, want %q", emptyInputs["inputs"], noneValue)
	}

	if !strings.Contains(chairValues["parent_directive"], "`ly:orch`") {
		t.Errorf("chair parent_directive = %q, want it to name the run's parent", chairValues["parent_directive"])
	}
	if strings.Contains(chairValues["parent_directive"], "never the way forward") {
		t.Errorf("chair parent_directive = %q, want no operator ban for an interactive chair", chairValues["parent_directive"])
	}
	if !strings.Contains(advisorValues["parent_directive"], "`ly:task:multi`") || !strings.Contains(advisorValues["parent_directive"], "never the way forward") {
		t.Errorf("advisor parent_directive = %q, want the chair as parent and the operator ban", advisorValues["parent_directive"])
	}
	const runParentLine = "When you are the parent of a run yourself"
	const askLine = "lym creel post --parent --expect-reply"
	forms := []struct {
		name         string
		form         ParentForm
		want, unwant string
	}{
		{"RunParent", ParentRunParent, runParentLine, ""},
		{"Ask", ParentAsk, askLine, runParentLine},
		{"HandBack", ParentHandBack, "the run hands the stop back", askLine},
	}
	for _, tt := range forms {
		formTable := promptTable()
		formTable.ParentForm = tt.form
		values, err := seatValues(geom, formTable, formTable.Seats[0], names)
		if err != nil {
			t.Fatalf("seatValues(chair, %s) = %v", tt.name, err)
		}
		got := values["parent_directive"]
		if !strings.Contains(got, "`ly:orch`") || !strings.Contains(got, tt.want) || (tt.unwant != "" && strings.Contains(got, tt.unwant)) {
			t.Errorf("chair parent_directive under %s = %q, want the run's parent, %q and not %q", tt.name, got, tt.want, tt.unwant)
		}
	}

	chairPrompt, err := composeSeatPrompt(geom, table, table.Seats[0], chairValues)
	if err != nil {
		t.Fatalf("composeSeatPrompt(chair) = %v", err)
	}
	for _, want := range []string{"Chair of ly:task:multi.", "You are the chair of this step", "ly:task:multi-advisor-1\nly:task:multi-advisor-2", "/w/out.md"} {
		if !strings.Contains(chairPrompt, want) {
			t.Errorf("chair prompt lacks %q:\n%s", want, chairPrompt)
		}
	}
	advisorPrompt, err := composeSeatPrompt(geom, table, table.Seats[1], advisorValues)
	if err != nil {
		t.Fatalf("composeSeatPrompt(advisor) = %v", err)
	}
	for _, want := range []string{"Advisor ly:task:multi-advisor-1.", "You are an advisor in this step", "ly:task:multi\n", "/w/a1.md"} {
		if !strings.Contains(advisorPrompt, want) {
			t.Errorf("advisor prompt lacks %q:\n%s", want, advisorPrompt)
		}
	}

	table.Round = "r7"
	table.Seats[1].ForkSubagents = true
	table.DeadlineNotice = shuttleengine.DeadlineNotice{Lead: time.Minute, LimitKey: "step.timeout_min"}
	chairSpec := seatSpec(table, table.Seats[0], chairPrompt, "claude")
	if chairSpec.Prompt != chairPrompt || chairSpec.PromptEngine != "claude" || !slices.Equal(chairSpec.OutputFiles, []string{"/w/out.md"}) {
		t.Errorf("chair spec prompt/prompt engine/outputs = %q / %q / %v, want the prompt, its engine and the chair's outputs", chairSpec.Prompt, chairSpec.PromptEngine, chairSpec.OutputFiles)
	}
	if chairSpec.Engine != "claude" || chairSpec.Model != "opus" || chairSpec.Effort != "high" || chairSpec.Version != "5" {
		t.Errorf("chair spec engine/model triple = %q/%q/%q/%q, want claude/opus/high/5", chairSpec.Engine, chairSpec.Model, chairSpec.Effort, chairSpec.Version)
	}
	if !chairSpec.Interactive || chairSpec.KeepPane || chairSpec.QuietHold {
		t.Errorf("chair spec Interactive/KeepPane/QuietHold = %v/%v/%v, want true/false/false", chairSpec.Interactive, chairSpec.KeepPane, chairSpec.QuietHold)
	}
	if chairSpec.ConfigRole != agentconfig.RoleBurler || !slices.Equal(chairSpec.Skills, []string{"scribe:prose"}) {
		t.Errorf("chair spec config role/skills = %q/%v, want the seat's config role and skills", chairSpec.ConfigRole, chairSpec.Skills)
	}

	advisorSpec := seatSpec(table, table.Seats[1], advisorPrompt, "claude")
	if chairSpec.DeadlineNotice != table.DeadlineNotice || advisorSpec.DeadlineNotice != (shuttleengine.DeadlineNotice{}) {
		t.Errorf("spec DeadlineNotice = chair %+v, advisor %+v; want the table's on the chair alone", chairSpec.DeadlineNotice, advisorSpec.DeadlineNotice)
	}
	if chairSpec.ForkSubagents || !advisorSpec.ForkSubagents || chairSpec.Round != "r7" || advisorSpec.Round != "r7" {
		t.Errorf("spec ForkSubagents/Round = chair %v/%q, advisor %v/%q, want the seat's flag and the table's round", chairSpec.ForkSubagents, chairSpec.Round, advisorSpec.ForkSubagents, advisorSpec.Round)
	}
	wantDisplay := render.Display{Anchor: render.AnchorOwnWindow, Window: "multi-r7", WindowSize: 3}
	if chairSpec.Display != wantDisplay || advisorSpec.Display != wantDisplay {
		t.Errorf("spec Display = chair %+v, advisor %+v; want %+v on both", chairSpec.Display, advisorSpec.Display, wantDisplay)
	}
	noRound := table
	noRound.Round = ""
	if got := seatSpec(noRound, noRound.Seats[0], "", "").Display.Window; got != "multi" {
		t.Errorf("window group with the round cleared = %q, want the bare role prefix", got)
	}
	oneSeat := table
	oneSeat.Seats = table.Seats[:1]
	if got := seatSpec(oneSeat, oneSeat.Seats[0], "", "").Display; got.Window != "" || got.WindowSize != 1 {
		t.Errorf("one-seat table Display = %+v, want an empty window group and size 1", got)
	}
	oneSeatNames, err := strandNames(geom, oneSeat)
	if err != nil {
		t.Fatalf("strandNames(one seat) = %v", err)
	}
	if got := seatSpec(oneSeat, oneSeat.Seats[0], "", "").Role; got != "multi" || oneSeatNames[""] != "ly:task:multi" {
		t.Errorf("one-seat table role %q and strand %q, want the prefix alone", got, oneSeatNames[""])
	}
	if got := seatSpec(oneSeat, oneSeat.Seats[0], "", "").Requires; len(got) != 0 {
		t.Errorf("lone seat spec Requires = %v, want none", got)
	}
	if len(chairSpec.Requires) != 0 || len(advisorSpec.Requires) != 0 {
		t.Errorf("table spec Requires = chair %v, advisor %v; want none, since the seats declare none", chairSpec.Requires, advisorSpec.Requires)
	}
	wakeSeat := table.Seats[0]
	wakeSeat.Requires = []shuttleengine.Requirement{shuttleengine.RequirementBackgroundWake}
	if got, want := seatSpec(table, wakeSeat, "", "").Requires, []shuttleengine.Requirement{shuttleengine.RequirementBackgroundWake}; !slices.Equal(got, want) {
		t.Errorf("seat spec Requires with its own background-wake = %v, want %v", got, want)
	}
	requiredSpec := seatSpec(table, Seat{Name: advisorName(1), Required: true}, "", "")
	if requiredSpec.QuietHold || !requiredSpec.KeepPane {
		t.Errorf("required advisor spec QuietHold/KeepPane = %v/%v, want false/true", requiredSpec.QuietHold, requiredSpec.KeepPane)
	}
	writerSpec := seatSpec(table, Seat{Name: advisorName(1), Writer: true, Timeout: 90 * time.Minute}, "", "")
	if !writerSpec.QuietHold || !writerSpec.KeepPane || writerSpec.Timeout != 90*time.Minute {
		t.Errorf("writer spec QuietHold/KeepPane/Timeout = %v/%v/%v, want true/true/90m, the seat's own timeout over the table's", writerSpec.QuietHold, writerSpec.KeepPane, writerSpec.Timeout)
	}
	if got := seatSpec(table, Seat{Name: advisorName(1), Writer: true}, "", "").Timeout; got != 7*time.Minute {
		t.Errorf("writer spec with no timeout of its own: Timeout = %v, want the table's 7m", got)
	}
	if advisorSpec.Interactive || !advisorSpec.KeepPane || !advisorSpec.QuietHold {
		t.Errorf("advisor spec Interactive/KeepPane/QuietHold = %v/%v/%v, want false/true/true", advisorSpec.Interactive, advisorSpec.KeepPane, advisorSpec.QuietHold)
	}
	for label, spec := range map[string]struct {
		role, segment string
		timeout       time.Duration
	}{
		"chair":   {chairSpec.Role, string(chairSpec.Segment), chairSpec.Timeout},
		"advisor": {advisorSpec.Role, string(advisorSpec.Segment), advisorSpec.Timeout},
	} {
		wantRole := "multi"
		if label == "advisor" {
			wantRole = "multi-advisor-1"
		}
		if spec.role != wantRole || spec.segment != "plan" || spec.timeout != 7*time.Minute {
			t.Errorf("%s spec role/segment/timeout = %q/%q/%v, want %q/plan/7m", label, spec.role, spec.segment, spec.timeout, wantRole)
		}
	}

	t.Run("an Amendment follows the lead's prompt and no later seat's", func(t *testing.T) {
		t.Parallel()
		plain, err := Prompts(geom, table)
		if err != nil {
			t.Fatalf("Prompts(plain table) = %v", err)
		}
		amended := table
		amended.Amendment = "\n## Amendment\nStart over.\n"
		got, err := Prompts(geom, amended)
		if err != nil {
			t.Fatalf("Prompts(amended table) = %v", err)
		}
		if want := plain[""] + amended.Amendment; got[""] != want {
			t.Errorf("lead prompt = %q, want the plain prompt followed by the amendment, %q", got[""], want)
		}
		if got[advisorName(1)] != plain[advisorName(1)] || got[advisorName(2)] != plain[advisorName(2)] {
			t.Error("an advisor prompt changed with the table's Amendment, want it unchanged")
		}
	})

	t.Run("Prompts composes one prompt per seat", func(t *testing.T) {
		t.Parallel()
		writeStencil(t, geom.StencilsDir, "seat-test-note-block", "Block note [{{.note}}].\n")
		writeStencil(t, geom.StencilsDir, "seat-test-note", "Note [{{.note}}].\n{{template \"seat-test-note-block\"}}\n{{template \"seat-directive-chair\"}}\n")
		noted := promptTable()
		noted.Values["note"] = ""
		noted.Optional = []string{"note"}
		noted.Seats[0].Stencil = "seat-test-note"

		prompts, err := Prompts(geom, noted)
		if err != nil {
			t.Fatalf("Prompts() = %v", err)
		}
		if len(prompts) != len(noted.Seats) {
			t.Fatalf("Prompts() holds %d prompts, want one per seat (%d)", len(prompts), len(noted.Seats))
		}
		for _, want := range []string{"Note [].", "Block note [].", "You are the chair of this step"} {
			if !strings.Contains(prompts[""], want) {
				t.Errorf("lead prompt lacks %q:\n%s", want, prompts[""])
			}
		}

		plain, err := Prompts(geom, table)
		if err != nil {
			t.Fatalf("Prompts(plain table) = %v", err)
		}
		advisorNone, err := seatValues(geom, table, table.Seats[1], names)
		if err != nil {
			t.Fatalf("seatValues(advisor) = %v", err)
		}
		wantAdvisor, err := composeSeatPrompt(geom, table, table.Seats[1], advisorNone)
		if err != nil {
			t.Fatalf("composeSeatPrompt(advisor) = %v", err)
		}
		if plain[advisorName(1)] != wantAdvisor {
			t.Errorf("Prompts()[advisor-1] = %q, want composeSeatPrompt's %q", plain[advisorName(1)], wantAdvisor)
		}

		noted.Optional = nil
		if _, err := Prompts(geom, noted); err == nil || !strings.Contains(err.Error(), `value "note" is empty`) {
			t.Errorf("Prompts() with an unlisted blank value = %v, want the blank-value refusal", err)
		}
	})
}

func TestPrompts_AssistantTable(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	geom := promptGeometry(t)
	// Relative paths join onto the worktree root in the chair's list.
	table := assistantTable("", 2)
	table.Seats[2].Engine = "claude"

	prompts, err := Prompts(geom, table)
	if err != nil {
		t.Fatalf("Prompts() = %v; want nil error", err)
	}
	for _, want := range []string{
		"You have assistants in this step",
		"- ly:task:multi-advisor-1: report `/w/advisor-1.md`, end marker `/w/advisor-1.end`",
		"- ly:task:multi-advisor-2: report `/w/advisor-2.md`, end marker `/w/advisor-2.end`",
	} {
		if !strings.Contains(prompts[""], want) {
			t.Errorf("chair prompt lacks %q:\n%s", want, prompts[""])
		}
	}

	tests := []struct {
		name   string
		seat   string
		want   string
		absent string
	}{
		{"CodexAssistantEditDirective", advisorName(1), "Change a file only with `apply_patch`", "Change files with Edit or Write"},
		{"ClaudeAssistantEditDirective", advisorName(2), "Change files with Edit or Write", "apply_patch"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			prompt := prompts[tt.seat]
			for _, want := range []string{tt.want, "No parent is recorded for this run.", "You are an assistant in this step"} {
				if !strings.Contains(prompt, want) {
					t.Errorf("Prompts()[%q] lacks %q:\n%s", tt.seat, want, prompt)
				}
			}
			if strings.Contains(prompt, tt.absent) || strings.Contains(prompt, "never the way forward") || strings.Contains(prompt, "`ly:task:multi`") {
				t.Errorf("Prompts()[%q] holds %q, an operator ban or the chair as parent, want the no-parent variant and its engine's directive only:\n%s", tt.seat, tt.absent, prompt)
			}
		})
	}

	t.Run("AFannedAssistantListsItsSubagentReportsAfterItsOutputs", func(t *testing.T) {
		t.Parallel()
		fanned := assistantTable("", 1)
		seat := &fanned.Seats[1]
		seat.Stencil, seat.SubagentReports = "seat-test-fanned-assistant", []string{"/w/advisor-1.lens-x.md", "/w/advisor-1.lens-y.md"}

		got, err := Prompts(geom, fanned)
		if err != nil {
			t.Fatalf("Prompts() = %v; want nil error", err)
		}

		prompt := got[seat.Name]
		if want := seat.Outputs[0] + "\n/w/advisor-1.lens-x.md\n/w/advisor-1.lens-y.md\n"; !strings.Contains(prompt, want) {
			t.Errorf("Prompts()[%q] lacks %q:\n%s", seat.Name, want, prompt)
		}
	})

	t.Run("AnAdvisorTableListsNoAssistant", func(t *testing.T) {
		t.Parallel()
		advisors := promptTable()
		names, err := strandNames(geom, advisors)
		if err != nil {
			t.Fatalf("strandNames() = %v", err)
		}
		values, err := seatValues(geom, advisors, advisors.Seats[0], names)
		if err != nil {
			t.Fatalf("seatValues() = %v", err)
		}
		if got := values["assistants"]; got != noneValue {
			t.Errorf("assistants = %q, want %q", got, noneValue)
		}
	})
}

func TestPrompts_RenderEachSeatsEngineBlocksForItsEngine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	geom := promptGeometry(t)
	geom.DefaultEngine = "claude"
	table := promptTable()
	table.Seats[0].Stencil = "seat-test-engined-chair"
	table.Seats[0].Engine = "codex"
	table.Seats[1].Stencil = "seat-test-engined-advisor"
	table.Seats[1].Engine = ""

	prompts, err := Prompts(geom, table)
	if err != nil {
		t.Fatalf("Prompts() = %v; want nil error", err)
	}
	tests := []struct {
		name   string
		seat   string
		want   string
		absent string
	}{
		{"ChairOnItsOwnEngine", "", "Codex words.", "Claude words."},
		{"AdvisorOnTheDefaultEngine", advisorName(1), "Claude words.", "Codex words."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			prompt := prompts[tt.seat]
			if !strings.Contains(prompt, tt.want) || strings.Contains(prompt, tt.absent) {
				t.Errorf("Prompts()[%q] = %q; want it to hold %q and not %q", tt.seat, prompt, tt.want, tt.absent)
			}
		})
	}
}

func TestComposeSeatPrompt_RefusesAMarkerAbsentFromTheValueMapNamingTheSeatRole(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	geom := promptGeometry(t)
	writeStencil(t, geom.StencilsDir, "seat-test-undeclared", "Needs {{.undeclared_marker}}.\n{{template \"seat-directive-advisor\"}}\n")
	writeStencil(t, geom.StencilsDir, "seat-test-undeclared-chair", "Needs {{.undeclared_marker}}.\n{{template \"seat-directive-chair\"}}\n")
	table := promptTable()
	names, err := strandNames(geom, table)
	if err != nil {
		t.Fatalf("strandNames() = %v", err)
	}

	tests := []struct {
		name      string
		seatIndex int
		stencil   string
		want      string
	}{
		{"Advisor", 1, "seat-test-undeclared", `seatengine: seat "multi-advisor-1": fill stencil "seat-test-undeclared": stencil: unfilled top-level marker(s): undeclared_marker`},
		{"Lead", 0, "seat-test-undeclared-chair", `seatengine: seat "multi": fill stencil "seat-test-undeclared-chair": stencil: unfilled top-level marker(s): undeclared_marker`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			seat := table.Seats[tt.seatIndex]
			seat.Stencil = tt.stencil
			values, err := seatValues(geom, table, seat, names)
			if err != nil {
				t.Fatalf("seatValues() = %v", err)
			}

			_, err = composeSeatPrompt(geom, table, seat, values)
			if err == nil || err.Error() != tt.want {
				t.Fatalf("composeSeatPrompt() = %v, want %q", err, tt.want)
			}
		})
	}
}

// plan_test.go — untagged Tier-1 unit tests for the seat tables: discussion, raddle, parts, parts-plan and plan.
// Pure Go over an in-memory Config, the built-in model registry and a seeded stencils directory;
// nothing is started.

package loomengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/friction"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/lensreport"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/partsparser"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/twilldirective"
)

const (
	seatSlug = "add-json-flag"

	// seatSpecsDir is the specs directory the rows tell every table builder.
	seatSpecsDir = "/hub/_lym/specs"

	// The lens fans the embedded lenses template defines for the two leads' forks.
	templatePlanFan       = "twill-plan"
	templateDiscussionFan = "twill-discussion"
)

// The seat tables a seatRow can name;
// a row naming none builds no table.
const (
	discussionSeats = "discussion"
	goalSeats       = "goal-approval"
	raddleSeats     = "raddle"
	partsSeats      = "parts"
	partsPlanSeats  = "parts-plan"
	planSeats       = "plan"
)

// seatRow is one case of the seat-table test: the table it builds, its config and arguments, and what it asserts.
type seatRow struct {
	name      string
	table     string
	anchorRel string
	cfg       Config
	// stencils returns the stencils directory;
	// nil seeds every registry stencil.
	stencils func(t *testing.T) string
	// plant writes the files the row needs before the table is built.
	plant func(t *testing.T, layout *lymcwd.Location, stencilsDir string)
	// lensesYAML, when non-empty, is planted as the anchor's lenses.yaml.
	lensesYAML string
	// boardLensesYAML, when non-empty, is planted as the lenses.yaml of a temp board dir.
	boardLensesYAML string
	emptySlug       bool
	fixerOn         bool
	// tiers is the plan and parts-plan gate tiers text;
	// empty means "none".
	tiers string
	// snapshot hands the plan table one snapshot directory.
	snapshot     bool
	mode         RaddleMode
	returnReason string
	runTimeout   time.Duration
	// wantErr, when set, is every fragment the refusal must hold.
	wantErr []string
	// refusedByValidate lets the refusal come from validating the table rather than from building it.
	refusedByValidate bool
	check             func(t *testing.T, built builtSeats)
}

// builtSeats is what a row's check reads.
type builtSeats struct {
	layout      *lymcwd.Location
	stencilsDir string
	table       seatengine.Table
	// prompts holds each seat's composed prompt by seat name;
	// the lead's is at "".
	prompts map[string]string
	hooks   *partsPlanHooks
}

// snapshotDir returns the snapshot directory that a row with snapshot set hands the plan table.
func snapshotDir(layout *lymcwd.Location) string {
	return AheadSnapshotDir(AheadSnapshotsDir(layout), "dependency")
}

// run builds the table the row names, resolving its models in reg, and fails the test unless the row's expectations hold.
// A row naming no table only runs its check.
func (row seatRow) run(t *testing.T, reg modelspec.Registry) {
	t.Helper()
	if row.table == "" {
		row.check(t, builtSeats{})
		return
	}
	layout := planTableLayout(t, row.anchorRel)
	stencils := row.stencils
	if stencils == nil {
		stencils = newTestStencilsDir
	}
	stencilsDir := stencils(t)
	if row.lensesYAML != "" {
		writeLensesYAML(t, layout, row.lensesYAML)
	}
	if row.plant != nil {
		row.plant(t, layout, stencilsDir)
	}
	dirs := configengine.Dirs{Anchor: layout.AnchorPath()}
	if row.boardLensesYAML != "" {
		dirs.Board = t.TempDir()
		writeSeatFile(t, configengine.ConfigFile(dirs.Board, "lenses"), row.boardLensesYAML)
	}
	slug := seatSlug
	if row.emptySlug {
		slug = ""
	}
	tiers := row.tiers
	if tiers == "" {
		tiers = "none"
	}
	var snapshots []string
	if row.snapshot {
		snapshots = []string{snapshotDir(layout)}
	}

	built := builtSeats{layout: layout, stencilsDir: stencilsDir, hooks: &partsPlanHooks{}}
	var err error
	switch row.table {
	case discussionSeats:
		built.table, err = DiscussionTable(layout, dirs, stencilsDir, seatSpecsDir, row.cfg, reg, slug, row.fixerOn)
	case goalSeats:
		built.table, err = GoalApprovalTable(layout, stencilsDir, seatSpecsDir, row.cfg, reg, "goal-project")
	case raddleSeats:
		built.table, err = RaddleTable(layout, stencilsDir, seatSpecsDir, row.cfg, reg, slug, row.mode, row.returnReason)
	case partsSeats:
		built.table, err = PartsTable(layout, stencilsDir, seatSpecsDir, row.cfg, reg)
	case partsPlanSeats:
		built.table, err = PartsPlanTable(layout, stencilsDir, seatSpecsDir, row.cfg, reg, tiers, row.runTimeout, built.hooks.gates, built.hooks.accept, built.hooks.findingsPath)
	case planSeats:
		built.table, err = PlanTable(layout, dirs, stencilsDir, seatSpecsDir, row.cfg, reg, tiers, row.fixerOn, snapshots)
	default:
		t.Fatalf("row names the unknown table %q", row.table)
	}

	if row.wantErr != nil {
		if err == nil && row.refusedByValidate {
			err = built.table.Validate(stencilsDir, "")
		}
		if err == nil {
			t.Fatalf("%s table = _, nil; want a refusal", row.table)
		}
		requireHolds(t, row.table+" refusal", err.Error(), row.wantErr...)
		return
	}
	if err != nil {
		t.Fatalf("%s table = _, %v; want nil error", row.table, err)
	}
	if err := built.table.Validate(stencilsDir, ""); err != nil {
		t.Fatalf("table.Validate() = %v; want nil", err)
	}
	built.prompts, err = seatengine.Prompts(seatGeometry(layout, stencilsDir), built.table)
	if err != nil {
		t.Fatalf("seatengine.Prompts() = _, %v; want every prompt composed", err)
	}
	if row.check != nil {
		row.check(t, built)
	}
}

// The subpath-anchored plan rows and the worktree-root PATTERN.md rows prove which root each path is taken from.
//
//testtiming:keep pins every seat field, the anchor-rooted paths and the fragment choices, which no producer-level test asserts
func TestSeatTables(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	reg, err := modelspec.LoadRegistry(configengine.Dirs{Anchor: t.TempDir()})
	if err != nil {
		t.Fatalf("modelspec.LoadRegistry(t.TempDir()) = _, %v; want nil error", err)
	}

	rows := slices.Concat(
		discussionRows(t),
		discussionRefusalRows(),
		[]seatRow{{name: "the operator is asked in the pane", table: goalSeats, anchorRel: "backend", cfg: seatConfig(), check: checkGoalApprovalSeat}},
		raddleRows(),
		partsRows(),
		partsPlanRows(),
		planRows(t),
		planRefusalRows(),
	)
	for _, row := range rows {
		t.Run(row.table+"/"+row.name, func(t *testing.T) {
			t.Parallel()
			row.run(t, reg)
		})
	}
}

// discussionAdvisors are the two named advisors a discussion row takes its first entries from.
var discussionAdvisors = DiscussionAdvisorList{{Name: "critic", Model: "sonnet[low]"}, {Name: "skeptic", Model: "opus[high]"}}

// withAdvisors returns a config edit that sets the discussion advisors to the first n of the two named advisors.
func withAdvisors(n int) func(*Config) {
	return func(c *Config) { c.Discussion.Advisors = discussionAdvisors[:n] }
}

// discussionRows returns the discussion table's rows that expect a table.
func discussionRows(t *testing.T) []seatRow {
	t.Helper()
	var rows []seatRow
	for _, advisors := range []int{0, 1, 2} {
		for _, interactive := range []bool{false, true} {
			mode := map[bool]string{false: "autonomous", true: "interactive"}[interactive]
			rows = append(rows, seatRow{
				name:      mode + "/" + strings.Repeat("advisor,", advisors) + "chair",
				table:     discussionSeats,
				anchorRel: "backend",
				cfg:       seatConfig(withAdvisors(advisors), func(c *Config) { c.Discussion.Interactive = interactive }),
				check:     checkDiscussionSeats(advisors, interactive),
			})
		}
	}

	for name, frictionModel := range map[string]string{"friction off": "", "friction on but its directive stencil unreadable": "sonnet[medium]"} {
		rows = append(rows, seatRow{
			name: "without PATTERN.md or directive stencils, " + name, table: discussionSeats, anchorRel: "backend",
			cfg:      seatConfig(withAdvisors(1), func(c *Config) { c.Friction.Model = frictionModel }),
			stencils: newMinimalStencilsDir,
		})
	}

	const chairMarker = "THE-CHAIR-STENCIL-WAS-EDITED-ON-DISK"
	rows = append(rows,
		seatRow{
			name: "a planted PATTERN.md reaches the chair prompt before Step 1", table: discussionSeats, anchorRel: "backend",
			cfg: seatConfig(withAdvisors(1)),
			plant: func(t *testing.T, layout *lymcwd.Location, _ string) {
				writeSeatFile(t, filepath.Join(layout.WorktreePath(), "PATTERN.md"), "- PATTERN-sample: a rule\n")
			},
			check: func(t *testing.T, b builtSeats) {
				requireHolds(t, "chair prompt", b.prompts[""], "check every design decision against these")
				requireOrder(t, b.prompts[""], "- PATTERN-sample: a rule", "## Step 1")
			},
		},
		seatRow{
			name: "a declared PATTERN change reaches the chair's pattern_directive", table: discussionSeats, anchorRel: "backend",
			cfg: seatConfig(withAdvisors(1)),
			plant: func(t *testing.T, layout *lymcwd.Location, _ string) {
				writeDeclaredPatternRecord(t, layout, declaredBullet)
			},
			check: func(t *testing.T, b builtSeats) {
				requireHolds(t, "pattern_directive", b.table.Values["pattern_directive"], declaredBullet)
			},
		},
		seatRow{
			name: "a malformed PATTERN changes section still launches the chair that mends it", table: discussionSeats, anchorRel: "backend",
			cfg: seatConfig(withAdvisors(1)),
			plant: func(t *testing.T, layout *lymcwd.Location, _ string) {
				writeDeclaredPatternRecord(t, layout, malformedDeclaredBullet)
			},
			check: func(t *testing.T, b builtSeats) {
				if directive := b.table.Values["pattern_directive"]; directive == "" || strings.Contains(directive, malformedDeclaredBullet) {
					t.Errorf("pattern_directive = %q; want the directive without the malformed bullet", directive)
				}
			},
		},
		seatRow{
			name: "an on-disk edit of the chair stencil reaches the chair prompt", table: discussionSeats, anchorRel: "backend",
			cfg: seatConfig(withAdvisors(1)),
			plant: func(t *testing.T, _ *lymcwd.Location, stencilsDir string) {
				writeSeatFile(t, filepath.Join(stencilsDir, "loom", discussionChairStencil+".md"), "<!-- banner -->\n\n"+chairMarker+"\n{{template \"seat-directive-chair\"}}\n")
			},
			check: func(t *testing.T, b builtSeats) {
				requireHolds(t, "chair prompt", b.prompts[""], chairMarker)
			},
		},
		seatRow{
			name: "the friction note path reaches the lead prompt", table: discussionSeats, anchorRel: "backend",
			cfg: seatConfig(func(c *Config) { c.Friction.Model = "sonnet[medium]" }),
			check: func(t *testing.T, b builtSeats) {
				requireHolds(t, "lead prompt", b.prompts[""], friction.NotePath(LoomFrictionDir(b.layout), "Discussion-Write"))
			},
		},
	)

	// Two advisors are configured throughout, so the lens key is told apart from the advisors:
	// the lead alone forks, and the advisors never do.
	for _, lensKey := range []string{"", templateDiscussionFan} {
		rows = append(rows, seatRow{
			name: fmt.Sprintf("lens key %q forks from the lead alone", lensKey), table: discussionSeats, anchorRel: "backend",
			cfg:   seatConfig(withAdvisors(2), func(c *Config) { c.Discussion.Lenses = lensKey }),
			check: checkDiscussionForks(lensKey != ""),
		})
	}

	// The advisors stay on Claude, so a builder that passed an advisor's engine would fail the row.
	rows = append(rows, seatRow{
		name: "a codex chair gets the twill directive worded for codex", table: discussionSeats, anchorRel: "backend",
		cfg: seatConfig(withAdvisors(2), func(c *Config) {
			c.Discussion.Model = "sol"
			c.Discussion.Lenses = templateDiscussionFan
		}),
		check: func(t *testing.T, b builtSeats) { requireCodexForkWording(t, b.prompts[""]) },
	})

	// A fixer clearing the gate drops the validator loop from the chair's prompt:
	// the self-check step's command block, the spawn point's validator clause and the closing step.
	for _, fixerOn := range []bool{false, true} {
		rows = append(rows, seatRow{
			name: fmt.Sprintf("fixerOn=%v", fixerOn), table: discussionSeats, anchorRel: "backend", fixerOn: fixerOn,
			cfg: seatConfig(withAdvisors(2), func(c *Config) { c.Discussion.Lenses = templateDiscussionFan }),
			check: checkValidatorLoop(fixerOn,
				"```bash\nlym loom validate-discussion\n```", "`lym loom validate-discussion` passes per Step 6", "again until it passes"),
		})
	}

	templateFan := resolveTemplateFan(t, templateDiscussionFan)
	for _, lensRow := range []struct {
		name, fan, lensesYAML, boardYAML string
		wantLenses                       []string
	}{
		{name: "template fan without lenses.yaml", wantLenses: lensNames(templateFan)},
		{name: "lenses.yaml redefines the fan", lensesYAML: "fans:\n  twill-discussion: [board-scope]\n", wantLenses: []string{"board-scope"}},
		{name: "the fan lives only in the repo default", boardYAML: "fans:\n  twill-discussion: [board-scope]\n", wantLenses: []string{"board-scope"}},
		{name: "the key names a fan of lenses.yaml's own", fan: "writer-lenses", lensesYAML: "fans:\n  writer-lenses: [board-scope]\n", wantLenses: []string{"board-scope"}},
	} {
		fan := lensRow.fan
		if fan == "" {
			fan = templateDiscussionFan
		}
		var dropped []string
		if lensRow.lensesYAML != "" || lensRow.boardYAML != "" {
			for _, lens := range templateFan {
				if lens.Name != "board-scope" {
					dropped = append(dropped, lens.Name)
				}
			}
		}
		rows = append(rows, seatRow{
			name: "lens review, " + lensRow.name, table: discussionSeats, anchorRel: "backend",
			cfg:             seatConfig(func(c *Config) { c.Discussion.Lenses = fan }),
			lensesYAML:      lensRow.lensesYAML,
			boardLensesYAML: lensRow.boardYAML,
			check:           checkDiscussionLensReview(lensRow.wantLenses, dropped),
		})
	}
	return rows
}

// checkDiscussionSeats returns a row check that the table, its seats and their prompts
// are those of a discussion with that many advisors, interactive or autonomous.
func checkDiscussionSeats(advisors int, interactive bool) func(*testing.T, builtSeats) {
	return func(t *testing.T, b builtSeats) {
		table, layout := b.table, b.layout
		if table.RolePrefix != discussionRole || table.Segment != segmentcolor.Discussion || table.Timeout != 480*time.Minute || table.Interactive != interactive {
			t.Errorf("table prefix/segment/timeout/interactive = %q/%q/%s/%v; want %q/%q/480m0s/%v", table.RolePrefix, table.Segment, table.Timeout, table.Interactive, discussionRole, segmentcolor.Discussion, interactive)
		}
		if want := []string{"pattern_directive", "project_directive", "goal_directive", "friction_directive", "twill_directive"}; !slices.Equal(table.Optional, want) {
			t.Errorf("table.Optional = %v; want %v", table.Optional, want)
		}
		if len(table.Seats) != 1+advisors {
			t.Fatalf("table has %d seats; want the chair and %d advisors", len(table.Seats), advisors)
		}

		chair := table.Chair()
		var wantNotes []string
		for _, advisor := range discussionAdvisors[:advisors] {
			wantNotes = append(wantNotes, DiscussionAdvisorNotes(layout, advisor.Name))
		}
		if want := []string{DiscussionDecisionRecord(layout), DiscussionSupportLog(layout), DiscussionRelevant(layout)}; !slices.Equal(chair.Outputs, want) {
			t.Errorf("chair outputs = %v; want %v", chair.Outputs, want)
		}
		if !slices.Equal(chair.Inputs, wantNotes) {
			t.Errorf("chair inputs = %v; want every advisor's notes file %v", chair.Inputs, wantNotes)
		}
		if chair.ForkSubagents {
			t.Errorf("chair ForkSubagents = true; want no forks without a lens key")
		}
		if chair.ConfigRole != agentconfig.RoleDiscussion || len(chair.Skills) != 0 || chair.Engine != "claude" || chair.Model == "" || chair.Effort != "high" || chair.Stencil != discussionChairStencil {
			t.Errorf("chair config role/skills/engine/model/effort/stencil = %q/%v/%q/%q/%q/%q; want %q, no skills, claude, a model, high and %q", chair.ConfigRole, chair.Skills, chair.Engine, chair.Model, chair.Effort, chair.Stencil, agentconfig.RoleDiscussion, discussionChairStencil)
		}
		if role := seatengine.SeatRole(table.RolePrefix, chair.Name); chair.Name != "" || role != "discussion" {
			t.Errorf("lead name %q and role %q; want no name and the role discussion", chair.Name, role)
		}
		if want := (shuttleengine.ModelKey{Module: "motif", Key: "discussion.model"}); chair.ModelKey != want {
			t.Errorf("chair ModelKey = %+v; want %+v", chair.ModelKey, want)
		}
		for n, want := range discussionAdvisors[:advisors] {
			advisor := table.Seats[n+1]
			if wantKey := (shuttleengine.ModelKey{Module: "motif", Key: "discussion.advisors", Entry: want.Name}); advisor.ModelKey != wantKey {
				t.Errorf("advisor %q ModelKey = %+v; want %+v", want.Name, advisor.ModelKey, wantKey)
			}
			if advisor.Name != want.Name || advisor.Stencil != discussionAdvisorStencil || !slices.Equal(advisor.Outputs, []string{DiscussionAdvisorNotes(layout, want.Name)}) || advisor.ConfigRole != agentconfig.RoleDiscussionAdvisor || len(advisor.Skills) != 0 || advisor.Engine != "claude" || advisor.Model == "" || advisor.ForkSubagents {
				t.Errorf("advisor %q = %+v; want its stencil, its notes file as the only output, the discussion-advisor config role and no skills, the claude engine, a model and no forks", want.Name, advisor)
			}
			if role := seatengine.SeatRole(table.RolePrefix, advisor.Name); role != "discussion-"+want.Name {
				t.Errorf("advisor %q role = %q; want %q", want.Name, role, "discussion-"+want.Name)
			}
			if notesName := filepath.Base(DiscussionAdvisorNotes(layout, want.Name)); notesName != "advisor-"+want.Name+".md" {
				t.Errorf("advisor %q notes file = %q; want %q", want.Name, notesName, "advisor-"+want.Name+".md")
			}
		}
		if advisors == 2 && table.Seats[1].Effort == table.Seats[2].Effort {
			t.Errorf("advisor efforts = %q and %q; want each advisor's own resolved effort", table.Seats[1].Effort, table.Seats[2].Effort)
		}

		if got := table.Values["specs_dir"]; got != seatSpecsDir {
			t.Errorf("table.Values[\"specs_dir\"] = %q; want %q", got, seatSpecsDir)
		}
		if got, want := table.Values["relevant_path"], DiscussionRelevant(layout); got != want {
			t.Errorf("table.Values[\"relevant_path\"] = %q; want %q", got, want)
		}

		chairPrompt := b.prompts[""]
		chairWants := []string{strings.TrimSpace(heddleengine.Glossary()), "`ly:orch`", seatSlug, DiscussionDecisionRecord(layout), DiscussionSupportLog(layout), seatSpecsDir, modeRules(!interactive), `model: "haiku"`}
		for n, notes := range wantNotes {
			chairWants = append(chairWants, "ly:"+seatSlug+":discussion-"+discussionAdvisors[n].Name, notes)
		}
		requireHolds(t, "chair prompt", chairPrompt, chairWants...)
		if strings.Contains(chairPrompt, modeRules(interactive)) {
			t.Errorf("chair prompt carries the %v-mode text; want only the %v-mode text", interactive, !interactive)
		}
		advisorSentence := strings.TrimPrefix(discussionModeRules(true, true), modeRules(true))
		if has, want := strings.Contains(chairPrompt, advisorSentence), !interactive && advisors > 0; has != want {
			t.Errorf("chair prompt carries the advisor sentence = %v; want %v", has, want)
		}
		for _, advisor := range discussionAdvisors[:advisors] {
			requireHolds(t, "advisor "+advisor.Name+" prompt", b.prompts[advisor.Name], "`ly:"+seatSlug+":discussion`", DiscussionAdvisorNotes(layout, advisor.Name), seatSlug)
		}
		for seat, prompt := range b.prompts {
			unexpected := prompt
			if seat == chair.Name {
				// The chair's role starts with this skill loaded, so its prompt may point at it.
				unexpected = strings.ReplaceAll(prompt, "`scribe:testing`", "")
			}
			if strings.Contains(prompt, "{{") || strings.Contains(unexpected, "scribe:") || strings.Contains(prompt, "--auto") || unboundedAskOperator(prompt) {
				t.Errorf("%s prompt carries an unrendered marker, a skill name its role does not load, --auto or an ask-the-operator sentence:\n%s", seat, prompt)
			}
		}
		if strings.Contains(strings.ToLower(chairPrompt), "twill") {
			t.Errorf("chair prompt carries twill text; want none")
		}
		if !strings.Contains(chairPrompt, "\n\n## Step 5") || strings.Contains(chairPrompt, "\n\n\n## Step 5") {
			t.Errorf("chair prompt does not hold exactly one blank line before Step 5")
		}
	}
}

// checkDiscussionForks returns a row check that, in a table with two advisors,
// the lead forks exactly when lensed is set, and the advisors never do.
func checkDiscussionForks(lensed bool) func(*testing.T, builtSeats) {
	return func(t *testing.T, b builtSeats) {
		if len(b.table.Seats) != 3 {
			t.Fatalf("table has %d seats; want the lead and its two advisors", len(b.table.Seats))
		}
		for index, seat := range b.table.Seats {
			want := index == 0 && lensed
			if seat.ForkSubagents != want {
				t.Errorf("seat %d ForkSubagents = %v; want %v", index, seat.ForkSubagents, want)
			}
			if gotWake := slices.Contains(seat.Requires, shuttleengine.RequirementBackgroundWake); gotWake != want {
				t.Errorf("seat %d requires background-wake = %v (Requires %v); want exactly when the lead is lensed (%v)", index, gotWake, seat.Requires, want)
			}
			if _, has := seat.Values[twilldirective.MarkerName]; has != want {
				t.Errorf("seat %d carries the twill directive = %v; want %v", index, has, want)
			}
		}
		if has := strings.Contains(b.prompts[""], "## Lens review by forks"); has != lensed {
			t.Errorf("lead prompt carries the twill block = %v; want %v", has, lensed)
		}
		for _, advisor := range discussionAdvisors {
			requireLacks(t, "advisor "+advisor.Name+" prompt", b.prompts[advisor.Name], "## Lens review by forks")
		}
	}
}

// checkDiscussionLensReview returns a row check that the lead prompt holds the lens review,
// listing wantLenses in order and no other lens of dropped.
func checkDiscussionLensReview(wantLenses, dropped []string) func(*testing.T, builtSeats) {
	return func(t *testing.T, b builtSeats) {
		layout, prompt := b.layout, b.prompts[""]
		requireLenses(t, prompt, wantLenses, dropped)
		record, log := DiscussionDecisionRecord(layout), DiscussionSupportLog(layout)
		requireHolds(t, "twill lead prompt", prompt,
			stencilstore.Path(b.stencilsDir, "loom-rubric-discussion-review"),
			"`lym loom validate-discussion` per `Step 6`",
			"per `Step 5`",
			"`"+record+"`",
			"`"+log+"`",
			"finishes writing `"+record+"`, `"+log+"` and `"+DiscussionRelevant(layout)+"` per",
			"Fix the record, or reject the finding with a one-line reason.",
			"a severity (`BLOCKING`, `MEDIUM` or `LOW`)",
			"verbatim to `"+lensreport.PathPattern(log)+"`",
			"`"+stencilstore.Path(seatSpecsDir, lensreport.SpecName)+"` defines",
			modeRules(true)+"\n\n## Lens review by forks",
		)
		requireLacks(t, "twill lead prompt", prompt, "fork0")
		requireOrder(t, prompt, modeRules(true), "## Lens review by forks", "## Step 5")
	}
}

// checkValidatorLoop returns a row check that the lead prompt holds every loop line exactly when the fixer is off,
// and the gated self-check step exactly when it is on.
func checkValidatorLoop(fixerOn bool, loopLines ...string) func(*testing.T, builtSeats) {
	return func(t *testing.T, b builtSeats) {
		for _, line := range loopLines {
			if has := strings.Contains(b.prompts[""], line); has == fixerOn {
				t.Errorf("lead prompt carries %q = %v; want it exactly when the fixer is off", line, has)
			}
		}
		if has := strings.Contains(b.prompts[""], "Run no validator yourself"); has != fixerOn {
			t.Errorf("lead prompt carries the gated self-check step = %v; want %v", has, fixerOn)
		}
	}
}

// discussionRefusalRows returns the discussion table's rows that expect a refusal.
func discussionRefusalRows() []seatRow {
	setModel := func(model string) func(*Config) {
		return func(c *Config) { c.Discussion.Model = model }
	}
	setFan := func(fan string) func(*Config) {
		return func(c *Config) { c.Discussion.Lenses = fan }
	}
	fanRefusal := []string{"discussion.lenses", templateDiscussionFan, "lenses.yaml", `set the key to ""`}
	rows := []seatRow{
		{name: "empty slug", emptySlug: true, wantErr: []string{"slug must not be empty"}},
		{name: "goal interview with no operator", cfg: seatConfig(func(c *Config) { c.Discussion.GoalInterview = true }),
			wantErr: []string{"motif.discussion.goal_interview", "way forward: set motif.discussion.interactive to true"}},
		{name: "missing stencils directory", wantErr: []string{"pattern-directive-designer"},
			stencils: func(t *testing.T) string { return filepath.Join(t.TempDir(), "does-not-exist") },
			plant: func(t *testing.T, layout *lymcwd.Location, _ string) {
				writeSeatFile(t, filepath.Join(layout.WorktreePath(), "PATTERN.md"), "- PATTERN-sample: a rule\n")
			}},
		{name: "unparsable chair model", cfg: seatConfig(setModel("opus[effort")), wantErr: []string{"discussion role model-spec"}},
		{name: "advisor the registry does not define", wantErr: []string{"discussion.advisors", "entry 2", "ghost", "set the entry's model to a model-spec the registry defines"},
			cfg: seatConfig(func(c *Config) {
				c.Discussion.Advisors = DiscussionAdvisorList{{Name: "critic", Model: "sonnet[low]"}, {Name: "skeptic", Model: "ghost"}}
			})},
		{name: "lens fan with a lenses.yaml that does not parse", cfg: seatConfig(setFan(templateDiscussionFan)), lensesYAML: "fans: [unterminated\n", wantErr: fanRefusal},
		{name: "lens fan naming an undefined lens", cfg: seatConfig(setFan(templateDiscussionFan)), lensesYAML: "fans:\n  twill-discussion:\n    - no-such-lens\n", wantErr: append([]string{"no-such-lens"}, fanRefusal...)},
		{name: "lens fan missing from lenses.yaml and the template", cfg: seatConfig(setFan("no-such-fan")), wantErr: []string{"discussion.lenses", "no-such-fan", "lenses.yaml", "define the fan and its lenses in lenses.yaml", `set the key to ""`}},
		{name: "lens fan with no lenses", cfg: seatConfig(setFan(templateDiscussionFan)), lensesYAML: "fans:\n  twill-discussion: []\n", wantErr: fanRefusal},
	}
	for i := range rows {
		rows[i].table, rows[i].anchorRel = discussionSeats, "backend"
		if rows[i].cfg.SubagentModel == "" {
			rows[i].cfg = seatConfig(withAdvisors(1))
		}
	}
	return rows
}

// checkGoalApprovalSeat checks that the approval table is one interactive session ending on the approval note.
// It checks too that the prompt names what the session needs.
func checkGoalApprovalSeat(t *testing.T, b builtSeats) {
	if len(b.table.Seats) != 1 || !b.table.Interactive || !slices.Equal(b.table.Chair().Outputs, []string{GoalApproval(b.layout)}) {
		t.Errorf("table = %+v; want one interactive seat that ends on %s", b.table, GoalApproval(b.layout))
	}
	prompt := b.prompts[""]
	requireHolds(t, "prompt", prompt, "`goal-project`", DiscussionDecisionRecord(b.layout), GoalApprovalPhrase, modeRules(false))
	if strings.Contains(prompt, "{{") || unboundedAskOperator(prompt) {
		t.Errorf("prompt carries an unrendered marker or an ask-the-operator sentence:\n%s", prompt)
	}
}

// raddleRows returns the raddle table's rows and the rows for RaddleModeAt.
func raddleRows() []seatRow {
	const reason = "the board moved: the entry other was revised"
	cfg := seatConfig()
	var rows []seatRow
	for _, mode := range []RaddleMode{RaddleModeAuto, RaddleModeParent} {
		for _, returnReason := range []string{"", reason} {
			rows = append(rows, seatRow{
				name: fmt.Sprintf("%s, return reason %q", mode, returnReason), table: raddleSeats, anchorRel: "backend",
				cfg: cfg, mode: mode, returnReason: returnReason,
				check: checkRaddleSeats(mode, returnReason),
			})
		}
	}
	rows = append(rows, seatRow{name: "an empty slug is refused", table: raddleSeats, anchorRel: "backend", cfg: cfg, mode: RaddleModeAuto, emptySlug: true, wantErr: []string{}})

	// The raddle mode follows the auto-approve setting, read once whatever it answers.
	errSetting := errors.New("setting unreadable")
	for _, tt := range []struct {
		name    string
		auto    bool
		autoErr error
		want    RaddleMode
	}{
		{"the key on is auto", true, nil, RaddleModeAuto},
		{"the key off is parent", false, nil, RaddleModeParent},
		{"the setting error passes through", false, errSetting, ""},
	} {
		rows = append(rows, seatRow{name: "mode, " + tt.name, check: func(t *testing.T, _ builtSeats) {
			reads := 0
			got, err := RaddleModeAt(func() (bool, error) {
				reads++
				return tt.auto, tt.autoErr
			})
			if got != tt.want || !errors.Is(err, tt.autoErr) || reads != 1 {
				t.Errorf("RaddleModeAt() = %q, %v with %d setting reads; want %q, %v with 1", got, err, reads, tt.want, tt.autoErr)
			}
		}})
	}
	return rows
}

// checkRaddleSeats returns a row check that the table, its lead and the lead prompt
// are those of a raddle in mode with returnReason, which is empty for none.
func checkRaddleSeats(mode RaddleMode, returnReason string) func(*testing.T, builtSeats) {
	return func(t *testing.T, b builtSeats) {
		table, layout := b.table, b.layout
		if table.RolePrefix != raddleRole || table.Segment != segmentcolor.Discussion || table.Timeout != 480*time.Minute || table.Interactive {
			t.Errorf("table prefix/segment/timeout/interactive = %q/%q/%s/%v; want %q/%q/480m0s/false", table.RolePrefix, table.Segment, table.Timeout, table.Interactive, raddleRole, segmentcolor.Discussion)
		}
		if want := []string{"return_note"}; !slices.Equal(table.Optional, want) {
			t.Errorf("table.Optional = %v; want %v", table.Optional, want)
		}
		if len(table.Seats) != 1 {
			t.Fatalf("table has %d seats; want the one lead", len(table.Seats))
		}
		seat := table.Chair()
		wantOutput := RaddleProposal(layout)
		if mode != RaddleModeAuto {
			wantOutput = RaddleApproval(layout)
		}
		if !slices.Equal(seat.Outputs, []string{wantOutput}) {
			t.Errorf("seat outputs = %v; want only %q", seat.Outputs, wantOutput)
		}
		if want := (shuttleengine.ModelKey{Module: "loom", Key: "raddle.model"}); seat.ModelKey != want {
			t.Errorf("seat ModelKey = %+v; want %+v", seat.ModelKey, want)
		}
		if seat.Name != "" || seat.Stencil != raddleStencil || seat.Engine != "claude" || seat.Model == "" || seat.Effort != "high" || seat.ConfigRole != agentconfig.RoleRaddle || len(seat.Skills) != 0 || seat.ForkSubagents {
			t.Errorf("seat = %+v; want the lead with the raddle stencil, claude, a model, high effort, its skills and no forks", seat)
		}
		if got, want := table.Values["return_note"] != "", returnReason != ""; got != want {
			t.Errorf("return_note set = %v; want %v", got, want)
		}

		prompt := b.prompts[""]
		wants := []string{"`ly:orch`", seatSlug, DiscussionDecisionRecord(layout), RaddleProposal(layout), seatSpecsDir + "/raddle/raddle-proposal-spec.md", `model: "haiku"`, raddleModeRules(mode, RaddleProposal(layout))}
		if returnReason != "" {
			wants = append(wants, returnReason)
		}
		if returnReason != "" && mode == RaddleModeAuto {
			wants = append(wants, RaddleReturnedProposal(layout))
		}
		requireHolds(t, "prompt", prompt, wants...)
		for _, other := range []RaddleMode{RaddleModeAuto, RaddleModeParent} {
			if other != mode {
				requireLacks(t, "prompt", prompt, raddleModeRules(other, RaddleProposal(layout)))
			}
		}
		if strings.Contains(prompt, "{{") || strings.Contains(prompt, "scribe:") || unboundedAskOperator(prompt) {
			t.Errorf("prompt carries an unrendered marker, a skill name or an ask-the-operator sentence:\n%s", prompt)
		}
	}
}

// withParts sets the depth, part cap and part-table model of arras.parts.
func withParts(depth string, max int) func(*Config) {
	return func(c *Config) { c.Parts.Depth, c.Parts.Max = depth, max }
}

// partsRows returns the parts table's rows.
func partsRows() []seatRow {
	rows := []seatRow{{
		name: "the lead's role, segment, timeout, inputs, output and model", anchorRel: "backend",
		cfg: seatConfig(withParts("light", 4)),
		check: func(t *testing.T, b builtSeats) {
			table, layout := b.table, b.layout
			if table.RolePrefix != "parts" || table.Segment != segmentcolor.Plan || table.Timeout != 120*time.Minute || table.Interactive {
				t.Errorf("table role/segment/timeout/interactive = %q/%q/%s/%v; want parts/%q/2h0m0s/false", table.RolePrefix, table.Segment, table.Timeout, table.Interactive, segmentcolor.Plan)
			}
			if len(table.Seats) != 1 {
				t.Fatalf("table has %d seats; want the lead alone", len(table.Seats))
			}
			lead := table.Chair()
			if len(lead.Outputs) != 1 {
				t.Fatalf("lead outputs = %v; want the parts file alone", lead.Outputs)
			}
			requireUnderAnchor(t, layout, lead.Outputs[0])
			if want := []string{DiscussionDecisionRecord(layout), DiscussionRelevant(layout)}; !slices.Equal(lead.Inputs, want) {
				t.Errorf("lead inputs = %v; want the decision record and the relevant list %v", lead.Inputs, want)
			}
			if lead.Model != "sonnet" || lead.Effort != "low" {
				t.Errorf("lead model/effort = %q/%q; want sonnet/low from parts: sonnet[low]", lead.Model, lead.Effort)
			}
			if want := (shuttleengine.ModelKey{Module: "arras", Key: "parts.model"}); lead.ModelKey != want {
				t.Errorf("lead ModelKey = %+v; want %+v", lead.ModelKey, want)
			}
			if lead.ForkSubagents {
				t.Error("lead ForkSubagents = true; want false")
			}
		},
	}}
	for depth, other := range map[string]string{"light": "medium", "medium": "light"} {
		rows = append(rows, seatRow{
			name: "the " + depth + " depth fragment and parts_max reach the prompt",
			cfg:  seatConfig(withParts(depth, 7)),
			check: func(t *testing.T, b builtSeats) {
				requireHolds(t, "prompt", b.prompts[""], fragmentText(t, b.stencilsDir, "loom-fragment-parts-"+depth), "Hold at most 7 parts.")
				requireLacks(t, "prompt", b.prompts[""], fragmentText(t, b.stencilsDir, "loom-fragment-parts-"+other))
			},
		})
	}
	rows = append(rows,
		seatRow{
			name: "a stencils directory without the chosen fragment fails the table naming it",
			cfg:  seatConfig(withParts("medium", 6)),
			plant: func(t *testing.T, _ *lymcwd.Location, stencilsDir string) {
				stencilkit.Remove(t, stencilsDir, "loom-fragment-parts-medium")
			},
			wantErr: []string{"loom-fragment-parts-medium"},
		},
		seatRow{
			name:     "a stencils directory without the friction stencil leaves the friction directive empty",
			cfg:      seatConfig(func(c *Config) { c.Friction.Model = "sonnet[medium]" }),
			stencils: newMinimalStencilsDir,
			check: func(t *testing.T, b builtSeats) {
				if got := b.table.Values[friction.MarkerName]; got != "" {
					t.Errorf("friction directive = %q; want empty", got)
				}
			},
		},
	)
	for i := range rows {
		rows[i].table = partsSeats
	}
	return rows
}

// twoPartsFile is a parts file of two parts, alpha then beta.
const twoPartsFile = `# Parts: Demo

## Split note

The task splits along its two modules.

## Part: alpha

- Decisions: D1
- Takes in: the decision record
- Delivers: the alpha behaviour
- Exports:
  - ` + "`plan:internal/a#NewA`" + `
- Area:
  - ` + "`internal/a`" + `

## Part: beta

- Decisions: D2
- Takes in: alpha's export
- Delivers: the beta behaviour
- Depends on: alpha
- Area:
  - ` + "`internal/b`" + `
`

// writePartsFile writes content as the parts file of layout.
func writePartsFile(t *testing.T, layout *lymcwd.Location, content string) {
	t.Helper()
	writeSeatFile(t, partsparser.File(layout.AnchorPath()), content)
}

// plantTwoParts writes twoPartsFile as the parts file of layout.
func plantTwoParts(t *testing.T, layout *lymcwd.Location, _ string) {
	t.Helper()
	writePartsFile(t, layout, twoPartsFile)
}

// partsPlanHooks are the per-part hooks a row passes to the parts plan table.
// They record the parts a gate or an accept was built for and the parts whose accept ran.
type partsPlanHooks struct {
	gated, accepts, accepted []string
}

// gates records part and returns one gate, named "gate-" followed by part.
func (h *partsPlanHooks) gates(part string) (shuttleengine.GateSpec, error) {
	h.gated = append(h.gated, part)
	return shuttleengine.GateSpec{{Name: "gate-" + part}}, nil
}

// accept records part and returns an accept that records part as accepted when called.
func (h *partsPlanHooks) accept(part string) func(shuttleengine.Result) error {
	h.accepts = append(h.accepts, part)
	return func(shuttleengine.Result) error {
		h.accepted = append(h.accepted, part)
		return nil
	}
}

// findingsPath returns the gate findings path of part.
func (h *partsPlanHooks) findingsPath(part string) string {
	return "/findings/" + part + ".md"
}

// withTimeouts returns a config edit that sets plan.timeout_min and parts.chair_timeout_min.
func withTimeouts(planTimeoutMin int, chairTimeoutMin *int) func(*Config) {
	return func(c *Config) { c.Plan.TimeoutMin, c.Parts.ChairTimeoutMin = planTimeoutMin, chairTimeoutMin }
}

// partsPlanRows returns the parts plan table's rows.
func partsPlanRows() []seatRow {
	rows := []seatRow{{
		name: "one writer seat per part in file order, and the chair over every part overview", anchorRel: "backend",
		cfg: seatConfig(), plant: plantTwoParts, check: checkPartsPlanSeats,
	}}

	minutes := func(n int) *int { return &n }
	for _, tt := range []struct {
		name            string
		planTimeoutMin  int
		chairTimeoutMin *int
		runTimeout      time.Duration
		wantWriters     time.Duration
		wantChair       time.Duration
	}{
		{"unset chair takes twice plan.timeout_min", 120, nil, time.Hour, 120 * time.Minute, 240 * time.Minute},
		{"unset chair with plan.timeout_min 0 takes twice the run timeout", 0, nil, 90 * time.Minute, 90 * time.Minute, 180 * time.Minute},
		{"a set chair timeout above the plan timeout is kept", 120, minutes(300), time.Hour, 120 * time.Minute, 300 * time.Minute},
	} {
		rows = append(rows, seatRow{
			name: tt.name, cfg: seatConfig(withTimeouts(tt.planTimeoutMin, tt.chairTimeoutMin)), runTimeout: tt.runTimeout, plant: plantTwoParts,
			check: func(t *testing.T, b builtSeats) {
				if b.table.Timeout != tt.wantWriters || b.table.Chair().Timeout != tt.wantChair {
					t.Errorf("table and chair timeouts = %s and %s; want %s and %s", b.table.Timeout, b.table.Chair().Timeout, tt.wantWriters, tt.wantChair)
				}
			},
		})
	}
	rows = append(rows,
		seatRow{
			name: "a set chair timeout not above the run timeout with plan.timeout_min 0 fails",
			cfg:  seatConfig(withTimeouts(0, minutes(90))), runTimeout: 90 * time.Minute, plant: plantTwoParts,
			wantErr: []string{"parts.chair_timeout_min"},
		},
		seatRow{
			name: "an absent parts file is refused with its way forward", cfg: seatConfig(),
			wantErr: []string{"way forward:", "lym loom goto --to Parts-Write", "lym reed remove --name"},
		},
		seatRow{
			name: "a malformed parts file is refused with its way forward", cfg: seatConfig(),
			plant: func(t *testing.T, layout *lymcwd.Location, _ string) {
				writePartsFile(t, layout, "not a parts file\n")
			},
			wantErr: []string{"way forward:", "lym loom validate-parts", "lym reed remove --name"},
		},
	)
	for i := range rows {
		rows[i].table = partsPlanSeats
	}
	return rows
}

// checkPartsPlanSeats checks that the table, its seats and their prompts are those of a chair
// and one writer per part of twoPartsFile.
func checkPartsPlanSeats(t *testing.T, b builtSeats) {
	table, layout, hooks := b.table, b.layout, b.hooks
	if table.RolePrefix != PartsPlanRole || table.Segment != segmentcolor.Plan || table.Interactive {
		t.Errorf("table role/segment/interactive = %q/%q/%v; want %s/%q/false", table.RolePrefix, table.Segment, table.Interactive, PartsPlanRole, segmentcolor.Plan)
	}
	if len(table.Seats) != 3 {
		t.Fatalf("table has %d seats; want the chair and two writers", len(table.Seats))
	}

	chair := table.Chair()
	if len(chair.Inputs) != 4 || len(chair.Outputs) != 1 {
		t.Fatalf("chair inputs/outputs = %v/%v; want the record, the parts file, two overviews and the join record", chair.Inputs, chair.Outputs)
	}
	partsFile := chair.Inputs[1]
	if content, err := os.ReadFile(partsFile); err != nil || string(content) != twoPartsFile {
		t.Errorf("chair input %q = %q, %v; want the planted parts file", partsFile, content, err)
	}
	requireUnderAnchor(t, layout, chair.Outputs[0])
	if chair.Inputs[0] != DiscussionDecisionRecord(layout) {
		t.Errorf("chair input 0 = %q; want the decision record", chair.Inputs[0])
	}
	if chair.Model != "opus" || chair.Effort != "high" || chair.ModelKey != (shuttleengine.ModelKey{Module: "arras", Key: "parts.chair"}) {
		t.Errorf("chair model/effort/key = %q/%q/%+v; want opus/high/arras parts.chair", chair.Model, chair.Effort, chair.ModelKey)
	}
	if chair.Writer || len(chair.Gate) != 0 {
		t.Errorf("chair writer/gate = %v/%v; want a plain lead with no gate", chair.Writer, chair.Gate)
	}

	parts := []string{"alpha", "beta"}
	for i, part := range parts {
		seat := table.Seats[i+1]
		if seat.Name != part || !seat.Writer || seat.Stencil != "loom-template-part-writer" {
			t.Errorf("seat %d name/writer/stencil = %q/%v/%q; want %q/true/loom-template-part-writer", i+1, seat.Name, seat.Writer, seat.Stencil, part)
		}
		if want := []string{chair.Inputs[i+2]}; !slices.Equal(seat.Outputs, want) {
			t.Errorf("seat %q outputs = %v; want the overview the chair reads %v", part, seat.Outputs, want)
		}
		requireUnderAnchor(t, layout, chair.Inputs[i+2])
		if want := []string{DiscussionDecisionRecord(layout), DiscussionRelevant(layout), partsFile}; !slices.Equal(seat.Inputs, want) {
			t.Errorf("seat %q inputs = %v; want %v", part, seat.Inputs, want)
		}
		if len(seat.Gate) != 1 || seat.Gate[0].Name != "gate-"+part {
			t.Errorf("seat %q gate = %v; want the entry gates(%q) built", part, seat.Gate, part)
		}
		if want := hooks.findingsPath(part); seat.GateFindingsPath != want {
			t.Errorf("seat %q GateFindingsPath = %q; want %q", part, seat.GateFindingsPath, want)
		}
		if seat.Model != "sonnet" || seat.Effort != "low" || seat.ModelKey != (shuttleengine.ModelKey{Module: "arras", Key: "parts.writer"}) {
			t.Errorf("seat %q model/effort/key = %q/%q/%+v; want sonnet/low/arras parts.writer", part, seat.Model, seat.Effort, seat.ModelKey)
		}
		if seat.ForkSubagents {
			t.Errorf("seat %q ForkSubagents = true; want false", part)
		}
		if err := seat.Accept(shuttleengine.Result{}); err != nil {
			t.Errorf("seat %q Accept() = %v; want the told accept's nil", part, err)
		}
		requireHolds(t, "writer "+part+" prompt", b.prompts[part], "`"+part+"`", chair.Inputs[i+2], filepath.Dir(chair.Inputs[i+2]))
	}
	if !slices.Equal(hooks.gated, parts) || !slices.Equal(hooks.accepts, parts) || !slices.Equal(hooks.accepted, parts) {
		t.Errorf("gates/accept builds/Accept calls = %v/%v/%v; want %v for each, in file order", hooks.gated, hooks.accepts, hooks.accepted, parts)
	}
	requireHolds(t, "chair prompt", b.prompts[""], chair.Outputs[0])
	for name, prompt := range b.prompts {
		requireLacks(t, "seat "+name+" prompt", prompt, "{{")
	}
}

// withPlanLenses returns a config edit that sets arras.plan.lenses.
func withPlanLenses(fan string) func(*Config) {
	return func(c *Config) { c.Plan.Lenses = fan }
}

// planRows returns the plan table's rows.
func planRows(t *testing.T) []seatRow {
	t.Helper()
	var rows []seatRow
	for _, anchorRel := range []string{"", "backend"} {
		for _, fan := range []string{"", templatePlanFan} {
			rows = append(rows, seatRow{
				name: fmt.Sprintf("lead under anchor %q with lens key %q", anchorRel, fan), anchorRel: anchorRel,
				cfg: seatConfig(withPlanLenses(fan)), check: checkPlanLead(fan != ""),
			})
		}
	}

	for _, tt := range []struct {
		name, anchorRel string
		// patternAt returns the root PATTERN.md is planted in;
		// nil plants none.
		patternAt func(*lymcwd.Location) string
	}{
		{"PATTERN.md at the worktree root", "", (*lymcwd.Location).WorktreePath},
		{"PATTERN.md at the worktree root of an anchored location", "backend", (*lymcwd.Location).WorktreePath},
		{"PATTERN.md under the anchor path alone is read", "backend", (*lymcwd.Location).AnchorPath},
		{"no PATTERN.md renders cleanly", "", nil},
	} {
		rows = append(rows, seatRow{
			name: tt.name, anchorRel: tt.anchorRel, cfg: seatConfig(),
			plant: func(t *testing.T, layout *lymcwd.Location, _ string) {
				if tt.patternAt != nil {
					writeTestPattern(t, tt.patternAt(layout))
				}
			},
			check: func(t *testing.T, b builtSeats) {
				prompt := b.prompts[""]
				requireHolds(t, "lead prompt", prompt, "Edit or Write")
				if tt.patternAt != nil {
					requireOrder(t, prompt, "## Constraints", "## Step 1")
					return
				}
				// Two adjacent empty optional markers (pattern_directive, friction_directive) leave one more blank line.
				requireLacks(t, "lead prompt", prompt, "## Constraints", "\n\n\n\n\n")
			},
		})
	}

	rows = append(rows,
		seatRow{
			name: "a declared PATTERN change reaches the lead's pattern_directive", cfg: seatConfig(),
			plant: func(t *testing.T, layout *lymcwd.Location, _ string) {
				writeDeclaredPatternRecord(t, layout, declaredBullet)
			},
			check: func(t *testing.T, b builtSeats) {
				requireHolds(t, "pattern_directive", b.table.Values["pattern_directive"], declaredBullet)
			},
		},
		seatRow{
			name: "a malformed PATTERN changes section fails the table", cfg: seatConfig(),
			plant: func(t *testing.T, layout *lymcwd.Location, _ string) {
				writeDeclaredPatternRecord(t, layout, malformedDeclaredBullet)
			},
			wantErr: []string{"lym loom validate-discussion"},
		},
	)

	for _, enabled := range []bool{true, false} {
		rows = append(rows, seatRow{
			name: fmt.Sprintf("friction enabled=%v", enabled),
			cfg: seatConfig(func(c *Config) {
				if enabled {
					c.Friction.Model = "sonnet[medium]"
				}
			}),
			check: func(t *testing.T, b builtSeats) {
				notePath := friction.NotePath(LoomFrictionDir(b.layout), "Plan-Write")
				if notePath == "" {
					t.Fatal("friction.NotePath() = \"\"; want a resolved path")
				}
				if has := strings.Contains(b.prompts[""], notePath); has != enabled {
					t.Errorf("lead prompt carries the friction note path = %v; want %v", has, enabled)
				}
				if !enabled {
					requireLacks(t, "lead prompt", b.prompts[""], "Friction note")
				}
			},
		})
	}
	rows = append(rows, seatRow{
		name: "a friction directive stencil that cannot be read does not fail the table",
		cfg:  seatConfig(func(c *Config) { c.Friction.Model = "sonnet[medium]" }), stencils: newMinimalStencilsDir,
	})

	// A fixer clearing the plan gate drops the validator loop from the prompt:
	// the self-check step's command block, the spawn point's validator clause and the closing step.
	// The dispute-evidence phrase naming the validator's output stays in both.
	for _, fixerOn := range []bool{false, true} {
		loop := checkValidatorLoop(fixerOn, "```bash\nlym loom validate-plan\n```", "`lym loom validate-plan` passes per", "again until it passes")
		rows = append(rows, seatRow{
			name: fmt.Sprintf("fixerOn=%v", fixerOn), cfg: seatConfig(withPlanLenses(templatePlanFan)), fixerOn: fixerOn,
			check: func(t *testing.T, b builtSeats) {
				loop(t, b)
				requireHolds(t, "lead prompt", b.prompts[""], "or the `lym loom validate-plan` output")
			},
		})
	}

	for _, snapshot := range []bool{true, false} {
		rows = append(rows, seatRow{
			name: fmt.Sprintf("snapshot directory told=%v", snapshot), cfg: seatConfig(), snapshot: snapshot,
			check: func(t *testing.T, b builtSeats) {
				bullet := "- `" + snapshotDir(b.layout) + "`"
				if has := strings.Contains(b.prompts[""], bullet); has != snapshot {
					t.Errorf("lead prompt carries %q = %v; want %v", bullet, has, snapshot)
				}
				requireLacks(t, "lead prompt", b.prompts[""], "{{")
			},
		})
	}

	templateFan := resolveTemplateFan(t, templatePlanFan)
	var templateNames []string
	for _, lens := range templateFan {
		templateNames = append(templateNames, lens.Name)
	}
	rows = append(rows,
		seatRow{
			name: "lens review, template fan without lenses.yaml", cfg: seatConfig(withPlanLenses(templatePlanFan)),
			check: checkPlanLensReview(templateNames, nil),
		},
		seatRow{
			name: "lens review, lenses.yaml redefines the fan", cfg: seatConfig(withPlanLenses(templatePlanFan)),
			lensesYAML: "fans:\n  twill-plan: [generic]\n",
			check:      checkPlanLensReview([]string{"generic"}, templateNames),
		},
		seatRow{
			name:  "a codex lead gets the twill directive worded for codex",
			cfg:   seatConfig(withPlanLenses(templatePlanFan), func(c *Config) { c.Plan.Model = "sol" }),
			check: func(t *testing.T, b builtSeats) { requireCodexForkWording(t, b.prompts[""]) },
		},
		seatRow{
			name: "tier lines render verbatim", cfg: seatConfig(), tiers: "- tier1: unit tests of {{.x}}\n- gate card: [1]",
			check: func(t *testing.T, b builtSeats) {
				requireHolds(t, "lead prompt", b.prompts[""], "- tier1: unit tests of {{.x}}\n- gate card: [1]")
			},
		},
		seatRow{
			name: "no tiers render none", cfg: seatConfig(),
			check: func(t *testing.T, b builtSeats) {
				requireHolds(t, "lead prompt", b.prompts[""], "gate lists follow:\nnone\n")
				requireLacks(t, "lead prompt", b.prompts[""], "\n- \n")
			},
		},
	)
	for i := range rows {
		rows[i].table = planSeats
	}
	return rows
}

// checkPlanLead returns a row check that the table, its lead and the lead prompt are those of a plan,
// with forks and the lens review exactly when wantForks is set.
func checkPlanLead(wantForks bool) func(*testing.T, builtSeats) {
	return func(t *testing.T, b builtSeats) {
		table, layout := b.table, b.layout
		if got, want := table.Values["relevant_path"], DiscussionRelevant(layout); got != want {
			t.Errorf("table.Values[\"relevant_path\"] = %q; want %q", got, want)
		}
		if len(table.Seats) != 1 {
			t.Fatalf("table has %d seats; want the lead alone", len(table.Seats))
		}

		lead := table.Chair()
		if role := seatengine.SeatRole(table.RolePrefix, lead.Name); lead.Name != "" || role != "plan" {
			t.Errorf("lead name %q and role %q; want no name and the role %q", lead.Name, role, "plan")
		}
		if lead.Engine != "claude" || lead.Model != "opus" || lead.Effort != "high" || lead.Version != "" {
			t.Errorf("lead engine/model/effort/version = %q/%q/%q/%q; want claude/opus/high/none", lead.Engine, lead.Model, lead.Effort, lead.Version)
		}
		if len(lead.Outputs) != 1 || filepath.Base(lead.Outputs[0]) != "00-overview.md" {
			t.Fatalf("lead outputs = %v; want the overview alone", lead.Outputs)
		}
		requireUnderAnchor(t, layout, lead.Outputs[0])
		if lead.ConfigRole != agentconfig.RolePlan || len(lead.Skills) != 0 {
			t.Errorf("lead config role/skills = %q/%v; want %q and no skills", lead.ConfigRole, lead.Skills, agentconfig.RolePlan)
		}
		if table.Segment != segmentcolor.Plan || table.Timeout != 120*time.Minute || table.Interactive {
			t.Errorf("table segment/timeout/interactive = %q/%s/%v; want %q/2h0m0s/false", table.Segment, table.Timeout, table.Interactive, segmentcolor.Plan)
		}
		if lead.ForkSubagents != wantForks {
			t.Errorf("lead ForkSubagents = %v; want %v", lead.ForkSubagents, wantForks)
		}
		if want := (shuttleengine.ModelKey{Module: "arras", Key: "plan.model"}); lead.ModelKey != want {
			t.Errorf("lead ModelKey = %+v; want %+v", lead.ModelKey, want)
		}
		if gotWake := slices.Contains(lead.Requires, shuttleengine.RequirementBackgroundWake); gotWake != wantForks {
			t.Errorf("lead requires background-wake = %v (Requires %v); want exactly when lenses are set", gotWake, lead.Requires)
		}

		prompt := b.prompts[""]
		requireHolds(t, "lead prompt", prompt, "`ly:orch`", DiscussionDecisionRecord(layout), lead.Outputs[0], filepath.Dir(lead.Outputs[0]), seatSpecsDir, `model: "haiku"`)
		if layout.AnchorRel != "" {
			requireLacks(t, "lead prompt", prompt, filepath.Join(layout.WorktreePath(), lymdirs.LymDirName))
		}
		// The Plan producer must never read the support log.
		requireLacks(t, "lead prompt", prompt, "{{", "support-log.md", DiscussionSupportLog(layout))
		if has := strings.Contains(prompt, "## Lens review by forks"); has != wantForks {
			t.Errorf("lead prompt carries the twill block = %v; want %v", has, wantForks)
		}
	}
}

// checkPlanLensReview returns a row check that the lead prompt holds the lens review,
// listing wantLenses in order and no other lens of dropped.
func checkPlanLensReview(wantLenses, dropped []string) func(*testing.T, builtSeats) {
	return func(t *testing.T, b builtSeats) {
		prompt := b.prompts[""]
		if !b.table.Chair().ForkSubagents {
			t.Error("lead ForkSubagents = false; want true")
		}
		requireLenses(t, prompt, wantLenses, dropped)

		overview := b.table.Chair().Outputs[0]
		planDir := filepath.Dir(overview)
		lensReview := filepath.Join(planDir, planparser.LensReviewFileName)
		wants := []string{
			stencilstore.Path(b.stencilsDir, "loom-rubric-plan-review"),
			lensReview,
			"`lym loom validate-plan --lens-review`",
			"`Step 2`",
			"`lym loom validate-plan` per `Step 5`",
			"`" + overview + "` last",
			"every file in `" + planDir + "`",
			"a `path:line` or glyph, a `PATTERN` entry, a test or caller the change would break, or the `lym loom validate-plan` output",
			planTwillSeverityRule,
			"verbatim to `" + lensreport.PathPattern(lensReview) + "`",
			"`" + stencilstore.Path(seatSpecsDir, lensreport.SpecName) + "` defines",
		}
		requireHolds(t, "twill lead prompt", prompt, append(wants, strings.Split(planTwillSpawnPoint, "\n")...)...)
		requireLacks(t, "twill lead prompt", prompt, "died before its lens spawn call")
		requireOrder(t, prompt, "## Step 2", "## Lens review by forks", "Spawn one fork, fork0", "## Step 3")
	}
}

// planRefusalRows returns the plan table's rows that expect a refusal for its model-spec, stencil or lens fan.
func planRefusalRows() []seatRow {
	setPlan := func(model, fan string) Config {
		return seatConfig(func(c *Config) { c.Plan.Model, c.Plan.Lenses = model, fan })
	}
	const model = "opus[effort=high]"
	fanRefusal := []string{"plan.lenses", templatePlanFan, "lenses.yaml", `set the key to ""`}
	rows := []seatRow{
		{name: "unparsable plan model-spec", cfg: setPlan("opus[effort", ""), wantErr: []string{"plan role model-spec"}},
		// The table builder reads no stencil, so this row's refusal comes from validating the table.
		{name: "missing stencil", cfg: setPlan(model, ""), refusedByValidate: true, wantErr: []string{"loom-template-plan"},
			plant: func(t *testing.T, _ *lymcwd.Location, stencilsDir string) {
				stencilkit.Remove(t, stencilsDir, planStencil)
			}},
		{name: "lens fan with a lenses.yaml that does not parse", cfg: setPlan(model, templatePlanFan), lensesYAML: "fans: [unterminated\n", wantErr: fanRefusal},
		{name: "lens fan naming an undefined lens", cfg: setPlan(model, templatePlanFan), lensesYAML: "fans:\n  twill-plan:\n    - no-such-lens\n", wantErr: append([]string{"no-such-lens"}, fanRefusal...)},
		{name: "lens fan missing from lenses.yaml and the template", cfg: setPlan(model, "no-such-fan"), wantErr: []string{"plan.lenses", "no-such-fan", "lenses.yaml", "define the fan and its lenses in lenses.yaml", `set the key to ""`}},
		{name: "lens fan with no lenses", cfg: setPlan(model, templatePlanFan), lensesYAML: "fans:\n  twill-plan: []\n", wantErr: fanRefusal},
	}
	for i := range rows {
		rows[i].table = planSeats
	}
	return rows
}

// seatConfig returns the config every seat row starts from, with each edit applied.
func seatConfig(edits ...func(*Config)) Config {
	cfg := Config{
		Discussion:    DiscussionConfig{Model: "opus[effort=high]", TimeoutMin: 480},
		Plan:          PlanConfig{Model: "opus[effort=high]", TimeoutMin: 120},
		Raddle:        RaddleConfig{Model: "opus[effort=high]"},
		Parts:         PartsConfig{Model: "sonnet[low]", Writer: "sonnet[low]", Chair: "opus[high]", Depth: "light", Max: 6},
		SubagentModel: "haiku",
	}
	for _, edit := range edits {
		edit(&cfg)
	}
	return cfg
}

// planTableLayout returns a location under a temp hub, anchored under anchorRel, whose anchor directory exists.
func planTableLayout(t *testing.T, anchorRel string) *lymcwd.Location {
	t.Helper()
	layout := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "repo", AnchorRel: anchorRel}
	if err := os.MkdirAll(layout.AnchorPath(), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", layout.AnchorPath(), err)
	}
	return layout
}

// seatGeometry returns the seat geometry for layout, naming a parent.
func seatGeometry(layout *lymcwd.Location, stencilsDir string) seatengine.Geometry {
	return seatengine.Geometry{
		WorktreeRoot: layout.WorktreePath(),
		AnchorPath:   layout.AnchorPath(),
		StencilsDir:  stencilsDir,
		// Every seat's edit directive is its engine's copy, so a seat naming no engine needs a default.
		DefaultEngine: "claude",
		ParentName:    "ly:orch",
		Shortname:     "ly",
		Slug:          seatSlug,
	}
}

// resolveTemplateFan returns the lenses of fan as the embedded lenses template defines it.
func resolveTemplateFan(t *testing.T, fan string) []lenses.Lens {
	t.Helper()
	config, err := lenses.Load(configengine.Dirs{Anchor: t.TempDir()})
	if err != nil {
		t.Fatalf("lenses.Load(dir without _lym) = _, %v; want nil error", err)
	}
	resolved, err := lenses.ResolveFan(config, fan)
	if err != nil {
		t.Fatalf("ResolveFan(template config, %q) = _, %v; want nil error", fan, err)
	}
	return resolved
}

// requireHolds fails the test unless text holds every string of wants; what names text in the failure.
func requireHolds(t *testing.T, what, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("%s = %q; want it to hold %q", what, text, want)
		}
	}
}

// requireLacks fails the test unless text holds no string of unwanted; what names text in the failure.
func requireLacks(t *testing.T, what, text string, unwanted ...string) {
	t.Helper()
	for _, fragment := range unwanted {
		if strings.Contains(text, fragment) {
			t.Errorf("%s = %q; want it without %q", what, text, fragment)
		}
	}
}

// requireOrder fails the test unless text holds every marker, each after the one before it.
func requireOrder(t *testing.T, text string, markers ...string) {
	t.Helper()
	at := 0
	for _, marker := range markers {
		next := strings.Index(text[at:], marker)
		if next < 0 {
			t.Fatalf("text lacks %q after offset %d; want %q in order:\n%s", marker, at, markers, text)
		}
		at += next
	}
}

// requireLenses fails the test unless prompt lists wantLenses in order and no other lens of dropped.
func requireLenses(t *testing.T, prompt string, wantLenses, dropped []string) {
	t.Helper()
	entries := make([]string, len(wantLenses))
	for i, lens := range wantLenses {
		entries[i] = "- " + lens + ": "
	}
	requireOrder(t, prompt, entries...)
	for _, lens := range dropped {
		if !slices.Contains(wantLenses, lens) {
			requireLacks(t, "lead prompt", prompt, "- "+lens+": ")
		}
	}
}

// requireUnderAnchor fails the test unless path is under the anchor path of layout.
func requireUnderAnchor(t *testing.T, layout *lymcwd.Location, path string) {
	t.Helper()
	if !strings.HasPrefix(path, layout.AnchorPath()+string(filepath.Separator)) {
		t.Errorf("path %q; want it under the anchor %q", path, layout.AnchorPath())
	}
}

// unboundedAskOperator reports whether a sentence of prompt says to ask the operator with no prohibition word.
func unboundedAskOperator(prompt string) bool {
	for _, sentence := range strings.FieldsFunc(strings.ToLower(prompt), func(r rune) bool { return r == '.' || r == '\n' }) {
		asks := strings.Contains(sentence, "ask the operator") || strings.Contains(sentence, "ask the user")
		bound := slices.ContainsFunc([]string{"do not", "don't", "never", "must not", "may not", "before"}, func(word string) bool {
			return strings.Contains(sentence, word)
		})
		if asks && !bound {
			return true
		}
	}
	return false
}

// requireCodexForkWording fails the test unless the lens-fork wording of prompt is Codex's:
// it spawns and waits through spawn_agent and wait_agent, and names no Claude fork spawn or fork wait.
func requireCodexForkWording(t *testing.T, prompt string) {
	t.Helper()
	requireHolds(t, "codex lead prompt", prompt, "spawn_agent", "wait_agent")
	requireLacks(t, "codex lead prompt", prompt, `subagent_type: "fork"`, "lym shuttle await-forks")
}

// fragmentText returns the named depth fragment under stencilsDir, stripped of its leading comment and padding.
func fragmentText(t *testing.T, stencilsDir, name string) string {
	t.Helper()
	body, err := stencilstore.Read(stencilsDir, name)
	if err != nil {
		t.Fatalf("stencilstore.Read(%q) = _, %v; want nil error", name, err)
	}
	return strings.TrimSpace(stencil.StripLeadingComment(string(body)))
}

// writeSeatFile writes content at path, creating its directory.
func writeSeatFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}

// writeTestPattern writes a minimal PATTERN.md into dir.
func writeTestPattern(t *testing.T, dir string) {
	t.Helper()
	writeSeatFile(t, filepath.Join(dir, "PATTERN.md"), "# PATTERN\n")
}

// declaredBullet is a PATTERN changes bullet that declares one addition.
const declaredBullet = "- `PATTERN-example-entry` — adds: the new rule text"

// writeDeclaredPatternRecord writes an active PATTERN.md at layout's worktree root.
// It also writes a decision record whose `## PATTERN changes` section holds body.
func writeDeclaredPatternRecord(t *testing.T, layout *lymcwd.Location, body string) {
	t.Helper()
	writeTestPattern(t, layout.WorktreePath())
	writeSeatFile(t, DiscussionDecisionRecord(layout), "# Record\n\n## PATTERN changes\n\n"+body+"\n")
}

// malformedDeclaredBullet is a PATTERN changes bullet with an unknown action.
const malformedDeclaredBullet = "- `PATTERN-example-entry` — frobnicates: nothing"

// newTestSpecsDir returns a real, empty directory to pass as the specsDir argument of a table builder,
// whose specs_dir marker is required.
func newTestSpecsDir(t *testing.T) string {
	t.Helper()
	return t.TempDir()
}

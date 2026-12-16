// plancontext.go holds the plan gate's checks of a plan against the hub's config, the decision record and the worktree.
// Each compares the plan with something outside the plan directory, such as the hub's config or the decision record.
// So they live here rather than in planparser.

package loomshed

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/patternlint"
	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// renameToolMissingCheck names the finding for a symbol Rename pair when the hub lists no rename tool.
const renameToolMissingCheck = "rename-tool-missing"

// patternChangesMismatchCheck names the finding for a PATTERN change declared by only one of plan and record.
const patternChangesMismatchCheck = "pattern-changes-mismatch"

// verifyRawCommandCheck names the finding for a card Verify command that the hub's gate.refuse_raw list names.
const verifyRawCommandCheck = "verify-raw-command"

// verifyGateNoWaitCheck names the finding for a `lym gate test` call in a card Verify line without `--wait`.
const verifyGateNoWaitCheck = "verify-gate-no-wait"

// planVerifyRetiredCheck names the informational finding for an overview that carries a `## verify:` section.
const planVerifyRetiredCheck = "plan-verify-retired"

// dependencyUndeclaredCheck names the finding for an earlier card that a card's Intent names and its After field lacks.
const dependencyUndeclaredCheck = "dependency-undeclared"

// PlanContext is what the plan gate checks the plan against besides the code tree.
// The zero value compares no record and refuses no Verify command.
// An empty RenameTools reports every symbol Rename pair as missing a rename tool.
type PlanContext struct {
	// RenameTools is the hub's language.rename_tools list.
	// A symbol Rename pair needs it non-empty.
	RenameTools []string
	// RefuseRaw is the hub's gate.refuse_raw list.
	// A card Verify command opening with an entry is refused.
	RefuseRaw []string
	// TierTags is the hub's gate.tiers keys, each a test build tag.
	// Nil skips the test-tier-unstated check, which is the state with no gate.yaml.
	TierTags []string
	// SeamTests returns the tests marked `//lym:seam` in the worktree, called once per plan check.
	// Nil skips the seam-test-unlisted check.
	SeamTests func() ([]impactset.SeamTest, error)
	// DecisionRecordPath is the decision record whose `## PATTERN changes` section the plan must carry.
	// Empty skips the comparison.
	DecisionRecordPath string
	// PatternBase returns what the task branch's growth of PATTERN.md is measured from.
	// Its commit is the merge base with the parent, or HEAD when no parent is recorded.
	// Nil skips the PATTERN checks.
	PatternBase func() (patternlint.Base, error)
	// AnchorPath is the worktree's anchor, where the PATTERN checks read PATTERN.md before the worktree root.
	// Empty reads the worktree root alone.
	AnchorPath string
	// SkipAheadSnapshots sets aside the exemption for what the dependencies' snapshot plans create,
	// so the plan is checked against the tree alone while the plan-ahead record still stands unmerged.
	SkipAheadSnapshots bool
	// Progress receives the name of each stage of the plan checks as it starts; nil drops them.
	Progress planindex.Progress
}

// Stages the plan checks name to PlanContext.Progress.
const (
	runRecordStage  = "read the implementer's run record"
	doneCardStage   = "done-card and overview-frame checks"
	reworkHeadStage = "read the plan committed at HEAD"
	patternStage    = "PATTERN checks against the decision record and the base PATTERN.md, read through git"
	seamTestStage   = "seam-test check over the worktree's seam-marked tests"
	docGoStage      = "doc.go check"
)

// planContextFindings returns the findings of the context checks over cards and plan, in the order they are appended.
// The PATTERN findings of patternPlanFindings follow the mismatch findings.
// They read PATTERN.md at pc.AnchorPath, and at worktreeRoot when the anchor holds none.
// The record comparison and the retired-section check are over plan, not cards.
// An absent record adds nothing.
// A read error is returned, and so is a record whose section is malformed, since the plan writer cannot fix the record.
// The seam-test-unlisted and doc-go-unlisted findings resolve through index; the seam one reads pc.SeamTests once.
// A reader or index error is returned, since a marker fault sits in a test file the plan writer cannot fix.
func planContextFindings(plan *planparser.Plan, cards []planparser.Card, worktreeRoot string, index planindex.Index, pc PlanContext) ([]planindex.Finding, error) {
	var findings []planindex.Finding
	if len(pc.RenameTools) == 0 {
		for _, card := range cards {
			for _, pair := range planparser.SymbolRenamePairs(plan, []planparser.Card{card}) {
				findings = append(findings, planindex.Finding{
					Check:    renameToolMissingCheck,
					Card:     card.ID(),
					Detail:   fmt.Sprintf("the symbol rename %s -> %s needs the hub's structure-aware rename tool, and %s lists none; way forward: set it with \"lym config language\" from the prime, or recast the card", pair.Old, pair.New, configengine.KeyName("language", "rename_tools")),
					Severity: planindex.SeverityBlocking,
				})
			}
		}
	}

	pc.Progress.Report(patternStage)
	mismatches, err := patternChangeMismatches(plan, pc.DecisionRecordPath)
	if err != nil {
		return nil, err
	}
	findings = append(findings, mismatches...)
	patternFindings, err := patternPlanFindings(plan, cards, worktreeRoot, pc)
	if err != nil {
		return nil, err
	}
	findings = append(findings, patternFindings...)
	findings = append(findings, verifyLineFindings(cards, pc.RefuseRaw)...)
	findings = append(findings, testTierFindings(plan, cards, pc.TierTags)...)
	findings = append(findings, undeclaredDependencyFindings(plan, cards)...)
	if plan.GoToolchain() && pc.SeamTests != nil {
		pc.Progress.Report(seamTestStage)
		seams, err := pc.SeamTests()
		if err != nil {
			return nil, err
		}
		seamFindings, err := seamTestFindings(plan, cards, worktreeRoot, index, seams)
		if err != nil {
			return nil, err
		}
		findings = append(findings, seamFindings...)
	}
	if plan.GoToolchain() {
		pc.Progress.Report(docGoStage)
		docGoFound, err := docGoFindings(plan, cards, worktreeRoot, index)
		if err != nil {
			return nil, err
		}
		findings = append(findings, docGoFound...)
	}
	if plan.Verify != "" {
		findings = append(findings, planindex.Finding{
			Check:    planVerifyRetiredCheck,
			Detail:   "the overview's `## verify:` section is no longer run by any gate; the parser still accepts it, and the hub's gates carry the verification",
			Severity: planindex.SeverityInformational,
		})
	}
	return findings, nil
}

// undeclaredDependencyFindings returns the dependency-undeclared findings of cards.
// Each names a card and an earlier card of cards its Intent names without an After entry.
// A batcher orders cards by their refs and After entries alone, so such a card could run ahead of the card it names.
// An earlier card outside cards, such as a done card, is never batched again, so naming it draws no finding.
func undeclaredDependencyFindings(plan *planparser.Plan, cards []planparser.Card) []planindex.Finding {
	checked := make(map[int]bool, len(cards))
	for _, card := range cards {
		checked[card.Number] = true
	}
	var findings []planindex.Finding
	for _, card := range cards {
		for _, earlier := range planparser.UndeclaredDependencies(plan, card) {
			if !checked[earlier.Number] {
				continue
			}
			findings = append(findings, planindex.Finding{
				Check:    dependencyUndeclaredCheck,
				Card:     card.ID(),
				Detail:   fmt.Sprintf("card %d's Intent names card %d, and its After: field does not list it, so a batch could run card %d ahead of card %d whenever no ref of the two cards shows the dependency; way forward: add `%s` under the card's **After:** field, or reword the Intent so it names no card it does not wait on", card.Number, earlier.Number, card.Number, earlier.Number, earlier.ID()),
				Severity: planindex.SeverityBlocking,
			})
		}
	}
	return findings
}

// verifyLauncherWords are the command prefixes the verify checks read past to find the command they launch.
var verifyLauncherWords = []string{"env", "exec", "xargs", "sudo", "time"}

// verifyLineFindings returns, per card, the findings of its Verify line.
// It raises a verify-raw-command finding for each command that opens with an entry of refuseRaw.
// It raises a verify-gate-no-wait finding for each `lym gate test` call without `--wait`.
// A command is read in command position: past a leading environment assignment and launcher word.
func verifyLineFindings(cards []planparser.Card, refuseRaw []string) []planindex.Finding {
	var findings []planindex.Finding
	for _, card := range cards {
		commands := planparser.VerifyCommands(card.Verify)
		for _, command := range commands {
			fields := commandFields(command)
			for _, raw := range refuseRaw {
				if hasFieldPrefix(fields, strings.Fields(raw)) {
					findings = append(findings, planindex.Finding{
						Check:    verifyRawCommandCheck,
						Card:     card.ID(),
						Detail:   fmt.Sprintf("card %d Verify: `%s` runs a command the hub's %s lists, and Go re-runs this line outside any agent hook; way forward: replace it with a `lym gate test --wait` call naming a tier list and a scope form, such as `lym gate test --wait --tier 1 --card <card id>`", card.Number, command, configengine.KeyName("gate", "refuse_raw")),
						Severity: planindex.SeverityBlocking,
					})
					break
				}
			}
		}
		for _, command := range commands {
			fields := commandFields(command)
			if hasFieldPrefix(fields, []string{"lym", "gate", "test"}) && !slices.Contains(fields, "--wait") {
				findings = append(findings, planindex.Finding{
					Check:    verifyGateNoWaitCheck,
					Card:     card.ID(),
					Detail:   fmt.Sprintf("card %d Verify: `%s` lacks `--wait`, and Go re-runs this line outside an agent hook, where a gate call without `--wait` is a slot-held line, run inside one slot under the per-line timeout instead of taking its tiers' own slots; way forward: add `--wait`", card.Number, command),
					Severity: planindex.SeverityBlocking,
				})
			}
		}
	}
	return findings
}

// commandFields splits command into fields and drops the leading launcher words and environment assignments,
// so the first field is the launched command.
func commandFields(command string) []string {
	fields := strings.Fields(command)
	for len(fields) > 0 && (slices.Contains(verifyLauncherWords, fields[0]) || isEnvironmentAssignment(fields[0])) {
		fields = fields[1:]
	}
	return fields
}

// isEnvironmentAssignment reports whether field is a NAME=value environment assignment.
func isEnvironmentAssignment(field string) bool {
	name, _, found := strings.Cut(field, "=")
	return found && name != "" && !strings.ContainsFunc(name, func(r rune) bool {
		return r != '_' && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z') && (r < '0' || r > '9')
	})
}

// hasFieldPrefix reports whether fields opens with every field of prefix, and prefix is non-empty.
func hasFieldPrefix(fields, prefix []string) bool {
	return len(prefix) > 0 && len(fields) >= len(prefix) && slices.Equal(fields[:len(prefix)], prefix)
}

// patternChangeMismatches compares the plan's PATTERN changes with those of the decision record at recordPath.
// An empty recordPath or an absent record returns nil.
func patternChangeMismatches(plan *planparser.Plan, recordPath string) ([]planindex.Finding, error) {
	if recordPath == "" {
		return nil, nil
	}
	data, err := os.ReadFile(recordPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	recorded, recordFindings := discussionparser.ParsePatternChanges(data)
	if len(recordFindings) > 0 {
		return nil, fmt.Errorf("decision record %s: %s: %s; fix the section and confirm it with \"lym loom validate-discussion\"", recordPath, "## PATTERN changes", formatDiscussionFindings(recordFindings))
	}

	type entry struct{ id, action, text string }
	declared := make(map[entry]bool, len(plan.PatternChanges))
	for _, c := range plan.PatternChanges {
		declared[entry{c.ID, c.Action, c.Text}] = true
	}
	recordedSet := make(map[entry]bool, len(recorded))
	for _, c := range recorded {
		recordedSet[entry{c.ID, c.Action, c.Text}] = true
	}

	const wayForward = "way forward: copy the decision record's `## PATTERN changes` bullets into `00-overview.md`'s `## PATTERN changes` section, one per entry, without the added-after-Discussion suffix"
	var findings []planindex.Finding
	for _, c := range recorded {
		if !declared[entry{c.ID, c.Action, c.Text}] {
			findings = append(findings, planindex.Finding{
				Check:    patternChangesMismatchCheck,
				Detail:   fmt.Sprintf("the decision record declares %s and the plan's PATTERN changes section lacks it; %s", c.Bullet(), wayForward),
				Severity: planindex.SeverityBlocking,
			})
		}
	}
	for _, c := range plan.PatternChanges {
		if !recordedSet[entry{c.ID, c.Action, c.Text}] {
			findings = append(findings, planindex.Finding{
				Check:    patternChangesMismatchCheck,
				Detail:   fmt.Sprintf("the plan's PATTERN changes section declares %s and the decision record lacks it; %s", planBullet(c), wayForward),
				Severity: planindex.SeverityBlocking,
			})
		}
	}
	return findings, nil
}

// planBullet renders a plan bullet for a finding.
// It uses the discussion bullet shape when the line has an ID, else the line text in backticks.
func planBullet(c planparser.PatternChange) string {
	if c.ID == "" {
		return "`" + c.Text + "`"
	}
	return discussionparser.PatternChange{ID: c.ID, Action: c.Action, Text: c.Text}.Bullet()
}

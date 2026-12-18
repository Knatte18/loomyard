// render.go renders the prompt of one Weaver batch attempt.
// The template is read at call time through stencilstore and filled from the batch the attempt builds.
// The prompt carries the slice of the plan and the run's records the batch's cards need,
// so the attempt reads no whole file of them.

package weaverengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/editdirective"
	"github.com/Knatte18/loomyard/internal/friction"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/languageconfig"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/parentdirective"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// batchTemplateStencil is the name of the batch attempt prompt's stencil.
const batchTemplateStencil = "weaver-template-batch"

// verifyFixBodyStencil is the name of the plan-level verify fixer's body stencil.
const verifyFixBodyStencil = "weaver-body-verify-fix"

// noText is what a required marker takes when it has nothing to say.
const noText = "none"

// textFence fences a card's text and the journal in the prompt.
// It is four backticks long, so a three-backtick block inside the fenced text stays whole.
const textFence = "````"

// citedDecisionID matches a decision id `D<n>` standing as a whole word in a card's text.
var citedDecisionID = regexp.MustCompile(`\bD[1-9][0-9]*\b`)

// BatchPromptInputs is everything RenderBatchPrompt fills the batch template from.
type BatchPromptInputs struct {
	// StencilsDir is the told directory the template and the directive stencils are read from.
	StencilsDir string
	// Engine names the engine the attempt launches on, whose copy of the edit directive the prompt carries.
	Engine string
	// PromptsDir is the directory the rendered prompt is written into.
	PromptsDir string
	// Label names the batch as NN-<slug>, and Attempt is the attempt number; together they name the prompt file.
	Label   string
	Attempt int
	// Plan is the parsed plan, whose Shared Decisions, Rename mechanic and Card Index the prompt carries a slice of.
	Plan *planparser.Plan
	// Cards are the batch's cards in card order.
	Cards []planparser.Card
	// PlanDirDisplay is the spelling of the plan directory the card pointers carry.
	PlanDirDisplay string
	// Gate is the hub's gate config the card gates and the batch gate render from.
	Gate gateslot.Config
	// AnchorPath is the anchor the PATTERN directive reads PATTERN.md at first.
	AnchorPath string
	// RepoRoot is the worktree root, where the PATTERN directive reads PATTERN.md when the anchor holds none.
	RepoRoot string
	// DecisionRecordPath is the decision record, whose cited decisions the prompt carries and whose path it names.
	DecisionRecordPath string
	// JournalPath is the run journal, whose text the prompt carries.
	JournalPath string
	// ReportPath is the path the attempt writes its report to.
	ReportPath string
	// FailureDigest and UncommittedPaths describe a retry; blank renders `none`.
	FailureDigest    string
	UncommittedPaths string
	// GateTiers is the hub's tier and gate-list lines; blank renders `none`.
	GateTiers string
	// RenameTools are the hub's structure-aware rename tools; empty renders `none`.
	RenameTools []string
	// ParentName renders the parent directive; blank renders its no-parent variant.
	ParentName string
	// NotePath is the friction note path, blank when friction capture is off.
	NotePath string
}

// RenderBatchPrompt fills the batch template for one attempt, writes it under in.PromptsDir and returns its bytes.
// The template and the edit directive it carries are worded for in.Engine, the engine the attempt launches on.
// Each card renders as its pointer, its card gate, its Card Index entry and its text,
// and the batch gate is one `card` gate call over every card of the batch.
// The prompt also carries the run journal and the plan's Shared Decisions and Rename mechanic.
// It carries the Card Index entries of the other cards whose targets the batch's cards use.
// It carries the decision record's decisions the cards cite by id, followed by every added-after-Discussion entry.
// A missing journal or decision record renders `none` in its place.
// A gate config that lacks the `card` list refuses with the config's way forward.
// A friction directive that cannot be rendered is logged and left out.
func RenderBatchPrompt(in BatchPromptInputs) ([]byte, error) {
	cards, err := renderBatchCards(in.Cards, in.PlanDirDisplay, in.Gate)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(in.Cards))
	for _, card := range in.Cards {
		ids = append(ids, card.ID())
	}
	batchGateCall, err := in.Gate.AgentGateCall(gateslot.CardGateKey, ids...)
	if err != nil {
		return nil, err
	}
	batchGate := fmt.Sprintf("- `%s`", batchGateCall)
	journal, err := journalText(in.JournalPath)
	if err != nil {
		return nil, fmt.Errorf("weaver: read the run journal for batch %s: %w", in.Label, err)
	}
	decisions, err := citedDecisions(in.DecisionRecordPath, in.Cards)
	if err != nil {
		return nil, fmt.Errorf("weaver: read the cited decisions for batch %s: %w", in.Label, err)
	}
	patternChanges, err := discussionparser.DeclaredPatternChanges(in.DecisionRecordPath)
	if err != nil {
		return nil, fmt.Errorf("weaver: read the declared PATTERN changes for batch %s: %w", in.Label, err)
	}
	patternDirective, err := pattern.Directive(in.AnchorPath, in.RepoRoot, in.StencilsDir, pattern.RoleImplementer, patternChanges)
	if err != nil {
		return nil, fmt.Errorf("weaver: batch prompt PATTERN directive: %w", err)
	}
	parentDirective, err := parentdirective.Ask(in.StencilsDir, in.ParentName)
	if err != nil {
		return nil, fmt.Errorf("weaver: batch prompt parent directive: %w", err)
	}
	editDirective, err := editdirective.Directive(in.StencilsDir, in.Engine)
	if err != nil {
		return nil, fmt.Errorf("weaver: batch prompt edit directive: %w", err)
	}
	frictionDirective, err := friction.Directive(in.NotePath, in.StencilsDir, friction.RoleImplementer)
	if err != nil {
		logger.Warn("weaver: friction directive failed, continuing without one", "stencil", batchTemplateStencil, "error", err)
		frictionDirective = ""
	}

	template, err := stencilstore.ReadForEngine(in.StencilsDir, in.Engine, batchTemplateStencil)
	if err != nil {
		return nil, fmt.Errorf("weaver: read the batch template: %w", err)
	}
	friction.WarnIfMarkerAbsent(template, batchTemplateStencil, frictionDirective)
	values := map[string]string{
		"cards":                    cards,
		"batch_gate":               batchGate,
		"journal":                  journal,
		"shared_decisions":         textOrNone(in.Plan.SharedDecisions),
		"rename_mechanic":          textOrNone(in.Plan.RenameMechanic),
		"used_cards":               textOrNone(usedCardEntries(in.Plan, in.Cards)),
		"decisions":                textOrNone(decisions),
		"decision_record":          in.DecisionRecordPath,
		"report_path":              in.ReportPath,
		"failure_digest":           textOrNone(in.FailureDigest),
		"uncommitted_paths":        textOrNone(in.UncommittedPaths),
		"gate_tiers":               textOrNone(in.GateTiers),
		"rename_tools":             languageconfig.BulletListValue(in.RenameTools),
		"worktree_root":            in.RepoRoot,
		"pattern_directive":        patternDirective,
		friction.MarkerName:        frictionDirective,
		parentdirective.MarkerName: parentDirective,
		editdirective.MarkerName:   editDirective,
	}
	prompt, err := stencil.FillOptional(template, values, []string{"pattern_directive", friction.MarkerName, parentdirective.MarkerName})
	if err != nil {
		return nil, fmt.Errorf("weaver: fill the batch template: %w", err)
	}

	if err := os.MkdirAll(in.PromptsDir, 0o755); err != nil {
		return nil, fmt.Errorf("weaver: create prompts dir %s: %w", in.PromptsDir, err)
	}
	promptPath := filepath.Join(in.PromptsDir, fmt.Sprintf("%s-a%d.md", in.Label, in.Attempt))
	if err := os.WriteFile(promptPath, prompt, 0o644); err != nil {
		return nil, fmt.Errorf("weaver: write the batch prompt %s: %w", promptPath, err)
	}
	return prompt, nil
}

// renderBatchCards renders each card in declared order.
// A card's block is its pointer bullet with its card gate, then its Card Index entry and its text, fenced.
func renderBatchCards(cards []planparser.Card, planDirDisplay string, gate gateslot.Config) (string, error) {
	blocks := make([]string, 0, len(cards))
	for _, card := range cards {
		pointer, err := runplan.RenderCardGates([]planparser.Card{card}, planDirDisplay, gate)
		if err != nil {
			return "", err
		}
		text := strings.TrimRight(card.Text, "\n")
		blocks = append(blocks, fmt.Sprintf("%s\n\nCard Index entry: `%s`\n\n%smarkdown\n%s\n%s", pointer, cardIndexEntry(card), textFence, text, textFence))
	}
	return strings.Join(blocks, "\n\n"), nil
}

// cardIndexEntry returns card's Card Index entry, `N — <card-slug> — <one-line intent>`.
func cardIndexEntry(card planparser.Card) string {
	return fmt.Sprintf("%d — %s — %s", card.Number, card.Slug, card.Summary)
}

// usedCardEntries returns one bullet per Card Index entry of a used card, in plan order; empty when there is none.
// A used card is a plan card outside cards that targets a ref one of cards lists under Uses.
func usedCardEntries(plan *planparser.Plan, cards []planparser.Card) string {
	inBatch := map[int]bool{}
	uses := map[string]bool{}
	for _, card := range cards {
		inBatch[card.Number] = true
		for _, ref := range card.Uses {
			if ref = strings.TrimSpace(ref); ref != "" {
				uses[ref] = true
			}
		}
	}
	var lines []string
	for _, card := range plan.Cards {
		if inBatch[card.Number] {
			continue
		}
		if slices.ContainsFunc(card.Targets, func(ref string) bool { return uses[strings.TrimSpace(ref)] }) {
			lines = append(lines, fmt.Sprintf("- `%s`", cardIndexEntry(card)))
		}
	}
	return strings.Join(lines, "\n")
}

// citedDecisions returns the decisions of the record at recordPath that cards cite by id, in the order first cited.
// Every added-after-Discussion entry follows them, and a blank line separates each.
// An id the record holds no decision for is skipped, and a missing record gives an empty text.
func citedDecisions(recordPath string, cards []planparser.Card) (string, error) {
	texts, err := discussionparser.DecisionTexts(recordPath)
	if err != nil {
		return "", err
	}
	added, err := discussionparser.AddedDecisionTexts(recordPath)
	if err != nil {
		return "", err
	}
	var parts []string
	cited := map[string]bool{}
	for _, card := range cards {
		for _, id := range citedDecisionID.FindAllString(card.Text, -1) {
			if text, ok := texts[id]; ok && !cited[id] {
				cited[id] = true
				parts = append(parts, text)
			}
		}
	}
	return strings.Join(append(parts, added...), "\n\n"), nil
}

// journalText returns the run journal at path fenced, or `none` when it is missing or blank.
func journalText(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return noText, nil
	}
	if err != nil {
		return "", err
	}
	text := strings.TrimRight(string(data), "\n")
	if strings.TrimSpace(text) == "" {
		return noText, nil
	}
	return fmt.Sprintf("%smarkdown\n%s\n%s", textFence, text, textFence), nil
}

// textOrNone returns text, or `none` when it is blank.
func textOrNone(text string) string {
	if strings.TrimSpace(text) == "" {
		return noText
	}
	return text
}

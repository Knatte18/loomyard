// parse.go implements ParsePlan: it reads a plan directory's 00-overview.md (scalar frontmatter +
// task framing + Card Index) and, for each card the index lists, that card's own NN-<card-slug>.md
// file, producing the in-memory Plan the rest of lym drives from.
// Every distinct parse failure is a "planparser:"-prefixed wrapped error — loom-plan-spec.md's
// fail-loud discipline admits no silent-default reading of a malformed plan document structure.
// Per-card content defects (a missing field, a malformed Rename: bullet) are recorded leniently
// into the Card model instead, per the lenient-card-parse decision documented in doc.go.
// The card body grammar itself is format-5's type-label model (contracts/specs/loom-plan-spec.md).
// A card's own body carries one or more bold type labels (Create/Edit/Extends/Delete/Rename/Move/Prosa/Custom), each carrying its own target list and contributing its own TargetGroup.
// Uses:/After:/Intent:/ImpactSummary: are the remaining recognized field labels.
// The eight format-3 labels stay recognized but retired: they route into Card.RetiredLabels instead of being silently discarded or swallowed into Intent:'s prose.

package planparser

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/codefence"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lazyregexp"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/quarry/glyph"
	"gopkg.in/yaml.v3"
)

// overviewFileName is the fixed filename of a plan's overview file, per loom-plan-spec.md's on-disk layout.
const overviewFileName = "00-overview.md"

// PlanDirName is the last segment of the plan directory's worktree-relative token.
// planparser is this segment's sole declarer, per the module-owned-constructors per-segment join
// rule.
const PlanDirName = "plan"

// PlanDirRel returns the worktree-relative plan-directory token, `_lym/plan`, for relative plan-file pointers.
// The token is forward-slash on every OS.
func PlanDirRel() string {
	return path.Join(lymdirs.LymDirName, PlanDirName)
}

// archiveDirPrefix is the fixed prefix of a plan archive directory's name.
const archiveDirPrefix = "archive-"

// ArchiveDirName returns the plan directory's archive-subdirectory name for a rotation stamped
// stamp with same-second collision suffix suffix: "archive-", then stamp, then suffix.
// The caller supplies both the already-formatted compact UTC stamp
// and the already-chosen same-second collision suffix.
// The result is a name joined to no anchor path, and nothing on the filesystem is read or changed.
func ArchiveDirName(stamp, suffix string) string {
	return archiveDirPrefix + stamp + suffix
}

// PlanDir returns the absolute path to the plan directory for the worktree anchored at anchorPath.
// The caller supplies the absolute directory lym is anchored at, which in a lym worktree is lymcwd.Location.AnchorPath() and never WorktreePath() — planparser is the sole declarer of this path and never resolves cwd itself.
func PlanDir(anchorPath string) string {
	return filepath.Join(anchorPath, lymdirs.LymDirName, PlanDirName)
}

// PlanOverview returns the absolute path to the plan's overview file for the worktree anchored at
// anchorPath. The caller supplies the absolute directory lym is anchored at, which in a lym worktree
// is lymcwd.Location.AnchorPath() and never WorktreePath() — planparser is the sole declarer of this
// path and never resolves cwd itself.
func PlanOverview(anchorPath string) string {
	return filepath.Join(PlanDir(anchorPath), overviewFileName)
}

// cardIndexHeading is the exact "## " heading loom-plan-spec.md pins for the overview's Card Index section.
const cardIndexHeading = "## Card Index"

// overviewFrontmatter mirrors 00-overview.md's frontmatter shape 1:1 with pointer fields to distinguish absent vs zero-value keys.
type overviewFrontmatter struct {
	Format   *int    `yaml:"format"`
	Approved *bool   `yaml:"approved"`
	Root     *string `yaml:"root"`
	Language *string `yaml:"language"`
	// FirstCard stays a raw node so a non-integer value reaches validation as a finding instead of failing the strict decode.
	// A zero Kind means the key was absent.
	FirstCard yaml.Node `yaml:"first_card"`
}

// interpretFirstCard maps the raw first_card node to the plan's first card number.
// An absent key is 1; a value that is not a positive integer is 1 plus its raw text, or a placeholder when it has none, for a finding to report.
func interpretFirstCard(node yaml.Node) (first int, invalid string) {
	if node.Kind == 0 {
		return 1, ""
	}
	raw := strings.TrimSpace(node.Value)
	n, err := strconv.Atoi(raw)
	if node.Kind != yaml.ScalarNode || err != nil || n < 1 {
		switch {
		case node.Kind != yaml.ScalarNode:
			raw = "<non-scalar>"
		case raw == "":
			// An empty value decodes as a null scalar; an empty raw text would read as the valid-or-absent marker.
			raw = "<empty>"
		}
		return 1, raw
	}
	return n, ""
}

// cardIndexEntry is one parsed "## Card Index" line's machine-readable fields before the card file is read.
type cardIndexEntry struct {
	Number  int
	Slug    string
	Summary string
}

// cardIndexLineRe matches a plan-format Card Index entry's three fields, accepting either the em dash "—" or ASCII hyphens as separators.
var cardIndexLineRe = lazyregexp.New(`^(\d+)\s+(?:—|-{1,2})\s+(\S+)\s+(?:—|-{1,2})\s+(.+)$`)

// ParsePlan reads the plan directory and returns the parsed Plan.
// planDefault says which language a plan that names none is of.
func ParsePlan(planDefault langtable.PlanDefault, planDir string) (*Plan, error) {
	plan, err := ParsePlanFrom(planDefault, planDir, func(name string) ([]byte, error) {
		return os.ReadFile(filepath.Join(planDir, name))
	})
	if err != nil {
		return nil, err
	}
	if plan.Approved, err = approvalHolds(planDir, plan); err != nil {
		return nil, err
	}
	return plan, nil
}

// ParsePlanFrom parses a plan whose top-level files are supplied by read instead of the working tree.
// read returns the contents of the named plan file (00-overview.md, NN-<slug>.md), and an error wrapping fs.ErrNotExist when the file is absent.
// Plan.Dir is planDir, and planDefault says which language a plan that names none is of.
// Plan.Approved stays false, since read supplies no approval.
func ParsePlanFrom(planDefault langtable.PlanDefault, planDir string, read func(name string) ([]byte, error)) (*Plan, error) {
	return parsePlanIn(langtable.Shipped(), planDefault, planDir, read)
}

// parsePlanIn parses a plan whose top-level files read supplies, its language resolved against languages.
// planDefault says which language a plan that names none is of.
func parsePlanIn(languages langtable.Table, planDefault langtable.PlanDefault, planDir string, read func(name string) ([]byte, error)) (*Plan, error) {
	overview, err := readOverview(planDir, read)
	if err != nil {
		return nil, err
	}
	data, fm, body, framing, entries := overview.data, overview.frontmatter, overview.body, overview.framing, overview.entries

	root := ""
	if fm.Root != nil {
		root = *fm.Root
	}

	language := planDefault.Language()
	if fm.Language != nil {
		language = *fm.Language
	}

	// langOK is true for a language whose row has a glyph alphabet.
	// It is false for a row with none, such as none.
	// It is also false for a language that names no row, which checkLanguageRecognized reports separately.
	// lang is glyph.Go under every alphabet, since quarry spells a path only in the Go unit alphabet.
	row, rowOK := languages.PlanRow(language)
	lang, langOK := glyph.Go, rowOK && row.Plan.GlyphAlphabet != ""

	surfaceRefs := make(map[string]map[string][]string)

	cards := make([]Card, 0, len(entries))
	for _, entry := range entries {
		card, err := parseCardFile(planDir, entry, read)
		if err != nil {
			return nil, err
		}
		// Resolve every card path's root:/// shorthand exactly once so every downstream consumer sees normalized paths.
		normalizeCard(&card, root)
		if langOK {
			// Canonicalize strictly after normalizeCard, on the same card, never before:
			// canonicalizing first would put every ref on the non-path side of the path gate,
			// silently switching root: off plan-wide.
			canonicalizeCard(&card, cardID(card), lang, surfaceRefs)
		}
		cards = append(cards, card)
	}

	firstCard, firstCardInvalid := interpretFirstCard(fm.FirstCard)

	plan := &Plan{
		FirstCard:        firstCard,
		FirstCardInvalid: firstCardInvalid,
		Dir:              planDir,
		OverviewText:     string(data),
		Framing:          framing,
		Cards:            cards,
		Root:             root,
		Language:         language,
		LanguageDefault:  planDefault,
		languages:        &languages,
		SurfaceRefs:      surfaceRefs,
	}
	if fm.Format != nil {
		plan.Format = *fm.Format
	}
	plan.flagged = fm.Approved != nil && *fm.Approved
	extractPlanSections(plan, body)
	if langOK {
		plan.refs = readRefLanguages(plan)
	}

	return plan, nil
}

// overviewParts is the 00-overview.md of a plan split into the parts a parse reads.
type overviewParts struct {
	data        []byte
	frontmatter overviewFrontmatter
	body        string
	framing     string
	entries     []cardIndexEntry
}

// readOverview reads 00-overview.md through read and splits it.
func readOverview(planDir string, read func(name string) ([]byte, error)) (overviewParts, error) {
	overviewPath := filepath.Join(planDir, overviewFileName)

	data, err := read(overviewFileName)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return overviewParts{}, fmt.Errorf("planparser: plan overview not found: %s", overviewPath)
		}
		return overviewParts{}, fmt.Errorf("planparser: read plan overview %s: %w", overviewPath, err)
	}

	fm, body, err := parseOverviewFrontmatter(string(data), overviewPath)
	if err != nil {
		return overviewParts{}, err
	}

	framing, indexLines, err := splitFraming(body)
	if err != nil {
		return overviewParts{}, fmt.Errorf("planparser: plan overview %s: %w", overviewPath, err)
	}

	entries, err := parseCardIndex(indexLines)
	if err != nil {
		return overviewParts{}, fmt.Errorf("planparser: plan overview %s: card index: %w", overviewPath, err)
	}
	return overviewParts{data: data, frontmatter: fm, body: body, framing: framing, entries: entries}, nil
}

// parseOverviewFrontmatter extracts and strict-decodes 00-overview.md's leading frontmatter block. It returns the decoded frontmatter and the document body following the closing fence.
func parseOverviewFrontmatter(content, overviewPath string) (overviewFrontmatter, string, error) {
	fmBlock, body, found, err := splitFrontmatter(content)
	if err != nil {
		return overviewFrontmatter{}, "", fmt.Errorf("planparser: plan overview %s: %w", overviewPath, err)
	}
	if !found {
		return overviewFrontmatter{}, "", fmt.Errorf("planparser: plan overview %s: missing required frontmatter", overviewPath)
	}

	var fm overviewFrontmatter
	dec := yaml.NewDecoder(strings.NewReader(fmBlock))
	dec.KnownFields(true)
	if err := dec.Decode(&fm); err != nil {
		return overviewFrontmatter{}, "", fmt.Errorf("planparser: plan overview %s: frontmatter: %w", overviewPath, err)
	}

	return fm, body, nil
}

// splitFrontmatter separates a leading "---"-fenced YAML block from the rest of a markdown document.
func splitFrontmatter(content string) (frontmatter, body string, found bool, err error) {
	lines := strings.Split(content, "\n")

	i := 0
	for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
		i++
	}
	if i >= len(lines) || strings.TrimSpace(lines[i]) != "---" {
		return "", content, false, nil
	}

	for j := i + 1; j < len(lines); j++ {
		if strings.TrimSpace(lines[j]) == "---" {
			return strings.Join(lines[i+1:j], "\n"), strings.Join(lines[j+1:], "\n"), true, nil
		}
	}
	return "", "", false, fmt.Errorf("unterminated frontmatter fence")
}

// cardIndexBounds locates the Card Index section in lines: the "## Card Index" heading line at headingIdx, and end, the index of the next "## " heading or len(lines) when none follows.
// The index lines are lines[headingIdx+1:end].
func cardIndexBounds(lines []string) (headingIdx, end int, err error) {
	headingIdx, end = sectionBounds(lines, cardIndexHeading)
	if headingIdx == -1 {
		quoted := slices.ContainsFunc(lines, func(line string) bool { return strings.TrimSpace(line) == cardIndexHeading })
		if quoted && codefence.Unclosed(lines) >= 0 {
			return 0, 0, fmt.Errorf(`the %q heading stands inside a code fence: a fence above it is not closed; way forward: close that fence`, cardIndexHeading)
		}
		return 0, 0, fmt.Errorf(`missing %q heading`, cardIndexHeading)
	}
	return headingIdx, end, nil
}

// OverviewWithoutCardIndex returns the bytes of a 00-overview.md with its Card Index section cut out: the "## Card Index" heading line through the line before the next "## " heading, or to the end of the file when none follows.
// Everything else, the frontmatter, the title, the framing and every later section, is returned byte-for-byte.
// Two overviews that differ only inside the Card Index therefore return equal bytes.
// A missing "## Card Index" heading and an unterminated frontmatter fence are errors, the same ones ParsePlan reports.
func OverviewWithoutCardIndex(content []byte) ([]byte, error) {
	text := string(content)
	_, body, _, err := splitFrontmatter(text)
	if err != nil {
		return nil, fmt.Errorf("planparser: plan overview: %w", err)
	}
	prefix := text[:len(text)-len(body)]

	lines := strings.Split(body, "\n")
	headingIdx, end, err := cardIndexBounds(lines)
	if err != nil {
		return nil, fmt.Errorf("planparser: plan overview: %w", err)
	}
	kept := append(append([]string(nil), lines[:headingIdx]...), lines[end:]...)
	return []byte(prefix + strings.Join(kept, "\n")), nil
}

// splitFraming locates the "## Card Index" heading and splits the body into framing prose above it and index lines below it.
func splitFraming(body string) (framing string, indexLines []string, err error) {
	lines := strings.Split(body, "\n")

	headingIdx, end, err := cardIndexBounds(lines)
	if err != nil {
		return "", nil, err
	}

	fenced := codefence.Lines(lines)
	var framingLines []string
	for i, l := range lines[:headingIdx] {
		if !fenced[i] && strings.HasPrefix(strings.TrimSpace(l), "# ") {
			continue
		}
		framingLines = append(framingLines, l)
	}
	framing = strings.TrimSpace(strings.Join(framingLines, "\n"))
	return framing, lines[headingIdx+1 : end], nil
}

// parseCardIndex parses every non-blank Card Index line into a cardIndexEntry, accepting optional leading bullet markers.
func parseCardIndex(lines []string) ([]cardIndexEntry, error) {
	var entries []cardIndexEntry
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "- "))

		m := cardIndexLineRe().FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("unparseable card index line %q", raw)
		}

		number, err := strconv.Atoi(m[1])
		if err != nil {
			return nil, fmt.Errorf("unparseable card index line %q: %w", raw, err)
		}

		entries = append(entries, cardIndexEntry{
			Number:  number,
			Slug:    m[2],
			Summary: normalizeWhitespace(m[3]),
		})
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("no card index entries found")
	}
	return entries, nil
}

// normalizeWhitespace collapses any run of whitespace in s to a single space.
func normalizeWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// cardFileName returns the on-disk filename a Card Index entry's card file must carry.
func cardFileName(number int, slug string) string {
	return fmt.Sprintf("%02d-%s.md", number, slug)
}

// cardHeadingRe matches a card file's "# Card N — <name>" title heading, accepting em dash or ASCII hyphens.
var cardHeadingRe = lazyregexp.New(`^#\s+Card\s+(\d+)\s*(?:—|-{1,2})\s*(.*)$`)

// parseCardFile reads planDir's card file for entry and returns the parsed Card, carrying the entry's Card Index fields.
func parseCardFile(planDir string, entry cardIndexEntry, read func(name string) ([]byte, error)) (Card, error) {
	fileName := cardFileName(entry.Number, entry.Slug)

	card := Card{
		Number:     entry.Number,
		Slug:       entry.Slug,
		Summary:    entry.Summary,
		SourcePath: path.Join(PlanDirRel(), fileName),
	}

	filePath := filepath.Join(planDir, fileName)
	data, err := read(fileName)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Card{}, fmt.Errorf("planparser: card file not found: %s", filePath)
		}
		return Card{}, fmt.Errorf("planparser: read card file %s: %w", filePath, err)
	}

	card.Text = string(data)
	lines := strings.Split(card.Text, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) == "" {
		return Card{}, fmt.Errorf("planparser: card file %s: missing card heading", filePath)
	}

	headingLine := strings.TrimSpace(lines[0])
	m := cardHeadingRe().FindStringSubmatch(headingLine)
	if m == nil {
		return Card{}, fmt.Errorf("planparser: card file %s: unrecognized card heading %q", filePath, headingLine)
	}
	card.Title = strings.TrimSpace(m[2])

	if err := parseCardBody(&card, lines[1:]); err != nil {
		return Card{}, fmt.Errorf("planparser: card file %s: %w", filePath, err)
	}

	return card, nil
}

// Bold-label prefixes for the eight type labels format-5 recognizes as a card's own target-list
// key (contracts/specs/loom-plan-spec.md's "Card fields and order"). The type name is the key — there is
// no separate "Type:" label.
const (
	createLabel  = "**Create:**"
	editLabel    = "**Edit:**"
	extendsLabel = "**Extends:**"
	deleteLabel  = "**Delete:**"
	renameLabel  = "**Rename:**"
	moveLabel    = "**Move:**"
	prosaLabel   = "**Prosa:**"
	customLabel  = "**Custom:**"
)

// typeLabels maps each of the eight type labels to the CardType it declares. parseCardBody's
// switch and card-type resolution share this one table so the two never drift apart. A card body
// carrying more than one of these labels — even the same label twice — is the supported
// one-or-more grammar, not a defect: each occurrence contributes its own TargetGroup.
var typeLabels = map[string]CardType{
	createLabel:  CardTypeCreate,
	editLabel:    CardTypeEdit,
	extendsLabel: CardTypeExtends,
	deleteLabel:  CardTypeDelete,
	renameLabel:  CardTypeRename,
	moveLabel:    CardTypeMove,
	prosaLabel:   CardTypeProsa,
	customLabel:  CardTypeCustom,
}

// Bold-label prefixes for format-5's remaining recognized field labels.
const (
	usesLabel          = "**Uses:**"
	afterLabel         = "**After:**"
	intentLabel        = "**Intent:**"
	impactSummaryLabel = "**ImpactSummary:**"
	commitLabel        = "**Commit:**"
	cardVerifyLabel    = "**Verify:**"
)

// Bold-label prefixes retired by format-4.
// Each stays in cardLabels, since deleting one would let it be silently discarded or swallowed into **Intent:**'s prose.
// Only the label's occurrence is recorded, in Card.RetiredLabels, and none of its content is kept.
const (
	whatLabel      = "**What:**"
	contextLabel   = "**Context:**"
	editsLabel     = "**Edits:**"
	createsLabel   = "**Creates:**"
	deletesLabel   = "**Deletes:**"
	movesLabel     = "**Moves:**"
	dependsOnLabel = "**Depends-on:**"
	// legacyVerifyLabel is format-3's lowercase spelling, matched case-sensitively and therefore
	// distinct from cardVerifyLabel ("**Verify:**").
	legacyVerifyLabel = "**verify:**"
)

// cardLabels lists every bold-label prefix a card body recognizes:
// the eight type labels, the field labels, and the eight retired labels.
var cardLabels = []string{
	createLabel, editLabel, extendsLabel, deleteLabel, renameLabel, moveLabel, prosaLabel, customLabel,
	usesLabel, afterLabel, intentLabel, impactSummaryLabel, commitLabel, cardVerifyLabel,
	whatLabel, contextLabel, editsLabel, createsLabel, deletesLabel, movesLabel, dependsOnLabel, legacyVerifyLabel,
}

// onceLabels lists the field labels a card carries at most once.
var onceLabels = []string{usesLabel, afterLabel, intentLabel, impactSummaryLabel, commitLabel, cardVerifyLabel}

// isCardLabelLine reports whether line begins one of the card's recognized bold-label fields.
func isCardLabelLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	for _, label := range cardLabels {
		if strings.HasPrefix(trimmed, label) {
			return true
		}
	}
	return false
}

// stripBackticks removes a single pair of surrounding backticks from s, if present.
func stripBackticks(s string) string {
	if len(s) >= 2 && strings.HasPrefix(s, "`") && strings.HasSuffix(s, "`") {
		return s[1 : len(s)-1]
	}
	return s
}

// moveLineRe matches a "Rename:" sub-bullet's well-formed two-symbol pair grammar after the leading "- " bullet marker.
var moveLineRe = lazyregexp.New("^`([^`]+)` -> `([^`]+)`$")

// listMarkerRe matches the list markers that open a line, nested ones included, with the spaces around them.
var listMarkerRe = lazyregexp.New(`^[ \t]*(?:(?:[-*+]|\d+[.)])[ \t]+)+`)

// refuseListItemFence returns an error when a line outside every fenced code block opens a fence after a list marker.
// fenced marks the lines that belong to a fenced code block.
func refuseListItemFence(lines []string, fenced []bool) error {
	for i, line := range lines {
		marker := listMarkerRe().FindString(line)
		if fenced[i] || marker == "" {
			continue
		}
		if codefence.Unclosed([]string{line[len(marker):]}) == 0 {
			return fmt.Errorf("%q opens a code fence on a list-item line, which is not read as a fence; way forward: move the opening line onto a line of its own, off the list marker and indented at most three spaces", strings.TrimSpace(line))
		}
	}
	return nil
}

// refuseHiddenLabel returns an error when a fenced code block that lost its closing fence holds a card label.
// Such a block is never closed, or stands above one that is never closed.
// It may also hold a line that could open a block of its own.
// Or it stands above a block that holds such a line and whose fence could have closed it.
// lines are the card file's lines after its title line.
func refuseHiddenLabel(lines []string) error {
	open := codefence.Unclosed(lines)
	blocks := codefence.Blocks(lines)
	for n, block := range blocks {
		at := slices.IndexFunc(lines[block.Open:block.Close], isCardLabelLine)
		if at < 0 {
			continue
		}
		label := strings.TrimSpace(lines[block.Open+at])
		if block.Open == open {
			return fmt.Errorf("the card opens a code fence on line %d it never closes, so %q is read as text; way forward: close the fence on a line of its own, indented at most three spaces, or move its opening line off the list marker", cardFileLine(open), label)
		}
		if inner := innerFenceOpener(lines, block); inner >= 0 {
			if listMarkerRe().MatchString(lines[inner]) {
				return hiddenByListItemFence(lines, block, inner, label)
			}
			return fmt.Errorf("the code fence opened on line %d is still open at %q on line %d, so %q is read as text; way forward: close the fence above that label on a line of its own, indented at most three spaces, or open a quoted example with a longer fence than those it holds", cardFileLine(block.Open), strings.TrimSpace(lines[inner]), cardFileLine(inner), label)
		}
		if open >= 0 {
			return fmt.Errorf("the code fence opened on line %d holds %q, which is read as text, and the one opened on line %d is never closed; way forward: close each fence on a line of its own, indented at most three spaces, with its opening line off the list marker", cardFileLine(block.Open), label, cardFileLine(open))
		}
		for _, later := range blocks[n+1:] {
			// A fence of another character, or a shorter one, cannot have paired with a lost closer of this block.
			if !strings.HasPrefix(later.Fence, block.Fence) {
				continue
			}
			inner := innerFenceOpener(lines, later)
			if inner < 0 {
				continue
			}
			if listMarkerRe().MatchString(lines[inner]) {
				return hiddenByListItemFence(lines, block, inner, label)
			}
			return fmt.Errorf("the code fence opened on line %d holds %q, which is read as text, and a later fence is still open at %q on line %d; way forward: close each fence on a line of its own, indented at most three spaces, or open a quoted example with a longer fence than those it holds", cardFileLine(block.Open), label, strings.TrimSpace(lines[inner]), cardFileLine(inner))
		}
	}
	return nil
}

// hiddenByListItemFence returns the error for a label that a list-item fence shows to be hidden in block.
func hiddenByListItemFence(lines []string, block codefence.Block, inner int, label string) error {
	return fmt.Errorf("the code fence opened on line %d holds %q, which is read as text, and %q on line %d opens a code fence on a list-item line, which is not read as a fence; way forward: close each fence on a line of its own, indented at most three spaces, with its opening line off the list marker, or open a quoted example with a longer fence than those it holds", cardFileLine(block.Open), label, strings.TrimSpace(lines[inner]), cardFileLine(inner))
}

// innerFenceOpener returns the index of the first line inside block that could open a block of its own, or -1.
// A line counts also when a list marker precedes its fence.
// A fence of another character than block's, or a shorter one, is a quoted example and does not count.
func innerFenceOpener(lines []string, block codefence.Block) int {
	for i := block.Open + 1; i < block.Close; i++ {
		marker := listMarkerRe().FindString(lines[i])
		inner := codefence.Blocks([]string{lines[i][len(marker):]})
		if len(inner) == 1 && strings.HasPrefix(inner[0].Fence, block.Fence) {
			return i
		}
	}
	return -1
}

// refuseRepeatedLabel returns an error when a label a card carries at most once stands on a second line.
// fenced marks the lines that belong to a fenced code block, where no line is a label.
func refuseRepeatedLabel(lines []string, fenced []bool) error {
	first := make(map[string]int, len(onceLabels))
	for i, line := range lines {
		if fenced[i] {
			continue
		}
		at := slices.IndexFunc(onceLabels, func(label string) bool { return strings.HasPrefix(strings.TrimSpace(line), label) })
		if at < 0 {
			continue
		}
		label := onceLabels[at]
		if earlier, ok := first[label]; ok {
			return fmt.Errorf("the card carries %s on line %d and again on line %d, and a card holds that field once; way forward: join the two under one %s label", label, cardFileLine(earlier), cardFileLine(i), label)
		}
		first[label] = i
	}
	return nil
}

// cardFileLine returns the 1-based line number in the card file of index i of the lines after its title line.
func cardFileLine(i int) int {
	return i + 2
}

// parseCardBody parses lines after the card title into card's remaining fields.
// A label in a fenced code block is text of the field it stands in.
// A fence that lost its closing line may hold no label.
// No fence may open on a list-item line.
// Every label but the type labels and the retired ones may stand once.
// No text outside a fenced code block may stand before the first label or below a **Commit:** line.
// No label in cardLabels is a prefix of another (**Edit:**/**Edits:**, **Create:**/**Creates:**,
// **Delete:**/**Deletes:**, and **Move:**/**Moves:** each differ at their seventh byte), so this
// switch's case order carries no semantics — do not reorder it under the assumption that an
// earlier case can shadow a later one.
func parseCardBody(card *Card, lines []string) error {
	if err := refuseHiddenLabel(lines); err != nil {
		return err
	}
	fenced := codefence.Lines(lines)
	if err := refuseListItemFence(lines, fenced); err != nil {
		return err
	}
	if err := refuseRepeatedLabel(lines, fenced); err != nil {
		return err
	}
	i := 0
	for i < len(lines) {
		trimmed := strings.TrimSpace(lines[i])
		var fieldErr error
		switch {
		case trimmed == "" || fenced[i]:
			i++
		case strings.HasPrefix(trimmed, createLabel):
			i, fieldErr = parseTypeLabelCase(card, trimmed, createLabel, lines, i+1)
		case strings.HasPrefix(trimmed, editLabel):
			i, fieldErr = parseTypeLabelCase(card, trimmed, editLabel, lines, i+1)
		case strings.HasPrefix(trimmed, extendsLabel):
			i, fieldErr = parseTypeLabelCase(card, trimmed, extendsLabel, lines, i+1)
		case strings.HasPrefix(trimmed, deleteLabel):
			i, fieldErr = parseTypeLabelCase(card, trimmed, deleteLabel, lines, i+1)
		case strings.HasPrefix(trimmed, renameLabel):
			i, fieldErr = parseTypeLabelCase(card, trimmed, renameLabel, lines, i+1)
		case strings.HasPrefix(trimmed, moveLabel):
			i, fieldErr = parseTypeLabelCase(card, trimmed, moveLabel, lines, i+1)
		case strings.HasPrefix(trimmed, prosaLabel):
			i, fieldErr = parseTypeLabelCase(card, trimmed, prosaLabel, lines, i+1)
		case strings.HasPrefix(trimmed, customLabel):
			i, fieldErr = parseTypeLabelCase(card, trimmed, customLabel, lines, i+1)
		case strings.HasPrefix(trimmed, usesLabel):
			card.HasUses = true
			card.Uses, i, fieldErr = parseRefField(trimmed, usesLabel, lines, i+1)
		case strings.HasPrefix(trimmed, afterLabel):
			card.HasAfter = true
			card.After, i, fieldErr = parseRefField(trimmed, afterLabel, lines, i+1)
		case strings.HasPrefix(trimmed, intentLabel):
			card.HasIntent = true
			proseLines := []string{strings.TrimSpace(strings.TrimPrefix(trimmed, intentLabel))}
			next := nextCardLabel(lines, fenced, i+1)
			for _, line := range lines[i+1 : next] {
				proseLines = append(proseLines, strings.TrimSpace(line))
			}
			i = next
			card.Intent = strings.TrimSpace(strings.Join(proseLines, "\n"))
		case strings.HasPrefix(trimmed, impactSummaryLabel):
			card.HasImpactSummary = true
			card.ImpactSummary = strings.TrimSpace(strings.TrimPrefix(trimmed, impactSummaryLabel))
			next := nextCardLabel(lines, fenced, i+1)
			for _, line := range lines[i+1 : next] {
				if t := strings.TrimSpace(line); t != "" {
					card.ImpactSummaryTrailing = append(card.ImpactSummaryTrailing, t)
				}
			}
			i = next
		case strings.HasPrefix(trimmed, commitLabel):
			var subject string
			subject, fieldErr = inlineValue(trimmed, commitLabel, i)
			card.Commit = stripBackticks(subject)
			i++
		case strings.HasPrefix(trimmed, cardVerifyLabel):
			i, fieldErr = parseVerifyField(card, lines, fenced, i)
		case strings.HasPrefix(trimmed, whatLabel):
			card.RetiredLabels = append(card.RetiredLabels, whatLabel)
			i = nextCardLabel(lines, fenced, i+1)
		case strings.HasPrefix(trimmed, contextLabel):
			card.RetiredLabels = append(card.RetiredLabels, contextLabel)
			i = nextCardLabel(lines, fenced, i+1)
		case strings.HasPrefix(trimmed, editsLabel):
			card.RetiredLabels = append(card.RetiredLabels, editsLabel)
			i = nextCardLabel(lines, fenced, i+1)
		case strings.HasPrefix(trimmed, createsLabel):
			card.RetiredLabels = append(card.RetiredLabels, createsLabel)
			i = nextCardLabel(lines, fenced, i+1)
		case strings.HasPrefix(trimmed, deletesLabel):
			card.RetiredLabels = append(card.RetiredLabels, deletesLabel)
			i = nextCardLabel(lines, fenced, i+1)
		case strings.HasPrefix(trimmed, movesLabel):
			card.RetiredLabels = append(card.RetiredLabels, movesLabel)
			i = nextCardLabel(lines, fenced, i+1)
		case strings.HasPrefix(trimmed, dependsOnLabel):
			card.RetiredLabels = append(card.RetiredLabels, dependsOnLabel)
			i = nextCardLabel(lines, fenced, i+1)
		case strings.HasPrefix(trimmed, legacyVerifyLabel):
			card.RetiredLabels = append(card.RetiredLabels, legacyVerifyLabel)
			i = nextCardLabel(lines, fenced, i+1)
		default:
			fieldErr = fmt.Errorf("line %d, %q, stands under no card field; way forward: write a label in its exact form, such as \"%s <command>\", or move the text to %s", cardFileLine(i), trimmed, cardVerifyLabel, intentLabel)
		}
		if fieldErr != nil {
			return fieldErr
		}
	}
	return nil
}

// inlineValue returns the value labelLine carries after label, which must not be blank, also inside backticks.
// at is the label line's index in the lines after the card's title line.
func inlineValue(labelLine, label string, at int) (string, error) {
	value := strings.TrimSpace(strings.TrimPrefix(labelLine, label))
	if strings.TrimSpace(stripBackticks(value)) == "" {
		return "", fmt.Errorf("card field %s on line %d carries no value on its own line; way forward: write the value on the label's line, as in \"%s <value>\", or drop the label", label, cardFileLine(at), label)
	}
	return value, nil
}

// parseVerifyField parses the "**Verify:**" field whose label stands at lines[at] into card.
// It returns the index of the first line not consumed.
// The field is its label line alone, so only blank lines may stand between it and the next label.
// fenced marks the lines that belong to a fenced code block.
func parseVerifyField(card *Card, lines []string, fenced []bool, at int) (next int, err error) {
	value, err := inlineValue(strings.TrimSpace(lines[at]), cardVerifyLabel, at)
	if err != nil {
		return at, err
	}
	next = nextCardLabel(lines, fenced, at+1)
	for i := at + 1; i < next; i++ {
		if text := strings.TrimSpace(lines[i]); text != "" {
			return at, fmt.Errorf("line %d, %q, stands below card field %s, which is one command on the label's line; way forward: join the commands on that line, as in \"%s <command> && <command>\", and move other text to %s", cardFileLine(i), text, cardVerifyLabel, cardVerifyLabel, intentLabel)
		}
	}

	card.HasVerify = true
	card.Verify = value
	// An even number of backticks inside, above zero, belongs to spans such as two joined ones.
	// An odd number holds a literal backtick of the command.
	command := stripBackticks(value)
	if inner := strings.Count(command, "`"); inner == 0 || inner%2 == 1 {
		card.Verify = command
	}
	return next, nil
}

// parseTypeLabelCase parses one occurrence of the type label label into card and returns the index of the first line
// not consumed.
// It counts the occurrence in card.TypeLabelCount and adds the label's refs to card.Targets,
// for a rename both endpoints of every pair in pair order.
// It appends exactly one new TargetGroup to card.TargetGroups.
func parseTypeLabelCase(card *Card, labelLine, label string, lines []string, start int) (next int, err error) {
	card.TypeLabelCount++

	group := TargetGroup{Type: typeLabels[label]}

	if label == renameLabel {
		var pairs []MovePair
		var raw []string
		pairs, raw, next, err = parseRenameField(labelLine, lines, start)
		card.Pairs = append(card.Pairs, pairs...)
		card.RenameRaw = append(card.RenameRaw, raw...)
		group.Pairs = pairs
		group.RenameRaw = raw
		// Refs starts as a non-nil empty slice so a **Rename:** label with zero well-formed
		// pairs still yields a non-nil empty Refs, matching every other type label's own
		// zero-bullets behavior.
		group.Refs = []string{}
		for _, p := range pairs {
			card.Targets = append(card.Targets, p.Old, p.New)
			group.Refs = append(group.Refs, p.Old, p.New)
		}
		card.TargetGroups = append(card.TargetGroups, group)
		return next, err
	}

	if label == createLabel {
		var refs []string
		var decls []CardDeclaration
		var raw []string
		refs, decls, raw, next, err = parseCreateField(labelLine, lines, start)
		card.Targets = append(card.Targets, refs...)
		card.Declarations = append(card.Declarations, decls...)
		card.CreateRaw = append(card.CreateRaw, raw...)
		group.Refs = refs
		group.Declarations = decls
		group.CreateRaw = raw
		card.TargetGroups = append(card.TargetGroups, group)
		return next, err
	}

	if label == editLabel || label == extendsLabel {
		var refs []string
		var resigns []CardResign
		refs, resigns, next, err = parseEditField(labelLine, label, lines, start)
		card.Targets = append(card.Targets, refs...)
		if label == editLabel {
			card.Resigns = append(card.Resigns, resigns...)
		}
		group.Refs = refs
		group.Resigns = resigns
		card.TargetGroups = append(card.TargetGroups, group)
		return next, err
	}

	var refs []string
	refs, next, err = parseRefField(labelLine, label, lines, start)
	card.Targets = append(card.Targets, refs...)
	group.Refs = refs
	card.TargetGroups = append(card.TargetGroups, group)
	return next, err
}

// nextCardLabel returns the index of the first card label line at or after start, or len(lines) when none follows.
// fenced marks the lines that belong to a fenced code block, where no line is a label.
func nextCardLabel(lines []string, fenced []bool, start int) int {
	i := start
	for i < len(lines) && (fenced[i] || !isCardLabelLine(lines[i])) {
		i++
	}
	return i
}

// The bullets a card's list fields take.
const (
	refBullet  = "- `ref`"
	pairBullet = "- `old` -> `new`"
)

// listFieldBullets returns the text after the "- " marker of each bullet at lines[start:] up to the next card label,
// and the index of the first line not consumed.
// labelLine holds label alone, and only blank lines may stand between the bullets.
// form spells the bullet the field takes.
func listFieldBullets(labelLine, label, form string, lines []string, start int) (bullets []string, next int, err error) {
	if rest := strings.TrimSpace(strings.TrimPrefix(labelLine, label)); rest != "" {
		return nil, start, fmt.Errorf("card field %s carries an inline value %q; plan-format admits only %q sub-bullets on the following lines", label, rest, form)
	}

	i := start
	for ; i < len(lines) && !isCardLabelLine(lines[i]); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" {
			continue
		}
		bullet, ok := strings.CutPrefix(trimmed, "- ")
		if !ok {
			return nil, start, fmt.Errorf("line %d, %q, stands in card field %s and is no bullet opening with \"- \", such as %q; way forward: write each entry as such a bullet on one line, and move other text to %s", cardFileLine(i), trimmed, label, form, intentLabel)
		}
		bullets = append(bullets, strings.TrimSpace(bullet))
	}
	return bullets, i, nil
}

// parseRefField parses one of a card's ref-list fields: a type label's own target list, **Uses:** or **After:**.
// It returns the field's raw ref list and the index of the first line not consumed.
// A label present with zero bullets under it returns a non-nil empty slice, distinguishing it from an absent label.
func parseRefField(labelLine, label string, lines []string, start int) ([]string, int, error) {
	bullets, next, err := listFieldBullets(labelLine, label, refBullet, lines, start)
	if err != nil {
		return nil, start, err
	}
	refs := []string{}
	for _, bullet := range bullets {
		refs = append(refs, stripBackticks(bullet))
	}
	return refs, next, nil
}

// parseRenameField parses a Rename card's "**Rename:**" field from labelLine and the sub-bullets at lines[start:].
// A "`old` -> `new`" sub-bullet lands in pairs, any other sub-bullet in raw,
// and next is the index of the first line not consumed.
// Any two backticked tokens make a pair, but the contract is not as permissive:
// a symbol rename's own new side is expected to be a `plan:` handle,
// so do not read the pairs accepted here as all valid.
func parseRenameField(labelLine string, lines []string, start int) (pairs []MovePair, raw []string, next int, err error) {
	bullets, next, err := listFieldBullets(labelLine, renameLabel, pairBullet, lines, start)
	if err != nil {
		return nil, nil, start, err
	}
	for _, bullet := range bullets {
		if m := moveLineRe().FindStringSubmatch(bullet); m != nil {
			pairs = append(pairs, MovePair{Old: m[1], New: m[2]})
		} else {
			raw = append(raw, bullet)
		}
	}
	return pairs, raw, next, nil
}

// parseCreateField parses a "**Create:**" field from labelLine and the sub-bullets at lines[start:].
// A "`plan:<draft-handle>` -> `<declaration head>`" sub-bullet contributes a CardDeclaration to decls
// and its handle alone to refs.
// A sub-bullet carrying the " -> " arrow but failing that grammar lands in raw.
// Any other sub-bullet is a plain ref with one surrounding backtick pair removed.
// next is the index of the first line not consumed.
func parseCreateField(labelLine string, lines []string, start int) (refs []string, decls []CardDeclaration, raw []string, next int, err error) {
	bullets, next, err := listFieldBullets(labelLine, createLabel, refBullet, lines, start)
	if err != nil {
		return nil, nil, nil, start, err
	}
	refs = []string{}
	for _, bullet := range bullets {
		// Do not strip backticks before this match: that removes the outer pair the arrow grammar needs.
		if handle, decl, ok := splitHandleDeclaration(bullet); ok {
			decls = append(decls, CardDeclaration{Handle: handle, Decl: decl})
			refs = append(refs, handle)
		} else if strings.Contains(bullet, " -> ") {
			raw = append(raw, bullet)
		} else {
			refs = append(refs, stripBackticks(bullet))
		}
	}
	return refs, decls, raw, next, nil
}

// parseEditField parses an "**Edit:**" or "**Extends:**" field's sub-bullets, label naming which, recognizing the re-sign arrow grammar `<glyph>` -> `<new declaration head>` alongside the plain backtick-wrapped ref form.
// A well-formed re-sign bullet contributes a CardResign and its left token to refs, so the member stays an ordinary target;
// any other bullet, a malformed arrow included, is a plain ref with one surrounding backtick pair removed.
func parseEditField(labelLine, label string, lines []string, start int) (refs []string, resigns []CardResign, next int, err error) {
	bullets, next, err := listFieldBullets(labelLine, label, refBullet, lines, start)
	if err != nil {
		return nil, nil, start, err
	}
	refs = []string{}
	for _, bullet := range bullets {
		if m := moveLineRe().FindStringSubmatch(bullet); m != nil {
			resigns = append(resigns, CardResign{Target: m[1], Decl: m[2]})
			refs = append(refs, m[1])
		} else {
			refs = append(refs, stripBackticks(bullet))
		}
	}
	return refs, resigns, next, nil
}

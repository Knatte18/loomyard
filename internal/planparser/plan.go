// plan.go defines planparser's public struct model of a parsed format-5 `_lym/plan/` directory:
// the plan, its cards and the types their fields hold.
// No parsing logic lives here.

package planparser

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// CardType is the type label a card's own body declares — the key of the card's target list
// (`**Create:**`, `**Edit:**`, and so on) per contracts/specs/loom-plan-spec.md.
type CardType string

// The recognized format-5 card type labels.
const (
	// CardTypeUnknown is the zero value: no recognized type label was seen.
	CardTypeUnknown CardType = ""
	// CardTypeCreate marks a card whose targets are new symbol(s) or file(s).
	CardTypeCreate CardType = "Create"
	// CardTypeEdit marks a card whose targets are existing symbol(s) being changed.
	CardTypeEdit CardType = "Edit"
	// CardTypeDelete marks a card whose targets are existing symbol(s) or whole file(s) being removed.
	CardTypeDelete CardType = "Delete"
	// CardTypeRename marks a card whose targets are old -> new symbol pairs.
	CardTypeRename CardType = "Rename"
	// CardTypeMove marks a card relocating a symbol or file to a new file.
	CardTypeMove CardType = "Move"
	// CardTypeProsa marks a card touching file(s) with no single-symbol owner (docs, design notes).
	CardTypeProsa CardType = "Prosa"
	// CardTypeCustom marks a card that is an explicit escape hatch from the other types.
	CardTypeCustom CardType = "Custom"
	// CardTypeExtends marks a card whose targets are existing symbol(s) or file(s) it only adds to,
	// changing nothing already there.
	CardTypeExtends CardType = "Extends"
)

// Plan is the in-memory form of a fully parsed plan-format plan directory.
type Plan struct {
	// Dir is the plan directory the parse was given.
	Dir string

	// Format is the plan-format version the plan is written against, from the frontmatter.
	// The only recognized version is 5.
	Format int

	// Approved reports that the plan's approval record approves the plan's present content.
	Approved bool

	// flagged mirrors the overview frontmatter's approved: field, which approves nothing.
	flagged bool

	// Root mirrors the overview frontmatter's optional root: field.
	Root string

	// Language mirrors the overview frontmatter's optional language: key.
	// It names a row of the language table by the row's name or by its glyph alphabet's name.
	// A row with no glyph alphabet, such as none, opts the plan out of glyphs.
	// A parsed plan with no key holds the language LanguageDefault names.
	Language string

	// LanguageDefault says which language the plan is of when its overview has no language: key.
	LanguageDefault langtable.PlanDefault

	// languages is the language table Language resolves against, the one the parse was handed.
	// It is nil on a plan built without a parse, which resolves against the shipped table.
	languages *langtable.Table

	// refs is what the parsed plan's refs show about the languages of the code it changes.
	// A copy of the plan that drops cards keeps it, so a ref never changes language with the cards beside it.
	refs refLanguages

	// FirstCard mirrors the overview frontmatter's optional first_card: key, the number of the plan's first card.
	// It is 1 when the key is absent or invalid.
	FirstCard int

	// FirstCardInvalid is the raw text of a first_card: value that is not a positive integer,
	// empty when the key is absent or valid.
	// An invalid value is reported under index-file-mismatch.
	FirstCardInvalid string

	// Framing is the task-framing paragraph(s) between the overview's title heading and its "## Card Index" heading.
	Framing string

	// Cards is every card the Card Index lists, in index order.
	Cards []Card

	// SurfaceRefs records, for a canonicalized path-shaped ref,
	// every pre-canonicalization surface lexeme that the ref's card carried on disk, in first-seen order.
	// It is keyed by the card's `N-<slug>` id first and the canonical model string second:
	// two cards may legitimately spell one canonical string differently,
	// such as a plain path on one card and its file self glyph on another,
	// and one card may also spell one canonical ref two ways across two of its fields.
	// Card.Targets, Card.Uses and Card.Pairs hold the canonicalized glyph strings,
	// so a reader comparing refs never sees the difference.
	// A glyph-shaped ref copied verbatim from a quarry answer, or any ref under Language "none",
	// never appears here.
	SurfaceRefs map[string]map[string][]string

	// SharedDecisions is the raw body text of the overview's optional "## Shared Decisions" section.
	SharedDecisions string

	// RenameMechanic is the raw body text of the overview's optional "## Rename mechanic" section.
	RenameMechanic string

	// PatternChanges is the overview's optional "## PATTERN changes" section, one entry per bullet in body order.
	// It is nil when the overview has no such section or the section holds no bullet.
	PatternChanges []PatternChange

	// OverviewText is the raw text of 00-overview.md.
	OverviewText string

	// Verify is the overview's optional "## verify:" section as one shell command line:
	// the section's non-blank lines, in order, chained with " && ".
	Verify string

	// Part is the part scope of a plan that is one part of a split plan, nil for an ordinary plan.
	// A caller sets it after parsing a part directory;
	// the checks that read it do so only when it is non-nil.
	Part *PartScope

	// Ahead is what the plans of the run's unlanded dependencies create, for a plan written ahead of them; nil otherwise.
	// A caller sets it after parsing,
	// and the checks that read it count a ref it creates as present.
	Ahead *AheadScope

	// overlay is the in-memory plan source the plan was parsed through, nil when there was none.
	overlay *Overlay
}

// PartScope is what the plan checks need to know to read one part of a split plan on its own.
type PartScope struct {
	// Name is the part.
	Name string

	// Handles are the `plan:` handles other parts and shared spots export to this part.
	Handles []string

	// Paths are the worktree-relative new file paths other parts and shared spots export to this part.
	Paths []string

	// SpotPaths are the worktree-relative paths of every shared spot, which no card of a part may target.
	SpotPaths []string
}

// Card is one flat, format-5 plan-format card: the Card Index entry's fields plus everything
// parsed from the card's own file — its type label and target list, its Uses list, its Intent
// prose and ImpactSummary, and its optional Commit/Verify fields.
type Card struct {
	// Number is the card's own flat number (1..N), taken from the Card Index entry.
	Number int

	// Slug is the card's segment, taken from the Card Index entry.
	Slug string

	// Text is the raw text of the card's file.
	Text string

	// Title is the card file's "# Card N — <name>" heading's trailing name text.
	Title string

	// Summary is the Card Index entry's one-line summary.
	Summary string

	// SourcePath is the card's bare worktree-relative source-identity token `_lym/plan/NN-<slug>.md`.
	SourcePath string

	// TypeLabelCount is how many recognized type labels the card body carried.
	// A count above one is legal rather than a defect,
	// so a check must key on TargetGroups, never on the count.
	TypeLabelCount int

	// TargetGroups is one entry per recognized type label the card body carried, in body order.
	// A card carrying the same label twice has two entries.
	TargetGroups []TargetGroup

	// Targets is the flat union across every TargetGroups entry's own Refs, in body order.
	Targets []string

	// Pairs is the flat union across every Rename group's own Pairs, in body order.
	Pairs []MovePair

	// RenameRaw is the flat union across every Rename group's own RenameRaw, in body order.
	RenameRaw []string

	// Declarations is the flat union across every Create group's own Declarations, in body order:
	// one entry per "**Create:**" sub-bullet written in the two-field
	// `plan:<draft-handle>` -> `<declaration head>` arrow grammar.
	Declarations []CardDeclaration

	// Resigns is the flat union across every Edit group's own Resigns, in body order:
	// one entry per "**Edit:**" sub-bullet written in the `<glyph>` -> `<new declaration head>` arrow grammar.
	Resigns []CardResign

	// CreateRaw is the flat union across every Create group's own CreateRaw, in body order:
	// one entry per "**Create:**" sub-bullet whose payload carries the " -> " arrow
	// but fails the two-field declaration grammar.
	CreateRaw []string

	// Uses is the card's "**Uses:**" field: refs the card reads or depends on without targeting.
	Uses []string

	// HasUses reports whether the card carried a "**Uses:**" label at all.
	HasUses bool

	// After is the card's "**After:**" field: the ids, `N-<slug>`, of the earlier cards whose result it needs.
	// It declares a dependency the card's refs need not show, such as one on another card's measured figures.
	After []string

	// HasAfter reports whether the card carried an "**After:**" label at all.
	HasAfter bool

	// Intent is the card body's multi-line "**Intent:**" prose — what, and why.
	Intent string

	// HasIntent reports whether the card carried an "**Intent:**" label at all.
	HasIntent bool

	// ImpactSummary is the card body's inline one-line "**ImpactSummary:**" value.
	ImpactSummary string

	// HasImpactSummary reports whether the card carried an "**ImpactSummary:**" label at all.
	HasImpactSummary bool

	// ImpactSummaryTrailing is every non-label line following the "**ImpactSummary:**" label line.
	// Such lines are reported under impact-summary-multiline.
	ImpactSummaryTrailing []string

	// RetiredLabels is one entry per format-3 label occurrence the card body carried, holding the
	// label's own literal text (e.g. "**Context:**").
	RetiredLabels []string

	// Commit is the card's optional "**Commit:**" field value with surrounding backticks stripped.
	Commit string

	// Verify is the card's optional "**Verify:**" field value, with one pair of backticks around the whole value stripped.
	Verify string

	// HasVerify reports whether the card carried a "**Verify:**" label at all.
	HasVerify bool
}

// TargetGroup is one type label's own occurrence on a card.
type TargetGroup struct {
	// Type is the CardType this group's own label declared.
	Type CardType

	// Refs is this group's own backtick-wrapped sub-bullets, in body order.
	// For a Rename group, Refs carries both endpoints of every one of that group's own Pairs entries,
	// Old then New, in pair order.
	Refs []string

	// Pairs is every well-formed "- `old` -> `new`" sub-bullet this group's own "**Rename:**" label carried.
	// Populated when Type is CardTypeRename only.
	Pairs []MovePair

	// RenameRaw is every sub-bullet under this group's own "**Rename:**" label
	// that failed the two-symbol pair grammar.
	// Populated when Type is CardTypeRename only.
	RenameRaw []string

	// Declarations is every "**Create:**" sub-bullet this group's own label carried
	// in the two-field `plan:<draft-handle>` -> `<declaration head>` arrow grammar.
	// Populated when Type is CardTypeCreate only.
	Declarations []CardDeclaration

	// CreateRaw is every sub-bullet under this group's own "**Create:**" label
	// whose payload carries the " -> " arrow but fails the two-field declaration grammar.
	// Populated when Type is CardTypeCreate only.
	CreateRaw []string

	// Resigns is every "**Edit:**" or "**Extends:**" sub-bullet this group's own label carried
	// in the `<glyph>` -> `<new declaration head>` arrow grammar.
	// Populated when Type is CardTypeEdit or CardTypeExtends only.
	// The arrow's left token is also in Refs, so the member stays an ordinary target.
	// An Extends group's resigns stay out of the card's own Resigns.
	Resigns []CardResign
}

// CardDeclaration is one "**Create:**" sub-bullet's handle and declaration head, both verbatim:
// the handle is the `plan:<draft-handle>` token left of the arrow,
// and Decl is the declaration head text right of it.
type CardDeclaration struct {
	Handle, Decl string
}

// CardResign is one "**Edit:**" sub-bullet's re-sign marker, both tokens verbatim:
// Target is the token left of the arrow, which names the member whose signature changes,
// and Decl is the new declaration head text right of it.
type CardResign struct {
	Target, Decl string
}

// MovePair is one well-formed "old -> new" sub-bullet:
// a Rename card declaring that Old is renamed to New.
type MovePair struct {
	Old, New string
}

// ID returns the stable "N-<slug>" identifier used to name a card.
func (c Card) ID() string {
	return fmt.Sprintf("%d-%s", c.Number, c.Slug)
}

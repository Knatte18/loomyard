// plan.go defines planparser's public struct model: Plan (the whole parsed `_lym/plan/` directory)
// and Card (one flat, format-5 plan-format card), plus CardType (a card's own type label),
// TargetGroup (one type label's own occurrence on a card), and MovePair (the normalized-path pair
// a Rename group's Pairs field carries).
// No parsing logic lives here — see parse.go, normalize.go, and sections.go for how these types are
// filled.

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
	// CardTypeCustom marks a card that is an explicit escape hatch from the other seven types.
	CardTypeCustom CardType = "Custom"
	// CardTypeExtends marks a card whose targets are existing symbol(s) or file(s) it only adds to, changing nothing already there.
	CardTypeExtends CardType = "Extends"
)

// Plan is the in-memory form of a fully parsed plan-format plan directory.
type Plan struct {
	// Dir is the plan directory ParsePlan was given.
	Dir string

	// Format is the plan-format version the plan is written against from the frontmatter.
	// The only version Validate currently recognizes is 5.
	Format int

	// Approved mirrors the overview frontmatter's approved: field.
	Approved bool

	// Root mirrors the overview frontmatter's optional root: field.
	Root string

	// Language mirrors the overview frontmatter's optional language: key.
	// It names a row of the language table by the row's name or by its glyph alphabet's name.
	// A row with no glyph alphabet, such as none, opts the plan out of glyphs.
	// The parse writes the absent key as the table's absent plan language.
	Language string

	// languages is the language table Language resolves against, the one the parse was handed.
	// It is nil on a plan built without a parse, which resolves against the shipped table.
	languages *langtable.Table

	// FirstCard mirrors the overview frontmatter's optional first_card: key, the number of the plan's first card.
	// It is 1 when the key is absent or invalid, so a rework generation can number its cards on from the generation it retires.
	FirstCard int

	// FirstCardInvalid is the raw text of a first_card: value that is not a positive integer, empty when the key is absent or valid.
	// index-file-mismatch reports it.
	FirstCardInvalid string

	// Framing is the task-framing paragraph(s) between the overview's title heading and its "## Card Index" heading.
	Framing string

	// Cards is every card the Card Index lists, in index order.
	Cards []Card

	// SurfaceRefs records, for a canonicalized path-shaped ref, EVERY pre-canonicalization surface
	// lexeme that ref's own card actually carried on disk, in first-seen order. It is keyed card
	// identity first (the same "N-<slug>" string cardID builds), canonical model string second — the
	// two-level shape matters: two cards may legitimately spell one canonical string differently (a
	// plain path on one card, its file self glyph on another), and a flat one-level map would
	// silently lose one of them.
	// The value is a SLICE for the same reason the map has two levels: ONE card may also spell one
	// canonical ref two ways across two of its own fields, and a single-lexeme value kept only the
	// last one — so RewriteRefs rewrote that bullet and left the other spelling stale, producing a
	// half-rewritten card (crucible round opus-medium-r6, R6-13).
	// Card.Targets/Uses/Pairs stay []string/[]MovePair and unchanged in type, holding the
	// canonicalized glyph strings, so websterengine.deriveEdges and refsIntersect never see the
	// difference; a later batch's RewriteRefs is SurfaceRefs' only consumer.
	// A glyph-shaped ref copied verbatim from a quarry answer, or any ref under Language "none",
	// never appears here at all.
	SurfaceRefs map[string]map[string][]string

	// SharedDecisions is the raw body text of the overview's optional "## Shared Decisions" section.
	SharedDecisions string

	// RenameMechanic is the raw body text of the overview's optional "## Rename mechanic" section.
	RenameMechanic string

	// PatternChanges is the overview's optional "## PATTERN changes" section, one entry per bullet in body order.
	// It is nil when the overview has no such section or the section holds no bullet.
	PatternChanges []PatternChange

	// OverviewText is the raw text of 00-overview.md, read only by CheckCardFabricReference.
	OverviewText string

	// Verify is the overview's optional "## verify:" section as one shell command line:
	// the section's non-blank lines, in order, chained with " && ".
	Verify string

	// Part is the part scope of a plan that is one part of a split plan, nil for an ordinary plan.
	// A caller sets it after parsing a part directory; the checks that read it do so only when it is non-nil.
	Part *PartScope

	// Ahead is what the plans of the run's unlanded dependencies create, for a plan written ahead of them; nil otherwise.
	// A caller sets it after parsing, and the checks that read it count a ref it creates as present.
	Ahead *AheadScope

	// overlay is the in-memory plan source the plan was parsed through, nil for a plan ParsePlan or ParsePlanFrom built.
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

	// Text is the raw text of the card's file, read only by CheckCardFabricReference and the PATTERN entry readers of patternentry.go.
	Text string

	// Title is the card file's "# Card N — <name>" heading's trailing name text.
	Title string

	// Summary is the Card Index entry's one-line summary.
	Summary string

	// SourcePath is the card's bare worktree-relative source-identity token `_lym/plan/NN-<slug>.md`.
	SourcePath string

	// TypeLabelCount is how many recognized type labels the card body carried.
	// A count above one is legal rather than a defect, and a check keys on TargetGroups, never on the count.
	TypeLabelCount int

	// TargetGroups is one entry per recognized type label the card body carried, in body order.
	// A card carrying two labels has two entries, and a card carrying the same label twice also
	// has two entries.
	TargetGroups []TargetGroup

	// Targets is the flat union across every TargetGroups entry's own Refs, in body order.
	// Retained because downstream consumers and the card-generic checks read it.
	Targets []string

	// Pairs is the flat union across every Rename group's own Pairs, in body order. Retained
	// because downstream consumers and the card-generic checks read it.
	Pairs []MovePair

	// RenameRaw is the flat union across every Rename group's own RenameRaw, in body order.
	// Retained because downstream consumers and the card-generic checks read it.
	RenameRaw []string

	// Declarations is the flat union across every Create group's own Declarations, in body
	// order: one entry per "**Create:**" sub-bullet written in the two-field
	// `plan:<draft-handle>` -> `<declaration head>` arrow grammar.
	Declarations []CardDeclaration

	// Resigns is the flat union across every Edit group's own Resigns, in body order: one entry per "**Edit:**" sub-bullet written in the `<glyph>` -> `<new declaration head>` arrow grammar.
	Resigns []CardResign

	// CreateRaw is the flat union across every Create group's own CreateRaw, in body order: one
	// entry per "**Create:**" sub-bullet whose payload carries the " -> " arrow but fails the
	// two-field declaration grammar, named the way RenameRaw is named and read by
	// checkHandleMalformed (validate.go).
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

	// ImpactSummaryTrailing is every non-label line following the "**ImpactSummary:**" label line,
	// captured rather than discarded so the impact-summary-multiline check has something to report.
	ImpactSummaryTrailing []string

	// RetiredLabels is one entry per format-3 label occurrence the card body carried, holding the
	// label's own literal text (e.g. "**Context:**").
	RetiredLabels []string

	// Commit is the card's optional "**Commit:**" field value with surrounding backticks stripped.
	Commit string

	// Verify is the card's optional "**Verify:**" field's value, taken verbatim.
	Verify string

	// HasVerify reports whether the card carried a "**Verify:**" label at all.
	HasVerify bool
}

// TargetGroup is one type label's own occurrence on a card. Its Type is the CardType that label
// declares, its Refs is that label's own backtick-wrapped sub-bullets in body order, and its
// Pairs/RenameRaw are populated only when Type is CardTypeRename.
type TargetGroup struct {
	// Type is the CardType this group's own label declared.
	Type CardType

	// Refs is this group's own backtick-wrapped sub-bullets, in body order. For a Rename group,
	// Refs carries both endpoints of every one of that group's own Pairs entries, Old then New,
	// in pair order.
	Refs []string

	// Pairs is every well-formed "- `old` -> `new`" sub-bullet this group's own "**Rename:**"
	// label carried. Populated when Type is CardTypeRename only.
	Pairs []MovePair

	// RenameRaw is every sub-bullet under this group's own "**Rename:**" label that failed the
	// two-symbol pair grammar. Populated when Type is CardTypeRename only.
	RenameRaw []string

	// Declarations is every "**Create:**" sub-bullet this group's own label carried in the
	// two-field `plan:<draft-handle>` -> `<declaration head>` arrow grammar. Populated when
	// Type is CardTypeCreate only.
	Declarations []CardDeclaration

	// CreateRaw is every sub-bullet under this group's own "**Create:**" label whose payload
	// carries the " -> " arrow but fails the two-field declaration grammar. Populated when Type
	// is CardTypeCreate only.
	CreateRaw []string

	// Resigns is every "**Edit:**" or "**Extends:**" sub-bullet this group's own label carried in the `<glyph>` -> `<new declaration head>` arrow grammar.
	// Populated when Type is CardTypeEdit or CardTypeExtends only.
	// The arrow's left token is also in Refs, so the member stays an ordinary target.
	// An Extends group's resigns stay out of the card's own Resigns.
	Resigns []CardResign
}

// CardDeclaration is one "**Create:**" sub-bullet's handle and declaration head, both verbatim:
// the handle is the `plan:<draft-handle>` token left of the arrow, and Decl is the declaration
// head text right of it.
type CardDeclaration struct {
	Handle, Decl string
}

// CardResign is one "**Edit:**" sub-bullet's re-sign marker, both tokens verbatim:
// Target is the token left of the arrow, which names the member whose signature changes, and Decl is the new declaration head text right of it.
type CardResign struct {
	Target, Decl string
}

// MovePair is one well-formed "old -> new" sub-bullet: a Rename card declaring that Old is
// renamed to New.
type MovePair struct {
	Old, New string
}

// ID returns the stable "N-<slug>" identifier used to name a card, exported so
// internal/planglyph can delete its cardIDOf duplicate (internal/planglyph/resolve.go). It renders
// identically to validate.go's own unexported cardID.
func (c Card) ID() string {
	return fmt.Sprintf("%d-%s", c.Number, c.Slug)
}

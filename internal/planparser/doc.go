// Package planparser is the sole parser and sole writer of the on-disk plan format under `_lym/plan/`.
// contracts/specs/loom-plan-spec.md pins that format.
// No other package reads or writes `_lym/plan/` directly.
// Every consumer goes through ParsePlan and the Plan/Card model it returns.
// Overlay is a read path that writes no `_lym/plan/` byte: it lays proposed contents over a plan directory in memory.
//
// # The Glyph Conversion Chokepoint Invariant
//
// loomyard performs no glyph-to-path or path-to-glyph conversion of its own.
// glyph.Self is the only path-to-glyph call, and Glyph.UnitPath is the only glyph-to-path call.
// glyph.Parse and Glyph.String are the only glyph grammar.
// No code in this package or its callers may apply `strings.TrimSuffix(s, "#")` to a glyph-typed value.
// None may read Glyph.Unit as a disk path or run a local regex over a glyph string.
// cmd/lym/constraintchokepoint_test.go guards this mechanically.
// The one exception is the external-test pseudo-unit `<dir>_test`, which Glyph.UnitPath returns unchanged;
// GoPackageDir and GoPackageCounterpart (targetdirs.go) map it to its package directory and back.
// ParseRef is the one alphabet choice for a plan ref and for a `plan:` handle's body;
// it reads the alphabet from the plan's `language:`.
// Quarry's Enclose is a location-to-glyph conversion, and internal/planglyph's EncloseAt is its one sanctioned call.
//
// # Path ownership
//
// planparser owns where the plan directory lives.
// PlanDirName, PlanDirRel, PlanDir, PlanOverview, PlanScratchDir and RenumberJournalPath declare it.
// InsertCard and RemoveCard write the renumber journal before they touch the plan directory.
// They remove it when they finish, so a journal found on disk is an interrupted renumber.
// RestoreRenumber undoes it, and discards any edit made to the journaled files since.
// InsertCard and RemoveCard rewrite no reference in a plan file the caller names frozen.
// A frozen overview still gets its Card Index renumbered.
// The package never resolves cwd; the caller supplies the anchor path.
// In a lym worktree that is lymcwd.Location.AnchorPath() and never WorktreePath().
//
// # Type model
//
// A Card carries one or more type labels.
// Each label's own occurrence is a TargetGroup (TargetGroups).
// The flat Targets, Pairs, and RenameRaw fields are the union across the card's TargetGroups, in body order.
// A check must key on TargetGroups, never on a first label seen, or it reintroduces first-label-wins.
// An Edit group's bullet may carry the re-sign arrow, `<glyph>` -> `<new declaration head>`, marking a signature change.
// Its left token also stays in Refs, so the member remains an ordinary Edit target.
//
// An Extends group holds existing refs the card only adds to.
// Its refs join the card's flat Targets as an Edit group's do.
// An arrow bullet in an Extends group is in the group's own Resigns only, never the card's flat Resigns,
// and the extends-resign check refuses it.
//
// A card's After field lists the ids, `N-<slug>`, of the earlier cards whose result it needs.
// It declares a dependency no ref of the two cards need show, and DeclaresDependency reads it for a batcher.
// UndeclaredDependencies returns the earlier cards a card's Intent names, by id or as `card N`, that its After lacks;
// the plan gate refuses each, so the entry points do not run it.
//
// Only path-shaped Targets/Uses/Pairs entries are normalized, at parse time (canonicalizablePath in normalize.go).
// A glyph-, handle-, or symbol-shaped entry is stored verbatim.
// Classification is by shape alone and never runs `go doc` or spawns a process.
// planparser spawns no process and stays tier1-pure per the Test Tier Purity Invariant.
//
// The overview's optional `root:` frontmatter key names a worktree-relative directory.
// Every path-shaped card ref resolves against it at parse time, unless the ref is `//`-prefixed.
// A `//`-prefixed ref is worktree-root-relative.
// A malformed result is left in place; catching it is the validator's job.
//
// # Field presence and validation
//
// Format 4 omits a field with no content rather than writing a `none` sentinel.
// ParsePlan records a HasX presence bit per recognized label and keeps the nil-versus-empty distinction on its slice.
// A label written with no bullets is a card-field-empty defect; an omitted required label is card-missing-field.
// The format-3 labels stay recognized and route into RetiredLabels, so none is swallowed into Intent:'s prose.
//
// The parse step is lenient at the card level.
// A malformed bullet or an absent field is recorded in the model, so Validate can enumerate every defect in one pass.
// ParsePlan fails loud only on document-structure errors.
// Validate (validate.go) implements the plan format's validation checks; ParsePlan implements none of them.
//
// # Reads beside ParsePlan
//
// OverviewWithoutCardIndex returns the overview's bytes with the Card Index section cut out.
// IdentityText returns them without the frontmatter's `approved:` line, so an approval alone never counts as a change.
// CardSeeds reads no disk.
// Plan.IsTestFile reports whether a repository-relative path is a test file of the plan's language row.
// A row with no test-file pattern, `none` included, and a language that names no row read every path as a test file.
// A cap built on them over-covers.
//
// # Checks outside both entry points
//
// These checks sit outside ValidateFormat and Validate:
// CheckFirstCard, CheckCardFabricReference, CheckFabricVocabularyName and CheckEditTestFile.
// Each needs told input such as the done set or a matcher.
// CheckCardFabricReference scans the raw text the parse step records in Plan.OverviewText and Card.Text.
// It reads no file, so planparser stays the sole parser.
//
// # Part scope
//
// Plan.Part, a *PartScope, marks a plan that is one part of a split plan; a caller sets it after parsing.
// It is nil for an ordinary plan, whose findings it never changes.
// Plan.Reparse keeps the scope.
//
// # Ahead scope
//
// Plan.Ahead, an *AheadScope, holds what the plans of a run's unlanded dependencies create.
// A caller sets it after parsing.
// AheadCreates builds it from those plans: each Create target and Rename New side, and the paths and units they name.
// It also keeps each Create declaration's head, keyed by the glyph its handle names.
// path-missing reads a path the scope creates as present.
// It is nil for a plan written ahead of nothing, and Plan.Reparse keeps it.
//
// # Entry-line cap
//
// pattern-entry-line-cap fails a card whose fenced code block holds a PATTERN.md-style entry line:
// a line starting "- `PATTERN-" whose rule text exceeds pattern.MaxEntryTextChars runes.
// It reads Card.Text alone and scans fenced blocks only.
//
// # Verify chains
//
// verify-nested-module, verify-module-wide and verify-package-missing read a shell chain through one splitter.
// The splitter is exported as VerifyCommands.
// They read card Verify values only; the overview's `## verify:` section is parsed but no check reads it.
//
// # The language: key and the glyph alphabet
//
// The overview's optional `language:` key names a row of the language table.
// It names the row by the row's name or by its glyph alphabet's name, so `csharp` and `dotnet` name one row.
// An absent key names the table's absent plan language, go.
// The parse resolves the key against the table it is handed.
// Every reader compares the resolved row, never the raw key.
// The row's glyph alphabet is the alphabet of the plan's symbol-shaped Targets/Uses/Pairs entries.
// A row with none, such as none, opts a plan out of glyphs entirely.
// Under a row with a glyph alphabet, ParsePlan canonicalizes every eligible path-shaped entry into its glyph string.
// It does so through the Go unit alphabet under every alphabet.
// The row's plan kind picks the code a plan runs beside the shared glyph checks.
// That code sits in this package's registry of plan kinds.
//
// Under csharp, python, typescript and rust, ParseRef returns a ref the plan's alphabet accepts as that alphabet's glyph.
// It returns a ref only the Go alphabet accepts only when it is a self glyph.
// It returns any other ref as the plan alphabet's parse error.
// A slash-free self glyph such as `Glyphchain.Sharp#` reads as a namespace under csharp and as a module under python.
// It has no disk path.
// So there a repository-root file or directory spelled without a slash is not checked against the disk.
//
// Plan.GoToolchain is true under a row of the go plan kind.
// It is the one test for the checks that read Go source or Go toolchain semantics.
// Those checks leave plans of every other kind alone.
// Plan.ResignsMembers is true under a row of the csharp plan kind, whose re-signed members get minted glyphs.
// Plan.ParseMintedID parses such a minted id in the alphabet the plan's kind mints it in.
// A plan of the python kind runs no check of its own; its kind seeds a Python test scoper from its cards.
// A plan of the none kind runs no check of its own, and no glyph check under a row with no glyph alphabet;
// its cards seed a test scoper through the seeder of the hub row's plan kind.
// A hub whose kind is none too has them seed it by path.
// There a glyph or `plan:` handle seeds the file its unit names, when that is a source file of the hub's row.
//
// plan-language-mismatch refuses a plan whose Targets name only files of another row with a glyph alphabet;
// a member glyph, a `plan:` handle or an extensionless self glyph lifts the refusal.
// Some plan kinds, such as csharp, read a slash-free self glyph as a unit that names no path.
// Under such a kind, rename-namespace-pair refuses a Rename pair of two self glyphs.
// It does so when the slash-free old side names nothing on disk.
// glyph-malformed's hint names every other row whose glyph alphabet parses the malformed entry.
// No code in this package outside the plan kind registry names one of quarry's glyph alphabets other than Go.
// rename-leaves-test refuses a symbol Rename pair while a card lists a test named after the symbol under Edit;
// that card has no Rename pair of its own.
package planparser

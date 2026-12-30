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
// A renumber journal found on disk is an interrupted renumber by InsertCard or RemoveCard.
// RestoreRenumber undoes it, and discards any edit made to the journaled files since.
// InsertCard and RemoveCard rewrite no reference in a plan file the caller names frozen.
// A frozen overview still gets its Card Index renumbered.
// JoinParts rewrites the references in each part's text that name the part's own cards.
// It reports the lines it cannot judge.
// The package never resolves cwd; the caller supplies the anchor path.
// In a lym worktree that is lymcwd.Location.AnchorPath() and never WorktreePath().
//
// # Approval
//
// A plan's approval is a record beside the plan directory, at ApprovalPath, which holds a digest of the plan.
// ParsePlan sets Plan.Approved only when the digest is that of the plan it read.
// So any change of the overview or a card ends the approval, and the overview's `approved:` key has no effect.
// RecordApproval approves the plan as it stands, and KeepApproval carries the approval over a change lym makes.
// Approved reads the approval, and ApprovedOrFlagged also counts the flag CarryFlag would carry over.
// RewriteRefs keeps it; InsertCard, RemoveCard and JoinParts do not, since they change what was reviewed.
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
// It declares a dependency no ref of the two cards need show, and DeclaresDependency reads it.
// UndeclaredDependencies returns the earlier cards a card's Intent names, by id or as `card N`, that its After lacks.
// Each one is grounds to refuse the plan, and the entry points do not run this check.
//
// Only path-shaped Targets/Uses/Pairs entries are normalized, at parse time.
// A glyph-, handle-, or symbol-shaped entry is stored verbatim.
// Classification is by shape alone.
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
// A card label in a code fence that lost its closing line is one of them, when the card's fences show the loss.
// A card's code fence opened on a list-item line is another.
// So is a line of a list field that is no `- ` bullet, and so is text below a `**Verify:**` line.
// So is a `**Commit:**` or `**Verify:**` with no value on its label line.
// So is a second label of a field a card holds once.
// So is text outside a fenced code block before the first label or below a `**Commit:**` line.
// Validate (validate.go) implements the plan format's validation checks; ParsePlan implements none of them.
//
// A line in a fenced code block is text.
// No label there opens a card field, and no heading there opens or ends a section of the overview.
//
// # Reads beside ParsePlan
//
// OverviewWithoutCardIndex returns the overview's bytes with the Card Index section cut out.
// IdentityText returns them without the frontmatter's `approved:` line, so that line alone never counts as a change.
// CardSeeds reads no disk.
// Plan.IsTestFile reports whether a repository-relative path is a test file of the plan's language row.
// A row with no test-file pattern, `none` included, and a language that names no row read every path as a test file.
// A cap built on them over-covers.
//
// # Checks outside both entry points
//
// These checks sit outside ValidateFormat and Validate:
// CheckCardFabricReference, CheckFabricVocabularyName and CheckEditTestFile.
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
// VerifyCommands splits a shell chain as verify-nested-module, verify-module-wide and verify-package-missing read it.
// They read card Verify values only; the overview's `## verify:` section is parsed but no check reads it.
//
// # The language: key and the glyph alphabet
//
// The overview's optional `language:` key names a row of the language table.
// It names the row by the row's name or by its glyph alphabet's name, so `csharp` and `dotnet` name one row.
// An absent key names go in a hub that lists languages, and none in a hub that lists none.
// The caller tells the parse which of the two the plan's hub is.
// The parse resolves the key against the table it is handed.
// Every reader compares the resolved row, never the raw key.
// The row's glyph alphabet is the plan's own, for its symbol-shaped Targets/Uses/Pairs entries.
// A row with none, such as none, opts a plan out of glyphs entirely.
// Under a row with a glyph alphabet, ParsePlan canonicalizes every eligible path-shaped entry into its glyph string.
// It does so through the Go unit alphabet under every alphabet.
// The row's plan kind picks the code a plan runs beside the shared glyph checks.
// That code sits in this package's registry of plan kinds.
//
// A plan may change code of several languages, each member ref read in its own.
// The source files the plan's Targets and Uses name say which languages it holds beside its own.
// A member whose unit is a source file is read in that file's language alone.
// A dotted unit with no slash that the plan's own language spells as a name is a source file only when a card names it.
// Any other member is read first in the languages of the source files on its own card.
// The plan's own language comes next, and those of the plan's other source files last.
// A dotted unit with no slash is read first in the languages whose units are no paths.
// ParseRef returns the first reading that parses, else the parse error of the plan's own alphabet.
// RefReadings returns them all, for a caller that can tell them apart by a declaration head.
// A plan that names no file of another language reads every member in its own.
// A self glyph is read in the plan's own alphabet, else as a path in the Go unit alphabet.
// A dotted one with no slash is also read as a namespace or module of the source files its card names.
// It then has no disk path.
// A slash-free self glyph such as `Glyphchain.Sharp#` reads as a namespace under csharp and as a module under python.
// It has no disk path.
// So there a repository-root file or directory spelled without a slash is not checked against the disk.
//
// Plan.GoToolchain is true for a plan whose own row, or some ref's, is of the go plan kind.
// It is the one test for running the checks that read Go source or Go toolchain semantics.
// Those checks leave every plan with no Go code alone, and in a mixed plan the refs of the other languages.
// Plan.ResignsMember is true for a member that some reading places in a row of the csharp plan kind.
// The re-signed members of that kind get minted glyphs.
// A plan of the python kind runs no check of its own; its kind seeds a Python test scoper from its cards.
// A plan of the none kind runs no check of its own, and no glyph check under a row with no glyph alphabet;
// its cards seed a test scoper through the seeder of the plan kind of the scoper's row.
// A row whose kind is none too has them seed it by path.
// There a glyph or `plan:` handle seeds the file its unit names, when that is a source file of that row.
// A plan of another language than the scoper's seeds the files its refs name.
// For a symbol that gives no file it names its own language.
//
// plan-language-mismatch refuses a plan whose Targets name only files of another row with a glyph alphabet;
// a member glyph, a `plan:` handle or an extensionless self glyph lifts the refusal.
// Some plan kinds, such as csharp, read a slash-free self glyph as a unit that names no path.
// Under such a kind, rename-namespace-pair refuses a Rename pair of two self glyphs.
// It does so when the slash-free old side names nothing on disk.
// glyph-malformed's hint names every row whose glyph alphabet parses the malformed entry.
// It names none when the entry's unit is a source file, which fixes its language.
// No code in this package names one of quarry's glyph alphabets other than Go.
// rename-leaves-test refuses a symbol Rename pair while a card lists a test named after the symbol under Edit;
// that card has no Rename pair of its own.
package planparser

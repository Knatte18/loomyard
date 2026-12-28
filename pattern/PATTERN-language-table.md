# PATTERN-language-table

## The table

A choice that differs by language reads the row of the language it is about, or every row,
of the table `internal/langtable` parses from its one embedded file.
A hub lists its languages in `gate.languages`, each a row's name,
and a tier names its own through `gate.tiers.<tier>.scoper`, which it may leave out only in a hub of one language.
No hub overrides a row or adds one.

- No language of a hub is its main one, and the order of the list decides nothing.
  `Config.HubLanguages` in `internal/gateslot` gives the languages in the order of the table,
  and code that must take one of several takes the first of them there.
  `TestLoadConfig_LanguageOrderDecidesNothing` in `internal/gateslot` holds the loaded config to that.
- A rule that acts on one language acts on each language of the hub alike, by what that language's row can do.
  Where a row cannot do a thing, its tiers run whole.
- A choice about one tier reads that tier's row, through `Config.LanguageOf`.
  A farm run is one such choice: its toolchain, dependencies and lease are of its tier's row, and so is a kept-off check.
  A step that a row's gate extras add to a call reads the first of the hub's languages whose row takes them,
  through `Config.ExtrasView`, and acts only on the tiers `Config.TakesGoExtras` holds for.
- A config of several languages is read as none of them: its `Scoper` is empty, and `Config.Language` gives no row.
- Code that serves the tiers of one language, such as a scope kind's derivation or a red-first kind's run,
  gets `Config.ViewOf` that language,
  so it reads the row and the tiers of its own language alone.
- What a farm is offered for a hub is derived from every language of the hub, by `Config.FarmLanguages`.
- Code that chooses between a hub's languages names none of them, so a new row works beside every other.
  `TestConfig_LanguageRowReads` in `internal/gateslot`, and `TestKindRegistries_CoverEveryDeclaredKind`
  and `TestComputeScope_JudgesAChangePerLanguageInAHubOfEveryRow` in `internal/gatecli`,
  go over every row of the shipped table, each beside all the others.
  `TestApplyPreset` in `internal/configcli` adds every preset to a hub of each row.
- A consumer that loads the hub's gate config reads the row through the config that load returns.
  No decision site reads a package-level table, so a test hands a consumer a table it parsed itself.
- A plan names its row in its front matter `language`, by the row's name or its glyph alphabet's name.
  Every reader compares the row the plan parse resolved, never the raw name.
  Which row a plan without the key names depends on its hub,
  so whoever parses a plan hands the parse the `Config.PlanDefault` of the hub's gate config.
  A caller that reads only what no plan language changes, such as a card's number or the plan's approval,
  hands it `langtable.HubWithLanguages` and says so in a comment;
  a tool that knows no hub hands it that constant too.
- A plan may change code of several languages, so a choice about one ref or file reads that ref's or file's row,
  through `internal/planparser`, and never the plan's.
  `TestPlanLanguage_NamesARowByItsNameOrItsGlyphAlphabet` there goes over every row with a glyph alphabet,
  each as a plan's own language beside all the others.
- A site that reads every row in every hub, such as the shell guard or the landing's fixer cap,
  is handed the shipped table at its call.
  A row adds refusals to such a site and never removes one the site holds fixed.
- The farm server loads no hub config: it runs exactly the rows of its own build's table that own a farm block,
  through the one load of the shipped table.

`TestLeafInvariant_StandardLibraryAndYAMLOnly` in `internal/langtable` holds that package's imports
to the standard library and `gopkg.in/yaml.v3`.

## Kinds and registries

Code that a row cannot say as data sits behind a kind the row names,
and a tier's counting code behind the kind the tier names.
`internal/langtable` declares each concern's closed set of kinds.

- Each concern has one registry, a map keyed by its kind type, in the package that owns the concern,
  and a tier0 test there fails when a declared kind has no entry.
  A new kind is a new name in `internal/langtable` and a new entry in that registry.
- A counter kind is chosen by a hub's tier, never by a row.
  The row whose language's test runners it reads lists it in `counters`, and no other row does.
  A kind that reads the run of any command is declared of no language, and no row lists it.
  Such a kind is what a hub whose language has no row counts with, so it names no language or test runner.
  Its declaration states the results format its tier sets, whether it may keep a test cache,
  whether a passing run names a project that ran no test, whether it counts tests at all,
  and the facts farm placement reads, so tier validation and placement read the declaration and never a kind's name.
- An import-reading scope kind is a language's import reader in the kind's own package, such as `internal/pythonimpact`.
  It runs over `internal/importimpact`, the closure every such kind shares.
- A farm kind's code spans both ends of a farm run, so it has one registry in each farm package that holds code for it.
  The farm layer reads no table: it names its toolchain and dependency kinds in `lymnet/farmlang`
  and takes each language's facts as plain data, which `gateslot.FarmFacts` alone builds from the rows.
  `TestFarmLanguageFacts_MatchTheShippedTable` in `cmd/lym` holds the two to the table.
- A row's glyph alphabet keys the code of the glyph checks, since quarry supplies the closed set of alphabets:
  `alphabetCodes` in `internal/planglyph` holds one entry per alphabet, no alphabet stands in for another,
  and `TestAlphabetCodes_CoverEveryTableAlphabet` there fails when an alphabet a row names has no entry.

## Literals

A row's file-name facts are spelled only in the table and in the code behind its kinds.
A site elsewhere reads the rows instead, or moves behind a kind a row names.

`TestLanguageLiterals_StayInTheTableAndItsAdapters` in `internal/langtable` enforces this;
`literalExemptions` beside it lists the places that may spell one, each with its reason.
It matches whole string literals in non-test Go files only, such as `".go"` or `"go.mod"`, and no row name.

## Glyph alphabets

A branch on one of quarry's named glyph alphabets other than Go sits only in the alphabet registry.
A site elsewhere reads the rows, as the `glyph-malformed` hint does,
or takes the alphabet of the glyph it holds, as a parse of a quarry-minted id does.

`TestGlyphAlphabets_StayInTheAlphabetRegistry` in `internal/planglyph` enforces this
on references to quarry's alphabet constants in non-test Go files,
and fails when an alphabet a row names, other than Go, is missing from its scanned list.
The Go constant stays unscanned, since quarry spells every path in the Go unit alphabet whatever the language;
review, not the scan, catches a Go-only branch keyed on it.

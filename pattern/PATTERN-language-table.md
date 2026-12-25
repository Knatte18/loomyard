# PATTERN-language-table

Choosing behaviour by a hub's language: only `langtable`'s rows, from one shipped file;
code only behind a declared kind, a row's or, for a counter, a tier's;
one registry per concern, covering every kind it declares;
no row's file-name literal or named glyph alphabet elsewhere.

## The table

Rule: A choice that differs by a hub's language reads the hub's row, or every row,
of the table `internal/langtable` parses from its one embedded file.

- A hub names its row through `gate.scoper`; no hub overrides a row or adds one.
- A consumer that loads the hub's gate config reads the row through the config that load returns.
  No decision site reads a package-level table, so a test hands a consumer a table it parsed itself.
- A plan names its row in its front matter `language`, by the row's name or its glyph alphabet's name.
  The plan parse resolves it against the table it is handed,
  and every reader compares the resolved row, never the raw name.
- A site that reads every row in every hub, such as the shell guard or the landing's fixer cap,
  is handed the shipped table at its call.
  A row adds refusals to such a site and never removes one the site holds fixed.
- The farm server loads no hub config: it runs exactly the rows of its own build's table that own a farm block,
  through the one load of the shipped table.
- `internal/langtable` imports the standard library and `gopkg.in/yaml.v3` alone.

## Kinds and registries

Rule: Code that a row cannot say as data sits behind a kind the row names,
and a tier's counting code behind the kind the tier names.

- `internal/langtable` declares each concern's closed set of kinds.
- Each concern has one registry, keyed by kind, in the package that owns the concern,
  and a tier0 test there fails when a declared kind has no entry:
  - scope kinds: `scopeKinds` in `internal/gatecli`;
  - red-first kinds: `redFirstKinds` in `internal/gatecli`;
  - gate extras kinds: `goExtrasByKind` in `internal/gateslot`;
  - build cache kinds: `trims` in `internal/buildcache`;
  - plan kinds: `planKinds` in `internal/planparser`;
  - formatter kinds: `formatters` in `internal/sourceformat`;
  - import remover kinds: `removers` in `internal/unusedimports`;
  - comment kinds: `commentReaders` in `internal/rewriteengine`;
  - farm toolchain kinds: `hubToolchains` in `lymnet/farmcaller` and `serverToolchains` in `lymnet/farmserve`;
  - farm dependency kinds: `dependencyLayouts` in `lymnet/farmlang`, `hubDependencyKinds` in `lymnet/farmcaller`
    and `serverDependencyKinds` in `lymnet/farmserve`;
  - counter kinds: `counterKinds` in `internal/gatecli`.
- A counter kind is named by a hub's tier, not by a row, whatever row the hub names.
  Its declaration states the results format its tier sets, whether it may keep a test cache,
  and the facts farm placement reads, so tier validation and placement read the declaration and never a kind's name.
- An import-reading scope kind is a language's import reader in the kind's own package, such as `internal/pythonimpact`.
  It runs over `internal/importimpact`, which holds the closure every such kind shares.
  The closure reads the hub's row for the source extensions, tool paths and test-file names.
- A farm kind's code spans both ends of a farm run, so it has one registry in each farm package that holds code for it.
- A new kind is a new name in `internal/langtable` and a new entry in its concern's registry.
- The farm layer reads no table: it names its farm toolchain and dependency kinds in `lymnet/farmlang`
  and takes each language's facts as plain data, which `gateslot.FarmFacts` alone builds from the rows.
  A tier0 contract test in `cmd/lym` holds the two kind lists, and the fact sets the module's tests take, to the table.
- A row's glyph alphabet keys the code of the glyph checks, since quarry supplies the closed set of alphabets:
  `alphabetCodes` in `internal/planglyph` holds one entry per alphabet, no alphabet stands in for another,
  and a tier0 test there fails when an alphabet a row names has no entry.

## Literals

Rule: A row's file-name facts are spelled only in the table and in the code behind its kinds.

- A tier0 scan fails on a string literal, in a non-test Go file under a root of `scankit.SourceRoots()`,
  equal to a row's source extension, runner extension, shell guard extension,
  or build configuration base name or extension, such as `".go"`, `".cs"` or `"go.mod"`.
- It matches whole literals only, and it scans no row name.
- Its exempt set, each entry listed by path in the test, is each file that holds a registry entry or implements a kind,
  the packages that implement a scope kind, `internal/testkit/`,
  lym's own Go tooling that runs only on lym's own repository,
  and `internal/hubview/server.go`, whose `.js` keys the content type of a static file and chooses nothing by language;
  `internal/langtable` spells its facts only in its YAML file, so it needs no entry.
- A site outside the set reads the rows instead, or moves behind a kind a row names.

## Glyph alphabets

Rule: A branch on one of quarry's named glyph alphabets other than Go
sits only in the alphabet registry or a plan kind's code.

- A tier0 scan in `internal/planglyph` fails on a reference to one of quarry's alphabet constants other than Go's,
  in a non-test Go file under a root of `scankit.SourceRoots()`.
- Its exempt set, each entry listed by path in the test, is `internal/planglyph/alphabet.go`
  and the files that implement a plan kind.
- The scan fails when an alphabet a row names, other than Go, is missing from its list of scanned constants.
- A site outside the set reads the rows, as the `glyph-malformed` hint does, or asks the plan's kind,
  as a parse of a quarry-minted id does.
- Bound: the Go alphabet constant stays unscanned,
  since quarry spells every path in the Go unit alphabet whatever the language;
  review, not the scan, catches a Go-only branch keyed on it.

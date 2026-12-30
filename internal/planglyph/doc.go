// Package planglyph is the sole owner of every quarry.Repo call.
// It is also the sole owner of the package-level quarry.Name.
// It runs the resolve-backed validation pass layered on top of internal/planparser's pure checks.
//
// planglyph derives no path of its own and never imports internal/lymcwd.
// The worktreeRoot its validation entry points take must be an absolute path.
// The git it runs takes lym's own hooks and config overrides.
//
// The format gate and the approval gate append the resolve-backed findings and the plan-gate-only checks.
// ValidateDispatch appends the resolve-backed findings only.
// A check whose verdict depends on state the run itself changes runs at the plan gates only.
// The gate for a plan some of whose cards have already run is the index's ValidateFormat, told those cards as done.
//
// A caller's answer is a three-way split.
// Pure findings come from planparser and are stamped SeverityBlocking.
// Resolve findings come from this package's passes, with either severity.
// The third part is an infrastructure error, ErrQuarryUnavailable.
// It is returned alongside whatever pure findings were already collected.
// Degrading to format-only validation would let a plan look validated when it was not.
//
// Where its handling of a plan differs by glyph alphabet, no alphabet stands in for another.
// A plan may hold several languages, so that code is picked by each ref's own alphabet, never by the plan's.
// A Create handle several of the plan's languages can read takes the first one that names its head.
// A plan whose language has no glyph alphabet runs none of the resolve-backed passes.
// Its cards name files by path alone.
//
// CheckMove answers for no plan: it tells whether a declaration's lines can move on their own in its language.
// So does InOneComment, which tells whether lines of a file are one comment in the file's language.
//
// The finding types and ErrQuarryUnavailable are declared in internal/planindex, which links no tree-sitter;
// this package aliases them, so errors.Is matches under either name.
// NewSlottedIndex returns the real planindex.Index.
// A package that calls the code index must not import planglyph; it takes the index from the CLI layer.
//
// The list below is the canonical list of every resolve-backed Finding.Check ID this package can raise.
// It parallels the plan gate's check catalogue in contracts/specs/loom-plan-checks-spec.md.
//
//   - glyph-not-found, glyph-ambiguous, glyph-rejected: the resolve status policy, blocking,
//     over every glyph target that neither a Create group owns nor a Rename pair names as its New side.
//     A glyph or file the plan's ahead scope creates is not resolved either.
//     glyph-rejected also covers an answer no policy understands.
//     A target spelling the member an earlier card's Create handle names resolves for every card from that one on.
//     A glyph-not-found member of a unit that exists lists the members declared beside it.
//     For a member of a C# type, those are the members of the types of that name at every arity.
//     A C# or Rust member of the same name that the type declares for an interface or a trait is listed too.
//     A member declared once per constraint set or branch is one member, so a partitioned ambiguous answer resolves.
//     In Go its declarations sit in files no single build environment selects together.
//     In Python they stand in clauses of one if or try that exclude each other, and in C# in branches of one #if.
//     In Rust each carries a cfg attribute of its own.
//     Any other ambiguous member is cited by its file's path, which the detail says.
//     A self glyph that two alphabets both match is ambiguous, and its detail names the way forward.
//   - glyph-unverified (informational): a glyph target not found,
//     while a file that may declare it could not be read whole and holds the names of the member and its owners.
//     The files are those quarry names in its answer.
//     A namespace or module is no path, so a file whose namespace or module quarry could not tell counts too,
//     also when the unit was not found.
//     For a C# namespace, that is a file that yields no symbol at all,
//     or one with a namespace declaration naming the namespace's last dotted segment.
//     For a Python module, it is a file that yields no symbol and whose path spells the module.
//   - glyph-respelled (blocking): a glyph target spelled as an earlier quarry release spelled a declared C# member.
//     A plan written under that release still holds it.
//     Its Delete is never taken for one already done, unless the member is an operator.
//   - create-already-exists (blocking), create-new-unit (informational): the Create inversion over Create targets.
//     A found, multipart or ambiguous Create target means a declaration already occupies the name.
//     A namespace or module names no project, so there the detail gives the way forward for a symbol of another project.
//   - create-unverified: a Create target not found, while a file that may declare it could not be read whole.
//     It blocks when the text of the file holds the names, and is informational when it does not.
//   - create-member-without-glyph (blocking): a TypeScript Create target whose owner gives its members no glyph,
//     such as a type alias or a variable, or whose owner is neither in the tree nor created by a card.
//   - delete-before-reference (blocking for a resolved reference, informational for a name-only method match):
//     a card that deletes a symbol whose reference a later card's Edit or Extends code still holds.
//   - resign-head-mismatch (blocking): an Edit re-sign arrow whose head quarry.Name cannot name,
//     or names as a member other than the arrow's own glyph.
//     It reads plan text alone, so it runs wherever the resolve pass does.
//   - resign-overload-collision (blocking): an accepted C# arrow whose minted id collides with another declaration.
//   - resign-unverified (informational): an accepted C# arrow whose minted id was not found,
//     while a file that may declare it could not be read whole and holds the names.
//   - resign-not-done (blocking): a recorded C# arrow whose minted id resolves in the tree
//     neither found nor as one member declared once per branch.
//     It fails closed and rewrites nothing; when every minted id resolves, RebindResigns rewrites the old glyphs.
//   - plan-language-mismatch (blocking): a go plan whose targets resolve into another row's files and none of its own.
//   - redundant-file-target (blocking): a card lists a file self glyph beside a member glyph that resolves into it.
//   - resign-interface-method (blocking): an Edit re-sign arrow on a member that resolves to an interface method.
//   - caller-uncovered (blocking for a resolved reference, informational for a name-only method match):
//     a deleted or re-signed member that Go code still references with no admissible card's target covering that code.
//     It reports none when plan.Part is set, because the verdict rests on cards outside the part.
//     A failed or timed-out types load degrades the plan gate to the scan, never to an error.
//     So does a gate slot not held within its bound, and a load that returns no type information.
//   - reference-scan-only (informational): the plan gate's types load failed,
//     so the scan alone judged caller-uncovered and delete-before-reference.
//     It is reported whether or not the scan found a reference, and under a part scope too.
//   - delete-target-gone (informational): a Delete target of a pending card that is already absent.
//   - handle-name-failed, handle-canonical-collision (both blocking): CanonicalizeHandles,
//     a declaration that fails to parse, or two draft handles that canonicalize to the same glyph.
//   - rename-old-unresolved (blocking): a Rename pair's Old side that does not resolve found,
//     so no declaration can be derived for its handle-shaped New side.
//     An Old side whose several declarations are one symbol, such as a property's accessors, derives from the first.
//     A member declared once per constraint set or branch is refused as an Old side.
//     An Old side the plan's ahead scope creates through a Create declaration derives from that declaration's head instead.
//   - rename-not-a-rename (blocking): a Rename pair that no change of the name alone can finish.
//     Its new side stands for the old symbol itself, or in another unit,
//     or under another owner than the one the old side has once the plan's own renames are made.
//     In C#, one with other type parameters, its owner's included, or another parameter list is such a pair too.
//   - bind-count-mismatch (blocking): BindHandles, a card that owns more handles
//     than the delta read when its batch is recorded matched.
//   - plan-references-deleted-symbol (blocking), rename-candidate (informational): DetectDrift,
//     the exact-tier and evidence-tier halves of drift detection.
//   - later-target-removed (blocking): RemovedTargets, a symbol a batch's delta deleted that a pending card targets.
//   - scope-outside-plan (informational): ScopeGuard, a symbol a completed batch's delta touched outside its targets.
//     In C#, Python and TypeScript, a type whose own change a targeted member explains is left out.
//   - create-not-done, delete-not-done, rename-not-done (all blocking): DoneChecks,
//     a Create, Delete or Rename target judged after the batch that was supposed to build, remove or rename it.
//     A Delete target or Rename old side that is not found is not done either in two cases:
//     it is the former spelling of a declared member that is no operator,
//     or a file quarry could not read whole may declare it and holds its name.
//     A file that is not plain UTF-8 counts without holding the name when the name or an owner's is not ASCII.
//     signature-mismatch (blocking) replaces the not_found finding when the unit declares the name with other signatures.
//     A Create target under the root's git-ignored `.scratch/` is a transient draft and gets no done-check.
package planglyph

---
verdict: APPROVED
findings:
  - id: F1
    severity: MEDIUM
    class: design
    origin: lens:code-correctness
    location: internal/planglyph/renameowner.go#renamedOwner
    summary: "An owner pair on another card is accepted whatever the card order or batch, so a type-and-member plan split over two cards still passes the gate and can end in rename-not-done"
    fix: "Two parts. (1) In internal/planglyph/renameowner.go give symbolRename the position of its card, and in renamedOwner accept a new owner name from a pending pair of another card only when that card stands before the member's card in the plan; a pair of a card in `others` (already built) stays accepted. A member that writes the new name while only a later card renames the owner gets rename-not-a-rename, whose way forward is to put both pairs on one card or the owner's pair on an earlier one. (2) In internal/batcher/boundary.go#conflictsWithEarlier also return true when the old side of a Rename pair on one card names an owner (a proper prefix of the owner chain, in the same unit) of the old side of a Rename pair on the other card, in either direction, so the two cards never share a batch; pass the earlier card's CardCovers in, compare parsed glyphs through planparser, and add the rule to internal/batcher/doc.go. Extend the existing table tests with one row each: the later-card case beside the cross-card rows of TestGlyphChain_CSharp, and the batch boundary in the batcher's boundary table. Unverified: that every grouping batchifier reaches conflictsWithEarlier with the cards' pairs; read internal/batcher/dag.go before editing."
  - id: F2
    severity: MEDIUM
    class: design
    origin: lens:code-correctness
    location: internal/planglyph/renameowner.go#newOwnerName
    summary: "The bare-name match of a foreign owner takes a type of another unit for the member's own, so a sound Rust card is refused and told to write a handle no edit can finish"
    fix: "In newOwnerName's foreign branch, match a pair from another unit only when the member's own unit declares no type of that name. The branch must read that fact from the tree: in resolvePass (internal/planglyph/planglyph.go) resolve, in a call of its own, the glyph `<member unit>#<owner component>` for each foreign owner component of each Rename old side, and hand the answers to CanonicalizeHandles for this test alone, so they never join `results` and its status findings. A pair whose old side is in the member's own unit still matches, and a component the member's unit does not declare still matches by bare name. Update the CanonicalizeHandles comment, which says no further Resolve call is made. Add a row to the Rust table in glyphchain_rust_test.go: a card renames src/a.rs#Config and src/b.rs#Config.load, b.rs declares its own Config, and the handle plan:src/b.rs#Config.fetch is accepted unchanged."
  - id: F3
    severity: MEDIUM
    class: design
    origin: lens:code-correctness
    location: internal/planglyph/handle.go#renameCSharpHead
    summary: "A member whose parameter list or interface type argument names the type the card renames still cannot be finished: the right spelling is refused and the old one passes the gate"
    fix: "Carry the card's own type renames into the names a member's glyph spells. In renameCSharpHead, also accept a written parameter list that equals the old one with each whole identifier that a pair of the same card renames replaced by its new name. In declSource.expected set Params as well as Owner: to the written list when the handle writes one, and to the replaced list when it writes none. In newOwnerName's foreign branch, accept type arguments replaced the same way, so IStore<Order> may become IStore<Purchase>. Keep accepting the old spelling, since a parameter may name another namespace's type of the same name. renameCSharpHead has no access to the renames today, so pass them in from renameDeclSource. Add rows to TestGlyphChain_CSharp for Order.Merge(Order) written as plan:Shop#Purchase.Join(Purchase) and as plan:Shop#Purchase.Join. Update the parameter-list sentence of contracts/specs/loom-plan-csharp-spec.md and the rename-not-a-rename entry of contracts/specs/loom-plan-checks-spec.md."
  - id: F4
    severity: MEDIUM
    class: decision
    origin: lens:code-affected-set
    location: internal/planglyph/handle_test.go#TestCanonicalizeHandles_Rewrites
    summary: "The row that asserted a misspelled unit is corrected is removed, and no commit of the range carries a Loosened-Check trailer for it"
    fix: "Leave the removal in place and defer this finding to the run's parent. The board entry asks for the reversed behaviour (refuse any other changed owner or unit), and TestGlyphChain_CSharp's row for a go Rename that changes the unit and the name asserts the refusal. The parent rules on accepting the removal without a trailer."
  - id: F5
    severity: MEDIUM
    class: design
    origin: lens:code-correctness
    location: internal/planglyph/scope.go#ScopeGuard
    summary: "Leaving out a partial type hides an edited file: a part changed in another file, with no changed member there, is reported neither as a symbol nor as a file"
    fix: "Collect the ids ScopeGuard leaves out through `explained`, and have filesWithSymbols skip the symbols with those ids. The file-level loop over delta.Files then reports a changed file whose only changed symbol is a left-out type, unless targetsCover holds for it, while a file that also holds a changed member stays silent there. Add a row to the scope table in scope_test.go: a partial class with parts in a.cs and b.cs, Changed body, the targeted member modified in a.cs alone, both paths in Files, and b.cs reported. The runner there reads only DeltaAnswer, whose Files field the row sets."
  - id: F6
    severity: LOW
    class: consistency
    origin: handler
    location: internal/planglyph/alphabet.go#alphabetCode
    summary: "The typesHoldMembers comment says it stays unset where a type holds easily changed parts with no glyph, yet it is set for Python, whose class-level assignments have none"
    fix: "Rewrite the comment on the typesHoldMembers field so it holds for the rows that set it: a type's own text holds its members, and a change to a part with no glyph, such as a Python class-level assignment, goes unreported beside a changed member. State the same bound in one sentence of ScopeGuard's doc comment in internal/planglyph/scope.go. Leave the Python row set, since the board entry names Python as having the fault."
  - id: F7
    severity: LOW
    class: design
    origin: lens:code-correctness
    location: internal/planglyph/handle.go#carriedHandleSubs
    summary: "A pending handle whose inner owner its own plan renames does not follow an outer owner renamed outside the plan, and the new owner check then blocks the later card"
    fix: "In carriedHandleSubs, when g.Owner, old.from.Owner and old.to.Owner have equal lengths, replace each component of g.Owner that equals the component of old.from.Owner at that index by the one of old.to.Owner; keep the whole-chain replacement for unequal lengths. Build a new slice, since old.to.Owner is shared. Extend the drift row in TestDetectDrift_HandBuiltDelta, or add a row beside it, in a language with nested types: pending `A.L.M` -> `plan:A.E.N`, reported rename of A.L.M to Z.L.M, and the handle afterwards `plan:Z.E.N`."
  - id: F8
    severity: NIT
    class: consistency
    origin: lens:code-correctness
    location: internal/planglyph/renameowner.go#renamedOwner
    summary: "The refusal says to add a pair that renames the owner also when the card already holds that pair, or when the old side has no owner"
    fix: "Append the clause \", add a pair that renames the owner\" only when some written owner component differs from the old side's component at the same index and no pair gives it that name; track that in the loop over sym.Glyph.Owner beside `accepted`. The row for a Rename to an owner no pair renames still expects the clause."
---

The diff makes the four changes the board entry asks for, and no change lies outside it.
I found nothing that blocks.
The remaining gaps are combinations the new rename check does not see, and one place where the scope report now stays silent about an edited file.

**Tests.** `lym gate test` passed: tier0 with 22154 passed and 0 failed, and the guard tests of tier0 and tier1.
That run includes the new row of `TestDetectDrift_HandBuiltDelta`, which the change description says was not run.
`TestGlyphChain_OverOneRealRepository` sits in a higher tier and was not run here.
Every finding below rests on reading the code, not on a failing test.

**Focus entries**

- **Owner check in `renamedOwner`.**
  It is right for a same-card pair, nested types with one or both owners renamed, an explicit interface and a generic owner.
  It fails for an owner pair on another card (F1), a foreign owner's bare name (F2) and type arguments (F3).
  When two pairs rename one owner differently, either name is accepted; I filed nothing on that.
- **`CanonicalizeHandles` and `others`.**
  Its one caller, `resolvePass`, passes the done cards, and the done-check reads the handles already written to the plan.
  The issue's one-card plan finishes.
  Two cards in separate batches finish when the type's card comes first and the batch reports the member as renamed; the other splits are F1.
- **`carriedHandleSubs` for every alphabet.**
  It is right for Go, Python, TypeScript and Rust when the handle wrote the old unit and owner.
  The Go row covers the owner and no test covers the unit. F7 is the one wrong case.
- **Enum moves.**
  I found no layout that lets two members run together.
  A comma on the next line, or an attribute or `#else` branch just before the destination, is refused, which is safe.
- **Rust claim.**
  True: quarry mints no enum variant and no struct field.
- **Scope report.**
  See F5 and F6. A doc or signature change of a type with the same number of parts is still reported.
- **`implementsMissing`.**
  Qualified and generic interfaces are listed, and nested types' members are left out, for C# also when the nested type stands in another file.
- **Specs, stencil, comments and commit messages.**
  They match the code, save the comment in F6. The rename rule is stated for every language and holds for every one.

### [MEDIUM] Type and member renames split over two cards can still not be finished

**Location:** `internal/planglyph/renameowner.go`, `renamedOwner`

**Issue:** `renamedOwner` accepts a new owner name from any pair of the plan, and demands the new name only when the pair is on the same card.
Two shapes then pass the gate and fail the done-check:

- Card 1 renames `OrderService`, and card 2 writes `plan:Shop#OrderService.PlacePurchase(int)`.
  The batcher may put both in one batch: `RefCovers` compares a member cover by equality, so neither card covers the other.
  `DoneChecks` then looks for `OrderService.PlacePurchase(int)` in a tree where the type has its new name.
- Card 1 writes `plan:Shop#PurchaseService.PlacePurchase(int)`, and card 2 renames the type.
  When card 1 is recorded first, its new side cannot exist yet.

Both end in the `rename-not-done` the board entry describes.
The default identity batchifier runs one card per batch, so the first shape needs a grouping profile.

### [MEDIUM] A foreign owner is matched by bare name even when the member's unit declares its own

**Location:** `internal/planglyph/renameowner.go`, `newOwnerName`

**Issue:** For Rust every owner component counts as foreign and matches any renamed symbol of that bare name.
A card that renames `src/a.rs#Config` to `Settings` and `src/b.rs#Config.load` to `Config.fetch` is refused when `b.rs` has its own `Config`.
The finding says to write `src/b.rs#Settings.fetch`, which passes the gate and can never be done.
The change description names the wrong acceptance, not this refusal.

### [MEDIUM] A member that names the renamed type in its own glyph cannot be finished

**Location:** `internal/planglyph/handle.go`, `renameCSharpHead`

**Issue:** Beside `Order` -> `Purchase`, the member `Order.Merge(Order)` becomes `Purchase.Join(Purchase)` in the code.
The gate refuses that handle as another parameter list.
It accepts `Purchase.Join(Order)`, or the handle with no list, which the correct edit never declares.
An explicit interface's type argument, as in `IStore<Order>`, has the same fault.
The change description lists the parameter case as not covered, but the plan still passes the gate and cannot be finished, which is the fault the entry is about.

### [MEDIUM] A removed assertion carries no trailer

**Location:** `internal/planglyph/handle_test.go`, `TestCanonicalizeHandles_Rewrites`

**Issue:** The row "rename draft spelling wrong still rewrites" is gone, and no commit names it in a `Loosened-Check:` trailer.
The entry asks for the behaviour that makes the row wrong, and another row asserts the refusal, so no coverage is lost.
Only the parent can accept the missing trailer.

### [MEDIUM] An edited file of a partial class can go unreported

**Location:** `internal/planglyph/scope.go`, `ScopeGuard`

**Issue:** The delta holds one entry for a partial type, whatever file its parts stand in.
When the targeted member changes in `Order.cs` and a comment or another part with no glyph changes in `Order.Other.cs`, that entry is left out.
`filesWithSymbols` still counts `Order.Other.cs` as holding a symbol, so the file-level report passes it too.
The entry leaves a type out only when nothing else of it changed, and a file outside the targets is the deviation the report exists to show.

### [LOW] The comment on `typesHoldMembers` contradicts the Python row

**Location:** `internal/planglyph/alphabet.go`, `alphabetCode`

**Issue:** The comment says the field stays unset where a type holds easily changed parts with no glyph, such as struct fields.
Python sets it, and quarry gives class-level assignments no glyph, so a dataclass field changed beside a targeted method goes unreported.
A reader who adds a language would decide wrongly from this comment.

### [LOW] A handle under a renamed inner owner does not follow a renamed outer one

**Location:** `internal/planglyph/handle.go`, `carriedHandleSubs`

**Issue:** The owner is carried only when the whole chain equals the old one.
With pending pairs `A.L` -> `A.E` and `A.L.M` -> `A.E.N`, a batch that renames `A` to `Z` outside the plan leaves the second handle at `A.E.N` beside the old side `Z.L.M`.
The owner check then blocks that card, where canonicalization used to correct the outer name.

### [NIT] The refusal advises a pair the card already has

**Location:** `internal/planglyph/renameowner.go`, `renamedOwner`

**Issue:** Every refused owner gets the advice to add a pair that renames the owner.
A member left under the old name of a type its own card renames gets it too, although that pair is there.

## Rejected

- **A changed head goes unreported when a partial type's number of parts changed, or when it reads as created or deleted** (lenses code-scope and code-correctness).
  The entry asks for a new file of a partial class to be left out.
  The delta gives the old parts' locations without their heads, so it cannot tell the two cases apart, and `ScopeGuard`'s comment states the bound.
- **An enum member may be moved into an empty or new file** (handler).
  No other member stands there to run into, and an existing row for TypeScript asserts that move.

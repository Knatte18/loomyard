---
verdict: APPROVED
findings:
  - id: F1
    severity: MEDIUM
    class: design
    location: internal/planglyph/renameowner.go:80
    summary: "A foreign owner (every Rust owner, and a C# explicit interface) matches a Rename pair by bare name in any unit, so an unrelated same-named type refuses a sound pair and accepts an impossible one."
    fix: "In `symbolRenames` and `newOwnerName` (internal/planglyph/renameowner.go), let a pair from another unit name a foreign owner component only when the member's own unit declares no type of that name, and let only a pair whose old side is a type name an owner at all. Where the unit declares such a type, require `r.from.Unit == member.Unit`. `CanonicalizeHandles` holds `worktreeRoot` and the resolve answers; that a listing of the unit's types can be read there without a second pass is unverified. Add rows to `TestGlyphChain_Rust` for two files each declaring `Cart`, where one card renames one `Cart` and a method of the other."
    origin: lens:code-correctness
  - id: F2
    severity: MEDIUM
    class: design
    location: internal/planglyph/renameowner.go:320
    summary: "A type rename on a later card licenses the new owner name on an earlier card, whose done-check then cannot pass when the two land in separate batches."
    fix: "In `renamedOwner`, count a pair toward `renamed` only when it is on the card itself or on a card that runs before it. Give `symbolRename` the card's `Number` for this; the cards passed as `others` are already built and count as earlier. That card numbers give the run order is unverified, so read how batches order cards before relying on it. Add a row to `TestGlyphChain_CSharp` where card 1 writes the new owner name and card 2 renames the type, and expect `rename-not-a-rename`."
    origin: lens:code-correctness
  - id: F3
    severity: MEDIUM
    class: design
    location: internal/planglyph/handle.go:41
    summary: "A C# type and a member whose parameter list or explicit-interface type argument names that type, renamed together, still pass the gate and can never be finished."
    fix: "`declSource.expected` swaps only `Owner`, so `Shop#Node.Add(Node)` with `Shop#Node` renamed to `Tree` canonicalizes to `Shop#Tree.Insert(Node)`, and writing `(Tree)` is refused in `renameCSharpHead` (handle.go:315). Replace the renamed type names in the canonical parameter types and owner type arguments with the card's own renames, and accept a written parameter list equal to that result. If that rewrite of type text is too much for this task, refuse such a pair at the gate and name a member rename on a later card as the way forward, after checking that the carried handle then finishes it (unverified). Add the case as a row of `TestGlyphChain_CSharp`."
    origin: lens:code-correctness
  - id: F4
    severity: MEDIUM
    class: decision
    location: internal/planglyph/scope.go:110
    summary: "ScopeGuard drops an enclosing type without knowing that nothing else of it changed, so a Python class attribute edit, or a changed head on a partial type that gained or lost a part, is reported nowhere."
    fix: "The delta cannot show either change: Python class attributes have no glyph, `Before` holds locations only, and quarry flags every dimension when the part count differs. Choose one. (a) Accept the gap and state it in the comment on `typesHoldMembers` (internal/planglyph/alphabet.go), which now says the flag stays unset for types holding unglyphed parts that are easily changed alone, and in the `ScopeGuard` doc. (b) Build a source comparison that hands `ScopeGuard` each type's text with its member spans removed, before and after, and leave a type out only when that text is equal; no such input exists today."
    origin: lens:code-correctness
  - id: F5
    severity: LOW
    class: scope
    location: internal/planglyph/alphabet.go:153
    summary: "A Rust trait or inline module around a targeted member is still reported, because the Rust row never sets typesHoldMembers."
    fix: "Make the registry's answer depend on the type: leave out an enclosing Rust type only when the declaration head in its `After` symbol is a `trait` or a `mod`, never a struct, whose fields have no glyph. Keep the choice in `alphabetCodes` and apply it in `ScopeGuard` (scope.go). Add a trait row to `TestScopeGuard_SymbolCoverage`. A `use` line inside an inline module has no glyph, so a change to it would then go unreported, as in F4."
    origin: lens:code-scope
  - id: F6
    severity: LOW
    class: design
    location: internal/planglyph/renameowner.go:341
    summary: "The refusal of a member left under the old owner also says to add a pair that renames the owner, although the card already holds that pair."
    fix: "In `renamedOwner`, append `, add a pair that renames the owner` only when `!accepted` and the card renames no owner of the member, that is `slices.Equal(wanted, sym.Glyph.Owner)`."
    origin: lens:code-correctness
  - id: F7
    severity: LOW
    class: consistency
    location: internal/planparser/validate.go:630
    summary: "The checkHandleMalformed doc still says only a Create declaration's handle has its unit half read, which the diff makes false for a Rename new side."
    fix: "Replace the sentence `The file-unit rule applies only to a Create declaration's handle, the one whose unit half is read.` with `The file-unit rule does not apply to a handle claimed only as a Rename pair's new side, which must keep its old side's unit.`"
    origin: lens:code-affected-set
---

`lym gate test` passed on the diff's scope: tier0, with no failure, and the guard tests.
It says nothing about the other tiers.

The four faults of the decision record are each built.
Quarry mints no glyph for a Rust enum variant, so the enum move needs no Rust check.
I found no PATTERN violation.

### [MEDIUM] A same-named type elsewhere steers a foreign owner

**Location:** `internal/planglyph/renameowner.go:80`
**Issue:** `newOwnerName` compares a foreign component by bare name and never by unit, and `rustForeignOwners` makes every Rust component foreign.
A card renaming `b.rs#Cart` and the method `a.rs#Cart.add` is told to write `a.rs#Basket.put`, which can never exist.
From another card, that same impossible spelling is accepted.

### [MEDIUM] A later card's type rename licenses an earlier card

**Location:** `internal/planglyph/renameowner.go:320`
**Issue:** `renamed` is true for a pair on any card.
An earlier card may write `Shop#PurchaseService.PlacePurchase` while the type is still `OrderService` when its done-check runs.

### [MEDIUM] Parameter types naming the renamed type keep the old name

**Location:** `internal/planglyph/handle.go:41`
**Issue:** The canonical handle takes the new owner and keeps the old parameter list.
This is the decision record's first fault for a member such as `Node.Add(Node)`.

### [MEDIUM] Enclosing types are dropped without proof

**Location:** `internal/planglyph/scope.go:110`
**Issue:** The decision record leaves a type out only when nothing else of it changed.
`keepsHead` sees a body-only change, which a Python class attribute edit also is.
Its partial branch, and the skip of a created or deleted partial type, check no head at all.

### [LOW] Rust traits and inline modules are still reported

**Location:** `internal/planglyph/alphabet.go:153`
**Issue:** Both are type symbols whose bodies hold glyphed members.

### [LOW] Redundant advice in the refusal

**Location:** `internal/planglyph/renameowner.go:341`
**Issue:** `accepted` is false when the card's own owner rename is ignored, and the detail then asks for a pair that exists.

### [LOW] Stale unit-half doc

**Location:** `internal/planparser/validate.go:630`
**Issue:** `renamedOwner` now reads and compares the unit of a Rename pair's new handle.

## Rejected

- Appending an enum member after a file's closing brace is now refused (handler): the decision record asks for that rule.
- `TestCanonicalizeHandles_RenameOldAheadCreated` lost its `rewrote` assertion (handler): the draft handles are now already canonical, and `TestCanonicalizeHandles_ReportsWhetherItRewrote` holds the signal.
- The two lens findings on partial types (code-scope, code-correctness) are merged into F4.

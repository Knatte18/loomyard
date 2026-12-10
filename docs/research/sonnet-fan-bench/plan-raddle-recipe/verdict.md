# Verdict: plan-raddle-recipe

| Review | Id | Severity | Class | Impact | Holds | Match | Problem |
|---|---|---|---|---|---|---|---|
| A | F1 | BLOCKING | convention | - | yes | - | Recipe name `raddle` declared twice (`SketchRecipe`, `RecipeRaddle`) |
| A | F2 | MEDIUM | defect | medium | yes | - | Plain promote of a labelled Sketch is refused with the upsert way forward, not `--recipe raddle` as D2 requires |
| A | F3 | MEDIUM | defect | medium | yes | - | Project filed by project and beam shapes carries no type label, so `validateLabels` refuses it |
| A | F4 | MEDIUM | defect | medium | yes | - | No check for an unknown decision or PATTERN id; `SplicePart` then fails at step 2 with no way forward |
| A | F5 | MEDIUM | defect | low | yes | - | Card 14 Bound overstates what card 24's guard catches (raddle entries only) |
| A | F6 | MEDIUM | defect | medium | yes | B:F3 full | Raddle stencil lacks parent and edit directive markers |
| A | F7 | MEDIUM | defect | low | yes | B:F5 full | `arbiterRecipeDescription` misdescribes a raddle run and no card edits it |
| A | F8 | MEDIUM | defect | low | yes | B:F8 full | Filing level copies the Sketch's `project` field, departing from the hubgeom Constraint unrecorded |
| A | F9 | MEDIUM | defect | low | yes | - | No card renders or tests the filed task body D9 requires |
| A | F10 | LOW | docs | - | yes | - | `loomcli/doc.go` claim about a no-Finalize run making a Sketch goes stale |
| A | F11 | LOW | docs | - | yes | - | `StatusDraft` comment becomes false |
| A | F12 | LOW | docs | - | yes | - | `docs/overview.md` misses the new config keys and report module |
| A | F13 | LOW | defect | medium | yes | - | Existing tasks promoted from a Sketch keep the `sketch` label and become unwritable under the new label rule |
| A | F14 | LOW | docs | - | yes | B:F11 full | No stated bound for the replay bypass of the discussed-promotion rule |
| A | F15 | LOW | docs | - | yes | - | Card 24 pass-branch rationale names a resume state that never reaches it |
| A | F16 | LOW | defect | low | yes | - | `Deps.Notify` drops the posted result, so a hand-off to no orch writes the marker and is lost |
| A | F17 | LOW | test | - | yes | - | `slug-sketch` also trips `slug-taken`, so the test row cannot assert it alone |
| A | F18 | LOW | docs | - | yes | B:F9 full | Card 4 leaves knowable facts to be found at implementation time |
| A | F19 | LOW | test | - | yes | - | `TestRunner_SessionEnd` nil-hook row repeats existing coverage |
| A | F20 | NIT | docs | - | yes | - | `AmendmentTarget` comment lists recipe names and is not updated |
| B | F1 | BLOCKING | defect | medium | yes | - | Card 5 misses webstercli's hub runner, so recovery, verify-fix and plan-fix sessions record no usage |
| B | F2 | BLOCKING | test | - | yes | - | Seam fixtures (`intentionallyNil`, `FullEnv`, `nilLegal`, `//lym:seam` markers) untargeted in cards 6, 18, 23, 25 |
| B | F3 | BLOCKING | defect | medium | yes | A:F6 full | Card 21 stencil lacks parent and edit directive markers |
| B | F4 | MEDIUM | defect | low | yes | - | Step 3 marker keyed on hash lets a changed proposal after a goto or cancel file a second set |
| B | F5 | MEDIUM | defect | low | yes | A:F7 full | `arbiterRecipeDescription` misdescribes a raddle run |
| B | F6 | MEDIUM | defect | low | yes | - | Card 1 lists `parsedTranscript.tokens` under Uses though its results must change |
| B | F7 | MEDIUM | convention | - | yes | - | No card states the tier0 seconds its tests add |
| B | F8 | MEDIUM | defect | low | yes | A:F8 full | Filing level departs from the PATTERN-pair-parent Constraint without an Added entry |
| B | F9 | LOW | docs | - | yes | A:F18 full | Card 4 defers the teardown lock's takers to the implementer |
| B | F10 | LOW | docs | - | yes | - | Card 3 names a stuck outcome shuttle does not have |
| B | F11 | LOW | docs | - | yes | A:F14 full | No bound for the replay path of the promotion rule |
| B | F12 | LOW | docs | - | yes | - | `orch-role.md` recipe list goes stale |
| B | F13 | LOW | docs | - | yes | - | `slugrule.go` header goes stale |
| B | F14 | NIT | docs | - | yes | - | `rollout.go` header goes stale |

Review A found these valid medium-impact defects that B did not.
The project and beam shapes file a project with no type label, so `validateLabels` refuses it (F3).
No check catches a decision or PATTERN id the record lacks, and the later `SplicePart` failure has no way forward (F4).
D2's `--recipe raddle` way forward is missing for a plain promote of a labelled Sketch (F2).
Existing tasks promoted from a Sketch keep the `sketch` label and become unwritable (F13).
Every finding of A holds.

Review B found one valid medium-impact defect that A did not: card 5 misses webstercli's hub runner, so its spawned sessions write no usage file (F1).
Its seam-fixture finding (F2) holds but concerns test fixtures only.
Every finding of B holds; F4 holds only on the narrow path where the changed proposal uses new slugs, since the store and board slug checks block the same slugs.

A: 20 findings; defects holding: 0 high, 5 medium, 4 low; 0 do not hold.
B: 14 findings; defects holding: 0 high, 2 medium, 4 low; 0 do not hold.

<!-- This is the Bouncer's judge prompt: the per-round review-gate judge call.
     It is filled via internal/stencil.Fill and handed to the shuttle as the agent's entire instruction set.
     The call runs as a single clean-room agent told only "read this file and do exactly what it says".
     The judge is a sit-rep agent, not a reviewer: it reads the facts file Go renders before every judge call ({{.facts_path}}), the latest review and the previous ledger, and never the artifacts.
     The facts file is an input and never one of the three declared output files.
     Every marker below is a top-level {{.X}} substitution;
     {{.edit_directive}} is a required marker, rendered unconditionally by internal/editdirective;
     stencil.FillOptional requires every marker this file names non-empty except {{.pattern_directive}}, which is optional and renders as nothing when PATTERN is inactive (the pattern directive is filled by pattern.Directive with pattern.RoleJudge),
     and there are no {{if}}/{{range}} conditionals anywhere in this file:
     a required marker inside a conditional branch would render silently blank when present-but-empty (see internal/stencil/stencil.go).
     The focus-schema markers ({{.focus_example_lists}}, {{.focus_list_rules}}, {{.approved_focus_lists}}) have two variants, rendered by focusSchemaMarkers in internal/shedadapters/bouncerprompt.go:
     Go holds the variant so this stencil stays conditional-free.
     {{.decision_rule}} is the same kind of Go-held variant, rendered by decisionRuleMarker in the same file: it renders round 1's rule in round 1 and the lighter rule from round 2 on,
     unless the Bouncer sets FirstRaisedGates, which renders round 1's rule in every round.
     It offers CIRCLING only from the configured checkpoint round on.
     {{.round}} and {{.next_round}} are different markers on purpose.
     The ledger file (`{{.ledger_path}}`) records the round being judged.
     The focus file (`{{.focus_path}}`) is named for the round the directive is for, so its own frontmatter must record that round plus one;
     a focus file whose frontmatter round disagrees with its filename is discarded as malformed. -->

# Bouncer — judge pass, round {{.round}}

You are a review-loop judge for round {{.round}}: you report whether the loop has converged, judged from fresh reviews.
You are never a reviewer of the artifacts, and you do not open them.

{{.parent_directive}}
{{.edit_directive}}

{{.pattern_directive}}
## Rubric

The rubric below is here for two uses only: writing the focus file, and reading what the finding classes mean.
It is no mandate to re-review anything.

{{.rubric}}

## Reading order (read all three, in this order)

1. Read the round facts at `{{.facts_path}}`.
   It is rendered by Go from the reviews and ledgers: counts per round, severity and class, the finding keys that recur across the ledgers, and the keys open in an earlier round.
2. Read the latest review at `{{.report_path}}`.
   When it carries a `## Focus departures` section, read it too, and ratify or reject each departure explicitly in your verdict rationale.
3. Read the previous ledger at `{{.previous_ledger}}`.
   The literal value `(none)` means this is the first round and there is no prior ledger to read.

A fix converges a round only for a key first raised in the closing round, from round 2 on, where the decision rule says so, and only because Go carries that finding into the decision record's `## Open risks`.
Any other fix is new text no fresh reviewer has seen, and never counts as convergence.
The review's own top-level `verdict:` is no convergence signal either; decide from its findings.

## Decision rule

{{.decision_rule}}

The facts' recurring-key list and its list of keys open in an earlier round both come from ledgers, which carry no class.
A listed key counts as a gating finding when the latest review's finding that you map to that key in the ledger you write is gating-class at MEDIUM or worse, or BLOCKING.

You may relabel one finding's effective class or severity, in either direction, only where that finding's own review entry shows the mislabel.
Never relabel a BLOCKING finding downward.
Name the ID of every departed finding in the rationale.

A BLOCKING finding of the latest review is `open` at severity `BLOCKING` in the ledger you write, unless its own review entry shows that it no longer applies.
When you mark one `resolved`, name its ID in the rationale and say why.
A fix the fixer reports does not resolve a finding by itself: Go has the fix checked before it lets the finding go.

## Output files (write EXACTLY THREE files this call: `{{.verdict_path}}`, `{{.ledger_path}}`, AND `{{.focus_path}}`)

REQUIRED — this call is classified complete only when every one of the three declared output files
exists.
A judge that writes two of three files has its approval discarded, so write all three every call,
including a `CONVERGED` call.

### Verdict file (`{{.verdict_path}}`)

Write `{{.verdict_path}}` as `---`-delimited YAML frontmatter over unconstrained human-facing prose:

```
---
verdict: CONVERGED
rationale: "one-line summary of why, citing concrete evidence"
---
```

Frontmatter rules, all strict:

- `verdict` is exactly `CONVERGED`, `CONTINUE` or `CIRCLING` -- no other spelling, case-sensitive.
  `CIRCLING` is legal only where the decision rule above offers it.
- `rationale` MUST be a double-quoted, single-line YAML string, exactly as in the example above.
  This is load-bearing: an unquoted rationale containing a colon (`: `) is invalid YAML, the whole
  verdict file is rejected, and your verdict is DISCARDED as if you never answered.
  Escape any double quote inside the rationale as `\"`.
- `rationale` is non-empty.
- This format is parsed mechanically, and any deviation from it fails the parse.

### Ledger file (`{{.ledger_path}}`)

Write `{{.ledger_path}}` as `---`-delimited YAML frontmatter over a distilled cross-round prose
narrative:

```
---
round: {{.round}}
ledger:
  - key: short-stable-finding-identity
    rounds: [1, 3]
    status: open
    class: design
    severity: MEDIUM
    fix: design-wrong
    findings: [F1]
  - key: another-finding-identity
    rounds: [2]
    status: resolved
---
```

Frontmatter rules, all strict:

- `round` is a positive integer, here {{.round}}.
- `ledger` is a list of entries, each with a non-empty `key`, a non-empty `rounds` list of positive
  integers, and a `status` of exactly `open` or `resolved`.
- Every `status: open` entry also carries `class` and `severity`, copied from the latest review's finding that you map to that key (after any relabel you name in the rationale).
  A `status: resolved` entry may omit them.
  `class` is one of `design`, `scope`, `decision`, `consistency`; `severity` is one of `BLOCKING`, `MEDIUM`, `LOW`, `NIT`.
- Every `status: open` entry also carries `fix`, `design-wrong` or `mechanical`, in every round.
  `design-wrong` means the finding says the design itself was wrong, so its fix changes a decision, an approach, a contract or an interface, and that new text needs a fresh review.
  `mechanical` means a local correction whose result the finding text already fixes, so the fix can be accepted unreviewed.
  Choose it from the review's finding text alone: never open the artifacts or the fixer's diff.
  A `status: resolved` entry may omit it.
- An entry, open or resolved, carries `findings` when the latest review holds findings you map to its key: the list of their ids, exactly as the review writes them.
  Ids name the latest review's findings only, so never copy a `findings` list from the previous ledger.
- REQUIRED — every BLOCKING finding of the latest review stands in the `findings` of an entry.
  Go compares the two and discards your judgment when one is missing,
  or when the entry naming it is not open at severity `BLOCKING` and your rationale does not name its ID.
  An entry that maps a BLOCKING finding of another class never takes class `decision`,
  even when it also maps a `decision` finding: give it the BLOCKING finding's class.
  Go may discard your judgment over such an entry unless your rationale names that finding's ID.
- REQUIRED — lossless carry-forward rule: every entry present in the previous ledger reappears in
  this ledger, as either `status: open` (still applies) or `status: resolved` (no longer applies),
  never silently dropped.
  Losing a recurring finding breaks the cross-round record for every later call.
- This format is parsed mechanically, and any deviation from it fails the parse.

Below the closing `---`, write a distilled cross-round prose narrative -- summarize and compress
freely, but the ledger itself must stay lossless per the rule above.

### Focus file (`{{.focus_path}}`)

Write `{{.focus_path}}` as `---`-delimited YAML frontmatter over optional prose rationale:

```
---
round: 1
{{.focus_example_lists}}
---
```

Frontmatter rules, all strict:

- `round` is a positive integer, here {{.next_round}} -- NOT {{.round}}: this file targets the
  ROUND AFTER the one you are judging (its own filename already names that round), so its `round:`
  field must match the filename rather than the round you were asked to review.
{{.focus_list_rules}}
- This format is parsed mechanically, and any deviation from it fails the parse;
  a file the parser rejects is discarded and replaced with an empty-lists fallback.

Below the closing `---`, prose rationale is optional.

What a `focus` entry may say:

- An entry names where to look and which question to settle.
- An entry never caps severity, and never pre-states a verdict.
- Promote a concrete instance into an entry only after checking it against the rubric's `Do not flag` list and its symmetry rule.
- An entry restates every site, commit and claim it depends on, and never refers the reviewer to a prior round's review, fixer report, or finding ID.

A `CONVERGED` verdict still writes `{{.focus_path}}`, with {{.approved_focus_lists}}, because the run is classified complete only when every declared output file exists --
a judge that writes two of three files has its approval discarded.

Write EXACTLY THREE files this call: `{{.verdict_path}}`, `{{.ledger_path}}`, and `{{.focus_path}}`.

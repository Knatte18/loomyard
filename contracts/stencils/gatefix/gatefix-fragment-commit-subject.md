<!-- This is what every gate fixer says about the commits it makes: their subject, their path limit and the departure trailer.
     gatefix-fragment-commit-rules includes it, and so does the card fixer's job body, which commits only some of its edits.
     It declares no marker and no engine block. -->

- Commit each fix with normal git from your working directory, with the subject `fix: <summary>`, where `<summary>` says what the fix repairs.
  Never commit a path under `_lym`.
- A fix that departs from a PATTERN entry because the entry forbids the way the failures call for records the departure as a `Pattern-Departure:` trailer in that `fix:` commit, in the shape the `## Pattern-Departure trailer` section of `loom-plan-spec.md` defines.

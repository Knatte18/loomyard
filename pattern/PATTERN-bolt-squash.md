# PATTERN-bolt-squash

- Only `internal/fabricengine/boltsquash.go` rewrites Bolt's board branch.
  The prime dobby runs it once a day,
  only with `fabric.bolt_squash` on and where the hub's root is not read as owned elsewhere.
- The rebuild reuses every tree of the chain it folds,
  and is checked against the chain it read before anything is pushed.
- The push is leased on the tip the squash read,
  so a branch that moved since is refused and nothing is overwritten.
- A Bolt realigns onto a rewritten board branch only where the new chain holds the twin of the tip it last held,
  or, for a board still at that tip, has folded its day.
  Any other divergence keeps the ordinary handling of a diverged Bolt, and the realign drops no commit.

Enforcement:

- `TestPlanBoltSquash`, `TestCheckSquashedChain` and `TestBoltSquashRule` in `internal/fabriccore`
  pin the fold plan, the rebuild check and the verb's rule.
- `TestRealignVerdict` in `internal/fabriccore` pins the realign rule.
- `TestBoltSquash_FoldsOriginAndRealignsBothClones` in `internal/fabricengine` drives the verb over both hub layouts.
- `TestSquashBoardDaily` in `internal/dobbyengine` pins the daily job.
- The destructive guard in `cmd/lym/destructiveguard_test.go` allowlists `boltsquash.go` for its leased push.

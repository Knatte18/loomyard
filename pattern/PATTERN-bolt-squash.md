# PATTERN-bolt-squash

Rewriting Bolt's board branch: only fabric's daily squash,
where the root is not owned elsewhere and the squash switch is on;
trees kept and checked, pushed leased on the tip it read;
a Bolt realigns onto a rewrite only from its last-held tip's twin or a folded day.

## Rule

- Only `internal/fabricengine/boltsquash.go` rewrites the board branch.
  The prime dobby runs it once a day,
  only with `fabric.bolt_squash` on and where the hub's root is not read as owned elsewhere.
- The rebuild reuses every tree of the chain it folds,
  and is checked against the chain it read before anything is pushed.
- The push is leased on the tip the squash read,
  so a branch that moved since is refused and nothing is overwritten.
- A Bolt realigns onto a rewritten board branch only from a tip that is the twin of the tip it last held,
  or from a folded day.
  Any other divergence keeps the ordinary handling of a diverged Bolt, and the realign drops no commit.

## Enforcement

- `TestPlanBoltSquash`, `TestCheckSquashedChain` and `TestBoltSquashRule` in `internal/fabriccore`
  pin the fold plan, the rebuild check and the verb's rule.
- `TestRealignVerdict` in `internal/fabriccore` pins the realign rule.
- `TestBoltSquash_FoldsOriginAndRealignsBothClones` in `internal/fabricengine` drives the verb over both hub layouts.
- `TestSquashBoardDaily` in `internal/dobbyengine` pins the daily job.
- The destructive guard in `cmd/lym/destructiveguard_test.go` allows the leased push in `boltsquash.go` alone.

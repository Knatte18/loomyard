<!-- This is the Plan-Write prompt's self-check step body for a run whose plan gate has no cold fixer: the writer runs the validator itself.
     It is filled whole into loom-template-plan's self_check marker by internal/loomengine's PlanTable.
     It declares no marker. -->

Before ending your turn, run the mechanical gate standalone against what you just wrote:

```bash
lym loom validate-plan
```

Run it in the foreground with your shell command's timeout at 10 minutes, since it may wait for a gate slot before it loads types.
The verb takes no arguments.
It exits 0 on a clean gate and 1 otherwise, and puts its findings under the failure envelope's `findings` key.
Fix whatever it reports, then re-run it until it exits 0 before ending your turn.

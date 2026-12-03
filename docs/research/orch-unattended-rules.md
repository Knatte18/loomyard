# Full autonomy in the orch role: what is written and what waits

```yaml
date: 2026-11-29
commit: 51f7afe85
by: orch-unattended-rules, darn writer on claude-sonnet-5-5
status: acted-on
outcome: >-
  the dobby got the unbuilt posts, chases, reminders and warning, and the role the three rules
  (`eba83180a`, `severe-halt-post-stall-chase`; `1ed1c397b`, `chase-arbiter-unsettled-halt`).
```

Date: 2026-11-29. Read at commit `51f7afe85`.
The `beam.autonomy` level `unattended` was later renamed to `full`, and this report uses the new name.

## Written

- `contracts/orchrole/role-autonomy.md` holds the rules for `beam.autonomy: full`:
  the narrowed severe classes, the hold in place of a cancel or of an accept over an open BLOCKING finding or a red gate,
  and the narrower reading in place of a question to the operator.
- The orch relays every severe halt itself, one whose notice reads `settle: operator` included, keyed by the notice's `halt:` value.
- `contracts/orchrole/orch-role.md` points to those rules where its own would ask the operator or accept a round.
- `internal/heddleengine/glossary.md` names full autonomy, the severe halt and the settlement table.

## Not built

Searches of `internal/` and `contracts/` found none of these:

- a post to the hub's Slack program for a halt classed `settle: operator`, and a mention of the operator on such a post;
- a chase of a stall the orch leaves unsettled, its severe post, and the `beam.halt_chase_min` key;
- reminders of an open severe post;
- a warning when a task resolves `true` or `full` while the orch's slack button is off or no operator is configured.

So a severe halt reaches the operator only through the orch's relay:
a slow or stopped orch leaves it unreported, and no timer bounds how long a halt waits.

## Rules to change when they are built

Once lym posts severe halts and stalls itself, the role needs these:

- the orch relays only the severe halts it classifies itself, and never one whose notice reads `settle: operator`;
- while the orch's slack button is off, it relays such a halt, and each severe stall post, in its pane;
- under `full` it leaves a halt with no settling action open to the stall post.

## Built since

The dobby now posts a `settle: operator` halt to the hub's Slack program, the relay mentions the operator on a severe-halt post,
the dobby chases a `settle: orch` halt, a driver dead past its respawn cap and an agent's open question in creel
after `beam.halt_chase_min`,
posts such a stall as severe under `full`, reminds of an open severe post and warns when Slack cannot reach the operator.
It later chased an arbiter attempt left without a driver and a halt with no settle stamp that nothing works to settle,
and a batten run halted at one of its own rows the same way.
`role-autonomy.md` carries the three rules above.

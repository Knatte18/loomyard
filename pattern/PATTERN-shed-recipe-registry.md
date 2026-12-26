# PATTERN-shed-recipe-registry

Rule: Adding producer, recipe row or block gate:
one `Constructor` or `BlockGates` map in `shedrecipe`;
row values by key, side actions as `Command` rows, off switches per the background.

Every producer is registered in the one `map[string]Constructor` in `internal/shedrecipe`, reached through `Lookup`.
A block row's gate check is a row of the `BlockGates` map, reached through `LookupBlockGate`, never code per recipe.

A recipe row's value is looked up by key, and a row never gets its own `Env` field.

- A plain value is `module.key`, read through `Env.Setting`.
- An executable value is `module.key`, read through `Env.ExecutableSetting`, over the template and board default layer.
- A review segment's resolved value is a `SegmentSettings` field.
- A row's `entry_gate` reads these two sources and no other:
  a `module.key` operand through `Env.Setting`, a `budget.<Segment>` operand as that segment's resolved `MaxBounces`.

A side-action row added to a recipe is a `Command` row over config keys;
its command comes from the template and the board default layer only.

A recipe row that config leaves out is left out by its `entry_gate`,
never by a recipe rewrite or a switch inside the producer.
A row whose off reads more than one config key, such as PR-Review's, decides it in its own call,
never by a recipe rewrite.

## Loom contract

Rule: Adding a loom recipe: it declares `contract: loom`, checked by Shed's recipe loader;
`lym loom` verbs serve loom runs only;
a verb for some loom recipes refuses on others by the recipe's rows, never its name.

Review holds this pattern.

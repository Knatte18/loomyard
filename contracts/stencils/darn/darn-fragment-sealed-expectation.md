<!-- This is the darn writer prompt's passage on the sealed drift expectation.
     darnengine.DarnTable renders it, led by a blank line, only for a run that sealed an expectation before the writer starts.
     It declares no marker and must stay marker-free. -->

## The sealed expectation

The changes the task is expected to make to the captured behavior are sealed in `_lym/drift/expect/expected.yaml` before you start.
Read it to see which captured values may change; you never edit it.
The `drift` gate entry checks after each turn that every changed value of the capture is covered by the expectation, and fails naming each value outside it.
Fix such a value in the code yourself.
When the change is intended, leave it: only the run's parent amends the expectation, at the Stuck that follows.
The gate names each value to you once until a check passes: one that still stands unchanged at the next check goes to the parent, whether or not you tried to fix it.
`lym drift check` runs the same check on demand, so run it after a fix, before you end your turn.

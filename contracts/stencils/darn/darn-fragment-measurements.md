<!-- This is the darn writer's rule for the measurement calls of an entry whose deliverable is gate measurements.
     It is the end of item 3 of the Step 4 list, so each line is indented to continue that item.
     internal/darnengine's makeChangeList joins it after the writer's test items, darn-fragment-make-change or
     darn-fragment-make-change-gated, and before darn-fragment-docs-and-commits.
     It declares no marker. -->

   The measurement calls of an entry whose deliverable is itself gate measurements, such as test times per package,
   fall outside these rules.
   When the change alters the code of the verb it measures, such as `lym gate test` itself,
   plan no after figures in the run: the installed `lym` still runs the old code,
   and a branch build run against the live hub would become the hub's config writer.
   Plan the before figures alone, and say so in your post to your parent.
   Before any measurement call, ask your parent with `lym creel post --parent --expect-reply "<text>"`,
   naming every call you plan and their count, then end your turn to wait.
   A measurement of an older commit never detaches HEAD in your worktree: ask your parent for a checkout of that commit outside it.
   Run only the calls your parent's answer allows, within the limits it sets, one at a time in the foreground.
   Run them in this session: no subagent runs them.
   Follow `lym gate timed-host-rule` on every timed call.
   The tests your commits get under the rules above are none of these calls, and still run.
   With no parent, or when the post is refused and no strand answers,
   run only the calls an `Added after Discussion` entry of the record allows,
   within its limits, one at a time in the foreground.
   With no such entry, on a task a Code-Review round has run on,
   a parent's ruling in the decision record's `## Rulings` section that says the scope is closed
   and files the measurements for a new task settles the point
   (an arbiter's ruling there records how one review segment closed and never does):
   run none of them, do not stop, make what the record asks without them,
   and name the ruling in the change description's design decisions.
   With no such entry or ruling, run none of them and stop.
   Write the change description, your one output file, as a stop report in the final-summary spec's form,
   naming the measurements the entry asks for and their scope, never as gate or tier calls,
   and as the way forward `lym loom decision add` with an entry naming the calls it allows and their limits,
   then `lym loom resume`, after which the resumed writer runs them under that entry;
   on a task a Code-Review round has run on, name instead a ruling recorded with `lym loom decision rule`
   that says the scope is closed and files the measurements for a new task, then `lym loom resume`.
   Then create the stop marker Step 3 names, and end your turn with no further commit.

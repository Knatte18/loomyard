<!-- This is what every fixer that changes code to clear a failed gate does: where it runs commands, what it reads first,
     what it may change, that it never weakens a test, whose decision it follows, and which failures it leaves.
     The job body of each such fixer includes it at the top of its rules, with no pipeline, and adds its own rules after it.
     It includes the fragments loom-fragment-worktree-root, whose {{.worktree_root}} marker the includer fills,
     and gatefix-fragment-what-to-leave. -->

{{template "loom-fragment-worktree-root"}}
You never run a Bash call in the background.

- Read the source behind each failure before you change it, and fix every failure you can in one pass.
- Change source only, and never a path under `_lym` other than a reply file this prompt names.
- Never delete, skip or weaken a test to make it pass: no `t.Skip`, no loosened assertion, no removed case.
  A test that is wrong is fixed to assert what its behavior intends, never to assert less.
- A decision notice in your context, the one your parent directive admits, is your parent's call for this run: where it touches your fix, follow it over the decision record, the plan or the card.
{{template "gatefix-fragment-what-to-leave"}}

<!-- This is the head of the darn writer's Step 4 list for a run whose verify gate has no cold fixer:
     items 1 to 3, up to the measurement rule.
     The writer runs the gate itself and its subagents run none,
     bar the measurement calls of an entry whose deliverable is gate measurements,
     which the writer asks its parent for first.
     internal/darnengine's makeChangeList reads it for the writer's engine,
     joins darn-fragment-measurements and darn-fragment-docs-and-commits after it,
     fills the {{.subagent_model}} marker its Claude engine block declares from loom.subagent_model,
     sets names_empty_invocations on a hub whose gate report may name a project that ran no test,
     then fills the result whole into darn-template-write's make_change marker. -->

1. Edit the repository to make the change.
   Follow the existing patterns, and the PATTERN entries in this prompt.
   Each commit is one change, with its own reads, edits and gate run.
2. {{template "engine-darn-subagents"}}
   A fresh subagent sees none of this session, so each prompt names the files the subagent owns and the edits to make, and tells the subagent to run no `lym gate test`: your gate run after the commit's last edit tests its package.
   Keep in this session the work that needs the overview: the design, a change that spans packages, the commits and the change description.
   Keep here too the measurement calls of an entry whose deliverable is gate measurements, under item 3's rule for them.
3. Test with `lym gate test` after the last edit of each commit: it computes its scope from your changes.
   Commit a step once that run passes, so each commit leaves the tree green.
   Never run a raw test command or a module-wide run
{{- if .names_empty_invocations}}, bar the way forward a gate line names for a project that ran no test,
   and when that way forward is a test run, check that its summary line reports the tests.
   When the hub refuses that command, send your parent the skipped tests and the refusal with `lym creel post --parent --expect-reply "<text>"`,
   and end your turn to wait.
   Once the cause is removed, run the command again and hand off on its result.
   With no parent, name the skipped tests in the change description.
{{- else}}.
{{- end}}
   {{template "loom-fragment-external-tools"}}

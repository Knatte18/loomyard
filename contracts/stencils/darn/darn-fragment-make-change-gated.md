<!-- This is the head of the darn writer's Step 4 list for a run whose verify gate has a cold fixer:
     items 1 to 3, up to the measurement rule.
     The writer and its subagents run no gate, except the writer's single run of the test a task's reported failure names
     and its single measuring run of one test class, and the writer acts only on what the fixer leaves.
     Where `tier3` is billed, none of its tests is the writer's to run unasked: it asks its parent for the operator's leave first.
     The writer asks its parent for the measurement calls of an entry whose deliverable is gate measurements, before it runs any.
     internal/darnengine's makeChangeList reads it for the writer's engine,
     joins darn-fragment-measurements and darn-fragment-docs-and-commits after it,
     fills the {{.subagent_model}} marker its Claude engine block declares from loom.subagent_model,
     fills the {{.measure_call}} marker with the measuring call the hub's gate config can run,
     or blank on a hub that declares no test tier, where item 3 says no run exists,
     fills the {{.tier3_test_call}} marker with the call that runs one `tier3` test,
     or blank on a hub whose `tier3` is billed or not declared,
     sets names_empty_invocations on a hub whose gate report may name a project that ran no test,
     then fills the result whole into darn-template-write's make_change marker. -->

1. When the task starts from a reported test failure, run that test once on your base yourself,
   before you diagnose it or make any edit:
   run `lym gate test --tier <its tier> <its package> -- <the args by which its tier's runner selects that one test>`
   in the foreground, in this session.
{{- if .tier3_test_call}}
   When the named test is a `tier3` test, run it through `{{.tier3_test_call}}`, with no leave asked:
   the gate takes a run's `tier3` call only when it names exactly one test in full.
{{- else}}
   When the named test is a `tier3` test, run nothing yet, since running `tier3` is the operator's call:
   ask your parent for the operator's leave to run it with `lym creel post --parent --expect-reply "<text>"`,
   naming the test exactly and its tier, and end your turn to wait.
   When the answer gives leave, make the run; when it reports a run's result, read it as your own run's.
   With no such result or leave, with no parent, or when the post is refused and no strand answers,
   diagnose the failure without the run.
{{- end}}
   When the run's report shows the named test ran and passed,
   the failure no longer reproduces on your base: the entry is one that landed work overtook, and Step 3 settles it.
   When the report does not show the named test ran, because it was skipped for another tier or matched no test,
   diagnose the failure as usual.
   Edit the repository to make the change.
   Follow the existing patterns, and the PATTERN entries in this prompt.
   Each commit is one change, with its own reads and edits.
2. {{template "engine-darn-subagents"}}
   A fresh subagent sees none of this session, so each prompt names the files the subagent owns and the edits to make, and tells the subagent to run no `lym gate test`.
   Keep in this session the work that needs the overview: the design, a change that spans packages, the commits and the change description.
3. Run no `lym gate test` yourself beyond the run item 1 names.
   There are two more exceptions.
   One is a value the change needs that only a test run shows, such as a golden test's output.
   The other is a fact the change needs about how an external tool such as tmux behaves.
   Never learn how a tool behaves from processes you start in the shell.
   Never run a raw test command for either: a raw run can exit 0 with no output when no test ran, and only the gate's report says so.
{{- if .measure_call}}
   Learn such a fact from a test you write in the repository, in the tier the hub runs that tool's tests in.
   For either, run that one test class once through `{{.measure_call}}`,
   with the args by which the tier's runner selects one class.
   The call names one package or project and selects one class, so it never starts a whole tier.
   The args reach every tier the call runs, so they must suit each of them.
   A test that call does not reach, one of a tier the key does not run or one a `//lym:only` marker holds for another key,
   runs through `lym gate test --tier <its tier> <its package> -- <the args by which its tier's runner selects that one test>`,
   with no `--gate`, which holds no test back.
{{- if .tier3_test_call}}
   A `tier3` test runs through the call item 1 names for one, one test a call, with no leave asked.
{{- else}}
   A `tier3` test is not yours to run unasked here either: first ask your parent for the operator's leave, as item 1 does,
   and without leave make the change without the run.
{{- end}}
{{- if .names_empty_invocations}}
   When that report says a project was never built, or that the build step leaves it out,
   take the way forward that line names, and run the gate call again.
   A way forward that changes the gate config is not yours to make: hand it to your parent.
   When it says a project ran no test for another cause and the project file has an `IsTestProject` condition,
   the property that makes its tests run is the one that condition names.
   When the tier's command holds `{args}`, run the same gate call once more with `-p:<property>=true` among the args after `--`,
   and never the raw command the report's line suggests.
   When that run still runs no test, or the tier's command holds no `{args}`, report the tests with `lym creel post --parent --expect-reply "<text>"`.
   End your turn there, and hand off only once the cause is removed and a gate call has run them.
   With no parent, name them in the change description.
{{- end}}
{{- else}}
   This hub declares no test tier, so no `lym gate test` call runs a test, and the verify gate of your commits runs none either:
   neither exception has a run, and no test you write or change runs before it lands.
   Derive such a value or fact from the tool's own files instead, such as its source, schema, documentation or test corpus.
   In the change description's design decisions, name each value or expectation no test run confirmed and the file it came from.
{{- end}}
   Commit a step as soon as its edits are made.
   Once you end your turn, the row's verify gate tests your committed tree, and a cold fixer clears its failures before you hear of them.
   You are re-prompted only with what the fixer leaves: act on that alone.

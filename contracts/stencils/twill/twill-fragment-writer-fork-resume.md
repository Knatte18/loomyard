<!-- This is the end of both twill writer-fork parts: the one lens review after fork0, and how a fresh, resumed or re-prompted writer goes on.
     twill-writer-fork and twill-writer-fork-gated include it after their lettered steps, with no pipeline,
     and each adds after it its own rule for a fork0 that returns with the last file missing.
     Its markers, {{.last_file}}, {{.files_dir}} and {{.disposition_place}}, are filled from the includer's values.
     It declares no engine block. -->

Then run the lens review below once; fork0 does not count against its one fork pass, and the writer it names is you.
This session spawns fork0 at most once and the lens forks at most once: a fresh session is a new writer, and a resumed one is not.

- A fresh session started after an earlier one ended before {{.last_file}} existed finds its partial files archived: run this prompt from its first step, fork0 included.
- A session resumed in the same conversation before the fork0 call: go on from the first step not finished, fork0 included.
- A session resumed while the fork0 call was in flight has lost fork0, and no second one is spawned: read every file in {{.files_dir}} in full, complete the files yourself as the rule for a returned fork0 below says, then run the lens review once.
- A session resumed after fork0 returned and before the lens spawn call: spawn no second fork0, finish step d if unfinished, then run the lens review once.
- A session resumed at or after the lens spawn call has lost every lens fork, and none is spawned again: resume at the first of the lens review's steps from saving the fork reports onward that you had not finished, with the reports already held, and record at {{.disposition_place}} that the lens review was cut short, naming each fork that had not returned as "no report".
- A session that ended after {{.last_file}} existed: the run counts as finished; while the session is live the gate re-prompts it on a missing lens review or its findings, and once it is not, the gate is evaluated once over the files as they stand, so a run with no recorded lens review fails; a later resume takes the matching resumed rule.
- A re-prompted writer spawns no fork0 and does step d first if it has not, then follows the re-prompt rule below.

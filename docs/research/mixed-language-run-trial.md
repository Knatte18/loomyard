# Runs in a hub of several languages, from start to landing

```yaml
date: 2026-12-27
commit: b02ffb2d6
by: mixed-language-run-trial, darn writer on claude-sonnet-5-6
status: acted-on
outcome: >-
  every fault is acted on; the tier 8 failure is acted on (`farm-uv-run-fails-offline`):
  a tier whose command runs `uv sync` or a syncing `uv run` now stays on the hub's machine, naming why;
  faults 1 and 2 are acted on: a landing gate's failed tests run on the parent alone before a run is blamed,
  and a finalize call's run that the farm twice gave no verdict runs on the hub's machine;
  faults 3 to 5 are acted on (`bare-gate-test-tier0-only`):
  a bare gate call also runs the lowest tier of each other language and folder the change touches,
  and a file in another tier's folder runs no tier whose own folder does not name it;
  fault 6 is acted on (`roles-load-all-language-skills`):
  a run's session leaves out the skills of each language its task's paths and diff do not name.
```

All three tasks landed, each in one run, but only the third landed with no orch stepping in.
The first two met failures of three kinds:
four Go tests that fail on the farm and that neither task touched, which their fixers fixed on their branches;
tier 8, which the farm could not run;
and tier 9, which failed for task 1 on a busy machine.
The sandbox orch changed the gate config for the last two only.
Neither task's own change, as its writer made it, touches a Go file,
which suggests that `main` already had the Go failures;
no landing gate ran on `main` alone.
Before landing, a code change in one language ran no test of another language,
but it ran the tests of an unrelated project of the same language, all but the slow ones.
A change to the shared data file ran every language of the hub.
Every landing gate that ran to its end reached every tier, by a run or a carried pass,
though in some of them tier 8 got no verdict.

## Setup

- The hub is `sand`, anchored in `work`.
  Its `mixed` folder holds one length conversion in C# (tier 7) and in Python (tier 8).
  Beside it the hub holds Go, TypeScript, C#, Python and Rust projects with their own tiers.
- `main` was at `8653bd3` when the trial began.
- The installed `lym` was built from `1e505c34e`; the code named below was read at `b02ffb2d6`.
- Every task used the `darn` recipe with profile `light` and the default models.
  No task said which tiers to run.
- The three tasks were filed and released at 22:36:24 (CET), the third waiting on the first two.
  The sandbox's dobby started them.
- The machine had 12 threads and was busy with other work throughout:
  the load averages sampled during the trial lay between 10 and 62.

| task | change | landed as |
| --- | --- | --- |
| 1, `mixed-cs-length-list` | `ConvertAll` on `LengthConverter`, with a test | `6d9894f` |
| 2, `mixed-py-length-list` | `convert_all` in `converter.py`, with a test | `ec1a6cd` |
| 3, `mixed-yard-unit` | the unit `yd` in `metres_per_unit.json`, with a test row in each language | `d164988` |

## Did each task land with no person or orch stepping in

| task | without stepping in | release to landing | run span | write | review | publish and finalize |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | no | 22m24s | 21m57s | 2m36s | 2m49s | 16m22s |
| 2 | no | 14m45s | 13m40s | 1m29s | 2m19s | 9m40s |
| 3 | yes | 29m21s, most of it waiting on 1 and 2 | 6m02s | 2m12s | 2m42s | 57s |

The last four columns are from `lym report timing` on `sand`; the landing times are the landing commits'.
Task 1's span holds 2m58s of waiting for the parent lock, from 22:42:34 to 22:45:32,
while task 2 held it for landing gates that failed.

The writer of this report filed and released the tasks and never acted on a run.
No mail from a person appears in the sandbox's mail log.

The landing gates of tasks 1 and 2 failed, and each got its own landing fixer:

1. Four Go tests of `snake/player/hiddenscreen` failed on the farm: their temporary directory made a D-Bus socket path too long.
   Both fixers fixed it on their own branch, and both fixes passed their fix review.
   The orch told task 1's fixer to keep the fix task 2 had landed.
2. Tier 8 got no verdict on the farm, because `uv run --locked` could not download a package there.
   Neither fixer could fix that on its branch.
   Task 2's fixer asked, and the orch set `farm: false` on tier 8.
3. Task 1's gate then failed on tier 9, one game of Snake that the busy machine could not draw in time.
   The fixer asked again, and the orch changed tier 9 to retry, with a longer timeout and a larger budget exemption.

Both config changes are still in `sand`'s `gate.yaml`.
Task 3 ran after them.

## Which tiers each gate before landing ran

`empty` means the gate computed an empty scope for the tier and ran no command.

| task | writer's gate | gate of the review's fix step |
| --- | --- | --- |
| 1 | ran 4 (154 tests, the C# tests outside `mixed` without the slow ones) and 7 (5); 0, 1, 2, 6, 8 empty | ran 7 (5); the rest empty |
| 2 | ran 2 (76 tests, the Python tests outside `mixed` without the slow ones) and 8 (5); 0, 1, 4, 6, 7 empty | ran 8 (5); the rest empty |
| 3 | ran 0, 1, 2, 4, 6, 7, 8 (175, 9, 76, 154, 2, 6, 6) | ran none: 0 carried an earlier pass, the rest empty |

In `sand`'s `gate.yaml`, tiers 5 (the slow C# tests) and 9 (the game of Snake) are on neither the writer's key,
`darn-write`, nor the review fix step's key, `code-burler-fix`,
so no gate before landing in these runs ran them.

- Task 1 ran no Python test and task 2 no C# test, and task 3 ran both.
- Task 1's gate printed why tier 4 ran whole:
  `work/mixed/src/LymMixed.Lengths/LengthConverter.cs lies outside work/dotnet`.
  Task 2's gate printed why tier 2 ran whole:
  `work/mixed/src/lengths/__init__.py lies outside work/python`.
- Task 3's gate printed a whole-run reason for every tier it ran.
  Tier 0: `no go.mod at the worktree root`.
  The other scopers: the data file is neither inert nor a file of their language, or lies in no workspace member.

The review runs its own gate call too, with no `--gate` and no `--tier`, which runs tier 0, the Go tests.
In tasks 1 and 2 it discovered no test, and in task 3 it carried an earlier Go pass.
So the review's call tested nothing of any of the three changes.
Task 1's reviewer built the solution and judged the new test by reading it,
task 2's called the new function with `python3`,
and task 3's read the logs of the writer's tier 7 and tier 8 runs.

## Did the landing gate run every tier whole

Not in every call.
Every landing gate call that ran to its end reached tiers 0, 1, 2, 4, 5, 6, 7, 8 and 9 with scope `all`,
by a run or by carrying an earlier pass of the same tree.
In task 2's calls at 22:42:38 and 22:44:33 and in task 1's call at 22:45:32,
tier 8 ran on the farm and got no verdict, so none of its tests counted.
One call did not run to its end, task 2's first, started at 22:41:43:
it was cancelled while tier 7 ran on the farm, so tiers 8 and 9 did not run in it.
The next call, at 22:42:38, gated the changes of tasks 1 and 2 together,
and the call at 22:44:33 gated task 2's change alone.
Task 3's landing gate ran only tiers 5 and 9, and carried the other seven from its writer's gate.

## Did the writer, the reviewer and their rules fit the language

The three changes are small and follow the code beside them, and each review approved its change in one round with no finding.

The rules did not fit.
Every writer, reviewer, fixer and fix reviewer loaded the same skills:
`scribe:prose`, `scribe:code-quality`, `scribe:testing`,
and the code and testing skills of Go, C#, Python, TypeScript and Rust, whatever the task's language.
The languages of the task's change were always among them,
beside four that the change of task 1 or 2 did not need and three that task 3's did not need.
The landing fixers of tasks 1 and 2 and their fix reviewers also worked on Go, which left three unneeded for them.
This follows `sand`'s `language.skills`, which lists the skills of all five.

In `mixed`, no Python file was formatted:
each writer and fix step that touched Python posted that `work/mixed/.venv/bin/ruff` is absent.
`mixed` neither depends on `ruff` nor has a build step that makes its `.venv`, so this is the sandbox's setup.

## Which tiers went to the farm

Both a C# tier and a Go tier passed on the farm, so no extra `--host farm` run was needed.

| tier | tests | at the landing gates |
| --- | --- | --- |
| 0 | Go | farm; passed once the `hiddenscreen` test was fixed |
| 1, 2, 6 | TypeScript, Python, Rust | farm, passed |
| 4, 5, 7 | C#, 7 being that of `mixed` | farm, passed |
| 8 | Python of `mixed` | farm, no verdict; this machine after the orch's change |
| 9 | the game of Snake | this machine, as `gate.tiers.tier9.farm: false` said before the trial |

The writer's and fix step's gates placed tiers on either machine.
When tier 8 got no verdict there, they ran it again on this machine and passed.
The landing gate ran it again on the farm only, and failed:
a finalize call that prefers the farm repeats a farm failure first on a connected peer or the same farm machine,
and on this machine only when no peer takes the rerun or the rerun meets a farm fault
(`internal/gatecli/farmroute.go`).
Here the rerun ran on the farm and again had no verdict, so the tier failed.

The tier 8 failure is already filed as `farm-uv-run-fails-offline`,
from [farm-lock-files-followup-7cec45](farm-lock-files-followup-7cec45.md).

## Faults found, worst first

Each is filed as a note under the name given.

1. `parent-red-handed-to-run-fixer`: a failure that `main` already had, as inferred from two tasks whose writers touched no Go file,
   was blamed on the run being landed.
   The batch gate bisects over the chain of run commits and never gates the parent alone (`bisectBatch`),
   so two fixers fixed the same Go tests, in a C# task and a Python task.
2. `farm-no-verdict-goes-to-fixer`: a tier with no verdict on the farm reaches a code fixer as a failure of the run.
   Both fixers could only ask the orch.
3. `bare-gate-test-tier0-only`: the review's gate call runs tier 0 alone,
   so in a hub whose tier 0 is another language than the change it tests nothing.
4. `gate-scope-runs-sibling-project`: a change in one folder runs the tests of another project of its language.
5. `gate-scope-data-file-runs-all`: a data file that two languages read runs all five, Go's included.
6. `roles-load-all-language-skills`: every role loads the rules of every language of the hub.

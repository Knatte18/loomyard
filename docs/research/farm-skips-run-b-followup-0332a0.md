# Farm-skipped tests beside the farm run, on two landing gates

```yaml
date: 2026-12-23
commit: 41b4127b4
by: farm-skips-run-b-followup-0332a0, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

`985e88b31` (`farm-skips-run-beside-farm`) starts the tests a farm is expected to skip on the hub's machine beside the farm run,
and selects a skipped subtest alone.
It landed without figures from a real farm call.
This study reads the first two landing gates that ran with it installed.

Both parts work on a real farm call.
In the second gate the local tests started 3 s after the farm run and 84 s before it ended.
Each gate started 48 farm-skipped tests, against 154 before the change.
The number of test binaries stayed at 6.

## Method

Every figure comes from `lym gate report --since 2026-12-23`, run at 21:26 local time on Neve; no gate was run for the study.
Times below are local.

- **After:** the two passing `finalize` calls that started once the `lym` built from `03e5f4b2d`, which holds the change, was installed.
  Both ran `tier2` on Septim, and both landed.
- **Before:** the 33 passing `finalize` calls of the same day, from 15:07 to 21:08, that ran farm-skipped tests locally.
  All ran `tier2` on Septim.

The farm part ends at a `tier_runs` row's `start` plus `wall_seconds`.
The gap after it is the time from there to the start of the call's `tier4` run, which waits for the local tests.
The gap also holds slot waits, and the start times are whole seconds, so it is good to about a second.

## Results

| Gate | Farm part | Local tests started | Gap after the farm part | Tests started locally | Binaries |
|---|---|---|---|---|---|
| Before, 33 calls | 70–206 s | after the farm part | median 51 s, 38–102 s | 154 in 32 calls, 158 in one | 6 |
| First after, `cut-landing-pr-c-followup-fb9ab2` | 21:18:32 to 21:19:44, 72 s | 21:19:44 | 14 s | 48 | 6 |
| Second after, `stop-question-stale` | 21:20:24 to 21:21:51, 87 s | 21:20:27 | 1 s | 48 | 6 |

The report gives no local start for the calls before the change; that code ran the skipped tests only once the farm part had passed.

## Reading

- **The overlap works from the second gate on.**
  The first gate had no list of skipped tests from Septim yet, so its local tests ran after the farm part, as designed.
  The second used the list the first recorded, and its local tests were done about when the farm part ended.
- **The subtest selection cuts the tests started by 106, from 154 to 48.**
  The last gate before the install, `away-for-auto-and-slack` at 21:08, still started 154,
  and only two landings separate its tree from the second gate's, so the fall comes from the installed `lym` and not from removed tests.
- **The first gate shows the selection's effect alone.**
  Its gap was 14 s with no overlap, against a median of 51 s before.
- **The binaries did not fall.**
  A binary is counted per package, and selecting fewer tests in a package still starts its binary.
- **No fault was found**, so no bug was filed.

## Limits

- One gate shows the overlap and two show the test count.
- The farm part's own length varies between calls for other reasons, such as load, so the study claims no change in it.
- `lym gate report` gives the local run's start but not its end or its duration.
  How long the 48 tests take, and how close they come to outlasting the farm part, can only be bounded from the gap.

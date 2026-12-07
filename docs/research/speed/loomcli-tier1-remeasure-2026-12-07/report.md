# internal/loomcli tier1 measured again under load, 2026-12-07

```yaml
date: 2026-12-07
commit: 9ad177766
by: loomcli-tier1-sp-followup-4f9a06, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; nothing has yet cut the fixture work of `internal/loomcli`'s tier1 flows.
```

Whether `83b144d63`, which cut the waits and split the longest flows of `internal/loomcli`'s tier1 tests, brings the package under its 15 s target.
Its own measurements ran at loads of 15 to 34, where the spread within each side was wider than the cut.
This machine is never quiet, so these calls ran under the load it had, before and after interleaved so both sides met it.
The data of every call is in [calls.tsv](calls.tsv).

## Findings

- The package still misses 15 s: its test time on the after side was 16.8 to 26.5 s, against 27.2 to 33.3 s before.
  The after side is lower in every pair of calls, by 0.7 to 16.1 s,
  but its own spread, 9.6 s, is as wide as the 9.6 s between the two sides' means.
- No single test sets the package's time any more.
  The slowest test on the after side, `TestParentPush_PlainRunsOnThePrime`, took 9.0 to 12.9 s, against 22.8 to 26.3 s before.
  The longest queued-Finalize flow took 6.4 to 10.3 s.
- The sum of the top-level tests' own times shows no cut: 133 to 191 s after, 157 to 200 s before.
  That sum averages 176 s before and 164 s after, a 12 s gap inside either side's spread of 43 s and 58 s.
  The package runs its tests 12 at a time on 12 cores at a load of about 12.
  The package's time is so bound by the work its tests do in total, not by its longest serial flow.
- Splitting more flows would not meet the target.
  A split gives each half a hub of its own, which adds to the total work.
  The next cut is less fixture work per flow: fewer pair and hub setups.
  The queued-Finalize flows and the Finalize index-row flows hold about half of the summed time, 68 to 99 s per call on the after side.

## Method

Each call was `lym gate test --wait --no-carry --host local --tier 1 ./internal/loomcli -- -count=1 -v`.
The before side is `239b08d26`, run from a separate checkout; the after side is `9ad177766`.
Between `83b144d63` and `9ad177766` one commit, `0fe00c12c`, touches `internal/loomcli`:
it changes the `fmt` and `lint-comments` verbs and adds one integration test file, which runs on the after side alone.
The six calls ran back to back in the order before, after, before, after, before, after, from 11:14 to 11:17.
Load is the 1-minute load average just before each call.
Test is the time on go's `ok` line, and wall the time the call reported.
The sum adds the time of each top-level test the `-v` output reports.

The step and flow figures are in [calls.tsv](calls.tsv) too, in seconds:

- `finalize_sum` adds the top-level `TestFinalizeQueue_*` and `TestFinalize_IndexRow*` tests.
- `longest_queued_finalize` and `longest_queued_finalize_seconds` name and time the longest `TestFinalizeQueue_*` test.
- `plain_steps_sum` and `plain_step_max` cover the steps of `TestParentPush_PlainRunsOnThePrime`.
- `landing_step` is its `ALandingOnOriginWithItsDoneWriteFailedIsNotPushedBehindOrigin` step,
  and `done_write_step` its `ADoneWriteThatFailsOtherThanForAMissingEntryReturnsTheError` step.
- `batch_leaves_out_step` is the step named under Queued-Finalize flows,
  and `other_queued_step_max` the longest of every other `TestFinalizeQueue_*` step.

| Call | Side | Load | Test (s) | Wall (s) | Sum of top-level tests (s) | Slowest top-level test (s) |
|---|---|---|---|---|---|---|
| 1 | before | 7.8 | 33.3 | 39.3 | 200.2 | `TestParentPush_PlainRunsOnThePrime` 26.3 |
| 2 | after | 11.4 | 21.2 | 25.8 | 166.7 | `TestParentPush_PlainRunsOnThePrime` 11.0 |
| 3 | before | 10.4 | 27.2 | 28.8 | 157.2 | `TestParentPush_PlainRunsOnThePrime` 22.8 |
| 4 | after | 11.5 | 26.5 | 28.8 | 191.4 | `TestParentPush_PlainRunsOnThePrime` 12.9 |
| 5 | before | 14.9 | 33.0 | 34.8 | 170.4 | `TestParentPush_PlainRunsOnThePrime` 22.9 |
| 6 | after | 11.6 | 16.8 | 18.2 | 133.4 | `TestParentPush_PlainRunsOnThePrime` 9.0 |

## TestParentPush_PlainRunsOnThePrime

The account in [test-speed-remeasure-2026-12-07](../test-speed-remeasure-2026-12-07/report.md) holds against `internal/loomcli/parentpush_integration_test.go`:
the test runs 12 steps one after another over one hub, and on the before side two of them,
`ALandingOnOriginWithItsDoneWriteFailedIsNotPushedBehindOrigin` and `ADoneWriteThatFailsOtherThanForAMissingEntryReturnsTheError`, took 7.3 to 7.8 s each.
On the after side every step took 1.0 s or less, and its steps summed to 4 to 7 s;
the rest of its 9 to 13 s is the fixture, which adds every run of the flow before the first step.
It is the next cut, by fewer pair setups or by steps split over hubs of their own,
once no other change to that file is in flight.

## Queued-Finalize flows

The longest step on the after side was `TestFinalizeQueue_BatchLeavesOutRuns/ABatchLeavesOutEveryMemberThatCannotLandAndLandsTheStandingOnesUpToItsSize`, at 5.1 to 8.9 s.
It is one batch that meets every cause of leaving a member out, over 15 runs it adds itself, so it does not split without losing that.
Every other queued-Finalize step took 3.3 s or less.

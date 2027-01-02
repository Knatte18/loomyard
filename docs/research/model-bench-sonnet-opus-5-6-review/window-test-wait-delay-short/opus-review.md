---
verdict: APPROVED
---

The diff makes the change the amended board entry asks for, and neither the three lens forks nor the handler found a defect.

## Tests

`lym gate test`, scoped from the diff, passed: tier0 with 13438 passed, 0 failed and 353 skipped, and the tier0 and tier1 guard tests all passed.
That call runs no other tier1 test, so it did not run `TestAfterWindow` or `TestAfterPlacement`.
The verdicts below on those two tests come from reading the code and Go's `os/exec`.
The red and green results of the new row are the writer's report, not reproduced here.

## Focus verdicts

- **One delay of a minute for every row: not a defect.**
  Every row that runs a command lets go of its output.
  The plain and failing rows release it at exit, and the new row 0.3 seconds later.
  The hanging row is `exec sleep 300`, a single process, so the kill at the timeout closes its output.
  That row still checks the cut-off.
  Without the kill, `sleep 300` ends with no error after 300 seconds, and both `wantErr` and the elapsed bound fail.
  If the output stayed held after the kill, the delay would start at the 50 ms timeout and the call would pass the one-minute bound.
- **`OutputHeldAfterTheExitIsWaitedFor`: shows the fault the record names.**
  The shell exits at once with status 0 while its child holds the pipe, so a 50 ms delay ends in `ErrWaitDelay` and a minute does not.
  Load can fail it only by delaying the command or the read by about a minute.
  It could pass under a short delay only if the parent noticed the shell's exit some 250 ms late, which hides a regression and never fails good code.
- **The other wait delays in the package: no such fault.**
  `CancelEndsTheCommandAndItsGroup` passes one second, but its command runs until the cancel.
  After the cancel, `runWindowCommand` wraps `ctx.Err()` for any command error, so an expired delay still gives the `context.Canceled` the test expects.
  `SetCommandRunsAtOnce` runs under the production delay of 5 seconds, which is not a short one.
- **Commit 431957c14: the trailers hold.**
  `Root-Cause:` names the 50 ms delay, which the diff removes.
  `Loosened-Check:` names the test, the old and new values and a measured cause, and the new row pins the path the figures come from.
  The loosening is stated in full: the delay is the only limit the diff changes.

## Rules

The new case is a table row, not a new test function, as `PATTERN-test-speed` asks.
The one-minute delay matches the generous deadline that entry names.
The new comment gives a reason the code does not show.

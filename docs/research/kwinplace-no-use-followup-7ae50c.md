# kwinplace session-bus back channel, live trial

```yaml
date: 2026-12-11
commit: unknown
by: kwinplace-no-use-followup-7ae50c, darn writer on claude-sonnet-5-5
status: open
outcome: >-
  open; nothing has yet acted on the study, and its retile trial on the domain-user machine is deferred to the user note `kwinplace-retile-trial`.
```

## Question

Does KWin's `callDBus` reach the exported `org.loomyard.KWinPlace.Report` method?
The session-bus back channel landed (`b650d953c`) without a live run.

## Trial 1: the contract test

The operator ran it once, from a host shell on neve, a Plasma 6 Wayland desktop, in the repository's `main` checkout:

```sh
lym gate test --tier 3 ./internal/kwinplace -- -run TestContract_TheRealKWinAnswersAsRecorded
```

The checkout's head was not recorded.

The output, as pasted back:

```text
--- PASS: TestContract_TheRealKWinAnswersAsRecorded (0.21s)
ok github.com/Knatte18/loomyard/internal/kwinplace 0.243s
gate test: tier3 targets host local wait 0.0s discovered 1 passed 1 failed 0 skipped 0 wall 1.1s exit 0
```

The last line is quoted without the log path that ended it.

The test makes every `journalctl` call of its query script run fail,
so the report it compares with the recording can only have arrived over the session bus.
The pass therefore shows that `callDBus` reached the `Report` method on this desktop.

## Trial 2: retile on the domain-user machine

Not run.
It asks for one `lym reed retile`, in a hub with live panes,
on the machine whose user's KWin script markers go to the system journal (issue #445), after updating lym there,
and for whether the panes tile.
It is deferred to the user note `kwinplace-retile-trial`.

Nothing here shows that the session-bus channel works for that user.

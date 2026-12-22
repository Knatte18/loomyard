```yaml
lens: code-affected-set
outcome: reported
```

Task: the affected set of the spawn-fits-window diff.

**List: per change, the set found**

1. `ReserveLaunchRoom(spec, expected)` signature
   - Interface, `(*Claude)`, `waitForAccountRoom`, `roomEngine` and the `launchroom_test.go` calls: covered. Build passes on the named packages; vet passes on five of them, the three CLI packages not vetted.
2. `admitAndReserve(..., expected, ...)`
   - `ReserveAccount` passes 0, `ReserveLaunchRoom` passes `expected`: covered.
3. `UsageRecorder(l, historyPath, readers)` signature
   - `battencli/drive.go`, `battencli/wire.go`, `gatecli/cardfixer.go`, `loomcli/looparm.go`, `loomcli/wiring.go` and `TestUsageRecorder`: covered. Each also sets the estimate.
   - `webstercli`, `burlercli`, `weavercli`, `shuttlecli`, `orchcli`, `tendercli`, `creelcli` and `pairteardown` runners set no session-end hook in the code I saw (`webstercli` and `burlercli` read, the rest by grep), so their launches keep today's forecast: consistent with the change description.
4. New admission rule: a seven-day forecast can refuse, and the five-hour forecast reaches past the horizon
   - `claude-accounts.md`, paragraph on launches: covered.
   - `claude-accounts.md`, Admission section: not covered (finding 1).
   - `docs/overview.md`, accounts bullet: not covered (finding 1).
   - `template.yaml`, comment on `five_hour_target`: not covered (finding 1).
   - `pacing.go`, `PacingConfig.FiveHourTarget` doc: not covered (finding 1).
   - `claudeengine/doc.go`: the general rule at "The seven-day forecast refuses no session" is qualified by the added `ReserveLaunchRoom` lines in the same comment: covered.
   - `refusal()` doc: still true of that function.
   - `ShowAccounts`, `AccountOrder`, `AdmitAccount`, dobby's reservation: no expected time is available, and the change description says the first launch stays unjudged. Covered.
5. Refusal text in `LaunchRoom.Reason`, `LaunchWait.Reason` and `pickedCandidate.Refusal`
   - The stderr line, ledger, account overview and pick explanation print it as opaque text: covered. The `Forecast` beside it still shows the horizon figure, and the reason names its own.
6. New file `session-history.json` under the board-level `.lym/usage`
   - `PATTERN-lym-files.md` cache list, `hubgeom/doc.go`, `shedrun/doc.go`, `UsageDirName` doc: covered.
   - `PATTERN-sole-parsers.md` format list: not covered (finding 2).
   - `lymdirs/doc.go`, which names `UsageDirName` as an exception that sits under the tracked directory: not covered (finding 3).
   - `PATTERN-tolerant-records`: read and written through `internal/state`, covered.
   - `PATTERN-run-records`: the history holds no tokens or cost, so the one-writer rule is untouched.
   - `docs/overview.md` layout: describes the hub's `.lym` generically, no edit forced.
7. The wait loop
   - `PATTERN-daemon-wakeups` entry for `accountroom.go`: intervals unchanged, covered.

No stencil changes, no declared PATTERN changes, and no `Pattern-Departure:` trailer in the range.

**Findings**

1. MEDIUM, `consistency`, `docs/reference/claude-accounts.md:138`.
   Summary: texts that state the admission rule still say the seven-day forecast refuses no session and that the target bounds the forecast over the horizon only. A launch with a known time is now refused on either.
   Evidence:
   - `docs/reference/claude-accounts.md`, Admission: "The target sits close to the limit and bounds the forecast over the horizon only" and "The seven-day forecast refuses no session".
   - `docs/overview.md:533`: "a seven-day window refuses one only at its limit".
   - `internal/shuttleengine/claudeengine/template.yaml:24`: "it bounds the forecast over claude.pacing.horizon only" and "the seven-day forecast refuses no session". An operator tuning this key reads this comment, and the key now also bounds the whole-session forecast.
   - `internal/shuttleengine/claudeengine/pacing.go:36-38`: "bounds the forecast over the horizon only".
   - Against `internal/shuttleengine/claudeengine/forecast.go:234-253` (`fitRefusal`).
   Fix: qualify each with the known-time rule.

2. BLOCKING under the constraints section's rule that every violation of a listed constraint blocks; small in effect. Class `consistency`, `pattern/PATTERN-sole-parsers.md`, "Formats and their sole parsers".
   Summary: the diff adds an on-disk format, the hub's session history, and does not list it with its sole parser.
   Evidence: that file says "A format another task adds joins this list with its sole parser." and lists comparable Go-written records, such as the run's index row and the hub's event record. The new format is declared at `internal/shedrun/usagehistory.go:52-55`, with `AppendSessionSpan` its writer and `ExpectedSessionTime` its reader.
   Counterpoint for the handler: the existing session usage record and `run.json` are not on the list either, so it is not exhaustive today.
   Fix: add one bullet naming `internal/shedrun`, `ExpectedSessionTime` and `AppendSessionSpan`.

3. LOW, `consistency`, `internal/lymdirs/doc.go:23-24`.
   Summary: the package doc still says `UsageDirName` is among the exceptions that "sit under a worktree's tracked LymDirName", while the constant now also names a directory under the hub's never-tracked `.lym`.
   Evidence: `internal/lymdirs/dirs.go:190-193`, as changed, and `internal/hubgeom/usagegeom.go:17`.
   Fix: say in `doc.go` that `UsageDirName` also sits under the hub's `.lym`.

**Tool calls**

- Grep for admission and seven-day wording across docs, contracts, Go, pattern and plugins: my context held only the claudeengine files, `claude-accounts.md` and one overview span.
- Grep of `docs/overview.md` for the `.lym` layout, of tests for usage-directory assertions, and a read of `claudeengine/doc.go:135-185`: only the diff hunk of that doc was in context.
- Grep for callers of the order and admission functions, and for stencils that start the standalone runners: the callers outside the files I had read were unknown.

No throwaway repository was created.

# Measured: terminal operations nothing calls

```yaml
date: 2026-12-28
commit: 32d720209
by: cuts-reed-dead-code, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-reed-dead-code | 32d720209, 6b2c17ede | 39,633 → 39,558 | 57,532 → 57,522 | 55,344 → 55,339 | 769.4 → 762.0 | 56.7 → 82.6 | 104,053 → 103,999 | none over the limit | `version` 41.2 → 44.6 MB, not shown to come from the cut, see Spread | none | 17.8 to 52.4 | 75 fewer tests, past the limit. Peak memory of `version`, `--help`, `board list`, `config gate --resolved` and `quarry toc` rose past its limit too, and that of `loom lint-limits` fell past it, neither shown to come from the cut, see Spread. The other reason: no window, strand change or recorded field left that nothing uses, and one opening of a pane operation, one builder of a click line's flags, one operation lock and one reader of the process table instead of copies. |

What is removed: windows opened by name and the mark for a hidden one, the change of a strand's display,
the strand's color and `lym` path in the state and the status, the size of a listed pane, the console pane's marker,
and the check for a parent cycle.

The tests fell, but the processes they start did not:
most of the removed cases ran on a scripted tmux, and the few on a real server shared it with other tests.

`AttachArgv` was left out of the shared opening of a pane operation.
It warns about a client of another size between the session check and the state read,
and through the shared opening that warning would be lost when the state cannot be read.

## Tests that are gone

99 names are gone and 24 are new.
No name outside the lists below differs.

### Named and hidden windows

- `OpenWindow` of `TestWindowVerbs_TmuxCalls` with its 11 cases.
  Five moved to `OpenPausedWindow` under the same names, on the one window that still runs a command:
  `AMultiplexerWithoutNewWindowIsACapabilityError`, `AFailedNewWindowReturnsItsSentinel`,
  `AReadBackOtherThanOffKillsTheWindowByIdAndReturnsItsSentinel` and the two `AWindowGoneBeforeItsReadBack…`.
  `TheCommandLineOpensTheWindow` there is new and covers the command line.
  The other six tested finding a window by its name, a told directory and a refusal, all removed.
- `FindWindowAdoptsOnlyHidden` of `TestWindowVerbs_TmuxCalls` with its five cases: they tested the lookup by name.
- `OpenWindow` of `TestWindowsAndLayout_RealTmux` with its five cases: they tested the removed operation on a real server.
  The real-server test of the paused window covers a second call that starts nothing,
  and now also that `remain-on-exit` is off, which is what closes the window when its command ends.
- `ShellWindow` of `TestWindowVerbs_TmuxCalls`: each of its six cases ran once through the attach and once through `OpenWindow`,
  and now runs through the attach alone, so the twelve names became six.
- Rows on where a hidden window goes, or that one is skipped:
  "a hidden window goes after the highest window, hidden ones included",
  "a hidden window with no window listed gives the plain form" and "only hidden windows give the plain form"
  of `TestWindowOrder`, and "a hidden window after it does not move it" of `TestPlanShellWindowFix`.
- Renamed, since no window is hidden any more: three rows of `TestWindowOrder`, two of `TestPlanShellWindowFix`,
  one of `OpenOwnWindow`, and "the steps move across windows past hidden ones" of
  `TestBindingArgvs_BindsTheFiveAltKeysAndTheStatusClickInTheRootTableOnly`,
  which is now "the steps write follow off and move across windows".

### The change of a strand's display

- `UpdateStrandLocked` of `TestStrandVerbs_TmuxCalls` with its 14 cases, `TestNeedsLaunchOnSurface` with its three,
  and the two `UpdateStrand` rows of `WriteOpsRefuseRetiredAnchor`: they tested the removed operation.
  `AddStrand` and `ReplaceStrand` keep their rows for a retired anchor.

### Without a use

- `TestWouldFormCycle` with its five cases: it tested the removed check.
  A new strand gets a fresh id, which no strand can already have as a parent.
- `StatusSegmentColor` of `TestStrandLifecycle_RealTmux`: it tested the removed color of the status.
- "non-numeric width" and "non-numeric height" of `TestParsePaneList`: the listing no longer holds the two columns.
- Renamed: `TestStripIdentityEnv_DropsNameParentAndRunMarkOnly`
  to `TestStripSpawnIdentity_DropsNameParentAndRunMarkOnly`.

### The click and key lines

- Six cases "… with an unresolvable executable pins nothing" of `ComposeSwitchCommand`:
  a builder is now handed the executable, so it cannot fail.
  "unresolvable executable pins nothing" stays, and now checks that every line is empty and that one warning is logged.
- `ButtonOnly`, `SlackOnly`, `RCOnly`, `AutonomyOnly` and `FarmOnly` of `TestBindingArgvs_…`:
  the lines are pinned together or not at all, so these states cannot occur.
  Their parent is renamed, and `All` and `None` stay under it.

### The process table

- `TestParseStat` with its six cases: it tested the removed parser.
  The test of `proc.ListStats` reads the parent and now the session of a real child,
  also of one whose command name holds a space and a parenthesis.

## Spread

Gate calls:

| Call | Side | Commit | CPU s | Wall s | Processes | Git calls | Tests | Result |
|---|---|---|---|---|---|---|---|---|
| 1798478497416880331-4018978 | before | 32d720209 | 769.4 | 56.7 | 57,532 | 55,344 | 39,633 | green |
| 1798479579398084363-227076 | after | 6b2c17ede | 762.0 | 82.6 | 57,522 | 55,339 | 39,558 | green |

- Each side ran once, since gate CPU differs by 1 %.
- Both runs skipped 58 tests, and 55 of those then ran on the machine that started the run.
- The 1-minute load was 52.4 just before the first call and 28.4 just before the second.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.029 (0.025–0.054) | 0.029 (0.021–0.047) | 41.2 (40.1–42.1) | 44.6 (44.1–45.8) |
| `--help` | 0.025 (0.022–0.037) | 0.026 (0.021–0.032) | 40.8 (39.7–41.6) | 43.6 (42.7–44.6) |
| `board list` | 0.095 (0.080–0.127) | 0.091 (0.076–0.178) | 45.6 (44.6–47.2) | 49.3 (47.7–50.9) |
| `config gate --resolved` | 0.044 (0.035–0.065) | 0.041 (0.034–0.067) | 43.4 (42.7–44.0) | 46.6 (45.6–48.5) |
| `quarry toc internal/gatecli` | 0.896 (0.794–1.017) | 0.844 (0.782–0.910) | 75.9 (73.1–82.8) | 80.6 (76.5–85.2) |
| `loom peers` | 0.379 (0.354–0.659) | 0.372 (0.352–0.597) | 100.4 (98.3–102.9) | 103.4 (102.5–105.0) |
| `loom lint-limits` | 0.976 (0.889–1.395) | 0.946 (0.859–1.585) | 279.7 (212.9–311.1) | 263.0 (217.2–297.4) |
| `fabric status` | 0.100 (0.085–0.107) | 0.099 (0.084–0.107) | 43.1 (42.0–43.8) | 46.0 (45.0–47.0) |

- Every command exited 0 and started as many processes with either build.
- The load was 17.8 to 34.4 during the commands.
- Peak memory rose by 3 to 5 MB in every command but `loom lint-limits`, `version` included,
  and in all of these but `loom peers` and `fabric status`, which has no memory limit, that is past the limit of 5 %.
  [The cut of config and reed options](cuts-config-and-reed-options.md) saw the same rise,
  and there it went away when fresh copies of both files ran in turn.
  This cut did not repeat that check, so the cause is likely the same but is not shown.
- Peak memory of `loom lint-limits` fell from 279.7 to 263.0 MB, 6 %, with ranges that overlap widely.

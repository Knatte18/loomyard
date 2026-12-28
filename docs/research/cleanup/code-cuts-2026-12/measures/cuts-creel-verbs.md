# Measured: three mail verbs nobody uses

```yaml
date: 2026-12-28
commit: 66260afa3
by: cuts-creel-verbs, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-creel-verbs | 66260afa3, 05af8cccf | 40,408 → 40,398 | 56,906 → 56,902 | 54,691 → 54,687 | 789.5 → 786.0 | 76.2 → 89.1 | 104,088 → 104,064 | none over the limit | `version` 41.5 → 44.9 MB, not shown to come from the cut, see Spread | none | 5.2 to 9.7 | 10 fewer tests, all of removed code. Peak memory passed its limit in four commands, with the cause unproven, see Spread; no figure but the tests and peak memory passed its limit. The other reason: `lym creel hold`, `release` and `forward` are gone, and nobody has to keep them working. |

## Tests that are gone

11 names are gone and one is new.

They tested only removed code:

- `TestSkipStencilSeed_HonoursTheAnnotation` cases `creel_forward_carries_the_annotation`,
  `creel_hold_carries_the_annotation` and `creel_release_carries_the_annotation`:
  the test makes one case for each verb, and the verbs are gone.
- `TestStore_Mail` cases `Forward_RefusesWhatItShould`, `Forward_ToAnotherMachineIsRefusedNamingPost`
  and `Forward_OfAMessageFromAnotherHubToAProgramOrAnotherHubIsRefusedNamingANewPostAndToALocalStrandWorks`,
  `TestStore_MachineInbound/AForwardToAProgramOrToAnotherHubIsRefusedNamingANewPostAndToALocalStrandWorks`
  and `TestScheduler_Chases/AChaseTheHolderStillHoldsUnreadIsRefusedForwardingAndStaysWithItsHolder`:
  they held what a forward refuses.
- `TestStore_MailFlags/ForwardMovesTheFlag`: no message changes hands by a forward while the daemon runs.

Another test covers them:

- `TestStore_Mail/Forward_ChangesHolderAndPath`:
  the journal's fold test holds that a `forwarded` event gives the message its new holder and its path.
- `TestScheduler_HookWake/ARingAckEchoesAnIdThatLeftTheHolderBeforeTheAck`
  is now `ARingAckEchoesAnIdThatWasReadBeforeTheAck`, the one new name:
  the same branch is reached by a read in place of a forward.

## What stays, and its use

- The hold itself: the orch's watcher takes and releases it through the Go client.
- The reading of a `forwarded` event: a journal keeps a week, and one that holds the event must still be read.
- The field `delivered_to`: an older version in another hub or on another machine can still forward a message.
  The reply it then sends names the first receiver there, and without the field that reply would be refused.
  A reply to a message forwarded before the update carries it the other way.

## Spread

Gate calls, one on each side:

| Call | Side | Commit | CPU s | Wall s | Processes | Git calls | Tests | Result |
|---|---|---|---|---|---|---|---|---|
| 1798444696346861300-1866959 | before | 66260afa3 | 789.5 | 76.2 | 56,906 | 54,691 | 40,408 | green |
| 1798445076496891674-1945407 | after | 05af8cccf | 786.0 | 89.1 | 56,902 | 54,687 | 40,398 | green |

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.029 (0.024–0.048) | 0.027 (0.022–0.048) | 41.5 (40.0–43.3) | 44.9 (43.9–46.3) |
| `--help` | 0.026 (0.021–0.041) | 0.026 (0.022–0.038) | 40.8 (39.9–41.9) | 43.9 (43.2–45.1) |
| `board list` | 0.406 (0.364–0.748) | 0.401 (0.356–0.509) | 47.9 (47.0–51.1) | 51.2 (50.2–52.3) |
| `config gate --resolved` | 0.043 (0.035–0.055) | 0.042 (0.034–0.046) | 43.4 (42.5–44.1) | 46.6 (46.0–48.0) |
| `quarry toc internal/gatecli` | 0.853 (0.770–0.915) | 0.860 (0.802–0.897) | 78.5 (73.4–82.7) | 81.7 (78.0–88.1) |
| `loom peers` | 0.697 (0.648–0.824) | 0.727 (0.636–1.055) | 102.0 (101.4–102.7) | 106.1 (103.7–110.6) |
| `loom lint-limits` | 0.949 (0.837–1.665) | 0.945 (0.844–1.671) | 268.8 (208.4–298.3) | 258.2 (214.6–306.4) |
| `fabric status` | 0.507 (0.378–0.819) | 0.481 (0.438–0.739) | 177.7 (141.2–179.5) | 180.6 (143.2–182.2) |

- Every command exited 0 and started as many processes with either build.
- Peak memory rose by about 3 MB in every command but `loom lint-limits`, past the limit of 5 % in the four smallest.
  The cuts `cuts-old-push-child` and `cuts-engine-shared-rules` measured the same rise with the same script,
  and it was gone when they ran `version` outside the script's sandbox.
  That check was not repeated here, so the cause stays unproven.

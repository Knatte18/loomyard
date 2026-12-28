# Measured: plan and Weaver code nothing reads

```yaml
date: 2026-12-28
commit: 23514935b
by: cuts-plan-weaver, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-plan-weaver | 23514935b, dc5356485 | 40,335 → 40,304 | 56,858 → 56,871 | 54,643 → 54,655 | 781.1 → 778.7 | 81.5 → 106.1 | 104,144 → 104,115 | none over the limit | `version` 41.7 → 45.1 MB in one series, 44.8 → 45.1 MB in the next, so no effect, see Spread | none | 6.7 to 10.1 | 31 fewer tests, each named below. The other reason: one list of inputs for the check that lets a batch count as done, where two had to be kept alike. |

## Tests that are gone

33 names are gone and 2 are new.

These tested only removed code:

- **The finished recipe rename:** `TestRenameTree`, and `TestSubstitute` with its 20 cases.
- **Checks of quarry's answers that quarry makes itself.**
  quarry v0.8.1 compares the count and the echoed input of each answer, and panics on a mismatch:
  - `TestEnsureResolveCoverage`;
  - `TestEnsurePostRepairCoverage` with its two cases;
  - `TestMatchHandleResults`;
  - `TestDoneCheckVerdicts_UncoveredTargetIsInfrastructureNotAPass`;
  - `TestGitQueryError/an_answer_one_result_short_is_unavailability`.
- **The rule that kept calls behind those checks:**
  `TestChokepointCallSites_PinnedToTheirGuardedFunctions` and `TestChokepointCallSitesIn_SeededSelfTest`.
- **The second card list of `LaterDeleteReferences`:**
  `TestLaterDeleteReferences/a_same-batch_deleting_card_numbered_higher_is_not_reported_as_a_later_holder`.
  No caller passed two different lists.

This one is renamed:

| Gone | New |
|---|---|
| `TestGitQueryError/no_failure_and_a_full_answer_is_no_error` | `TestGitQueryError/no_failure_is_no_error` |

The other new name is `TestArchiveStaleOutputs/a_dangling_link_takes_its_name`.

## The part left out

The `DirtyTracked` seam of `resetDepsFor` was to call `Fabric.CodeDirtyPaths`.
Both were called on a task pair, on a tracked file `cmp.txt` and a new name `cmp-new.txt`:

| Case | `DirtyTracked` | `Fabric.CodeDirtyPaths` |
|---|---|---|
| changed tracked file | `cmp.txt` | `cmp.txt` |
| untracked file | nothing | nothing |
| unstaged rename | `cmp.txt` | `cmp.txt` |
| staged rename (`git mv`) | `cmp-new.txt`, `cmp.txt` | `cmp-new.txt` |

The seam stays, since the switch would drop the old path of a staged rename.

## Spread

Gate calls, one on each side, both green:

| Call | Side | CPU s | Wall s | Processes | Git calls | Tests |
|---|---|---|---|---|---|---|
| 1798447769339840708-2392537 | before | 781.1 | 81.5 | 56,858 | 54,643 | 40,335 |
| 1798448494057438539-2524470 | after | 778.7 | 106.1 | 56,871 | 54,655 | 40,304 |

CPU time differs by 0.3 %, so neither side was run again.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.030 (0.026–0.050) | 0.027 (0.026–0.034) | 41.7 (39.6–42.7) | 45.1 (44.1–45.5) |
| `--help` | 0.028 (0.024–0.036) | 0.027 (0.024–0.032) | 40.7 (40.1–41.3) | 43.5 (42.4–44.2) |
| `board list` | 0.395 (0.350–0.472) | 0.372 (0.326–0.473) | 47.7 (47.0–48.0) | 51.3 (50.6–52.2) |
| `config gate --resolved` | 0.047 (0.035–0.057) | 0.044 (0.035–0.052) | 43.6 (42.6–44.1) | 46.6 (46.0–47.7) |
| `quarry toc internal/gatecli` | 0.855 (0.808–0.904) | 0.856 (0.814–0.901) | 80.4 (76.1–84.6) | 83.5 (77.6–87.8) |
| `loom peers` | 0.797 (0.699–0.984) | 0.794 (0.731–0.977) | 102.8 (101.4–104.2) | 106.6 (104.8–108.4) |
| `loom lint-limits` | 1.029 (0.907–1.272) | 1.026 (0.884–1.102) | 266.4 (225.0–305.0) | 264.1 (213.3–319.0) |
| `fabric status` | 0.516 (0.465–0.655) | 0.506 (0.462–0.584) | 177.6 (140.7–178.3) | 180.7 (180.0–182.4) |

Every command exited 0 and started as many processes with either build.

The first series showed about 3 MB more for most commands with the new build, past the limit of 5 % for four of them.
A second series, 7 runs of each build and of a fresh copy of each, did not show it again:

| Command | Before | After | Copy of before | Copy of after |
|---|---|---|---|---|
| `version` | 44.8 (43.6–45.8) | 45.1 (43.1–45.5) | 44.7 (44.4–46.1) | 45.2 (44.4–45.8) |
| `--help` | 43.0 (42.9–44.3) | 43.4 (42.9–43.6) | 43.6 (43.1–44.5) | 43.5 (42.7–44.4) |
| `board list` | 51.0 (50.7–52.0) | 51.8 (50.7–52.7) | 51.7 (50.9–52.4) | 51.4 (50.6–51.9) |
| `config gate --resolved` | 46.0 (45.7–46.7) | 46.3 (45.8–47.2) | 46.4 (45.9–47.2) | 46.1 (45.4–46.8) |

- The same old build took 41.7 MB in one series and 44.8 MB in the next, so the difference does not come from the code.
  What moved it was not looked into.
- A cut measured with one series can show such a rise by chance.

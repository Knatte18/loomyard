# Measured: test helpers and cases that stood in many files

```yaml
date: 2026-12-28
commit: 8f7ba40b5
by: cuts-test-repeats, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-test-repeats | 8f7ba40b5, ae15cc560 | 40,272 → 40,254 | 56,273 → 56,271 | 54,062 → 54,063 | 793.7 → 787.6 | 93.7 → 66.4 | 104,020 → 104,020 | none over the limit | none from the cut, see Spread | none | 4.2 to 7.7 | 18 fewer tests, with nothing uncovered. The two builds are byte for byte the same, so no command can have changed. The other reason: writing a test file, waiting for a condition, running under a file size limit and releasing a hub on Windows each stand in one place. |

## Tests that are gone

31 names are gone and 13 are new.

They tested only removed code:

- `TestCopiedRepoScenario/copies_are_isolated`, `TestCopiedRepoScenario/repo_and_origin_are_the_copy's_own`
  and `TestCopyRepoCallerSet_LymcwdOnly`: the repository template and `CopyRepo` are gone.
- `TestCopiedRepoScenario/exclude_lines_of_a_linked_worktree`: `ExcludeLines` is gone.
- `TestCopyDirRecursive_RefusesSymlinks`: the directory copy is gone.
- `TestGitVersionGate` with its cases `AppleSuffix`, `ExactMinimum`, `NumericNotLexical`, `Plain` and `WindowsSuffix`:
  `SkipBelowGitVersion` is gone.
- `TestSeedConfig`: `SeedConfig` is gone.
- `TestFileNamePlatform`: the hand-written reading of build constraints is gone, and `build.Context.MatchFile` does it.
  Its cases that the guard depends on are the three new rows of `TestTmuxIsolation_FixtureTrees`.

They have a new name:

- `TestCopiedRepoScenario` with `branches_and_ancestry`, `commit_file`, `fixture_config_keys` and `git_returns_trimmed_stdout`
  is `TestRepositoryScenario` with the same four.
- `TestStrandLifecycle_RealTmux/UnlessDormantStrandSkips` is `TestStrandLifecycle_RealTmux/UnlessHeldNameSkips/Dormant`.

Another test covers them:

- `TestStrandVerbs_TmuxCalls/AddStrandUnlessSkips` with `Live`, `AfterAnotherStrand` and `Hidden`:
  they are rows of `TestStrandLifecycle_RealTmux/UnlessHeldNameSkips`, with the same checks on a real tmux server.
- `TestStrandVerbs_TmuxCalls/LoadStateRetiredDisplayKeys`:
  `TestDisplayDecodesRetiredKeysIgnored` decodes the same keys and anchors, and `TestDisplayMarshalsWithoutRetiredKeys` now checks that a written anchor is spelled `own-window`.
- `TestSequence`, seven subtests:
  - "a failure before the hibernate lifts the entry of a request that keeps its pause after the wake":
    the subtests of a pause error and of a hibernate error now run such a request.
  - "a hub entry live before the request is neither owned nor lifted"
    and "a request that keeps its pause and owns none ends done…":
    "a wake under an operator's hub pause skips the reconcile…" now runs both kinds of request and makes their checks.
  - "a paused run whose records could not move gets a pair pause entry…":
    "a request that keeps its pause still reconciles and holds runs…" checks the pair's entry, the owned entry
    and the way forward, and "a pair pause that fails leaves that pair unheld…" checks a pair's entry beside a lifted hub entry.
  - "a status reading error counts as unconfirmed…": it is a row of "each withholding condition holds the hibernate…".
  - "a parent lock held alone…" and "sessions busy only on background shells…":
    they are rows of "idle-stalled, idle-fresh, asking and dead sessions confirm at the first reading…".

## Spread

Gate calls:

| Call | Side | CPU s | Wall s | Processes | Git calls | Tests |
|---|---|---|---|---|---|---|
| 1798449440479169240-2704114 | before | 793.7 | 93.7 | 56,273 | 54,062 | 40,272 |
| 1798450657654800646-2939800 | after | 787.6 | 66.4 | 56,271 | 54,063 | 40,254 |

- An earlier after run was red and gives no figure:
  the guard on the working directory refused a line in the new Windows helper, which is mended at the after commit.
- The after log names every test of `internal/lymcwd` and `tools/retro` twice,
  since the gate ran those two packages a second time to check their cost.
  The names above leave the repeats out.

Commands, 15 timed runs of each build in turn, each cell the median with the lowest and highest in parentheses:

| Command | CPU s before | CPU s after | Peak memory MB before | Peak memory MB after |
|---|---|---|---|---|
| `version` | 0.032 (0.026–0.057) | 0.029 (0.023–0.034) | 41.7 (40.6–42.6) | 44.8 (43.4–46.2) |
| `--help` | 0.028 (0.023–0.040) | 0.026 (0.023–0.032) | 40.8 (40.1–42.1) | 43.7 (42.8–44.3) |
| `board list` | 0.357 (0.315–0.413) | 0.357 (0.316–0.390) | 48.0 (47.3–48.6) | 51.0 (50.2–51.8) |
| `config gate --resolved` | 0.043 (0.039–0.049) | 0.043 (0.035–0.056) | 43.4 (42.0–45.2) | 46.4 (45.8–47.7) |
| `quarry toc internal/gatecli` | 0.861 (0.780–0.926) | 0.845 (0.777–0.926) | 79.7 (74.6–85.2) | 82.5 (77.3–85.4) |
| `loom peers` | 0.733 (0.632–1.081) | 0.722 (0.641–0.939) | 104.6 (103.8–105.9) | 107.8 (107.4–109.0) |
| `loom lint-limits` | 1.765 (1.593–2.091) | 1.697 (1.571–2.217) | 249.2 (207.8–292.7) | 265.6 (209.5–313.5) |
| `fabric status` | 0.497 (0.380–0.671) | 0.491 (0.456–0.763) | 177.9 (141.7–178.4) | 181.1 (180.2–182.0) |

- Every command exited 0 and started as many processes with either build.
- Peak memory rose by about 3 MB in most commands, which is past the limit of 5 % for the smallest ones and `loom lint-limits`.
  The cut did not cause it: both builds have the SHA-256 `dbaaf497295adafe5331f5fc0e4a7110e07ba42a74e5571d4212be893e23cb1d`.
  A second round of nine runs gave the two builds the same memory in most commands,
  while a fresh copy of the before build and one of the after build lay about 2 MB apart.
  So peak memory differs between copies of one file, and a cut that rests on a few MB must rule that out.

# Lock files in subfolders on a live farm

```yaml
date: 2026-12-27
commit: 1e505c34e
by: farm-lock-files-followup-7cec45, darn writer on claude-sonnet-5-6
status: acted-on
outcome: >-
  a tier whose command runs `uv sync` or a syncing `uv run` now stays on the hub's machine, naming why,
  a farm run with no JUnit XML file names its exit code and last output line,
  and the languages page shows a build step that installs from the farm's wheels (`farm-uv-run-fails-offline`).
```

A farm run reads the lock file of the folder its tier or build runs in, for npm, uv and Cargo alike.
Tiers 1, 2 and 6 of the sandbox hub `sand` passed on the farm machine `septim`.
Tier 8 failed there: its command is `uv run --locked pytest`,
which tried to download a locked package in a farm run, where uv is set offline.

## Calls

Each tier ran once, from the hub's anchor, one call at a time:

```
lym gate test --tier <N> --all --host farm --no-carry
```

The calls were made by the installed `lym`, built from `1e505c34e`, which holds the lock lookup (`b2308dc95`).

| Tier | Folder | Lock file | Verdict | Tests passed | Wall time | This machine's load before and after |
|---|---|---|---|---|---|---|
| 1, vitest | `work/typescript` | `package-lock.json` | passed on `septim` | 9 of 9 | 9.6 s | 8.60, 9.45 |
| 2, pytest | `work/python` | `uv.lock` | passed on `septim` | 76 of 76 | 1.1 s | 9.45, 11.10 |
| 8, pytest | `work/mixed` | `uv.lock` | failed on `septim` | none ran | 0.3 s | 11.10, 11.10 |
| 6, cargo-nextest | `work/rust` | `Cargo.lock` | passed on `septim` | 2 of 2 | 0.8 s | 11.01, 13.09 |

The test counts and wall times are those of each call's summary line.
The load is the 1-minute average `uptime` printed just before and just after each call, on a machine of 12 threads.
The farm machine's load was not read.
No call printed a line opening with `gate test: not on the farm:`.

## The lock files were read

The hub has no `uv.lock`, `package-lock.json` or `Cargo.lock` at its worktree root or at `work`,
and a tier that finds no lock file stays on this machine.
All four tiers ran on `septim`, so each found the lock in its own folder.

- Tier 1: `npm` installed 52 packages on the farm from the lock in `work/typescript`.
- Tier 2: `uv` installed 5 packages from the lock in `work/python`.
  The install log names `pygments` 2.21.0, the version in `work/python/uv.lock`, where `work/mixed/uv.lock` names 2.21.1;
  the count of 5 alone fits both locks.
- Tier 6: Cargo compiled `unicode-segmentation` 1.14.0, which the lock in `work/rust` names.
- Tier 8: the farm's error names `pygments` 2.21.1, a version only `work/mixed/uv.lock` names.

`lym gate report` lists 73 packages, those of all four locks among them, as sent during the tier 1 call,
and none during the later calls, because a run also sends the dependencies of the hub's other languages.
The send therefore shows that tier 1's call read the locks of the other tiers, not that the later calls did,
and tier 1's 9.6 s holds that send.

## Why tier 8 failed

The farm's output was:

```
error: Failed to download `pygments==2.21.1`
  cause: Network connectivity is disabled, but the requested data wasn't found in the cache: https://files.pythonhosted.org/packages/...
```

`uv run --locked` syncs the environment before it runs the command, and takes each package from the address the lock names.
A farm offers a run its wheels as a `find-links` directory,
which [the Python hub page](../languages/python-hub.md) says `uv pip install` installs from and `uv sync` would not.
Tier 2 passes because its build step exports the lock and installs the export with `uv pip install`; tier 8 has no such step.
`lym gate report` lists `pygments` 2.21.1 among the packages sent to `septim` during the tier 1 call, before tier 8 ran,
so a wheel that was never sent is not the cause.
This explanation rests on the output, that page and the report of sent packages;
no trial separated it from another cause.

The gate ran tier 8 a second time by itself, on the same machine, with the same error.
No further repeat was made.
The gate's verdict line named a missing JUnit XML file, and the `uv` error stood only in the run's output.

[The languages page](../languages/README.md) shows a Python build step of `uv sync --frozen`, which the same limit would stop on a farm.
No call of this study ran that step.
